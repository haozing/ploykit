package app

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/settings"
)

// DefaultVerifyMetaTTL bounds how stale the injected site_verification_meta
// snapshot can be. A saved admin setting becomes visible within one TTL
// without a restart; the hot document paths read an atomic snapshot instead of
// querying the database on every request.
const DefaultVerifyMetaTTL = time.Second

// verifyMetaSnapshot is one immutable cached value of the provider. entries
// is shared read-only between concurrent requests (renderx only reads it).
type verifyMetaSnapshot struct {
	entries   []renderx.HeadEntry
	fetchedAt time.Time
}

// verifyMetaProvider turns the site_verification_meta setting into renderx
// ExtraHead entries with a short snapshot cache: an atomic fast path plus a
// single-flight refresh (mutex + double check) so concurrent requests never
// stampede the database.
type verifyMetaProvider struct {
	read func(ctx context.Context) (string, error)
	log  *slog.Logger
	// ttl and now are unexported test seams. ttl <= 0 falls back to
	// DefaultVerifyMetaTTL in the constructor; now == nil falls back to
	// time.Now.
	ttl time.Duration
	now func() time.Time

	cur atomic.Pointer[verifyMetaSnapshot]

	// mu serializes refreshes and guards lastBad.
	mu sync.Mutex
	// lastBad is the last invalid stored value we warned about (warn once per
	// distinct invalid value; never logged itself).
	lastBad string
}

func newVerifyMetaProvider(read func(context.Context) (string, error), log *slog.Logger, ttl time.Duration) *verifyMetaProvider {
	if read == nil {
		read = func(context.Context) (string, error) { return "", nil }
	}
	if log == nil {
		log = slog.Default()
	}
	if ttl <= 0 {
		ttl = DefaultVerifyMetaTTL
	}
	return &verifyMetaProvider{read: read, log: log, ttl: ttl, now: time.Now}
}

// storeVerifyMetaReader adapts a lazily-resolved settings.Store to the
// provider's read function. A nil getter or a nil store reads as "not
// configured" so tests and degraded wiring still serve an empty ExtraHead.
func storeVerifyMetaReader(store func() *settings.Store) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if store == nil {
			return "", nil
		}
		s := store()
		if s == nil {
			return "", nil
		}
		return s.SiteVerificationMeta(ctx)
	}
}

func (p *verifyMetaProvider) currentTime() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *verifyMetaProvider) ttlValue() time.Duration {
	if p.ttl <= 0 {
		return DefaultVerifyMetaTTL
	}
	return p.ttl
}

// entries is the renderx HandlerDeps.ExtraHead callback. It returns at most
// one meta entry, recomposed from the parsed name/content pair — the raw
// stored setting is never reflected. A nil provider returns nil.
func (p *verifyMetaProvider) entries(ctx context.Context) []renderx.HeadEntry {
	if p == nil {
		return nil
	}
	if snap := p.cur.Load(); snap != nil && p.currentTime().Sub(snap.fetchedAt) < p.ttlValue() {
		return snap.entries
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Double-check under the lock: a concurrent caller may have refreshed
	// while we were waiting (single-flight).
	if snap := p.cur.Load(); snap != nil && p.currentTime().Sub(snap.fetchedAt) < p.ttlValue() {
		return snap.entries
	}
	entries := p.refreshLocked(ctx)
	p.cur.Store(&verifyMetaSnapshot{entries: entries, fetchedAt: p.currentTime()})
	return entries
}

// refreshLocked performs the read + parse under p.mu. A read error keeps the
// last good snapshot (with a warning) and still refreshes the timestamp so a
// broken database is not hammered every request; an invalid stored value
// emits nothing and warns once per distinct value.
func (p *verifyMetaProvider) refreshLocked(ctx context.Context) []renderx.HeadEntry {
	raw, err := p.read(ctx)
	if err != nil {
		if snap := p.cur.Load(); snap != nil {
			p.log.Warn("site_verification_meta 刷新失败，沿用上一份快照", "err", err)
			return snap.entries
		}
		p.log.Warn("site_verification_meta 读取失败，本次不注入", "err", err)
		return nil
	}
	if strings.TrimSpace(raw) == "" {
		p.lastBad = ""
		return nil
	}
	// The admin PUT path stores the normalized `name|content` pair, but the
	// env fallback SITE_VERIFICATION_META also accepts the paste form
	// (`<meta name="…" content="…">`). Run the same normalization before
	// parsing; invalid input falls through and is rejected by the parse.
	norm := settings.Normalize(settings.KeySiteVerificationMeta, raw)
	name, content, perr := settings.ParseVerificationMeta(norm)
	if perr != nil {
		if p.lastBad != raw {
			p.lastBad = raw
			p.log.Warn("site_verification_meta 存储值无效，已忽略（不注入 head）", "err", perr)
		}
		return nil
	}
	p.lastBad = ""
	return []renderx.HeadEntry{{
		Tag:   "meta",
		Attrs: map[string]string{"name": name, "content": content},
	}}
}
