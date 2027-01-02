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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { useEffect, useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelsQueryKeys } from '../../lib'
import { channelSchema, type Channel, type KeyStatus } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { MultiKeyManageDialog } from '../dialogs/multi-key-manage-dialog'

afterEach(async () => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  window.localStorage.clear()
  await i18next.changeLanguage('en')
})

const multiKeyChannel = {
  id: 7,
  type: 61,
  key: '',
  name: 'Account Live',
  status: 1,
  created_time: 1,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
  channel_info: {
    is_multi_key: true,
    multi_key_size: 2,
    multi_key_polling_index: 0,
    multi_key_mode: 'random',
  },
}

function keyStatusResponse(keys: KeyStatus[]) {
  const enabled = keys.filter((key) => key.status === 1).length
  return {
    data: {
      success: true,
      data: {
        keys,
        total: keys.length,
        page: 1,
        page_size: 10,
        total_pages: 1,
        enabled_count: enabled,
        manual_disabled_count: 0,
        auto_disabled_count: keys.length - enabled,
      },
    },
  }
}

function OpenDialog(props: { channel: Channel; hideSensitive?: boolean }) {
  const { setCurrentRow, setSensitiveVisible } = useChannels()
  useEffect(() => {
    setCurrentRow(props.channel)
    if (props.hideSensitive) setSensitiveVisible(false)
  }, [props.channel, props.hideSensitive, setCurrentRow, setSensitiveVisible])
  return <MultiKeyManageDialog open onOpenChange={() => {}} />
}

