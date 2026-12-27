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
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AxiosAdapter } from 'axios'
import i18next from 'i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { DeviMonSettlementHistoryPanel } from '../components/devi-mon-settlement-history'
import { DeviMonPage } from '../index'
import { DEFAULT_DEVIN_SORT } from '../sort'

vi.mock('recharts', () => ({
  CartesianGrid: () => null,
  Bar: ({
    dataKey,
    fill,
    stackId,
  }: {
    dataKey?: string | number
    fill?: string
    stackId?: string | number
  }) => (
    <div
      data-testid='account-weekly-bar-series'
      data-key={String(dataKey)}
      data-fill={fill}
      data-stack={String(stackId)}
    />
  ),
  BarChart: ({
    children,
    data,
  }: {
    children?: React.ReactNode
    data?: readonly Record<string, unknown>[]
  }) => (
    <div data-testid='account-weekly-stacked-chart'>
      {children}
      <pre data-testid='account-weekly-rows'>{JSON.stringify(data)}</pre>
    </div>
  ),
  Line: ({
    dataKey,
    stroke,
    strokeDasharray,
  }: {
    dataKey?: string | number
    stroke?: string
    strokeDasharray?: string
  }) => (
    <div
      data-testid='weekly-line-series'
      data-key={String(dataKey)}
      data-stroke={stroke}
      data-dash={strokeDasharray ?? ''}
    />
  ),
  // The chart data is rendered as text so a test can read the plotted points.
  LineChart: ({
    children,
    data,
  }: {
    children?: React.ReactNode
    data?: readonly Record<string, unknown>[]
  }) => {
    const isPriceTrend = (data ?? []).some((point) => 'price' in point)
    return (
      <div
        data-testid={isPriceTrend ? 'trend-chart' : 'account-weekly-line-chart'}
      >
        {children}
        {isPriceTrend ? (
          <ul data-testid='trend-points'>
            {(data ?? []).map((point) => (
              <li key={String(point.endAt)}>
                {`${String(point.endAt)}:${point.price == null ? 'null' : String(point.price)}`}
              </li>
            ))}
          </ul>
        ) : (
          <pre data-testid='account-weekly-rows'>{JSON.stringify(data)}</pre>
        )}
      </div>
    )
  },
  // A shaded span marks the intervals that carry no sample at all.
  ReferenceArea: ({ x1, x2 }: { x1?: number; x2?: number }) => (
    <div data-testid='trend-gap' data-from={x1} data-to={x2} />
  ),
  ResponsiveContainer: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
  Tooltip: () => null,
  XAxis: () => null,
  YAxis: () => null,
}))

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
  vi.restoreAllMocks()
})

const WINDOW_END = 1_795_000_000
const WINDOW_START = WINDOW_END - 86_400

function settlement(overrides: Record<string, unknown> = {}) {
  return {
    task_id: 'task-1',
    start_at: WINDOW_END - 10_800,
    end_at: WINDOW_END - 7_200,
    status: 'complete',
    weekly_used_points: 10,
    credit_used: 0,
    revenue_usd: 3,
    revenue_quota: 3_000_000,
    quota_per_usd: 1_000_000,
    attributable_weekly_revenue_usd: 3,
    paired_revenue_usd: 3,
    usd_per_weekly_point: 0.3,
    credit_usd_per_unit: null,
    weekly_price_source: 'channel_observed',
    credit_price_source: 'unavailable',
    eligible_accounts: 3,
    weekly_comparable_accounts: 3,
    credit_comparable_accounts: 3,
    weekly_remaining_points: 250,
    credit_remaining: 300,
    balance_observed_at: WINDOW_END - 7_200,
    issues: [],
    ...overrides,
  }
}

function summary(overrides: Record<string, unknown> = {}) {
  return {
    window: '24h',
    window_start_at: WINDOW_START,
    window_end_at: WINDOW_END,
    trend: [
      {
        end_at: WINDOW_END - 14_400,
        revenue_usd: 5,
        usd_per_weekly_point: null,
        credit_usd_per_unit: 0.3,
      },
      {
        end_at: WINDOW_END - 7_200,
        revenue_usd: 3,
        usd_per_weekly_point: null,
        credit_usd_per_unit: 0.2,
      },
    ],
    latest: settlement(),
    interval_count: 2,
    valuatable_interval_count: 2,
    revenue_usd: 8,
    revenue_interval_count: 2,
    revenue_coverage_start_at: WINDOW_START,
    revenue_coverage_end_at: WINDOW_END,
    revenue_covered_seconds: 86_400,
    weekly_used_points: 40,
    weekly_usage_interval_count: 2,
    weekly_usage_coverage_start_at: WINDOW_START,
    weekly_usage_coverage_end_at: WINDOW_END,
    weekly_usage_covered_seconds: 86_400,
    credit_used: 20,
    credit_usage_interval_count: 2,
    credit_usage_coverage_start_at: WINDOW_START,
    credit_usage_coverage_end_at: WINDOW_END,
    credit_usage_covered_seconds: 86_400,
    attributable_weekly_revenue_usd: 8,
    usd_per_weekly_point: 0.2,
    weekly_price_source: 'channel_observed',
    weekly_sample_count: 2,
    weekly_sample_revenue_usd: 8,
    weekly_sample_used_points: 40,
    weekly_coverage_start_at: WINDOW_START,
    weekly_coverage_end_at: WINDOW_END,
    weekly_covered_seconds: 86_400,
    credit_usd_per_unit: 0.2,
    credit_price_source: 'channel_observed',
    credit_sample_count: 1,
    credit_sample_revenue_usd: 4,
    credit_sample_used: 20,
    credit_coverage_start_at: WINDOW_START,
    credit_coverage_end_at: WINDOW_END,
    credit_covered_seconds: 10_800,
    balance_observed_at: WINDOW_END - 7_200,
    weekly_remaining_points: 250,
    weekly_capacity_usd: 50,
    credit_remaining: 300,
    credit_capacity_usd: 60,
    issues: [],
    ...overrides,
  }
}

