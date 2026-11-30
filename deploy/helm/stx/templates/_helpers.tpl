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

{{- define "stx.imageTag" -}}
{{- .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{- define "stx.targetNamespaces" -}}
{{- if .Values.rbac.targetNamespaces }}
{{- join "," .Values.rbac.targetNamespaces }}
{{- else }}
{{- .Release.Namespace }}
{{- end }}
{{- end }}

{{- define "stx.defaultExternalURL" -}}
{{- if .Values.allInOne.enabled }}
{{- printf "http://%s.%s.svc.cluster.local:17800" (include "stx.fullname" .) .Release.Namespace }}
{{- else }}
{{- printf "http://%s-backend.%s.svc.cluster.local:17800" (include "stx.fullname" .) .Release.Namespace }}
{{- end }}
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
- name: STX_EXTERNAL_URL
  value: {{ .Values.app.externalURL | default (include "stx.defaultExternalURL" .) | quote }}
{{- if .Values.app.consoleURL }}
- name: STX_CONSOLE_URL
  value: {{ .Values.app.consoleURL | quote }}
{{- end }}
{{- if ne .Values.database.type "sqlite" }}
- name: STX_DATABASE_TYPE
  value: {{ .Values.database.type | quote }}
- name: STX_DATABASE_HOST
  value: {{ .Values.database.host | quote }}
- name: STX_DATABASE_PORT
  value: {{ .Values.database.port | quote }}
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
{{- end }}
