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

import { useTranslation } from 'react-i18next'

import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'

import type { DeviMonSettlement } from '../types'
import { DeviMonCreditAmount } from './devi-mon-credit-amount'
import {
  creditAllowanceUSD,
  formatAmount,
  formatIntervalRange,
  formatUnitPrice,
  formatUSD,
  formatWeeklyUnitPrice,
  isEquivalentWeeklyBasis,
  observedPrice,
  revenuePerCreditAllowanceUSD,
  weeklyPointsLabel,
  weeklyPriceLabel,
} from './devi-mon-settlement-format'

const DISPLAY_ISSUES: Record<string, string> = {
  collection_no_readings: 'This collection returned no account readings.',
  previous_collection_no_readings:
    'The previous collection returned no account readings.',
  collection_failed: 'This collection failed.',
  revenue_unavailable:
    'Channel 37 revenue could not be read for this interval.',
  billing_attribution_incomplete:
    'Channel 37 billing could not be verified for the measured accounts.',
  attribution_pool_unverified:
    'The pool of unpaired Devin accounts changed during this interval.',
  revenue_observation_window_unverified:
    'Billing falls outside the observed account window, so the price is pending while the bill and usage stay visible.',
  weekly_card_reset: 'A reset card was used.',
  weekly_window_rolled_over:
    'Weekly allowance renewed. The previous window’s remaining points are counted as used.',
  credit_balance_increased:
    'The credit balance increased inside this interval.',
  mixed_resource_use:
    'Both weekly points and credit were used, so no single price applies.',
  weekly_tier_unverified:
    'An account’s subscription tier was unknown or changed, so its weekly points are left out.',
}
export function DeviMonSettlementTable(props: {
  readonly rows: readonly DeviMonSettlement[]
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const noData = t('No data') ?? ''
  const pending = t('Pending estimate') ?? ''
  // The newest record sets the wording; an older basis is marked per row.
  const basis = props.rows[0]?.weekly_basis
  return (
    <div
      role='region'
      aria-label={t('Per-interval records')}
      tabIndex={0}
      className='max-w-full overflow-x-auto rounded-lg border'
    >
      <Table withContainer={false}>
        <TableHeader>
          <TableRow>
            <TableHead scope='col'>{t('Interval')}</TableHead>
            <TableHead scope='col' className='text-right'>
              {t('Billed log net')}
            </TableHead>
            <TableHead scope='col' className='text-right'>
              {t(weeklyPointsLabel(basis))}
            </TableHead>
            <TableHead scope='col' className='text-right'>
              {t('Credit usage')}
            </TableHead>
            <TableHead scope='col' className='text-right'>
              {t(weeklyPriceLabel(basis))}
            </TableHead>
            <TableHead scope='col' className='text-right'>
              {t('Revenue per $1 of Credit allowance')}
            </TableHead>
            <TableHead scope='col'>{t('Notes')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.rows.map((row) => (
            <TableRow key={row.task_id}>
              <TableCell className='whitespace-nowrap'>
                {formatIntervalRange(row.start_at, row.end_at)}
              </TableCell>
              <TableCell className='text-right'>
                {formatUSD(row.revenue_usd, locale, noData)}
              </TableCell>
              <TableCell className='text-right'>
                {formatAmount(row.weekly_used_points, locale, noData)}
              </TableCell>
              <TableCell className='text-right'>
                <DeviMonCreditAmount
                  value={row.credit_used}
                  locale={locale}
                  missing={noData}
                  showUnit={false}
                  usdFractionDigits={4}
                />
              </TableCell>
              <TableCell className='text-right'>
                {formatWeeklyUnitPrice(
                  observedPrice(
                    row.weekly_price_source,
                    row.usd_per_weekly_point
                  ),
                  locale,
                  pending
                )}
                {row.weekly_estimate && (
                  <div
                    data-table-text='secondary'
                    className='text-muted-foreground'
                  >
                    {formatUSD(
                      row.weekly_estimate.revenue_usd,
                      locale,
                      noData,
                      6
                    )}{' '}
                    / {formatAmount(row.weekly_estimate.used, locale, noData)}
                  </div>
                )}
              </TableCell>
              <TableCell className='text-right'>
                {formatUnitPrice(
                  revenuePerCreditAllowanceUSD(
                    observedPrice(
                      row.credit_price_source,
                      row.credit_usd_per_unit
                    )
                  ),
                  locale,
                  pending
                )}
                {row.credit_estimate && (
                  <div
                    data-table-text='secondary'
                    className='text-muted-foreground'
                  >
                    {formatUSD(
                      row.credit_estimate.revenue_usd,
                      locale,
                      noData,
                      6
                    )}{' '}
                    /{' '}
                    {formatUSD(
                      creditAllowanceUSD(row.credit_estimate.used),
                      locale,
                      noData,
                      6
                    )}
                  </div>
                )}
              </TableCell>
              <TableCell className='min-w-32 whitespace-normal'>
                <span
                  data-table-text='secondary'
                  className='text-muted-foreground'
                >
                  {row.status === 'baseline'
                    ? t('Baseline only')
                    : [
                        ...new Set(
                          row.issues
                            .filter((issue) =>
                              Object.hasOwn(DISPLAY_ISSUES, issue)
                            )
                            .map((issue) => t(DISPLAY_ISSUES[issue]))
                        ),
                        ...(isEquivalentWeeklyBasis(row.weekly_basis)
                          ? []
                          : [
                              t(
                                'Legacy basis: weekly points are not weighted by tier.'
                              ),
                            ]),
                      ].join(' ') || '—'}
                </span>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
