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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldLabel,
  FieldError,
  FieldDescription,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { handleServerError } from '@/lib/handle-server-error'
import {
  requireServerSuccess,
  getServerErrorSources,
} from '@/lib/server-error-message'

import { manageMultiKeys } from '../../api'
import { ERROR_MESSAGES } from '../../constants'
import { channelsQueryKeys, addKeySchema, type AddKeyValues } from '../../lib'
import type { Channel } from '../../types'

export function AddKeyDialog(props: {
  channel: Channel
  onClose: () => void
  onAdded: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const independent = Boolean(props.channel.key_parent_id)
  const schema = addKeySchema(independent)
  const form = useForm<AddKeyValues>({
    resolver: zodResolver(schema),
    mode: 'onChange',
    defaultValues: { name: '', key: '', proxy: '' },
  })
  const add = useMutation({
    retry: false,
    gcTime: 0,
    mutationFn: async (data: AddKeyValues) =>
      requireServerSuccess(
        await manageMultiKeys({
          action: 'add_key',
          channel_id: props.channel.id,
          name: data.name,
          key: data.key,
          ...(independent ? { proxy: data.proxy } : {}),
        })
      ),
    onSuccess: () => {
      form.reset()
      props.onClose()
      props.onAdded()
      void client.invalidateQueries({ queryKey: channelsQueryKeys.all })
      void client.invalidateQueries({
        queryKey: ['upstream-subscription-channels'],
      })
      toast.success(t('Operation successful'))
    },
    onError: (err) => {
      if (
        getServerErrorSources(err).some(
          (item) =>
            item.message_key === 'Invalid or duplicate key' ||
            item.message === 'Invalid or duplicate key'
        )
      ) {
        form.setError(
          'key',
          { type: 'server', message: t('Invalid or duplicate key') },
          { shouldFocus: true }
        )
        return
      }
      handleServerError(err, t('Operation failed'))
    },
  })
  const { errors, isValid } = form.formState
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !add.isPending) props.onClose()
      }}
      title={t('Add key')}
      contentClassName='sm:max-w-md'
      description={props.channel.name}
      footer={
        <>
          <Button
            variant='outline'
            disabled={add.isPending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='add-channel-key'
            disabled={add.isPending || !isValid}
          >
            {t('Add')}
          </Button>
        </>
      }
    >
      <form
        id='add-channel-key'
        className='flex flex-col gap-4'
        onSubmit={form.handleSubmit((values) => add.mutate(values))}
      >
        <Field>
          <FieldLabel htmlFor='new-key-name'>{t('Name')}</FieldLabel>
          <Input
            id='new-key-name'
            autoComplete='off'
            maxLength={64}
            required={independent}
            aria-invalid={!!errors.name}
            aria-describedby={errors.name ? 'add-key-name-error' : undefined}
            {...form.register('name')}
          />
          {errors.name && (
            <FieldError id='add-key-name-error'>
              {t('Name is required')}
            </FieldError>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor='new-key-value'>{t('API Key')}</FieldLabel>
          <PasswordInput
            id='new-key-value'
            autoComplete='new-password'
            aria-invalid={!!errors.key}
            aria-describedby={errors.key ? 'add-key-value-error' : undefined}
            {...form.register('key')}
            onPaste={(e) => {
              if (/[\r\n]/.test(e.clipboardData.getData('text').trim())) {
                e.preventDefault()
                form.setValue('key', '', { shouldValidate: true })
              }
            }}
          />
          {errors.key && (
            <FieldError id='add-key-value-error'>
              {errors.key.type === 'server'
                ? errors.key.message
                : t('Enter a single key')}
            </FieldError>
          )}
        </Field>
        {independent && (
          <Field>
            <FieldLabel htmlFor='new-key-proxy'>
              {t('Proxy Address')}
            </FieldLabel>
            <PasswordInput
              id='new-key-proxy'
              autoComplete='off'
              aria-invalid={!!errors.proxy}
              {...form.register('proxy')}
            />
            {errors.proxy && (
              <FieldError>{t(ERROR_MESSAGES.INVALID_PROXY)}</FieldError>
            )}
            <FieldDescription>
              {t(
                'New keys start disabled. Test the connection and bind a subscription before enabling the key.'
              )}
            </FieldDescription>
          </Field>
        )}
      </form>
    </Dialog>
  )
}
