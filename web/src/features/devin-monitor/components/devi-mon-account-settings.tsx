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

import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Settings } from 'lucide-react'
import { useId, useState } from 'react'
import { useForm } from 'react-hook-form'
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
import { handleServerError } from '@/lib/handle-server-error'

import {
  deviMonAccountsKey,
  deviMonQueryKey,
  forgetDeviMonChatGPTAccount,
  forgetDeviMonOpenAIAccount,
  getDeviMonChannelAccounts,
  refreshDeviMonAccount,
  saveDeviMonChatGPTSession,
  setDeviMonAccountChannel,
  setDeviMonAccountProxy,
  updateDeviMonAccountNotes,
} from '../api'
import { accountNotesSchema, type AccountNotes } from '../lib/account-notes'
import { useOpenAISettings } from '../lib/use-openai-settings'
import type { DeviMonState, DeviMonAccountCards } from '../types'
import { DeviMonOpenAISettings } from './devi-mon-openai-settings'

const noteFields = ['remark', 'devin_card', 'chatgpt_card'] as const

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

type SettingsProps = {
  readonly email: string
  readonly devinEmail?: string
  readonly remark?: string
  readonly accountCards?: DeviMonAccountCards
  readonly open: boolean
  readonly onOpenChange: (open: boolean) => void
}

export function DeviMonAccountSettings(props: SettingsProps) {
  if (!props.open) return null
  return (
    <AccountSettingsForm key={props.devinEmail || props.email} {...props} />
  )
}

