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
import { initReactI18next } from 'react-i18next'

import { recoverFromChunkLoadError } from '@/lib/chunk-load-recovery'

import {
  INTERFACE_LANGUAGE_STORAGE_KEY,
  type InterfaceLanguageCode,
  resolveInterfaceLanguage,
  toIntlLocale,
} from './languages'

const loadLocale = {
  en: () => import(/* webpackChunkName: "locale-en" */ './locales/en.json'),
  fr: () => import(/* webpackChunkName: "locale-fr" */ './locales/fr.json'),
  ja: () => import(/* webpackChunkName: "locale-ja" */ './locales/ja.json'),
  ru: () => import(/* webpackChunkName: "locale-ru" */ './locales/ru.json'),
  vi: () => import(/* webpackChunkName: "locale-vi" */ './locales/vi.json'),
  zhCN: () => import(/* webpackChunkName: "locale-zhCN" */ './locales/zh.json'),
  zhTW: () =>
    import(/* webpackChunkName: "locale-zhTW" */ './locales/zh-TW.json'),
} satisfies Record<InterfaceLanguageCode, () => Promise<unknown>>

function readLanguagePreference(): InterfaceLanguageCode | undefined {
  try {
    return resolveInterfaceLanguage(
      window.localStorage.getItem(INTERFACE_LANGUAGE_STORAGE_KEY)
    )
  } catch {
    return undefined
  }
}

function updateDocumentLanguage(language: InterfaceLanguageCode): void {
  const locale = toIntlLocale(language)
  if (locale && typeof document !== 'undefined') {
    document.documentElement.lang = locale
  }
}

export async function initializeInterfaceLanguage(): Promise<boolean> {
  const preferred = readLanguagePreference() ?? 'zhCN'
  let language: InterfaceLanguageCode = preferred
  let dictionary: Record<string, string> = {}
  let available = true
  try {
    dictionary = (await loadLocale[preferred]()).default.translation
  } catch (error) {
    available = false
    recoverFromChunkLoadError(error)
    language = 'en'
    if (preferred !== 'en') {
      try {
        dictionary = (await loadLocale.en()).default.translation
      } catch {
        // i18next can still use the English source keys and explicit defaults.
      }
    }
  }

  await i18n.use(initReactI18next).init({
    lng: language,
    resources: { [language]: { translation: dictionary } },
    fallbackLng: false,
    load: 'currentOnly',
    nsSeparator: false,
    debug: import.meta.env.DEV,
    interpolation: { escapeValue: false },
  })
  updateDocumentLanguage(language)
  return available
}

let latestSelection = 0

type LanguageSelection =
  | { readonly status: 'applied'; readonly isCurrent: () => boolean }
  | { readonly status: 'unavailable' | 'superseded' | 'unsupported' }

export async function setInterfaceLanguage(
  value: string,
  canApply: () => boolean = () => true
): Promise<LanguageSelection> {
  const language = resolveInterfaceLanguage(value)
  if (!language) return { status: 'unsupported' }
  const selection = ++latestSelection
  const isCurrent = () => selection === latestSelection && canApply()

  let dictionary: Record<string, string>
  try {
    dictionary = (await loadLocale[language]()).default.translation
  } catch {
    return { status: isCurrent() ? 'unavailable' : 'superseded' }
  }
  if (!isCurrent()) return { status: 'superseded' }
  i18n.addResourceBundle(language, 'translation', dictionary)
  await i18n.changeLanguage(language)
  if (!isCurrent()) return { status: 'superseded' }

  updateDocumentLanguage(language)
  try {
    window.localStorage.setItem(INTERFACE_LANGUAGE_STORAGE_KEY, language)
  } catch {
    // The active language still works if the browser denies storage access.
  }
  return { status: 'applied', isCurrent }
}
