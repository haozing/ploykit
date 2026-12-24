import '@testing-library/jest-dom/vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { WorkspaceContext, type PKWorkspace } from '@ploykit/hooks';
import { RouterTestHarness } from '@ploykit/ui/router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { VideoComponentsPage } from './VideoComponentsPage';

/**
 * 组件工作流 UI 契约（交付审计 R-13）：编译 → 草稿 → 看证据图 → 视觉评审
 * （WARN 放行必填理由）、plan/adopt 带乐观锁版本、SceneSpec 分区表单与 JSON
 * 双向同步、schema 驱动的输入表单、目录卡片展示已接受的警告。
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

const CATALOG = {
  items: [
    {
      definition: {
        ref: 'hero-title@1', kind: 'node',
        inputSchema: {
          type: 'object',
          required: ['title'],
          properties: {
            title: { type: 'string', title: '标题' },
            count: { type: 'integer', title: '数量' },
            tone: { type: 'string', enum: ['calm', 'bold'], title: '语气' },
            tags: { type: 'array', items: { type: 'string' }, title: '标签' },
          },
        },
        capabilities: ['text'], events: [], anchors: [],
      },
      available: true,
      variants: [
        { variantHash: 'h1', style: 'midnight', viewport: { width: 1080, height: 1920 }, fps: 30, available: true, reviewStatus: 'warn', visualReview: 'pass', reviewOverrideReason: '装饰性空帧，已人工确认' },
      ],
    },
  ],
};

/** 带 id 的草稿变体：自动评审 WARN（证据齐），等待视觉结论。 */
const DRAFT = {
  id: 'var-1',
  variantHash: 'v-draft',
  status: 'draft',
  artifactKind: 'node-bundle',
  style: { name: 'midnight' },
  review: {
    status: 'warn',
    checks: [{ code: 'VISUAL_EVIDENCE_BLANK', status: 'warn', message: 'motion strip 近乎空白' }],
    images: { 'contact-sheet': 'video/ws-1/review/variants/abc/contact-sheet.png', 'motion-strip': 'video/ws-1/review/variants/abc/motion-strip.png' },
    evidenceDigest: 'digest-1',
  },
};

const EVIDENCE = {
  variantId: 'var-1',
  status: 'draft',
  reviewStatus: 'warn',
  evidenceDigest: 'digest-1',
  visualReview: '',
  images: [
    { name: 'contact-sheet', key: 'video/ws-1/review/variants/abc/contact-sheet.png', sha256: 'a'.repeat(64), bytes: 10, url: '/api/video/files/video/ws-1/review/variants/abc/contact-sheet.png' },
    { name: 'motion-strip', key: 'video/ws-1/review/variants/abc/motion-strip.png', sha256: 'b'.repeat(64), bytes: 10, url: '/api/video/files/video/ws-1/review/variants/abc/motion-strip.png' },
  ],
};

const PROJECT_DETAIL = {
  project: { id: 'p1', title: '演示', script: '', version: 6, updated_at: '2026-12-01T00:00:00Z' },
  ir: { meta: { fps: 30, width: 1080, height: 1920, durationSec: 5 }, script: '', words: [], effects: [], elements: [] },
  version: 6,
  source_status: 'synced',
  source_hash: 'abc123def456',
  has_spec: true,
};

type Call = { method: string; url: string; body: Record<string, unknown> };
type Route = { method: 'GET' | 'POST' | 'PUT'; url: string; respond?: (body: Record<string, unknown>) => unknown };

function stubFetch(routes: Route[] = []) {
  const calls: Call[] = [];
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
    if (url === '/api/video/components' && method === 'GET') return json(CATALOG);
    if (url === '/api/video/projects/p1' && method === 'GET') return json(PROJECT_DETAIL);
    const route = routes.find((r) => r.url === url && r.method === method);
    if (route) return json(route.respond ? route.respond(body) : {});
    return json({ error: 'E_NOT_FOUND', message: `not found: ${method} ${url}` }, 404);
  }));
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

