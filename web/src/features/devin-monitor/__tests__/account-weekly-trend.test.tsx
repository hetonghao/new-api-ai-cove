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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AxiosAdapter } from 'axios'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { DeviMonAccountWeeklyTrend } from '../components/devi-mon-account-weekly-trend'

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
      data-testid='weekly-bar'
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
    <div data-testid='weekly-stacked-chart'>
      {children}
      <pre data-testid='weekly-rows'>{JSON.stringify(data)}</pre>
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
      data-testid='weekly-line'
      data-key={String(dataKey)}
      data-stroke={stroke}
      data-dash={strokeDasharray ?? ''}
    />
  ),
  LineChart: ({
    children,
    data,
  }: {
    children?: React.ReactNode
    data?: readonly Record<string, unknown>[]
  }) => (
    <div data-testid='weekly-line-chart'>
      {children}
      <pre data-testid='weekly-rows'>{JSON.stringify(data)}</pre>
    </div>
  ),
  ReferenceArea: ({ x1, x2 }: { x1?: number; x2?: number }) => (
    <div data-testid='weekly-gap' data-from={x1} data-to={x2} />
  ),
  ResponsiveContainer: ({ children }: { children?: React.ReactNode }) => (
    <div>{children}</div>
  ),
  Tooltip: () => null,
  XAxis: () => null,
  YAxis: ({ domain }: { domain?: readonly (number | string)[] }) => (
    <div data-testid='weekly-y-axis' data-domain={JSON.stringify(domain)} />
  ),
}))

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
  vi.restoreAllMocks()
})

const COLLECTIONS = [1_700_000_000, 1_700_003_600, 1_700_007_200, 1_700_010_800]

function account(
  key: string,
  email: string,
  values: readonly (number | null)[],
  current = true
) {
  return {
    key,
    email,
    label: email,
    plan_type: 'pro',
    current,
    points: Object.fromEntries(
      COLLECTIONS.map((at, index) => [
        String(at),
        { used_percent: values[index] },
      ])
    ),
  }
}

function fixture() {
  return {
    collections: COLLECTIONS,
    accounts: [
      account('account-a', 'alpha@example.test', [10, null, 30, 40]),
      account('account-b', 'beta@example.test', [20, null, null, 50]),
      account('account-c', 'gamma@example.test', [null, null, null, null]),
      account('account-d', 'delta@example.test', [60, null, 20, 70], false),
    ],
  }
}

function serve(data: unknown) {
  api.defaults.adapter = (async (config) => {
    return {
      config,
      data: { success: true, data },
      headers: {},
      status: 200,
      statusText: 'OK',
    }
  }) as AxiosAdapter
}

function renderTrend() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <DeviMonAccountWeeklyTrend window='24h' />
    </QueryClientProvider>
  )
}

