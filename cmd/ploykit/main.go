// Command ploykit generates ploykit sites from templates/site and upgrades
// existing generated sites across template versions.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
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
	// fleetRunCmd is the deploy-command hook for `ploykit fleet upgrade`
	// (tests replace it; nil uses fleet.DefaultRunCmd).
	fleetRunCmd func(ctx context.Context, dir, name string, args ...string) error
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usageText = `ploykit — site factory generator

Usage:
  ploykit init <dir> [--brief <site.yaml>] [--module <name>]
  ploykit new-site <dir> [--brief <site.yaml>] [--local] [--module <name>] [--repo <path>]
  ploykit site render [--dir <path>] [--check]
  ploykit site upgrade [--dir <path>] [--check]
  ploykit fleet status [--config <fleet.yaml>] [--json]
  ploykit fleet upgrade [--config <fleet.yaml>] [--site <name>]... [--check] [--no-deploy] [--diff]
  ploykit version

Commands:
  init          Initialize a new project from templates/site (alias of new-site).
                By default it pins the published @ploykit/* npm versions from
                versions.json, so published frontend packages are not changed.
  new-site      Instantiate templates/site into <dir>: render site.yaml into
                generated files, write .ploykit-template.json, pin versions.
  site render   Re-render the answers-owned generated files from the current
                site.yaml at the recorded template version (use after editing
                site.yaml; drift backups + manifest update, no version change).
  site upgrade  Upgrade a generated site to the current template version
                (three-way template files, answers merge + re-render, drift
                backups, answers schema migrations). Same-version runs also
                re-render when site.yaml changed.
  fleet status  Probe each site's /healthz and /readyz, compare its recorded
                template version with the target, and report pending upgrades
                and conflicts.
  fleet upgrade Upgrade every configured site (or --site selections), print a
                unified diff, and deploy unless --no-deploy/conflicts.
  version       Print "ploykit <appVersion> template <templateVersion>".

Flags:
  --brief <file>   site.yaml answers for new-site (default: template site.yaml)
  --local          development mode: @ploykit/* deps become file:<repo>/packages/*
                   and go.mod keeps a replace to <repo>; default pins published
                   versions from versions.json
  --module <path>  Go module path (default derived from site name, e.g. "MySite" -> mysite)
  --repo <path>    ploykit checkout root for --local (default: nearest go.mod with
                   module github.com/haozing/ploykit above the working directory)
  --dir <path>     generated site directory for 'site render' / 'site upgrade' (default: .)
  --check          report pending render/upgrade actions/conflicts without writing files
                   (or pending fleet upgrades for 'fleet upgrade --check')
  --config <file>  fleet.yaml path for fleet commands (default: fleet.yaml)
  --json           machine-readable output for 'fleet status'
  --site <name>    limit 'fleet upgrade' to a site (repeatable; config order)
  --no-deploy      'fleet upgrade': apply the upgrade but skip the deploy command
  --diff           'fleet upgrade --check': print unified diffs of planned file
                   changes (applying an upgrade always prints its diff)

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
  0  success (and --check: up to date; fleet status: all sites healthy)
  1  runtime error (or fleet: unhealthy site, conflict, deploy failure)
  2  usage error
  3  --check found pending updates or conflicts, or applying 'site upgrade'
     left unresolved conflicts (see .ploykit-new files)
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
	case "init", "new-site":
		return runNewSite(args[1:], stdout, stderr)
	case "site":
		return runSite(args[1:], stdout, stderr)
	case "fleet":
		return runFleet(args[1:], stdout, stderr)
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
	fmt.Fprintf(stdout, "  ./scripts/site-up.sh --domain %s --email admin@example.com\n", res.Manifest.Answers.Domain)
	fmt.Fprintln(stdout, "  (or build with `make build` and bootstrap with `./app admin ensure --email <email> --password-stdin`)")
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
		fmt.Fprintf(stderr, "ploykit site: missing subcommand (expected: render, upgrade)\n\nusage: ploykit site render [--dir <path>] [--check]\n       ploykit site upgrade [--dir <path>] [--check]\n")
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, "usage: ploykit site render [--dir <path>] [--check]\n       ploykit site upgrade [--dir <path>] [--check]")
		return exitOK
	case "render":
		return runSiteRender(args[1:], stdout, stderr)
	case "upgrade":
		return runSiteUpgrade(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "ploykit site: unknown subcommand %q (expected: render, upgrade)\n", args[0])
		return exitUsage
	}
}

type siteFlags struct {
	dir   string
	check bool
	help  bool
}

func parseSiteFlags(args []string) (siteFlags, error) {
	f := siteFlags{dir: "."}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			f.help = true
			return f, nil
		}
		if !strings.HasPrefix(arg, "--") {
			return f, fmt.Errorf("unexpected argument %q", arg)
		}
		name, val, hasEq := splitFlag(arg)
		switch name {
		case "--dir":
			if hasEq {
				f.dir = val
			} else {
				if i+1 >= len(args) {
					return f, fmt.Errorf("flag --dir requires a value")
				}
				i++
				f.dir = args[i]
			}
		case "--check":
			if hasEq {
				return f, fmt.Errorf("flag --check does not take a value")
			}
			f.check = true
		default:
			return f, fmt.Errorf("unknown flag %s", name)
		}
	}
	if f.dir == "" {
		return f, fmt.Errorf("--dir must not be empty")
	}
	return f, nil
}

func runSiteUpgrade(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: ploykit site upgrade [--dir <path>] [--check]"
	f, err := parseSiteFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site upgrade: %v\n      %s\n", err, usage)
		return exitUsage
	}
	if f.help {
		fmt.Fprintln(stdout, usage)
		return exitOK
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
		Dir:                  f.dir,
		CurrentVersion:       man.Template,
		LoadTemplate:         store.Load,
		HistoryVersions:      store.Versions(),
		Check:                f.check,
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
	})
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site upgrade: %v\n", err)
		return exitError
	}
	upgrade.FormatReport(stdout, res, f.check)
	if res.Count(upgrade.ActionConflict) > 0 {
		return exitPending
	}
	if f.check && res.Pending() {
		return exitPending
	}
	return exitOK
}

func runSiteRender(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: ploykit site render [--dir <path>] [--check]"
	f, err := parseSiteFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site render: %v\n      %s\n", err, usage)
		return exitUsage
	}
	if f.help {
		fmt.Fprintln(stdout, usage)
		return exitOK
	}
	man, err := loadVersions()
	if err != nil {
		fmt.Fprintf(stderr, "ploykit: %v\n", err)
		return exitError
	}
	store, err := openTemplateStore(man.Template)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site render: %v\n", err)
		return exitError
	}
	res, err := upgrade.Render(upgrade.Options{
		Dir:                  f.dir,
		CurrentVersion:       man.Template,
		LoadTemplate:         store.Load,
		HistoryVersions:      store.Versions(),
		Check:                f.check,
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
	})
	if err != nil {
		fmt.Fprintf(stderr, "ploykit site render: %v\n", err)
		return exitError
	}
	upgrade.FormatRenderReport(stdout, res, f.check)
	if f.check && res.Pending() {
		return exitPending
	}
	return exitOK
}

const fleetUsage = `usage: ploykit fleet status [--config <fleet.yaml>] [--json]
       ploykit fleet upgrade [--config <fleet.yaml>] [--site <name>]... [--check] [--no-deploy] [--diff]

