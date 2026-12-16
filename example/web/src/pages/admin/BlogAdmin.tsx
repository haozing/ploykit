import {
  ContentAdminEditor,
  ContentAdminList,
  ContentAdminNew,
} from '@ploykit/ui/pages/admin/ContentAdminPage'

const COLLECTION = 'blog'
const ADMIN_PATH = '/admin/blog'

// Thin wrappers around the generic content admin page: the blog collection and
// its admin route base are the only product-specific inputs.

export function BlogAdminList() {
  return <ContentAdminList collection={COLLECTION} adminPath={ADMIN_PATH} />
}

export function BlogAdminNew() {
  return <ContentAdminNew collection={COLLECTION} adminPath={ADMIN_PATH} />
}

export function BlogAdminEditor() {
  return <ContentAdminEditor collection={COLLECTION} adminPath={ADMIN_PATH} />
}
