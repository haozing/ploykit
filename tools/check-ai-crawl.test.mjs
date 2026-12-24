// Tests for tools/check-ai-crawl.mjs. All traffic goes to a local 127.0.0.1
// mock server — no external network calls are made.
import test, { after, before } from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import {
  DEFAULT_USER_AGENTS,
  checkTarget,
  extractVisibleText,
  parseArgs,
  runCheck,
} from './check-ai-crawl.mjs'

const toolPath = resolve(dirname(fileURLToPath(import.meta.url)), 'check-ai-crawl.mjs')

let server
let base
const seen = []

before(async () => {
  server = http.createServer((req, res) => {
    const path = new URL(req.url, 'http://127.0.0.1').pathname
    seen.push({ path, ua: req.headers['user-agent'] || '' })
    if (path === '/ok') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      res.end(
        '<!doctype html><html><head><title>Pricing</title>' +
          '<meta name="description" content="Price: $99"></head>' +
          '<body><main><h1>Pro Plan</h1><p>The Pro plan costs $99 per month and includes all team features.</p></main>' +
          '<script>window.__DATA__={"price":"$99"}</script></body></html>',
      )
      return
    }
    if (path === '/redirect') {
      res.writeHead(301, { location: '/ok' })
      res.end()
      return
    }
    if (path === '/forbidden') {
      res.writeHead(403, { 'content-type': 'text/html; charset=utf-8' })
      res.end('<!doctype html><html><head><title>Forbidden</title></head><body><h1>Forbidden by edge</h1></body></html>')
      return
    }
    if (path === '/shell') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      res.end(
        '<!doctype html><html><head><title>App</title></head><body>' +
          '<div id="root"></div><script id="__PLOYKIT_PROPS__" type="application/json">{"price":"$99"}</script>' +
          '<script src="/assets/app.js"></script></body></html>',
      )
      return
    }
    if (path === '/missing') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      res.end(
        '<!doctype html><html><head><title>Welcome</title></head>' +
          '<body><main><h1>Welcome to our site</h1><p>No pricing facts on this page.</p></main></body></html>',
      )
      return
    }
    if (path === '/slow') {
      // Never respond; the client timeout must fire and produce a timeout
      // failure. The server is forcefully closed in after().
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      res.write('<!doctype html><html><body><main>slow')
      return
    }
    res.writeHead(404, { 'content-type': 'text/plain' })
    res.end('not found')
  })
  await new Promise((resolveListen) => server.listen(0, '127.0.0.1', resolveListen))
  const addr = server.address()
  base = `http://127.0.0.1:${addr.port}`
})

after(async () => {
  server.closeAllConnections?.()
  await new Promise((resolveClose) => server.close(resolveClose))
})

function runCli(args) {
  return new Promise((resolveRun, reject) => {
    const child = spawn(process.execPath, [toolPath, ...args], {
      stdio: ['ignore', 'pipe', 'pipe'],
      env: { ...process.env, NO_COLOR: '1' },
    })
    let stdout = ''
    let stderr = ''
    child.stdout.on('data', (chunk) => {
      stdout += chunk
    })
    child.stderr.on('data', (chunk) => {
      stderr += chunk
    })
    const timer = setTimeout(() => {
      child.kill()
      reject(new Error(`CLI timed out after 15s; stdout=${stdout} stderr=${stderr}`))
    }, 15000)
    child.on('error', (err) => {
      clearTimeout(timer)
      reject(err)
    })
    child.on('close', (code) => {
      clearTimeout(timer)
      resolveRun({ code, stdout, stderr })
    })
  })
}

test('extractVisibleText strips head/script/style/noscript/template/tags and decodes entities', () => {
  const html =
    '<!doctype html><html><head><title>$99 title</title>' +
    '<meta name="description" content="$99 description">' +
    '<script type="application/ld+json">{"price":"$99"}</script></head>' +
    '<body><main><h1>Pro&nbsp;Plan</h1><p>Price: $99 &amp; tax</p>' +
    '<script id="__PLOYKIT_PROPS__" type="application/json">{"price":"$99"}</script>' +
    '<style>.x{content:"style-only"}</style><noscript>noscript-only</noscript>' +
    '<template>template-only</template><!-- comment-only --></main></body></html>'
  const text = extractVisibleText(html)
  assert.match(text, /Pro Plan/)
  assert.match(text, /Price: \$99 & tax/)
  for (const unwanted of [
    '$99 title',
    '$99 description',
    '__PLOYKIT_PROPS__',
    'application/ld+json',
    'style-only',
    'noscript-only',
    'template-only',
    'comment-only',
  ]) {
    assert.ok(!text.includes(unwanted), `visible text must not contain ${JSON.stringify(unwanted)}: ${text}`)
  }
})

test('extractVisibleText strips omitted/unclosed head and title/svg title', () => {
  const omitted = '<!doctype html><html><title>My App</title><body><div id="root"></div></body></html>'
  assert.equal(extractVisibleText(omitted), '')
  const unclosed = '<!doctype html><html><head><title>My App</title><meta name="x" content="y"><body><main>Real body</main></body></html>'
  assert.equal(extractVisibleText(unclosed), 'Real body')
  const svgTitle = '<body><svg><title>icon</title></svg><p>Visible</p></body>'
  assert.equal(extractVisibleText(svgTitle), 'Visible')
})

