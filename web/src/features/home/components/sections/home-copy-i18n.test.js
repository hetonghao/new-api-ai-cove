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
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'

function readSource(relativePath) {
  return readFileSync(path.join(process.cwd(), relativePath), 'utf8')
}

function readLocale(locale) {
  return JSON.parse(readSource(`src/i18n/locales/${locale}.json`)).translation
}

function visibleCopy(value) {
  return value.replaceAll('\u2060', '').replaceAll('\u00a0', ' ')
}

const authLayout = readSource('src/features/auth/auth-layout.tsx')
const cta = readSource('src/features/home/components/sections/cta.tsx')
const features = readSource(
  'src/features/home/components/sections/features.tsx'
)
const hero = readSource('src/features/home/components/sections/hero.tsx')
const howItWorks = readSource(
  'src/features/home/components/sections/how-it-works.tsx'
)
const signIn = readSource('src/features/auth/sign-in/index.tsx')
const signUp = readSource('src/features/auth/sign-up/index.tsx')
const styles = readSource('src/styles/index.css')
const en = readLocale('en')
const zh = readLocale('zh')

test('Chinese homepage copy renders a localized three-step story', () => {
  assert.equal(zh['Stable access'], '稳定接入')
  assert.equal(
    zh[
      'Keep local tools and CI on the same compatible API contract without changing your client workflow.'
    ],
    '让本地工具和 CI 始终使用同\u2060一\u2060套\u2060兼\u2060容\u00a0API，无需改动现\u2060有\u2060客\u2060户\u2060端\u2060工\u2060作\u2060流。'
  )
  assert.equal(
    visibleCopy(
      zh[
        'Keep local tools and CI on the same compatible API contract without changing your client workflow.'
      ]
    ),
    '让本地工具和 CI 始终使用同一套兼容 API，无需改动现有客户端工作流。'
  )
  assert.equal(
    zh[
      'One compatible endpoint keeps local assistants, official CLIs, and coding agents aligned.'
    ],
    '本地助手、CLI、编程代理统一接入。'
  )
  assert.equal(zh['From development to production'], '从本地开发到应用上线')

  assert.match(features, /t\('Stable access'\)/)
  assert.match(
    howItWorks,
    /t\('Step \{\{number\}\}',\s*\{\s*number:\s*step\.num\s*\}\)/
  )
  assert.equal(zh['Step {{number}}'].replace('{{number}}', '01'), '步骤 01')

  const ctaKey = 'Compare model prices, then sign up to create an API key.'
  assert.match(
    cta,
    new RegExp(ctaKey.replaceAll(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  )
  assert.equal(en[ctaKey], ctaKey)
  assert.equal(zh[ctaKey], '查看模型价格，注册后创建 API 密钥。')
})

test('Chinese homepage uses concise copy for narrow sections', () => {
  assert.equal(zh['Make your first API call'], '发起第一次 API 调用')
  assert.equal(
    zh[
      'One compatible endpoint keeps local assistants, official CLIs, and coding agents aligned.'
    ],
    '本地助手、CLI、编程代理统一接入。'
  )
  assert.equal(
    zh[
      'Open-source local AI assistant that can execute tasks on your computer through chat, not just respond.'
    ],
    '开源本地 AI 助手，能直接操作电脑。'
  )
  assert.equal(
    zh[
      'Anthropic official CLI with Extended Thinking support for code work that needs deeper reasoning.'
    ],
    '在命令行里处理复杂的编程任务，支持扩展思考。'
  )
  assert.equal(
    zh[
      'OpenAI coding agent for larger refactors, bug fixes, and tests across real repositories.'
    ],
    '让 Codex 在你的项目里重构代码、修复问题、编写测试。'
  )
  assert.equal(
    zh[
      'Google open-source terminal agent for coding, debugging, and workflow automation from the command line.'
    ],
    '在终端里用 Gemini 编写代码、调试和自动执行任务。'
  )
  assert.equal(
    zh['Set the Base URL and API key, then choose a model.'],
    '填入 Base URL 和 API 密钥，再选择模型。'
  )

  assert.match(cta, /t\('Make your first API call'\)/)
  assert.match(
    features,
    /t\(\s*'One compatible endpoint keeps local assistants/
  )
  assert.match(features, /t\(\s*'Open-source local AI assistant/)
  assert.match(howItWorks, /t\(\s*'Set the Base URL and API key/)
})

test('the localized headline keeps the API name and model phrase intact', () => {
  const key = 'One API endpoint for frontier AI models'
  assert.ok(hero.includes(`i18nKey='${key}'`))
  for (const locale of ['en', 'zh', 'zh-TW', 'fr', 'ja', 'ru', 'vi']) {
    const title = readLocale(locale)[key]
    const lines = [...title.matchAll(/<(line|models)>(.*?)<\/\1>/g)]
    assert.equal(lines.length, 3, locale)
    assert.match(lines[0][2], /<api>API<\/api>/, locale)
    assert.ok(
      lines.every(([, , value]) => value.trim()),
      locale
    )
    assert.equal(lines.filter(([, tag]) => tag === 'models').length, 1, locale)
  }
  assert.doesNotMatch(hero, /no account-ban risk/)
  assert.equal(zh['Better value'], '高性价比')
  assert.match(authLayout, /label:\s*'Better value'/)
  assert.match(authLayout, /\{t\(label\)\}/)
  assert.match(styles, /\.home-cjk-nowrap\s*\{\s*white-space:\s*nowrap;/)
})

test('homepage ecosystem uses the login icons in the requested order', () => {
  assert.match(
    features,
    /import CodexIcon from '@lobehub\/icons\/es\/Codex\/components\/Color'/
  )
  assert.match(
    features,
    /import ClaudeCodeIcon from '@lobehub\/icons\/es\/ClaudeCode\/components\/Color'/
  )
  assert.match(
    features,
    /import GeminiIcon from '@lobehub\/icons\/es\/Gemini\/components\/Color'/
  )
  assert.match(
    features,
    /import OpenClawIcon from '@lobehub\/icons\/es\/OpenClaw\/components\/Color'/
  )
  assert.ok(
    features.indexOf("title: 'Codex'") < features.indexOf("title: 'OpenClaw'")
  )
  assert.match(features, /title: 'Codex',[\s\S]*?icon: CodexIcon/)
  assert.match(features, /title: 'Claude Code',[\s\S]*?icon: ClaudeCodeIcon/)
  assert.match(features, /title: 'OpenClaw',[\s\S]*?icon: OpenClawIcon/)
  assert.match(features, /title: 'Gemini CLI',[\s\S]*?icon: GeminiIcon/)
  assert.match(features, /<h3 className='eco-tool-title'>/)
  assert.doesNotMatch(features, /className='eco-symbol'/)
  assert.doesNotMatch(styles, /\.eco-symbol/)
})

test('Chinese proof copy keeps visible text while protecting semantic units', () => {
  const compatibilityKey =
    'Use the request formats of Chat, Responses, Claude, and Gemini.'
  const availabilityKey =
    'Requests can switch to a backup channel when the primary is unavailable.'
  const integrationKey =
    'Change the Base URL, keep your client code, and route through OpenAI-compatible APIs.'

  assert.ok(features.includes(compatibilityKey))
  assert.ok(features.includes(availabilityKey))
  assert.equal(
    zh[compatibilityKey],
    '沿用 Chat、Responses、Claude 和 Gemini 各自的请求格式。'
  )
  assert.equal(zh[availabilityKey], '主渠道不可用时，可切换到备用渠道。')
  assert.equal(
    zh[integrationKey],
    '只需修改 API 地址即可使用，无\u2060需\u2060重\u2060写\u2060现\u2060有\u2060业\u2060务\u2060逻\u2060辑。'
  )
  assert.equal(
    visibleCopy(zh[integrationKey]),
    '只需修改 API 地址即可使用，无需重写现有业务逻辑。'
  )
})

test('login prompts do not append an English period after localized links', () => {
  assert.doesNotMatch(signIn, /<\/Link>\s*\.\s*<\/p>/)
  assert.doesNotMatch(signUp, /<\/Link>\s*\.\s*<\/p>/)
})
