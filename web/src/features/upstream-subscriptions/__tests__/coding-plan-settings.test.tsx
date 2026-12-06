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

import { CodingPlanSettings } from '../components/coding-plan-settings'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
})

it('previews a reset top-up while off and persists the switch only on save', async () => {
  let enabled = false
  let groupScoped = false
  api.defaults.adapter = async (config) => {
    if (config.method === 'put') {
      const setting = JSON.parse(String(config.data))
      enabled = setting.enabled === true
      groupScoped = setting.group_scoped === true
    }
    return {
      config,
      data: {
        success: true,
        data:
          config.method === 'put'
            ? { enabled, group_scoped: groupScoped }
            : {
                enabled,
                group_scoped: groupScoped,
                groups: { default: ['model-a'] },
                group: 'default',
                model: 'model-a',
                rows: [
                  {
                    channel_id: 84,
                    channel_name: 'Weekly subscription',
                    priority: 22,
                    manual_weight: 0,
                    automatic_weight: 6.5,
                    window: 'weekly',
                    resets_at: '2026-12-06T22:00:00Z',
                    remaining_percent: 80,
                    reason: 'automatic',
                    supplement: true,
                  },
                ],
              },
      },
      headers: {},
      status: 200,
      statusText: 'OK',
    }
  }
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <CodingPlanSettings />
    </QueryClientProvider>
  )

  const toggle = await screen.findByRole('switch', {
    name: 'Enable global scheduling',
  })
  const save = screen.getByRole('button', { name: 'Save changes' })
  const scope = screen.getByRole('switch', {
    name: 'Limit top-up comparisons by group, model and priority',
  })
  expect(toggle).not.toBeChecked()
  expect(scope).not.toBeChecked()
  expect(save).toBeDisabled()
  expect((await screen.findAllByText('Reset top-up'))[0]).toBeVisible()

  toggle.focus()
  await userEvent.keyboard(' ')
  expect(toggle).toBeChecked()
  expect(enabled).toBe(false)
  await userEvent.click(save)
  await waitFor(() => expect(enabled).toBe(true))
  await waitFor(() => expect(save).toBeDisabled())
  expect(toggle).toBeChecked()

  await userEvent.click(scope)
  expect(scope).toBeChecked()
  expect(groupScoped).toBe(false)
  await userEvent.click(save)
  await waitFor(() => expect(groupScoped).toBe(true))
  await waitFor(() => expect(save).toBeDisabled())
  expect(toggle).toBeChecked()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('reports a save failure when an older server ignores the scope setting', async () => {
  api.defaults.adapter = async (config) => ({
    config,
    headers: {},
    status: 200,
    statusText: 'OK',
    data: {
      success: true,
      data:
        config.method === 'put'
          ? { enabled: true }
          : { enabled: true, groups: {}, group: '', model: '', rows: [] },
    },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <CodingPlanSettings />
    </QueryClientProvider>
  )
  try {
    const scope = await screen.findByRole('switch', {
      name: 'Limit top-up comparisons by group, model and priority',
    })
    expect(scope).toBeChecked()
    await userEvent.click(scope)
    await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Failed to save Coding Plan scheduling'
    )
  } finally {
    view.unmount()
    client.clear()
  }
})
