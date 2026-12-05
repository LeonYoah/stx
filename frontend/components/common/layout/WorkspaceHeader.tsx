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

'use client';

import React, {useRef} from 'react';
import Link from 'next/link';
import {ChevronRight} from 'lucide-react';
import gsap from 'gsap';
import {useGSAP} from '@gsap/react';
import {cn} from '@/lib/utils';
import {shouldReduceMotion} from '@/lib/animations/gsap-motion';
import {MODULE_ICONS, type ModuleIconKey} from '@/components/icons/semantic';

export interface BreadcrumbItem {
  label: React.ReactNode;
  href?: string;
  onClick?: () => void;
}

export interface WorkspaceHeaderProps {
  breadcrumbs?: BreadcrumbItem[];
  icon?: React.ReactNode;
  iconKey?: ModuleIconKey;
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  badge?: React.ReactNode;
  tabs?: React.ReactNode;
  actions?: React.ReactNode;
  iconTint?: boolean;
  className?: string;
}

export function WorkspaceHeader({
  breadcrumbs,
  icon,
  iconKey,
  title,
  subtitle,
  badge,
  tabs,
  actions,
  iconTint = true,
  className,
}: WorkspaceHeaderProps) {
  const ResolvedModuleIcon = iconKey ? MODULE_ICONS[iconKey].icon : null;
  const resolvedIcon = icon ?? (ResolvedModuleIcon ? <ResolvedModuleIcon /> : null);
  const resolvedIconTint = iconKey ? MODULE_ICONS[iconKey].iconTint : iconTint;
  const containerRef = useRef<HTMLDivElement>(null);

  useGSAP(
    () => {
      if (shouldReduceMotion()) {
        return;
      }
      const el = containerRef.current;
      if (!el) {
        return;
      }
      gsap.from(el, {
        opacity: 0,
        y: -6,
        duration: 0.28,
        ease: 'power2.out',
        clearProps: 'opacity,transform',
      });
    },
    {scope: containerRef},
  );

  return (
    <div
      ref={containerRef}
      className={cn('workspace-header-content flex flex-col gap-1.5', className)}
    >
      {breadcrumbs && breadcrumbs.length > 0 && (
        <nav
          aria-label='breadcrumb'
          className='flex items-center gap-1.5 text-xs text-muted-foreground'
        >
          {breadcrumbs.map((item, index) => {
            const isLast = index === breadcrumbs.length - 1;
            return (
              <React.Fragment key={index}>
                {index > 0 && (
                  <ChevronRight
                    className='size-3.5 shrink-0 opacity-40'
                    aria-hidden='true'
                  />
                )}
                {item.href && !isLast ? (
                  <Link
                    href={item.href}
                    className='hover:text-foreground transition-colors hover:underline'
                  >
                    {item.label}
                  </Link>
                ) : item.onClick && !isLast ? (
                  <button
                    type='button'
                    onClick={item.onClick}
                    className='hover:text-foreground transition-colors hover:underline cursor-pointer'
                  >
                    {item.label}
                  </button>
                ) : (
                  <span
                    className={cn(
                      'truncate max-w-[260px]',
                      isLast && 'text-foreground font-medium',
                    )}
                  >
                    {item.label}
                  </span>
                )}
              </React.Fragment>
            );
          })}
        </nav>
      )}

      <div className='flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between'>
        <div className='flex items-center gap-2.5'>
          {resolvedIcon ? (
            resolvedIconTint ? (
              <div className='flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary ring-1 ring-primary/20 shadow-2xs [&_svg]:size-5'>
                {resolvedIcon}
              </div>
            ) : (
              <div className='size-8 shrink-0 [&_img]:size-full [&_img]:object-contain'>
                {resolvedIcon}
              </div>
            )
          ) : null}
          <div>
            <div className='flex flex-wrap items-center gap-2.5'>
              <h1 className='text-lg font-bold leading-tight tracking-tight text-foreground'>
                {title}
              </h1>
              {badge}
              {tabs}
            </div>
            {subtitle && (
              <div className='mt-0.5 text-xs text-muted-foreground'>{subtitle}</div>
            )}
          </div>
        </div>

        {actions && (
          <div className='flex flex-wrap items-center gap-2'>{actions}</div>
        )}
      </div>
    </div>
  );
}
