import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, it, expect } from 'vitest'
import { PasswordField } from '../PasswordField'

describe('PasswordField', () => {
  it('toggles input type and ignores a caller-supplied type prop', () => {
    render(<PasswordField type="text" aria-label="Password" value="" onChange={() => {}} />)
    const input = screen.getByLabelText('Password') as HTMLInputElement
    expect(input.type).toBe('password')
    const btn = screen.getByRole('button', { name: 'Show password' })
    expect(btn).toHaveAttribute('type', 'button')
    fireEvent.click(btn)
    expect(input.type).toBe('text')
    fireEvent.click(screen.getByRole('button', { name: 'Hide password' }))
    expect(input.type).toBe('password')
  })
})
