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
import { ArrowLeft } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { buttonVariants } from '@/components/ui/button'
import { CodingPlanSettings } from '@/features/upstream-subscriptions/components/coding-plan-settings'

export const Route = createFileRoute(
  '/_authenticated/upstream-subscriptions/scheduling'
)({
  component: CodingPlanSchedulingPage,
})

function CodingPlanSchedulingPage() {
  const { t } = useTranslation()
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Coding Plan global settings')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Link
          to='/upstream-subscriptions'
          search={{ tab: 'coding-plan' }}
          className={buttonVariants({ size: 'sm', variant: 'outline' })}
        >
          <ArrowLeft className='size-4' aria-hidden='true' />
          {t('Back to subscription operations')}
        </Link>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <CodingPlanSettings />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
