/**
 * Full-page hard navigation exit (#24): the default action after modal sign-in succeeds.
 *
 * Why a separate module: jsdom's window.location is [LegacyUnforgeable] (the property is
 * non-configurable, window.location cannot be replaced), so tests cannot spy on the Location
 * prototype -- collating it into a module-level function lets tests observe the navigation
 * target via vi.mock('.../hard-navigate').
 */
export function hardNavigate(url: string): void {
  window.location.assign(url)
}
