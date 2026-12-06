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
import { AxiosError } from 'axios'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import * as authSession from '@/lib/auth-session'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { updateUserLanguage } from '../api'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset('idle')
})

function fixtureBundle(id: number): AuthBundle {
  return {
    access_token: `fixture-token-${id}`,
    token_type: 'Bearer',
    access_expires_at: 9999999999,
    user: { id, username: `fixture-${id}`, role: 1 },
    session: {
      sid: `fixture-session-${id}`,
      current: true,
      login_method: 'password',
      ip: '',
      user_agent: '',
      created_at: 1,
      last_active_at: 1,
      expires_at: 9999999999,
    },
  }
}

test('a rejected earlier account write releases the next language choice', async () => {
  useAuthStore.getState().auth.setBundle(fixtureBundle(1))
  let rejectFirst = () => {}
  const failedPreference = new Promise<{
    data: { success: boolean; message: string }
  }>((resolve) => {
    rejectFirst = () =>
      resolve({ data: { success: false, message: 'Preference rejected' } })
  })
  const put = vi
    .spyOn(api, 'put')
    .mockReturnValueOnce(failedPreference)
    .mockResolvedValueOnce({ data: { success: true } })

  const rejected = expect(updateUserLanguage('fr')).rejects.toThrow(
    'Preference rejected'
  )
  const next = updateUserLanguage('ja')
  await Promise.resolve()
  expect(put.mock.calls.map(([, body]) => body)).toEqual([{ language: 'fr' }])
  rejectFirst()

  await rejected
  await expect(next).resolves.toEqual({ success: true })
  expect(put).toHaveBeenLastCalledWith(
    '/api/user/self',
    { language: 'ja' },
    {
      singleUseAuthorization: true,
      expectedAuthSession: 'fixture-session-1',
      skipErrorHandler: true,
    }
  )
})

test('a late unauthorized write is never retried under a replacement session', async () => {
  const replacement = fixtureBundle(2)
  useAuthStore.getState().auth.setBundle(fixtureBundle(1))
  vi.spyOn(authSession, 'refreshAuthentication').mockResolvedValue({
    kind: 'authenticated',
    bundle: replacement,
  })
  const sentTokens: unknown[] = []
  api.defaults.adapter = async (config) => {
    sentTokens.push(config.headers.get('Authorization'))
    if (sentTokens.length > 1) {
      return {
        data: { success: true },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }
    useAuthStore.getState().auth.setBundle(replacement)
    throw new AxiosError('Unauthorized', 'ERR_BAD_REQUEST', config, undefined, {
      data: { success: false, message: 'Unauthorized' },
      status: 401,
      statusText: 'Unauthorized',
      headers: {},
      config,
    })
  }

  await expect(updateUserLanguage('ja')).rejects.toBeInstanceOf(AxiosError)
  expect(sentTokens).toEqual(['Bearer fixture-token-1'])
})

test('an account replacement during token preparation cancels the old language write', async () => {
  const replacement = fixtureBundle(2)
  useAuthStore.getState().auth.setBundle(fixtureBundle(1))
  vi.spyOn(authSession, 'getFreshAuthHeaders').mockImplementation(async () => {
    useAuthStore.getState().auth.setBundle(replacement)
    return { Authorization: 'Bearer fixture-token-2' }
  })
  const send = vi.fn()
  api.defaults.adapter = send

  await expect(updateUserLanguage('ja')).rejects.toThrow('Session expired!')
  expect(send).not.toHaveBeenCalled()
})
