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

import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { cn } from '@/lib/utils'

import type { QualityChannelView } from '../types'

type ChannelSwitcherProps = {
  channels: readonly QualityChannelView[]
  value: number | undefined
  onChange: (channelId: number) => void
}

function channelLabel(id: number, name: string, t: (key: string) => string) {
  if (id === 0) return t('Unattributed channel')
  return name || `#${id}`
}

export function ChannelSwitcher(props: ChannelSwitcherProps) {
  const { t } = useTranslation()
  const count = props.channels.length

  if (count === 0) {
    return (
      <span className='text-muted-foreground text-sm'>
        {t('No channels observed yet')}
      </span>
    )
  }
  if (count === 1) {
    const only = props.channels[0]
    return (
      <span
        className='ml-auto max-w-[50%] truncate text-xs font-medium'
        title={channelLabel(only.id, only.name, t)}
      >
        {channelLabel(only.id, only.name, t)}
      </span>
    )
  }
  const showTabs = count <= 3
  return (
    <>
      <NativeSelect
        className={cn('ml-auto max-w-[50%]', showTabs && '@min-[70rem]:hidden')}
        aria-label={t('Channel')}
        value={props.value ?? -2}
        onChange={(event) => props.onChange(Number(event.target.value))}
      >
        <NativeSelectOption value={-2}>{t('All channels')}</NativeSelectOption>
        {props.channels.map((channel) => (
          <NativeSelectOption key={channel.id} value={channel.id}>
            {channelLabel(channel.id, channel.name, t)}
          </NativeSelectOption>
        ))}
      </NativeSelect>
      {showTabs && (
        <Tabs
          className='ml-auto hidden max-w-full min-w-0 @min-[70rem]:flex'
          value={String(props.value ?? -2)}
          onValueChange={(value) => props.onChange(Number(value))}
        >
          <TabsList
            aria-label={t('Channel')}
            className='max-w-full flex-wrap justify-start gap-1 group-data-horizontal/tabs:h-auto'
          >
            <TabsTrigger className='h-7 flex-none px-2 text-xs' value='-2'>
              {t('All')}
            </TabsTrigger>
            {props.channels.map((channel) => (
              <TabsTrigger
                className='h-7 max-w-36 flex-none px-2 text-xs'
                key={channel.id}
                title={channelLabel(channel.id, channel.name, t)}
                value={String(channel.id)}
              >
                <span className='truncate'>
                  {channelLabel(channel.id, channel.name, t)}
                </span>
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      )}
    </>
  )
}
