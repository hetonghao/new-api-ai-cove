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
import i18n from 'i18next'
import { afterEach, expect, test, vi } from 'vitest'

import { initializeFrontendCache } from '@/lib/frontend-cache'

import { initializeInterfaceLanguage, setInterfaceLanguage } from '../config'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  vi.doUnmock('../locales/ja.json')
  vi.doUnmock('../locales/fr.json')
})

test('first visit renders Simplified Chinese with only its dictionary', async () => {
  vi.stubGlobal('navigator', { language: 'en-US', languages: ['en-US'] })
  await initializeInterfaceLanguage()

  expect(i18n.t('Sign in')).toBe('登录')
  expect(Object.keys(i18n.store.data)).toEqual(['zhCN'])
})

test.each([
  ['zh_Hans', 'zhCN', '登录'],
  ['zh_Hant_HK', 'zhTW', '登入'],
  ['en-US', 'en', 'Sign in'],
  ['fr-FR', 'fr', 'Se connecter'],
  ['ja', 'ja', 'ログイン'],
  ['ru', 'ru', 'Войти'],
  ['vi', 'vi', 'Đăng nhập'],
])('loads only the saved language %s', async (stored, code, label) => {
  localStorage.setItem('i18nextLng', stored)
  initializeFrontendCache()
  await initializeInterfaceLanguage()
  expect(i18n.t('Sign in')).toBe(label)
  expect(Object.keys(i18n.store.data)).toEqual([code])
})

test('uses Simplified Chinese when a saved language is unsupported', async () => {
  localStorage.setItem('i18nextLng', 'unsupported')
  await initializeInterfaceLanguage()
  expect(i18n.t('Sign in')).toBe('登录')
})

test('can initialize and choose a language if storage is denied', async () => {
  vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => {
    throw new DOMException('Denied', 'SecurityError')
  })
  try {
    await initializeInterfaceLanguage()
    expect(i18n.t('Sign in')).toBe('登录')
    expect((await setInterfaceLanguage('zhTW')).status).toBe('applied')
    expect(i18n.t('Sign in')).toBe('登入')
  } finally {
    vi.restoreAllMocks()
  }
})

test('uses English when the saved language cannot download while keeping the preference', async () => {
  vi.doMock('../locales/ja.json', () => {
    throw new Error('Locale download failed')
  })
  localStorage.setItem('i18nextLng', 'ja')
  vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => {
    throw new DOMException('Denied', 'SecurityError')
  })

  expect(await initializeInterfaceLanguage()).toBe(false)
  expect(i18n.t('auth.resetPasswordConfirm.retry', { seconds: 5 })).toBe(
    'Retry (5s)'
  )
  expect(localStorage.getItem('i18nextLng')).toBe('ja')
})

test('keeps the working language and its preference on a failed switch', async () => {
  vi.doMock('../locales/fr.json', () => {
    throw new Error('Locale download failed')
  })
  localStorage.setItem('i18nextLng', 'ja')
  await initializeInterfaceLanguage()

  expect((await setInterfaceLanguage('fr')).status).toBe('unavailable')
  expect(i18n.t('Sign in')).toBe('ログイン')
  expect(localStorage.getItem('i18nextLng')).toBe('ja')
})

test('a slow earlier switch cannot overwrite a faster later choice', async () => {
  let release = () => {}
  const slow = new Promise<void>((resolve) => {
    release = resolve
  })
  vi.doMock('../locales/fr.json', async (importOriginal) => {
    await slow
    return importOriginal()
  })
  await initializeInterfaceLanguage()

  const first = setInterfaceLanguage('fr')
  expect((await setInterfaceLanguage('vi')).status).toBe('applied')
  release()

  expect((await first).status).toBe('superseded')
  expect(i18n.t('Sign in')).toBe('Đăng nhập')
  expect(localStorage.getItem('i18nextLng')).toBe('vi')
})
