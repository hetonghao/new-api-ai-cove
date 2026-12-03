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

import { ChartNoAxesColumn } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { unixSecondsToIso } from '@/lib/format'

import type { DeviMonAccount } from '../types'

export function DeviMonWeeklyQuota(props: {
  readonly accounts: readonly DeviMonAccount[]
  readonly now: number
}) {
  const { t } = useTranslation()
  const title = t('Overall weekly allowance')
  let totalUsed = 0
  let count = 0
  let nextReset:
    | { readonly seconds: number; readonly email: string }
    | undefined

  for (const account of props.accounts) {
    if (account.used_percent !== null) {
      totalUsed += Math.min(account.used_percent, 100)
      count += 1
    }
    const resetAt = account.reset_at
    if (resetAt === null || resetAt * 1000 <= props.now) continue
    if (!nextReset || resetAt < nextReset.seconds) {
      nextReset = { seconds: resetAt, email: account.email }
    }
  }

  return (
    <QuotaDetailsPopover
      openOnHover
      title={title}
      triggerLabel={title}
      details={[]}
      className='w-auto shrink-0'
      triggerClassName='text-muted-foreground hover:text-foreground hover:bg-muted aria-expanded:bg-muted relative size-6 justify-center rounded-md p-0 pointer-coarse:after:absolute pointer-coarse:after:-inset-2'
      contentClassName='w-84'
      summary={
        <QuotaWindow
          label={t('Account average')}
          subscriptionName={title}
          now={props.now}
          resetAccount={nextReset?.email}
          window={{
            status: 'ok',
            used_percent: count > 0 ? totalUsed / count : null,
            resets_at: unixSecondsToIso(nextReset?.seconds),
          }}
        />
      }
    >
      <ChartNoAxesColumn className='size-3.5' aria-hidden='true' />
    </QuotaDetailsPopover>
  )
}
