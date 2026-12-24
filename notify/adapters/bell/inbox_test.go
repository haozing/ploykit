package pgrepo

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/notify/app"
	"github.com/haozing/ploykit/platform/webx"
)

func notificationIDByTitle(t *testing.T, repo *Repo, userID, title string) string {
	t.Helper()
	var id string
	require.NoError(t, repo.pool.QueryRow(context.Background(),
		`SELECT id FROM notification WHERE user_id = $1 AND title = $2 ORDER BY created_at DESC LIMIT 1`,
		userID, title).Scan(&id))
	return id
}

func notificationReadAtA(t *testing.T, repo *Repo, id string) (time.Time, bool) {
	t.Helper()
	var at *time.Time
	require.NoError(t, repo.pool.QueryRow(context.Background(),
		`SELECT read_at FROM notification WHERE id = $1`, id).Scan(&at))
	if at == nil {
		return time.Time{}, false
	}
	return *at, true
}

func TestListInbox_NewestFirstRegardlessOfReadState(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)

	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "oldest"}, base)
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "middle"}, base.Add(time.Minute))
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "newest"}, base.Add(2*time.Minute))

	oldestID := notificationIDByTitle(t, repo, uid, "oldest")
	require.NoError(t, repo.MarkRead(ctx, uid, oldestID))

	list, err := repo.ListInbox(ctx, uid, "", 50)
	require.NoError(t, err)
	require.Len(t, list, 3)
	assert.Equal(t, []string{"newest", "middle", "oldest"}, []string{list[0].Title, list[1].Title, list[2].Title},
		"inbox must be ordered newest-first; read state must not reorder rows")
	require.NotNil(t, list[2].ReadAt, "oldest is the read row")
	assert.Nil(t, list[0].ReadAt)
}

func TestListInboxPage_CursorPagination(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)

	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	for i, title := range []string{"n0", "n1", "n2", "n3", "n4"} {
		mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: title}, base.Add(time.Duration(i)*time.Second))
	}

	page1, err := repo.ListInboxPage(ctx, uid, "", 2, nil)
	require.NoError(t, err)
	require.Len(t, page1, 2)
	assert.Equal(t, []string{"n4", "n3"}, []string{page1[0].Title, page1[1].Title})

	cursor := &app.InboxCursor{Before: page1[1].CreatedAt, BeforeID: page1[1].ID}
	page2, err := repo.ListInboxPage(ctx, uid, "", 2, cursor)
	require.NoError(t, err)
	require.Len(t, page2, 2)
	assert.Equal(t, []string{"n2", "n1"}, []string{page2[0].Title, page2[1].Title})

	cursor = &app.InboxCursor{Before: page2[1].CreatedAt, BeforeID: page2[1].ID}
	page3, err := repo.ListInboxPage(ctx, uid, "", 2, cursor)
	require.NoError(t, err)
	require.Len(t, page3, 1)
	assert.Equal(t, "n0", page3[0].Title)

	// The service validates cursor components before reaching the repo.
	svc := app.NewNotifyService(repo, nil, func() time.Time { return base })
	_, err = svc.InboxPage(ctx, uid, "", 2, &app.InboxCursor{Before: page1[1].CreatedAt, BeforeID: "not-a-uuid"})
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusBadRequest, we.Status)
	assert.Equal(t, webx.CodeValidation, we.Code)
}

func TestMarkRead_IdempotentAndNotFound(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)
	other := seedPrefUser(t, pool)
	now := time.Now().UTC()

	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "mine"}, now)
	id := notificationIDByTitle(t, repo, uid, "mine")

	require.NoError(t, repo.MarkRead(ctx, uid, id))
	_, read := notificationReadAtA(t, repo, id)
	require.True(t, read)

	// Repeating mark-read is idempotent (no error, read_at unchanged).
	firstReadAt, _ := notificationReadAtA(t, repo, id)
	require.NoError(t, repo.MarkRead(ctx, uid, id))
	again, _ := notificationReadAtA(t, repo, id)
	assert.True(t, firstReadAt.Equal(again), "already-read mark must not rewrite read_at")

	// Another user's notification id is reported as not found (no IDOR).
	assert.ErrorIs(t, repo.MarkRead(ctx, other, id), app.ErrNotFound)

	// A valid uuid that does not exist is not found.
	assert.ErrorIs(t, repo.MarkRead(ctx, uid, uuid.NewString()), app.ErrNotFound)

	// Non-uuid ids are rejected as validation errors by the service (never
	// surfaced as a 500 PG 22P02).
	svc := app.NewNotifyService(repo, nil, time.Now)
	err := svc.MarkRead(ctx, uid, "not-a-uuid")
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusBadRequest, we.Status)
	assert.Equal(t, webx.CodeValidation, we.Code)

	err = svc.Archive(ctx, uid, "not-a-uuid")
	require.ErrorAs(t, err, &we)
	assert.Equal(t, webx.CodeValidation, we.Code)
}

