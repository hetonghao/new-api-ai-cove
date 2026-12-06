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

import { InformationCircleIcon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { type RefObject, useContext, useEffect, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import dayjs from '@/lib/dayjs'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import {
  confirmDeviMonAccountReset,
  deviMonInventoryKey,
  deviMonQueryKey,
  setDeviMonAccountPolicy,
} from '../api'
import { DevinOperationMode } from '../operation-mode'
import type {
  DeviMonAccount,
  DeviMonPolicyUpdate,
  DeviMonResetOffer,
  DeviMonState,
} from '../types'
import { DevinOperationGroup } from './devi-mon-operation-group'

export function DeviMonResetControls(props: {
  readonly account: DeviMonAccount
  readonly configured: boolean
  readonly cardWarningDays: number
  readonly offer: DeviMonResetOffer | null
  readonly returnFocus: RefObject<HTMLButtonElement | null>
  readonly onOfferChange: (offer: DeviMonResetOffer | null) => void
}) {
  const { t } = useTranslation()
  const operationMode = useContext(DevinOperationMode)
  const client = useQueryClient()
  const id = useId()
  const resumeLabel = t('Enable after quota resets')
  const { account, offer, onOfferChange } = props
  const [cardSwitchWarning, setCardSwitchWarning] = useState<{
    readonly hours: number
    readonly resetKey: string
  } | null>(null)
  const useCard = account.exhaustion_action === 'use_card'
  const cardUseAvailable = useCard && !account.waiting_for_quota_reset
  const currentOffer =
    cardUseAvailable && offer?.id === account.reset_offer?.id ? offer : null
  useEffect(() => {
    if (offer && !cardUseAvailable) onOfferChange(null)
  }, [offer, cardUseAvailable, onOfferChange])
  const choices = [
    {
      action: 'disable',
      label: t('Disable'),
      description: t('Disable when quota runs out'),
    },
    {
      action: 'use_card',
      label: t('Use card'),
      description: t('Auto reset when quota runs out'),
    },
    {
      action: 'silent',
      label: t('Silent'),
      description: t('Silent: take no action when quota runs out'),
    },
  ] as const
  const query = { queryKey: deviMonQueryKey, exact: true }
  const updateAccount = (
    update: (current: DeviMonAccount) => DeviMonAccount
  ) => {
    client.setQueryData<DeviMonState>(deviMonQueryKey, (state) => {
      if (!state?.snapshot) return state
      return {
        ...state,
        snapshot: {
          ...state.snapshot,
          accounts: state.snapshot.accounts.map((row) =>
            row.email === account.email && row.reset_key === account.reset_key
              ? update(row)
              : row
          ),
        },
      }
    })
  }
  const preference = useMutation({
    mutationFn: (input: DeviMonPolicyUpdate) => {
      if (!account.reset_key) {
        throw new Error(t('Refresh this account before enabling auto reset'))
      }
      const quotaWasAvailable =
        'exhaustion_action' in input &&
        input.exhaustion_action === 'use_card' &&
        account.used_percent !== null &&
        account.used_percent >= 0 &&
        account.used_percent < 100
      return setDeviMonAccountPolicy(
        account.email,
        account.reset_key,
        input,
        quotaWasAvailable
      )
    },
    onSuccess: async (exhausted, policy) => {
      await client.cancelQueries(query)
      if (exhausted) {
        updateAccount((current) =>
          exhausted.account.observed_at_us >= current.observed_at_us
            ? exhausted.account
            : current
        )
        onOfferChange(null)
        let outcome = t(
          'The previous Silent policy kept the account unchanged this cycle.'
        )
        if (exhausted.previous_action === 'disable') {
          outcome = exhausted.account.devin_disabled
            ? t(
                'The previous Disable policy disabled the Devin account for this cycle.'
              )
            : t(
                'The previous Disable policy could not disable the Devin account.'
              )
        }
        toast.warning(t('Weekly quota is now exhausted'), {
          style: { color: 'var(--popover-foreground)' },
          description: `${outcome} ${t('A card will be used when the next weekly quota runs out.')}`,
        })
        await Promise.all([
          client.invalidateQueries(query),
          client.invalidateQueries({
            queryKey: deviMonInventoryKey,
            exact: true,
          }),
        ])
        return
      }
      updateAccount((current) =>
        'exhaustion_action' in policy
          ? {
              ...current,
              exhaustion_action: policy.exhaustion_action,
              waiting_for_quota_reset:
                policy.exhaustion_action === 'use_card' &&
                current.waiting_for_quota_reset,
              reset_offer:
                policy.exhaustion_action === 'use_card'
                  ? current.reset_offer
                  : null,
            }
          : { ...current, auto_enable_after_reset: policy.enable_after_reset }
      )
      if (
        'exhaustion_action' in policy &&
        policy.exhaustion_action !== 'use_card'
      ) {
        onOfferChange(null)
      }
      await client.invalidateQueries(query)
    },
    onError: (error) => {
      handleServerError(error, t('Could not save monitor configuration'))
      void client.invalidateQueries(query)
    },
  })
  const reset = useMutation({
    mutationFn: (selected: DeviMonResetOffer) =>
      confirmDeviMonAccountReset(account.email, selected.id),
    retry: false,
    onSuccess: async (updated) => {
      await client.cancelQueries(query)
      updateAccount((current) =>
        updated.observed_at_us < current.observed_at_us
          ? current
          : {
              ...updated,
              exhaustion_action: current.exhaustion_action,
              reset_offer:
                current.exhaustion_action === 'use_card'
                  ? updated.reset_offer
                  : null,
              auto_enable_after_reset: current.auto_enable_after_reset,
            }
      )
      onOfferChange(null)
      await client.invalidateQueries(query)
    },
    onError: (error) => {
      onOfferChange(null)
      handleServerError(
        error,
        t(
          'Could not confirm the reset. Refresh the account to check its usage.'
        )
      )
      void client.invalidateQueries(query)
    },
  })
  const resultText = {
    applied: t('Reset card used. Usage updated.'),
    rejected: t('Reset card was not used.'),
    unverified: t('Reset result unconfirmed. Refresh to check usage.'),
  }
  const busy =
    !props.configured ||
    !account.reset_key ||
    preference.isPending ||
    reset.isPending
  const confirmCardSwitch =
    operationMode &&
    !useCard &&
    cardSwitchWarning !== null &&
    cardSwitchWarning.resetKey === account.reset_key
  const changeExhaustionAction = (
    action: DeviMonAccount['exhaustion_action']
  ) => {
    if (
      action === 'use_card' &&
      account.used_percent !== null &&
      account.used_percent >= 0 &&
      account.used_percent < 100 &&
      account.reset_at &&
      account.reset_key
    ) {
      const msUntilReset = account.reset_at * 1000 - Date.now()
      if (
        msUntilReset > 0 &&
        msUntilReset / 86_400_000 < props.cardWarningDays
      ) {
        setCardSwitchWarning({
          hours: Math.floor(msUntilReset / 3_600_000),
          resetKey: account.reset_key,
        })
        return
      }
    }
    preference.mutate({ exhaustion_action: action })
  }
  return (
    <>
      <DevinOperationGroup
        label={`${t('Weekly allowance')} · ${account.email}`}
        className='flex flex-wrap items-center justify-end gap-x-2 gap-y-0.5 text-xs'
      >
        <fieldset
          disabled={busy}
          title={
            account.reset_key
              ? undefined
              : t('Refresh this account before enabling auto reset')
          }
          className='flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1'
          aria-label={`${t('When quota runs out')} · ${account.email}`}
        >
          <legend className='sr-only'>{t('When quota runs out')}</legend>
          <span className='text-muted-foreground' aria-hidden='true'>
            {t('When quota runs out')}
          </span>
          <div className='bg-muted inline-flex rounded-md p-0.5'>
            {choices.map(({ action, label, description }) => {
              const showWait =
                action === 'use_card' &&
                useCard &&
                account.waiting_for_quota_reset
              return (
                <div
                  key={action}
                  className='has-checked:bg-background has-checked:text-foreground text-muted-foreground has-focus-visible:ring-ring inline-flex items-center rounded-sm has-checked:shadow-xs has-focus-visible:ring-2'
                >
                  <label
                    title={description}
                    className={cn(
                      'relative inline-flex min-h-6 cursor-pointer items-center px-2 whitespace-nowrap has-disabled:cursor-default pointer-coarse:min-h-11',
                      showWait && 'pe-1'
                    )}
                  >
                    <input
                      className='sr-only'
                      type='radio'
                      name={`${id}-mode`}
                      value={action}
                      checked={account.exhaustion_action === action}
                      aria-label={`${description} · ${account.email}`}
                      onChange={() => changeExhaustionAction(action)}
                    />
                    {label}
                  </label>
                  {showWait && (
                    <Tooltip>
                      <TooltipTrigger
                        delay={0}
                        render={
                          <span
                            role='img'
                            tabIndex={0}
                            aria-label={`${t('Waiting for quota reset')} · ${account.email}`}
                            className='focus-visible:outline-ring pointer-events-auto me-1 inline-flex size-5 shrink-0 items-center justify-center rounded-sm focus-visible:outline-2'
                          />
                        }
                      >
                        <HugeiconsIcon
                          icon={InformationCircleIcon}
                          className='size-3.5'
                          aria-hidden='true'
                        />
                      </TooltipTrigger>
                      <TooltipContent role='tooltip'>
                        {t(
                          'After this weekly quota resets, a card will be used automatically only when the next cycle runs out.'
                        )}
                      </TooltipContent>
                    </Tooltip>
                  )}
                </div>
              )
            })}
          </div>
        </fieldset>
        <Label
          htmlFor={id}
          className='text-muted-foreground min-h-7 cursor-pointer text-xs font-normal whitespace-nowrap pointer-coarse:min-h-11'
        >
          <Checkbox
            id={id}
            checked={account.auto_enable_after_reset !== false}
            disabled={!operationMode || busy || account.devin_disabled === null}
            onCheckedChange={(enable) =>
              preference.mutate({ enable_after_reset: enable })
            }
          />
          <span>
            {resumeLabel} <span className='sr-only'>· {account.email}</span>
          </span>
        </Label>
        {cardUseAvailable && account.reset_offer && (
          <Button
            type='button'
            size='xs'
            variant='outline'
            className='pointer-coarse:min-h-11'
            disabled={
              !props.configured || preference.isPending || reset.isPending
            }
            onClick={() => onOfferChange(account.reset_offer ?? null)}
          >
            {t('Confirm card use')}
          </Button>
        )}
        {account.reset_outcome && (
          <span role='status' className='text-muted-foreground text-xs'>
            {resultText[account.reset_outcome]}
          </span>
        )}
      </DevinOperationGroup>
      {cardSwitchWarning && (
        <ConfirmDialog
          open={confirmCardSwitch}
          onOpenChange={(open) => {
            if (!open) setCardSwitchWarning(null)
          }}
          title={t('Switch to “Use card”?')}
          desc={t(
            'This account resets in {{duration}}. Consider waiting for the scheduled reset.',
            {
              duration:
                cardSwitchWarning.hours === 0
                  ? t('less than 1 hour')
                  : t('{{days}}d {{hours}}h', {
                      days: Math.floor(cardSwitchWarning.hours / 24),
                      hours: cardSwitchWarning.hours % 24,
                    }),
            }
          )}
          confirmText={t('Confirm')}
          disabled={busy}
          handleConfirm={() => {
            if (!confirmCardSwitch || busy) return
            setCardSwitchWarning(null)
            preference.mutate({ exhaustion_action: 'use_card' })
          }}
        />
      )}
      <ConfirmDialog
        open={operationMode && currentOffer !== null}
        onOpenChange={(open) => {
          if (!open && !reset.isPending) onOfferChange(null)
        }}
        title={t('Use one reset card?')}
        desc={t(
          'The weekly quota for {{email}} is exhausted. This will use the card that expires on {{date}} and refresh usage.',
          {
            email: account.email,
            date: offer ? dayjs(offer.expires_at).format('MM-DD HH:mm') : '',
          }
        )}
        confirmText={t('Use reset card')}
        destructive
        isLoading={reset.isPending}
        finalFocus={props.returnFocus}
        disabled={!currentOffer || preference.isPending}
        handleConfirm={() => {
          if (operationMode && currentOffer) {
            reset.mutate(currentOffer)
          }
        }}
      />
    </>
  )
}
