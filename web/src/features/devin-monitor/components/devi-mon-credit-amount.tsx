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

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import {
  CODEX_CREDITS_PER_USD,
  creditAllowanceUSD,
  formatAmount,
  formatUSD,
} from './devi-mon-settlement-format'

// Displays a raw Credit quantity with its standard-rate USD allowance
// conversion tucked into the hover/focus tooltip so primary surfaces stay
// in Credit units.
export function DeviMonCreditAmount(props: {
  readonly value: number | null | undefined
  readonly locale: string
  readonly missing: string
  readonly showUnit?: boolean
  readonly unitClassName?: string
  readonly usdFractionDigits?: number
}) {
  const { t } = useTranslation()
  if (typeof props.value !== 'number' || Number.isNaN(props.value)) {
    return <>{props.missing}</>
  }
  const showUnit = props.showUnit ?? true
  const fractionDigits = props.usdFractionDigits ?? 2
  const credits = formatAmount(props.value, props.locale, props.missing)
  const usd = formatUSD(
    creditAllowanceUSD(props.value),
    props.locale,
    props.missing,
    fractionDigits
  )
  return (
    <TooltipProvider delay={0}>
      <Tooltip>
        <TooltipTrigger
          className='cursor-help underline decoration-dotted underline-offset-2 focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none'
          render={<span tabIndex={0} />}
        >
          {credits}
          {showUnit &&
            (props.unitClassName ? (
              <>
                {' '}
                <span className={props.unitClassName}>{t('Credit')}</span>
              </>
            ) : (
              ` ${t('Credit')}`
            ))}
        </TooltipTrigger>
        <TooltipContent className='block space-y-1'>
          <p className='tabular-nums'>{usd}</p>
          <p className='tabular-nums'>
            {t('{{credits}} ÷ {{rate}} = {{usd}}.', {
              credits,
              rate: CODEX_CREDITS_PER_USD,
              usd,
            })}
          </p>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
