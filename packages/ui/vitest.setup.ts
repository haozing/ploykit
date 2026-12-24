import '@testing-library/jest-dom/vitest'

import { configure } from '@testing-library/react'
import { cleanup } from '@testing-library/react'
import { afterEach } from 'vitest'

/**
 * `findBy*` waits 1s by default, and this suite has several assertions that wait for a **dynamic import**
 * (the on-demand loading introduced in this batch: sign-in tabs, confirm dialog, password schema split).
 * Run alone these take only tens of milliseconds, but under full parallel load (83 files each creating a
 * jsdom) they can exceed 1s, and the failure message is "unable to find element" -- it looks like broken
 * functionality but is only scheduling jitter.
 *
 * Raising the wait window to 5s: real missing functionality still fails (just 4 seconds slower), while
 * load jitter no longer masquerades as a regression. `testTimeout` is raised to 15s in sync, keeping the
 * wait window below the test timeout.
 */
configure({ asyncUtilTimeout: 5_000 })

if (typeof window !== 'undefined' && !window.matchMedia) {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia
}

afterEach(cleanup)
