import { useSEO } from '@ploykit/hooks';
import { SiteHeader } from '../components/SiteChrome';
import { SITE_CONTACT_EMAIL, SITE_NAME_EN, SITE_NAV_FOOTER } from '../lib/site';

/**
 * 静态内容页：Docs / About（P0-1/P1-5/P1-6/P2-8/P2-9 审计整页重写轮）。
 *
 * 旧版是 ploykit 模板残留（MyProduct 任务管理话术 + /register /blog 死链 +
 * hello@example.com 占位 + "zero JavaScript" 不实句），本轮为 Sticker Scene
 * Maker 全新撰写：使命/教程文案全部来自编辑器真实交互（货架拖拽、工具条、
 * 缩放平移、场景库、导出三件套），未上线功能如实标注。
 *
 * 页面保持 `render: 'static'`（构建期预渲染，SEO 首字节不依赖浏览器），但
 * 2026-10-27 GA4 全站统计批撤掉了原先的 `hydrate: 'none'`——页面本身仍是
 * 纯声明式内容，唯一新增的客户端行为是 providers.tsx 的 GA4Boot 注入
 * gtag.js（管理台 ga4_measurement_id 配置后生效）。这是刻意取舍：全站
 * 统计的价值 > 每页各省一份共享入口 JS。
 *
 * 视觉：对齐全站 mk-* 主题（site.css「贴纸手账」token）——正文用 mk-prose
 * 容器类（标题/正文/链接色全部走 --mk-ink / --mk-blue-ink，与 privacy/terms
 * 同谱），不再使用 shadcn token（text-foreground / text-muted-foreground /
 * text-primary / border-border）。页脚导航换全站 SITE_NAV_FOOTER
 * （lib/site.ts，与 SiteChrome 站脚同源），删除文件内私有 SITE_NAV。
 */

const SHELL = 'mx-auto max-w-3xl px-6 py-16';

/**
 * 内容页 og:image（沿用既有约定）：暂用首页同款 1200×630 模板预览图；
 * 等各页专属分享图出图后替换各自路径即可。
 */
const CONTENT_OG_IMAGE = '/templates/room_shell_B/og.jpg';

/** 正文链接（mk-prose a 已带 --mk-blue-ink 下划线语言，这里只补 hover 强化）。 */
const LINK_CLS = 'hover:opacity-80';

function PageTitle({ children }: { children: React.ReactNode }) {
  return <h1 className="mk-heading text-4xl" style={{ color: 'var(--mk-ink)' }}>{children}</h1>;
}

function Lede({ children }: { children: React.ReactNode }) {
  return (
    <p className="mt-3 text-base" style={{ color: 'var(--mk-ink-soft)' }}>
      {children}
    </p>
  );
}

/** 内容页页脚：全站 footer 导航 + 版权。渲染成真 <a href>（预渲染 HTML 直接可用）。 */
function SiteFooter() {
  return (
    <footer className="mt-16 border-t-2 pt-6" style={{ borderColor: 'var(--mk-line)' }}>
      <nav aria-label="Footer" className="flex flex-wrap items-center gap-x-5 gap-y-2">
        {SITE_NAV_FOOTER.map((l) => (
          <a
            key={l.to}
            href={l.to}
            className="text-sm no-underline hover:underline"
            style={{ color: 'var(--mk-ink-soft)' }}
          >
            {l.label}
          </a>
        ))}
      </nav>
      <p className="mt-4 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
        © 2026 {SITE_NAME_EN}. All rights reserved.
      </p>
    </footer>
  );
}

/** 文档/关于页正文章节：mk-prose 容器（mk-ink 正文 + mk-blue-ink 链接语言）。
 *  可选的 id 用于页内锚点：Quick start 里 `href="#exporting"` 指向本节时，
 *  没有 id 就是断链（2026-11-17 修——出链一直存在，落点从未渲染）。 */
function Section({
  id,
  title,
  children,
}: {
  id?: string;
  title: string;
  children: React.ReactNode;
}) {
  return (
    <section id={id} className="mk-prose mt-10">
      <h2 id={id ? `${id}-h` : undefined}>{title}</h2>
      {children}
    </section>
  );
}

