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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableView,
  MobileCardList,
  useDataTable,
} from '@/components/data-table'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'

import type { CodingPlanPreview } from '../api'

type ScheduleRow = CodingPlanPreview['rows'][number]

const windowLabels = {
  '': 'Unknown',
  rolling: '5-hour window',
  weekly: '7-day window',
  monthly: '30-day window',
} as const
const reasonLabels = {
  automatic: 'Reset time and quota window',
  manual: 'Using manual weight',
  exhausted: 'Quota exhausted now',
  ineligible: 'Subscription unavailable',
} as const

export function CodingPlanPreviewRows(props: {
  readonly rows: ScheduleRow[]
  readonly loading: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const columns = useMemo<ColumnDef<ScheduleRow, unknown>[]>(
    () => [
      {
        accessorKey: 'channel_name',
        header: t('Channel'),
        meta: { label: t('Channel'), mobileTitle: true },
        cell: ({ row: { original } }) => (
          <span className='block min-w-0'>
            <span
              className='block max-w-56 truncate font-medium'
              title={original.channel_name}
            >
              {original.channel_name}
            </span>
            <span className='text-muted-foreground text-xs tabular-nums'>
              #{formatNumber(original.channel_id, locale)} · {t('Priority')}{' '}
              {formatNumber(original.priority, locale)}
            </span>
          </span>
        ),
      },
      {
        accessorKey: 'window',
        header: t('Quota window'),
        meta: { label: t('Quota window') },
        cell: ({ row: { original } }) => (
          <span className='block'>
            <span>
              {t(windowLabels[original.window])}
              {original.remaining_percent !== null &&
                ` · ${formatNumber(original.remaining_percent, locale)}%`}
            </span>
            {original.resets_at && (
              <time
                className='text-muted-foreground block text-xs tabular-nums'
                dateTime={original.resets_at}
              >
                {t('Resets at')}{' '}
                {dayjs(original.resets_at).format('MM-DD HH:mm')}
              </time>
            )}
          </span>
        ),
      },
      {
        accessorKey: 'manual_weight',
        header: t('Manual weight'),
        meta: { label: t('Manual weight') },
        cell: ({ row }) => (
          <span className='tabular-nums'>
            {formatNumber(row.original.manual_weight, locale)}
          </span>
        ),
      },
      {
        accessorKey: 'automatic_weight',
        header: t('Automatic weight'),
        meta: { label: t('Automatic weight') },
        cell: ({ row }) => (
          <span className='font-semibold tabular-nums'>
            {row.original.reason === 'automatic'
              ? formatNumber(row.original.automatic_weight, locale)
              : '–'}
          </span>
        ),
      },
      {
        accessorKey: 'reason',
        header: t('Reason'),
        meta: { label: t('Reason') },
        cell: ({ row }) => (
          <span className='break-words whitespace-normal'>
            {t(
              row.original.supplement
                ? 'Reset top-up'
                : reasonLabels[row.original.reason]
            )}
          </span>
        ),
      },
    ],
    [locale, t]
  )
  const { table } = useDataTable({
    data: props.rows,
    columns,
    getRowId: (row) => String(row.channel_id),
    enableRowSelection: false,
    enableSorting: false,
    withPaginationRowModel: false,
    columnVisibilityStorageKey: false,
  })
  const emptyTitle = t('No linked subscriptions for scheduling')
  return (
    <>
      <DataTableView
        table={table}
        isLoading={props.loading}
        emptyTitle={emptyTitle}
        containerClassName='hidden lg:block'
      />
      <div className='lg:hidden'>
        <MobileCardList
          table={table}
          isLoading={props.loading}
          emptyTitle={emptyTitle}
        />
      </div>
    </>
  )
}
