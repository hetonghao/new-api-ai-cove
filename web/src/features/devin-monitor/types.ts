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

import { z } from 'zod'

const deviMonCardSchema = z.object({
  expires_at: z.string(),
})

const deviMonRoutingSchema = z.object({
  priority: z.number().int().nullable(),
  weight: z.number().int().nonnegative().nullable(),
})

const deviMonResetOfferSchema = z.object({
  id: z.uuid(),
  expires_at: z.string(),
})

const requestsSchema = z.object({
  success: z.number().int().nonnegative(),
  failed: z.number().int().nonnegative(),
  as_of: z.number().int(),
  recent: z
    .array(
      z.object({
        success: z.number().int().nonnegative(),
        failed: z.number().int().nonnegative(),
      })
    )
    .max(20),
})

const deviMonAPIBalanceSchema = z.object({
  limit_usd: z.number(),
  spent_usd: z.number(),
  remaining_usd: z.number(),
  cycle_start_at: z.number().int(),
  cycle_end_at: z.number().int(),
  observed_at_ms: z.number().int(),
  unattributed_usd: z.number().optional(),
  daily: z
    .array(z.object({ date: z.string(), amount_usd: z.number() }))
    .optional(),
  composition: z
    .array(z.object({ category: z.string(), amount_usd: z.number() }))
    .optional(),
  models: z
    .array(
      z.object({
        model: z.string(),
        requests: z.number().int(),
        input_tokens: z.number().int(),
        cached_tokens: z.number().int(),
        output_tokens: z.number().int(),
      })
    )
    .optional(),
})
export type DeviMonAPIBalance = z.infer<typeof deviMonAPIBalanceSchema>

// The admin key never reaches the console; only whether one is stored.
export const deviMonOpenAIAccountSchema = z.object({
  channel_link: z.object({ key_ref: z.string() }).optional(),
  email: z.string(),
  configured: z.boolean(),
  limit_usd: z.number(),
})
export type DeviMonOpenAIAccount = z.infer<typeof deviMonOpenAIAccountSchema>

export const deviMonChannelKeySchema = z.object({
  channel_id: z.number().int(),
  channel_name: z.string(),
  index: z.number().int(),
  key_ref: z.string(),
  name: z.string(),
  disabled: z.boolean(),
  bound_email: z.string().optional(),
  plan_type: z.string().optional(),
  renew_at: z.number().int().optional(),
  limit_usd: z.number().optional(),
  spent_usd: z.number().optional(),
  remaining_usd: z.number().optional(),
  observed_at_ms: z.number().optional(),
})

const exhaustionActionSchema = z.enum(['disable', 'use_card', 'silent'])
const devinQuotaSchema = z.object({
  daily_remaining: z.number().int().min(0).max(100).nullable(),
  weekly_remaining: z.number().int().min(0).max(100).nullable(),
  daily_reset_at: z.number().int().positive().optional(),
  weekly_reset_at: z.number().int().positive().optional(),
  plan_ends_at: z.number().int().positive().optional(),
  observed_at_ms: z.number().int().positive().optional(),
  refresh_failed: z.boolean().optional(),
})
export type DevinQuota = z.infer<typeof devinQuotaSchema>
export type DeviMonPolicyUpdate =
  | { exhaustion_action: z.infer<typeof exhaustionActionSchema> }
  | { enable_after_reset: boolean }

