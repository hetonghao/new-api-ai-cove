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
import type { Row } from '@tanstack/react-table'
import { Boxes, DollarSign, Download, Copy, Key, RefreshCw } from 'lucide-react'
import { useContext, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { manageMultiKeys } from '../api'
import {
  useChannelBalanceQueryable,
  useChannelModelFetchable,
} from '../hooks/use-task-plugin-option'
import {
  channelsQueryKeys,
  handleDeleteChannel,
  handleTestChannel,
  handleToggleChannelStatus,
  isChannelEnabled,
  isMultiKeyChannel,
} from '../lib'
import type { Channel } from '../types'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'
import { ChannelRowControls } from './channel-row-controls'
import { useChannels } from './channels-provider'

interface DataTableRowActionsProps {
  row: Row<Channel>
}

export function DataTableRowActions({ row }: DataTableRowActionsProps) {
  const { t } = useTranslation()
  const layout = useContext(ChannelRowActionsLayoutContext)
  const channel = row.original
  const modelFetchable = useChannelModelFetchable(channel)
  const balanceQueryable = useChannelBalanceQueryable(channel)
  const { setOpen, setCurrentRow, upstream } = useChannels()
  const queryClient = useQueryClient()
  const currentUser = useAuthStore((s) => s.auth.user)
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)
  const [isTesting, setIsTesting] = useState(false)
  const [isTogglingStatus, setIsTogglingStatus] = useState(false)

  const isEnabled = isChannelEnabled(channel)
  const isMultiKey = isMultiKeyChannel(channel)
  const merged = Boolean(channel.key_parent_id)
  const canOperate = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )
  const canEditSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )

  const handleEdit = () => {
    setCurrentRow(channel)
    setOpen('update-channel')
  }

  const handleTest = () => {
    setCurrentRow(channel)
    setOpen('test-channel')
  }

  const handleDirectTest = async () => {
    setIsTesting(true)
    try {
      await handleTestChannel(channel.id, { channelName: channel.name }, () => {
        queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      })
    } finally {
      setIsTesting(false)
    }
  }

  const handleQueryBalance = () => {
    setCurrentRow(channel)
    setOpen('balance-query')
  }

  const handleFetchModels = () => {
    setCurrentRow(channel)
    setOpen('fetch-models')
  }

  const handleManageOllamaModels = () => {
    setCurrentRow(channel)
    setOpen('ollama-models')
  }

  const handleCopy = () => {
    setCurrentRow(channel)
    setOpen('copy-channel')
  }

  const handleManageKeys = () => {
    setCurrentRow(
      merged
        ? {
            ...channel,
            id: channel.key_parent_id ?? channel.id,
            name: channel.multi_key_name || channel.name,
          }
        : channel
    )
    setOpen('multi-key-manage')
  }

  const handleToggleStatus = async () => {
    setIsTogglingStatus(true)
    try {
      await handleToggleChannelStatus(channel.id, channel.status, queryClient)
    } finally {
      setIsTogglingStatus(false)
    }
  }

  const toggleKeys = useMutation({
    retry: false,
    mutationFn: async () =>
      requireServerSuccess(
        await manageMultiKeys({
          channel_id: channel.id,
          action: isEnabled ? 'pause_keys' : 'resume_keys',
        })
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
      void queryClient.invalidateQueries({
        queryKey: ['upstream-subscriptions'],
      })
      void queryClient.invalidateQueries({ queryKey: ['coding-plan-schedule'] })
    },
  })
  const child = merged && !isMultiKey
  const onToggle = () => {
    if (merged && isMultiKey) toggleKeys.mutate()
    else void handleToggleStatus()
  }
  return (
    <>
      <ChannelRowControls
        card={layout === 'card'}
        enabled={isEnabled}
        onEdit={
          (!merged || canEditSensitive) && !child ? handleEdit : undefined
        }
        onQuickTest={handleDirectTest}
        testing={isTesting}
        onTest={handleTest}
        onToggle={onToggle}
        toggling={isTogglingStatus || toggleKeys.isPending}
        onDelete={merged ? undefined : () => setDeleteConfirmOpen(true)}
        canDelete={canEditSensitive}
      >
        {merged && !child && modelFetchable && (
          <DropdownMenuItem
            onClick={() => upstream.detectChannelUpdates(channel)}
          >
            {t('Upstream Updates')}
            <DropdownMenuShortcut>
              <RefreshCw size={16} />
            </DropdownMenuShortcut>
          </DropdownMenuItem>
        )}
        {!merged && (
          <>
            {/* Query Balance */}
            {balanceQueryable && (
              <DropdownMenuItem onClick={handleQueryBalance}>
                {t('Query Balance')}
                <DropdownMenuShortcut>
                  <DollarSign size={16} />
                </DropdownMenuShortcut>
              </DropdownMenuItem>
            )}

            {/* Fetch Models */}
            <DropdownMenuItem onClick={handleFetchModels}>
              {t('Fetch Models')}
              <DropdownMenuShortcut>
                <Download size={16} />
              </DropdownMenuShortcut>
            </DropdownMenuItem>

            {/* Detect Upstream Updates (only for fetchable channel types) */}
            {modelFetchable && (
              <DropdownMenuItem
                onClick={() => upstream.detectChannelUpdates(channel)}
              >
                {t('Upstream Updates')}
                <DropdownMenuShortcut>
                  <RefreshCw size={16} />
                </DropdownMenuShortcut>
              </DropdownMenuItem>
            )}

            {/* Ollama Models (only for Ollama channels) */}
            {channel.type === 4 && (
              <DropdownMenuItem onClick={handleManageOllamaModels}>
                {t('Manage Ollama Models')}
                <DropdownMenuShortcut>
                  <Boxes size={16} />
                </DropdownMenuShortcut>
              </DropdownMenuItem>
            )}

            <DropdownMenuSeparator />

            {/* Copy Channel */}
            <DropdownMenuItem
              disabled={!canEditSensitive}
              onClick={canEditSensitive ? handleCopy : undefined}
            >
              {t('Copy Channel')}
              <DropdownMenuShortcut>
                <Copy size={16} />
              </DropdownMenuShortcut>
            </DropdownMenuItem>
            {!canEditSensitive && (
              <DropdownMenuItem disabled className='text-xs normal-case'>
                {t('No permission to perform this action')}
              </DropdownMenuItem>
            )}
          </>
        )}
        {(isMultiKey || merged) && (
          <DropdownMenuItem
            disabled={!canOperate}
            onClick={canOperate ? handleManageKeys : undefined}
          >
            {t('Manage Keys')}
            <DropdownMenuShortcut>
              <Key size={16} />
            </DropdownMenuShortcut>
          </DropdownMenuItem>
        )}
      </ChannelRowControls>
      <ConfirmDialog
        open={deleteConfirmOpen}
        onOpenChange={setDeleteConfirmOpen}
        title={t('Delete Channel')}
        desc={t(
          'Are you sure you want to delete channel "{{name}}"? This action cannot be undone.',
          { name: channel.name }
        )}
        confirmText={t('Delete')}
        destructive
        handleConfirm={() => {
          if (!canEditSensitive) return
          handleDeleteChannel(channel.id, queryClient)
          setDeleteConfirmOpen(false)
        }}
      />
    </>
  )
}
