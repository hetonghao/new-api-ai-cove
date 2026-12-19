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

import { formatNumber, formatTimestampToDate } from '@/lib/format'

// 25 Credit buys $1 of standard-rate allowance, so every Credit figure on
// this panel converts through this one rate.
export const CODEX_CREDITS_PER_USD = 25

export function creditAllowanceUSD(value: number | null | undefined) {
  return typeof value === 'number' ? value / CODEX_CREDITS_PER_USD : null
}

export function revenuePerCreditAllowanceUSD(value: number | null | undefined) {
  return typeof value === 'number' ? value * CODEX_CREDITS_PER_USD : null
}

// A missing sample must never read as a real zero, so every amount takes its
// own "pending" text instead of falling back to a formatted number.
function isMissing(value: number | null | undefined): boolean {
  return value === null || value === undefined || Number.isNaN(value)
}

export function formatUSD(
  value: number | null | undefined,
  locale: string,
  missing: string | undefined,
  maximumFractionDigits = 2
): string {
  if (isMissing(value)) return missing ?? ''
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    currencyDisplay: 'narrowSymbol',
    maximumFractionDigits,
  }).format(value as number)
}

// A point can be worth well under a cent, so prices keep four decimals.
export function formatUnitPrice(
  value: number | null | undefined,
  locale: string,
  missing: string | undefined
): string {
  if (isMissing(value)) return missing ?? ''
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    currencyDisplay: 'narrowSymbol',
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  }).format(value as number)
}

// Weekly points are weighted 1/2/5 so prices sit in the dollar range and read
// cleanly at two decimal places across both the monitor popover and history.
export function formatWeeklyUnitPrice(
  value: number | null | undefined,
  locale: string,
  missing: string | undefined
): string {
  if (isMissing(value)) return missing ?? ''
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    currencyDisplay: 'narrowSymbol',
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(value as number)
}

// Plain quantities reuse the shared number formatter, which keeps the same two
// decimals and adds the thousands separators this panel already showed.
export function formatAmount(
  value: number | null | undefined,
  locale: string,
  missing: string | undefined
): string {
  if (isMissing(value)) return missing ?? ''
  return formatNumber(value, locale)
}

export function formatUnixSeconds(seconds: number | null | undefined): string {
  if (!seconds || seconds <= 0) return '-'
  return formatTimestampToDate(seconds)
}

export function formatIntervalRange(
  startAt: number | null,
  endAt: number
): string {
  const end = formatUnixSeconds(endAt)
  if (startAt === null) return `— → ${end}`
  return `${formatUnixSeconds(startAt)} → ${end}`
}

// Weekly points are weighted by subscription tier from the equivalent basis
// on. Figures of the older basis keep the wording that matches their numbers.
export const EQUIVALENT_WEEKLY_BASIS = 'equivalent_v2'

export function isEquivalentWeeklyBasis(basis: string | null | undefined) {
  return basis === EQUIVALENT_WEEKLY_BASIS || basis === 'equivalent'
}

// Each helper returns the translation key of one weekly figure.
export function weeklyPointsLabel(basis: string | null | undefined) {
  return isEquivalentWeeklyBasis(basis)
    ? 'Equivalent weekly points used'
    : 'Weekly points used'
}

export function weeklyPriceLabel(basis: string | null | undefined) {
  return isEquivalentWeeklyBasis(basis)
    ? 'Revenue per equivalent weekly point'
    : 'Revenue per weekly point'
}

export function weeklyRemainingLabel(basis: string | null | undefined) {
  return isEquivalentWeeklyBasis(basis)
    ? 'Equivalent weekly points remaining'
    : 'Weekly remaining points'
}

export function weeklyPrice24hLabel(basis: string | null | undefined) {
  return isEquivalentWeeklyBasis(basis)
    ? 'USD per equivalent weekly point (24h, estimate)'
    : 'USD per weekly point (24h, estimate)'
}

// Only an observed channel-37 sample can back an estimate. A null price or a
// non-observed source stays pending instead of showing a number.
export function observedPrice(
  source: string | null | undefined,
  price: number | null | undefined
): number | null {
  return source === 'channel_observed' && !isMissing(price)
    ? (price as number)
    : null
}
