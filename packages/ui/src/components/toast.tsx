
import type { ComponentProps } from 'react'
import { Toaster as SonnerToaster, toast as sonnerToast } from 'sonner'
import { useT } from '../i18n'




import 'sonner/dist/styles.css'

type SonnerToast = typeof sonnerToast


const originalError = sonnerToast.error
const errorWithLongerDuration: SonnerToast['error'] = (message, data) =>
  originalError(message, { duration: 8000, ...data })

export const toast: SonnerToast = Object.assign(sonnerToast, {
  error: errorWithLongerDuration,
})

export function Toaster(props: ComponentProps<typeof SonnerToaster>) {
  // The toast region aria-label comes from the i18n dictionary (default en); {...props} comes after, so hosts can still override.
  const t = useT()
  return <SonnerToaster richColors position="top-right" containerAriaLabel={t('ui.toast.containerAria')} {...props} />
}
