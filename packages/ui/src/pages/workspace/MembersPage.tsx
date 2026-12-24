
import { useContext, useEffect, useRef, useState } from 'react'
import { useSearchParamsCompat } from '../../router'
import { t, useT } from '../../i18n'
import * as z from 'zod/mini'
import { UserPlus, Link2, MoreHorizontal } from 'lucide-react'
import {
  PageHeader, PageLoading, PageError, PageEmpty,
} from '../../components/Page'
import { DataTable, type Column } from '../../components/DataTable'
import { FormField } from '../../components/FormField'
import { SecretModal, ImpactConfirmation } from '../../components/SecretModal'
import { useConfirm } from '../../components/ConfirmDialog'
import { ReauthDialog } from '../../components/ReauthDialog'
import { toast } from '../../components/toast'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/input'
import { Badge } from '../../components/ui/badge'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger,
} from '../../components/ui/dropdown-menu'
import { StatusBadge } from '../../components/StatusBadge'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '../../components/ui/tabs'
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '../../components/ui/select'
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '../../components/ui/dialog'
import { useZodForm, AuthContext } from '@ploykit/hooks'
import {
  useMembers, useMemberMutations, ASSIGNABLE_ROLES, LIST_PAGE_SIZE,
  type PKMember, type PKInvitation, type PKShareLink,
} from '@ploykit/hooks'
import { formatDateTime, ROLE_LABEL } from '../../lib/utils'
import { apiErrorMessage } from '../../lib/api-error'
import { useReauth } from '../../hooks/useReauth'
import { roleSatisfies, permKeyVisible } from '@ploykit/hooks'



// i18n (plan B): validation copy uses an error function -- dictionary resolved at safeParse time, language follows setUiLang.
export const inviteSchema = z.object({
  email: z.string().check(
    z.minLength(1, { error: () => t('workspace.members.form.emailRequired') }),
    z.email({ error: () => t('workspace.members.form.emailInvalid') }),
  ),
  role: z.enum(['admin', 'member']),
})
type InviteForm = z.infer<typeof inviteSchema>

export const shareLinkSchema = z.object({
  role: z.enum(['admin', 'member']),
  max_uses: z.number().check(
    z.int({ error: () => t('workspace.members.form.mustBeInteger') }),
    z.minimum(1, { error: () => t('workspace.members.form.minUses') }),
    z.maximum(10000),
  ),
  ttl_hours: z.number().check(
    z.int({ error: () => t('workspace.members.form.mustBeInteger') }),
    z.minimum(1, { error: () => t('workspace.members.form.minTtlHours') }),
    z.maximum(24 * 30),
  ),
})
type ShareLinkForm = z.infer<typeof shareLinkSchema>



const MEMBER_TABS = ['members', 'invitations', 'share-links'] as const
type MembersTab = (typeof MEMBER_TABS)[number]


function pageFromParams(v: string | null): number {
  const n = Number.parseInt(v ?? '', 10)
  return Number.isInteger(n) && n >= 1 ? n : 1
}

export interface MembersPageProps {
  /** No props needed: workspace context comes from PloykitProvider. The prop channel is kept for product extension. */
}

