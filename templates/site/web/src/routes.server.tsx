import { buildRouteTable } from './routes-table';
import { AdminLogin } from './pages/AdminLogin';

/**
 * Server route table (entry-server -> esbuild -> QuickJS sandbox). Static
 * pages, including /admin/login, are imported synchronously so the sandbox's
 * synchronous renderToString produces full HTML instead of a Suspense marker.
 */
export default buildRouteTable({
  adminLogin: { component: AdminLogin, render: 'static' },
});
