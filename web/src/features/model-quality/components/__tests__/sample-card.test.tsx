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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import type { ModelQualitySample } from '../../types'
import { SampleCard, SampleWall } from '../sample-wall'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))

vi.mock('@/lib/api', () => ({
  api: { get },
}))

function makeSample(partial: Partial<ModelQualitySample>): ModelQualitySample {
  return {
    id: 1,
    run_id: 'run-1',
    ordinal: 1,
    case_id: 1,
    version: 1,
    target_channel_id: 0,
    channel_id: 5,
    channel_name: 'chan-a',
    model: 'm',
    response_model: 'm',
    output_type: 'svg',
    source: 'manual',
    status: 'succeeded',
    request_success: true,
    request_id: '',
    started_at: 1,
    created_at: 1,
    finished_at: 2,
    duration_ms: 1200,
    first_text_ms: null,
    input_tokens: null,
    output_tokens: null,
    error_code: '',
    validation: '',
    finish_reason: '',
    annotation: '',
    note: '',
    annotated_by: 0,
    annotated_at: 0,
    artifact_expired: false,
    pinned: false,
    via_tool: false,
    ...partial,
  }
}

function renderCard(sample: ModelQualitySample, selected = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  return render(
    <Wrapper>
      <SampleCard
        sample={sample}
        selectable
        selected={selected}
        showChannel
        onToggleSelect={vi.fn()}
        onOpen={vi.fn()}
      />
    </Wrapper>
  )
}

function sampleWall(
  samples: ModelQualitySample[],
  selectedIds = new Set<number>()
) {
  const client = new QueryClient()
  return (
    <QueryClientProvider client={client}>
      <SampleWall
        samples={samples}
        selectedIds={selectedIds}
        showChannel
        columns={4}
        onToggleSelect={vi.fn()}
        onOpen={vi.fn()}
        hasMore={false}
        isFetchingMore={false}
        onLoadMore={vi.fn()}
      />
    </QueryClientProvider>
  )
}

