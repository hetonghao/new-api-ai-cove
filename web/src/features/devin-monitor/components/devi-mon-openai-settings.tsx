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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'

import {
  deviMonOpenAIAccountsKey,
  deviMonQueryKey,
  forgetDeviMonOpenAIAccount,
  getDeviMonOpenAIAccounts,
  refreshDeviMonAccount,
  saveDeviMonOpenAIAccount,
} from '../api'

const DEFAULT_LIMIT_USD = 200

// The admin key is write-only: it is verified by the gateway before it is
// stored and never comes back, so the dialog only knows whether one exists.
export function DeviMonOpenAISettings(props: {
  readonly email: string
  readonly open: boolean
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [adminKey, setAdminKey] = useState('')
  const [limitDraft, setLimitDraft] = useState<string | null>(null)
  const [confirmForget, setConfirmForget] = useState(false)
  const accounts = useQuery({
    queryKey: deviMonOpenAIAccountsKey,
    queryFn: ({ signal }) => getDeviMonOpenAIAccounts(signal),
    enabled: props.open,
    retry: false,
  })
  const stored = accounts.data?.find(
    (row) => row.email.toLowerCase() === props.email.toLowerCase()
  )
  const shownLimit =
    limitDraft ?? String(stored?.limit_usd ?? DEFAULT_LIMIT_USD)
  const limitValue = Number(shownLimit)
  const limitInvalid =
    shownLimit.trim() === '' || !Number.isFinite(limitValue) || limitValue <= 0
  const savedLimit = stored?.limit_usd ?? DEFAULT_LIMIT_USD
  // Without a stored credential an empty key cannot be saved at all, so the
  // limit alone only becomes saveable once a key exists.
  const needsKey = adminKey.trim() === '' && !stored?.configured
  const unchanged =
    adminKey.trim() === '' && Number.isFinite(limitValue) && limitValue === savedLimit

  const refresh = () => {
    void client.invalidateQueries({ queryKey: deviMonOpenAIAccountsKey })
    void client.invalidateQueries({ queryKey: deviMonQueryKey })
  }

  const save = useMutation({
    mutationFn: () =>
      saveDeviMonOpenAIAccount(props.email, adminKey.trim(), limitValue),
    onSuccess: async () => {
      // An empty key only changed the credit, so the toast must not claim a
      // credential was stored.
      const storedKey = adminKey.trim() !== ''
      setAdminKey('')
      setLimitDraft(null)
      // Read the account now so the balance appears without waiting for the
      // next collection. A failed read must not undo the save.
      await refreshDeviMonAccount(props.email).catch(() => undefined)
      refresh()
      toast.success(
        storedKey ? t('OpenAI admin key saved') : t('OpenAI cycle credit saved'),
        { description: props.email }
      )
    },
    onError: (error) => {
      toast.error(t('Could not save the OpenAI admin key'), {
        description: error.message,
      })
    },
  })

  const forget = useMutation({
    mutationFn: () => forgetDeviMonOpenAIAccount(props.email),
    onSuccess: async () => {
      setConfirmForget(false)
      setAdminKey('')
      setLimitDraft(null)
      await refreshDeviMonAccount(props.email).catch(() => undefined)
      refresh()
      toast.success(t('OpenAI admin key removed'), { description: props.email })
    },
    onError: () => {
      toast.error(t('Could not remove the OpenAI admin key'), {
        description: props.email,
      })
    },
  })

  return (
    <Field className='rounded-md border p-3'>
      <FieldLabel htmlFor='devi-mon-openai-key'>
        {t('OpenAI admin key')}
      </FieldLabel>
      <FieldDescription>
        {t(
          'Paste an OpenAI admin key for this account. It is verified against the organization before it is stored and never shown again.'
        )}
      </FieldDescription>
      <Input
        id='devi-mon-openai-key'
        type='password'
        autoComplete='off'
        spellCheck={false}
        placeholder='sk-admin-…'
        value={adminKey}
        onChange={(event) => setAdminKey(event.target.value)}
      />
      <FieldLabel htmlFor='devi-mon-openai-limit'>
        {t('Cycle credit (USD)')}
      </FieldLabel>
      <Input
        id='devi-mon-openai-limit'
        inputMode='decimal'
        value={shownLimit}
        onChange={(event) => setLimitDraft(event.target.value)}
        aria-invalid={limitInvalid}
      />
      <FieldDescription>
        {t(
          'The balance is this credit minus the OpenAI spend since the current ChatGPT subscription cycle started.'
        )}
      </FieldDescription>
      {limitInvalid ? (
        <FieldError>{t('Enter a positive USD amount.')}</FieldError>
      ) : null}
      <div className='flex flex-wrap gap-2'>
        <Button
          type='button'
          size='sm'
          disabled={
            save.isPending || limitInvalid || unchanged || needsKey
          }
          onClick={() => save.mutate()}
        >
          {save.isPending ? t('Saving...') : t('Save OpenAI key')}
        </Button>
        {stored?.configured ? (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            disabled={forget.isPending}
            onClick={() => setConfirmForget(true)}
          >
            {t('Remove key')}
          </Button>
        ) : null}
      </div>
      {stored?.configured ? (
        <FieldDescription>
          {t('An OpenAI admin key is stored for this account.')}
        </FieldDescription>
      ) : null}
      {accounts.isError ? (
        <FieldError>{t('Could not load the account channels')}</FieldError>
      ) : null}
      <ConfirmDialog
        open={confirmForget}
        onOpenChange={setConfirmForget}
        title={t('Remove the OpenAI admin key?')}
        desc={t(
          'The stored key is deleted and the row stops showing an API balance on the next collection.'
        )}
        confirmText={t('Remove key')}
        destructive
        handleConfirm={() => forget.mutate()}
        isLoading={forget.isPending}
      />
    </Field>
  )
}
