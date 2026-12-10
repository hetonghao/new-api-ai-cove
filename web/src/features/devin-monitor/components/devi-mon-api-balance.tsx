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

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber, formatTimestampToDate } from '@/lib/format'

import type { DeviMonAPIBalance } from '../types'
import { formatUSD } from './devi-mon-settlement-format'

// The gateway sends one of these keys; each maps to a locale entry.
const CATEGORY_LABELS: Record<string, string> = {
  cache_writes: 'Cache writes',
  cached_input: 'Cached input',
  output: 'Output',
  input: 'Input',
  other: 'Other',
}

function SpendList(props: {
  readonly title: string
  readonly rows: ReadonlyArray<{ key: string; label: string; value: string }>
}) {
  return (
    <div>
      <p className='text-muted-foreground mb-1'>{props.title}</p>
      <dl className='max-h-32 space-y-0.5 overflow-y-auto tabular-nums'>
        {props.rows.map((row) => (
          <div key={row.key} className='flex justify-between gap-x-3'>
            <dt className='text-muted-foreground min-w-0 truncate'>{row.label}</dt>
            <dd className='shrink-0'>{row.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

// The balance sits inside the Credits value so it adds no row of its own; the
// hover panel carries the cycle window and the spend breakdown.
export function DeviMonAPIBalanceValue(props: {
  readonly balance: DeviMonAPIBalance
  readonly email: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const balance = props.balance
  // These are OpenAI-billed USD, not system quota, so `@/lib/currency` would
  // convert them into the admin's display currency and misstate the balance.
  // The panel's own USD formatter keeps the real amount and the UI locale.
  const usd = (value: number) => formatUSD(value, locale ?? 'en', '')
  const share = (value: number) =>
    new Intl.NumberFormat(locale, {
      style: 'percent',
      maximumFractionDigits: 0,
    }).format(balance.spent_usd > 0 ? value / balance.spent_usd : 0)
  const daily = (balance.daily ?? []).map((day) => ({
    key: day.date,
    label: day.date,
    value: usd(day.amount_usd),
  }))
  const composition = (balance.composition ?? []).map((entry) => ({
    key: entry.category,
    label: t(CATEGORY_LABELS[entry.category] ?? 'Other'),
    value: `${usd(entry.amount_usd)} · ${share(entry.amount_usd)}`,
  }))
  const models = balance.models ?? []
  return (
    <QuotaDetailsPopover
      openOnHover
      side='top'
      collisionAvoidance={{ align: 'shift', fallbackAxisSide: 'none' }}
      title={t('OpenAI API balance')}
      triggerLabel={`${t('OpenAI API balance')} · ${props.email}`}
      summary={
        <div className='space-y-2 text-xs'>
          <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 tabular-nums'>
            <dt className='text-muted-foreground'>{t('Cycle credit')}</dt>
            <dd className='text-right'>{usd(balance.limit_usd)}</dd>
            <dt className='text-muted-foreground'>{t('Spent this cycle')}</dt>
            <dd className='text-right'>{usd(balance.spent_usd)}</dd>
            <dt className='text-muted-foreground'>{t('Remaining')}</dt>
            <dd className='text-right font-medium'>
              {usd(balance.remaining_usd)}
            </dd>
          </dl>
          <p className='text-muted-foreground'>
            {t('From {{start}} to {{end}}', {
              start: formatTimestampToDate(balance.cycle_start_at),
              end: formatTimestampToDate(balance.cycle_end_at),
            })}
          </p>
          {(balance.unattributed_usd ?? 0) > 0 && (
            <p className='text-muted-foreground'>
              {t(
                'Not counted: {{amount}} on the cycle boundary days could not be split by hourly usage.',
                { amount: usd(balance.unattributed_usd ?? 0) }
              )}
            </p>
          )}
          {daily.length > 0 && <SpendList title={t('Daily spend')} rows={daily} />}
          {composition.length > 0 && (
            <SpendList title={t('Spend by category')} rows={composition} />
          )}
          {models.length > 0 && (
            <div>
              <p className='text-muted-foreground mb-1'>{t('Usage by model')}</p>
              <ul className='max-h-40 space-y-1 overflow-y-auto tabular-nums'>
                {models.map((model) => (
                  <li key={model.model}>
                    <div className='flex justify-between gap-x-3'>
                      <span className='min-w-0 truncate'>{model.model}</span>
                      <span className='text-muted-foreground shrink-0'>
                        {t('Requests')} {formatNumber(model.requests, locale)}
                      </span>
                    </div>
                    <p className='text-muted-foreground'>
                      {t('Input tokens')}{' '}
                      {formatCompactNumber(model.input_tokens, locale)} ·{' '}
                      {t('Cached tokens')}{' '}
                      {formatCompactNumber(model.cached_tokens, locale)} ·{' '}
                      {t('Output tokens')}{' '}
                      {formatCompactNumber(model.output_tokens, locale)}
                    </p>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      }
      details={[]}
      description={
        <>
          <span className='block'>
            {t(
              'Costs are billed per UTC day; the days the cycle starts or ends in are split by hourly usage.'
            )}
          </span>
          <span className='block tabular-nums'>
            {t('Last updated: {{time}}', {
              time: formatTimestampToDate(balance.observed_at_ms, 'milliseconds'),
            })}
          </span>
        </>
      }
      className='inline-block w-auto align-baseline'
      // border-0: the button's transparent 1px border would add 2px to the
      // Credits row, which must stay the height of a plain text line.
      triggerClassName='h-auto w-auto border-0 px-0 py-0 text-xs leading-relaxed font-normal text-muted-foreground hover:text-foreground'
      contentClassName='w-80 max-w-[min(var(--available-width),calc(100vw-2rem))]'
    >
      <span className='whitespace-nowrap tabular-nums'>
        {t('API')} {usd(balance.remaining_usd)}
      </span>
    </QuotaDetailsPopover>
  )
}
