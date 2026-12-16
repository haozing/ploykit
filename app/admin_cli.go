package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/identity"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/webx"
)

// AdminCreateOptions are the inputs of the headless account-creation helper
// behind `app admin create`.
type AdminCreateOptions struct {
	Email       string
	Password    string
	DisplayName string
	// MakeAdmin invokes CreateFirstAdmin: the user is promoted to platform
	// admin only when zero platform admins exist (atomic under the advisory
	// lock). When admins already exist the account is created as a normal user.
	MakeAdmin bool
	// Hooks is the optional product identity hook surface (OnRegisterTx /
	// AfterRegister, ADR 0016). Zero value = no product hooks; the framework
	// still validates, hashes, persists and fires no hooks.
	Hooks identity.IdentityHooks
}

// AdminCreateResult reports the created account. Promoted is true only when
// MakeAdmin performed the zero-to-one platform-admin promotion.
type AdminCreateResult struct {
	UserID          string
	Email           string
	DisplayName     string
	IsPlatformAdmin bool
	Promoted        bool
}

// AdminCreate creates a user directly in the database for headless
// provisioning (no HTTP, no email, no signup gate). It runs the framework
// migrations and every product migration in cfg.Migrations (the same
// migration step as App.New) before creating the account, so a fresh
// database needs no prior server boot.
//
// When opts.MakeAdmin is true it uses AccountService.CreateFirstAdmin: the
// 0→1 admin decision, user insert and promotion happen in one transaction
// serialized by the pg_advisory_xact_lock('ploykit_first_admin') lock. A
// caller that loses the race gets an ordinary user (Promoted=false) rather
// than an error; duplicate emails keep the identity 409 conflict error.
func AdminCreate(ctx context.Context, cfg Config, opts AdminCreateOptions) (AdminCreateResult, error) {
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return AdminCreateResult{}, errors.New("database url is required")
	}
	email := strings.TrimSpace(opts.Email)
	if email == "" {
		return AdminCreateResult{}, webx.NewValidation("email is required")
	}
	if opts.Password == "" {
		return AdminCreateResult{}, webx.NewValidation("password is required")
	}
	displayName := strings.TrimSpace(opts.DisplayName)
	if displayName == "" {
		displayName = defaultAdminDisplayName(email)
	}
	cfg = normalizeConfig(cfg, nil)

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return AdminCreateResult{}, fmt.Errorf("connect db: %w", err)
	}
	defer pool.Close()

	if err := runAdminMigrations(ctx, pool, cfg); err != nil {
		return AdminCreateResult{}, err
	}

	repo := identitypg.New(pool, identitypg.Config{})
	svc := identityapp.NewAccountService(repo, identityapp.NoopEmailSender{}, identityapp.AccountConfig{
		SecretPepper: cfg.AuthSecret,
		LinkBaseURL:  cfg.SiteURL,
	}, time.Now).WithIdentityHooks(opts.Hooks)

	var (
		user     identityapp.User
		promoted bool
	)
	if opts.MakeAdmin {
		user, promoted, err = svc.CreateFirstAdmin(ctx, nil, email, displayName, opts.Password)
	} else {
		user, err = svc.AdminCreateUser(ctx, nil, email, displayName, opts.Password)
	}
	if err != nil {
		return AdminCreateResult{}, err
	}
	return AdminCreateResult{
		UserID:          user.ID,
		Email:           user.Email,
		DisplayName:     user.DisplayName,
		IsPlatformAdmin: user.IsPlatformAdmin,
		Promoted:        promoted,
	}, nil
}

// runAdminMigrations runs framework then product migrations under an outer
// session advisory lock. pgmigrate's own lock is acquired after its
// ensureVersionTableOn step, so two concurrent CLI invocations against a
// brand-new database can race on CREATE TABLE IF NOT EXISTS
// schema_migrations (SQLSTATE 23505). Serializing the whole migration step
// here removes that race for headless provisioning; the lock key is distinct
// from pgmigrate's own so the inner lock cannot deadlock against it.
func runAdminMigrations(ctx context.Context, pool *pgxpool.Pool, cfg Config) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration lock conn: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('ploykit_admin_cli_migrate'))`); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('ploykit_admin_cli_migrate'))`)
	}()
	if err := pgmigrate.Up(ctx, pool, migrations.FS, "."); err != nil {
		return fmt.Errorf("framework migrate: %w", err)
	}
	for _, m := range cfg.Migrations {
		if m == nil {
			continue
		}
		if err := pgmigrate.Up(ctx, pool, m, "."); err != nil {
			return fmt.Errorf("product migrate: %w", err)
		}
	}
	return nil
}