function AccountSettingsForm(props: SettingsProps) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const formId = useId()
  const [sessionJson, setSessionJson] = useState('')
  const [sessionError, setSessionError] = useState(false)
  const [proxyDraft, setProxyDraft] = useState<string>()
  const [channelDraft, setChannelDraft] = useState<Channel>()
  const [remove, setRemove] = useState<'session' | 'key' | null>(null)
  const form = useForm<AccountNotes>({
    resolver: zodResolver(accountNotesSchema),
    defaultValues: {},
  })
  const notes = form.watch()
  const defaults = {
    remark: props.remark ?? '',
    devin_card: props.accountCards?.devin_card ?? '',
    chatgpt_card: props.accountCards?.chatgpt_card ?? '',
  }
  const edited = noteFields.some(
    (key) => notes[key] !== undefined && notes[key].trim() !== defaults[key]
  )
  const noteEmail = (props.devinEmail || props.email).trim().toLowerCase()
  const accounts = useQuery({
    queryKey: deviMonAccountsKey,
    queryFn: ({ signal }) => getDeviMonChannelAccounts(signal),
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
  const openAI = useOpenAISettings(sessionEmail)
  const savedChannel: Channel =
    stored?.channel === 'chatgpt' ? 'chatgpt' : 'cpa'
  const channel = channelDraft ?? savedChannel
  const chat = channel === 'chatgpt'
  const needsSession = chat && !stored?.signed_in
  const saveSession = needsSession && Boolean(sessionJson.trim())
  const proxy = proxyDraft ?? stored?.proxy_url ?? ''
  const proxyChanged = chat && proxy.trim() !== (stored?.proxy_url ?? '')
  const proxyInvalid =
    proxyChanged && proxy.trim() !== '' && !PROXY_PATTERN.test(proxy.trim())
  const channelChanged = channel !== savedChannel
  const changed =
    edited || openAI.changed || channelChanged || proxyChanged || saveSession
  const invalid =
    proxyInvalid ||
    openAI.invalid ||
    (needsSession && (channelChanged || proxyChanged) && !sessionJson.trim()) ||
    ((channelChanged || proxyChanged) && !accounts.isSuccess)

  async function saveNotes(values: AccountNotes) {
    const changes: AccountNotes = {}
    for (const key of noteFields) {
      if (values[key] !== undefined && values[key] !== defaults[key]) {
        changes[key] = values[key]
      }
    }
    await updateDeviMonAccountNotes(noteEmail, changes)
    await client.cancelQueries({ queryKey: deviMonQueryKey, exact: true })
    client.setQueryData<DeviMonState>(deviMonQueryKey, (state) => {
      if (!state) return state
      const remarks = { ...state.account_remarks }
      if (changes.remark !== undefined) {
        if (changes.remark) remarks[noteEmail] = changes.remark
        else delete remarks[noteEmail]
      }
      const cards = { ...state.account_cards }
      const previous = cards[noteEmail]
      const updated = {
        devin_card: changes.devin_card ?? previous?.devin_card ?? '',
        chatgpt_card: changes.chatgpt_card ?? previous?.chatgpt_card ?? '',
      }
      if (updated.devin_card || updated.chatgpt_card) cards[noteEmail] = updated
      else delete cards[noteEmail]
      return { ...state, account_remarks: remarks, account_cards: cards }
    })
    form.reset({})
  }

  async function refresh(email: string) {
    await refreshDeviMonAccount(email).catch(() =>
      toast.warning(t('Awaiting refresh'))
    )
    await client.invalidateQueries({ queryKey: deviMonQueryKey })
  }
  const save = useMutation({
    mutationFn: async (values: AccountNotes) => {
      let email = sessionEmail
      let refreshNeeded = false
      let proxySaved = false
      try {
        if (saveSession) {
          const saved = await saveDeviMonChatGPTSession(
            sessionJson.trim(),
            props.devinEmail || undefined
          )
          email = saved.email
          refreshNeeded = true
          setSessionJson('')
          setChannelDraft(undefined)
        }
        if (proxyChanged) {
          await setDeviMonAccountProxy(email, proxy.trim())
          proxySaved = true
        }
        if (channelChanged && !saveSession) {
          await setDeviMonAccountChannel(email, channel)
          refreshNeeded = true
          setChannelDraft(undefined)
        }
        if (openAI.changed) {
          await openAI.save(email)
          refreshNeeded = true
        }
        if (edited) await saveNotes(values)
      } finally {
        if (refreshNeeded) {
          await refresh(email)
        } else if (proxySaved) {
          await client.invalidateQueries({ queryKey: deviMonAccountsKey })
        }
        if (proxySaved) setProxyDraft(undefined)
      }
    },
    onSuccess: () =>
      toast.success(t('Saved successfully'), { description: props.email }),
    onError: (error) => handleServerError(error, t('Failed to save')),
  })
  const forget = useMutation({
    mutationFn: async (kind: 'session' | 'key') => {
      if (kind === 'session') {
        await forgetDeviMonChatGPTAccount(sessionEmail)
        setSessionJson('')
        setProxyDraft(undefined)
        setChannelDraft('chatgpt')
      } else {
        await forgetDeviMonOpenAIAccount(sessionEmail)
        openAI.reset()
      }
      await refresh(sessionEmail)
    },
    onSuccess: (_, kind) => {
      setRemove(null)
      toast.success(
        kind === 'session'
          ? t('ChatGPT session removed')
          : t('OpenAI admin key removed'),
        { description: sessionEmail }
      )
    },
    onError: (error) =>
      handleServerError(
        error,
        remove === 'session'
          ? t('Could not remove the ChatGPT session')
          : t('Could not remove the OpenAI admin key')
      ),
  })
  const busy = save.isPending || forget.isPending
  function onSubmit(values: AccountNotes) {
    if (busy || invalid || !changed) return
    if (saveSession) {
      try {
        JSON.parse(sessionJson)
      } catch {
        setSessionError(true)
        return
      }
    }
    save.mutate(values)
  }
  const sessionRemoval = remove === 'session'
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!busy) props.onOpenChange(open)
        }}
        title={t('Subscription channel')}
        description={props.email}
        contentClassName='sm:max-w-xl'
        headerClassName='pr-6 [overflow-wrap:anywhere]'
        initialFocus={false}
        footerClassName='flex-row justify-end sm:py-4'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              disabled={busy}
              onClick={() => props.onOpenChange(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              form={formId}
              disabled={busy || invalid || !changed}
            >
              {save.isPending ? t('Saving...') : t('Save')}
            </Button>
          </>
        }
      >
        <form
          id={formId}
          onSubmit={form.handleSubmit(onSubmit)}
          noValidate
          autoComplete='off'
        >
          <fieldset disabled={busy} className='min-w-0 space-y-4'>
            <div className='grid min-w-0 gap-3 min-[380px]:grid-cols-2'>
              {(['devin_card', 'chatgpt_card'] as const).map((key) => (
                <Field key={key} className='min-w-0 gap-1.5'>
                  <FieldLabel htmlFor={key}>
                    {key === 'devin_card' ? t('Devin card') : t('ChatGPT card')}
                  </FieldLabel>
                  <Input
                    id={key}
                    autoComplete='off'
                    type='text'
                    maxLength={255}
                    value={notes[key] ?? defaults[key]}
                    onChange={(e) => form.setValue(key, e.target.value)}
                  />
                  {props.devinEmail &&
                    props.devinEmail.toLowerCase() !==
                      sessionEmail.toLowerCase() && (
                      <FieldDescription className='text-xs [overflow-wrap:anywhere]'>
                        {key === 'devin_card' ? props.devinEmail : sessionEmail}
                      </FieldDescription>
                    )}
                </Field>
              ))}
              <Field className='col-span-full gap-1.5'>
                <FieldLabel htmlFor='account-remark'>{t('Remark')}</FieldLabel>
                <Textarea
                  id='account-remark'
                  rows={2}
                  maxLength={255}
                  className='min-h-14 resize-y'
                  value={notes.remark ?? defaults.remark}
                  onChange={(e) => form.setValue('remark', e.target.value)}
                />
              </Field>
            </div>
            <section className='space-y-3 border-t pt-4'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <span className='text-sm font-medium'>
                  {t('Subscription source')}
                </span>
                <RadioGroup
                  value={channel}
                  disabled={busy || !accounts.isSuccess}
                  onValueChange={(value) => setChannelDraft(value as Channel)}
                  aria-label={t('Subscription channel')}
                  className='flex w-auto flex-wrap gap-x-5'
                >
                  <label className='flex cursor-pointer items-center gap-2 py-1 text-sm'>
                    <RadioGroupItem value='cpa' aria-label={t('CPA')} />
                    {t('CPA')}
                  </label>
                  <label className='flex cursor-pointer items-center gap-2 py-1 text-sm'>
                    <RadioGroupItem
                      value='chatgpt'
                      aria-label={t('ChatGPT session')}
                    />
                    {t('ChatGPT session')}
                  </label>
                </RadioGroup>
              </div>
              {accounts.isError && (
                <FieldError>
                  {t('Could not load the account channels')}
                </FieldError>
              )}
              {chat && (
                <>
                  {stored?.signed_in ? (
                    <div className='flex items-center justify-between gap-3'>
                      <span className='text-muted-foreground text-sm'>
                        {t('A ChatGPT session is stored for this account.')}
                      </span>
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        className='text-destructive shrink-0'
                        onClick={() => setRemove('session')}
                      >
                        {t('Remove session')}
                      </Button>
                    </div>
                  ) : (
                    <Field className='gap-1.5'>
                      <div className='flex flex-wrap items-center justify-between gap-2'>
                        <FieldLabel htmlFor='devi-mon-session'>
                          {t('ChatGPT session JSON')}
                        </FieldLabel>
                        <Button
                          type='button'
                          role='link'
                          variant='link'
                          size='sm'
                          className='px-0'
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
                      </div>
                      <Textarea
                        id='devi-mon-session'
                        className='min-h-20 font-mono text-xs'
                        placeholder='{"accessToken":"…","sessionToken":"…"}'
                        value={sessionJson}
                        aria-invalid={sessionError}
                        onChange={(e) => {
                          setSessionJson(e.target.value)
                          setSessionError(false)
                        }}
                        spellCheck={false}
                        autoComplete='off'
                      />
                      {sessionError && (
                        <FieldError>
                          {t('That is not the session JSON')}
                        </FieldError>
                      )}
                      <FieldDescription>
                        {t(
                          'Open the session page in the signed-in browser and paste the full JSON here.'
                        )}
                      </FieldDescription>
                    </Field>
                  )}
                  <Field className='gap-1.5'>
                    <FieldLabel htmlFor='devi-mon-account-proxy'>
                      {t('Proxy address')}
                    </FieldLabel>
                    <Input
                      id='devi-mon-account-proxy'
                      value={proxy}
                      autoComplete='off'
                      placeholder='socks5://user:pass@host:port'
                      onChange={(e) => setProxyDraft(e.target.value)}
                      aria-invalid={proxyInvalid}
                    />
                    {proxyInvalid ? (
                      <FieldError>{t(PROXY_ERROR_KEY)}</FieldError>
                    ) : (
                      <FieldDescription>
                        {t(
                          'Egress proxy for reading the ChatGPT session and OpenAI API balance of this account. Leave empty to connect directly.'
                        )}
                      </FieldDescription>
                    )}
                  </Field>
                </>
              )}
            </section>
            <DeviMonOpenAISettings
              email={sessionEmail}
              settings={openAI}
              onRemove={() => setRemove('key')}
            />
          </fieldset>
        </form>
      </Dialog>
      <ConfirmDialog
        open={remove !== null}
        onOpenChange={(open) => {
          if (!open && !busy) setRemove(null)
        }}
        title={
          sessionRemoval
            ? t('Remove the ChatGPT session?')
            : t('Remove the OpenAI admin key?')
        }
        desc={
          sessionRemoval
            ? t(
                'The account returns to the CPA channel and the stored session is deleted. You can paste a new one later.'
              )
            : t(
                'The stored key is deleted and the row stops showing an API balance on the next collection.'
              )
        }
        confirmText={sessionRemoval ? t('Remove session') : t('Remove key')}
        destructive
        handleConfirm={() => {
          if (remove) forget.mutate(remove)
        }}
        isLoading={forget.isPending}
      />
    </>
  )
}
