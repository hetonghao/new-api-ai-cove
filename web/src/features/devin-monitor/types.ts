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
    used_percent: z.number().nullable(),
    reset_at: z.number().int().nullable(),
    plan_type: z.string(),
    credit_balance: z.string(),
    unlimited: z.boolean(),
    cards: z.array(deviMonCardSchema),
    renew_at: z.string(),
    renew_source: z.string(),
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

export const deviMonStateSchema = z.object({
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
