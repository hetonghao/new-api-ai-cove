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
import { CircleAlert, Image as ImageIcon, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  dotColorMap,
  textColorMap,
  StatusBadge,
  type StatusVariant,
} from '@/components/status-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatUseTime } from '@/lib/format'
import { cn } from '@/lib/utils'

import { getFirstResponseTimeColor, getResponseTimeColor } from '../lib/format'
import type { LogOtherData } from '../types'
import { ImagineSourceMarker } from './imagine-source-marker'

/**
 * Softened fills for the full-height timing bar. The bar sits directly beside
 * dense numeric text, so the saturated `dotColorMap` tones (tuned for small
 * dots and badges) read as too high-contrast at that size; a translucent fill
 * keeps the status legible while matching the page's muted palette.
 */
const barColorMap: Record<StatusVariant, string> = {
  ...dotColorMap,
  success: 'bg-success/90',
  warning: 'bg-warning/80',
  danger: 'bg-destructive/80',
  neutral: 'bg-neutral/80',
}

interface TimingMetricsCellProps {
  useTimeSec: number
  completionTokens: number
  frtMs?: number
  isStream: boolean
  className?: string
  /**
   * `bar` (default) draws a full-height color segment beside the labels,
   * matching the dense desktop table. `dot` swaps that segment for small
   * status dots inline with each label, matching the lighter-weight status
   * indicator used elsewhere on the mobile card.
   */
  indicator?: 'bar' | 'dot'
  compact?: boolean
}

export function TimingMetricsCell(props: TimingMetricsCellProps) {
  const { t } = useTranslation()
  const indicator = props.indicator ?? 'bar'
  const showFirstToken = props.isStream
  const firstTokenSeconds =
    props.frtMs != null && props.frtMs > 0 ? props.frtMs / 1000 : null
  const firstTokenVariant: StatusVariant =
    firstTokenSeconds == null
      ? 'neutral'
      : getFirstResponseTimeColor(firstTokenSeconds)
  const totalTimeVariant = getResponseTimeColor(
    props.useTimeSec,
    props.completionTokens
  )
  const firstTokenLabel =
    firstTokenSeconds == null ? t('N/A') : formatUseTime(firstTokenSeconds)
  const totalTimeLabel = formatUseTime(props.useTimeSec)

  const labels = (
    <div
      className={cn(
        'flex min-h-8 min-w-0 flex-col justify-center gap-0.5 text-xs leading-tight',
        props.compact &&
          'min-h-0 flex-row flex-wrap items-center gap-x-2.5 gap-y-1'
      )}
    >
      {showFirstToken && (
        <div className='flex items-baseline gap-1.5'>
          {indicator === 'dot' && (
            <span
              aria-hidden
              className={cn(
                'size-1.5 shrink-0 rounded-full',
                dotColorMap[firstTokenVariant]
              )}
            />
          )}
          <span className='text-muted-foreground shrink-0'>
            {t('First token')}
          </span>
          <span className={cn('tabular-nums', textColorMap[firstTokenVariant])}>
            {firstTokenLabel}
          </span>
        </div>
      )}
      <div className='flex items-baseline gap-1.5'>
        {indicator === 'dot' && (
          <span
            aria-hidden
            className={cn(
              'size-1.5 shrink-0 rounded-full',
              dotColorMap[totalTimeVariant]
            )}
          />
        )}
        <span className='text-muted-foreground shrink-0'>{t('Duration')}</span>
        <span className={cn('tabular-nums', textColorMap[totalTimeVariant])}>
          {totalTimeLabel}
        </span>
      </div>
    </div>
  )

  if (indicator === 'dot') {
    return (
      <div className={cn('flex items-stretch', props.className)}>{labels}</div>
    )
  }

  return (
    <div className={cn('flex items-stretch gap-2', props.className)}>
      <span
        aria-hidden
        className={cn(
          'flex w-1 shrink-0 flex-col overflow-hidden rounded-full',
          !showFirstToken && barColorMap[totalTimeVariant]
        )}
      >
        {showFirstToken && (
          <>
            <span className={cn('flex-1', barColorMap[firstTokenVariant])} />
            <span className={cn('flex-1', barColorMap[totalTimeVariant])} />
          </>
        )}
      </span>
      {labels}
    </div>
  )
}

