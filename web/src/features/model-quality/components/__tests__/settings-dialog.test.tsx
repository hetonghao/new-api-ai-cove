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
import { act, render, screen } from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import { SettingsDialog } from '../settings-dialog'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/lib/api', () => ({ api: { get } }))

afterEach(() => {
  vi.useRealTimers()
})

test('the settings token list resumes automatically after a token-only 429', async () => {
  vi.useFakeTimers()
  const notify = vi.spyOn(toast, 'error').mockReturnValue('limited')
  const client = createAppQueryClient()
  let requests = 0
  get.mockImplementation(async (url: string) => {
    if (url.startsWith('/api/token/')) {
      if (++requests === 1) {
        throw { response: { status: 429, headers: { 'retry-after': '3' } } }
      }
      return {
        data: { success: true, data: { items: [{ id: 5, name: 'fixture' }] } },
      }
    }
    return {
      data: {
        success: true,
        data: {
          version: 1,
          config: {
            token_ids: [],
            enabled: false,
            public_panel: false,
            retention_enabled: false,
            daily_limit: 200,
            concurrency: 2,
            artifact_days: 30,
            metadata_days: 90,
          },
        },
      },
    }
  })
  render(
    <QueryClientProvider client={client}>
      <SettingsDialog open onOpenChange={vi.fn()} />
    </QueryClientProvider>
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2900)
  })
  expect(requests).toBe(1)
  expect(notify).toHaveBeenCalledTimes(1)
  await act(async () => {
    await vi.advanceTimersByTimeAsync(300)
  })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(20)
  })
  expect(screen.getByText('fixture (#5)')).toBeInTheDocument()
})
