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
import { render, screen } from '@testing-library/react'
import { expect, test, vi } from 'vitest'

import { FloatingLines } from '../floating-lines'

test('the page stays usable without a canvas when WebGL2 is unavailable', () => {
  const media = window.matchMedia('(prefers-reduced-motion: no-preference)')
  vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: false })
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)

  const { container } = render(
    <main>
      <FloatingLines />
      <button type='button'>Sign in</button>
    </main>
  )

  expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()
  expect(container.querySelector('canvas')).toBeNull()
})
