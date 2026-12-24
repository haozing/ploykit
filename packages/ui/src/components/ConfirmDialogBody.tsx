import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from './ui/alert-dialog'
import { useT } from '../i18n'

/**
 * Visual implementation of the confirmation dialog (Base UI AlertDialog primitive).
 *
 * **Separate module because ConfirmDialog.tsx lazy-loads it**: this primitive set measures 23.0 KB
 * gzip and only serves destructive actions such as "delete/reset/transfer". Keeping it in the root
 * Provider would make every page pay those bytes for an interaction it may never need.
 *
 * This file deliberately exports no hooks and holds no state -- a pure controlled presentational
 * component, so it can be safely dynamically imported without affecting ConfirmProvider's sync API.
 */

export interface ConfirmDialogState {
  title: string
  description?: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}

export default function ConfirmDialogBody({
  state,
  onClose,
}: {
  state: ConfirmDialogState
  onClose: (result: boolean) => void
}) {
  const t = useT() // Default button labels come from the dictionary (g9: ui.confirm.*); confirmText/cancelText props take precedence
  return (
    <AlertDialog open onOpenChange={(open: boolean) => !open && onClose(false)}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{state.title}</AlertDialogTitle>
          {state.description && (
            <AlertDialogDescription>{state.description}</AlertDialogDescription>
          )}
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel onClick={() => onClose(false)}>
            {state.cancelText ?? t('ui.confirm.cancel')}
          </AlertDialogCancel>
          <AlertDialogAction
            variant={state.danger ? 'destructive' : 'default'}
            onClick={() => onClose(true)}
          >
            {state.confirmText ?? t('ui.confirm.confirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
