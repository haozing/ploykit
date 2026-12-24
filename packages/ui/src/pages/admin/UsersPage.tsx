
import { useEffect, useState, type FormEvent } from 'react';
import { useNavigate, useSearchParamsCompat } from '../../router';
import {
  MoreHorizontal,
  LogIn,
  Plus,
  ShieldCheck,
  ShieldOff,
  UserCog,
  UserRoundSearch,
} from 'lucide-react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { components } from '@ploykit/client';
import { useConfirm } from '../../components/ConfirmDialog';
import { DataTable, type Column } from '../../components/DataTable';
import { FormField } from '../../components/FormField';
import { PasswordField } from '../../components/PasswordField';
import { PageEmpty, PageError, PageHeader } from '../../components/Page';
import { ImpactConfirmation } from '../../components/SecretModal';
import { toast } from '../../components/toast';
import { Badge } from '../../components/ui/badge'
import { StatusBadge } from '../../components/StatusBadge';
import { Button } from '../../components/ui/button';
import { Input } from '../../components/ui/input';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '../../components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '../../components/ui/dropdown-menu';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '../../components/ui/select';
import { useApi } from '@ploykit/hooks';
import { useAuth } from '@ploykit/hooks';
import { useT } from '../../i18n';
import { formatDate, formatDateTime } from '../../lib/utils';
import {
  ADMIN_PAGE_SIZE,
  adminError,
  adminListQuery,
  type AdminListEnvelope,
} from './shared';

type AdminUser = components['schemas']['AdminUser'];


// Status filter options: labels come from the i18n dictionary (g2 shard); the component resolves copy by labelKey.
const STATUS_OPTIONS: { value: string; labelKey: string }[] = [
  { value: 'active', labelKey: 'admin.users.statusActive' },
  { value: 'disabled', labelKey: 'admin.users.statusBanned' },
  { value: 'deleted', labelKey: 'admin.users.statusDeleted' },
];

type RowAction =
  | { kind: 'disable'; user: AdminUser }
  | { kind: 'enable'; user: AdminUser }
  | { kind: 'impersonate'; user: AdminUser };

export interface UsersPageProps {
  
  impersonatePath?: string;
}