export function MembersPage(_props: MembersPageProps = {}) {
  const t = useT() // i18n (plan B): this page's copy comes from the g5 shard dictionary, en default, zh optional



  const [searchParams, setSearchParams] = useSearchParamsCompat()
  const tabParam = searchParams.get('tab')
  const tab: MembersTab =
    tabParam !== null && (MEMBER_TABS as readonly string[]).includes(tabParam)
      ? (tabParam as MembersTab)
      : 'members'
  const memberPage = pageFromParams(searchParams.get('mpage'))
  const invitePage = pageFromParams(searchParams.get('ipage'))
  const linkPage = pageFromParams(searchParams.get('lpage'))

  const setTab = (v: string) => {
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev)
      next.set('tab', v)
      return next
    })
  }
  const setPageParam = (key: 'mpage' | 'ipage' | 'lpage', page: number) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.set(key, String(page))
        return next
      },
      { replace: true },
    )
  }
  const {
    wsId, myRole, rolePerms, members, membersTotal, invitations, invitationsTotal,
    shareLinks, shareLinksTotal, loading, membersError, invitationsError,
    shareLinksError, refetchAll,
  } = useMembers({ members: memberPage, invitations: invitePage, shareLinks: linkPage })
  const mut = useMemberMutations()
  const confirm = useConfirm()
  const reauth = useReauth()
  const auth = useContext(AuthContext)
  const myUserId = auth?.user?.id

  const [inviteOpen, setInviteOpen] = useState(false)
  const [shareOpen, setShareOpen] = useState(false)
  const [secret, setSecret] = useState<string | null>(null)
  
  
  const [transferTarget, setTransferTarget] = useState<PKMember | null>(null)

  const inviteForm = useZodForm<InviteForm>({
    schema: inviteSchema,
    defaultValues: { email: '', role: 'member' },
  })
  const linkForm = useZodForm<ShareLinkForm>({
    schema: shareLinkSchema,
    defaultValues: { role: 'member', max_uses: 10, ttl_hours: 72 },
  })

  // Switching workspaces keeps the route's search params; pagination offsets
  // from the previous workspace would show an out-of-range page ("no members"
  // while the new workspace actually has rows).
  const prevWsIdRef = useRef(wsId)
  useEffect(() => {
    if (prevWsIdRef.current === wsId) return
    prevWsIdRef.current = wsId
    setSearchParams((prev) => {
      const next = new URLSearchParams(prev)
      next.delete('mpage')
      next.delete('ipage')
      next.delete('lpage')
      return next
    }, { replace: true })
  }, [wsId, setSearchParams])

  // Clamp an out-of-range page after the total shrinks (member removed, etc.).
  useEffect(() => {
    if (loading) return
    const maxMembers = Math.max(1, Math.ceil(membersTotal / LIST_PAGE_SIZE))
    if (memberPage > maxMembers) setPageParam('mpage', maxMembers)
    const maxInvites = Math.max(1, Math.ceil(invitationsTotal / LIST_PAGE_SIZE))
    if (invitePage > maxInvites) setPageParam('ipage', maxInvites)
    const maxLinks = Math.max(1, Math.ceil(shareLinksTotal / LIST_PAGE_SIZE))
    if (linkPage > maxLinks) setPageParam('lpage', maxLinks)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, membersTotal, invitationsTotal, shareLinksTotal, memberPage, invitePage, linkPage])

  if (!wsId) {
    return (
      <div>
        <PageHeader title={t('workspace.members.title')} />
        <PageEmpty label={t('workspace.members.needWorkspace')} />
      </div>
    )
  }
  if (loading) return <PageLoading label={t('workspace.members.loading')} />
  if (membersError) {
    return (
      <PageError
        message={apiErrorMessage(membersError, t('workspace.members.loadError'))}
        onRetry={() => refetchAll()}
      />
    )
  }

  
  
  // Effective permission keys (role override aware). Legacy payloads without
  // role_perms keep the old role-name heuristic so members are not shown
  // admin-only actions.
  const canInvite = rolePerms
    ? permKeyVisible(rolePerms, 'members:invite')
    : roleSatisfies(myRole ?? undefined, 'admin')
  const canWrite = rolePerms
    ? permKeyVisible(rolePerms, 'members:write')
    : roleSatisfies(myRole ?? undefined, 'admin')
  const canRemove = rolePerms
    ? permKeyVisible(rolePerms, 'members:remove')
    : roleSatisfies(myRole ?? undefined, 'admin')
  const canManage = canInvite || canWrite || canRemove
  const canTransfer = myRole === 'owner'

  

  const onRoleChange = async (m: PKMember, role: string) => {
    if (role === m.role) return
    try {
      await mut.updateRole.mutateAsync({ userId: m.user_id, role })
      toast.success(t('workspace.members.toastRoleChanged', { email: m.email, role: ROLE_LABEL[role] ?? role }))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.members.toastRoleChangeFailed')))
    }
  }

  const onRemove = async (m: PKMember) => {
    if (!(await confirm({
      title: t('workspace.members.removeMember'),
      description: t('workspace.members.removeConfirmDesc', { email: m.email }),
      confirmText: t('workspace.members.removeConfirmButton'), danger: true,
    }))) return
    try {
      await mut.removeMember.mutateAsync(m.user_id)
      toast.success(t('workspace.members.toastRemoved', { email: m.email }))
    } catch (e) {

      toast.error(apiErrorMessage(e, t('workspace.members.toastRemoveFailed')) + (isConflict(e) ? t('workspace.members.removeConflictHint') : ''))
    }
  }

  const onRevokeInvite = async (inv: PKInvitation) => {
    if (!(await confirm({
      title: t('workspace.members.revokeInviteTitle'),
      description: t('workspace.members.revokeInviteDesc', { email: inv.email }),
      confirmText: t('workspace.members.revokeButton'), danger: true,
    }))) return
    try {
      await mut.revokeInvitation.mutateAsync(inv.id)
      toast.success(t('workspace.members.toastInviteRevoked'))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.members.toastRevokeFailed')))
    }
  }

  const onRevokeLink = async (link: PKShareLink) => {
    if (!(await confirm({
      title: t('workspace.members.revokeLinkTitle'),
      description: t('workspace.members.revokeLinkDesc', { prefix: link.code_prefix }),
      confirmText: t('workspace.members.revokeButton'), danger: true,
    }))) return
    try {
      await mut.revokeShareLink.mutateAsync(link.id)
      toast.success(t('workspace.members.toastLinkRevoked'))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.members.toastRevokeFailed')))
    }
  }

  

  
  
  
  const performTransfer = async (m: PKMember) => {
    await mut.transferOwnership.mutateAsync(m.user_id)
    toast.success(t('workspace.members.toastTransferDone', { email: m.email }))
  }

  const onTransfer = async () => {
    const m = transferTarget
    if (!m) return
    try {
      await performTransfer(m)
      setTransferTarget(null)
    } catch (e) {
      if (reauth.requestReauth(e, () => performTransfer(m))) {
        // ImpactConfirmation closes through its onOpenChange(false); the
        // verification dialog owns the retry from here.
        return
      }
      toast.error(apiErrorMessage(e, t('workspace.members.toastTransferFailed')))
      // Keep the confirmation dialog open so the user can retry or cancel.
      throw e
    }
  }

  const submitInvite = inviteForm.handleSubmit(async (values) => {
    try {
      await mut.invite.mutateAsync(values)
      toast.success(t('workspace.members.toastInviteSent', { email: values.email }))
      inviteForm.reset()
      setInviteOpen(false)
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.members.toastInviteFailed')))
    }
  })

  const submitLink = linkForm.handleSubmit(async (values) => {
    try {
      const res = await mut.createShareLink.mutateAsync(values)
      setSecret(res.code)
      linkForm.reset()
      setShareOpen(false)
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.members.toastLinkCreateFailed')))
    }
  })

  

  const memberColumns: Column<PKMember>[] = [
    {
      key: 'email',
      header: t('workspace.members.colEmail'),
      className: 'w-[28%]',
      render: (m) => (
        <div className="min-w-0">
          <p className="truncate font-medium text-foreground">{m.email}</p>
          {m.display_name && <p className="truncate text-xs text-muted-foreground">{m.display_name}</p>}
        </div>
      ),
    },
    {
      key: 'role',
      header: t('workspace.members.colRole'),
      className: 'w-[20%]',
      render: (m) =>
        m.role === 'owner' ? (
          <Badge variant="outline">{ROLE_LABEL.owner}</Badge>
        ) : canWrite && m.user_id !== myUserId ? (
          <Select value={m.role} onValueChange={(v) => typeof v === 'string' && onRoleChange(m, v)}>
            <SelectTrigger size="sm" aria-label={t('workspace.members.roleChangeAria', { email: m.email })}>
              <SelectValue>{ROLE_LABEL[m.role] ?? m.role}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {ASSIGNABLE_ROLES.map((r) => (
                <SelectItem key={r} value={r}>{ROLE_LABEL[r]}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <Badge variant="secondary">{ROLE_LABEL[m.role] ?? m.role}</Badge>
        ),
    },
    {
      key: 'created_at',
      header: t('workspace.members.colJoinedAt'),
      className: 'w-[22%]',
      render: (m) => <span className="text-muted-foreground">{formatDateTime(m.created_at)}</span>,
    },
    {
      key: 'actions',
      header: t('workspace.members.colActions'),
      className: 'w-[22%] text-right',
      render: (m) =>
        m.role !== 'owner' && m.user_id !== myUserId && (canWrite || canRemove || canTransfer) ? (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={<Button variant="ghost" size="icon" aria-label={t('workspace.members.moreActionsAria', { email: m.email })} />}
            >
              <MoreHorizontal className="size-4" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-40">
              {canTransfer && (
                <DropdownMenuItem
                  disabled={mut.transferOwnership.isPending}
                  onClick={() => setTransferTarget(m)}
                >
                  {t('workspace.members.transferOwnership')}
                </DropdownMenuItem>
              )}
              {canRemove && (
                <DropdownMenuItem
                  variant="destructive"
                  disabled={mut.removeMember.isPending}
                  onClick={() => onRemove(m)}
                >
                  {t('workspace.members.removeMember')}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        ) : null,
    },
  ]

  const invitationColumns: Column<PKInvitation>[] = [
    { key: 'email', header: t('workspace.members.colEmail'), render: (i) => <span className="font-medium">{i.email}</span> },
    { key: 'role', header: t('workspace.members.colRole'), render: (i) => <Badge variant="secondary">{ROLE_LABEL[i.role] ?? i.role}</Badge> },
    { key: 'status', header: t('workspace.members.colStatus'), render: (i) => <StatusBadge status={i.status} /> },
    {
      key: 'expires_at', header: t('workspace.members.colExpiresAt'),
      render: (i) => <span className="text-muted-foreground">{formatDateTime(i.expires_at)}</span>,
    },
    {
      key: 'actions', header: t('workspace.members.colActions'), className: 'text-right',
      render: (i) =>
        i.status === 'pending' && canInvite ? (
          <Button size="sm" variant="outline" disabled={mut.revokeInvitation.isPending} onClick={() => onRevokeInvite(i)}>
            {t('workspace.members.revokeButton')}
          </Button>
        ) : null,
    },
  ]

  const shareLinkColumns: Column<PKShareLink>[] = [
    {
      key: 'code_prefix', header: t('workspace.members.colJoinCode'),
      render: (l) => <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{l.code_prefix}…</code>,
    },
    { key: 'role', header: t('workspace.members.colGrantedRole'), render: (l) => <Badge variant="secondary">{ROLE_LABEL[l.role] ?? l.role}</Badge> },
    {
      key: 'uses', header: t('workspace.members.colUses'),
      render: (l) => (
        <span className="tabular-nums">
          {l.uses} / {l.max_uses === -1 ? t('workspace.members.usesUnlimited') : l.max_uses}
        </span>
      ),
    },
    {
      key: 'expires_at', header: t('workspace.members.colExpiresAt'),
      render: (l) => <span className="text-muted-foreground">{formatDateTime(l.expires_at)}</span>,
    },
    {
      key: 'actions', header: t('workspace.members.colActions'), className: 'text-right',
      render: (l) =>
        canInvite ? (
          <Button size="sm" variant="outline" disabled={mut.revokeShareLink.isPending} onClick={() => onRevokeLink(l)}>
            {t('workspace.members.revokeButton')}
          </Button>
        ) : null,
    },
  ]

  return (
    <div>
      <PageHeader
        title={t('workspace.members.title')}
        actions={
          canInvite ? (
            <>
              <Button variant="outline" onClick={() => setShareOpen(true)}>
                <Link2 /> {t('workspace.members.createLink')}
              </Button>
              <Button onClick={() => setInviteOpen(true)}>
                <UserPlus /> {t('workspace.members.inviteMember')}
              </Button>
            </>
          ) : undefined
        }
      />

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="members">{t('workspace.members.tabMembers', { count: membersTotal })}</TabsTrigger>
          <TabsTrigger value="invitations">{t('workspace.members.tabInvitations', { count: invitationsTotal })}</TabsTrigger>
          <TabsTrigger value="share-links">{t('workspace.members.tabShareLinks', { count: shareLinksTotal })}</TabsTrigger>
        </TabsList>

        <TabsContent value="members" className="mt-4">
          <DataTable
            columns={memberColumns}
            rows={members}
            rowKey={(m) => m.user_id}
            empty={<PageEmpty label={t('workspace.members.membersEmpty')} />}
            pagination={{
              page: memberPage,
              pageSize: LIST_PAGE_SIZE,
              total: membersTotal,
              onPageChange: (p) => setPageParam('mpage', p),
            }}
          />
        </TabsContent>

        <TabsContent value="invitations" className="mt-4">
          {invitationsError ? (

            <PageError
              message={apiErrorMessage(invitationsError, t('workspace.members.invitationsLoadError'))}
              onRetry={() => refetchAll()}
            />
          ) : (
            <DataTable
              columns={invitationColumns}
              rows={invitations}
              rowKey={(i) => i.id}
              empty={<PageEmpty label={t('workspace.members.invitationsEmpty')} hint={t('workspace.members.invitationsEmptyHint')} />}
              pagination={{
                page: invitePage,
                pageSize: LIST_PAGE_SIZE,
                total: invitationsTotal,
                onPageChange: (p) => setPageParam('ipage', p),
              }}
            />
          )}
        </TabsContent>

        <TabsContent value="share-links" className="mt-4">
          {shareLinksError ? (

            <PageError
              message={apiErrorMessage(shareLinksError, t('workspace.members.linksLoadError'))}
              onRetry={() => refetchAll()}
            />
          ) : (
            <DataTable
              columns={shareLinkColumns}
              rows={shareLinks}
              rowKey={(l) => l.id}
              empty={

                <PageEmpty label={t('workspace.members.linksEmpty')} hint={t('workspace.members.linksEmptyHint')} />
              }
              pagination={{
                page: linkPage,
                pageSize: LIST_PAGE_SIZE,
                total: shareLinksTotal,
                onPageChange: (p) => setPageParam('lpage', p),
              }}
            />
          )}
        </TabsContent>
      </Tabs>

      {/* Invite dialog */}
      <Dialog open={inviteOpen} onOpenChange={setInviteOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('workspace.members.inviteMember')}</DialogTitle>
            <DialogDescription>{t('workspace.members.inviteDialogDesc')}</DialogDescription>
          </DialogHeader>
          {/* B7: noValidate turns off native browser validation bubbles -- the only error-copy outlet remains the zod
            * below (inviteSchema fallback kept: field-level copy + aria association do not drift with browser
            * language, jsdom/real browser behavior consistent). */}
          <form className="space-y-4" onSubmit={submitInvite} noValidate>
            <FormField label={t('workspace.members.fieldEmail')} error={inviteForm.formState.errors.email?.message} htmlFor="invite-email">
              {/* B7: semantic type="email" -- mobile brings up the email keyboard, desktop autofill recognizes it;
                * IME compatibility: only tilts the soft keyboard toward ASCII layout, Chinese IME paste/switch to English
                * for the domain part is unaffected; validation is still decided uniformly by zod (see noValidate above). */}
              <Input id="invite-email" type="email" autoComplete="email" placeholder="name@example.com" {...inviteForm.register('email')} />
            </FormField>
            <FormField label={t('workspace.members.fieldGrantRole')} error={inviteForm.formState.errors.role?.message}>
              <Select
                value={inviteForm.watch('role')}
                onValueChange={(v) => typeof v === 'string' && inviteForm.setValue('role', v as 'admin' | 'member')}
              >
                <SelectTrigger className="w-full" aria-label={t('workspace.members.inviteRoleAria')}>
                  <SelectValue>{ROLE_LABEL[inviteForm.watch('role')]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {ASSIGNABLE_ROLES.map((r) => (
                    <SelectItem key={r} value={r}>{ROLE_LABEL[r]}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </FormField>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setInviteOpen(false)}>{t('workspace.members.cancel')}</Button>
              <Button type="submit" disabled={mut.invite.isPending}>
                {mut.invite.isPending ? t('workspace.members.sending') : t('workspace.members.sendInvite')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Create join-code dialog */}
      <Dialog open={shareOpen} onOpenChange={setShareOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('workspace.members.createLink')}</DialogTitle>
            <DialogDescription>
              {t('workspace.members.createLinkDesc')}
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={submitLink}>
            <FormField label={t('workspace.members.fieldGrantRole')} error={linkForm.formState.errors.role?.message}>
              <Select
                value={linkForm.watch('role')}
                onValueChange={(v) => typeof v === 'string' && linkForm.setValue('role', v as 'admin' | 'member')}
              >
                <SelectTrigger className="w-full" aria-label={t('workspace.members.linkRoleAria')}>
                  <SelectValue>{ROLE_LABEL[linkForm.watch('role')]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {ASSIGNABLE_ROLES.map((r) => (
                    <SelectItem key={r} value={r}>{ROLE_LABEL[r]}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </FormField>
            <FormField label={t('workspace.members.fieldMaxUses')} error={linkForm.formState.errors.max_uses?.message} htmlFor="link-max">
              <Input id="link-max" type="number" min={1} {...linkForm.register('max_uses', { valueAsNumber: true })} />
            </FormField>
            <FormField label={t('workspace.members.fieldTtl')} error={linkForm.formState.errors.ttl_hours?.message} htmlFor="link-ttl">
              <Input id="link-ttl" type="number" min={1} {...linkForm.register('ttl_hours', { valueAsNumber: true })} />
            </FormField>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setShareOpen(false)}>{t('workspace.members.cancel')}</Button>
              <Button type="submit" disabled={mut.createShareLink.isPending}>
                {mut.createShareLink.isPending ? t('workspace.members.creating') : t('workspace.members.create')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* One-time redemption code */}
      <SecretModal
        open={secret !== null}
        onOpenChange={(o) => !o && setSecret(null)}
        secretName={t('workspace.members.joinCode')}
        secretValue={secret ?? ''}
      />
      {transferTarget && (
        <ImpactConfirmation
          open
          onOpenChange={(o) => {
            if (!o) setTransferTarget(null)
          }}
          onConfirm={onTransfer}
          pending={mut.transferOwnership.isPending}
          title={t('workspace.members.transferTitle', { email: transferTarget.email })}
          confirmText={t('workspace.members.transferConfirm')}
          danger
          impacts={[
            t('workspace.members.transferImpactOwner', { email: transferTarget.email }),
            t('workspace.members.transferImpactSelf'),
          ]}
        />
      )}

      <ReauthDialog
        open={reauth.open}
        retry={reauth.retryAction}
        challenge={reauth.challenge}
        onClose={reauth.close}
      />
    </div>
  )
}

function isConflict(e: unknown): boolean {
  return typeof e === 'object' && e !== null && 'status' in e && (e as { status?: number }).status === 409
}