test('quick edits save one field at a time and automatic weight shows the effective first pick', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const policy = {
    name: 'Primary',
    priority: 5,
    weight: 10,
    skip_auto_disable: true,
  }
  const item = { index: 0, key_ref: 'ref-one', status: 1, policy }
  const channel = channelSchema.parse({
    ...multiKeyChannel,
    type: 1,
    channel_info: {
      ...multiKeyChannel.channel_info,
      multi_key_mode: 'weighted',
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  const success = { data: { success: true } }
  const result = (enabled: boolean, multiplier = 22) => {
    const response = keyStatusResponse([
      {
        ...item,
        policy: { ...policy },
        renewal_multiplier: enabled ? multiplier : undefined,
      },
      { ...item, index: 1, key_ref: 'ref-two', balance_exhausted: enabled },
    ])
    return {
      data: {
        success: true,
        data: {
          ...response.data.data,
          auto_key_weight: enabled,
          multi_key_mode: 'weighted',
        },
      },
    }
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(result(false))
    .mockResolvedValue(success)
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  const priority = await screen.findByRole('group', { name: 'Priority #1' })
  await user.click(within(priority).getByRole('button', { name: 'Increment' }))
  await user.click(within(priority).getByRole('button', { name: 'Increment' }))
  const weight = screen.getByRole('group', { name: 'Weight #1' })
  await user.click(within(weight).getByRole('button', { name: /Weight #1/ }))
  const input = within(weight).getByRole('textbox')
  await user.clear(input)
  await user.type(input, '35{Enter}')
  const request = {
    action: 'update_key_field',
    channel_id: 7,
    key_index: 0,
    key_ref: 'ref-one',
  }
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/channel/multi_key/manage',
      { ...request, weight: 35 },
      expect.anything()
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    { ...request, priority: 7 },
    expect.anything()
  )
  expect(post).toHaveBeenCalledTimes(3)
  policy.weight = 35
  policy.priority = 7
  post.mockResolvedValueOnce(success).mockResolvedValueOnce(result(true))
  await user.click(screen.getByRole('switch', { name: 'Automatic weight' }))
  expect(await screen.findByText('Effective weight: 770 (22×)')).toBeVisible()
  expect(screen.getByText('Balance exhausted · Routing paused')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    { action: 'update_auto_key_weight', channel_id: 7, auto_key_weight: true },
    expect.anything()
  )
  expect(screen.getByRole('button', { name: 'Weight #1: 35' })).toBeEnabled()
  post.mockResolvedValueOnce(success).mockResolvedValueOnce(result(true, 21))
  const updated = screen.getByRole('group', { name: 'Priority #1' })
  await user.click(within(updated).getByRole('button', { name: 'Increment' }))
  expect(await screen.findByText('Effective weight: 735 (21×)')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Priority #1: 8' })).toBeEnabled()
})

test('Escape cancels an inline change without closing the list and failed saves restore the previous weight', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const item = {
    index: 0,
    key_ref: 'stable',
    status: 1,
    policy: { name: 'A', priority: 5, weight: 10, skip_auto_disable: false },
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(keyStatusResponse([item]))
    .mockResolvedValue({
      data: { success: false, message: 'Operation failed' },
    })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channelSchema.parse(multiKeyChannel)} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  const weight = await screen.findByRole('group', { name: 'Weight #1' })
  await user.click(within(weight).getByRole('button', { name: /Weight #1/ }))
  await user.type(within(weight).getByRole('textbox'), '45{Escape}')
  expect(
    within(weight).getByRole('button', { name: 'Weight #1: 10' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledTimes(1)
  await user.click(within(weight).getByRole('button', { name: 'Increment' }))
  await user.tab()
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  expect(
    await within(weight).findByRole('button', { name: 'Weight #1: 10' })
  ).toBeEnabled()
})

test('editing a key validates weight and saves the name and policy against its original reference', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const policy = {
    name: 'Primary',
    priority: 5,
    weight: 10,
    skip_auto_disable: false,
  }
  const item = { index: 0, key_ref: 'ref-one', status: 1, policy }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(keyStatusResponse([item]))
    .mockResolvedValueOnce({ data: { success: true } })
    .mockResolvedValue(
      keyStatusResponse([
        {
          ...item,
          policy: {
            ...policy,
            name: 'Backup',
            weight: 20,
            skip_auto_disable: true,
          },
        },
      ])
    )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channelSchema.parse(multiKeyChannel)} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  const weight = screen.getByLabelText('Weight')
  await user.clear(weight)
  await user.type(weight, '0')
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  await user.clear(weight)
  await user.type(weight, '20')
  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'Backup')
  await user.click(screen.getByRole('switch'))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(await screen.findByText('Backup')).toBeInTheDocument()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    {
      action: 'update_key_policy',
      channel_id: 7,
      key_index: 0,
      key_ref: 'ref-one',
      policy: {
        name: 'Backup',
        priority: 5,
        weight: 20,
        skip_auto_disable: true,
      },
    },
    expect.anything()
  )
})

test('translates the disabled reasons the server writes and shows upstream text as written', async () => {
  i18next.addResourceBundle('zhCN', 'translation', {
    'Plugin credential needs a new login': '插件凭证需要重新登录',
  })
  await i18next.changeLanguage('zhCN')
  const upstream = 'upstream said {{bad}}'
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        keys: [
          {
            index: 0,
            status: 3,
            disabled_time: 1,
            reason: 'Plugin credential needs a new login',
          },
          { index: 1, status: 3, disabled_time: 1, reason: upstream },
        ],
        total: 2,
        page: 1,
        page_size: 10,
        total_pages: 1,
        enabled_count: 0,
        manual_disabled_count: 0,
        auto_disabled_count: 2,
      },
    },
  })
  const channel = channelSchema.parse(multiKeyChannel)

  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await screen.findByRole('row', { name: /#2/ })
  const rows = screen.getAllByRole('row')
  const firstRow = rows.find((row) => row.textContent?.startsWith('#1'))
  const secondRow = rows.find((row) => row.textContent?.startsWith('#2'))
  if (!firstRow || !secondRow) throw new Error('expected both key rows')
  const firstBadge = within(firstRow).getByText('Auto Disabled')
  const secondBadge = within(secondRow).getByText('Auto Disabled')
  expect(screen.queryByText('插件凭证需要重新登录')).not.toBeInTheDocument()
  expect(screen.queryByText(upstream)).not.toBeInTheDocument()

  const user = userEvent.setup()
  await user.hover(firstBadge)
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    '插件凭证需要重新登录'
  )
  await user.unhover(firstBadge)
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  await user.hover(secondBadge)
  expect(await screen.findByRole('tooltip')).toHaveTextContent(upstream)
})

/** Opens Manage Keys from inside another dialog, as the channel drawer does. */
function ManageKeysInsideDialog(props: { channel: Channel }) {
  const { setCurrentRow } = useChannels()
  const [editOpen, setEditOpen] = useState(true)
  const [manageOpen, setManageOpen] = useState(false)
  useEffect(() => {
    setCurrentRow(props.channel)
  }, [props.channel, setCurrentRow])
  return (
    <Dialog open={editOpen} onOpenChange={setEditOpen} title='Edit Channel'>
      <Button onClick={() => setManageOpen(true)}>Manage Keys</Button>
      <MultiKeyManageDialog open={manageOpen} onOpenChange={setManageOpen} />
    </Dialog>
  )
}

test('after a key is deleted, Escape closes Manage Keys and not the dialog that opened it', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const post = vi.spyOn(api, 'post')
  post
    .mockResolvedValueOnce(
      keyStatusResponse([
        { index: 0, status: 1 },
        { index: 1, status: 1 },
      ])
    )
    .mockResolvedValueOnce({ data: { success: true, message: '' } })
    .mockResolvedValueOnce(keyStatusResponse([{ index: 0, status: 1 }]))
  const queryClient = new QueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const user = userEvent.setup()

  render(
    <QueryClientProvider client={queryClient}>
      <ChannelsProvider>
        <ManageKeysInsideDialog
          channel={channelSchema.parse(multiKeyChannel)}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await user.click(screen.getByRole('button', { name: 'Manage Keys' }))
  const manage = await screen.findByRole('dialog', {
    name: /Multi-Key Management/,
  })
  const row = await within(manage).findByRole('row', { name: /^#2\s/ })
  expect(within(row).queryByRole('button', { name: 'Delete' })).toBeNull()
  await user.click(within(row).getByRole('button', { name: 'Open menu' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  await user.click(await screen.findByRole('button', { name: 'Continue' }))

  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(within(manage).queryByText('#2')).not.toBeInTheDocument()
  expect(post).toHaveBeenNthCalledWith(
    2,
    '/api/channel/multi_key/manage',
    { channel_id: 7, action: 'delete_key', key_index: 1 },
    expect.anything()
  )
  // The credential panel in the edit drawer shows the lines that are left.
  expect(invalidate).toHaveBeenCalledWith({
    queryKey: channelsQueryKeys.pluginCredentials(7),
  })
  await waitFor(() =>
    expect(manage.contains(document.activeElement)).toBe(true)
  )

  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: /Multi-Key Management/ })
    ).not.toBeInTheDocument()
  )
  expect(screen.getByRole('dialog', { name: 'Edit Channel' })).toBeVisible()
})

test('a plugin channel shows each key its own balance', async () => {
  vi.spyOn(api, 'post').mockResolvedValue(
    keyStatusResponse([
      { index: 0, status: 1 },
      { index: 1, status: 1 },
      { index: 2, status: 1 },
    ])
  )
  const channel = channelSchema.parse({
    ...multiKeyChannel,
    channel_info: { ...multiKeyChannel.channel_info, multi_key_size: 3 },
    balance_detail: {
      amount: null,
      currency: 'USD',
      unlimited: false,
      windows: [],
      keys: {
        '0': { amount: 42, currency: 'CNY', unlimited: false, windows: [] },
        '1': {
          amount: null,
          currency: 'USD',
          unlimited: false,
          windows: [{ name: 'Daily', used: 30, limit: 40 }],
          error: 'Key rejected by upstream',
        },
      },
    },
  })

  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  const first = await screen.findByRole('row', { name: /^#1\s/ })
  expect(within(first).getByText('CN¥42')).toBeInTheDocument()
  const second = screen.getByRole('row', { name: /^#2\s/ })
  expect(within(second).getByText('75% used')).toBeInTheDocument()
  expect(within(second).getByText('Daily: 30 / 40')).toBeInTheDocument()
  expect(
    within(second).getByText('Last error: Key rejected by upstream')
  ).toBeInTheDocument()
  const balanceColumn = screen
    .getAllByRole('columnheader')
    .findIndex((header) => header.textContent === 'Balance')
  const third = screen.getByRole('row', { name: /^#3\s/ })
  expect(within(third).getAllByRole('cell')[balanceColumn]).toHaveTextContent(
    /^-$/
  )
})

test('each OpenAI key shows its own response and only a known allowance gets a remaining progress bar', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const observedAt = new Date(2027, 0, 2, 22, 4, 44).getTime()
  const renewAt = Math.floor(Date.now() / 1000) + 2 * 86400 + 3600 + 1800
  const account = {
    channel_id: 7,
    channel_name: 'OpenAI',
    index: 0,
    key_ref: 'linked',
    name: 'Primary',
    disabled: false,
    bound_email: 'test@example.com',
    plan_type: 'pro',
    limit_usd: 100,
    remaining_usd: 70.4,
    spent_usd: 29.6,
    renew_at: renewAt,
    observed_at_ms: observedAt,
  }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [account] },
  })
  vi.spyOn(api, 'post').mockResolvedValue(
    keyStatusResponse([
      {
        index: 0,
        key_ref: 'linked',
        status: 1,
        response_time: 320,
        used_quota: 100,
        policy: {
          name: 'Primary',
          weight: 1,
          priority: 0,
          skip_auto_disable: false,
        },
      },
      {
        index: 1,
        key_ref: 'plain',
        status: 1,
        used_quota: 500000,
        response_time: 0,
      },
    ])
  )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({ ...multiKeyChannel, type: 1 })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const row = await screen.findByRole('row', { name: /Primary/ })
  expect(within(row).getByText('320ms')).toBeVisible()
  expect(within(row).getByText('Used')).toHaveClass('md:hidden')
  expect(within(row).getByText('Response')).toHaveClass('md:hidden')
  const progress = await within(row).findByRole('progressbar')
  expect(progress).toHaveAttribute('aria-valuenow', '70.4')
  expect(progress).toHaveAttribute('aria-valuetext', '70% remaining')
  expect(within(row).getByText('$30/100')).toBeVisible()
  expect(within(row).getByText('Pro 200')).toBeVisible()
  expect(
    within(row).getByText('Resets in 2 days 1 hours')
  ).toBeVisible()
  expect(within(row).queryByText(/minutes/)).toBeNull()
  expect(within(row).getByText(/Updated 01-02 22:04/)).toBeVisible()
  const second = screen.getByRole('row', { name: /^#2/ })
  expect(within(second).getByText('Not tested')).toBeVisible()
  expect(within(second).queryByRole('progressbar')).toBeNull()
  expect(second).not.toHaveTextContent(/remaining/i)
  expect(screen.getByRole('columnheader', { name: 'Used' })).toBeVisible()
})

test('view options hide columns and remember the choice across dialog renders', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  vi.spyOn(api, 'post').mockResolvedValue(
    keyStatusResponse([
      {
        index: 0,
        key_ref: 'view-column',
        status: 1,
        policy: {
          name: 'Primary',
          priority: 0,
          weight: 1,
          skip_auto_disable: false,
        },
      },
    ])
  )
  const channel = channelSchema.parse(multiKeyChannel)
  const renderDialog = () =>
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <OpenDialog channel={channel} />
        </ChannelsProvider>
      </QueryClientProvider>
    )
  const view = renderDialog()
  const dialog = await screen.findByRole('dialog', {
    name: /Multi-Key Management/,
  })
  expect(dialog).toHaveClass('sm:max-w-[calc(100vw-2rem)]')
  expect(await screen.findByRole('row', { name: /Primary/ })).toBeVisible()
  expect(screen.getByRole('columnheader', { name: 'Used' })).toBeVisible()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Used' })
  )
  expect(
    screen.queryByRole('columnheader', { name: 'Used' })
  ).not.toBeInTheDocument()
  expect(
    JSON.parse(
      window.localStorage.getItem('channel-keys:column-visibility') ?? '{}'
    )
  ).toMatchObject({ used: false })

  view.unmount()
  renderDialog()
  expect(await screen.findByRole('row', { name: /Primary/ })).toBeVisible()
  expect(
    screen.queryByRole('columnheader', { name: 'Used' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Used' })
  )
  expect(screen.getByRole('columnheader', { name: 'Used' })).toBeVisible()
})

test.each([
  [1, 'Disable', 'disable_key'],
  [2, 'Enable', 'enable_key'],
])(
  'row toggle %s applies immediately without confirmation',
  async (status, buttonName, action) => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
    const item = {
      index: 0,
      key_ref: 'toggle',
      status,
      policy: {
        name: 'Primary',
        priority: 0,
        weight: 1,
        skip_auto_disable: false,
      },
    }
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce(keyStatusResponse([item]))
      .mockResolvedValueOnce({ data: { success: true } })
      .mockResolvedValue(
        keyStatusResponse([{ ...item, status: status === 1 ? 2 : 1 }])
      )
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <OpenDialog channel={channelSchema.parse(multiKeyChannel)} />
        </ChannelsProvider>
      </QueryClientProvider>
    )
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: buttonName }))
    await waitFor(() =>
      expect(post).toHaveBeenNthCalledWith(
        2,
        '/api/channel/multi_key/manage',
        { action, channel_id: 7, key_ref: 'toggle', key_index: 0 },
        expect.anything()
      )
    )
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  }
)

test('testing a single key sends its current reference and refreshes the response time on that row', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const item = { index: 1, key_ref: 'target', status: 1 }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(keyStatusResponse([item]))
    .mockResolvedValueOnce({
      data: { success: true, data: { response_time: 480 } },
    })
    .mockResolvedValue(keyStatusResponse([item]))
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({ ...multiKeyChannel, type: 1 })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: /Test Connection.*#2/ })
  )
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    { action: 'test_key', channel_id: 7, key_ref: 'target', key_index: 1 },
    expect.anything()
  )
  expect(await screen.findByText('480ms')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  expect(
    await screen.findByRole('menuitem', { name: 'Test Connection' })
  ).toBeVisible()
})

test('adding one key reuses the channel settings and clears credentials after success', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const first = { index: 0, key_ref: 'existing', status: 1 }
  const next = {
    index: 1,
    key_ref: 'new',
    status: 1,
    policy: {
      name: 'Backup',
      priority: 0,
      weight: 1,
      skip_auto_disable: false,
    },
  }
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(keyStatusResponse([first]))
    .mockResolvedValueOnce({ data: { success: true } })
    .mockResolvedValue(keyStatusResponse([first, next]))
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({ ...multiKeyChannel, type: 1 })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Add key' }))
  const modal = await screen.findByRole('dialog', { name: 'Add key' })
  const submit = within(modal).getByRole('button', { name: 'Add' })
  expect(submit).toBeDisabled()
  await user.type(within(modal).getByLabelText('Name'), 'Backup')
  await user.type(within(modal).getByLabelText('API Key'), 'synthetic-key')
  await user.click(submit)
  expect(await screen.findByText('Backup')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    { channel_id: 7, action: 'add_key', name: 'Backup', key: 'synthetic-key' },
    expect.anything()
  )
  await user.click(screen.getByRole('button', { name: 'Add key' }))
  expect(screen.getByLabelText('API Key')).toHaveValue('')
})

