package components

// Visual-review races across service instances on REAL PostgreSQL (delivery
// audit r3, T3-02 — reproduced by the audit on two independent connections:
// two instances both saw "published, no conclusion", both recorded a first
// visual verdict, and only one survived in the database).
//
// ComponentService's identity lock is per PROCESS. The only arbiter between
// two instances is the database, so every transition in ReviewAndPublish is
// one conditional statement and a statement that matches nothing is
// classified, never forced. These tests pin that with two ComponentService
// instances, each on its own connection pool, driven into the race window
// deterministically: a store wrapper holds each instance right after it
// verified the evidence — i.e. after it read "no conclusion yet" and before
// its transition — until every party has arrived.
//
//   - different PASS conclusions on one pre-gate row: exactly one lands, the
//     other answers 409 E_VIDEO_VARIANT_REVIEWED, one audit record;
//   - PASS against FAIL: the winner decides the row, the loser gets a 409;
//   - the same conclusion twice: both callers get the stored row (the
//     idempotent replay) and the transition is audited once;
//   - a draft row races the same way;
//   - an evidence refresh landing between a conclusion's read and its
//     statement makes the conclusion STALE (409), never the verdict of
//     images nobody saw;
//   - two instances compiling one content: one row, and "created" audited
//     once in total.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"

	videoapp "myproduct/internal/video/app"
)

// The PostgreSQL store states whether a transition statement moved the row.
var _ videoapp.ReviewTransitionRepository = (*PGStore)(nil)

// rendezvous releases every party only once all of them have arrived.
type rendezvous struct {
	mu      sync.Mutex
	arrived int
	parties int
	ready   chan struct{}
}

func newRendezvous(parties int) *rendezvous {
	return &rendezvous{parties: parties, ready: make(chan struct{})}
}

func (r *rendezvous) wait() {
	r.mu.Lock()
	r.arrived++
	if r.arrived == r.parties {
		close(r.ready)
	}
	r.mu.Unlock()
	select {
	case <-r.ready:
	case <-time.After(20 * time.Second):
	}
}

// gatedStore holds the instance under test exactly once — when it opens its
// first evidence image (after the artifacts verified, before the transition)
// — until the rendezvous releases it. hook, when set, runs first, once.
type gatedStore struct {
	storagex.Store
	gate *rendezvous
	hook func()
	once sync.Once
}

func (g *gatedStore) Open(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	rc, obj, err := g.Store.Open(ctx, key)
	if strings.Contains(key, "/review/variants/") {
		g.once.Do(func() {
			if g.hook != nil {
				g.hook()
			}
			g.gate.wait()
		})
	}
	return rc, obj, err
}

// instance is a second ComponentService over the SAME workspace, objects,
// compiler and reviewer, on its OWN connection pool and its own in-process
// locks — what a second process looks like to the database.
func (e *publishEnv) instance(t *testing.T, store storagex.Store) *publishEnv {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	other := &publishEnv{pool: pool, repo: NewPGStore(pool), store: e.store, compiler: e.compiler,
		reviewer: e.reviewer, audit: &memAuditor{}, p: e.p}
	other.svc = videoapp.NewComponentService(other.repo, other.compiler, store, other.audit).WithReviewer(other.reviewer)
	return other
}

// preGate flips a fresh draft-with-evidence row into the pre-gate shape:
// published, report without a conclusion.
func (e *publishEnv) preGate(t *testing.T, c content, draft *videoapp.ComponentVariant) *videoapp.ComponentVariant {
	t.Helper()
	_, err := e.pool.Exec(context.Background(), `UPDATE video_component_variant SET status = 'published'
		WHERE workspace_id = $1 AND variant_hash = $2`, e.p.WorkspaceID, c.derived.VariantHash)
	require.NoError(t, err)
	row := e.dbRow(t, c)
	require.False(t, row.VisuallyVerified())
	return row
}

// conclude submits a conclusion bound to the row's evidence the caller read.
func conclude(e *publishEnv, v *videoapp.ComponentVariant, decision, note string) func() (*videoapp.ComponentVariant, error) {
	digest := evidenceDigestOf(v)
	return func() (*videoapp.ComponentVariant, error) {
		return e.svc.SubmitVisualReview(context.Background(), e.p, v.ID, videoapp.VisualReviewInput{
			Decision: decision, Note: note, EvidenceDigest: digest,
		})
	}
}

type raceResult struct {
	row *videoapp.ComponentVariant
	err error
}

func runRace(a, b func() (*videoapp.ComponentVariant, error)) []raceResult {
	out := make([]raceResult, 2)
	var wg sync.WaitGroup
	for i, call := range []func() (*videoapp.ComponentVariant, error){a, b} {
		wg.Add(1)
		go func(i int, call func() (*videoapp.ComponentVariant, error)) {
			defer wg.Done()
			out[i].row, out[i].err = call()
		}(i, call)
	}
	wg.Wait()
	return out
}

