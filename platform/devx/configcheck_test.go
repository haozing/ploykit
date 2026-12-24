package devx

import "testing"

func validConfigInput() ConfigInput {
	return ConfigInput{
		Production:        true,
		AuthSecret:        "0123456789abcdef0123456789abcdef",
		DevSecretDefault:  "dev-pepper-change-me",
		IPHashSalt:        "ip-hash-salt",
		SecureCookie:      true,
		BaseURL:           "https://example.com",
		SealKey:           "c2VhbC1rZXktMzItcmFuZG9tLWJ5dGVzIQ==",
		MetricsEnabled:    true,
		MetricsToken:      "metrics-token",
		TrustedProxyCount: 1,
	}
}

func TestCheckConfig_AllRules(t *testing.T) {
	if issues := CheckConfig(validConfigInput()); len(issues) != 0 {
		t.Fatalf("valid production input must pass, got %+v", issues)
	}

	nonProd := validConfigInput()
	nonProd.Production = false
	nonProd.AuthSecret = ""
	nonProd.SecureCookie = false
	nonProd.TrustedProxyCount = 0
	if issues := CheckConfig(nonProd); issues != nil {
		t.Fatalf("non-production input must return nil, got %+v", issues)
	}

	cases := []struct {
		name   string
		key    string
		mutate func(*ConfigInput)
	}{
		{"empty auth secret", "AUTH_SECRET", func(in *ConfigInput) { in.AuthSecret = "" }},
		{"default auth secret", "AUTH_SECRET", func(in *ConfigInput) { in.AuthSecret = in.DevSecretDefault }},
		{"empty ip hash salt", "IP_HASH_SECRET", func(in *ConfigInput) { in.IPHashSalt = "" }},
		{"dev code set", "DEV_CODE", func(in *ConfigInput) { in.DevCode = "000000" }},
		{"secure cookie false", "SECURE_COOKIE", func(in *ConfigInput) { in.SecureCookie = false }},
		{"empty base url", "PUBLIC_BASE_URL", func(in *ConfigInput) { in.BaseURL = "" }},
		{"invalid base url", "PUBLIC_BASE_URL", func(in *ConfigInput) { in.BaseURL = "example.com" }},
		{"no seal key", "PLOYKIT_SEAL_KEY", func(in *ConfigInput) { in.SealKey = ""; in.MasterSecret = "" }},
		{"metrics without token", "PLOYKIT_METRICS_TOKEN", func(in *ConfigInput) { in.MetricsToken = "" }},
		{"no trusted proxies", "TRUSTED_PROXIES", func(in *ConfigInput) { in.TrustedProxyCount = 0 }},
		{"dev enabled in production", "PLOYKIT_DEV_ENABLED", func(in *ConfigInput) { in.DevEnabled = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validConfigInput()
			tc.mutate(&in)
			issues := CheckConfig(in)
			if len(issues) != 1 {
				t.Fatalf("want exactly 1 issue, got %+v", issues)
			}
			if issues[0].Key != tc.key {
				t.Errorf("key=%q want %q", issues[0].Key, tc.key)
			}
			if issues[0].Detail == "" || issues[0].Fix == "" {
				t.Errorf("issue must carry Detail and Fix: %+v", issues[0])
			}
		})
	}

	t.Run("master secret satisfies the seal key rule", func(t *testing.T) {
		in := validConfigInput()
		in.SealKey = ""
		in.MasterSecret = "one-master-secret"
		if issues := CheckConfig(in); len(issues) != 0 {
			t.Fatalf("master secret must satisfy the rule, got %+v", issues)
		}
	})
	t.Run("metrics disabled needs no token", func(t *testing.T) {
		in := validConfigInput()
		in.MetricsEnabled = false
		in.MetricsToken = ""
		if issues := CheckConfig(in); len(issues) != 0 {
			t.Fatalf("disabled metrics must pass, got %+v", issues)
		}
	})
	t.Run("multiple violations keep gate order", func(t *testing.T) {
		in := validConfigInput()
		in.AuthSecret = ""
		in.SecureCookie = false
		in.TrustedProxyCount = 0
		in.DevEnabled = true
		issues := CheckConfig(in)
		want := []string{"AUTH_SECRET", "SECURE_COOKIE", "TRUSTED_PROXIES", "PLOYKIT_DEV_ENABLED"}
		if len(issues) != len(want) {
			t.Fatalf("got %d issues %+v, want %d", len(issues), issues, len(want))
		}
		for i, key := range want {
			if issues[i].Key != key {
				t.Errorf("issue[%d].Key=%q want %q", i, issues[i].Key, key)
			}
		}
	})
}