const clientAgents = new Map<
  string,
  { name: string; icon: string; invert?: boolean }
>([
  ['codex', { name: 'Codex', icon: 'codex.svg', invert: true }],
  ['claude', { name: 'Claude Code', icon: 'claude.svg' }],
  ['claude-desktop', { name: 'Claude Desktop', icon: 'claude.svg' }],
  ['pi', { name: 'Pi', icon: 'pi.svg' }],
  ['opencode', { name: 'OpenCode', icon: 'opencode.svg', invert: true }],
  ['mcode', { name: 'MiniMax Code', icon: 'mcode.svg' }],
  ['dsh', { name: 'DeepSeek Harness', icon: 'dsh.svg' }],
  ['agy', { name: 'Antigravity', icon: 'agy.svg' }],
  ['grokbuild', { name: 'Grok Build', icon: 'grokbuild.svg', invert: true }],
  ['openclaw', { name: 'OpenClaw', icon: 'openclaw.svg' }],
  ['hermes', { name: 'Hermes', icon: 'hermes.png' }],
  ['kimi', { name: 'Kimi Code', icon: 'kimi.svg', invert: true }],
  ['omp', { name: 'Oh My Pi', icon: 'omp.svg' }],
  ['workbuddy', { name: 'WorkBuddy', icon: 'workbuddy.svg' }],
  ['zcode', { name: 'ZCode', icon: 'zcode.png' }],
  ['gemini', { name: 'Gemini CLI', icon: 'gemini.svg' }],
  ['copilot', { name: 'Copilot CLI', icon: 'copilot.svg', invert: true }],
  ['codebuddy', { name: 'CodeBuddy CLI', icon: 'codebuddy.svg', invert: true }],
  ['qoder', { name: 'Qoder CLI', icon: 'qoder.svg', invert: true }],
])

interface StreamTpsCellProps {
  isStream: boolean
  isWebSocket?: boolean
  isTurbo?: boolean
  clientAgent?: string
  isTurboWarmup?: boolean
  turboVersion?: string
  turboImagesCompressed?: number
  turboZstd?: boolean
  isImagine?: boolean
  compact?: boolean
  /** Task logs are asynchronous jobs; stream vs non-stream does not apply. */
  isTask?: boolean
  /** The task request returned its result inline, so it is a synchronous call. */
  isSyncTask?: boolean
  tokensPerSecond?: number | null
  streamStatus?: LogOtherData['stream_status']
  className?: string
}

