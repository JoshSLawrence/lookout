{{/*
The prefix of every resource's name: the release name, so `helm install
lookout` makes lookout-api, lookout-web and so on. Short enough for the
longest suffix, -role-setup, to fit in 63 characters.
*/}}
{{- define "lookout.fullname" -}}
{{- .Release.Name | trunc 52 | trimSuffix "-" -}}
{{- end -}}

{{- define "lookout.selectorLabels" -}}
app.kubernetes.io/name: lookout
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "lookout.labels" -}}
{{ include "lookout.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Labels for one component. Call with (dict "ctx" $ "component" "api"). */}}
{{- define "lookout.componentLabels" -}}
{{ include "lookout.labels" .ctx }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "lookout.componentSelectorLabels" -}}
{{ include "lookout.selectorLabels" .ctx }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/* An image reference. Call with (dict "image" .Values.image.server "ctx" $). */}}
{{- define "lookout.image" -}}
{{- $tag := .image.tag | default .ctx.Chart.AppVersion -}}
{{- if .image.digest -}}
{{- printf "%s:%s@%s" .image.repository $tag .image.digest -}}
{{- else -}}
{{- printf "%s:%s" .image.repository $tag -}}
{{- end -}}
{{- end -}}

{{- define "lookout.apiUpstream" -}}
{{- .Values.web.apiUpstream | default (printf "http://%s-api.%s.svc.%s:8081" (include "lookout.fullname" .) .Release.Namespace .Values.clusterDomain) -}}
{{- end -}}

{{- define "lookout.dnsResolver" -}}
{{- .Values.web.dnsResolver | default (printf "kube-dns.kube-system.svc.%s" .Values.clusterDomain) -}}
{{- end -}}

{{/* The Ingress host: ingress.host, or the host of config.publicBaseUrl. */}}
{{- define "lookout.ingressHost" -}}
{{- .Values.ingress.host | default (urlParse .Values.config.publicBaseUrl).hostname -}}
{{- end -}}

