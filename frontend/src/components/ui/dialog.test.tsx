import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Dialog, DialogTitle } from './dialog'

describe('Dialog', () => {
  it('TestDialogKeepsTabInside', async () => {
    render(
      <>
        <button type="button">dışarıda</button>
        <Dialog open onOpenChange={vi.fn()}>
          <DialogTitle>Onay</DialogTitle>
          <button type="button">ilk</button>
          <button type="button">son</button>
        </Dialog>
      </>,
    )
    await userEvent.tab()
    expect(screen.getByRole('button', { name: 'ilk' })).toHaveFocus()
    await userEvent.tab({ shift: true })
    expect(screen.getByRole('button', { name: 'son' })).toHaveFocus()
    await userEvent.tab()
    expect(screen.getByRole('button', { name: 'ilk' })).toHaveFocus()
  })

  it('TestDialogClosesOnEscape', async () => {
    const onOpenChange = vi.fn()
    render(
      <Dialog open onOpenChange={onOpenChange}>
        <DialogTitle>Onay</DialogTitle>
      </Dialog>,
    )
    await userEvent.keyboard('{Escape}')
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })
})
