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

export const WELCOME_SPLASH_STORAGE_KEY = 'stx:welcome-splash';

export const WELCOME_SPLASH_FORCE_KEY = 'stx:welcome-splash-force';

export const WELCOME_SPLASH_ATTR = 'data-stx-splash';

export const WELCOME_SPLASH_MAX_AGE_MS = 60_000;

export const WELCOME_SPLASH_COVER_TIMEOUT_MS = 15_000;

export const WELCOME_SPLASH_CURTAIN_MS = 380;

export const welcomeSplashBootScript = `(function(){try{
var k=${JSON.stringify(WELCOME_SPLASH_STORAGE_KEY)};
var raw=sessionStorage.getItem(k);
if(!raw)return;
sessionStorage.removeItem(k);
var age=Date.now()-Number(raw);
var forced=false;
try{forced=localStorage.getItem(${JSON.stringify(WELCOME_SPLASH_FORCE_KEY)})==='1';}catch(e){}
if(!(age>=0&&age<${WELCOME_SPLASH_MAX_AGE_MS}))return;
if(location.pathname===${JSON.stringify(withAppBasePath('/login'))})return;
if(navigator.webdriver&&!forced)return;
var h=document.documentElement;
h.setAttribute(${JSON.stringify(WELCOME_SPLASH_ATTR)},'pending');
setTimeout(function(){h.removeAttribute(${JSON.stringify(WELCOME_SPLASH_ATTR)});},${WELCOME_SPLASH_COVER_TIMEOUT_MS});
}catch(e){}})();`;

export function armWelcomeSplash(now: number = Date.now()): void {
  try {
    sessionStorage.setItem(WELCOME_SPLASH_STORAGE_KEY, String(now));
  } catch {}
}

export function isWelcomeSplashPending(): boolean {
  if (typeof document === 'undefined') {
    return false;
  }
  return document.documentElement.hasAttribute(WELCOME_SPLASH_ATTR);
}

export function releaseWelcomeSplashCover(): void {
  if (typeof document === 'undefined') {
    return;
  }
  document.documentElement.removeAttribute(WELCOME_SPLASH_ATTR);
}

export function beginWelcomeSplashTransition(): Promise<void> {
  armWelcomeSplash();
  if (typeof document === 'undefined') {
    return Promise.resolve();
  }

  const curtain = document.createElement('div');
  curtain.setAttribute('aria-hidden', 'true');
  Object.assign(curtain.style, {
    position: 'fixed',
    top: '0',
    right: '0',
    bottom: '0',
    left: '0',
    zIndex: '2147483647',
    background: '#000',
    opacity: '0',
    pointerEvents: 'auto',
    transition: `opacity ${WELCOME_SPLASH_CURTAIN_MS}ms cubic-bezier(.4,0,.2,1)`,
  });
  document.body.appendChild(curtain);

  return new Promise((resolve) => {
    void curtain.offsetWidth;
    curtain.style.opacity = '1';
    window.setTimeout(resolve, WELCOME_SPLASH_CURTAIN_MS + 20);
  });
}
