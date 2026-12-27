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
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import {
  render,
  renderHook,
  act,
  screen,
  within,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { useChannelMutateForm } from '../../hooks/use-channel-mutate-form'
import { transformChannelToFormDefaults } from '../../lib/channel-form'
import { channelSchema, type Channel } from '../../types'
import { useChannelsColumns } from '../channels-columns'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { DataTableBulkActions } from '../data-table-bulk-actions'
import { DataTableRowActions } from '../data-table-row-actions'

const original = channelSchema.parse({
  id: 73,
  type: 58,
  name: 'Whale A',
  key: '',
  models: 'common,source',
  status: 1,
  created_time: 1,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
  base_url: 'https://example.com',
  model_mapping: '{"source":"mapped"}',
})
const other = {
  ...original,
  id: 84,
  name: 'Whale B',
  models: 'common,other',
  model_mapping: '',
}
function Selection(props: { channels: Channel[] }) {
  const table = useReactTable({
    columns: [],
    data: props.channels,
    getCoreRowModel: getCoreRowModel(),
    initialState: { rowSelection: { 0: true, 1: true } },
  })
  return <DataTableBulkActions table={table} />
}
function renderSelection(rows: Channel[]) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <Selection channels={rows} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

test('merging selected channels previews model mappings and requires an explicit source', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  renderSelection([original, other])
  await user.click(
    screen.getByRole('button', { name: 'Merge into multi-key channel' })
  )
  const dialog = screen.getByRole('dialog', {
    name: 'Merge into multi-key channel',
  })
  const submit = within(dialog).getByRole('button', { name: 'Merge' })
  expect(dialog).toHaveTextContent('mapped')
  expect(dialog).toHaveTextContent('common,other')
  const name = within(dialog).getByLabelText('Name')
  await user.type(name, '  ')
  expect(await within(dialog).findByText('Name is required')).toBeVisible()
  expect(name).toHaveAttribute('aria-invalid', 'true')
  await user.clear(name)
  await user.type(name, 'Whales')
  expect(await within(dialog).findByText('Select a channel')).toBeVisible()
  expect(submit).toBeDisabled()
  const choice = within(dialog).getByRole('radio', { name: /Whale B/ })
  choice.focus()
  await user.keyboard(' ')
  expect(choice).toHaveAttribute('aria-checked', 'true')
  await user.click(submit)
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    expect.objectContaining({
      action: 'merge_keys',
      channel_id: 84,
      channel_ids: [73, 84],
      name: 'Whales',
    }),
    expect.anything()
  )
})

test('channels on different upstreams cannot be merged', () => {
  renderSelection([
    original,
    { ...other, base_url: 'https://elsewhere.example.com' },
  ])
  expect(
    screen.queryByRole('button', { name: 'Merge into multi-key channel' })
  ).toBeNull()
})

function MergedRow() {
  const ch = {
    ...original,
    priority: 22,
    weight: 1,
    key_parent_id: 73,
    multi_key_name: 'Whales',
    channel_info: {
      ...original.channel_info,
      is_multi_key: true,
      multi_key_size: 2,
    },
  }
  const table = useReactTable<Channel>({
    columns: useChannelsColumns({ enableSelection: false }),
    data: [ch],
    getCoreRowModel: getCoreRowModel(),
  })
  const { currentRow, open } = useChannels()
  return (
    <>
      {table
        .getCoreRowModel()
        .rows[0].getAllCells()
        .filter(
          (cell) => cell.column.id === 'priority' || cell.column.id === 'weight'
        )
        .map((cell) => (
          <div key={cell.id}>
            {flexRender(cell.column.columnDef.cell, cell.getContext())}
          </div>
        ))}
      <DataTableRowActions row={table.getCoreRowModel().rows[0]} />
      <output>
        {open} {currentRow?.name}
      </output>
    </>
  )
}

test('the merged row updates just the chosen field for all keys with the current revision', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      key_revision: 'current',
      data: { id: 73, key_parent_id: 73 },
    },
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <MergedRow />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const priority = screen.getByRole('group', { name: 'Priority' })
  await user.click(within(priority).getByRole('button', { name: 'Increment' }))
  await user.tab()
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/?key_view=true',
      { id: 73, priority: 23, key_revision: 'current' },
      expect.anything()
    )
  )
  const weight = screen.getByRole('group', { name: 'Weight' })
  await user.click(within(weight).getByRole('button', { name: 'Decrement' }))
  await user.tab()
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/?key_view=true',
      { id: 73, weight: 0, key_revision: 'current' },
      expect.anything()
    )
  )
})

test('a merged row that has been split restores its displayed priority and never edits just the former parent', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { id: 73 } },
  })
  const put = vi.spyOn(api, 'put')
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <MergedRow />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const priority = screen.getByRole('group', { name: 'Priority' })
  await user.click(within(priority).getByRole('button', { name: 'Increment' }))
  expect(screen.getByRole('button', { name: 'Priority: 23' })).toBeVisible()
  await user.tab()
  expect(
    await screen.findByRole('button', { name: 'Priority: 22' })
  ).toBeVisible()
  expect(put).not.toHaveBeenCalled()
})

test('the merged row opens the same key manager and pauses the channel without disabling every key separately', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <MergedRow />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  expect(screen.queryByRole('button', { name: 'Manage Keys' })).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Manage Keys' }))
  expect(screen.getByRole('status')).toHaveTextContent('multi-key-manage')
  await user.click(screen.getByRole('button', { name: 'Disable' }))
  expect(post).toHaveBeenCalledWith(
    '/api/channel/multi_key/manage',
    { channel_id: 73, action: 'pause_keys' },
    expect.anything()
  )
})

test.each([{ name: 'New shared name' }, { priority: 44 }, { weight: 0 }])(
  'the merged channel form submits only %j and the loaded revision',
  async (change) => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const channel = {
      ...original,
      key_parent_id: original.id,
      priority: 22,
      weight: 5,
    }
    const form = transformChannelToFormDefaults(channel)
    const client = new QueryClient()
    const { result } = renderHook(
      () =>
        useChannelMutateForm({
          isEditing: true,
          isMultiKeyChannel: false,
          currentRow: channel,
          onSuccess: vi.fn(),
          initialShared: () => ({
            snapshot: JSON.stringify(form),
            revision: 'revision-at-open',
          }),
        }),
      {
        wrapper: ({ children }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      }
    )
    await act(async () => {
      await result.current.mutateAsync({ ...form, ...change })
    })
    expect(put).toHaveBeenCalledWith(
      '/api/channel/?key_view=true',
      {
        id: channel.id,
        ...change,
        key_revision: 'revision-at-open',
      },
      expect.anything()
    )
  }
)
