#!/usr/bin/env node
/**
 * check-ai-crawl.mjs — public GEO / AI-crawler reachability check.
 *
 * Requests every configured URL once per configured bot User-Agent, follows
 * redirects, and reports for each (url, bot) pair:
 *   - final status code, final URL and whether a redirect was followed
 *   - raw HTML length (characters and UTF-8 bytes)
 *   - visible body text length (head/script/style/noscript/template and tags
 *     removed) so an SPA/empty shell is visible in the report
 *   - required text snippet results (case-insensitive substring of the raw
 *     HTML the crawler receives)
 *   - failure reasons: http_<status> (e.g. http_403), empty_shell,
 *     missing_required_text, timeout, network_error
 *
 * Output: human-readable summary by default; `--json` writes one
 * machine-readable JSON document to stdout. Exit codes: 0 = every check
 * passed, 1 = at least one check failed, 2 = usage/config error.
 *
 * Usage:
 *   node tools/check-ai-crawl.mjs [options] <url>...
 *   node tools/check-ai-crawl.mjs --config crawl.json --json
 *
 * Options:
 *   --config <file>        JSON config: { urls, userAgents: [{ name, ua }],
 *                          requiredTexts, requiredTextsByUrl, timeoutMs,
 *                          minVisibleChars }
 *   --url <url>            Add a URL (repeatable; positional URLs also work)
 *   --ua <Name=UA>         Add/override a bot UA by name (repeatable). When
 *                          any --ua or config userAgents is given, the
 *                          built-in defaults are replaced by that set; the
 *                          defaults are OAI-SearchBot, ChatGPT-User,
 *                          PerplexityBot and bingbot.
 *   --no-default-uas       Ignore the built-in four bot UAs (fails unless a
 *                          UA is provided via --config / --ua).
 *   --require <text>       Required snippet present in the raw HTML
 *                          (repeatable, case-insensitive substring).
 *   --timeout <ms>         Per-request timeout in milliseconds (default 10000).
 *   --min-text-chars <n>   Fail with empty_shell when visible body text has
 *                          fewer than n characters (default 0 = only completely
 *                          empty visible text is flagged; pass e.g. 100-500
 *                          when probing public pages so a thin SPA shell that
 *                          only renders a nav bar fails too).
 *   --json                 Print machine-readable JSON only.
 *   --help                 Print this usage.
 *
 * Cloudflare Bot Preference Sync / WAF caveat:
 *   A 200 from this tool means a request from this machine with the given UA
 *   reached the site and got 200. It is NOT a guarantee that Cloudflare will
 *   let that crawler in everywhere: Bot Fight Mode, WAF managed/custom rules,
 *   "verified bot" allowlists, rate limits, IP/ASN/geo rules and Cloudflare
 *   Bot Preference Sync (AI crawler controls / robots.txt management) can
 *   answer 403/429 or a JS/captcha challenge for a verified bot even when
 *   robots.txt allows it. Bot Preference Sync changes only take effect after
 *   saving in the dashboard and are per-zone; a challenge page can still be
 *   a 200 HTML shell with no visible facts. This script only observes the
 *   response returned to this probe — a blocked/different edge data center,
 *   region, or timing can return something else. When this tool reports
 *   403/429/challenge pages or a missing fact, Cloudflare Security Events
 *   (filtered by the sampled time and UA, plus `cf-ray` / `cf-mitigated`
 *   response headers) is the final authority; do not treat a green local run
 *   as proof of no edge block. This script deliberately makes no external
 *   calls of its own beyond the URLs you pass in.
 */
