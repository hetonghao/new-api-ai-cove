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
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { DetachedWindowAPI } from 'happy-dom'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import { CTA } from '../cta'
import { Hero } from '../hero'

const { happyDOM } = window as typeof window & { happyDOM: DetachedWindowAPI }
const initialWidth = window.innerWidth
const styles = document.createElement('style')
styles.textContent = readFileSync('src/styles/index.css', 'utf8')

afterEach(() => {
  styles.remove()
  happyDOM.setViewport({ width: initialWidth })
  vi.restoreAllMocks()
})

async function renderHero(width: number, signedIn = false, showCTA = false) {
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
        <main className='ai-cove-home'>
          <Hero isAuthenticated={signedIn} />
          {showCTA && <CTA isAuthenticated={signedIn} />}
        </main>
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

it('keeps the larger action buttons in the hero and the compact ones at the end', async () => {
  await renderHero(1024, false, true)
  const buttons = screen.getAllByRole('link', { name: '开始使用' })
  expect(buttons).toHaveLength(2)
  expect(getComputedStyle(buttons[0]).fontSize).toBe('15px')
  expect(getComputedStyle(buttons[1]).fontSize).toBe('13px')
})

it('shows the original introduction and the API example in the hero', async () => {
  await renderHero(390)
  const hero = screen.getByRole('region', { name: /API/ })
  expect(hero).toHaveTextContent('高速直连')
  expect(
    within(hero).getByRole('button', { name: 'Chat', pressed: true })
  ).toBeVisible()
  expect(within(hero).getByText('/v1/chat/completions')).toBeVisible()
})

it('keeps the shareable Turbo URL while saving one complete direct download', async () => {
  await renderHero(1024)
  const link = screen.getByRole('link', { name: /AI Cove Turbo/ })
  const official = link.getAttribute('href') ?? ''
  expect(official).toMatch(
    /^https:\/\/ai-cove\.com\/downloads\/turbo\/.+\?channel=stable$/
  )
  const response = new Response('test', {
    headers: {
      'Content-Length': '4',
      'Content-Type': 'application/octet-stream',
    },
  })
  const fetchFile = vi.spyOn(globalThis, 'fetch').mockResolvedValue(response)
  const save = vi
    .spyOn(HTMLAnchorElement.prototype, 'click')
    .mockImplementation(() => {})
  const objectUrl = vi
    .spyOn(URL, 'createObjectURL')
    .mockReturnValue('blob:installer')
  fireEvent.click(link)
  expect(link).toHaveAttribute('aria-busy', 'true')
  fireEvent.click(link)
  expect(fetchFile).toHaveBeenCalledTimes(1)
  expect(fetchFile).toHaveBeenCalledWith(
    official.replace(
      'ai-cove.com',
      'ai-cove-1259232711.cos.ap-guangzhou.myqcloud.com'
    ),
    expect.objectContaining({ credentials: 'omit' })
  )
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1))
  expect(objectUrl.mock.calls[0][0]).toMatchObject({ size: 4 })
  expect(save.mock.contexts[0]).toMatchObject({
    href: 'blob:installer',
    download: new URL(official).pathname.split('/').pop(),
  })
  expect(link).not.toHaveAttribute('aria-busy', 'true')
})

it.each(['interrupted', 'truncated', 'forbidden', 'html'])(
  'uses the official URL without saving partial data when the mirror is %s',
  async (failure) => {
    await renderHero(390)
    const link = screen.getByRole('link', { name: /AI Cove Turbo/ })
    const save = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {})
    const fetchFile = vi.spyOn(globalThis, 'fetch')
    if (failure === 'interrupted') {
      fetchFile.mockRejectedValue(new TypeError('network'))
    } else {
      fetchFile.mockResolvedValue(
        new Response('test', {
          status: failure === 'forbidden' ? 403 : 200,
          headers: {
            'Content-Length': failure === 'truncated' ? '10' : '4',
            'Content-Type':
              failure === 'html' ? 'text/html' : 'application/octet-stream',
          },
        })
      )
    }
    fireEvent.click(link)
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1))
    expect(save.mock.contexts[0]).toMatchObject({
      href: link.getAttribute('href'),
    })
    expect(link).not.toHaveAttribute('aria-busy', 'true')
  }
)
