package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haozing/ploykit/platform/webx"
)

var ErrNotFound = errors.New("not found")

type Notification struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Link      string     `json:"link,omitempty"`
	Workspace string     `json:"workspace_id,omitempty"`
	Count     int        `json:"count"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type NotifyInput struct {
	UserID string
	Type   string
	Title  string
	Body   string

	// Link is the optional click target opened when the user clicks the
	// notification. Contract: either an in-app path starting with a single
	// "/" (never "//", which browsers treat as protocol-relative), or an
	// absolute http(s) URL. Other schemes (javascript:, data:, …) are
	// rejected by Notify/NotifyOncePerMonth so no downstream onNavigate
	// implementation can be tricked into executing them.
	Link string

	// Workspace is the optional workspace dimension (F8): empty = user-global
	// notification (the framework bell model); set = the notification belongs to
	// that workspace's scoped inbox. Note dedup: uq_notification_dedup keys on
	// (user_id, dedup_key) — per-workspace dedup requires the workspace id inside
	// the DedupKey itself.
	Workspace string

	DedupKey string

	OncePerMonth bool
}

type Clock func() time.Time

type Repo interface {
	Insert(ctx context.Context, n NotifyInput, now time.Time) (isNew bool, err error)

	// ListInbox / UnreadCount take an optional workspaceID filter: empty lists the
	// whole user inbox (bell semantics), non-empty restricts to that workspace.
	ListInbox(ctx context.Context, userID, workspaceID string, limit int) ([]Notification, error)

	UnreadCount(ctx context.Context, userID, workspaceID string) (int, error)

	MarkRead(ctx context.Context, userID, notificationID string) error
	MarkAllRead(ctx context.Context, userID string) error

	Archive(ctx context.Context, userID, notificationID string) error
}

// InboxCursor is a keyset-pagination position over the (created_at DESC, id
// DESC) inbox ordering: a page returns notifications strictly older than
// (Before, BeforeID). It is an opaque cursor assembled by the caller from the
// last item of the previous page.
type InboxCursor struct {
	Before   time.Time
	BeforeID string
}

// PageRepo is an optional Repo extension supporting keyset pagination.
// ListInbox remains the compatibility entry point; Pgrepo implements both.
type PageRepo interface {
	ListInboxPage(ctx context.Context, userID, workspaceID string, limit int, cursor *InboxCursor) ([]Notification, error)
}

// ScopedMarkAllReadRepo is an optional Repo extension supporting the F8
// workspace filter on mark-all-read (empty workspaceID = the user's whole
// inbox, matching ListInbox/UnreadCount).
type ScopedMarkAllReadRepo interface {
	MarkAllReadInWorkspace(ctx context.Context, userID, workspaceID string) error
}

// EmailSender is the minimal outbound email port NotifyService consumes — the
// generic Send only. The identity domain's templated sends (login code,
// invite, password reset, verification) belong to identity/app.EmailSender;
// concrete adapters implement both.
type EmailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// EmailKeyedSender is an optional EmailSender extension for providers with
// server-side idempotency (e.g. Resend's Idempotency-Key header). When the
// configured sender implements it, the Send*Once methods pass the caller's
// key through; otherwise they degrade to a plain Send (no dedup guarantee).
type EmailKeyedSender interface {
	SendWithKey(ctx context.Context, key, to, subject, body string) error
}

type NotifyService struct {
	repo  Repo
	mail  EmailSender
	now   Clock
	prefs PrefGate

	// emailFailClosed flips the email preference gate's failure policy from
	// fail-open (default) to fail-closed; see WithEmailGateFailClosed.
	emailFailClosed bool
}

func NewNotifyService(repo Repo, mail EmailSender, now Clock) *NotifyService {
	return &NotifyService{repo: repo, mail: mail, now: now}
}

// Notify inserts an in-app notification (after the in-app preference gate),
// returning only an error. Callers that need to distinguish "a new row was
// created" from "skipped by the preference gate or deduplicated" should use
// NotifyWithResult.
func (s *NotifyService) Notify(ctx context.Context, input NotifyInput) error {
	_, err := s.NotifyWithResult(ctx, input)
	return err
}

// NotifyWithResult is Notify plus the insert outcome: created is true iff a
// new notification row was inserted. It is false when the user's in-app
// preference gate suppressed the notification or a DedupKey / OncePerMonth
// unique index collapsed it into an existing row (reported as nil error, "not
// new").
func (s *NotifyService) NotifyWithResult(ctx context.Context, input NotifyInput) (bool, error) {
	if err := validateNotifyInput(input); err != nil {
		return false, err
	}
	if !s.inAppAllowed(ctx, input.UserID, input.Type) {
		return false, nil
	}
	now := s.now()

	if input.DedupKey != "" {
		input.DedupKey = input.Type + ":" + input.DedupKey
		input.OncePerMonth = false
	}
	isNew, err := s.repo.Insert(ctx, input, now)
	if err != nil {
		return false, err
	}
	return isNew, nil
}

// NotifyOncePerMonth inserts at most one notification per (user, type,
// calendar month UTC); a conflicting insert is reported as "not new" with a
// nil error. Use NotifyOncePerMonthWithResult to observe that outcome.
func (s *NotifyService) NotifyOncePerMonth(ctx context.Context, input NotifyInput) error {
	_, err := s.NotifyOncePerMonthWithResult(ctx, input)
	return err
}

// NotifyOncePerMonthWithResult is NotifyOncePerMonth plus the insert outcome
// (created false when suppressed by the in-app preference gate or when the
// month's row already exists).
func (s *NotifyService) NotifyOncePerMonthWithResult(ctx context.Context, input NotifyInput) (bool, error) {
	if err := validateNotifyInput(input); err != nil {
		return false, err
	}
	if !s.inAppAllowed(ctx, input.UserID, input.Type) {
		return false, nil
	}
	input.DedupKey = ""
	input.OncePerMonth = true
	return s.repo.Insert(ctx, input, s.now())
}

func (s *NotifyService) Inbox(ctx context.Context, userID, workspaceID string, limit int) ([]Notification, error) {
	return s.InboxPage(ctx, userID, workspaceID, limit, nil)
}

// InboxPage is Inbox with optional keyset pagination. cursor selects items
// strictly older than the cursor in the (created_at DESC, id DESC) ordering;
// nil returns the newest page. Repos implementing PageRepo are queried with
// the cursor; legacy repos reject a non-nil cursor with E_VALIDATION.
func (s *NotifyService) InboxPage(ctx context.Context, userID, workspaceID string, limit int, cursor *InboxCursor) ([]Notification, error) {
	if workspaceID != "" {
		if _, err := uuid.Parse(workspaceID); err != nil {
			return nil, webx.NewValidation("workspace_id must be a uuid")
		}
	}
	if cursor != nil {
		if cursor.Before.IsZero() || cursor.BeforeID == "" {
			return nil, webx.NewValidation("cursor requires both before_created_at and before_id")
		}
		if _, err := uuid.Parse(cursor.BeforeID); err != nil {
			return nil, webx.NewValidation("before_id must be a uuid")
		}
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if paged, ok := s.repo.(PageRepo); ok {
		return paged.ListInboxPage(ctx, userID, workspaceID, limit, cursor)
	}
	if cursor != nil {
		return nil, webx.NewValidation("cursor pagination is not supported by the configured repo")
	}
	return s.repo.ListInbox(ctx, userID, workspaceID, limit)
}

func (s *NotifyService) Badge(ctx context.Context, userID, workspaceID string) (int, error) {
	if workspaceID != "" {
		if _, err := uuid.Parse(workspaceID); err != nil {
			return 0, webx.NewValidation("workspace_id must be a uuid")
		}
	}
	return s.repo.UnreadCount(ctx, userID, workspaceID)
}

func (s *NotifyService) MarkRead(ctx context.Context, userID, id string) error {
	if err := validateNotificationID(id); err != nil {
		return err
	}
	return s.repo.MarkRead(ctx, userID, id)
}

// MarkAllRead marks every unread, non-archived notification in the user's
// whole inbox as read (all workspaces plus global). For the F8 workspace-
// scoped variant use MarkAllReadInWorkspace.
func (s *NotifyService) MarkAllRead(ctx context.Context, userID string) error {
	return s.MarkAllReadInWorkspace(ctx, userID, "")
}

// MarkAllReadInWorkspace marks unread, non-archived notifications as read,
// optionally restricted to one workspace (empty workspaceID = whole inbox,
// matching Inbox/Badge). Repos without ScopedMarkAllReadRepo support reject a
// non-empty workspaceID with E_UNAVAILABLE.
func (s *NotifyService) MarkAllReadInWorkspace(ctx context.Context, userID, workspaceID string) error {
	if workspaceID != "" {
		if _, err := uuid.Parse(workspaceID); err != nil {
			return webx.NewValidation("workspace_id must be a uuid")
		}
	}
	if scoped, ok := s.repo.(ScopedMarkAllReadRepo); ok {
		return scoped.MarkAllReadInWorkspace(ctx, userID, workspaceID)
	}
	if workspaceID != "" {
		return webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable, "workspace-scoped mark-all-read not supported by the configured repo")
	}
	return s.repo.MarkAllRead(ctx, userID)
}

func (s *NotifyService) Archive(ctx context.Context, userID, id string) error {
	if err := validateNotificationID(id); err != nil {
		return err
	}
	return s.repo.Archive(ctx, userID, id)
}

func validateNotificationID(id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return webx.NewValidation("notification id must be a uuid")
	}
	return nil
}

func validateNotifyInput(in NotifyInput) error {
	if _, err := uuid.Parse(in.UserID); err != nil {
		return webx.NewValidation("user_id must be a uuid")
	}
	if strings.TrimSpace(in.Type) == "" || len(in.Type) > 64 {
		return webx.NewValidation("type required (<=64 chars)")
	}
	if strings.TrimSpace(in.Title) == "" {
		return webx.NewValidation("title required")
	}
	if len(in.Title) > 200 {
		return webx.NewValidation("title too long (<=200 chars)")
	}
	if in.Workspace != "" {
		if _, err := uuid.Parse(in.Workspace); err != nil {
			return webx.NewValidation("workspace_id must be a uuid")
		}
	}
	if in.Link != "" && !validNotificationLink(in.Link) {
		return webx.NewValidation("link must be an in-app path (/...) or an http(s) URL")
	}
	return nil
}

func validNotificationLink(link string) bool {
	if len(link) > 2048 || strings.ContainsAny(link, "\r\n") {
		return false
	}
	if strings.HasPrefix(link, "/") {
		return !strings.HasPrefix(link, "//")
	}
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	default:
		return false
	}
}

// SendEmail sends TRANSACTIONAL email (bypasses preference gates). The send
// has no persistence or dedup: callers that may retry should use SendEmailOnce
// with a stable idempotency key.
func (s *NotifyService) SendEmail(ctx context.Context, to, subject, body string) error {
	return s.send(ctx, "", to, subject, body)
}

// SendEmailOnce is SendEmail with an idempotency key. If the configured
// adapter implements EmailKeyedSender (Resend does), the key is forwarded to
// the provider so a retry inside its idempotency window does not resend.
// Adapters without provider-side idempotency (SMTP) fall back to a plain send.
func (s *NotifyService) SendEmailOnce(ctx context.Context, idemKey, to, subject, body string) error {
	return s.send(ctx, idemKey, to, subject, body)
}

// SendTypeEmail sends NOTIFICATION email through the user's per-type email
// preference gate. The gate is only active after WithPrefGate is wired: with
// no gate configured every send is allowed; if the preference store errors the
// gate fails OPEN (email sent, warning logged) unless WithEmailGateFailClosed
// was set. There is no persistence or dedup — use SendTypeEmailOnce when
// retries are possible.
func (s *NotifyService) SendTypeEmail(ctx context.Context, userID, typ, to, subject, body string) error {
	return s.SendTypeEmailOnce(ctx, userID, typ, to, subject, body, "")
}

// SendTypeEmailOnce is SendTypeEmail with an idempotency key (see
// EmailKeyedSender / SendEmailOnce). When the key is empty it is a plain send.
func (s *NotifyService) SendTypeEmailOnce(ctx context.Context, userID, typ, to, subject, body, idemKey string) error {
	if s.mail == nil {
		return nil
	}
	if !s.emailAllowed(ctx, userID, typ) {
		return nil
	}
	return s.send(ctx, idemKey, to, subject, body)
}

func (s *NotifyService) send(ctx context.Context, idemKey, to, subject, body string) error {
	if s.mail == nil {
		return nil
	}
	if idemKey != "" {
		if keyed, ok := s.mail.(EmailKeyedSender); ok {
			return keyed.SendWithKey(ctx, idemKey, to, subject, body)
		}
	}
	return s.mail.Send(ctx, to, subject, body)
}
