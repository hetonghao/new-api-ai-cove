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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type AxiosAdapter } from 'axios'
import i18next from 'i18next'
import { useState } from 'react'
import { toast, Toaster } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'

import { deviMonQueryKey } from '../api'
import { DeviMonMonitor } from '../components/devi-mon-monitor'
import { DeviMonSubscriptionDates } from '../components/devi-mon-plan-dates'
import { DevinRequestHistory } from '../components/devi-mon-request-history'
import { DeviMonPage } from '../index'
import { DEFAULT_DEVIN_SORT } from '../sort'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
  vi.restoreAllMocks()
})

const SNAPSHOT = {
  collected_at: 1_795_000_000,
  duration_ms: 132_000,
  interval_minutes: 180,
  accounts: [
    {
      email: 'busy@example.com',
      used_percent: 99,
      reset_at: 1_795_100_000,
      plan_type: 'pro',
      credit_balance: '15873.43',
      unlimited: false,
      cards: [{ expires_at: '2026-12-01T04:03:00Z' }],
      renew_at: '2026-12-18T13:49:00Z',
      renew_source: 'live',
      devin_disabled: true,
      error: '',
    },
    {
      email: 'fresh@example.com',
      used_percent: 4,
      reset_at: 1_795_200_000,
      plan_type: 'pro',
      credit_balance: '40193.05',
      unlimited: false,
      cards: [
        { expires_at: '2026-12-01T04:14:00Z' },
        { expires_at: '2026-12-02T06:43:00Z' },
      ],
      renew_at: '2026-12-14T12:41:00Z',
      renew_source: 'id_token',
      devin_disabled: null,
      error: '',
    },
  ],
  unpaired_devin: [{ email: 'orphan@example.com', disabled: false }],
  errors: [] as string[],
}

function SortableMonitor() {
  const [sort, setSort] = useState(DEFAULT_DEVIN_SORT)
  return <DeviMonMonitor sort={sort} onSortChange={setSort} />
}

function renderMonitor() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <SortableMonitor />
    </QueryClientProvider>
  )
  return { ...view, client }
}

function serveState(snapshot: unknown) {
  api.defaults.adapter = (async (config) => ({
    config,
    data: {
      success: true,
      data: {
        snapshot,
        collecting: false,
        next_run_at: 1_795_010_000,
        configured: true,
      },
    },
    headers: {},
    status: 200,
    statusText: 'OK',
  })) as AxiosAdapter
}