test('checkTarget rejects an SPA shell with an omitted <head> tag', async () => {
  const html =
    '<!doctype html><html><title>My App</title><body><div id="root"></div>' +
    '<script src="/app.js"></script></body></html>'
  const mockFetch = async () => ({
    status: 200,
    url: 'https://example.test/',
    redirected: false,
    headers: { get: () => 'text/html' },
    text: async () => html,
  })
  const result = await checkTarget({
    url: 'https://example.test/',
    botName: 'OAI-SearchBot',
    userAgent: 'UA/1',
    fetchImpl: mockFetch,
  })
  assert.equal(result.ok, false)
  assert.equal(result.visibleTextLength, 0)
  assert.ok(result.failures.some((f) => f.code === 'empty_shell'))
})

test('parseArgs defaults and validation', () => {
  const parsed = parseArgs(['--ua', 'MyBot=UA/1', '--require', '$99', '--timeout=2500', 'https://example.test/pricing'])
  assert.equal(parsed.urls.length, 1)
  assert.equal(parsed.urls.length, 1)
  assert.deepEqual(parsed.userAgents, [{ name: 'MyBot', ua: 'UA/1' }])
  assert.deepEqual(parsed.requiredTexts, ['$99'])
  assert.equal(parsed.timeoutMs, 2500)
  assert.equal(DEFAULT_USER_AGENTS.length, 4)
  assert.throws(() => parseArgs(['--not-a-flag', 'https://example.test/']))
  assert.throws(() => parseArgs(['ftp://example.test/']))
  assert.throws(() => parseArgs(['--ua', 'missing-equals']))
})

test('runCheck passes 200 and follows redirect, sending configured bot UAs', async () => {
  const ua = 'Mozilla/5.0 (compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)'
  const report = await runCheck({
    urls: [`${base}/ok`, `${base}/redirect`],
    userAgents: [{ name: 'OAI-SearchBot', ua }],
    requiredTexts: ['Pro Plan', '$99'],
    timeoutMs: 5000,
  })
  assert.equal(report.ok, true)
  assert.equal(report.summary.total, 2)
  assert.equal(report.summary.passed, 2)
  assert.equal(report.summary.failed, 0)
  const [ok, redirect] = report.results
  assert.equal(ok.status, 200)
  assert.equal(ok.ok, true)
  assert.equal(ok.redirected, false)
  assert.equal(ok.htmlLength > 0, true)
  assert.equal(ok.htmlBytes >= ok.htmlLength, true, 'UTF-8 byte length >= char length')
  assert.equal(ok.visibleTextLength > 0, true)
  assert.deepEqual(ok.missingRequiredTexts, [])
  assert.deepEqual(ok.requiredTexts, [
    { text: 'Pro Plan', found: true },
    { text: '$99', found: true },
  ])
  assert.equal(redirect.status, 200)
  assert.equal(redirect.ok, true)
  assert.equal(redirect.redirected, true)
  assert.equal(redirect.finalUrl, `${base}/ok`)
  assert.ok(
    seen.some((s) => s.path === '/ok' && s.ua === ua),
    'server should receive the configured User-Agent',
  )
})

test('runCheck reports 403 as a failure', async () => {
  const report = await runCheck({
    urls: [`${base}/forbidden`],
    userAgents: [{ name: 'ChatGPT-User', ua: 'UA/1' }],
    timeoutMs: 5000,
  })
  assert.equal(report.ok, false)
  const [r] = report.results
  assert.equal(r.status, 403)
  assert.equal(r.ok, false)
  assert.ok(r.failures.some((f) => f.code === 'http_403'))
  assert.equal(r.htmlLength > 0, true)
})

test('runCheck reports empty shell (SPA shell with props only)', async () => {
  const report = await runCheck({
    urls: [`${base}/shell`],
    userAgents: [{ name: 'PerplexityBot', ua: 'UA/1' }],
    requiredTexts: ['$99'],
    timeoutMs: 5000,
  })
  assert.equal(report.ok, false)
  const [r] = report.results
  assert.equal(r.status, 200)
  assert.equal(r.ok, false)
  assert.equal(r.visibleTextLength, 0)
  assert.ok(r.failures.some((f) => f.code === 'empty_shell'))
  // Raw HTML has the snippet in props script, so raw matching found it.
  assert.deepEqual(r.missingRequiredTexts, [])
})

test('runCheck respects minVisibleChars for thin shells', async () => {
  const report = await runCheck({
    urls: [`${base}/missing`],
    userAgents: [{ name: 'bingbot', ua: 'UA/1' }],
    minVisibleChars: 500,
    timeoutMs: 5000,
  })
  assert.equal(report.ok, false)
  const [r] = report.results
  assert.ok(r.failures.some((f) => f.code === 'empty_shell' && f.message.includes('want at least 500')))
})

