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
import { useState, type CSSProperties, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

const API_DEMOS = [
  {
    label: 'Chat',
    endpoint: '/v1/chat/completions',
    headers: ['Authorization: Bearer $API_KEY'],
    request: [
      '"model": "your-model",',
      '"messages": [{ "role": "user", "content": "Hello" }]',
    ],
    response: [
      '"choices": [{',
      '  "message": { "role": "assistant", "content": "Hello!" }',
      '}]',
    ],
    tone: '#366541',
    toneSoft: '#d8efdc',
  },
  {
    label: 'Responses',
    endpoint: '/v1/responses',
    headers: ['Authorization: Bearer $API_KEY'],
    request: ['"model": "your-model",', '"input": "Hello"'],
    response: [
      '"output": [{',
      '  "type": "message",',
      '  "content": [{ "type": "output_text", "text": "Hello!" }]',
      '}]',
    ],
    tone: '#92561f',
    toneSoft: '#fce4cf',
  },
  {
    label: 'Claude',
    endpoint: '/v1/messages',
    headers: ['x-api-key: $API_KEY', 'anthropic-version: 2023-06-01'],
    request: [
      '"model": "your-model",',
      '"max_tokens": 1024,',
      '"messages": [{ "role": "user", "content": "Hello" }]',
    ],
    response: [
      '"role": "assistant",',
      '"content": [{ "type": "text", "text": "Hello!" }]',
    ],
    tone: '#246784',
    toneSoft: '#def0fa',
  },
  {
    label: 'Gemini',
    endpoint: '/v1beta/models/{model}:generateContent',
    headers: ['x-goog-api-key: $API_KEY'],
    request: [
      '"contents": [{',
      '  "role": "user",',
      '  "parts": [{ "text": "Hello" }]',
      '}]',
    ],
    response: [
      '"candidates": [{',
      '  "content": { "parts": [{ "text": "Hello!" }] }',
      '}]',
    ],
    tone: '#096962',
    toneSoft: '#c9eee9',
  },
]

export function HeroTerminalDemo(props: { className?: string }) {
  const { t } = useTranslation()
  const [activeIndex, setActiveIndex] = useState(0)
  const demo = API_DEMOS[activeIndex]

  return (
    <div className={cn('home-terminal-wrap', props.className)}>
      <div
        className='home-terminal-card'
        style={
          { '--tone': demo.tone, '--tone-soft': demo.toneSoft } as CSSProperties
        }
      >
        <div
          className='home-tab-strip'
          role='group'
          aria-label={`${t('API')} ${t('Example')}`}
        >
          {API_DEMOS.map((item, index) => {
            const isActive = index === activeIndex
            return (
              <Button
                key={item.label}
                variant='ghost'
                aria-pressed={isActive}
                onClick={() => setActiveIndex(index)}
                className={cn('home-api-tab', isActive && 'active')}
              >
                {item.label}
              </Button>
            )
          })}
          <span className='home-terminal-label' aria-hidden='true'>
            {t('API')} {t('Example')}
          </span>
        </div>
        <div className='home-endpoint-row'>
          <span className='home-method'>POST</span>
          <code className='home-endpoint' aria-live='polite'>
            {demo.endpoint}
          </code>
          <CopyButton
            value={demo.endpoint}
            tooltip={t('Copy endpoint path')}
            className='home-copy-path ms-auto size-11'
          />
        </div>
        <div className='home-terminal-body'>
          <div className='home-code-panel'>
            <span className='home-section-label'>{t('Request')}</span>
            <pre>
              <code>
                <span className='code-command'>curl</span>{' '}
                <span className='code-flag'>-X POST</span>{' '}
                <span className='code-string'>
                  &quot;$BASE_URL{demo.endpoint}&quot;
                </span>
                {['Content-Type: application/json', ...demo.headers].map(
                  (header) => (
                    <span key={header}>
                      {' \\\n  '}
                      <span className='code-flag'>-H</span>{' '}
                      <span className='code-string'>&quot;{header}&quot;</span>
                    </span>
                  )
                )}
                {' \\\n  '}
                <span className='code-flag'>-d</span>
                {" '{\n"}
                {demo.request.map((line) => (
                  <span key={line}>
                    {'    '}
                    {highlightJson(line)}
                    {'\n'}
                  </span>
                ))}
                {"  }'"}
              </code>
            </pre>
          </div>
          <div className='home-code-panel home-response-panel'>
            <span className='home-section-label'>
              {t('Response')}
              <span className='home-terminal-status'>200 OK</span>
            </span>
            <pre>
              <code>
                {'{\n'}
                {demo.response.map((line) => (
                  <span key={line}>
                    {'  '}
                    {highlightJson(line)}
                    {'\n'}
                  </span>
                ))}
                {'}'}
              </code>
            </pre>
          </div>
        </div>
      </div>
    </div>
  )
}

function highlightJson(line: string): ReactNode {
  return Array.from(line.matchAll(/"[^"]*"|[^"]+/g), (match) => {
    const text = match[0]
    let className = 'code-muted'
    if (text.startsWith('"')) {
      const next = line.slice(match.index + text.length).trimStart()
      className = next.startsWith(':') ? 'code-flag' : 'code-string'
    }
    return (
      <span key={match.index} className={className}>
        {text}
      </span>
    )
  })
}
