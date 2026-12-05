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

import {useState, useEffect, useMemo, useCallback, memo} from 'react';
import {useTranslations} from 'next-intl';
import {usePathname} from 'next/navigation';
import {FloatingDock} from '@/components/ui/floating-dock';
import {BarChart3, Check, Github} from 'lucide-react';
import {
  AnimatedArrowUpCircleIcon,
  AnimatedGlobeIcon as Globe,
  AnimatedLogOutIcon,
  AnimatedUserIcon,
} from '@/components/icons/animated';
import {useThemeUtils} from '@/hooks/use-theme-utils';
import {useAuth} from '@/hooks/use-auth';
import {useOnboardingOptional} from '@/components/common/onboarding/OnboardingContext';
import {CountingNumber} from '@/components/animate-ui/text/counting-number';
import {Button} from '@/components/ui/button';
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import {useRouter} from 'next/navigation';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import Link from 'next/link';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import {Avatar, AvatarFallback, AvatarImage} from '@/components/ui/avatar';
import {TrustLevel} from '@/lib/services/core';
import {useLocale, locales, localeNames, Locale} from '@/lib/i18n';
import services from '@/lib/services';
import {MODULE_ICONS} from '@/components/icons/semantic';
import {
  FOLLOW_BROWSER_TIMEZONE,
  getBrowserTimezone,
  isValidTimezone,
  listTimezones,
  resolveDisplayTimezone,
  setUserTimezonePreference,
} from '@/lib/timezone';

const IconOptions = {
  className: 'size-[78%]',
} as const;

const DashboardIcon = MODULE_ICONS.dashboard.animatedIcon;
const WorkbenchIcon = MODULE_ICONS.workbench.animatedIcon;
const ClustersIcon = MODULE_ICONS.clusters.animatedIcon;
const PackagesIcon = MODULE_ICONS.packages.animatedIcon;
const MonitoringIcon = MODULE_ICONS.monitoring.animatedIcon;
const AuditIcon = MODULE_ICONS.audit.animatedIcon;
const UsersIcon = MODULE_ICONS.users.animatedIcon;

const DockIcons = {
  user: <AnimatedUserIcon {...IconOptions} />,
  users: <UsersIcon {...IconOptions} />,
  layers: <ClustersIcon {...IconOptions} />,
  scrollText: <AuditIcon {...IconOptions} />,
  package: <PackagesIcon {...IconOptions} />,
  workbench: <WorkbenchIcon {...IconOptions} />,
  dashboard: <DashboardIcon className='size-full object-contain' />,
  monitoring: <MonitoringIcon {...IconOptions} />,
  divider: <div />,
};