async function compileDraft() {
  // 选定义即填好 Source/Style JSON（schema 驱动表单的副作用）。
  await screen.findByTestId('catalog-hero-title@1');
  fireEvent.change(await screen.findByLabelText('组件定义'), { target: { value: 'hero-title@1' } });
  fireEvent.change(screen.getByLabelText('标题 *'), { target: { value: '主标题' } });
  fireEvent.click(screen.getByRole('button', { name: '编译' }));
  return screen.findByTestId('variant-review-panel');
}

describe('VideoComponentsPage — visual review, versions and the SceneSpec editor (R-13)', () => {
  it('shows the evidence images on a compiled draft and publishes only with an override reason on WARN', async () => {
    const calls = stubFetch([
      { method: 'POST', url: '/api/video/components/compile', respond: () => DRAFT },
      { method: 'GET', url: '/api/video/component-variants/var-1/review/evidence', respond: () => EVIDENCE },
      { method: 'POST', url: '/api/video/component-variants/var-1/review', respond: () => ({ ...DRAFT, status: 'published', review: { ...DRAFT.review, visual: { decision: 'pass', note: '看过' } }, reviewOverrideReason: '装饰性空帧，已人工确认' }) },
    ]);
    mount();
    await compileDraft();

    // 证据图直接显示（不是 key 名），地址是同源授权的文件地址。
    const sheet = await screen.findByTestId('evidence-gallery-contact-sheet');
    expect(sheet).toHaveAttribute('src', '/api/video/files/video/ws-1/review/variants/abc/contact-sheet.png');
    expect(screen.getByTestId('evidence-gallery-motion-strip')).toBeInTheDocument();

    const publish = screen.getByRole('button', { name: '通过并发布' });
    expect(publish).toBeDisabled();
    fireEvent.change(screen.getByLabelText('评审说明'), { target: { value: '排版正常，首末帧无孤行' } });
    expect(publish).toBeDisabled();
    fireEvent.change(screen.getByLabelText('放行理由（自动评审为警告时必填）'), { target: { value: '空白警告来自装饰性空帧' } });
    expect(publish).toBeEnabled();
    fireEvent.click(publish);

    expect(await screen.findByTestId('review-final')).toHaveTextContent('published');
    expect(screen.getByTestId('review-final')).toHaveTextContent('放行理由：装饰性空帧，已人工确认');
    const review = calls.find((c) => c.url === '/api/video/component-variants/var-1/review');
    expect(review?.body).toEqual({
      decision: 'pass',
      note: '排版正常，首末帧无孤行',
      evidenceDigest: 'digest-1',
      overrideReason: '空白警告来自装饰性空帧',
    });
  });

  it('sends the loaded project version as expected_version on plan and adopt', async () => {
    const calls = stubFetch([{ method: 'POST', url: '/api/video/projects/p1/scene', respond: () => ({ ir: {}, source_status: 'synced' }) }]);
    mount();
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } });
    await screen.findByTestId('source-state-hint');
    fireEvent.change(screen.getByLabelText('SceneSpec JSON'), { target: { value: '{"schemaVersion":1,"elements":[]}' } });
    fireEvent.click(screen.getByRole('button', { name: '按 SceneSpec 重编译（plan）' }));
    await screen.findByText(/source_status=synced/);
    const plan = calls.find((c) => c.url === '/api/video/projects/p1/scene');
    expect(plan?.body.expected_version).toBe(6);
  });

  it('edits the SceneSpec through the partitioned form and plans the synced JSON', async () => {
    const calls = stubFetch([{ method: 'POST', url: '/api/video/projects/p1/scene', respond: () => ({ ir: {}, source_status: 'synced' }) }]);
    mount();
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } });
    fireEvent.click(screen.getByRole('button', { name: '添加元素' }));
    fireEvent.change(within(screen.getByTestId('spec-element-0')).getByLabelText('元素 ID'), { target: { value: 'title' } });
    fireEvent.change(within(screen.getByTestId('spec-element-0')).getByLabelText('文字'), { target: { value: '语义标题' } });
    fireEvent.change(within(screen.getByTestId('spec-element-0')).getByLabelText('字号'), { target: { value: '72' } });
    fireEvent.change(screen.getByTestId('spec-placement-0').querySelector('input[type="number"]') as HTMLElement, { target: { value: '333' } });
    fireEvent.change(screen.getByLabelText('强调色'), { target: { value: '#C2410C' } });
    fireEvent.change(screen.getByLabelText('入场（如 fadeIn / popIn）'), { target: { value: 'popIn' } });

    // The form edits land in the JSON text — and that text is what plan sends.
    const text = (screen.getByLabelText('SceneSpec JSON') as HTMLTextAreaElement).value;
    const doc = JSON.parse(text) as { elements: Array<Record<string, unknown>>; style: Record<string, unknown> };
    expect(doc.elements[0]).toMatchObject({ id: 'title', type: 'text', role: 'title', content: { text: '语义标题', fontSize: 72 }, placement: { x: 333 } });
    expect(doc.style).toMatchObject({ visual: { accent: '#C2410C' }, motion: { enter: 'popIn' } });

    fireEvent.click(screen.getByRole('button', { name: '按 SceneSpec 重编译（plan）' }));
    await screen.findByText(/source_status=synced/);
    const plan = calls.find((c) => c.url === '/api/video/projects/p1/scene');
    expect((plan?.body.scene as { elements: unknown[] }).elements).toHaveLength(1);
  });

  it('builds the compile source from the definition input schema', async () => {
    const calls = stubFetch([{ method: 'POST', url: '/api/video/components/compile', respond: () => DRAFT }]);
    mount();
    await screen.findByTestId('catalog-hero-title@1');
    fireEvent.change(screen.getByLabelText('组件定义'), { target: { value: 'hero-title@1' } });
    fireEvent.change(screen.getByLabelText('标题 *'), { target: { value: '主标题' } });
    fireEvent.change(screen.getByLabelText('数量'), { target: { value: '3' } });
    fireEvent.change(screen.getByLabelText('语气'), { target: { value: 'bold' } });
    fireEvent.change(screen.getByLabelText('标签'), { target: { value: 'a\nb' } });
    fireEvent.change(screen.getByLabelText('风格'), { target: { value: 'midnight' } });

    const source = JSON.parse((screen.getByLabelText('Source JSON') as HTMLTextAreaElement).value) as { definitionRef: string; kind: string; inputs: Record<string, unknown> };
    expect(source).toMatchObject({ definitionRef: 'hero-title@1', kind: 'node', inputs: { title: '主标题', count: 3, tone: 'bold', tags: ['a', 'b'] } });
    expect(JSON.parse((screen.getByLabelText('Style JSON') as HTMLTextAreaElement).value)).toMatchObject({ name: 'midnight', version: '1' });

    fireEvent.click(screen.getByRole('button', { name: '编译' }));
    await screen.findByTestId('variant-review-panel');
    const compile = calls.find((c) => c.url === '/api/video/components/compile');
    expect(compile?.body.source).toMatchObject({ definitionRef: 'hero-title@1', inputs: { title: '主标题', count: 3, tone: 'bold', tags: ['a', 'b'] } });
    expect(compile?.body.style).toMatchObject({ name: 'midnight' });
    expect(compile?.body.viewport).toEqual({ width: 1080, height: 1920 });
    expect(compile?.body.fps).toBe(30);
  });

  it('shows the accepted warning reason and the visual review state on catalog cards', async () => {
    stubFetch();
    mount();
    const card = await screen.findByTestId('catalog-hero-title@1');
    expect(within(card).getByTestId('override-reason')).toHaveTextContent('已接受的警告：装饰性空帧，已人工确认');
    expect(card).toHaveTextContent('自动评审 警告');
    expect(card).toHaveTextContent('视觉通过');
  });
});