// oneWinner asserts the shape of every two-party race with different
// conclusions: exactly one caller landed its conclusion (a PASS answers with
// the row, a landed FAIL with its sentinel and the rejected row), the other
// was told the row was already reviewed, and nothing else is possible.
func oneWinner(t *testing.T, results []raceResult) (winner, loser raceResult) {
	t.Helper()
	require.Len(t, results, 2)
	accepted := 0
	for _, r := range results {
		landed := r.err == nil || (r.row != nil && r.row.Status == videoapp.VariantStatusRejected &&
			errors.Is(r.err, videoapp.ErrVariantReviewFailed))
		if landed {
			accepted++
			winner = r
			continue
		}
		require.ErrorIs(t, r.err, videoapp.ErrVariantAlreadyReviewed,
			"the loser must be told the row was concluded by somebody else (409), never an internal error")
		loser = r
	}
	require.Equal(t, 1, accepted, "exactly one conclusion may land")
	return winner, loser
}

func visualNote(t *testing.T, v *videoapp.ComponentVariant) (note, decision string) {
	t.Helper()
	var report videoapp.ReviewReport
	require.NoError(t, json.Unmarshal(v.Review, &report))
	require.NotNil(t, report.Visual)
	return report.Visual.Note, string(report.Visual.Decision)
}

func countActions(audits []*memAuditor, action string) int {
	n := 0
	for _, a := range audits {
		for _, recorded := range a.recorded() {
			if recorded == action {
				n++
			}
		}
	}
	return n
}

func TestServiceVisualReviewRace_DifferentPassOnPreGateRow_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)
	row := env.preGate(t, c, draft)

	gate := newRendezvous(2)
	env.svc = videoapp.NewComponentService(env.repo, env.compiler, &gatedStore{Store: env.store, gate: gate}, env.audit).WithReviewer(env.reviewer)
	other := env.instance(t, &gatedStore{Store: env.store, gate: gate})

	results := runRace(conclude(env, row, "pass", "reviewer A: layout and motion are as intended"),
		conclude(other, row, "pass", "reviewer B: the title clips on the contact sheet"))
	winner, _ := oneWinner(t, results)

	final := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusPublished, final.Status)
	assert.True(t, final.VisuallyVerified())
	note, _ := visualNote(t, final)
	winnerNote, _ := visualNote(t, winner.row)
	assert.Equal(t, winnerNote, note, "the database keeps the conclusion that landed, not the last write")
	assert.Equal(t, 1, countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantPublished),
		"one transition, one audit record — across both instances")
}

func TestServiceVisualReviewRace_PassAgainstFailOnPreGateRow_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)
	row := env.preGate(t, c, draft)

	gate := newRendezvous(2)
	env.svc = videoapp.NewComponentService(env.repo, env.compiler, &gatedStore{Store: env.store, gate: gate}, env.audit).WithReviewer(env.reviewer)
	other := env.instance(t, &gatedStore{Store: env.store, gate: gate})

	results := runRace(conclude(env, row, "pass", "reviewer A: looks right"),
		conclude(other, row, "fail", "reviewer B: the subtitle overlaps the title"))
	winner, _ := oneWinner(t, results)

	final := env.dbRow(t, c)
	note, decision := visualNote(t, final)
	winnerNote, winnerDecision := visualNote(t, winner.row)
	assert.Equal(t, winnerNote, note)
	assert.Equal(t, winnerDecision, decision)
	if decision == string(videoapp.ReviewFail) {
		assert.Equal(t, videoapp.VariantStatusRejected, final.Status)
	} else {
		assert.True(t, final.VisuallyVerified(), "a pre-gate row that PASSED is usable; one that FAILED must not stay published")
	}
	assert.Equal(t, 1, countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantPublished)+
		countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantRejected),
		"exactly one transition is audited")
}

func TestServiceVisualReviewRace_SameConclusionIsIdempotent_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)
	row := env.preGate(t, c, draft)

	gate := newRendezvous(2)
	env.svc = videoapp.NewComponentService(env.repo, env.compiler, &gatedStore{Store: env.store, gate: gate}, env.audit).WithReviewer(env.reviewer)
	other := env.instance(t, &gatedStore{Store: env.store, gate: gate})

	results := runRace(conclude(env, row, "pass", "two reviewers, one verdict"),
		conclude(other, row, "pass", "two reviewers, one verdict"))
	for i, r := range results {
		require.NoError(t, r.err, "party %d: the same conclusion is a replay, not a conflict", i)
		require.NotNil(t, r.row)
		assert.Equal(t, videoapp.VariantStatusPublished, r.row.Status)
	}
	final := env.dbRow(t, c)
	assert.True(t, final.VisuallyVerified())
	assert.Equal(t, 1, countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantPublished),
		"the transition is audited once, by the instance whose statement matched")
}

