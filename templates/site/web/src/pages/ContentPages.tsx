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
import { SiteShell } from '../shell';
import { SITE_COLLECTIONS, SITE_NAME } from '../lib/site-config';
import {
  DEFAULT_OG_IMAGE,
  DEFAULT_OG_IMAGE_ALT,
  DEFAULT_OG_IMAGE_HEIGHT,
  DEFAULT_OG_IMAGE_WIDTH,
} from '../lib/seo';

function collectionDescription(heading: string | undefined): string {
  return `Browse ${heading ?? 'content'} from ${SITE_NAME}: practical articles, comparisons and updates.`;
}

function collectionHeading(value: unknown): string | undefined {
  const key = typeof value === 'string' ? value : '';
  return SITE_COLLECTIONS.find((collection) => collection.key === key)?.label;
}

const CONTENT_OG = {
  ogImage: DEFAULT_OG_IMAGE,
  ogImageAlt: DEFAULT_OG_IMAGE_ALT,
  ogImageWidth: DEFAULT_OG_IMAGE_WIDTH,
  ogImageHeight: DEFAULT_OG_IMAGE_HEIGHT,
};

// Thin wrappers around @ploykit/ui content pages. Each wrapper keeps a
// distinct component name (not colliding with the UI exports) so routeTable()
// derives stable pageIds on both entry bundles; siteName/description/OG are
// presentation props (the framework pages carry no site copy). SiteShell adds
// the public header/footer that the framework content views deliberately omit.

export function SiteContentIndex(props: ContentIndexProps) {
  return (
    <SiteShell>
      <ContentIndex
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        description={props.description ?? collectionDescription(collectionHeading(props.collection) ?? props.heading)}
      />
    </SiteShell>
  );
}

export function SiteContentIndexPaged(props: ContentIndexProps) {
  return (
    <SiteShell>
      <ContentIndexPaged
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        description={props.description ?? collectionDescription(collectionHeading(props.collection) ?? props.heading)}
      />
    </SiteShell>
  );
}

export function SiteContentIndexLang(props: ContentIndexProps) {
  return (
    <SiteShell>
      <ContentIndexLang
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        description={props.description ?? collectionDescription(collectionHeading(props.collection) ?? props.heading)}
      />
    </SiteShell>
  );
}

export function SiteContentIndexLangPaged(props: ContentIndexProps) {
  return (
    <SiteShell>
      <ContentIndexLangPaged
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        description={props.description ?? collectionDescription(collectionHeading(props.collection) ?? props.heading)}
      />
    </SiteShell>
  );
}

export function SiteContentEntry(props: ContentEntryProps) {
  return (
    <SiteShell>
      <ContentEntry
        {...props}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        ogImage={props.ogImage || CONTENT_OG.ogImage}
        ogImageAlt={props.ogImageAlt}
        ogImageWidth={CONTENT_OG.ogImageWidth}
        ogImageHeight={CONTENT_OG.ogImageHeight}
      />
    </SiteShell>
  );
}

export function SiteContentEntryLang(props: ContentEntryProps) {
  return (
    <SiteShell>
      <ContentEntryLang
        {...props}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
        ogImage={props.ogImage || CONTENT_OG.ogImage}
        ogImageAlt={props.ogImageAlt}
        ogImageWidth={CONTENT_OG.ogImageWidth}
        ogImageHeight={CONTENT_OG.ogImageHeight}
      />
    </SiteShell>
  );
}

export function SiteContentTag(props: ContentTagProps) {
  return (
    <SiteShell>
      <ContentTag
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
      />
    </SiteShell>
  );
}

export function SiteContentTagLang(props: ContentTagProps) {
  return (
    <SiteShell>
      <ContentTagLang
        {...props}
        {...CONTENT_OG}
        siteName={SITE_NAME}
        heading={collectionHeading(props.collection) ?? props.heading}
      />
    </SiteShell>
  );
}
