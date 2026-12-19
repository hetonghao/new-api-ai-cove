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

import { useQuery } from '@tanstack/react-query'
import { ChartNoAxesColumn } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { toIntlLocale } from '@/i18n/languages'
import { unixSecondsToIso } from '@/lib/format'

import {
  deviMonSettlementSummaryKey,
  getDeviMonSettlementSummary,
  monitorReadOptions,
} from '../api'
import { planTierFor } from '../lib/plan-tier'
import type { DeviMonAccount } from '../types'
import {
  formatUSD,
  formatWeeklyUnitPrice,
  observedPrice,
  weeklyPrice24hLabel,
} from './devi-mon-settlement-format'

export function DeviMonWeeklyQuota(props: {
  readonly accounts: readonly DeviMonAccount[]
  readonly now: number
  readonly onOpenHistory?: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language) ?? 'en'
  const triggerId = useId()
  const [open, setOpen] = useState(false)
  const title = t('Overall weekly allowance')
  const pending = t('Pending estimate') ?? ''
  // Hover always describes the last 24 hours, independent of the panel range.
  const summary = useQuery({
    queryKey: deviMonSettlementSummaryKey('24h'),
    queryFn: ({ signal }) => getDeviMonSettlementSummary('24h', signal),
    ...monitorReadOptions,
    staleTime: 60_000,
  })
  // Opening the summary revalidates a stale view, so a page left open for hours
  // cannot keep showing a capacity the backend already expired. A fresh view is
  // left alone so hovering repeatedly does not refetch.
  const openSummary = (next: boolean) => {
    setOpen(next)
    if (next && summary.isStale) void summary.refetch()
  }

  let weightedUsed = 0
  let weight = 0
  let tierUnknown = false
  let nextReset:
    | { readonly seconds: number; readonly email: string }
    | undefined

  for (const account of props.accounts) {
    if (account.used_percent !== null) {
      const tier = planTierFor(account.plan_type)
      if (!tier) {
        // A reading without a known tier cannot be weighted, so the aggregate
        // stays unknown instead of presenting an unweighted mix as equivalent.
        tierUnknown = true
      } else {
        weightedUsed += Math.min(account.used_percent, 100) * tier.weight
        weight += tier.weight
      }
    }
    const resetAt = account.reset_at
    if (resetAt === null || resetAt * 1000 <= props.now) continue
    if (!nextReset || resetAt < nextReset.seconds) {
      nextReset = { seconds: resetAt, email: account.email }
    }
  }

  // While the revalidation is in flight the stored capacity may already be
  // expired, so it reads pending instead of flashing the old amount. A failed
  // revalidation of a stale view cannot prove the amount is still valid either,
  // so it stays pending until a later open succeeds.
  const unproven = summary.isFetching || (summary.isError && summary.isStale)
  const data = unproven ? undefined : summary.data
  const weeklyPrice = data
    ? observedPrice(data.weekly_price_source, data.usd_per_weekly_point)
    : null
  const details = [
    {
      label: t(weeklyPrice24hLabel(data?.weekly_basis)),
      value: formatWeeklyUnitPrice(weeklyPrice, locale, pending),
    },
    {
      label: t('Weekly capacity (estimate)'),
      value: formatUSD(data?.weekly_capacity_usd, locale, pending),
    },
    {
      label: t('Credit capacity (estimate)'),
      value: formatUSD(data?.credit_capacity_usd, locale, pending),
    },
  ]

  return (
    <Popover
      open={open}
      onOpenChange={openSummary}
      triggerId={triggerId}
      modal={false}
    >
      <PopoverTrigger
        id={triggerId}
        openOnHover
        delay={120}
        closeDelay={120}
        onFocus={(event) => {
          if (event.currentTarget.matches(':focus-visible')) openSummary(true)
        }}
        onClick={() => {
          if (props.onOpenHistory) props.onOpenHistory()
        }}
        render={
          <Button
            variant='ghost'
            aria-label={title}
            className='text-muted-foreground hover:text-foreground hover:bg-muted aria-expanded:bg-muted relative size-6 justify-center rounded-md p-0 pointer-coarse:after:absolute pointer-coarse:after:-inset-2'
          />
        }
      >
        <ChartNoAxesColumn className='size-3.5' aria-hidden='true' />
      </PopoverTrigger>
      <PopoverContent
        align='start'
        initialFocus={false}
        finalFocus={false}
        className='w-84 max-w-[min(var(--available-width),calc(100vw-2rem))] gap-3 p-3'
      >
        <PopoverTitle>{title}</PopoverTitle>
        <QuotaWindow
          label={t('Account average')}
          subscriptionName={title}
          now={props.now}
          resetAccount={nextReset?.email}
          window={{
            status: 'ok',
            used_percent:
              tierUnknown || weight === 0 ? null : weightedUsed / weight,
            resets_at: unixSecondsToIso(nextReset?.seconds),
          }}
        />
        <dl className='space-y-2 text-sm tabular-nums'>
          {details.map((detail) => (
            <div
              key={detail.label}
              className='flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5'
            >
              <dt className='text-muted-foreground'>{detail.label}</dt>
              <dd className='min-w-0 text-right break-all'>{detail.value}</dd>
            </div>
          ))}
        </dl>
        {props.onOpenHistory && (
          <p className='text-muted-foreground text-xs leading-relaxed'>
            {t('Activate the icon to open the collection history.')}
          </p>
        )}
      </PopoverContent>
    </Popover>
  )
}