import { readFileSync, realpathSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

export const DEFAULT_TIMEOUT_MS = 10000
export const DEFAULT_MIN_VISIBLE_CHARS = 0

export const DEFAULT_USER_AGENTS = [
  {
    name: 'OAI-SearchBot',
    ua: 'Mozilla/5.0 (compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)',
  },
  {
    name: 'ChatGPT-User',
    ua: 'Mozilla/5.0 (compatible; ChatGPT-User/1.0; +https://openai.com/bot)',
  },
  {
    name: 'PerplexityBot',
    ua: 'Mozilla/5.0 (compatible; PerplexityBot/1.0; +https://perplexity.ai/perplexitybot)',
  },
  {
    name: 'bingbot',
    ua: 'Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)',
  },
]

const USAGE = `Usage: node tools/check-ai-crawl.mjs [options] <url>...

Options:
  --config <file>        JSON config (urls, userAgents, requiredTexts,
                         requiredTextsByUrl, timeoutMs, minVisibleChars)
  --url <url>            Add a URL (repeatable; positional URLs also work)
  --ua <Name=UA>         Set a bot UA (repeatable; replaces the built-in
                         defaults when any UA is given)
  --no-default-uas       Do not use the built-in OAI-SearchBot, ChatGPT-User,
                         PerplexityBot and bingbot UAs
  --require <text>       Required raw-HTML snippet (repeatable)
  --timeout <ms>         Per-request timeout in ms (default ${DEFAULT_TIMEOUT_MS})
  --min-text-chars <n>   Fail empty_shell below n visible chars (default ${DEFAULT_MIN_VISIBLE_CHARS}; 0 only flags empty text)
  --json                 Print machine-readable JSON only
  --help                 Show this help
`

export class UsageError extends Error {}

function parseIntStrict(raw, flag, { min = 0 } = {}) {
  const n = Number(raw)
  if (!Number.isFinite(n) || !Number.isInteger(n) || n < min) {
    throw new UsageError(`${flag} expects an integer >= ${min}, got ${JSON.stringify(raw)}`)
  }
  return n
}

function parseUAString(raw) {
  const s = String(raw)
  const eq = s.indexOf('=')
  if (eq <= 0) {
    throw new UsageError(`--ua expects Name=UA, got ${JSON.stringify(raw)}`)
  }
  const name = s.slice(0, eq).trim()
  const ua = s.slice(eq + 1).trim()
  if (!name || !ua) {
    throw new UsageError(`--ua expects non-empty Name=UA, got ${JSON.stringify(raw)}`)
  }
  return { name, ua }
}

function validateUrl(raw) {
  const s = String(raw).trim()
  if (!s) throw new UsageError('URL must not be empty')
  let parsed
  try {
    parsed = new URL(s)
  } catch {
    throw new UsageError(`invalid URL: ${JSON.stringify(raw)}`)
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new UsageError(`URL must be http(s): ${JSON.stringify(raw)}`)
  }
  return s
}

function textList(value, field) {
  if (value === undefined || value === null) return []
  if (typeof value === 'string') value = [value]
  if (!Array.isArray(value)) throw new UsageError(`${field} must be a string or array of strings`)
  return value
    .map((v) => String(v).trim())
    .filter((v) => v.length > 0)
}

function normalizeUAEntries(value, field) {
  if (value === undefined || value === null) return []
  if (!Array.isArray(value)) throw new UsageError(`${field} must be an array`)
  return value.map((entry, i) => {
    if (typeof entry === 'string') return parseUAString(entry)
    if (!entry || typeof entry !== 'object') {
      throw new UsageError(`${field}[${i}] must be { name, ua } or "Name=UA"`)
    }
    const name = String(entry.name ?? '').trim()
    const ua = String(entry.ua ?? entry.userAgent ?? '').trim()
    if (!name || !ua) throw new UsageError(`${field}[${i}] requires non-empty name and ua`)
    return { name, ua }
  })
}

function loadConfig(path) {
  let raw
  try {
    raw = readFileSync(path, 'utf-8')
  } catch (err) {
    throw new UsageError(`cannot read config ${path}: ${err.message}`)
  }
  let parsed
  try {
    parsed = JSON.parse(raw)
  } catch (err) {
    throw new UsageError(`invalid JSON in config ${path}: ${err.message}`)
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new UsageError(`config ${path} must be a JSON object`)
  }
  const cfg = {
    urls: [],
    userAgents: [],
    requiredTexts: [],
    requiredTextsByUrl: {},
    timeoutMs: undefined,
    minVisibleChars: undefined,
  }
  if (parsed.urls !== undefined) {
    if (!Array.isArray(parsed.urls)) throw new UsageError('config urls must be an array')
    cfg.urls = parsed.urls.map(validateUrl)
  }
  cfg.userAgents = normalizeUAEntries(parsed.userAgents, 'config userAgents')
  cfg.requiredTexts = textList(parsed.requiredTexts, 'config requiredTexts')
  if (parsed.requiredTextsByUrl !== undefined) {
    const map = parsed.requiredTextsByUrl
    if (!map || typeof map !== 'object' || Array.isArray(map)) {
      throw new UsageError('config requiredTextsByUrl must be an object')
    }
    for (const [url, list] of Object.entries(map)) {
      const key = validateUrl(url)
      cfg.requiredTextsByUrl[key] = textList(list, `config requiredTextsByUrl[${url}]`)
    }
  }
  if (parsed.timeoutMs !== undefined) {
    cfg.timeoutMs = parseIntStrict(parsed.timeoutMs, 'config timeoutMs', { min: 1 })
  }
  if (parsed.minVisibleChars !== undefined) {
    cfg.minVisibleChars = parseIntStrict(parsed.minVisibleChars, 'config minVisibleChars', { min: 0 })
  }
  return cfg
}

export function parseArgs(argv) {
  const opts = {
    help: false,
    json: false,
    config: null,
    urls: [],
    userAgents: [],
    noDefaultUAs: false,
    requiredTexts: [],
    timeoutMs: undefined,
    minVisibleChars: undefined,
  }
  const takeValue = (flag, inline, i) => {
    if (inline !== undefined) return [inline, i]
    if (i + 1 >= argv.length) throw new UsageError(`${flag} requires a value`)
    return [argv[i + 1], i + 1]
  }
  let positionalOnly = false
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (positionalOnly) {
      opts.urls.push(validateUrl(arg))
      continue
    }
    if (arg === '--') {
      positionalOnly = true
      continue
    }
    if (!arg.startsWith('-')) {
      opts.urls.push(validateUrl(arg))
      continue
    }
    let flag = arg
    let inline
    const eq = arg.indexOf('=')
    if (arg.startsWith('--') && eq > 0) {
      flag = arg.slice(0, eq)
      inline = arg.slice(eq + 1)
    }
    switch (flag) {
      case '-h':
      case '--help':
        opts.help = true
        break
      case '--json':
        if (inline !== undefined) throw new UsageError('--json does not take a value')
        opts.json = true
        break
      case '--no-default-uas':
        if (inline !== undefined) throw new UsageError('--no-default-uas does not take a value')
        opts.noDefaultUAs = true
        break
      case '--config': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        opts.config = value
        break
      }
      case '--url': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        opts.urls.push(validateUrl(value))
        break
      }
      case '--ua': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        opts.userAgents.push(parseUAString(value))
        break
      }
      case '--require': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        const text = String(value).trim()
        if (!text) throw new UsageError('--require expects a non-empty value')
        opts.requiredTexts.push(text)
        break
      }
      case '--timeout': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        opts.timeoutMs = parseIntStrict(value, '--timeout', { min: 1 })
        break
      }
      case '--min-text-chars': {
        let value
        ;[value, i] = takeValue(flag, inline, i)
        opts.minVisibleChars = parseIntStrict(value, '--min-text-chars', { min: 0 })
        break
      }
      default:
        throw new UsageError(`unknown option ${flag}`)
    }
  }
  return opts
}

