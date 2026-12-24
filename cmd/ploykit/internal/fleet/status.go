package fleet

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
)

// ProbeResult is the outcome of one HTTP health probe.
type ProbeResult struct {
	OK      bool   `json:"ok"`
	Status  int    `json:"status,omitempty"`
	URL     string `json:"url,omitempty"`
	Error   string `json:"error,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

// SiteStatus is the fleet status of one configured site.
type SiteStatus struct {
	Name            string      `json:"name"`
	Dir             string      `json:"dir"`
	URL             string      `json:"url"`
	Health          ProbeResult `json:"health"`
	Readyz          ProbeResult `json:"readyz"`
	TemplateVersion string      `json:"template_version"`
	TargetVersion   string      `json:"target_version"`
	Outdated        bool        `json:"outdated"`
	Pending         bool        `json:"pending"`
	Conflicts       int         `json:"conflicts"`
	Error           string      `json:"error,omitempty"`
	Healthy         bool        `json:"healthy"`
}

// StatusReport is the machine-readable output of `ploykit fleet status --json`.
type StatusReport struct {
	Sites []SiteStatus `json:"sites"`
}

// AllHealthy reports whether every site is healthy.
func (r StatusReport) AllHealthy() bool {
	for _, s := range r.Sites {
		if !s.Healthy {
			return false
		}
	}
	return true
}

// Status gathers health probes and template-version/upgrade-check state for
// every configured site. It never writes to site directories.
//
// Healthy is defined as:
//   - every configured probe (/healthz and /readyz when url is set) returns
//     2xx; and
//   - when dir is set, .ploykit-template.json is readable, the read-only
//     upgrade check succeeds, and no unresolved conflicts/pending merges are
//     reported by it.
//
// A pending upgrade alone (without conflicts) does not make a site unhealthy;
// it is reported in Pending. Unresolved conflicts (including pending_merges
// left by a conflict upgrade) set Conflicts and make the site unhealthy so
// fleet status/deploy gates cannot report a conflicted site as green.
func Status(ctx context.Context, cfg Config, opts Options) StatusReport {
	rep := StatusReport{Sites: make([]SiteStatus, 0, len(cfg.Sites))}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: opts.probeTimeout()}
	}
	for _, site := range cfg.Sites {
		st := SiteStatus{
			Name:          site.Name,
			Dir:           site.Dir,
			URL:           site.URL,
			TargetVersion: opts.CurrentVersion,
		}
		healthy := true
		if site.URL == "" {
			st.Health = ProbeResult{OK: true, Skipped: true}
			st.Readyz = ProbeResult{OK: true, Skipped: true}
		} else {
			st.Health = probe(ctx, client, site.URL, "/healthz", opts.probeTimeout())
			st.Readyz = probe(ctx, client, site.URL, "/readyz", opts.probeTimeout())
			if !st.Health.OK || !st.Readyz.OK {
				healthy = false
			}
		}
		if site.Dir != "" {
			m, err := sitegen.ReadManifest(site.Dir)
			if err != nil {
				st.Error = fmt.Sprintf("template manifest: %v", err)
				healthy = false
			} else {
				st.TemplateVersion = m.Version
				st.Outdated = m.Version != opts.CurrentVersion
				res, err := upgrade.Run(upgradeOptions(site.Dir, true, opts))
				if err != nil {
					st.Error = fmt.Sprintf("upgrade check: %v", err)
					healthy = false
				} else {
					st.Pending = res.Pending()
					st.Conflicts = res.Count(upgrade.ActionConflict)
					if st.Conflicts > 0 {
						healthy = false
					}
				}
			}
		}
		st.Healthy = healthy
		rep.Sites = append(rep.Sites, st)
	}
	return rep
}

func probe(ctx context.Context, client *http.Client, baseURL, path string, timeout time.Duration) ProbeResult {
	probeURL := strings.TrimRight(baseURL, "/") + path
	res := ProbeResult{URL: probeURL}
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	resp, err := client.Do(req)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32*1024))
	res.Status = resp.StatusCode
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
	if !res.OK {
		res.Error = fmt.Sprintf("HTTP status %d", resp.StatusCode)
	}
	return res
}

// FormatStatus writes the human-readable status table to w.
func FormatStatus(w io.Writer, rep StatusReport) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tHEALTH\tREADYZ\tTEMPLATE\tTARGET\tPENDING\tCONFLICTS\tHEALTHY")
	for _, s := range rep.Sites {
		template := s.TemplateVersion
		if template == "" {
			template = "-"
		}
		target := s.TargetVersion
		if target == "" {
			target = "-"
		}
		pending, conflicts := "n/a", "-"
		if s.Dir != "" {
			if s.Error != "" {
				pending, conflicts = "error", "-"
			} else {
				pending = boolText(s.Pending)
				conflicts = strconv.Itoa(s.Conflicts)
			}
		}
		healthy := "no"
		if s.Healthy {
			healthy = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			s.Name, probeText(s.Health), probeText(s.Readyz), template, target, pending, conflicts, healthy)
	}
	_ = tw.Flush()
	for _, s := range rep.Sites {
		if s.Health.Error != "" {
			fmt.Fprintf(w, "  %s healthz (%s): %s\n", s.Name, s.Health.URL, s.Health.Error)
		}
		if s.Readyz.Error != "" {
			fmt.Fprintf(w, "  %s readyz (%s): %s\n", s.Name, s.Readyz.URL, s.Readyz.Error)
		}
		if s.Error != "" {
			fmt.Fprintf(w, "  %s: %s\n", s.Name, s.Error)
		}
	}
}

func probeText(p ProbeResult) string {
	if p.Skipped {
		return "n/a"
	}
	if p.OK {
		if p.Status != 0 {
			return fmt.Sprintf("ok (%d)", p.Status)
		}
		return "ok"
	}
	if p.Status != 0 {
		return fmt.Sprintf("fail (%d)", p.Status)
	}
	return "fail"
}

func boolText(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
