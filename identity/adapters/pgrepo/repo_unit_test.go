package pgrepo

import (
	"testing"
	"time"
)

func TestNewRejectsInvalidTTLs(t *testing.T) {
	cases := []struct {
		name      string
		session   time.Duration
		absolute  time.Duration
		wantPanic bool
	}{
		{"defaults", 0, 0, false},
		{"valid", time.Hour, 24 * time.Hour, false},
		{"session greater than absolute", 30 * 24 * time.Hour, 7 * 24 * time.Hour, true},
		{"negative session", -time.Hour, 24 * time.Hour, true},
		{"negative absolute", time.Hour, -time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); (r != nil) != tc.wantPanic {
					t.Fatalf("panic = %v, want panic %v", r, tc.wantPanic)
				}
			}()
			_ = New(nil, Config{SessionTTL: tc.session, AbsoluteTTL: tc.absolute})
		})
	}
}
