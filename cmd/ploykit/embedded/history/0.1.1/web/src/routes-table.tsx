import { lazyPage } from '@ploykit/runtime';
import { routeTable, type RouteSpec } from '@ploykit/runtime/routes';
import { createPropsLoader, tanstackAssembler } from '@ploykit/runtime/router-tanstack';
import { Home } from './pages/Home';
import { Tool } from './pages/Tool';
import { About, Docs, Pricing } from './pages/StaticPages';
import { NotFound } from './pages/NotFound';
import {
  SiteContentEntry,
  SiteContentEntryLang,
  SiteContentIndex,
  SiteContentIndexLang,
  SiteContentIndexLangPaged,
  SiteContentIndexPaged,
  SiteContentTag,
  SiteContentTagLang,
} from './pages/ContentPages';
import { AppProviders } from './providers';
// Side-effect import: registers the site-owned content entry templates
// (comparison, item) with @ploykit/ui's template registry before any route
// renders, in both the client and SSR entry bundles.
import './templates';

/**
 * Single source of truth for the route table (factory).
 *
 * The factory parameter exists for the one shape difference between entries:
 * /admin/login is static pre-rendered (routes.server.tsx imports it
 * synchronously so the renderx sandbox renders the full form) while the client
 * lazy-loads it to keep the sign-in form out of the public entry chunk.
 *
 * Static routes (render: 'static') must import components synchronously so the
 * SSR sandbox can render them; CSR routes (admin console, 404) are lazy-loaded.
 */
export interface AuthRouteSpecs {
  adminLogin: RouteSpec;
}

const AdminGroup = {
  Index: lazyPage('AdminIndex', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminIndex })),
  ),
  Overview: lazyPage('AdminOverview', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminOverview })),
  ),
  Users: lazyPage('AdminUsers', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminUsers })),
  ),
  UserDetail: lazyPage('AdminUserDetail', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminUserDetail })),
  ),
  Audit: lazyPage('AdminAudit', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminAudit })),
  ),
  Settings: lazyPage('AdminSettings', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminSettings })),
  ),
  ContentList: lazyPage('AdminContentList', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminContentList })),
  ),
  ContentNew: lazyPage('AdminContentNew', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminContentNew })),
  ),
  ContentEditor: lazyPage('AdminContentEditor', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminContentEditor })),
  ),
};

export function buildRouteTable(auth: AuthRouteSpecs) {
  return routeTable(
    {
      '/': { component: Home, render: 'static' },
      '/tool': { component: Tool, render: 'static' },
      '/pricing': { component: Pricing, render: 'static' },
      '/about': { component: About, render: 'static' },
      '/docs': { component: Docs, render: 'static' },
      '/admin/login': auth.adminLogin,

      // BEGIN generated from site.yaml (collections) — do not edit this block;
      // edit site.yaml and regenerate. Pattern-for-pattern with
      // content.RegisterRoutes (4 default-language + 4 /lang/:lang routes).
      '/guides': { component: SiteContentIndex, render: 'static' },
      '/guides/page/:n': { component: SiteContentIndexPaged, render: 'static' },
      '/guides/:slug': { component: SiteContentEntry, render: 'static' },
      '/guides/tag/:tag': { component: SiteContentTag, render: 'static' },
      '/guides/lang/:lang': { component: SiteContentIndexLang, render: 'static' },
      '/guides/lang/:lang/page/:n': { component: SiteContentIndexLangPaged, render: 'static' },
      '/guides/lang/:lang/:slug': { component: SiteContentEntryLang, render: 'static' },
      '/guides/lang/:lang/tag/:tag': { component: SiteContentTagLang, render: 'static' },
      // END generated from site.yaml (collections)

      '/admin': { component: AdminGroup.Index },
      '/admin/overview': { component: AdminGroup.Overview },
      '/admin/users': { component: AdminGroup.Users },
      '/admin/users/:id': { component: AdminGroup.UserDetail },
      '/admin/audit': { component: AdminGroup.Audit },
      '/admin/settings': { component: AdminGroup.Settings },
      '/admin/content/:collection': { component: AdminGroup.ContentList },
      '/admin/content/:collection/new': { component: AdminGroup.ContentNew },
      '/admin/content/:collection/edit/:id': { component: AdminGroup.ContentEditor },

      '/*': { component: NotFound },
    },
    tanstackAssembler({
      wrapInRouter: (children) => <AppProviders>{children}</AppProviders>,
      loadProps: createPropsLoader(),
    }),
  );
}