Commands:
  status   Probe each site's /healthz and /readyz, compare its recorded
           template version with the target, and report pending upgrades and
           conflicts. Exit 0 when every site is healthy, 1 otherwise.
  upgrade  Run the site upgrade on each selected site (default: all sites in
           config order), print a unified diff, and deploy unless --no-deploy
           or the site has conflicts. Exit 0 when all succeed, 1 on any error,
           conflict, or deploy failure; --check exits 3 when updates are
           pending/conflicting and 0 when everything is up to date.

Flags:
  --config <file>  fleet.yaml path (default: fleet.yaml)
  --json           machine-readable status output
  --site <name>    limit upgrade to this site (repeatable)
  --check          no writes, no deploy; report pending updates/conflicts
  --diff           with --check, print unified diffs of planned file changes
  --no-deploy      apply upgrades but skip the deploy command

Default deploy command (run in the site directory):
  docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait
Site-level deploy_cmd overrides it (run via sh -c).
`

func runFleet(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "ploykit fleet: missing subcommand (expected: status, upgrade)\n\n%s", fleetUsage)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, fleetUsage)
		return exitOK
	case "status":
		return runFleetStatus(args[1:], stdout, stderr)
	case "upgrade":
		return runFleetUpgrade(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "ploykit fleet: unknown subcommand %q (expected: status, upgrade)\n", args[0])
		return exitUsage
	}
}

type fleetStatusFlags struct {
	config string
	json   bool
	help   bool
}

func parseFleetStatusFlags(args []string) (fleetStatusFlags, error) {
	f := fleetStatusFlags{config: "fleet.yaml"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			f.help = true
			return f, nil
		}
		if !strings.HasPrefix(arg, "--") {
			return f, fmt.Errorf("unexpected argument %q", arg)
		}
		name, val, hasEq := splitFlag(arg)
		switch name {
		case "--config":
			if hasEq {
				if val == "" {
					return f, fmt.Errorf("--config must not be empty")
				}
				f.config = val
				continue
			}
			if i+1 >= len(args) {
				return f, fmt.Errorf("flag --config requires a value")
			}
			i++
			if args[i] == "" {
				return f, fmt.Errorf("--config must not be empty")
			}
			f.config = args[i]
		case "--json":
			if hasEq {
				return f, fmt.Errorf("flag --json does not take a value")
			}
			f.json = true
		default:
			return f, fmt.Errorf("unknown flag %s", name)
		}
	}
	return f, nil
}

func runFleetStatus(args []string, stdout, stderr io.Writer) int {
	f, err := parseFleetStatusFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit fleet status: %v\n\nusage: ploykit fleet status [--config <fleet.yaml>] [--json]\n", err)
		return exitUsage
	}
	if f.help {
		fmt.Fprintln(stdout, "usage: ploykit fleet status [--config <fleet.yaml>] [--json]")
		return exitOK
	}
	cfg, err := fleet.LoadConfig(f.config)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit fleet status: %v\n", err)
		return exitError
	}
	opts, err := newFleetOptions(stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit: %v\n", err)
		return exitError
	}
	rep := fleet.Status(context.Background(), cfg, opts)
	if f.json {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "ploykit fleet status: encode json: %v\n", err)
			return exitError
		}
		data = append(data, '\n')
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "ploykit fleet status: write output: %v\n", err)
			return exitError
		}
	} else {
		fleet.FormatStatus(stdout, rep)
	}
	if !rep.AllHealthy() {
		return exitError
	}
	return exitOK
}

type fleetUpgradeFlags struct {
	config   string
	sites    []string
	check    bool
	noDeploy bool
	diff     bool
	help     bool
}

func parseFleetUpgradeFlags(args []string) (fleetUpgradeFlags, error) {
	f := fleetUpgradeFlags{config: "fleet.yaml"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			f.help = true
			return f, nil
		}
		if !strings.HasPrefix(arg, "--") {
			return f, fmt.Errorf("unexpected argument %q", arg)
		}
		name, val, hasEq := splitFlag(arg)
		switch name {
		case "--config":
			if hasEq {
				if val == "" {
					return f, fmt.Errorf("--config must not be empty")
				}
				f.config = val
				continue
			}
			if i+1 >= len(args) {
				return f, fmt.Errorf("flag --config requires a value")
			}
			i++
			if args[i] == "" {
				return f, fmt.Errorf("--config must not be empty")
			}
			f.config = args[i]
		case "--site":
			var v string
			if hasEq {
				v = val
			} else {
				if i+1 >= len(args) {
					return f, fmt.Errorf("flag --site requires a value")
				}
				i++
				v = args[i]
			}
			v = strings.TrimSpace(v)
			if v == "" {
				return f, fmt.Errorf("--site must not be empty")
			}
			f.sites = append(f.sites, v)
		case "--check":
			if hasEq {
				return f, fmt.Errorf("flag --check does not take a value")
			}
			f.check = true
		case "--no-deploy":
			if hasEq {
				return f, fmt.Errorf("flag --no-deploy does not take a value")
			}
			f.noDeploy = true
		case "--diff":
			if hasEq {
				return f, fmt.Errorf("flag --diff does not take a value")
			}
			f.diff = true
		default:
			return f, fmt.Errorf("unknown flag %s", name)
		}
	}
	return f, nil
}

func runFleetUpgrade(args []string, stdout, stderr io.Writer) int {
	f, err := parseFleetUpgradeFlags(args)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit fleet upgrade: %v\n\nusage: ploykit fleet upgrade [--config <fleet.yaml>] [--site <name>]... [--check] [--no-deploy] [--diff]\n", err)
		return exitUsage
	}
	if f.help {
		fmt.Fprintln(stdout, "usage: ploykit fleet upgrade [--config <fleet.yaml>] [--site <name>]... [--check] [--no-deploy] [--diff]")
		return exitOK
	}
	cfg, err := fleet.LoadConfig(f.config)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit fleet upgrade: %v\n", err)
		return exitError
	}
	selected, err := fleet.SelectSites(cfg, f.sites)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit fleet upgrade: %v\n\nusage: ploykit fleet upgrade [--config <fleet.yaml>] [--site <name>]... [--check] [--no-deploy] [--diff]\n", err)
		return exitUsage
	}
	opts, err := newFleetOptions(stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "ploykit: %v\n", err)
		return exitError
	}
	rep := fleet.Upgrade(context.Background(), selected, opts, fleet.UpgradeOptions{
		Check:    f.check,
		NoDeploy: f.noDeploy,
		Diff:     f.diff,
	})
	if f.check {
		if rep.HasErrors() {
			return exitError
		}
		if rep.AnyPending() {
			return exitPending
		}
		return exitOK
	}
	if rep.Failed() {
		return exitError
	}
	return exitOK
}

func newFleetOptions(stdout, stderr io.Writer) (fleet.Options, error) {
	man, err := loadVersions()
	if err != nil {
		return fleet.Options{}, err
	}
	store, err := openTemplateStore(man.Template)
	if err != nil {
		return fleet.Options{}, err
	}
	return fleet.Options{
		CurrentVersion:       man.Template,
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
		LoadTemplate:         store.Load,
		HistoryVersions:      store.Versions(),
		Stdout:               stdout,
		Stderr:               stderr,
		RunCmd:               fleetRunCmd,
	}, nil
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
