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

const monacoRestrictedImportPaths = [
  {
    name: '@monaco-editor/react',
    message:
      '禁止业务代码直接导入 @monaco-editor/react：请统一从 @/components/common/monaco 导入 MonacoEditor / MonacoDiffEditor / useMonaco，确保走本地 /monaco/vs 资源。',
  },
];

const monacoRestrictedImportPatterns = [
  {
    group: ['@monaco-editor/react/*'],
    message:
      '禁止业务代码直接导入 @monaco-editor/react 子路径：请统一从 @/components/common/monaco 导入。',
  },
];

const baseRestrictedSyntaxRules = [
  {
    selector: "ImportDeclaration[source.value='next/font/google'], ExportNamedDeclaration[source.value='next/font/google']",
    message: '离线构建不能下载 Google Fonts，请使用本地字体。',
  },
  {
    selector: String.raw`JSXAttribute[name.name=/^(src|poster|srcSet)$/i] Literal[value=/^(https?:)?\/\//i], JSXOpeningElement[name.name='link'] > JSXAttribute[name.name='href'] Literal[value=/^(https?:)?\/\//i]`,
    message: '静态资源必须由应用本地提供，请勿直接引用外部地址。',
  },
  {
    selector:
      "ImportExpression[source.value=/^@monaco-editor\\/react(?:\\/|$)/], ImportExpression[source.type='TemplateLiteral'][source.quasis.0.value.raw=/^@monaco-editor\\/react(?:\\/|$)/], CallExpression[callee.name='require'][arguments.0.value=/^@monaco-editor\\/react(?:\\/|$)/]",
    message:
      '禁止业务代码动态导入 @monaco-editor/react：请统一从 @/components/common/monaco 导入 MonacoEditor / MonacoDiffEditor / useMonaco，确保走本地 /monaco/vs 资源。',
  },
  {
    selector:
      "MemberExpression[object.name='navigator'][property.name='clipboard']",
    message:
      '禁止裸调 navigator.clipboard：统一走 writeClipboard / Arc CopyButton（use-copy-feedback 除外），否则 HTTP+IP 非安全上下文下复制静默失败。',
  },
  {
    selector: "JSXAttribute[name.name='copiedLabel']",
    message:
      '禁止业务侧传 copiedLabel：反馈文案由 CopyButton 内部 i18n 统一（common.copied）。确需覆盖须 eslint-disable 并注明理由。',
  },
  {
    selector: "JSXAttribute[name.name='failedLabel']",
    message:
      '禁止业务侧传 failedLabel：反馈文案由 CopyButton 内部 i18n 统一（common.copyFailed）。确需覆盖须 eslint-disable 并注明理由。',
  },
  {
    selector:
      "CallExpression[callee.name='t'] TemplateLiteral[quasis.0.value.raw='host.statuses.']",
    message:
      '禁止直接拼接 host.statuses.${status}：请统一走 getHostStatusLabel(host, t) 按主机类型映射状态文案（避免 K8s/Docker pending 误显示「未安装」）。',
  },
  {
    selector:
      "CallExpression[callee.name='t'] BinaryExpression[operator='+'][left.value='host.statuses.']",
    message:
      '禁止直接拼接 "host.statuses." + status：请统一走 getHostStatusLabel(host, t) 按主机类型映射状态文案（避免 K8s/Docker pending 误显示「未安装」）。',
  },
  {
    selector:
      "CallExpression[callee.name='t'][arguments.0.type='TSAsExpression'][arguments.0.typeAnnotation.type='TSNeverKeyword']",
    message:
      '禁止对 t() 的第一个 key 参数使用 as never：请使用静态键映射或 t.has() 校验。',
  },
  {
    selector: "ImportDeclaration[source.value='@/components/ui/tabs']",
    message:
      '禁止引入旧版 @/components/ui/tabs：标准页签统一使用 @/components/arc/tabs/tabs，SegmentedControl 驱动的多面板切换统一搭配 @/components/common/layout 的 SegmentedPanelTransition。',
  },
  {
    selector:
      "Program:has(ImportSpecifier[imported.name='DetailHost']) ImportDeclaration[source.value=/sortable-data-table/]",
    message:
      '禁止在使用 DetailHost 的页面中引入 SortableDataTable：请统一使用 TableCard + list-detail.module.css（.rowHead / .tableScroll > .row / .rowActive）以保证 #178 零间距联动与名称飞入。',
  },
  {
    selector:
      "BinaryExpression[operator=/^(===|!==|==|!=)$/][left.property.name='infra_type'][right.value=/^(bare_metal|kubernetes|kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn|yarn_session|yarn_application_template|yarn_application_instance)$/]",
    message:
      '禁止直接用 infra_type 与基础设施字面量比较：请统一调用 @/lib/infra（isK8sInfra / isBareMetalInfra / isK8sAppTemplateInfra / isK8sAppInstanceInfra / isApplicationInfra 等）。',
  },
  {
    selector:
      "BinaryExpression[operator=/^(===|!==|==|!=)$/][right.property.name='infra_type'][left.value=/^(bare_metal|kubernetes|kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn|yarn_session|yarn_application_template|yarn_application_instance)$/]",
    message:
      '禁止直接用 infra_type 与基础设施字面量比较：请统一调用 @/lib/infra（isK8sInfra / isBareMetalInfra / isK8sAppTemplateInfra / isK8sAppInstanceInfra / isApplicationInfra 等）。',
  },
  {
    selector:
      "BinaryExpression[operator=/^(===|!==|==|!=)$/][right.value=/^(kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn_session|yarn_application_template|yarn_application_instance)$/]",
    message:
      '禁止业务代码手写 kubernetes_*/yarn_* 部署形态字面量比较：请统一走 @/lib/infra 判定函数。',
  },
  {
    selector:
      "BinaryExpression[operator=/^(===|!==|==|!=)$/][left.value=/^(kubernetes_session|kubernetes_application_template|kubernetes_application_instance|yarn_session|yarn_application_template|yarn_application_instance)$/]",
    message:
      '禁止业务代码手写 kubernetes_*/yarn_* 部署形态字面量比较：请统一走 @/lib/infra 判定函数。',
  },
  {
    selector:
      "CallExpression[callee.type='MemberExpression'][callee.property.name='slice'][callee.object.type='CallExpression'][callee.object.callee.name=/^formatDateTime(?:Minute)?Tz$/][arguments.0.type='UnaryExpression'][arguments.0.operator='-'][arguments.0.argument.value=5]",
    message:
      '禁止对 formatDateTimeMinuteTz / formatDateTimeTz 硬截取 .slice(-5) 生成坐标轴刻度：请统一使用 @/lib/timezone 的 createAxisTickFormatter / formatAxisTick（跨天自适应且复用 Formatter 缓存）。',
  },
];

