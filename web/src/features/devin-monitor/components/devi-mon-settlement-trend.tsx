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

import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceArea,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'

import type { DeviMonSettlementPricePoint } from '../types'
import {
  formatAmount,
  formatIntervalRange,
  formatUnitPrice,
  formatUnixSeconds,
  formatUSD,
  formatWeeklyUnitPrice,
  revenuePerCreditAllowanceUSD,
  weeklyPriceLabel,
} from './devi-mon-settlement-format'

const TREND_SERIES = [
  {
    key: 'revenue_usd',
    label: 'Billed log net',
    empty: 'No billed revenue interval in this window.',
  },
  {
    key: 'usd_per_weekly_point',
    label: 'Revenue per weekly point',
    empty: 'No weekly price sample in this window.',
  },
  {
    key: 'credit_usd_per_unit',
    label: 'Revenue per $1 of Credit allowance',
    empty: 'No credit price sample in this window.',
  },
] as const

type TrendPoint = {
  readonly price: number | null
  readonly endAt: number
  // A flat zero the invisible floor line reads when the window has no sample.
  readonly floor: number
  readonly merged?: boolean
  readonly mergedStartAt?: number | null
  readonly mergedEndAt?: number | null
  readonly mergedIntervals?: number
  readonly mergedRevenue?: number | null
  readonly mergedPoints?: number | null
}

/**
 * The spans of the axis that carry no sample at all. A sample-less interval
 * owns the stretch between the midpoints of its neighbours, so a run of them
 * reads as one shaded span instead of a blank hole in the curve.
 */
function missingSpans(points: readonly TrendPoint[]) {
  const spans: { from: number; to: number }[] = []
  const allMissing = points.every((point) => point.price === null)
  let first = -1
  const close = (last: number) => {
    // A missing run at the very start is not a break between two samples:
    // it just means the window opened before anything could be measured.
    // Shading it puts a stray block at the left edge of an otherwise full
    // chart. The one exception is an entirely empty window, where that band
    // is the only thing that shows the window was collected at all.
    if (first === 0 && !allMissing) {
      first = -1
      return
    }
    const from =
      first > 0
        ? (points[first - 1].endAt + points[first].endAt) / 2
        : points[first].endAt
    const to =
      last < points.length - 1
        ? (points[last].endAt + points[last + 1].endAt) / 2
        : points[last].endAt
    if (to > from) spans.push({ from, to })
    first = -1
  }
  for (let index = 0; index < points.length; index++) {
    if (points[index].price === null) {
      if (first === -1) first = index
    } else if (first !== -1) {
      close(index - 1)
    }
  }
  if (first !== -1) close(points.length - 1)
  return spans
}

