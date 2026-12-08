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
import type { TFunction } from 'i18next'
import { describe, expect, test } from 'vitest'

import {
  bucketTone,
  formatPercentileMs,
  formatTimeRange,
  runTargetCount,
  sanitizeSvg,
  scheduleSummary,
} from '../lib/quality-view'
import type { QualityBucket, QualityConfig, QualitySchedule } from '../types'

function bucket(partial: Partial<QualityBucket>): QualityBucket {
  return { start: 0, end: 0, success: 0, failure: 0, latest_at: 0, ...partial }
}

describe('bucketTone', () => {
  test('a failure-only bucket is red', () => {
    expect(bucketTone(bucket({ failure: 2 }))).toBe('failure')
  })
  test('a mixed bucket with failures >= successes is warning', () => {
    expect(bucketTone(bucket({ success: 2, failure: 2 }))).toBe(
      'mostly_failure'
    )
    expect(bucketTone(bucket({ success: 1, failure: 3 }))).toBe(
      'mostly_failure'
    )
  })
  test('a mixed bucket dominated by successes is info', () => {
    expect(bucketTone(bucket({ success: 3, failure: 1 }))).toBe(
      'mostly_success'
    )
  })
  test('a success-only bucket is green', () => {
    expect(bucketTone(bucket({ success: 2 }))).toBe('success')
  })
  test('an empty bucket is neither red nor green', () => {
    expect(bucketTone(bucket({}))).toBe('empty')
  })
})

describe('formatTimeRange', () => {
  test('a same-day range shows the date once', () => {
    const start = new Date(2026, 8, 27, 14, 0, 48).getTime()
    const end = new Date(2026, 8, 27, 14, 10, 48).getTime()
    expect(formatTimeRange(start, end)).toBe('09-27 14:00 – 14:10')
  })
  test('a range crossing midnight keeps the end date', () => {
    const start = new Date(2026, 8, 27, 23, 55).getTime()
    const end = new Date(2026, 8, 28, 0, 5).getTime()
    expect(formatTimeRange(start, end)).toBe('09-27 23:55 – 09-28 00:05')
  })
})

