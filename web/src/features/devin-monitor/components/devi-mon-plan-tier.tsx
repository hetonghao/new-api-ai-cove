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

import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

import { planTierFor } from '../lib/plan-tier'

// The tier belongs to the ChatGPT subscription, not to the account's state,
// so it sits beside the account name and does not change with the quota.
export function DeviMonPlanTierBadge(props: { readonly planType: string }) {
  const { t } = useTranslation()
  const tier = planTierFor(props.planType)
  if (!tier) {
    // An unreadable or unknown plan shows what was read, never a plan.
    return (
      <Badge variant='outline' className='shrink-0'>
        {props.planType.trim() || t('Unknown')}
      </Badge>
    )
  }
  return (
    <Badge className={cn('shrink-0', tier.className)}>{t(tier.label)}</Badge>
  )
}
