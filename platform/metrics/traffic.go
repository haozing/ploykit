package metrics

import (
	"net/http"
	"regexp"
	"strings"
)

// Traffic counting for the public/rendered surface: how much traffic came
// from crawlers vs humans, what serving layer answered (cache hit vs
// on-the-spot render), and whether crawlers got errors. This is the
// server-side SEO observation that third-party analytics structurally cannot
// provide — a script beacon never runs for a crawler. Counts are anonymous
// and carry no per-request storage: labels are bounded classes, never paths
// or user agents (per-page detail is deliberately absent here; that is the
// deferred visitor-analytics product, see docs/visitor-analytics.md).
const (
	MetricTrafficRequests = "ploykit_traffic_requests"

	// MetricTrafficCrawlers is the whitelist-only crawler breakdown: one
	// increment per request with labels {crawler,tier,status}. crawler is one
	// of the Crawler* constants or CrawlerOther — never a raw User-Agent,
	// path, query or host — so the series cardinality stays bounded.
	MetricTrafficCrawlers = "ploykit_traffic_crawlers"

	labelBot     = "bot"
	labelCrawler = "crawler"
	labelTier    = "tier"
	labelStatus  = "status"
)

// Bot classes returned by ClassifyUA.
const (
	// BotHuman is the default for everything that is not a recognized bot —
	// including unmatched crawlers the heuristic does not know.
	BotHuman = "human"
	// BotGoogle is the Googlebot family; kept separate because it is the
	// crawler whose behavior products actually act on.
	BotGoogle = "google"
	// BotSearch covers the remaining search-engine crawlers (Bing, Yandex,
	// Baidu, DuckDuckGo, Applebot plain, …).
	BotSearch = "search"
	// BotAI covers LLM / AI-answer crawlers (GPTBot, ClaudeBot, PerplexityBot,
	// CCBot, Bytespider, …) — the crawler class that grew fastest.
	BotAI = "ai"
	// BotSocial covers link-preview fetchers (Twitterbot, Slackbot, …).
	BotSocial = "social"
	// BotTool covers libraries, probes and scanners (curl, kube-probe,
	// uptime monitors, nmap). A UA-less request is classified here too —
	// scripts far outnumber real clients that omit the header.
	BotTool = "tool"
)

// Crawler IDs returned by ClassifyCrawler and used as the crawler label on
// MetricTrafficCrawlers. The set is a closed whitelist: anything that is not
// recognized folds into CrawlerOther, so no unbounded User-Agent value can
// become a metric label. BotAI stays unchanged for backwards compatibility;
// these constants add the finer-grained GEO breakdown on top of it.
const (
	CrawlerOther            = "other"
	CrawlerOAISearch        = "oai_search"
	CrawlerChatGPTUser      = "chatgpt_user"
	CrawlerGPTBot           = "gptbot"
	CrawlerPerplexitySearch = "perplexity_search"
	CrawlerPerplexityUser   = "perplexity_user"
	CrawlerClaudeSearch     = "claude_search"
	CrawlerClaudeUser       = "claude_user"
	CrawlerClaudeBot        = "claudebot"
	CrawlerBingbot          = "bingbot"
	CrawlerGooglebot        = "googlebot"
	CrawlerYandexbot        = "yandexbot"
	CrawlerBaiduspider      = "baiduspider"
	CrawlerDuckDuckBot      = "duckduckbot"
	CrawlerApplebot         = "applebot"
	CrawlerApplebotExtended = "applebot_extended"
	CrawlerCCBot            = "ccbot"
	CrawlerBytespider       = "bytespider"
	CrawlerAmazonbot        = "amazonbot"
	CrawlerMetaExternal     = "meta_externalagent"
)

// TrafficConfig configures Mount.Traffic.
type TrafficConfig struct {
	// Header names the response header carrying the serving tier (see
	// renderx.HeaderTier, whose literal "X-Renderx-Tier" is the default). A
	// response without the header is counted as tier "none".
	Header string

	// Classify overrides the User-Agent classifier; nil uses ClassifyUA.
	// Values must be short lowercase tokens (anything else is folded into
	// "other") to keep label cardinality bounded.
	Classify func(ua string) string
}

const defaultTrafficHeader = "X-Renderx-Tier"