describe('sanitizeSvg', () => {
  test.each(['href', 'xlink:href'])(
    'preserves both wheel instances when %s references a local shape',
    (attribute) => {
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 80 20">
        <defs><circle id="wheel" cy="10" r="8"/></defs>
        <use ${attribute}="#wheel" x="10"/><use ${attribute}="#wheel" x="70"/>
      </svg>`
      const preview = new DOMParser().parseFromString(
        sanitizeSvg(svg),
        'image/svg+xml'
      )

      expect(preview.querySelector('defs #wheel')).not.toBeNull()
      expect(
        Array.from(preview.querySelectorAll('use'), (wheel) => [
          wheel.getAttribute(attribute),
          wheel.getAttribute('x'),
        ])
      ).toEqual([
        ['#wheel', '10'],
        ['#wheel', '70'],
      ])
    }
  )

  test('strips external references from reused shapes', () => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xml:base="https://example.invalid/wheel.svg">
      <defs><circle id="wheel" r="8"/></defs>
      <use href="#wheel"/>
      <use href="https://example.invalid/wheel.svg#wheel"/>
      <use xlink:href="wheel.svg#wheel"/>
    </svg>`
    const preview = new DOMParser().parseFromString(
      sanitizeSvg(svg),
      'image/svg+xml'
    )

    expect(preview.documentElement.hasAttribute('xml:base')).toBe(false)
    expect(
      Array.from(
        preview.querySelectorAll('use[href], use[xlink\\:href]'),
        (element) => element.getAttribute('href')
      )
    ).toEqual(['#wheel'])
  })

  test.each(['body', 'title', 'head', 'blur'])(
    'keeps the gradient named %s that the drawing fills with',
    (identifier) => {
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 20">
        <defs><linearGradient id="${identifier}"><stop offset="0" stop-color="#ffffff"/></linearGradient></defs>
        <rect width="80" height="20" fill="url(#${identifier})"/>
      </svg>`
      const preview = new DOMParser().parseFromString(
        sanitizeSvg(svg),
        'image/svg+xml'
      )

      expect(preview.querySelector(`defs #${identifier}`)).not.toBeNull()
      expect(
        preview.querySelector('rect')?.getAttribute('fill')
      ).toBe(`url(#${identifier})`)
    }
  )

  test('keeps identifiers DOMPurify would treat as document properties', () => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20">
      <defs><circle id="body" r="4"/><circle id="window" r="4"/></defs>
      <use href="#body" x="5"/><use href="#window" x="15"/>
    </svg>`
    const preview = new DOMParser().parseFromString(
      sanitizeSvg(svg),
      'image/svg+xml'
    )

    expect(preview.querySelector('defs #body')).not.toBeNull()
    expect(preview.querySelector('defs #window')).not.toBeNull()
  })

  test('still drops unsafe identifier values', () => {
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20">
      <rect id="-->" width="5" height="5"/>
      <rect id="</script>" width="5" height="5"/>
    </svg>`
    const preview = new DOMParser().parseFromString(
      sanitizeSvg(svg),
      'image/svg+xml'
    )

    expect(
      Array.from(preview.querySelectorAll('rect'), (rect) =>
        rect.getAttribute('id')
      )
    ).toEqual([null, null])
  })

  test('removes script elements and event handlers, keeps shapes', () => {
    const dirty =
      '<svg viewBox="0 0 10 10" onload="alert(1)"><script>alert(2)</script><rect width="10" height="10"/></svg>'
    const sanitized = sanitizeSvg(dirty)
    expect(sanitized).not.toContain('script')
    expect(sanitized).not.toContain('onload')
    expect(sanitized).toContain('rect')
  })
  test('drops forbidden foreignObject content', () => {
    const dirty = '<svg><foreignObject><div>x</div></foreignObject></svg>'
    expect(sanitizeSvg(dirty)).not.toContain('foreignObject')
  })
})

describe('runTargetCount', () => {
  const base: QualityConfig = {
    model: 'm',
    output_type: 'svg',
    mode: 'route',
    protocol: 'responses',
    token_id: 1,
    channel_ids: [],
    prompt: 'p',
    instruction: '',
    instruction_role: '',
    max_output_tokens: 16384,
    reasoning_effort: '',
    samples_per_target: 2,
    timeout_seconds: 180,
    daily_limit: 50,
  }
  test('route mode always targets the gateway route once', () => {
    expect(runTargetCount(base)).toBe(1)
  })
  test('channel mode counts pinned channels', () => {
    expect(
      runTargetCount({ ...base, mode: 'channel', channel_ids: [1, 2, 3] })
    ).toBe(3)
  })
})

describe('formatPercentileMs', () => {
  const t = ((key: string) => key) as TFunction
  test('p50 null shows a plain dash', () => {
    expect(formatPercentileMs(null, 5, 'p50', t)).toBe('—')
  })
  test('p95 null with few samples explains insufficiency', () => {
    expect(formatPercentileMs(null, 5, 'p95', t)).toBe('Insufficient samples')
  })
  test('p95 null with zero samples shows a dash', () => {
    expect(formatPercentileMs(null, 0, 'p95', t)).toBe('—')
  })
  test('a real p95 formats as seconds', () => {
    expect(formatPercentileMs(1234, 50, 'p95', t)).toBe('1.2s')
  })
})

describe('scheduleSummary', () => {
  const t = ((key: string) => key) as TFunction
  const schedule: QualitySchedule = {
    enabled: false,
    kind: 'interval',
    interval_minutes: 60,
    time: '09:00',
    weekdays: [],
    timezone: 'UTC',
  }
  test('disabled schedules report as off', () => {
    expect(scheduleSummary(schedule, t)).toBe('Schedule off')
  })
  test('interval schedules include the minutes', () => {
    expect(
      scheduleSummary({ ...schedule, enabled: true }, t)
    ).toBe('Every {{minutes}} min')
  })
})
