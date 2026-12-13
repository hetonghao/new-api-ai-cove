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

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Settings } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Textarea } from '@/components/ui/textarea'
import { getServerErrorStatus } from '@/lib/server-error-message'

import {
  deviMonAccountsKey,
  deviMonQueryKey,
  forgetDeviMonChatGPTAccount,
  getDeviMonChannelAccounts,
  refreshDeviMonAccount,
  saveDeviMonChatGPTSession,
  setDeviMonAccountChannel,
  setDeviMonAccountProxy,
  setDeviMonAccountRemark,
} from '../api'
import type { DeviMonState } from '../types'
import { DeviMonOpenAISettings } from './devi-mon-openai-settings'

type Channel = 'cpa' | 'chatgpt'

const PROXY_PATTERN = /^(https?|socks5h?):\/\/[^/\s]+/
const PROXY_ERROR_KEY = 'Use http, https, socks5, or socks5h'

// The operator copies this in a browser that is already signed in to ChatGPT.
const SESSION_URL = 'https://chatgpt.com/api/auth/session'

// One gear per account: the dialog behind it is where the reading channel is
// chosen, so the switch lives next to the data it changes.
export function AccountSettingsButton(props: {
  readonly email: string
  readonly onOpen: () => void
}) {
  const { t } = useTranslation()
  const label = t('Subscription channel for {{email}}', { email: props.email })
  return (
    <Button
      type='button'
      variant='ghost'
      size='icon-sm'
      className='text-muted-foreground hover:text-foreground pointer-coarse:size-11'
      aria-label={label}
      title={label}
      onClick={props.onOpen}
    >
      <Settings aria-hidden='true' className='size-3.5' />
    </Button>
  )
}

function AccountRemarkField(props: { email: string; remark: string }) {
  const { t } = useTranslation()
  const id = useId()
  const client = useQueryClient()
  const [draft, setDraft] = useState<string | null>(null)
  const value = draft ?? props.remark
  const save = useMutation({
    mutationFn: (remark: string) =>
      setDeviMonAccountRemark(props.email, remark),
    onSuccess: async (_, remark) => {
      await client.cancelQueries({ queryKey: deviMonQueryKey, exact: true })
      client.setQueryData<DeviMonState>(deviMonQueryKey, (state) => {
        if (!state) return state
        const remarks = { ...state.account_remarks }
        if (remark) remarks[props.email] = remark
        else delete remarks[props.email]
        return { ...state, account_remarks: remarks }
      })
      setDraft(null)
      toast.success(t('Saved successfully'), { description: props.email })
    },
  })

  return (
    <Field>
      <div className='flex items-center justify-between gap-2'>
        <FieldLabel htmlFor={id}>{t('Remark')}</FieldLabel>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={save.isPending || value.trim() === props.remark}
          onClick={() => save.mutate(value.trim())}
        >
          {save.isPending ? t('Saving...') : t('Save')}
        </Button>
      </div>
      <Textarea
        id={id}
        rows={2}
        maxLength={255}
        value={value}
        disabled={save.isPending}
        onChange={(event) => setDraft(event.target.value)}
      />
    </Field>
  )
}

