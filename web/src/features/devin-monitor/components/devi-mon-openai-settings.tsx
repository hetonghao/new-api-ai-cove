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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import {
  deviMonOpenAIAccountsKey,
  deviMonChannelKeysQuery,
  getDeviMonChannelKeys,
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
  const [modeDraft, setModeDraft] = useState<'manual' | 'linked' | null>(null)
  const [refDraft, setRefDraft] = useState<string | null>(null)
  const [reuseDraft, setReuseDraft] = useState<boolean | null>(null)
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
  const savedLink = stored?.channel_link
  const linked = modeDraft ? modeDraft === 'linked' : Boolean(savedLink)
  const selectedRef = refDraft ?? savedLink?.key_ref ?? ''
  const reuse =
    linked && (reuseDraft ?? savedLink?.use_channel_key ?? !stored?.configured)
  const channelKeys = useQuery({
    queryKey: deviMonChannelKeysQuery,
    queryFn: ({ signal }) => getDeviMonChannelKeys(signal),
    enabled: props.open && linked,
    retry: false,
  })
  const selected = channelKeys.data?.find((key) => key.key_ref === selectedRef)
  const hasSeparateKey = stored?.configured && !savedLink?.use_channel_key
  const linkChanged =
    (linked ? selectedRef : '') !== (savedLink?.key_ref ?? '') ||
    reuse !== Boolean(savedLink?.use_channel_key)
  const resetDraft = () => {
    setAdminKey('')
    setLimitDraft(null)
    setModeDraft(null)
    setRefDraft(null)
    setReuseDraft(null)
  }
  const shownLimit =
    limitDraft ?? String(stored?.limit_usd ?? DEFAULT_LIMIT_USD)
  const limitValue = Number(shownLimit)
  const limitInvalid =
    shownLimit.trim() === '' || !Number.isFinite(limitValue) || limitValue <= 0
  const savedLimit = stored?.limit_usd ?? DEFAULT_LIMIT_USD
  // Without a stored credential an empty key cannot be saved at all, so the
  // limit alone only becomes saveable once a key exists.
  const needsKey = !reuse && adminKey.trim() === '' && !hasSeparateKey
  const unchanged =
    !linkChanged &&
    (reuse || adminKey.trim() === '') &&
    limitValue === savedLimit

  const refresh = () => {
    void client.invalidateQueries({ queryKey: deviMonOpenAIAccountsKey })
    void client.invalidateQueries({ queryKey: deviMonQueryKey })
  }

  const save = useMutation({
    mutationFn: () =>
      saveDeviMonOpenAIAccount(
        props.email,
        reuse ? '' : adminKey.trim(),
        limitValue,
        {
          key_ref: linked ? selectedRef : '',
          use_channel_key: reuse,
        }
      ),
    onSuccess: async () => {
      const storedKey = adminKey.trim() !== ''
      resetDraft()
      // Read the account now so the balance appears without waiting for the
      // next collection. A failed read must not undo the save.
      await refreshDeviMonAccount(props.email).catch(() =>
        toast.warning(t('Awaiting refresh'))
      )
      refresh()
      if (linkChanged) {
        toast.success(t('Operation successful'), { description: props.email })
        return
      }
      toast.success(
        storedKey
          ? t('OpenAI admin key saved')
          : t('OpenAI cycle credit saved'),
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
      resetDraft()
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
      <FieldLabel htmlFor='openai-key-mode'>
        {t('OpenAI API balance')}
      </FieldLabel>
      <NativeSelect
        className='w-full'
        id='openai-key-mode'
        value={linked ? 'linked' : 'manual'}
        disabled={accounts.isLoading || save.isPending || forget.isPending}
        onChange={(event) => {
          setModeDraft(event.target.value === 'linked' ? 'linked' : 'manual')
          setAdminKey('')
        }}
      >
        <NativeSelectOption value='manual'>{t('Manual')}</NativeSelectOption>
        <NativeSelectOption value='linked'>
          {t('Link a channel key')}
        </NativeSelectOption>
      </NativeSelect>
      {linked && (
        <>
          <FieldLabel htmlFor='openai-channel-key'>
            {t('Channel key')}
          </FieldLabel>
          <NativeSelect
            id='openai-channel-key'
            className='w-full max-w-full min-w-0'
            value={selectedRef}
            disabled={channelKeys.isLoading || save.isPending}
            onChange={(event) => setRefDraft(event.target.value)}
          >
            <NativeSelectOption value=''>
              {t('Select an OpenAI channel key')}
            </NativeSelectOption>
            {channelKeys.data?.map((key) => (
              <NativeSelectOption
                key={`${key.key_ref}-${key.index}`}
                value={key.key_ref}
                disabled={Boolean(
                  key.bound_email &&
                  key.bound_email.toLowerCase() !== props.email.toLowerCase()
                )}
              >
                {key.channel_name} · #{key.index + 1} {key.name}{' '}
                {key.disabled && `(${t('Disabled')})`} {key.bound_email}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          {channelKeys.isError && (
            <FieldError>{t('Could not load the account channels')}</FieldError>
          )}
          {channelKeys.isSuccess && !selected && selectedRef && (
            <FieldError>
              {t('The channel key changed. Reload the list.')}
            </FieldError>
          )}
          {channelKeys.data?.length === 0 && (
            <FieldDescription>{t('No keys found')}</FieldDescription>
          )}
          <div className='flex items-center justify-between gap-2'>
            <FieldLabel htmlFor='openai-channel-reuse'>
              {t('Use this key for organization costs')}
            </FieldLabel>
            <Switch
              id='openai-channel-reuse'
              checked={reuse}
              disabled={save.isPending}
              onCheckedChange={(next) => {
                setReuseDraft(next)
                setAdminKey('')
              }}
            />
          </div>
          <FieldDescription>
            {t(
              'For an inference key, use a separate admin key. The channel shows the subscription balance.'
            )}
          </FieldDescription>
          {reuse && hasSeparateKey && (
            <FieldDescription className='text-warning'>
              {t(
                'Saving replaces the stored admin key with the channel reference.'
              )}
            </FieldDescription>
          )}
        </>
      )}
      {!reuse && (
        <>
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
        </>
      )}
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
            save.isPending ||
            forget.isPending ||
            !accounts.isSuccess ||
            limitInvalid ||
            unchanged ||
            needsKey ||
            (linked && !selected)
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
            disabled={forget.isPending || save.isPending}
            onClick={() => setConfirmForget(true)}
          >
            {t('Remove key')}
          </Button>
        ) : null}
      </div>
      {hasSeparateKey && !reuse ? (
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
