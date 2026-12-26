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
// @vitest-environment happy-dom

import { readFileSync } from 'node:fs'

import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { DetachedWindowAPI } from 'happy-dom'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import { Hero } from '../hero'

function HeroPage(props: { signedIn: boolean }) {
  const [animate, setAnimate] = useState(true)
  return (
    <main className='ai-cove-home'>
      <Hero
        isAuthenticated={props.signedIn}
        animateBackground={animate}
        onAnimationChange={setAnimate}
      />
    </main>
  )
}

const { happyDOM } = window as typeof window & { happyDOM: DetachedWindowAPI }
const initialWidth = window.innerWidth
const styles = document.createElement('style')
styles.textContent = readFileSync('src/styles/index.css', 'utf8')

afterEach(() => {
  styles.remove()
  happyDOM.setViewport({ width: initialWidth })
  vi.restoreAllMocks()
})

async function renderHero(width: number, signedIn = false) {
  happyDOM.setViewport({ width })
  document.head.append(styles)
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({ lng: 'zh', resources: { zh } })
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <I18nextProvider i18n={i18n}>
      <RouterContextProvider router={router}>
        <HeroPage signedIn={signedIn} />
      </RouterContextProvider>
    </I18nextProvider>
  )
}

it.each([
  { width: 320, columns: 1, direction: 'column' },
  { width: 1024, columns: 2, direction: 'row' },
])(
  'keeps signup, pricing and both downloads accessible at $width px',
  async (options) => {
    await renderHero(options.width)
    const signup = screen.getByRole('link', { name: '开始使用' })
    expect(signup).toHaveAttribute('href', '/sign-up')
    expect(screen.getByRole('link', { name: '查看定价' })).toHaveAttribute(
      'href',
      '/pricing'
    )
    const actions = signup.closest('.home-actions')
    if (!actions) throw new Error('Missing hero actions')
    const layout = getComputedStyle(actions)
    expect(layout.display).toBe('flex')
    expect(layout.flexDirection || 'row').toBe(options.direction)
    const downloads = screen.getByRole('group', {
      name: 'AI Cove 旗下扩展应用',
    })
    const links = within(downloads).getAllByRole('link')
    expect(links).toHaveLength(2)
    expect(links[0]).toHaveAccessibleName(/AI Cove Design/)
    expect(links[1]).toHaveAccessibleName(/AI Cove Turbo/)
    for (const link of links) expect(link).toHaveAttribute('download')
    expect(getComputedStyle(downloads).gridTemplateColumns).toBe(
      options.columns === 1 ? 'minmax(0, 1fr)' : 'repeat(2, minmax(0, 1fr))'
    )
  }
)

it('keeps the three lines of the brand headline distinct on a narrow screen', async () => {
  await renderHero(320)
  const heading = screen.getByRole('heading', { level: 1 })
  const lines = [...heading.children]
  expect(lines.map((line) => line.textContent?.replaceAll(/\s/g, ''))).toEqual([
    '一个API站点',
    '连接所有',
    '顶尖AI模型',
  ])
  for (const line of lines) expect(getComputedStyle(line).display).toBe('block')
  expect(getComputedStyle(lines[2]).fontStyle).toBe('italic')
})

it('sends signed-in visitors to the dashboard and respects reduced motion', async () => {
  const { container } = await renderHero(390, true)
  expect(
    screen.getByRole('link', { name: zh.translation['Go to Dashboard'] })
  ).toHaveAttribute('href', '/dashboard')
  expect(
    screen.queryByRole('link', { name: '开始使用' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: '背景动画' })
  ).not.toBeInTheDocument()
  expect(container.querySelector('canvas')).toBeNull()
})

it('places motion control above the download row on compact tablets', async () => {
  const media = window.matchMedia('screen')
  vi.spyOn(window, 'matchMedia').mockReturnValue(media)
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  await renderHero(720)
  const toggle = screen.getByRole('button', { name: '背景动画' })
  const position = getComputedStyle(toggle)
  expect(position.top).toBe('84px')
  expect(position.bottom).toBe('auto')
})

it('lets a keyboard user turn off background motion and restore it', async () => {
  const media = window.matchMedia('screen')
  vi.spyOn(window, 'matchMedia').mockReturnValue(media)
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  const user = userEvent.setup()
  await renderHero(1024)
  const toggle = screen.getByRole('button', { name: '背景动画', pressed: true })
  toggle.focus()
  await user.keyboard(' ')
  expect(toggle).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(toggle).toHaveAttribute('aria-pressed', 'true')
})