// 21 window-wide points spanning both history pages, plus one missing sample.
function wholeWindowTrend(count = 21) {
  return Array.from({ length: count }, (_, index) => ({
    end_at: WINDOW_END - (count - index) * 3_600,
    revenue_usd: index === 4 ? null : 5 + index / 100,
    usd_per_weekly_point: index === 4 ? null : 0.1 + index / 100,
    credit_usd_per_unit: null,
  }))
}

function twoPagesOfRecords() {
  return [
    Array.from({ length: 20 }, (_, index) =>
      settlement({
        task_id: `page1-${index}`,
        end_at: WINDOW_END - index * 3_600,
      })
    ),
    [settlement({ task_id: 'page2-0', end_at: WINDOW_END - 72_000 })],
  ]
}

type Server = {
  readonly summary?: Record<string, unknown>
  readonly items?: readonly Record<string, unknown>[]
  readonly pages?: readonly (readonly Record<string, unknown>[])[]
  readonly total?: number
  readonly accountWeekly?: Record<string, unknown>
  readonly reads?: string[]
  readonly requests?: { url: string; params: unknown }[]
}

function accountWeekly() {
  return {
    collections: [WINDOW_END - 7_200, WINDOW_END - 3_600, WINDOW_END],
    accounts: [
      {
        key: 'account-a',
        email: 'alpha@example.test',
        label: 'alpha@example.test',
        plan_type: 'pro',
        current: true,
        points: {
          [WINDOW_END - 7_200]: { used_percent: 12.5 },
          [WINDOW_END - 3_600]: { used_percent: 24 },
          [WINDOW_END]: { used_percent: 31.5 },
        },
      },
      {
        key: 'account-b',
        email: 'beta@example.test',
        label: 'beta@example.test',
        plan_type: 'prolite',
        current: true,
        points: {
          [WINDOW_END - 7_200]: { used_percent: 40 },
          [WINDOW_END - 3_600]: { used_percent: 45 },
          [WINDOW_END]: { used_percent: 55 },
        },
      },
    ],
  }
}

function serve(server: Server = {}) {
  api.defaults.adapter = (async (config) => {
    const url = config.url ?? ''
    server.reads?.push(`${config.method ?? 'get'} ${url}`)
    server.requests?.push({ url, params: config.params })
    let data: unknown
    if (url.endsWith('/settlements/summary')) {
      data = summary({ window: config.params?.window, ...server.summary })
    } else if (url.endsWith('/settlements/history')) {
      const requestedPage = Number(config.params?.p ?? 1)
      const pages = server.pages
      data = {
        page: requestedPage,
        page_size: 20,
        total: server.total ?? (server.items ?? [settlement()]).length,
        items: pages
          ? (pages[requestedPage - 1] ?? [])
          : (server.items ?? [settlement()]),
      }
    } else if (url.endsWith('/settlements/account-weekly')) {
      data = server.accountWeekly ?? accountWeekly()
    } else {
      data = {
        snapshot: null,
        collecting: false,
        next_run_at: 0,
        configured: true,
      }
    }
    return {
      config,
      data: { success: true, data },
      headers: {},
      status: 200,
      statusText: 'OK',
    }
  }) as AxiosAdapter
}

async function creditTooltip() {
  const content = await waitFor(() => {
    const found = document.querySelector<HTMLElement>(
      '[data-slot="tooltip-content"]'
    )
    expect(found).not.toBeNull()
    return found as HTMLElement
  })
  return within(content)
}

function renderPanel(onClose = () => {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <DeviMonSettlementHistoryPanel onClose={onClose} />
    </QueryClientProvider>
  )
}

