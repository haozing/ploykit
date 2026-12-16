package content

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/webx"
)

// DefaultFeedLimit is the maximum number of entries one feed document carries
// (newest first). Export it so callers can document/assert the cap without
// duplicating the number.
const DefaultFeedLimit = 50

const (
	feedContentTypeRSS  = "application/rss+xml; charset=utf-8"
	feedContentTypeJSON = "application/feed+json; charset=utf-8"
	feedCacheControl    = "public, max-age=60"
	jsonFeedVersion     = "https://jsonfeed.org/version/1.1"
)

// FeedItem is the public projection a feed exposes for one published entry.
// It deliberately carries no body content: only metadata plus the summary
// (excerpt, falling back to description when the excerpt is empty).
type FeedItem struct {
	Slug        string
	Title       string
	Excerpt     string
	Description string
	Tags        []string
	Lang        string
	PublishedAt *time.Time
}

func (it FeedItem) summary() string {
	if strings.TrimSpace(it.Excerpt) != "" {
		return it.Excerpt
	}
	return it.Description
}

// FeedMeta carries the channel-level metadata for one collection/language
// feed. BasePath/Lang/DefaultLang/SiteURL mirror RouteOptions; Title and
// Description are optional overrides with sensible defaults.
type FeedMeta struct {
	Collection  string
	BasePath    string
	Lang        string
	DefaultLang string
	SiteURL     string
	Title       string
	Description string
}

func (m FeedMeta) effectiveTitle() string {
	if strings.TrimSpace(m.Title) != "" {
		return m.Title
	}
	return m.Collection
}

func (m FeedMeta) effectiveDescription() string {
	if strings.TrimSpace(m.Description) != "" {
		return m.Description
	}
	if m.Collection == "" {
		return "Latest entries"
	}
	return "Latest " + m.Collection + " entries"
}

func (m FeedMeta) homeURL() string {
	return absoluteURL(m.SiteURL, IndexPath(m.BasePath, m.Lang, m.DefaultLang))
}

func (m FeedMeta) feedURL(ext string) string {
	return absoluteURL(m.SiteURL, feedPath(m.BasePath, m.Lang, m.DefaultLang, ext))
}

func (m FeedMeta) itemURL(slug string) string {
	return absoluteURL(m.SiteURL, DetailPath(m.BasePath, m.Lang, slug, m.DefaultLang))
}

// feedPath is the single source of feed URL shapes: <base>/feed.<ext> for the
// default language and <base>/lang/<lang>/feed.<ext> for other languages.
func feedPath(base, lang, defaultLang, ext string) string {
	base = cleanBase(base)
	if lang == "" || lang == defaultLang {
		return base + "/feed." + ext
	}
	return base + "/lang/" + lang + "/feed." + ext
}

