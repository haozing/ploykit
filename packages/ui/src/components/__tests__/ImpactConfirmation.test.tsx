import '@testing-library/jest-dom/vitest'
import { useState } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ImpactConfirmation } from '../SecretModal'

function Harness({ onConfirm }: { onConfirm: () => void | Promise<void> }) {
  const [open, setOpen] = useState(false)
  return (
    <div>
      <button onClick={() => setOpen(true)}>open-impact</button>
      <ImpactConfirmation
        open={open}
        onOpenChange={setOpen}
        onConfirm={onConfirm}
        title="Delete workspace"
        confirmText="Delete permanently"
        danger
        impacts={['Data is removed']}
      />
    </div>
  )
}

describe('ImpactConfirmation', () => {
  it('异步 onConfirm 完成前不关窗；完成后关窗，再次打开勾选态已重置', async () => {
    let resolve!: () => void
    const onConfirm = vi.fn(
      () => new Promise<void>((r) => {
        resolve = r
      }),
    )
    render(<Harness onConfirm={onConfirm} />)
    fireEvent.click(screen.getByRole('button', { name: 'open-impact' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'I understand and accept the impacts above' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently' }))

    expect(onConfirm).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('dialog')).toBeInTheDocument()

    resolve()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: 'open-impact' }))
    expect(await screen.findByRole('checkbox', { name: 'I understand and accept the impacts above' })).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Delete permanently' })).toBeDisabled()
  })

  it('onConfirm 抛错保持弹窗与勾选（可重试），不静默关窗', async () => {
    const onConfirm = vi
      .fn()
      .mockRejectedValueOnce(new Error('409'))
      .mockResolvedValueOnce(undefined)
    render(<Harness onConfirm={onConfirm} />)
    fireEvent.click(screen.getByRole('button', { name: 'open-impact' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'I understand and accept the impacts above' }))
    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently' }))

    await waitFor(() => expect(onConfirm).toHaveBeenCalledTimes(1))
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'I understand and accept the impacts above' })).toBeChecked()

    fireEvent.click(screen.getByRole('button', { name: 'Delete permanently' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(onConfirm).toHaveBeenCalledTimes(2)
  })
})
