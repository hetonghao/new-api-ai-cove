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
import { CreditCard } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { unixSecondsToIso } from '@/lib/format'

import type { DeviMonAccountCards } from '../types'
import { DeviMonExpiry } from './devi-mon-expiry'
import { RenewalDate } from './devi-mon-renewal-date'

export function DeviMonSubscriptionDates(props: {
  readonly email: string
  readonly devinEmail: string
  readonly accountCards?: DeviMonAccountCards
  readonly renewAt: string
  readonly renewStart?: string
  readonly renewSource: string
  readonly devinPlanEndsAt?: number
  readonly now: number
}) {
  const { t } = useTranslation()
  const chatCard = props.accountCards?.chatgpt_card
  const devinCard = props.accountCards?.devin_card
  const devinEnd = unixSecondsToIso(props.devinPlanEndsAt)
  const chatDates = [
    {
      label: t('ChatGPT cycle starts'),
      value: <RenewalDate value={props.renewStart ?? null} now={props.now} />,
    },
    {
      label: t('ChatGPT cycle renews'),
      value: <RenewalDate value={props.renewAt} now={props.now} />,
    },
  ]
  const devinDates = [
    {
      label: t('Devin plan ends'),
      value: <RenewalDate value={devinEnd} now={props.now} />,
    },
  ]
  const subscriptions = [
    {
      service: 'ChatGPT',
      card: chatCard,
      end: props.renewAt,
      email: props.email,
      dates: chatDates,
    },
    {
      service: 'Devin',
      card: devinCard,
      end: devinEnd,
      email: props.devinEmail,
      dates: devinDates,
    },
  ]
  const grouped = Boolean(chatCard || devinCard)
  const groups =
    chatCard && chatCard === devinCard
      ? [subscriptions]
      : subscriptions.map((item) => [item])
  return (
    <QuotaDetailsPopover
      openOnHover
      side='top'
      collisionAvoidance={{ align: 'shift', fallbackAxisSide: 'none' }}
      title={t('Subscription dates')}
      triggerLabel={`${t('Subscription dates')} · ${props.email}`}
      details={grouped ? [] : [...chatDates, ...devinDates]}
      contentClassName={grouped ? 'w-88' : undefined}
      summary={
        grouped && (
          <div className='divide-y text-sm'>
            {groups.map((group) => (
              <section
                key={group[0].service}
                className='space-y-2.5 py-3 first:pt-0 last:pb-0'
              >
                {group[0].card && (
                  <h4 className='flex items-center gap-2 font-medium [overflow-wrap:anywhere]'>
                    <CreditCard
                      className='text-muted-foreground size-4 shrink-0'
                      aria-hidden
                    />
                    {group[0].card}
                  </h4>
                )}
                {group.map((item) => (
                  <div key={item.service} className='space-y-1'>
                    <div className='flex flex-wrap items-baseline justify-between gap-x-2 text-xs'>
                      <span className='font-medium'>{item.service}</span>
                      <span className='text-muted-foreground [overflow-wrap:anywhere]'>
                        {item.email}
                      </span>
                    </div>
                    <dl className='space-y-1 text-xs'>
                      {item.dates.map((date) => (
                        <div
                          key={date.label}
                          className='flex flex-wrap items-baseline justify-between gap-x-2'
                        >
                          <dt className='text-muted-foreground'>
                            {date.label}
                          </dt>
                          <dd>{date.value}</dd>
                        </div>
                      ))}
                    </dl>
                  </div>
                ))}
              </section>
            ))}
          </div>
        )
      }
      className='space-y-0.5 text-xs leading-relaxed'
      triggerClassName='text-muted-foreground w-auto border-0 py-0 text-xs underline decoration-dotted underline-offset-4'
      afterTrigger={subscriptions.map((item) => (
        <div key={item.service} className='flex flex-wrap items-center gap-x-2'>
          <div className={grouped ? 'flex w-36 items-center gap-1.5' : 'flex'}>
            <span className='w-13 shrink-0 font-medium'>{item.service}</span>
            {item.card && (
              <span className='text-muted-foreground inline-flex min-w-0 items-center gap-1'>
                <CreditCard className='size-3 shrink-0' aria-hidden />
                <span className='truncate' title={item.card}>
                  {item.card}
                </span>
              </span>
            )}
          </div>
          <DeviMonExpiry
            key={`${item.email}:${item.end}`}
            service={item.service}
            email={item.email}
            value={item.end}
            now={props.now}
          />
          {item.service === 'ChatGPT' &&
            item.end &&
            props.renewSource === 'id_token' && (
              <span className='text-muted-foreground'>
                {' '}
                {t('(sign-in snapshot)')}
              </span>
            )}
        </div>
      ))}
    >
      {t('Subscription dates')}
    </QuotaDetailsPopover>
  )
}
