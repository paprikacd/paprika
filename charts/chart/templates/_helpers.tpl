{{/*
Expand the name of the chart.
*/}}
{{- define "paprika.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "paprika.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/* Shared secret and destination for the in-process Insights API proxy. */}}
{{- /*
  paprika.insightsWaitMillis converts an insights.capacity wait (a whole number
  of seconds such as "2s", or of milliseconds such as "500ms") to milliseconds.
  Other units fail the render, so the wait sum can be checked here.
*/ -}}
{{- define "paprika.insightsWaitMillis" -}}
{{- $v := toString .value -}}
{{- if regexMatch "^[0-9]+s$" $v -}}
{{- mul (trimSuffix "s" $v | int) 1000 -}}
{{- else if regexMatch "^[0-9]+ms$" $v -}}
{{- trimSuffix "ms" $v | int -}}
{{- else -}}
{{- fail (printf "insights.capacity.%s %q must be whole seconds such as 2s or milliseconds such as 500ms" .field $v) -}}
{{- end -}}
{{- end -}}

{{- define "paprika.insightsEnv" -}}
{{- if .Values.insights.enabled }}
- name: PAPRIKA_INSIGHTS_URL
  value: http://{{ include "paprika.resourceName" (dict "suffix" "insights" "context" .) }}.{{ .Release.Namespace }}.svc.cluster.local:8090
- name: PAPRIKA_INSIGHTS_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ required "insights.token.existingSecretName is required when Insights is enabled" .Values.insights.token.existingSecretName }}
      key: {{ .Values.insights.token.existingSecretKey | default "token" }}
{{- end }}
{{- end }}

{{/*
Namespace for generated references.
Always uses the Helm release namespace.
*/}}
{{- define "paprika.namespaceName" -}}
{{- .Release.Namespace }}
{{- end }}

{{/*
Resource name with proper truncation for Kubernetes 63-character limit.
Takes a dict with:
  - .suffix: Resource name suffix (e.g., "metrics", "webhook")
  - .context: Template context (root context with .Values, .Release, etc.)
Dynamically calculates safe truncation to ensure total name length <= 63 chars.
*/}}
{{- define "paprika.resourceName" -}}
{{- $fullname := include "paprika.fullname" .context }}
{{- $suffix := .suffix }}
{{- $maxLen := sub 62 (len $suffix) | int }}
{{- if gt (len $fullname) $maxLen }}
{{- printf "%s-%s" (trunc $maxLen $fullname | trimSuffix "-") $suffix | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" $fullname $suffix | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{/*
ServiceAccount name to use.
If serviceAccount.enable is false and serviceAccount.name is set, use that name.
Otherwise, use the standard resourceName helper with "controller-manager" suffix.
*/}}
{{- define "paprika.serviceAccountName" -}}
{{- if and (not (.Values.serviceAccount.enable | default true)) .Values.serviceAccount.name }}
{{- .Values.serviceAccount.name }}
{{- else }}
{{- include "paprika.resourceName" (dict "suffix" "controller-manager" "context" .) }}
{{- end }}
{{- end }}

{{/*
Cache environment variables shared across all components.
*/}}
{{- define "paprika.cacheEnv" -}}
{{- if .Values.redis.enabled }}
- name: PAPRIKA_CACHE_BACKEND
  value: "redis"
- name: PAPRIKA_REDIS_ADDR
  value: {{ .Values.redis.addr | quote }}
{{- if .Values.redis.password }}
- name: PAPRIKA_REDIS_PASSWORD
  value: {{ .Values.redis.password | quote }}
{{- end }}
- name: PAPRIKA_REDIS_DB
  value: {{ .Values.redis.db | quote }}
{{- end }}
{{- end }}

{{/*
Audit logging environment variable. When audit is enabled, the API server
records structured JSON audit events for mutating operations to stdout.
*/}}
{{- define "paprika.auditEnv" -}}
{{- if .Values.audit.enabled }}
- name: PAPRIKA_AUDIT_ENABLED
  value: "true"
{{- end }}
{{- end }}

{{/*
Downward API environment variables for resource identification. Always emitted
on every component so traces/metrics/logs can attribute back to the running Pod
without extra configuration.
*/}}
{{- define "paprika.downwardEnv" -}}
- name: PAPRIKA_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: PAPRIKA_POD_NAME
  valueFrom:
    fieldRef:
      fieldPath: metadata.name
{{- end }}

