import { useEffect, type ReactNode } from 'react';
import { useSiteConfig, type SiteConfig } from '@ploykit/hooks';
import { AppProviders as PloykitAppProviders } from '@ploykit/ui/AppProviders';
import { bootGA4 } from './analytics';
import { SITE_LANG } from './lib/site-config';

/**
 * Root provider chain. Kept separate from shell.tsx so public pages never pull
 * the admin console chrome into the entry chunk. GA4Boot runs on every hydrated
 * page: the measurement ID comes from the public /config (ga4_measurement_id).
 */

type SiteConfigWithGA4 = SiteConfig & { ga4_measurement_id?: string };

function GA4Boot() {
  const cfg = useSiteConfig();
  const id = (cfg.data as SiteConfigWithGA4 | undefined)?.ga4_measurement_id?.trim();
  useEffect(() => {
    if (id) bootGA4(id);
  }, [id]);
  return null;
}

export function AppProviders({ children }: { children: ReactNode }) {
  const uiLang = SITE_LANG.toLowerCase().startsWith('zh') ? 'zh' : 'en';
  return (
    <PloykitAppProviders workspacesEnabled={false} uiLang={uiLang}>
      <GA4Boot />
      {children}
    </PloykitAppProviders>
  );
}
