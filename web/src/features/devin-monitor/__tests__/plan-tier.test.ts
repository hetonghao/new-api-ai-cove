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
import { describe, expect, it } from 'vitest'

import { planTierFor } from '../lib/plan-tier'

describe('planTierFor', () => {
  it('maps the three Pro plans the fleet runs on', () => {
    expect(planTierFor('prolite')?.label).toBe('Pro 100')
    expect(planTierFor('pro')?.label).toBe('Pro 200')
    expect(planTierFor('promax')?.label).toBe('Pro 500')
  })

  it('carries the weekly multiplier each plan weighs with', () => {
    expect(planTierFor('prolite')?.weight).toBe(10)
    expect(planTierFor('pro')?.weight).toBe(20)
    expect(planTierFor('promax')?.weight).toBe(50)
  })

  it('ignores case and surrounding whitespace from the upstream field', () => {
    expect(planTierFor(' ProMax ')?.label).toBe('Pro 500')
  })

  it('gives each plan its own colour', () => {
    const colours = ['prolite', 'pro', 'promax'].map(
      (plan) => planTierFor(plan)?.className
    )
    expect(new Set(colours).size).toBe(3)
  })

  it('has no tier for an unreadable or unknown plan', () => {
    expect(planTierFor('')).toBeNull()
    expect(planTierFor('   ')).toBeNull()
    expect(planTierFor('team')).toBeNull()
    expect(planTierFor(undefined)).toBeNull()
  })
})
