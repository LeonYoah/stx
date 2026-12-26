/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import {withAppBasePath} from '@/lib/app-path';
import type {Metadata} from 'next';
import Script from 'next/script';
import {Toaster} from '@/components/ui/sonner';
import {TooltipProvider} from '@/components/ui/tooltip';
import {ThemeProvider} from '@/components/common/layout/ThemeProvider';
import {I18nProvider} from '@/lib/i18n';
import {WelcomeSplash} from '@/components/common/splash/WelcomeSplash';
import {RuntimeVersionGuard} from '@/components/common/runtime-version/RuntimeVersionGuard';
import {welcomeSplashBootScript} from '@/lib/welcome-splash';
import '@fontsource-variable/inter/index.css';
import '@fontsource-variable/noto-sans-sc/index.css';
import '@fontsource-variable/jetbrains-mono/index.css';
import './globals.css';
import '@/components/arc/foundation.css';

export const metadata: Metadata = {
  title: {
    template: '%s - STX',
    default: 'STX',
  },
  description: 'STX，Apache SeaTunnel 一站式运维管理平台',
  manifest: withAppBasePath('/favicon/site.webmanifest'),
  icons: {
    icon: [
      {
        url: withAppBasePath('/favicon/favicon-16x16.png?v=qingluan-2'),
        sizes: '16x16',
        type: 'image/png',
      },
      {
        url: withAppBasePath('/favicon/favicon-32x32.png?v=qingluan-2'),
        sizes: '32x32',
        type: 'image/png',
      },
      {
        url: withAppBasePath('/favicon.ico?v=qingluan-2'),
        sizes: 'any',
      },
    ],
    shortcut: withAppBasePath('/favicon.ico?v=qingluan-2'),
    apple: [
      {
        url: withAppBasePath('/favicon/apple-touch-icon.png?v=qingluan-2'),
        sizes: '180x180',
        type: 'image/png',
      },
    ],
  },
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html
      lang='zh-CN'
      data-theme='dark'
      className='hide-scrollbar font-sans'
      suppressHydrationWarning
    >
      <head>
        <script dangerouslySetInnerHTML={{__html: welcomeSplashBootScript}} />
        <Script
          id='input-modality-tracker'
          strategy='beforeInteractive'
          dangerouslySetInnerHTML={{
            __html: `(function(){var d=document.documentElement;d.dataset.inputModality="pointer";addEventListener("pointerdown",function(){d.dataset.inputModality="pointer"},true);addEventListener("keydown",function(){d.dataset.inputModality="keyboard"},true)})()`,
          }}
        />
      </head>
      <body
        className='hide-scrollbar font-sans antialiased'
        suppressHydrationWarning
      >
        <I18nProvider>
          <ThemeProvider
            attribute='class'
            defaultTheme='dark'
            enableSystem={false}
            disableTransitionOnChange
          >
            <TooltipProvider delayDuration={500} skipDelayDuration={400}>
              {children}
              <Toaster />
              <RuntimeVersionGuard />
              <WelcomeSplash />
            </TooltipProvider>
          </ThemeProvider>
        </I18nProvider>
      </body>
    </html>
  );
}