test('merged keys keep the original subscription target and show the Coding Plan automatic weight', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const policy = {
    name: 'First',
    priority: 22,
    weight: 0,
    skip_auto_disable: false,
  }
  const first = { index: 0, key_ref: 'one', channel_id: 7, policy, status: 1 }
  const second = {
    ...first,
    index: 1,
    key_ref: 'two',
    channel_id: 83,
    policy: { ...policy, name: 'Second' },
    status: 2,
  }
  const sub = {
    id: 9,
    name: 'First',
    channel_id: 7,
    platform: 'opendesign',
    account: 'account@example.test',
    global_weight: {
      value: 13,
      enabled: true,
      reason: 'automatic',
      supplement: false,
    },
    last_success_at: 1,
    last_attempt_at: 1,
    next_refresh_at: 0,
    error_code: '',
    stale: false,
    quota: {
      windows: [
        {
          key: 'rolling',
          duration_seconds: 18000,
          used_percent: 12.5,
          status: 'ok',
          resets_at: null,
        },
        {
          key: 'weekly',
          duration_seconds: 604800,
          used_percent: 90,
          status: 'ok',
          resets_at: null,
        },
      ],
    },
  }
  vi.spyOn(api, 'post').mockResolvedValue(keyStatusResponse([first, second]))
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: String(url).endsWith('/channels')
        ? [{ id: 83, name: 'Second', priority: 22, weight: 0 }]
        : [sub],
    },
  }))
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  expect(await screen.findByText(/Automatic weight.*13/)).toBeVisible()
  const accountCell = screen.getByRole('cell', { name: /account@example.test/ })
  const account = within(accountCell).getByRole('button', {
    name: 'Edit subscription · account@example.test',
  })
  expect(account).toHaveAttribute('title', 'account@example.test')
  expect(within(account).getByText('account@example.test')).toHaveClass(
    'truncate'
  )
  expect(within(accountCell).getByText('5 hours')).toBeVisible()
  expect(within(accountCell).getByText('7 days')).toBeVisible()
  expect(within(accountCell).getAllByRole('progressbar')).toHaveLength(2)
  expect(
    within(accountCell).getByRole('progressbar', {
      name: 'First · 5-hour window',
    })
  ).toHaveAttribute('aria-valuenow', '87.5')
  expect(
    within(accountCell).getByRole('progressbar', {
      name: 'First · 7-day window',
    })
  ).toHaveAttribute('aria-valuetext', '10% remaining')
  expect(within(accountCell).getByText('87.5%')).toBeVisible()
  expect(within(accountCell).queryByText(/Automatic weight/)).toBeNull()
  expect(screen.queryByText('OpenDesign Go')).toBeNull()
  expect(screen.queryByText('Retries within this channel')).toBeNull()
  const row = screen.getByRole('row', { name: /Second/ })
  expect(within(row).queryByRole('progressbar')).toBeNull()
  const user = userEvent.setup()
  await user.click(
    within(row).getByRole('button', { name: 'Create subscription' })
  )
  const form = screen.getByRole('dialog', { name: 'Create subscription' })
  expect(await within(form).findByDisplayValue(/Second.*#83/)).toBeVisible()
  expect(
    within(form).getByRole('combobox', { name: 'Platform' })
  ).toHaveTextContent('OpenDesign Go')
})

