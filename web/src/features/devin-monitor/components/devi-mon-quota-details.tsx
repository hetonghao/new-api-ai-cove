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
import DevinIcon from '@lobehub/icons/es/Devin/components/Mono'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { formatTimestampToDate, unixSecondsToIso } from '@/lib/format'

import type { DevinQuota } from '../types'
import { RenewalDate } from './devi-mon-renewal-date'

export function DevinQuotaDetails(props: {
  readonly email: string
  readonly now: number
  readonly quota?: DevinQuota | null
  readonly linked: boolean
}) {
  const { t } = useTranslation()
  const quota = props.linked ? props.quota : null
  const title = t('Devin quota')
  const triggerLabel = `${title} · ${props.email}`
  const windows = quota
    ? [
        {
          label: t('Daily allowance'),
          remaining: quota.daily_remaining,
          resetAt: quota.daily_reset_at,
        },
        {
          label: t('Weekly allowance'),
          remaining: quota.weekly_remaining,
          resetAt: quota.weekly_reset_at,
        },
      ]
    : []
  let note = ''
  if (!props.linked) note = t('No Devin account')
  else if (quota?.refresh_failed) note = t('Devin quota could not be refreshed')
  else if (!quota) note = t('Not fetched yet')
  const observed = quota?.observed_at_ms
  return (
    <QuotaDetailsPopover
      openOnHover
      side='right'
      collisionAvoidance={{ align: 'shift', fallbackAxisSide: 'none' }}
      title={title}
      triggerLabel={triggerLabel}
      summary={windows.map(({ label, remaining, resetAt }) => (
        <QuotaWindow
          key={label}
          label={label}
          subscriptionName={triggerLabel}
          now={props.now}
          window={{
            status: 'ok',
            used_percent: remaining === null ? null : 100 - remaining,
            resets_at: unixSecondsToIso(resetAt),
          }}
        />
      ))}
      details={
        quota
          ? [
              {
                label: t('Subscription renews'),
                value: (
                  <RenewalDate
                    value={unixSecondsToIso(quota.plan_ends_at)}
                    now={props.now}
                  />
                ),
              },
            ]
          : []
      }
      className='w-auto shrink-0'
      triggerClassName='text-muted-foreground hover:text-foreground hover:bg-muted aria-expanded:bg-muted relative size-6 justify-center rounded-md p-0 pointer-coarse:after:absolute pointer-coarse:after:-inset-2'
      description={
        note || observed ? (
          <>
            {note && <span className='block'>{note}</span>}
            {observed && (
              <span className='block tabular-nums'>
                {t('Last updated: {{time}}', {
                  time: formatTimestampToDate(observed, 'milliseconds'),
                })}
              </span>
            )}
          </>
        ) : undefined
      }
    >
      <DevinIcon aria-hidden='true' className='size-3.5' />
    </QuotaDetailsPopover>
  )
}
