package main

import (
	"context"
	"os"

	"github.com/haozing/ploykit/app"
)

// isAdminCommand reports whether argv invokes the headless admin CLI
// (`app admin create ...` / `app admin ensure ...`) instead of booting the
// server.
func isAdminCommand(args []string) bool {
	return len(args) > 1 && args[1] == "admin"
}

// runAdminCommand runs `app admin ...` against the same Config the server uses
// and returns the process exit code. The args after the `admin` token are
// handed to app.RunAdminCLI (args[0] = "create" or "ensure").
func runAdminCommand(ctx context.Context) int {
	cfg := loadConfig()
	return app.RunAdminCLI(ctx, cfg, os.Args[2:], os.Stdin, os.Stdout, os.Stderr)
}
