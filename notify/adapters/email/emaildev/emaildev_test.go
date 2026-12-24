package emaildev

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func newBufferSender(opts Options) (*Sender, *bytes.Buffer) {
	var buf bytes.Buffer
	s := NewWithOptions(opts)
	s.Log = slog.New(slog.NewTextHandler(&buf, nil))
	return s, &buf
}

func TestSenderRedactsSecretsByDefault(t *testing.T) {
	s, buf := newBufferSender(Options{})
	ctx := context.Background()
	if err := s.SendLoginCode(ctx, "a@example.com", "123456"); err != nil {
		t.Fatal(err)
	}
	if err := s.SendPasswordReset(ctx, "a@example.com", "https://app.example/reset-password?email=a%40example.com&token=secret-token"); err != nil {
		t.Fatal(err)
	}
	if err := s.SendEmailVerification(ctx, "a@example.com", "https://app.example/verify-email?email=a%40example.com&token=verify-token"); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, leaked := range []string{"123456", "secret-token", "verify-token"} {
		if strings.Contains(out, leaked) {
			t.Errorf("default sender leaked %q in log: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "https://app.example/reset-password") {
		t.Errorf("redacted link should keep origin/path, got: %s", out)
	}
}

func TestSenderRevealsWhenExplicitlyEnabled(t *testing.T) {
	s, buf := newBufferSender(Options{RevealSecrets: true})
	ctx := context.Background()
	if err := s.SendLoginCode(ctx, "a@example.com", "123456"); err != nil {
		t.Fatal(err)
	}
	if err := s.SendEmailVerification(ctx, "a@example.com", "https://app.example/verify-email?token=verify-token"); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "123456") {
		t.Errorf("reveal mode must log the code, got: %s", out)
	}
	if !strings.Contains(out, "verify-token") {
		t.Errorf("reveal mode must log the link, got: %s", out)
	}
}
