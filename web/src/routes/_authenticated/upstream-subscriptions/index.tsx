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

import { createFileRoute, Link } from '@tanstack/react-router'
import { Settings } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { buttonVariants } from '@/components/ui/button'
import {
  UpstreamSubscriptions,
  type SubscriptionOperationsTab,
} from '@/features/upstream-subscriptions'

export const Route = createFileRoute('/_authenticated/upstream-subscriptions/')(
  {
    validateSearch: (search): { tab?: 'coding-plan' } => ({
      tab: search.tab === 'coding-plan' ? 'coding-plan' : undefined,
    }),
    component: SubscriptionOperationsRoute,
  }
)

function SubscriptionOperationsRoute() {
  const { t } = useTranslation()
  const { tab } = Route.useSearch()
  const navigate = Route.useNavigate()
  function changeTab(next: SubscriptionOperationsTab) {
    void navigate({
      search: { tab: next === 'coding-plan' ? next : undefined },
      replace: true,
    })
  }
  return (
    <UpstreamSubscriptions
      activeTab={tab ?? 'devin'}
      onTabChange={changeTab}
      settingsAction={
        <Link
          to='/upstream-subscriptions/scheduling'
          className={buttonVariants({ size: 'sm', variant: 'ghost' })}
        >
          <Settings className='size-4' aria-hidden='true' />
          {t('Global settings')}
        </Link>
      }
    />
  )
}
