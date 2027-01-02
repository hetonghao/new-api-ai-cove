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
import type { z } from 'zod'

import { StatusBadge } from '@/components/status-badge'
import { DeviMonPlanTierBadge } from '@/features/devin-monitor/components/devi-mon-plan-tier'
import { formatUSD } from '@/features/devin-monitor/components/devi-mon-settlement-format'
import type { deviMonChannelKeySchema } from '@/features/devin-monitor/types'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import dayjs from '@/lib/dayjs'

import type { KeyStatus } from '../../types'

export function KeyUsageCell(props: {
  item: KeyStatus
  visible: boolean
  account?: z.infer<typeof deviMonChannelKeySchema>
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (!props.visible) return <span>••••</span>
  const account = props.account
  const limit = account?.limit_usd
  const spent = account?.spent_usd
  const usd = (value: number) =>
    formatUSD(value, locale ?? 'en', undefined, 0)
  const whole = new Intl.NumberFormat(locale ?? 'en', {
    maximumFractionDigits: 0,
  })
  const planType = account?.plan_type?.trim()
  if (limit != null && limit > 0 && spent != null) {
    return (
      <div className='max-w-72 min-w-40 whitespace-normal tabular-nums'>
        <QuotaWindow
          label={`${usd(spent)}/${whole.format(limit)}`}
          labelAccessory={
            planType ? <DeviMonPlanTierBadge planType={planType} /> : undefined
          }
          subscriptionName={props.item.policy?.name || t('OpenAI API balance')}
          hideResetMinutes
          wholePercent
          window={{
            used_percent: Math.max(0, (spent * 100) / limit),
            status: 'ok',
            resets_at: account?.renew_at
              ? new Date(account.renew_at * 1000).toISOString()
              : null,
          }}
          footer={
            account?.observed_at_ms ? (
              <span className='text-muted-foreground text-xs'>
                {t('Updated')}{' '}
                {dayjs(account.observed_at_ms).format('MM-DD HH:mm')}
              </span>
            ) : undefined
          }
        />
      </div>
    )
  }
  const value =
    spent != null
      ? usd(spent)
      : formatQuotaWithCurrency(props.item.used_quota, {
          digitsSmall: 4,
          digitsLarge: 2,
          locale,
        })
  return (
    <div className='flex flex-wrap items-center gap-1'>
      <StatusBadge
        variant='neutral'
        size='sm'
        label={value}
        showDot={false}
        copyable={false}
      />
      {planType && <DeviMonPlanTierBadge planType={planType} />}
    </div>
  )
}