{{/*
OpenTelemetry environment variables. Emitted only when otel.enabled is true.
Ref: https://opentelemetry.io/docs/specs/otel/configuration/sdk-environment-variables/
*/}}
{{- define "paprika.otelEnv" -}}
{{- if .Values.otel.enabled }}
- name: OTEL_EXPORTER_OTLP_ENDPOINT
  value: {{ .Values.otel.endpoint | quote }}
- name: OTEL_EXPORTER_OTLP_PROTOCOL
  value: {{ .Values.otel.protocol | quote }}
- name: OTEL_EXPORTER_OTLP_INSECURE
  value: {{ .Values.otel.insecure | quote }}
{{- if .Values.otel.certificatePath }}
- name: OTEL_EXPORTER_OTLP_CERTIFICATE
  value: {{ .Values.otel.certificatePath | quote }}
{{- end }}
{{- if .Values.otel.sampler }}
- name: OTEL_TRACES_SAMPLER
  value: {{ .Values.otel.sampler | quote }}
{{- end }}
{{- if .Values.otel.samplerArg }}
- name: OTEL_TRACES_SAMPLER_ARG
  value: {{ .Values.otel.samplerArg | quote }}
{{- end }}
- name: OTEL_PROPAGATORS
  value: {{ .Values.otel.propagators | quote }}
{{- $attrs := list -}}
{{- range $k, $v := .Values.otel.resourceAttributes }}
{{- $attrs = append $attrs (printf "%s=%v" $k $v) }}
{{- end }}
{{- if $attrs }}
- name: OTEL_RESOURCE_ATTRIBUTES
  value: {{ join "," $attrs | quote }}
{{- end }}
{{- $hdrs := list -}}
{{- range $k, $v := .Values.otel.headers }}
{{- $hdrs = append $hdrs (printf "%s=%v" $k $v) }}
{{- end }}
{{- if $hdrs }}
- name: OTEL_EXPORTER_OTLP_HEADERS
  value: {{ join "," $hdrs | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Common labels applied to all resources.
Emits only .Values.commonLabels entries, excluding the standard Helm labels
since each resource template adds those individually.
*/}}
{{- define "paprika.commonLabels" -}}
{{- with .Values.commonLabels }}
{{- toYaml . }}
{{- end }}
{{- end }}

{{/*
Extra environment variables (value literals) for a component.
Takes the component's .extraEnv list.
*/}}
{{- define "paprika.extraEnv" -}}
{{- range . }}
{{- if and .name (or (hasKey . "value") (hasKey . "valueFrom")) }}
- name: {{ .name }}
  {{- if hasKey . "value" }}
  value: {{ .value | quote }}
  {{- else }}
  valueFrom:
    {{- toYaml .valueFrom | nindent 4 }}
  {{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Extra environment variable sources (ConfigMapRef/SecretRef) for a component.
Takes the component's .extraEnvFrom list.
*/}}
{{- define "paprika.extraEnvFrom" -}}
{{- range . }}
{{- toYaml . | nindent 0 }}
{{- end }}
{{- end }}

