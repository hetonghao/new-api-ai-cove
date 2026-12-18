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
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import { ChevronRight, Clock3, Cpu, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleTrigger,
  CollapsibleContent,
} from '@/components/ui/collapsible'
import { Skeleton } from '@/components/ui/skeleton'
import { formatTimestampToDate } from '@/lib/format'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { getQualityDashboard, getQualitySamples } from '../api'
import {
  MAX_COMPARE_SAMPLES,
  SAMPLE_STATUS_VARIANT,
  SAMPLES_PAGE_SIZE,
  sampleStatusLabel,
} from '../constants'
import { useQualityPaused, qualityReadFailed } from '../lib/quality-read'
import {
  formatPercentileMs,
  formatTimeRange,
  sampleEffectiveTime,
  scheduleSummary,
} from '../lib/quality-view'
import type {
  ModelQualitySample,
  QualityBucket,
  QualityCapabilities,
  QualityCaseView,
} from '../types'
import { ChannelSwitcher } from './channel-switcher'
import { CompareDialog } from './compare-dialog'
import { RunControls } from './run-controls'
import { SampleDetailDialog } from './sample-detail-dialog'
import { CompareTray, SampleWall } from './sample-wall'
import { TimelineStrip } from './timeline-strip'

const route = getRouteApi('/_authenticated/model-quality/')

type DashboardPanelProps = {
  qualityCase: QualityCaseView
  capabilities: QualityCapabilities | undefined
  onEdit: () => void
}

function MetricCell(props: {
  label: string
  value: string
  tone?: 'success' | 'failure'
}) {
  return (
    <div className='min-w-0 space-y-1'>
      <dt className='text-muted-foreground flex items-center gap-1.5 text-xs wrap-anywhere'>
        {props.tone && (
          <span
            aria-hidden='true'
            className={
              props.tone === 'success'
                ? 'bg-success size-2 shrink-0 rounded-full'
                : 'bg-destructive size-2 shrink-0 rounded-full'
            }
          />
        )}
        {props.label}
      </dt>
      <dd className='overflow-hidden text-xl leading-tight font-semibold tracking-tight wrap-anywhere tabular-nums sm:text-2xl'>
        <span key={props.value} data-mq-tick='' className='inline-block'>
          {props.value}
        </span>
      </dd>
    </div>
  )
}