const intlDateTimeRestrictedSyntaxRules = [
  {
    selector:
      "NewExpression[callee.type='MemberExpression'][callee.object.name='Intl'][callee.property.name='DateTimeFormat']",
    message:
      '禁止在组件/业务代码中直接调用 new Intl.DateTimeFormat(...) 绕开全局时区与 Formatter 缓存：请统一使用 @/lib/timezone（formatDateTimeMinuteTz / formatDateTimeTz / formatDateTz / formatTimeTz / createAxisTickFormatter / formatAxisTick）。',
  },
];

const k8sPodStatusRestrictedSyntaxRules = [
  {
    selector:
      "LogicalExpression[operator='&&']:has(MemberExpression[property.name='ready']):has(BinaryExpression[left.property.name='phase'][right.value='Running'])",
    message:
      "禁止手写 pod.ready && pod.phase === 'Running' 漏判 Succeeded 等终态：请统一复用 @/lib/k8s-pod-status（isK8sPodReadyHealthy / isK8sPodAbnormal / getK8sPodBadgeTone / resolveK8sPhaseTone）。",
  },
  {
    selector:
      "LogicalExpression[operator='&&']:has(MemberExpression[object.name=/^(pod|p)$/i][property.name='ready']):has(MemberExpression[property.name='phase'])",
    message:
      '禁止组件内手写 pod.ready && pod.phase 判断：请统一复用 @/lib/k8s-pod-status。',
  },
  {
    selector:
      "ConditionalExpression[test.type='MemberExpression'][test.object.name=/^(pod|p)$/i][test.property.name='ready']",
    message:
      '禁止用 pod.ready ? ... : ... 直接二分标红（会漏判 Succeeded）：请统一复用 @/lib/k8s-pod-status。',
  },
];

const listRowBadgeRestrictedSyntaxRules = [
  {
    selector:
      "JSXElement:has(JSXAttribute[name.name='className'] MemberExpression[object.name='layout'][property.name='row']) JSXElement[openingElement.name.name='Badge'] > JSXExpressionContainer[expression.type!='JSXEmptyExpression']",
    message:
      '列表行（layout.row）里的 Badge 不可裸放动态文本：请用 <TruncatedText> 包裹（Badge 加 max-w-full min-w-0），或改用 SoftChip truncate / NeutralChip，避免长文本挤压邻列。',
  },
];

