package quotahttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

func TestUsageRoute_DisplaysCreditWalletBalance_DB(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	var uid string
	email := fmt.Sprintf("ws3uw-%s@test.local", uuid.NewString()[:12])
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'ws3 usage wallet') RETURNING id`, email).Scan(&uid))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid) })
	var wsID string
	slug := "ws3uw-" + uuid.NewString()[:8]
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'WS3 Usage Wallet', $2) RETURNING id`, slug, uid).Scan(&wsID))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID) })

	svc := quota.NewService(pool)
	now := time.Now().UTC()
	_, err = svc.CreditGrant(ctx, quota.CreditGrantRequest{
		WorkspaceID: wsID, QuotaKey: "tasks_monthly", Amount: 450,
		Reason: "credit_pack", RefID: "order-http-wallet", IdemKey: "grant-http-wallet", Now: now,
	})
	require.NoError(t, err)

	p := &webx.Principal{UserID: uid, WorkspaceID: wsID, Role: "member"}
	mux := http.NewServeMux()
	Mount(mux, Deps{Svc: svc, WsMW: withPrincipal(p)})
	w := do(t, mux, p)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body struct {
		Items  []map[string]any               `json:"items"`
		Wallet map[string]quota.CreditBalance `json:"wallet"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.NotNil(t, body.Wallet)
	bal, ok := body.Wallet["tasks_monthly"]
	require.True(t, ok, "wallet projection must expose the granted quota key: %s", w.Body.String())
	assert.Equal(t, int64(450), bal.Available)
	require.Len(t, bal.Lots, 1)
	assert.Equal(t, "credit_pack", bal.Lots[0].Reason)
}
