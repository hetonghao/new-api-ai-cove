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
import type { Channel } from '../types'

export type PriorityPosition = 'before' | 'after' | 'same'
export type PriorityDrop = {
  id: number
  target_id: number
  position: PriorityPosition
}
export type PriorityChange = {
  id: number
  previous: number | null
  priority: number | null
}
export type PriorityOrder = {
  revision: string
  items: { id: number; priority: number | null }[]
  changes: PriorityChange[]
}
export type PriorityMove = Partial<PriorityDrop> & {
  revision: string
  preview?: boolean
  restore?: PriorityChange[]
}

function compareWithinTier(a: Channel, b: Channel) {
  const weightOrder = (b.weight ?? 0) - (a.weight ?? 0)
  if (weightOrder !== 0) return weightOrder

  // Code points sort in the same order as the UTF-8 names in the database.
  let offset = 0
  for (const char of a.name) {
    const other = b.name.codePointAt(offset)
    if (other === undefined) return 1
    const difference = (char.codePointAt(0) ?? 0) - other
    if (difference !== 0) return difference
    offset += char.length
  }
  return offset - b.name.length || b.id - a.id
}

/** Positions are canonical (descending priority), independent of the view. */
export function previewPriorityDrop(
  channels: Channel[],
  drop: PriorityDrop,
  desc: boolean
): Channel[] {
  const moving = channels.find((channel) => channel.id === drop.id)
  const target = channels.find((channel) => channel.id === drop.target_id)
  if (!moving || !target) return channels
  const remaining = channels.filter((channel) => channel.id !== moving.id)
  const tier = target.priority ?? 0
  const indices = remaining.flatMap((channel, index) =>
    (channel.priority ?? 0) === tier ? [index] : []
  )
  let index = indices[0]
  if (drop.position === 'same') {
    index =
      indices.find((i) => compareWithinTier(moving, remaining[i]) < 0) ??
      (indices.at(-1) ?? 0) + 1
  } else if ((drop.position === 'after') === desc) {
    index = (indices.at(-1) ?? 0) + 1
  }
  remaining.splice(index, 0, moving)
  return remaining
}

export function applyPriorityPreview(
  channels: Channel[],
  order: PriorityOrder,
  desc: boolean
): Channel[] {
  const priorities = new Map(
    order.items.map((item) => [item.id, item.priority])
  )
  return channels
    .map((channel) => ({
      ...channel,
      priority: priorities.get(channel.id) ?? 0,
    }))
    .sort(
      (a, b) =>
        ((a.priority ?? 0) - (b.priority ?? 0)) * (desc ? -1 : 1) ||
        compareWithinTier(a, b)
    )
}
