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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AxiosAdapter } from 'axios'
import { useState } from 'react'
import { afterEach, describe, expect, it } from 'vitest'

import { api } from '@/lib/api'

import { DeviMonAccountSettings } from '../components/devi-mon-account-settings'
import type { DeviMonOpenAIAccount } from '../types'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
})

type Call = { method?: string; url?: string; body?: unknown }

// Serve the channel list plus the mutation replies, recording every write so
// the test can assert which endpoint the switch actually called.
function serveChannels(
  signedIn: boolean,
  calls: Call[],
  channel: 'cpa' | 'chatgpt' = 'cpa',
  proxyUrl = '',
  openAIAccounts: DeviMonOpenAIAccount[] = []
) {
  api.defaults.adapter = (async (config) => {
    let data: unknown = null
    if (config.method === 'get') {
      if (config.url?.endsWith('/accounts/openai/channel-keys')) {
        data = [
          {
            channel_id: 76,
            channel_name: 'Official',
            name: 'Primary',
            index: 0,
            disabled: false,
            key_ref: '76:ref',
          },
        ]
      } else if (config.url?.endsWith('/accounts/openai')) {
        data = openAIAccounts
      } else {
        data = [
          {
            email: 'owned@example.com',
            account_id: 'acct-owned',
            channel,
            signed_in: signedIn,
            proxy_url: proxyUrl,
            expires_at: 1_795_768_756,
          },
        ]
      }
    } else {
      calls.push({
        method: config.method,
        url: config.url,
        body: config.data ? JSON.parse(config.data) : undefined,
      })
      if (config.url === '/api/devin-monitor/accounts/chatgpt/session') {
        data = { email: 'owned@example.com', account_id: 'acct-owned' }
      }
      if (config.method === 'delete' && config.url?.endsWith('/chatgpt')) {
        signedIn = false
        channel = 'cpa'
      }
      if (config.method === 'delete' && config.url?.endsWith('/openai')) {
        openAIAccounts = []
      }
      if (config.url?.endsWith('/accounts/proxy')) {
        proxyUrl = JSON.parse(config.data).proxy_url
      }
    }
    return {
      config,
      data: { success: true, data },
      headers: {},
      status: 200,
      statusText: 'OK',
    }
  }) satisfies AxiosAdapter
}

const SESSION_JSON = JSON.stringify({
  accessToken: 'browser-access-token',
  sessionToken: 'browser-session-token',
  user: { email: 'owned@example.com' },
  account: { id: 'acct-owned' },
})

function Harness({ remark }: { remark?: string }) {
  const [open, setOpen] = useState(true)
  return (
    <DeviMonAccountSettings
      email='owned@example.com'
      remark={remark}
      open={open}
      onOpenChange={setOpen}
    />
  )
}

function renderDialog() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <Harness />
    </QueryClientProvider>
  )
  return { ...view, client }
}