test('runCheck reports missing required text on a 200 page', async () => {
  const report = await runCheck({
    urls: [`${base}/missing`],
    userAgents: [{ name: 'bingbot', ua: 'UA/1' }],
    requiredTexts: ['$99', 'Pro Plan'],
    timeoutMs: 5000,
  })
  assert.equal(report.ok, false)
  const [r] = report.results
  assert.equal(r.status, 200)
  assert.equal(r.ok, false)
  assert.deepEqual(r.missingRequiredTexts, ['$99', 'Pro Plan'])
  assert.equal(r.failures.filter((f) => f.code === 'missing_required_text').length, 2)
})

test('runCheck reports timeouts as failures', async () => {
  const report = await runCheck({
    urls: [`${base}/slow`],
    userAgents: [{ name: 'OAI-SearchBot', ua: 'UA/1' }],
    timeoutMs: 150,
  })
  assert.equal(report.ok, false)
  const [r] = report.results
  assert.equal(r.status, null)
  assert.equal(r.ok, false)
  assert.ok(r.failures.some((f) => f.code === 'timeout'))
})

test('CLI uses the four default crawler UAs when no UA is configured', async () => {
  const res = await runCli(['--json', `${base}/ok`])
  assert.equal(res.code, 0, `stderr=${res.stderr}`)
  const report = JSON.parse(res.stdout)
  assert.equal(report.summary.total, 4)
  assert.deepEqual(
    report.results.map((r) => r.bot),
    ['OAI-SearchBot', 'ChatGPT-User', 'PerplexityBot', 'bingbot'],
  )
  assert.ok(report.results.every((r) => r.ok))
})

test('CLI exits 0 on success and prints machine-readable JSON', async () => {
  const res = await runCli([
    '--json',
    '--ua',
    'TestBot=TestUA/1.0',
    '--require',
    'Pro Plan',
    `${base}/ok`,
  ])
  assert.equal(res.code, 0, `stderr=${res.stderr}`)
  const report = JSON.parse(res.stdout)
  assert.equal(report.ok, true)
  assert.equal(report.summary.total, 1)
  assert.equal(report.results[0].bot, 'TestBot')
  assert.equal(report.results[0].requiredTexts[0].found, true)
})

test('CLI prints human summary by default', async () => {
  const res = await runCli(['--ua', 'TestBot=TestUA/1.0', `${base}/forbidden`])
  assert.equal(res.code, 1)
  assert.match(res.stdout, /check-ai-crawl: 1 check\(s\), 0 passed, 1 failed/)
  assert.match(res.stdout, /FAIL\s+TestBot\s+status=403/)
  assert.match(res.stdout, /http_403/)
})

test('CLI exits 1 on failure and includes JSON failure details', async () => {
  for (const args of [
    ['--json', '--ua', 'TestBot=TestUA/1.0', `${base}/forbidden`],
    ['--json', '--ua', 'TestBot=TestUA/1.0', `${base}/shell`],
    ['--json', '--ua', 'TestBot=TestUA/1.0', '--require', '$99', `${base}/missing`],
  ]) {
    const res = await runCli(args)
    assert.equal(res.code, 1, `args=${args.join(' ')} stderr=${res.stderr}`)
    const report = JSON.parse(res.stdout)
    assert.equal(report.ok, false)
    assert.equal(report.summary.failed, 1)
    assert.ok(report.results[0].failures.length > 0)
  }
})

test('CLI exits 2 on usage errors', async () => {
  const noUrls = await runCli([])
  assert.equal(noUrls.code, 2)
  assert.match(noUrls.stderr, /at least one URL/)

  const badFlag = await runCli(['--bogus'])
  assert.equal(badFlag.code, 2)
  assert.match(badFlag.stderr, /unknown option/)

  const help = await runCli(['--help'])
  assert.equal(help.code, 0)
  assert.match(help.stdout, /Usage: node tools\/check-ai-crawl\.mjs/)
})

test('CLI merges config file (urls, userAgents, requiredTexts, per-URL texts)', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'check-ai-crawl-'))
  try {
    const configPath = join(dir, 'crawl.json')
    writeFileSync(
      configPath,
      JSON.stringify({
        urls: [`${base}/ok`, `${base}/missing`],
        userAgents: [{ name: 'CfgBot', ua: 'CfgUA/1.0' }],
        requiredTexts: ['Pro Plan'],
        requiredTextsByUrl: { [`${base}/missing`]: ['$99'] },
        timeoutMs: 5000,
      }),
    )
    const res = await runCli(['--json', '--no-default-uas', '--config', configPath])
    assert.equal(res.code, 1, `stderr=${res.stderr}`)
    const report = JSON.parse(res.stdout)
    assert.equal(report.summary.total, 2)
    assert.equal(report.results[0].ok, true)
    assert.equal(report.results[0].bot, 'CfgBot')
    assert.equal(report.results[1].ok, false)
    assert.deepEqual(report.results[1].missingRequiredTexts, ['Pro Plan', '$99'])
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})
