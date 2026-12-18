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
import {
  AlertTriangle,
  GitCompareArrows,
  ImageOff,
  Loader2,
  Tag,
  Wrench,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Skeleton } from '@/components/ui/skeleton'
import dayjs from '@/lib/dayjs'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  errorCodeLabel,
  MAX_COMPARE_SAMPLES,
  SAMPLE_STATUS_VARIANT,
  sampleStatusLabel,
} from '../constants'
import { loadPreview } from '../lib/preview-batch'
import { useQualityPaused } from '../lib/quality-read'
import {
  formatDurationMs,
  isTerminalSample,
  sanitizeSvg,
  svgDataUri,
} from '../lib/quality-view'
import type { ModelQualitySample } from '../types'

type SampleCardProps = {
  sample: ModelQualitySample
  priority?: boolean
  disabled?: boolean
  selectable: boolean
  selected: boolean
  showChannel: boolean
  onToggleSelect: (sample: ModelQualitySample) => void
  onOpen: (sample: ModelQualitySample) => void
}

type PreviewProps = Pick<SampleCardProps, 'sample' | 'priority'>

function SampleArtifactPreview(props: PreviewProps) {
  const { t } = useTranslation()
  const container = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(
    typeof IntersectionObserver === 'undefined'
  )
  useEffect(() => {
    if (visible || !container.current) return
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) setVisible(true)
    })
    observer.observe(container.current)
    return () => observer.disconnect()
  }, [visible])
  const paused = useQualityPaused()
  const artifactQuery = useQuery({
    queryKey: ['model-quality', 'artifact', props.sample.id],
    queryFn: ({ client }) =>
      loadPreview(client, props.sample.id, props.priority),
    enabled: visible && !paused,
    staleTime: 'static',
    retry: false,
    meta: { errorToast: false, inlineServerError: true },
  })
  if (artifactQuery.isPending) {
    return (
      <div
        ref={container}
        aria-busy={artifactQuery.isFetching}
        className={cn(
          'size-full',
          artifactQuery.isFetching && 'skeleton-shimmer'
        )}
      />
    )
  }
  const artifact = artifactQuery.data
  if (!artifact || (props.sample.output_type !== 'svg' && !artifact.text)) {
    return (
      <span className='text-muted-foreground text-xs'>
        {t('Preview unavailable')}
      </span>
    )
  }
  if (props.sample.output_type !== 'svg') {
    return (
      <p
        data-mq-develop=''
        className='text-foreground line-clamp-5 w-full px-3 text-xs wrap-anywhere whitespace-pre-wrap'
      >
        {artifact.text}
      </p>
    )
  }
  return <SvgPreview svg={artifact.svg} />
}

function SvgPreview({ svg }: { svg: string }) {
  const { t } = useTranslation()
  const src = useMemo(() => {
    const sanitized = sanitizeSvg(svg)
    return sanitized ? svgDataUri(sanitized) : ''
  }, [svg])
  const [state, setState] = useState<'loading' | 'ready' | 'failed'>('loading')
  if (!src || state === 'failed') {
    return (
      <span className='text-muted-foreground text-xs'>
        {src ? t('Preview unavailable') : t('Preview blocked')}
      </span>
    )
  }
  return (
    <div
      aria-busy={state === 'loading'}
      className={cn(
        'size-full bg-white',
        state === 'loading' && 'skeleton-shimmer'
      )}
    >
      <img
        src={src}
        alt={t('Sample preview')}
        loading='lazy'
        onLoad={() => setState('ready')}
        onError={() => setState('failed')}
        data-mq-develop={state === 'ready' ? '' : undefined}
        className={cn(
          'size-full object-contain',
          state === 'loading' && 'opacity-0'
        )}
      />
    </div>
  )
}