export const ProfileButton = memo(() => {
  const themeUtils = useThemeUtils();
  const router = useRouter();
  const {user, isLoading, logout, checkAuthStatus} = useAuth();
  const onboarding = useOnboardingOptional();
  const {locale, syncLocale} = useLocale();
  const [open, setOpen] = useState(false);
  const [upgradeArmed, setUpgradeArmed] = useState(false);
  const [mounted, setMounted] = useState(false);
  const [emailDraft, setEmailDraft] = useState('');
  const [savingEmail, setSavingEmail] = useState(false);
  const [emailError, setEmailError] = useState<string | null>(null);
  const [emailSaved, setEmailSaved] = useState(false);
  const [languageDraft, setLanguageDraft] = useState<Locale>('zh');
  const [savingLanguage, setSavingLanguage] = useState(false);
  const [languageError, setLanguageError] = useState<string | null>(null);
  const [languageSaved, setLanguageSaved] = useState(false);
  const [timezoneDraft, setTimezoneDraft] = useState<string>(FOLLOW_BROWSER_TIMEZONE);
  const [savingTimezone, setSavingTimezone] = useState(false);
  const [timezoneError, setTimezoneError] = useState<string | null>(null);
  const [timezoneSaved, setTimezoneSaved] = useState(false);
  const timezoneOptions = useMemo(() => listTimezones(), []);
  const [serverVersion, setServerVersion] = useState<string | null>(null);
  const [serverBuildTime, setServerBuildTime] = useState<string | null>(null);
  const [serverGitCommit, setServerGitCommit] = useState<string | null>(null);
  const t = useTranslations('profile');

  useEffect(() => {
    setMounted(true);
  }, []);

  useEffect(() => {
    if (!open) {
      setUpgradeArmed(false);
      return;
    }
    const timer = window.setTimeout(() => setUpgradeArmed(true), 350);
    return () => window.clearTimeout(timer);
  }, [open]);

  useEffect(() => {
    if (!mounted) {
      return;
    }
    let cancelled = false;
    services.capability
      .getVersion()
      .then((info) => {
        if (cancelled) {
          return;
        }
        setServerVersion(info.version || null);
        setServerBuildTime(
          info.build_time && info.build_time !== 'unknown' ? info.build_time : null,
        );
        setServerGitCommit(
          info.git_commit && info.git_commit !== 'unknown' ? info.git_commit : null,
        );
      })
      .catch(() => {
        if (!cancelled) {
          setServerVersion(null);
          setServerBuildTime(null);
          setServerGitCommit(null);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [mounted]);

  useEffect(() => {
    setEmailDraft(user?.email || '');
    setEmailError(null);
    setEmailSaved(false);
    const nextLanguage =
      user?.language && locales.includes(user.language as Locale)
        ? (user.language as Locale)
        : locale;
    setLanguageDraft(nextLanguage);
    setLanguageError(null);
    setLanguageSaved(false);
    setTimezoneDraft(user?.timezone || FOLLOW_BROWSER_TIMEZONE);
    setTimezoneError(null);
    setTimezoneSaved(false);
  }, [locale, user?.email, user?.id, user?.language, user?.timezone]);

  useEffect(() => {
    if (!mounted || !user?.language) {
      return;
    }
    if (!locales.includes(user.language as Locale)) {
      return;
    }
    syncLocale(user.language as Locale);
  }, [mounted, syncLocale, user?.language]);

  const getTrustLevelText = (level: number): string => {
    switch (level) {
      case TrustLevel.NEW_USER:
        return t('trustLevel.newUser');
      case TrustLevel.BASIC_USER:
        return t('trustLevel.basicUser');
      case TrustLevel.USER:
        return t('trustLevel.member');
      case TrustLevel.ACTIVE_USER:
        return t('trustLevel.activeUser');
      case TrustLevel.LEADER:
        return t('trustLevel.leader');
      default:
        return t('unknown');
    }
  };

  const handleLogout = () => {
    logout('/login').catch((error) => {
      console.error('登出失败:', error);
    });
  };

  const handleCheckUpdate = useCallback(() => {
    if (!user?.is_admin || !upgradeArmed) {
      return;
    }
    setOpen(false);
    router.push('/system-upgrade');
  }, [router, upgradeArmed, user?.is_admin]);

  const handleSaveEmail = async () => {
    if (!user) {
      return;
    }

    const nextEmail = emailDraft.trim();
    if (!nextEmail) {
      setEmailError(t('emailRequired'));
      return;
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(nextEmail)) {
      setEmailError(t('invalidEmail'));
      return;
    }

    try {
      setSavingEmail(true);
      setEmailError(null);
      await services.auth.updateProfile({email: nextEmail});
      await checkAuthStatus(true);
      setEmailSaved(true);
    } catch (error) {
      setEmailError(
        error instanceof Error ? error.message : t('emailSaveFailed'),
      );
      setEmailSaved(false);
    } finally {
      setSavingEmail(false);
    }
  };

  const handleSaveLanguage = async () => {
    if (!user) {
      return;
    }
    const nextLanguage = languageDraft;
    if (!locales.includes(nextLanguage)) {
      setLanguageError(t('languageInvalid'));
      return;
    }

    try {
      setSavingLanguage(true);
      setLanguageError(null);
      await services.auth.updateProfile({language: nextLanguage});
      syncLocale(nextLanguage);
      await checkAuthStatus(true);
      setLanguageSaved(true);
    } catch (error) {
      setLanguageError(
        error instanceof Error ? error.message : t('languageSaveFailed'),
      );
      setLanguageSaved(false);
    } finally {
      setSavingLanguage(false);
    }
  };

  const handleSaveTimezone = async () => {
    if (!user) {
      return;
    }
    if (timezoneDraft && !isValidTimezone(timezoneDraft)) {
      setTimezoneError(t('timezoneInvalid'));
      return;
    }
    try {
      setSavingTimezone(true);
      setTimezoneError(null);
      await services.auth.updateProfile({timezone: timezoneDraft});
      setUserTimezonePreference(timezoneDraft);
      setTimezoneSaved(true);
      window.location.reload();
    } catch (error) {
      setTimezoneError(
        error instanceof Error ? error.message : t('timezoneSaveFailed'),
      );
      setTimezoneSaved(false);
    } finally {
      setSavingTimezone(false);
    }
  };

  const triggerButton = (
    <button
      type='button'
      data-testid='profile-dock-trigger'
      aria-label={t('title')}
      className='w-full h-full flex items-center justify-center cursor-pointer rounded transition-colors bg-transparent border-0 p-0'
      onClick={(event) => {
        event.stopPropagation();
        if (!mounted) {
          setOpen(true);
        }
      }}
    >
      <AnimatedUserIcon className='size-[78%]' />
    </button>
  );

  if (!mounted) {
    return triggerButton;
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>{triggerButton}</DialogTrigger>
      <DialogContent
        className='sm:max-w-md max-h-[min(85vh,720px)] overflow-y-auto'
        data-testid='profile-dialog'
        onOpenAutoFocus={(event) => {
          event.preventDefault();
        }}
      >
        <DialogHeader>
          <DialogTitle>{t('title')}</DialogTitle>
          <DialogDescription className='text-xs font-mono tabular-nums'>
            STX {serverVersion ? `v${serverVersion}` : t('versionUnavailable')}
            {serverGitCommit ? ` · ${serverGitCommit}` : null}
          </DialogDescription>
        </DialogHeader>
        <div className='space-y-4'>
          {!isLoading && user && (
            <>
              <div className='bg-muted/20 rounded-lg p-4 space-y-4'>
                <div className='flex items-center justify-between gap-3'>
                  <div className='flex items-center gap-3 flex-1 min-w-0'>
                    <Avatar className='h-12 w-12 rounded-full ring-2 ring-background'>
                      <AvatarImage src={user.avatar_url} alt={user.username} />
                      <AvatarFallback className='rounded-lg bg-primary/10 text-primary font-medium'>
                        CN
                      </AvatarFallback>
                    </Avatar>
                    <div className='flex-1 min-w-0'>
                      <div className='font-semibold truncate'>
                        {user.username}
                      </div>
                      {user.nickname && (
                        <div className='text-sm text-muted-foreground truncate'>
                          {user.nickname}
                        </div>
                      )}
                      <div className='text-xs text-muted-foreground mt-1 flex items-center gap-2'>
                        <span>
                          {user.trust_level !== undefined
                            ? getTrustLevelText(user.trust_level)
                            : t('unknown')}
                        </span>
                        <span>•</span>
                        <span>{user.id}</span>
                      </div>
                    </div>
                  </div>
                  <Button
                    onClick={handleLogout}
                    variant='destructive'
                    size='sm'
                    className='shrink-0'
                  >
                    <AnimatedLogOutIcon className='w-4 h-4 mr-1' />
                    {t('logout')}
                  </Button>
                </div>
              </div>

              {user.score !== undefined && (
                <div>
                  <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                    {t('communityScore')}
                  </h4>
                  <div className='text-lg font-bold text-primary flex items-center gap-2'>
                    <BarChart3 className='h-4 w-4 text-primary' />
                    <CountingNumber
                      number={user.score || 0}
                      fromNumber={0}
                      inView={true}
                      transition={{stiffness: 200, damping: 25}}
                    />
                  </div>
                </div>
              )}

              <div>
                <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                  {t('emailSettings')}
                </h4>
                <div className='space-y-2'>
                  <Label htmlFor='profile-email'>{t('emailLabel')}</Label>
                  <div className='flex items-center gap-2'>
                    <Input
                      id='profile-email'
                      type='email'
                      value={emailDraft}
                      placeholder={t('emailPlaceholder')}
                      onChange={(event) => {
                        setEmailDraft(event.target.value);
                        setEmailError(null);
                        setEmailSaved(false);
                      }}
                      disabled={savingEmail}
                    />
                    <Button
                      type='button'
                      size='sm'
                      onClick={handleSaveEmail}
                      disabled={
                        savingEmail ||
                        !user ||
                        emailDraft.trim() === (user.email || '').trim()
                      }
                    >
                      {savingEmail ? t('savingEmail') : t('saveEmail')}
                    </Button>
                  </div>
                  {emailError ? (
                    <p className='text-xs text-destructive'>{emailError}</p>
                  ) : null}
                  {!emailError && emailSaved ? (
                    <p className='text-xs text-emerald-600'>
                      {t('emailSaved')}
                    </p>
                  ) : null}
                </div>
              </div>
            </>
          )}

          {mounted && (
            <div>
              <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                {t('themeSettings')}
              </h4>
              <div className='flex items-center justify-between'>
                <button
                  type='button'
                  onClick={themeUtils.toggle}
                  className='flex items-center gap-2 px-3 py-2 rounded-md bg-muted/50 hover:bg-muted/80 transition-colors'
                >
                  {themeUtils.getIcon('h-4 w-4')}
                  <span className='text-sm'>{themeUtils.getAction()}</span>
                </button>
              </div>
            </div>
          )}

          {mounted && (
            <div>
              <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                {t('languageSettings')}
              </h4>
              <div className='flex items-center gap-2'>
                {locales.map((loc) => (
                  <button
                    type='button'
                    key={loc}
                    onClick={() => {
                      setLanguageDraft(loc as Locale);
                      setLanguageError(null);
                      setLanguageSaved(false);
                    }}
                    className={`flex items-center gap-2 px-3 py-2 rounded-md transition-colors ${
                      languageDraft === loc
                        ? 'bg-primary/10 text-primary border border-primary/30'
                        : 'bg-muted/50 hover:bg-muted/80'
                    }`}
                    disabled={savingLanguage}
                  >
                    <Globe className='h-4 w-4' />
                    <span className='text-sm'>
                      {localeNames[loc as Locale]}
                    </span>
                    {languageDraft === loc && <Check className='size-3.5' />}
                  </button>
                ))}
              </div>
              <div className='mt-3 flex items-center gap-2'>
                <Button
                  type='button'
                  size='sm'
                  onClick={handleSaveLanguage}
                  disabled={
                    savingLanguage ||
                    !user ||
                    languageDraft === (user.language || locale)
                  }
                >
                  {savingLanguage ? t('savingLanguage') : t('saveLanguage')}
                </Button>
                {languageError ? (
                  <p className='text-xs text-destructive'>{languageError}</p>
                ) : null}
                {!languageError && languageSaved ? (
                  <p className='text-xs text-emerald-600'>
                    {t('languageSaved')}
                  </p>
                ) : null}
              </div>
            </div>
          )}

          {mounted && (
            <div>
              <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                {t('timezoneSettings')}
              </h4>
              <select
                aria-label={t('timezoneSettings')}
                data-testid='profile-timezone-select'
                className='w-full h-9 rounded-md border bg-background px-2 text-sm'
                value={timezoneDraft}
                disabled={savingTimezone}
                onChange={(event) => {
                  setTimezoneDraft(event.target.value);
                  setTimezoneError(null);
                  setTimezoneSaved(false);
                }}
              >
                <option value={FOLLOW_BROWSER_TIMEZONE}>
                  {t('timezoneFollowBrowser', {timezone: getBrowserTimezone()})}
                </option>
                {timezoneOptions.map((tz) => (
                  <option key={tz} value={tz}>
                    {tz}
                  </option>
                ))}
              </select>
              <p className='mt-2 text-xs text-muted-foreground'>
                {t('timezoneHint', {
                  current: resolveDisplayTimezone(),
                  system: user?.system_timezone || '-',
                })}
              </p>
              <div className='mt-3 flex items-center gap-2'>
                <Button
                  type='button'
                  size='sm'
                  onClick={handleSaveTimezone}
                  disabled={
                    savingTimezone ||
                    !user ||
                    timezoneDraft === (user.timezone || FOLLOW_BROWSER_TIMEZONE)
                  }
                >
                  {savingTimezone ? t('savingTimezone') : t('saveTimezone')}
                </Button>
                {timezoneError ? (
                  <p className='text-xs text-destructive'>{timezoneError}</p>
                ) : null}
                {!timezoneError && timezoneSaved ? (
                  <p className='text-xs text-emerald-600'>
                    {t('timezoneSaved')}
                  </p>
                ) : null}
              </div>
            </div>
          )}

          {onboarding?.ready ? (
            <div>
              <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
                {t('onboardingHelp')}
              </h4>
              <Button
                type='button'
                variant='outline'
                size='sm'
                className='w-full justify-start'
                data-testid='stx-onboarding-resume'
                onClick={() => {
                  onboarding.resumeGuide();
                  setOpen(false);
                }}
              >
                {t('resumeOnboarding')}
              </Button>
            </div>
          ) : null}

          <div>
            <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
              {t('quickLinks')}
            </h4>
            <div className='grid grid-cols-2 gap-2'>
              <Link
                href='https://github.com/apache/seatunnel'
                target='_blank'
                rel='noopener noreferrer'
                className='flex items-center gap-3 p-2 rounded-md hover:bg-muted/50 transition-colors group'
              >
                <div className='flex items-center justify-center w-8 h-8 rounded-md bg-orange-500/10 group-hover:bg-orange-500/20 transition-colors'>
                  <Github className='h-4 w-4 text-orange-600' />
                </div>
                <span className='text-sm font-medium'>
                  {t('seatunnelRepo')}
                </span>
              </Link>
              <Link
                href='https://github.com/LeonYoah/stx'
                target='_blank'
                rel='noopener noreferrer'
                className='flex items-center gap-3 p-2 rounded-md hover:bg-muted/50 transition-colors group'
              >
                <div className='flex items-center justify-center w-8 h-8 rounded-md bg-blue-500/10 group-hover:bg-blue-500/20 transition-colors'>
                  <Github className='h-4 w-4 text-blue-600' />
                </div>
                <span className='text-sm font-medium'>{t('stxRepo')}</span>
              </Link>
            </div>
          </div>

          <div>
            <h4 className='text-sm font-semibold mb-3 text-muted-foreground'>
              {t('about')}
            </h4>
            <div className='rounded-md border border-border/60 bg-muted/15 px-3 py-2.5 space-y-1.5'>
              <div className='flex items-baseline justify-between gap-3 text-xs'>
                <span className='text-muted-foreground shrink-0'>{t('version')}</span>
                <span className='font-mono tabular-nums text-foreground'>
                  {serverVersion ? `v${serverVersion}` : t('versionUnavailable')}
                </span>
              </div>
              <div className='flex items-baseline justify-between gap-3 text-xs'>
                <span className='text-muted-foreground shrink-0'>{t('gitCommit')}</span>
                <span className='font-mono tabular-nums text-foreground truncate'>
                  {serverGitCommit ?? '—'}
                </span>
              </div>
              <div className='flex items-baseline justify-between gap-3 text-xs'>
                <span className='text-muted-foreground shrink-0'>{t('buildTime')}</span>
                <span className='font-mono tabular-nums text-foreground truncate'>
                  {serverBuildTime ?? '—'}
                </span>
              </div>
            </div>

            {!isLoading && user ? (
              <div className='mt-3 pt-3 border-t border-border/50'>
                <TooltipProvider>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <div className='w-full'>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          data-testid='profile-check-update'
                          className={`w-full justify-start text-muted-foreground hover:text-foreground ${
                            upgradeArmed ? '' : 'pointer-events-none'
                          }`}
                          disabled={!user.is_admin}
                          onClick={handleCheckUpdate}
                        >
                          <AnimatedArrowUpCircleIcon className='h-4 w-4 mr-1.5' />
                          {t('checkUpdate')}
                        </Button>
                      </div>
                    </TooltipTrigger>
                    {!user.is_admin ? (
                      <TooltipContent>
                        <p>{t('adminOnlyTooltip')}</p>
                      </TooltipContent>
                    ) : null}
                  </Tooltip>
                </TooltipProvider>
              </div>
            ) : null}
          </div>

          {!isLoading && !user && (
            <div className='text-center text-muted-foreground'>
              {t('notLoggedIn')}
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
});
ProfileButton.displayName = 'ProfileButton';

interface DockItem {
  title: string;
  icon: React.ReactNode;
  href?: string;
  customComponent?: React.ReactNode;
  isActive?: boolean;
}

export function ManagementBar() {
  const {user} = useAuth();
  const tDock = useTranslations('dock');
  const pathname = usePathname();

  const dockItems = useMemo((): DockItem[] => {
    const isRouteActive = (href?: string) => {
      if (!href || !pathname) {
        return false;
      }
      if (href === '/dashboard') {
        return pathname === '/dashboard' || pathname === '/';
      }
      return pathname === href || pathname.startsWith(href + '/');
    };

    const items: DockItem[] = [];

    items.push({
      title: tDock('dashboard'),
      icon: DockIcons.dashboard,
      href: '/dashboard',
      isActive: isRouteActive('/dashboard'),
    });

    items.push({
      title: tDock('workbench'),
      icon: DockIcons.workbench,
      href: '/workbench',
      isActive: isRouteActive('/workbench'),
    });

    items.push({
      title: tDock('hostsAndClusters'),
      icon: DockIcons.layers,
      href: '/clusters',
      isActive: isRouteActive('/clusters') || isRouteActive('/hosts'),
    });

    items.push({
      title: tDock('packagesAndPlugins'),
      icon: DockIcons.package,
      href: '/packages',
      isActive: isRouteActive('/packages') || isRouteActive('/plugins'),
    });

    items.push({
      title: tDock('alertsAndDiagnostics'),
      icon: DockIcons.monitoring,
      href: '/monitoring',
      isActive: isRouteActive('/monitoring') || isRouteActive('/diagnostics'),
    });

    items.push({
      title: tDock('auditLogs'),
      icon: DockIcons.scrollText,
      href: '/audit-logs',
      isActive: isRouteActive('/audit-logs'),
    });

    if (user?.is_admin) {
      items.push({
        title: tDock('systemManagement'),
        icon: DockIcons.users,
        href: '/admin/users',
        isActive: isRouteActive('/admin/users'),
      });
    }

    items.push({
      title: 'divider',
      icon: DockIcons.divider,
    });

    items.push({
      title: tDock('profile'),
      icon: DockIcons.user,
      customComponent: <ProfileButton />,
    });

    return items;
  }, [user?.is_admin, tDock, pathname]);

  return (
    <div className='fixed z-50 bottom-4 right-4 pb-[max(1rem,env(safe-area-inset-bottom))] md:pb-0 md:bottom-4 md:left-1/2 md:-translate-x-1/2 md:right-auto'>
      <FloatingDock
        items={dockItems}
        desktopClassName='bg-background/70 backdrop-blur-md border border-border/40 shadow-lg shadow-black/10 dark:shadow-white/5 h-16 pb-3 px-4 gap-2'
        mobileButtonClassName='bg-background/70 backdrop-blur-md border border-border/40 shadow-lg shadow-black/10 dark:shadow-white/5 h-12 w-12'
      />
    </div>
  );
}
