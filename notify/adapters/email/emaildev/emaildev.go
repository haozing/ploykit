// Package emaildev is the log-only mail channel: every send writes an info
// log line instead of doing network IO (the default when no real channel is
// configured). No IO means no timeouts — the ctx-detachment contract the
// smtp/resend adapters impose is irrelevant here, and ctx is accepted only
// for interface parity with the other EmailSender implementations.
//
// Sensitive body content (login codes, password-reset / verification links)
// is redacted by default: log aggregation is a shared surface and emaildev
// must never be the reason a live account-takeover token lands in INFO logs.
// Local development can opt in to plaintext through Options.RevealSecrets
// (the composition root wires it to an explicit env switch outside
// production only).
package emaildev

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
)

type Options struct {
	// RevealSecrets logs login codes and reset/verification links verbatim.
	// Default false: values are masked so logs never carry usable tokens.
	RevealSecrets bool
}

type Sender struct {
	Log *slog.Logger
	// RevealSecrets is kept exported for parity with Sender.Log (callers that
	// construct the struct literal directly). Use NewWithOptions otherwise.
	RevealSecrets bool
}

// New returns the redacted log-only sender (codes and links are masked).
func New() *Sender { return &Sender{Log: slog.Default()} }

// NewWithOptions builds a log-only sender; RevealSecrets opts in to plaintext
// code/link logging for local development.
func NewWithOptions(opts Options) *Sender {
	return &Sender{Log: slog.Default(), RevealSecrets: opts.RevealSecrets}
}

func (s *Sender) reveal() bool { return s != nil && s.RevealSecrets }

func (s *Sender) logger() *slog.Logger {
	if s == nil || s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Sender) SendLoginCode(_ context.Context, to, code string) error {
	if s.reveal() {
		s.logger().Info("[emaildev] login code", "to", to, "code", code)
		return nil
	}
	s.logger().Info("[emaildev] login code", "to", to, "code", maskCode(code), "code_len", len(code))
	return nil
}

func (s *Sender) SendInvite(_ context.Context, to, workspaceName, invitationID string) error {
	s.logger().Info("[emaildev] workspace invitation", "to", to, "workspace", workspaceName, "invitation_id", invitationID)
	return nil
}

func (s *Sender) SendPasswordReset(_ context.Context, to, link string) error {
	if s.reveal() {
		s.logger().Info("[emaildev] password reset", "to", to, "link", link)
		return nil
	}
	s.logger().Info("[emaildev] password reset", "to", to, "link", maskLink(link), "link_len", len(link))
	return nil
}

func (s *Sender) SendEmailVerification(_ context.Context, to, link string) error {
	if s.reveal() {
		s.logger().Info("[emaildev] email verification", "to", to, "link", link)
		return nil
	}
	s.logger().Info("[emaildev] email verification", "to", to, "link", maskLink(link), "link_len", len(link))
	return nil
}

func (s *Sender) Send(_ context.Context, to, subject, body string) error {
	s.logger().Info("[emaildev] email", "to", to, "subject", subject, "body_len", len(body))
	return nil
}

func maskCode(code string) string {
	if code == "" {
		return ""
	}
	return strings.Repeat("*", len(code))
}

// maskLink keeps only the origin and path (lets an operator verify the
// target route) and drops the query string, which is where reset/verify
// tokens travel.
func maskLink(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[redacted]"
	}
	masked := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}
	if u.RawQuery != "" {
		if masked.Path == "" {
			masked.Path = "/"
		}
		masked.RawQuery = "redacted"
	}
	return masked.String()
}
