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

import { useQuery } from '@tanstack/react-query'
import { ChartLine, ChevronDown, ChevronUp, Layers } from 'lucide-react'
import { type ReactNode, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Bar,
  BarChart,
  CartesianGrid,
  Line,
  LineChart,
  ReferenceArea,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'

import {
  deviMonAccountWeeklyHistoryKey,
  getDeviMonAccountWeeklyHistory,
} from '../api'
import type {
  DeviMonAccountWeeklySeries,
  DeviMonSettlementWindow,
} from '../types'

type ChartMode = 'line' | 'stacked'

// Match the dashboard chart legend: two short rows per page, paged by arrows.
const LEGEND_PAGE_SIZE = 6

// A categorical palette with enough chroma to stay visible on both the light
// and dark card surfaces, independent of the active theme preset (whose
// chart-3/5 tokens are near-white in several presets).
const SERIES_COLORS = [
  'oklch(0.63 0.2 41)',
  'oklch(0.6 0.16 252)',
  'oklch(0.62 0.15 163)',
  'oklch(0.6 0.19 332)',
  'oklch(0.66 0.16 82)',
  'oklch(0.58 0.18 302)',
  'oklch(0.6 0.13 208)',
  'oklch(0.62 0.19 22)',
  'oklch(0.63 0.14 128)',
  'oklch(0.58 0.17 278)',
  'oklch(0.67 0.14 55)',
  'oklch(0.57 0.13 235)',
]

function seriesStyle(index: number) {
  const base = SERIES_COLORS[index % SERIES_COLORS.length]
  const cycle = Math.floor(index / SERIES_COLORS.length)
  if (cycle === 0) return { color: base, dash: undefined }
  const color = `color-mix(in oklch, ${base} ${cycle % 2 === 0 ? 78 : 62}%, var(--foreground))`
  // Repeating colours get a different line pattern so two accounts never
  // share the same stroke. Bars rely on order and the tooltip instead.
  return {
    color,
    dash: cycle % 2 === 0 ? '6 3' : '2 3',
  } as const
}

function formatPercent(value: number | null, locale: string) {
  if (value === null) return '—'
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(value)}%`
}

function formatPoints(value: number, locale: string) {
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(
    value
  )
}

// The account rows show the remaining share; the stored observation holds
// the used percentage, so the chart converts it once here.
function remainingPercent(used: number | null | undefined) {
  if (used === null || used === undefined || !Number.isFinite(used)) {
    return null
  }
  return Math.min(100, Math.max(0, 100 - used))
}

type WeeklyRow = {
  readonly endAt: number
  [key: string]: number | null
}

type TooltipEntry = {
  readonly dataKey?: string | number
  readonly value?: number | string | null
  readonly payload?: WeeklyRow
}

function WeeklyChartTooltip(props: {
  readonly active?: boolean
  readonly payload?: readonly TooltipEntry[]
  readonly mode: ChartMode
  readonly locale: string
  readonly accounts: ReadonlyMap<string, DeviMonAccountWeeklySeries>
  readonly colors: ReadonlyMap<string, string>
  readonly formatDate: (endAt: number) => string
}) {
  const { t } = useTranslation()
  if (!props.active || !props.payload?.length) return null
  const row = props.payload[0]?.payload
  if (!row) return null
  const entries = props.payload
    .map((entry) => {
      const key = String(entry.dataKey ?? '')
      return {
        key,
        value: typeof entry.value === 'number' ? entry.value : null,
        account: props.accounts.get(key),
      }
    })
    .filter((entry) => entry.account !== undefined)
    .sort((a, b) => (b.value ?? -1) - (a.value ?? -1))
  if (entries.length === 0) return null
  const total = entries.reduce((sum, entry) => sum + (entry.value ?? 0), 0)
  return (
    <div className='bg-popover text-popover-foreground max-w-80 min-w-48 rounded-lg border px-3 py-2 text-xs shadow-md'>
      <p className='text-muted-foreground mb-1.5 tabular-nums'>
        {props.formatDate(row.endAt)}
      </p>
      <ul className='space-y-1'>
        {entries.map((entry) => (
          <li
            key={entry.key}
            className='flex items-baseline justify-between gap-3'
          >
            <span className='flex min-w-0 items-center gap-1.5'>
              <span
                aria-hidden='true'
                className='size-2 shrink-0 rounded-[2px]'
                style={{ backgroundColor: props.colors.get(entry.key) }}
              />
              <span className='truncate'>
                {entry.account?.label ?? entry.key}
              </span>
            </span>
            <span className='shrink-0 tabular-nums'>
              {formatPercent(entry.value, props.locale)}
            </span>
          </li>
        ))}
      </ul>
      {props.mode === 'stacked' && (
        <div className='mt-1.5 flex items-baseline justify-between gap-3 border-t pt-1.5 font-medium'>
          <span>{t('Total')}</span>
          <span className='tabular-nums'>
            {t('{{value}} percentage points', {
              value: formatPoints(total, props.locale),
            })}
          </span>
        </div>
      )}
    </div>
  )
}

/**
 * Spans whose collections carry no reading for any selected account, shaded
 * the same way as the price trend's missing-sample spans.
 */
function missingSpans(rows: readonly WeeklyRow[], keys: readonly string[]) {
  if (rows.length === 0 || keys.length === 0) return []
  const spans: { from: number; to: number }[] = []
  const isMissing = (index: number) =>
    keys.every((key) => rows[index][key] === null)
  let first = -1
  const close = (last: number) => {
    const from =
      first > 0
        ? (rows[first - 1].endAt + rows[first].endAt) / 2
        : rows[first].endAt
    const to =
      last < rows.length - 1
        ? (rows[last].endAt + rows[last + 1].endAt) / 2
        : rows[last].endAt
    if (to > from) spans.push({ from, to })
    first = -1
  }
  for (let index = 0; index < rows.length; index++) {
    if (isMissing(index)) {
      if (first === -1) first = index
    } else if (first !== -1) {
      close(index - 1)
    }
  }
  if (first !== -1) close(rows.length - 1)
  return spans
}

export function DeviMonAccountWeeklyTrend(props: {
  readonly window: DeviMonSettlementWindow
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const [mode, setMode] = useState<ChartMode>('line')
  // Null means every account is shown; only explicit exclusions are stored so
  // accounts arriving with a later collection are visible by default.
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set())
  const [legendPage, setLegendPage] = useState(0)
  const windowToken =
    typeof props.window === 'string'
      ? props.window
      : `${props.window.start_timestamp}:${props.window.end_timestamp}`

  const history = useQuery({
    queryKey: deviMonAccountWeeklyHistoryKey(props.window),
    queryFn: ({ signal }) =>
      getDeviMonAccountWeeklyHistory(props.window, signal),
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
  })

  useEffect(() => {
    setHidden(new Set())
    setLegendPage(0)
  }, [windowToken])

  const accounts = useMemo(
    () => history.data?.accounts ?? [],
    [history.data?.accounts]
  )
  const collections = useMemo(() => {
    const unique = [...new Set(history.data?.collections ?? [])]
    unique.sort((a, b) => a - b)
    return unique
  }, [history.data?.collections])

  const activeKeys = useMemo(
    () =>
      accounts.map((account) => account.key).filter((key) => !hidden.has(key)),
    [accounts, hidden]
  )

  const accountByKey = useMemo(() => {
    const map = new Map<string, DeviMonAccountWeeklySeries>()
    for (const account of accounts) map.set(account.key, account)
    return map
  }, [accounts])

  const indexByKey = useMemo(() => {
    const map = new Map<string, number>()
    accounts.forEach((account, index) => map.set(account.key, index))
    return map
  }, [accounts])

  const colorByKey = useMemo(() => {
    const map = new Map<string, string>()
    accounts.forEach((account, index) => {
      map.set(account.key, seriesStyle(index).color)
    })
    return map
  }, [accounts])

  const rows: WeeklyRow[] = useMemo(
    () =>
      collections.map((endAt): WeeklyRow => {
        const row: WeeklyRow = { endAt }
        for (const account of accounts) {
          row[account.key] = remainingPercent(
            account.points[String(endAt)]?.used_percent
          )
        }
        return row
      }),
    [accounts, collections]
  )

  const spans = mode === 'line' ? missingSpans(rows, activeKeys) : []
  const stackedMax = useMemo(() => {
    let max = 0
    for (const row of rows) {
      let sum = 0
      for (const key of activeKeys) sum += row[key] ?? 0
      max = Math.max(max, sum)
    }
    return Math.min(
      Math.max(100, Math.ceil(max / 25) * 25),
      Math.max(100, activeKeys.length * 100)
    )
  }, [rows, activeKeys])

  const date = new Intl.DateTimeFormat(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
  const formatDate = (endAt: number) => date.format(endAt * 1000)
  const pageCount = Math.max(1, Math.ceil(accounts.length / LEGEND_PAGE_SIZE))
  const currentPage = Math.min(legendPage, pageCount - 1)
  const legendAccounts = accounts.slice(
    currentPage * LEGEND_PAGE_SIZE,
    (currentPage + 1) * LEGEND_PAGE_SIZE
  )

  function toggleAccount(key: string) {
    setHidden((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  function turnLegendPage(delta: number) {
    setLegendPage((currentPage + delta + pageCount) % pageCount)
  }

  let emptyState: ReactNode = null
  if (history.data && collections.length === 0) {
    emptyState = (
      <figcaption className='text-muted-foreground bg-muted/40 rounded-lg py-6 text-center text-sm'>
        {t('No collection interval in this window.')}
      </figcaption>
    )
  } else if (history.data && collections.length > 0 && accounts.length === 0) {
    emptyState = (
      <div className='bg-muted/40 space-y-1 rounded-lg px-4 py-6 text-center text-sm'>
        <p className='font-medium'>
          {t('No account weekly readings in this window.')}
        </p>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Historical collections only include weekly percentages when accounts returned a verified weekly reading.'
          )}
        </p>
      </div>
    )
  }

  return (
    <figure className='bg-card min-w-0 overflow-hidden rounded-xl border'>
      <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b px-4 py-3'>
        <div className='min-w-0'>
          <h3 className='text-sm font-semibold'>
            {t('Per-account weekly limit')}
          </h3>
          <p className='text-muted-foreground mt-0.5 text-xs'>
            {t(
              'Remaining weekly allowance for each account at every collection (0–100%).'
            )}
          </p>
        </div>
        <div
          role='group'
          aria-label={t('Weekly trend chart mode')}
          className='bg-muted/60 inline-flex shrink-0 items-center rounded-lg border p-0.5'
        >
          <button
            type='button'
            aria-pressed={mode === 'line'}
            onClick={() => setMode('line')}
            className={`focus-visible:ring-ring inline-flex h-6 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors focus-visible:ring-2 focus-visible:outline-none ${
              mode === 'line'
                ? 'bg-background text-foreground shadow-sm'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            <ChartLine aria-hidden='true' className='size-3.5' />
            {t('Line chart')}
          </button>
          <button
            type='button'
            aria-pressed={mode === 'stacked'}
            onClick={() => setMode('stacked')}
            className={`focus-visible:ring-ring inline-flex h-6 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors focus-visible:ring-2 focus-visible:outline-none ${
              mode === 'stacked'
                ? 'bg-background text-foreground shadow-sm'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            <Layers aria-hidden='true' className='size-3.5' />
            {t('Stacked chart')}
          </button>
        </div>
      </div>

      <div className='space-y-3 px-4 py-3'>
        {history.isPending && <Skeleton className='h-60 w-full' />}
        {history.isError && (
          <ErrorState
            className='min-h-0 py-4'
            description={t('Failed to load per-account weekly history')}
            onRetry={() => void history.refetch()}
          />
        )}
        {emptyState}
        {history.data &&
          collections.length > 0 &&
          accounts.length > 0 &&
          (activeKeys.length === 0 ? (
            <div className='bg-muted/40 flex flex-col items-center gap-2 rounded-lg px-4 py-10 text-center text-sm'>
              <p className='text-muted-foreground'>
                {t('Select at least one account to draw the weekly trend.')}
              </p>
              <Button
                size='sm'
                variant='outline'
                onClick={() => setHidden(new Set())}
              >
                {t('Select all')}
              </Button>
            </div>
          ) : (
            <>
              <div
                className='h-60 w-full min-w-0'
                data-testid='account-weekly-chart'
              >
                <ResponsiveContainer width='100%' height='100%'>
                  {mode === 'line' ? (
                    <LineChart
                      accessibilityLayer
                      data={rows}
                      margin={{ top: 12, right: 15, bottom: 0 }}
                    >
                      <CartesianGrid
                        vertical={false}
                        strokeDasharray='3 4'
                        className='stroke-border'
                      />
                      <XAxis
                        dataKey='endAt'
                        type='number'
                        domain={['dataMin', 'dataMax']}
                        tickFormatter={(value: number) =>
                          date.format(value * 1000)
                        }
                        tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                        minTickGap={28}
                        tickLine={false}
                        axisLine={false}
                      />
                      <YAxis
                        domain={[0, 100]}
                        ticks={[0, 25, 50, 75, 100]}
                        tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                        width={42}
                        tickLine={false}
                        axisLine={false}
                        tickFormatter={(value: number) => `${value}%`}
                      />
                      {spans.map((span) => (
                        <ReferenceArea
                          key={`${span.from}-${span.to}`}
                          x1={span.from}
                          x2={span.to}
                          fill='var(--muted-foreground)'
                          fillOpacity={0.12}
                          stroke='var(--muted-foreground)'
                          strokeOpacity={0.35}
                          strokeDasharray='3 4'
                        />
                      ))}
                      <Tooltip
                        cursor={{ stroke: 'var(--border)', strokeWidth: 1 }}
                        content={
                          <WeeklyChartTooltip
                            mode={mode}
                            locale={locale}
                            accounts={accountByKey}
                            colors={colorByKey}
                            formatDate={formatDate}
                          />
                        }
                      />
                      {activeKeys.map((key) => {
                        const index = indexByKey.get(key) ?? 0
                        const style = seriesStyle(index)
                        const color = colorByKey.get(key) ?? SERIES_COLORS[0]
                        return (
                          <Line
                            key={key}
                            type='linear'
                            dataKey={key}
                            name={accountByKey.get(key)?.label ?? key}
                            stroke={color}
                            strokeWidth={2}
                            strokeDasharray={style.dash}
                            connectNulls={false}
                            dot={(dotProps) => {
                              const { cx, cy, payload } = dotProps as {
                                cx?: number
                                cy?: number
                                payload?: WeeklyRow
                              }
                              if (
                                typeof cx !== 'number' ||
                                typeof cy !== 'number' ||
                                payload?.[key] === null ||
                                payload?.[key] === undefined
                              ) {
                                return <g key={`empty-${key}`} />
                              }
                              return (
                                <circle
                                  key={`dot-${key}-${payload.endAt}`}
                                  className='recharts-dot recharts-line-dot'
                                  cx={cx}
                                  cy={cy}
                                  r={rows.length > 32 ? 1.75 : 2.5}
                                  fill='var(--background)'
                                  stroke={color}
                                  strokeWidth={2}
                                />
                              )
                            }}
                            activeDot={{
                              r: 4,
                              fill: color,
                              stroke: 'var(--background)',
                              strokeWidth: 2,
                            }}
                            isAnimationActive={false}
                          />
                        )
                      })}
                    </LineChart>
                  ) : (
                    <BarChart
                      accessibilityLayer
                      data={rows}
                      margin={{ top: 12, right: 15, bottom: 0 }}
                      barCategoryGap='18%'
                    >
                      <CartesianGrid
                        vertical={false}
                        strokeDasharray='3 4'
                        className='stroke-border'
                      />
                      <XAxis
                        dataKey='endAt'
                        type='category'
                        tickFormatter={(value: number) =>
                          date.format(value * 1000)
                        }
                        tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                        minTickGap={28}
                        tickLine={false}
                        axisLine={false}
                      />
                      <YAxis
                        domain={[0, stackedMax]}
                        tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                        width={42}
                        tickLine={false}
                        axisLine={false}
                        tickFormatter={(value: number) =>
                          formatPoints(value, locale)
                        }
                      />
                      <Tooltip
                        cursor={{ fill: 'var(--muted)', fillOpacity: 0.5 }}
                        content={
                          <WeeklyChartTooltip
                            mode={mode}
                            locale={locale}
                            accounts={accountByKey}
                            colors={colorByKey}
                            formatDate={formatDate}
                          />
                        }
                      />
                      {activeKeys.map((key) => (
                        <Bar
                          key={key}
                          dataKey={key}
                          name={accountByKey.get(key)?.label ?? key}
                          stackId='weekly-remaining'
                          fill={colorByKey.get(key)}
                          maxBarSize={28}
                          isAnimationActive={false}
                        />
                      ))}
                    </BarChart>
                  )}
                </ResponsiveContainer>
              </div>

              <figcaption className='text-muted-foreground text-xs'>
                {mode === 'line'
                  ? t(
                      'Y-axis is each account’s remaining weekly allowance (0–100%), matching the account row, not tier-weighted points. Gaps mean no verified reading.'
                    )
                  : t(
                      'Each bar stacks the selected accounts’ remaining weekly percentages. The bar height is their sum in percentage points and can exceed 100; missing readings are not plotted as zero.'
                    )}
              </figcaption>
            </>
          ))}
      </div>

      {accounts.length > 0 && (
        <div className='flex items-start gap-3 px-4 pt-1 pb-4'>
          <div
            role='group'
            aria-label={t('Accounts in the weekly trend')}
            className='grid min-w-0 flex-1 grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2 lg:grid-cols-3'
          >
            {legendAccounts.map((account) => {
              const checked = !hidden.has(account.key)
              const color = colorByKey.get(account.key) ?? SERIES_COLORS[0]
              const plan = account.plan_type
              return (
                <button
                  key={account.key}
                  type='button'
                  aria-pressed={checked}
                  onClick={() => toggleAccount(account.key)}
                  title={plan ? `${account.label} · ${plan}` : account.label}
                  className={`focus-visible:ring-ring flex min-w-0 items-center gap-2 rounded-sm text-left text-xs transition-colors focus-visible:ring-2 focus-visible:outline-none ${
                    checked
                      ? 'text-foreground'
                      : 'text-muted-foreground hover:text-foreground'
                  }`}
                >
                  <span
                    aria-hidden='true'
                    className={`size-2.5 shrink-0 rounded-[2px] ${checked ? '' : 'opacity-30'}`}
                    style={{ backgroundColor: color }}
                  />
                  <span className='truncate'>{account.label}</span>
                  {!account.current && (
                    <span className='text-muted-foreground shrink-0 text-[10px]'>
                      ({t('Removed')})
                    </span>
                  )}
                </button>
              )
            })}
          </div>
          {pageCount > 1 && (
            <div className='text-muted-foreground flex shrink-0 flex-col items-center gap-0.5'>
              <button
                type='button'
                aria-label={t('Previous legend page')}
                onClick={() => turnLegendPage(-1)}
                className='hover:bg-muted hover:text-foreground focus-visible:ring-ring inline-flex size-5 items-center justify-center rounded focus-visible:ring-2 focus-visible:outline-none'
              >
                <ChevronUp aria-hidden='true' className='size-3.5' />
              </button>
              <span className='text-[11px] leading-none tabular-nums'>
                {currentPage + 1}/{pageCount}
              </span>
              <button
                type='button'
                aria-label={t('Next legend page')}
                onClick={() => turnLegendPage(1)}
                className='hover:bg-muted hover:text-foreground focus-visible:ring-ring inline-flex size-5 items-center justify-center rounded focus-visible:ring-2 focus-visible:outline-none'
              >
                <ChevronDown aria-hidden='true' className='size-3.5' />
              </button>
            </div>
          )}
        </div>
      )}
    </figure>
  )
}