const savedProxy = 'socks5://proxy.example.test:1080'

function renderMergedKeyEditor(hideSensitive = false) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const item = {
    index: 0,
    channel_id: 73,
    has_proxy: true,
    key_ref: 'identity',
    status: 1,
    policy: {
      name: 'Primary',
      priority: 22,
      weight: 0,
      skip_auto_disable: false,
    },
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(keyStatusResponse([item]))
    .mockResolvedValueOnce({ data: { success: true } })
    .mockResolvedValue(keyStatusResponse([item]))
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/channel/73'
          ? {
              id: 73,
              key_parent_id: 7,
              setting: JSON.stringify({ proxy: savedProxy }),
            }
          : [],
    },
  }))
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          hideSensitive={hideSensitive}
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  return { get, post, item, user: userEvent.setup() }
}

test('a merged key loads its own proxy only on edit and keeps zero manual weight when replacing it', async () => {
  const { get, post, item, user } = renderMergedKeyEditor()
  const edit = await screen.findByRole('button', { name: 'Edit' })
  expect(get).not.toHaveBeenCalledWith('/api/channel/73')
  await user.click(edit)
  const input = await screen.findByRole('textbox', { name: 'Proxy Address' })
  await waitFor(() => expect(input).toHaveValue(savedProxy))
  expect(screen.getByLabelText('API Key')).toHaveValue('')
  await user.clear(input)
  await user.type(input, 'http://127.0.0.1:8765')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    expect.objectContaining({
      action: 'update_key_policy',
      policy: item.policy,
      key_ref: 'identity',
      proxy: 'http://127.0.0.1:8765',
    }),
    expect.anything()
  )
})

