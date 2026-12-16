import {
  ContentIndex,
  ContentIndexLang,
  ContentIndexLangPaged,
  ContentIndexPaged,
  type ContentIndexProps,
} from '@ploykit/ui/pages/content/ContentIndex';
import {
  ContentEntry,
  ContentEntryLang,
  type ContentEntryProps,
} from '@ploykit/ui/pages/content/ContentEntry';
import {
  ContentTag,
  ContentTagLang,
  type ContentTagProps,
} from '@ploykit/ui/pages/content/ContentTag';
import { SITE_NAME } from '../lib/site-config';

const COLLECTION_DESCRIPTION = 'Practical guides, tutorials and comparisons from the team.';

// Thin wrappers around @ploykit/ui content pages. Each wrapper keeps a
// distinct component name (not colliding with the UI exports) so routeTable()
// derives stable pageIds on both entry bundles; siteName/description are
// presentation props (the framework pages carry no site copy).

export function SiteContentIndex(props: ContentIndexProps) {
  return <ContentIndex {...props} siteName={SITE_NAME} description={COLLECTION_DESCRIPTION} />;
}

export function SiteContentIndexPaged(props: ContentIndexProps) {
  return <ContentIndexPaged {...props} siteName={SITE_NAME} description={COLLECTION_DESCRIPTION} />;
}

export function SiteContentIndexLang(props: ContentIndexProps) {
  return <ContentIndexLang {...props} siteName={SITE_NAME} description={COLLECTION_DESCRIPTION} />;
}

export function SiteContentIndexLangPaged(props: ContentIndexProps) {
  return <ContentIndexLangPaged {...props} siteName={SITE_NAME} description={COLLECTION_DESCRIPTION} />;
}

export function SiteContentEntry(props: ContentEntryProps) {
  return <ContentEntry {...props} siteName={SITE_NAME} />;
}

export function SiteContentEntryLang(props: ContentEntryProps) {
  return <ContentEntryLang {...props} siteName={SITE_NAME} />;
}

export function SiteContentTag(props: ContentTagProps) {
  return <ContentTag {...props} siteName={SITE_NAME} />;
}

export function SiteContentTagLang(props: ContentTagProps) {
  return <ContentTagLang {...props} siteName={SITE_NAME} />;
}
