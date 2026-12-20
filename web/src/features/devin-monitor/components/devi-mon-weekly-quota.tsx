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
  let enabledRemaining = 0
  let disabledRemaining = 0
  let hasLiveSplit = false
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
        const used = Math.min(account.used_percent, 100)
        weightedUsed += used * tier.weight
        weight += tier.weight
        if (account.devin_disabled !== null) {
          hasLiveSplit = true
          const remaining = (100 - used) * tier.weight
          if (account.devin_disabled) {
            disabledRemaining += remaining
          } else {
            enabledRemaining += remaining
          }
        }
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
  const canPriceLiveSplit =
    hasLiveSplit && weeklyPrice !== null && data?.weekly_capacity_usd != null
  const enabledCapacityUSD = canPriceLiveSplit
    ? enabledRemaining * weeklyPrice
    : (data?.weekly_enabled_capacity_usd ?? null)
  const disabledCapacityUSD = canPriceLiveSplit
    ? disabledRemaining * weeklyPrice
    : (data?.weekly_disabled_capacity_usd ?? null)
  const avgUsedPercent =
    tierUnknown || weight === 0 ? null : weightedUsed / weight
  const avgRemainingPercent =
    avgUsedPercent === null ? null : Math.max(0, 100 - avgUsedPercent)
  const weeklyCapacityUSD = canPriceLiveSplit
    ? (enabledRemaining + disabledRemaining) * weeklyPrice
    : (data?.weekly_capacity_usd ?? null)
  const capacityPerRemainingPercent =
    weeklyCapacityUSD !== null &&
    avgRemainingPercent !== null &&
    avgRemainingPercent > 0
      ? weeklyCapacityUSD / avgRemainingPercent
      : null
  const finiteCapacityPerRemainingPercent =
    capacityPerRemainingPercent !== null &&
    Number.isFinite(capacityPerRemainingPercent)
      ? capacityPerRemainingPercent
      : null
  const hasWeeklySplit =
    canPriceLiveSplit ||
    data?.weekly_enabled_capacity_usd != null ||
    data?.weekly_disabled_capacity_usd != null
  const weeklyDetails = [
    {
      label: t(weeklyPrice24hLabel(data?.weekly_basis)),
      value: formatWeeklyUnitPrice(weeklyPrice, locale, pending),
    },
    {
      label: t('Weekly capacity'),
      value: formatUSD(weeklyCapacityUSD, locale, pending),
      emphasize: true,
    },
    ...(hasWeeklySplit
      ? [
          {
            label: t('Enabled accounts'),
            value: formatUSD(enabledCapacityUSD, locale, pending),
            indented: true,
          },
          {
            label: t('Disabled accounts'),
            value: formatUSD(disabledCapacityUSD, locale, pending),
            indented: true,
          },
        ]
      : []),
    {
      label: t('Capacity per remaining point'),
      value: formatUSD(finiteCapacityPerRemainingPercent, locale, pending),
    },
  ]
  const creditDetail = {
    label: t('Credit capacity'),
    value: formatUSD(data?.credit_capacity_usd, locale, pending),
  }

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
        <div className='flex items-baseline justify-between gap-2'>
          <PopoverTitle>{title}</PopoverTitle>
          <span className='text-muted-foreground shrink-0 text-[11px] font-normal'>
            {t('Unit: USD (est.)')}
          </span>
        </div>
        <QuotaWindow
          label={t('Account average')}
          subscriptionName={title}
          now={props.now}
          resetAccount={nextReset?.email}
          window={{
            status: 'ok',
            used_percent: avgUsedPercent,
            resets_at: unixSecondsToIso(nextReset?.seconds),
          }}
        />
        <dl className='space-y-1.5 border-t pt-2.5 text-sm tabular-nums'>
          {weeklyDetails.map((detail) => (
            <div
              key={detail.label}
              className={
                detail.indented
                  ? 'flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5 pl-3 text-xs'
                  : 'flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5'
              }
            >
              <dt className='text-muted-foreground'>{detail.label}</dt>
              <dd
                className={
                  detail.emphasize
                    ? 'min-w-0 text-right font-medium break-all'
                    : 'min-w-0 text-right break-all'
                }
              >
                {detail.value}
              </dd>
            </div>
          ))}
        </dl>
        <dl className='border-t pt-2.5 text-sm tabular-nums'>
          <div className='flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5'>
            <dt className='text-muted-foreground'>{creditDetail.label}</dt>
            <dd className='min-w-0 text-right break-all'>
              {creditDetail.value}
            </dd>
          </div>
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