// Traffic returns the counting middleware to wrap around the public render
// handler (the renderx/SPA catch-all), after Mount.Middleware in the chain.
// It records one ploykit_traffic_requests{bot,tier,status} increment and one
// ploykit_traffic_crawlers{crawler,tier,status} increment per request. On a
// disabled mount it is a pass-through, the same silent degradation as
// Middleware. Bot classification is a UA heuristic — good enough for
// observation, worthless as a security control (UA is spoofable).
func (m *Mount) Traffic(cfg TrafficConfig) func(http.Handler) http.Handler {
	if m.reg == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	header := cfg.Header
	if header == "" {
		header = defaultTrafficHeader
	}
	classify := cfg.Classify
	if classify == nil {
		classify = ClassifyUA
	}
	reg := m.reg
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tw := &trafficWriter{ResponseWriter: w}
			// Record from a defer so the count survives a downstream panic
			// (an upstream Recover writes the 500; the request must not
			// vanish from the series). A panic that never wrote a response is
			// classified 5xx; the panic itself is re-raised untouched.
			defer func() {
				rec := recover()
				status := tw.status()
				if rec != nil && !tw.wrote {
					status = http.StatusInternalServerError
				}
				ua := r.UserAgent()
				tier := sanitizeLabel(tw.Header().Get(header))
				statusLabel := statusClass(status)
				// The legacy series is kept byte-for-byte compatible (the
				// BotAI class still shows up as bot=ai); the crawler series
				// adds the bounded whitelist breakdown next to it.
				reg.IncrAttrs(MetricTrafficRequests, map[string]string{
					labelBot:    sanitizeLabel(classify(ua)),
					labelTier:   tier,
					labelStatus: statusLabel,
				})
				reg.IncrAttrs(MetricTrafficCrawlers, map[string]string{
					labelCrawler: sanitizeLabel(ClassifyCrawler(ua)),
					labelTier:    tier,
					labelStatus:  statusLabel,
				})
				if rec != nil {
					panic(rec)
				}
			}()
			next.ServeHTTP(tw, r)
		})
	}
}

type trafficWriter struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (w *trafficWriter) WriteHeader(code int) {
	if code >= 200 && !w.wrote {
		w.wrote = true
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *trafficWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Flush delegates to the underlying writer when it supports flushing, so
// downstream handlers and the gzip layer can flush chunks through (the same
// always-implemented/delegated-if-available shape as the example's gzip
// writer). SetWriteDeadline/Hijack go through Unwrap + http.ResponseController.
func (w *trafficWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap keeps http.ResponseController (Flush/SetWriteDeadline) working
// through the wrapper.
func (w *trafficWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *trafficWriter) status() int {
	if !w.wrote {
		return http.StatusOK
	}
	return w.code
}

var labelTokenRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)

func sanitizeLabel(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "none"
	}
	if !labelTokenRE.MatchString(v) {
		return "other"
	}
	return v
}

func statusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "2xx"
	case code >= 300 && code < 400:
		return "3xx"
	case code >= 400 && code < 500:
		return "4xx"
	case code >= 500 && code < 600:
		return "5xx"
	default:
		return "other"
	}
}

type botRule struct {
	class  string
	tokens []string
}

// Order matters: earlier entries win, so class-specific tokens must precede
// broader ones (e.g. applebot-extended before applebot, googlebot before the
// generic "bot" boundary scan).
var botRules = []botRule{
	{BotGoogle, []string{
		"googlebot", "google-inspectiontool", "storebot-google", "googleother",
		"adsbot-google", "mediapartners-google", "feedfetcher-google", "apis-google",
	}},
	{BotAI, []string{
		"gptbot", "chatgpt-user", "oai-searchbot", "claudebot", "claude-searchbot",
		"claude-user", "claude-web", "anthropic-ai", "perplexitybot", "perplexity-user",
		"duckassistbot", "ccbot", "bytespider", "amazonbot", "applebot-extended",
		"meta-externalagent", "meta-externalfetcher", "cohere-ai", "youbot",
		"mistralai-user", "google-cloudvertexbot", "diffbot", "imagesiftbot",
	}},
	{BotSearch, []string{
		"bingbot", "bingpreview", "yandex", "baiduspider", "duckduckbot",
		"applebot", "sogou", "360spider", "haosouspider", "yisouspider",
		"seznambot", "qwantify", "naverbot", "yeti", "petalbot",
		"exabot", "teoma", "slurp", "msnbot", "omgili", "barkrowler",
	}},
	{BotSocial, []string{
		"twitterbot", "facebookexternalhit", "facebookcatalog", "slackbot",
		"discordbot", "telegrambot", "whatsapp", "linkedinbot", "pinterest",
		"redditbot", "skypeuripreview", "vkshare", "embedly", "quora link preview",
		"nuzzel", "bitlybot", "outbrain", "w3c_validator",
	}},
	{BotTool, []string{
		"curl/", "wget/", "python-requests", "python-urllib", "httpx/", "aiohttp",
		"go-http-client", "java/", "okhttp", "axios/", "node-fetch", "undici",
		"reqwest/", "postmanruntime", "insomnia", "httpie", "guzzlehttp",
		"libwww-perl", "dart/", "dalvik",
		"headlesschrome", "phantomjs", "playwright", "puppeteer", "lighthouse",
		"pingdom", "uptimerobot", "uptime-kuma", "checkly", "statuscake",
		"site24x7", "newrelic", "datadog", "prometheus", "blackbox_exporter",
		"kube-probe", "elb-healthchecker", "healthcheck", "zgrab", "nmap",
		"masscan", "sqlmap", "nikto", "gobuster",
	}},
}