test('cancelling proxy removal restores the configured address and a name edit leaves it untouched', async () => {
  const { post, user, item } = renderMergedKeyEditor()
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  const input = await screen.findByDisplayValue(savedProxy)
  const remove = screen.getByRole('switch', { name: 'Remove current proxy' })
  await user.click(remove)
  expect(input).toBeDisabled()
  await user.click(remove)
  expect(input).toHaveValue(savedProxy)
  await user.type(screen.getByLabelText('Name'), ' B')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    {
      action: 'update_key_policy',
      channel_id: 7,
      key_index: 0,
      key_ref: item.key_ref,
      policy: { ...item.policy, name: 'Primary B' },
    },
    expect.anything()
  )
})

test('hiding sensitive information keeps the stored proxy out of the editor and avoids requesting it', async () => {
  const { get, user } = renderMergedKeyEditor(true)
  await user.click(await screen.findByRole('button', { name: 'Edit' }))
  const proxy = screen.getByRole('textbox', { name: 'Proxy Address' })
  expect(proxy).toBeDisabled()
  expect(proxy).toHaveValue('')
  expect(get.mock.calls.map(([url]) => url)).not.toContain('/api/channel/73')
})

test('a failed proxy read is distinguishable from direct access and can be retried before removal', async () => {
  const { get, post, user } = renderMergedKeyEditor()
  const edit = await screen.findByRole('button', { name: 'Edit' })
  get.mockResolvedValueOnce({ data: { success: false } })
  await user.click(edit)
  expect(await screen.findByText('Failed to load channel')).toBeVisible()
  expect(screen.getByRole('textbox', { name: 'Proxy Address' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByDisplayValue(savedProxy)).toBeEnabled()
  await user.click(screen.getByRole('switch', { name: 'Remove current proxy' }))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    expect.objectContaining({ action: 'update_key_policy', proxy: '' }),
    expect.anything()
  )
})

test('splitting asks for confirmation and keeps all the original channels', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce(
      keyStatusResponse([{ index: 0, status: 1, channel_id: 7 }])
    )
    .mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'More actions' }))
  await user.click(
    await screen.findByRole('menuitem', {
      name: 'Split into individual channels',
    })
  )
  const dialog = await screen.findByRole('alertdialog')
  expect(post).toHaveBeenCalledTimes(1)
  await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/channel/multi_key/manage',
      { channel_id: 7, action: 'split_keys' },
      expect.anything()
    )
  )
})

