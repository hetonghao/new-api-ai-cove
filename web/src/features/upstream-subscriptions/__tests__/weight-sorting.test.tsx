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
import { afterEach, expect, it } from 'vitest'

import { api } from '@/lib/api'

import { UpstreamSubscriptions } from '..'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
})

it('shows global automatic weights and sorts them in either direction', async () => {
  let enabled = true
  const entries = [
    { id: 1, name: 'Low', value: 1, reason: 'automatic' },
    { id: 2, name: 'High', value: 6.5, reason: 'automatic' },
    { id: 3, name: 'Exhausted', value: 0, reason: 'exhausted' },
    { id: 4, name: 'Unknown', value: null, reason: 'manual' },
  ]
  api.defaults.adapter = async (config) => ({
    config,
    headers: {},
    status: 200,
    statusText: 'OK',
    data: {
      success: true,
      data: entries.map((entry) => ({
        id: entry.id,
        name: entry.name,
        platform: 'opendesign',
        channel: { id: entry.id, name: entry.name, priority: 22, weight: 2 },
        refresh_interval_minutes: 10,
        auto_refresh_disabled: false,
        last_success_at: 0,
        last_attempt_at: 0,
        next_refresh_at: 0,
        error_code: '',
        stale: false,
        quota: null,
        global_weight: {
          value: entry.value,
          reason: entry.reason,
          supplement: entry.value === 6.5,
          enabled,
        },
      })),
    },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <UpstreamSubscriptions activeTab='coding-plan' />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  try {
    const high = await screen.findByRole('heading', { name: 'High' })
    const highRow = high.closest('li')
    if (!highRow) throw new Error('Subscription row is missing')
    expect(highRow).toHaveTextContent('Automatic weight 6.5')
    await user.click(
      screen.getByRole('combobox', { name: 'Sort subscriptions by' })
    )
    await user.click(screen.getByRole('option', { name: 'Automatic weight' }))
    expect(
      screen
        .getAllByRole('heading', { level: 3 })
        .map((node) => node.textContent)
    ).toEqual(['High', 'Low', 'Exhausted', 'Unknown'])
    await user.click(screen.getByRole('button', { name: 'Descending' }))
    expect(
      screen
        .getAllByRole('heading', { level: 3 })
        .map((node) => node.textContent)
    ).toEqual(['Exhausted', 'Low', 'High', 'Unknown'])

    enabled = false
    await user.click(screen.getByRole('button', { name: 'Refresh list' }))
    await waitFor(() =>
      expect(highRow).not.toHaveTextContent(/automatic weight/i)
    )
    const sort = screen.getByRole('combobox', { name: 'Sort subscriptions by' })
    expect(sort).toHaveTextContent('Platform')
    await user.click(sort)
    expect(
      screen.queryByRole('option', { name: 'Automatic weight' })
    ).not.toBeInTheDocument()
  } finally {
    view.unmount()
    client.clear()
  }
})

it('finds the original key subscriptions by the shared channel name', async () => {
  api.defaults.adapter = async (config) => ({
    config,
    status: 200,
    headers: {},
    statusText: 'OK',
    data: {
      success: true,
      data: [1, 2, 3].map((id) => ({
        id,
        name: `key ${id}`,
        platform: 'opendesign',
        last_success_at: 0,
        last_attempt_at: 0,
        next_refresh_at: 0,
        error_code: '',
        stale: false,
        quota: null,
        channel: {
          id,
          name: `key ${id}`,
          priority: 22,
          weight: 0,
          multi_key_name: id === 3 ? 'Other' : 'Whales',
        },
      })),
    },
  })
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <UpstreamSubscriptions activeTab='coding-plan' />
    </QueryClientProvider>
  )
  await screen.findByRole('heading', { name: 'key 3' })
  const user = userEvent.setup()
  await user.type(
    screen.getByPlaceholderText('Search name or account...'),
    'whales'
  )
  await waitFor(() =>
    expect(screen.queryByRole('heading', { name: 'key 3' })).toBeNull()
  )
  expect(screen.getByRole('heading', { name: 'key 1' })).toBeVisible()
  expect(screen.getByRole('heading', { name: 'key 2' })).toBeVisible()
})
