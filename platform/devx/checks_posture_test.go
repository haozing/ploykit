package devx

import (
	"context"
	"net"
	"testing"
)

func runPostureCheck(t *testing.T, c Check) Result {
	t.Helper()
	return c.Run(context.Background())
}

func TestDevCodeCheck(t *testing.T) {
	// Outside production a dev code is expected and only reported, never failed.
	got := runPostureCheck(t, DevCodeCheck("000000", false))
	if !got.Pass {
		t.Fatalf("dev code outside production must pass, got %+v", got)
	}
	if got.Detail == "" || !contains(got.Detail, "ENABLED") {
		t.Errorf("detail should announce the enabled code, got %q", got.Detail)
	}
	if contains(got.Detail, "000000") {
		t.Errorf("detail must not echo the dev code value, got %q", got.Detail)
	}

	// Not configured at all.
	if got := runPostureCheck(t, DevCodeCheck("", false)); !got.Pass {
		t.Errorf("empty dev code must pass: %+v", got)
	}
	if got := runPostureCheck(t, DevCodeCheck("", true)); !got.Pass {
		t.Errorf("empty dev code in production must pass: %+v", got)
	}

	// Production + dev code: unreachable through the session service (it panics
	// at boot), but the check must still report failure if it can be observed.
	if got := runPostureCheck(t, DevCodeCheck("000000", true)); got.Pass {
		t.Errorf("production with dev code must fail: %+v", got)
	}
}

func TestIPHashSaltCheck(t *testing.T) {
	if got := runPostureCheck(t, IPHashSaltCheck("", true)); got.Pass {
		t.Error("empty salt in production must fail")
	}
	if got := runPostureCheck(t, IPHashSaltCheck("s3cret", true)); !got.Pass {
		t.Error("non-empty salt in production must pass")
	}
	// Empty salt outside production is the normal development shape.
	if got := runPostureCheck(t, IPHashSaltCheck("", false)); !got.Pass {
		t.Error("empty salt outside production must pass")
	}
}

func TestAuthSecretCheck(t *testing.T) {
	const devDefault = "dev-pepper-change-me"

	cases := []struct {
		name       string
		secret     string
		production bool
		wantPass   bool
	}{
		{"production + dev default", devDefault, true, false},
		{"production + empty", "", true, false},
		{"production + rotated", "9f2c-rotated-secret", true, true},
		{"dev + dev default", devDefault, false, true},
		{"dev + empty", "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runPostureCheck(t, AuthSecretCheck(c.secret, devDefault, c.production))
			if got.Pass != c.wantPass {
				t.Errorf("pass=%v want %v (detail=%q)", got.Pass, c.wantPass, got.Detail)
			}
			if !got.Pass && got.FixHint == "" {
				t.Error("failing check must carry a fix hint")
			}
		})
	}

	// An empty devDefault must not turn "any secret" into a false positive.
	if got := runPostureCheck(t, AuthSecretCheck("anything", "", true)); !got.Pass {
		t.Errorf("no default marker means no default comparison: %+v", got)
	}
}

func TestTrustedProxyCheck(t *testing.T) {
	_, cidr, err := net.ParseCIDR("127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}

	// The incident shape: production behind the documented reverse-proxy
	// topology with no proxy trusted, so all callers share one IP fingerprint.
	got := runPostureCheck(t, TrustedProxyCheck(nil, true))
	if got.Pass {
		t.Fatal("production with no trusted proxy must fail")
	}
	if got.FixHint == "" {
		t.Error("failing check must carry a fix hint")
	}
	if !contains(got.Detail, "lock a known account out") {
		t.Errorf("detail should name the consequence, got %q", got.Detail)
	}

	if got := runPostureCheck(t, TrustedProxyCheck([]*net.IPNet{cidr}, true)); !got.Pass {
		t.Errorf("production with a trusted proxy must pass: %+v", got)
	}
	// Outside production an empty list is the normal direct-exposure shape.
	if got := runPostureCheck(t, TrustedProxyCheck(nil, false)); !got.Pass {
		t.Errorf("empty list outside production must pass: %+v", got)
	}
}

func TestMetricsExposureCheck(t *testing.T) {
	cases := []struct {
		name       string
		enabled    bool
		token      string
		production bool
		wantPass   bool
	}{
		{"production + enabled + no token", true, "", true, false},
		{"production + enabled + token", true, "s3cret", true, true},
		{"production + disabled", false, "", true, true},
		{"dev + enabled + no token", true, "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runPostureCheck(t, MetricsExposureCheck(c.enabled, c.token, c.production))
			if got.Pass != c.wantPass {
				t.Errorf("pass=%v want %v (detail=%q)", got.Pass, c.wantPass, got.Detail)
			}
			if !got.Pass && got.FixHint == "" {
				t.Error("failing check must carry a fix hint")
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