const tableCellRestrictedSyntaxRules = [
  {
    selector:
      "JSXOpeningElement[name.name='Table']:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\btable-fixed\\b/], TemplateElement[value.raw=/\\btable-fixed\\b/])):not(:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\bmin-w-/], TemplateElement[value.raw=/\\bmin-w-/])))",
    message:
      'table-fixed 表格必须显式声明 min-w-*，让窄屏由横向滚动承接而不是压碎固定列。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='TableCell']:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\bbreak-(?:all|words)\\b/], TemplateElement[value.raw=/\\bbreak-(?:all|words)\\b/])):not(:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\bwhitespace-(?:normal|pre-wrap)\\b/], TemplateElement[value.raw=/\\bwhitespace-(?:normal|pre-wrap)\\b/])))",
    message:
      'TableCell 默认自带 whitespace-nowrap：使用 break-all / break-words 必须显式加 whitespace-normal 或 whitespace-pre-wrap，否则长文本不会换行而越界。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='TableCell']:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\bmax-w-/], TemplateElement[value.raw=/\\bmax-w-/])):not(:has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\b(?:whitespace-normal|whitespace-pre-wrap|truncate|overflow-hidden)\\b/], TemplateElement[value.raw=/\\b(?:whitespace-normal|whitespace-pre-wrap|truncate|overflow-hidden)\\b/])))",
    message:
      'TableCell 设置 max-w-* 时不可直接裸放文本：请补上 overflow-hidden（推荐搭配 <TruncatedText>）或显式加 whitespace-normal，避免横跨挤压邻列。',
  },
];

const hintCopyRestrictedSyntaxRules = [
  {
    selector:
      "JSXOpeningElement[name.name='Tooltip'] > JSXAttribute[name.name='delayDuration'] > JSXExpressionContainer > Literal[value=0]",
    message:
      '禁止单点覆写 Tooltip delayDuration={0}：请复用共享 500ms 悬停延迟或使用 HELP_HINT_DELAY_MS。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='HelpHint'] > JSXAttribute[name.name='content'] > Literal[value=/\\n/], JSXOpeningElement[name.name='HelpHint'] > JSXAttribute[name.name='content'] > JSXExpressionContainer > Literal[value=/\\n/], JSXOpeningElement[name.name='HelpHint'] > JSXAttribute[name.name='content'] > JSXExpressionContainer > TemplateLiteral > TemplateElement[value.raw=/\\n/]",
    message:
      'HelpHint 仅承接单行短提示（≤35 字）：多行或分段说明请改用 @/components/common/layout/HelpPopover。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='HelpHint'] > JSXAttribute[name.name='content'] > Literal[value=/^.{36,}$/], JSXOpeningElement[name.name='HelpHint'] > JSXAttribute[name.name='content'] > JSXExpressionContainer > Literal[value=/^.{36,}$/]",
    message:
      'HelpHint 仅承接单行短提示（≤35 字）：超长说明请改用 @/components/common/layout/HelpPopover。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='DisabledReasonTooltip'] > JSXAttribute[name.name='reason'] > Literal[value=/\\n/], JSXOpeningElement[name.name='DisabledReasonTooltip'] > JSXAttribute[name.name='reason'] > JSXExpressionContainer > Literal[value=/\\n/], JSXOpeningElement[name.name='DisabledReasonTooltip'] > JSXAttribute[name.name='reason'] > JSXExpressionContainer > TemplateLiteral > TemplateElement[value.raw=/\\n/]",
    message:
      'DisabledReasonTooltip 仅承接单行短提示（≤35 字）：禁止多行说明。',
  },
  {
    selector:
      "JSXOpeningElement[name.name='DisabledReasonTooltip'] > JSXAttribute[name.name='reason'] > Literal[value=/^.{36,}$/], JSXOpeningElement[name.name='DisabledReasonTooltip'] > JSXAttribute[name.name='reason'] > JSXExpressionContainer > Literal[value=/^.{36,}$/]",
    message:
      'DisabledReasonTooltip 仅承接单行短提示（≤35 字）：请精简禁用原因文案。',
  },
];

