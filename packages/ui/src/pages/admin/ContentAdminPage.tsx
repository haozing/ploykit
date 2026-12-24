import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useApi } from '@ploykit/hooks'
import { t, useT } from '../../i18n'
import { Link, useNavigate, useParams } from '../../router'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '../../components/ui/card'
import { FormField } from '../../components/FormField'
import { Input } from '../../components/ui/input'
import { PageEmpty, PageError, PageHeader, PageLoading } from '../../components/Page'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '../../components/ui/select'
import { Textarea } from '../../components/ui/textarea'
import { toast } from '../../components/toast'
import { useConfirm } from '../../components/ConfirmDialog'
import { apiErrorMessage } from '../../lib/api-error'
import { CONTENT_ARTICLE_STYLES } from '../content/contentArticleStyles'
import { asString, collectionLabel, formatContentDate } from '../content/content-props'

interface AdminRow {
  id: string
  collection: string
  slug: string
  title: string
  status: string
  lang: string
  tags: string[] | null
  source: string
  template: string
  translation_key: string
  published_at: string | null
  updated_at: string
}

interface AdminEntry {
  id: string
  collection: string
  slug: string
  title: string
  excerpt: string
  content: string
  body_format: string
  status: string
  seo_title: string
  keywords: string
  description: string
  cover_url: string
  tags: string[] | null
  template: string
  data: Record<string, unknown> | null
  lang: string
  translation_key: string
  source: string
  external_id: string
  content_hash: string
  redirect_from: string[] | null
  published_at: string | null
  created_at: string
  updated_at: string
}

interface ContentListEnvelope {
  items: AdminRow[]
  page: number
  totalPages: number
  defaultLang: string
  collection: string
}

interface ContentConfigEnvelope {
  collection: string
  basePath: string
  pageSize: number
  tags: boolean
  defaultLang: string
  languages?: string[]
}

interface ContentDetailEnvelope {
  entry: AdminEntry
  translations: { lang: string; slug: string }[]
}

interface FormState {
  title: string
  slug: string
  excerpt: string
  content: string
  body_format: string
  seo_title: string
  keywords: string
  description: string
  cover_url: string
  tags: string
  lang: string
  translation_key: string
  redirect_from: string
  template: string
  data: string
}

// lang is empty on a new entry until the author picks one; the configured
// default fills it in at render time and in the payload, so nothing has to
// rewrite the form when /config arrives.
function emptyForm(): FormState {
  return {
    title: '', slug: '', excerpt: '', content: '', body_format: 'markdown',
    seo_title: '', keywords: '', description: '', cover_url: '',
    tags: '', lang: '', translation_key: '', redirect_from: '',
    template: 'article', data: '{}',
  }
}

function formFromEntry(p: AdminEntry): FormState {
  return {
    title: p.title, slug: p.slug, excerpt: p.excerpt, content: p.content,
    body_format: p.body_format || 'markdown', seo_title: p.seo_title,
    keywords: p.keywords, description: p.description, cover_url: p.cover_url,
    tags: (p.tags ?? []).join(', '), lang: p.lang,
    translation_key: p.translation_key,
    redirect_from: (p.redirect_from ?? []).join(', '),
    template: p.template || 'article',
    data: JSON.stringify(p.data ?? {}, null, 2),
  }
}

function parseData(raw: string): Record<string, unknown> {
  const text = raw.trim()
  if (!text) return {}
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch {
    throw new Error(t('admin.content.dataInvalidJson'))
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error(t('admin.content.dataNotObject'))
  }
  return parsed as Record<string, unknown>
}

function splitList(raw: string): string[] {
  return raw.split(',').map((s) => s.trim()).filter(Boolean)
}

function payloadOf(f: FormState, defaultLang: string) {
  return {
    title: f.title,
    slug: f.slug,
    excerpt: f.excerpt,
    content: f.content,
    body_format: f.body_format,
    seo_title: f.seo_title,
    keywords: f.keywords,
    description: f.description,
    cover_url: f.cover_url,
    tags: splitList(f.tags),
    lang: f.lang || defaultLang,
    translation_key: f.translation_key,
    redirect_from: splitList(f.redirect_from),
    template: f.template.trim() || 'article',
    data: parseData(f.data),
  }
}

function errMessage(e: unknown): string {
  return apiErrorMessage(e, t('admin.content.errUnknown'))
}