// genericBotRE catches unnamed crawlers that self-identify with "bot" as a
// standalone token or a versioned name ("SomeBot/1.0"); the standalone-token
// form keeps phone models like CUBOT (no slash, letters around) out. Plus the
// common generic words.
var genericBotRE = regexp.MustCompile(`bot/|(?:^|[^a-z0-9])bot(?:[^a-z0-9]|$)|crawler|spider|scrapy`)

// ClassifyUA buckets a User-Agent header into the Bot* classes. It is a
// heuristic over a curated token table: exported so products can inspect it,
// extend the shape with TrafficConfig.Classify, or assert against it in tests.
func ClassifyUA(ua string) string {
	if strings.TrimSpace(ua) == "" {
		return BotTool
	}
	lower := strings.ToLower(ua)
	for _, rule := range botRules {
		for _, token := range rule.tokens {
			if strings.Contains(lower, token) {
				return rule.class
			}
		}
	}
	if genericBotRE.MatchString(lower) {
		return BotTool
	}
	return BotHuman
}

// crawlerRules maps User-Agent tokens to the closed crawler whitelist.
// Order matters: specific AI crawlers must precede broader families, and the
// Claude search/user UAs carry a "claudebot@anthropic.com" contact address
// that would otherwise match the claudebot token.
var crawlerRules = []botRule{
	{CrawlerOAISearch, []string{"oai-searchbot"}},
	{CrawlerChatGPTUser, []string{"chatgpt-user"}},
	{CrawlerGPTBot, []string{"gptbot"}},
	{CrawlerPerplexitySearch, []string{"perplexitybot"}},
	{CrawlerPerplexityUser, []string{"perplexity-user"}},
	{CrawlerClaudeSearch, []string{"claude-searchbot"}},
	{CrawlerClaudeUser, []string{"claude-user"}},
	{CrawlerClaudeBot, []string{"claudebot"}},
	{CrawlerBingbot, []string{"bingbot"}},
	{CrawlerGooglebot, []string{"googlebot"}},
	{CrawlerYandexbot, []string{"yandexbot"}},
	{CrawlerBaiduspider, []string{"baiduspider"}},
	{CrawlerDuckDuckBot, []string{"duckduckbot"}},
	{CrawlerApplebotExtended, []string{"applebot-extended"}},
	{CrawlerApplebot, []string{"applebot"}},
	{CrawlerCCBot, []string{"ccbot"}},
	{CrawlerBytespider, []string{"bytespider"}},
	{CrawlerAmazonbot, []string{"amazonbot"}},
	{CrawlerMetaExternal, []string{"meta-externalagent"}},
}

// ClassifyCrawler maps a User-Agent header to one of the whitelisted Crawler*
// IDs, or CrawlerOther when the UA does not match a known crawler. It is the
// bounded-label companion to ClassifyUA for the GEO crawler breakdown: unlike
// ClassifyUA it never returns a generic bot class, and it never returns any
// derived value of the raw UA that could escape the label whitelist.
func ClassifyCrawler(ua string) string {
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return CrawlerOther
	}
	for _, rule := range crawlerRules {
		for _, token := range rule.tokens {
			if strings.Contains(lower, token) {
				return rule.class
			}
		}
	}
	return CrawlerOther
}
