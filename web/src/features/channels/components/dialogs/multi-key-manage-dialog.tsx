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
import {
  Loader2,
  RefreshCw,
  Trash2,
  Power,
  PowerOff,
  MoreHorizontal,
  Split,
} from 'lucide-react'
import { useState, useEffect, useMemo, useRef } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { PasswordInput } from '@/components/password-input'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Field,
  FieldLabel,
  FieldDescription,
  FieldError,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  deviMonChannelKeysQuery,
  getDeviMonChannelKeys,
} from '@/features/devin-monitor/api'
import { listUpstreamSubscriptions } from '@/features/upstream-subscriptions/api'
import { toIntlLocale } from '@/i18n/languages'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import {
  getServerMessage,
  requireServerSuccess,
  translateServerText,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  getChannel,
  getMultiKeyStatus,
  manageMultiKeys,
  enableMultiKey,
  disableMultiKey,
  deleteMultiKey,
  enableAllMultiKeys,
  disableAllMultiKeys,
  deleteDisabledMultiKeys,
} from '../../api'
import {
  CHANNEL_TYPE_TASK_PLUGIN,
  ERROR_MESSAGES,
  MULTI_KEY_FILTER_OPTIONS,
} from '../../constants'
import {
  channelsQueryKeys,
  formatTimestamp,
  getMultiKeyStatusConfig,
  getMultiKeyConfirmMessage,
  invalidateCodingPlanQueries,
  isDestructiveAction,
  parseChannelSettings,
} from '../../lib'
import { formatChannelBalanceSummary } from '../../lib/channel-balance'
import { createChannelFieldUpdateScheduler } from '../../lib/channel-field-update'
import {
  channelKeyPolicySchema,
  storedChannelKeySchema,
  type ChannelKeyPolicy,
} from '../../lib/channel-form'
import type {
  KeyStatus,
  MultiKeyConfirmAction,
  MultiKeyManageParams,
} from '../../types'
import { ChannelBalanceDetails } from '../channel-balance-details'
import { ChannelResponseBadge } from '../channel-response-badge'
import { useChannels } from '../channels-provider'
import { NumericSpinnerInput } from '../numeric-spinner-input'
import { AddKeyDialog } from './add-key-dialog'
import { KeySubscription, KeyAutomaticWeight } from './key-subscription'
import { KeyUsageCell } from './key-usage-cell'
import { StatisticsCard } from './multi-key-statistics-card'
import { MultiKeyTableRowActions } from './multi-key-table-row-actions'

type MultiKeyManageDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

const MULTI_KEY_COLUMN_VISIBILITY_STORAGE_KEY =
  'channel-keys:column-visibility'

type ColumnVisibility = Record<string, boolean>

function readMultiKeyColumnVisibility(): ColumnVisibility {
  if (typeof window === 'undefined') return {}
  try {
    const raw = window.localStorage.getItem(
      MULTI_KEY_COLUMN_VISIBILITY_STORAGE_KEY
    )
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return {}
    }
    return Object.fromEntries(
      Object.entries(parsed).filter((entry) => typeof entry[1] === 'boolean')
    ) as ColumnVisibility
  } catch {
    return {}
  }
}

