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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import type {
  ModelQualityRun,
  QualityCapabilities,
  QualityCaseView,
} from '../../types'
import { RunsTable } from '../runs-table'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))

vi.mock('@/lib/api', () => ({
  api: { get, post: vi.fn() },
}))

function makeRun(): ModelQualityRun {
  return {
    id: 'run-abc-1',
    case_id: 1,
    version: 2,
    source: 'manual',
    status: 'running',
    cancel_requested: false,
    created_by: 1,
    created_at: 1700000000000,
    started_at: 1700000001000,
    finished_at: 0,
    sample_count: 3,
    executor_id: 'exec-1',
  }
}

function makeCase(): QualityCaseView {
  return {
    id: 1,
    name: 'pelican svg',
    description: '',
    enabled: true,
    archived: false,
    version: 2,
    edit_version: 3,
    schedule_version: 1,
    next_run_at: 0,
    last_schedule_reason: '',
    active_run_id: 'run-abc-1',
    created_by: 1,
    updated_by: 1,
    created_at: 0,
    updated_at: 0,
    config: {
      model: 'gpt-6-astra',
      output_type: 'svg',
      mode: 'route',
      protocol: 'responses',
      token_id: 1,
      channel_ids: [],
      prompt: 'prompt',
      instruction: '',
      instruction_role: '',
      max_output_tokens: 16384,
      reasoning_effort: '',
      samples_per_target: 1,
      timeout_seconds: 180,
      daily_limit: 50,
    },
    schedule: {
      enabled: false,
      kind: 'interval',
      interval_minutes: 60,
      time: '09:00',
      weekdays: [],
      timezone: 'UTC',
    },
  }
}

const CAPABILITIES: QualityCapabilities = {
  channels: [],
  tokens: [],
  can_operate: true,
  can_configure: false,
  can_view: true,
  can_view_channels: true,
}

describe('RunsTable mobile row', () => {
  beforeEach(() => {
    get.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('429 keeps visible rows and pauses refresh until Retry-After elapses', async () => {
    vi.useFakeTimers()
    const notify = vi.spyOn(toast, 'error').mockReturnValue('rate-limit')
    const client = createAppQueryClient()
    get
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { items: [makeRun()], total: 1, page: 1, page_size: 20 },
        },
      })
      .mockRejectedValueOnce({
        response: { status: 429, headers: { 'retry-after': '8' } },
      })
      .mockResolvedValue({
        data: {
          success: true,
          data: { items: [], total: 0, page: 1, page_size: 20 },
        },
      })
    render(
      <QueryClientProvider client={client}>
        <RunsTable cases={[makeCase()]} capabilities={CAPABILITIES} />
      </QueryClientProvider>
    )
    const advance = async (ms: number) => {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(ms)
      })
    }
    await advance(20)
    expect(
      screen.getAllByRole('button', { name: 'Stop' }).length
    ).toBeGreaterThan(0)
    await advance(2100)
    expect(get).toHaveBeenCalledTimes(2)
    expect(
      screen.getAllByRole('button', { name: 'Stop' }).length
    ).toBeGreaterThan(0)
    await advance(7000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(notify).toHaveBeenCalledTimes(1)
    await advance(1100)
    expect(get).toHaveBeenCalledTimes(3)
    expect(screen.getByText('No runs yet')).toBeInTheDocument()
  })

  test('a failed background refresh retains records on 500 but hides them on 403', async () => {
    vi.useFakeTimers()
    const redirect = vi.fn()
    const client = createAppQueryClient(redirect)
    get
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { items: [makeRun()], total: 1, page: 1, page_size: 20 },
        },
      })
      .mockRejectedValueOnce({ response: { status: 500 } })
      .mockRejectedValueOnce({ response: { status: 403 } })
    render(
      <QueryClientProvider client={client}>
        <RunsTable cases={[makeCase()]} capabilities={CAPABILITIES} />
      </QueryClientProvider>
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100)
    })
    expect(get).toHaveBeenCalledTimes(2)
    expect(redirect).not.toHaveBeenCalled()
    expect(
      screen.getAllByRole('button', { name: 'Stop' }).length
    ).toBeGreaterThan(0)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100)
    })
    expect(
      screen.queryByRole('button', { name: 'Stop' })
    ).not.toBeInTheDocument()
    expect(screen.getByText('Failed to load runs')).toBeInTheDocument()
  })

  test('stop button is a sibling, never nested inside the row button', async () => {
    get.mockResolvedValue({
      data: {
        success: true,
        data: { items: [makeRun()], total: 1, page: 1, page_size: 20 },
      },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    function Wrapper(props: { children: ReactNode }) {
      return (
        <QueryClientProvider client={client}>
          {props.children}
        </QueryClientProvider>
      )
    }
    const { container } = render(
      <Wrapper>
        <RunsTable cases={[makeCase()]} capabilities={CAPABILITIES} />
      </Wrapper>
    )

    const stopButtons = await screen.findAllByRole('button', { name: 'Stop' })
    expect(stopButtons.length).toBeGreaterThan(0)
    expect(container.querySelectorAll('button button')).toHaveLength(0)
  })
})
