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

import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'

import type { DeviMonSettlementSummary } from '../types'
import {
  formatAmount,
  formatUnitPrice,
  formatUnixSeconds,
  formatUSD,
  issueText,
  observedPrice,
} from './devi-mon-settlement-format'

function MetricBlock(props: {
  readonly title: string
  readonly children: ReactNode
}) {
  return (
    <section className='bg-card min-w-0 rounded-lg border p-3'>
      <h3 className='text-sm font-medium'>{props.title}</h3>
      <dl className='mt-2 space-y-1.5 text-xs'>{props.children}</dl>
    </section>
  )
}

function MetricRow(props: {
  readonly label: string
  readonly value: string
  readonly note?: string
}) {
  return (
    <div className='flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5'>
      <dt className='text-muted-foreground'>{props.label}</dt>
      <dd className='min-w-0 text-right tabular-nums'>{props.value}</dd>
      {props.note && (
        <dd className='text-muted-foreground w-full text-[11px] leading-relaxed'>
          {props.note}
        </dd>
      )}
    </div>
  )
}

export function DeviMonSettlementMetrics(props: {
  readonly summary: DeviMonSettlementSummary
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const summary = props.summary
  const latest = summary.latest
  const pending = t('Pending estimate') ?? ''
  const noData = t('No data') ?? ''
  const unknown = t('Unknown') ?? ''
  const windowSeconds = summary.window_end_at - summary.window_start_at
  // A stale balance is the last valid reading, so it cannot back a capacity
  // estimate even when a price sample exists.
  const staleBalance = summary.issues.includes('balance_stale')
  const weeklyPrice = observedPrice(
    summary.weekly_price_source,
    summary.usd_per_weekly_point
  )
  const creditPrice = observedPrice(
    summary.credit_price_source,
    summary.credit_usd_per_unit
  )

  // The ledger figure is a usage log net of refunds, used for estimation only,
  // so the wording must not read as confirmed cash.
  const ledgerNote = t(
    'Channel 37 usage log net of refunds, used for estimation.'
  )

  let revenueNote: string | undefined
  if (summary.revenue_interval_count === 0) {
    revenueNote = t('No billed revenue interval in this window.')
  } else if (summary.revenue_covered_seconds < windowSeconds) {
    revenueNote = t('Billed revenue covers part of the window only.', {
      covered: formatAmount(summary.revenue_covered_seconds / 3600, locale, '0'),
      total: formatAmount(windowSeconds / 3600, locale, '0'),
    })
  }

  const weeklyNote =
    weeklyPrice === null
      ? t('No weekly price sample in this window.')
      : t('Estimated from {{count}} sample intervals: {{revenue}} over {{points}} points.', {
          count: summary.weekly_sample_count,
          revenue: formatUSD(summary.weekly_sample_revenue_usd, locale, pending),
          points: formatAmount(
            summary.weekly_sample_used_points,
            locale,
            pending
          ),
        })

  const creditNote =
    creditPrice === null
      ? t('No credit price sample in this window.')
      : t('Estimated from {{count}} sample intervals: {{revenue}} over {{used}} credit.', {
          count: summary.credit_sample_count,
          revenue: formatUSD(summary.credit_sample_revenue_usd, locale, pending),
          used: formatAmount(summary.credit_sample_used, locale, pending),
        })

  return (
    <div className='grid min-w-0 gap-3 @2xl/history:grid-cols-2 @5xl/history:grid-cols-3'>
      <MetricBlock title={t('Channel 37 billed revenue')}>
        <MetricRow
          label={t('Billed log net')}
          value={formatUSD(summary.revenue_usd, locale, noData)}
          note={ledgerNote}
        />
        <MetricRow
          label={t('Intervals with revenue')}
          value={`${summary.revenue_interval_count} / ${summary.interval_count}`}
          note={revenueNote}
        />
      </MetricBlock>

      <MetricBlock title={t('Weekly allowance efficiency')}>
        <MetricRow
          label={t('Observed weekly points used')}
          value={formatAmount(summary.weekly_used_points, locale, noData)}
          note={t('Sum across comparable accounts in this window.')}
        />
        <MetricRow
          label={t('USD per weekly point (estimate)')}
          value={formatUnitPrice(weeklyPrice, locale, pending)}
          note={weeklyNote}
        />
      </MetricBlock>

      <MetricBlock title={t('Credit usage')}>
        <MetricRow
          label={t('Observed credit used')}
          value={formatAmount(summary.credit_used, locale, noData)}
          note={t('Net balance difference, not a per-request ledger.')}
        />
        <MetricRow
          label={t('USD per credit (estimate)')}
          value={formatUnitPrice(creditPrice, locale, pending)}
          note={creditNote}
        />
      </MetricBlock>

      <MetricBlock title={t('Current capacity')}>
        <MetricRow
          label={t('Weekly remaining points')}
          value={formatAmount(summary.weekly_remaining_points, locale, unknown)}
        />
        <MetricRow
          label={t('Weekly capacity (estimate)')}
          value={formatUSD(
            staleBalance ? null : summary.weekly_capacity_usd,
            locale,
            pending
          )}
        />
        <MetricRow
          label={t('Credit remaining')}
          value={formatAmount(summary.credit_remaining, locale, unknown)}
        />
        <MetricRow
          label={t('Credit capacity (estimate)')}
          value={formatUSD(
            staleBalance ? null : summary.credit_capacity_usd,
            locale,
            pending
          )}
          note={t('The two estimates are not added together.')}
        />
        <MetricRow
          label={staleBalance ? t('Last valid balance at') : t('Balance sampled at')}
          value={
            summary.balance_observed_at
              ? formatUnixSeconds(summary.balance_observed_at)
              : unknown
          }
          note={
            staleBalance
              ? t(
                  'The latest collection has no readings, so the balance below is the last valid one.'
                )
              : undefined
          }
        />
      </MetricBlock>

      <MetricBlock title={t('Data quality')}>
        <MetricRow
          label={t('Valuatable intervals')}
          value={`${summary.valuatable_interval_count} / ${summary.interval_count}`}
        />
        <MetricRow
          label={t('Latest comparable accounts (weekly)')}
          value={
            latest
              ? `${latest.weekly_comparable_accounts} / ${latest.eligible_accounts}`
              : noData
          }
        />
        <MetricRow
          label={t('Latest comparable accounts (credit)')}
          value={
            latest
              ? `${latest.credit_comparable_accounts} / ${latest.eligible_accounts}`
              : noData
          }
        />
        {summary.issues.length > 0 && (
          <div className='text-muted-foreground space-y-0.5 text-[11px] leading-relaxed'>
            {summary.issues.map((issue) => (
              <p key={issue}>{t(issueText(issue))}</p>
            ))}
          </div>
        )}
      </MetricBlock>
    </div>
  )
}