function uniqueStrings(list) {
  const seen = new Set()
  const out = []
  for (const item of list) {
    if (!seen.has(item)) {
      seen.add(item)
      out.push(item)
    }
  }
  return out
}

function mergeOptions(parsed) {
  const cfg = parsed.config ? loadConfig(parsed.config) : null
  const urls = uniqueStrings([...(cfg?.urls ?? []), ...parsed.urls])
  if (urls.length === 0) {
    throw new UsageError('at least one URL is required (positional, --url, or --config)')
  }

  const uaByName = new Map()
  // Explicit UAs (config userAgents or --ua) replace the built-in defaults;
  // when none are given the four default crawler UAs are used. --config and
  // --ua merge by name (later CLI entries override config entries).
  const explicitUAs = [...(cfg?.userAgents ?? []), ...parsed.userAgents]
  if (explicitUAs.length === 0 && !parsed.noDefaultUAs) {
    for (const ua of DEFAULT_USER_AGENTS) uaByName.set(ua.name, ua)
  }
  for (const ua of explicitUAs) uaByName.set(ua.name, ua)
  const userAgents = [...uaByName.values()]
  if (userAgents.length === 0) {
    throw new UsageError('at least one User-Agent is required (provide --ua/config userAgents or omit --no-default-uas)')
  }

  const timeoutMs = parsed.timeoutMs ?? cfg?.timeoutMs ?? DEFAULT_TIMEOUT_MS
  const minVisibleChars =
    parsed.minVisibleChars ?? cfg?.minVisibleChars ?? DEFAULT_MIN_VISIBLE_CHARS
  const requiredTexts = uniqueStrings([...(cfg?.requiredTexts ?? []), ...parsed.requiredTexts])
  const requiredTextsByUrl = { ...(cfg?.requiredTextsByUrl ?? {}) }

  return { urls, userAgents, requiredTexts, requiredTextsByUrl, timeoutMs, minVisibleChars }
}

const NAMED_ENTITIES = {
  amp: '&',
  lt: '<',
  gt: '>',
  quot: '"',
  apos: "'",
  nbsp: ' ',
}

