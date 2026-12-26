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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { AuthLayout } from '@/features/auth/auth-layout'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { UserAuthForm } from '../user-auth-form'

function renderSignIn() {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const client = new QueryClient()
  client.setQueryData(STATUS_QUERY_KEY, { password_login_enabled: true })
  const router = createRouter({
    history: createMemoryHistory({ initialEntries: ['/'] }),
    routeTree: createRootRoute({
      component: () => (
        <AuthLayout variant='home'>
          <UserAuthForm />
        </AuthLayout>
      ),
    }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

test('empty sign-in announces each field error and clears only the corrected one', async () => {
  const user = renderSignIn()
  await user.click(await screen.findByRole('button', { name: 'Sign in' }))

  const username = screen.getByRole('textbox', { name: /username or email/i })
  const password = screen.getByLabelText('Password')
  await waitFor(() => expect(username).toHaveFocus())
  expect(username).toHaveAccessibleDescription(
    'Please enter your username or email'
  )
  expect(password).toHaveAccessibleDescription('Please enter your password')
  expect(screen.getAllByRole('alert')).toHaveLength(2)

  await user.paste('reader@example.com')
  await waitFor(() => expect(username).toBeValid())
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Please enter your password'
  )
  expect(password).toBeInvalid()
})

test('Tab moves from the account to the password, visibility toggle and recovery link', async () => {
  const user = renderSignIn()
  await user.click(
    await screen.findByRole('textbox', { name: /username or email/i })
  )
  await user.tab()
  expect(screen.getByLabelText('Password')).toHaveFocus()
  await user.tab()
  expect(screen.getByRole('button', { name: 'Show password' })).toHaveFocus()
  await user.tab()
  expect(screen.getByRole('link', { name: 'Forgot password?' })).toHaveFocus()
})

test('switching off background motion preserves the pending sign-in', async () => {
  const media = window.matchMedia('(prefers-reduced-motion: no-preference)')
  vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: false })
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  const user = renderSignIn()
  const username = await screen.findByRole('textbox', {
    name: /username or email/i,
  })
  await user.type(username, 'reader')
  await user.click(screen.getByRole('button', { name: 'Turn off animations' }))

  expect(
    screen.getByRole('button', { name: 'Turn on animations' })
  ).toHaveFocus()
  expect(
    screen.getByRole('textbox', { name: /username or email/i })
  ).toHaveValue('reader')
})
