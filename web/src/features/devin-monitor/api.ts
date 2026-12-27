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

import { isAxiosError } from 'axios'
import { z } from 'zod'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { AccountNotes } from './lib/account-notes'
import {
  deviMonAccountSchema,
  deviMonExhaustionResultSchema,
  deviMonInventorySchema,
  deviMonChannelAccountSchema,
  deviMonOpenAIAccountSchema,
  deviMonChannelKeySchema,
  type DeviMonOpenAIAccount,
  deviMonSettingsSchema,
  deviMonAccountWeeklyHistorySchema,
  deviMonSettlementPageSchema,
  deviMonSettlementSummarySchema,
  deviMonStateSchema,
  type DeviMonSettings,
  type DeviMonPolicyUpdate,
  type DeviMonSettlementWindow,
} from './types'

const BASE_PATH = '/api/devin-monitor'

function deviMonData<T>(payload: unknown, schema: z.ZodType<T>): T {
  const response = z
    .object({ success: z.literal(true), data: z.unknown() })
    .parse(requireServerSuccess(payload))
  return schema.parse(response.data)
}

// The monitor already shows stale readings or a pending estimate inline.
export const monitorReadOptions = {
  meta: { errorToast: false },
  retry: (failureCount: number, error: unknown) =>
    failureCount === 0 && isAxiosError(error) && error.code === 'ERR_NETWORK',
}

export const deviMonQueryKey = ['devin-monitor'] as const
export const deviMonSettingsKey = ['devin-monitor', 'config'] as const
export const deviMonAccountsKey = ['devin-monitor', 'accounts'] as const
export const deviMonInventoryKey = ['devin-monitor', 'devin'] as const
export const deviMonOpenAIAccountsKey = ['devin-monitor', 'openai'] as const
export const deviMonChannelKeysQuery = [
  'devin-monitor',
  'channel-keys',
] as const
export const deviMonSettlementSummaryKey = (window: DeviMonSettlementWindow) =>
  ['devin-monitor', 'settlements', 'summary', window] as const
export const deviMonSettlementHistoryKey = (
  window: DeviMonSettlementWindow,
  page: number,
  pageSize: number
) =>
  ['devin-monitor', 'settlements', 'history', window, page, pageSize] as const

