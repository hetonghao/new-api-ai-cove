/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { render } from '@testing-library/react'
import { cloneElement, type ReactElement } from 'react'
import { describe, expect, it, vi } from 'vitest'

import { DeviMonSettlementTrend } from '../components/devi-mon-settlement-trend'
import type { DeviMonSettlementPricePoint } from '../types'

// The other suite mocks recharts wholesale, which hid the fact that the
// real chart draws no shaded span at all when every sample is missing:
// recharts builds the y axis from the plotted values and drops every
// ReferenceArea while that axis has no scale. These cases render the real
// chart, so only the size probe is replaced - jsdom has no layout for
// ResponsiveContainer to measure.
vi.mock('recharts', async (importOriginal) => {
  const actual = await importOriginal<typeof import('recharts')>()
  return {
    ...actual,
    ResponsiveContainer: ({ children }: { children?: ReactElement }) =>
      cloneElement(
        children as ReactElement<{ width?: number; height?: number }>,
        {
          width: 800,
          height: 208,
        }
      ),
  }
})

const HOUR = 3_600
const END = 1_796_960_121

function point(
  hoursAgo: number,
  overrides: Partial<DeviMonSettlementPricePoint> = {}
): DeviMonSettlementPricePoint {
  return {
    end_at: END - hoursAgo * HOUR,
    revenue_usd: null,
    usd_per_weekly_point: null,
    credit_usd_per_unit: null,
    ...overrides,
  }
}

function spans(container: HTMLElement) {
  return [...container.querySelectorAll('.recharts-reference-area-rect')].map(
    (rect) => ({
      x: Number(rect.getAttribute('x')),
      width: Number(rect.getAttribute('width')),
      height: Number(rect.getAttribute('height')),
    })
  )
}

describe('DeviMonSettlementTrend with the real chart', () => {
  it('shades the whole window when no interval carries a sample', () => {
    const { container } = render(
      <DeviMonSettlementTrend
        pending={false}
        basis=''
        points={[point(5), point(4), point(3), point(2), point(1)]}
      />
    )
    const drawn = spans(container)
    expect(drawn).toHaveLength(1)
    expect(drawn[0].width).toBeGreaterThan(0)
    expect(drawn[0].height).toBeGreaterThan(0)
    // Nothing is plotted, so no fake scale is shown either.
    expect(container.querySelectorAll('.recharts-line-dot')).toHaveLength(0)
    expect([...container.querySelectorAll('.recharts-yAxis text')]).toHaveLength(
      0
    )
  })

  it('shades only the trailing break when the window starts with missing samples', () => {
    const { container } = render(
      <DeviMonSettlementTrend
        pending={false}
        basis=''
        points={[
          point(5),
          point(4),
          point(3, { revenue_usd: 4 }),
          point(2),
          point(1),
        ]}
      />
    )
    // The two leading missing samples are before the first usable interval,
    // not a break in the curve; only the trailing run gets a band.
    expect(spans(container)).toHaveLength(1)
    expect(container.querySelectorAll('.recharts-line-dot')).toHaveLength(1)
  })

  it('draws no span when only the leading intervals are missing', () => {
    const { container } = render(
      <DeviMonSettlementTrend
        pending={false}
        basis=''
        points={[point(5), point(4), point(3, { revenue_usd: 4 }), point(2, { revenue_usd: 6 })]}
      />
    )
    expect(spans(container)).toHaveLength(0)
    expect(container.querySelectorAll('.recharts-line-dot')).toHaveLength(2)
  })

  it('draws no span when every interval carries a sample', () => {
    const { container } = render(
      <DeviMonSettlementTrend
        pending={false}
        basis=''
        points={[
          point(3, { revenue_usd: 4 }),
          point(2, { revenue_usd: 6 }),
          point(1, { revenue_usd: 5 }),
        ]}
      />
    )
    expect(spans(container)).toHaveLength(0)
    expect(container.querySelectorAll('.recharts-line-dot')).toHaveLength(3)
  })
})
