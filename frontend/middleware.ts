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

import {NextRequest, NextResponse} from 'next/server';
import {resolveBackendBaseURL} from './lib/backend-base-url';

const HCAPTCHA_VERIFY_URL = 'https://hcaptcha.com/siteverify';
const HCAPTCHA_SECRET_KEY =
  process.env.HCAPTCHA_SECRET_KEY || 'your-hcaptcha-secret-key';
const IS_DEVELOPMENT = process.env.NODE_ENV === 'development';

interface HCaptchaResponse {
  success: boolean;
  'error-codes'?: string[];
}

interface ReceiveRequestBody {
  captcha_token?: string;

  [key: string]: string | number | boolean | null | undefined;
}

function getClientIP(request: NextRequest): string {
  const forwardedFor = request.headers.get('x-forwarded-for');
  const realIp = request.headers.get('x-real-ip');
  return forwardedFor?.split(',')[0]?.trim() || realIp || 'unknown';
}

function formatErrorMessage(error: unknown, fallbackMessage: string): string {
  if (IS_DEVELOPMENT && error instanceof Error) {
    return `${fallbackMessage}: ${error.message}`;
  }
  return fallbackMessage;
}

async function verifyCaptcha(
  token: string,
  remoteip?: string,
): Promise<{success: boolean; error?: string}> {
  try {
    const response = await fetch(HCAPTCHA_VERIFY_URL, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/x-www-form-urlencoded',
      },
      body: new URLSearchParams({
        secret: HCAPTCHA_SECRET_KEY,
        response: token,
        remoteip: remoteip || '',
      }),
    });

    if (!response.ok) {
      return {success: false, error: 'hCaptcha服务暂时不可用，请稍后重试'};
    }

    const data: HCaptchaResponse = await response.json();

    if (!data.success) {
      const errorCodes = data['error-codes'] || [];

      if (errorCodes.includes('missing-input-response')) {
        return {success: false, error: '请完成人机验证'};
      }
      if (errorCodes.includes('invalid-input-response')) {
        return {success: false, error: '验证码无效，请重新验证'};
      }
      if (errorCodes.includes('timeout-or-duplicate')) {
        return {success: false, error: '验证已过期，请重新验证'};
      }
      if (errorCodes.includes('invalid-input-secret')) {
        return {success: false, error: '验证服务配置错误，请联系管理员'};
      }

      return {success: false, error: '人机验证失败，请重新验证'};
    }

    return {success: true};
  } catch (error) {
    return {
      success: false,
      error: formatErrorMessage(error, '验证服务连接失败，请检查网络后重试'),
    };
  }
}

async function handleReceiveRequest(
  request: NextRequest,
  pathname: string,
): Promise<NextResponse> {
  const clientIP = getClientIP(request);

  try {
    const body: ReceiveRequestBody = await request.json().catch(() => ({}));

    if (!body.captcha_token) {
      return NextResponse.json(
        {error_msg: '缺少必要的验证信息'},
        {status: 400},
      );
    }

    const captchaResult = await verifyCaptcha(body.captcha_token, clientIP);
    if (!captchaResult.success) {
      return NextResponse.json(
        {error_msg: captchaResult.error || '人机验证失败，请重新验证'},
        {status: 400},
      );
    }

    const {captcha_token: _captchaToken, ...backendBody} = body;
    const backendUrl = `${resolveBackendBaseURL()}${pathname}`;

    const backendResponse = await fetch(backendUrl, {
      method: request.method,
      headers: {
        'Content-Type': 'application/json',
        'X-Forwarded-For': clientIP,
        'X-Original-Host': request.headers.get('host') || '',
        Cookie: request.headers.get('cookie') || '',
        'User-Agent': 'CDK-Frontend-Middleware',
        Referer: request.headers.get('referer') || '',
        Origin: request.headers.get('origin') || '',
      },
      body:
        Object.keys(backendBody).length > 0
          ? JSON.stringify(backendBody)
          : undefined,
      credentials: 'include',
    });

    const backendData = await backendResponse.json();

    return NextResponse.json(backendData, {
      status: backendResponse.status,
      headers: {
        'Set-Cookie': backendResponse.headers.get('Set-Cookie') || '',
      },
    });
  } catch (error) {
    return NextResponse.json(
      {error_msg: formatErrorMessage(error, '服务器内部错误，请稍后重试')},
      {status: 500},
    );
  }
}

function isReceiveRequest(pathname: string, method: string): boolean {
  return pathname.includes('/receive') && method === 'POST';
}

export async function middleware(request: NextRequest) {
  const {pathname} = request.nextUrl;

  if (!pathname.startsWith('/api/')) {
    return NextResponse.next();
  }

  if (isReceiveRequest(pathname, request.method)) {
    return handleReceiveRequest(request, pathname);
  }

  const backend = resolveBackendBaseURL();
  const destination = new URL(
    `${pathname}${request.nextUrl.search}`,
    `${backend}/`,
  );
  const requestHeaders = new Headers(request.headers);
  const host = request.headers.get('host') || request.nextUrl.host;
  if (!requestHeaders.get('x-forwarded-host') && host) {
    requestHeaders.set('x-forwarded-host', host);
  }
  const proto = request.nextUrl.protocol.replace(/:$/, '');
  if (
    !requestHeaders.get('x-forwarded-proto') &&
    (proto === 'http' || proto === 'https')
  ) {
    requestHeaders.set('x-forwarded-proto', proto);
  }
  return NextResponse.rewrite(destination, {
    request: {
      headers: requestHeaders,
    },
  });
}

export const config = {
  matcher: ['/api/:path*'],
};
