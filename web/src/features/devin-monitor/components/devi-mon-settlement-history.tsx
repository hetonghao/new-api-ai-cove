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

import { useQuery } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePagination, useDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import { dateToUnixTimestamp, getRollingDateRange } from '@/lib/time'

import {
  deviMonSettlementHistoryKey,
  deviMonSettlementSummaryKey,
  getDeviMonSettlementHistory,
  getDeviMonSettlementSummary,
} from '../api'
import type { DeviMonSettlement, DeviMonSettlementWindow } from '../types'
import { DeviMonAccountWeeklyTrend } from './devi-mon-account-weekly-trend'
import { formatIntervalRange } from './devi-mon-settlement-format'
import { DeviMonSettlementMetrics } from './devi-mon-settlement-metrics'
import { DeviMonSettlementTable } from './devi-mon-settlement-table'
import { DeviMonSettlementTrend } from './devi-mon-settlement-trend'

const PAGE_SIZE = 20
const PAGINATION_COLUMNS: ColumnDef<DeviMonSettlement>[] = []

export function DeviMonSettlementHistoryPanel(props: {
  readonly onClose: () => void
}) {
  const { t } = useTranslation()
  const [window, setWindow] = useState<DeviMonSettlementWindow>('24h')
  const [pageIndex, setPageIndex] = useState(0)
  const custom = typeof window === 'object' ? window : null
  function selectWindow(next: DeviMonSettlementWindow) {
    setWindow(next)
    setPageIndex(0)
  }

  const summary = useQuery({
    queryKey: deviMonSettlementSummaryKey(window),
    queryFn: ({ signal }) => getDeviMonSettlementSummary(window, signal),
    retry: false,
  })
  const history = useQuery({
    queryKey: deviMonSettlementHistoryKey(window, pageIndex + 1, PAGE_SIZE),
    queryFn: ({ signal }) =>
      getDeviMonSettlementHistory(window, pageIndex + 1, PAGE_SIZE, signal),
    retry: false,
    // A collection can land while the panel is open, so a cached page would
    // keep showing records the metric blocks already replaced.
    staleTime: 0,
    refetchOnMount: 'always',
  })
  const pickerRange = custom
    ? {
        start: new Date(custom.start_timestamp * 1000),
        end: new Date(custom.end_timestamp * 1000),
      }
    : getRollingDateRange(window === '7d' ? 7 : 1)
  const rows = history.data?.items ?? []
  // The table instance exists only to drive the shared compact pagination;
  // the rows themselves stay server-paged.
  const { table } = useDataTable<DeviMonSettlement>({
    data: rows,
    columns: PAGINATION_COLUMNS,
    manualPagination: true,
    totalCount: history.data?.total ?? 0,
    pagination: { pageIndex, pageSize: PAGE_SIZE },
    onPaginationChange: (updater) => {
      const current = { pageIndex, pageSize: PAGE_SIZE }
      setPageIndex(
        (typeof updater === 'function' ? updater(current) : updater).pageIndex
      )
    },
  })

  return (
    <TitledCard
      title={t('Collection history')}
      description={
        <>
          {t(
            'Per-interval channel 37 GPT revenue, weekly allowance and credit usage.'
          )}
          {custom && (
            <span className='text-foreground mt-1 block text-xs tabular-nums'>
              {formatIntervalRange(
                custom.start_timestamp,
                custom.end_timestamp
              )}
            </span>
          )}
        </>
      }
      headerClassName='[&>div]:flex-wrap'
      disableHoverEffect
      action={
        <div className='flex flex-wrap items-center gap-2'>
          <div
            role='group'
            aria-label={t('Time range')}
            className='flex flex-wrap items-center gap-1'
          >
            {(['24h', '7d'] as const).map((option) => (
              <Button
                key={option}
                size='sm'
                variant={window === option ? 'outline' : 'ghost'}
                aria-pressed={window === option}
                onClick={() => selectWindow(option)}
              >
                {option === '24h' ? t('Last 24 hours') : t('Last 7 days')}
              </Button>
            ))}
            <CompactDateTimeRangePicker
              {...pickerRange}
              requireRange
              showPresets={false}
              trigger={
                <Button
                  size='sm'
                  variant={custom ? 'outline' : 'ghost'}
                  aria-pressed={!!custom}
                >
                  {t('Custom')}
                </Button>
              }
              onChange={({ start, end }) => {
                if (!start || !end) return
                selectWindow({
                  start_timestamp: dateToUnixTimestamp(start),
                  end_timestamp: dateToUnixTimestamp(end),
                })
              }}
            />
          </div>
          <Button variant='ghost' size='sm' onClick={props.onClose}>
            {t('Back to monitor')}
          </Button>
        </div>
      }
    >
      <div className='@container/history min-w-0 space-y-4'>
        {summary.isPending && <Skeleton className='h-48 w-full' />}
        {!summary.isPending && !summary.data && (
          <ErrorState
            description={t('Failed to load the settlement summary')}
            onRetry={() => void summary.refetch()}
          />
        )}
        {summary.data && <DeviMonSettlementMetrics summary={summary.data} />}

        {(summary.isPending || summary.data) && (
          <DeviMonSettlementTrend
            points={summary.data?.trend ?? []}
            pending={summary.isPending}
            basis={summary.data?.weekly_basis ?? ''}
          />
        )}

        <DeviMonAccountWeeklyTrend window={window} />

        <section className='min-w-0 space-y-2'>
          <h3 className='text-sm font-medium'>{t('Per-interval records')}</h3>
          {summary.data?.issues.includes('window_start_clipped') && (
            <p className='text-muted-foreground text-xs'>
              {t(
                'The earliest interval started before the selected range and is excluded from the totals.'
              )}
            </p>
          )}
          {summary.data?.issues.includes('weekly_basis_changed') && (
            <p className='text-muted-foreground text-xs'>
              {t(
                'Intervals written before weekly points were weighted by tier are excluded from the weekly totals and the trend.'
              )}
            </p>
          )}
          {history.isPending && <Skeleton className='h-40 w-full' />}
          {!history.isPending && !history.data && (
            <ErrorState
              description={t('Failed to load the settlement history')}
              onRetry={() => void history.refetch()}
            />
          )}
          {history.data && rows.length === 0 && (
            <EmptyState
              title={
                custom
                  ? t('No records found. Try adjusting your filters.')
                  : t('No collection record yet')
              }
              description={
                custom
                  ? undefined
                  : t('The monitor writes one record per scheduled collection.')
              }
            />
          )}
          {history.data && rows.length > 0 && (
            <>
              <DeviMonSettlementTable rows={rows} />
              <DataTablePagination table={table} compact />
            </>
          )}
        </section>
      </div>
    </TitledCard>
  )
}