function decodeEntities(text) {
  return text.replace(/&(#x[0-9a-f]+|#[0-9]+|[a-z][a-z0-9]+);/gi, (match, body) => {
    if (body[0] === '#') {
      const hex = body[1] === 'x' || body[1] === 'X'
      const code = Number.parseInt(hex ? body.slice(2) : body.slice(1), hex ? 16 : 10)
      if (Number.isFinite(code) && code >= 0 && code <= 0x10ffff) {
        try {
          return String.fromCodePoint(code)
        } catch {
          return match
        }
      }
      return match
    }
    const named = NAMED_ENTITIES[body.toLowerCase()]
    return named === undefined ? match : named
  })
}

/**
 * Extract visible body text from HTML without a DOM dependency: removes
 * comments, head metadata (<head>...</head>, or an unclosed/omitted head up to
 * <body>), <title> elements (also inside <svg>), script/style/noscript/
 * template blocks, meta/link/base tags, then remaining tags, decodes common
 * entities, and collapses whitespace.
 */
export function extractVisibleText(html) {
  if (typeof html !== 'string' || html.length === 0) return ''
  let s = html
  s = s.replace(/<!--[\s\S]*?-->/g, ' ')
  // HTML5 omits <head>/<body> tags freely and templates can truncate </head>;
  // stop at <body> when </head> is absent so the body text survives.
  s = s.replace(/<head\b[^>]*>[\s\S]*?(?:<\/head\s*>|(?=<body\b)|$)/gi, ' ')
  s = s.replace(/<(script|style|noscript|template)\b[^>]*>[\s\S]*?<\/\1\s*>/gi, ' ')
  s = s.replace(/<title\b[^>]*>[\s\S]*?<\/title\s*>/gi, ' ')
  s = s.replace(/<(?:meta|link|base)\b[^>]*>/gi, ' ')
  s = s.replace(/<[^>]*>/g, ' ')
  s = decodeEntities(s)
  return s.replace(/\s+/g, ' ').trim()
}

function charCount(text) {
  return Array.from(text).length
}

/**
 * Check one URL with one bot UA. Never throws for network/HTTP failures:
 * failures are recorded on the returned result object.
 */
export async function checkTarget({
  url,
  botName,
  userAgent,
  requiredTexts = [],
  timeoutMs = DEFAULT_TIMEOUT_MS,
  minVisibleChars = DEFAULT_MIN_VISIBLE_CHARS,
  fetchImpl = globalThis.fetch,
}) {
  const started = Date.now()
  const required = uniqueStrings(requiredTexts.map((t) => String(t).trim()).filter(Boolean))
  const result = {
    url,
    bot: botName,
    userAgent,
    ok: false,
    finalUrl: null,
    status: null,
    redirected: false,
    contentType: '',
    htmlLength: 0,
    htmlBytes: 0,
    visibleTextLength: 0,
    requiredTexts: required.map((text) => ({ text, found: false })),
    missingRequiredTexts: [],
    failures: [],
    durationMs: 0,
  }
  const fail = (code, message) => result.failures.push({ code, message })

  if (typeof fetchImpl !== 'function') {
    fail('network_error', 'fetch is not available (Node 18+ is required)')
    result.durationMs = Date.now() - started
    return result
  }

  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  let html = ''
  try {
    const res = await fetchImpl(url, {
      method: 'GET',
      redirect: 'follow',
      signal: controller.signal,
      headers: {
        'user-agent': userAgent,
        accept: 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8',
        'cache-control': 'no-cache',
      },
    })
    html = await res.text()
    result.status = res.status
    result.finalUrl = res.url || url
    result.redirected = Boolean(res.redirected)
    result.contentType = res.headers?.get?.('content-type') ?? ''
  } catch (err) {
    const aborted =
      controller.signal.aborted ||
      err?.name === 'AbortError' ||
      err?.name === 'TimeoutError'
    if (aborted) {
      fail('timeout', `request timed out after ${timeoutMs}ms`)
    } else {
      const detail = err?.cause?.message || err?.message || String(err)
      fail('network_error', detail)
    }
    result.durationMs = Date.now() - started
    clearTimeout(timer)
    return result
  } finally {
    clearTimeout(timer)
  }

  result.htmlLength = html.length
  result.htmlBytes = Buffer.byteLength(html, 'utf8')
  const visible = extractVisibleText(html)
  result.visibleTextLength = charCount(visible)

  // Required snippets are matched against the raw HTML the crawler receives
  // (case-insensitive substring). They are still computed for non-200
  // responses so the report shows what the error page contained.
  const lowerHtml = html.toLowerCase()
  for (const entry of result.requiredTexts) {
    const needle = entry.text.toLowerCase()
    entry.found = needle.length > 0 && lowerHtml.includes(needle)
    if (!entry.found && needle.length > 0) result.missingRequiredTexts.push(entry.text)
  }

  if (result.status !== 200) {
    fail(`http_${result.status}`, `final status ${result.status}`)
  } else {
    if (visible.length === 0) {
      fail('empty_shell', 'visible body text is empty (likely an SPA/empty shell)')
    } else if (minVisibleChars > 0 && result.visibleTextLength < minVisibleChars) {
      fail(
        'empty_shell',
        `visible body text has ${result.visibleTextLength} chars, want at least ${minVisibleChars}`,
      )
    }
    for (const text of result.missingRequiredTexts) {
      fail('missing_required_text', `missing required text ${JSON.stringify(text)} in raw HTML`)
    }
  }
  result.ok = result.failures.length === 0
  result.durationMs = Date.now() - started
  return result
}

