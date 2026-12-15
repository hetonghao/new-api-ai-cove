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
import { Check, TriangleAlert } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'
import { useDevinRenewalStore } from '@/stores/devin-renewal-store'

import { RenewalDate } from './devi-mon-renewal-date'

const DAY_MS = 86_400_000

export function DeviMonExpiry(props: {
  readonly service: string
  readonly email: string
  readonly value: string | null
  readonly now: number
}) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const subscription = [
    userId,
    props.service,
    props.email.trim().toLowerCase(),
  ].join(':')
  const deadline = Date.parse(props.value ?? '')
  const remaining = deadline - props.now
  const confirmed = useDevinRenewalStore(
    (state) => state.confirmed[subscription] === deadline
  )
  const confirm = useDevinRenewalStore((state) => state.confirm)
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const date = <RenewalDate value={props.value} now={props.now} />
  if (!Number.isFinite(deadline) || remaining > 2 * DAY_MS) return date
  if (confirmed) {
    return (
      <span className='inline-flex flex-wrap items-center gap-x-1'>
        {date}
        <Tooltip>
          <TooltipTrigger
            render={<span role='img' tabIndex={0} />}
            aria-label={t('Confirmed')}
            className='text-success inline-flex size-5 cursor-help items-center justify-center'
          >
            <Check className='size-3.5' aria-hidden />
          </TooltipTrigger>
          <TooltipContent role='tooltip'>{t('Confirmed')}</TooltipContent>
        </Tooltip>
      </span>
    )
  }

  const urgent = remaining <= DAY_MS
  let status = urgent
    ? t('Expires within 24 hours')
    : t('Expires within 48 hours')
  if (remaining <= 0) status = t('Expired')
  return (
    <>
      <Button
        ref={trigger}
        variant='ghost'
        size='xs'
        title={t('Confirm this renewal reminder?')}
        className={cn(
          'h-auto min-h-6 max-w-full px-1 [&_time_span]:text-inherit',
          urgent
            ? 'bg-red-500/10 text-red-700 hover:bg-red-500/20 hover:text-red-700 dark:text-red-300 dark:hover:text-red-300'
            : 'bg-yellow-500/20 text-yellow-800 hover:bg-yellow-500/30 hover:text-yellow-800 dark:text-yellow-300 dark:hover:text-yellow-300'
        )}
        onClick={() => setOpen(true)}
      >
        <TriangleAlert aria-hidden />
        {date}
        <span className='sr-only'>
          {status} · {props.service}
        </span>
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        finalFocus={trigger}
        title={t('Confirm this renewal reminder?')}
        desc={
          <div className='space-y-2 wrap-anywhere'>
            <p>
              {props.service} · {props.email} · {date}
            </p>
            <p>
              {t(
                'This hides the reminder for the current cycle in this browser.'
              )}
            </p>
          </div>
        }
        confirmText={t('Confirmed')}
        handleConfirm={() => {
          setOpen(false)
          confirm(subscription, deadline)
        }}
      />
    </>
  )
}
