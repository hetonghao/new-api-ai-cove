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

import {
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'

import type { DeviMonSettlement } from '../types'
import { formatUnitPrice, formatUnixSeconds, observedPrice } from './devi-mon-settlement-format'

type TrendPoint = {
  readonly label: string
  readonly price: number | null
  readonly row: DeviMonSettlement
}

// A missing sample stays null so the line breaks instead of dropping to zero.
function toTrendPoints(
  rows: readonly DeviMonSettlement[],
  locale: string
): readonly TrendPoint[] {
  return rows
    .filter((row) => row.start_at !== null)
    .map((row) => ({
      label: new Intl.DateTimeFormat(locale, {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
      }).format(new Date(row.end_at * 1000)),
      price: observedPrice(row.weekly_price_source, row.usd_per_weekly_point),
      row,
    }))
}

export function DeviMonSettlementTrend(props: {
  readonly rows: readonly DeviMonSettlement[]
  readonly windowStartAt: number
  readonly windowEndAt: number
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  // The history page is not window-scoped, so the trend keeps only the
  // intervals the selected range actually covers.
  const inWindow = props.rows.filter(
    (row) => row.end_at > props.windowStartAt && row.end_at <= props.windowEndAt
  )
  const points = toTrendPoints(inWindow, locale)
  const hasPrice = points.some((point) => point.price !== null)

  if (points.length === 0) {
    return (
      <p className='text-muted-foreground rounded-lg border px-3 py-6 text-center text-xs'>
        {t('No collection interval in this window.')}
      </p>
    )
  }

  return (
    <div className='min-w-0'>
      <div className='h-56 w-full min-w-0'>
        <ResponsiveContainer width='100%' height='100%'>
          <LineChart
            data={points as TrendPoint[]}
            margin={{ top: 8, right: 12, bottom: 8, left: 4 }}
          >
            <CartesianGrid strokeDasharray='3 3' className='stroke-border/50' />
            <XAxis dataKey='label' tick={{ fontSize: 11 }} minTickGap={24} />
            <YAxis
              tick={{ fontSize: 11 }}
              width={56}
              tickFormatter={(value: number) =>
                formatUnitPrice(value, locale, '-')
              }
            />
            <Tooltip
              formatter={(value) =>
                formatUnitPrice(
                  typeof value === 'number' ? value : null,
                  locale,
                  t('Pending estimate')
                )
              }
              labelFormatter={(_label, payload) => {
                const row = payload[0]?.payload?.row as
                  | DeviMonSettlement
                  | undefined
                if (!row) return ''
                return `${formatUnixSeconds(row.start_at)} → ${formatUnixSeconds(row.end_at)}`
              }}
            />
            <Line
              type='monotone'
              dataKey='price'
              name={t('USD per weekly point (estimate)')}
              stroke='var(--chart-1)'
              strokeWidth={2}
              connectNulls={false}
              dot={{ r: 3 }}
              isAnimationActive={false}
            />
          </LineChart>
        </ResponsiveContainer>
      </div>
      <p className='text-muted-foreground mt-2 text-xs leading-relaxed'>
        {hasPrice
          ? t('Each point is one collection interval. Gaps are missing samples, not zero.')
          : t('No interval in this window has a weekly price sample.')}
      </p>
      {inWindow.length < props.rows.length && (
        <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
          {t('{{shown}} of {{total}} records on this page fall inside the selected range.', {
            shown: inWindow.length,
            total: props.rows.length,
          })}
        </p>
      )}
    </div>
  )
}