describe('per-account weekly trend', () => {
  it('draws one line per account, keeps missing readings as null and shades all-missing collections', async () => {
    serve(fixture())
    renderTrend()

    const chart = await screen.findByTestId('weekly-line-chart')
    const lines = within(chart).getAllByTestId('weekly-line')
    expect(lines.map((line) => line.getAttribute('data-key'))).toEqual([
      'account-a',
      'account-b',
      'account-c',
      'account-d',
    ])
    const rows = JSON.parse(
      within(chart).getByTestId('weekly-rows').textContent ?? '[]'
    ) as { endAt: number; [key: string]: number | null }[]
    // The chart shows the remaining share, matching the account rows.
    expect(rows[0]).toEqual({
      endAt: COLLECTIONS[0],
      'account-a': 90,
      'account-b': 80,
      'account-c': null,
      'account-d': 40,
    })
    expect(rows[2]['account-a']).toBe(70)
    // A real zero and a missing reading stay distinct.
    expect(rows[1]['account-a']).toBeNull()
    // Collection 2 is missing for every selected account.
    expect(within(chart).getAllByTestId('weekly-gap')).toHaveLength(1)

    const legend = screen.getByRole('group', {
      name: 'Accounts in the weekly trend',
    })
    // The legend lives below the chart, like the dashboard chart legend.
    expect(
      chart.compareDocumentPosition(legend) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      within(legend).getByRole('button', { name: /gamma@example\.test/ })
    ).toBeVisible()
    expect(
      within(legend).getByRole('button', {
        name: /delta@example\.test.*Removed/,
      })
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Clear selection' })).toBeNull()
  })

  it('switches to a stacked chart and rescales the axis to the selected account sum', async () => {
    serve(fixture())
    renderTrend()
    const user = userEvent.setup()

    await screen.findByTestId('weekly-line-chart')
    await user.click(screen.getByRole('button', { name: 'Stacked chart' }))

    const chart = await screen.findByTestId('weekly-stacked-chart')
    const bars = within(chart).getAllByTestId('weekly-bar')
    expect(bars.map((bar) => bar.getAttribute('data-key'))).toEqual([
      'account-a',
      'account-b',
      'account-c',
      'account-d',
    ])
    expect(
      bars.every((bar) => bar.getAttribute('data-stack') === 'weekly-remaining')
    ).toBe(true)
    // Max stack is the remaining share: 90 + 80 + 0 + 40 = 210 points, rounded up to 225.
    expect(
      within(chart).getByTestId('weekly-y-axis').getAttribute('data-domain')
    ).toBe('[0,225]')
    expect(
      screen.getByRole('button', { name: 'Stacked chart' })
    ).toHaveAttribute('aria-pressed', 'true')
  })

  it('filters accounts from the bottom legend and recovers from hiding all of them', async () => {
    serve(fixture())
    renderTrend()
    const user = userEvent.setup()

    await screen.findByTestId('weekly-line-chart')
    const legend = screen.getByRole('group', {
      name: 'Accounts in the weekly trend',
    })
    await user.click(
      within(legend).getByRole('button', { name: /alpha@example\.test/ })
    )
    expect(
      within(screen.getByTestId('weekly-line-chart'))
        .getAllByTestId('weekly-line')
        .map((line) => line.getAttribute('data-key'))
    ).toEqual(['account-b', 'account-c', 'account-d'])
    expect(
      within(legend).getByRole('button', { name: /alpha@example\.test/ })
    ).toHaveAttribute('aria-pressed', 'false')

    for (const label of [
      /beta@example\.test/,
      /gamma@example\.test/,
      /delta@example\.test/,
    ]) {
      await user.click(within(legend).getByRole('button', { name: label }))
    }
    expect(
      screen.getByText('Select at least one account to draw the weekly trend.')
    ).toBeVisible()
    expect(screen.queryByTestId('weekly-line-chart')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Select all' }))
    expect(await screen.findByTestId('weekly-line-chart')).toBeVisible()
    expect(
      within(legend).getByRole('button', { name: /alpha@example\.test/ })
    ).toHaveAttribute('aria-pressed', 'true')
  })

  it('pages the legend like the dashboard legend and keeps hidden state across pages', async () => {
    serve({
      collections: COLLECTIONS,
      accounts: Array.from({ length: 8 }, (_, index) =>
        account(`account-${index + 1}`, `account-${index + 1}@example.test`, [
          10,
          null,
          30,
          40,
        ])
      ),
    })
    renderTrend()
    const user = userEvent.setup()

    await screen.findByTestId('weekly-line-chart')
    const legend = screen.getByRole('group', {
      name: 'Accounts in the weekly trend',
    })
    expect(within(legend).getAllByRole('button')).toHaveLength(6)
    expect(screen.getByText('1/2')).toBeVisible()

    await user.click(
      within(legend).getByRole('button', { name: /account-1@example\.test/ })
    )
    await user.click(screen.getByRole('button', { name: 'Next legend page' }))
    expect(within(legend).getAllByRole('button')).toHaveLength(2)
    expect(screen.getByText('2/2')).toBeVisible()
    expect(
      within(legend).getByRole('button', { name: /account-7@example\.test/ })
    ).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Next legend page' }))
    expect(screen.getByText('1/2')).toBeVisible()
    expect(
      within(legend).getByRole('button', { name: /account-1@example\.test/ })
    ).toHaveAttribute('aria-pressed', 'false')
    expect(
      within(screen.getByTestId('weekly-line-chart')).getAllByTestId(
        'weekly-line'
      )
    ).toHaveLength(7)

    await user.click(
      screen.getByRole('button', { name: 'Previous legend page' })
    )
    expect(screen.getByText('2/2')).toBeVisible()
  })

  it('explains an empty collection window instead of drawing an empty chart', async () => {
    serve({ collections: [], accounts: [] })
    renderTrend()

    expect(
      await screen.findByText('No collection interval in this window.')
    ).toBeVisible()
    expect(screen.queryByTestId('weekly-line-chart')).toBeNull()
  })

  it('explains collections that predate weekly readings', async () => {
    serve({ collections: COLLECTIONS, accounts: [] })
    renderTrend()

    expect(
      await screen.findByText('No account weekly readings in this window.')
    ).toBeVisible()
  })
})
