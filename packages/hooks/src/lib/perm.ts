

export type Perm = 'admin' | 'owner'

/**
 * Role-level hint only. Prefer `permKeyVisible` with the workspace's effective
 * `role_perms` for feature gating: the server authorizes against role overrides
 * (which replace the built-in defaults), so a role name alone cannot say
 * whether the caller holds a specific permission key.
 */
export function roleSatisfies(role: string | undefined, perm?: Perm): boolean {
  if (perm === undefined) return true
  if (perm === 'owner') return role === 'owner'
  return role === 'owner' || role === 'admin'
}

/**
 * Fine-grained permission-key check against the effective permission set
 * delivered on `PKWorkspace.role_perms` (override row if present, otherwise the
 * built-in defaults — owner gets the full catalog). An unknown/legacy set
 * (`undefined`/`null`) stays visible for backward compatibility; the server
 * remains the real boundary.
 */
export function permKeyVisible(
  rolePerms: readonly string[] | null | undefined,
  permKey?: string,
): boolean {
  if (permKey === undefined) return true
  if (rolePerms == null) return true
  return rolePerms.includes(permKey)
}