export function UsersPage({ impersonatePath = '/app' }: UsersPageProps = {}) {
  const api = useApi();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const me = useAuth().user;
  const t = useT();
  const statusOptions = STATUS_OPTIONS.map((s) => ({ value: s.value, label: t(s.labelKey) }));
  
  
  const [searchParams, setSearchParams] = useSearchParamsCompat();
  const q = searchParams.get('q') ?? '';
  const statusParam = searchParams.get('status') ?? '';
  const status = STATUS_OPTIONS.some((s) => s.value === statusParam)
    ? statusParam
    : '';
  const page = Math.max(
    1,
    Number.parseInt(searchParams.get('page') ?? '1', 10) || 1,
  );
  const applyFilter = (nextQ: string, nextStatus: string, nextPage: number) => {
    setSearchParams((prev) => {
      const p = new URLSearchParams(prev);
      if (nextQ) p.set('q', nextQ);
      else p.delete('q');
      if (nextStatus) p.set('status', nextStatus);
      else p.delete('status');
      if (nextPage > 1) p.set('page', String(nextPage));
      else p.delete('page');
      return p;
    }, { replace: true });
  };
  const [searchInput, setSearchInput] = useState(q);
  // Keep the input in sync with browser back/forward / external URL changes.
  useEffect(() => {
    setSearchInput(q);
  }, [q]);
  const [action, setAction] = useState<RowAction | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [createEmail, setCreateEmail] = useState('');
  const [createDisplayName, setCreateDisplayName] = useState('');
  const [createPassword, setCreatePassword] = useState('');

  
  useEffect(() => {
    const timer = setTimeout(() => {
      const next = searchInput.trim();
      if (next !== q) applyFilter(next, status, 1);
    }, 300);
    return () => clearTimeout(timer);
    // applyFilter reads searchParams through the functional setter, so the
    // timer always sees the latest status/URL even if the user changed the
    // status dropdown while typing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [searchInput, status]);

  const usersQ = useQuery({
    queryKey: ['admin', 'users', page, q, status],
    queryFn: () =>
      api.get<AdminListEnvelope<AdminUser>>(
        `/api/admin/users${adminListQuery(page, ADMIN_PAGE_SIZE, { q, status })}`,
      ),
  });

  
  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['admin', 'users'] });
    void qc.invalidateQueries({ queryKey: ['admin', 'user'] });
    void qc.invalidateQueries({ queryKey: ['admin', 'stats'] });
  };

  const statusM = useMutation({
    mutationFn: (v: { user: AdminUser; status: 'active' | 'disabled' }) =>
      api.patch(`/api/admin/users/${v.user.id}/status`, { status: v.status }),
    onSuccess: (_d, v) => {
      toast.success(
        v.status === 'disabled'
          ? t('admin.users.banToast', { email: v.user.email })
          : t('admin.users.unbanToast', { email: v.user.email }),
      );
      setAction(null);
      void invalidate();
    },
    onError: (e) => toast.error(adminError(e, t('admin.users.actionFailed'))),
  });

  const resetCreateForm = () => {
    setCreateEmail('');
    setCreateDisplayName('');
    setCreatePassword('');
  };
  const closeCreate = () => {
    setCreateOpen(false);
    resetCreateForm();
  };
  const createM = useMutation({
    mutationFn: (body: { email: string; password: string; display_name: string }) =>
      api.post<AdminUser>('/api/admin/users', body),
    onSuccess: (u) => {
      toast.success(t('admin.users.createToast', { email: u?.email || createEmail.trim() }));
      closeCreate();
      void invalidate();
    },
    onError: (e) => toast.error(adminError(e, t('admin.users.createFailed'))),
  });
  const submitCreate = (e: FormEvent) => {
    e.preventDefault();
    const email = createEmail.trim();
    const displayName = createDisplayName.trim();
    if (!email || !displayName || !createPassword) {
      toast.error(t('admin.users.createRequired'));
      return;
    }
    createM.mutate({ email, password: createPassword, display_name: displayName });
  };

  const adminFlagM = useMutation({
    mutationFn: (v: { user: AdminUser; isAdmin: boolean }) =>
      api.patch(`/api/admin/users/${v.user.id}/admin`, { is_admin: v.isAdmin }),
    onSuccess: (_d, v) => {
      toast.success(
        v.isAdmin
          ? t('admin.users.grantAdminToast', { email: v.user.email })
          : t('admin.users.revokeAdminToast', { email: v.user.email }),
      );
      void invalidate();
    },
    onError: (e) => toast.error(adminError(e, t('admin.users.actionFailed'))),
  });

  
  const impersonateM = useMutation({
    mutationFn: (user: AdminUser) =>
      api.post(`/api/admin/users/${user.id}/impersonate`),
    onSuccess: () => {
      window.location.href = impersonatePath;
    },
    onError: (e) => {
      toast.error(adminError(e, t('admin.users.impersonateFailed')));
      setAction(null);
    },
  });

  const onToggleAdmin = async (user: AdminUser) => {
    const revoke = user.is_platform_admin;
    const ok = await confirm({
      title: revoke ? t('admin.users.revokeAdmin') : t('admin.users.grantAdmin'),
      description: revoke
        ? t('admin.users.revokeAdminDesc', { email: user.email })
        : t('admin.users.grantAdminDesc', { email: user.email }),
      confirmText: revoke
        ? t('admin.users.revokeAdminConfirm')
        : t('admin.users.grantAdminConfirm'),
      danger: revoke,
    });
    if (ok) adminFlagM.mutate({ user, isAdmin: !revoke });
  };

  const raw = usersQ.data?.items ?? [];
  const total = usersQ.data?.total ?? 0;
  
  const pastEnd = !usersQ.isPending && raw.length === 0 && page > 1;
  const filtered = !!(q || status);

  const columns: Column<AdminUser>[] = [
    {
      key: 'email',
      header: t('admin.users.colUser'),
      render: (u) => (
        <div className="min-w-0">
          <p className="truncate font-medium">
            {u.email}
            {u.is_platform_admin && (
              <Badge variant="secondary" className="ml-2">
                {t('admin.users.platformAdminBadge')}
              </Badge>
            )}
          </p>
          <p className="truncate text-xs text-muted-foreground">
            {u.display_name || '—'}
          </p>
        </div>
      ),
    },
    {
      key: 'status',
      header: t('admin.users.colStatus'),
      className: 'w-24',
      render: (u) => <StatusBadge status={u.status} />,
    },
    {
      key: 'email_verified',
      header: t('admin.users.colEmailVerified'),
      className: 'w-24',
      render: (u) =>
        u.email_verified ? (
          <Badge variant="outline">{t('admin.users.verifiedBadge')}</Badge>
        ) : (
          <Badge variant="outline" className="text-muted-foreground">
            {t('admin.users.unverifiedBadge')}
          </Badge>
        ),
    },
    {
      key: 'created_at',
      header: t('admin.users.colCreatedAt'),
      className: 'w-28',
      render: (u) => (
        <span className="whitespace-nowrap text-muted-foreground">
          {formatDate(u.created_at)}
        </span>
      ),
    },
    {
      key: 'last_login_at',
      header: t('admin.users.colLastLogin'),
      className: 'w-44',
      render: (u) => (
        <span className="whitespace-nowrap text-muted-foreground">
          {u.last_login_at ? formatDateTime(u.last_login_at) : t('admin.users.neverSignedIn')}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('admin.users.colActions'),
      className: 'w-16',
      render: (u) => {

        if (me?.id === u.id) {
          return (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => navigate(`/admin/users/${u.id}`)}
            >
              <UserRoundSearch /> {t('admin.users.detailsBtn')}
            </Button>
          );
        }
        return (
          <DropdownMenu>
            {/* Trigger uses Button (WebhooksPage render mounting precedent): gets Button
              * semantics and consistent visuals; aria-label keeps row-level meaning (action {email}) */}
            <DropdownMenuTrigger
              render={
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t('admin.users.rowActionsAria', { email: u.email })}
                />
              }
            >
              <MoreHorizontal size={16} aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              {/* GroupLabel must be wrapped in Group (Base UI Menu.GroupLabel reads group context on render;
                * placing it directly in Content throws #31 and crashes the page -- B-users-1 S0 fix) */}
              <DropdownMenuGroup>
                <DropdownMenuLabel className="truncate">
                  {u.email}
                </DropdownMenuLabel>
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onClick={() => navigate(`/admin/users/${u.id}`)}
              >
                <UserRoundSearch /> {t('admin.users.menuUserDetail')}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              {u.status === 'active' && (
                <DropdownMenuItem
                  variant="destructive"
                  onClick={() => setAction({ kind: 'disable', user: u })}
                >
                  <ShieldOff /> {t('admin.users.menuBan')}
                </DropdownMenuItem>
              )}
              {u.status === 'disabled' && (
                <DropdownMenuItem
                  onClick={() => setAction({ kind: 'enable', user: u })}
                >
                  <ShieldCheck /> {t('admin.users.menuUnban')}
                </DropdownMenuItem>
              )}
              {/* Tombstone (soft-deleted) accounts: no ban/unban, privilege or
                  impersonation actions — they are not active identities. */}
              {(u.status === 'active' || u.status === 'disabled') && (
                <DropdownMenuItem onClick={() => void onToggleAdmin(u)}>
                  <UserCog />{' '}
                  {u.is_platform_admin ? t('admin.users.revokeAdmin') : t('admin.users.grantAdmin')}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
              {/* Admin impersonating another admin is forbidden by the server (prevents privilege escape); disable the entry in-row */}
              {u.status === 'active' && (
                <DropdownMenuItem
                  disabled={u.is_platform_admin}
                  onClick={() => setAction({ kind: 'impersonate', user: u })}
                >
                  <LogIn /> {t('admin.users.menuImpersonate')}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        );
      },
    },
  ];

  return (
    <div>
      <PageHeader
        title={t('admin.users.title')}
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <Plus aria-hidden="true" /> {t('admin.users.createAction')}
          </Button>
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Input
          className="w-72"
          placeholder={t('admin.users.searchPlaceholder')}
          aria-label={t('admin.users.searchAria')}
          value={searchInput}
          onChange={(e) => setSearchInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') applyFilter(searchInput.trim(), status, 1);
          }}
        />
        <Select
          value={status || 'all'}
          onValueChange={(v) => {
            const next =
              typeof v === 'string' && v !== 'all' ? v : '';
            applyFilter(q, next, 1);
          }}
        >
          <SelectTrigger size="sm" className="w-44" aria-label={t('admin.users.filterStatusAria')}>
            <SelectValue>
              {status
                ? (statusOptions.find((s) => s.value === status)?.label ??
                  status)
                : t('admin.users.allStatuses')}
            </SelectValue>
          </SelectTrigger>
          <SelectContent align="start">
            <SelectItem value="all">{t('admin.users.allStatuses')}</SelectItem>
            {statusOptions.map((s) => (
              <SelectItem key={s.value} value={s.value}>
                {s.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {filtered && (
          <Button
            variant="ghost"
            size="sm"
            className="text-muted-foreground"
            onClick={() => {
              setSearchInput('');
              applyFilter('', '', 1);
            }}
          >
            {t('admin.users.clearFilters')}
          </Button>
        )}
      </div>

      {usersQ.isError ? (
        <PageError
          message={adminError(usersQ.error, t('admin.users.loadFailed'))}
          onRetry={() => void usersQ.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          rows={raw}
          rowKey={(u) => u.id}
          loading={usersQ.isPending}
          pagination={{
            page,
            pageSize: ADMIN_PAGE_SIZE,
            total,
            onPageChange: (p) => applyFilter(q, status, p),
          }}
          empty={
            pastEnd ? (
              <div className="flex flex-col items-center gap-2">
                <PageEmpty
                  label={t('admin.users.emptyPastEnd')}
                  hint={t('admin.users.emptyPastEndHint')}
                />
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => applyFilter(q, status, 1)}
                >
                  {t('admin.users.backToFirstPage')}
                </Button>
              </div>
            ) : filtered ? (
              <PageEmpty
                label={t('admin.users.emptyNoMatch')}
                hint={t('admin.users.emptyNoMatchHint')}
              />
            ) : (
              <PageEmpty label={t('admin.users.emptyNoUsers')} />
            )
          }
        />
      )}

      {/* Ban/unban: impact confirmation (executable only after ticking accept) */}
      <ImpactConfirmation
        open={action?.kind === 'disable' || action?.kind === 'enable'}
        onOpenChange={(o) => !o && setAction(null)}
        title={
          action?.kind === 'disable'
            ? t('admin.users.banTitle', { email: action.user.email })
            : action?.kind === 'enable'
              ? t('admin.users.unbanTitle', { email: action.user.email })
              : ''
        }
        danger={action?.kind === 'disable'}
        confirmText={action?.kind === 'disable' ? t('admin.users.banConfirm') : t('admin.users.unbanConfirm')}
        impacts={
          action?.kind === 'disable'
            ? [
                t('admin.users.impactBanLogin'),
                t('admin.users.impactDataKept'),
                t('admin.users.impactAuditLog'),
              ]
            : [t('admin.users.impactUnbanLogin'), t('admin.users.impactAuditLog')]
        }
        onConfirm={() => {
          if (action) {
            statusM.mutate({
              user: action.user,
              status: action.kind === 'disable' ? 'disabled' : 'active',
            });
          }
        }}
      />

      {/* Impersonate: impact confirmation; on success full-page navigate to /app (cookie already overwritten by target session) */}
      <ImpactConfirmation
        open={action?.kind === 'impersonate'}
        onOpenChange={(o) => !o && setAction(null)}
        title={
          action?.kind === 'impersonate'
            ? t('admin.users.impersonateTitle', { email: action.user.email })
            : ''
        }
        confirmText={t('admin.users.impersonateConfirm')}
        pending={impersonateM.isPending}
        impacts={[
          t('admin.users.impactImpersonateBrowser'),
          t('admin.users.impactImpersonateSession'),
          t('admin.users.impactImpersonateAudit'),
        ]}
        onConfirm={() => {
          if (action?.kind === 'impersonate') impersonateM.mutate(action.user);
        }}
      />

      {/* Create user: POST /api/admin/users (no email; password set by admin and communicated offline) */}
      <Dialog
        open={createOpen}
        onOpenChange={(o) => {
          if (o) setCreateOpen(true);
          else closeCreate();
        }}
      >
        <DialogContent size="md">
          <DialogHeader>
            <DialogTitle>{t('admin.users.createTitle')}</DialogTitle>
            <DialogDescription>{t('admin.users.createDesc')}</DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={submitCreate}>
            <FormField label={t('admin.users.fieldEmail')} htmlFor="new-user-email" required>
              <Input
                id="new-user-email"
                type="email"
                autoComplete="off"
                value={createEmail}
                onChange={(e) => setCreateEmail(e.target.value)}
              />
            </FormField>
            <FormField label={t('admin.users.fieldDisplayName')} htmlFor="new-user-display-name" required>
              <Input
                id="new-user-display-name"
                autoComplete="off"
                value={createDisplayName}
                onChange={(e) => setCreateDisplayName(e.target.value)}
              />
            </FormField>
            <FormField
              label={t('admin.users.fieldPassword')}
              description={t('admin.users.passwordHint')}
              htmlFor="new-user-password"
              required
            >
              <PasswordField
                id="new-user-password"
                autoComplete="new-password"
                value={createPassword}
                onChange={(e) => setCreatePassword(e.target.value)}
              />
            </FormField>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={closeCreate}>
                {t('admin.users.cancel')}
              </Button>
              <Button type="submit" disabled={createM.isPending}>
                {createM.isPending ? t('admin.users.creating') : t('admin.users.createSubmit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
