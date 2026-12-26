/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { HeroTerminalDemo } from '../hero-terminal-demo'

it('keeps the current request visible while the reader scrolls', () => {
  vi.useFakeTimers()
  try {
    const standardMotion = window.matchMedia('screen')
    vi.spyOn(window, 'matchMedia').mockReturnValue(standardMotion)
    render(<HeroTerminalDemo />)

    fireEvent.wheel(window, { deltaY: 300 })
    act(() => {
      vi.advanceTimersByTime(10_000)
    })

    expect(screen.getByRole('button', { pressed: true })).toHaveTextContent(
      'Chat'
    )
    expect(screen.getByText('/v1/chat/completions')).toBeVisible()
  } finally {
    vi.useRealTimers()
  }
})

it('keeps the chosen example, its visible endpoint and the copied path in sync', async () => {
  const user = userEvent.setup()
  render(<HeroTerminalDemo />)

  const gemini = screen.getByRole('button', { name: 'Gemini' })
  gemini.focus()
  await user.keyboard('{Enter}')
  expect(gemini).toHaveAttribute('aria-pressed', 'true')
  expect(
    screen.getByText('/v1beta/models/{model}:generateContent')
  ).toBeVisible()
  expect(screen.getByText('"contents"')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Copy endpoint path' }))
  expect(await navigator.clipboard.readText()).toBe(
    '/v1beta/models/{model}:generateContent'
  )
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeVisible()

  await user.click(screen.getByRole('button', { name: 'Responses' }))
  expect(screen.getByRole('button', { pressed: true })).toHaveTextContent(
    'Responses'
  )
  expect(screen.getByText('"input"')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Copy endpoint path' }))
  expect(await navigator.clipboard.readText()).toBe('/v1/responses')
})