func TestMarkAllRead_WorkspaceScopeAndArchived(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)
	wsA, wsB := uuid.NewString(), uuid.NewString()
	seedScopeWorkspace(t, pool, wsA, uid)
	seedScopeWorkspace(t, pool, wsB, uid)
	now := time.Now().UTC().Truncate(time.Second)

	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "global"}, now)
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "a1", Workspace: wsA}, now.Add(time.Second))
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "a2", Workspace: wsA}, now.Add(2*time.Second))
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "b1", Workspace: wsB}, now.Add(3*time.Second))
	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "archived-unread"}, now.Add(4*time.Second))
	archivedID := notificationIDByTitle(t, repo, uid, "archived-unread")
	_, err := pool.Exec(ctx, `UPDATE notification SET archived_at = now() WHERE id = $1`, archivedID)
	require.NoError(t, err)

	// Scoped mark-all-read only touches unread, non-archived rows in wsA.
	require.NoError(t, repo.MarkAllReadInWorkspace(ctx, uid, wsA))
	for title, wantRead := range map[string]bool{
		"global": false, "a1": true, "a2": true, "b1": false, "archived-unread": false,
	} {
		_, read := notificationReadAtA(t, repo, notificationIDByTitle(t, repo, uid, title))
		assert.Equal(t, wantRead, read, title)
	}

	// Whole-inbox mark-all-read marks global + wsB, but never archived rows.
	require.NoError(t, repo.MarkAllRead(ctx, uid))
	for title, wantRead := range map[string]bool{
		"global": true, "a1": true, "a2": true, "b1": true, "archived-unread": false,
	} {
		_, read := notificationReadAtA(t, repo, notificationIDByTitle(t, repo, uid, title))
		assert.Equal(t, wantRead, read, title)
	}
}

func TestArchive_HidesFromInboxAndUnreadCount(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)
	other := seedPrefUser(t, pool)
	now := time.Now().UTC()

	mustInsert(t, repo, app.NotifyInput{UserID: uid, Type: "t", Title: "to-archive"}, now)
	id := notificationIDByTitle(t, repo, uid, "to-archive")

	n, err := repo.UnreadCount(ctx, uid, "")
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, repo.Archive(ctx, uid, id))
	require.NoError(t, repo.Archive(ctx, uid, id), "repeat archive is idempotent")
	assert.ErrorIs(t, repo.Archive(ctx, other, id), app.ErrNotFound, "foreign archive is not found")

	list, err := repo.ListInbox(ctx, uid, "", 50)
	require.NoError(t, err)
	assert.Empty(t, list, "archived rows are excluded from the inbox")

	n, err = repo.UnreadCount(ctx, uid, "")
	require.NoError(t, err)
	assert.Zero(t, n, "archived rows are excluded from the badge count")

	var archivedAt, readAt *time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT archived_at, read_at FROM notification WHERE id = $1`, id).Scan(&archivedAt, &readAt))
	assert.NotNil(t, archivedAt)
	assert.NotNil(t, readAt, "archive stamps read_at when it was NULL")
}

func TestDedupKey_NotifiesOnlyOnce(t *testing.T) {
	repo, pool, closeDB := prefTestDB(t)
	defer closeDB()
	ctx := context.Background()
	uid := seedPrefUser(t, pool)
	now := time.Date(2026, 3, 15, 9, 0, 0, 0, time.UTC)
	svc := app.NewNotifyService(repo, nil, func() time.Time { return now })

	in := app.NotifyInput{UserID: uid, Type: "task_comment", Title: "New comment", DedupKey: "task-1"}
	created, err := svc.NotifyWithResult(ctx, in)
	require.NoError(t, err)
	assert.True(t, created)

	created, err = svc.NotifyWithResult(ctx, in)
	require.NoError(t, err)
	assert.False(t, created, "same dedup key must be reported as not new")
	assert.Equal(t, 1, countNotifs(t, pool, uid, "task_comment"))

	in.DedupKey = "task-2"
	created, err = svc.NotifyWithResult(ctx, in)
	require.NoError(t, err)
	assert.True(t, created, "a different dedup key inserts a new row")
	assert.Equal(t, 2, countNotifs(t, pool, uid, "task_comment"))

	// NotifyOncePerMonth reports "not new" through the WithResult variant too.
	monthly := app.NotifyInput{UserID: uid, Type: "quota_near_limit", Title: "配额将尽"}
	created, err = svc.NotifyOncePerMonthWithResult(ctx, monthly)
	require.NoError(t, err)
	assert.True(t, created)
	created, err = svc.NotifyOncePerMonthWithResult(ctx, monthly)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 1, countNotifs(t, pool, uid, "quota_near_limit"))
}
