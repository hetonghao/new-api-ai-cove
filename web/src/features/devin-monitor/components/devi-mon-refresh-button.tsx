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

import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import type { Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  getServerErrorMessage,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  deviMonInventoryKey,
  deviMonQueryKey,
  refreshDeviMonAccount,
} from '../api'
import type { DeviMonResetOffer, DeviMonState } from '../types'

export function AccountRefreshButton(props: {
  readonly email: string
  readonly configured: boolean
  readonly buttonRef?: Ref<HTMLButtonElement>
  readonly onResetOffer?: (offer: DeviMonResetOffer) => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const refresh = useMutation({
    mutationFn: () => refreshDeviMonAccount(props.email),
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries(
          { queryKey: deviMonQueryKey, exact: true },
          { throwOnError: true }
        ),
        client.invalidateQueries({
          queryKey: deviMonInventoryKey,
          exact: true,
        }),
      ])
      const snapshot =
        client.getQueryData<DeviMonState>(deviMonQueryKey)?.snapshot
      const account = snapshot?.accounts.find(
        (row) => row.email === props.email || row.devin_email === props.email
      )
      const quota =
        account?.devin_quota ??
        snapshot?.unpaired_devin.find((row) => row.email === props.email)
          ?.devin_quota
      if (quota?.refresh_failed) {
        toast.warning(t('Devin quota could not be refreshed'), {
          description: props.email,
        })
      }
      if (account?.reset_offer && props.onResetOffer) {
        props.onResetOffer(account.reset_offer)
        return
      }
      if (!quota?.refresh_failed) {
        toast.success(t('Updated successfully'), { description: props.email })
      }
    },
    onError: async (error) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: deviMonQueryKey, exact: true }),
        client.invalidateQueries({
          queryKey: deviMonInventoryKey,
          exact: true,
        }),
      ])
      const message =
        getServerErrorStatus(error) === 404
          ? t('Account no longer in the monitor inventory')
          : getServerErrorMessage(
              error,
              t('Refresh failed. Showing the last successful snapshot.')
            )
      toast.error(message, { description: props.email })
    },
  })
  const label = t('Refresh {{email}}', { email: props.email })
  return (
    <Button
      ref={props.buttonRef}
      type='button'
      variant='ghost'
      size='icon-sm'
      className='text-muted-foreground hover:text-foreground pointer-coarse:size-11'
      aria-label={label}
      title={label}
      aria-busy={refresh.isPending}
      disabled={!props.configured || refresh.isPending}
      onClick={() => refresh.mutate()}
    >
      <RefreshCw
        aria-hidden='true'
        className={
          refresh.isPending ? 'size-3.5 motion-safe:animate-spin' : 'size-3.5'
        }
      />
    </Button>
  )
}
