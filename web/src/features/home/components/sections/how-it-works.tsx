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
import { Activity, KeyRound, PlugZap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      num: '01',
      title: t('Create API Key'),
      desc: t('Create a key for your app or coding tool in the dashboard.'),
      toneSoft: 'var(--home-peach-soft)',
      toneLine: 'rgba(245, 184, 133, 0.55)',
      tone: '#8a5a2a',
      icon: <KeyRound />,
    },
    {
      num: '02',
      title: t('Configure your client'),
      desc: t('Set the Base URL and API key, then choose a model.'),
      toneSoft: 'var(--home-sky-soft)',
      toneLine: 'rgba(179, 212, 232, 0.6)',
      tone: '#2d6e89',
      icon: <PlugZap />,
    },
    {
      num: '03',
      title: t('Check usage'),
      desc: t('Send a request and check its cost in the usage logs.'),
      toneSoft: 'var(--home-sage-soft)',
      toneLine: 'rgba(158, 199, 158, 0.6)',
      tone: '#5f895c',
      icon: <Activity />,
    },
  ]

  return (
    <>
      <div className='home-section-head center'>
        <h2 id='how-title'>{t('Three steps to get started')}</h2>
      </div>

      <ol className='home-steps-flow'>
        {steps.map((step) => (
          <li
            key={step.num}
            className='home-step-card'
            style={
              {
                '--step-soft': step.toneSoft,
                '--step-line': step.toneLine,
                '--step-tone': step.tone,
              } as React.CSSProperties
            }
          >
            <div className='step-icon' aria-hidden='true'>
              {step.icon}
            </div>
            <span className='step-tag'>
              {t('Step {{number}}', { number: step.num })}
            </span>
            <h3>{step.title}</h3>
            <p>{step.desc}</p>
          </li>
        ))}
      </ol>
    </>
  )
}
