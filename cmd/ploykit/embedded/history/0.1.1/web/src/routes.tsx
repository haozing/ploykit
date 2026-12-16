import { lazyPage } from '@ploykit/runtime';
import { buildRouteTable } from './routes-table';

/**
 * Client route table. /admin/login is lazy-loaded here (the server entry
 * imports it synchronously for static pre-render); the route shape difference
 * is the only reason buildRouteTable is a factory.
 */
export default buildRouteTable({
  adminLogin: {
    component: lazyPage('AdminLogin', () =>
      import('./pages/AdminLogin').then((m) => ({ default: m.AdminLogin })),
    ),
  },
});
