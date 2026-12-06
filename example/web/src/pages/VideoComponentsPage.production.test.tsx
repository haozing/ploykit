import '@testing-library/jest-dom/vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { WorkspaceContext, type PKWorkspace } from '@ploykit/hooks';
import { RouterTestHarness } from '@ploykit/ui/router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { VideoComponentsPage } from './VideoComponentsPage';

/**
 * Production-catalog contract of the Studio form (delivery audit r3, T3-10).
 *
 * The old tests used hand-written schemas; these fixtures are the SHAPES the
 * real catalog publishes (component-library/manifest.gen.json): bar-chart's
 * `values` is an array of numbers with required, the native `card` is an
 * object with properties. The page must build real values from them, keep the
 * Source JSON and the form as one state, let a pre-gate published row be
 * reviewed, offer catalog variants by row id, and map the REAL stale-evidence
 * error code.
 */

const workspace = (perms: string[]): PKWorkspace => ({
  id: 'ws-1',
  slug: 'acme',
  name: 'Acme',
  plan_code: 'free',
  created_at: '2026-01-01T00:00:00Z',
  role: 'member',
  role_perms: perms,
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceContext.Provider value={{ current: workspace(['video:read', 'video:write']), switchTo: () => {}, clear: () => {} }}>
        <RouterTestHarness initialEntries={['/components']}>
          <VideoComponentsPage />
        </RouterTestHarness>
      </WorkspaceContext.Provider>
    </QueryClientProvider>,
  );
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

// The PRODUCTION schema, not a copy: read the exported registry projection
// the Go mirror embeds (tovideo/component-library/schemas.json).
// cwd is example/web under `npm test`/vitest; resolve from there (import.meta.url
// is a jsdom URL here, not a file: URL).
const nodeSchemas = JSON.parse(
  readFileSync(resolve(process.cwd(), '../../tovideo/component-library/schemas.json'), 'utf8'),
) as Record<string, unknown>;

const PRODUCTION_CATALOG = {
  items: [
    {
      definition: {
        ref: 'bar-chart@2', kind: 'node',
        inputSchema: nodeSchemas['bar-chart@2'],
        capabilities: ['text'], events: [], anchors: [], variants: {},
      },
      available: true,
      variants: [
        { variantId: 'var-bc-1', variantHash: 'bc-hash-aaaa', style: 'ink', viewport: { width: 1080, height: 1920 }, fps: 30, available: true, visualReview: 'pass' },
      ],
    },
    {
      definition: {
        ref: 'cover@1', kind: 'native',
        inputSchema: {
          type: 'object', required: ['card'],
          properties: {
            kind: { const: 'native' },
            templateKey: { enum: ['cover', 'listicle'] },
            card: {
              type: 'object', required: ['role'],
              properties: {
                role: { enum: ['cover'] },
                title: { type: 'string' },
                items: { type: 'array', items: { type: 'string' } },
              },
            },
            fps: { type: 'integer', minimum: 1 },
          },
        },
        capabilities: ['text'], events: [], anchors: [], variants: {},
      },
      available: true,
      variants: [],
    },
  ],
};

const PUBLISHED_PRE_GATE = {
  id: 'var-pre',
  variantHash: 'v-pre-gate',
  status: 'published',
  artifactKind: 'node-bundle',
  style: { name: 'ink' },
  review: { status: 'pass', checks: [{ code: 'AUTOMATED_PASS', status: 'pass', message: '' }], evidenceDigest: 'digest-pre' },
};

const PUBLISHED_REVIEWED = {
  ...PUBLISHED_PRE_GATE,
  id: 'var-reviewed',
  variantHash: 'v-reviewed',
  review: { ...PUBLISHED_PRE_GATE.review, visual: { decision: 'pass', note: '看过' } },
};

type Route = { method: 'GET' | 'POST' | 'PUT'; url: string; respond?: (body: Record<string, unknown>) => unknown; status?: number };

function stubFetch(routes: Route[] = []) {
  const calls: { method: string; url: string; body: Record<string, unknown> }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const method = init?.method ?? 'GET';
    if (url === '/config') return json({ csrf_token: 'csrf' });
    let body: Record<string, unknown> = {};
    if (typeof init?.body === 'string' && init.body.length > 0) {
      try {
        body = JSON.parse(init.body) as Record<string, unknown>;
      } catch {
        body = {};
      }
    }
    calls.push({ method, url, body });
    if (url === '/api/video/components' && method === 'GET') return json(PRODUCTION_CATALOG);
    const route = routes.find((r) => r.url === url && r.method === method);
    if (route) return json(route.respond ? route.respond(body) : {}, route.status ?? 200);
    return json({ error: 'E_NOT_FOUND', message: `not found: ${method} ${url}` }, 404);
  }));
  return calls;
}

