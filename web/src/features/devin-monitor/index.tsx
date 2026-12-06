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

import { useState } from 'react'

import { DeviMonMonitor } from './components/devi-mon-monitor'
import { DeviMonSettingsPanel } from './components/devi-mon-settings'
import { DeviMonSettlementHistoryPanel } from './components/devi-mon-settlement-history'
import type { DevinSort } from './sort'

export function DeviMonPage(props: {
  readonly sort: DevinSort
  readonly onSortChange: (sort: DevinSort) => void
}) {
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  if (historyOpen) {
    return <DeviMonSettlementHistoryPanel onClose={() => setHistoryOpen(false)} />
  }
  return settingsOpen ? (
    <DeviMonSettingsPanel onClose={() => setSettingsOpen(false)} />
  ) : (
    <DeviMonMonitor
      {...props}
      onOpenSettings={() => setSettingsOpen(true)}
      onOpenHistory={() => setHistoryOpen(true)}
    />
  )
}