export function StreamTpsCell(props: StreamTpsCellProps) {
  const { t } = useTranslation()
  const showStreamError =
    props.isStream && props.streamStatus && props.streamStatus.status !== 'ok'
  const tpsLabel =
    props.tokensPerSecond != null
      ? `${Math.round(props.tokensPerSecond)} t/s`
      : '—'
  let streamLabel = props.isStream ? t('Stream') : t('Non-stream')
  if (props.isTask) {
    streamLabel = props.isSyncTask ? t('Sync') : t('Async')
  }
  const agent = clientAgents.get(props.clientAgent ?? '')
  let sourceLabel = t('From Turbo')
  if (agent) {
    sourceLabel = props.isTurbo
      ? `${sourceLabel} · ${agent.name}`
      : t('From {{agent}}', { agent: agent.name })
  }
  const turboVersionLabel =
    props.isTurbo && props.turboVersion
      ? `${t('Version')} ${props.turboVersion}`
      : null
  const count = props.turboImagesCompressed ?? 0
  const hasImages = props.isTurbo && Number.isSafeInteger(count) && count > 0
  const compressionLabel = [
    props.isTurbo && props.turboZstd ? t('zstd compression') : null,
    hasImages ? t('Attached images compressed: {{count}}', { count }) : null,
  ]
    .filter(Boolean)
    .join(' · ')
  const sourceAriaLabel = [sourceLabel, turboVersionLabel, compressionLabel]
    .filter(Boolean)
    .join(' / ')
  const webSocketMarker = props.isWebSocket ? (
    <TooltipProvider delay={150}>
      <Tooltip>
        <TooltipTrigger
          render={
            <button
              type='button'
              className='border-info/25 bg-info/10 text-info hover:bg-info/15 focus-visible:ring-info/50 inline-flex h-4 cursor-default items-center rounded border px-1 font-mono text-[9px] font-semibold tracking-wide transition-colors focus-visible:ring-2 focus-visible:outline-none'
              aria-label={t('WebSocket acceleration channel')}
            >
              WS
            </button>
          }
        />
        <TooltipContent>{t('WebSocket acceleration channel')}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  ) : null
  const sourceMarker =
    props.isTurbo || agent ? (
      <TooltipProvider delay={150}>
        <Tooltip>
          <TooltipTrigger
            render={
              <button
                type='button'
                className={cn(
                  'inline-flex h-4 shrink-0 cursor-default items-center justify-center rounded-full transition-transform duration-200 hover:scale-110 focus-visible:ring-2 focus-visible:outline-none',
                  props.isTurbo
                    ? 'text-success hover:bg-success/15 focus-visible:ring-success/50'
                    : 'hover:bg-muted focus-visible:ring-ring/50',
                  hasImages || (agent && props.isTurbo)
                    ? 'gap-px ps-0.5 pe-0.75'
                    : 'w-4'
                )}
                aria-label={sourceAriaLabel}
              >
                {agent && (
                  <img
                    src={`/static/agents/${agent.icon}`}
                    alt=''
                    className={cn(
                      'size-3 object-contain',
                      agent.invert && 'dark:invert dark:hue-rotate-180'
                    )}
                  />
                )}
                {props.isTurbo && (
                  <Zap className='fill-success/20 size-3' aria-hidden='true' />
                )}
                {hasImages && (
                  <ImageIcon className='size-3' aria-hidden='true' />
                )}
              </button>
            }
          />
          <TooltipContent>
            <div className='space-y-0.5 text-xs'>
              <p>{sourceLabel}</p>
              {turboVersionLabel && (
                <p className='font-mono'>{turboVersionLabel}</p>
              )}
              {compressionLabel && <p>{compressionLabel}</p>}
            </div>
          </TooltipContent>
        </Tooltip>
      </TooltipProvider>
    ) : null

  return (
    <div
      className={cn(
        'flex shrink-0 flex-col items-start justify-center gap-0.5 text-xs leading-tight',
        props.compact && 'flex-row flex-wrap items-center gap-1.5',
        props.className
      )}
    >
      <span
        className={cn(
          'inline-flex items-center gap-1 font-medium',
          props.isStream ? 'text-info' : 'text-muted-foreground'
        )}
      >
        {streamLabel}
        {webSocketMarker}
        {sourceMarker}
        {props.isImagine && <ImagineSourceMarker />}
        {showStreamError && (
          <TooltipProvider>
            <Tooltip>
              <TooltipTrigger
                render={<CircleAlert className='text-destructive size-3' />}
              />
              <TooltipContent>
                <div className='space-y-0.5 text-xs'>
                  <p>
                    {t('Stream Status')}: {t('Error')}
                  </p>
                  <p>{props.streamStatus?.end_reason || 'unknown'}</p>
                  {(props.streamStatus?.error_count ?? 0) > 0 && (
                    <p>
                      {t('Soft Errors')}: {props.streamStatus?.error_count}
                    </p>
                  )}
                </div>
              </TooltipContent>
            </Tooltip>
          </TooltipProvider>
        )}
      </span>
      {(props.isTurboWarmup ||
        !props.compact ||
        (props.isStream && props.tokensPerSecond != null)) && (
        <span
          className={cn(
            'text-muted-foreground/60 tabular-nums',
            !props.isTurboWarmup && 'px-0.5'
          )}
        >
          {props.isTurboWarmup ? (
            <StatusBadge
              label={t('Turbo warm-up request')}
              variant='success'
              size='sm'
              copyable={false}
              type='badge'
              className='border-success/30 bg-success/10 border'
            />
          ) : (
            tpsLabel
          )}
        </span>
      )}
    </div>
  )
}
