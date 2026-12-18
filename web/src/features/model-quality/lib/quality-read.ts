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
import type { AxiosResponse } from 'axios'
import { t } from 'i18next'
import { create } from 'zustand'

import { api, type ApiRequestConfig } from '@/lib/api'
import {
  handleServerError,
  markServerErrorHandled,
} from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'

// All panel reads share a single IP budget. Never retry a write here (a run
// can also return 429 when the daily sample budget is exhausted).
export const useQualityPaused = create<boolean>(() => false)
let resumeAt = 0
let timer: ReturnType<typeof setTimeout> | undefined

export function qualityGet<T>(
  url: string,
  config?: ApiRequestConfig
): Promise<AxiosResponse<T>> {
  return runQualityRead(() => api.get<T>(url, config))
}

export async function runQualityRead<T>(request: () => Promise<T>): Promise<T> {
  // Manual refetch and already queued batches can bypass Query's enabled flag.
  if (useQualityPaused.getState()) {
    const error = new Error('Too many requests')
    markServerErrorHandled(error)
    throw error
  }
  try {
    return await request()
  } catch (error) {
    if (getServerErrorStatus(error) !== 429) throw error
    const headers = (
      error as { response?: { headers?: Record<string, string> } }
    ).response?.headers
    const retry = headers?.['retry-after'] ?? headers?.['Retry-After'] ?? ''
    const now = Date.now()
    const delay = /^\d+$/.test(retry)
      ? Number(retry) * 1000
      : Date.parse(retry) - now
    const deadline =
      now + (Number.isFinite(delay) ? Math.max(1000, delay) : 30000)
    if (!useQualityPaused.getState()) {
      handleServerError(error, undefined, {
        title: t(
          'The platform is rate limiting requests. Refresh will resume after the retry delay.'
        ),
      })
    } else {
      markServerErrorHandled(error)
    }
    if (deadline > resumeAt) {
      resumeAt = deadline
      useQualityPaused.setState(true)
      clearTimeout(timer)
      timer = setTimeout(() => {
        resumeAt = 0
        useQualityPaused.setState(false)
      }, deadline - now)
    }
    throw error
  }
}

// Do not retain restricted or deleted data when access changes.
export function qualityReadFailed(query: {
  isError: boolean
  data: unknown
  error: unknown
}): boolean {
  if (!query.isError) return false
  const status = getServerErrorStatus(query.error)
  return (
    query.data === undefined ||
    (status !== undefined && status < 500 && status !== 429 && status !== 408)
  )
}
