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

import {
  useState,
  useEffect,
  useRef,
  type FormEvent,
  type ReactNode,
} from 'react';
import {useSearchParams, useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {Label} from '@/components/ui/label';
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from '@/components/animate-ui/radix/accordion';
import {
  Dialog,
  DialogTrigger,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog';
import {EyeOff, Github, LoaderCircle} from 'lucide-react';
import {
  AnimatedEyeIcon as Eye,
  AnimatedLockIcon as Lock,
  AnimatedUserIcon as User,
} from '@/components/icons/animated';
import {useAuth} from '@/hooks/use-auth';
import {useDelayedBusy} from '@/hooks/use-delayed-busy';
import {useThemeUtils} from '@/hooks/use-theme-utils';
import services from '@/lib/services';
import {cn} from '@/lib/utils';
import {LoginBrandPanel} from '@/components/common/auth/LoginBrandPanel';

export type LoginFormProps = React.ComponentProps<'div'>;

type OAuthProvider = 'github' | 'google';

function GoogleIcon({className}: {className?: string}) {
  return (
    <svg
      className={className}
      viewBox='0 0 24 24'
      width='20'
      height='20'
      xmlns='http://www.w3.org/2000/svg'
      aria-hidden='true'
    >
      <path
        d='M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z'
        fill='#4285F4'
      />
      <path
        d='M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z'
        fill='#34A853'
      />
      <path
        d='M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z'
        fill='#FBBC05'
      />
      <path
        d='M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z'
        fill='#EA4335'
      />
    </svg>
  );
}

function AuthField({
  label,
  htmlFor,
  icon,
  children,
}: {
  label: string;
  htmlFor: string;
  icon: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className='stx-field'>
      <Label htmlFor={htmlFor} className='stx-field-label'>
        {label}
      </Label>
      <div className='stx-control'>
        <span className='stx-control-icon' aria-hidden='true'>
          {icon}
        </span>
        {children}
      </div>
    </div>
  );
}

function LegalDocumentDialog({
  triggerLabel,
  title,
  description,
  children,
}: {
  triggerLabel: string;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <button type='button'>{triggerLabel}</button>
      </DialogTrigger>
      <DialogContent className='flex max-h-[80vh] flex-col gap-0 overflow-hidden rounded-[var(--radius-panel)] p-0 sm:max-w-3xl'>
        <DialogHeader className='shrink-0 border-b border-border px-6 py-4'>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <div className='min-h-0 flex-1 overflow-y-auto px-6 py-4'>
          {children}
        </div>
      </DialogContent>
    </Dialog>
  );
}

function AuthLegalLinks() {
  const t = useTranslations();

  return (
    <div className='stx-terms'>
      <span>
        {t('terms.agreement')}{' '}
        <LegalDocumentDialog
          triggerLabel={t('terms.termsOfService')}
          title={t('terms.termsDialog.title')}
          description={t('terms.termsDialog.description')}
        >
          <Accordion type='single' collapsible className='w-full'>
            <AccordionItem value='general'>
              <AccordionTrigger>
                {t('terms.termsDialog.general.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.general.content1')}</p>
                  <p>{t('terms.termsDialog.general.content2')}</p>
                  <p>{t('terms.termsDialog.general.content3')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='usage'>
              <AccordionTrigger>
                {t('terms.termsDialog.usage.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.usage.content1')}</p>
                  <p>{t('terms.termsDialog.usage.content2')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.termsDialog.usage.prohibited1')}</li>
                    <li>{t('terms.termsDialog.usage.prohibited2')}</li>
                    <li>{t('terms.termsDialog.usage.prohibited3')}</li>
                    <li>{t('terms.termsDialog.usage.prohibited4')}</li>
                  </ul>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='content'>
              <AccordionTrigger>
                {t('terms.termsDialog.content.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.content.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>
                      <strong>{t('terms.termsDialog.content.pornography')}</strong>
                    </li>
                    <li>
                      <strong>{t('terms.termsDialog.content.promotion')}</strong>
                    </li>
                    <li>
                      <strong>{t('terms.termsDialog.content.illegal')}</strong>
                    </li>
                    <li>
                      <strong>{t('terms.termsDialog.content.harmful')}</strong>
                    </li>
                    <li>
                      <strong>{t('terms.termsDialog.content.false')}</strong>
                    </li>
                    <li>
                      <strong>{t('terms.termsDialog.content.infringement')}</strong>
                    </li>
                  </ul>
                  <p>{t('terms.termsDialog.content.warning')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='legal'>
              <AccordionTrigger>
                {t('terms.termsDialog.legal.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.legal.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.termsDialog.legal.law1')}</li>
                    <li>{t('terms.termsDialog.legal.law2')}</li>
                    <li>{t('terms.termsDialog.legal.law3')}</li>
                    <li>{t('terms.termsDialog.legal.law4')}</li>
                    <li>{t('terms.termsDialog.legal.law5')}</li>
                  </ul>
                  <p>{t('terms.termsDialog.legal.compliance')}</p>
                  <p>{t('terms.termsDialog.legal.cooperation')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='account'>
              <AccordionTrigger>
                {t('terms.termsDialog.account.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.account.content1')}</p>
                  <p>{t('terms.termsDialog.account.content2')}</p>
                  <p>{t('terms.termsDialog.account.content3')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='intellectual'>
              <AccordionTrigger>
                {t('terms.termsDialog.intellectual.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.intellectual.content1')}</p>
                  <p>{t('terms.termsDialog.intellectual.content2')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='limitation'>
              <AccordionTrigger>
                {t('terms.termsDialog.limitation.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.termsDialog.limitation.content1')}</p>
                  <p>{t('terms.termsDialog.limitation.content2')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        </LegalDocumentDialog>{' '}
        {t('terms.and')}{' '}
        <LegalDocumentDialog
          triggerLabel={t('terms.privacyPolicy')}
          title={t('terms.privacyDialog.title')}
          description={t('terms.privacyDialog.description')}
        >
          <Accordion type='single' collapsible className='w-full'>
            <AccordionItem value='collection'>
              <AccordionTrigger>
                {t('terms.privacyDialog.collection.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.collection.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.collection.item1')}</li>
                    <li>{t('terms.privacyDialog.collection.item2')}</li>
                    <li>{t('terms.privacyDialog.collection.item3')}</li>
                    <li>{t('terms.privacyDialog.collection.item4')}</li>
                  </ul>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='usage-info'>
              <AccordionTrigger>
                {t('terms.privacyDialog.usage.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.usage.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.usage.item1')}</li>
                    <li>{t('terms.privacyDialog.usage.item2')}</li>
                    <li>{t('terms.privacyDialog.usage.item3')}</li>
                    <li>{t('terms.privacyDialog.usage.item4')}</li>
                    <li>{t('terms.privacyDialog.usage.item5')}</li>
                  </ul>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='sharing'>
              <AccordionTrigger>
                {t('terms.privacyDialog.sharing.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.sharing.content1')}</p>
                  <p>{t('terms.privacyDialog.sharing.content2')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.sharing.item1')}</li>
                    <li>{t('terms.privacyDialog.sharing.item2')}</li>
                    <li>{t('terms.privacyDialog.sharing.item3')}</li>
                    <li>{t('terms.privacyDialog.sharing.item4')}</li>
                  </ul>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='security'>
              <AccordionTrigger>
                {t('terms.privacyDialog.security.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.security.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.security.item1')}</li>
                    <li>{t('terms.privacyDialog.security.item2')}</li>
                    <li>{t('terms.privacyDialog.security.item3')}</li>
                    <li>{t('terms.privacyDialog.security.item4')}</li>
                  </ul>
                  <p>{t('terms.privacyDialog.security.warning')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='retention'>
              <AccordionTrigger>
                {t('terms.privacyDialog.retention.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.retention.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.retention.item1')}</li>
                    <li>{t('terms.privacyDialog.retention.item2')}</li>
                    <li>{t('terms.privacyDialog.retention.item3')}</li>
                  </ul>
                  <p>{t('terms.privacyDialog.retention.deletion')}</p>
                </div>
              </AccordionContent>
            </AccordionItem>

            <AccordionItem value='rights'>
              <AccordionTrigger>
                {t('terms.privacyDialog.rights.title')}
              </AccordionTrigger>
              <AccordionContent>
                <div className='space-y-3 text-sm'>
                  <p>{t('terms.privacyDialog.rights.intro')}</p>
                  <ul className='list-disc space-y-1 pl-6'>
                    <li>{t('terms.privacyDialog.rights.item1')}</li>
                    <li>{t('terms.privacyDialog.rights.item2')}</li>
                    <li>{t('terms.privacyDialog.rights.item3')}</li>
                    <li>{t('terms.privacyDialog.rights.item4')}</li>
                  </ul>
                </div>
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        </LegalDocumentDialog>
      </span>
    </div>
  );
}

export function LoginForm({className, ...props}: LoginFormProps) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [isCredentialsLoading, setIsCredentialsLoading] = useState(false);
  const [loadingOAuthProvider, setLoadingOAuthProvider] =
    useState<OAuthProvider | null>(null);
  const [enabledOAuthProviders, setEnabledOAuthProviders] = useState<string[]>(
    [],
  );
  const [logoutMessage, setLogoutMessage] = useState('');
  const [validationError, setValidationError] = useState('');
  const submittingLockRef = useRef(false);
  const {
    loginWithCredentials,
    loginWithOAuth,
    error,
    clearError,
    user,
    isAuthenticated,
  } = useAuth();
  const searchParams = useSearchParams();
  const router = useRouter();
  const t = useTranslations();
  const themeUtils = useThemeUtils();
  const [themeMounted, setThemeMounted] = useState(false);

  const isAuthSubmitting =
    isCredentialsLoading || loadingOAuthProvider !== null;
  const showCredentialsSpinner = useDelayedBusy(isCredentialsLoading);
  const showOAuthSpinner = useDelayedBusy(loadingOAuthProvider !== null);

  useEffect(() => {
    setThemeMounted(true);
  }, []);

  useEffect(() => {
    const handlePageShow = () => {
      submittingLockRef.current = false;
      setLoadingOAuthProvider(null);
    };
    window.addEventListener('pageshow', handlePageShow);
    return () => window.removeEventListener('pageshow', handlePageShow);
  }, []);

  useEffect(() => {
    const isLoggedOut = searchParams.get('logout') === 'true';
    if (isLoggedOut) {
      setLogoutMessage(t('auth.logout.success'));
      const url = new URL(window.location.href);
      url.searchParams.delete('logout');
      window.history.pushState({}, '', url.toString());
    } else {
      setLogoutMessage('');
    }
  }, [searchParams, t]);

  useEffect(() => {
    let mounted = true;

    const loadEnabledProviders = async () => {
      try {
        const providers = await services.auth.getEnabledOAuthProviders();
        if (mounted) {
          setEnabledOAuthProviders(
            Array.isArray(providers)
              ? providers.map((provider) => provider.toLowerCase())
              : [],
          );
        }
      } catch {
        if (mounted) {
          setEnabledOAuthProviders([]);
        }
      }
    };

    void loadEnabledProviders();

    return () => {
      mounted = false;
    };
  }, []);

  useEffect(() => {
    if (isAuthenticated && user && !searchParams.get('logout') && !error) {
      router.push('/dashboard');
    }
  }, [isAuthenticated, user, router, searchParams, error]);

  const showGitHubLogin = enabledOAuthProviders.includes('github');
  const showGoogleLogin = enabledOAuthProviders.includes('google');
  const hasEnabledOAuthProviders = showGitHubLogin || showGoogleLogin;

  const resolveRedirectPath = () => {
    const redirectPath = searchParams.get('redirect');
    return redirectPath && redirectPath !== '/' && redirectPath !== '/login'
      ? redirectPath
      : '/dashboard';
  };

  const validateForm = (): boolean => {
    if (!username.trim()) {
      setValidationError(t('auth.errors.emptyUsername'));
      return false;
    }
    if (!password) {
      setValidationError(t('auth.errors.emptyPassword'));
      return false;
    }
    setValidationError('');
    return true;
  };

  const handleCredentialsLogin = async (e: FormEvent) => {
    e.preventDefault();

    if (submittingLockRef.current || !validateForm()) {
      return;
    }

    submittingLockRef.current = true;
    clearError();
    setLogoutMessage('');
    setIsCredentialsLoading(true);

    try {
      await loginWithCredentials(username, password, resolveRedirectPath());
    } catch {
    } finally {
      submittingLockRef.current = false;
      setIsCredentialsLoading(false);
    }
  };

  const handleOAuthLogin = async (provider: OAuthProvider) => {
    if (submittingLockRef.current) {
      return;
    }

    submittingLockRef.current = true;
    clearError();
    setLogoutMessage('');
    setValidationError('');
    setLoadingOAuthProvider(provider);

    try {
      await loginWithOAuth(provider, resolveRedirectPath());
    } catch {
      submittingLockRef.current = false;
      setLoadingOAuthProvider(null);
    }
  };

  const alertMessage = validationError || error || logoutMessage;
  const hasAlert = Boolean(alertMessage);
  const alertClass = cn(
    'stx-alert',
    hasAlert && 'is-visible',
    logoutMessage
      ? 'stx-alert-success'
      : hasAlert
        ? 'stx-alert-error'
        : undefined,
  );
  const passwordToggleLabel = showPassword
    ? t('auth.login.hidePassword')
    : t('auth.login.showPassword');
  const isGithubLoading = loadingOAuthProvider === 'github';
  const isGoogleLoading = loadingOAuthProvider === 'google';

  return (
    <div className={cn('stx-auth-body', className)} {...props}>
      <div className='stx-auth-bg' aria-hidden='true'>
        <div className='stx-auth-bg__grid' />
        <div className='stx-auth-bg__noise' />
      </div>

      <main className='stx-auth-shell'>
        <div className='stx-auth-card'>
          <LoginBrandPanel />

          <section className='stx-form-panel'>
            <div className='stx-form-shell'>
              <div className='stx-panel-toolbar'>
                <button
                  type='button'
                  className='stx-theme-toggle'
                  onClick={themeUtils.toggle}
                  aria-label={
                    themeMounted
                      ? themeUtils.getAction()
                      : t('auth.login.toggleTheme')
                  }
                  title={
                    themeMounted
                      ? themeUtils.getAction()
                      : t('auth.login.toggleTheme')
                  }
                >
                  {themeMounted ? themeUtils.getIcon('h-4 w-4') : null}
                </button>
              </div>

              <div className='stx-panel-inner'>
                <div className='stx-panel-primary'>
                  <div className='stx-auth-header'>
                    <h2>{t('auth.login.title')}</h2>
                    <div
                      className={alertClass}
                      role='status'
                      aria-live='polite'
                      aria-atomic='true'
                    >
                      {alertMessage}
                    </div>
                  </div>

                  <form
                    className='stx-form-grid'
                    onSubmit={handleCredentialsLogin}
                    aria-busy={isCredentialsLoading || undefined}
                  >
                    <AuthField
                      label={t('auth.login.username')}
                      htmlFor='username'
                      icon={<User className='h-4 w-4' />}
                    >
                      <input
                        id='username'
                        className='stx-auth-input'
                        type='text'
                        placeholder={t('auth.login.usernamePlaceholder')}
                        value={username}
                        onChange={(e) => {
                          setUsername(e.target.value);
                          setValidationError('');
                        }}
                        disabled={isAuthSubmitting}
                        autoComplete='username'
                      />
                    </AuthField>

                    <AuthField
                      label={t('auth.login.password')}
                      htmlFor='password'
                      icon={<Lock className='h-4 w-4' />}
                    >
                      <input
                        id='password'
                        className='stx-auth-input stx-auth-input-with-toggle'
                        type={showPassword ? 'text' : 'password'}
                        placeholder={t('auth.login.passwordPlaceholder')}
                        value={password}
                        onChange={(e) => {
                          setPassword(e.target.value);
                          setValidationError('');
                        }}
                        disabled={isAuthSubmitting}
                        autoComplete='current-password'
                      />
                      <button
                        type='button'
                        className='stx-toggle-pass'
                        onClick={() => setShowPassword((value) => !value)}
                        aria-label={passwordToggleLabel}
                        aria-pressed={showPassword}
                        title={passwordToggleLabel}
                        disabled={isAuthSubmitting}
                      >
                        {showPassword ? (
                          <EyeOff className='size-4' aria-hidden='true' />
                        ) : (
                          <Eye className='size-4' aria-hidden='true' />
                        )}
                      </button>
                    </AuthField>

                    <button
                      type='submit'
                      className='stx-btn-primary'
                      disabled={isAuthSubmitting}
                      aria-busy={isCredentialsLoading || undefined}
                    >
                      {showCredentialsSpinner ? (
                        <>
                          <LoaderCircle
                            className='stx-spinner size-4'
                            aria-hidden='true'
                          />
                          <span>{t('auth.login.loggingIn')}</span>
                        </>
                      ) : (
                        <>
                          <span>{t('auth.login.loginButton')}</span>
                          <span className='stx-btn-arrow' aria-hidden='true'>
                            →
                          </span>
                        </>
                      )}
                    </button>
                  </form>
                </div>

                <div className='stx-panel-secondary'>
                  {hasEnabledOAuthProviders ? (
                    <div className='stx-social-login'>
                      <div className='stx-divider'>
                        <span>{t('auth.login.orLoginWith')}</span>
                      </div>
                      <div
                        className={cn(
                          'stx-oauth-grid',
                          showGitHubLogin && showGoogleLogin && 'is-split',
                        )}
                      >
                        {showGitHubLogin ? (
                          <button
                            type='button'
                            className='stx-oauth-btn'
                            onClick={() => handleOAuthLogin('github')}
                            disabled={isAuthSubmitting}
                            aria-busy={isGithubLoading || undefined}
                          >
                            {isGithubLoading && showOAuthSpinner ? (
                              <LoaderCircle
                                className='stx-spinner size-4'
                                aria-hidden='true'
                              />
                            ) : (
                              <Github className='size-4' aria-hidden='true' />
                            )}
                            <span>GitHub</span>
                          </button>
                        ) : null}
                        {showGoogleLogin ? (
                          <button
                            type='button'
                            className='stx-oauth-btn'
                            onClick={() => handleOAuthLogin('google')}
                            disabled={isAuthSubmitting}
                            aria-busy={isGoogleLoading || undefined}
                          >
                            {isGoogleLoading && showOAuthSpinner ? (
                              <LoaderCircle
                                className='stx-spinner size-4'
                                aria-hidden='true'
                              />
                            ) : (
                              <GoogleIcon className='size-4' />
                            )}
                            <span>Google</span>
                          </button>
                        ) : null}
                      </div>
                    </div>
                  ) : null}

                  <AuthLegalLinks />
                </div>
              </div>

              <div className='stx-auth-footer'>
                <span>STX</span>
                <span>© {new Date().getFullYear()}</span>
              </div>
            </div>
          </section>
        </div>
      </main>
    </div>
  );
}
