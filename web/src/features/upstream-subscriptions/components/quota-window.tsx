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

import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { SubscriptionQuotaWindow } from '../types'

type QuotaWindowProps = {
  readonly compact?: boolean
  readonly labelAccessory?: ReactNode
  readonly subscriptionName: string
  readonly footer?: ReactNode
  readonly now?: number
  readonly resetAccount?: string
  readonly hideResetMinutes?: boolean
  readonly wholePercent?: boolean
  readonly inheritedFrom?: Pick<SubscriptionQuotaWindow, 'key' | 'resets_at'>
} & (
  | { readonly window: SubscriptionQuotaWindow; readonly label?: undefined }
  | {
      readonly label: string
      readonly window: Pick<
        SubscriptionQuotaWindow,
        'used_percent' | 'resets_at' | 'status'
      >
    }
)

export function QuotaWindow(props: QuotaWindowProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const window = props.window
  const inheritedFrom = props.inheritedFrom
  const percentage = inheritedFrom ? 100 : window.used_percent
  const resetsAt = inheritedFrom ? inheritedFrom.resets_at : window.resets_at
  const labels = {
    rolling: t('5-hour window'),
    weekly: t('7-day window'),
    monthly: t('30-day window'),
  }
  const label =
    props.label !== undefined ? props.label : labels[props.window.key]
  const remaining = percentage === null ? null : Math.max(0, 100 - percentage)
  const formatPercentValue = (value: number) =>
    props.wholePercent
      ? new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(
          value
        )
      : formatNumber(value, locale)
  let percentText =
    remaining === null ? t('Unknown') : `${formatPercentValue(remaining)}%`
  if (
    !props.wholePercent &&
    remaining !== null &&
    remaining > 0 &&
    remaining < 0.01
  ) {
    percentText = `<${formatNumber(0.01, locale)}%`
  }
  const exhausted = percentage !== null && percentage >= 100
  const restricted = window.status !== 'ok'
  let severity: 'success' | 'info' | 'warning' | 'destructive' = 'success'
  if (percentage !== null && percentage >= 98) {
    severity = 'destructive'
  } else if (percentage !== null && percentage >= 90) {
    severity = 'warning'
  } else if (percentage !== null && percentage >= 50) {
    severity = 'info'
  }
  const barTones = {
    success: '[&_[data-slot=progress-indicator]]:bg-success',
    info: '[&_[data-slot=progress-indicator]]:bg-info',
    warning: '[&_[data-slot=progress-indicator]]:bg-warning',
    destructive: '[&_[data-slot=progress-indicator]]:bg-destructive',
  }
  let valueText = t('{{percent}} remaining', { percent: percentText })
  if (inheritedFrom) {
    valueText = t('Quota exhausted (inherited from {{window}})', {
      window: labels[inheritedFrom.key],
    })
  } else if (exhausted) valueText = t('Window quota exhausted')
  else if (percentage === null) valueText = t('Quota unknown')
  let resetText = ''
  if (resetsAt && props.compact) {
    resetText = `${t('Resets at')} ${dayjs(resetsAt).format('YYYY-MM-DD HH:mm:ss')}`
  } else if (resetsAt) {
    const milliseconds = Date.parse(resetsAt) - (props.now ?? Date.now())
    const minutes = Math.ceil(milliseconds / 60_000)
    const days = Math.floor(minutes / 1440)
    const hours = Math.floor((minutes % 1440) / 60)
    const remainderMinutes = minutes % 60
    const account = props.resetAccount
    if (milliseconds <= 0) {
      resetText = t('Reset due')
    } else if (milliseconds < 60_000) {
      resetText = account
        ? t('In less than 1 minute, {{account}}’s quota resets', {
            account,
          })
        : t('Resets in less than 1 minute')
    } else if (props.hideResetMinutes && !account) {
      if (days > 0) {
        resetText = t('Resets in {{days}} days {{hours}} hours', {
          days,
          hours,
        })
      } else if (hours > 0) {
        resetText = t('Resets in {{hours}} hours', { hours })
      } else {
        resetText = t('Resets in less than 1 hour')
      }
    } else if (days > 0) {
      resetText = account
        ? t(
            'In {{days}} days {{hours}} hours {{minutes}} minutes, {{account}}’s quota resets',
            { days, hours, minutes: remainderMinutes, account }
          )
        : t('Resets in {{days}} days {{hours}} hours {{minutes}} minutes', {
            days,
            hours,
            minutes: remainderMinutes,
          })
    } else if (hours > 0) {
      resetText = account
        ? t(
            'In {{hours}} hours {{minutes}} minutes, {{account}}’s quota resets',
            { hours, minutes: remainderMinutes, account }
          )
        : t('Resets in {{hours}} hours {{minutes}} minutes', {
            hours,
            minutes: remainderMinutes,
          })
    } else {
      resetText = account
        ? t('In {{minutes}} minutes, {{account}}’s quota resets', {
            minutes,
            account,
          })
        : t('Resets in {{minutes}} minutes', { minutes })
    }
  }

  const bar =
    percentage === null ? (
      <div className='bg-muted h-1 rounded-full' aria-hidden='true' />
    ) : (
      <Progress
        value={remaining}
        max={100}
        aria-label={`${props.subscriptionName} · ${label}`}
        aria-valuetext={valueText}
        className={cn(
          'gap-0 [&_[data-slot=progress-indicator]]:transition-none',
          barTones[severity],
          exhausted && '[&_[data-slot=progress-track]]:bg-destructive/15'
        )}
      />
    )

  if (props.compact) {
    const shortLabels = {
      rolling: `5 ${t('hours')}`,
      weekly: `7 ${t('days')}`,
      monthly: `30 ${t('days')}`,
    }
    const hint = [
      label,
      valueText,
      restricted && !exhausted && t('Restricted by platform'),
      resetText,
    ]
      .filter(Boolean)
      .join(' · ')
    return (
      <div
        className='grid grid-cols-[4em_minmax(2.5rem,1fr)_6.5ch] items-center gap-x-1 text-xs leading-3.5 whitespace-nowrap tabular-nums'
        title={hint}
      >
        <span className='text-muted-foreground'>
          {props.label ?? shortLabels[props.window.key]}
        </span>
        {bar}
        <span className='text-right' aria-hidden='true'>
          {percentage === null ? '–' : percentText}
        </span>
        {percentage === null && <span className='sr-only'>{valueText}</span>}
      </div>
    )
  }

  return (
    <div className='min-w-0 space-y-1.5'>
      <div className='flex flex-wrap items-baseline justify-between gap-1 text-sm'>
        <div className='inline-flex items-center gap-1'>
          <span className='font-medium'>{label}</span>
          {props.labelAccessory}
        </div>
        <span
          className='tabular-nums'
          style={
            percentage === null
              ? undefined
              : {
                  color: `color-mix(in oklab, var(--${severity}) 70%, var(--foreground))`,
                }
          }
        >
          {valueText}
        </span>
      </div>
      {bar}
      {!exhausted && restricted && (
        <p className='text-muted-foreground text-xs'>
          {t('Restricted by platform')}
        </p>
      )}
      {(resetsAt || props.footer) && (
        <div className='flex flex-wrap items-center justify-between gap-x-2 gap-y-1'>
          {resetsAt && (
            <p className='text-muted-foreground text-xs leading-relaxed'>
              <time
                className={cn(
                  'tabular-nums',
                  props.resetAccount && 'wrap-anywhere break-keep'
                )}
                dateTime={resetsAt}
                title={dayjs(resetsAt).format('YYYY-MM-DD HH:mm:ss')}
              >
                {resetText}
              </time>
            </p>
          )}
          {props.footer}
        </div>
      )}
    </div>
  )
}
