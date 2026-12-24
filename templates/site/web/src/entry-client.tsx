import { StrictMode } from 'react'
import { createClientEntry } from '@ploykit/runtime/hydrate'
import { matchTanstackPage } from '@ploykit/runtime/router-tanstack'
import { ErrorBoundary } from '@ploykit/ui/components/ErrorBoundary'
import { PageError } from '@ploykit/ui/components/Page'
import routes from './routes'
import './theme.css'

createClientEntry({
  routes,
  matchPage: matchTanstackPage,
  mount: (children) => (
    <StrictMode>
      <ErrorBoundary
        fallback={(error, reset) => (
          <PageError message={`Page render error: ${error.message}`} onRetry={reset} />
        )}
      >
        {children}
      </ErrorBoundary>
    </StrictMode>
  ),
})
