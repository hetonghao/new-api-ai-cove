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
// The ChatGPT usage response names the subscription tier in plan_type. Only
// the three Pro plans the fleet runs on are known here, so anything else,
// including the empty value a failed read leaves behind, has no tier.
export type PlanTier = {
  readonly key: string
  readonly label: string
  // The plan's weekly multiplier, matching the backend's deviMonTiers.
  readonly weight: number
  // One tint per plan, built from the theme's own colour tokens.
  readonly className: string
}

const PLAN_TIERS: Record<string, PlanTier> = {
  prolite: {
    key: 'prolite',
    label: 'Pro 100',
    weight: 10,
    className: 'border-info/40 bg-info/10 text-info',
  },
  pro: {
    key: 'pro',
    label: 'Pro 200',
    weight: 20,
    className: 'border-success/40 bg-success/10 text-success',
  },
  promax: {
    key: 'promax',
    label: 'Pro 500',
    weight: 50,
    className: 'border-warning/40 bg-warning/10 text-warning',
  },
}

export function planTierFor(
  planType: string | null | undefined
): PlanTier | null {
  if (typeof planType !== 'string') return null
  return PLAN_TIERS[planType.trim().toLowerCase()] ?? null
}