/** /docs —— 贴纸编辑器使用教程。纯静态，构建期预渲染。 */
export function Docs() {
  useSEO({
    title: `Docs · ${SITE_NAME_EN}`,
    description:
      'How to use Sticker Scene Maker: pick a template, drag stickers onto your 2.5D room scene, arrange and zoom, save scenes in your browser, and export print-ready files.',
    canonical: '/docs',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: `${SITE_NAME_EN} product preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>Docs</PageTitle>
      <Lede>
        A hands-on guide to the sticker scene editor: from picking your first
        template to exporting files you can print or hand to a sticker factory.
      </Lede>
      <Section title="Quick start">
        <ol className="list-decimal space-y-2 pl-5">
          <li>
            Pick a theme on the <a href="/templates" className={LINK_CLS}>Templates</a> page —
            each one is a ready-made 2.5D room with a shelf of pre-cut stickers (Garden
            Cottage, Warm Cabin, Dino Kids Room, Gingerbread Kitchen, Nativity Scene, and
            more).
          </li>
          <li>
            The scene opens in the <a href="/editor" className={LINK_CLS}>editor</a>: drag
            stickers from the shelf onto the room to place them.
          </li>
          <li>
            Arrange things — flip, duplicate, restack — and zoom or pan around the scene
            as you go.
          </li>
          <li>
            When it looks right, export: a sticker asset bundle, home-print pages, or a
            factory die-cut PDF. See <a href="#exporting" className={LINK_CLS}>Exporting</a> below.
          </li>
        </ol>
        <p>
          Stuck for ideas? Browse finished rooms in the <a href="/gallery" className={LINK_CLS}>gallery</a>{' '}
          for inspiration.
        </p>
      </Section>
      <Section title="Placing stickers">
        <p>
          Stickers live on the shelf beside the canvas. On a touchscreen, drag a sticker
          straight up off the shelf and drop it anywhere on the scene. With a mouse,
          simply click a sticker card and it lands on the canvas for you.
        </p>
        <p>
          Want more copies of something? Select it and press the duplicate button (⧉) on
          the toolbar — you get a same-size clone right next to the original.
        </p>
      </Section>
      <Section title="Adjusting your scene">
        <p>
          With a sticker selected, the toolbar gives you flip (mirror it), duplicate,
          bring to front, send to back, and delete. The same actions have keyboard
          shortcuts — see the table at the end of this page.
        </p>
        <p>
          As you drag, magnetic snap guides appear to help you line stickers up with
          each other and the room, so rows and grids come out tidy without eyeballing
          pixel positions.
        </p>
      </Section>
      <Section title="Zoom and pan">
        <ul>
          <li>Zoom with the mouse wheel, or pinch with two fingers on a touchscreen.</li>
          <li>The − / + buttons in the status bar step the zoom for you.</li>
          <li>Pan by dragging empty canvas space with the left mouse button, or with two fingers.</li>
          <li>When zoomed in, one finger drags the view; at 100% one finger moves stickers instead.</li>
          <li>
            At 100% view, press and hold the background to move the backdrop itself —
            the editor confirms the gesture with a toast, and it is undoable like any
            other edit.
          </li>
        </ul>
      </Section>
      <Section title="Saving your scenes">
        <p>
          Your scenes save automatically in your own browser (IndexedDB) as you work —
          nothing is uploaded to a server. The scene library lets you keep several
          scenes side by side: open the library to switch between them, duplicate a
          scene, rename or delete one, and import or export scenes as JSON files.
        </p>
        <p>
          Cloud saving is also available with a free account, so a scene can travel
          between devices. Everything else keeps working without an account.
        </p>
      </Section>
      <Section id="exporting" title="Exporting">
        <p>
          Exporting requires a free account (sign-in is only asked for at this step).
          Three ways out, depending on what you want to do with your scene:
        </p>
        <ul>
          <li>
            <strong>Sticker asset bundle (ZIP)</strong> — the finished scene as PNG,
            every sticker as an individual die-cut cutout, a sticker-sheet layout
            overview, a manifest with print specs, and a README that explains the
            contents.
          </li>
          <li>
            <strong>Home print pages</strong> — A4 or A3 sheets with crop marks and a
            widened white border, ready to print at home and cut with ordinary scissors.
            A Letter size is provided alongside A-series paper.
          </li>
          <li>
            <strong>Factory die-cut PDF</strong> — vector cut lines as a CutContour
            spot color, the format commercial sticker printers expect. Background
            boards are specified in 300 / 420 / 500 / 600&nbsp;mm sizes.
          </li>
        </ul>
      </Section>
      <Section title="Keyboard shortcuts">
        <table>
          <thead>
            <tr>
              <th scope="col">Key</th>
              <th scope="col">Action</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td><code>Ctrl+Z</code> / <code>Ctrl+Y</code></td>
              <td>Undo / redo</td>
            </tr>
            <tr>
              <td><code>F</code></td>
              <td>Flip the selected sticker</td>
            </tr>
            <tr>
              <td><code>]</code> / <code>[</code></td>
              <td>Bring to front / send to back</td>
            </tr>
            <tr>
              <td><code>Delete</code> (or <code>Backspace</code>)</td>
              <td>Delete the selection</td>
            </tr>
            <tr>
              <td><code>Space</code> (hold)</td>
              <td>Pan mode: hold and drag with the mouse</td>
            </tr>
            <tr>
              <td><code>0</code></td>
              <td>Reset the view to 100% / fit</td>
            </tr>
          </tbody>
        </table>
        <p>
          That's the whole manual. Open a{' '}
          <a href="/templates" className={LINK_CLS}>template</a> in the{' '}
          <a href="/editor" className={LINK_CLS}>editor</a> and play — the fastest way
          to learn this editor is to make something.
        </p>
      </Section>
      <SiteFooter />
      </main>
    </div>
  );
}

/** /about —— 关于页。纯静态，构建期预渲染。 */
export function About() {
  useSEO({
    title: `About · ${SITE_NAME_EN}`,
    description:
      'Sticker Scene Maker is a free 2.5D room sticker scene editor: no sign-up needed to play, scenes stay in your browser, and exports are print-ready — here is what it is and how it works.',
    canonical: '/about',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: `${SITE_NAME_EN} product preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>About Sticker Scene Maker</PageTitle>
      <Lede>
        A free, playful sticker scene editor — design a 2.5D room out of stickers,
        then print it, cut it, and stick it on a real wall.
      </Lede>
      <Section title="What is it?">
        <p>
          Sticker Scene Maker is a free online editor for building 2.5D room scenes
          from stickers. You start from a built-in theme — Garden Cottage,
          Warm Cabin, Dino Kids Room, Gingerbread Kitchen, Nativity Scene, and more —
          each with a shelf of pre-cut stickers ready to drag in. Drag them into the
          room, arrange them until it feels right, and export files you can print at
          home or send to a sticker factory. Browse the <a href="/templates" className={LINK_CLS}>templates</a>{' '}
          or look at finished rooms in the <a href="/gallery" className={LINK_CLS}>gallery</a>{' '}
          to see what a scene can become.
        </p>
        <p>
          There is no sign-up wall in front of the fun: open the{' '}
          <a href="/editor" className={LINK_CLS}>editor</a> and start placing stickers
          immediately. An account only becomes relevant when you want cloud saving or
          file exports.
        </p>
      </Section>
      <Section title="Why free?">
        <p>
          Because the whole point of this tool is a printed sheet of stickers, and a
          printed sheet of stickers should not sit behind a paywall. The editor, every
          theme, local scene saving, and the gallery are free to use. A free
          account unlocks cloud saving and exports — it does not gate playing.
        </p>
      </Section>
      <Section title="How it works">
        <ol className="list-decimal space-y-2 pl-5">
          <li>
            <strong>Pick a theme.</strong> Choose a built-in room on
            the <a href="/templates" className={LINK_CLS}>templates</a> page; it opens
            in the editor with its sticker shelf.
          </li>
          <li>
            <strong>Drag stickers in.</strong> Pull stickers from the shelf onto the
            scene (or click a card with a mouse), then flip, duplicate, and restack
            with snap guides keeping things tidy.
          </li>
          <li>
            <strong>Export and print.</strong> Download a print-ready bundle, home
            print pages (A4/A3 with crop marks), or a factory die-cut PDF — cut with
            household scissors, no sticker machine required.
          </li>
        </ol>
      </Section>
      <Section title="Our principles">
        <p>
          <strong>Honest about what's not shipped.</strong> AI custom prompts, photo
          uploads, a commercial license, and sharing finished downloads are coming in
          a future update — not today. We would rather tell you a feature doesn't
          exist yet than dress up a waitlist.
        </p>
        <p>
          <strong>Your scenes stay in your browser.</strong> Scenes save automatically
          to your own browser (IndexedDB) on your device; they are not uploaded to a
          server. Clearing the browser's site data removes them — your room, your
          drawer.
        </p>
        <p>
          <strong>Print-first, no sticker machine needed.</strong> Every export is
          built for real-world cutting: home print pages with crop marks and a widened
          white border for household scissors, and a factory PDF with CutContour cut
          lines only when you want professional die-cutting.
        </p>
        <p>
          <strong>Free to play.</strong> No account, no trial timer, no watermark on
          your imagination — the editor opens straight onto a room you can start
          sticking things into.
        </p>
      </Section>
      <Section title="Contact">
        <p>
          Sticker Scene Maker is an independent product with no company backstory —
          what you see is the whole team. Questions, feedback, or bug reports:{' '}
          <a href={`mailto:${SITE_CONTACT_EMAIL}`} className={LINK_CLS}>{SITE_CONTACT_EMAIL}</a>.
        </p>
      </Section>
      <SiteFooter />
      </main>
    </div>
  );
}