/**
 * Run all (URL × User-Agent) checks serially and return the report object.
 */
export async function runCheck(options, { fetchImpl = globalThis.fetch } = {}) {
  const {
    urls,
    userAgents,
    requiredTexts = [],
    requiredTextsByUrl = {},
    timeoutMs = DEFAULT_TIMEOUT_MS,
    minVisibleChars = DEFAULT_MIN_VISIBLE_CHARS,
  } = options
  const results = []
  for (const url of urls) {
    const perUrlRequired = uniqueStrings([...requiredTexts, ...(requiredTextsByUrl[url] ?? [])])
    for (const bot of userAgents) {
      const result = await checkTarget({
        url,
        botName: bot.name,
        userAgent: bot.ua,
        requiredTexts: perUrlRequired,
        timeoutMs,
        minVisibleChars,
        fetchImpl,
      })
      results.push(result)
    }
  }
  const passed = results.filter((r) => r.ok).length
  return {
    ok: passed === results.length,
    generatedAt: new Date().toISOString(),
    config: {
      timeoutMs,
      minVisibleChars,
      requiredTexts: [...requiredTexts],
      userAgents: userAgents.map((u) => ({ name: u.name, ua: u.ua })),
    },
    summary: {
      total: results.length,
      passed,
      failed: results.length - passed,
    },
    results,
  }
}

export function formatSummary(report) {
  const lines = []
  lines.push(
    `check-ai-crawl: ${report.summary.total} check(s), ${report.summary.passed} passed, ${report.summary.failed} failed`,
  )
  for (const r of report.results) {
    const status = r.status === null ? '---' : String(r.status)
    const target =
      r.redirected && r.finalUrl && r.finalUrl !== r.url
        ? `${r.url} -> ${r.finalUrl}`
        : r.url
    const req = r.requiredTexts.length
      ? ` required=[${r.requiredTexts.map((x) => `${x.found ? 'ok' : 'MISSING'}:${JSON.stringify(x.text)}`).join(', ')}]`
      : ''
    lines.push(
      `${r.ok ? 'PASS' : 'FAIL'}  ${r.bot}  status=${status}  ${target}  html=${r.htmlBytes}B visible=${r.visibleTextLength}${req}`,
    )
    for (const f of r.failures) {
      lines.push(`        - ${f.code}: ${f.message}`)
    }
  }
  return lines.join('\n')
}

export async function main(
  argv = process.argv.slice(2),
  { stdout = process.stdout, stderr = process.stderr, fetchImpl = globalThis.fetch } = {},
) {
  let parsed
  try {
    parsed = parseArgs(argv)
  } catch (err) {
    if (err instanceof UsageError) {
      stderr.write(`check-ai-crawl: ${err.message}\n`)
      return 2
    }
    throw err
  }
  if (parsed.help) {
    stdout.write(USAGE)
    return 0
  }
  let options
  try {
    options = mergeOptions(parsed)
  } catch (err) {
    if (err instanceof UsageError) {
      stderr.write(`check-ai-crawl: ${err.message}\n`)
      return 2
    }
    throw err
  }
  const report = await runCheck(options, { fetchImpl })
  if (parsed.json) {
    stdout.write(JSON.stringify(report, null, 2) + '\n')
  } else {
    stdout.write(formatSummary(report) + '\n')
  }
  return report.ok ? 0 : 1
}

const isMain = (() => {
  if (!process.argv[1]) return false
  try {
    return realpathSync(resolve(process.argv[1])) === realpathSync(fileURLToPath(import.meta.url))
  } catch {
    return false
  }
})()

if (isMain) {
  main().then(
    (code) => {
      process.exitCode = code
    },
    (err) => {
      process.stderr.write(`check-ai-crawl: ${err?.stack || err}\n`)
      process.exitCode = 2
    },
  )
}
