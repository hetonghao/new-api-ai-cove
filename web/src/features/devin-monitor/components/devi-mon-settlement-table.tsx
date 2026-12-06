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
import {
  formatAmount,
  formatIntervalRange,
  formatUnitPrice,
  formatUSD,
  issueText,
  observedPrice,
} from './devi-mon-settlement-format'

const STATUS_KEYS: Record<DeviMonSettlement['status'], string> = {
  baseline: 'Baseline only',
  complete: 'Complete',
  partial: 'Partial coverage',
  unavailable: 'Unavailable',
}
export function DeviMonSettlementTable(props: {
  readonly rows: readonly DeviMonSettlement[]
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const noData = t('No data') ?? ''
  const pending = t('Pending estimate') ?? ''
  // The paired revenue only earns a second line when it differs from the bill,
  // so the column stays as wide as before.
  const pairedText = (row: DeviMonSettlement): string | null => {
    const paired = row.paired_revenue_usd
    if (paired === undefined || paired === null) return null
    if (paired === row.revenue_usd) return null
    return `${t('Paired')} ${formatUSD(paired, locale, noData)}`
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t('Interval')}</TableHead>
          <TableHead>{t('Status')}</TableHead>
          <TableHead className='text-right'>{t('Channel 37 revenue')}</TableHead>
          <TableHead className='text-right'>{t('Weekly points')}</TableHead>
          <TableHead className='text-right'>{t('Credit used')}</TableHead>
          <TableHead className='text-right'>
            {t('USD per weekly point (estimate)')}
          </TableHead>
          <TableHead className='text-right'>{t('Weekly accounts')}</TableHead>
          <TableHead className='text-right'>{t('Credit accounts')}</TableHead>
          <TableHead>{t('Notes')}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {props.rows.map((row) => (
          <TableRow key={row.task_id}>
            <TableCell className='whitespace-nowrap'>
              {formatIntervalRange(row.start_at, row.end_at)}
            </TableCell>
            <TableCell>{t(STATUS_KEYS[row.status])}</TableCell>
            <TableCell className='text-right'>
              <div>{formatUSD(row.revenue_usd, locale, noData)}</div>
              {pairedText(row) && (
                <div className='text-muted-foreground text-xs'>
                  {pairedText(row)}
                </div>
              )}
            </TableCell>
            <TableCell className='text-right'>
              {formatAmount(row.weekly_used_points, locale, noData)}
            </TableCell>
            <TableCell className='text-right'>
              {formatAmount(row.credit_used, locale, noData)}
            </TableCell>
            <TableCell className='text-right'>
              {formatUnitPrice(
                observedPrice(row.weekly_price_source, row.usd_per_weekly_point),
                locale,
                pending
              )}
            </TableCell>
            <TableCell className='text-right'>
              {`${row.weekly_comparable_accounts} / ${row.eligible_accounts}`}
            </TableCell>
            <TableCell className='text-right'>
              {`${row.credit_comparable_accounts} / ${row.eligible_accounts}`}
            </TableCell>
            <TableCell className='min-w-40 text-xs'>
              {row.issues.length > 0
                ? row.issues.map((issue) => t(issueText(issue))).join(' ')
                : '—'}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
