package fleet

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
)

// Per-site upgrade result statuses.
const (
	SiteStatusUpToDate     = "up-to-date"
	SiteStatusPending      = "pending" // --check only
	SiteStatusUpgraded     = "upgraded"
	SiteStatusConflict     = "conflict"
	SiteStatusDeployFailed = "deploy-failed"
	SiteStatusError        = "error"
)

// UpgradeOptions controls a batched fleet upgrade run.
type UpgradeOptions struct {
	// Check performs no writes and no deploys; it only reports pending
	// upgrades/conflicts (and diffs when Diff is set).
	Check bool
	// NoDeploy applies upgrades but skips the deploy command.
	NoDeploy bool
	// Diff prints unified diffs in Check mode. Applying upgrades always prints
	// the planned unified diff before writing.
	Diff bool
}

// SiteUpgradeResult is the outcome for one site.
type SiteUpgradeResult struct {
	Name        string
	Dir         string
	Status      string
	FromVersion string
	ToVersion   string
	Pending     bool
	Conflicts   int
	Deployed    bool
	Error       string
	Actions     []upgrade.Action
	Diff        string
}

// UpgradeReport is the outcome of Upgrade across all selected sites.
type UpgradeReport struct {
	Sites []SiteUpgradeResult
}

// HasErrors reports whether any site failed before/while planning the upgrade
// (as opposed to having pending updates in --check mode, or conflicts).
func (r UpgradeReport) HasErrors() bool {
	for _, s := range r.Sites {
		if s.Status == SiteStatusError {
			return true
		}
	}
	return false
}

// AnyPending reports whether any site has pending upgrade actions (including
// conflicts), used by --check exit codes.
func (r UpgradeReport) AnyPending() bool {
	for _, s := range r.Sites {
		if s.Pending {
			return true
		}
	}
	return false
}

// Failed reports whether an applying run failed for any site: an error, a
// conflict (deploy skipped pending manual merge), or a deploy failure.
func (r UpgradeReport) Failed() bool {
	for _, s := range r.Sites {
		switch s.Status {
		case SiteStatusError, SiteStatusConflict, SiteStatusDeployFailed:
			return true
		}
	}
	return false
}

// Upgrade runs the template upgrade per site in order:
//
//  1. Run the upgrade engine in read-only check mode to plan.
//  2. If up to date: report and skip deploy.
//  3. If pending and Check: report plan + (optionally) unified diff; no writes.
//  4. Otherwise: print the planned unified diff, apply the upgrade, report
//     conflicts/actions, and (unless NoDeploy or conflicts) run the deploy
//     command in the site directory.
//
// Sites with conflicts apply the upgrade report/sidecars but skip deploy and
// are counted as failed so the caller exits non-zero; remaining sites still
// run. Deploy failures also fail only that site and continue with the rest.
func Upgrade(ctx context.Context, sites []SiteConfig, opts Options, uopt UpgradeOptions) UpgradeReport {
	rep := UpgradeReport{Sites: make([]SiteUpgradeResult, 0, len(sites))}
	w := opts.stdout()
	ew := opts.stderr()
	runCmd := opts.RunCmd
	if runCmd == nil {
		runCmd = DefaultRunCmd
	}
	for _, site := range sites {
		res := SiteUpgradeResult{
			Name:      site.Name,
			Dir:       site.Dir,
			ToVersion: opts.CurrentVersion,
		}
		if site.Dir == "" {
			res.Status = SiteStatusError
			res.Error = "site has no dir configured (fleet upgrade requires dir)"
			fmt.Fprintf(ew, "site %s: %s\n", site.Name, res.Error)
			rep.Sites = append(rep.Sites, res)
			continue
		}

		checkRes, err := upgrade.Run(upgradeOptions(site.Dir, true, opts))
		if err != nil {
			res.Status = SiteStatusError
			res.Error = fmt.Sprintf("upgrade check: %v", err)
			fmt.Fprintf(ew, "site %s: %s\n", site.Name, res.Error)
			rep.Sites = append(rep.Sites, res)
			continue
		}
		res.FromVersion = checkRes.FromVersion
		res.ToVersion = checkRes.ToVersion
		if checkRes.UpToDate {
			res.Status = SiteStatusUpToDate
			fmt.Fprintf(w, "site %s: up to date (template %s)\n", site.Name, opts.CurrentVersion)
			rep.Sites = append(rep.Sites, res)
			continue
		}

		diff := DiffPlan(checkRes.Plan)
		res.Diff = diff
		res.Pending = true
		res.Conflicts = checkRes.Count(upgrade.ActionConflict)
		res.Actions = checkRes.Actions

		if uopt.Check {
			res.Status = SiteStatusPending
			fmt.Fprintf(w, "== site %s: upgrade check (no files written) ==\n", site.Name)
			upgrade.FormatReport(w, checkRes, true)
			if uopt.Diff && diff != "" {
				fmt.Fprint(w, diff)
			}
			rep.Sites = append(rep.Sites, res)
			continue
		}

		fmt.Fprintf(w, "== site %s: upgrading template %s -> %s ==\n", site.Name, checkRes.FromVersion, checkRes.ToVersion)
		// Applying an upgrade always prints the planned diff (the --diff flag
		// additionally enables the diff in --check mode).
		if diff != "" {
			fmt.Fprint(w, diff)
		}

		applyRes, err := upgrade.Run(upgradeOptions(site.Dir, false, opts))
		if err != nil {
			res.Status = SiteStatusError
			res.Error = fmt.Sprintf("upgrade: %v", err)
			fmt.Fprintf(ew, "site %s: %s\n", site.Name, res.Error)
			rep.Sites = append(rep.Sites, res)
			continue
		}
		res.Pending = false
		res.Actions = applyRes.Actions
		res.FromVersion = applyRes.FromVersion
		res.ToVersion = applyRes.ToVersion
		res.Conflicts = applyRes.Count(upgrade.ActionConflict)
		upgrade.FormatReport(w, applyRes, false)
		if res.Conflicts > 0 {
			res.Status = SiteStatusConflict
			res.Error = fmt.Sprintf("%d conflict(s) require manual merge (see .ploykit-new); deploy skipped", res.Conflicts)
			fmt.Fprintf(ew, "site %s: %s\n", site.Name, res.Error)
			rep.Sites = append(rep.Sites, res)
			continue
		}
		if uopt.NoDeploy {
			res.Status = SiteStatusUpgraded
			fmt.Fprintf(w, "site %s: deploy skipped (--no-deploy)\n", site.Name)
			rep.Sites = append(rep.Sites, res)
			continue
		}
		name, args, display := deployCommand(site)
		fmt.Fprintf(w, "site %s: deploying: %s\n", site.Name, display)
		if err := runCmd(ctx, site.Dir, name, args...); err != nil {
			res.Status = SiteStatusDeployFailed
			res.Error = fmt.Sprintf("deploy: %v", err)
			fmt.Fprintf(ew, "site %s: deploy failed: %v\n", site.Name, err)
			rep.Sites = append(rep.Sites, res)
			continue
		}
		res.Status = SiteStatusUpgraded
		res.Deployed = true
		fmt.Fprintf(w, "site %s: deployed\n", site.Name)
		rep.Sites = append(rep.Sites, res)
	}
	printUpgradeSummary(w, rep, uopt)
	return rep
}

