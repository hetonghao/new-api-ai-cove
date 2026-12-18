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
import type { QueryClient } from '@tanstack/react-query'

import { requireServerSuccess } from '@/lib/server-error-message'

import { getQualityArtifact, getQualityArtifacts } from '../api'
import { SAMPLES_PAGE_SIZE } from '../constants'
import type { QualityArtifact } from '../types'

// Batch only the transport. Each sample keeps its own cache entry shared
// with the detail and comparison dialogs, independent of scroll order.
const pending = new WeakMap<
  QueryClient,
  {
    ids: number[]
    result: Promise<QualityArtifact[]>
  }
>()

export async function loadPreview(
  client: QueryClient,
  sampleId: number,
  priority = false
): Promise<QualityArtifact> {
  if (priority) {
    const result = requireServerSuccess(await getQualityArtifact(sampleId))
    if (result.data?.sample_id !== sampleId) {
      throw new Error('Preview unavailable')
    }
    return result.data
  }

  let batch = pending.get(client)
  if (!batch || batch.ids.length === SAMPLES_PAGE_SIZE) {
    const ids: number[] = []
    const result = new Promise<void>((resolve) => setTimeout(resolve, 16)).then(
      async () => {
        if (pending.get(client)?.ids === ids) pending.delete(client)
        return requireServerSuccess(await getQualityArtifacts(ids)).data ?? []
      }
    )
    batch = { ids, result }
    pending.set(client, batch)
  }
  batch.ids.push(sampleId)
  const artifact = (await batch.result).find(
    (item) => item.sample_id === sampleId
  )
  if (!artifact) throw new Error('Preview unavailable')
  return artifact
}
