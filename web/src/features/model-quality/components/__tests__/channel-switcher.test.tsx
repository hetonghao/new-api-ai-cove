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
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { ChannelSwitcher } from '../channel-switcher'

describe('ChannelSwitcher', () => {
  test('two channels render a tablist with both tabs and change fires the id', () => {
    const onChange = vi.fn()
    render(
      <ChannelSwitcher
        channels={[
          { id: 11, name: 'alpha' },
          { id: 22, name: 'beta' },
        ]}
        value={11}
        onChange={onChange}
      />
    )
    const tablist = screen.getByRole('tablist')
    expect(tablist).toBeInTheDocument()
    expect(screen.getAllByRole('tab')).toHaveLength(3)
    expect(screen.getByRole('tab', { name: 'All' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: 'beta' }))
    expect(onChange).toHaveBeenCalledWith(22)
  })

  test('the All tab reports the aggregate sentinel', () => {
    const onChange = vi.fn()
    render(
      <ChannelSwitcher
        channels={[
          { id: 11, name: 'alpha' },
          { id: 22, name: 'beta' },
        ]}
        value={11}
        onChange={onChange}
      />
    )
    fireEvent.click(screen.getByRole('tab', { name: 'All' }))
    expect(onChange).toHaveBeenCalledWith(-2)
  })

  test('a single channel renders its name without a tablist', () => {
    render(
      <ChannelSwitcher
        channels={[{ id: 7, name: 'solo-channel' }]}
        value={7}
        onChange={vi.fn()}
      />
    )
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(screen.getByText('solo-channel')).toBeInTheDocument()
  })

  test('channel id 0 shows the unattributed label', () => {
    render(
      <ChannelSwitcher
        channels={[{ id: 0, name: '' }]}
        value={0}
        onChange={vi.fn()}
      />
    )
    expect(screen.getByText('Unattributed channel')).toBeInTheDocument()
  })
})

test('the compact channel picker shows the current channel and supports the aggregate view', () => {
  const onChange = vi.fn()
  render(
    <ChannelSwitcher
      channels={[
        { id: 1, name: 'a' },
        { id: 2, name: 'b' },
      ]}
      value={2}
      onChange={onChange}
    />
  )
  const picker = screen.getByRole('combobox', { name: 'Channel' })
  expect(picker).toHaveDisplayValue('b')
  fireEvent.change(picker, { target: { value: '-2' } })
  expect(onChange).toHaveBeenCalledWith(-2)
})

test('many channels stay in a single picker without adding rows of tabs', () => {
  const channels = Array.from({ length: 12 }, (_, i) => ({
    id: i + 1,
    name: `Channel ${i + 1}`,
  }))
  render(<ChannelSwitcher channels={channels} value={12} onChange={vi.fn()} />)
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(screen.getByRole('combobox', { name: 'Channel' })).toHaveDisplayValue(
    'Channel 12'
  )
  expect(screen.getAllByRole('option')).toHaveLength(13)
})