export function DeviMonSettlementTrend(props: {
  readonly points: readonly DeviMonSettlementPricePoint[]
  readonly pending: boolean
  // The weekly basis of the plotted points, which names the weekly series.
  readonly basis: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const [series, setSeries] = useState<(typeof TREND_SERIES)[number]>(
    TREND_SERIES[0]
  )
  const date = new Intl.DateTimeFormat(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
  // The weekly series is named after the basis of the points it plots.
  const seriesLabel = (option: (typeof TREND_SERIES)[number]) =>
    option.key === 'usd_per_weekly_point'
      ? weeklyPriceLabel(props.basis)
      : option.label
  const points: TrendPoint[] = props.points.map((point) => ({
    price:
      series.key === 'credit_usd_per_unit'
        ? revenuePerCreditAllowanceUSD(point.credit_usd_per_unit)
        : (point[series.key] ?? null),
    endAt: point.end_at,
    floor: 0,
    ...(series.key === 'usd_per_weekly_point' && point.weekly_merged
      ? {
          merged: true,
          mergedStartAt: point.weekly_merged_start_at ?? null,
          mergedEndAt: point.weekly_merged_end_at ?? null,
          mergedIntervals: point.weekly_merged_intervals ?? 0,
          mergedRevenue: point.weekly_merged_revenue_usd ?? null,
          mergedPoints: point.weekly_merged_used_points ?? null,
        }
      : {}),
  }))
  const hasValues = points.some((point) => point.price !== null)
  const hasMerged = points.some((point) => point.merged)
  // A missing sample stays missing: the line breaks and the span is shaded,
  // never plotted as zero.
  const spans = missingSpans(points)
  const formatValue =
    series.key === 'usd_per_weekly_point'
      ? formatWeeklyUnitPrice
      : formatUnitPrice

  return (
    <figure className='bg-card min-w-0 space-y-3 rounded-xl border p-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>{t('Trend')}</h3>
        <div
          role='group'
          aria-label={t('Trend')}
          className='flex flex-wrap gap-1'
        >
          {TREND_SERIES.map((option) => (
            <Button
              key={option.key}
              size='sm'
              variant={series.key === option.key ? 'secondary' : 'ghost'}
              aria-pressed={series.key === option.key}
              onClick={() => setSeries(option)}
            >
              {t(seriesLabel(option))}
            </Button>
          ))}
        </div>
      </div>
      {props.pending && <Skeleton className='h-52 w-full' />}
      {!props.pending &&
        (points.length === 0 ? (
          <figcaption className='text-muted-foreground bg-muted/40 rounded-lg py-6 text-center text-sm'>
            {t('No collection interval in this window.')}
          </figcaption>
        ) : (
          <>
            {!hasValues && (
              <p className='text-muted-foreground text-xs'>
                {t(series.empty)}
              </p>
            )}
            <div className='h-52 w-full min-w-0'>
              <ResponsiveContainer width='100%' height='100%'>
                <LineChart
                  data={points}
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
                    tickFormatter={(value: number) => date.format(value * 1000)}
                    tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                    minTickGap={24}
                    tickLine={false}
                    axisLine={false}
                  />
                  <YAxis
                    tick={
                      hasValues
                        ? { fontSize: 11, fill: 'var(--muted-foreground)' }
                        : false
                    }
                    width={70}
                    tickLine={false}
                    axisLine={false}
                    tickFormatter={(value: number) =>
                      formatValue(value, locale, '-')
                    }
                  />
                  {spans.map((span) => (
                    <ReferenceArea
                      key={`${span.from}-${span.to}`}
                      x1={span.from}
                      x2={span.to}
                      // The band has to read on both themes: the muted
                      // surface is the card colour in dark mode, so the tint
                      // comes from the foreground at low opacity instead.
                      fill='var(--muted-foreground)'
                      fillOpacity={0.12}
                      stroke='var(--muted-foreground)'
                      strokeOpacity={0.35}
                      strokeDasharray='3 4'
                    />
                  ))}
                  <Tooltip
                    formatter={(value) =>
                      formatValue(
                        typeof value === 'number' ? value : null,
                        locale,
                        t('Pending estimate')
                      )
                    }
                    labelFormatter={(_label, payload) => {
                      const entry = payload[0]?.payload as
                        | TrendPoint
                        | undefined
                      if (!entry) return ''
                      if (
                        entry.merged &&
                        entry.mergedStartAt != null &&
                        entry.mergedIntervals
                      ) {
                        return `${t('Interval ending {{at}}', {
                          at: formatUnixSeconds(entry.endAt),
                        })} · ${t(
                          'Merged over {{count}} intervals ({{range}}): {{revenue}} ÷ {{points}} points.',
                          {
                            count: entry.mergedIntervals,
                            range: formatIntervalRange(
                              entry.mergedStartAt,
                              entry.mergedEndAt ?? entry.endAt
                            ),
                            revenue: formatUSD(
                              entry.mergedRevenue,
                              locale,
                              '-'
                            ),
                            points: formatAmount(
                              entry.mergedPoints,
                              locale,
                              '-'
                            ),
                          }
                        )}`
                      }
                      return t('Interval ending {{at}}', {
                        at: formatUnixSeconds(entry.endAt),
                      })
                    }}
                  />
                  <Line
                    type='linear'
                    dataKey='price'
                    name={t(seriesLabel(series))}
                    stroke='var(--chart-1)'
                    strokeWidth={2}
                    connectNulls={false}
                    dot={(dotProps) => {
                      const { cx, cy, payload } = dotProps as {
                        cx?: number
                        cy?: number
                        payload?: TrendPoint
                      }
                      if (
                        payload?.price === null ||
                        typeof cx !== 'number' ||
                        typeof cy !== 'number'
                      ) {
                        return <g key={`empty-${payload?.endAt ?? 'dot'}`} />
                      }
                      const baseRadius = points.length > 48 ? 2 : 3
                      return (
                        <circle
                          key={`dot-${payload?.endAt ?? cx}`}
                          className='recharts-dot recharts-line-dot'
                          data-merged={payload?.merged ? 'true' : undefined}
                          cx={cx}
                          cy={cy}
                          r={payload?.merged ? baseRadius + 1 : baseRadius}
                          fill='var(--background)'
                          stroke='var(--chart-1)'
                          strokeWidth={2}
                          strokeDasharray={payload?.merged ? '2 2' : undefined}
                        />
                      )
                    }}
                    isAnimationActive={false}
                  />
                  {/*
                    Recharts builds the y axis from the plotted values, and it
                    drops every ReferenceArea while that axis has no scale.
                    A window with no sample at all is exactly the case the
                    shaded spans exist for, so an invisible flat line keeps the
                    axis alive. It draws nothing: no stroke, no dot, no tooltip
                    row, and the axis ticks stay off.
                  */}
                  {!hasValues && (
                    <Line
                      type='linear'
                      dataKey='floor'
                      stroke='none'
                      dot={false}
                      activeDot={false}
                      legendType='none'
                      tooltipType='none'
                      isAnimationActive={false}
                    />
                  )}
                </LineChart>
              </ResponsiveContainer>
            </div>
            <figcaption className='text-muted-foreground space-y-1 text-xs'>
              <p>
                {t(
                  'Each point is one collection interval. Gaps are missing samples, not zero.'
                )}
              </p>
              {spans.length > 0 && (
                <p>
                  {t(
                    'Shaded spans mark intervals with no sample: nothing was consumed, or nothing could be computed.'
                  )}
                </p>
              )}
              {hasMerged && (
                <p>
                  {t(
                    'Dashed points mark multi-interval merged averages (for newly paired accounts that spanned multiple collections).'
                  )}
                </p>
              )}
            </figcaption>
          </>
        ))}
    </figure>
  )
}