var defaultDeployArgs = []string{
	"compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env",
	"up", "-d", "--build", "--wait",
}

// deployCommand returns the command to run in the site directory: the
// per-site deploy_cmd through `sh -c` when set, otherwise the default compose
// command.
func deployCommand(site SiteConfig) (name string, args []string, display string) {
	if site.DeployCmd != "" {
		return "sh", []string{"-c", site.DeployCmd}, "sh -c " + strconv.Quote(site.DeployCmd)
	}
	args = append([]string(nil), defaultDeployArgs...)
	return "docker", args, "docker " + strings.Join(args, " ")
}

func printUpgradeSummary(w io.Writer, rep UpgradeReport, uopt UpgradeOptions) {
	if len(rep.Sites) == 0 {
		fmt.Fprintln(w, "fleet upgrade: no sites selected")
		return
	}
	if uopt.Check {
		upToDate, pending, errs, conflicts := 0, 0, 0, 0
		for _, s := range rep.Sites {
			switch s.Status {
			case SiteStatusUpToDate:
				upToDate++
			case SiteStatusPending:
				pending++
				conflicts += s.Conflicts
			case SiteStatusError:
				errs++
			}
		}
		fmt.Fprintf(w, "fleet upgrade --check summary: %d site(s): %d pending, %d up to date, %d error(s)\n",
			len(rep.Sites), pending, upToDate, errs)
		if conflicts > 0 {
			fmt.Fprintf(w, "conflicts: %d (manual merge required before deploying)\n", conflicts)
		}
	} else {
		upToDate, upgraded, deployed, conflicts, errs, deployFailed := 0, 0, 0, 0, 0, 0
		for _, s := range rep.Sites {
			switch s.Status {
			case SiteStatusUpToDate:
				upToDate++
			case SiteStatusUpgraded:
				upgraded++
				if s.Deployed {
					deployed++
				}
			case SiteStatusConflict:
				conflicts++
			case SiteStatusError:
				errs++
			case SiteStatusDeployFailed:
				deployFailed++
			}
		}
		fmt.Fprintf(w, "fleet upgrade summary: %d site(s): %d upgraded (%d deployed), %d up to date, %d conflict(s), %d error(s), %d deploy failure(s)\n",
			len(rep.Sites), upgraded, deployed, upToDate, conflicts, errs, deployFailed)
	}
	for _, s := range rep.Sites {
		fmt.Fprintf(w, "  %s: %s\n", s.Name, describeSiteResult(s))
	}
}

func describeSiteResult(s SiteUpgradeResult) string {
	switch s.Status {
	case SiteStatusUpToDate:
		return fmt.Sprintf("up to date (template %s)", s.ToVersion)
	case SiteStatusPending:
		msg := fmt.Sprintf("pending %s -> %s", s.FromVersion, s.ToVersion)
		if s.Conflicts > 0 {
			msg += fmt.Sprintf(" (%d conflict(s))", s.Conflicts)
		}
		return msg
	case SiteStatusUpgraded:
		if s.Deployed {
			return fmt.Sprintf("upgraded %s -> %s (deployed)", s.FromVersion, s.ToVersion)
		}
		return fmt.Sprintf("upgraded %s -> %s (deploy skipped)", s.FromVersion, s.ToVersion)
	case SiteStatusConflict:
		return fmt.Sprintf("conflict %s -> %s: %s", s.FromVersion, s.ToVersion, s.Error)
	case SiteStatusDeployFailed:
		return fmt.Sprintf("deploy failed %s -> %s: %s", s.FromVersion, s.ToVersion, s.Error)
	case SiteStatusError:
		return fmt.Sprintf("error: %s", s.Error)
	default:
		return s.Status
	}
}
