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
import { unixSecondsToIso } from '@/lib/format'

import { RenewalDate } from './devi-mon-renewal-date'

// The row keeps showing the ChatGPT renewal date; the hover adds the cycle
// start and the Devin plan end so both subscriptions can be compared.
export function DeviMonSubscriptionDates(props: {
  readonly email: string
  readonly renewAt: string
  readonly renewStart?: string
  readonly renewSource: string
  readonly devinPlanEndsAt?: number
  readonly now: number
}) {
  const { t } = useTranslation()
  return (
    <QuotaDetailsPopover
      openOnHover
      side='top'
      collisionAvoidance={{ align: 'shift', fallbackAxisSide: 'none' }}
      title={t('Subscription dates')}
      triggerLabel={`${t('Subscription dates')} · ${props.email}`}
      details={[
        {
          label: t('ChatGPT cycle starts'),
          value: (
            <RenewalDate value={props.renewStart ?? null} now={props.now} />
          ),
        },
        {
          label: t('ChatGPT cycle renews'),
          value: <RenewalDate value={props.renewAt} now={props.now} />,
        },
        {
          label: t('Devin plan ends'),
          value: (
            <RenewalDate
              value={unixSecondsToIso(props.devinPlanEndsAt)}
              now={props.now}
            />
          ),
        },
      ]}
      className='inline-block w-auto align-baseline'
      // border-0: the button's transparent 1px border would add 2px to the
      // renewal row, which must stay the height of a plain text line.
      triggerClassName='h-auto w-auto gap-1 border-0 px-0 py-0 text-xs leading-relaxed font-normal'
    >
      <RenewalDate value={props.renewAt} now={props.now} />
      {props.renewAt && props.renewSource === 'id_token' && (
        <span className='text-muted-foreground'>{t('(sign-in snapshot)')}</span>
      )}
    </QuotaDetailsPopover>
  )
}