describe('settlement history panel', () => {
  it('shows the primary metrics and removes account coverage columns', async () => {
    serve()
    renderPanel()

    expect(
      await screen.findByRole('heading', {
        name: 'Channel 37 GPT billed revenue',
      })
    ).toBeVisible()
    for (const title of ['Weekly points used', 'Credit usage']) {
      expect(screen.getByRole('heading', { name: title })).toBeVisible()
    }
    // The ledger row reads as a usage log net, never as confirmed cash.
    const revenueBlock = within(
      (
        await screen.findByRole('heading', {
          name: 'Channel 37 GPT billed revenue',
        })
      ).closest('section') as HTMLElement
    )
    expect(revenueBlock.getByText('$8.00')).toBeVisible()
    expect(
      revenueBlock.getByText(
        'Channel 37 GPT usage log net of refunds, used for estimation.'
      )
    ).toBeVisible()
    // The table header shares the same ledger wording.
    expect(
      within(screen.getByRole('table')).getByRole('columnheader', {
        name: 'Billed log net',
      })
    ).toBeVisible()
    // 8 USD of revenue over 40 points is 0.2 USD per point.
    expect(screen.getByText('$0.20')).toBeVisible()
    expect(screen.getByText('$5.00')).toBeVisible()
    // 250 remaining points at 0.2 USD each is 50 USD of weekly capacity.
    expect(screen.getByText('$50.00')).toBeVisible()
    expect(screen.getByText('$60.00')).toBeVisible()
    expect(screen.getByTestId('trend-chart')).toBeVisible()
    const table = within(screen.getByRole('table'))
    expect(table.getByRole('columnheader', { name: 'Interval' })).toBeVisible()
    expect(
      table.queryByRole('columnheader', { name: 'Weekly accounts' })
    ).toBeNull()
    expect(
      table.queryByRole('columnheader', { name: 'Credit accounts' })
    ).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Data quality' })).toBeNull()
    expect(
      table.getByText('2026-11-18 16:06:40 → 2026-11-18 17:06:40')
    ).toBeVisible()
  })

  it('labels tier-weighted weekly points and keeps the legacy basis apart', async () => {
    serve({
      summary: {
        weekly_basis: 'equivalent',
        weekly_used_points: 400,
        weekly_sample_used_points: 400,
        usd_per_weekly_point: 0.02,
        weekly_remaining_points: 5700,
        weekly_capacity_usd: 114,
        issues: ['weekly_basis_changed'],
      },
      items: [
        settlement({
          task_id: 'weighted',
          weekly_basis: 'equivalent',
          weekly_used_points: 400,
          issues: ['weekly_tier_unverified'],
        }),
        settlement({
          task_id: 'legacy',
          weekly_basis: '',
          weekly_used_points: 8,
        }),
      ],
      total: 2,
    })
    renderPanel()

    const weeklyBlock = within(
      (
        await screen.findByRole('heading', {
          name: 'Equivalent weekly points used',
        })
      ).closest('section') as HTMLElement
    )
    expect(
      screen.queryByRole('heading', { name: 'Weekly points used' })
    ).toBeNull()
    expect(
      weeklyBlock.getByText('Revenue per equivalent weekly point')
    ).toBeVisible()
    expect(
      weeklyBlock.getByText('Equivalent weekly points remaining')
    ).toBeVisible()
    expect(
      screen.getByRole('button', {
        name: 'Revenue per equivalent weekly point',
      })
    ).toBeVisible()
    expect(
      screen.getByText(
        'Intervals written before weekly points were weighted by tier are excluded from the weekly totals and the trend.'
      )
    ).toBeVisible()

    const table = within(screen.getByRole('table'))
    expect(
      table.getByRole('columnheader', { name: 'Equivalent weekly points used' })
    ).toBeVisible()
    expect(
      table.getByRole('columnheader', {
        name: 'Revenue per equivalent weekly point',
      })
    ).toBeVisible()
    expect(
      table.getByText(
        /subscription tier was unknown or changed, so its weekly points are left out/
      )
    ).toBeVisible()
    expect(
      table.getByText('Legacy basis: weekly points are not weighted by tier.')
    ).toBeVisible()
  })

  it('plots billed revenue when weekly estimates are missing and switches to Credit', async () => {
    serve()
    renderPanel()
    const points = await screen.findByTestId('trend-points')
    expect(within(points).getByText(/:5$/)).toBeVisible()
    const user = userEvent.setup()
    await user.click(
      screen.getByRole('button', { name: 'Revenue per weekly point' })
    )
    // Every interval lacks a weekly sample, so the window stays on screen as
    // one shaded span instead of leaving an empty chart behind.
    expect(screen.getByTestId('trend-chart')).toBeVisible()
    expect(screen.getAllByTestId('trend-gap')).toHaveLength(1)
    expect(
      screen.getAllByText('No weekly price sample in this window.')
    ).toHaveLength(1)
    await user.click(
      screen.getByRole('button', { name: 'Revenue per $1 of Credit allowance' })
    )
    expect(
      within(screen.getByTestId('trend-points')).getByText(/:7\.5$/)
    ).toBeVisible()
  })

  it('keeps a real zero apart from a missing sample', async () => {
    serve({
      summary: {
        revenue_usd: 0,
        weekly_used_points: 0,
        credit_used: null,
        usd_per_weekly_point: null,
        weekly_price_source: 'unavailable',
        weekly_capacity_usd: null,
        credit_capacity_usd: null,
        issues: ['no_weekly_price_sample'],
      },
    })
    renderPanel()

    const revenue = await screen.findByRole('heading', {
      name: 'Channel 37 GPT billed revenue',
    })
    const revenueBlock = revenue.closest('section')
    expect(revenueBlock).not.toBeNull()
    expect(within(revenueBlock as HTMLElement).getByText('$0.00')).toBeVisible()
    expect(
      screen.getAllByText('No weekly price sample in this window.').length
    ).toBeGreaterThan(0)
    expect(screen.getAllByText('Pending estimate').length).toBeGreaterThan(0)
    expect(
      screen.getAllByText('No weekly price sample in this window.').length
    ).toBeGreaterThan(0)
  })

  it('explains an empty history instead of rendering an empty chart', async () => {
    serve({
      summary: {
        latest: null,
        interval_count: 0,
        trend: [],
        issues: ['no_history'],
      },
      items: [],
      total: 0,
    })
    renderPanel()

    expect(await screen.findByText('No collection record yet')).toBeVisible()
    expect(
      screen.getByText('No collection interval in this window.')
    ).toBeVisible()
    expect(screen.queryByTestId('trend-chart')).toBeNull()
  })

  it('loads per-account weekly history for the window without tying it to record paging', async () => {
    const requests: { url: string; params: unknown }[] = []
    serve({ requests, total: 21, pages: twoPagesOfRecords() })
    renderPanel()
    const user = userEvent.setup()

    expect(
      await screen.findByRole('heading', { name: 'Per-account weekly limit' })
    ).toBeVisible()
    expect(await screen.findByTestId('account-weekly-line-chart')).toBeVisible()
    const weeklyUrl = '/api/devin-monitor/settlements/account-weekly'
    expect(requests).toContainEqual({
      url: weeklyUrl,
      params: { window: '24h' },
    })
    const before = requests.filter(
      (request) => request.url === weeklyUrl
    ).length
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await screen.findByText('2 / 2')
    expect(
      requests.filter((request) => request.url === weeklyUrl)
    ).toHaveLength(before)
    await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
    await waitFor(() =>
      expect(requests).toContainEqual({
        url: weeklyUrl,
        params: { window: '7d' },
      })
    )
  })

  it('requests the 7-day window on demand and pages through older records', async () => {
    const reads: string[] = []
    serve({ reads, total: 40 })
    renderPanel()
    const user = userEvent.setup()

    await screen.findByRole('heading', {
      name: 'Channel 37 GPT billed revenue',
    })
    expect(reads).toContain('get /api/devin-monitor/settlements/summary')
    await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
    await waitFor(() =>
      expect(
        reads.filter((read) => read.endsWith('/settlements/summary')).length
      ).toBe(2)
    )
    expect(screen.getByRole('button', { name: 'Last 7 days' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )

    expect(
      screen.getByRole('button', { name: 'Go to previous page' })
    ).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    const pager = within(
      await screen.findByRole('navigation', { name: 'Page' })
    )
    expect(pager.getByText('2 / 2')).toBeVisible()
    expect(
      pager.getByRole('button', { name: 'Go to next page' })
    ).toBeDisabled()
  })

  it('applies local times to the full trend and each history page, resetting pagination when the range changes', async () => {
    const requests: { url: string; params: unknown }[] = []
    serve({ requests, total: 21, pages: twoPagesOfRecords() })
    renderPanel()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'Go to next page' })
    )
    await screen.findByText('2 / 2')
    const custom = screen.getByRole('button', { name: 'Custom' })
    await user.click(custom)
    fireEvent.change(screen.getByLabelText('Start Time'), {
      target: { value: '2026-10-02T08:30:12' },
    })
    fireEvent.change(screen.getByLabelText('End Time'), {
      target: { value: '2026-10-12T17:45:56' },
    })
    await user.click(screen.getByRole('button', { name: 'Confirm' }))
    await screen.findByText('1 / 2')
    expect(await screen.findByTestId('trend-chart')).toBeVisible()
    expect(custom).toHaveAttribute('aria-pressed', 'true')
    expect(
      screen.getByText('2026-10-02 08:30:12 → 2026-10-12 17:45:56')
    ).toBeVisible()
    const range = {
      window: 'custom',
      start_timestamp: new Date(2026, 9, 2, 8, 30, 12).getTime() / 1000,
      end_timestamp: new Date(2026, 9, 12, 17, 45, 56).getTime() / 1000,
    }
    expect(requests).toContainEqual({
      url: '/api/devin-monitor/settlements/summary',
      params: range,
    })
    const history = '/api/devin-monitor/settlements/history'
    expect(requests).toContainEqual({
      url: history,
      params: { ...range, p: 1, page_size: 20 },
    })
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await screen.findByText('2 / 2')
    expect(requests).toContainEqual({
      url: history,
      params: { ...range, p: 2, page_size: 20 },
    })
    await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
    await screen.findByText('1 / 2')
    expect(custom).toHaveAttribute('aria-pressed', 'false')
    expect(requests).toContainEqual({
      url: history,
      params: { window: '7d', p: 1, page_size: 20 },
    })
  })

  it('keeps the active range when a draft is incomplete, reversed or dismissed', async () => {
    const reads: string[] = []
    serve({ reads })
    renderPanel()
    const user = userEvent.setup()
    await screen.findByRole('table')
    const before = reads.length
    const custom = screen.getByRole('button', { name: 'Custom' })
    await user.click(custom)
    const start = screen.getByLabelText('Start Time')
    const end = screen.getByLabelText('End Time')
    const confirm = screen.getByRole('button', { name: 'Confirm' })
    fireEvent.change(start, { target: { value: '' } })
    expect(confirm).toBeDisabled()
    fireEvent.change(start, { target: { value: '2026-10-02T08:30' } })
    fireEvent.change(end, { target: { value: '2026-10-02T08:30' } })
    expect(confirm).toBeDisabled()
    fireEvent.change(end, { target: { value: '2026-10-01T08:30' } })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'End time must be after start time'
    )
    expect(confirm).toBeDisabled()
    await user.keyboard('{Escape}')
    expect(custom).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.getByRole('button', { name: 'Last 24 hours' })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(reads).toHaveLength(before)
  })

  it('updates the clipping notice and records when one custom range replaces another', async () => {
    serve({ summary: { issues: ['window_start_clipped'] } })
    renderPanel()
    const user = userEvent.setup()
    const pick = async (start: string) => {
      await user.click(screen.getByRole('button', { name: 'Custom' }))
      fireEvent.change(screen.getByLabelText('Start Time'), {
        target: { value: start },
      })
      fireEvent.change(screen.getByLabelText('End Time'), {
        target: { value: '2026-10-02T12:00' },
      })
      await user.click(screen.getByRole('button', { name: 'Confirm' }))
    }
    await pick('2026-10-02T08:30')
    expect(await screen.findByText(/excluded from the totals/)).toBeVisible()
    expect(await screen.findByRole('table')).toBeVisible()

    serve({ summary: { latest: null, trend: [] }, items: [] })
    await pick('2026-10-02T11:59')
    expect(
      await screen.findByText('No records found. Try adjusting your filters.')
    ).toBeVisible()
    expect(screen.queryByText(/excluded from the totals/)).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
    expect(screen.queryByTestId('trend-chart')).toBeNull()
  })

  it('opens from the weekly icon and returns to the monitor', async () => {
    serve()
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.click(trigger)
    expect(await screen.findByText('Collection history')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Back to monitor' }))
    expect(
      await screen.findByRole('button', { name: 'Overall weekly allowance' })
    ).toBeVisible()
  })
  it('shows the 24-hour estimate on hover and keeps the missing price pending', async () => {
    serve({
      summary: {
        usd_per_weekly_point: null,
        weekly_price_source: 'unavailable',
        weekly_capacity_usd: null,
        credit_capacity_usd: null,
      },
    })
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    const popover = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(popover.getByText('Unit: USD (est.)')).toBeVisible()
    expect(popover.getByText('Per weekly point (24h)')).toBeVisible()
    expect(popover.getByText('Weekly capacity')).toBeVisible()
    expect(popover.getByText('Capacity per remaining point')).toBeVisible()
    expect(popover.getByText('Credit capacity')).toBeVisible()
    expect(popover.getAllByText('Pending estimate')).toHaveLength(4)
    expect(
      popover.getByText('Activate the icon to open the collection history.')
    ).toBeVisible()
  })

  it('revalidates an expired hover summary and shows the stale balance as pending', async () => {
    const reads: string[] = []
    let expired = false
    vi.useFakeTimers({ shouldAdvanceTime: true })
    api.defaults.adapter = (async (config) => {
      const url = config.url ?? ''
      if (url.endsWith('/settlements/summary')) {
        reads.push('summary')
        // The second read is the one taken after the view went stale.
        data = expired
          ? summary({
              weekly_capacity_usd: null,
              credit_capacity_usd: null,
              issues: ['balance_stale'],
            })
          : summary()
      } else if (url.endsWith('/settlements/history')) {
        data = { page: 1, page_size: 20, total: 0, items: [] }
      } else {
        data = {
          snapshot: null,
          collecting: false,
          next_run_at: 0,
          configured: true,
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter
    let data: unknown
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    const popover = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(popover.getByText('$50.00')).toBeVisible()
    const firstReads = reads.length

    // The page stays open past the stale window, then the balance expires.
    expired = true
    // Advance past the 60s stale window so the next open must revalidate.
    await act(async () => {
      vi.advanceTimersByTime(120_000)
    })
    await user.unhover(trigger)
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Overall weekly allowance' })
      ).toBeNull()
    )
    await user.hover(trigger)

    // Hovering again refetches instead of keeping the expired capacity.
    await waitFor(() => expect(reads.length).toBeGreaterThan(firstReads))
    const reopened = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    await waitFor(() => expect(reopened.queryByText('$50.00')).toBeNull())
    // The expired capacity reads pending while the rest of the summary stays.
    expect(reopened.getAllByText('Pending estimate')).toHaveLength(3)
    expect(reopened.getByText('Per weekly point (24h)')).toBeVisible()
    expect(reopened.getByText('Account average')).toBeVisible()
    vi.useRealTimers()
  })

  it('keeps the amount pending when a stale revalidation fails', async () => {
    let failNext = false
    api.defaults.adapter = (async (config) => {
      const url = config.url ?? ''
      if (url.endsWith('/settlements/summary')) {
        if (failNext) {
          throw new Error('summary unavailable')
        }
        data = summary()
      } else if (url.endsWith('/settlements/history')) {
        data = { page: 1, page_size: 20, total: 0, items: [] }
      } else {
        data = {
          snapshot: null,
          collecting: false,
          next_run_at: 0,
          configured: true,
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter
    let data: unknown
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    expect(
      within(
        await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
      ).getByText('$50.00')
    ).toBeVisible()

    // The view goes stale and the next revalidation fails.
    failNext = true
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await act(async () => {
      vi.advanceTimersByTime(120_000)
    })
    await user.unhover(trigger)
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Overall weekly allowance' })
      ).toBeNull()
    )
    await user.hover(trigger)

    // A failed revalidation cannot prove the old amount, so it stays pending
    // while the raw balance and its sampling time remain readable.
    const reopened = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    await waitFor(() => expect(reopened.queryByText('$50.00')).toBeNull())
    expect(reopened.getAllByText('Pending estimate')).toHaveLength(4)
    expect(reopened.getByText('Account average')).toBeVisible()

    // Reopening after the failure recovers once the backend answers again.
    failNext = false
    await user.unhover(trigger)
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Overall weekly allowance' })
      ).toBeNull()
    )
    await user.hover(trigger)
    const recovered = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    await waitFor(() => expect(recovered.getByText('$50.00')).toBeVisible())
    vi.useRealTimers()
  })

  it('computes capacity per remaining point from live weekly capacity and remaining percent', async () => {
    api.defaults.adapter = (async (config) => {
      const url = config.url ?? ''
      let data: unknown
      if (url.endsWith('/settlements/summary')) {
        data = summary({
          weekly_basis: 'equivalent_v2',
          usd_per_weekly_point: 5.52,
          weekly_price_source: 'channel_observed',
          weekly_capacity_usd: 100,
          credit_capacity_usd: 60,
        })
      } else if (url.endsWith('/accounts/devin')) {
        data = {
          'enabled@example.com': {
            email: 'enabled@example.com',
            disabled: false,
          },
          'disabled@example.com': {
            email: 'disabled@example.com',
            disabled: true,
          },
        }
      } else if (url.endsWith('/settlements/history')) {
        data = { page: 1, page_size: 20, total: 0, items: [] }
      } else {
        data = {
          snapshot: {
            collected_at: WINDOW_END - 60,
            duration_ms: 100,
            interval_minutes: 60,
            accounts: [
              {
                devin_email: 'enabled@example.com',
                email: 'enabled@example.com',
                plan_type: 'pro',
                used_percent: 8.06,
                reset_at: null,
                credit_balance: '0',
                unlimited: false,
                cards: [],
                renew_at: '',
                renew_source: '',
                devin_disabled: null,
                error: '',
              },
              {
                devin_email: 'disabled@example.com',
                email: 'disabled@example.com',
                plan_type: 'prolite',
                used_percent: 20,
                reset_at: null,
                credit_balance: '0',
                unlimited: false,
                cards: [],
                renew_at: '',
                renew_source: '',
                devin_disabled: null,
                error: '',
              },
            ],
            unpaired_devin: [],
            errors: [],
          },
          collecting: false,
          next_run_at: 0,
          configured: true,
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    const popover = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(popover.getByText('Unit: USD (est.)')).toBeVisible()
    expect(popover.getByText('Per equivalent weekly point (24h)')).toBeVisible()
    // enabled: 2 * 91.94 = 183.88 pts * $5.52 = $1,015.02
    // disabled: 1 * 80 = 80 pts * $5.52 = $441.60
    // total: 263.88 pts * $5.52 = $1,456.62
    // avgRemaining = 263.88 / 3 = 87.96%
    // capacity per remaining point = $1,456.6176 / 87.96 = $16.56 (= 3 * $5.52)
    expect(popover.getByText('$1,456.62')).toBeVisible()
    expect(popover.getByText('$1,015.02')).toBeVisible()
    expect(popover.getByText('$441.60')).toBeVisible()
    expect(popover.getByText('Capacity per remaining point')).toBeVisible()
    expect(popover.getByText('$16.56')).toBeVisible()
  })

  it('opens the summary from the keyboard', async () => {
    serve()
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.tab()
    expect(trigger).toHaveFocus()
    const popover = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(popover.getByText('Account average')).toBeVisible()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(trigger).toHaveAttribute('aria-expanded', 'false')
    )
    expect(trigger).toHaveFocus()
  })
  it('keeps a failed collection readable and flags the last valid balance', async () => {
    serve({
      summary: {
        revenue_usd: 0,
        revenue_interval_count: 1,
        weekly_used_points: null,
        credit_used: null,
        usd_per_weekly_point: null,
        weekly_price_source: 'unavailable',
        credit_price_source: 'unavailable',
        weekly_capacity_usd: 50,
        credit_capacity_usd: 60,
        issues: ['collection_no_readings', 'balance_stale'],
      },
      items: [
        settlement({
          task_id: 'failed',
          status: 'unavailable',
          revenue_usd: 0,
          weekly_used_points: null,
          credit_used: null,
          usd_per_weekly_point: null,
          issues: ['collection_failed', 'collection_no_readings'],
        }),
        settlement({
          task_id: 'resumed',
          status: 'partial',
          revenue_usd: 3,
          weekly_used_points: 8,
          credit_used: 2.5,
          usd_per_weekly_point: null,
          weekly_price_source: 'unavailable',
          issues: [
            'previous_collection_no_readings',
            'revenue_observation_window_unverified',
          ],
        }),
        settlement({ task_id: 'clean', revenue_usd: 0, weekly_used_points: 0 }),
      ],
      total: 3,
    })
    renderPanel()

    // A known bill of zero stays zero; an unknown usage stays unknown.
    expect(
      await screen.findByText('Channel 37 GPT billed revenue')
    ).toBeVisible()
    expect(screen.getAllByText('$0.00').length).toBeGreaterThan(0)
    expect(screen.getAllByText('No data').length).toBeGreaterThan(0)

    // The last valid balance is shown with its own timestamp, capacity pending.
    expect(screen.getByText(/Last valid balance at/)).toBeVisible()
    expect(screen.getAllByText('Pending estimate').length).toBeGreaterThan(0)

    const table = within(screen.getByRole('table'))
    expect(table.getByText(/This collection failed\./)).toBeVisible()
    expect(
      table.getByText(/The previous collection returned no account readings\./)
    ).toBeVisible()
    // Billing outside the observed window keeps the bill and usage but no price.
    expect(
      table.getByText(
        /Billing falls outside the observed account window, so the price is pending/
      )
    ).toBeVisible()
  })
  it('keeps the whole-window trend while paging through older records', async () => {
    const reads: string[] = []
    serve({
      reads,
      summary: { window: '7d', trend: wholeWindowTrend() },
      pages: twoPagesOfRecords(),
      total: 21,
    })
    renderPanel()
    const user = userEvent.setup()

    await screen.findByRole('heading', {
      name: 'Channel 37 GPT billed revenue',
    })
    const plottedPoints = () =>
      within(screen.getByTestId('trend-points')).getAllByRole('listitem')

    // All 21 window points are plotted even though page one holds 20 records.
    expect(plottedPoints()).toHaveLength(21)
    // A missing sample stays null so the line breaks instead of reading zero.
    expect(
      within(screen.getByTestId('trend-points')).getByText(/:null$/)
    ).toBeVisible()
    // The break is shaded, so the gap reads as a missing sample and not as a
    // blank stretch of the axis.
    expect(screen.getAllByTestId('trend-gap')).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    const pager = within(
      await screen.findByRole('navigation', { name: 'Page' })
    )
    expect(pager.getByText('2 / 2')).toBeVisible()
    // Paging the history table must not change the curve or refetch the summary.
    expect(plottedPoints()).toHaveLength(21)
    expect(
      reads.filter((read) => read.endsWith('/settlements/summary')).length
    ).toBe(1)
  })

  it('redraws the trend from the selected window instead of the history page', async () => {
    serve({
      summary: { window: '24h', trend: wholeWindowTrend(3) },
      pages: twoPagesOfRecords(),
      total: 21,
    })
    renderPanel()
    const user = userEvent.setup()

    await screen.findByRole('heading', {
      name: 'Channel 37 GPT billed revenue',
    })
    expect(
      within(screen.getByTestId('trend-points')).getAllByRole('listitem')
    ).toHaveLength(3)

    // The 7-day summary carries more window points than the 24-hour one.
    api.defaults.adapter = (async (config) => {
      const url = config.url ?? ''
      const data = url.endsWith('/settlements/summary')
        ? summary({ window: '7d', trend: wholeWindowTrend() })
        : {
            page: Number(config.params?.p ?? 1),
            page_size: 20,
            total: 21,
            items: twoPagesOfRecords()[Number(config.params?.p ?? 1) - 1] ?? [],
          }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter

    await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
    await waitFor(() =>
      expect(
        within(screen.getByTestId('trend-points')).getAllByRole('listitem')
      ).toHaveLength(21)
    )
  })

  it('shades the whole window when no interval has a Credit sample', async () => {
    serve({ summary: { window: '7d', trend: wholeWindowTrend() } })
    renderPanel()
    const user = userEvent.setup()

    await screen.findByRole('heading', {
      name: 'Channel 37 GPT billed revenue',
    })
    await user.click(
      screen.getByRole('button', { name: 'Revenue per $1 of Credit allowance' })
    )

    // Nothing can be computed after the weekly reset, and the timeline says so
    // instead of disappearing.
    expect(screen.getByTestId('trend-chart')).toBeVisible()
    const gaps = screen.getAllByTestId('trend-gap')
    expect(gaps).toHaveLength(1)
    expect(gaps[0]).toHaveAttribute(
      'data-from',
      String(WINDOW_END - 21 * 3_600)
    )
    expect(gaps[0]).toHaveAttribute('data-to', String(WINDOW_END - 3_600))
    expect(
      screen.getAllByText('No credit price sample in this window.')
    ).toHaveLength(1)
  })

  it('treats a rolling backend without trend as no window points', async () => {
    serve({ summary: { trend: undefined }, items: [settlement()], total: 1 })
    renderPanel()

    expect(
      await screen.findByText('No collection interval in this window.')
    ).toBeVisible()
    expect(screen.queryByTestId('trend-chart')).toBeNull()
  })
  it('shows the Credit calculation beside its unit estimate and labels missing billing', async () => {
    serve({
      items: [
        settlement({
          task_id: 'priced-credit',
          revenue_usd: 10,
          paired_revenue_usd: 7,
          credit_used: 50.1482975,
          credit_estimate: { revenue_usd: 0.596896, used: 50.1482975 },
          credit_usd_per_unit: 0.596896 / 50.1482975,
          credit_price_source: 'channel_observed',
          issues: ['weekly_reset_in_interval'],
        }),
        settlement({
          task_id: 'same',
          revenue_usd: 10,
          paired_revenue_usd: 10,
        }),
        settlement({
          task_id: 'unknown',
          revenue_usd: 10,
          paired_revenue_usd: null,
        }),
        settlement({
          task_id: 'unpaired',
          revenue_usd: 10,
          paired_revenue_usd: null,
          usd_per_weekly_point: null,
          weekly_price_source: 'unavailable',
          issues: ['billing_attribution_incomplete'],
        }),
      ],
      total: 4,
    })
    renderPanel()

    const table = within(await screen.findByRole('table'))
    expect(table.getByText('$0.596896 / $2.005932')).toBeVisible()
    expect(table.getByText('$0.2976')).toBeVisible()
    expect(table.queryByText(/Paired|weekly reset/i)).toBeNull()
    expect(table.getAllByText('$10.00')).toHaveLength(4)
    // The unpaired bill keeps its amount and explains why the price is pending.
    expect(
      table.getByText(
        /Channel 37 billing could not be verified for the measured accounts\./
      )
    ).toBeVisible()
  })
  it('shows the raw Credit balance and its USD equivalent on hover', async () => {
    serve({ summary: { credit_remaining: 184_626.9348645 } })
    renderPanel()
    const user = userEvent.setup()

    // The balance itself is raw Credit; the USD figure lives in the tooltip.
    const balance = await screen.findByText('184,626.93 Credit')
    expect(balance).toBeVisible()
    expect(screen.queryByText('$7,385.08')).toBeNull()

    await user.hover(balance)
    const tip = await creditTooltip()
    expect(tip.getByText('$7,385.08')).toBeVisible()
    expect(tip.getByText('184,626.93 ÷ 25 = $7,385.08.')).toBeVisible()
  })

  it('opens the Credit conversion from the keyboard', async () => {
    serve({ summary: { credit_remaining: 184_626.9348645 } })
    renderPanel()
    const user = userEvent.setup()

    const balance = await screen.findByText('184,626.93 Credit')
    // Tabbing from the top of the panel reaches the balance.
    for (
      let step = 0;
      step < 20 && document.activeElement !== balance;
      step++
    ) {
      await user.tab()
    }
    expect(balance).toHaveFocus()
    const tip = await creditTooltip()
    expect(tip.getByText('$7,385.08')).toBeVisible()
  })

  it('keeps a real zero Credit balance apart from a missing one', async () => {
    serve({ summary: { credit_remaining: 0 } })
    renderPanel()
    const user = userEvent.setup()

    // A balance that was actually read as zero stays zero, never "unknown".
    const balance = await screen.findByText('0 Credit')
    expect(balance).toBeVisible()
    expect(screen.queryByText('Unknown')).toBeNull()

    await user.hover(balance)
    const tip = await creditTooltip()
    expect(tip.getByText('0 ÷ 25 = $0.00.')).toBeVisible()
  })

  it('reports a missing Credit balance without inventing a zero', async () => {
    serve({ summary: { credit_remaining: null } })
    renderPanel()

    // Nothing was read, so there is no amount to convert and no tooltip.
    const balanceRow = (await screen.findByText('Credit balance')).closest(
      'div'
    ) as HTMLElement
    const balance = within(balanceRow).getByText('Unknown')
    expect(balance).toBeVisible()
    expect(within(balanceRow).queryByText(/Credit$/)).toBeNull()
    expect(document.querySelector('[data-slot="tooltip-content"]')).toBeNull()
  })

  it('shows collected balance subtotals and missing account counts', async () => {
    serve({
      summary: {
        weekly_remaining_points: 460,
        weekly_balance_observed_accounts: 2,
        weekly_balance_missing_accounts: 1,
        credit_remaining: 150.75,
        credit_balance_observed_accounts: 3,
        credit_balance_missing_accounts: 2,
      },
    })
    renderPanel()

    expect(
      await screen.findByText('Subtotal of 2 collected accounts (1 missing).')
    ).toBeVisible()
    expect(
      screen.getByText('Subtotal of 3 collected accounts (2 missing).')
    ).toBeVisible()
  })

  it('formats amounts with narrow $ instead of US$ in Chinese locale', async () => {
    const previousLanguage = i18next.language
    await act(() => i18next.changeLanguage('zh'))
    try {
      serve({
        summary: {
          revenue_usd: 3641.61,
          usd_per_weekly_point: 5.29,
          weekly_price_source: 'channel_observed',
        },
      })
      renderPanel()

      expect(await screen.findByText('$3,641.61')).toBeVisible()
      expect(screen.getByText('$5.29')).toBeVisible()
      expect(screen.queryByText(/US\$/)).toBeNull()
    } finally {
      await act(() => i18next.changeLanguage(previousLanguage))
    }
  })

  it('rounds weekly unit price to 2 decimals and shows Credit usage in raw credits with USD on hover', async () => {
    serve({
      summary: {
        weekly_basis: 'equivalent_v2',
        usd_per_weekly_point: 4.959,
        weekly_price_source: 'channel_observed',
        credit_used: 133.37,
      },
      items: [
        settlement({
          task_id: 'row-1',
          weekly_basis: 'equivalent_v2',
          usd_per_weekly_point: 4.959,
          weekly_price_source: 'channel_observed',
          credit_used: 133.37,
        }),
      ],
      total: 1,
    })
    renderPanel()
    const user = userEvent.setup()

    const creditCard = within(
      (await screen.findByRole('heading', { name: 'Credit usage' })).closest(
        'section'
      ) as HTMLElement
    )
    const cardCreditValue = creditCard.getByText('133.37')
    expect(cardCreditValue).toBeVisible()
    expect(within(cardCreditValue).getByText('Credit')).toBeVisible()
    expect(creditCard.queryByText('$5.33')).toBeNull()

    await user.hover(cardCreditValue)
    const cardTip = await creditTooltip()
    expect(cardTip.getByText('$5.33')).toBeVisible()
    expect(cardTip.getByText('133.37 ÷ 25 = $5.33.')).toBeVisible()
    await user.unhover(cardCreditValue)

    const table = within(screen.getByRole('table'))
    expect(
      table.getByRole('columnheader', { name: 'Credit usage' })
    ).toBeVisible()
    const rowCreditValue = table.getByText('133.37')
    expect(rowCreditValue).toBeVisible()
    expect(table.queryByText('$5.3348')).toBeNull()

    await user.hover(rowCreditValue)
    const rowTip = await creditTooltip()
    expect(rowTip.getByText('$5.3348')).toBeVisible()
    expect(rowTip.getByText('133.37 ÷ 25 = $5.3348.')).toBeVisible()

    // Both summary and table round 4.959 to $4.96.
    expect(screen.getAllByText('$4.96')).toHaveLength(2)
    expect(screen.queryByText('$4.959')).toBeNull()
  })

  it('shows merged trend points without gaps and explains unpaired pool changes', async () => {
    serve({
      summary: {
        weekly_basis: 'equivalent_v2',
        trend: [
          {
            end_at: WINDOW_START + 3600,
            revenue_usd: 51.34,
            usd_per_weekly_point: 5.134,
            credit_usd_per_unit: null,
          },
          {
            end_at: WINDOW_START + 7200,
            revenue_usd: 63.6,
            usd_per_weekly_point: 5.2,
            credit_usd_per_unit: null,
            weekly_merged: true,
            weekly_merged_start_at: WINDOW_START + 3600,
            weekly_merged_end_at: WINDOW_START + 10800,
            weekly_merged_intervals: 2,
            weekly_merged_revenue_usd: 202.82,
            weekly_merged_used_points: 39,
          },
          {
            end_at: WINDOW_START + 10800,
            revenue_usd: 139.22,
            usd_per_weekly_point: 5.2,
            credit_usd_per_unit: null,
            weekly_merged: true,
            weekly_merged_start_at: WINDOW_START + 3600,
            weekly_merged_end_at: WINDOW_START + 10800,
            weekly_merged_intervals: 2,
            weekly_merged_revenue_usd: 202.82,
            weekly_merged_used_points: 39,
          },
        ],
      },
      items: [
        settlement({
          task_id: 'pool-gap',
          weekly_basis: 'equivalent_v2',
          usd_per_weekly_point: null,
          weekly_price_source: 'unavailable',
          issues: ['attribution_pool_unverified'],
        }),
      ],
      total: 1,
    })
    renderPanel()
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('button', {
        name: 'Revenue per equivalent weekly point',
      })
    )
    expect(screen.queryAllByTestId('trend-gap')).toHaveLength(0)
    expect(
      screen.getByText(
        'Dashed points mark multi-interval merged averages (for newly paired accounts that spanned multiple collections).'
      )
    ).toBeVisible()
    expect(
      screen.getByText(
        'The pool of unpaired Devin accounts changed during this interval.'
      )
    ).toBeVisible()
  })
})
