package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/haozing/ploykit/authz"
	identityhttp "github.com/haozing/ploykit/identity/adapters/http"
	oauthgh "github.com/haozing/ploykit/identity/adapters/oauth/github"
	oauthgoogle "github.com/haozing/ploykit/identity/adapters/oauth/googleoidc"
	oidcfed "github.com/haozing/ploykit/identity/adapters/oauth/oidcfed"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/egressx"
	"github.com/haozing/ploykit/platform/webx"
)

// installIdentity builds the identity repos and services: session/account/
// token services, optional OAuth providers, federation, MFA, and the login
// attempt cleanup worker. Hooks (provisioning + legal) are attached later by
// installProvisioning.
func (s *fullState) installIdentity(ctx context.Context) error {
	log := s.a.log
	cfg := s.cfg
	authCfg := s.a.authCfg
	siteSettings := s.a.settings

	signupAllowed, signupDomains, err := siteSettings.RegistrationGate(ctx)
	if err != nil {
		log.Error("registration gate", "err", err)
		return err
	}

	sessCfg := identityapp.SessionConfig{
		SecretPepper:     cfg.AuthSecret,
		AllowSignup:      signupAllowed,
		AllowedEmails:    cfg.AllowedEmails,
		AllowedDomains:   signupDomains,
		DevCode:          cfg.DevCode,
		Production:       cfg.Production,
		MaxFailuresPerIP: s.opts.AuthMaxFailuresPerIP,
	}

	idRepo := identitypg.New(s.a.pool, identitypg.Config{
		SessionTTL:  authCfg.SessionTTL,
		AbsoluteTTL: authCfg.AbsoluteTTL,
	})
	s.idRepo = idRepo
	s.a.SetAuth(idRepo, idRepo)

	s.sessionsSvc = identityapp.NewSessionService(idRepo, s.mailer, sessCfg, authCfg.SessionTTL, authCfg.AbsoluteTTL, s.now).
		WithSignupGate(func() (bool, []string) {
			allowed, domains, err := siteSettings.RegistrationGate(context.Background())
			if err != nil {
				log.Warn("registration gate read failed; registration stays closed", "err", err)
			}
			return allowed, domains
		})
	s.accountSvc = identityapp.NewAccountService(idRepo, s.mailer, identityapp.AccountConfig{
		SecretPepper: sessCfg.SecretPepper,
		LinkBaseURL:  cfg.SiteURL,
	}, s.now).WithAuditor(s.a.auditor)
	s.tokenSvc = identityapp.NewTokenService(idRepo, s.a.auditor, s.now)

	oauthEgress, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 10 * time.Second})
	if err != nil {
		log.Error("oauth egress client", "err", err)
		return err
	}
	var oauthProviders []identityapp.OAuthProvider
	if id, secret := s.opts.OAuth.GitHubClientID, s.opts.OAuth.GitHubClientSecret; id != "" && secret != "" {
		oauthProviders = append(oauthProviders, oauthgh.New(id, secret).WithHTTPClient(oauthEgress))
	}
	if id, secret := s.opts.OAuth.GoogleClientID, s.opts.OAuth.GoogleClientSecret; id != "" && secret != "" {
		oauthProviders = append(oauthProviders, oauthgoogle.New(id, secret).WithHTTPClient(oauthEgress))
	}
	s.oauthNames = []string{}
	if len(oauthProviders) > 0 {
		s.oauthSvc = identityapp.NewOAuthService(idRepo, oauthProviders, s.now).WithSecureCookie(authCfg.Secure)
		s.oauthNames = s.oauthSvc.Names()
		log.Info("oauth providers registered", "providers", s.oauthNames)
	}

	fedOpts := []identityapp.FedOption{}
	if s.a.secrets != nil {
		fedOpts = append(fedOpts, identityapp.WithSecrets(s.a.secrets))
	}
	s.fedSvc = identityapp.NewFedService(idRepo, s.wsRepo.FindWorkspaceIDBySlug, oidcfed.NewResolver(), s.now, fedOpts...).
		WithSecureCookie(authCfg.Secure)

	s.mfaSvc = identityapp.NewMFAService(idRepo, s.sessionsSvc, s.a.secrets, s.opts.MFAIssuer, s.now)

	s.a.Workers().Add(&attemptsCleanupWorker{Repo: idRepo})
	return nil
}

// mountIdentity mounts the identity routes (self-service + password door +
// MFA + PAT + sessions) and the federation admin route.
func (s *fullState) mountIdentity(mux *webx.Mux) {
	authCfg := s.a.authCfg
	idDeps := identityhttp.Deps{
		AuthCfg:        authCfg,
		Sessions:       s.idRepo,
		PATs:           s.idRepo,
		Account:        s.accountSvc,
		SessionsSvc:    s.sessionsSvc,
		Tokens:         s.tokenSvc,
		OAuth:          s.oauthSvc,
		OAuthAppURL:    s.cfg.SiteURL,
		Fed:            s.fedSvc,
		TrustedProxies: s.a.trustedProxies,
		MFA:            s.mfaSvc,
		MFAChangeGuard: webx.RequireRecentAuth(15 * time.Minute),
		PATCreateGuard: s.strongMW,
	}
	identityhttp.Mount(mux, idDeps)

	identityhttp.MountFedAdmin(mux, identityhttp.Deps{
		Fed: s.fedSvc,
		FedAdminGuard: func(next http.Handler) http.Handler {
			return s.wsMW(authz.Require(s.authorizer, "workspace:update")(next.ServeHTTP))
		},
	})
}

type attemptsCleanupWorker struct {
	Repo  *identitypg.Repo
	Every time.Duration
}

func (w *attemptsCleanupWorker) Name() string { return "identity_attempts_cleanup" }

func (w *attemptsCleanupWorker) Run(ctx context.Context) error {
	if w.Every <= 0 {
		w.Every = 24 * time.Hour
	}
	ticker := time.NewTicker(w.Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.Repo.CleanupAttempts(ctx, time.Now().UTC().Add(-30*24*time.Hour)); err != nil {
				slog.Warn("worker round failed, will retry next tick", "worker", w.Name(), "err", err)
			}
		}
	}
}
