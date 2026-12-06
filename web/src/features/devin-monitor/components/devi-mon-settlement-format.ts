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

// A missing sample must never read as a real zero, so every amount takes its
// own "pending" text instead of falling back to a formatted number.
function isMissing(value: number | null | undefined): boolean {
  return value === null || value === undefined || Number.isNaN(value)
}

export function formatUSD(
  value: number | null | undefined,
  locale: string,
  missing: string | undefined
): string {
  if (isMissing(value)) return missing ?? ''
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: 2,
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
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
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

// Backend issue codes are stable identifiers; each one maps to a readable
// sentence so an operator can tell why a number is missing or changed.
const ISSUE_TEXT: Record<string, string> = {
  collection_no_readings: 'This collection returned no account readings.',
  previous_collection_no_readings:
    'The previous collection had no readings, so this interval cannot be compared.',
  collection_failed: 'This collection failed.',
  balance_stale:
    'The latest collection has no readings, so the balance below is the last valid one.',
  revenue_window_too_wide:
    'The revenue window is wider than the supported maximum.',
  consume_log_unavailable: 'The consume log was unavailable for this interval.',
  revenue_unavailable: 'Channel 37 revenue could not be read for this interval.',
  billing_attribution_incomplete:
    'The bill cannot be paired to the accounts yet, so the amount is pending.',
  revenue_observation_window_unverified:
    'Billing falls outside the observed account window, so the price is pending while the bill and usage stay visible.',
  quota_per_usd_unavailable_or_changed:
    'The quota per USD was unavailable or changed during this interval.',
  weekly_balance_incomplete:
    'The weekly balance did not cover every eligible account.',
  credit_balance_incomplete:
    'The credit balance did not cover every eligible account.',
  credit_balance_delta_estimate: 'Credit usage is a balance difference estimate.',
  weekly_reset_in_interval: 'A weekly reset happened inside this interval.',
  credit_balance_increased: 'The credit balance increased inside this interval.',
  account_inventory_changed_or_ambiguous:
    'The account inventory changed or could not be matched.',
  weekly_coverage_incomplete:
    'Weekly usage does not cover every eligible account.',
  credit_coverage_incomplete:
    'Credit usage does not cover every eligible account.',
  attribution_pool_unverified:
    'The revenue pool could not be attributed to the Devin accounts.',
  negative_net_revenue: 'Net revenue for this interval is negative.',
  channel_activity_missing: 'Channel 37 had no billing entries in this interval.',
  mixed_resource_use:
    'Both weekly points and credit were used, so no single price applies.',
  no_observed_usage: 'No resource usage was observed in this interval.',
  no_history: 'No collection has been recorded yet.',
  no_intervals_in_window: 'No collection interval falls inside this window.',
  baseline_only: 'Only the first baseline collection exists in this window.',
  window_start_clipped: 'The first interval in this window starts before the window.',
  revenue_window_partial: 'Billed revenue does not cover the whole window.',
  no_weekly_price_sample: 'No weekly price sample in this window.',
  no_credit_price_sample: 'No credit price sample in this window.',
}

export function issueText(issue: string): string {
  return ISSUE_TEXT[issue] ?? issue
}