const isNewDateExpression = (node) =>
  node &&
  node.type === 'NewExpression' &&
  node.callee &&
  node.callee.type === 'Identifier' &&
  node.callee.name === 'Date';

const isDateTypeAnnotation = (typeAnnotation) => {
  const inner =
    typeAnnotation && typeAnnotation.type === 'TSTypeAnnotation'
      ? typeAnnotation.typeAnnotation
      : typeAnnotation;
  if (!inner) {
    return false;
  }
  if (
    inner.type === 'TSTypeReference' &&
    inner.typeName &&
    inner.typeName.type === 'Identifier' &&
    inner.typeName.name === 'Date'
  ) {
    return true;
  }
  if (inner.type === 'TSUnionType') {
    return inner.types.some((item) => isDateTypeAnnotation(item));
  }
  return false;
};

const getStaticPropertyName = (member) => {
  if (!member.computed && member.property.type === 'Identifier') {
    return member.property.name;
  }
  if (
    member.computed &&
    member.property.type === 'Literal' &&
    typeof member.property.value === 'string'
  ) {
    return member.property.value;
  }
  return null;
};

const unwrapExpression = (node) => {
  let current = node;
  while (
    current &&
    (current.type === 'TSNonNullExpression' ||
      current.type === 'TSAsExpression' ||
      current.type === 'ChainExpression')
  ) {
    current = current.expression;
  }
  return current;
};

const stxLocalPlugin = {
  rules: {
    'no-date-to-locale-string': {
      meta: {
        type: 'problem',
        schema: [],
      },
      create(context) {
        const scopes = [];
        const pushScope = () => scopes.push(new Set());
        const popScope = () => scopes.pop();
        const markDate = (name) => {
          if (scopes.length > 0) {
            scopes[scopes.length - 1].add(name);
          }
        };
        const isDateVar = (name) => {
          for (let i = scopes.length - 1; i >= 0; i -= 1) {
            if (scopes[i].has(name)) {
              return true;
            }
          }
          return false;
        };
        const registerParams = (params) => {
          for (const param of params) {
            const target =
              param.type === 'AssignmentPattern' ? param.left : param;
            if (
              target.type === 'Identifier' &&
              (isDateTypeAnnotation(target.typeAnnotation) ||
                (param.type === 'AssignmentPattern' &&
                  isNewDateExpression(unwrapExpression(param.right))))
            ) {
              markDate(target.name);
            }
          }
        };
        const enterFunction = (node) => {
          pushScope();
          registerParams(node.params || []);
        };

        return {
          Program: pushScope,
          'Program:exit': popScope,
          BlockStatement: pushScope,
          'BlockStatement:exit': popScope,
          FunctionDeclaration: enterFunction,
          'FunctionDeclaration:exit': popScope,
          FunctionExpression: enterFunction,
          'FunctionExpression:exit': popScope,
          ArrowFunctionExpression: enterFunction,
          'ArrowFunctionExpression:exit': popScope,
          VariableDeclarator(node) {
            if (node.id.type !== 'Identifier') {
              return;
            }
            if (
              isDateTypeAnnotation(node.id.typeAnnotation) ||
              isNewDateExpression(unwrapExpression(node.init))
            ) {
              markDate(node.id.name);
            }
          },
          AssignmentExpression(node) {
            if (
              node.left.type === 'Identifier' &&
              isNewDateExpression(unwrapExpression(node.right))
            ) {
              markDate(node.left.name);
            }
          },
          CallExpression(node) {
            const callee = unwrapExpression(node.callee);
            if (!callee || callee.type !== 'MemberExpression') {
              return;
            }
            const propName = getStaticPropertyName(callee);
            if (!propName) {
              return;
            }
            if (
              propName === 'toLocaleDateString' ||
              propName === 'toLocaleTimeString'
            ) {
              context.report({
                node,
                message:
                  '禁止直接调用 .toLocaleDateString() / .toLocaleTimeString() 格式化时间：请统一使用 @/lib/timezone（formatDateTz / formatTimeTz）。',
              });
              return;
            }
            if (propName === 'toLocaleString') {
              const obj = unwrapExpression(callee.object);
              if (
                isNewDateExpression(obj) ||
                (obj && obj.type === 'Identifier' && isDateVar(obj.name))
              ) {
                context.report({
                  node,
                  message:
                    '禁止直接调用 Date.toLocaleString() 格式化时间：请统一使用 @/lib/timezone（formatDateTimeMinuteTz / formatDateTimeTz / formatDateTz / formatTimeTz）。',
                });
              }
            }
          },
        };
      },
    },
  },
};