test('a blank Coding Plan account keeps its icon when new quota windows arrive', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const client = new QueryClient()
  vi.spyOn(api, 'post').mockResolvedValue(
    keyStatusResponse([{ index: 0, channel_id: 7, key_ref: 'ref', status: 1 }])
  )
  const subscription = {
    id: 1,
    name: 'Internal channel',
    platform: 'opencode',
    account: ' ',
    channel_id: 7,
    last_attempt_at: 0,
    last_success_at: 0,
    next_refresh_at: 0,
    stale: false,
    error_code: '',
    quota: null,
  }
  const getPlans = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [subscription] },
  })
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const button = await screen.findByRole('button', {
    name: /Edit subscription/,
  })
  expect(button).toHaveAccessibleName('Edit subscription')
  expect(button).not.toHaveTextContent('OpenCode Go')
  expect(button.querySelector('svg')).toHaveClass(
    'text-black',
    'dark:text-white'
  )
  expect(screen.queryByText('OpenCode Go')).toBeNull()
  expect(screen.queryByText('Internal channel')).toBeNull()
  expect(screen.queryByRole('progressbar')).toBeNull()

  const base = { status: 'ok', resets_at: null, used_percent: 10 }
  const windows = [
    { ...base, key: 'rolling', duration_seconds: 18000 },
    { ...base, key: 'weekly', duration_seconds: 604800 },
    {
      ...base,
      key: 'monthly',
      duration_seconds: 0,
      used_percent: 99.99,
      remaining_credits: '0',
    },
  ]
  getPlans.mockResolvedValue({
    data: {
      success: true,
      data: [{ ...subscription, stale: true, quota: { windows } }],
    },
  })
  await client.invalidateQueries({ queryKey: ['upstream-subscriptions'] })
  expect(await screen.findByText('30 days')).toBeVisible()
  expect(screen.getByRole('img', { name: 'Stale data' })).toHaveAttribute(
    'title',
    'Showing the last successful quota snapshot.'
  )
  expect(screen.getAllByText('0%')).toHaveLength(3)
  expect(
    screen.getByRole('progressbar', {
      name: 'Internal channel · 5-hour window',
    })
  ).toHaveAttribute(
    'aria-valuetext',
    'Quota exhausted (inherited from 30-day window)'
  )
  expect(button).toHaveAccessibleName('Edit subscription')
})