describe('SampleCard', () => {
  beforeEach(() => {
    get.mockReset()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  test('only visible samples load together and revisiting uses cached previews', async () => {
    const reveal: (() => void)[] = []
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(
          private callback: (
            entries: { target: Element; isIntersecting: boolean }[]
          ) => void
        ) {}
        observe(target: Element) {
          reveal.push(() => this.callback([{ target, isIntersecting: true }]))
        }
        disconnect() {}
      }
    )
    get.mockResolvedValue({
      data: {
        success: true,
        data: [
          { sample_id: 2, text: 'second' },
          { sample_id: 1, text: 'first' },
        ],
      },
    })
    const samples = [1, 2, 3].map((id) =>
      makeSample({ id, output_type: 'text' })
    )
    const wall = sampleWall(samples)
    const view = render(wall)
    expect(get).not.toHaveBeenCalled()
    expect(view.container.querySelector('[aria-busy=true]')).toBeNull()
    act(() => {
      reveal[0]()
      reveal[1]()
    })
    expect(await screen.findByText('first')).toBeInTheDocument()
    expect(await screen.findByText('second')).toBeInTheDocument()
    expect(get).toHaveBeenCalledExactlyOnceWith(
      '/api/model-quality/artifacts',
      { params: { ids: '1,2' } }
    )
    view.rerender(null)
    view.rerender(wall)
    expect(screen.getByText('first')).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(1)
  })

  test('the first usable preview appears before the rest of a multi-row wall', async () => {
    let completeBatch!: () => void
    const waiting = new Promise<void>((resolve) => {
      completeBatch = resolve
    })
    get.mockImplementation(async (url: string) => {
      if (url.endsWith('/artifact')) {
        return {
          data: { success: true, data: { sample_id: 3, text: 'first' } },
        }
      }
      await waiting
      return {
        data: {
          success: true,
          data: [4, 5, 6].map((id) => ({ sample_id: id, text: `item ${id}` })),
        },
      }
    })
    const wall = sampleWall([
      makeSample({ id: 1, status: 'failed' }),
      makeSample({ id: 2, artifact_expired: true }),
      ...[3, 4, 5, 6].map((id) => makeSample({ id, output_type: 'text' })),
    ])
    const view = render(wall)
    expect(await screen.findByText('first')).toBeVisible()
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(get.mock.calls[0][0]).toBe('/api/model-quality/samples/3/artifact')
    expect(get).toHaveBeenCalledWith('/api/model-quality/artifacts', {
      params: { ids: '4,5,6' },
    })
    expect(screen.queryByText('item 4')).not.toBeInTheDocument()
    expect(view.container.querySelectorAll('[aria-busy=true]')).toHaveLength(3)
    completeBatch()
    expect(await screen.findByText('item 4')).toBeVisible()
    expect(view.container.querySelector('[aria-busy=true]')).toBeNull()
    view.rerender(null)
    view.rerender(wall)
    expect(screen.getByText('first')).toBeVisible()
    expect(get).toHaveBeenCalledTimes(2)
  })

  test('simultaneous 429s across single and batched reads notify once and respect the longer retry delay', async () => {
    vi.useFakeTimers()
    const notify = vi.spyOn(toast, 'error').mockReturnValue('limited')
    const samples = Array.from({ length: 25 }, (_, i) =>
      makeSample({ id: i + 1, output_type: 'text' })
    )
    const failure = (seconds: string) => ({
      response: { status: 429, headers: { 'retry-after': seconds } },
    })
    let rejectFirst!: (reason: unknown) => void
    const pending = new Promise<never>((_, reject) => {
      rejectFirst = reject
    })
    get
      .mockReturnValueOnce(pending)
      .mockRejectedValueOnce(failure('2'))
      .mockImplementation(async (url: string, config) => {
        if (url.endsWith('/artifact')) {
          return {
            data: { success: true, data: { sample_id: 1, text: 'loaded 1' } },
          }
        }
        const { params } = config
        return {
          data: {
            success: true,
            data: params.ids.split(',').map((id: string) => ({
              sample_id: Number(id),
              text: `loaded ${id}`,
            })),
          },
        }
      })
    render(sampleWall(samples))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100)
    })
    expect(get).toHaveBeenCalledTimes(2)
    await act(async () => {
      rejectFirst(failure('5'))
      await vi.advanceTimersByTimeAsync(3000)
    })
    expect(notify).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledTimes(2)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100)
    })
    expect(screen.getByText('loaded 1')).toBeInTheDocument()
    expect(screen.getByText('loaded 25')).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(4)
  })

  test('a succeeded svg sample renders the sanitized artifact image', async () => {
    get.mockResolvedValue({
      data: {
        success: true,
        data: [
          {
            sample_id: 1,
            text: '',
            svg: '<svg xmlns="http://www.w3.org/2000/svg"><script>bad()</script><rect width="10" height="10"/></svg>',
            sha256: 'x',
            validation_version: 'svg-static-v1',
            expired: false,
          },
        ],
      },
    })
    renderCard(makeSample({}))
    const image = await screen.findByAltText('Sample preview')
    await waitFor(() => {
      expect(image.getAttribute('src')).toMatch(/^data:image\/svg\+xml/)
    })
    const src = decodeURIComponent(image.getAttribute('src') ?? '')
    expect(src).toContain('rect')
    expect(src).not.toContain('script')
    expect(image.parentElement).toHaveAttribute('aria-busy', 'true')
    fireEvent.load(image)
    expect(image.parentElement).toHaveAttribute('aria-busy', 'false')
  })

  test('only a tool-generated sample shows the tool call marker', () => {
    get.mockResolvedValue({ data: { success: false, message: 'x' } })
    const plain = renderCard(makeSample({}))
    expect(
      screen.queryByRole('img', { name: 'Generated via tool call' })
    ).not.toBeInTheDocument()
    plain.unmount()

    renderCard(makeSample({ via_tool: true }))
    expect(
      screen.getByRole('img', { name: 'Generated via tool call' })
    ).toBeInTheDocument()
  })

  test('a failed sample shows the mapped error label without artifact fetch', () => {
    renderCard(makeSample({ status: 'failed', error_code: 'timeout' }))
    expect(screen.getByText('Request timed out')).toBeInTheDocument()
    expect(get).not.toHaveBeenCalled()
  })

  test('failed preview sits on muted canvas, image branch keeps white', async () => {
    get.mockResolvedValue({
      data: {
        success: true,
        data: [
          {
            sample_id: 1,
            text: '',
            svg: '<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>',
            sha256: 'x',
            validation_version: 'svg-static-v1',
            expired: false,
          },
        ],
      },
    })
    const failed = renderCard(
      makeSample({ status: 'failed', error_code: 'timeout' })
    )
    const failedCanvas = failed.container.querySelector('.aspect-\\[3\\/2\\]')
    expect(failedCanvas?.className).not.toContain('bg-white')
    failed.unmount()

    renderCard(makeSample({}))
    const image = await screen.findByAltText('Sample preview')
    expect(image.parentElement?.className).toContain('bg-white')
    fireEvent.error(image)
    expect(screen.getByText('Preview unavailable')).toBeVisible()
    expect(screen.queryByAltText('Sample preview')).not.toBeInTheDocument()
  })

  test('an unknown error code falls back to the raw code in monospace', () => {
    renderCard(makeSample({ status: 'failed', error_code: 'vendor_xyz_500' }))
    expect(screen.getAllByText('vendor_xyz_500').length).toBeGreaterThanOrEqual(
      1
    )
  })

  test('an http_ code maps to a readable upstream status label', () => {
    renderCard(makeSample({ status: 'failed', error_code: 'http_500' }))
    expect(screen.getByText('Upstream returned HTTP 500')).toBeInTheDocument()
    expect(screen.getByText('http_500')).toBeInTheDocument()
  })

  test('a selected card checks its compare box and marks the card selected', () => {
    const { container } = renderCard(
      makeSample({ status: 'failed', error_code: 'timeout' }),
      true
    )

    expect(
      screen.getByRole('checkbox', { name: 'Select for compare' })
    ).toBeChecked()
    expect(container.firstElementChild).toHaveAttribute('data-selected', 'true')
  })

  test('a pending sample shows status text and never fetches an artifact', () => {
    renderCard(makeSample({ status: 'pending' }))
    expect(screen.getAllByText('Pending').length).toBeGreaterThan(0)
    expect(get).not.toHaveBeenCalled()
  })
})

test('a long channel can truncate without shrinking the sample status or duration', () => {
  const channel = 'very-long-channel-name'.repeat(8)
  renderCard(
    makeSample({
      channel_name: channel,
      status: 'failed',
      error_code: 'timeout',
    })
  )
  expect(screen.getByTitle(channel)).toHaveClass('truncate')
  expect(screen.getByTitle('Failed')).toHaveClass('shrink-0')
  expect(screen.getByText('1.2s')).toHaveClass('shrink-0')
})

test('at the comparison limit only selected cards can still be toggled', () => {
  const samples = [1, 2, 3, 4, 5].map((id) =>
    makeSample({ id, status: 'failed' })
  )
  render(sampleWall(samples, new Set([1, 2, 3, 4])))
  const boxes = screen.getAllByRole('checkbox')
  expect(boxes[0]).toBeChecked()
  expect(boxes[0]).not.toHaveAttribute('aria-disabled', 'true')
  expect(boxes[4]).toHaveAttribute('aria-disabled', 'true')
})
