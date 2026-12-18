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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'
import { Route } from '@/routes/_authenticated/model-quality/index'
import { useAuthStore } from '@/stores/auth-store'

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

async function renderSamplePanel(dashboardReady?: Promise<void>) {
  const client = createAppQueryClient()
  const responses: Record<string, unknown> = {
    capabilities: { can_view: true },
    cases: [
      {
        id: 1,
        name: 'Drawing',
        enabled: true,
        active_run_id: '',
        config: {
          model: 'example',
          prompt: 'Draw\na bird',
          output_type: 'svg',
        },
        schedule: { enabled: false },
      },
    ],
    dashboard: {
      channel_id: -2,
      channels: [],
      window_start: 1000,
      window_end: 86401000,
      buckets: [{ start: 1000, end: 601000, success: 0, failure: 1 }],
      summary: {
        success: 0,
        failure: 1,
        total: 1,
        success_rate: 0,
        p50_ms: null,
        p95_ms: null,
      },
    },
    samples: [
      {
        id: 1,
        status: 'failed',
        error_code: 'timeout',
        annotation: '',
        created_at: 10,
        duration_ms: 1000,
      },
    ],
  }
  get.mockImplementation(async (url: string) => {
    if (url.endsWith('/dashboard')) await dashboardReady
    return {
      data: { success: true, data: responses[url.split('/').pop() ?? ''] },
    }
  })
  render(
    <QueryClientProvider client={client}>
      <ModelQuality />
    </QueryClientProvider>
  )
  await screen.findByText('Request timed out')
}

test('the prompt control exposes its expanded state and the complete prompt', async () => {
  await renderSamplePanel()
  const prompt = screen.getByRole('button', { name: 'Prompt' })
  expect(prompt).toHaveAttribute('aria-expanded', 'false')
  fireEvent.click(prompt)
  expect(prompt).toHaveAttribute('aria-expanded', 'true')
  expect(
    screen.getByText('Draw\na bird', { normalizer: (text) => text })
  ).toBeVisible()
  fireEvent.click(prompt)
  expect(prompt).toHaveAttribute('aria-expanded', 'false')
})

test('sample density follows available width and restores the chosen layout after resizing', async () => {
  const observers = new Map<Element, (width: number) => void>()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(
        private callback: (
          entries: { contentRect: { width: number } }[]
        ) => void
      ) {}
      observe(element: Element) {
        observers.set(element, (width) =>
          this.callback([{ contentRect: { width } }])
        )
      }
      unobserve(element: Element) {
        observers.delete(element)
      }
      disconnect() {}
    }
  )
  try {
    await renderSamplePanel()
    const resize = (width: number) =>
      act(() => {
        for (const [element, update] of observers) {
          if (
            element.contains(screen.getByRole('region', { name: 'Samples' }))
          ) {
            update(width)
          }
        }
      })
    resize(1400)
    const eight = () => screen.getByRole('button', { name: '8 cards per row' })
    fireEvent.click(eight())
    expect(eight()).toHaveAttribute('aria-pressed', 'true')
    resize(800)
    expect(
      screen.getByRole('button', { name: '4 cards per row' })
    ).toHaveAttribute('aria-pressed', 'true')
    resize(350)
    expect(
      screen.queryByRole('group', { name: 'Cards per row' })
    ).not.toBeInTheDocument()
    resize(1400)
    expect(eight()).toHaveAttribute('aria-pressed', 'true')
  } finally {
    vi.unstubAllGlobals()
  }
})

test('compact results keep metrics and the time filter visible while explanations open on demand', async () => {
  await renderSamplePanel()
  const stats = within(
    screen.getByRole('region', { name: 'Last 24 hours results' })
  )
  expect(stats.getAllByRole('definition')).toHaveLength(6)
  expect(
    stats.getByRole('group', { name: 'Last 24 hours results' })
  ).toHaveClass('h-7')
  expect(
    screen.queryByText('Bar height shows sample count')
  ).not.toBeInTheDocument()
  const info = stats.getByRole('button', { name: 'Last 24 hours' })
  fireEvent.click(info)
  const dialog = within(await screen.findByRole('dialog'))
  expect(dialog.getByText('Bar height shows sample count')).toBeVisible()
  expect(dialog.getByText(/Observes the local gateway route/)).toBeVisible()
  expect(dialog.getByText(/Window /)).toBeVisible()
  expect(info).toHaveAttribute('aria-expanded', 'true')
})

test('shows case names without decorative icons', async () => {
  await renderSamplePanel()
  const tab = screen.getByRole('tab', { name: 'Drawing' })
  expect(tab.querySelector('svg')).toBeNull()
})

test('all-channel samples appear while the first statistics request is pending', async () => {
  let finishDashboard!: () => void
  const dashboard = new Promise<void>((resolve) => {
    finishDashboard = resolve
  })
  get.mockClear()
  await renderSamplePanel(dashboard)
  expect(screen.queryByText('Success rate')).not.toBeInTheDocument()
  finishDashboard()
  expect(await screen.findByText('Success rate')).toBeVisible()
  expect(
    get.mock.calls.filter(([url]) => url.endsWith('/samples'))
  ).toHaveLength(1)
})

test('entering the route starts shared reads before mount, but hovering does not', async () => {
  const queryClient = createAppQueryClient()
  const context = { queryClient }
  const beforeLoad = Route.options.beforeLoad as (input: {
    context: typeof context
    cause: 'enter' | 'preload'
    preload: boolean
  }) => void
  const { auth } = useAuthStore.getState()
  auth.setUser({ id: 1, username: 'viewer', role: 1 })
  try {
    get.mockClear().mockImplementation(async (url: string) => ({
      data: {
        success: true,
        data: url.endsWith('/cases') ? [] : { can_view: true },
      },
    }))
    beforeLoad({ context, cause: 'preload', preload: true })
    expect(get).not.toHaveBeenCalled()
    beforeLoad({ context, cause: 'enter', preload: false })
    expect(get).toHaveBeenCalledTimes(2)
    render(
      <QueryClientProvider client={queryClient}>
        <ModelQuality />
      </QueryClientProvider>
    )
    expect(await screen.findByText('No enabled test cases')).toBeVisible()
    expect(get).toHaveBeenCalledTimes(2)
  } finally {
    auth.setUser(auth.user)
  }
})
