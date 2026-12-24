
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { CheckIcon, CopyIcon } from 'lucide-react'
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from './ui/dialog'
import { Button } from './ui/button'
import { Checkbox } from './ui/checkbox'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from './ui/input-group'
import { Spinner } from './ui/spinner'
import { useKitLabels } from '../labels/kit-labels'
import { useT } from '../i18n'

export function SecretModal({ open, onOpenChange, secretName, secretValue, title }: {
  open: boolean
  /** Close callback. Contract: the component will not pass false before the user ticks "I've saved it" -- ESC, backdrop click and the close button are all blocked; callers need no fallback. */
  onOpenChange: (open: boolean) => void
  /** Secret name, used for the default title "{secretName} created successfully". */
  secretName: string
  /** The one-time plaintext secret. When an array is passed, items are shown one by one (same read-only mono style), with a single "Copy all" button -- the clipboard receives the items joined by '\n' in order; the "I've saved it" gate semantics are unchanged. */
  secretValue: string | string[]
  /** Optional title overriding the default "{secretName} created successfully" -- for "reset/view" and other non-creation scenarios. */
  title?: string
}) {
  const L = useKitLabels()
  const t = useT()
  // Array normalization: a single value and [single value] take the same render/copy path; join('\n') unifies the copy target as plain text (a single value joined is still the original string, behavior unchanged).
  const values = Array.isArray(secretValue) ? secretValue : [secretValue]
  // State-reset dependency uses the content signature rather than reference -- an inline literal array in the parent is a new reference on every render,
  // and reference comparison would needlessly reset confirmed after the user ticks "I've saved it".
  const valueKey = values.join('\n')
  const [copied, setCopied] = useState(false)
  const [copyFailed, setCopyFailed] = useState(false)
  const [confirmed, setConfirmed] = useState(false)
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  
  
  useEffect(() => {
    setCopied(false)
    setCopyFailed(false)
    setConfirmed(false)
    if (copyTimer.current) {
      clearTimeout(copyTimer.current)
      copyTimer.current = null
    }
  }, [open, valueKey])

  
  useEffect(() => () => {
    if (copyTimer.current) clearTimeout(copyTimer.current)
  }, [])

  const copy = async () => {
    // Array case: join with '\n' and write once (plain-text fallback convention); a single value joined is the original string.
    try {
      await navigator.clipboard.writeText(values.join('\n'))
      setCopied(true)
      setCopyFailed(false)
    } catch {
      setCopied(false)
      setCopyFailed(true)
    }
    if (copyTimer.current) clearTimeout(copyTimer.current)
    copyTimer.current = setTimeout(() => {
      setCopied(false)
      setCopyFailed(false)
    }, 2000)
  }

  return (
    // Contract (see props JSDoc): onOpenChange will not receive false before the confirmation checkbox is ticked --
    // ESC/backdrop/close button are blocked uniformly here so the secret cannot be closed before it is saved.
    <Dialog open={open} onOpenChange={(o) => confirmed && onOpenChange(o)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title ?? t('ui.secret.createdTitle', { name: secretName })}</DialogTitle>
          <DialogDescription>
            {t('ui.secret.description')}
          </DialogDescription>
        </DialogHeader>
        {/* The secret is shown read-only via InputGroupInput (mono font, scrollable / selectable to copy inside the box);
          * the copy button keeps the original copied / copyFailed dual-state machine copy, with success icon Copy->Check.
          * Array values: one read-only box per item (same styling), with a single "Copy all" action -- compared with
          * per-item reveal/copy, one button reusing the existing dual-state machine is simplest and consistent ('\n'-joined
          * plain text). */}
        {values.length === 1 ? (
          <InputGroup>
            <InputGroupInput
              readOnly
              value={values[0]}
              aria-label={t('ui.secret.ariaOnce')}
              className="font-mono text-sm"
            />
            <InputGroupAddon align="inline-end">
              <InputGroupButton onClick={copy}>
                {copied ? <CheckIcon /> : <CopyIcon />}
                {copied ? t('ui.secret.copied') : copyFailed ? t('ui.secret.copyFailed') : t('ui.secret.copy')}
              </InputGroupButton>
            </InputGroupAddon>
          </InputGroup>
        ) : (
          <div className="flex flex-col gap-2">
            {values.map((value, index) => (
              <InputGroup key={index}>
                <InputGroupInput
                  readOnly
                  value={value}
                  aria-label={t('ui.secret.itemAria', { index: index + 1, total: values.length })}
                  className="font-mono text-sm"
                />
              </InputGroup>
            ))}
            <InputGroupButton onClick={copy} className="self-start">
              {copied ? <CheckIcon /> : <CopyIcon />}
              {copied ? t('ui.secret.copiedAll') : copyFailed ? t('ui.secret.copyFailed') : t('ui.secret.copyAll')}
            </InputGroupButton>
          </div>
        )}
        <label className="flex items-center gap-2 text-sm text-muted-foreground">
          <Checkbox checked={confirmed} onCheckedChange={setConfirmed} />
          {t('ui.secret.confirmSavedLabel')}
        </label>
        <DialogFooter>
          <Button onClick={() => onOpenChange(false)} disabled={!confirmed}>
            {confirmed ? L.confirmSaved : L.confirmPending}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function ImpactConfirmation({ open, onConfirm, onOpenChange, title, impacts, confirmText, danger, pending }: {
  open: boolean
  /** Called after clicking the confirm button; may be sync or async. The close is requested only after an async callback completes; throwing keeps the dialog open for retry (callers own error display). */
  onConfirm: () => void | Promise<void>
  onOpenChange: (open: boolean) => void
  title: string
  /** List of impacts. Accepts any ReactNode (may contain links/bold rich text); keys are generated by index, so ensure item content is readable. */
  impacts: ReactNode[]
  confirmText?: string
  danger?: boolean
  /** Request in progress: the confirm button is disabled with a Spinner before its text (confirmText kept as-is); omitted/false leaves behavior completely unchanged. */
  pending?: boolean
}) {
  const t = useT()
  const [checked, setChecked] = useState(false)
  const [busy, setBusy] = useState(false)

  // Closing resets the checkbox (and internal pending state): reopening requires re-confirming the impacts.
  useEffect(() => {
    if (!open) {
      setChecked(false)
      setBusy(false)
    }
  }, [open])

  const handleConfirm = async () => {
    if (busy || pending) return
    setBusy(true)
    try {
      await onConfirm()
      onOpenChange(false)
    } catch {
      // The caller has already shown the error; keep the dialog and checkbox state so the user can retry or cancel.
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{t('ui.secret.impactsDescription')}</DialogDescription>
        </DialogHeader>
        {/* max-h + overflow: with many impacts the list scrolls internally so the dialog is not pushed out of viewport */}
        <ul className="max-h-48 space-y-1.5 overflow-y-auto">
          {impacts.map((impact, index) => (
            <li key={index} className="flex items-start gap-2 text-sm text-foreground">
              <span className="text-destructive mt-0.5">•</span> {impact}
            </li>
          ))}
        </ul>
        <label className="flex items-center gap-2 text-sm text-muted-foreground pt-2 border-t">
          <Checkbox checked={checked} onCheckedChange={setChecked} />
          {t('ui.secret.acceptImpacts')}
        </label>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>{t('ui.secret.cancel')}</Button>
          <Button
            variant={danger ? 'destructive' : 'default'}
            disabled={!checked || pending || busy}
            onClick={() => void handleConfirm()}
          >
            {(pending || busy) && <Spinner aria-hidden="true" />}
            {confirmText ?? t('ui.secret.confirmExecute')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
