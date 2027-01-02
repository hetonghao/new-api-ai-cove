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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useMediaQuery } from '@/hooks'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { testChannel } from '../../api'
import { MULTI_KEY_STATUS } from '../../constants'
import { channelsQueryKeys } from '../../lib'
import type { KeyStatus, MultiKeyConfirmAction } from '../../types'
import { ChannelRowControls } from '../channel-row-controls'
import { ChannelTestDialog } from './channel-test-dialog'

export function MultiKeyTableRowActions(props: {
  channelId: number
  item: KeyStatus
  canTest: boolean
  canEdit: boolean
  merged: boolean
  toggling?: boolean
  onEdit: () => void
  onTested: (milliseconds?: number) => void
  onAction: (action: MultiKeyConfirmAction) => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [detailed, setDetailed] = useState(false)
  const card = useMediaQuery('(max-width: 767px)')
  const item = props.item
  const enabled = item.status === MULTI_KEY_STATUS.ENABLED
  const quarantined = item.status === MULTI_KEY_STATUS.QUARANTINED
  const target = item.key_ref
    ? { key_ref: item.key_ref, key_index: item.index }
    : undefined
  const test = useMutation({
    retry: false,
    mutationFn: async () => {
      if (!target) {
        throw new Error(t('The channel key changed. Reload the list.'))
      }
      return requireServerSuccess(
        await testChannel(props.channelId, undefined, target)
      )
    },
    onSuccess: (result) => {
      toast.success(t('Connection successful'))
      void client.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      props.onTested(result.data?.response_time)
    },
    onError: (error) => handleServerError(error, t('Channel test failed')),
  })
  const canTest = props.canTest && target && !quarantined
  return (
    <div className='flex justify-end'>
      <ChannelRowControls
        card={card}
        enabled={enabled}
        onQuickTest={canTest ? () => test.mutate() : undefined}
        testLabel={`${t('Test Connection')} #${item.index + 1}`}
        testing={test.isPending}
        onTest={canTest ? () => setDetailed(true) : undefined}
        onEdit={
          props.canEdit && item.policy && item.key_ref && !quarantined
            ? props.onEdit
            : undefined
        }
        onToggle={
          quarantined
            ? undefined
            : () =>
                props.onAction({
                  type: enabled ? 'disable' : 'enable',
                  keyIndex: item.index,
                })
        }
        toggling={props.toggling}
        canDelete={props.canEdit}
        onDelete={
          props.merged || quarantined
            ? undefined
            : () => props.onAction({ type: 'delete', keyIndex: item.index })
        }
      />
      {detailed && target && (
        <ChannelTestDialog
          open
          targetKey={target}
          targetName={item.policy?.name || `#${item.index + 1}`}
          onOpenChange={(next) => {
            setDetailed(next)
            if (!next) props.onTested()
          }}
        />
      )}
    </div>
  )
}
