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

import type { DeviMonSettlementPricePoint } from '../types'
import { formatUnitPrice, formatUnixSeconds } from './devi-mon-settlement-format'

type TrendPoint = {
  readonly label: string
  readonly price: number | null
  readonly endAt: number
}

// The summary trend covers the whole selected window, so the history page it
// sits beside never changes this line. A missing sample stays null so the
// line breaks instead of dropping to zero.
function toTrendPoints(
  points: readonly DeviMonSettlementPricePoint[],
  locale: string
): readonly TrendPoint[] {
  return points.map((point) => ({
    label: new Intl.DateTimeFormat(locale, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
    }).format(new Date(point.end_at * 1000)),
    price: point.usd_per_weekly_point,
    endAt: point.end_at,
  }))
}

export function DeviMonSettlementTrend(props: {
  readonly points: readonly DeviMonSettlementPricePoint[]
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const points = toTrendPoints(props.points, locale)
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
                const endAt = payload[0]?.payload?.endAt as number | undefined
                if (endAt === undefined) return ''
                return t('Interval ending {{at}}', {
                  at: formatUnixSeconds(endAt),
                })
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
    </div>
  )
}
