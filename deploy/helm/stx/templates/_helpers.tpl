{{- define "stx.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "stx.fullname" -}}
{{- if contains .Chart.Name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{- define "stx.labels" -}}
app.kubernetes.io/name: {{ include "stx.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "stx.selectorLabels" -}}
app.kubernetes.io/name: {{ include "stx.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "stx.serviceAccountName" -}}
{{- if .Values.serviceAccount.name }}
{{- .Values.serviceAccount.name }}
{{- else if .Values.serviceAccount.create }}
{{- include "stx.fullname" . }}
{{- else }}
{{- "default" }}
{{- end }}
{{- end }}

{{- define "stx.authSecretName" -}}
{{- .Values.auth.existingSecret | default (printf "%s-auth" (include "stx.fullname" .)) }}
{{- end }}

{{- define "stx.dbSelectorLabels" -}}
app.kubernetes.io/name: {{ include "stx.name" .root }}-{{ .component }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{- define "stx.mysqlSecretName" -}}
{{- .Values.mysql.auth.existingSecret | default (printf "%s-mysql" (include "stx.fullname" .)) }}
{{- end }}

{{- define "stx.postgresqlSecretName" -}}
{{- .Values.postgresql.auth.existingSecret | default (printf "%s-postgresql" (include "stx.fullname" .)) }}
{{- end }}

{{- define "stx.locale" -}}
{{- $loc := lower (default "zh" .Values.locale) -}}
{{- if eq $loc "en" -}}en{{- else -}}zh{{- end -}}
{{- end }}

{{- define "stx.imageMirror" -}}
{{- if .Values.image -}}
{{- lower (default "" .Values.image.mirror) -}}
{{- end -}}
{{- end }}

{{- define "stx.imageRegistry" -}}
{{- if and .Values.image .Values.image.registry -}}
{{- .Values.image.registry -}}
{{- else if eq (include "stx.imageMirror" .) "cn" -}}
{{- "swr.cn-east-3.myhuaweicloud.com/stx" -}}
{{- else -}}
{{- "ghcr.io/leonyoah" -}}
{{- end -}}
{{- end }}

{{- define "stx.mysqlImageRepository" -}}
{{- if and .Values.mysql .Values.mysql.image .Values.mysql.image.repository -}}
{{- .Values.mysql.image.repository -}}
{{- else if eq (include "stx.imageMirror" .) "cn" -}}
{{- "swr.cn-east-3.myhuaweicloud.com/stx/mysql" -}}
{{- else -}}
{{- "mysql" -}}
{{- end -}}
{{- end }}

{{- define "stx.postgresqlImageRepository" -}}
{{- if and .Values.postgresql .Values.postgresql.image .Values.postgresql.image.repository -}}
{{- .Values.postgresql.image.repository -}}
{{- else if eq (include "stx.imageMirror" .) "cn" -}}
{{- "swr.cn-east-3.myhuaweicloud.com/stx/postgres" -}}
{{- else -}}
{{- "postgres" -}}
{{- end -}}
{{- end }}

{{- define "stx.postgresqlEnabled" -}}
{{- if and .Values.postgresql .Values.postgresql.enabled -}}true{{- end -}}
{{- end }}

{{- define "stx.mysqlEnabled" -}}
{{- $hasExplicit := and .Values.mysql (hasKey .Values.mysql "enabled") (kindIs "bool" .Values.mysql.enabled) -}}
{{- if $hasExplicit -}}
{{- if .Values.mysql.enabled -}}true{{- end -}}
{{- else -}}
{{- $pgEnabled := and .Values.postgresql .Values.postgresql.enabled -}}
{{- $dbType := lower (default "" .Values.database.type) -}}
{{- $hasHost := not (empty .Values.database.host) -}}
{{- if and (not $pgEnabled) (not $hasHost) (or (eq $dbType "") (eq $dbType "mysql")) -}}true{{- end -}}
{{- end -}}
{{- end }}

{{- define "stx.effectiveDatabaseType" -}}
{{- if include "stx.mysqlEnabled" . -}}mysql
{{- else if include "stx.postgresqlEnabled" . -}}postgres
{{- else if .Values.database.type -}}{{ lower .Values.database.type }}
{{- else -}}sqlite
{{- end -}}
{{- end }}

{{- define "stx.databasePort" -}}
{{- $dbType := lower (default "" .Values.database.type) -}}
{{- if .Values.database.port }}
{{- .Values.database.port }}
{{- else if eq $dbType "mysql" }}
{{- 3306 }}
{{- else if eq $dbType "postgres" }}
{{- 5432 }}
{{- end }}
{{- end }}

{{- define "stx.dbWaitInitContainer" -}}
{{- $root := .root -}}
{{- if include "stx.mysqlEnabled" $root }}
- name: wait-for-mysql
  image: {{ .image | quote }}
  imagePullPolicy: {{ $root.Values.image.pullPolicy }}
  {{- with $root.Values.backend.securityContext }}
  securityContext:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  command: ["bash", "-c", "until (echo > /dev/tcp/{{ include "stx.fullname" $root }}-mysql/3306) 2>/dev/null; do sleep 2; done"]
{{- else if include "stx.postgresqlEnabled" $root }}
- name: wait-for-postgresql
  image: {{ .image | quote }}
  imagePullPolicy: {{ $root.Values.image.pullPolicy }}
  {{- with $root.Values.backend.securityContext }}
  securityContext:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  command: ["bash", "-c", "until (echo > /dev/tcp/{{ include "stx.fullname" $root }}-postgresql/5432) 2>/dev/null; do sleep 2; done"]
{{- end }}
{{- end }}

{{- define "stx.validate" -}}
{{- $rawLocale := lower (default "zh" .Values.locale) -}}
{{- if and (ne $rawLocale "zh") (ne $rawLocale "en") }}
{{- fail "locale 必须是 zh 或 en / locale must be zh or en" }}
{{- end }}
{{- $mirror := include "stx.imageMirror" . -}}
{{- if and (ne $mirror "") (ne $mirror "global") (ne $mirror "cn") }}
{{- fail "image.mirror 必须是空值、global 或 cn / image.mirror must be empty, global, or cn" }}
{{- end }}
{{- $dbType := lower (default "" .Values.database.type) -}}
{{- if and (ne $dbType "") (ne $dbType "sqlite") (ne $dbType "mysql") (ne $dbType "postgres") }}
{{- fail "database.type 必须是空值、sqlite、mysql 或 postgres / database.type must be empty, sqlite, mysql, or postgres" }}
{{- end }}
{{- $mysqlEnabled := include "stx.mysqlEnabled" . -}}
{{- $pgEnabled := include "stx.postgresqlEnabled" . -}}
{{- $hasHost := not (empty .Values.database.host) -}}
{{- if and $mysqlEnabled $pgEnabled }}
{{- fail "mysql.enabled 与 postgresql.enabled 不能同时为 true，内置数据库只能启用一个 / mysql.enabled and postgresql.enabled cannot both be true; enable at most one built-in database" }}
{{- end }}
{{- if $mysqlEnabled }}
{{- if $hasHost }}
{{- fail "启用内置 MySQL（mysql.enabled=true）时 database.host 必须为空 / database.host must be empty when the built-in MySQL is enabled" }}
{{- end }}
{{- if and (ne $dbType "") (ne $dbType "sqlite") (ne $dbType "mysql") }}
{{- fail "启用内置 MySQL 时 database.type 只能为空、sqlite 或 mysql / database.type must be empty, sqlite or mysql when the built-in MySQL is enabled" }}
{{- end }}
{{- end }}
{{- if $pgEnabled }}
{{- if $hasHost }}
{{- fail "启用内置 PostgreSQL（postgresql.enabled=true）时 database.host 必须为空 / database.host must be empty when the built-in PostgreSQL is enabled" }}
{{- end }}
{{- if and (ne $dbType "") (ne $dbType "sqlite") (ne $dbType "postgres") }}
{{- fail "启用内置 PostgreSQL 时 database.type 只能为空、sqlite 或 postgres / database.type must be empty, sqlite or postgres when the built-in PostgreSQL is enabled" }}
{{- end }}
{{- end }}
{{- if and $hasHost (or (eq $dbType "") (eq $dbType "sqlite")) }}
{{- fail "设置 database.host 时必须将 database.type 指定为 mysql 或 postgres / database.type must be mysql or postgres when database.host is set" }}
{{- end }}
{{- if and (eq $dbType "mysql") (not $mysqlEnabled) (not $hasHost) }}
{{- fail "database.type=mysql 且未启用内置 MySQL 时必须提供 database.host / database.host is required when database.type=mysql and the built-in MySQL is not enabled" }}
{{- end }}
{{- if and (eq $dbType "postgres") (not $pgEnabled) (not $hasHost) }}
{{- fail "database.type=postgres 且未启用内置 PostgreSQL 时必须提供 database.host / database.host is required when database.type=postgres and the built-in PostgreSQL is not enabled" }}
{{- end }}
{{- $grpcType := include "stx.grpcServiceType" . }}
{{- if and (ne $grpcType "ClusterIP") (ne $grpcType "NodePort") (ne $grpcType "LoadBalancer") }}
{{- fail "grpc.service.type must be one of ClusterIP, NodePort, or LoadBalancer" }}
{{- end }}
{{- end }}

{{- define "stx.imageTag" -}}
{{- .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{- define "stx.stringMap" -}}
{{- range $k, $v := . }}
{{ $k }}: {{ $v | toString | quote }}
{{- end }}
{{- end }}

{{- define "stx.targetNamespaces" -}}
{{- if .Values.rbac.targetNamespaces }}
{{- join "," .Values.rbac.targetNamespaces }}
{{- else }}
{{- .Release.Namespace }}
{{- end }}
{{- end }}

{{- define "stx.backendServiceName" -}}
{{- if .Values.allInOne.enabled }}
{{- include "stx.fullname" . }}
{{- else }}
{{- printf "%s-backend" (include "stx.fullname" .) }}
{{- end }}
{{- end }}

{{- define "stx.grpcServiceType" -}}
{{- if and .Values.grpc .Values.grpc.service .Values.grpc.service.type }}
{{- .Values.grpc.service.type }}
{{- else }}
{{- "ClusterIP" }}
{{- end }}
{{- end }}

{{- define "stx.grpcServiceEnabled" -}}
{{- if ne (include "stx.grpcServiceType" .) "ClusterIP" }}
{{- "true" }}
{{- end }}
{{- end }}

{{- define "stx.grpcServiceName" -}}
{{- if include "stx.grpcServiceEnabled" . }}
{{- printf "%s-grpc" (include "stx.fullname" .) }}
{{- else }}
{{- include "stx.backendServiceName" . }}
{{- end }}
{{- end }}

{{- define "stx.defaultExternalURL" -}}
{{- printf "http://%s.%s.svc.cluster.local:17800" (include "stx.backendServiceName" .) .Release.Namespace }}
{{- end }}

{{- define "stx.defaultPublicURL" -}}
{{- if and .Values.ingress.enabled .Values.ingress.host -}}
{{- $scheme := "http" -}}
{{- if .Values.ingress.tls -}}
{{- $scheme = "https" -}}
{{- end -}}
{{- printf "%s://%s" $scheme .Values.ingress.host -}}
{{- end -}}
{{- end }}

{{- define "stx.frontendServiceName" -}}
{{- if .Values.allInOne.enabled }}
{{- include "stx.fullname" . }}
{{- else }}
{{- printf "%s-frontend" (include "stx.fullname" .) }}
{{- end }}
{{- end }}

{{- define "stx.backendEnv" -}}
- name: TZ
  value: {{ .Values.timezone | default "Asia/Shanghai" | quote }}
- name: STX_POD_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: STX_SERVICE_ACCOUNT
  value: {{ include "stx.serviceAccountName" . | quote }}
- name: STX_HELM_RELEASE
  value: {{ .Release.Name | quote }}
- name: STX_GRPC_SERVICE_NAME
  value: {{ include "stx.grpcServiceName" . | quote }}
- name: STX_K8S_TARGET_NAMESPACES
  value: {{ include "stx.targetNamespaces" . | quote }}
- name: STX_K8S_LOCAL_AUTO_REGISTER
  value: {{ .Values.localCluster.autoRegister | quote }}
- name: STX_SESSION_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ include "stx.authSecretName" . }}
      key: {{ .Values.auth.sessionSecretKey }}
- name: STX_DEFAULT_ADMIN_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "stx.authSecretName" . }}
      key: {{ .Values.auth.adminPasswordKey }}
{{- $publicURL := include "stx.defaultPublicURL" . }}
{{- $consoleURL := .Values.app.consoleURL | default $publicURL }}
- name: STX_EXTERNAL_URL
  value: {{ .Values.app.externalURL | default (include "stx.defaultExternalURL" .) | quote }}
{{- if $publicURL }}
- name: STX_PUBLIC_URL
  value: {{ $publicURL | quote }}
{{- end }}
{{- if $consoleURL }}
- name: STX_CONSOLE_URL
  value: {{ $consoleURL | quote }}
{{- end }}
{{- if and .Values.grpc .Values.grpc.externalAddr }}
- name: STX_GRPC_EXTERNAL_ADDR
  value: {{ .Values.grpc.externalAddr | quote }}
{{- end }}
{{- $dbType := lower (default "" .Values.database.type) -}}
{{- if include "stx.mysqlEnabled" . }}
- name: STX_DATABASE_TYPE
  value: "mysql"
- name: STX_DATABASE_HOST
  value: {{ printf "%s-mysql" (include "stx.fullname" .) | quote }}
- name: STX_DATABASE_PORT
  value: "3306"
- name: STX_DATABASE_USERNAME
  value: {{ .Values.database.username | default "stx" | quote }}
- name: STX_DATABASE_DATABASE
  value: {{ .Values.database.name | quote }}
- name: STX_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "stx.mysqlSecretName" . }}
      key: {{ .Values.mysql.auth.passwordKey | default "password" }}
{{- else if include "stx.postgresqlEnabled" . }}
- name: STX_DATABASE_TYPE
  value: "postgres"
- name: STX_DATABASE_HOST
  value: {{ printf "%s-postgresql" (include "stx.fullname" .) | quote }}
- name: STX_DATABASE_PORT
  value: "5432"
- name: STX_DATABASE_USERNAME
  value: {{ .Values.database.username | default "stx" | quote }}
- name: STX_DATABASE_DATABASE
  value: {{ .Values.database.name | quote }}
- name: STX_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "stx.postgresqlSecretName" . }}
      key: {{ .Values.postgresql.auth.passwordKey | default "password" }}
{{- else if and $dbType (ne $dbType "sqlite") }}
- name: STX_DATABASE_TYPE
  value: {{ $dbType | quote }}
- name: STX_DATABASE_HOST
  value: {{ .Values.database.host | quote }}
- name: STX_DATABASE_PORT
  value: {{ include "stx.databasePort" . | quote }}
- name: STX_DATABASE_USERNAME
  value: {{ .Values.database.username | quote }}
- name: STX_DATABASE_DATABASE
  value: {{ .Values.database.name | quote }}
{{- if .Values.database.existingSecret }}
- name: STX_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .Values.database.existingSecret }}
      key: {{ .Values.database.passwordKey }}
{{- end }}
{{- end }}
{{- with .Values.backend.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end }}
