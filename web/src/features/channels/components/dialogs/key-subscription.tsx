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
import { Link2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { SubscriptionFormDialog } from '@/features/upstream-subscriptions/components/subscription-form-dialog'
import { SubscriptionPlatform } from '@/features/upstream-subscriptions/components/subscription-platform'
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
        return (
          <div key={item.id}>
            <Button
              variant='link'
              className='h-auto min-h-6 max-w-48 gap-1.5 p-0 text-xs'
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