const truncatedTitleRestrictedSyntaxRules = [
  {
    selector:
      "JSXOpeningElement:matches([name.name=/^(span|div|p|dd|dt)$/], [name.object.name='motion'][name.property.name='span']):has(JSXAttribute[name.name='title']):has(JSXAttribute[name.name='className'] :matches(Literal[value=/\\btruncate\\b/], TemplateElement[value.raw=/\\btruncate\\b/], MemberExpression[object.name='layout'][property.name=/^(name|sub)$/]))",
    message:
      '禁止在截断文本节点上使用原生 HTML title 兜底：请统一复用 @/components/common/layout 的 <TruncatedText>（静止态零开销 + 主题化溢出浮层）。',
  },
];

const cursorNotAllowedRestrictedSyntaxRules = [
  {
    selector:
      "JSXAttribute[name.name='className'] :matches(Literal[value=/\\bcursor-not-allowed\\b/], TemplateElement[value.raw=/\\bcursor-not-allowed\\b/])",
    message:
      '禁止业务组件使用 cursor-not-allowed（会触发系统红色禁止图标遮挡按钮）：禁用态请保持默认光标，仅靠降透明表达，原因放 Tooltip 或 DisabledReasonTooltip。',
  },
];

const lucideRestrictedImportNames = [
  'AlertTriangle',
  'AlertCircle',
  'CheckCircle',
  'CheckCircle2',
  'XCircle',
  'HelpCircle',
  'Edit',
  'Edit3',
  'PencilLine',
  'RotateCw',
  'Settings2',
  'Sliders',
  'MoreVertical',
  'Globe2',
  'Clock',
  'SearchIcon',
  'CalendarIcon',
  'LogOutIcon',
  'BarChartIcon',
  'GithubIcon',
  'XIcon',
  'CheckIcon',
  'ChevronDownIcon',
  'ChevronLeftIcon',
  'ChevronRightIcon',
  'ChevronUpIcon',
  'CircleIcon',
  'PanelLeftIcon',
  'SunIcon',
  'MoonIcon',
];

const allAppRestrictedSyntaxRulesWithoutIntl = [
  ...baseRestrictedSyntaxRules,
  ...k8sPodStatusRestrictedSyntaxRules,
  ...tableCellRestrictedSyntaxRules,
  ...listRowBadgeRestrictedSyntaxRules,
  ...hintCopyRestrictedSyntaxRules,
];