{{/*
Pod settings every Lookout pod shares: no service account token, no service
link variables, the restricted Pod Security Standard, and scheduling.
Call with (dict "ctx" $ "uid" 65532).
*/}}
{{- define "lookout.podSpec" -}}
automountServiceAccountToken: false
enableServiceLinks: false
{{- with .ctx.Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
securityContext:
  runAsNonRoot: true
  runAsUser: {{ .uid }}
  runAsGroup: {{ .uid }}
  fsGroup: {{ .uid }}
  seccompProfile:
    type: RuntimeDefault
{{- with .ctx.Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .ctx.Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .ctx.Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* The container security context every Lookout container shares. */}}
{{- define "lookout.containerSecurityContext" -}}
securityContext:
  readOnlyRootFilesystem: true
  allowPrivilegeEscalation: false
  privileged: false
  capabilities:
    drop: [ALL]
{{- end -}}

{{/* Environment variables api, worker and migrate all check. */}}
{{- define "lookout.commonEnv" -}}
- name: LOOKOUT_AZURE
  value: {{ .Values.config.azure | quote }}
- name: LOOKOUT_LOG_LEVEL
  value: {{ .Values.config.logLevel | quote }}
{{- with .Values.config.keyVaultExtraSuffixes }}
- name: LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES
  value: {{ . | quote }}
{{- end }}
{{- with .Values.config.rotationPropagationWait }}
- name: LOOKOUT_ROTATION_PROPAGATION_WAIT
  value: {{ . | quote }}
{{- end }}
{{- end -}}

{{/* Environment variables api and worker share. */}}
{{- define "lookout.runtimeEnv" -}}
{{ include "lookout.commonEnv" . }}
- name: LOOKOUT_DATABASE_URL_FILE
  value: /etc/lookout/database-url
{{- if .Values.secrets.masterKey.name }}
- name: LOOKOUT_MASTER_KEY_FILE
  value: /etc/lookout/master-key
{{- end }}
{{- with .Values.config.publicBaseUrl }}
- name: LOOKOUT_PUBLIC_BASE_URL
  value: {{ . | quote }}
{{- end }}
{{- with .Values.config.fakeMailSmtpAddr }}
- name: LOOKOUT_FAKE_MAIL_SMTP_ADDR
  value: {{ . | quote }}
{{- end }}
{{- end -}}

{{/*
A projected volume source for one Secret key, mounted at the key's
conventional file name. Call with (dict "ref" .Values.secrets.masterKey "path" "master-key").
*/}}
{{- define "lookout.secretSource" -}}
- secret:
    name: {{ .ref.name }}
    items:
      - key: {{ .ref.key }}
        path: {{ .path }}
{{- end -}}

{{/*
Fails the render, saying what to set, when the values can't make a working
deployment.
*/}}
{{- define "lookout.validate" -}}
{{- $v := .Values -}}
{{- if not $v.secrets.databaseUrl.name -}}
{{- fail "secrets.databaseUrl.name is empty: create a Secret holding the app role's database URL and name it here. See \"Running on Kubernetes\" in docs/self-hosting.md." -}}
{{- end -}}
{{- if not $v.secrets.migrateDatabaseUrl.name -}}
{{- fail "secrets.migrateDatabaseUrl.name is empty: create a Secret holding the owner role's database URL and name it here. See \"Running on Kubernetes\" in docs/self-hosting.md." -}}
{{- end -}}
{{- if and (eq $v.secrets.databaseUrl.name $v.secrets.migrateDatabaseUrl.name) (eq $v.secrets.databaseUrl.key $v.secrets.migrateDatabaseUrl.key) -}}
{{- fail "secrets.databaseUrl and secrets.migrateDatabaseUrl name the same Secret key: api and worker connect as the app role and migrate as the owner role, so give each its own URL, preferably in its own Secret." -}}
{{- end -}}
{{- if eq $v.config.azure "real" -}}
{{- if not $v.config.publicBaseUrl -}}
{{- fail "config.publicBaseUrl is empty: set it to the https URL people open Lookout on, such as https://lookout.contoso.example. Real mode needs it." -}}
{{- end -}}
{{- if not $v.config.signinClientId -}}
{{- fail "config.signinClientId is empty: set it to the sign-in app registration's client ID. Real mode needs it." -}}
{{- end -}}
{{- if not $v.secrets.masterKey.name -}}
{{- fail "secrets.masterKey.name is empty: create a Secret holding the master key and name it here. Real mode needs it." -}}
{{- end -}}
{{- if not $v.secrets.signinClientSecret.name -}}
{{- fail "secrets.signinClientSecret.name is empty: create a Secret holding the sign-in app registration's client secret and name it here. Real mode needs it." -}}
{{- end -}}
{{- end -}}
{{- if $v.database.roleSetup.enabled -}}
{{- $rs := $v.database.roleSetup -}}
{{- if not (and $rs.adminServiceFile.name $rs.ownerPassword.name $rs.appPassword.name) -}}
{{- fail "database.roleSetup is enabled, so set database.roleSetup.adminServiceFile.name, ownerPassword.name and appPassword.name to existing Secrets, or turn it off if the database roles exist already." -}}
{{- end -}}
{{- end -}}
{{- if and $v.ingress.enabled (not (include "lookout.ingressHost" .)) -}}
{{- fail "ingress is enabled but has no host: set ingress.host, or config.publicBaseUrl." -}}
{{- end -}}
{{- end -}}

{{/* NetworkPolicy pieces. */}}
{{/* A peer for one component's pods. Call with (dict "ctx" $ "component" "api"). */}}
{{- define "lookout.np.peer" -}}
- podSelector:
    matchLabels:
      {{- include "lookout.componentSelectorLabels" . | nindent 6 }}
{{- end -}}
{{- define "lookout.np.dnsEgress" -}}
- to:
    {{- toYaml .Values.networkPolicy.dns.to | nindent 4 }}
  ports:
    - { protocol: UDP, port: 53 }
    - { protocol: TCP, port: 53 }
{{- end -}}
{{- define "lookout.np.postgresEgress" -}}
- ports:
    - { protocol: TCP, port: {{ .Values.networkPolicy.postgres.port }} }
  {{- with .Values.networkPolicy.postgres.to }}
  to:
    {{- toYaml . | nindent 4 }}
  {{- end }}
{{- end -}}
{{- define "lookout.np.azureEgress" -}}
- ports:
    - { protocol: TCP, port: 443 }
  {{- with .Values.networkPolicy.azureTo }}
  to:
    {{- toYaml . | nindent 4 }}
  {{- end }}
{{- end -}}

{{/*
In fake mode only, egress to the SMTP server that LOOKOUT_FAKE_MAIL_SMTP_ADDR
names, on its port, at any address. Real mode sends email through Graph.
*/}}
{{- define "lookout.np.fakeMailEgress" -}}
{{- if and (eq .Values.config.azure "fake") .Values.config.fakeMailSmtpAddr -}}
- ports:
    - { protocol: TCP, port: {{ splitList ":" .Values.config.fakeMailSmtpAddr | last | int }} }
{{- end -}}
{{- end -}}

{{/*
The labels and, for the copy that runs as a hook, the annotations of a
NetworkPolicy the hook Jobs need. Call with (dict "ctx" $ "hook" true).
*/}}
{{- define "lookout.np.hookMetadata" -}}
labels:
  {{- include "lookout.labels" .ctx | nindent 2 }}
{{- if .hook }}
annotations:
  helm.sh/hook: pre-install,pre-upgrade
  # Before the role setup Job (-10) and migrate (0).
  helm.sh/hook-weight: "-20"
  helm.sh/hook-delete-policy: before-hook-creation,hook-succeeded
{{- end }}
{{- end -}}

{{/* The migrate and role setup Jobs: reached by nothing; reach only DNS and Postgres. */}}
{{- define "lookout.np.jobs" -}}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{ include "lookout.fullname" .ctx }}-jobs{{ if .hook }}-hook{{ end }}
  {{- include "lookout.np.hookMetadata" . | nindent 2 }}
spec:
  podSelector:
    matchLabels:
      {{- include "lookout.selectorLabels" .ctx | nindent 6 }}
    matchExpressions:
      - { key: app.kubernetes.io/component, operator: In, values: [migrate, role-setup] }
  policyTypes: [Ingress, Egress]
  ingress: []
  egress:
    {{- include "lookout.np.dnsEgress" .ctx | nindent 4 }}
    {{- include "lookout.np.postgresEgress" .ctx | nindent 4 }}
{{- end -}}

{{/* Postgres, in this namespace: reached only by Lookout's database clients. */}}
{{- define "lookout.np.postgres" -}}
{{- $np := .ctx.Values.networkPolicy -}}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{ include "lookout.fullname" .ctx }}-postgres{{ if .hook }}-hook{{ end }}
  {{- include "lookout.np.hookMetadata" . | nindent 2 }}
spec:
  podSelector:
    matchLabels:
      {{- toYaml $np.postgres.podSelector | nindent 6 }}
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              {{- include "lookout.selectorLabels" .ctx | nindent 14 }}
            matchExpressions:
              - { key: app.kubernetes.io/component, operator: In, values: [api, worker, migrate, role-setup] }
      ports:
        - { protocol: TCP, port: {{ $np.postgres.port }} }
{{- end -}}