func TestServiceVisualReviewRace_DifferentPassOnDraftRow_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)
	require.Equal(t, videoapp.VariantStatusDraft, draft.Status)

	gate := newRendezvous(2)
	env.svc = videoapp.NewComponentService(env.repo, env.compiler, &gatedStore{Store: env.store, gate: gate}, env.audit).WithReviewer(env.reviewer)
	other := env.instance(t, &gatedStore{Store: env.store, gate: gate})

	results := runRace(conclude(env, draft, "pass", "reviewer A: fine"), conclude(other, draft, "pass", "reviewer B: fine too, different note"))
	oneWinner(t, results)
	final := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusPublished, final.Status)
	assert.Equal(t, 1, countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantPublished))
}

// TestServiceVisualReviewRace_RefreshUnderConclusionIsStale_RealPG: an
// evidence refresh that lands between a conclusion's read and its statement
// changes the digest the conclusion was bound to. The statement must not
// publish: the reviewer looked at images that are no longer the row's.
func TestServiceVisualReviewRace_RefreshUnderConclusionIsStale_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	draft, err := env.compile(t, c, 90)()
	require.NoError(t, err)

	refreshed := false
	gate := newRendezvous(1)
	hook := func() {
		// The refresh lands while the reviewer's conclusion is in flight.
		_, err := env.pool.Exec(context.Background(), `
			UPDATE video_component_variant
			SET review = jsonb_set(review, '{evidenceDigest}', to_jsonb($3::text))
			WHERE workspace_id = $1 AND variant_hash = $2 AND status = 'draft'`,
			env.p.WorkspaceID, c.derived.VariantHash, strings.Repeat("ab", 32))
		require.NoError(t, err)
		refreshed = true
	}
	env.svc = videoapp.NewComponentService(env.repo, env.compiler, &gatedStore{Store: env.store, gate: gate, hook: hook}, env.audit).WithReviewer(env.reviewer)

	_, err = conclude(env, draft, "pass", "reviewer A: looked at the earlier images")()
	require.ErrorIs(t, err, videoapp.ErrReviewEvidenceStale)
	assert.True(t, refreshed)
	final := env.dbRow(t, c)
	assert.Equal(t, videoapp.VariantStatusDraft, final.Status, "a conclusion on superseded evidence publishes nothing")
	assert.False(t, videoapp.ReviewHasVisual(final.Review))
	assert.Equal(t, strings.Repeat("ab", 32), evidenceDigest(t, final), "the refresh's report is intact — it was not overwritten by the stale conclusion")
	assert.Equal(t, []string{videoapp.AuditComponentVariantCreated}, env.audit.recorded())
}

// TestServiceCreateVariantRace_TwoInstancesOneCreationAudit_RealPG: two
// instances compile the same content at once. One row lands, both callers
// see the same id, and "created" is audited ONCE in total: whether a call
// created the row is a fact the database states back (the stored id is the
// one this call minted, or it is not), never a "not found" read that both
// instances can make.
func TestServiceCreateVariantRace_TwoInstancesOneCreationAudit_RealPG(t *testing.T) {
	env := newPublishEnv(t)
	c := env.content(t, "midnight", videoapp.Viewport{Width: 1080, Height: 1920})
	compiled := nodeCompile(t, c.derived, c.bundleDoc, 90)

	gate := newRendezvous(2)
	barrier := &barrierCompiler{compiled: compiled, gate: gate}
	env.svc = videoapp.NewComponentService(env.repo, barrier, env.store, env.audit).WithReviewer(env.reviewer)
	other := env.instance(t, env.store)
	other.svc = videoapp.NewComponentService(other.repo, barrier, other.store, other.audit).WithReviewer(other.reviewer)

	compile := func(e *publishEnv) func() (*videoapp.ComponentVariant, error) {
		return func() (*videoapp.ComponentVariant, error) {
			return e.svc.CreateVariant(context.Background(), e.p, c.source, c.style, c.vp, 30)
		}
	}
	results := runRace(compile(env), compile(other))
	for i, r := range results {
		require.NoError(t, r.err, "party %d", i)
		require.NotNil(t, r.row)
		assert.Equal(t, videoapp.VariantStatusDraft, r.row.Status)
	}
	assert.Equal(t, results[0].row.ID, results[1].row.ID, "one content, one row")
	assert.Equal(t, 1, env.rowCount(t, c))
	assert.Equal(t, 1, countActions([]*memAuditor{env.audit, other.audit}, videoapp.AuditComponentVariantCreated),
		"the creation is audited once across both instances")
}

// barrierCompiler holds every compiling instance inside Compile until all
// parties arrived, so none of them has read "not found" before the others do.
type barrierCompiler struct {
	compiled *videoapp.CompiledVariant
	gate     *rendezvous
}

func (b *barrierCompiler) Compile(context.Context, videoapp.ComponentSource, videoapp.StyleProfile,
	videoapp.Viewport, int) (*videoapp.CompiledVariant, error) {
	b.gate.wait()
	return b.compiled, nil
}
