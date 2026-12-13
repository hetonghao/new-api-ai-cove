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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'

import {
  deviMonOpenAIAccountsKey,
  deviMonChannelKeysQuery,
  getDeviMonChannelKeys,
  getDeviMonOpenAIAccounts,
  saveDeviMonOpenAIAccount,
} from '../api'

const DEFAULT_LIMIT_USD = 200

export function useOpenAISettings(email: string) {
  const accounts = useQuery({
    queryKey: deviMonOpenAIAccountsKey,
    queryFn: ({ signal }) => getDeviMonOpenAIAccounts(signal),
    retry: false,
  })
  const stored = accounts.data?.find(
    (row) => row.email.toLowerCase() === email.toLowerCase()
  )
  const [adminKey, setAdminKey] = useState('')
  const [mode, setMode] = useState<string>()
  const [refDraft, setRefDraft] = useState<string>()
  const [limitDraft, setLimitDraft] = useState<string>()
  const savedRef = stored?.channel_link?.key_ref ?? ''
  const linked = mode ? mode === 'linked' : Boolean(savedRef)
  const keyRef = linked ? (refDraft ?? savedRef) : ''
  const channelKeys = useQuery({
    queryKey: deviMonChannelKeysQuery,
    queryFn: ({ signal }) => getDeviMonChannelKeys(signal),
    enabled: linked,
    retry: false,
  })
  const selected = channelKeys.data?.find((key) => key.key_ref === keyRef)
  const savedLimit = stored?.limit_usd ?? DEFAULT_LIMIT_USD
  const limit = limitDraft ?? String(savedLimit)
  const limitInvalid = !Number.isFinite(Number(limit)) || Number(limit) <= 0
  const credential = stored?.configured ? '' : adminKey.trim()
  const changed =
    Boolean(credential) ||
    linked !== Boolean(savedRef) ||
    keyRef !== savedRef ||
    Number(limit) !== savedLimit
  const invalid =
    changed &&
    (!accounts.isSuccess ||
      limitInvalid ||
      (!credential && !stored?.configured) ||
      (linked && !selected))
  function reset() {
    setAdminKey('')
    setMode(undefined)
    setLimitDraft(undefined)
    setRefDraft(undefined)
  }
  async function save(targetEmail: string) {
    await saveDeviMonOpenAIAccount(targetEmail, credential, Number(limit), {
      key_ref: keyRef,
    })
    reset()
  }
  return {
    accounts,
    stored,
    adminKey,
    setAdminKey,
    linked,
    setMode,
    keyRef,
    setRefDraft,
    limit,
    setLimitDraft,
    channelKeys,
    selected,
    limitInvalid,
    changed,
    invalid,
    reset,
    save,
  }
}
