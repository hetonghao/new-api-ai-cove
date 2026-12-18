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
import { QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import { ModelQuality } from '../index'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/lib/api', () => ({ api: { get } }))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  getRouteApi: () => ({ useSearch: () => ({ tab: 'panel' }) }),
  useNavigate: () => vi.fn(),
}))

afterEach(() => {
  vi.useRealTimers()
})

test('the test panel disables refresh and hides retry until the shared cooldown ends', async () => {
  vi.useFakeTimers()
  const client = createAppQueryClient()
  const notify = vi.spyOn(toast, 'error').mockReturnValue('limited')
  let limited = true
  get.mockImplementation(async (url: string) => {
    if (limited) {
      throw { response: { status: 429, headers: { 'retry-after': '5' } } }
    }
    return {
      data: {
        success: true,
        data: url.endsWith('/cases') ? [] : { can_view: true },
      },
    }
  })
  render(
    <QueryClientProvider client={client}>
      <ModelQuality />
    </QueryClientProvider>
  )
  const advance = async (ms: number) => {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(ms)
    })
  }
  await advance(100)
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  expect(refresh).toBeDisabled()
  expect(
    screen.getByText('Failed to load model quality data')
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Retry' })
  ).not.toBeInTheDocument()
  fireEvent.click(refresh)
  await advance(4800)
  expect(notify).toHaveBeenCalledTimes(1)
  expect(get).toHaveBeenCalledTimes(2)
  limited = false
  await advance(200)
  await advance(20)
  expect(refresh).toBeEnabled()
  expect(screen.getByText('No enabled test cases')).toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(4)
})