function sourceInputs(): Record<string, unknown> {
  const raw = (screen.getByLabelText('Source JSON') as HTMLTextAreaElement).value;
  return (JSON.parse(raw) as { inputs: Record<string, unknown> }).inputs;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('VideoComponentsPage — production catalog inputs (T3-10)', () => {
  it('the fixture is the exported production schema', () => {
    const bar = nodeSchemas['bar-chart@2'] as {
      properties: Record<string, { type?: string; items?: { type?: string } }>;
      required?: string[];
    };
    expect(bar.properties.values.type).toBe('array');
    expect(bar.properties.values.items?.type).toBe('number');
    expect(bar.required).toContain('values');
  });

  it('builds a NUMBER array from the schema and writes it into the Source JSON', async () => {
    stubFetch();
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'bar-chart@2' } });

    const values = await screen.findByLabelText('values *');
    fireEvent.change(values, { target: { value: '10\n20\n35' } });
    expect(sourceInputs().values).toEqual([10, 20, 35]);

    // Labels stay strings.
    fireEvent.change(screen.getByLabelText('labels'), { target: { value: 'Q1\nQ2' } });
    expect(sourceInputs().labels).toEqual(['Q1', 'Q2']);
    fireEvent.click(screen.getByLabelText('showValues'));
    expect(sourceInputs().showValues).toBe(true);
  });

  it('edits the native card OBJECT with a JSON editor instead of a string field', async () => {
    stubFetch();
    mount();
    await screen.findByTestId('catalog-cover@1');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'cover@1' } });

    const card = await screen.findByTestId('schema-json-card');
    fireEvent.change(card, { target: { value: '{"role":"cover","title":"春天来了"}' } });
    expect(sourceInputs().card).toEqual({ role: 'cover', title: '春天来了' });

    // Invalid JSON never overwrites the last good value.
    fireEvent.change(card, { target: { value: '{not json' } });
    expect(screen.getByText('JSON 不合法（尚未写入表单）')).toBeInTheDocument();
    expect(sourceInputs().card).toEqual({ role: 'cover', title: '春天来了' });
  });

  it('pasting a Source document rebuilds the form (one state, no stale copy)', async () => {
    stubFetch();
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'bar-chart@2' } });

    fireEvent.change(screen.getByLabelText('Source JSON'), {
      target: { value: JSON.stringify({ definitionRef: 'bar-chart@2', kind: 'node', inputs: { values: [5, 6] } }) },
    });
    expect((await screen.findByLabelText('values *') as HTMLTextAreaElement).value).toBe('5\n6');
    // …and a form edit after the paste merges into the PASTED inputs, not the
    // pre-paste state.
    fireEvent.change(screen.getByLabelText('showValues'), { target: { value: '' } });
    fireEvent.click(screen.getByLabelText('showValues'));
    expect(sourceInputs().values).toEqual([5, 6]);
  });
});

describe('VideoComponentsPage — published rows, catalog variants, error codes (T3-10)', () => {
  it('lets a pre-gate PUBLISHED row receive its missing visual conclusion', async () => {
    stubFetch([
      { method: 'POST', url: '/api/video/components/compile', respond: () => PUBLISHED_PRE_GATE },
    ]);
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'bar-chart@2' } });
    fireEvent.click(screen.getByRole('button', { name: '编译' }));

    expect(await screen.findByTestId('variant-review-panel')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '记录视觉结论（补评审）' })).toBeInTheDocument();
  });

  it('treats a published row that HAS a visual conclusion as final', async () => {
    stubFetch([
      { method: 'POST', url: '/api/video/components/compile', respond: () => PUBLISHED_REVIEWED },
    ]);
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'bar-chart@2' } });
    fireEvent.click(screen.getByRole('button', { name: '编译' }));

    expect(await screen.findByTestId('review-final')).toBeInTheDocument();
    expect(screen.queryByTestId('variant-review-panel')).not.toBeInTheDocument();
  });

  it('offers catalog variants by row id and writes the selection into the SceneSpec', async () => {
    stubFetch();
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.click(screen.getByRole('button', { name: '添加组件嵌入' }));

    const picker = await screen.findByLabelText('从目录选择变体');
    fireEvent.change(picker, { target: { value: 'var-bc-1' } });
    expect((screen.getByLabelText('变体 ID（已发布且过视觉评审）') as HTMLInputElement).value).toBe('var-bc-1');
  });

  it('maps the REAL stale-evidence error code to the refetch guidance', async () => {
    stubFetch([
      {
        method: 'POST',
        url: '/api/video/component-variants/var-pre/review',
        status: 409,
        respond: () => ({ error: 'E_VIDEO_REVIEW_EVIDENCE_STALE', message: 'evidence changed' }),
      },
      { method: 'POST', url: '/api/video/components/compile', respond: () => PUBLISHED_PRE_GATE },
    ]);
    mount();
    await screen.findByTestId('catalog-bar-chart@2');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'bar-chart@2' } });
    fireEvent.click(screen.getByRole('button', { name: '编译' }));
    await screen.findByTestId('variant-review-panel');
    fireEvent.click(screen.getByRole('button', { name: '记录视觉结论（补评审）' }));
    expect(await screen.findByText('证据已被重新采集——请看最新的证据图后重新提交结论')).toBeInTheDocument();
  });
});
