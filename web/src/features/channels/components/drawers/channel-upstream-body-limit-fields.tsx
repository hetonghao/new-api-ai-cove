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
import { useState } from 'react'
import { useWatch, type Control } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { ChannelFormValues } from '../../lib/channel-form'

const UNITS_PER_MIB = { KiB: 1024, MiB: 1, GiB: 1 / 1024 } as const
type BodyLimitUnit = keyof typeof UNITS_PER_MIB

type ChannelUpstreamBodyLimitFieldsProps = {
  readonly control: Control<ChannelFormValues>
  readonly disabled: boolean
}

export function ChannelUpstreamBodyLimitFields({
  control,
  disabled,
}: ChannelUpstreamBodyLimitFieldsProps) {
  const { t } = useTranslation()
  const [unit, setUnit] = useState<BodyLimitUnit>('MiB')
  const unitsPerMiB = UNITS_PER_MIB[unit]
  const limitMiB = useWatch({ control, name: 'upstream_body_limit_mib' })

  const bodyLimitActions = [
    { value: 'reject', label: t('Return 413') },
    { value: 'remind_compact', label: t('Prompt to compact') },
  ]
  return (
    <div className='grid gap-4 sm:grid-cols-2'>
      <FormField
        control={control}
        name='upstream_body_limit_mib'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Upstream request body limit')}</FormLabel>
            <div className='flex items-center gap-2'>
              <FormControl>
                <Input
                  {...field}
                  className='min-w-0 flex-1'
                  type='number'
                  inputMode={unit === 'GiB' ? 'decimal' : 'numeric'}
                  min={0}
                  step={unitsPerMiB}
                  max={4294967295 * unitsPerMiB}
                  placeholder='0'
                  value={field.value == null ? '' : field.value * unitsPerMiB}
                  onChange={(event) =>
                    field.onChange(
                      event.target.value === ''
                        ? null
                        : event.target.valueAsNumber / unitsPerMiB
                    )
                  }
                />
              </FormControl>
              <Select<BodyLimitUnit>
                value={unit}
                onValueChange={(nextUnit) => {
                  if (nextUnit !== null) setUnit(nextUnit)
                }}
                disabled={disabled}
              >
                <SelectTrigger className='shrink-0' aria-label={t('Unit')}>
                  <SelectValue>{unit}</SelectValue>
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {Object.keys(UNITS_PER_MIB).map((option) => (
                      <SelectItem key={option} value={option}>
                        {option}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <FormDescription>
              {t(
                'Measured after request processing. Leave blank or enter 0 to disable.'
              )}
              {unit !== 'MiB' && <> {t('Use increments of 1 MiB.')}</>}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={control}
        name='upstream_body_limit_action'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('When approaching the limit')}</FormLabel>
            <Select
              items={bodyLimitActions}
              value={field.value ?? 'reject'}
              onValueChange={field.onChange}
              disabled={disabled || !limitMiB}
            >
              <FormControl>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
              </FormControl>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {bodyLimitActions.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <FormDescription>
              {field.value === 'remind_compact'
                ? t(
                    'At 95%, ask the model to suggest compaction in supported chats. If the request or reminder cannot fit, return 413.'
                  )
                : t(
                    'Requests above the limit return 413 without being sent upstream.'
                  )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )
}
