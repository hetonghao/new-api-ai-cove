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
import { Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  deleteDeviMonAccount,
  deviMonAccountsKey,
  deviMonInventoryKey,
  deviMonOpenAIAccountsKey,
  deviMonQueryKey,
} from '../api'

// Only rendered while CPA no longer lists the row's Devin account, so a
// temporary removal can simply be ignored. The gateway re-checks CPA before it
// deletes anything.
export function DeviMonRemoveAccount(props: {
  readonly email: string
  readonly devinEmail: string
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const remove = useMutation({
    mutationFn: () => deleteDeviMonAccount(props.email, props.devinEmail),
    onSuccess: async () => {
      setOpen(false)
      await Promise.all([
        client.invalidateQueries({ queryKey: deviMonQueryKey, exact: true }),
        client.invalidateQueries({ queryKey: deviMonAccountsKey }),
        client.invalidateQueries({ queryKey: deviMonOpenAIAccountsKey }),
        client.invalidateQueries({
          queryKey: deviMonInventoryKey,
          exact: true,
        }),
      ])
      toast.success(t('Account removed'), { description: props.email })
    },
    onError: (error) =>
      toast.error(t('Could not remove the account'), {
        description: getServerErrorMessage(error, props.email),
      }),
  })
  const label = t('Remove {{email}}', { email: props.email })
  return (
    <>
      <Button
        type='button'
        variant='ghost'
        size='icon-sm'
        className='text-destructive hover:text-destructive pointer-coarse:size-11'
        aria-label={label}
        title={label}
        onClick={() => setOpen(true)}
      >
        <Trash2 aria-hidden='true' className='size-3.5' />
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title={t('Remove this account?')}
        desc={t(
          'CPA no longer lists its Devin account. This deletes the stored session, the OpenAI key, the saved readings and the reset policy for {{email}}. CPA credentials are not touched.',
          { email: props.email }
        )}
        confirmText={t('Remove account')}
        destructive
        handleConfirm={() => remove.mutate()}
        isLoading={remove.isPending}
      />
    </>
  )
}
