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

function OpenDialog(props: { channel: Channel }) {
  const { setCurrentRow } = useChannels()
  useEffect(() => {
    setCurrentRow(props.channel)
  }, [props.channel, setCurrentRow])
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

  expect(await screen.findByText('插件凭证需要重新登录')).toBeInTheDocument()
  expect(screen.getByText(upstream)).toBeInTheDocument()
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
  await user.click(within(row).getByRole('button', { name: 'Delete' }))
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