func absoluteURL(siteURL, path string) string {
	siteURL = strings.TrimRight(strings.TrimSpace(siteURL), "/")
	if siteURL == "" {
		return path
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return siteURL + path
}

// --- Renderers ------------------------------------------------------------

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Language    string    `xml:"language,omitempty"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string   `xml:"title"`
	Link        string   `xml:"link"`
	GUID        rssGUID  `xml:"guid"`
	PubDate     string   `xml:"pubDate,omitempty"`
	Description string   `xml:"description"`
	Categories  []rssTag `xml:"category"`
}

type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type rssTag string

// RenderRSS renders an RSS 2.0 document for one collection/language feed.
// The XML encoder escapes all text and attribute values, so titles and
// descriptions containing markup characters stay valid XML.
func RenderRSS(meta FeedMeta, items []FeedItem) ([]byte, error) {
	feed := rssFeed{
		Version: "2.0",
		Channel: rssChannel{
			Title:       meta.effectiveTitle(),
			Link:        meta.homeURL(),
			Description: meta.effectiveDescription(),
			Language:    meta.Lang,
		},
	}
	if len(items) > 0 {
		feed.Channel.Items = make([]rssItem, 0, len(items))
	}
	for _, it := range items {
		link := meta.itemURL(it.Slug)
		item := rssItem{
			Title:       it.Title,
			Link:        link,
			GUID:        rssGUID{IsPermaLink: "true", Value: link},
			Description: it.summary(),
		}
		if it.PublishedAt != nil {
			item.PubDate = it.PublishedAt.UTC().Format(time.RFC1123Z)
		}
		for _, tag := range it.Tags {
			if strings.TrimSpace(tag) != "" {
				item.Categories = append(item.Categories, rssTag(tag))
			}
		}
		feed.Channel.Items = append(feed.Channel.Items, item)
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(feed); err != nil {
		return nil, fmt.Errorf("content: render rss: %w", err)
	}
	if err := enc.Flush(); err != nil {
		return nil, fmt.Errorf("content: render rss: %w", err)
	}
	return buf.Bytes(), nil
}

type jsonFeed struct {
	Version     string         `json:"version"`
	Title       string         `json:"title"`
	HomePageURL string         `json:"home_page_url"`
	FeedURL     string         `json:"feed_url"`
	Description string         `json:"description,omitempty"`
	Language    string         `json:"language,omitempty"`
	Items       []jsonFeedItem `json:"items"`
}

type jsonFeedItem struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	Title         string   `json:"title"`
	ContentText   string   `json:"content_text"`
	DatePublished string   `json:"date_published,omitempty"`
	Tags          []string `json:"tags,omitempty"`
}

// RenderJSONFeed renders a JSON Feed 1.1 document for one collection/language
// feed. encoding/json handles every string escape; an empty feed still emits
// "items": [] rather than null.
func RenderJSONFeed(meta FeedMeta, items []FeedItem) ([]byte, error) {
	feed := jsonFeed{
		Version:     jsonFeedVersion,
		Title:       meta.effectiveTitle(),
		HomePageURL: meta.homeURL(),
		FeedURL:     meta.feedURL("json"),
		Description: meta.effectiveDescription(),
		Language:    meta.Lang,
		Items:       make([]jsonFeedItem, 0, len(items)),
	}
	for _, it := range items {
		link := meta.itemURL(it.Slug)
		ji := jsonFeedItem{
			ID:          link,
			URL:         link,
			Title:       it.Title,
			ContentText: it.summary(),
		}
		if it.PublishedAt != nil {
			ji.DatePublished = it.PublishedAt.UTC().Format(time.RFC3339)
		}
		tags := make([]string, 0, len(it.Tags))
		for _, tag := range it.Tags {
			if strings.TrimSpace(tag) != "" {
				tags = append(tags, tag)
			}
		}
		if len(tags) > 0 {
			ji.Tags = tags
		}
		feed.Items = append(feed.Items, ji)
	}
	body, err := json.Marshal(feed)
	if err != nil {
		return nil, fmt.Errorf("content: render json feed: %w", err)
	}
	return body, nil
}

// --- HTTP surface ---------------------------------------------------------

type feedFormat int

const (
	feedFormatRSS feedFormat = iota
	feedFormatJSON
)

type feedHandler struct {
	pool  PoolFunc
	opts  RouteOptions
	cols  []Collection
	limit int
}

// MountFeeds registers the RSS 2.0 and JSON Feed 1.1 endpoints for every
// configured collection:
//
//	GET <base>/feed.xml, <base>/feed.json                     (default language)
//	GET <base>/lang/{lang}/feed.xml, .../feed.json            (MultiLang only)
//
// Routes are registered by exact pattern per collection, so an unknown
// collection/format is a mux 404. Non-GET/HEAD requests answer 405 with an
// Allow header. Configuration mistakes panic at boot, matching MountIngest and
// MountAdmin.
func MountFeeds(mux webx.Router, pool PoolFunc, opts RouteOptions) {
	if mux == nil {
		panic("content: MountFeeds requires a Router")
	}
	if pool == nil {
		panic("content: MountFeeds requires a PoolFunc")
	}
	opts, cols, err := normalizeFeedOptions(opts)
	if err != nil {
		panic("content: MountFeeds: " + err.Error())
	}
	if len(cols) == 0 {
		panic("content: MountFeeds requires RouteOptions.Collections")
	}
	h := newFeedHandler(pool, opts, cols, DefaultFeedLimit)
	for _, col := range cols {
		mux.Handle("GET "+col.BasePath+"/feed.xml", h)
		mux.Handle("GET "+col.BasePath+"/feed.json", h)
		if opts.MultiLang {
			mux.Handle("GET "+col.BasePath+"/lang/{lang}/feed.xml", h)
			mux.Handle("GET "+col.BasePath+"/lang/{lang}/feed.json", h)
		}
	}
}

// FeedHandler returns an http.Handler serving every configured collection's
// RSS/JSON feed, resolving collection and language from the request path.
// MountFeeds registers it per pattern; products/test harnesses that mount
// routes themselves can use it directly. Unknown paths, unknown collections,
// unsupported formats, the default language under /lang/:lang, and language
// paths when MultiLang=false all answer 404 — the same semantics as the public
// renderx loaders.
func FeedHandler(pool PoolFunc, opts RouteOptions) http.Handler {
	if pool == nil {
		panic("content: FeedHandler requires a PoolFunc")
	}
	opts, cols, err := normalizeFeedOptions(opts)
	if err != nil {
		panic("content: FeedHandler: " + err.Error())
	}
	if len(cols) == 0 {
		panic("content: FeedHandler requires RouteOptions.Collections")
	}
	return newFeedHandler(pool, opts, cols, DefaultFeedLimit)
}

func newFeedHandler(pool PoolFunc, opts RouteOptions, cols []Collection, limit int) *feedHandler {
	if limit < 1 {
		limit = DefaultFeedLimit
	}
	return &feedHandler{pool: pool, opts: opts, cols: cols, limit: limit}
}

func normalizeFeedOptions(opts RouteOptions) (RouteOptions, []Collection, error) {
	if opts.DefaultLang == "" {
		opts.DefaultLang = DefaultLang
	}
	if opts.SiteLang == "" {
		opts.SiteLang = opts.DefaultLang
	}
	cols, err := NormalizeCollections(opts.Collections)
	if err != nil {
		return RouteOptions{}, nil, err
	}
	return opts, cols, nil
}

func (h *feedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	col, lang, format, ok := h.resolve(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}

	ctx := r.Context()
	db, err := h.pool(ctx)
	if err != nil {
		slog.Error("content: feed database unavailable", "collection", col.Key, "lang", lang, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	items, err := loadFeedItems(ctx, db, col.Key, lang, h.limit)
	if err != nil {
		slog.Error("content: feed query failed", "collection", col.Key, "lang", lang, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	meta := FeedMeta{
		Collection:  col.Key,
		BasePath:    col.BasePath,
		Lang:        lang,
		DefaultLang: h.opts.DefaultLang,
		SiteURL:     h.opts.SiteURL,
	}
	var contentType string
	var body []byte
	if format == feedFormatRSS {
		body, err = RenderRSS(meta, items)
		contentType = feedContentTypeRSS
	} else {
		body, err = RenderJSONFeed(meta, items)
		contentType = feedContentTypeJSON
	}
	if err != nil {
		slog.Error("content: feed render failed", "collection", col.Key, "lang", lang, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", feedCacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(body)
}

func (h *feedHandler) resolve(path string) (Collection, string, feedFormat, bool) {
	var format feedFormat
	var prefix string
	switch {
	case strings.HasSuffix(path, "/feed.xml"):
		format = feedFormatRSS
		prefix = strings.TrimSuffix(path, "/feed.xml")
	case strings.HasSuffix(path, "/feed.json"):
		format = feedFormatJSON
		prefix = strings.TrimSuffix(path, "/feed.json")
	default:
		return Collection{}, "", 0, false
	}
	// Exact base path first so a collection whose base path itself contains
	// "/lang/" is not mistaken for a language prefix.
	if col, ok := h.collectionByBase(prefix); ok {
		return col, h.opts.DefaultLang, format, true
	}
	i := strings.LastIndex(prefix, "/lang/")
	if i < 0 {
		return Collection{}, "", 0, false
	}
	base, lang := prefix[:i], prefix[i+len("/lang/"):]
	col, ok := h.collectionByBase(base)
	if !ok {
		return Collection{}, "", 0, false
	}
	// Non-default languages only exist as routes when MultiLang is enabled,
	// must be well-formed, and the default language never lives under /lang/.
	if !h.opts.MultiLang || lang == h.opts.DefaultLang || !ValidLang(lang) {
		return Collection{}, "", 0, false
	}
	return col, lang, format, true
}

func (h *feedHandler) collectionByBase(base string) (Collection, bool) {
	for _, col := range h.cols {
		if col.BasePath == base {
			return col, true
		}
	}
	return Collection{}, false
}

// loadFeedItems queries only the feed columns (never content/template/data) for
// published entries, newest first. NULL published_at sorts last and is kept
// for feeds without a timestamp rather than silently dropped.
func loadFeedItems(ctx context.Context, pool *pgxpool.Pool, collection, lang string, limit int) ([]FeedItem, error) {
	if limit < 1 {
		limit = DefaultFeedLimit
	}
	rows, err := pool.Query(ctx,
		`SELECT slug, title, excerpt, description, tags, lang, published_at
		 FROM content_entry
		 WHERE collection=$1 AND lang=$2 AND status='published'
		 ORDER BY published_at DESC NULLS LAST, id DESC
		 LIMIT $3`, collection, lang, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FeedItem, 0)
	for rows.Next() {
		var it FeedItem
		var published *time.Time
		if err := rows.Scan(&it.Slug, &it.Title, &it.Excerpt, &it.Description, &it.Tags, &it.Lang, &published); err != nil {
			return nil, err
		}
		if it.Tags == nil {
			it.Tags = []string{}
		}
		it.PublishedAt = published
		out = append(out, it)
	}
	return out, rows.Err()
}
