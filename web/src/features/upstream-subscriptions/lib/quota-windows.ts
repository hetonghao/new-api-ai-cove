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

import type { SubscriptionQuotaWindow } from '../types'

export function quotaWindowStates(
  windows: readonly SubscriptionQuotaWindow[] = []
) {
  const exhausted = windows.filter(
    (window) =>
      (window.used_percent !== null && window.used_percent >= 100) ||
      (window.status === 'ok' && window.remaining_credits === '0')
  )
  const monthly = exhausted.find(({ key }) => key === 'monthly')
  const inheritedFrom = {
    rolling: monthly ?? exhausted.find(({ key }) => key === 'weekly'),
    weekly: monthly,
    monthly: undefined,
  }
  return {
    hasExhaustedWindow: exhausted.length > 0,
    windows: windows.map((window) => ({
      window: exhausted.includes(window)
        ? { ...window, used_percent: 100 }
        : window,
      inheritedFrom: inheritedFrom[window.key],
    })),
  }
}