describe('devin account subscription channel', () => {
  it('keeps a single remark draft when the channel changes and the account refreshes', async () => {
    serveChannels(true, [])
    const { rerender, client } = renderDialog()
    const user = userEvent.setup()
    const remark = await screen.findByRole('textbox', { name: 'Remark' })
    await user.type(remark, 'Draft')
    const radios = screen.getAllByRole('radio')
    await user.click(radios[1])
    rerender(
      <QueryClientProvider client={client}>
        <Harness remark='Refreshed' />
      </QueryClientProvider>
    )
    await user.click(radios[0])
    expect(screen.getByRole('textbox', { name: 'Remark' })).toHaveValue('Draft')
  })

  it('links a channel without requiring a saved admin key to be entered again', async () => {
    serveChannels(true, [], 'cpa', '', [
      { email: 'owned@example.com', configured: true, limit_usd: 200 },
    ])
    renderDialog()
    const user = userEvent.setup()
    const mode = await screen.findByLabelText('OpenAI API balance')
    await waitFor(() => expect(mode).toBeEnabled())
    await user.selectOptions(mode, 'linked')
    await user.selectOptions(
      screen.getByLabelText('Channel key'),
      await screen.findByRole('option', { name: /Official.*Primary/ })
    )
    expect(screen.queryByLabelText('OpenAI admin key')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  it('keeps a legacy link visible until an admin key is supplied or the link is removed', async () => {
    serveChannels(true, [], 'cpa', '', [
      {
        email: 'owned@example.com',
        configured: false,
        limit_usd: 200,
        channel_link: { key_ref: '76:ref' },
      },
    ])
    renderDialog()
    await screen.findByRole('option', { name: /Official.*Primary/ })
    expect(screen.getByLabelText('Channel key')).toHaveValue('76:ref')
    expect(screen.getByRole('button', { name: 'Remove key' })).toBeEnabled()
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await userEvent
      .setup()
      .type(screen.getByLabelText('OpenAI admin key'), 'test-admin')
    expect(save).toBeEnabled()
  })

  it('requires a manual admin key alongside the selected channel reference', async () => {
    const calls: Call[] = []
    serveChannels(true, calls)
    renderDialog()
    const user = userEvent.setup()
    const mode = await screen.findByLabelText('OpenAI API balance')
    await waitFor(() => expect(mode).toBeEnabled())
    await user.selectOptions(mode, 'linked')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.selectOptions(
      screen.getByLabelText('Channel key'),
      await screen.findByRole('option', { name: /Official.*Primary/ })
    )
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.type(screen.getByLabelText('OpenAI admin key'), 'test-admin')
    await user.selectOptions(mode, 'manual')
    await user.selectOptions(mode, 'linked')
    expect(screen.getByLabelText('OpenAI admin key')).toHaveValue('test-admin')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: 'put',
        url: '/api/devin-monitor/accounts/openai',
        body: {
          email: 'owned@example.com',
          limit_usd: 200,
          admin_key: 'test-admin',
          channel_link: { key_ref: '76:ref' },
        },
      })
    )
  })

  it('switches to the chatgpt channel without asking for a new session when one is stored', async () => {
    const calls: Call[] = []
    serveChannels(true, calls)
    renderDialog()
    const user = userEvent.setup()

    // Base UI names each radio from its wrapping label text, so the list is
    // addressed by order: CPA first, ChatGPT session second.
    const radios = await screen.findAllByRole('radio')
    expect(radios).toHaveLength(2)
    expect(radios[0]).toHaveAttribute('aria-checked', 'true')
    await user.click(radios[1])

    // Selecting a channel only stages it; nothing is written until save.
    expect(calls).toEqual([])
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(calls).toEqual([
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/channel',
          body: { email: 'owned@example.com', channel: 'chatgpt' },
        },
        {
          method: 'post',
          url: '/api/devin-monitor/accounts/refresh',
          body: { email: 'owned@example.com' },
        },
      ])
    )
  })

  // Regression: clicking a channel used to switch it immediately, so closing
  // the dialog without saving still changed the account.
  it('does not switch the channel when the dialog closes without saving', async () => {
    const calls: Call[] = []
    serveChannels(true, calls, 'chatgpt')
    const { rerender } = renderDialog()
    const user = userEvent.setup()

    // Wait for the stored channel to arrive before asserting the selection.
    await waitFor(() =>
      expect(screen.getAllByRole('radio')[1]).toHaveAttribute(
        'aria-checked',
        'true'
      )
    )
    await user.click(screen.getAllByRole('radio')[0])
    expect(calls).toEqual([])

    // Close the dialog the way the operator would.
    await user.click(screen.getByRole('button', { name: 'Close' }))
    rerender(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <Harness />
      </QueryClientProvider>
    )
    expect(calls).toEqual([])
  })

  it('saves both card labels, remark, proxy and balance edits with a single action', async () => {
    const calls: Call[] = []
    serveChannels(true, calls, 'chatgpt', '', [
      { email: 'owned@example.com', configured: true, limit_usd: 200 },
    ])
    renderDialog()
    const user = userEvent.setup()
    await screen.findByRole('button', { name: 'Remove session' })
    await screen.findByRole('button', { name: 'Remove key' })
    expect(
      screen.queryByLabelText('ChatGPT session JSON')
    ).not.toBeInTheDocument()
    expect(screen.queryByLabelText('OpenAI admin key')).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Save/ })).toHaveLength(1)
    await user.type(screen.getByLabelText('Devin card'), '  Project A  ')
    await user.type(screen.getByLabelText('ChatGPT card'), 'Project B')
    await user.type(screen.getByLabelText('Remark'), 'Test')
    await user.type(
      screen.getByLabelText('Proxy address'),
      'https://test.example.com'
    )
    const limit = screen.getByLabelText('Cycle credit (USD)')
    await user.clear(limit)
    await user.type(limit, '250')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls).toHaveLength(4))
    expect(calls).toEqual(
      expect.arrayContaining([
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/remark',
          body: {
            email: 'owned@example.com',
            remark: 'Test',
            devin_card: 'Project A',
            chatgpt_card: 'Project B',
          },
        },
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/openai',
          body: {
            email: 'owned@example.com',
            limit_usd: 250,
            admin_key: '',
            channel_link: { key_ref: '' },
          },
        },
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/proxy',
          body: {
            email: 'owned@example.com',
            proxy_url: 'https://test.example.com',
          },
        },
        {
          method: 'post',
          url: '/api/devin-monitor/accounts/refresh',
          body: { email: 'owned@example.com' },
        },
      ])
    )
  })

  it('retains the pending card and retries only the failed part of a save', async () => {
    const calls: Call[] = []
    serveChannels(true, calls, 'chatgpt')
    const respond = api.defaults.adapter as AxiosAdapter
    let rejected = false
    api.defaults.adapter = async (config) => {
      if (config.url?.endsWith('/remark') && !rejected) {
        rejected = true
        throw new Error('Failed to save')
      }
      return respond(config)
    }
    renderDialog()
    const user = userEvent.setup()
    await user.type(
      await screen.findByLabelText('Proxy address'),
      'https://test.example.com'
    )
    const card = screen.getByLabelText('ChatGPT card')
    await user.type(card, 'Ops')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(rejected).toBe(true))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
    )
    expect(card).toHaveValue('Ops')
    expect(screen.getByLabelText('Proxy address')).toHaveValue(
      'https://test.example.com'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(calls.map((call) => call.url)).toEqual([
        '/api/devin-monitor/accounts/proxy',
        '/api/devin-monitor/accounts/remark',
      ])
    )
    expect(calls[1].body).toEqual({
      email: 'owned@example.com',
      chatgpt_card: 'Ops',
    })
  })

  it('reveals the admin key input after confirming removal', async () => {
    serveChannels(true, [], 'cpa', '', [
      { email: 'owned@example.com', configured: true, limit_usd: 200 },
    ])
    renderDialog()
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Remove key' }))
    await screen.findByRole('alertdialog')
    await user.click(screen.getByRole('button', { name: 'Remove key' }))
    expect(await screen.findByLabelText('OpenAI admin key')).toBeVisible()
  })

  it('offers the session page link and, without a session, sends the click to the paste box', async () => {
    const calls: Call[] = []
    serveChannels(false, calls)
    renderDialog()
    const user = userEvent.setup()

    // With CPA selected nothing of the ChatGPT branch is rendered; choosing it
    // reveals the link and the paste box without switching (no session yet).
    expect(screen.queryByLabelText('ChatGPT session JSON')).toBeNull()
    expect(
      screen.queryByRole('link', { name: 'Open the session page' })
    ).toBeNull()

    const radios = await screen.findAllByRole('radio')
    await user.click(radios[1])

    const link = await screen.findByRole('link', {
      name: 'Open the session page',
    })
    expect(link).toHaveAttribute('href', 'https://chatgpt.com/api/auth/session')
    expect(link).toHaveAttribute('target', '_blank')
    expect(await screen.findByLabelText('ChatGPT session JSON')).toBeVisible()
    expect(calls).toEqual([])
  })

  it('posts the pasted session JSON as-is', async () => {
    const calls: Call[] = []
    serveChannels(false, calls)
    renderDialog()
    const user = userEvent.setup()

    // The paste box lives on the ChatGPT branch.
    const radios = await screen.findAllByRole('radio')
    await user.click(radios[1])
    const field = await screen.findByLabelText('ChatGPT session JSON')
    await user.click(field)
    // paste, not type: userEvent reads "{...}" in type() as key descriptors.
    await user.paste(SESSION_JSON)
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(calls).toEqual([
        {
          method: 'post',
          url: '/api/devin-monitor/accounts/chatgpt/session',
          body: JSON.parse(SESSION_JSON),
        },
        // Saving reads the account immediately so the row can move up.
        {
          method: 'post',
          url: '/api/devin-monitor/accounts/refresh',
          body: { email: 'owned@example.com' },
        },
      ])
    )
  })

  it('rejects a paste that is not JSON without calling the server', async () => {
    const calls: Call[] = []
    serveChannels(false, calls)
    renderDialog()
    const user = userEvent.setup()

    const radios = await screen.findAllByRole('radio')
    await user.click(radios[1])
    const field = await screen.findByLabelText('ChatGPT session JSON')
    await user.click(field)
    await user.paste('not json')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(
      await screen.findByText('That is not the session JSON')
    ).toBeVisible()
    expect(calls).toEqual([])
  })

  it('removes the stored session only after confirmation', async () => {
    const calls: Call[] = []
    serveChannels(true, calls, 'chatgpt')
    renderDialog()
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('button', { name: 'Remove session' })
    )
    const confirm = await screen.findByRole('alertdialog', {
      name: 'Remove the ChatGPT session?',
    })
    expect(calls).toEqual([])
    await user.click(
      screen.getByRole('button', { name: 'Remove session', hidden: false })
    )
    await waitFor(() =>
      expect(calls).toEqual([
        {
          method: 'delete',
          url: '/api/devin-monitor/accounts/chatgpt',
          body: { email: 'owned@example.com' },
        },
        {
          method: 'post',
          url: '/api/devin-monitor/accounts/refresh',
          body: { email: 'owned@example.com' },
        },
      ])
    )
    expect(confirm).not.toBeNull()
    expect(await screen.findByLabelText('ChatGPT session JSON')).toBeVisible()
  })

  // CPA reads through its own proxy settings, so offering an account proxy
  // while CPA is selected promised something the gateway never applies.
  it('hides the proxy field on the CPA channel and shows it on the ChatGPT channel', async () => {
    const calls: Call[] = []
    serveChannels(true, calls)
    renderDialog()
    const user = userEvent.setup()

    await screen.findAllByRole('radio')
    expect(screen.queryByLabelText('Proxy address')).toBeNull()

    await user.click(screen.getAllByRole('radio')[1])
    expect(await screen.findByLabelText('Proxy address')).toBeVisible()
  })

  it('saves the proxy address for the account', async () => {
    const calls: Call[] = []
    serveChannels(true, calls, 'chatgpt')
    renderDialog()
    const user = userEvent.setup()

    const field = await screen.findByLabelText('Proxy address')
    await user.clear(field)
    await user.type(field, 'socks5://user:pass@127.0.0.1:1080')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(calls).toEqual([
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/proxy',
          body: {
            email: 'owned@example.com',
            proxy_url: 'socks5://user:pass@127.0.0.1:1080',
          },
        },
      ])
    )
  })
})