function SampleCardBody(props: PreviewProps) {
  const { t } = useTranslation()
  const sample = props.sample

  if (sample.status === 'pending' || sample.status === 'requesting') {
    return (
      <div className='flex h-full flex-col items-center justify-center gap-2'>
        <Skeleton className='h-4 w-24' />
        <span className='text-muted-foreground flex items-center gap-1 text-xs'>
          <Loader2
            className='size-3 motion-safe:animate-spin'
            aria-hidden='true'
          />
          {t(sampleStatusLabel(sample.status))}
        </span>
      </div>
    )
  }
  if (sample.status === 'cancelled') {
    return (
      <div className='text-muted-foreground flex h-full flex-col items-center justify-center gap-1'>
        <ImageOff className='size-6' aria-hidden='true' />
        <span className='text-xs'>{t('Cancelled')}</span>
      </div>
    )
  }
  if (sample.status !== 'succeeded') {
    const label =
      sample.error_code === ''
        ? t('Failed')
        : errorCodeLabel(sample.error_code, t)
    return (
      <div className='bg-destructive/5 flex h-full w-full flex-col items-center justify-center gap-1 px-2'>
        <AlertTriangle className='text-destructive size-5' aria-hidden='true' />
        <span className='text-center text-xs break-all'>{label}</span>
        {sample.error_code !== '' && (
          <span className='text-muted-foreground font-mono text-xs break-all'>
            {sample.error_code}
          </span>
        )}
      </div>
    )
  }
  if (sample.artifact_expired) {
    return (
      <div className='text-muted-foreground flex h-full items-center justify-center text-xs'>
        {t('Artifact expired')}
      </div>
    )
  }
  return <SampleArtifactPreview {...props} />
}

export function SampleCard(props: SampleCardProps) {
  const { t } = useTranslation()
  const sample = props.sample

  return (
    <div
      data-selected={props.selected}
      className={cn(
        'group/card bg-card relative min-w-0 rounded-lg border transition-[border-color,box-shadow] duration-150',
        'hover:border-primary/60 hover:shadow-sm',
        props.selected &&
          'border-primary ring-primary hover:border-primary ring-1'
      )}
    >
      <button
        type='button'
        onClick={() => props.onOpen(sample)}
        className='focus-visible:ring-ring block w-full rounded-lg text-left focus-visible:ring-2 focus-visible:outline-none'
      >
        <div className='bg-muted flex aspect-[3/2] min-h-24 items-center justify-center overflow-hidden rounded-t-lg'>
          <SampleCardBody sample={sample} priority={props.priority} />
        </div>
        <div className='space-y-1 px-2.5 py-2 text-xs'>
          <div className='flex items-center gap-1.5'>
            {props.showChannel && (
              <span
                className='truncate font-medium'
                title={sample.channel_name}
              >
                {sample.channel_id === 0
                  ? t('Unattributed channel')
                  : sample.channel_name || `#${sample.channel_id}`}
              </span>
            )}
            {sample.annotation !== '' && (
              <Tag
                className='text-muted-foreground size-3 shrink-0'
                aria-hidden='true'
              />
            )}
            {sample.via_tool && (
              <span
                role='img'
                aria-label={t('Generated via tool call')}
                title={t('Generated via tool call')}
                className='text-muted-foreground shrink-0'
              >
                <Wrench className='size-3' aria-hidden='true' />
              </span>
            )}

            <StatusBadge
              type='text'
              className='text-foreground ml-auto shrink-0 text-xs'
              showDot
              variant={SAMPLE_STATUS_VARIANT[sample.status] ?? 'neutral'}
              label={t(sampleStatusLabel(sample.status))}
              copyable={false}
            />
          </div>
          <div className='text-muted-foreground flex flex-wrap items-center justify-between gap-x-1 tabular-nums'>
            <time
              dateTime={dayjs(sample.created_at).toISOString()}
              title={formatTimestampToDate(sample.created_at, 'milliseconds')}
            >
              {dayjs(sample.created_at).format('MM-DD HH:mm')}
            </time>
            <span className='shrink-0'>
              {formatDurationMs(sample.duration_ms)}
            </span>
          </div>
        </div>
      </button>
      {props.selectable && (
        <Checkbox
          aria-label={t('Select for compare')}
          disabled={props.disabled}
          checked={props.selected}
          onCheckedChange={() => props.onToggleSelect(sample)}
          onClick={(event) => event.stopPropagation()}
          className={cn(
            'bg-background absolute top-2 left-2 shadow-sm disabled:cursor-not-allowed disabled:opacity-50 transition-opacity duration-150',
            'pointer-fine:opacity-0 pointer-fine:group-hover/card:opacity-100 pointer-fine:group-has-[:focus-visible]/card:opacity-100 pointer-fine:group-data-[selecting=true]/wall:opacity-100 pointer-fine:data-checked:opacity-100'
          )}
        />
      )}
    </div>
  )
}

