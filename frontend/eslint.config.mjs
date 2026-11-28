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

import {dirname} from 'path';
import {fileURLToPath} from 'url';
import {FlatCompat} from '@eslint/eslintrc';
import unusedImports from 'eslint-plugin-unused-imports';

const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);

const compat = new FlatCompat({
  baseDirectory: __dirname,
});

const eslintConfig = [
  {
    ignores: [
      '.next/**',
      'out/**',
      'dist/**',
      'dist-standalone/**',
      'node_modules/**',
      'coverage/**',
      '**/pack-standalone/**',
      'next-env.d.ts',
    ],
  },
  ...compat.extends('next/core-web-vitals', 'next/typescript', 'google'),
  ...compat.extends('prettier'),
  {
    plugins: {'unused-imports': unusedImports},
    rules: {
      'unused-imports/no-unused-imports': 'error',
      'no-unused-vars': 'off',
      '@typescript-eslint/no-unused-vars': ['error', {argsIgnorePattern: '^_', varsIgnorePattern: '^_', ignoreRestSiblings: true}],
      'valid-jsdoc': 'off',
      'require-jsdoc': 'off',
      'linebreak-style': 'off',
      curly: ['error', 'all'],
      'no-restricted-syntax': [
        'error',
        {
          selector: "MemberExpression[object.name='navigator'][property.name='clipboard']",
          message: '禁止裸调 navigator.clipboard：统一走 writeClipboard / Arc CopyButton（use-copy-feedback 除外），否则 HTTP+IP 非安全上下文下复制静默失败。',
        },
        {
          selector: "JSXAttribute[name.name='copiedLabel']",
          message: '禁止业务侧传 copiedLabel：反馈文案由 CopyButton 内部 i18n 统一（common.copied）。确需覆盖须 eslint-disable 并注明理由。',
        },
        {
          selector: "JSXAttribute[name.name='failedLabel']",
          message: '禁止业务侧传 failedLabel：反馈文案由 CopyButton 内部 i18n 统一（common.copyFailed）。确需覆盖须 eslint-disable 并注明理由。',
        },
        {
          selector: "CallExpression[callee.name='t'] TemplateLiteral[quasis.0.value.raw='host.statuses.']",
          message: '禁止直接拼接 host.statuses.${status}：请统一走 getHostStatusLabel(host, t) 按主机类型映射状态文案（避免 K8s/Docker pending 误显示「未安装」）。',
        },
        {
          selector: "CallExpression[callee.name='t'] BinaryExpression[operator='+'][left.value='host.statuses.']",
          message: '禁止直接拼接 "host.statuses." + status：请统一走 getHostStatusLabel(host, t) 按主机类型映射状态文案（避免 K8s/Docker pending 误显示「未安装」）。',
        },
        {
          selector: "CallExpression[callee.name='t'][arguments.0.type='TSAsExpression'][arguments.0.typeAnnotation.type='TSNeverKeyword']",
          message: '禁止对 t() 的第一个 key 参数使用 as never：请使用静态键映射或 t.has() 校验。',
        },
        {
          selector: "Program:has(ImportSpecifier[imported.name='DetailHost']) ImportDeclaration[source.value=/sortable-data-table/]",
          message: '禁止在使用 DetailHost 的页面中引入 SortableDataTable：请统一使用 TableCard + list-detail.module.css（.rowHead / .tableScroll > .row / .rowActive）以保证 #178 零间距联动与名称飞入。',
        },
        {
          selector: "BinaryExpression[operator=/^(===|!==|==|!=)$/][left.property.name='infra_type'][right.value=/^(bare_metal|kubernetes|kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn|yarn_session|yarn_application_template|yarn_application_instance)$/]",
          message: '禁止直接用 infra_type 与基础设施字面量比较：请统一调用 @/lib/infra（isK8sInfra / isBareMetalInfra / isK8sAppTemplateInfra / isK8sAppInstanceInfra / isApplicationInfra 等）。',
        },
        {
          selector: "BinaryExpression[operator=/^(===|!==|==|!=)$/][right.property.name='infra_type'][left.value=/^(bare_metal|kubernetes|kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn|yarn_session|yarn_application_template|yarn_application_instance)$/]",
          message: '禁止直接用 infra_type 与基础设施字面量比较：请统一调用 @/lib/infra（isK8sInfra / isBareMetalInfra / isK8sAppTemplateInfra / isK8sAppInstanceInfra / isApplicationInfra 等）。',
        },
        {
          selector: "BinaryExpression[operator=/^(===|!==|==|!=)$/][right.value=/^(kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn_session|yarn_application_template|yarn_application_instance)$/]",
          message: '禁止业务代码手写 kubernetes_*/yarn_* 部署形态字面量比较：请统一走 @/lib/infra 判定函数。',
        },
        {
          selector: "BinaryExpression[operator=/^(===|!==|==|!=)$/][left.value=/^(kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn_session|yarn_application_template|yarn_application_instance)$/]",
          message: '禁止业务代码手写 kubernetes_*/yarn_* 部署形态字面量比较：请统一走 @/lib/infra 判定函数。',
        },
      ],
    },
  },
  {
    files: ['lib/infra.ts'],
    rules: {
      'no-restricted-syntax': 'off',
    },
  },
  {
    files: ['**/__tests__/**', '**/*.test.ts', '**/*.test.tsx', 'e2e/**'],
    rules: {
      '@typescript-eslint/no-explicit-any': 'off',
    },
  },
];

export default eslintConfig;
