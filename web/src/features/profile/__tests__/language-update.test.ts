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
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { updateUserLanguage } from '../api'

test('a rejected earlier account write releases the next language choice', async () => {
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
  expect(put).toHaveBeenLastCalledWith('/api/user/self', { language: 'ja' })
})
