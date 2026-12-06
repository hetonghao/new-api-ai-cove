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
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldLabel,
} from '@/components/ui/field'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { TitledCard } from '@/components/ui/titled-card'

import {
  getCodingPlanSchedule,
  saveCodingPlanSchedule,
  type CodingPlanPreview,
} from '../api'
import { CodingPlanPreviewRows } from './coding-plan-preview-rows'

const codingPlanScheduleKey = ['coding-plan-schedule'] as const

export function CodingPlanSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const id = useId()
  const [scope, setScope] = useState<{
    readonly group?: string
    readonly model?: string
  }>({})
  const [draft, setDraft] = useState<{
    enabled: boolean
    groupScoped: boolean
  } | null>(null)
  const preview = useQuery({
    queryKey: [...codingPlanScheduleKey, scope],
    queryFn: ({ signal }) => getCodingPlanSchedule(scope, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 30_000,
    retry: false,
  })
  const save = useMutation({
    mutationFn: saveCodingPlanSchedule,
    onSuccess: async ({ enabled, group_scoped }) => {
      const queries = { queryKey: codingPlanScheduleKey }
      await queryClient.cancelQueries(queries)
      queryClient.setQueriesData<CodingPlanPreview>(
        queries,
        (data) => data && { ...data, enabled, group_scoped }
      )
      setDraft(null)
      void queryClient.invalidateQueries(queries)
      void queryClient.invalidateQueries({
        queryKey: ['upstream-subscriptions'],
      })
      toast.success(t('Settings saved'))
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey: codingPlanScheduleKey })
    },
  })

  if (preview.isPending) return <LoadingState />
  if (!preview.data) {
    return (
      <ErrorState
        description={t('Failed to load Coding Plan scheduling')}
        onRetry={() => void preview.refetch()}
      />
    )
  }

  const data = preview.data
  const enabled = draft?.enabled ?? data.enabled
  const groupScoped = draft?.groupScoped ?? data.group_scoped ?? true
  const group = preview.isPlaceholderData
    ? (scope.group ?? data.group)
    : data.group
  const models = data.groups[group] ?? []
  const model = preview.isPlaceholderData
    ? (scope.model ?? models[0] ?? '')
    : data.model
  const canSave =
    (enabled !== data.enabled || groupScoped !== (data.group_scoped ?? true)) &&
    !save.isPending &&
    !preview.isPlaceholderData

  return (
    <div className='min-w-0 space-y-4'>
      <TitledCard
        title={t('Automatic scheduling')}
        className='max-w-xl'
        disableHoverEffect
      >
        <form
          className='max-w-xl space-y-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (canSave) save.mutate({ enabled, groupScoped })
          }}
        >
          <Field orientation='horizontal'>
            <FieldContent>
              <FieldLabel id={`${id}-enabled-label`} htmlFor={`${id}-enabled`}>
                {t('Enable global scheduling')}
              </FieldLabel>
              <FieldDescription id={`${id}-enabled-help`}>
                {t(
                  'Use quota windows to distribute traffic between Coding Plan subscriptions.'
                )}
              </FieldDescription>
            </FieldContent>
            <Switch
              id={`${id}-enabled`}
              aria-labelledby={`${id}-enabled-label`}
              aria-describedby={`${id}-enabled-help`}
              checked={enabled}
              disabled={save.isPending}
              onCheckedChange={(checked) => {
                if (save.isError) save.reset()
                setDraft({ enabled: checked, groupScoped })
              }}
            />
          </Field>
          <Field orientation='horizontal'>
            <FieldContent>
              <FieldLabel id={`${id}-scope-label`} htmlFor={`${id}-scope`}>
                {t('Calculate top-up within group and model')}
              </FieldLabel>
              <FieldDescription id={`${id}-scope-help`}>
                {t(
                  'When enabled, compare subscriptions in the same group, model and priority. Otherwise compare all enabled subscription channels.'
                )}
              </FieldDescription>
            </FieldContent>
            <Switch
              id={`${id}-scope`}
              aria-labelledby={`${id}-scope-label`}
              aria-describedby={`${id}-scope-help`}
              checked={groupScoped}
              disabled={save.isPending}
              onCheckedChange={(checked) => {
                if (save.isError) save.reset()
                setDraft({ enabled, groupScoped: checked })
              }}
            />
          </Field>
          {save.isError && (
            <p className='text-destructive text-sm' role='alert'>
              {t('Failed to save Coding Plan scheduling')}
            </p>
          )}
          <Button type='submit' disabled={!canSave}>
            {save.isPending ? t('Saving...') : t('Save changes')}
          </Button>
        </form>
      </TitledCard>
      <TitledCard
        title={t('Scheduling preview')}
        description={t(
          (data.group_scoped ?? true)
            ? 'Compare weights within the same channel priority.'
            : 'Global weights are calculated across all enabled subscription channels.'
        )}
        disableHoverEffect
      >
        {Object.keys(data.groups).length > 0 && (
          <div className='mb-4 grid grid-cols-1 gap-3 sm:max-w-lg sm:grid-cols-2'>
            <Field>
              <FieldLabel id={`${id}-group-label`} htmlFor={`${id}-group`}>
                {t('Group')}
              </FieldLabel>
              <Select
                value={group}
                onValueChange={(value) => {
                  if (value !== null) setScope({ group: value })
                }}
              >
                <SelectTrigger
                  id={`${id}-group`}
                  aria-labelledby={`${id}-group-label`}
                  className='w-full min-w-0'
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.keys(data.groups)
                    .sort()
                    .map((name) => (
                      <SelectItem key={name} value={name}>
                        {name}
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel id={`${id}-model-label`} htmlFor={`${id}-model`}>
                {t('Model')}
              </FieldLabel>
              <Select
                value={model}
                onValueChange={(value) => {
                  if (value !== null) setScope({ group, model: value })
                }}
              >
                <SelectTrigger
                  id={`${id}-model`}
                  aria-labelledby={`${id}-model-label`}
                  className='w-full min-w-0'
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {models.map((name) => (
                    <SelectItem key={name} value={name}>
                      {name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
        )}
        <CodingPlanPreviewRows
          rows={data.rows}
          loading={preview.isPlaceholderData}
        />
      </TitledCard>
    </div>
  )
}
