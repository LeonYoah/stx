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

export interface ApiResponse<T = unknown> {
  error_msg: string;
  data: T;
}

export interface PaginatedResponse<T = unknown> {
  total: number;
  results: T[];
}

export interface ApiError {
  error_msg?: string;
  error?: string;
  message?: string;
  data?: unknown;
  error_code?: string;
}

export enum TrustLevel {
  NEW_USER = 0,
  BASIC_USER = 1,
  USER = 2,
  ACTIVE_USER = 3,
  LEADER = 4,
}

export interface BasicUserInfo {
  id: number;
  username: string;
  nickname: string;
  email?: string;
  language?: 'zh' | 'en';
  timezone?: string;
  system_timezone?: string;
  trust_level: TrustLevel;
  avatar_url: string;
  score: number;
  is_admin?: boolean;
  is_active?: boolean;
}
