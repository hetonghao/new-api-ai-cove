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

import { useContext, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { QuotaWindow } from '@/features/upstream-subscriptions/components/quota-window'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, unixSecondsToIso } from '@/lib/format'

import { DevinOperationMode } from '../operation-mode'
import type {
  DeviMonAccount,
  DeviMonAccountCards,
  DeviMonResetOffer,
} from '../types'
import { DeviMonAccountActions } from './devi-mon-account-actions'
import { DeviMonAccountSettings } from './devi-mon-account-settings'
import { DeviMonAPIBalanceValue } from './devi-mon-api-balance'
import { DeviMonSubscriptionDates } from './devi-mon-plan-dates'
import { DeviMonPlanTierBadge } from './devi-mon-plan-tier'
import { DevinQuotaDetails } from './devi-mon-quota-details'
import { DeviMonRemoveAccount } from './devi-mon-remove-account'
import { DevinRequestHistory } from './devi-mon-request-history'
import { DeviMonResetCards } from './devi-mon-reset-cards'
import { DeviMonResetControls } from './devi-mon-reset-controls'

export function DeviMonAccountName(props: { email: string; remark?: string }) {
  if (!props.remark) return props.email
  return (
    <Tooltip>
      <TooltipTrigger
        render={<span tabIndex={0} />}
        className='cursor-help underline decoration-dotted underline-offset-4'
      >
        {props.email}
      </TooltipTrigger>
      <TooltipContent
        role='tooltip'
        className='max-w-[min(20rem,90vw)] [overflow-wrap:anywhere] whitespace-pre-wrap'
      >
        {props.remark}
      </TooltipContent>
    </Tooltip>
  )
}

export function DeviMonRow({
  account,
  remark,
  accountCards,
  now,
  configured,
  cardWarningDays,
  devinGone,
}: {
  readonly account: DeviMonAccount
  readonly remark?: string
  readonly accountCards?: DeviMonAccountCards
  readonly now: number
  readonly configured: boolean
  readonly cardWarningDays: number
  // Only true while a successful live reading shows CPA no longer lists this
  // row's Devin account.
  readonly devinGone: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const operationMode = useContext(DevinOperationMode)
  const refreshButton = useRef<HTMLButtonElement>(null)
  // A bound row serves a Devin account whose mailbox is not the session's own.
  const devinEmail = account.devin_email || account.email
  const bound = devinEmail.toLowerCase() !== account.email.toLowerCase()
  const [resetOffer, setResetOffer] = useState<DeviMonResetOffer | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const balance = account.credit_balance.trim()
  let balanceText = balance || t('Not provided')
  if (account.unlimited) {
    balanceText = t('Unlimited')
  } else if (balance && Number.isFinite(Number(balance))) {
    balanceText = formatNumber(Number(balance), locale)
  }
  return (
    <li className='grid min-w-0 gap-x-5 gap-y-1.5 px-3 py-2.5 sm:px-4 @3xl/accounts:grid-cols-[minmax(0,1fr)_auto]'>
      <div className='col-start-1 row-start-1 flex min-w-0 flex-wrap items-baseline gap-x-2 self-center'>
        <h3 className='min-w-0 text-sm font-semibold [overflow-wrap:anywhere]'>
          <DeviMonAccountName email={account.email} remark={remark} />
        </h3>
        <DeviMonPlanTierBadge planType={account.plan_type} />
        {bound && (
          <span className='text-muted-foreground min-w-0 text-xs [overflow-wrap:anywhere]'>
            {t('Devin account')}:{' '}
            <DeviMonAccountName email={devinEmail} remark={remark} />
          </span>
        )}
      </div>
      <div className='min-w-0 space-y-1 @3xl/accounts:col-start-2 @3xl/accounts:row-span-2 @3xl/accounts:row-start-1 @3xl/accounts:w-82'>
        <DeviMonAccountActions
          email={account.email}
          devinEmail={devinEmail}
          disabled={account.devin_disabled}
          routing={account.devin_routing}
          configured={configured}
          onOpenSettings={() => setSettingsOpen(true)}
          refreshButton={refreshButton}
          onResetOffer={operationMode ? setResetOffer : undefined}
          trailing={
            devinGone ? (
              <DeviMonRemoveAccount
                email={account.email}
                devinEmail={devinEmail}
              />
            ) : null
          }
        />
        {account.devin_disabled !== null && (
          <DevinRequestHistory
            email={account.email}
            history={account.devin_requests}
          />
        )}
      </div>
      <div className='@container/reading min-w-0 @3xl/accounts:col-start-1 @3xl/accounts:row-start-2'>
        <div className='grid min-w-0 items-start gap-x-4 gap-y-2 @min-[36rem]/reading:grid-cols-[minmax(0,1fr)_auto]'>
          <div className='min-w-0 space-y-1'>
            <DeviMonAccountSettings
              email={account.email}
              remark={remark}
              accountCards={accountCards}
              devinEmail={account.devin_email || undefined}
              open={settingsOpen}
              onOpenChange={setSettingsOpen}
            />
            <QuotaWindow
              label={t('Weekly allowance')}
              labelAccessory={
                <DevinQuotaDetails
                  email={account.email}
                  now={now}
                  quota={account.devin_quota}
                  linked={account.devin_disabled !== null}
                />
              }
              subscriptionName={account.email}
              now={now}
              footer={
                <DeviMonResetControls
                  account={account}
                  configured={configured}
                  cardWarningDays={cardWarningDays}
                  offer={resetOffer}
                  onOfferChange={setResetOffer}
                  returnFocus={refreshButton}
                />
              }
              window={{
                status: 'ok',
                used_percent: account.used_percent,
                resets_at: unixSecondsToIso(account.reset_at),
              }}
            />

            {account.error && (
              <p className='text-destructive text-xs [overflow-wrap:anywhere]'>
                {t(account.error)}
              </p>
            )}
          </div>
          <div className='min-w-0'>
            <dl className='grid min-w-0 grid-cols-[minmax(0,max-content)_minmax(min-content,1fr)] items-baseline gap-x-1 gap-y-1 text-xs leading-relaxed wrap-anywhere tabular-nums @min-[36rem]/reading:grid-cols-[max-content_minmax(28ch,min-content)] @min-[36rem]/reading:gap-x-3'>
              <dt className='text-muted-foreground'>{t('Credits')}</dt>
              <dd className='min-w-0' title={balance || undefined}>
                {balanceText}
                {account.api_balance && (
                  <>
                    {' · '}
                    <DeviMonAPIBalanceValue
                      balance={account.api_balance}
                      email={account.email}
                    />
                  </>
                )}
              </dd>
              <dt className='text-muted-foreground'>
                {t('Subscription renews')}
              </dt>
              <dd>
                <DeviMonSubscriptionDates
                  email={account.email}
                  devinEmail={devinEmail}
                  accountCards={accountCards}
                  renewAt={account.renew_at}
                  // The balance window is the authority on where the counted
                  // cycle starts, so the hover shows the same start.
                  renewStart={
                    account.api_balance
                      ? (unixSecondsToIso(account.api_balance.cycle_start_at) ??
                        undefined)
                      : account.renew_start
                  }
                  renewSource={account.renew_source}
                  devinPlanEndsAt={account.devin_quota?.plan_ends_at}
                  now={now}
                />
              </dd>
              <dt className='text-muted-foreground'>{t('Reset cards')}</dt>
              <dd className='min-w-0'>
                <DeviMonResetCards
                  cards={account.cards}
                  email={account.email}
                  hasError={Boolean(account.error)}
                />
              </dd>
            </dl>
          </div>
        </div>
      </div>
    </li>
  )
}
