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

import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'

export function RenewalDate({
  value,
  now,
}: {
  readonly value: string | null
  readonly now: number
}) {
  const { t, i18n } = useTranslation()
  const date = dayjs(value)
  if (!value || !date.isValid()) return <>{t('Not provided')}</>
  const days = date.startOf('day').diff(dayjs(now).startOf('day'), 'day')
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const remaining = date.valueOf() - now
  const formatter = new Intl.RelativeTimeFormat(locale, { numeric: 'always' })
  let relative = days === 0 ? t('Today') : formatter.format(days, 'day')
  if (remaining > 0 && remaining <= 48 * 3_600_000) {
    relative = formatter.format(Math.ceil(remaining / 3_600_000), 'hour')
  }
  return (
    <time
      className='inline-flex flex-wrap gap-x-2 tabular-nums'
      dateTime={value}
      title={date.format('YYYY-MM-DD HH:mm:ss')}
    >
      <span className='whitespace-nowrap'>{date.format('MM-DD HH:mm')}</span>
      <span className='text-muted-foreground whitespace-nowrap'>
        {relative}
      </span>
    </time>
  )
}
