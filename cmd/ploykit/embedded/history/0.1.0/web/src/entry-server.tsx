import { renderToString } from 'react-dom/server.browser'
import { createSsrEntry } from '@ploykit/runtime/server'
import { setTanstackSsrLocation } from '@ploykit/runtime/router-tanstack'
import routes from './routes.server'

export default createSsrEntry({
  routes,
  render: (el) => renderToString(el),
  wrap: (children, loc) => {
    setTanstackSsrLocation(loc)
    return children
  },
})