export const deviMonAccountSchema = z
  .object({
    email: z.string(),
    // The Devin account this row belongs to. It differs from email only when a
    // stored session was bound to a rebound account, and it is empty when the
    // row has no Devin account at all.
    devin_email: z.string().default(''),
    used_percent: z.number().nullable(),
    reset_at: z.number().int().nullable(),
    plan_type: z.string(),
    credit_balance: z.string(),
    unlimited: z.boolean(),
    cards: z.array(deviMonCardSchema),
    renew_at: z.string(),
    renew_source: z.string(),
    renew_start: z.string().optional(),
    api_balance: deviMonAPIBalanceSchema.nullish(),
    devin_disabled: z.boolean().nullable(),
    devin_routing: deviMonRoutingSchema.nullish(),
    devin_requests: requestsSchema.nullish(),
    devin_quota: devinQuotaSchema.nullish(),
    channel: z.enum(['cpa', 'chatgpt']).default('cpa'),
    error: z.string(),
    observed_at_us: z.number().int().default(0),
    reset_key: z.string().optional(),
    auto_reset: z.boolean().default(false),
    exhaustion_action: exhaustionActionSchema.optional(),
    auto_enable_after_reset: z.boolean().optional(),
    waiting_for_quota_reset: z.boolean().optional(),
    reset_offer: deviMonResetOfferSchema.nullish(),
    reset_outcome: z.enum(['applied', 'rejected', 'unverified']).optional(),
  })
  .transform(({ auto_reset, ...account }) => {
    const action =
      account.exhaustion_action ?? (auto_reset ? 'use_card' : 'disable')
    return {
      ...account,
      exhaustion_action: action,
      reset_offer:
        action === 'use_card' && !account.waiting_for_quota_reset
          ? account.reset_offer
          : null,
    }
  })

export const deviMonExhaustionResultSchema = z
  .object({
    account: deviMonAccountSchema,
    previous_action: exhaustionActionSchema.exclude(['use_card']),
  })
  .nullable()

const deviMonDevinSchema = z.object({
  email: z.string(),
  disabled: z.boolean(),
  requests: requestsSchema.nullish(),
  devin_quota: devinQuotaSchema.nullish(),
  devin_routing: deviMonRoutingSchema.nullish(),
})

export const deviMonInventorySchema = z.record(z.string(), deviMonDevinSchema)
export type DevinInventory = z.infer<typeof deviMonInventorySchema>
export type DevinRequests = z.infer<typeof requestsSchema>

export const deviMonSnapshotSchema = z.object({
  collected_at: z.number().int(),
  duration_ms: z.number().int(),
  interval_minutes: z.number().int(),
  accounts: z.array(deviMonAccountSchema),
  unpaired_devin: z.array(deviMonDevinSchema),
  errors: z.array(z.string()),
})

const cardWarningDaysSchema = z.number().nonnegative()

const accountCardsSchema = z.object({
  devin_card: z.string().default(''),
  chatgpt_card: z.string().default(''),
})
export type DeviMonAccountCards = z.infer<typeof accountCardsSchema>

export const deviMonStateSchema = z.object({
  account_cards: z.record(z.string(), accountCardsSchema).optional(),
  account_remarks: z.record(z.string(), z.string()).optional(),
  snapshot: deviMonSnapshotSchema.nullable(),
  collecting: z.boolean(),
  next_run_at: z.number().int(),
  configured: z.boolean(),
  last_error: z.string().optional(),
  interval_minutes: z.number().int().positive().optional(),
  card_warning_days: cardWarningDaysSchema.default(3.5),
})

export const deviMonSettingsSchema = z.object({
  interval_minutes: z.number().int().min(15).max(10080),
  card_warning_days: cardWarningDaysSchema,
})

// One credential the monitor can read through either channel.
export const deviMonChannelAccountSchema = z.object({
  email: z.string(),
  // The Devin account this session serves when its mailbox differs.
  devin_email: z.string().default(''),
  account_id: z.string(),
  channel: z.enum(['cpa', 'chatgpt']),
  signed_in: z.boolean(),
  proxy_url: z.string().default(''),
  expires_at: z.number().int(),
})

export type DeviMonChannelAccount = z.infer<typeof deviMonChannelAccountSchema>

export type DeviMonRouting = z.infer<typeof deviMonRoutingSchema>
export type DeviMonSnapshot = z.infer<typeof deviMonSnapshotSchema>
export type DeviMonResetOffer = z.infer<typeof deviMonResetOfferSchema>
export type DeviMonAccount = z.infer<typeof deviMonAccountSchema>
export type DeviMonState = z.infer<typeof deviMonStateSchema>
export type DeviMonSettings = z.infer<typeof deviMonSettingsSchema>

