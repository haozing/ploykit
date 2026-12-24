package smtp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"
)

// DefaultSendTimeout bounds one SMTP conversation when the caller's context
// carries no deadline of its own. See Sender for the context contract.
const DefaultSendTimeout = 30 * time.Second

// TLSMode selects the SMTP transport security policy.
type TLSMode string

const (
	// TLSMandatory requires STARTTLS (explicit TLS). The safe default.
	TLSMandatory TLSMode = "mandatory"
	// TLSOpportunistic upgrades with STARTTLS when the server offers it.
	TLSOpportunistic TLSMode = "opportunistic"
	// TLSImplicit uses implicit TLS from connect (SMTPS); inferred for port 465.
	TLSImplicit TLSMode = "ssl"
	// TLSNoTLS disables TLS entirely (plaintext intranet relay / local dev).
	TLSNoTLS TLSMode = "none"
)

type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string

	// TLSMode selects STARTTLS vs implicit TLS vs plaintext. Empty means
	// automatic: implicit TLS when Port is 465, STARTTLS required otherwise.
	// Port <= 0 defaults to 465 for implicit TLS and 587 otherwise.
	TLSMode TLSMode

	// SendTimeout caps each send (zero = DefaultSendTimeout). Raise it for
	// slow relays; it exists so a hanging SMTP server cannot pin a goroutine
	// forever once the caller's deadline is deliberately ignored.
	SendTimeout time.Duration
}

// Sender sends templated email over SMTP. Context contract (shuijing field
// report, 2026-10-25): every send method DETACHES from the caller's
// cancellation and deadline — the ctx passed in by an HTTP handler carries the
// request timeout (typically 5s), and a slow SMTP relay used to get the login
// code killed mid-send: the mail lost AND the request failed. Sends keep only
// the ctx VALUES (request id, tenant values) and run under their own timeout
// (Config.SendTimeout, default 30s): better late than lost. Callers that need
// to bound a send should set Config.SendTimeout, not a request-scoped ctx.
type Sender struct {
	cfg    Config
	log    *slog.Logger
	client *gomail.Client
	tpl    *compiledTemplates

	sendTimeout time.Duration
	initErr     error
}

// New builds a Sender with the built-in Chinese copy (zero-value Templates).
// It has no error return for API compatibility; an invalid Config yields a
// Sender whose every send returns the construction error. Prefer
// NewWithTemplates (which fails fast) in new code.
func New(cfg Config, log *slog.Logger) *Sender {
	s, err := NewWithTemplates(cfg, Templates{}, log)
	if err != nil {
		if log == nil {
			log = slog.Default()
		}
		timeout := cfg.SendTimeout
		if timeout <= 0 {
			timeout = DefaultSendTimeout
		}
		return &Sender{cfg: cfg, log: log, sendTimeout: timeout, initErr: err}
	}
	return s
}

