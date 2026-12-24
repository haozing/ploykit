
import { ApiError } from '@ploykit/hooks';
import { apiErrorMessage } from '../../lib/api-error';
import { t } from '../../i18n';


export const ADMIN_PAGE_SIZE = 20;


export function adminError(err: unknown, fallback: string): string {
  if (err instanceof ApiError && err.status === 403) {
    // Only a generic permission denial means "this account lacks platform
    // admin rights". Business 403s ("target user is not active", "cannot
    // target another platform admin") carry a specific reason — surface that
    // instead of blaming the operator's permissions.
    const msg = (err.message ?? '').trim()
    if (!msg || msg === 'forbidden' || msg === 'platform admin required') {
      return t('admin.shared.forbidden');
    }
  }
  return apiErrorMessage(err, fallback);
}


export interface AdminListEnvelope<T> {
  items: T[];
  total: number;
}


export function adminListQuery(
  page: number,
  pageSize: number = ADMIN_PAGE_SIZE,
  filters: Record<string, string | undefined> = {},
): string {
  const p = new URLSearchParams();
  p.set('page', String(page));
  p.set('page_size', String(pageSize));
  for (const [k, v] of Object.entries(filters)) {
    if (v && v.trim()) p.set(k, v.trim());
  }
  return `?${p.toString()}`;
}


// Zero-decimal currencies (ISO 4217 minor unit exponent = 0): the amount itself is the minor unit, do not divide by 100,
// no decimal point. The source of truth is zeroDecimal in Go billing/money/money.go (extend on demand, no
// speculative full set, currently JPY only); this hard-coded set must be synced here and updated together.
const ZERO_DECIMAL_CURRENCIES = new Set(['JPY']);


export function formatCents(cents: number, currency = 'CNY'): string {
  const code = currency.toUpperCase();
  if (ZERO_DECIMAL_CURRENCIES.has(code)) {
    return `${code} ${cents.toLocaleString('zh-CN')}`;
  }
  const symbol = code === 'CNY' ? '¥' : `${code} `;
  return `${symbol}${(cents / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}