// One scheduled collection interval, as persisted by the backend settlement.
export const deviMonSettlementSchema = z.object({
  task_id: z.string(),
  start_at: z.number().int().nullable(),
  end_at: z.number().int(),
  status: z.enum(['baseline', 'complete', 'partial', 'unavailable']),
  weekly_used_points: z.number().nullable(),
  // Empty on rows written before weekly points were weighted by tier.
  weekly_basis: z.string().default(''),
  credit_used: z.number().nullable(),
  revenue_usd: z.number().nullable(),
  revenue_quota: z.number().int().nullable(),
  quota_per_usd: z.number().nullable(),
  attributable_weekly_revenue_usd: z.number().nullable(),
  // The paired revenue actually used for the price; a rolling backend may
  // not send it yet.
  paired_revenue_usd: z.number().nullable().optional(),
  weekly_estimate: z
    .object({ revenue_usd: z.number(), used: z.number() })
    .nullable()
    .optional(),
  credit_estimate: z
    .object({ revenue_usd: z.number(), used: z.number() })
    .nullable()
    .optional(),
  usd_per_weekly_point: z.number().nullable(),
  credit_usd_per_unit: z.number().nullable(),
  weekly_price_source: z.enum(['direct', 'channel_observed', 'unavailable']),
  credit_price_source: z.enum(['direct', 'channel_observed', 'unavailable']),
  eligible_accounts: z.number().int().nonnegative(),
  weekly_comparable_accounts: z.number().int().nonnegative(),
  credit_comparable_accounts: z.number().int().nonnegative(),
  weekly_remaining_points: z.number().nullable(),
  credit_remaining: z.number().nullable(),
  balance_observed_at: z.number().int(),
  issues: z.array(z.string()),
})
export type DeviMonSettlement = z.infer<typeof deviMonSettlementSchema>

export const deviMonSettlementPageSchema = z.object({
  page: z.number().int().positive(),
  page_size: z.number().int().positive(),
  total: z.number().int().nonnegative(),
  items: z.array(deviMonSettlementSchema),
})
export type DeviMonSettlementPage = z.infer<typeof deviMonSettlementPageSchema>

// One window-wide trend point. The backend sends every interval of the
// selected window in ascending order, so history paging cannot change it.
export const deviMonSettlementPricePointSchema = z.object({
  end_at: z.number().int(),
  revenue_usd: z.number().nullable().optional(),
  usd_per_weekly_point: z.number().nullable(),
  credit_usd_per_unit: z.number().nullable(),
  weekly_merged: z.boolean().optional(),
  weekly_merged_start_at: z.number().int().nullable().optional(),
  weekly_merged_end_at: z.number().int().nullable().optional(),
  weekly_merged_intervals: z.number().int().nonnegative().optional(),
  weekly_merged_revenue_usd: z.number().nullable().optional(),
  weekly_merged_used_points: z.number().nullable().optional(),
})
export type DeviMonSettlementPricePoint = z.infer<
  typeof deviMonSettlementPricePointSchema
>

// A nullable number keeps a real zero apart from a missing sample.
const nullableNumber = z.number().nullable()
const nullableTimestamp = z.number().int().nullable()