const allAppRestrictedSyntaxRules = [
  ...allAppRestrictedSyntaxRulesWithoutIntl,
  ...intlDateTimeRestrictedSyntaxRules,
];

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
      'public/monaco/**',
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
      'no-restricted-syntax': ['error', ...allAppRestrictedSyntaxRules],
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@tabler/icons-react',
              message: '禁止引入 @tabler/icons-react：全站图标统一使用 lucide-react 与 @/components/icons/animated。',
            },
            ...monacoRestrictedImportPaths,
          ],
          patterns: [
            {
              group: ['lucide-react'],
              importNames: lucideRestrictedImportNames,
              message: '禁止使用 Lucide 旧状态名、重复动作名或 *Icon 后缀别名：请按 ui-conventions §1 使用标准语义图标。',
            },
            {
              group: ['lucide-react'],
              importNamePattern: '^(?!LucideIcon$)[A-Z].*Icon$',
              message: '禁止从 lucide-react 引入 *Icon 后缀别名：请使用无后缀标准名称。',
            },
            ...monacoRestrictedImportPatterns,
          ],
        },
      ],
    },
  },
  {
    files: ['app/**/*.{ts,tsx}', 'components/common/**/*.{ts,tsx}', 'hooks/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...allAppRestrictedSyntaxRules,
        ...truncatedTitleRestrictedSyntaxRules,
        ...cursorNotAllowedRestrictedSyntaxRules,
      ],
    },
  },
  {
    files: [
      'app/**/*.{ts,tsx}',
      'components/common/**/*.{ts,tsx}',
      'hooks/**/*.{ts,tsx}',
      'lib/**/*.{ts,tsx}',
    ],
    ignores: [
      'lib/timezone.ts',
      '**/__tests__/**',
      '**/*.test.ts',
      '**/*.test.tsx',
    ],
    plugins: {stx: stxLocalPlugin},
    rules: {
      'stx/no-date-to-locale-string': 'error',
    },
  },
  {
    files: ['app/**/*.{ts,tsx}', 'components/**/*.{ts,tsx}', 'hooks/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: 'axios',
              message: '页面、组件与 hooks 不得直接引入 axios：请通过 lib/services/<domain> 的静态 service 调用接口，统一保留 ApiError、401/403/超时与 error_msg 处理。',
            },
            ...monacoRestrictedImportPaths,
          ],
          patterns: [...monacoRestrictedImportPatterns],
        },
      ],
      'no-restricted-globals': [
        'error',
        {
          name: 'fetch',
          message: '页面、组件与 hooks 不得直接调用 fetch：请通过 lib/services/<domain> 的静态 service 调用接口，统一保留 ApiError、401/403/超时与 error_msg 处理。',
        },
      ],
    },
  },
  {
    files: [
      'lib/k8s-pod-status.ts',
      '**/__tests__/**',
      '**/*.test.ts',
      '**/*.test.tsx',
      'e2e/**',
    ],
    rules: {
      'no-restricted-syntax': ['error', ...baseRestrictedSyntaxRules],
    },
  },
  {
    files: ['app/**/*.{ts,tsx}', 'components/**/*.{ts,tsx}', 'hooks/**/*.{ts,tsx}'],
    ignores: [
      'components/ui/**',
      'components/common/admin/TokenManagement.tsx',
      'components/common/admin/UserManagement.tsx',
      'components/common/cluster/upgrade/ClusterUpgradeConfig.tsx',
      'components/common/config/ConfigVersionHistory.tsx',
      'components/common/host/HostMain.tsx',
      'components/common/host/HostTable.tsx',
      'components/common/installer/ContainerRegistryPanel.tsx',
      'components/common/installer/PackageMain.tsx',
      'components/common/plugin/InstallPluginDialog.tsx',
      'components/common/plugin/PluginMain.tsx',
      'components/common/self-upgrade/AgentNodesPanel.tsx',
      'components/common/self-upgrade/ExecuteActions.tsx',
      'components/common/troubleshooting/TroubleshootingMemoryCenter.tsx',
    ],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: 'axios',
              message: '页面、组件与 hooks 不得直接引入 axios：请通过 lib/services/<domain> 的静态 service 调用接口，统一保留 ApiError、401/403/超时与 error_msg 处理。',
            },
            {
              name: '@/components/ui/alert-dialog',
              message: '禁止新增旧版 @/components/ui/alert-dialog 引入：二次确认统一使用基于 Arc Dialog 的 @/components/common/layout/ConfirmDialog。',
            },
            ...monacoRestrictedImportPaths,
          ],
          patterns: [...monacoRestrictedImportPatterns],
        },
      ],
    },
  },
  {
    files: ['components/common/monaco/monaco-client.tsx'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: 'axios',
              message: '页面、组件与 hooks 不得直接引入 axios：请通过 lib/services/<domain> 的静态 service 调用接口，统一保留 ApiError、401/403/超时与 error_msg 处理。',
            },
            {
              name: '@/components/ui/alert-dialog',
              message: '禁止新增旧版 @/components/ui/alert-dialog 引入：二次确认统一使用基于 Arc Dialog 的 @/components/common/layout/ConfirmDialog。',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['components/arc/**/*'],
    rules: {
      'no-restricted-imports': 'off',
    },
  },
  {
    files: ['lib/infra.ts'],
    rules: {
      'no-restricted-syntax': 'off',
    },
  },
  {
    files: [
      'lib/timezone.ts',
      'components/arc/timeline/timeline.tsx',
      'components/arc/date-range-picker/date-range-picker.tsx',
      'components/charts/heat-calendar/utils.ts',
      'components/common/sync/task-schedule-cron.ts',
    ],
    rules: {
      'no-restricted-syntax': ['error', ...allAppRestrictedSyntaxRulesWithoutIntl],
    },
  },
  {
    files: ['components/common/sync/TaskScheduleSidebarPanel.tsx'],
    rules: {
      'no-restricted-syntax': [
        'error',
        ...allAppRestrictedSyntaxRulesWithoutIntl,
        ...truncatedTitleRestrictedSyntaxRules,
        ...cursorNotAllowedRestrictedSyntaxRules,
      ],
    },
  },
  {
    files: ['**/__tests__/**', '**/*.test.ts', '**/*.test.tsx', 'e2e/**'],
    rules: {
      '@typescript-eslint/no-explicit-any': 'off',
      'no-restricted-globals': 'off',
    },
  },
];

export default eslintConfig;
