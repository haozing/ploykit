
import { useState, type ComponentProps } from 'react'
import { EyeIcon, EyeOffIcon } from 'lucide-react'
import { useT } from '../i18n'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from './ui/input-group'

// Password visibility toggle (official Input Group recipe): InputGroup wraps the input, and the addon holds
// the Eye/EyeOff icon button that toggles between type="password"|"text". Each <PasswordField>
// is an independent instance; visibility state of multiple password fields does not affect each other. FormField injects via cloneElement
// into the direct child's aria-describedby / aria-invalid / aria-required, along with id, autoComplete
// (and name/onChange/onBlur/ref returned by form.register), all landing on InputGroupInput via ...props
// -- the label htmlFor=id association is not broken by the wrapper.
export function PasswordField(props: Omit<ComponentProps<'input'>, 'type'>) {
  const t = useT()
  const [visible, setVisible] = useState(false)
  return (
    <InputGroup>
      <InputGroupInput {...props} type={visible ? 'text' : 'password'} />
      <InputGroupAddon align="inline-end">
        <InputGroupButton
          size="icon-xs"
          variant="ghost"
          aria-label={visible ? t('ui.password.hide') : t('ui.password.show')}
          aria-pressed={visible}
          onClick={() => setVisible((v) => !v)}
        >
          {visible ? <EyeOffIcon /> : <EyeIcon />}
        </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  )
}
