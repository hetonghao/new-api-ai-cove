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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useId } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { TitledCard } from '@/components/ui/titled-card'

import {
  deviMonQueryKey,
  deviMonSettingsKey,
  getDeviMonSettings,
  saveDeviMonSettings,
} from '../api'
import {
  deviMonSettingsSchema,
  type DeviMonSettings,
  type DeviMonState,
} from '../types'

export function DeviMonSettingsPanel(props: { readonly onClose: () => void }) {
  const { t } = useTranslation()
  const settings = useQuery({
    queryKey: deviMonSettingsKey,
    queryFn: ({ signal }) => getDeviMonSettings(signal),
    retry: false,
  })
  if (settings.isPending) return <LoadingState />
  if (!settings.data) {
    return (
      <ErrorState
        description={t('Failed to load the monitor settings')}
        onRetry={() => void settings.refetch()}
      />
    )
  }
  return <SettingsFormCard settings={settings.data} onClose={props.onClose} />
}

function SettingsFormCard(props: {
  readonly settings: DeviMonSettings
  readonly onClose: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const id = useId()
  const form = useForm<DeviMonSettings>({
    resolver: zodResolver(deviMonSettingsSchema),
    defaultValues: props.settings,
  })
  const { errors } = form.formState
  const save = useMutation({
    mutationFn: saveDeviMonSettings,
    onSuccess: async (saved) => {
      const query = { queryKey: deviMonQueryKey, exact: true }
      await queryClient.cancelQueries(query)
      queryClient.setQueryData(deviMonSettingsKey, saved)
      queryClient.setQueryData<DeviMonState>(
        deviMonQueryKey,
        (state) =>
          state && { ...state, card_warning_days: saved.card_warning_days }
      )
      void queryClient.invalidateQueries(query)
      form.reset(saved)
      toast.success(t('Settings saved'))
    },
  })

  return (
    <TitledCard
      title={t('Global settings')}
      disableHoverEffect
      className='max-w-xl'
    >
      <form
        className='space-y-4'
        noValidate
        onSubmit={form.handleSubmit((values) => save.mutate(values))}
      >
        <Field>
          <FieldLabel htmlFor={`${id}-interval`}>
            {t('Collection interval (minutes)')}
          </FieldLabel>
          <Input
            id={`${id}-interval`}
            className='max-w-32 tabular-nums'
            type='number'
            inputMode='numeric'
            min={15}
            max={10080}
            step={1}
            required
            disabled={save.isPending}
            aria-invalid={!!errors.interval_minutes}
            aria-describedby={`${id}-interval-help ${id}-interval-error`}
            {...form.register('interval_minutes', { valueAsNumber: true })}
          />
          <FieldDescription id={`${id}-interval-help`}>
            {t(
              '15 minutes to 7 days; default: 180 minutes. A 60-minute interval runs on the hour.'
            )}
          </FieldDescription>
          <FieldError id={`${id}-interval-error`}>
            {errors.interval_minutes &&
              t('Monitor interval must be between 15 and 10080 minutes')}
          </FieldError>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-card-warning`}>
            {t('Reset card warning threshold (days)')}
          </FieldLabel>
          <Input
            id={`${id}-card-warning`}
            className='max-w-32 tabular-nums'
            type='number'
            inputMode='decimal'
            min={0}
            step='any'
            required
            disabled={save.isPending}
            aria-invalid={!!errors.card_warning_days}
            aria-describedby={`${id}-card-warning-help ${id}-card-warning-error`}
            {...form.register('card_warning_days', { valueAsNumber: true })}
          />
          <FieldDescription id={`${id}-card-warning-help`}>
            {t(
              'If weekly quota remains and the next reset is less than this many days away, confirm before switching to Use card. Enter 0 to turn off this reminder.'
            )}
          </FieldDescription>
          <FieldError id={`${id}-card-warning-error`}>
            {errors.card_warning_days &&
              t('Enter a valid number of days, 0 or greater.')}
          </FieldError>
        </Field>
        <div className='flex items-center gap-2'>
          <Button type='submit' disabled={save.isPending}>
            {save.isPending ? t('Saving...') : t('Save changes')}
          </Button>
          <Button type='button' variant='ghost' onClick={props.onClose}>
            {t('Back to monitor')}
          </Button>
        </div>
      </form>
    </TitledCard>
  )
}
