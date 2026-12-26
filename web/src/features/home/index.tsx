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
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import { SkipToMain } from '@/components/skip-to-main'
import { useTheme } from '@/context/theme-provider'
import { isLikelyHtml } from '@/lib/content-format'
import { useAuthStore } from '@/stores/auth-store'

import {
  CTA,
  Features,
  Hero,
  HomeFooter,
  HowItWorks,
  Stats,
} from './components'
import { HeroTerminalDemo } from './components/hero-terminal-demo'
import { useHomePageContent } from './hooks'

const RichContent = lazy(() =>
  import('@/components/rich-content').then((module) => ({
    default: module.RichContent,
  }))
)

export function Home() {
  const { i18n, t } = useTranslation()
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const [animateBackground, setAnimateBackground] = useState(true)
  const { resolvedTheme } = useTheme()
  const { auth } = useAuthStore()
  const isAuthenticated = !!auth.user
  const { content, isLoaded, isUrl } = useHomePageContent()

  const syncIframePreferences = useCallback(() => {
    try {
      iframeRef.current?.contentWindow?.postMessage(
        { themeMode: resolvedTheme },
        '*'
      )
      iframeRef.current?.contentWindow?.postMessage(
        { lang: i18n.language },
        '*'
      )
    } catch {
      // Cross-origin frames may reject access while navigating.
    }
  }, [i18n.language, resolvedTheme])

  useEffect(() => {
    if (isUrl) {
      syncIframePreferences()
    }
  }, [isUrl, syncIframePreferences])

  const loadingFallback = (
    <main className='ai-cove-home flex min-h-[100dvh] items-center justify-center'>
      <div className='text-muted-foreground'>{t('Loading...')}</div>
    </main>
  )

  if (!isLoaded) {
    return (
      <PublicLayout
        showMainContainer={false}
        headerProps={{
          className: 'ai-cove-landing-header',
          siteName: 'AI Cove',
        }}
      >
        <main className='ai-cove-home flex min-h-[100dvh] items-center justify-center'>
          <div className='text-muted-foreground'>{t('Loading...')}</div>
        </main>
      </PublicLayout>
    )
  }

  if (content) {
    if (isUrl) {
      return (
        <PublicLayout showMainContainer={false}>
          {/*
            allow-top-navigation-by-user-activation: the custom home page URL is
            admin-configured (trusted); this lets its target="_top" nav/menu links
            navigate the top-level window on user click. The default sandbox blocks
            this on desktop, while some mobile browsers allow it via allow-popups,
            causing inconsistent behavior. This token only permits user-activated
            top-level navigation and does NOT grant same-origin access.
          */}
          <iframe
            ref={iframeRef}
            src={content}
            className='h-screen w-full border-none'
            title={t('Custom Home Page')}
            sandbox='allow-forms allow-popups allow-popups-to-escape-sandbox allow-scripts allow-top-navigation-by-user-activation'
            onLoad={syncIframePreferences}
          />
        </PublicLayout>
      )
    }

    const contentIsHtml = isLikelyHtml(content)

    if (contentIsHtml) {
      return (
        <PublicLayout showMainContainer={false}>
          <Suspense fallback={loadingFallback}>
            <RichContent
              mode='html'
              htmlVariant='isolated'
              content={content}
              className='custom-home-content'
            />
          </Suspense>
        </PublicLayout>
      )
    }

    return (
      <PublicLayout>
        <div className='mx-auto max-w-6xl px-4 py-8'>
          <Suspense fallback={loadingFallback}>
            <RichContent
              mode='markdown'
              content={content}
              className='custom-home-content'
            />
          </Suspense>
        </div>
      </PublicLayout>
    )
  }

  return (
    <>
      <div className='home-skip'>
        <SkipToMain />
      </div>
      <PublicLayout
        showMainContainer={false}
        headerProps={{
          className: 'ai-cove-landing-header',
          siteName: 'AI Cove',
        }}
      >
        <main id='content' tabIndex={-1} className='ai-cove-home'>
          <Hero
            isAuthenticated={isAuthenticated}
            animateBackground={animateBackground}
            onAnimationChange={setAnimateBackground}
          />
          <section
            className='home-examples'
            aria-label={t('Request & Response')}
          >
            <div className='wrap'>
              <HeroTerminalDemo />
            </div>
            <Stats />
          </section>
          <Features />
          <section
            id='how-it-works'
            className='home-section home-shell home-guide'
            aria-labelledby='how-title'
          >
            <HowItWorks />
            <CTA isAuthenticated={isAuthenticated} />
          </section>
        </main>
        <HomeFooter animateBackground={animateBackground} />
      </PublicLayout>
    </>
  )
}