export function MultiKeyManageDialog({
  open,
  onOpenChange,
}: MultiKeyManageDialogProps) {
  const { t, i18n } = useTranslation()
  const { currentRow, sensitiveVisible } = useChannels()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  // A plugin channel queries the balance of each key.
  const keyBalances =
    currentRow?.type === CHANNEL_TYPE_TASK_PLUGIN
      ? currentRow.balance_detail?.keys
      : undefined
  const queryClient = useQueryClient()
  const currentUser = useAuthStore((s) => s.auth.user)
  const merged = Boolean(currentRow?.key_parent_id)
  const showPlans =
    open &&
    merged &&
    currentRow?.type === 58 &&
    currentUser?.role === ROLE.SUPER_ADMIN &&
    sensitiveVisible
  const plans = useQuery({
    queryKey: ['upstream-subscriptions'],
    queryFn: ({ signal }) => listUpstreamSubscriptions(signal),
    enabled: showPlans,
    retry: false,
    refetchInterval: showPlans ? 30_000 : false,
  })
  const showBalances =
    open &&
    currentUser?.role === ROLE.SUPER_ADMIN &&
    currentRow?.type === 1 &&
    sensitiveVisible
  const devinKeys = useQuery({
    queryKey: merged
      ? deviMonChannelKeysQuery
      : [...deviMonChannelKeysQuery, currentRow?.id],
    queryFn: ({ signal }) =>
      getDeviMonChannelKeys(signal, merged ? undefined : currentRow?.id),
    enabled: showBalances,
    retry: false,
  })
  const linkedKeys = new Map(
    devinKeys.data
      ?.filter((item) => showBalances && item.bound_email)
      .map((item) => [item.key_ref, item])
  )
  const canEditSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )
  const canTest = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )

  // Data state
  const [isLoading, setIsLoading] = useState(false)
  const [keys, setKeys] = useState<KeyStatus[]>([])
  const [editing, setEditing] = useState<KeyStatus | null>(null)
  const [adding, setAdding] = useState(false)
  const [retryLimit, setRetryLimit] = useState<number | null>(null)
  const [autoWeight, setAutoWeight] = useState<boolean>()
  const [mode, setMode] = useState(currentRow?.channel_info?.multi_key_mode)
  const [retryDraft, setRetryDraft] = useState<string | null>(null)
  const requestVersion = useRef(0)
  const [currentPage, setCurrentPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [total, setTotal] = useState(0)
  const [totalPages, setTotalPages] = useState(0)
  const [enabledCount, setEnabledCount] = useState(0)
  const [manualDisabledCount, setManualDisabledCount] = useState(0)
  const [autoDisabledCount, setAutoDisabledCount] = useState(0)

  // UI state
  const [statusFilter, setStatusFilter] = useState<number | null>(null)
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibility>(
    readMultiKeyColumnVisibility
  )
  const [pendingToggleKeyRef, setPendingToggleKeyRef] = useState<string | null>(
    null
  )
  const [confirmAction, setConfirmAction] =
    useState<MultiKeyConfirmAction | null>(null)
  const [isPerformingAction, setIsPerformingAction] = useState(false)
  // A confirmed action reloads the table, which can remove the button that
  // asked for it. Focus then comes back into this dialog rather than to
  // whatever opened the dialog, so the next Escape closes only this dialog.
  const confirmOpenerRef = useRef<HTMLElement | null>(null)
  const bodyRef = useRef<HTMLDivElement>(null)

  const openConfirm = (action: MultiKeyConfirmAction) => {
    const opener = document.activeElement
    confirmOpenerRef.current = opener instanceof HTMLElement ? opener : null
    setConfirmAction(action)
  }

  const setColumnVisible = (id: string, visible: boolean) => {
    const next = { ...columnVisibility, [id]: visible }
    setColumnVisibility(next)
    try {
      window.localStorage.setItem(
        MULTI_KEY_COLUMN_VISIBILITY_STORAGE_KEY,
        JSON.stringify(next)
      )
    } catch {
      // Storage can be unavailable in private mode; table controls still work.
    }
  }

  const getConfirmFinalFocus = () => {
    const opener = confirmOpenerRef.current
    return opener && bodyRef.current?.contains(opener)
      ? opener
      : bodyRef.current
  }

  // Reset and load data when dialog opens
  useEffect(() => {
    requestVersion.current++
    if (open && currentRow) {
      setAdding(false)
      setEditing(null)
      setRetryDraft(null)
      setRetryLimit(null)
      setAutoWeight(undefined)
      setMode(currentRow.channel_info?.multi_key_mode)
      setKeys([])
      setCurrentPage(1)
      setStatusFilter(null)
      loadKeyStatus(1, pageSize, null)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, currentRow?.id])

  const loadKeyStatus = async (
    page: number = currentPage,
    size: number = pageSize,
    status: number | null = statusFilter,
    refreshMetrics = false
  ) => {
    if (!currentRow) return

    const version = ++requestVersion.current
    if (!refreshMetrics) setIsLoading(true)
    try {
      const response = await getMultiKeyStatus(
        currentRow.id,
        page,
        size,
        status === null ? undefined : status
      )

      if (version !== requestVersion.current) return
      if (response.success && response.data) {
        if (refreshMetrics) {
          const fresh = new Map(
            response.data.keys.map((key) => [key.key_ref, key])
          )
          setKeys((rows) =>
            rows.map((row) => {
              const updated = fresh.get(row.key_ref)
              if (!updated) return row
              return {
                ...row,
                response_time: updated.response_time,
                test_time: updated.test_time,
                renewal_multiplier: updated.renewal_multiplier,
                balance_exhausted: updated.balance_exhausted,
              }
            })
          )
          return
        }
        setRetryLimit(merged ? null : (response.data.multi_key_retries ?? null))
        setAutoWeight(response.data.auto_key_weight)
        setMode(
          response.data.multi_key_mode ||
            currentRow.channel_info?.multi_key_mode
        )
        setKeys(response.data.keys || [])
        setTotal(response.data.total || 0)
        setCurrentPage(response.data.page || 1)
        setPageSize(response.data.page_size || 10)
        setTotalPages(response.data.total_pages || 0)
        setEnabledCount(response.data.enabled_count || 0)
        setManualDisabledCount(response.data.manual_disabled_count || 0)
        setAutoDisabledCount(response.data.auto_disabled_count || 0)
      } else {
        handleServerError(response, t('Failed to load key status'))
      }
    } catch (error: unknown) {
      if (version === requestVersion.current) {
        handleServerError(error, t('Failed to load key status'))
      }
    } finally {
      if (version === requestVersion.current) setIsLoading(false)
    }
  }

  const { mutate: saveSettings, isPending: saving } = useMutation({
    gcTime: 0,
    retry: false,
    scope: { id: `channel-keys:${currentRow?.id}` },
    mutationFn: (params: MultiKeyManageParams) => manageMultiKeys(params),
    onSuccess: async (response, params) => {
      if (!response.success) {
        handleServerError(response, t('Operation failed'))
        return
      }
      if (params.action === 'update_key_retries') setRetryDraft(null)
      setEditing(null)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
      void queryClient.invalidateQueries({ queryKey: deviMonChannelKeysQuery })
      if (merged) invalidateCodingPlanQueries(queryClient)
      toast.success(t('Operation successful'))
      await loadKeyStatus()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const handleStatusFilterChange = (value: string) => {
    const newFilter = value === 'all' ? null : Number.parseInt(value)
    setStatusFilter(newFilter)
    setCurrentPage(1)
    loadKeyStatus(1, pageSize, newFilter)
  }

  const handlePageChange = (newPage: number) => {
    setCurrentPage(newPage)
    loadKeyStatus(newPage, pageSize)
  }

  const executeAction = async (action: MultiKeyConfirmAction) => {
    if (!currentRow) return
    if (
      !canEditSensitive &&
      (action.type === 'delete' || action.type === 'delete-disabled')
    ) {
      return
    }

    setIsPerformingAction(true)
    if (action.type === 'enable' || action.type === 'disable') {
      setPendingToggleKeyRef(action.keyRef ?? null)
    }
    try {
      const { type, keyIndex } = action
      let response

      // Execute the appropriate action
      if (type === 'enable' && keyIndex !== undefined) {
        response = await enableMultiKey(currentRow.id, keyIndex, action.keyRef)
      } else if (type === 'disable' && keyIndex !== undefined) {
        response = await disableMultiKey(currentRow.id, keyIndex, action.keyRef)
      } else if (type === 'delete' && keyIndex !== undefined) {
        response = await deleteMultiKey(currentRow.id, keyIndex, action.keyRef)
      } else if (type === 'split' && canEditSensitive && merged) {
        response = await manageMultiKeys({
          channel_id: currentRow.id,
          action: 'split_keys',
        })
      } else if (type === 'enable-all') {
        response = await enableAllMultiKeys(currentRow.id)
      } else if (type === 'disable-all') {
        response = await disableAllMultiKeys(currentRow.id)
      } else if (type === 'delete-disabled') {
        response = await deleteDisabledMultiKeys(currentRow.id)
      }

      if (response?.success) {
        void queryClient.invalidateQueries({
          queryKey: deviMonChannelKeysQuery,
        })
        toast.success(getServerMessage(response) || t('Operation successful'))
        queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
        if (merged) {
          void queryClient.invalidateQueries({
            queryKey: ['upstream-subscriptions'],
          })
        }
        // A plugin channel's edit drawer lists the same lines beside this dialog.
        queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.pluginCredentials(currentRow.id),
        })

        if (type === 'split') {
          onOpenChange(false)
          return
        }
        // Reload data - reset to page 1 for bulk actions
        const isBulkAction = type.includes('all') || type === 'delete-disabled'
        if (isBulkAction) {
          setCurrentPage(1)
          loadKeyStatus(1, pageSize)
        } else {
          loadKeyStatus(currentPage, pageSize)
        }
      } else {
        handleServerError(response, t('Operation failed'))
      }
    } catch (error: unknown) {
      handleServerError(error, t('Operation failed'))
    } finally {
      setIsPerformingAction(false)
      setPendingToggleKeyRef(null)
    }
  }

  const performAction = async () => {
    if (!confirmAction) return
    await executeAction(confirmAction)
    setConfirmAction(null)
  }

  const renderStatusBadge = (status: number) => {
    const config = getMultiKeyStatusConfig(status)
    return (
      <StatusBadge
        label={t(config.label)}
        variant={config.variant}
        showDot
        copyable={false}
      />
    )
  }

  const formatKeyTimestamp = (timestamp?: number) => {
    if (!timestamp) return '-'
    return formatTimestamp(timestamp)
  }

  if (!currentRow) return null
  const boundPlatform = plans.data?.find((sub) =>
    keys.some((item) => item.channel_id === sub.channel_id)
  )?.platform

  const renderRoutingField = (key: KeyStatus, field: 'priority' | 'weight') => {
    if (!key.policy) return '–'
    const value = key.policy[field]
    if (!canEditSensitive || !key.key_ref) return value
    return (
      <KeyRoutingField
        merged={merged}
        channelId={currentRow.id}
        index={key.index}
        keyRef={key.key_ref}
        field={field}
        value={value}
        disabled={saving}
        onSaved={
          field === 'priority' && autoWeight
            ? () =>
                void loadKeyStatus(currentPage, pageSize, statusFilter, true)
            : undefined
        }
        onChange={(next) => {
          setKeys((rows) =>
            rows.map((row) =>
              row.index === key.index &&
              row.key_ref === key.key_ref &&
              row.policy
                ? { ...row, policy: { ...row.policy, [field]: next } }
                : row
            )
          )
        }}
      />
    )
  }

  const weightDescription = (key: KeyStatus) => {
    if (key.balance_exhausted) return t('Balance exhausted · Routing paused')
    if (!key.renewal_multiplier || !key.policy) return t('Manual weight')
    return t('Effective weight: {{weight}} ({{factor}}×)', {
      weight: key.renewal_multiplier * key.policy.weight,
      factor: key.renewal_multiplier,
    })
  }

  const retryInvalid =
    retryDraft !== null &&
    (!/^\d+$/.test(retryDraft) || Number(retryDraft) > 100)
  const modeLabels = {
    random: t('Random'),
    polling: t('Polling'),
    weighted: t('Priority and weight'),
  }
  const hideableColumns = [
    { id: 'index', label: t('Channel key') },
    { id: 'status', label: t('Status') },
    { id: 'priority', label: t('Priority') },
    { id: 'weight', label: t('Weight') },
    { id: 'used', label: t('Used') },
    { id: 'response', label: t('Response') },
    ...(showPlans
      ? [{ id: 'codingPlan', label: t('Coding Plan') }]
      : []),
    ...(keyBalances ? [{ id: 'balance', label: t('Balance') }] : []),
  ]

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!saving) onOpenChange(next)
        }}
        title={
          <>
            {t('Multi-Key Management')}
            <StatusBadge
              label={currentRow.name}
              variant='neutral'
              copyable={false}
            />
            {mode && (
              <StatusBadge
                label={modeLabels[mode]}
                variant='neutral'
                copyable={false}
              />
            )}
          </>
        }
        description={t(
          'Manage multi-key status and configuration for this channel'
        )}
        contentClassName='flex max-h-[min(90dvh,var(--dialog-available-height))] flex-col sm:max-w-[calc(100vw-2rem)]'
        titleClassName='flex min-w-0 flex-wrap items-center gap-2 pr-6'
        contentHeight='min(80vh, 780px)'
        bodyClassName='space-y-4'
      >
        <div ref={bodyRef} className='flex min-w-0 flex-col space-y-3'>
          {/* Statistics */}
          <div className='hidden shrink-0 grid-cols-3 gap-3 sm:grid'>
            <StatisticsCard
              label={t('Enabled')}
              count={enabledCount}
              total={total}
            />
            <StatisticsCard
              label={t('Manual Disabled')}
              count={manualDisabledCount}
              total={total}
            />
            <StatisticsCard
              label={t('Auto Disabled')}
              count={autoDisabledCount}
              total={total}
            />
          </div>

          {retryLimit !== null && (
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='space-y-1'>
                <FieldLabel htmlFor='channel-key-retries'>
                  {t('Retries within this channel')}
                </FieldLabel>
                <FieldDescription>
                  {t(
                    'Try unused keys before switching channels. Set 0 to skip.'
                  )}
                </FieldDescription>
              </div>
              <div className='flex items-center gap-2'>
                <Input
                  id='channel-key-retries'
                  type='number'
                  min={0}
                  max={100}
                  className='w-20 tabular-nums'
                  value={retryDraft ?? retryLimit}
                  disabled={!canEditSensitive || saving}
                  aria-invalid={retryInvalid}
                  onChange={(event) => setRetryDraft(event.target.value)}
                />
                {canEditSensitive && (
                  <Button
                    type='button'
                    size='sm'
                    disabled={
                      saving ||
                      retryInvalid ||
                      retryDraft === null ||
                      Number(retryDraft) === retryLimit
                    }
                    onClick={() =>
                      saveSettings({
                        channel_id: currentRow.id,
                        action: 'update_key_retries',
                        multi_key_retries: Number(retryDraft),
                      })
                    }
                  >
                    {t('Save')}
                  </Button>
                )}
              </div>
              {retryInvalid && (
                <p role='alert' className='text-destructive text-xs'>
                  {t('Enter an integer from 0 to 100.')}
                </p>
              )}
            </div>
          )}
          {autoWeight !== undefined && (
            <div className='flex items-center justify-between gap-4 pr-3'>
              <div className='space-y-1'>
                <FieldLabel htmlFor='key-renewal-weight'>
                  {t('Automatic weight')}
                </FieldLabel>
                <FieldDescription id='key-renewal-description'>
                  {mode === 'weighted'
                    ? t(
                        'Linked ChatGPT keys get up to 30× weight as renewal approaches. Lower usage can add a boost in the last 6 days. Keys with no balance are skipped.'
                      )
                    : t(
                        'Save the channel with the Priority and weight strategy to enable automatic weighting.'
                      )}
                </FieldDescription>
              </div>
              <Switch
                id='key-renewal-weight'
                aria-label={t('Automatic weight')}
                aria-describedby='key-renewal-description'
                checked={autoWeight && mode === 'weighted'}
                disabled={
                  !canEditSensitive ||
                  mode !== 'weighted' ||
                  saving ||
                  isLoading
                }
                onCheckedChange={(checked) =>
                  saveSettings({
                    channel_id: currentRow.id,
                    action: 'update_auto_key_weight',
                    auto_key_weight: checked,
                  })
                }
              />
            </div>
          )}
          {devinKeys.isError && (
            <p role='alert' className='text-destructive text-sm'>
              {t('Could not load the account channels')}
            </p>
          )}
          <Separator className='shrink-0' />

          {/* Toolbar */}
          <div className='flex shrink-0 flex-wrap items-center justify-between gap-2'>
            <Select
              items={MULTI_KEY_FILTER_OPTIONS.map((option) => ({
                value: option.value,
                label: t(option.label),
              }))}
              value={statusFilter === null ? 'all' : statusFilter.toString()}
              onValueChange={(v) => v !== null && handleStatusFilterChange(v)}
            >
              <SelectTrigger className='w-40'>
                <SelectValue placeholder={t('All Status')} />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {MULTI_KEY_FILTER_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {t(option.label)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            <div className='flex flex-wrap items-center gap-2'>
              {canEditSensitive &&
                (currentRow.type === 1 || currentRow.type === 58) && (
                  <Button size='sm' onClick={() => setAdding(true)}>
                    {t('Add key')}
                  </Button>
                )}
              <Button
                variant='outline'
                size='sm'
                aria-label={t('Refresh')}
                onClick={() => {
                  void loadKeyStatus()
                  if (showPlans) void plans.refetch()
                  void queryClient.invalidateQueries({
                    queryKey: deviMonChannelKeysQuery,
                  })
                }}
                disabled={isLoading}
              >
                <RefreshCw className='h-4 w-4' />
              </Button>

              <DropdownMenu modal={false}>
                <DropdownMenuTrigger
                  render={
                    <Button
                      variant='outline'
                      size='sm'
                      aria-label={t('View')}
                    />
                  }
                >
                  {t('View')}
                </DropdownMenuTrigger>
                <DropdownMenuContent align='end' className='w-[150px]'>
                  <DropdownMenuGroup>
                    <DropdownMenuLabel>
                      {t('Toggle columns')}
                    </DropdownMenuLabel>
                    {hideableColumns.map((column) => (
                      <DropdownMenuCheckboxItem
                        key={column.id}
                        className='capitalize'
                        checked={columnVisibility[column.id] !== false}
                        onCheckedChange={(value) =>
                          setColumnVisible(column.id, !!value)
                        }
                      >
                        {column.label}
                      </DropdownMenuCheckboxItem>
                    ))}
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>

              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      variant='outline'
                      size='icon-sm'
                      aria-label={t('More actions')}
                    />
                  }
                >
                  <MoreHorizontal />
                </DropdownMenuTrigger>
                <DropdownMenuContent align='end'>
                  {manualDisabledCount + autoDisabledCount > 0 && (
                    <DropdownMenuItem
                      onClick={() => openConfirm({ type: 'enable-all' })}
                    >
                      {t('Enable All')}
                      <DropdownMenuShortcut>
                        <Power />
                      </DropdownMenuShortcut>
                    </DropdownMenuItem>
                  )}
                  {enabledCount > 0 && (
                    <DropdownMenuItem
                      onClick={() => openConfirm({ type: 'disable-all' })}
                    >
                      {t('Disable All')}
                      <DropdownMenuShortcut>
                        <PowerOff />
                      </DropdownMenuShortcut>
                    </DropdownMenuItem>
                  )}
                  {merged && canEditSensitive && (
                    <DropdownMenuItem
                      onClick={() => openConfirm({ type: 'split' })}
                    >
                      {t('Split into individual channels')}
                      <DropdownMenuShortcut>
                        <Split />
                      </DropdownMenuShortcut>
                    </DropdownMenuItem>
                  )}
                  {!merged && autoDisabledCount > 0 && (
                    <DropdownMenuItem
                      className='text-destructive focus:text-destructive'
                      disabled={!canEditSensitive}
                      onClick={() => openConfirm({ type: 'delete-disabled' })}
                    >
                      {t('Delete Auto-Disabled')}
                      <DropdownMenuShortcut>
                        <Trash2 />
                      </DropdownMenuShortcut>
                    </DropdownMenuItem>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          </div>
          {!canEditSensitive && (
            <p className='text-muted-foreground text-xs'>
              {t('No permission to perform this action')}
            </p>
          )}

          {/* Table */}
          <div className='min-h-48 flex-1 overflow-auto rounded-md border'>
            {isLoading && (
              <div className='flex items-center justify-center py-12'>
                <Loader2 className='text-muted-foreground h-8 w-8 animate-spin' />
              </div>
            )}
            {!isLoading && keys.length === 0 && (
              <div className='text-muted-foreground py-12 text-center'>
                {t('No keys found')}
              </div>
            )}
            {!isLoading && !(keys.length === 0) && (
              <StaticDataTable
                className='rounded-none border-0'
                tableClassName='md:min-w-[820px] max-md:block max-md:[&_thead]:sr-only max-md:[&_tbody]:block max-md:[&_tr]:grid max-md:[&_tr]:h-auto! max-md:[&_tr]:grid-cols-2 max-md:[&_tr]:items-start max-md:[&_td]:whitespace-normal max-md:[&_td:nth-child(n+7)]:col-span-full max-md:[&_td:nth-child(even)]:text-right'
                data={keys}
                getRowKey={(key) => `${key.index}:${key.key_ref ?? ''}`}
                columns={([
                  {
                    id: 'index',
                    header: t('Channel key'),
                    cellClassName: 'max-w-52 whitespace-normal break-words',
                    cell: (key) => (
                      <div>
                        <div className='font-medium'>
                          {key.policy?.name || `#${key.index + 1}`}
                        </div>
                        <div className='text-muted-foreground text-xs'>
                          {key.policy?.name &&
                            `#${key.channel_id ?? key.index + 1} · `}
                          {sensitiveVisible && key.key_preview}
                          {key.has_proxy && (
                            <span> · {t('Proxy Address')}</span>
                          )}
                        </div>
                      </div>
                    ),
                  },
                  {
                    id: 'status',
                    header: t('Status'),
                    className: 'w-32',
                    cell: (key) => {
                      const reason = key.reason
                        ? translateServerText(t, key.reason)
                        : ''
                      const content = (
                        <div className='space-y-1'>
                          {renderStatusBadge(key.status)}
                          {key.policy && (
                            <div className='text-muted-foreground text-xs'>
                              {key.policy.skip_auto_disable
                                ? t('Auto-disable disabled')
                                : t('Auto-disable enabled')}
                            </div>
                          )}
                        </div>
                      )
                      if (!reason && !key.disabled_time) return content
                      return (
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <div
                                tabIndex={0}
                                className='focus-visible:ring-ring w-fit cursor-default rounded-sm outline-none focus-visible:ring-2'
                              />
                            }
                          >
                            {content}
                          </TooltipTrigger>
                          <TooltipContent
                            role='tooltip'
                            side='top'
                            align='start'
                            className='max-w-72 flex-col items-start gap-1 text-left'
                          >
                            {reason && (
                              <span className='break-words'>{reason}</span>
                            )}
                            {key.disabled_time && (
                              <span className='opacity-80'>
                                {formatKeyTimestamp(key.disabled_time)}
                              </span>
                            )}
                          </TooltipContent>
                        </Tooltip>
                      )
                    },
                  },
                  {
                    id: 'priority',
                    header: t('Priority'),
                    cell: (key) => (
                      <div className='space-y-1'>
                        <div className='text-muted-foreground text-xs md:hidden'>
                          {t('Priority')}
                        </div>
                        {renderRoutingField(key, 'priority')}
                      </div>
                    ),
                  },
                  {
                    id: 'weight',
                    header: t('Weight'),
                    cell: (key) => (
                      <div className='space-y-1'>
                        <div className='text-muted-foreground text-xs md:hidden'>
                          {t('Weight')}
                        </div>
                        {renderRoutingField(key, 'weight')}
                        {showPlans && (
                          <KeyAutomaticWeight
                            subscription={plans.data?.find(
                              (item) => item.channel_id === key.channel_id
                            )}
                          />
                        )}
                        {autoWeight &&
                          mode === 'weighted' &&
                          key.status === 1 &&
                          key.policy && (
                            <div className='text-muted-foreground text-xs tabular-nums'>
                              {weightDescription(key)}
                            </div>
                          )}
                      </div>
                    ),
                  },
                  {
                    id: 'used',
                    header: t('Used'),
                    cell: (key) => (
                      <div className='flex min-w-0 flex-col items-start gap-1'>
                        <span className='text-muted-foreground text-xs md:hidden'>
                          {t('Used')}
                        </span>
                        <KeyUsageCell
                          item={key}
                          visible={sensitiveVisible}
                          account={linkedKeys.get(key.key_ref ?? '')}
                        />
                      </div>
                    ),
                  },
                  {
                    id: 'response',
                    header: t('Response'),
                    cell: (key) => (
                      <div title={formatKeyTimestamp(key.test_time)}>
                        <div className='text-muted-foreground mb-1 text-xs md:hidden'>
                          {t('Response')}
                        </div>
                        <ChannelResponseBadge
                          milliseconds={key.response_time ?? 0}
                        />
                      </div>
                    ),
                  },
                  ...(showPlans
                    ? [
                        {
                          id: 'codingPlan',
                          header: t('Coding Plan'),
                          cell: (key: KeyStatus) => {
                            if (!key.channel_id || plans.isError) {
                              return t('Subscription unavailable')
                            }
                            if (!plans.data) return '…'
                            return (
                              <KeySubscription
                                channelId={key.channel_id}
                                subscriptions={plans.data}
                                platform={boundPlatform}
                              />
                            )
                          },
                        },
                      ]
                    : []),
                  ...(keyBalances
                    ? [
                        {
                          id: 'balance',
                          header: t('Balance'),
                          className: 'w-48',
                          cellClassName: 'text-sm',
                          cell: (key: KeyStatus) => {
                            const result = keyBalances[String(key.index)]
                            if (!result) return '-'
                            // Wraps, so the key actions stay in view.
                            return (
                              <div className='max-w-56 space-y-0.5 whitespace-normal'>
                                <div className='font-medium'>
                                  {/* A key has no USD balance of its own. */}
                                  {formatChannelBalanceSummary(
                                    result,
                                    Number.NaN,
                                    { locale }
                                  )}
                                </div>
                                <ChannelBalanceDetails
                                  result={result}
                                  className='text-muted-foreground'
                                />
                              </div>
                            )
                          },
                        },
                      ]
                    : []),
                  {
                    id: 'actions',
                    header: t('Actions'),
                    className: 'text-right',
                    cell: (key) => (
                      <MultiKeyTableRowActions
                        channelId={currentRow.id}
                        item={key}
                        canTest={
                          canTest &&
                          currentRow.type !== CHANNEL_TYPE_TASK_PLUGIN
                        }
                        canEdit={canEditSensitive}
                        merged={merged}
                        toggling={pendingToggleKeyRef === key.key_ref}
                        onEdit={() => setEditing(key)}
                        onTested={(ms) => {
                          if (ms === undefined) {
                            void loadKeyStatus(
                              currentPage,
                              pageSize,
                              statusFilter,
                              true
                            )
                            return
                          }
                          setKeys((rows) =>
                            rows.map((row) =>
                              row.key_ref === key.key_ref
                                ? {
                                    ...row,
                                    response_time: ms,
                                    test_time: Math.floor(Date.now() / 1000),
                                  }
                                : row
                            )
                          )
                        }}
                        onAction={(action) => {
                          const next = { ...action, keyRef: key.key_ref }
                          if (
                            action.type === 'enable' ||
                            action.type === 'disable'
                          ) {
                            void executeAction(next)
                          } else {
                            openConfirm(next)
                          }
                        }}
                      />
                    ),
                  },
                ] as StaticDataTableColumn<KeyStatus>[]).filter(
                  (column) => columnVisibility[column.id] !== false
                )}
              />
            )}
          </div>

          {/* Pagination */}
          {totalPages > 1 && (
            <div className='flex shrink-0 items-center justify-between'>
              <div className='text-muted-foreground text-sm'>
                {t('Page {{current}} of {{total}}', {
                  current: currentPage,
                  total: totalPages,
                })}
              </div>
              <div className='flex gap-2'>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => handlePageChange(currentPage - 1)}
                  disabled={currentPage === 1 || isLoading}
                >
                  {t('Previous')}
                </Button>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => handlePageChange(currentPage + 1)}
                  disabled={currentPage >= totalPages || isLoading}
                >
                  {t('Next')}
                </Button>
              </div>
            </div>
          )}
        </div>
      </Dialog>
      {adding && open && (
        <AddKeyDialog
          channel={currentRow}
          onClose={() => setAdding(false)}
          onAdded={() => {
            setStatusFilter(null)
            void loadKeyStatus(
              Math.floor(
                (enabledCount + manualDisabledCount + autoDisabledCount) /
                  pageSize
              ) + 1,
              pageSize,
              null
            )
          }}
        />
      )}
      {open && canEditSensitive && editing?.policy && (
        <KeyPolicyEditor
          key={editing.key_ref}
          item={editing}
          preview={sensitiveVisible ? editing.key_preview : undefined}
          saving={saving}
          onClose={() => setEditing(null)}
          onSave={(policy, proxy, key) =>
            saveSettings({
              action: 'update_key_policy',
              channel_id: currentRow.id,
              key_ref: editing.key_ref,
              key_index: editing.index,
              ...(proxy !== undefined ? { proxy } : {}),
              ...(key ? { key } : {}),
              policy,
            })
          }
        />
      )}

      {/* Confirmation Dialog */}
      <ConfirmDialog
        open={confirmAction !== null}
        onOpenChange={(open) => !open && setConfirmAction(null)}
        title={t('Confirm Action')}
        desc={
          confirmAction?.type === 'split'
            ? t(
                'Keep all channels, keys, subscriptions and current shared settings?'
              )
            : t(getMultiKeyConfirmMessage(confirmAction))
        }
        destructive={isDestructiveAction(confirmAction)}
        isLoading={isPerformingAction}
        handleConfirm={performAction}
        finalFocus={getConfirmFinalFocus}
      />
    </>
  )
}