test('quarantined keys are identified, filterable, and cannot be re-enabled from the row', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue(
      keyStatusResponse([
        { channel_id: 7, index: 0, key_ref: 'isolated', status: 4 },
      ])
    )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const row = await screen.findByRole('row', { name: /Quarantined/ })
  expect(within(row).queryByRole('button', { name: 'Enable' })).toBeNull()
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox'))
  await user.click(screen.getByRole('option', { name: 'Quarantined' }))
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    expect.objectContaining({ action: 'get_key_status', status: 4 }),
    expect.anything()
  )
})

test('key creation explains a blank name and a rejected credential without losing the draft', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  vi.spyOn(api, 'post')
    .mockResolvedValueOnce(
      keyStatusResponse([{ index: 0, key_ref: 'existing', status: 1 }])
    )
    .mockResolvedValue({
      data: {
        success: false,
        message_key: 'Invalid or duplicate key',
        message: 'Invalid or duplicate key',
      },
    })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog
          channel={channelSchema.parse({
            ...multiKeyChannel,
            type: 58,
            key_parent_id: 7,
          })}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Add key' }))
  const form = within(await screen.findByRole('dialog', { name: 'Add key' }))
  const name = form.getByLabelText('Name')
  await user.type(name, '  ')
  expect(await form.findByText('Name is required')).toBeVisible()
  await user.clear(name)
  await user.type(name, 'Backup')
  const key = form.getByLabelText('API Key')
  await user.type(key, 'synthetic')
  await user.click(form.getByRole('button', { name: 'Add' }))
  expect(await form.findByText('Invalid or duplicate key')).toBeVisible()
  expect(key).toHaveAttribute('aria-invalid', 'true')
  expect(name).toHaveValue('Backup')
})
