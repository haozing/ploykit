package app

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/webx"
)

var (
	ErrNotFound = errors.New("admin: target user not found")
	// ErrAdminTarget is returned when a destructive lifecycle write targets
	// another platform admin (same policy as UserOpsService.notAdminTarget).
	ErrAdminTarget = errors.New("admin: cannot target another platform admin")
	// ErrLastAdmin is returned when a write would remove the last active
	// platform admin (demote or disable), which would leave the platform
	// without a usable admin surface.
	ErrLastAdmin = errors.New("admin: cannot remove the last active platform admin")
	// ErrUserDeleted is returned when a lifecycle write targets a soft-deleted
	// account: deletion is a terminal state and must not be resurrected.
	ErrUserDeleted = errors.New("admin: account is deleted")
)

type PlatformStats struct {
	TotalUsers      int `json:"total_users"`
	ActiveUsers     int `json:"active_users"`
	TotalWorkspaces int `json:"total_workspaces"`
	PaidWorkspaces  int `json:"paid_workspaces"`
	NewUsers7d      int `json:"new_users_7d"`
	NewUsers30d     int `json:"new_users_30d"`
}

type AdminUser struct {
	ID              string     `json:"id"`
	Email           string     `json:"email"`
	DisplayName     string     `json:"display_name"`
	Status          string     `json:"status"`
	IsPlatformAdmin bool       `json:"is_platform_admin"`
	EmailVerified   bool       `json:"email_verified"`
	CreatedAt       time.Time  `json:"created_at"`
	LastLoginAt     *time.Time `json:"last_login_at,omitempty"`
}

type AdminWorkspace struct {
	ID         string    `json:"id"`
	Slug       string    `json:"slug"`
	Name       string    `json:"name"`
	PlanCode   string    `json:"plan_code"`
	MemberCnt  int       `json:"member_count"`
	OwnerEmail *string   `json:"owner_email,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

type AuditEntry struct {
	ID            string         `json:"id"`
	WorkspaceID   string         `json:"workspace_id,omitempty"`
	ActorType     string         `json:"actor_type"`
	ActorID       string         `json:"actor_id,omitempty"`
	ActorSnapshot map[string]any `json:"actor_snapshot"`
	Action        string         `json:"action"`
	ResourceType  string         `json:"resource_type"`
	ResourceID    string         `json:"resource_id,omitempty"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     time.Time      `json:"created_at"`
}

type AnalyticsSummary struct {
	EventType string    `json:"event_type"`
	Count     int       `json:"count"`
	LastAt    time.Time `json:"last_at"`
}

type Clock func() time.Time

type Auditor interface {
	Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any)
}

type Repo interface {
	GetStats(ctx context.Context) (*PlatformStats, error)
	ListUsers(ctx context.Context, q, status string, limit, offset int) ([]AdminUser, error)

	CountUsers(ctx context.Context, q, status string) (int, error)

	SetUserStatus(ctx context.Context, userID, status string) error
	SetPlatformAdmin(ctx context.Context, userID string, isAdmin bool) error
	GetUserByID(ctx context.Context, userID string) (AdminUser, bool, error)

	ListWorkspaces(ctx context.Context, q string, limit, offset int) ([]AdminWorkspace, error)

	CountWorkspaces(ctx context.Context, q string) (int, error)

	GetWorkspaceByID(ctx context.Context, id string) (AdminWorkspace, bool, error)

	ListWorkspaceMembers(ctx context.Context, workspaceID string) ([]WsMember, error)

	ListAudit(ctx context.Context, workspaceID string, limit int) ([]AuditEntry, error)

	QueryAudit(ctx context.Context, q audit.ListQuery) ([]AuditEntry, int, error)

	UserIDsByEmailPrefix(ctx context.Context, emailPrefix string, limit int) ([]string, error)

	QueryAuditExt(ctx context.Context, q audit.ListQuery, actorIDs []string) ([]AuditEntry, int, error)

	ExportAuditCSV(ctx context.Context, q audit.ListQuery, actorIDs []string, maxRows int, w io.Writer) (truncated bool, err error)

	ExportUserdata(ctx context.Context, userID string) (map[string]any, error)

	ListSSOProviders(ctx context.Context) ([]SSOProviderRow, error)

	AnalyticsSummary(ctx context.Context, since time.Time) ([]AnalyticsSummary, error)
}

type SessionRevoker interface {
	RevokeAllUserSessions(ctx context.Context, userID string) error
}

// PlanChanger is the narrow admin→billing port for changing a workspace's
// plan. The billing domain owns the write (transactional hooks, subscription
// bookkeeping and the admin.plan_change audit row); admin never writes
// workspace.plan_code or subscription_event itself.
type PlanChanger interface {
	ChangePlan(ctx context.Context, actor *webx.Principal, workspaceID, toPlan string) error
}

// TxAuditor is the optional transactional form of Auditor. When the wired
// auditor implements it (the app composition layer passes its audit.Recorder
// adapter), admin lifecycle writes and their audit row commit or roll back
// together instead of leaving a "business applied, audit lost" window.
type TxAuditor interface {
	RecordTx(ctx context.Context, tx pgx.Tx, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) error
}

// UserLifecycleTx is the optional transactional extension of Repo used by
// AdminService for status/role changes: the guarded write, session revocation
// and the audit row run in one transaction. Repositories that do not
// implement it keep the legacy non-transactional path.
type UserLifecycleTx interface {
	SetUserStatusTx(ctx context.Context, userID, status string, inTx func(ctx context.Context, tx pgx.Tx) error) error
	SetPlatformAdminTx(ctx context.Context, userID string, isAdmin bool, inTx func(ctx context.Context, tx pgx.Tx) error) error
}

// PrefixAuditor is the optional repository extension that resolves an actor
// email prefix inside SQL (actor_id IN (SELECT id FROM "user" WHERE email
// ILIKE prefix || '%')), so broad prefixes are never truncated to a fixed
// account id list. Repositories without it keep the legacy materialization
// path.
type PrefixAuditor interface {
	QueryAuditExtPrefix(ctx context.Context, q audit.ListQuery, emailPrefix string) ([]AuditEntry, int, error)
	ExportAuditCSVPrefix(ctx context.Context, q audit.ListQuery, emailPrefix string, maxRows int, w io.Writer) (truncated bool, err error)
}