describe('devin monitor', () => {
  it('retries a dropped monitor read and keeps stale rows with an inline retry on persistent failure', async () => {
    const client = createAppQueryClient()
    client.setDefaultOptions({ queries: { retryDelay: 0 } })
    const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
    let attempts = 0
    api.defaults.adapter = async (config) => {
      const monitor = config.url === '/api/devin-monitor'
      if (monitor) attempts++
      if (
        config.url?.endsWith('/settlements/summary') ||
        (monitor && [1, 3, 4].includes(attempts))
      ) {
        throw new AxiosError('Network Error', 'ERR_NETWORK', config)
      }
      const data = monitor
        ? {
            snapshot: SNAPSHOT,
            configured: true,
            collecting: false,
            next_run_at: 0,
          }
        : {}
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    render(
      <QueryClientProvider client={client}>
        <SortableMonitor />
      </QueryClientProvider>
    )
    expect(await screen.findByText('busy@example.com')).toBeVisible()
    expect(attempts).toBe(2)
    await act(() =>
      client.invalidateQueries({ queryKey: deviMonQueryKey, exact: true })
    )
    const warning = await screen.findByText(/Live Devin data unavailable/)
    expect(attempts).toBe(4)
    expect(screen.getByText('busy@example.com')).toBeVisible()
    await userEvent.click(
      within(warning).getByRole('button', { name: 'Retry' })
    )
    await waitFor(() => expect(warning).not.toBeInTheDocument())
    expect(attempts).toBe(5)
    expect(notify).not.toHaveBeenCalled()
  })

  it('saves and clears a remark for the bound Devin mailbox and shows it on the account name', async () => {
    const user = userEvent.setup()
    const writes: unknown[] = []
    const snapshot = {
      ...SNAPSHOT,
      accounts: [{ ...SNAPSHOT.accounts[0], devin_email: 'Devin@example.com' }],
    }
    api.defaults.adapter = async (config) => {
      let data: unknown = []
      if (config.method === 'put') {
        writes.push({ url: config.url, body: JSON.parse(config.data) })
        data = null
      } else if (config.url === '/api/devin-monitor') {
        data = {
          snapshot,
          configured: false,
          collecting: false,
          next_run_at: 0,
          account_remarks: { 'orphan@example.com': 'Unpaired note' },
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    renderMonitor()
    const settings = await screen.findByRole('button', {
      name: 'Subscription channel for busy@example.com',
    })
    expect(screen.getByText('Devin@example.com')).not.toHaveAttribute(
      'tabindex'
    )
    await user.click(settings)
    const input = await screen.findByRole('textbox', { name: 'Remark' })
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await user.type(input, '  Renewal pending  ')
    await user.click(save)
    await waitFor(() => expect(input).toHaveValue('Renewal pending'))
    const url = '/api/devin-monitor/accounts/remark'
    expect(writes).toEqual([
      { url, body: { email: 'devin@example.com', remark: 'Renewal pending' } },
    ])
    await user.keyboard('{Escape}')
    const name = screen.getByText('Devin@example.com')
    await user.hover(name)
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Renewal pending'
    )
    await user.unhover(name)
    await user.click(settings)
    const saved = await screen.findByRole('textbox', { name: 'Remark' })
    expect(saved).toHaveValue('Renewal pending')
    await user.clear(saved)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(writes).toHaveLength(2))
    expect(writes[1]).toEqual({
      url,
      body: { email: 'devin@example.com', remark: '' },
    })
    await user.keyboard('{Escape}')
    expect(screen.getByText('Devin@example.com')).not.toHaveAttribute(
      'tabindex'
    )
    const unpaired = screen.getByText('orphan@example.com')
    await user.hover(unpaired)
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Unpaired note'
    )
  })

  it('leads with Devin and separates API funds from credits and empty reset cards', async () => {
    serveState({
      ...SNAPSHOT,
      accounts: [
        {
          ...SNAPSHOT.accounts[0],
          devin_email: 'devin@example.com',
          cards: [],
          api_balance: {
            limit_usd: 100,
            spent_usd: 51.77,
            remaining_usd: 48.23,
            cycle_start_at: SNAPSHOT.collected_at,
            cycle_end_at: SNAPSHOT.collected_at + 86400,
            observed_at_ms: SNAPSHOT.collected_at * 1000,
          },
        },
      ],
    })
    renderMonitor()
    expect(
      await screen.findByRole('heading', { name: 'devin@example.com' })
    ).toBeVisible()
    expect(screen.getByText('ChatGPT account: busy@example.com')).toBeVisible()
    const apiBalance = screen.getByRole('button', {
      name: 'OpenAI API balance · busy@example.com',
    })
    try {
      for (const lang of [
        'zhCN',
        'zhTW',
        'en',
        'ja',
        'fr',
        'ru',
        'vi',
        'bad_locale',
      ]) {
        i18next.addResourceBundle(lang, 'translation', {})
        await act(() => i18next.changeLanguage(lang))
        const decimal = ['fr', 'ru', 'vi'].includes(lang) ? ',' : '.'
        expect(apiBalance.textContent).toBe(`48${decimal}23`)
      }
    } finally {
      await act(() => i18next.changeLanguage('en'))
    }
    expect(screen.getByText('API (US$)').nextElementSibling).toContainElement(
      apiBalance
    )
    expect(
      screen.getByText('Reset cards').nextElementSibling
    ).toHaveTextContent(/^-$/)
  })

  it('dismisses only the selected renewal after confirmation and warns again next cycle', async () => {
    const user = userEvent.setup()
    const now = Date.parse('2026-12-10T01:00:00Z')
    const day = 86_400_000
    const props = {
      email: 'renewal@example.com',
      devinEmail: 'renewal@example.com',
      accountCards: { chatgpt_card: 'Card A', devin_card: 'Card B' },
      renewAt: new Date(now + 2 * day).toISOString(),
      renewSource: 'live',
      devinPlanEndsAt: (now + day) / 1000,
      now,
    }
    const view = render(<DeviMonSubscriptionDates {...props} />)
    expect(screen.getByText('Card A')).toBeVisible()
    expect(screen.getByText('Card B')).toBeVisible()
    const yellow = screen.getByRole('button', { name: /48 hours · ChatGPT/ })
    const red = screen.getByRole('button', { name: /24 hours · Devin/ })
    expect(yellow).toHaveClass('text-yellow-800')
    expect(red).toHaveClass('text-red-700')
    await user.click(yellow)
    const dialog = within(screen.getByRole('alertdialog'))
    expect(dialog.getByText(/renewal@example.com/)).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Cancel' }))
    expect(yellow).toBeVisible()
    await user.click(yellow)
    await user.click(screen.getByRole('button', { name: 'Confirmed' }))
    expect(yellow).not.toBeInTheDocument()
    expect(red).toBeVisible()
    const check = screen.getByRole('img', { name: 'Confirmed' })
    expect(screen.queryByText('Confirmed')).not.toBeInTheDocument()
    await user.hover(check)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Confirmed')
    view.unmount()

    const next = render(<DeviMonSubscriptionDates {...props} />)
    expect(screen.getByRole('img', { name: 'Confirmed' })).toBeVisible()
    next.rerender(
      <DeviMonSubscriptionDates
        {...props}
        renewAt={new Date(now + day).toISOString()}
      />
    )
    expect(
      screen.getByRole('button', { name: /24 hours · ChatGPT/ })
    ).toHaveClass('text-red-700')
    next.rerender(
      <DeviMonSubscriptionDates
        {...props}
        renewAt={new Date(now + 2 * day + 1).toISOString()}
      />
    )
    expect(screen.queryByRole('button', { name: /hours · ChatGPT/ })).toBeNull()
    next.rerender(<DeviMonSubscriptionDates {...props} renewAt='' />)
    expect(screen.getByText('Not provided')).toBeVisible()
    expect(screen.queryByRole('button', { name: /hours · ChatGPT/ })).toBeNull()
  })

  it.each(['Team A', 'Team B'])(
    'groups renewal dates and bound mailboxes by card with ChatGPT on %s',
    async (chatCard) => {
      const user = userEvent.setup()
      api.defaults.adapter = async (config) => ({
        config,
        status: 200,
        statusText: 'OK',
        headers: {},
        data: {
          success: true,
          data: {
            configured: false,
            collecting: false,
            next_run_at: 0,
            snapshot: {
              ...SNAPSHOT,
              accounts: [
                { ...SNAPSHOT.accounts[0], devin_email: 'Devin@example.com' },
              ],
            },
            account_cards: {
              'devin@example.com': {
                devin_card: 'Team A',
                chatgpt_card: chatCard,
              },
            },
          },
        },
      })
      renderMonitor()
      const trigger = await screen.findByRole('button', {
        name: 'Subscription dates · busy@example.com',
      })
      await user.hover(trigger)
      const popover = await screen.findByRole('dialog', {
        name: 'Subscription dates',
      })
      const info = within(popover)
      expect(info.getByText('busy@example.com')).toBeVisible()
      expect(info.getByText('Devin@example.com')).toBeVisible()
      expect(info.getByText('ChatGPT cycle renews')).toBeVisible()
      expect(info.getByText('Devin plan ends')).toBeVisible()
      expect(info.getAllByText('Team A')).toHaveLength(1)
      if (chatCard === 'Team B') expect(info.getByText('Team B')).toBeVisible()
      await user.unhover(trigger)
    }
  )

  it('weights the displayed weekly percentages by plan tier and shows the nearest future reset on hover', async () => {
    const user = userEvent.setup()
    const now = SNAPSHOT.collected_at
    const nextReset = now + 8_220
    vi.spyOn(Date, 'now').mockReturnValue(now * 1000)
    const account = SNAPSHOT.accounts[0]
    serveState({
      ...SNAPSHOT,
      accounts: [
        {
          ...account,
          email: 'ahead@example.com',
          plan_type: 'prolite',
          used_percent: 24,
          reset_at: now + 86_400,
        },
        {
          ...account,
          email: 'soonest@example.com',
          plan_type: 'pro',
          used_percent: 59,
          reset_at: nextReset,
        },
        {
          ...account,
          email: 'spent@example.com',
          plan_type: 'promax',
          used_percent: 107,
          reset_at: now - 1,
        },
        {
          ...account,
          email: 'unknown@example.com',
          used_percent: null,
          reset_at: null,
        },
      ],
    })
    renderMonitor()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    const summary = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(summary.getByRole('progressbar')).toHaveAttribute(
      'aria-valuenow',
      '19.75'
    )
    const countdown = summary.getByText(
      /2 hours 17 minutes, soonest@example\.com/
    )
    expect(countdown).toHaveAttribute(
      'datetime',
      new Date(nextReset * 1000).toISOString()
    )
  })

  it('leaves the weighted weekly average unknown when a reading has no known tier', async () => {
    const user = userEvent.setup()
    const account = SNAPSHOT.accounts[0]
    serveState({
      ...SNAPSHOT,
      accounts: [
        { ...account, email: 'known@example.com', used_percent: 20 },
        {
          ...account,
          email: 'unreadable@example.com',
          plan_type: '',
          used_percent: 60,
        },
      ],
    })
    renderMonitor()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.hover(trigger)
    const summary = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(summary.getByText('Quota unknown')).toBeVisible()
    expect(summary.queryByRole('progressbar')).toBeNull()
  })

  it('opens the weekly summary from the keyboard and leaves missing quota unknown', async () => {
    const user = userEvent.setup()
    serveState({ ...SNAPSHOT, accounts: [] })
    renderMonitor()

    const trigger = await screen.findByRole('button', {
      name: 'Overall weekly allowance',
    })
    await user.tab()
    expect(trigger).toHaveFocus()
    const summary = within(
      await screen.findByRole('dialog', { name: 'Overall weekly allowance' })
    )
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(summary.getByText('Quota unknown')).toBeVisible()
    expect(summary.queryByRole('progressbar')).toBeNull()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(trigger).toHaveAttribute('aria-expanded', 'false')
    )
    expect(trigger).toHaveFocus()
  })

  it('interpolates both halves of the CPA scale and separates cumulative counts from the recent rate', async () => {
    const recent = [
      { success: 0, failed: 4 },
      { success: 1, failed: 3 },
      { success: 2, failed: 2 },
      { success: 3, failed: 1 },
      { success: 4, failed: 0 },
    ]
    render(
      <DevinRequestHistory
        email='lamp@example.test'
        history={{ success: 990, failed: 10, as_of: 1_795_000_000, recent }}
      />
    )
    const history = within(
      screen.getByRole('group', { name: 'Request history · lamp@example.test' })
    )
    expect(history.getByText('990')).toBeVisible()
    expect(history.getByTitle('Success rate')).toHaveTextContent('50%')
    const lamps = history.getAllByRole('button')
    expect(lamps).toHaveLength(20)
    for (const [index, color] of [
      'rgb(239, 68, 68)',
      'rgb(245, 136, 45)',
      'rgb(250, 204, 21)',
      'rgb(142, 201, 58)',
      'rgb(34, 197, 94)',
    ].entries()) {
      expect(lamps[index + 15].firstElementChild).toHaveStyle({
        backgroundColor: color,
      })
    }
    expect(lamps[0]).toHaveAccessibleName(/No requests/)
    await userEvent.hover(lamps[16])
    const tip = await screen.findByRole('dialog')
    expect(tip).toHaveTextContent('Success 1')
    expect(tip).toHaveTextContent('Failed 3')
    expect(tip).toHaveTextContent('(25.0%)')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('opens a request window from the keyboard when operation mode is off', async () => {
    const user = userEvent.setup()
    render(
      <DevinRequestHistory
        email='lamp@example.test'
        history={{
          success: 3,
          failed: 1,
          as_of: 1_795_000_000,
          recent: [{ success: 3, failed: 1 }],
        }}
      />
    )
    await user.tab()
    const lamp = screen.getByRole('button', { name: /Success 3 · Failed 1/ })
    expect(lamp).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(await screen.findByRole('dialog')).toHaveTextContent('75.0%')
    expect(lamp).not.toHaveAttribute('title', 'Please turn on operation mode')
    await user.keyboard('{ArrowLeft}')
    expect(await screen.findByRole('dialog')).toHaveTextContent('No requests')
    await user.keyboard('{ArrowRight}')
    expect(lamp).toHaveFocus()
    expect(await screen.findByRole('dialog')).toHaveTextContent('75.0%')
  })

  it('locks account changes on paired and unpaired rows without blocking a manual refresh or offering card use', async () => {
    const user = userEvent.setup()
    const writes: string[] = []
    let successes = 12
    const paired = {
      ...SNAPSHOT.accounts[0],
      reset_key: 'tracked-account',
      auto_reset: true,
      reset_offer: {
        id: '996feb4e-ffe7-5bc3-817b-88bd8ac1c081',
        expires_at: '2026-12-01T04:03:00Z',
      },
    }
    const emails = [paired.email, 'orphan@example.com']
    api.defaults.adapter = async (config) => {
      let data: unknown
      if (config.method !== 'get') {
        writes.push(config.url ?? '')
        successes++
        data = null
      } else if (config.url?.endsWith('/accounts/devin')) {
        data = Object.fromEntries(
          emails.map((email) => [
            email,
            {
              email,
              disabled: false,
              devin_routing: { priority: 2, weight: 1 },
              requests: {
                success: successes,
                failed: 0,
                as_of: 1_795_000_000,
                recent: [],
              },
            },
          ])
        )
      } else if (config.url?.endsWith('/accounts')) {
        data = []
      } else {
        data = {
          configured: true,
          collecting: false,
          next_run_at: 0,
          snapshot: { ...SNAPSHOT, accounts: [paired] },
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    renderMonitor()
    const mode = await screen.findByRole('switch', { name: 'Operation mode' })
    expect(mode).not.toBeChecked()
    for (const email of emails) {
      const status = await screen.findByRole('switch', {
        name: `Disable ${email}`,
      })
      const priority = screen.getByRole('button', {
        name: `Priority · ${email}: 2`,
      })
      const weight = screen.getByRole('group', { name: `Weight · ${email}` })
      expect(status).toBeDisabled()
      expect(priority).toBeDisabled()
      expect(
        within(weight).getByRole('button', { name: 'Increment' })
      ).toBeDisabled()
      await user.click(status)
      await user.click(priority)
      expect(screen.queryByRole('textbox')).toBeNull()
    }
    const policy = screen.getByRole('radio', {
      name: `Disable when quota runs out · ${paired.email}`,
    })
    const resume = screen.getByRole('checkbox', {
      name: /Enable after quota resets · busy@example/,
    })
    expect(policy).toBeDisabled()
    expect(resume).toHaveAttribute('aria-disabled', 'true')
    const offer = screen.getByRole('button', { name: 'Confirm card use' })
    expect(offer).toBeDisabled()
    await user.click(policy)
    await user.click(resume)
    await user.click(offer)
    const locked = screen.getByRole('group', {
      name: `Devin · ${paired.email}`,
    })
    expect(locked).toHaveAccessibleDescription('Please turn on operation mode')
    locked.focus()
    await user.keyboard('{Enter} ')
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(writes).toEqual([])
    await user.click(
      screen.getByRole('button', { name: `Refresh ${paired.email}` })
    )
    const history = within(
      screen.getByRole('group', { name: `Request history · ${paired.email}` })
    )
    expect(await history.findByText('13')).toBeVisible()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(writes).toEqual(['/api/devin-monitor/accounts/refresh'])
    await user.click(
      screen.getByRole('button', {
        name: `Subscription channel for ${emails[1]}`,
      })
    )
    expect(await screen.findByRole('dialog')).toBeVisible()
    await user.keyboard('{Escape}')
    await user.click(mode)
    expect(policy).toBeEnabled()
    expect(offer).toBeEnabled()
    await user.click(mode)
    expect(policy).toBeDisabled()
    expect(offer).toBeDisabled()
  })

  it('reads request history on entry and at the four-minute CPA interval without collecting quota', async () => {
    const reads: string[] = []
    vi.useFakeTimers()
    try {
      api.defaults.adapter = async (config) => {
        reads.push(`${config.method ?? ''} ${config.url}`)
        const data = config.url?.endsWith('/accounts/devin')
          ? {}
          : {
              snapshot: SNAPSHOT,
              collecting: false,
              configured: true,
              next_run_at: 0,
            }
        return {
          config,
          data: { success: true, data },
          headers: {},
          status: 200,
          statusText: 'OK',
        }
      }
      renderMonitor()
      const historyReads = () =>
        reads.filter((r) => r === 'get /api/devin-monitor/accounts/devin')
          .length
      const advance = (ms: number) =>
        act(async () => {
          await vi.advanceTimersByTimeAsync(ms)
        })
      await advance(10)
      expect(historyReads()).toBe(1)
      await advance(239_000)
      expect(historyReads()).toBe(1)
      await advance(1_100)
      expect(historyReads()).toBe(2)
      expect(reads.some((r) => r.startsWith('post '))).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('saves a fractional warning threshold together with the collection interval', async () => {
    let settings = { interval_minutes: 60, card_warning_days: 3.5 }
    api.defaults.adapter = async (config) => {
      let data: unknown = {
        snapshot: null,
        collecting: false,
        next_run_at: 0,
        configured: false,
      }
      if (config.url?.endsWith('/config')) {
        if (config.method === 'put') settings = JSON.parse(config.data)
        data = settings
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    const client = new QueryClient()
    render(
      <QueryClientProvider client={client}>
        <DeviMonPage sort={DEFAULT_DEVIN_SORT} onSortChange={() => {}} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'Global settings' })
    )
    const threshold = await screen.findByRole('spinbutton', {
      name: 'Reset card warning threshold (days)',
    })
    expect(threshold).toHaveValue(3.5)
    await user.clear(threshold)
    await user.type(threshold, '2.25')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() =>
      expect(settings).toEqual({
        interval_minutes: 60,
        card_warning_days: 2.25,
      })
    )
  })

  it.each([
    { secondsUntilReset: 302_399, duration: '3d 11h' },
    { secondsUntilReset: 1_800, duration: 'less than 1 hour' },
    { secondsUntilReset: 302_400, duration: null },
    { warningDays: 2.25, secondsUntilReset: 194_399, duration: '2d 5h' },
    { warningDays: 2.25, secondsUntilReset: 194_400, duration: null },
    { warningDays: 0, secondsUntilReset: 1_800, duration: null },
  ])(
    'applies the confirmation threshold with $secondsUntilReset seconds left',
    async ({ warningDays, secondsUntilReset, duration }) => {
      const now = 1_795_000_000
      vi.spyOn(Date, 'now').mockReturnValue(now * 1000)
      const updates: unknown[] = []
      let action = 'disable'
      api.defaults.adapter = async (config) => {
        if (config.method === 'put') {
          const policy = JSON.parse(config.data)
          updates.push(policy)
          action = policy.exhaustion_action
        }
        return {
          config,
          data: {
            success: true,
            data: {
              snapshot: {
                ...SNAPSHOT,
                accounts: [
                  {
                    ...SNAPSHOT.accounts[0],
                    reset_at: now + secondsUntilReset,
                    reset_key: 'tracked-account',
                    exhaustion_action: action,
                  },
                ],
              },
              collecting: false,
              next_run_at: now + 600,
              configured: true,
              card_warning_days: warningDays,
            },
          },
          headers: {},
          status: 200,
          statusText: 'OK',
        }
      }
      renderMonitor()
      const user = userEvent.setup()
      await user.click(
        await screen.findByRole('switch', { name: 'Operation mode' })
      )
      const disable = await screen.findByRole('radio', {
        name: 'Disable when quota runs out · busy@example.com',
      })
      const useCard = screen.getByRole('radio', {
        name: 'Auto reset when quota runs out · busy@example.com',
      })
      await user.click(useCard)
      if (duration !== null) {
        const dialog = await screen.findByRole('alertdialog')
        expect(dialog).toHaveTextContent(duration)
        expect(disable).toBeChecked()
        expect(updates).toEqual([])

        await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
        await waitFor(() => expect(dialog).not.toBeInTheDocument())
        expect(disable).toBeChecked()
        expect(updates).toEqual([])

        await user.click(useCard)
        await user.click(
          within(await screen.findByRole('alertdialog')).getByRole('button', {
            name: 'Confirm',
          })
        )
      }
      await waitFor(() => expect(useCard).toBeChecked())
      expect(screen.queryByRole('alertdialog')).toBeNull()
      expect(updates).toEqual([
        {
          email: 'busy@example.com',
          reset_key: 'tracked-account',
          exhaustion_action: 'use_card',
          quota_was_available: true,
        },
      ])
    }
  )

  it.each([
    {
      previous: 'disable',
      disabled: true,
      outcome: /disabled the Devin account/,
    },
    {
      previous: 'silent',
      disabled: false,
      outcome: /kept the account unchanged/,
    },
  ])(
    'shows live exhaustion and the previous $previous outcome while refreshing the list',
    async ({ previous, disabled, outcome }) => {
      const now = SNAPSHOT.collected_at
      vi.spyOn(Date, 'now').mockReturnValue(now * 1_000)
      const before = {
        ...SNAPSHOT.accounts[0],
        used_percent: 89,
        reset_at: now + 6 * 86_400,
        reset_key: 'tracked-account',
        devin_disabled: false,
        exhaustion_action: previous,
      }
      const after = {
        ...before,
        used_percent: 100,
        devin_disabled: disabled,
        exhaustion_action: 'use_card',
        waiting_for_quota_reset: true,
        observed_at_us: now * 1_000_000 + 1,
      }
      let saved = false
      let finishRefresh = () => {}
      const refresh = new Promise<void>((resolve) => {
        finishRefresh = resolve
      })
      api.defaults.adapter = async (config) => {
        let data: unknown = {}
        if (config.method === 'put') {
          expect(JSON.parse(config.data)).toMatchObject({
            quota_was_available: true,
          })
          saved = true
          data = { account: after, previous_action: previous }
        } else if (!config.url?.endsWith('/accounts/devin')) {
          if (saved) await refresh
          data = {
            configured: true,
            collecting: false,
            next_run_at: now + 600,
            snapshot: { ...SNAPSHOT, accounts: [saved ? after : before] },
          }
        }
        return {
          config,
          data: { success: true, data },
          headers: {},
          status: 200,
          statusText: 'OK',
        }
      }
      renderMonitor()
      render(<Toaster />)
      const user = userEvent.setup()
      try {
        expect(await screen.findByText('11% remaining')).toBeVisible()
        await user.click(screen.getByRole('switch', { name: 'Operation mode' }))
        const option = screen.getByRole('radio', {
          name: 'Auto reset when quota runs out · busy@example.com',
        })
        await user.click(option)
        expect(await screen.findByText('Window quota exhausted')).toBeVisible()
        expect(option).toBeChecked()
        expect(
          screen.getByRole('img', {
            name: 'Waiting for quota reset · busy@example.com',
          })
        ).toBeVisible()
        const notice = screen.getByRole('region', { name: /Notifications/ })
        expect(within(notice).getByText(outcome)).toBeVisible()
        expect(screen.queryByRole('alertdialog')).toBeNull()
      } finally {
        finishRefresh()
      }
    }
  )

  it('saves the exhausted account as waiting and shows the hint with operation mode off', async () => {
    const now = 1_795_000_000
    vi.spyOn(Date, 'now').mockReturnValue(now * 1000)
    let waiting = false
    api.defaults.adapter = async (config) => {
      if (config.method === 'put') waiting = true
      return {
        config,
        data: {
          success: true,
          data:
            config.method === 'put'
              ? null
              : {
                  snapshot: {
                    ...SNAPSHOT,
                    accounts: [
                      {
                        ...SNAPSHOT.accounts[0],
                        used_percent: 100,
                        reset_at: now + 86_400,
                        reset_key: 'tracked-account',
                        exhaustion_action: waiting ? 'use_card' : 'disable',
                        waiting_for_quota_reset: waiting,
                        reset_offer: {
                          id: '996feb4e-ffe7-5bc3-817b-88bd8ac1c081',
                          expires_at: '2026-12-01T04:03:00Z',
                        },
                      },
                    ],
                  },
                  collecting: false,
                  next_run_at: now + 600,
                  configured: true,
                },
        },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    renderMonitor()
    const user = userEvent.setup()
    const operationMode = await screen.findByRole('switch', {
      name: 'Operation mode',
    })
    await user.click(operationMode)
    const useCard = await screen.findByRole('radio', {
      name: 'Auto reset when quota runs out · busy@example.com',
    })
    await user.click(useCard)
    await waitFor(() => expect(useCard).toBeChecked())
    const hint = await screen.findByRole('img', {
      name: 'Waiting for quota reset · busy@example.com',
    })
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Confirm card use' })
    ).toBeNull()

    vi.restoreAllMocks()
    await user.click(operationMode)
    await user.hover(hint)
    const hintText = { name: /when the next cycle runs out/ }
    const tooltip = await screen.findByRole('tooltip', hintText)
    expect(tooltip).toBeVisible()
    await user.unhover(hint)
    await waitFor(() => expect(tooltip).not.toBeInTheDocument())
    await user.tab()
    act(() => hint.focus())
    expect(hint).toHaveFocus()
    expect(await screen.findByRole('tooltip', hintText)).toBeVisible()
  })

  it('removes the waiting marker on a successful switch to Silent before the list refreshes', async () => {
    let finishRefresh = () => {}
    const refresh = new Promise<void>((resolve) => {
      finishRefresh = resolve
    })
    let policySaved = false
    api.defaults.adapter = async (config) => {
      let data: unknown
      if (config.method === 'put') {
        policySaved = true
        data = null
      } else if (config.url?.endsWith('/accounts/devin')) {
        data = {}
      } else {
        if (policySaved) await refresh
        data = {
          configured: true,
          collecting: false,
          next_run_at: 0,
          snapshot: {
            ...SNAPSHOT,
            accounts: [
              {
                ...SNAPSHOT.accounts[0],
                reset_key: 'tracked-account',
                exhaustion_action: policySaved ? 'silent' : 'use_card',
                waiting_for_quota_reset: true,
              },
            ],
          },
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }
    renderMonitor()
    const user = userEvent.setup()
    try {
      const name = 'Waiting for quota reset · busy@example.com'
      expect(await screen.findByRole('img', { name })).toBeVisible()
      await user.click(screen.getByRole('switch', { name: 'Operation mode' }))
      await user.click(
        screen.getByRole('radio', {
          name: 'Silent: take no action when quota runs out · busy@example.com',
        })
      )
      await waitFor(() =>
        expect(screen.queryByRole('img', { name })).not.toBeInTheDocument()
      )
    } finally {
      finishRefresh()
    }
  })

  it('only offers a card in card mode and dismisses an open confirmation when the account goes silent', async () => {
    const now = 1_795_000_000
    vi.spyOn(Date, 'now').mockReturnValue(now * 1000)
    const mutations: [string | undefined, unknown][] = []
    let action = 'disable'
    let refreshed = false
    api.defaults.adapter = (async (config) => {
      let data: unknown = null
      if (config.method === 'put') {
        mutations.push([config.url, JSON.parse(config.data)])
        action = JSON.parse(config.data).exhaustion_action
      } else if (config.method === 'post') {
        mutations.push([config.url, JSON.parse(config.data)])
        refreshed = true
      } else {
        data = {
          snapshot: {
            ...SNAPSHOT,
            accounts: SNAPSHOT.accounts.map((row, index) => ({
              ...row,
              reset_at: now + 604_800,
              reset_key: `tracked-${index}`,
              exhaustion_action: index === 0 ? action : 'disable',
              used_percent: index === 0 && refreshed ? 100 : row.used_percent,
              reset_offer:
                index === 0 && refreshed
                  ? {
                      id: '2d96f420-fd03-53e9-8e77-0bfe30c83ace',
                      expires_at: '2026-12-01T04:03:00Z',
                    }
                  : undefined,
            })),
          },
          collecting: false,
          next_run_at: 1_795_010_000,
          configured: true,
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
    const { client } = renderMonitor()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('switch', { name: 'Operation mode' })
    )
    const busy = await screen.findByRole('radio', {
      name: 'Auto reset when quota runs out · busy@example.com',
    })
    const fresh = screen.getByRole('radio', {
      name: 'Auto reset when quota runs out · fresh@example.com',
    })
    expect(busy).not.toBeChecked()
    expect(fresh).not.toBeChecked()
    await user.click(busy)
    await waitFor(() => expect(busy).toBeChecked())
    expect(fresh).not.toBeChecked()
    await user.click(
      screen.getByRole('button', { name: 'Refresh busy@example.com' })
    )
    const dialog = await screen.findByRole('alertdialog', {
      name: 'Use one reset card?',
    })
    expect(within(dialog).getByText(/busy@example.com/)).toBeVisible()
    // A second tab saves Silent while this tab still has the card offer open.
    action = 'silent'
    await act(() => client.invalidateQueries({ queryKey: deviMonQueryKey }))
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    const silent = screen.getByRole('radio', {
      name: /Silent: take no action when quota runs out · busy@example/,
    })
    expect(silent).toBeChecked()
    expect(
      screen.queryByRole('button', { name: 'Confirm card use' })
    ).toBeNull()
    // This server deliberately keeps returning the old offer on refresh.
    const refresh = screen.getByRole('button', {
      name: 'Refresh busy@example.com',
    })
    await user.click(refresh)
    await waitFor(() => expect(refresh).toBeEnabled())
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(mutations).toEqual([
      [
        '/api/devin-monitor/accounts/auto-reset',
        {
          email: 'busy@example.com',
          reset_key: 'tracked-0',
          exhaustion_action: 'use_card',
          quota_was_available: true,
        },
      ],
      ['/api/devin-monitor/accounts/refresh', { email: 'busy@example.com' }],
      ['/api/devin-monitor/accounts/refresh', { email: 'busy@example.com' }],
    ])
    await user.click(busy)
    await waitFor(() => expect(busy).toBeChecked())
    await user.click(silent)
    await waitFor(() => expect(silent).toBeChecked())
    expect(mutations.at(-1)?.[1]).toEqual({
      email: 'busy@example.com',
      reset_key: 'tracked-0',
      exhaustion_action: 'silent',
    })
    expect(
      screen.getByRole('checkbox', {
        name: /Enable after quota resets · busy@example/,
      })
    ).toBeChecked()
    expect(
      screen.queryByRole('button', { name: 'Confirm card use' })
    ).toBeNull()
  })

  it('shows the post-reset reading returned by the mocked confirmation even if polling fails', async () => {
    const offer = {
      id: '996feb4e-ffe7-5bc3-817b-88bd8ac1c081',
      expires_at: '2026-12-01T04:03:00Z',
    }
    const exhausted = {
      ...SNAPSHOT.accounts[0],
      observed_at_us: 1_795_000_000_000_001,
      used_percent: 100,
      reset_key: 'tracked-account',
      auto_reset: true,
      reset_offer: offer,
    }
    let responseSent = false
    const changes: unknown[] = []
    api.defaults.adapter = (async (config) => {
      let data: unknown = {
        snapshot: { ...SNAPSHOT, accounts: [exhausted] },
        collecting: false,
        next_run_at: 1_795_010_000,
        configured: true,
      }
      const success = !responseSent
      if (config.method === 'post') {
        changes.push([config.url, JSON.parse(config.data)])
        responseSent = true
        data = {
          ...exhausted,
          used_percent: 21,
          observed_at_us: 1_795_000_000_000_002,
          reset_offer: null,
          reset_outcome: 'applied',
          cards: [],
        }
      }
      return {
        config,
        data: { success, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) satisfies AxiosAdapter

    renderMonitor()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('switch', { name: 'Operation mode' })
    )
    const ready = await screen.findByRole('button', {
      name: 'Confirm card use',
    })
    await user.click(ready)
    const dialog = await screen.findByRole('alertdialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Use reset card' })
    )
    expect(await screen.findByText('79% remaining')).toBeVisible()
    expect(screen.getByText('Reset card used. Usage updated.')).toBeVisible()
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(
      screen.getByRole('button', { name: 'Refresh busy@example.com' })
    ).toHaveFocus()
    expect(changes).toEqual([
      [
        '/api/devin-monitor/accounts/reset',
        { email: 'busy@example.com', offer_id: offer.id },
      ],
    ])
  })

  it('refreshes only via the selected account button and reads the updated row without a full collection', async () => {
    const posts: unknown[] = []
    const prior = {
      daily_remaining: 91,
      weekly_remaining: 73,
      observed_at_ms: 1_795_000_000_000,
    }
    const freshDevin = {
      ...prior,
      daily_remaining: 0,
      weekly_remaining: 42,
      daily_reset_at: 1,
      weekly_reset_at: Math.floor(Date.now() / 1000) + 4200,
      plan_ends_at: Date.parse('2026-12-29T00:30:00Z') / 1000,
      observed_at_ms: prior.observed_at_ms + 1000,
    }
    let release = () => {}
    const hold = new Promise<void>((done) => {
      release = done
    })
    let updated = false
    api.defaults.adapter = (async (config) => {
      let data: unknown = null
      if (config.method === 'post') {
        posts.push([config.url, JSON.parse(config.data)])
        await hold
        updated = true
      } else if (config.url?.endsWith('/accounts/devin')) {
        data = {
          'busy@example.com': {
            email: 'busy@example.com',
            disabled: false,
            devin_quota: prior,
          },
        }
      } else {
        const snapshot = {
          ...SNAPSHOT,
          accounts: SNAPSHOT.accounts.map((row, i) =>
            i === 0 && updated
              ? {
                  ...row,
                  used_percent: 40,
                  reset_at: freshDevin.weekly_reset_at,
                  renew_at: '2026-12-29T00:30:00.000Z',
                  devin_quota: freshDevin,
                }
              : row
          ),
        }
        data = {
          snapshot,
          collecting: false,
          next_run_at: 1_795_010_000,
          configured: true,
        }
      }
      return {
        config,
        data: { success: true, data },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter
    renderMonitor()
    const user = userEvent.setup()
    const heading = await screen.findByRole('heading', {
      name: 'busy@example.com',
    })
    const refresh = screen.getByRole('button', {
      name: 'Refresh busy@example.com',
    })
    await user.click(heading)
    expect(posts).toEqual([])
    await user.click(refresh)
    expect(refresh).toBeDisabled()
    expect(await screen.findByText('1% remaining')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Refresh fresh@example.com' })
    ).toBeEnabled()
    expect(posts).toEqual([
      ['/api/devin-monitor/accounts/refresh', { email: 'busy@example.com' }],
    ])
    release()
    expect(await screen.findByText('60% remaining')).toBeVisible()
    expect(screen.getByText('96% remaining')).toBeVisible()
    await waitFor(() => expect(refresh).toBeEnabled())
    await user.hover(
      screen.getByRole('button', { name: 'Devin quota · busy@example.com' })
    )
    const panel = await screen.findByRole('dialog', { name: 'Devin quota' })
    const daily = within(panel).getByRole('progressbar', {
      name: /Daily allowance$/,
    })
    expect(daily).toHaveAttribute('aria-valuenow', '0')
    expect(daily).toHaveAttribute('aria-valuetext', 'Window quota exhausted')
    expect(within(panel).getByText('Reset due')).toBeVisible()
    const weekly = within(panel).getByRole('progressbar', {
      name: /Weekly allowance$/,
    })
    expect(weekly).toHaveAttribute('aria-valuenow', '42')
    expect(weekly).toHaveAttribute('aria-valuetext', '42% remaining')
    const row = heading.closest('li')
    if (!row) throw new Error('Missing paired account row')
    const outsideReset = within(row).getByText(/^Resets in /)
    const insideReset = within(panel).getByText(/^Resets in /)
    expect(insideReset.textContent).toBe(outsideReset.textContent)
    expect(insideReset).toHaveAttribute('title', outsideReset.title)
    const selector = 'time[datetime="2026-12-29T00:30:00.000Z"]'
    const renewal = row.querySelector(selector)
    if (!renewal?.textContent) {
      throw new Error('Missing renewal date in the account row')
    }
    expect(panel.querySelector(selector)).toHaveTextContent(renewal.textContent)
    expect(panel.querySelector(selector)).toHaveAttribute(
      'title',
      renewal.getAttribute('title')
    )
    await user.keyboard('{Escape}')
    await user.click(
      screen.getByRole('button', { name: 'Devin quota · fresh@example.com' })
    )
    const unlinked = await screen.findByRole('dialog', { name: 'Devin quota' })
    expect(within(unlinked).getByText('No Devin account')).toBeVisible()
    expect(within(unlinked).queryByText('42% remaining')).toBeNull()
    expect(posts).toHaveLength(1)
  })

  it('sorts by Devin priority then weight and switches to known reset and renewal times first', async () => {
    const sample = SNAPSHOT.accounts[0]
    const account = (
      email: string,
      priority: number | null,
      weight: number | null,
      reset_at: number | null,
      renew_at: string
    ) => ({
      ...sample,
      email,
      reset_at,
      renew_at,
      devin_routing: { priority, weight },
    })
    serveState({
      ...SNAPSHOT,
      accounts: [
        account('light', 8, 0, 3, '2026-12-02T09:00:00+08:00'),
        account('negative', -1, 99, null, 'invalid'),
        account('default', null, null, 0, ''),
        account('heavy', 8, 5, 7, '2026-12-02T03:00:00Z'),
        {
          ...sample,
          email: 'unknown',
          reset_at: 5,
          renew_at: '2026-12-01T20:00:00-08:00',
        },
      ],
    })
    const user = userEvent.setup()
    renderMonitor()
    const picker = await screen.findByRole('combobox', {
      name: 'Sort subscriptions by',
    })
    const order = () =>
      screen.getAllByRole('heading', { level: 3 }).map((el) => el.textContent)
    expect(order()).toEqual([
      'heavy',
      'light',
      'default',
      'negative',
      'unknown',
    ])
    expect(
      screen.getByRole('switch', { name: 'Operation mode' })
    ).not.toBeChecked()
    expect(picker).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Descending' }))
    expect(order()).toEqual([
      'negative',
      'default',
      'light',
      'heavy',
      'unknown',
    ])
    await user.click(picker)
    await user.click(await screen.findByRole('option', { name: 'Reset time' }))
    expect(order()).toEqual([
      'light',
      'unknown',
      'heavy',
      'default',
      'negative',
    ])
    await user.click(screen.getByRole('button', { name: 'Ascending' }))
    expect(order()).toEqual([
      'heavy',
      'unknown',
      'light',
      'default',
      'negative',
    ])
    await user.click(picker)
    await user.click(
      await screen.findByRole('option', { name: 'Renewal time' })
    )
    expect(order()).toEqual([
      'light',
      'heavy',
      'unknown',
      'default',
      'negative',
    ])
    await user.click(screen.getByRole('button', { name: 'Ascending' }))
    expect(order()).toEqual([
      'unknown',
      'heavy',
      'light',
      'default',
      'negative',
    ])
  })

  it('shows weekly allowance, reset cards and the Devin enable state per account', async () => {
    serveState(SNAPSHOT)
    renderMonitor()

    expect(await screen.findByText('busy@example.com')).toBeInTheDocument()
    expect(screen.getByText('fresh@example.com')).toBeInTheDocument()

    // Remaining allowance follows the Coding Plan rule: the bar is what is left.
    expect(screen.getByText('1% remaining')).toBeInTheDocument()
    expect(screen.getByText('96% remaining')).toBeInTheDocument()

    const fresh = screen.getByText('fresh@example.com').closest('li')
    if (!fresh) throw new Error('Missing Codex account row')
    expect(within(fresh).getByText('×2')).toBeVisible()
    expect(within(fresh).getAllByRole('listitem')).toHaveLength(2)
    const cardExpiry = fresh.querySelector(
      'time[datetime="2026-12-01T04:14:00Z"]'
    )
    expect(cardExpiry).toHaveTextContent(/^12-0[12] \d\d:\d\d$/)
    expect(cardExpiry?.getAttribute('title')).toMatch(/^2026-12-0[12] /)

    expect(screen.getByText('Devin disabled')).toBeInTheDocument()
    expect(screen.getByText('No Devin account')).toBeInTheDocument()
  })

  it('labels each account with its subscription tier and never guesses an unreadable one', async () => {
    const plans = ['prolite', 'pro', 'promax', '', 'team']
    serveState({
      ...SNAPSHOT,
      accounts: plans.map((plan_type, index) => ({
        ...SNAPSHOT.accounts[1],
        email: `tier${index}@example.com`,
        plan_type,
      })),
    })
    renderMonitor()

    const labels = ['Pro 100', 'Pro 200', 'Pro 500', 'Unknown', 'team']
    for (const [index, label] of labels.entries()) {
      const row = (await screen.findByText(`tier${index}@example.com`)).closest(
        'li'
      )
      if (!row) throw new Error('Missing Codex account row')
      expect(within(row).getByText(label)).toBeVisible()
    }
  })

  it('shows at most two cards inline and reveals the rest for the chosen account', async () => {
    const account = SNAPSHOT.accounts[0]
    const first = '2026-12-01T04:03:00Z',
      second = '2026-12-02T04:03:00Z',
      third = '2026-12-03T04:03:00Z'
    serveState({
      ...SNAPSHOT,
      accounts: [
        {
          ...account,
          cards: [first, second, third, third].map((expires_at) => ({
            expires_at,
          })),
        },
        SNAPSHOT.accounts[1],
      ],
    })
    renderMonitor()
    const more = await screen.findByRole('button', {
      name: 'Reset cards · More (2) · busy@example.com',
    })
    const row = more.closest('li')
    if (!row) throw new Error('Missing Devin account row')
    expect(within(row).getByText('×4')).toBeVisible()
    expect(row.querySelector(`time[datetime="${first}"]`)).toBeVisible()
    expect(row.querySelector(`time[datetime="${second}"]`)).toBeVisible()
    expect(row.querySelector(`time[datetime="${third}"]`)).toBeNull()
    expect(
      screen.queryByRole('button', {
        name: /Reset cards · More.*fresh@example/,
      })
    ).toBeNull()
    more.focus()
    const user = userEvent.setup()
    await user.keyboard('{Enter}')
    expect(screen.queryByRole('dialog')).toBeNull()
    await user.click(screen.getByRole('switch', { name: 'Operation mode' }))
    more.focus()
    await user.keyboard('{Enter}')
    const popup = await screen.findByRole('dialog')
    expect(popup.querySelector(`time[datetime="${third}"]`)).toBeVisible()
    expect(within(popup).getByRole('listitem')).toHaveTextContent('×2')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  // The enable/disable switch is a Devin-side toggle: it must be offered on the
  // row itself, name the account it flips and show the state it just wrote.
  it('flips the per-account Devin switch and keeps the new state on screen', async () => {
    const calls: { method?: string; url?: string; body?: unknown }[] = []
    // The server reflects the write, so a refetch must not resurrect the state
    // the account had when the last collection ran.
    let devinDisabled: boolean | null = false
    api.defaults.adapter = (async (config) => {
      if (config.method === 'get') {
        return {
          config,
          data: {
            success: true,
            data: {
              snapshot: {
                ...SNAPSHOT,
                accounts: [
                  { ...SNAPSHOT.accounts[0], devin_disabled: devinDisabled },
                  SNAPSHOT.accounts[1],
                ],
              },
              collecting: false,
              next_run_at: 1_795_010_000,
              configured: true,
            },
          },
          headers: {},
          status: 200,
          statusText: 'OK',
        }
      }
      devinDisabled = JSON.parse(config.data).disabled
      calls.push({
        method: config.method,
        url: config.url,
        body: config.data ? JSON.parse(config.data) : undefined,
      })
      return {
        config,
        data: { success: true, data: null },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter

    renderMonitor()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('switch', { name: 'Operation mode' })
    )
    const toggle = await screen.findByRole('switch', {
      name: 'Disable busy@example.com',
    })
    expect(toggle).toHaveAttribute('aria-checked', 'true')

    await user.click(toggle)

    // The switch must show the flipped state instead of snapping back to the
    // last collection, which is what made the old button look dead.
    await waitFor(() => expect(toggle).toHaveAttribute('aria-checked', 'false'))
    // Only the Devin credential is touched: flipping it must not probe the
    // Codex side, which is what an account refresh would do.
    await waitFor(() =>
      expect(calls).toEqual([
        {
          method: 'put',
          url: '/api/devin-monitor/accounts/devin-status',
          body: { email: 'busy@example.com', disabled: true },
        },
      ])
    )
  })

  it('shows effective Devin routing numbers without a default label and preserves an explicit zero', async () => {
    serveState({
      ...SNAPSHOT,
      accounts: [
        { ...SNAPSHOT.accounts[0], devin_routing: { priority: -4, weight: 0 } },
        SNAPSHOT.accounts[1],
        { ...SNAPSHOT.accounts[0], email: 'legacy@example.com' },
      ],
      unpaired_devin: [
        {
          email: 'orphan@example.com',
          disabled: false,
          devin_routing: { priority: null, weight: 25 },
        },
        {
          email: 'defaults@example.com',
          disabled: true,
          devin_routing: { priority: 0, weight: null },
        },
      ],
    })
    renderMonitor()
    const rowFor = async (email: string) => {
      const row = (await screen.findByText(email)).closest('li')
      if (!row) throw new Error('Missing account row')
      return row
    }
    const busy = within(await rowFor('busy@example.com'))
    expect(
      busy.getByRole('button', { name: 'Priority · busy@example.com: -4' })
    ).toBeVisible()
    expect(
      busy.getByRole('button', { name: 'Weight · busy@example.com: 0' })
    ).toBeVisible()
    const orphan = within(await rowFor('orphan@example.com'))
    expect(
      orphan.getByRole('button', { name: 'Priority · orphan@example.com: 0' })
    ).toBeVisible()
    expect(
      orphan.getByRole('button', { name: 'Weight · orphan@example.com: 25' })
    ).toBeVisible()
    const defaults = within(await rowFor('defaults@example.com'))
    expect(
      defaults.getByRole('button', {
        name: 'Priority · defaults@example.com: 0',
      })
    ).toBeVisible()
    expect(
      defaults.getByRole('button', { name: 'Weight · defaults@example.com: 1' })
    ).toBeVisible()
    expect(screen.queryByText('Default')).not.toBeInTheDocument()
    expect(await rowFor('legacy@example.com')).toHaveTextContent(
      'Priority / Weight: Not fetched yet'
    )
    expect(await rowFor('fresh@example.com')).not.toHaveTextContent(
      /Priority|Weight/
    )
  })

  it('marks a renewal read from the sign-in snapshot instead of the live endpoint', async () => {
    serveState(SNAPSHOT)
    renderMonitor()

    expect(await screen.findByText(/\(sign-in snapshot\)/)).toBeInTheDocument()
  })

  it('lists Devin accounts that have no Codex twin', async () => {
    serveState(SNAPSHOT)
    renderMonitor()

    expect(
      await screen.findByText('Devin accounts without a Codex twin')
    ).toBeInTheDocument()
    expect(screen.getByText('orphan@example.com')).toBeInTheDocument()
  })

  it('surfaces collection errors instead of hiding them', async () => {
    serveState({ ...SNAPSHOT, accounts: [], errors: ['cpa-pro-2: HTTP 500'] })
    renderMonitor()

    expect(await screen.findByText('cpa-pro-2: HTTP 500')).toBeInTheDocument()
  })

  it('asks for the management key when the gateway is not configured', async () => {
    api.defaults.adapter = (async (config) => ({
      config,
      data: {
        success: true,
        data: {
          snapshot: null,
          collecting: false,
          next_run_at: 0,
          configured: false,
        },
      },
      headers: {},
      status: 200,
      statusText: 'OK',
    })) as AxiosAdapter
    renderMonitor()

    expect(
      await screen.findByText(
        'Set CPA_MANAGEMENT_KEY on the gateway before collecting.'
      )
    ).toBeInTheDocument()
  })

  it('queues one full collection only after confirmation and keeps the previous inventory visible', async () => {
    let posted = 0
    let complete = false
    api.defaults.adapter = (async (config) => {
      if (config.method === 'post') posted++
      const busy = posted > 0 && !complete
      return {
        config,
        data: {
          success: true,
          data: {
            snapshot: complete
              ? { ...SNAPSHOT, accounts: [SNAPSHOT.accounts[1]] }
              : SNAPSHOT,
            collecting: busy,
            configured: true,
            next_run_at: busy ? 0 : 1_795_010_000,
            interval_minutes: 180,
          },
        },
        headers: {},
        status: 200,
        statusText: 'OK',
      }
    }) as AxiosAdapter
    renderMonitor()
    const collect = await screen.findByRole('button', { name: 'Collect now' })
    const user = userEvent.setup()
    expect(
      screen.getByRole('switch', { name: 'Operation mode' })
    ).not.toBeChecked()
    expect(collect).toBeEnabled()
    await user.click(collect)
    const dialog = await screen.findByRole('alertdialog', {
      name: 'Collect all accounts?',
    })
    expect(posted).toBe(0)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(collect).toHaveFocus())
    expect(posted).toBe(0)
    await user.click(collect)
    const confirmation = await screen.findByRole('alertdialog', {
      name: 'Collect all accounts?',
    })
    await user.click(
      within(confirmation).getByRole('button', { name: 'Collect now' })
    )
    expect(
      await screen.findByRole('button', { name: 'Collecting...' })
    ).toBeDisabled()
    expect(screen.getByText('busy@example.com')).toBeVisible()
    expect(
      screen.getByText('Determined when this collection finishes')
    ).toBeVisible()
    expect(screen.queryByText('Not scheduled')).toBeNull()
    complete = true
    await waitFor(
      () => expect(screen.queryByText('busy@example.com')).toBeNull(),
      { timeout: 4500 }
    )
    expect(screen.getByText('fresh@example.com')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Collect now' })).toBeEnabled()
    expect(posted).toBe(1)
  })

  it.each([
    ['cpa-pro-2: HTTP 502', 'cpa-pro-2: HTTP 502'],
    ['task lease expired', 'Collection interrupted'],
  ])('keeps the last good accounts and explains %s', async (error, message) => {
    api.defaults.adapter = (async (config) => ({
      config,
      data: {
        success: true,
        data: {
          snapshot: SNAPSHOT,
          collecting: false,
          configured: true,
          next_run_at: 1_795_010_000,
          last_error: error,
        },
      },
      headers: {},
      status: 200,
      statusText: 'OK',
    })) as AxiosAdapter
    renderMonitor()
    expect(
      await screen.findByText(/Showing the last complete collection/)
    ).toHaveTextContent(message)
    expect(screen.getByText('busy@example.com')).toBeVisible()
    expect(screen.queryByText('Not scheduled')).toBeNull()
  })
})
