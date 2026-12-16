// Command ploykit generates ploykit sites from templates/site and upgrades
// existing generated sites across template versions.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

const (
	exitOK      = 0
	exitError   = 1
	exitUsage   = 2
	exitPending = 3 // site upgrade --check: pending updates or conflicts
)

// Indirection for tests; production uses the embedded manifest/store.
var (
	loadVersions      = versions.Load
	openTemplateStore = newTemplateStore
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usageText = `ploykit — site factory generator

Usage:
  ploykit new-site <dir> [--brief <site.yaml>] [--local] [--module <name>] [--repo <path>]
  ploykit site upgrade [--dir <path>] [--check]
  ploykit version

Commands:
  new-site      Instantiate templates/site into <dir>: render site.yaml into
                generated files, write .ploykit-template.json, pin versions.
  site upgrade  Upgrade a generated site to the current template version
                (three-way template files, answers merge + re-render, drift
                backups, answers schema migrations).
  version       Print "ploykit <appVersion> template <templateVersion>".

Flags:
  --brief <file>   site.yaml answers for new-site (default: template site.yaml)
  --local          development mode: @ploykit/* deps become file:<repo>/packages/*
                   and go.mod keeps a replace to <repo>; default pins published
                   versions from versions.json
  --module <path>  Go module path (default derived from site name, e.g. "MySite" -> mysite)
  --repo <path>    ploykit checkout root for --local (default: nearest go.mod with
                   module github.com/haozing/ploykit above the working directory)
  --dir <path>     generated site directory for 'site upgrade' (default: .)
  --check          report pending upgrade actions/conflicts without writing files

Ownership (recorded in .ploykit-template.json):
  answers   site.yaml, internal/site/site.go, web/src/lib/site-config.ts,
            web/src/routes-table.tsx — regenerated from answers; local edits are
            backed up to <file>.ploykit-local and overwritten.
  site      web/src/theme.css, web/src/pages/**, web/src/templates/** — never
            touched by upgrade.
  template  everything else — updated when unmodified; local edits conflicting
            with a template change are kept and the new version is written to
            <file>.ploykit-new.

Exit codes:
  0  success (and --check: up to date)
  1  runtime error
  2  usage error
  3  --check found pending updates or conflicts
`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usageText)
		return exitOK
	case "version":
		if len(args) > 1 {
			if args[1] == "-h" || args[1] == "--help" {
				fmt.Fprintln(stdout, "usage: ploykit version")
				return exitOK
			}
			fmt.Fprintf(stderr, "ploykit: version takes no arguments\n")
			return exitUsage
		}
		man, err := loadVersions()
		if err != nil {
			fmt.Fprintf(stderr, "ploykit: %v\n", err)
			return exitError
		}
		fmt.Fprintf(stdout, "ploykit %s template %s\n", appVersion(), man.Template)
		return exitOK
	case "new-site":
		return runNewSite(args[1:], stdout, stderr)
	case "site":
		return runSite(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "ploykit: unknown command %q\n\n%s", args[0], usageText)
		return exitUsage
	}
}

func appVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
			return v
		}
	}
	return "dev"
}

type newSiteFlags struct {
	dir    string
	brief  string
	local  bool
	module string
	repo   string
	help   bool
}

func runNewSite(args []string, stdout, stderr io.Writer) int {
	f, err := parseNewSiteFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit new-site: %v\n\nusage: ploykit new-site <dir> [--brief <site.yaml>] [--local] [--module <name>] [--repo <path>]\n", err)
		return exitUsage
	}
	if f.help {
		fmt.Fprintln(stdout, "usage: ploykit new-site <dir> [--brief <site.yaml>] [--local] [--module <name>] [--repo <path>]")
		return exitOK
	}
	if f.dir == "" {
		fmt.Fprintf(stderr, "ploykit new-site: target directory is required\n\nusage: ploykit new-site <dir> [--brief <site.yaml>] [--local] [--module <name>] [--repo <path>]\n")
		return exitUsage
	}
	man, err := loadVersions()
	if err != nil {
		fmt.Fprintf(stderr, "ploykit: %v\n", err)
		return exitError
	}
	var brief []byte
	if f.brief != "" {
		brief, err = os.ReadFile(f.brief)
		if err != nil {
			fmt.Fprintf(stderr, "ploykit new-site: read brief %s: %v\n", f.brief, err)
			return exitError
		}
	}
	var repoRoot string
	if f.local {
		repoRoot, err = resolveFrameworkRoot(f.repo)
		if err != nil {
			fmt.Fprintf(stderr, "ploykit new-site: %v\n", err)
			return exitError
		}
	} else if f.repo != "" {
		fmt.Fprintf(stderr, "ploykit new-site: --repo is only used with --local\n")
		return exitUsage
	}
	res, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             f.dir,
		Template:        templates.SiteFS(),
		TemplateVersion: man.Template,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Brief:           brief,
		Local:           f.local,
		RepoRoot:        repoRoot,
		Module:          f.module,
		GeneratedFrom:   "ploykit " + man.GoModule,
	})
	if err != nil {
		fmt.Fprintf(stderr, "ploykit new-site: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "Created site %q in %s (%d files, template %s, module %s)\n", res.SiteName, res.Dir, res.FileCount, res.Version, res.Module)
	fmt.Fprintln(stdout, "Next steps:")
	fmt.Fprintf(stdout, "  cd %s\n", res.Dir)
	fmt.Fprintf(stdout, "  ./scripts/site-up.sh --domain %s --email admin@%s\n", res.Manifest.Answers.Domain, res.Manifest.Answers.Domain)
	fmt.Fprintln(stdout, "  (or build with `make build` and bootstrap with `./app admin create --email <email> --password-stdin --admin`)")
	return exitOK
}

func parseNewSiteFlags(args []string) (newSiteFlags, error) {
	var f newSiteFlags
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			f.help = true
			return f, nil
		}
		if strings.HasPrefix(arg, "--") {
			name, val, hasEq := splitFlag(arg)
			nextValue := func() (string, error) {
				if hasEq {
					return val, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("flag %s requires a value", name)
				}
				i++
				return args[i], nil
			}
			switch name {
			case "--local":
				if hasEq {
					return f, fmt.Errorf("flag --local does not take a value")
				}
				f.local = true
			case "--brief":
				v, err := nextValue()
				if err != nil {
					return f, err
				}
				f.brief = v
			case "--module":
				v, err := nextValue()
				if err != nil {
					return f, err
				}
				f.module = v
			case "--repo":
				v, err := nextValue()
				if err != nil {
					return f, err
				}
				f.repo = v
			default:
				return f, fmt.Errorf("unknown flag %s", name)
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			return f, fmt.Errorf("unknown flag %s", arg)
		}
		if f.dir != "" {
			return f, fmt.Errorf("unexpected argument %q (target directory already set to %q)", arg, f.dir)
		}
		f.dir = arg
	}
	return f, nil
}

