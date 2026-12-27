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
import {
  Gauge,
  Loader2,
  MoreHorizontal,
  Pencil,
  PlugZap,
  Power,
  PowerOff,
  Trash2,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

function ActionButton(props: {
  label: string
  children: ReactNode
  disabled?: boolean
  onClick: () => void
  className?: string
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type='button'
            variant='ghost'
            size='icon-sm'
            disabled={props.disabled}
            onClick={(event) => {
              event.stopPropagation()
              props.onClick()
            }}
            aria-label={props.label}
            className={props.className}
          />
        }
      >
        {props.children}
      </TooltipTrigger>
      <TooltipContent>{props.label}</TooltipContent>
    </Tooltip>
  )
}

export function ChannelRowControls(props: {
  card: boolean
  enabled: boolean
  onEdit?: () => void
  onQuickTest?: () => void
  onTest?: () => void
  testLabel?: string
  testing?: boolean
  onToggle?: () => void
  toggling?: boolean
  onDelete?: () => void
  canDelete: boolean
  children?: ReactNode
}) {
  const { t } = useTranslation()
  const showMenu = Boolean(
    props.children ||
    props.onTest ||
    props.onDelete ||
    (props.card && props.onEdit)
  )
  let status = <Power className='size-4' />
  if (props.toggling) status = <Loader2 className='size-4 animate-spin' />
  else if (props.enabled) status = <PowerOff className='size-4' />
  return (
    <div className='-ml-1.5 flex items-center gap-1'>
      {!props.card && props.onEdit && (
        <ActionButton label={t('Edit')} onClick={props.onEdit}>
          <Pencil className='size-4' />
        </ActionButton>
      )}
      {props.onQuickTest && (
        <ActionButton
          label={props.testLabel || t('Test Connection')}
          onClick={props.onQuickTest}
          disabled={props.testing}
        >
          {props.testing ? (
            <Loader2 className='size-4 animate-spin' />
          ) : (
            <Gauge className='size-4' />
          )}
        </ActionButton>
      )}
      {props.card && props.onTest && (
        <ActionButton
          label={t('Test Channel Connection')}
          onClick={props.onTest}
        >
          <PlugZap className='size-4' />
        </ActionButton>
      )}
      {props.onToggle && (
        <ActionButton
          label={props.enabled ? t('Disable') : t('Enable')}
          onClick={props.onToggle}
          disabled={props.toggling}
          className={
            props.enabled
              ? 'text-destructive hover:text-destructive'
              : 'text-success hover:text-success'
          }
        >
          {status}
        </ActionButton>
      )}
      {showMenu && (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant='ghost'
                type='button'
                className='data-popup-open:bg-muted flex h-8 w-8 p-0'
              />
            }
          >
            <MoreHorizontal className='size-4' />
            <span className='sr-only'>{t('Open menu')}</span>
          </DropdownMenuTrigger>
          <DropdownMenuContent align='end' className='w-48'>
            {props.card && props.onEdit && (
              <DropdownMenuItem onClick={props.onEdit}>
                {t('Edit')}
                <DropdownMenuShortcut>
                  <Pencil size={16} />
                </DropdownMenuShortcut>
              </DropdownMenuItem>
            )}
            {props.onTest && (
              <DropdownMenuItem onClick={props.onTest}>
                {t('Test Connection')}
                <DropdownMenuShortcut>
                  <PlugZap size={16} />
                </DropdownMenuShortcut>
              </DropdownMenuItem>
            )}
            {props.children}
            {props.onDelete && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  disabled={!props.canDelete}
                  onClick={props.canDelete ? props.onDelete : undefined}
                  className='text-destructive focus:text-destructive'
                >
                  {t('Delete')}
                  <DropdownMenuShortcut>
                    <Trash2 size={16} />
                  </DropdownMenuShortcut>
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  )
}