// NewWithTemplates builds a Sender with a custom copy set. All templates are
// parsed once here; a parse failure fails construction (fail-fast), and so
// does an invalid Config (missing Host, out-of-range Port, unknown TLSMode).
// Empty Subject/Body fields fall back to the built-in Chinese defaults.
func NewWithTemplates(cfg Config, tpl Templates, log *slog.Logger) (*Sender, error) {
	compiled, err := compileTemplates(tpl)
	if err != nil {
		return nil, fmt.Errorf("smtp templates: %w", err)
	}
	cfg, err = normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	s := &Sender{cfg: cfg, log: log, tpl: compiled, sendTimeout: cfg.SendTimeout}
	if s.sendTimeout <= 0 {
		s.sendTimeout = DefaultSendTimeout
	}
	opts := []gomail.Option{
		gomail.WithPort(cfg.Port),
		// The connection deadline for the phases go-mail bounds with its own
		// timer (dial + greeting read) instead of the ctx — both must agree
		// with SendTimeout, otherwise a hanging relay outlives the sender's
		// cap by the go-mail default (15s).
		gomail.WithTimeout(s.sendTimeout),
	}
	switch cfg.TLSMode {
	case TLSImplicit:
		opts = append(opts, gomail.WithSSL())
	case TLSOpportunistic:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	case TLSNoTLS:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default: // TLSMandatory
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	if cfg.Username != "" {
		// Opportunistic auth picks PLAIN or LOGIN based on what the relay
		// advertises; the non-encrypted variants are only used when the
		// caller explicitly opted into TLSNoTLS.
		authMechs := []gomail.SMTPAuthType{gomail.SMTPAuthPlain, gomail.SMTPAuthLogin}
		if cfg.TLSMode == TLSNoTLS {
			authMechs = []gomail.SMTPAuthType{gomail.SMTPAuthPlainNoEnc, gomail.SMTPAuthLoginNoEnc}
		}
		opts = append(opts,
			gomail.WithOpportunisticSMTPAuth(authMechs...),
			gomail.WithUsername(cfg.Username),
			gomail.WithPassword(cfg.Password),
		)
	}
	c, err := gomail.NewClient(cfg.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("smtp client init: %w", err)
	}
	s.client = c
	return s, nil
}

func normalizeConfig(cfg Config) (Config, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	if cfg.Host == "" {
		return cfg, errors.New("smtp: Host is required")
	}
	if cfg.TLSMode == "" {
		if cfg.Port == 465 {
			cfg.TLSMode = TLSImplicit
		} else {
			cfg.TLSMode = TLSMandatory
		}
	}
	switch cfg.TLSMode {
	case TLSMandatory, TLSOpportunistic, TLSImplicit, TLSNoTLS:
	default:
		return cfg, fmt.Errorf("smtp: unknown TLSMode %q (want mandatory, opportunistic, ssl, or none)", cfg.TLSMode)
	}
	if cfg.Port <= 0 {
		if cfg.TLSMode == TLSImplicit {
			cfg.Port = 465
		} else {
			cfg.Port = 587
		}
	}
	if cfg.Port > 65535 {
		return cfg, fmt.Errorf("smtp: Port %d out of range (1-65535)", cfg.Port)
	}
	return cfg, nil
}

func buildMessage(from, to, subject, body string) (*gomail.Msg, error) {
	msg := gomail.NewMsg()
	if err := msg.From(from); err != nil {
		return nil, fmt.Errorf("invalid from %q: %w", from, err)
	}
	if err := msg.AddTo(to); err != nil {
		return nil, fmt.Errorf("invalid to %q: %w", to, err)
	}
	msg.Subject(subject)
	msg.SetBodyString(gomail.TypeTextPlain, body)
	return msg, nil
}

func (s *Sender) send(ctx context.Context, to, subject, body string) error {
	if s.initErr != nil {
		return s.initErr
	}
	msg, err := buildMessage(s.cfg.From, to, subject, body)
	if err != nil {
		s.log.Error("smtp build message failed", "to", to, "err", err)
		return err
	}
	// Detach from the caller's cancellation/deadline (request timeouts must
	// not kill an in-flight send), keep its values, and impose the sender's
	// own cap — see the Sender doc comment.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.sendTimeout)
	defer cancel()
	client, err := s.client.DialToSMTPClientWithContext(sendCtx)
	if err != nil {
		s.log.Error("smtp send failed", "to", to, "subject", subject, "err", err)
		return fmt.Errorf("smtp send to %s: %w", to, err)
	}
	sendErr := s.client.SendWithSMTPClient(client, msg)
	closeErr := s.client.CloseWithSMTPClient(client)
	if sendErr != nil {
		if closeErr != nil {
			sendErr = errors.Join(sendErr, closeErr)
		}
		s.log.Error("smtp send failed", "to", to, "subject", subject, "err", sendErr)
		return fmt.Errorf("smtp send to %s: %w", to, sendErr)
	}
	if closeErr != nil {
		// The server accepted the message; a failed QUIT must not turn a
		// delivered mail into a retryable error (callers would resend).
		s.log.Warn("smtp close after successful send failed", "to", to, "err", closeErr)
	}
	return nil
}

func (s *Sender) SendLoginCode(ctx context.Context, to, code string) error {
	return s.renderAndSend(ctx, to, s.tpl.LoginCodeSubject, s.tpl.LoginCodeBody, LoginCodeData{Code: code})
}

func (s *Sender) SendInvite(ctx context.Context, to, workspaceName, invitationID string) error {
	return s.renderAndSend(ctx, to, s.tpl.InviteSubject, s.tpl.InviteBody, InviteData{Workspace: workspaceName, InvitationID: invitationID})
}

func (s *Sender) Send(ctx context.Context, to, subject, body string) error {
	return s.send(ctx, to, subject, body)
}

func (s *Sender) SendPasswordReset(ctx context.Context, to, link string) error {
	return s.renderAndSend(ctx, to, s.tpl.PasswordResetSubject, s.tpl.PasswordResetBody, LinkData{Link: link})
}

func (s *Sender) SendEmailVerification(ctx context.Context, to, link string) error {
	return s.renderAndSend(ctx, to, s.tpl.EmailVerificationSubject, s.tpl.EmailVerificationBody, LinkData{Link: link})
}