function adminBaseOf(collection: string): string {
  return `/api/content/${encodeURIComponent(collection)}/admin`
}

function ingestPathOf(collection: string): string {
  return `/api/content/${encodeURIComponent(collection)}/ingest`
}

export interface ContentAdminListProps {
  collection: string
  /** Base route of this collection's admin pages (default `/admin/content/${collection}`). */
  adminPath?: string
  title?: string
  description?: string
}

export function ContentAdminList({ collection, adminPath, title, description }: ContentAdminListProps) {
  const t = useT()
  const api = useApi()
  const base = adminBaseOf(collection)
  const listPath = adminPath ?? `/admin/content/${collection}`
  const [status, setStatus] = useState<'all' | 'draft' | 'published'>('draft')
  const [lang, setLang] = useState('')
  const [langInput, setLangInput] = useState('')
  const [page, setPage] = useState(1)
  // The backend rejects malformed lang values (400) and that error used to
  // unmount the whole page including the filter inputs. Only apply values
  // matching the server rule (^[a-z]{2,8}(-[A-Z]{2,8})?$), after a debounce;
  // keep the input controlled locally so intermediate keystrokes never query.
  useEffect(() => {
    const timer = setTimeout(() => {
      const next = langInput.trim()
      if (next === '') {
        if (lang !== '') {
          setLang('')
          setPage(1)
        }
        return
      }
      if (/^[a-z]{2,8}(?:-[A-Z]{2,8})?$/.test(next) && next !== lang) {
        setLang(next)
        setPage(1)
      }
    }, 300)
    return () => clearTimeout(timer)
  }, [langInput, lang])

  const q = useQuery({
    queryKey: ['admin', 'content', collection, 'entries', status, lang, page],
    queryFn: () =>
      api.get<ContentListEnvelope>(
        `${base}/entries?status=${status === 'all' ? '' : status}&lang=${encodeURIComponent(lang)}&page=${page}`,
      ),
  })

  const items = q.data?.items ?? []
  const totalPages = Math.max(q.data?.totalPages ?? 1, 1)

  return (
    <div>
      <PageHeader
        title={title ?? collectionLabel(collection)}
        description={
          description ??
          t('admin.content.description', { path: ingestPathOf(collection) })
        }
        actions={
          <Button render={<Link to={`${listPath}/new` as never} />}>{t('admin.content.new')}</Button>
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        {(['draft', 'published', 'all'] as const).map((s) => (
          <Button
            key={s}
            variant={status === s ? 'default' : 'outline'}
            size="sm"
            onClick={() => {
              setStatus(s)
              setPage(1)
            }}
          >
            {s === 'draft' ? t('admin.content.statusDraft') : s === 'published' ? t('admin.content.statusPublished') : t('admin.content.statusAll')}
          </Button>
        ))}
        <Input
          value={langInput}
          onChange={(e) => setLangInput(e.target.value)}
          placeholder={t('admin.content.langFilterPlaceholder')}
          aria-label={t('admin.content.langFilterPlaceholder')}
          className="h-9 max-w-xs"
        />
      </div>

      {q.isError ? (
        <PageError
          message={t('admin.content.listLoadFailed', { err: errMessage(q.error) })}
          onRetry={() => void q.refetch()}
        />
      ) : q.isLoading ? (
        <PageLoading label={t('admin.content.loadingList')} />
      ) : items.length === 0 ? (
        <PageEmpty label={t('admin.content.emptyTitle')} hint={t('admin.content.emptyHint')} />
      ) : (
        <Card>
          <CardContent className="p-0">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-border text-left text-muted-foreground">
                  <th className="p-3">{t('admin.content.colTitle')}</th>
                  <th className="p-3">{t('admin.content.colStatus')}</th>
                  <th className="p-3">{t('admin.content.colLang')}</th>
                  <th className="p-3">{t('admin.content.colTemplate')}</th>
                  <th className="p-3">{t('admin.content.colTags')}</th>
                  <th className="p-3">{t('admin.content.colSource')}</th>
                  <th className="p-3">{t('admin.content.colUpdated')}</th>
                  <th className="p-3" />
                </tr>
              </thead>
              <tbody>
                {items.map((row) => (
                  <tr key={row.id} className="border-b border-border last:border-0">
                    <td className="max-w-[22rem] truncate p-3 font-medium">{row.title}</td>
                    <td className="p-3">
                      <Badge variant={row.status === 'published' ? 'default' : 'secondary'}>
                        {row.status === 'published' ? t('admin.content.statusPublished') : t('admin.content.statusDraft')}
                      </Badge>
                    </td>
                    <td className="p-3">{row.lang}</td>
                    <td className="p-3 text-muted-foreground">{row.template || '-'}</td>
                    <td className="p-3">{(row.tags ?? []).join(', ')}</td>
                    <td className="max-w-[10rem] truncate p-3 text-muted-foreground">{row.source}</td>
                    <td className="p-3 text-muted-foreground">
                      {formatContentDate(row.updated_at) || row.updated_at.slice(0, 10)}
                    </td>
                    <td className="p-3 text-right">
                      <Button
                        size="sm"
                        variant="outline"
                        render={<Link to={`${listPath}/edit/${row.id}` as never} />}
                      >
                        {t('admin.content.edit')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </CardContent>
        </Card>
      )}

      {!q.isError && !q.isLoading && totalPages > 1 ? (
        <div className="mt-4 flex items-center justify-between">
          <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
            {t('admin.content.prevPage')}
          </Button>
          <span className="text-xs text-muted-foreground">{t('admin.content.pageOf', { page, total: totalPages })}</span>
          <Button variant="outline" size="sm" disabled={page >= totalPages} onClick={() => setPage((p) => p + 1)}>
            {t('admin.content.nextPage')}
          </Button>
        </div>
      ) : null}
    </div>
  )
}

export interface ContentAdminEditorProps {
  collection: string
  isNew?: boolean
  /** Base route of this collection's admin pages (default `/admin/content/${collection}`). */
  adminPath?: string
  /** Entry UUID; defaults to the route's `:id` param. */
  entryId?: string
}

export function ContentAdminEditor({ collection, isNew = false, adminPath, entryId }: ContentAdminEditorProps) {
  const t = useT()
  const api = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const params = useParams() as { id?: string }
  const id = entryId ?? params.id ?? ''
  const base = adminBaseOf(collection)
  const listPath = adminPath ?? `/admin/content/${collection}`

  const configQ = useQuery({
    queryKey: ['admin', 'content', collection, 'config'],
    queryFn: () => api.get<ContentConfigEnvelope>(`${base}/config`),
  })
  const detailQ = useQuery({
    queryKey: ['admin', 'content', collection, 'entry', id],
    queryFn: () => api.get<ContentDetailEnvelope>(`${base}/entries/${encodeURIComponent(id)}`),
    enabled: !isNew && id !== '',
  })

  const defaultLang = configQ.data?.defaultLang ?? 'zh-CN'
  const basePath = asString(configQ.data?.basePath) || `/${collection}`
  const confirm = useConfirm()

  const [form, setForm] = useState<FormState>(emptyForm)
  // formKey identifies the row the form was hydrated from. The editor route is
  // reused when an id link switches rows, so a persistent boolean would keep
  // A's fields while the save URL points at B — overwriting B.
  const [formKey, setFormKey] = useState('')
  const [preview, setPreview] = useState('')
  const [previewing, setPreviewing] = useState(false)

  // The config response lists the published languages (default first); the
  // form's current language is kept even if its last entry disappeared.
  const langOptions = useMemo(() => {
    const out = new Set<string>([defaultLang])
    for (const l of configQ.data?.languages ?? []) if (l) out.add(l)
    if (form.lang) out.add(form.lang)
    return [...out]
  }, [configQ.data, defaultLang, form.lang])

  const routeKey = `${collection}/${id}`
  useEffect(() => {
    if (isNew || !detailQ.data) return
    // A refetch of the same row must not clobber in-flight edits; a different
    // row must always re-hydrate before the form can be saved.
    if (formKey === routeKey) return
    setForm(formFromEntry(detailQ.data.entry))
    setFormKey(routeKey)
  }, [isNew, detailQ.data, routeKey, formKey])

  const entry = detailQ.data?.entry
  const published = entry?.status === 'published'
  const formReady = isNew || formKey === routeKey

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'content', collection] })
  }

  const createM = useMutation({
    mutationFn: async (f: FormState) =>
      api.post<{ entry: AdminEntry }>(`${base}/entries`, payloadOf(f, defaultLang)),
    onSuccess: (data) => {
      toast.success(t('admin.content.created'))
      invalidate()
      void navigate(`${listPath}/edit/${data.entry.id}`)
    },
    onError: (e) => toast.error(t('admin.content.createFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const saveM = useMutation({
    mutationFn: async (f: FormState) =>
      // The URL identifies the current row by UUID; the new slug travels in
      // the body so a published slug change can create its 301.
      api.put<{ entry: AdminEntry }>(
        `${base}/entries/${encodeURIComponent(id)}`,
        payloadOf(f, defaultLang),
      ),
    onSuccess: (data) => {
      toast.success(t('admin.content.saved'))
      setForm(formFromEntry(data.entry))
      invalidate()
    },
    onError: (e) => toast.error(t('admin.content.saveFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const publishM = useMutation({
    mutationFn: async (f: FormState) => {
      // Save, then publish what the save produced. A slug edit in the same
      // click renames the row; the UUID stays the same.
      await api.put<{ entry: AdminEntry }>(
        `${base}/entries/${encodeURIComponent(id)}`,
        payloadOf(f, defaultLang),
      )
      return api.post<{ entry: AdminEntry }>(
        `${base}/entries/${encodeURIComponent(id)}/publish`,
      )
    },
    onSuccess: (data) => {
      toast.success(t('admin.content.publishedToast'))
      setForm(formFromEntry(data.entry))
      invalidate()
    },
    onError: (e) => toast.error(t('admin.content.publishFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const unpublishM = useMutation({
    mutationFn: () =>
      api.post<{ entry: AdminEntry }>(
        `${base}/entries/${encodeURIComponent(id)}/unpublish`,
      ),
    onSuccess: (data) => {
      toast.success(t('admin.content.unpublishedToast'))
      setForm(formFromEntry(data.entry))
      invalidate()
    },
    onError: (e) => toast.error(t('admin.content.unpublishFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const deleteM = useMutation({
    mutationFn: () => api.delete(`${base}/entries/${encodeURIComponent(id)}`),
    onSuccess: () => {
      toast.success(t('admin.content.deleted'))
      invalidate()
      void navigate(listPath)
    },
    onError: (e) => toast.error(t('admin.content.deleteFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const remove = async () => {
    if (
      await confirm({
        title: t('admin.content.deleteTitle', { lang: form.lang, slug: form.slug }),
        description: t('admin.content.deleteDesc'),
        confirmText: t('admin.content.deleteConfirm'),
        danger: true,
      })
    ) {
      deleteM.mutate()
    }
  }

  const uploadM = useMutation({
    mutationFn: (file: File) => {
      const fd = new FormData()
      fd.append('file', file)
      return api.post<{ key: string; url: string; size: number }>(`${base}/assets`, fd)
    },
    onSuccess: (data) => {
      setForm((f) => ({ ...f, cover_url: data.url }))
      toast.success(t('admin.content.coverUploaded'))
    },
    onError: (e) => toast.error(t('admin.content.uploadFailed', { err: errMessage(e) }), { duration: 8000 }),
  })

  const doPreview = async () => {
    setPreviewing(true)
    try {
      const data = await api.post<{ html: string }>(`${base}/preview`, {
        content: form.content,
        body_format: form.body_format,
      })
      setPreview(data.html)
    } catch (e) {
      toast.error(t('admin.content.previewFailed', { err: errMessage(e) }))
    } finally {
      setPreviewing(false)
    }
  }

  const save = () => {
    if (isNew) createM.mutate(form)
    else saveM.mutate(form)
  }

  if (!isNew && id === '') {
    return <PageError message={t('admin.content.entryIdRequired')} />
  }
  if (!isNew && detailQ.isError) {
    return (
      <PageError
        message={t('admin.content.entryLoadFailed', { err: errMessage(detailQ.error) })}
        onRetry={() => void detailQ.refetch()}
      />
    )
  }
  if (!isNew && detailQ.isLoading) return <PageLoading label={t('admin.content.loadingEntry')} />
  // Cached data for the next row can arrive in the same tick as the route
  // change; never show (or save) the previous row's form under the new URL.
  if (!isNew && !formReady) return <PageLoading label={t('admin.content.loadingEntry')} />

  const langPrefix = form.lang === defaultLang ? '' : `/lang/${form.lang}`

  return (
    <div>
      <PageHeader
        title={isNew ? t('admin.content.newTitle') : form.title || t('admin.content.editTitle')}
        description={
          isNew
            ? t('admin.content.newDesc', { path: ingestPathOf(collection) })
            : `${form.lang}/${form.slug}`
        }
        leading={
          <Button variant="ghost" size="sm" render={<Link to={listPath as never} />}>
            {t('admin.content.back')}
          </Button>
        }
        actions={
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              onClick={save}
              disabled={!formReady || createM.isPending || saveM.isPending}
            >
              {t('admin.content.save')}
            </Button>
            <Button
              onClick={() => publishM.mutate(form)}
              disabled={!formReady || publishM.isPending || isNew}
            >
              {t('admin.content.publish')}
            </Button>
            {published ? (
              <Button
                variant="outline"
                onClick={() => unpublishM.mutate()}
                disabled={!formReady || unpublishM.isPending}
              >
                {t('admin.content.unpublish')}
              </Button>
            ) : null}
            {!isNew ? (
              <Button
                variant="destructive"
                onClick={() => void remove()}
                disabled={!formReady || deleteM.isPending}
              >
                {t('admin.content.delete')}
              </Button>
            ) : null}
          </div>
        }
      />

      {entry ? (
        <p className="mb-4 text-xs text-muted-foreground">
          id={entry.id} · source={entry.source || '-'} · external_id={entry.external_id || '-'} · hash={entry.content_hash.slice(0, 12) || '-'}
          {entry.translation_key ? ` · translation_key=${entry.translation_key}` : ''}
        </p>
      ) : null}

      {detailQ.data && detailQ.data.translations.length > 0 ? (
        <div className="mb-4 flex flex-wrap items-center gap-2 text-xs">
          <span className="text-muted-foreground">{t('admin.content.translationGroup')}</span>
          {detailQ.data.translations.map((tr) => {
            const current =
              tr.lang === (entry?.lang ?? form.lang) &&
              tr.slug === (entry?.slug ?? form.slug)
            // The admin API addresses entries by UUID while the translation
            // projection only carries lang/slug (no id), so these are labels
            // rather than links.
            return (
              <span
                key={`${tr.lang}/${tr.slug}`}
                title={tr.slug}
                className={
                  current
                    ? 'font-semibold text-foreground'
                    : 'text-muted-foreground'
                }
              >
                {tr.lang}
                {current ? '' : ` · ${tr.slug}`}
              </span>
            )
          })}
        </div>
      ) : null}

      <div className="grid gap-6 lg:grid-cols-2">
        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardMeta')}</CardTitle>
              <CardDescription>{t('admin.content.metaDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <FormField label={t('admin.content.fieldTitle')} htmlFor="content-title">
                <Input id="content-title" value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} />
              </FormField>
              <FormField label="Slug" htmlFor="content-slug">
                <Input id="content-slug" value={form.slug} onChange={(e) => setForm({ ...form, slug: e.target.value })} />
                {published && form.slug !== entry?.slug ? (
                  <p className="mt-1 text-xs text-(--warning)">
                    {t('admin.content.slugRedirectWarning', { from: `${basePath}${langPrefix}/${entry?.slug}`, to: `${basePath}${langPrefix}/${form.slug}` })}
                  </p>
                ) : null}
              </FormField>
              <FormField label={t('admin.content.fieldExcerpt')} htmlFor="content-excerpt">
                <Textarea id="content-excerpt" rows={2} value={form.excerpt} onChange={(e) => setForm({ ...form, excerpt: e.target.value })} />
              </FormField>
              <FormField label={t('admin.content.fieldTags')} htmlFor="content-tags">
                <Input id="content-tags" value={form.tags} onChange={(e) => setForm({ ...form, tags: e.target.value })} placeholder="guides, sizing" />
              </FormField>
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label={t('admin.content.fieldLang')} htmlFor="content-lang">
                  {isNew ? (
                    <Select
                      value={form.lang || defaultLang}
                      onValueChange={(v) => setForm({ ...form, lang: v || defaultLang })}
                    >
                      <SelectTrigger id="content-lang">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {langOptions.map((l) => (
                          <SelectItem key={l} value={l}>{l}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <Input id="content-lang" value={form.lang || defaultLang} disabled />
                  )}
                </FormField>
                <FormField label={t('admin.content.fieldBodyFormat')} htmlFor="content-format">
                  <Select value={form.body_format} onValueChange={(v) => setForm({ ...form, body_format: v || 'markdown' })}>
                    <SelectTrigger id="content-format">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="markdown">Markdown</SelectItem>
                      <SelectItem value="html">{t('admin.content.formatHtml')}</SelectItem>
                    </SelectContent>
                  </Select>
                </FormField>
              </div>
              <FormField label={t('admin.content.fieldTemplate')} htmlFor="content-template">
                <Input id="content-template" value={form.template} onChange={(e) => setForm({ ...form, template: e.target.value })} placeholder="article" />
              </FormField>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardSeo')}</CardTitle>
              <CardDescription>{t('admin.content.seoDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <FormField label={t('admin.content.fieldSeoTitle')} htmlFor="content-seo-title">
                <Input id="content-seo-title" value={form.seo_title} onChange={(e) => setForm({ ...form, seo_title: e.target.value })} />
              </FormField>
              <FormField label={t('admin.content.fieldKeywords')} htmlFor="content-keywords">
                <Input id="content-keywords" value={form.keywords} onChange={(e) => setForm({ ...form, keywords: e.target.value })} />
              </FormField>
              <FormField label={t('admin.content.fieldSeoDesc')} htmlFor="content-description">
                <Textarea id="content-description" rows={2} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
              </FormField>
              <FormField label={t('admin.content.fieldTranslationKey')} htmlFor="content-tk">
                <Input id="content-tk" value={form.translation_key} onChange={(e) => setForm({ ...form, translation_key: e.target.value })} />
              </FormField>
              <FormField label={t('admin.content.fieldRedirectFrom')} htmlFor="content-redirect">
                <Input id="content-redirect" value={form.redirect_from} onChange={(e) => setForm({ ...form, redirect_from: e.target.value })} />
              </FormField>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardData')}</CardTitle>
              <CardDescription>{t('admin.content.dataDesc')}</CardDescription>
            </CardHeader>
            <CardContent>
              <Textarea
                id="content-data"
                aria-label={t('admin.content.dataAria')}
                value={form.data}
                onChange={(e) => setForm({ ...form, data: e.target.value })}
                rows={6}
                className="font-mono text-xs"
                placeholder={'{\n  "k": "v"\n}'}
              />
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardCover')}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <FormField label={t('admin.content.fieldCoverUrl')} htmlFor="content-cover">
                <Input id="content-cover" value={form.cover_url} onChange={(e) => setForm({ ...form, cover_url: e.target.value })} placeholder={t('admin.content.coverUrlPlaceholder')} />
              </FormField>
              <FormField label={t('admin.content.fieldUploadCover')} htmlFor="content-cover-file">
                <Input
                  id="content-cover-file"
                  type="file"
                  accept="image/png,image/jpeg,image/webp,image/gif"
                  onChange={(e) => {
                    const file = e.target.files?.[0]
                    if (file) uploadM.mutate(file)
                  }}
                />
              </FormField>
              {form.cover_url ? <img src={form.cover_url} alt="" className="max-h-40 rounded-lg object-cover" /> : null}
            </CardContent>
          </Card>
        </div>

        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardBody')}</CardTitle>
              <CardDescription>{t('admin.content.bodyDesc')}</CardDescription>
            </CardHeader>
            <CardContent>
              <Textarea
                value={form.content}
                onChange={(e) => setForm({ ...form, content: e.target.value })}
                rows={22}
                className="font-mono text-sm"
                placeholder={'## Heading\n\nBody…'}
              />
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('admin.content.cardPreview')}</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3">
              <Button variant="outline" onClick={() => void doPreview()} disabled={previewing}>
                {t('admin.content.renderPreview')}
              </Button>
              {preview ? (
                <div className="content-article" dangerouslySetInnerHTML={{ __html: preview }} />
              ) : (
                <p className="text-sm text-muted-foreground">{t('admin.content.noPreview')}</p>
              )}
              <style dangerouslySetInnerHTML={{ __html: CONTENT_ARTICLE_STYLES }} />
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  )
}

export function ContentAdminNew({
  collection,
  adminPath,
}: {
  collection: string
  adminPath?: string
}) {
  return <ContentAdminEditor collection={collection} isNew adminPath={adminPath} />
}
