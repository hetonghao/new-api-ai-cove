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
import { useQueryClient } from '@tanstack/react-query'
import { ClockAlert, Link2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { SubscriptionFormDialog } from '@/features/upstream-subscriptions/components/subscription-form-dialog'
import { SubscriptionPlatform } from '@/features/upstream-subscriptions/components/subscription-platform'
import { quotaWindowStates } from '@/features/upstream-subscriptions/lib/quota-windows'
import type { UpstreamSubscription } from '@/features/upstream-subscriptions/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

export function KeySubscription(props: {
  channelId: number
  subscriptions: UpstreamSubscription[]
  platform?: UpstreamSubscription['platform']
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [editing, setEditing] = useState<
    UpstreamSubscription | null | undefined
  >()
  const bindings = props.subscriptions.filter(
    (item) => item.channel_id === props.channelId
  )
  return (
    <div className='flex flex-col items-start gap-1 whitespace-normal'>
      {bindings.length === 0 && (
        <Button
          size='icon-sm'
          variant='ghost'
          aria-label={t('Create subscription')}
          title={t('Create subscription')}
          onClick={() => setEditing(null)}
        >
          <Link2 />
        </Button>
      )}
      {bindings.map((item) => {
        const account = item.account?.trim()
        const { windows } = quotaWindowStates(item.quota?.windows)
        return (
          <div key={item.id} className='max-w-48 min-w-0 md:max-lg:max-w-40'>
            <div className='flex items-center gap-1'>
              <Button
                variant='link'
                className='h-auto min-h-6 min-w-0 shrink gap-1.5 p-0 text-xs [&>span:first-child]:shrink-0'
                aria-label={
                  account
                    ? `${t('Edit subscription')} · ${account}`
                    : t('Edit subscription')
                }
                title={account || t('Edit subscription')}
                onClick={() => setEditing(item)}
              >
                <SubscriptionPlatform platform={item.platform} iconOnly />
                {account && <span className='truncate'>{account}</span>}
              </Button>
              {item.stale && windows.length > 0 && (
                <span
                  role='img'
                  aria-label={t('Stale data')}
                  title={t('Showing the last successful quota snapshot.')}
                  className='text-warning shrink-0'
                >
                  <ClockAlert className='size-3.5' aria-hidden='true' />
                </span>
              )}
            </div>
            {windows.length > 0 && (
              <div
                className='grid w-48 max-w-full gap-y-0.5'
                data-table-text='secondary'
              >
                {windows.map(({ window, inheritedFrom }) => (
                  <QuotaWindow
                    compact
                    key={window.key}
                    window={window}
                    inheritedFrom={inheritedFrom}
                    subscriptionName={item.name}
                  />
                ))}
              </div>
            )}
          </div>
        )
      })}
      {editing !== undefined && (
        <SubscriptionFormDialog
          open
          subscription={editing}
          initialChannelId={props.channelId}
          initialPlatform={props.platform}
          onOpenChange={(open) => {
            if (!open) setEditing(undefined)
          }}
          onSaved={() => {
            void client.invalidateQueries({
              queryKey: ['upstream-subscriptions'],
            })
            void client.invalidateQueries({
              queryKey: ['coding-plan-schedule'],
            })
          }}
        />
      )}
    </div>
  )
}

export function KeyAutomaticWeight(props: {
  subscription?: UpstreamSubscription
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const weight = props.subscription?.global_weight
  let description = ''
  if (weight?.enabled) {
    if (weight.value !== null) {
      description = `${t('Automatic weight')} ${formatNumber(weight.value, locale)}`
    } else description = t('Using manual weight')
    if (weight.reason === 'exhausted') {
      description = t('Quota exhausted now')
    }
    if (weight.reason === 'ineligible') {
      description = t('Subscription unavailable')
    }
    if (weight.supplement) description += ` · ${t('Reset top-up')}`
  }
  return description ? (
    <p className='text-muted-foreground text-xs tabular-nums'>{description}</p>
  ) : null
}