func splitFlag(arg string) (name, value string, hasEq bool) {
	if idx := strings.IndexByte(arg, '='); idx >= 0 {
		return arg[:idx], arg[idx+1:], true
	}
	return arg, "", false
}

func runSite(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "ploykit site: missing subcommand (expected: upgrade)\n\nusage: ploykit site upgrade [--dir <path>] [--check]\n")
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, "usage: ploykit site upgrade [--dir <path>] [--check]")
		return exitOK
	case "upgrade":
		return runSiteUpgrade(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "ploykit site: unknown subcommand %q (expected: upgrade)\n", args[0])
		return exitUsage
	}
}

func runSiteUpgrade(args []string, stdout, stderr io.Writer) int {
	dir := "."
	check := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			fmt.Fprintln(stdout, "usage: ploykit site upgrade [--dir <path>] [--check]")
			return exitOK
		}
		if !strings.HasPrefix(arg, "--") {
			fmt.Fprintf(stderr, "ploykit site upgrade: unexpected argument %q\n      usage: ploykit site upgrade [--dir <path>] [--check]\n", arg)
			return exitUsage
		}
		name, val, hasEq := splitFlag(arg)
		switch name {
		case "--dir":
			if hasEq {
				dir = val
			} else {
				if i+1 >= len(args) {
					fmt.Fprintf(stderr, "ploykit site upgrade: flag --dir requires a value\n")
					return exitUsage
				}
				i++
				dir = args[i]
			}
		case "--check":
			if hasEq {
				fmt.Fprintf(stderr, "ploykit site upgrade: flag --check does not take a value\n")
				return exitUsage
			}
			check = true
		default:
			fmt.Fprintf(stderr, "ploykit site upgrade: unknown flag %s\n      usage: ploykit site upgrade [--dir <path>] [--check]\n", name)
			return exitUsage
		}
	}
	if dir == "" {
		fmt.Fprintf(stderr, "ploykit site upgrade: --dir must not be empty\n")
		return exitUsage
	}
	man, err := loadVersions()
	if err != nil {
		fmt.Fprintf(stderr, "ploykit: %v\n", err)
		return exitError
	}
	store, err := openTemplateStore(man.Template)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site upgrade: %v\n", err)
		return exitError
	}
	res, err := upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       man.Template,
		LoadTemplate:         store.Load,
		HistoryVersions:      store.Versions(),
		Check:                check,
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
	})
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site upgrade: %v\n", err)
		return exitError
	}
	upgrade.FormatReport(stdout, res, check)
	if check && res.Pending() {
		return exitPending
	}
	return exitOK
}

func resolveFrameworkRoot(explicit string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", fmt.Errorf("resolve --repo %s: %w", explicit, err)
		}
		if err := checkFrameworkRoot(abs); err != nil {
			return "", fmt.Errorf("--repo %s: %w", explicit, err)
		}
		return abs, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	dir := cwd
	for {
		if err := checkFrameworkRoot(dir); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("could not locate the ploykit checkout (go.mod with module github.com/haozing/ploykit) above %s; pass --repo <path>", cwd)
}

func checkFrameworkRoot(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" && fields[1] == "github.com/haozing/ploykit" {
			return nil
		}
	}
	return fmt.Errorf("%s is not the ploykit module root", dir)
}
