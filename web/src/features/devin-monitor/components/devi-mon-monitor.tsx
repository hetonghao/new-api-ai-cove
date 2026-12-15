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

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, RefreshCw } from 'lucide-react'
import {
  type MouseEvent,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { SubscriptionSortControl } from '@/features/upstream-subscriptions/components/subscription-sort-control'
import { formatTimestampToDate } from '@/lib/format'
import { getServerErrorStatus } from '@/lib/server-error-message'

import {
  collectDeviMon,
  deviMonQueryKey,
  getDeviMonState,
  getDeviMonInventory,
  deviMonInventoryKey,
  monitorReadOptions,
} from '../api'
import { DevinOperationMode } from '../operation-mode'
import { sortDevinAccounts, type DevinSort } from '../sort'
import type { DeviMonRouting, DevinQuota, DevinRequests } from '../types'
import { DeviMonAccountActions } from './devi-mon-account-actions'
import { DeviMonAccountSettings } from './devi-mon-account-settings'
import { DevinQuotaDetails } from './devi-mon-quota-details'
import { DevinRequestHistory } from './devi-mon-request-history'
import { DeviMonAccountName, DeviMonRow } from './devi-mon-row'
import { DeviMonWeeklyQuota } from './devi-mon-weekly-quota'

// Match the four-minute auth-files refresh in CPA Management Center.
const INVENTORY_INTERVAL_MS = 4 * 60_000

function canPollInventory(error: unknown) {
  const status = getServerErrorStatus(error)
  return status !== 401 && status !== 403
}

// The Devin account a row belongs to: its binding when a stored session was
// bound to a rebound account, its own mailbox otherwise.
function devinKeyOf(row: { email: string; devin_email?: string }) {
  return (row.devin_email || row.email).trim().toLowerCase()
}

// The inventory can still contain the observation from before a collection.
// Keep the collection's failure notice until CPA supplies a newer reading.
function latestDevinQuota(saved?: DevinQuota | null, live?: DevinQuota | null) {
  if (!saved || (live?.observed_at_ms ?? 0) > (saved.observed_at_ms ?? 0)) {
    return live
  }
  return saved
}

// An account without a Codex twin is exactly the one that may need the other
// channel, so it carries the same per-account settings button as a normal row.
// Its dialog lives in the monitor, not in the row: saving a session moves the
// account into the paired list, and the operator keeps configuring it.
function UnpairedDevinRow(props: {
  readonly email: string
  readonly remark?: string
  readonly now: number
  readonly disabled: boolean
  readonly requests?: DevinRequests | null
  readonly quota?: DevinQuota | null
  readonly routing?: DeviMonRouting | null
  readonly configured: boolean
  readonly onOpenSettings: () => void
}) {
  return (
    <li className='grid min-w-0 items-center gap-x-5 gap-y-1.5 px-3 py-2.5 sm:px-4 @2xl/accounts:grid-cols-[minmax(0,1fr)_minmax(10rem,1.35fr)_auto]'>
      <div className='flex min-w-0 items-center gap-1'>
        <span className='min-w-0 text-sm font-semibold [overflow-wrap:anywhere]'>
          <DeviMonAccountName email={props.email} remark={props.remark} />
        </span>
        <DevinQuotaDetails
          email={props.email}
          now={props.now}
          quota={props.quota}
          linked
        />
      </div>
      <DevinRequestHistory email={props.email} history={props.requests} />
      <DeviMonAccountActions
        email={props.email}
        devinEmail={props.email}
        disabled={props.disabled}
        routing={props.routing}
        configured={props.configured}
        onOpenSettings={props.onOpenSettings}
      />
    </li>
  )
}

export function DeviMonMonitor(props: {
  readonly sort: DevinSort
  readonly onSortChange: (sort: DevinSort) => void
  readonly onOpenSettings?: () => void
  readonly onOpenHistory?: () => void
}) {
  const { t } = useTranslation()
  const modeId = useId()
  const [operationMode, setOperationMode] = useState(false)
  const [confirmCollect, setConfirmCollect] = useState(false)
  const [unpairedSettings, setUnpairedSettings] = useState<string | null>(null)
  const collectTrigger = useRef<HTMLButtonElement>(null)
  function requestCollection(event: MouseEvent<HTMLButtonElement>) {
    collectTrigger.current = event.currentTarget
    setConfirmCollect(true)
  }
  const queryClient = useQueryClient()
  const [now, setNow] = useState(() => Date.now())
  const state = useQuery({
    queryKey: deviMonQueryKey,
    queryFn: ({ signal }) => getDeviMonState(signal),
    refetchInterval: (query) => (query.state.data?.collecting ? 3_000 : 30_000),
    ...monitorReadOptions,
  })
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000)
    return () => window.clearInterval(timer)
  }, [])
  const collect = useMutation({
    mutationFn: collectDeviMon,
    onMutate: () =>
      queryClient.cancelQueries({ queryKey: deviMonQueryKey, exact: true }),
    onSuccess: async () => {
      const query = { queryKey: deviMonQueryKey, exact: true }
      await queryClient.cancelQueries(query)
      await queryClient.invalidateQueries(query)
      setNow(Date.now())
    },
  })

  const snapshot = state.data?.snapshot
  const inventory = useQuery({
    queryKey: deviMonInventoryKey,
    queryFn: ({ signal }) => getDeviMonInventory(signal),
    enabled: !!state.data?.configured,
    refetchInterval: ({ state }) =>
      canPollInventory(state.error) ? INVENTORY_INTERVAL_MS : false,
    refetchOnWindowFocus: ({ state }) => canPollInventory(state.error),
    refetchIntervalInBackground: false,
    staleTime: INVENTORY_INTERVAL_MS,
    ...monitorReadOptions,
  })
  const live = inventory.data
  const accounts = useMemo(
    () =>
      sortDevinAccounts(
        (snapshot?.accounts ?? []).map((row) => {
          if (!live) return row
          const current = live[devinKeyOf(row)]
          return {
            ...row,
            devin_routing: current?.devin_routing,
            devin_disabled: current?.disabled ?? null,
            devin_requests: current?.requests,
            devin_quota: current
              ? latestDevinQuota(row.devin_quota, current.devin_quota)
              : null,
          }
        }),
        props.sort
      ),
    [snapshot?.accounts, live, props.sort]
  )
  // A Devin account that just received a session is no longer orphaned, so the
  // open dialog follows it into the paired list instead of closing with its row.
  const unpairedTarget = useMemo(() => {
    if (unpairedSettings === null) return null
    const promoted = snapshot?.accounts.find(
      (row) => row.devin_email.toLowerCase() === unpairedSettings.toLowerCase()
    )
    return {
      email: promoted?.email ?? unpairedSettings,
      devinEmail: unpairedSettings,
    }
  }, [unpairedSettings, snapshot?.accounts])
  const unpaired = useMemo(() => {
    if (!live) {
      return sortDevinAccounts(snapshot?.unpaired_devin ?? [], props.sort)
    }
    const paired = new Set((snapshot?.accounts ?? []).map(devinKeyOf))
    const saved = new Map(
      snapshot?.unpaired_devin.map((row) => [
        row.email.toLowerCase(),
        row.devin_quota,
      ])
    )
    return sortDevinAccounts(
      Object.values(live)
        .filter((row) => !paired.has(row.email.toLowerCase()))
        .map((row) => ({
          ...row,
          devin_quota: latestDevinQuota(
            saved.get(row.email.toLowerCase()),
            row.devin_quota
          ),
        })),
      props.sort
    )
  }, [live, snapshot, props.sort])

  if (state.isLoading) {
    return (
      <div
        role='status'
        aria-label={t('Loading monitor data')}
        className='space-y-4'
      >
        <Skeleton className='h-40 w-full' />
        <Skeleton className='h-40 w-full' />
      </div>
    )
  }
  if (!state.data) {
    return (
      <ErrorState
        description={t('Failed to load the Devin monitor')}
        onRetry={() => void state.refetch()}
      />
    )
  }

  const data = state.data
  const failedReads = [state, inventory].filter((query) => query.isError)
  const busy = data.collecting || collect.isPending

  let nextRun = t('Not scheduled')
  if (data.next_run_at > 0) nextRun = formatTimestampToDate(data.next_run_at)
  else if (data.collecting) {
    nextRun = t('Determined when this collection finishes')
  } else if (data.configured) nextRun = t('Awaiting first collection')

  const collectedAt = snapshot
    ? formatTimestampToDate(snapshot.collected_at)
    : t('Never')
  const seconds = Math.round((snapshot?.duration_ms ?? 0) / 1000)
  const collectLabel = busy ? t('Collecting...') : t('Collect now')
  const collectButton = (
    <Button
      variant='outline'
      size='sm'
      disabled={busy || !data.configured}
      onClick={requestCollection}
    >
      <RefreshCw
        className={busy ? 'animate-spin' : undefined}
        aria-hidden='true'
      />
      {collectLabel}
    </Button>
  )

  return (
    <DevinOperationMode value={operationMode}>
      <div className='space-y-3'>
        <div className='bg-card flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2.5 sm:px-4'>
          <div className='text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-1 text-xs'>
            <div className='flex min-w-0 items-center gap-1'>
              <DeviMonWeeklyQuota
                accounts={accounts}
                now={now}
                onOpenHistory={props.onOpenHistory}
              />
              <span>
                {t('Last collected')}:{' '}
                <span className='text-foreground tabular-nums'>
                  {collectedAt}
                </span>
              </span>
            </div>
            <span>
              {t('Next run')}:{' '}
              <span className='text-foreground tabular-nums'>{nextRun}</span>
            </span>
            {snapshot && (
              <span>
                {t('Took')}:{' '}
                <span className='text-foreground tabular-nums'>
                  {seconds < 60
                    ? t('{{seconds}} sec', { seconds })
                    : t('{{minutes}} min {{seconds}} sec', {
                        minutes: Math.floor(seconds / 60),
                        seconds: seconds % 60,
                      })}
                </span>
              </span>
            )}
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            <Label
              htmlFor={modeId}
              className='min-h-8 cursor-pointer gap-1.5 px-1 text-xs whitespace-nowrap pointer-coarse:min-h-11'
            >
              <Switch
                id={modeId}
                size='sm'
                checked={operationMode}
                onCheckedChange={setOperationMode}
              />
              {t('Operation mode')}
            </Label>
            {(accounts.length > 0 || unpaired.length > 0) && (
              <SubscriptionSortControl<DevinSort['field']>
                options={[
                  { value: 'priority', label: t('Priority') },
                  { value: 'reset', label: t('Reset time') },
                  { value: 'renewal', label: t('Renewal time') },
                ]}
                value={props.sort.field}
                descending={props.sort.descending}
                onChange={(field) => {
                  if (field === props.sort.field) return
                  props.onSortChange({
                    field,
                    descending: field === 'priority',
                  })
                }}
                onToggle={() =>
                  props.onSortChange({
                    ...props.sort,
                    descending: !props.sort.descending,
                  })
                }
              />
            )}
            {props.onOpenSettings && (
              <Button variant='ghost' size='sm' onClick={props.onOpenSettings}>
                {t('Global settings')}
              </Button>
            )}
            {collectButton}
          </div>
        </div>

        <ConfirmDialog
          open={confirmCollect}
          onOpenChange={setConfirmCollect}
          finalFocus={collectTrigger}
          title={t('Collect all accounts?')}
          desc={t(
            'Each monitored account’s quota will be checked in the background. Its policy may enable or disable the Devin account.'
          )}
          confirmText={t('Collect now')}
          disabled={busy || !data.configured}
          handleConfirm={() => {
            if (busy || !data.configured) return
            setConfirmCollect(false)
            collect.mutate()
          }}
        />
        {!data.configured && (
          <p className='text-destructive text-xs'>
            {t('Set CPA_MANAGEMENT_KEY on the gateway before collecting.')}
          </p>
        )}

        {failedReads.length > 0 && (
          <p
            role='status'
            className='text-muted-foreground flex items-center gap-2 text-xs'
          >
            {t('Live Devin data unavailable. Showing the last reading.')}{' '}
            <Button
              size='xs'
              variant='outline'
              disabled={failedReads.some((query) => query.isFetching)}
              onClick={() => {
                for (const query of failedReads) void query.refetch()
              }}
            >
              {t('Retry')}
            </Button>
          </p>
        )}
        {data.last_error && (
          <p role='status' className='text-destructive text-xs'>
            {t('Last collection failed')}:{' '}
            {data.last_error === 'task lease expired'
              ? t('Collection interrupted')
              : data.last_error}{' '}
            {snapshot && t('Showing the last complete collection.')}
          </p>
        )}

        {snapshot && snapshot.errors.length > 0 && (
          <ul className='text-destructive space-y-0.5 text-xs'>
            {snapshot.errors.map((message) => (
              <li key={message}>{message}</li>
            ))}
          </ul>
        )}

        {accounts.length === 0 && (
          <EmptyState
            icon={ChevronDown}
            title={t('No Codex accounts collected yet')}
            description={t(
              'The monitor reads cpa-pro (Codex) and cpa-pro-1 (Devin) through the CPA management API.'
            )}
            action={collectButton}
          />
        )}

        {accounts.length > 0 && (
          <ul
            className='bg-card @container/accounts divide-y overflow-hidden rounded-lg border'
            aria-label={t('Codex accounts')}
          >
            {accounts.map((account) => (
              <DeviMonRow
                key={account.email}
                account={account}
                remark={data.account_remarks?.[devinKeyOf(account)]}
                accountCards={data.account_cards?.[devinKeyOf(account)]}
                now={now}
                configured={data.configured}
                cardWarningDays={data.card_warning_days}
                // Only a successful live reading may offer to remove a row.
                devinGone={!!live && !live[devinKeyOf(account)]}
              />
            ))}
          </ul>
        )}

        {unpaired.length > 0 && (
          <div className='text-muted-foreground text-xs'>
            <p>
              {snapshot ? t('Devin accounts without a Codex twin') : t('Devin')}
            </p>
            <ul className='bg-card text-foreground @container/accounts mt-2 divide-y rounded-lg border'>
              {unpaired.map((devin) => (
                <UnpairedDevinRow
                  key={devin.email}
                  email={devin.email}
                  remark={data.account_remarks?.[devinKeyOf(devin)]}
                  now={now}
                  disabled={devin.disabled}
                  routing={devin.devin_routing}
                  requests={devin.requests}
                  quota={devin.devin_quota}
                  configured={data.configured}
                  onOpenSettings={() => setUnpairedSettings(devin.email)}
                />
              ))}
            </ul>
          </div>
        )}

        {unpairedTarget && (
          <DeviMonAccountSettings
            key={unpairedTarget.devinEmail}
            email={unpairedTarget.email}
            devinEmail={unpairedTarget.devinEmail}
            accountCards={
              data.account_cards?.[
                unpairedTarget.devinEmail.trim().toLowerCase()
              ]
            }
            remark={
              data.account_remarks?.[
                unpairedTarget.devinEmail.trim().toLowerCase()
              ]
            }
            open
            onOpenChange={(open) => {
              if (!open) setUnpairedSettings(null)
            }}
          />
        )}
      </div>
    </DevinOperationMode>
  )
}
