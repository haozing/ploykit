import { useSEO } from '@ploykit/hooks';
import { AdminSignInPage } from '@ploykit/ui/pages/admin/AdminSignInPage';
import { OG_LOCALE, SITE_NAME } from '../lib/site-config';

/**
 * Admin sign-in door. Static pre-rendered (routes.server.tsx imports it
 * synchronously; routes.tsx lazy-loads it so the public entry does not pay for
 * the sign-in form). AdminSignInPage is password-only: the Site profile has no
 * self-service registration.
 */
export function AdminLogin() {
  useSEO({
    title: `Admin sign in · ${SITE_NAME}`,
    description: `Sign in to the ${SITE_NAME} admin console.`,
    canonical: '/admin/login',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });
  return (
    <AdminSignInPage
      adminPath="/admin"
      title={`${SITE_NAME} Admin`}
      description="Authorized staff only."
    />
  );
}