type SampleWallProps = {
  samples: readonly ModelQualitySample[]
  selectedIds: ReadonlySet<number>
  showChannel: boolean
  columns: number
  onToggleSelect: (sample: ModelQualitySample) => void
  onOpen: (sample: ModelQualitySample) => void
  hasMore: boolean
  isFetchingMore: boolean
  onLoadMore: () => void
}

export function SampleWall(props: SampleWallProps) {
  const { t } = useTranslation()

  if (props.samples.length === 0) {
    return (
      <EmptyState
        bordered
        title={t('No samples yet')}
        description={t(
          'Run a test to produce samples for this case and channel.'
        )}
      />
    )
  }
  // Only split the leading preview on multi-row walls. The visibility gate
  // still applies, and scrolling later rows never starts a new priority read.
  const leadingPreview =
    props.samples.length > props.columns
      ? props.samples.find(
          (sample) => sample.status === 'succeeded' && !sample.artifact_expired
        )
      : undefined
  return (
    <div className='space-y-3'>
      <div
        data-selecting={props.selectedIds.size > 0}
        className='group/wall grid gap-3'
        style={{
          gridTemplateColumns: `repeat(${props.columns}, minmax(0, 1fr))`,
        }}
      >
        {props.samples.map((sample) => (
          <SampleCard
            key={sample.id}
            sample={sample}
            priority={sample === leadingPreview}
            selectable={isTerminalSample(sample)}
            disabled={
              !props.selectedIds.has(sample.id) &&
              props.selectedIds.size >= MAX_COMPARE_SAMPLES
            }
            selected={props.selectedIds.has(sample.id)}
            showChannel={props.showChannel}
            onToggleSelect={props.onToggleSelect}
            onOpen={props.onOpen}
          />
        ))}
      </div>
      {props.hasMore && (
        <div className='flex justify-center'>
          <Button
            variant='outline'
            size='sm'
            disabled={props.isFetchingMore}
            onClick={props.onLoadMore}
          >
            {props.isFetchingMore ? t('Loading...') : t('Load more')}
          </Button>
        </div>
      )}
    </div>
  )
}

type CompareTrayProps = {
  count: number
  onCompare: () => void
  onClear: () => void
}

export function CompareTray(props: CompareTrayProps) {
  const { t } = useTranslation()
  if (props.count === 0) return null
  return (
    <div
      className={cn(
        'bg-popover ring-border fixed right-4 bottom-4 z-40 flex max-w-[calc(100%-2rem)] flex-wrap items-center gap-2',
        'rounded-xl p-2 shadow-lg ring-1 sm:p-3',
        'motion-safe:animate-in fade-in slide-in-from-bottom-2 duration-200 ease-[cubic-bezier(0.16,1,0.3,1)]'
      )}
    >
      <span className='overflow-hidden text-sm'>
        <span key={props.count} data-mq-tick='' className='inline-block'>
          {t('{{count}} selected', { count: props.count })}
        </span>
      </span>
      <Button
        size='sm'
        disabled={props.count < 2 || props.count > MAX_COMPARE_SAMPLES}
        onClick={props.onCompare}
      >
        <GitCompareArrows data-icon='inline-start' />
        {t('Compare')}
      </Button>
      <Button size='sm' variant='ghost' onClick={props.onClear}>
        {t('Clear selection')}
      </Button>
    </div>
  )
}
