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
import { DeviMonCreditAmount } from './devi-mon-credit-amount'
import {
  creditAllowanceUSD,
  formatAmount,
  formatUnitPrice,
  formatUnixSeconds,
  formatUSD,
  formatWeeklyUnitPrice,
  observedPrice,
  revenuePerCreditAllowanceUSD,
  weeklyPointsLabel,
  weeklyPriceLabel,
  weeklyRemainingLabel,
} from './devi-mon-settlement-format'

function MetricBlock(props: {
  readonly title: string
  readonly value: ReactNode
  readonly children: ReactNode
}) {
  return (
    <section className='bg-card min-w-0 rounded-xl border p-4'>
      <h3 className='text-muted-foreground text-sm font-medium'>
        {props.title}
      </h3>
      <p className='mt-1 text-2xl font-semibold tracking-tight tabular-nums'>
        {props.value}
      </p>
      {props.children}
    </section>
  )
}

function MetricRow(props: {
  readonly label: string
  readonly value: string
  readonly note?: string
}) {
  return (
    <div className='flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5'>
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
  const pending = t('Pending estimate') ?? ''
  const noData = t('No data') ?? ''
  const unknown = t('Unknown') ?? ''
  // A stale balance is the last valid reading, so it cannot back a capacity
  // estimate even when a price sample exists.
  const staleBalance = summary.issues.includes('balance_stale')
  const weeklyPrice = observedPrice(
    summary.weekly_price_source,
    summary.usd_per_weekly_point
  )
  const creditPrice = revenuePerCreditAllowanceUSD(
    observedPrice(summary.credit_price_source, summary.credit_usd_per_unit)
  )

  const weeklyNote =
    weeklyPrice === null
      ? t('No weekly price sample in this window.')
      : t(
          'Estimated from {{count}} sample intervals: {{revenue}} over {{points}} points.',
          {
            count: summary.weekly_sample_count,
            revenue: formatUSD(
              summary.weekly_sample_revenue_usd,
              locale,
              pending,
              6
            ),
            points: formatAmount(
              summary.weekly_sample_used_points,
              locale,
              pending
            ),
          }
        )

  const creditNote =
    creditPrice === null
      ? t('No credit price sample in this window.')
      : t(
          'Estimated from {{count}} intervals: {{revenue}} ÷ {{allowance}} of Credit allowance.',
          {
            count: summary.credit_sample_count,
            revenue: formatUSD(
              summary.credit_sample_revenue_usd,
              locale,
              pending,
              6
            ),
            allowance: formatUSD(
              creditAllowanceUSD(summary.credit_sample_used),
              locale,
              pending,
              6
            ),
          }
        )

  const weeklyBalanceNote =
    summary.weekly_remaining_points !== null &&
    (summary.weekly_balance_missing_accounts ?? 0) > 0
      ? t(
          'Subtotal of {{observed}} collected accounts ({{missing}} missing).',
          {
            observed: summary.weekly_balance_observed_accounts ?? 0,
            missing: summary.weekly_balance_missing_accounts ?? 0,
          }
        )
      : undefined

  const creditBalanceNote =
    summary.credit_remaining !== null &&
    (summary.credit_balance_missing_accounts ?? 0) > 0
      ? t(
          'Subtotal of {{observed}} collected accounts ({{missing}} missing).',
          {
            observed: summary.credit_balance_observed_accounts ?? 0,
            missing: summary.credit_balance_missing_accounts ?? 0,
          }
        )
      : undefined

  return (
    <div className='space-y-2'>
      <div className='grid min-w-0 gap-3 @xl/history:grid-cols-2 @3xl/history:grid-cols-3'>
        <MetricBlock
          title={t('Channel 37 GPT billed revenue')}
          value={formatUSD(summary.revenue_usd, locale, noData)}
        >
          <p className='text-muted-foreground mt-3 text-xs'>
            {t('Channel 37 GPT usage log net of refunds, used for estimation.')}
          </p>
        </MetricBlock>
        <MetricBlock
          title={t(weeklyPointsLabel(summary.weekly_basis))}
          value={formatAmount(summary.weekly_used_points, locale, noData)}
        >
          <dl className='mt-3 space-y-1.5 text-xs'>
            <MetricRow
              label={t(weeklyPriceLabel(summary.weekly_basis))}
              value={formatWeeklyUnitPrice(weeklyPrice, locale, pending)}
              note={weeklyNote}
            />
            <MetricRow
              label={t(weeklyRemainingLabel(summary.weekly_basis))}
              value={formatAmount(
                summary.weekly_remaining_points,
                locale,
                unknown
              )}
              note={weeklyBalanceNote}
            />
            <MetricRow
              label={t('Weekly capacity (estimate)')}
              value={formatUSD(
                staleBalance ? null : summary.weekly_capacity_usd,
                locale,
                pending
              )}
            />
            {!staleBalance &&
              (summary.weekly_enabled_capacity_usd != null ||
                summary.weekly_disabled_capacity_usd != null) && (
                <>
                  <div className='text-muted-foreground flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 pl-3'>
                    <dt>{t('Enabled accounts')}</dt>
                    <dd className='min-w-0 text-right tabular-nums'>
                      {formatUSD(
                        summary.weekly_enabled_capacity_usd ?? null,
                        locale,
                        pending
                      )}
                    </dd>
                  </div>
                  <div className='text-muted-foreground flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 pl-3'>
                    <dt>{t('Disabled accounts')}</dt>
                    <dd className='min-w-0 text-right tabular-nums'>
                      {formatUSD(
                        summary.weekly_disabled_capacity_usd ?? null,
                        locale,
                        pending
                      )}
                    </dd>
                  </div>
                </>
              )}
          </dl>
        </MetricBlock>
        <MetricBlock
          title={t('Credit usage')}
          value={
            <DeviMonCreditAmount
              value={summary.credit_used}
              locale={locale}
              missing={noData}
              unitClassName='text-muted-foreground text-base font-medium'
            />
          }
        >
          <dl className='mt-3 space-y-1.5 text-xs'>
            <MetricRow
              label={t('Revenue per $1 of Credit allowance')}
              value={formatUnitPrice(creditPrice, locale, pending)}
              note={creditNote}
            />
            <div className='flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5'>
              <dt className='text-muted-foreground'>{t('Credit balance')}</dt>
              <dd className='min-w-0 text-right tabular-nums'>
                <DeviMonCreditAmount
                  value={summary.credit_remaining}
                  locale={locale}
                  missing={unknown}
                />
              </dd>
              {creditBalanceNote && (
                <dd className='text-muted-foreground w-full text-[11px] leading-relaxed'>
                  {creditBalanceNote}
                </dd>
              )}
            </div>
            <MetricRow
              label={t('Credit capacity (estimate)')}
              value={formatUSD(
                staleBalance ? null : summary.credit_capacity_usd,
                locale,
                pending
              )}
            />
          </dl>
          <p className='text-muted-foreground mt-2 text-[11px]'>
            {t('Standard Codex rates: 25 credits per $1 of allowance.')}
          </p>
        </MetricBlock>
      </div>
      {summary.balance_observed_at !== null && (
        <p className='text-muted-foreground text-xs tabular-nums'>
          {staleBalance ? t('Last valid balance at') : t('Balance sampled at')}{' '}
          {formatUnixSeconds(summary.balance_observed_at)}
        </p>
      )}
    </div>
  )
}