// defaultAdminDisplayName derives the display name used when a CLI caller
// omits --display-name: the email local part, normalized to the identity
// display-name bounds.
func defaultAdminDisplayName(email string) string {
	local := email
	if i := strings.IndexByte(email, '@'); i >= 0 {
		local = email[:i]
	}
	local = strings.TrimSpace(local)
	if local == "" {
		local = "admin"
	}
	if name, ok := domain.NormalizeDisplayName(local); ok {
		return name
	}
	r := []rune(local)
	if len(r) > domain.DisplayNameMaxLen {
		r = r[:domain.DisplayNameMaxLen]
	}
	return string(r)
}

const adminCLIUsage = `Usage: app admin create --email <email> --password-stdin [--admin] [--display-name <name>]

  --email <email>          required; account email
  --password-stdin         required; read the initial password from stdin (never argv)
  --admin                  promote to platform admin when zero platform admins exist
  --display-name <name>    display name (default: email local part)`

// RunAdminCLI executes the headless admin subcommands. args are the arguments
// after the `admin` token (typically os.Args[2:], so args[0] is `create`).
// It returns the process exit code: 0 success, 1 operation/validation
// failure, 2 usage error.
func RunAdminCLI(ctx context.Context, cfg Config, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, adminCLIUsage)
		return 2
	}
	switch args[0] {
	case "create":
		return runAdminCreateCLI(ctx, cfg, args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "admin: unknown command %q\n%s\n", args[0], adminCLIUsage)
		return 2
	}
}

func runAdminCreateCLI(ctx context.Context, cfg Config, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		email         string
		passwordStdin bool
		makeAdmin     bool
		displayName   string
	)
	fs.StringVar(&email, "email", "", "account email")
	fs.BoolVar(&passwordStdin, "password-stdin", false, "read the initial password from stdin")
	fs.BoolVar(&makeAdmin, "admin", false, "promote to platform admin when zero admins exist")
	fs.StringVar(&displayName, "display-name", "", "display name (default: email local part)")
	fs.Usage = func() { fmt.Fprintln(stderr, adminCLIUsage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "admin create: unexpected argument %q\n%s\n", fs.Arg(0), adminCLIUsage)
		return 2
	}
	email = strings.TrimSpace(email)
	if email == "" {
		fmt.Fprintf(stderr, "admin create: --email is required\n%s\n", adminCLIUsage)
		return 2
	}
	if !passwordStdin {
		fmt.Fprintf(stderr, "admin create: --password-stdin is required (passwords are read from stdin, never argv)\n%s\n", adminCLIUsage)
		return 2
	}
	pwBytes, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		fmt.Fprintln(stderr, "admin create: failed to read password from stdin")
		return 1
	}
	password := strings.TrimRight(string(pwBytes), "\r\n")
	if password == "" {
		fmt.Fprintln(stderr, "admin create: password from stdin is empty")
		return 1
	}
	if strings.ContainsAny(password, "\r\n") {
		fmt.Fprintln(stderr, "admin create: password from stdin must be a single line")
		return 1
	}

	res, err := AdminCreate(ctx, cfg, AdminCreateOptions{
		Email:       email,
		Password:    password,
		DisplayName: strings.TrimSpace(displayName),
		MakeAdmin:   makeAdmin,
	})
	if err != nil {
		// Failure output never confirms whether the email exists and never
		// echoes DB/transport internals. Validation errors describe the
		// caller's input (weak password / invalid email), not account
		// existence, so their message is safe to surface.
		var we *webx.Error
		if errors.As(err, &we) && we.Status == 400 {
			fmt.Fprintf(stderr, "admin create: %s\n", we.Message)
		} else if errors.As(err, &we) && we.Status == 409 {
			fmt.Fprintln(stderr, "admin create: could not create user (email may already be registered)")
		} else {
			fmt.Fprintln(stderr, "admin create: could not create user")
		}
		return 1
	}
	fmt.Fprintf(stdout, "created user %s (id=%s promoted=%t)\n", res.Email, res.UserID, res.Promoted)
	return 0
}