function KeyRoutingField(props: {
  merged: boolean
  channelId: number
  keyRef: string
  index: number
  field: 'priority' | 'weight'
  value: number
  disabled: boolean
  onSaved?: () => void
  onChange: (next: number) => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const previous = useRef<number | null>(null)
  const label = props.field === 'priority' ? t('Priority') : t('Weight')
  const { mutate, isPending } = useMutation({
    scope: { id: `channel-keys:${props.channelId}` },
    retry: false,
    mutationFn: async (next: number) =>
      requireServerSuccess(
        await manageMultiKeys({
          channel_id: props.channelId,
          action: 'update_key_field',
          key_index: props.index,
          key_ref: props.keyRef,
          [props.field]: next,
        })
      ),
    onSuccess: () => {
      previous.current = null
      props.onSaved?.()
      void client.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    },
    onError: (error) => {
      if (previous.current !== null) props.onChange(previous.current)
      previous.current = null
      handleServerError(error, t('Operation failed'))
    },
  })
  const scheduler = useMemo(
    () => createChannelFieldUpdateScheduler(mutate),
    [mutate]
  )
  useEffect(() => () => scheduler.flush(), [scheduler])

  return (
    <NumericSpinnerInput
      value={props.value}
      ariaLabel={`${label} #${props.index + 1}`}
      min={
        props.merged
          ? { priority: -999, weight: 0 }[props.field]
          : { priority: 0, weight: 1 }[props.field]
      }
      max={10000}
      disabled={props.disabled || isPending}
      onChange={(next) => {
        previous.current ??= props.value
        props.onChange(next)
        scheduler.schedule(next)
      }}
      onCommit={scheduler.flush}
      className='pointer-coarse:[&_button]:text-muted-foreground pointer-coarse:[&_button]:min-h-11 pointer-coarse:[&>div]:h-11'
    />
  )
}

function KeyPolicyEditor(props: {
  item: KeyStatus
  preview?: string
  saving: boolean
  onClose: () => void
  onSave: (policy: ChannelKeyPolicy, proxy?: string, key?: string) => void
}) {
  const { t } = useTranslation()
  const { currentRow, sensitiveVisible } = useChannels()
  const channelId = props.item.channel_id ?? 0
  const merged = channelId > 0
  const loadProxy = merged && !!props.item.has_proxy && sensitiveVisible
  const savedProxy = useQuery({
    queryKey: [
      ...channelsQueryKeys.detail(channelId),
      'key-proxy',
      currentRow?.id,
    ],
    enabled: loadProxy,
    gcTime: 0,
    meta: { errorToast: false },
    retry: false,
    refetchOnWindowFocus: false,
    queryFn: async () => {
      const channel = requireServerSuccess(await getChannel(channelId)).data
      const proxy = parseChannelSettings(channel?.setting)?.proxy
      if (
        channel?.id !== channelId ||
        channel.key_parent_id !== currentRow?.id ||
        typeof proxy !== 'string' ||
        !proxy
      ) {
        throw new Error(t('Failed to load channel'))
      }
      return proxy
    },
  })
  const currentProxy = loadProxy ? savedProxy.data : undefined
  const proxyUnavailable = props.item.has_proxy && !currentProxy
  let proxyPlaceholder = t('socks5://user:pass@host:port')
  if (proxyUnavailable) {
    proxyPlaceholder =
      loadProxy && savedProxy.isPending ? t('Loading channel details') : '••••'
  }
  const [removeProxy, setRemoveProxy] = useState(false)
  const form = useForm<ChannelKeyPolicy & { key?: string; proxy?: string }>({
    resolver: zodResolver(
      merged ? storedChannelKeySchema : channelKeyPolicySchema
    ),
    mode: 'onChange',
    defaultValues: props.item.policy,
  })
  const { errors, isValid } = form.formState
  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next && !props.saving) props.onClose()
      }}
      title={`${t('Channel key')} #${props.item.index + 1}`}
      description={props.preview}
      contentClassName='sm:max-w-md'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={props.saving}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='channel-key-policy'
            disabled={props.saving || !isValid}
          >
            {props.saving ? t('Saving...') : t('Save changes')}
          </Button>
        </>
      }
    >
      <form
        id='channel-key-policy'
        className='space-y-4'
        onSubmit={form.handleSubmit(({ key, proxy, ...policy }) => {
          const replacement =
            proxy && proxy !== currentProxy ? proxy : undefined
          props.onSave(policy, removeProxy ? '' : replacement, key)
        })}
      >
        <Field>
          <FieldLabel htmlFor='channel-key-name'>{t('Name')}</FieldLabel>
          <Input
            id='channel-key-name'
            maxLength={merged ? 128 : 64}
            {...form.register('name')}
          />
        </Field>
        {merged && (
          <>
            <Field>
              <FieldLabel htmlFor='replacement-key'>{t('API Key')}</FieldLabel>
              <PasswordInput
                id='replacement-key'
                placeholder={t('Leave blank to keep the existing key')}
                autoComplete='new-password'
                {...form.register('key')}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor='channel-key-proxy'>
                {t('Proxy Address')}
              </FieldLabel>
              <Controller
                control={form.control}
                name='proxy'
                render={({ field }) => (
                  <Input
                    {...field}
                    id='channel-key-proxy'
                    autoComplete='off'
                    placeholder={proxyPlaceholder}
                    disabled={removeProxy || proxyUnavailable}
                    aria-invalid={Boolean(errors.proxy)}
                    value={
                      proxyUnavailable
                        ? ''
                        : (field.value ?? currentProxy ?? '')
                    }
                  />
                )}
              />
              {loadProxy && savedProxy.isError && (
                <div className='flex items-center justify-between gap-2'>
                  <FieldError>{t('Failed to load channel')}</FieldError>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() => void savedProxy.refetch()}
                  >
                    {t('Retry')}
                  </Button>
                </div>
              )}
              {errors.proxy && (
                <FieldError>{t(ERROR_MESSAGES.INVALID_PROXY)}</FieldError>
              )}
              {currentProxy && (
                <div className='flex items-center justify-between gap-2'>
                  <FieldLabel htmlFor='remove-key-proxy'>
                    {t('Remove current proxy')}
                  </FieldLabel>
                  <Switch
                    id='remove-key-proxy'
                    checked={removeProxy}
                    onCheckedChange={(checked) => {
                      setRemoveProxy(checked)
                      form.setValue('proxy', checked ? '' : currentProxy, {
                        shouldValidate: true,
                      })
                    }}
                  />
                </div>
              )}
            </Field>
          </>
        )}
        <div className='grid grid-cols-2 gap-3'>
          <Field>
            <FieldLabel htmlFor='channel-key-priority'>
              {t('Priority')}
            </FieldLabel>
            <Input
              type='number'
              min={merged ? -999 : 0}
              max={10000}
              id='channel-key-priority'
              aria-invalid={Boolean(errors.priority)}
              {...form.register('priority', { valueAsNumber: true })}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor='channel-key-weight'>{t('Weight')}</FieldLabel>
            <Input
              type='number'
              min={merged ? 0 : 1}
              max={10000}
              id='channel-key-weight'
              aria-invalid={Boolean(errors.weight)}
              {...form.register('weight', { valueAsNumber: true })}
            />
          </Field>
        </div>
        {(errors.priority || errors.weight) && (
          <p className='text-destructive text-xs' role='alert'>
            {merged
              ? t('Invalid parameters')
              : t('Priority must be 0–10000 and weight 1–10000.')}
          </p>
        )}
        <FieldDescription>
          {t(
            'Higher priority goes first. Weight only affects the first pick within a tier.'
          )}
        </FieldDescription>
        <div className='flex items-center justify-between gap-2'>
          <FieldLabel htmlFor='key-auto-disable'>
            {t('Auto-disable channel')}
          </FieldLabel>
          <Controller
            control={form.control}
            name='skip_auto_disable'
            render={({ field }) => (
              <Switch
                id='key-auto-disable'
                checked={!field.value}
                onCheckedChange={(checked) => field.onChange(!checked)}
              />
            )}
          />
        </div>
        <FieldDescription>
          {t('Requires global auto-disable and this channel option.')}
        </FieldDescription>
      </form>
    </Dialog>
  )
}
