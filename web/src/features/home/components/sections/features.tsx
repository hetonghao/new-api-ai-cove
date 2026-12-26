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
import ClaudeCodeIcon from '@lobehub/icons/es/ClaudeCode/components/Color'
import CodexIcon from '@lobehub/icons/es/Codex/components/Color'
import GeminiIcon from '@lobehub/icons/es/Gemini/components/Color'
import OpenClawIcon from '@lobehub/icons/es/OpenClaw/components/Color'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'

export function Features() {
  const { t } = useTranslation()
  const ecosystemTools = [
    {
      title: 'Codex',
      description: t(
        'OpenAI coding agent for larger refactors, bug fixes, and tests across real repositories.'
      ),
      badge: t('OpenAI official'),
      icon: CodexIcon,
    },
    {
      title: 'Claude Code',
      description: t(
        'Anthropic official CLI with Extended Thinking support for code work that needs deeper reasoning.'
      ),
      badge: t('Anthropic official'),
      icon: ClaudeCodeIcon,
    },
    {
      title: 'OpenClaw',
      description: t(
        'Open-source local AI assistant that can execute tasks on your computer through chat, not just respond.'
      ),
      badge: t('Open source · local runtime'),
      icon: OpenClawIcon,
    },
    {
      title: 'Gemini CLI',
      description: t(
        'Google open-source terminal agent for coding, debugging, and workflow automation from the command line.'
      ),
      badge: t('Google open source'),
      icon: GeminiIcon,
    },
  ]

  const proofRows = [
    {
      num: '01',
      title: t('Stable access'),
      description: t(
        'Keep local tools and CI on the same compatible API contract without changing your client workflow.'
      ),
      tone: '#8a6f2a',
    },
    {
      num: '02',
      title: t('Highly available routing'),
      description: t(
        'Health checks, fallback order, and grouped channels keep critical requests moving.'
      ),
      tone: '#5f895c',
    },
    {
      num: '03',
      title: t('Simple integration'),
      description: t(
        'Change the Base URL, keep your client code, and route through OpenAI-compatible APIs.'
      ),
      tone: '#2d6e89',
    },
    {
      num: '04',
      title: t('Full compatibility'),
      description: t(
        'Preserve common model behaviors across Chat, Responses, Claude, Gemini, and image workflows.'
      ),
      tone: '#6e5e9e',
    },
  ]

  return (
    <section className='home-section home-shell home-features' id='features'>
      <div className='ecosystem-head'>
        <div>
          <div className='home-kicker'>
            {t('Use AI Cove in your coding tools')}
          </div>
          <h2>
            {t('Built for developers,')} <em>{t('designed for scale')}</em>
          </h2>
        </div>
        <p className='note'>
          {t(
            'One compatible endpoint keeps local assistants, official CLIs, and coding agents aligned.'
          )}
        </p>
      </div>
      <div className='ecosystem-grid'>
        {ecosystemTools.map((tool) => {
          const Icon = tool.icon
          return (
            <article className='eco-tool' key={tool.title}>
              <h3 className='eco-tool-title'>
                <span className='eco-tool-icon' aria-hidden='true'>
                  <Icon size={34} />
                </span>
                {tool.title}
              </h3>
              <p>{tool.description}</p>
              <span className='eco-badge'>{tool.badge}</span>
            </article>
          )
        })}
      </div>

      <hr className='home-core-rule' aria-hidden='true' />

      <AnimateInView className='home-core-block'>
        <div className='proof-spread'>
          <header className='proof-head'>
            <div className='home-kicker'>{t('Usage value')}</div>
            <h3>
              {t(
                'Unlock your coding throughput and let frontier AI write with you'
              )}
            </h3>
            <p className='lede'>
              {t('Four reasons developers ship faster on AI Cove.')}
            </p>
          </header>

          <ol className='proof-list' aria-label={t('Usage value')}>
            {proofRows.map((row) => (
              <li
                className='proof-row'
                key={row.num}
                style={{ '--tone-dark': row.tone } as React.CSSProperties}
              >
                <span className='row-num'>{row.num}</span>
                <div className='row-content'>
                  <div className='row-line'>
                    <strong>{row.title}</strong>
                    <span className='row-leader' aria-hidden='true' />
                  </div>
                  <p>{row.description}</p>
                </div>
              </li>
            ))}
          </ol>
        </div>
      </AnimateInView>
    </section>
  )
}
