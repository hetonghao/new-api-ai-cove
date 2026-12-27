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
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel, FieldError } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { manageMultiKeys } from '../../api'
import {
  channelsQueryKeys,
  mergeKeysSchema,
  type MergeKeysValues,
} from '../../lib'
import type { Channel } from '../../types'

export function MergeKeysDialog(props: {
  channels: Channel[]
  onClose: () => void
  onMerged: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const form = useForm<MergeKeysValues>({
    mode: 'onChange',
    resolver: zodResolver(mergeKeysSchema),
    defaultValues: { name: '', source: '' },
  })
  const name = form.watch('name')
  const needsSource = Boolean(name.trim()) && !form.watch('source')
  const merge = useMutation({
    retry: false,
    mutationFn: async (values: MergeKeysValues) =>
      requireServerSuccess(
        await manageMultiKeys({
          channel_id: Number(values.source),
          channel_ids: props.channels.map((ch) => ch.id),
          name: values.name,
          action: 'merge_keys',
        })
      ),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: channelsQueryKeys.all })
      void client.invalidateQueries({ queryKey: ['coding-plan-schedule'] })
      void client.invalidateQueries({ queryKey: ['upstream-subscriptions'] })
      props.onMerged()
      toast.success(t('Operation successful'))
    },
    onError: (err) => handleServerError(err, t('Operation failed')),
  })
  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next && !merge.isPending) props.onClose()
      }}
      title={t('Merge into multi-key channel')}
      description={t(
        'Choose the models and mapping to use for all keys. Each key keeps its channel ID, proxy and subscription.'
      )}
      footer={
        <>
          <Button
            variant='outline'
            disabled={merge.isPending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            form='merge-channel-keys'
            type='submit'
            disabled={!form.formState.isValid || merge.isPending}
          >
            {t('Merge')}
          </Button>
        </>
      }
    >
      <form
        id='merge-channel-keys'
        onSubmit={form.handleSubmit((values) => merge.mutate(values))}
        className='flex flex-col gap-4'
      >
        <Field>
          <FieldLabel htmlFor='multi-key-name'>{t('Name')}</FieldLabel>
          <Input
            id='multi-key-name'
            maxLength={128}
            aria-invalid={!!form.formState.errors.name}
            aria-describedby={
              form.formState.errors.name ? 'merge-name-error' : undefined
            }
            {...form.register('name')}
          />
          {form.formState.errors.name && (
            <FieldError id='merge-name-error'>
              {t('Name is required')}
            </FieldError>
          )}
        </Field>
        <Controller
          control={form.control}
          name='source'
          render={({ field }) => (
            <RadioGroup
              aria-label={t('Model source')}
              aria-invalid={needsSource}
              aria-describedby={needsSource ? 'merge-source-error' : undefined}
              value={field.value}
              onValueChange={field.onChange}
            >
              {props.channels.map((channel) => (
                <Field
                  key={channel.id}
                  orientation='horizontal'
                  className='has-[[data-checked]]:border-primary items-start rounded-lg border p-3'
                >
                  <RadioGroupItem
                    value={String(channel.id)}
                    id={`model-source-${channel.id}`}
                    aria-label={`${channel.name} #${channel.id}`}
                  />
                  <div className='flex min-w-0 flex-1 flex-col gap-1'>
                    <FieldLabel
                      className='wrap-anywhere'
                      htmlFor={`model-source-${channel.id}`}
                    >
                      {channel.name} · #{channel.id}
                    </FieldLabel>
                    <div className='text-muted-foreground text-xs wrap-anywhere'>
                      {channel.models}
                    </div>
                    {channel.model_mapping && (
                      <div className='bg-muted rounded p-2 font-mono text-xs break-all whitespace-pre-wrap'>
                        {channel.model_mapping}
                      </div>
                    )}
                  </div>
                </Field>
              ))}
            </RadioGroup>
          )}
        />
        {needsSource && (
          <FieldError id='merge-source-error'>
            {t('Select a channel')}
          </FieldError>
        )}
      </form>
    </Dialog>
  )
}