export function DeviMonAccountSettings(props: {
  readonly email: string
  readonly remark?: string
  // The Devin account this row belongs to, empty when the row has none. A
  // session pasted here is bound to it, so a rebound account keeps its row
  // instead of leaving the Devin account orphaned.
  readonly devinEmail?: string
  readonly open: boolean
  readonly onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [sessionJson, setSessionJson] = useState('')
  const [proxyUrl, setProxyUrl] = useState('')
  const [proxyTouched, setProxyTouched] = useState(false)
  const [confirmForget, setConfirmForget] = useState(false)
  const sessionField = useRef<HTMLTextAreaElement>(null)
  const accounts = useQuery({
    queryKey: deviMonAccountsKey,
    queryFn: ({ signal }) => getDeviMonChannelAccounts(signal),
    enabled: props.open,
    retry: false,
  })
  // A bound session is stored under its own mailbox, so the row that owns it
  // finds it by the Devin account it serves.
  const stored =
    accounts.data?.find(
      (row) => row.email.toLowerCase() === props.email.toLowerCase()
    ) ??
    accounts.data?.find(
      (row) =>
        row.devin_email !== '' &&
        row.devin_email.toLowerCase() === props.devinEmail?.toLowerCase()
    )
  // Every session-side write addresses the stored session, which a bound row
  // reaches through its own mailbox rather than the row's.
  const sessionEmail = stored?.email ?? props.email
  const remarkEmail = (props.devinEmail || props.email).trim().toLowerCase()
  const bound =
    stored !== undefined &&
    stored.devin_email !== '' &&
    stored.devin_email.toLowerCase() !== stored.email.toLowerCase()
  const savedChannel: Channel =
    stored?.channel === 'chatgpt' ? 'chatgpt' : 'cpa'
  // Choosing a channel is only a selection. Nothing is written until the
  // operator presses save, so closing the dialog leaves the account untouched.
  const [draft, setDraft] = useState<Channel | null>(null)
  const channel: Channel = draft ?? savedChannel
  const channelChanged = channel !== savedChannel
  // The stored value is the source of truth until the operator edits it.
  const shownProxy = proxyTouched ? proxyUrl : (stored?.proxy_url ?? '')
  const proxyInvalid =
    shownProxy.trim() !== '' && !PROXY_PATTERN.test(shownProxy.trim())

  const refresh = () => {
    void client.invalidateQueries({ queryKey: deviMonAccountsKey })
    void client.invalidateQueries({ queryKey: deviMonQueryKey })
  }

  const saveSession = useMutation({
    mutationFn: async (raw: string) => {
      // Fail before the request when the paste is obviously not JSON, so a
      // mis-copied clipboard does not look like a server error.
      try {
        JSON.parse(raw)
      } catch {
        throw new Error(t('That is not the session JSON'))
      }
      return saveDeviMonChatGPTSession(raw, props.devinEmail || undefined)
    },
    onSuccess: async (saved) => {
      setSessionJson('')
      // Read the account now so it moves into the main list instead of waiting
      // up to a full collection interval. A failed read must not undo the save.
      await refreshDeviMonAccount(saved.email).catch(() => undefined)
      refresh()
      toast.success(t('ChatGPT session saved'), { description: saved.email })
    },
    onError: (error) => {
      toast.error(t('Could not verify the ChatGPT session'), {
        description: error.message,
      })
    },
  })

  const saveProxy = useMutation({
    mutationFn: () => setDeviMonAccountProxy(sessionEmail, shownProxy.trim()),
    onSuccess: () => {
      setProxyTouched(false)
      refresh()
      toast.success(t('Proxy address saved'), { description: sessionEmail })
    },
    onError: (error) => {
      toast.error(t('Could not save the proxy address'), {
        description: error.message,
      })
    },
  })

  const switchChannel = useMutation({
    mutationFn: async (next: Channel) => {
      await setDeviMonAccountChannel(sessionEmail, next)
      // The stored snapshot still holds the old channel's reading. A failed
      // re-read must not turn a completed switch into an error.
      await refreshDeviMonAccount(sessionEmail).catch(() => undefined)
    },
    onSuccess: (_data, next) => {
      setDraft(null)
      refresh()
      toast.success(
        next === 'chatgpt'
          ? t('Subscription now comes from the ChatGPT session')
          : t('Subscription now comes from CPA')
      )
    },
    onError: (error) => {
      const message =
        getServerErrorStatus(error) === 400
          ? t('Save a ChatGPT session before selecting that channel')
          : t('Could not change the subscription channel')
      toast.error(message, { description: sessionEmail })
    },
  })

  const forget = useMutation({
    mutationFn: async () => {
      await forgetDeviMonChatGPTAccount(sessionEmail)
      await refreshDeviMonAccount(sessionEmail).catch(() => undefined)
    },
    onSuccess: () => {
      setConfirmForget(false)
      refresh()
      toast.success(t('ChatGPT session removed'), {
        description: sessionEmail,
      })
    },
    onError: () =>
      toast.error(t('Could not remove the ChatGPT session'), {
        description: props.email,
      }),
  })

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={(open) => {
          // No unsaved edit survives closing the dialog.
          if (!open) {
            setDraft(null)
            setProxyTouched(false)
          }
          props.onOpenChange(open)
        }}
        title={t('Subscription channel')}
        description={props.email}
        contentClassName='sm:max-w-lg'
        bodyClassName='space-y-5'
      >
        {bound && (
          <p className='text-muted-foreground text-xs'>
            {t('The stored session is bound to the Devin account {{email}}.', {
              email: stored.devin_email,
            })}
          </p>
        )}
        {props.open && (
          <AccountRemarkField
            key={`remark:${remarkEmail}`}
            email={remarkEmail}
            remark={props.remark ?? ''}
          />
        )}
        <RadioGroup
          value={channel}
          onValueChange={(value) => {
            const next = value as Channel
            // Selection only: the save button below commits it.
            setDraft(next === savedChannel ? null : next)
          }}
          aria-label={t('Subscription channel')}
        >
          <label className='flex items-start gap-2 text-sm'>
            <RadioGroupItem
              value='cpa'
              aria-label={t('CPA')}
              className='mt-0.5'
            />
            <span>
              <span className='font-medium'>{t('CPA')}</span>
              <FieldDescription>
                {t('Read the account from the Codex credentials inside CPA.')}
              </FieldDescription>
            </span>
          </label>
          <label className='flex items-start gap-2 text-sm'>
            <RadioGroupItem
              value='chatgpt'
              aria-label={t('ChatGPT session')}
              className='mt-0.5'
            />
            <span>
              <span className='font-medium'>{t('ChatGPT session')}</span>
              <FieldDescription>
                {t(
                  'The gateway reads the subscription from a ChatGPT web session, without CPA.'
                )}
              </FieldDescription>
            </span>
          </label>
        </RadioGroup>

        {/* Everything below belongs to the ChatGPT branch. CPA reads through
            its own proxy settings, so showing a proxy here for CPA would
            offer a field that does nothing. */}
        {channel === 'chatgpt' && (
          <>
            <Field className='rounded-md border p-3'>
              <FieldLabel htmlFor='devi-mon-session'>
                {t('ChatGPT session JSON')}
              </FieldLabel>
              <FieldDescription>
                {t(
                  'Open the link below in the browser that is signed in to this account, copy the whole page, and paste it here.'
                )}
              </FieldDescription>
              <Button
                role='link'
                variant='outline'
                size='sm'
                render={
                  <a
                    href={SESSION_URL}
                    target='_blank'
                    rel='noreferrer noopener'
                  />
                }
              >
                {t('Open the session page')}
              </Button>
              <textarea
                ref={sessionField}
                id='devi-mon-session'
                className='border-input bg-background focus-visible:border-ring focus-visible:ring-ring/50 min-h-24 w-full rounded-md border p-2 font-mono text-xs outline-none focus-visible:ring-3'
                placeholder='{"accessToken":"…","sessionToken":"…"}'
                value={sessionJson}
                onChange={(event) => setSessionJson(event.target.value)}
                spellCheck={false}
                autoComplete='off'
              />
              <div className='flex flex-wrap gap-2'>
                <Button
                  type='button'
                  size='sm'
                  disabled={saveSession.isPending || sessionJson.trim() === ''}
                  onClick={() => saveSession.mutate(sessionJson.trim())}
                >
                  {saveSession.isPending
                    ? t('Verifying...')
                    : t('Save ChatGPT session')}
                </Button>
                {sessionJson !== '' && (
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() => setSessionJson('')}
                  >
                    {t('Clear')}
                  </Button>
                )}
              </div>
            </Field>

            <Field className='rounded-md border p-3'>
              <FieldLabel htmlFor='devi-mon-account-proxy'>
                {t('Proxy address')}
              </FieldLabel>
              <Input
                id='devi-mon-account-proxy'
                placeholder='socks5://user:pass@host:port'
                value={shownProxy}
                onChange={(event) => {
                  setProxyTouched(true)
                  setProxyUrl(event.target.value)
                }}
                aria-invalid={proxyInvalid}
              />
              <FieldDescription>
                {t(
                  'Egress proxy for reading this account through the ChatGPT session. Leave empty to connect directly.'
                )}
              </FieldDescription>
              {proxyInvalid ? (
                <FieldError>{t(PROXY_ERROR_KEY)}</FieldError>
              ) : null}
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={
                  saveProxy.isPending ||
                  !stored?.signed_in ||
                  !proxyTouched ||
                  proxyInvalid ||
                  shownProxy.trim() === (stored?.proxy_url ?? '')
                }
                onClick={() => saveProxy.mutate()}
              >
                {saveProxy.isPending ? t('Saving...') : t('Save proxy')}
              </Button>
              {!stored?.signed_in && (
                <FieldDescription>
                  {t('Save the ChatGPT session first, then the proxy address.')}
                </FieldDescription>
              )}
            </Field>
          </>
        )}

        {stored?.signed_in && channel === 'chatgpt' ? (
          <div className='space-y-2 text-xs'>
            <p className='text-muted-foreground'>
              {t('A ChatGPT session is stored for this account.')}
            </p>
            <div className='flex flex-wrap gap-2'>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => setConfirmForget(true)}
              >
                {t('Remove session')}
              </Button>
            </div>
          </div>
        ) : null}

        <DeviMonOpenAISettings
          key={`openai:${sessionEmail}`}
          email={sessionEmail}
          open={props.open}
        />

        {accounts.isError && (
          <p role='status' className='text-destructive text-xs'>
            {t('Could not load the account channels')}
          </p>
        )}

        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            size='sm'
            disabled={
              !channelChanged || switchChannel.isPending || !stored?.signed_in
            }
            onClick={() => switchChannel.mutate(channel)}
          >
            {switchChannel.isPending ? t('Saving...') : t('Save channel')}
          </Button>
          {channelChanged && (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={switchChannel.isPending}
              onClick={() => setDraft(null)}
            >
              {t('Discard changes')}
            </Button>
          )}
          {channel === 'chatgpt' && !stored?.signed_in && (
            <span className='text-muted-foreground text-xs'>
              {t('Paste a session below, then save the channel.')}
            </span>
          )}
        </div>
      </Dialog>

      <ConfirmDialog
        open={confirmForget}
        onOpenChange={setConfirmForget}
        title={t('Remove the ChatGPT session?')}
        desc={t(
          'The account returns to the CPA channel and the stored session is deleted. You can paste a new one later.'
        )}
        confirmText={t('Remove session')}
        destructive
        handleConfirm={() => forget.mutate()}
        isLoading={forget.isPending}
      />
    </>
  )
}
