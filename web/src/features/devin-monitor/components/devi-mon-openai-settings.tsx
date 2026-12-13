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
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { useOpenAISettings } from '../lib/use-openai-settings'

export function DeviMonOpenAISettings(props: {
  email: string
  settings: ReturnType<typeof useOpenAISettings>
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const {
    accounts,
    stored,
    adminKey,
    setAdminKey,
    linked,
    setMode,
    keyRef,
    setRefDraft,
    limit,
    setLimitDraft,
    channelKeys,
    selected,
    limitInvalid,
  } = props.settings
  if (accounts.isError) {
    return <FieldError>{t('Could not load the account channels')}</FieldError>
  }
  return (
    <section className='min-w-0 space-y-3 border-t pt-4'>
      <div className='grid min-w-0 gap-3 min-[380px]:grid-cols-[minmax(0,1fr)_minmax(8rem,0.6fr)]'>
        <Field className='min-w-0 gap-1.5'>
          <FieldLabel htmlFor='openai-key-mode'>
            {t('OpenAI API balance')}
          </FieldLabel>
          <NativeSelect
            id='openai-key-mode'
            className='w-full'
            value={linked ? 'linked' : 'manual'}
            disabled={accounts.isPending}
            onChange={(event) => setMode(event.target.value)}
          >
            <NativeSelectOption value='manual'>
              {t('Manual')}
            </NativeSelectOption>
            <NativeSelectOption value='linked'>
              {t('Link a channel key')}
            </NativeSelectOption>
          </NativeSelect>
        </Field>
        <Field className='gap-1.5'>
          <FieldLabel htmlFor='devi-mon-openai-limit'>
            {t('Cycle credit (USD)')}
          </FieldLabel>
          <Input
            id='devi-mon-openai-limit'
            inputMode='decimal'
            disabled={accounts.isPending}
            value={limit}
            onChange={(e) => setLimitDraft(e.target.value)}
            aria-invalid={limitInvalid}
          />
          {limitInvalid && (
            <FieldError>{t('Enter a positive USD amount.')}</FieldError>
          )}
        </Field>
      </div>
      {linked && (
        <Field className='min-w-0 gap-1.5'>
          <FieldLabel htmlFor='openai-channel-key'>
            {t('Channel key')}
          </FieldLabel>
          <NativeSelect
            id='openai-channel-key'
            className='w-full max-w-full min-w-0'
            value={keyRef}
            disabled={channelKeys.isPending}
            onChange={(e) => setRefDraft(e.target.value)}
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
                {key.disabled && `(${t('Disabled')})`}{' '}
                {key.bound_email !== key.name && key.bound_email}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          {channelKeys.isError && (
            <FieldError>{t('Could not load the account channels')}</FieldError>
          )}
          {channelKeys.isSuccess && keyRef && !selected && (
            <FieldError>
              {t('The channel key changed. Reload the list.')}
            </FieldError>
          )}
          {channelKeys.data?.length === 0 && (
            <FieldDescription>{t('No keys found')}</FieldDescription>
          )}
        </Field>
      )}
      {accounts.isSuccess && (
        <Field className='gap-1.5'>
          <div className='flex items-center justify-between gap-3'>
            {stored?.configured ? (
              <span className='text-muted-foreground text-sm'>
                {t('An OpenAI admin key is stored for this account.')}
              </span>
            ) : (
              <FieldLabel htmlFor='devi-mon-openai-key'>
                {t('OpenAI admin key')}
              </FieldLabel>
            )}
            {(stored?.configured || stored?.channel_link) && (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                className='text-destructive shrink-0'
                onClick={props.onRemove}
              >
                {t('Remove key')}
              </Button>
            )}
          </div>
          {!stored?.configured && (
            <>
              <Input
                id='devi-mon-openai-key'
                type='password'
                autoComplete='new-password'
                spellCheck={false}
                placeholder='sk-admin-…'
                value={adminKey}
                onChange={(e) => setAdminKey(e.target.value)}
              />
              <FieldDescription>
                {linked
                  ? t(
                      'The linked channel shows the cycle balance. Organization costs are queried with the OpenAI admin key.'
                    )
                  : t(
                      'Paste an OpenAI admin key for this account. It is verified against the organization before it is stored and never shown again.'
                    )}
              </FieldDescription>
            </>
          )}
        </Field>
      )}
    </section>
  )
}
