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
  formatUnitPrice,
  formatUnixSeconds,
  revenuePerCreditAllowanceUSD,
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

export function DeviMonSettlementTrend(props: {
  readonly points: readonly DeviMonSettlementPricePoint[]
  readonly pending: boolean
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
  const points = props.points.map((point) => ({
    price:
      series.key === 'credit_usd_per_unit'
        ? revenuePerCreditAllowanceUSD(point.credit_usd_per_unit)
        : (point[series.key] ?? null),
    endAt: point.end_at,
  }))
  const hasValues = points.some((point) => point.price !== null)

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
              {t(option.label)}
            </Button>
          ))}
        </div>
      </div>
      {props.pending && <Skeleton className='h-52 w-full' />}
      {!props.pending &&
        (hasValues ? (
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
                  tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
                  width={70}
                  tickLine={false}
                  axisLine={false}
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
                    const endAt = payload[0]?.payload?.endAt as
                      | number
                      | undefined
                    if (endAt === undefined) return ''
                    return t('Interval ending {{at}}', {
                      at: formatUnixSeconds(endAt),
                    })
                  }}
                />
                <Line
                  type='linear'
                  dataKey='price'
                  name={t(series.label)}
                  stroke='var(--chart-1)'
                  strokeWidth={2}
                  connectNulls={false}
                  dot={{ r: points.length > 48 ? 2 : 3 }}
                  isAnimationActive={false}
                />
              </LineChart>
            </ResponsiveContainer>
          </div>
        ) : (
          <figcaption className='text-muted-foreground bg-muted/40 rounded-lg py-6 text-center text-sm'>
            {points.length === 0
              ? t('No collection interval in this window.')
              : t(series.empty)}
          </figcaption>
        ))}
      {!props.pending && hasValues && (
        <figcaption className='text-muted-foreground text-xs'>
          {t(
            'Each point is one collection interval. Gaps are missing samples, not zero.'
          )}
        </figcaption>
      )}
    </figure>
  )
}