export function DashboardPanel(props: DashboardPanelProps) {
  const { t } = useTranslation()
  const navigate = useNavigate({ from: '/model-quality/' })
  const search = route.useSearch()
  const qualityCase = props.qualityCase
  const [preferredColumns, setPreferredColumns] = useState(6)
  const [maxColumns, setMaxColumns] = useState(1)
  const observePanel = useCallback((node: HTMLDivElement | null) => {
    if (!node || typeof ResizeObserver === 'undefined') return
    // Reserve enough room for a full timestamp and duration, including the grid gap.
    const observer = new ResizeObserver(([entry]) => {
      const width = entry.contentRect.width
      setMaxColumns(
        [8, 6, 4, 2].find((count) => width >= count * 164 - 12) ?? 1
      )
    })
    observer.observe(node)
    return () => observer.disconnect()
  }, [])
  const cardsPerRow = Math.min(preferredColumns, maxColumns)
  const [selectedBucket, setSelectedBucket] = useState<QualityBucket | null>(
    null
  )
  const [selection, setSelection] = useState<Set<number>>(new Set())
  const [detailSample, setDetailSample] = useState<ModelQualitySample | null>(
    null
  )
  const [compareOpen, setCompareOpen] = useState(false)

  const setSearch = (patch: Record<string, number | undefined>) => {
    void navigate({
      search: (prev) => ({ ...prev, ...patch }),
      replace: true,
    })
  }

  const canOperate = props.capabilities?.can_operate ?? false
  const canViewChannels = props.capabilities?.can_view_channels ?? canOperate

  const paused = useQualityPaused()
  const dashboardQuery = useQuery({
    enabled: !paused,
    meta: { inlineServerError: true },
    queryKey: [
      'model-quality',
      'dashboard',
      qualityCase.id,
      search.channel ?? -2,
    ],
    queryFn: async () => {
      const response = await getQualityDashboard({
        caseId: qualityCase.id,
        version: -1,
        channel_id: search.channel ?? -2,
      })
      if (!response.success || !response.data) {
        throw new Error(response.message)
      }
      return response.data
    },
    refetchInterval: qualityCase.active_run_id ? 2000 : 30000,
    refetchIntervalInBackground: false,
    retry: false,
  })
  const dashboard = dashboardQuery.data
  const channelId = dashboard?.channel_id

  // Keep the URL channel in sync with the server-selected default; -2 (all
  // channels) stays implicit so the URL stays clean.
  useEffect(() => {
    if (!dashboard) return
    const effective =
      dashboard.channel_id === -2 ? undefined : dashboard.channel_id
    if (search.channel !== effective) {
      setSearch({ channel: effective })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dashboard?.channel_id])

  const samplesQuery = useInfiniteQuery({
    meta: { inlineServerError: true },
    queryKey: [
      'model-quality',
      'samples',
      qualityCase.id,
      channelId,
      selectedBucket?.start ?? 0,
      selectedBucket?.end ?? 0,
    ],
    queryFn: async ({ pageParam }) => {
      if (channelId === undefined) throw new Error('channel unresolved')
      const response = await getQualitySamples({
        caseId: qualityCase.id,
        version: -1,
        channel_id: channelId,
        from_ms: selectedBucket?.start,
        to_ms: selectedBucket?.end,
        before_ms: pageParam?.ms,
        before_id: pageParam?.id,
        limit: SAMPLES_PAGE_SIZE,
      })
      if (!response.success || !response.data) {
        throw new Error(response.message)
      }
      return response.data
    },
    initialPageParam: undefined as { ms: number; id: number } | undefined,
    getNextPageParam: (lastPage) => {
      if (lastPage.length < SAMPLES_PAGE_SIZE) return undefined
      const last = lastPage.at(-1)
      if (!last) return undefined
      return { ms: sampleEffectiveTime(last), id: last.id }
    },
    enabled: !paused && channelId !== undefined,
    refetchInterval: qualityCase.active_run_id ? 2000 : 30000,
    refetchIntervalInBackground: false,
    retry: false,
  })
  const samples = useMemo(
    () => samplesQuery.data?.pages.flat() ?? [],
    [samplesQuery.data]
  )

  // Newly filtered samples may omit items that were selected in the previous view.
  const selectedSamples = samples.filter((sample) => selection.has(sample.id))
  const selectedIds = new Set(selectedSamples.map((sample) => sample.id))
  const toggleSelect = (sample: ModelQualitySample) => {
    const next = new Set(selectedIds)
    if (next.has(sample.id)) {
      next.delete(sample.id)
    } else if (next.size < MAX_COMPARE_SAMPLES) {
      next.add(sample.id)
    }
    setSelection(next)
  }
  const summary = dashboard?.summary

  // A stale URL channel (not valid for this case/revision) 422s; dropping
  // the param lets the server pick the default channel and unblocks the panel.
  useEffect(() => {
    if (
      getServerErrorStatus(dashboardQuery.error) === 422 &&
      search.channel !== undefined
    ) {
      setSearch({ channel: undefined })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dashboardQuery.error, search.channel])

  if (qualityReadFailed(dashboardQuery)) {
    return (
      <ErrorState
        description={t('Failed to load the dashboard')}
        onRetry={paused ? undefined : () => void dashboardQuery.refetch()}
      />
    )
  }
  if (!dashboard || !summary) {
    return (
      <div className='space-y-3'>
        <Skeleton className='h-20 w-full' />
        <Skeleton className='h-10 w-full' />
        <Skeleton className='h-64 w-full' />
      </div>
    )
  }

  const nonTerminalCounts: { status: string; count: number }[] = [
    { status: 'pending', count: summary.pending },
    { status: 'requesting', count: summary.running },
    { status: 'cancelled', count: summary.cancelled },
    { status: 'interrupted', count: summary.interrupted },
    { status: 'skipped', count: summary.skipped },
  ]

  function samplesContent() {
    if (samplesQuery.isPending) {
      return (
        <div className='grid auto-cols-fr grid-flow-col gap-3'>
          {Array.from({ length: cardsPerRow }, (_, index) => (
            <Skeleton key={index} className='aspect-[3/2] w-full' />
          ))}
        </div>
      )
    }
    if (qualityReadFailed(samplesQuery)) {
      return (
        <ErrorState
          description={t('Failed to load samples')}
          onRetry={paused ? undefined : () => void samplesQuery.refetch()}
        />
      )
    }
    return (
      <SampleWall
        samples={samples}
        selectedIds={selectedIds}
        showChannel={canViewChannels}
        columns={cardsPerRow}
        onToggleSelect={toggleSelect}
        onOpen={setDetailSample}
        hasMore={!paused && samplesQuery.hasNextPage}
        isFetchingMore={samplesQuery.isFetchingNextPage}
        onLoadMore={() => void samplesQuery.fetchNextPage()}
      />
    )
  }

  return (
    <div ref={observePanel} className='min-w-0 space-y-4'>
      <section aria-label={qualityCase.name} className='space-y-2'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-xs'>
            <h2 className='text-foreground flex min-w-0 items-center gap-2 text-base font-semibold wrap-anywhere'>
              <Cpu aria-hidden='true' className='size-4 shrink-0' />
              {qualityCase.config.model}
            </h2>
            <span>
              {t('Reasoning effort')}{' '}
              <span className='text-foreground'>
                {qualityCase.config.reasoning_effort || t('Upstream default')}
              </span>
            </span>
            <span>
              {qualityCase.config.mode === 'route'
                ? t('Normal routing')
                : t('Pinned channel')}
            </span>
            <span className='flex items-center gap-1.5'>
              <Clock3 className='size-3.5 shrink-0' aria-hidden='true' />
              {scheduleSummary(qualityCase.schedule, t)}
            </span>
            {qualityCase.schedule.enabled && qualityCase.next_run_at > 0 && (
              <span className='tabular-nums'>
                {t('Next run')}{' '}
                {formatTimestampToDate(qualityCase.next_run_at, 'milliseconds')}
              </span>
            )}
          </div>
          <RunControls
            qualityCase={qualityCase}
            canOperate={canOperate}
            onEdit={props.onEdit}
          />
        </div>
        <Collapsible className='bg-muted/60 rounded-md px-3 text-sm'>
          <CollapsibleTrigger
            aria-label={t('Prompt')}
            className='group/prompt text-muted-foreground hover:text-foreground focus-visible:ring-ring flex w-full cursor-pointer items-center gap-2 rounded-sm py-2 text-left transition-colors focus-visible:ring-2 focus-visible:outline-none'
          >
            <ChevronRight
              aria-hidden='true'
              className='size-4 shrink-0 group-aria-expanded/prompt:rotate-90 motion-safe:transition-transform'
            />
            <span className='shrink-0'>{t('Prompt')}</span>
            <span className='text-foreground min-w-0 truncate group-aria-expanded/prompt:invisible motion-safe:group-aria-[expanded=false]/prompt:transition-[visibility] motion-safe:group-aria-[expanded=false]/prompt:delay-100'>
              {qualityCase.config.prompt.split('\n')[0]}
            </span>
          </CollapsibleTrigger>
          <CollapsibleContent className='h-(--collapsible-panel-height) overflow-hidden ease-out data-ending-style:h-0 data-starting-style:h-0 motion-safe:transition-[height] motion-safe:duration-200 motion-safe:data-ending-style:duration-150 motion-reduce:transition-none'>
            <div className='flex items-start gap-2 pb-3'>
              <pre className='min-w-0 flex-1 wrap-anywhere whitespace-pre-wrap'>
                {qualityCase.config.prompt}
              </pre>
              <CopyButton value={qualityCase.config.prompt} />
            </div>
          </CollapsibleContent>
        </Collapsible>
      </section>
      <section
        aria-label={t('Last 24 hours results')}
        className='bg-card space-y-3 rounded-xl border p-3 sm:px-4'
      >
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <h2 className='text-base font-semibold'>
            {t('Last 24 hours results')}
          </h2>
          {canViewChannels && dashboard.channels.length > 0 && (
            <ChannelSwitcher
              channels={dashboard.channels}
              value={channelId}
              onChange={(id) =>
                setSearch({ channel: id === -2 ? undefined : id })
              }
            />
          )}
        </div>
        <dl className='grid grid-cols-3 gap-x-3 gap-y-3 lg:grid-cols-6'>
          <MetricCell
            label={t('Success rate')}
            value={
              summary.success_rate == null
                ? '—'
                : `${Math.round(summary.success_rate * 100)}%`
            }
          />
          <MetricCell
            label={t('Succeeded')}
            tone='success'
            value={String(summary.success)}
          />
          <MetricCell
            label={t('Failed')}
            tone='failure'
            value={String(summary.failure)}
          />
          <MetricCell
            label={t('Terminal samples')}
            value={String(summary.total)}
          />
          <MetricCell
            label={t('P50 duration')}
            value={formatPercentileMs(summary.p50_ms, summary.total, 'p50', t)}
          />
          <MetricCell
            label={t('P95 duration')}
            value={formatPercentileMs(summary.p95_ms, summary.total, 'p95', t)}
          />
        </dl>
        <TimelineStrip
          key={qualityCase.id}
          buckets={dashboard.buckets}
          selectedBucket={selectedBucket}
          onSelect={setSelectedBucket}
          live={qualityCase.active_run_id !== ''}
        />
        <div className='text-muted-foreground flex flex-wrap items-center justify-between gap-2 border-t pt-2 text-xs'>
          <span>
            {t(
              'Observes the local gateway route; results reflect this execution token and group only.'
            )}
          </span>
          <span className='tabular-nums'>
            {t('Window {{start}} – {{end}}', {
              start: formatTimestampToDate(
                dashboard.window_start,
                'milliseconds'
              ),
              end: formatTimestampToDate(dashboard.window_end, 'milliseconds'),
            })}
          </span>
        </div>
      </section>
      <section aria-label={t('Samples')} className='space-y-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <h2 className='text-base font-semibold'>{t('Samples')}</h2>
          {nonTerminalCounts
            .filter((entry) => entry.count > 0)
            .map((entry) => (
              <StatusBadge
                key={entry.status}
                variant={SAMPLE_STATUS_VARIANT[entry.status] ?? 'neutral'}
                copyable={false}
                label={`${t(sampleStatusLabel(entry.status))} ${entry.count}`}
              />
            ))}
          {selectedBucket && (
            <Button
              size='sm'
              variant='secondary'
              className='motion-safe:animate-in fade-in gap-2 tabular-nums duration-150'
              onClick={() => setSelectedBucket(null)}
            >
              {formatTimeRange(selectedBucket.start, selectedBucket.end)}
              <X data-icon='inline-end' />
              <span className='sr-only'>{t('Clear filter')}</span>
            </Button>
          )}
          {maxColumns > 2 && (
            <div
              role='group'
              aria-label={t('Cards per row')}
              className='ml-auto flex items-center gap-2'
            >
              <span className='text-muted-foreground text-xs'>
                {t('Cards per row')}
              </span>
              <div className='bg-muted flex gap-0.5 rounded-lg p-0.5'>
                {[2, 4, 6, 8]
                  .filter((count) => count <= maxColumns)
                  .map((count) => (
                    <Button
                      key={count}
                      size='sm'
                      variant='ghost'
                      className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground size-7 rounded-md px-0 text-xs tabular-nums aria-pressed:shadow-sm'
                      onClick={() => setPreferredColumns(count)}
                      aria-label={t('{{count}} cards per row', { count })}
                      aria-pressed={cardsPerRow === count}
                    >
                      {count}
                    </Button>
                  ))}
              </div>
            </div>
          )}
        </div>
        {samplesContent()}
      </section>
      <CompareTray
        count={selectedIds.size}
        onCompare={() => setCompareOpen(true)}
        onClear={() => setSelection(new Set())}
      />
      <CompareDialog
        samples={selectedSamples}
        open={compareOpen}
        onOpenChange={setCompareOpen}
        showChannel={canViewChannels}
      />
      <SampleDetailDialog
        sample={detailSample}
        open={detailSample !== null}
        onOpenChange={(open) => !open && setDetailSample(null)}
        canOperate={canOperate}
        showChannel={canViewChannels}
      />
    </div>
  )
}
