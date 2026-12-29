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
import CherryStudio from '@lobehub/icons/es/CherryStudio/components/Color'
import type { ReactElement } from 'react'

import { cn } from '@/lib/utils'

interface ClientMark {
  name: string
  icon: ReactElement
}

function agentIcon(file: string, invert = false) {
  return (
    <img
      src={`/static/agents/${file}`}
      alt=''
      className={cn(
        'size-3 object-contain',
        invert && 'dark:invert dark:hue-rotate-180'
      )}
    />
  )
}

const clientAgents = new Map<string, ClientMark>([
  ['codex', { name: 'Codex', icon: agentIcon('codex.svg', true) }],
  ['claude', { name: 'Claude Code', icon: agentIcon('claude.svg') }],
  ['claude-desktop', { name: 'Claude Desktop', icon: agentIcon('claude.svg') }],
  ['pi', { name: 'Pi', icon: agentIcon('pi.svg') }],
  ['opencode', { name: 'OpenCode', icon: agentIcon('opencode.svg', true) }],
  ['mcode', { name: 'MiniMax Code', icon: agentIcon('mcode.svg') }],
  ['dsh', { name: 'DeepSeek Harness', icon: agentIcon('dsh.svg') }],
  ['agy', { name: 'Antigravity', icon: agentIcon('agy.svg') }],
  ['grokbuild', { name: 'Grok Build', icon: agentIcon('grokbuild.svg', true) }],
  ['openclaw', { name: 'OpenClaw', icon: agentIcon('openclaw.svg') }],
  ['hermes', { name: 'Hermes', icon: agentIcon('hermes.png') }],
  ['kimi', { name: 'Kimi Code', icon: agentIcon('kimi.svg', true) }],
  ['omp', { name: 'Oh My Pi', icon: agentIcon('omp.svg') }],
  ['workbuddy', { name: 'WorkBuddy', icon: agentIcon('workbuddy.svg') }],
  ['zcode', { name: 'ZCode', icon: agentIcon('zcode.png') }],
  ['gemini', { name: 'Gemini CLI', icon: agentIcon('gemini.svg') }],
  ['copilot', { name: 'Copilot CLI', icon: agentIcon('copilot.svg', true) }],
  [
    'codebuddy',
    { name: 'CodeBuddy CLI', icon: agentIcon('codebuddy.svg', true) },
  ],
  ['qoder', { name: 'Qoder CLI', icon: agentIcon('qoder.svg', true) }],
  ['orca', { name: 'Orca', icon: agentIcon('orca.svg', true) }],
  ['t3-code', { name: 'T3 Code', icon: agentIcon('t3-code.svg', true) }],
  [
    'cherry-studio-mobile',
    {
      name: 'Cherry Studio Mobile',
      icon: <CherryStudio size={12} aria-hidden />,
    },
  ],
  [
    'codex-imagegen-4k',
    { name: 'codex-imagegen-4k', icon: agentIcon('codex-imagegen-4k.svg') },
  ],
  [
    'codex-plus-plus',
    { name: 'CodexPlusPlus', icon: agentIcon('codex-plus-plus.svg') },
  ],
])

function language(
  id: string,
  name: string,
  className: string
): [string, ClientMark] {
  const icon = (
    <svg
      aria-hidden
      className={className}
      fill='currentColor'
      viewBox='0 0 24 24'
    >
      <use href={`/static/agents/sdk-languages.svg#${id}`} />
    </svg>
  )
  return [id, { name, icon }]
}

const sdkLanguages = new Map([
  language('python', 'Python', 'size-3'),
  language('go', 'Go', 'size-4 text-cyan-600 dark:text-cyan-400'),
  language('javascript', 'JavaScript', 'size-3 bg-black text-yellow-400'),
  language('typescript', 'TypeScript', 'size-3 bg-white text-blue-600'),
  language('java', 'Java', 'size-3 text-orange-600 dark:text-orange-400'),
  language('ruby', 'Ruby', 'size-3 text-red-600 dark:text-red-400'),
  language('php', 'PHP', 'size-4 text-indigo-600 dark:text-indigo-400'),
  language('kotlin', 'Kotlin', 'size-3 text-purple-600 dark:text-purple-400'),
  language('swift', 'Swift', 'size-3 text-orange-600 dark:text-orange-400'),
  language('rust', 'Rust', 'size-3 text-foreground'),
  language('dotnet', '.NET', 'size-4 text-violet-600 dark:text-violet-400'),
])

export function getClientMark(props: {
  clientAgent?: string
  sdkLanguage?: string
  isTurbo?: boolean
  isImagine?: boolean
}): ClientMark | undefined {
  if (props.isImagine) return
  const agent = clientAgents.get(props.clientAgent ?? '')
  if (agent || props.isTurbo) return agent
  return sdkLanguages.get(props.sdkLanguage ?? '')
}