export async function getDeviMonInventory(signal?: AbortSignal) {
  const response = await api.get<unknown>(`${BASE_PATH}/accounts/devin`, {
    signal,
    disableDuplicate: true,
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  return deviMonData(response.data, deviMonInventorySchema)
}

export async function setDeviMonRouting(
  email: string,
  field: 'priority' | 'weight',
  value: number
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/devin-routing`,
    { email, field, value },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

export async function getDeviMonState(signal?: AbortSignal) {
  const response = await api.get<unknown>(BASE_PATH, {
    signal,
    disableDuplicate: true,
  })
  return deviMonData(response.data, deviMonStateSchema)
}

export async function collectDeviMon() {
  const response = await api.post<unknown>(`${BASE_PATH}/collect`)
  return deviMonData(response.data, deviMonStateSchema)
}

export async function refreshDeviMonAccount(email: string) {
  const response = await api.post<unknown>(
    `${BASE_PATH}/accounts/refresh`,
    { email },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

export async function setDeviMonAccountPolicy(
  email: string,
  resetKey: string,
  policy: DeviMonPolicyUpdate,
  quotaWasAvailable: boolean
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/auto-reset`,
    {
      email,
      reset_key: resetKey,
      ...policy,
      ...(quotaWasAvailable && { quota_was_available: true }),
    },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  return deviMonData(response.data, deviMonExhaustionResultSchema)
}

export async function confirmDeviMonAccountReset(
  email: string,
  offerId: string
) {
  const response = await api.post<unknown>(
    `${BASE_PATH}/accounts/reset`,
    { email, offer_id: offerId },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  return deviMonData(response.data, deviMonAccountSchema)
}

export async function getDeviMonChannelAccounts(signal?: AbortSignal) {
  const response = await api.get<unknown>(`${BASE_PATH}/accounts`, {
    signal,
    disableDuplicate: true,
  })
  return deviMonData(response.data, z.array(deviMonChannelAccountSchema))
}

export async function updateDeviMonAccountNotes(
  email: string,
  changes: AccountNotes
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/remark`,
    { email, ...changes },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

export async function getDeviMonOpenAIAccounts(signal?: AbortSignal) {
  const response = await api.get<unknown>(`${BASE_PATH}/accounts/openai`, {
    signal,
    disableDuplicate: true,
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  return deviMonData(response.data, z.array(deviMonOpenAIAccountSchema))
}

export async function getDeviMonChannelKeys(
  signal: AbortSignal,
  channelId?: number
) {
  const response = await api.get<unknown>(
    `${BASE_PATH}/accounts/openai/channel-keys`,
    {
      signal,
      params: { channel_id: channelId },
      disableDuplicate: true,
      skipErrorHandler: true,
      skipBusinessError: true,
    }
  )
  return deviMonData(response.data, z.array(deviMonChannelKeySchema))
}

export async function saveDeviMonOpenAIAccount(
  email: string,
  adminKey: string,
  limitUSD: number,
  channelLink?: DeviMonOpenAIAccount['channel_link']
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/openai`,
    {
      email,
      admin_key: adminKey,
      limit_usd: limitUSD,
      channel_link: channelLink,
    },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

export async function forgetDeviMonOpenAIAccount(email: string) {
  const response = await api.delete<unknown>(`${BASE_PATH}/accounts/openai`, {
    data: { email },
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  deviMonData(response.data, z.null())
}

export async function setDeviMonAccountChannel(
  email: string,
  channel: 'cpa' | 'chatgpt'
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/channel`,
    { email, channel },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

// The pasted blob is the raw response of /api/auth/session, so it is sent as a
// string and validated on the server; the client only checks it parses.
// devinEmail names the Devin account the operator was editing, so a session
// whose own mailbox differs is bound to that account instead of leaving the
// row orphaned.
export async function saveDeviMonChatGPTSession(
  sessionJson: string,
  devinEmail?: string
) {
  const response = await api.post<unknown>(
    `${BASE_PATH}/accounts/chatgpt/session`,
    sessionJson,
    {
      headers: { 'Content-Type': 'application/json' },
      ...(devinEmail ? { params: { devin_email: devinEmail } } : {}),
      skipErrorHandler: true,
      skipBusinessError: true,
    }
  )
  return deviMonData(
    response.data,
    z.object({
      email: z.string(),
      account_id: z.string(),
      devin_email: z.string().default(''),
    })
  )
}

// Removing a row is only offered while CPA no longer lists its Devin account,
// and the gateway refuses it otherwise. CPA credentials are never touched.
export async function deleteDeviMonAccount(email: string, devinEmail: string) {
  const response = await api.delete<unknown>(`${BASE_PATH}/accounts`, {
    data: { email, devin_email: devinEmail },
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  deviMonData(response.data, z.null())
}

export async function forgetDeviMonChatGPTAccount(email: string) {
  const response = await api.delete<unknown>(`${BASE_PATH}/accounts/chatgpt`, {
    data: { email },
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  deviMonData(response.data, z.null())
}

// Per-account egress. Empty means direct.
export async function setDeviMonAccountProxy(email: string, proxyUrl: string) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/proxy`,
    { email, proxy_url: proxyUrl },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

// A Devin-side switch: it disables the credential in CPA, not the monitor row.
export async function setDeviMonDevinDisabled(
  email: string,
  disabled: boolean
) {
  const response = await api.put<unknown>(
    `${BASE_PATH}/accounts/devin-status`,
    { email, disabled },
    { skipErrorHandler: true, skipBusinessError: true }
  )
  deviMonData(response.data, z.null())
}

export async function getDeviMonSettings(signal?: AbortSignal) {
  const response = await api.get<unknown>(`${BASE_PATH}/config`, {
    signal,
    disableDuplicate: true,
  })
  return deviMonData(response.data, deviMonSettingsSchema)
}

export async function saveDeviMonSettings(settings: DeviMonSettings) {
  const response = await api.put<unknown>(`${BASE_PATH}/config`, settings)
  return deviMonData(response.data, deviMonSettingsSchema)
}

function settlementWindowParams(window: DeviMonSettlementWindow) {
  return typeof window === 'string'
    ? { window }
    : { window: 'custom', ...window }
}

export async function getDeviMonSettlementSummary(
  window: DeviMonSettlementWindow,
  signal?: AbortSignal
) {
  const response = await api.get<unknown>(`${BASE_PATH}/settlements/summary`, {
    params: settlementWindowParams(window),
    signal,
    disableDuplicate: true,
  })
  return deviMonData(response.data, deviMonSettlementSummarySchema)
}

export const deviMonAccountWeeklyHistoryKey = (
  window: DeviMonSettlementWindow
) => ['devin-monitor', 'settlements', 'account-weekly', window] as const

export async function getDeviMonAccountWeeklyHistory(
  window: DeviMonSettlementWindow,
  signal?: AbortSignal
) {
  const response = await api.get<unknown>(
    `${BASE_PATH}/settlements/account-weekly`,
    {
      params: settlementWindowParams(window),
      signal,
      disableDuplicate: true,
    }
  )
  return deviMonData(response.data, deviMonAccountWeeklyHistorySchema)
}

export async function getDeviMonSettlementHistory(
  window: DeviMonSettlementWindow,
  page: number,
  pageSize: number,
  signal?: AbortSignal
) {
  const response = await api.get<unknown>(`${BASE_PATH}/settlements/history`, {
    params: { ...settlementWindowParams(window), p: page, page_size: pageSize },
    signal,
    disableDuplicate: true,
  })
  return deviMonData(response.data, deviMonSettlementPageSchema)
}