{{/*
GitHub Actions token exchange environment shared between manager (monolith) and
api-server deployments.
*/}}
{{- define "paprika.githubActionsTokenExchangeEnv" -}}
{{- if .Values.githubActionsTokenExchange.enabled }}
{{- if not .Values.githubActionsTokenExchange.repository }}
{{- fail "githubActionsTokenExchange.repository is required when githubActionsTokenExchange.enabled=true" }}
{{- end }}
{{- if not .Values.githubActionsTokenExchange.allowedEventNames }}
{{- fail "githubActionsTokenExchange.allowedEventNames is required when githubActionsTokenExchange.enabled=true" }}
{{- end }}
{{- if not .Values.githubActionsTokenExchange.ref }}
{{- fail "githubActionsTokenExchange.ref is required when githubActionsTokenExchange.enabled=true" }}
{{- end }}
{{- if not .Values.githubActionsTokenExchange.allowedWorkflowRefs }}
{{- fail "githubActionsTokenExchange.allowedWorkflowRefs is required when githubActionsTokenExchange.enabled=true" }}
{{- end }}
{{- if not .Values.githubActionsTokenExchange.jobWorkflowRef }}
{{- fail "githubActionsTokenExchange.jobWorkflowRef is required when githubActionsTokenExchange.enabled=true" }}
{{- end }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_ENABLED
  value: "true"
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_AUDIENCE
  value: {{ .Values.githubActionsTokenExchange.audience | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_REPOSITORY
  value: {{ .Values.githubActionsTokenExchange.repository | quote }}
{{- with .Values.githubActionsTokenExchange.environment }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_ENVIRONMENT
  value: {{ . | quote }}
{{- end }}
{{- with .Values.githubActionsTokenExchange.subject }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_SUBJECT
  value: {{ . | quote }}
{{- end }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_ALLOWED_EVENT_NAMES
  value: {{ join "," .Values.githubActionsTokenExchange.allowedEventNames | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_REF
  value: {{ .Values.githubActionsTokenExchange.ref | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_ALLOWED_WORKFLOW_REFS
  value: {{ join "," .Values.githubActionsTokenExchange.allowedWorkflowRefs | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_JOB_WORKFLOW_REF
  value: {{ .Values.githubActionsTokenExchange.jobWorkflowRef | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_SERVICE_ACCOUNT_NAMESPACE
  value: {{ default .Release.Namespace .Values.githubActionsTokenExchange.serviceAccount.namespace | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_SERVICE_ACCOUNT_NAME
  value: {{ .Values.githubActionsTokenExchange.serviceAccount.name | quote }}
- name: PAPRIKA_GITHUB_ACTIONS_TOKEN_EXCHANGE_TOKEN_TTL
  value: {{ .Values.githubActionsTokenExchange.tokenTTL | quote }}
{{- end }}
{{- end }}

{{/*
Auth CLI args shared between manager (monolith) and api-server deployments.
*/}}
{{- define "paprika.authArgs" -}}
{{- if .Values.auth.enabled }}
- --auth-enabled=true
{{- if .Values.auth.basic.enabled }}
- --auth-basic-username={{ .Values.auth.basic.username }}
- --auth-basic-password-hash={{ .Values.auth.basic.passwordHash }}
{{- end }}
{{- if .Values.auth.oidc.enabled }}
- --auth-oidc-issuer-url={{ .Values.auth.oidc.issuerURL }}
{{- /* Empty values must not render as bare --flag= — fall through to the
binary default instead of handing flag parsing an empty string. */}}
{{- if .Values.auth.oidc.clientID }}
- --auth-oidc-client-id={{ .Values.auth.oidc.clientID }}
{{- end }}
{{- if .Values.auth.oidc.redirectURL }}
- --auth-oidc-redirect-url={{ .Values.auth.oidc.redirectURL }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/*
--api-log-stream-limit for the process that serves the API: the split-mode
api-server, or the monolith manager (Deployment or sharded StatefulSet). The
value is passed only when set. Unset (null) omits the flag, so the binary
default of 8 applies and an image built before the flag existed still starts.
A set value must be a positive integer; zero and negatives fail the render.
Emits the bare flag; callers add the list dash.
*/}}
{{- define "paprika.logStreamLimitArg" -}}
{{- $raw := .Values.apiServer.logStreamLimit -}}
{{- if not (kindIs "invalid" $raw) -}}
{{- if lt (int $raw) 1 -}}
{{- fail "apiServer.logStreamLimit must be a positive integer" -}}
{{- end -}}
--api-log-stream-limit={{ int $raw }}
{{- end -}}
{{- end -}}

{{/*
Console and inline-webhook listener args for the controller-manager in split
mode. The split-mode manager opens neither listener: the api-server serves the
console, the API, the satellite link and the token exchange, and the
webhook-receiver deployment serves /webhook. An empty address disables a
listener. Renders nothing in monolith mode.
*/}}
{{- define "paprika.managerSplitListenerArgs" -}}
{{- if eq .Values.deploymentMode "split" }}
- --ui-bind-address=
- --inline-webhook-bind-address=
{{- end }}
{{- end }}

{{/*
manager.args for the controller-manager. In split mode, entries in the
--flag=value form that name the console or the inline webhook listener are
dropped, so they cannot re-enable a listener the split-mode manager is meant to
leave off. The bare flag name (the two-item form, "--ui-bind-address", ":3000")
is rejected instead: dropping only the flag would leave its value behind as a
positional argument.
*/}}
{{- define "paprika.managerArgs" -}}
{{- $split := eq .Values.deploymentMode "split" }}
{{- range .Values.manager.args }}
{{- if kindIs "invalid" . }}
{{- fail "manager.args: an item is null. Remove the empty item." }}
{{- end }}
{{- $arg := toString . | trim }}
{{- if and $split (or (eq $arg "--ui-bind-address") (eq $arg "--inline-webhook-bind-address")) }}
{{- fail (printf "manager.args: %s cannot be given as a separate item in split mode. The split-mode manager opens neither listener, so remove that item and its value." $arg) }}
{{- end }}
{{- if not (and $split (or (hasPrefix "--ui-bind-address" $arg) (hasPrefix "--inline-webhook-bind-address" $arg))) }}
- {{ $arg }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Reconcile-rate tuning args shared by operator and api modes. Empty fields are
omitted so the binary defaults apply; set them to tune a large fleet without
touching manager.args.
*/}}
{{- define "paprika.reconcileArgs" -}}
{{- $r := .Values.manager.reconcile -}}
{{- if $r }}
{{- if $r.transientRequeue }}
- --application-transient-requeue={{ $r.transientRequeue }}
{{- end }}
{{- if $r.sourceResolveTTL }}
- --application-source-resolve-ttl={{ $r.sourceResolveTTL }}
{{- end }}
{{- if $r.repoServerTimeout }}
- --application-repo-server-timeout={{ $r.repoServerTimeout }}
{{- end }}
{{- if $r.cacheResyncPeriod }}
- --cache-resync-period={{ $r.cacheResyncPeriod }}
{{- end }}
{{- with $r.maxConcurrentReconciles }}
{{- if .application }}
- --application-max-concurrent-reconciles={{ .application }}
{{- end }}
{{- if .release }}
- --release-max-concurrent-reconciles={{ .release }}
{{- end }}
{{- if .stage }}
- --stage-max-concurrent-reconciles={{ .stage }}
{{- end }}
{{- if .pipeline }}
- --pipeline-max-concurrent-reconciles={{ .pipeline }}
{{- end }}
{{- end }}
{{- with $r.rateLimit }}
{{- /* null/absent must not render — an empty flag value crashes flag parsing
on startup — but an explicit 0 (rate limiting off) must. */}}
{{- if not (kindIs "invalid" .globalRate) }}
- --reconcile-global-rate={{ .globalRate }}
{{- end }}
{{- if .globalBurst }}
- --reconcile-global-burst={{ .globalBurst }}
{{- end }}
{{- if .appRate }}
- --reconcile-app-rate={{ .appRate }}
{{- end }}
{{- if .appBurst }}
- --reconcile-app-burst={{ .appBurst }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Validate OIDC Secret configuration. Inline secrets are rejected to keep them
out of Helm values and rendered process arguments. Public clients may leave
both Secret reference fields empty.
*/}}
{{- define "paprika.validateOIDCSecret" -}}
{{- if .Values.auth.oidc.clientSecret -}}
{{- fail "auth.oidc.clientSecret is no longer supported; create a Kubernetes Secret and set auth.oidc.existingSecretName/existingSecretKey" -}}
{{- end -}}
{{- if ne (empty .Values.auth.oidc.existingSecretName) (empty .Values.auth.oidc.existingSecretKey) -}}
{{- fail "auth.oidc.existingSecretName and auth.oidc.existingSecretKey must both be set" -}}
{{- end -}}
{{- if and .Values.auth.oidc.enabled (empty .Values.auth.oidc.clientID) -}}
{{- fail "auth.oidc.clientID is required when auth.oidc.enabled=true: an empty client ID renders --auth-oidc-client-id= and the api-server fails startup with 'oidc client ID is required'" -}}
{{- end -}}
{{- if and .Values.auth.oidc.enabled (empty .Values.auth.oidc.issuerURL) -}}
{{- fail "auth.oidc.issuerURL is required when auth.oidc.enabled=true" -}}
{{- end -}}
{{- end -}}

{{/*
Reject enabled-but-unset feature values that would render empty --flag= args
(and crash typed flag parsing at pod start) or silently broken auth.
*/}}
{{- define "paprika.validateRequiredArgs" -}}
{{- if and .Values.auth.enabled .Values.auth.basic.enabled }}
{{- if not .Values.auth.basic.username }}
{{- fail "auth.basic.username is required when auth.basic.enabled=true" }}
{{- end }}
{{- if not .Values.auth.basic.passwordHash }}
{{- fail "auth.basic.passwordHash is required when auth.basic.enabled=true" }}
{{- end }}
{{- end }}
{{- if and .Values.auth.enabled .Values.auth.oidc.enabled }}
{{- if not .Values.auth.oidc.issuerURL }}
{{- fail "auth.oidc.issuerURL is required when auth.oidc.enabled=true" }}
{{- end }}
{{- end }}
{{- if .Values.mcp.enabled }}
{{- if not .Values.mcp.oauth.clientId }}
{{- fail "mcp.oauth.clientId is required when mcp.enabled=true" }}
{{- end }}
{{- if not .Values.mcp.oauth.redirectUris }}
{{- fail "mcp.oauth.redirectUris is required when mcp.enabled=true" }}
{{- end }}
{{- if not .Values.mcp.publicURL }}
{{- fail "mcp.publicURL is required when mcp.enabled=true" }}
{{- end }}
{{- end }}
{{- end -}}

{{/*
OIDC client secret environment variable shared by authenticated API workloads.
*/}}
{{- define "paprika.oidcSecretEnv" -}}
{{- if and .Values.auth.enabled .Values.auth.oidc.enabled -}}
{{- if and .Values.auth.oidc.existingSecretName .Values.auth.oidc.existingSecretKey }}
- name: PAPRIKA_OIDC_CLIENT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ .Values.auth.oidc.existingSecretName | quote }}
      key: {{ .Values.auth.oidc.existingSecretKey | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Satellite observation store arguments. The report handler runs in the api-server
in split mode and in the manager in monolith mode, so both include this.
*/}}
{{- define "paprika.observationStoreArgs" -}}
{{- if and (ne .Values.satellite.observationStore.provider "kubernetes") (ne .Values.deploymentMode "split") }}
{{- fail "satellite.observationStore.provider requires deploymentMode=split: monolith mode does not yet read observations from the store, so enabling it there would empty the satellite fleet view" }}
{{- end }}
{{- if .Values.satellite.observationStore.provider }}
- --satellite-observation-store={{ .Values.satellite.observationStore.provider }}
{{- if eq .Values.satellite.observationStore.provider "redis" }}
{{- if not .Values.satellite.observationStore.redis.addr }}
{{- fail "satellite.observationStore.provider=redis requires satellite.observationStore.redis.addr" }}
{{- end }}
- --satellite-redis-addr={{ .Values.satellite.observationStore.redis.addr }}
- --satellite-redis-db={{ .Values.satellite.observationStore.redis.db }}
{{- if .Values.satellite.observationStore.redis.existingSecret }}
- --satellite-redis-password-file=/etc/paprika-observation-store/password
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/* Volume mount for the Redis password, when a Secret is configured. */}}
{{- define "paprika.observationStoreVolumeMount" -}}
{{- if and (eq .Values.satellite.observationStore.provider "redis") .Values.satellite.observationStore.redis.existingSecret }}
- name: observation-store
  mountPath: /etc/paprika-observation-store
  readOnly: true
{{- end }}
{{- end }}

{{/* Volume for the Redis password, when a Secret is configured. */}}
{{- define "paprika.observationStoreVolume" -}}
{{- if and (eq .Values.satellite.observationStore.provider "redis") .Values.satellite.observationStore.redis.existingSecret }}
- name: observation-store
  secret:
    secretName: {{ .Values.satellite.observationStore.redis.existingSecret }}
{{- end }}
{{- end }}

{{/*
"true" when the repo server keeps its git cache on a PersistentVolumeClaim.
*/}}
{{- define "paprika.repoServerCachePersistent" -}}
{{- if dig "cache" "persistence" "enabled" false .Values.repoServer -}}true{{- end -}}
{{- end -}}

{{/*
The repo server's git cache claim.
*/}}
{{- define "paprika.repoServerCacheClaim" -}}
{{- dig "cache" "persistence" "existingClaim" "" .Values.repoServer | default (include "paprika.resourceName" (dict "suffix" "repo-server-git-cache" "context" .)) -}}
{{- end -}}

{{/*
Git fetch and cache settings for the repo server (internal/source).
*/}}
{{- define "paprika.repoServerGitEnv" -}}
{{- $git := .Values.repoServer.git | default dict -}}
{{- $cache := .Values.repoServer.cache | default dict -}}
{{- with $git.backend }}
- name: PAPRIKA_GIT_BACKEND
  value: {{ . | quote }}
{{- end }}
{{- with $git.maxConcurrentFetches }}
- name: PAPRIKA_GIT_MAX_CONCURRENT_FETCHES
  value: {{ . | quote }}
{{- end }}
{{- with $git.fetchTimeout }}
- name: PAPRIKA_GIT_FETCH_TIMEOUT
  value: {{ . | quote }}
{{- end }}
{{- with $cache.maxSize }}
- name: PAPRIKA_GIT_CACHE_MAX_BYTES
  value: {{ . | quote }}
{{- end }}
{{- with $cache.minAge }}
- name: PAPRIKA_GIT_CACHE_MIN_AGE
  value: {{ . | quote }}
{{- end }}
{{- end -}}

{{/*
A ReadWriteOnce git cache volume can be attached to one pod: one replica, no
HPA, and a strategy that stops the old pod before starting the new one.
*/}}
{{- define "paprika.validateRepoServerCache" -}}
{{- $rs := .Values.repoServer -}}
{{- if and $rs.enabled (include "paprika.repoServerCachePersistent" .) -}}
{{- if ne (dig "cache" "persistence" "accessMode" "ReadWriteOnce" $rs) "ReadWriteMany" -}}
{{- if gt (int $rs.replicas) 1 -}}
{{- fail "repoServer.cache.persistence: a ReadWriteOnce volume needs repoServer.replicas: 1" -}}
{{- end -}}
{{- if dig "hpa" "enabled" false $rs -}}
{{- fail "repoServer.cache.persistence: a ReadWriteOnce volume cannot be combined with repoServer.hpa" -}}
{{- end -}}
{{- with $rs.strategy -}}
{{- $type := toString (.type | default "RollingUpdate") -}}
{{- $surge := toString (dig "rollingUpdate" "maxSurge" "25%" .) -}}
{{- if not (or (eq $type "Recreate") (and (eq $type "RollingUpdate") (has $surge (list "0" "0%")))) -}}
{{- fail "repoServer.cache.persistence: a ReadWriteOnce volume needs repoServer.strategy Recreate or RollingUpdate with maxSurge 0 (the new pod cannot attach the volume while the old one holds it)" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
paprika.durationSeconds converts a single-unit Go duration ("50s", "1m", "2h")
to whole seconds. Anything else fails the render, so a malformed edge timeout
never reaches the cluster. Compound forms ("1m30s") and sub-second units are
rejected on purpose: the edge bounds are whole seconds.
*/}}
{{- define "paprika.durationSeconds" -}}
{{- $v := toString . -}}
{{- if regexMatch "^[0-9]+s$" $v -}}
{{- trimSuffix "s" $v -}}
{{- else if regexMatch "^[0-9]+m$" $v -}}
{{- mul (trimSuffix "m" $v | atoi) 60 -}}
{{- else if regexMatch "^[0-9]+h$" $v -}}
{{- mul (trimSuffix "h" $v | atoi) 3600 -}}
{{- else -}}
{{- fail (printf "duration %q must be a single-unit Go duration such as 50s or 1m" $v) -}}
{{- end -}}
{{- end -}}

{{/*
"true" when the durable execution journal is enabled.
*/}}
{{- define "paprika.executionJournalEnabled" -}}
{{- if dig "enabled" false (.Values.executionJournal | default dict) -}}true{{- end -}}
{{- end -}}

{{/*
"true" when the durable execution journal uses a PersistentVolumeClaim.
*/}}
{{- define "paprika.executionJournalPersistent" -}}
{{- if and (include "paprika.executionJournalEnabled" .) (dig "persistence" "enabled" true (.Values.executionJournal | default dict)) -}}true{{- end -}}
{{- end -}}

{{/*
"true" when the durable execution journal mirrors snapshots into a Kubernetes ConfigMap.
*/}}
{{- define "paprika.executionJournalKubernetesStore" -}}
{{- if and (include "paprika.executionJournalEnabled" .) (dig "kubernetesStore" "enabled" false (.Values.executionJournal | default dict)) -}}true{{- end -}}
{{- end -}}

{{/*
ConfigMap name backing the Kubernetes-mirrored execution journal.
*/}}
{{- define "paprika.executionJournalConfigMapName" -}}
{{- dig "kubernetesStore" "configMapName" "" (.Values.executionJournal | default dict) | default (include "paprika.resourceName" (dict "suffix" "execution-journal" "context" .)) -}}
{{- end -}}

{{/*
PVC claim name for the single-writer durable execution journal.
*/}}
{{- define "paprika.executionJournalClaimName" -}}
{{- dig "persistence" "existingClaim" "" (.Values.executionJournal | default dict) | default (include "paprika.resourceName" (dict "suffix" "execution-journal" "context" .)) -}}
{{- end -}}

{{/*
Secret name holding the shared split-mode execution journal ingest bearer token.
*/}}
{{- define "paprika.executionJournalSecretName" -}}
{{- dig "existingSecret" "" (.Values.executionJournal | default dict) | default (include "paprika.resourceName" (dict "suffix" "execution-journal" "context" .)) -}}
{{- end -}}

{{/*
"true" when the split-mode API server opens its cluster-internal listener
(:8082) for satellite task dispatch and/or execution journal ingest.
*/}}
{{- define "paprika.apiServerInternalListenerEnabled" -}}
{{- if and (eq .Values.deploymentMode "split") (or .Values.satellite.internalDispatch.enabled (include "paprika.executionJournalEnabled" .)) -}}true{{- end -}}
{{- end -}}

{{/*
Refuse to let roles decide with nobody sure to get in.
*/}}
{{- define "paprika.validateAuthorization" -}}
{{- $authorization := (.Values.auth).authorization | default dict -}}
{{- if and (.Values.auth).enabled (eq ($authorization.mode | default "legacy") "enforce") (not $authorization.owners) -}}
{{- fail "auth.authorization.mode: enforce requires auth.authorization.owners, so that someone can always get in" -}}
{{- end -}}
{{- $allowed := (.Values.auth).allowedSubjects -}}
{{- if and $allowed (not (.Values.auth).enabled) -}}
{{- fail "auth.allowedSubjects has no effect while auth.enabled is false: everyone can get in" -}}
{{- end -}}
{{- if and $allowed (not (kindIs "slice" $allowed)) -}}
{{- fail "auth.allowedSubjects must be a list, such as [\"user:sam@example.com\"]" -}}
{{- end -}}
{{- range $allowed -}}
{{- if or (contains "*" (toString .)) (and (contains "@" (toString .)) (not (hasPrefix "user:" (toString .)))) -}}
{{- fail (printf "auth.allowedSubjects: %q must name one person or group, as user:<email> or group:<name>" (toString .)) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
How far roles count, for whichever component decides access. Under report the
components share a ConfigMap that lists what roles would refuse.
*/}}
{{- define "paprika.authorizationEnv" -}}
{{- $authorization := .Values.auth.authorization -}}
- name: PAPRIKA_AUTH_AUTHORIZATION_MODE
  value: {{ $authorization.mode | quote }}
- name: PAPRIKA_AUTH_AUTHORIZATION_OWNERS
  value: {{ $authorization.owners | default list | toJson | quote }}
{{- with $authorization.agentRole }}
- name: PAPRIKA_AUTH_AUTHORIZATION_AGENT_ROLE
  value: {{ . | quote }}
{{- end }}
{{- if eq $authorization.mode "report" }}
- name: PAPRIKA_AUTH_REPORT_CONFIGMAP
  value: {{ include "paprika.resourceName" (dict "suffix" "access-report" "context" .) }}
- name: PAPRIKA_AUTH_REPORT_NAMESPACE
  value: {{ .Release.Namespace }}
{{- end }}
{{- end -}}

{{/*
Everyone who may sign in, as JSON. Owners are always among them, so that a
mistake in the list can't keep them out.
*/}}
{{- define "paprika.allowedSubjects" -}}
{{- concat .Values.auth.allowedSubjects (((.Values.auth).authorization).owners | default list) | uniq | toJson -}}
{{- end -}}

{{/*
Validate single-writer execution journal topology invariants.
The append-oriented POSIX execution journal store requires exactly one writer
pod (api-server in split mode; controller-manager in monolith mode) and a
non-overlapping rollout strategy when backed by a non-RWX PVC.
*/}}
{{- define "paprika.validateExecutionJournal" -}}
{{- if include "paprika.executionJournalEnabled" . -}}
{{- $ej := .Values.executionJournal | default dict -}}
{{- $persistent := dig "persistence" "enabled" true $ej -}}
{{- $accessMode := dig "persistence" "accessMode" "ReadWriteOnce" $ej -}}
{{- if eq .Values.deploymentMode "split" -}}
{{- $api := .Values.apiServer | default dict -}}
{{- if not (dig "enabled" true $api) -}}
{{- fail "executionJournal.enabled in deploymentMode: split requires apiServer.enabled: true" -}}
{{- end -}}
{{- if ne (int (dig "replicas" 2 $api)) 1 -}}
{{- fail "executionJournal.enabled in deploymentMode: split requires apiServer.replicas: 1 (the durable execution journal is a single-writer store)" -}}
{{- end -}}
{{- if dig "hpa" "enabled" false $api -}}
{{- fail "executionJournal.enabled in deploymentMode: split cannot be combined with apiServer.hpa.enabled: true" -}}
{{- end -}}
{{- if and $persistent (ne $accessMode "ReadWriteMany") -}}
{{- with $api.strategy -}}
{{- $type := toString (.type | default "RollingUpdate") -}}
{{- if ne $type "Recreate" -}}
{{- $ru := .rollingUpdate | default dict -}}
{{- $surge := toString (dig "maxSurge" "25%" $ru) -}}
{{- if not (and (eq $type "RollingUpdate") (has $surge (list "0" "0%"))) -}}
{{- fail "executionJournal.persistence: a ReadWriteOnce volume needs apiServer.strategy Recreate or RollingUpdate with maxSurge 0" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- else -}}
{{- $mgr := .Values.manager | default dict -}}
{{- if dig "sharding" "enabled" false $mgr -}}
{{- fail "executionJournal.enabled in deploymentMode: monolith cannot be combined with manager.sharding.enabled: true (use deploymentMode: split for sharded controllers)" -}}
{{- end -}}
{{- if ne (int (dig "replicas" 1 $mgr)) 1 -}}
{{- fail "executionJournal.enabled in deploymentMode: monolith requires manager.replicas: 1 (the durable execution journal is a single-writer store)" -}}
{{- end -}}
{{- if dig "hpa" "enabled" false $mgr -}}
{{- fail "executionJournal.enabled in deploymentMode: monolith cannot be combined with manager.hpa.enabled: true" -}}
{{- end -}}
{{- if and $persistent (ne $accessMode "ReadWriteMany") -}}
{{- with $mgr.strategy -}}
{{- $type := toString (.type | default "RollingUpdate") -}}
{{- if ne $type "Recreate" -}}
{{- $ru := .rollingUpdate | default dict -}}
{{- $surge := toString (dig "maxSurge" "25%" $ru) -}}
{{- if not (and (eq $type "RollingUpdate") (has $surge (list "0" "0%"))) -}}
{{- fail "executionJournal.persistence: a ReadWriteOnce volume needs manager.strategy Recreate or RollingUpdate with maxSurge 0" -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
True when either agent surface keeps its grants in a Secret. Both then renew by
the groups people last signed in with, which the API server records in a Secret
the two share.
*/}}
{{- define "paprika.mcpIdentityStoreEnabled" -}}
{{- if or (and .Values.mcp.enabled .Values.mcp.oauth.persistSessions) (and .Values.observabilityGateway.enabled .Values.observabilityGateway.persistSessions) }}true{{- end }}
{{- end }}

{{/* Flags for the API server and the observability gateway to agree on sign-ins. */}}
{{- define "paprika.mcpIdentityArgs" -}}
- --mcp-sign-in-max-age={{ .Values.mcp.signInMaxAge }}
{{- if include "paprika.mcpIdentityStoreEnabled" . }}
- --mcp-identity-secret={{ include "paprika.resourceName" (dict "suffix" "mcp-identities" "context" .) }}
- --mcp-identity-namespace={{ .Release.Namespace }}
{{- end }}
{{- end }}