export const deviMonSettlementSummarySchema = z.object({
  window: z.enum(['24h', '7d', 'custom']),
  // A rolling backend may omit the array while versions differ.
  trend: z.array(deviMonSettlementPricePointSchema).optional(),
  window_start_at: z.number().int(),
  window_end_at: z.number().int(),
  latest: deviMonSettlementSchema.nullable(),
  interval_count: z.number().int().nonnegative(),
  valuatable_interval_count: z.number().int().nonnegative(),
  revenue_usd: nullableNumber,
  revenue_interval_count: z.number().int().nonnegative(),
  revenue_coverage_start_at: nullableTimestamp,
  revenue_coverage_end_at: nullableTimestamp,
  revenue_covered_seconds: z.number().int().nonnegative(),
  weekly_used_points: nullableNumber,
  weekly_basis: z.string().default(''),
  weekly_usage_interval_count: z.number().int().nonnegative(),
  weekly_usage_coverage_start_at: nullableTimestamp,
  weekly_usage_coverage_end_at: nullableTimestamp,
  weekly_usage_covered_seconds: z.number().int().nonnegative(),
  credit_used: nullableNumber,
  credit_usage_interval_count: z.number().int().nonnegative(),
  credit_usage_coverage_start_at: nullableTimestamp,
  credit_usage_coverage_end_at: nullableTimestamp,
  credit_usage_covered_seconds: z.number().int().nonnegative(),
  attributable_weekly_revenue_usd: nullableNumber,
  usd_per_weekly_point: nullableNumber,
  weekly_price_source: z.enum(['direct', 'channel_observed', 'unavailable']),
  weekly_sample_count: z.number().int().nonnegative(),
  weekly_sample_revenue_usd: nullableNumber,
  weekly_sample_used_points: nullableNumber,
  weekly_coverage_start_at: nullableTimestamp,
  weekly_coverage_end_at: nullableTimestamp,
  weekly_covered_seconds: z.number().int().nonnegative(),
  credit_usd_per_unit: nullableNumber,
  credit_price_source: z.enum(['direct', 'channel_observed', 'unavailable']),
  credit_sample_count: z.number().int().nonnegative(),
  credit_sample_revenue_usd: nullableNumber,
  credit_sample_used: nullableNumber,
  credit_coverage_start_at: nullableTimestamp,
  credit_coverage_end_at: nullableTimestamp,
  credit_covered_seconds: z.number().int().nonnegative(),
  balance_observed_at: nullableTimestamp,
  weekly_remaining_points: nullableNumber,
  weekly_balance_observed_accounts: z.number().int().nonnegative().optional(),
  weekly_balance_missing_accounts: z.number().int().nonnegative().optional(),
  weekly_capacity_usd: nullableNumber,
  weekly_enabled_remaining_points: nullableNumber.optional(),
  weekly_enabled_capacity_usd: nullableNumber.optional(),
  weekly_disabled_remaining_points: nullableNumber.optional(),
  weekly_disabled_capacity_usd: nullableNumber.optional(),
  credit_remaining: nullableNumber,
  credit_balance_observed_accounts: z.number().int().nonnegative().optional(),
  credit_balance_missing_accounts: z.number().int().nonnegative().optional(),
  credit_capacity_usd: nullableNumber,
  issues: z.array(z.string()),
})
export type DeviMonSettlementSummary = z.infer<
  typeof deviMonSettlementSummarySchema
>
export type DeviMonSettlementWindow =
  | '24h'
  | '7d'
  | { readonly start_timestamp: number; readonly end_timestamp: number }

export const deviMonAccountWeeklyPointSchema = z.object({
  used_percent: z.number().nullable(),
  window_end: z.number().int().optional(),
  disabled: z.boolean().nullable().optional(),
})
export type DeviMonAccountWeeklyPoint = z.infer<
  typeof deviMonAccountWeeklyPointSchema
>

export const deviMonAccountWeeklySeriesSchema = z.object({
  key: z.string(),
  email: z.string().optional(),
  remark: z.string().optional(),
  label: z.string(),
  plan_type: z.string().optional(),
  current: z.boolean(),
  points: z.record(z.string(), deviMonAccountWeeklyPointSchema),
})
export type DeviMonAccountWeeklySeries = z.infer<
  typeof deviMonAccountWeeklySeriesSchema
>

export const deviMonAccountWeeklyHistorySchema = z.object({
  collections: z.array(z.number().int()),
  accounts: z.array(deviMonAccountWeeklySeriesSchema),
})
export type DeviMonAccountWeeklyHistory = z.infer<
  typeof deviMonAccountWeeklyHistorySchema
>
