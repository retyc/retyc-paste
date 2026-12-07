{{/* Chart name, used in labels. */}}
{{- define "retyc-paste.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Fully qualified name of the resources (63 characters at most: DNS label). */}}
{{- define "retyc-paste.fullname" -}}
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

{{- define "retyc-paste.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "retyc-paste.labels" -}}
helm.sh/chart: {{ include "retyc-paste.chart" . }}
{{ include "retyc-paste.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end }}

{{- define "retyc-paste.selectorLabels" -}}
app.kubernetes.io/name: {{ include "retyc-paste.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "retyc-paste.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "retyc-paste.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "retyc-paste.image" -}}
{{- if .Values.image.digest }}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) }}
{{- end }}
{{- end }}

{{/*
"true" when every replica reads and writes the same pastes: S3, or a ReadWriteMany volume.
Only then can several pods run at once (replicas, rolling update).
*/}}
{{- define "retyc-paste.sharedStorage" -}}
{{- if eq .Values.storage.type "s3" }}
{{- "true" }}
{{- else if and .Values.storage.persistence.enabled (has "ReadWriteMany" .Values.storage.persistence.accessModes) }}
{{- "true" }}
{{- end }}
{{- end }}

{{/* Deployment strategy: the one given, else derived from the storage. */}}
{{- define "retyc-paste.strategy" -}}
{{- if .Values.updateStrategy }}
{{- toYaml .Values.updateStrategy }}
{{- else if include "retyc-paste.sharedStorage" . }}
{{- "type: RollingUpdate" }}
{{- else }}
{{- "type: Recreate" }}
{{- end }}
{{- end }}

{{/* Name of the claim mounted on /data. */}}
{{- define "retyc-paste.claimName" -}}
{{- default (include "retyc-paste.fullname" .) .Values.storage.persistence.existingClaim }}
{{- end }}

{{/* Name of the Secret holding the S3 credentials, empty with ambient credentials. */}}
{{- define "retyc-paste.s3SecretName" -}}
{{- if .Values.storage.s3.existingSecret }}
{{- .Values.storage.s3.existingSecret }}
{{- else if .Values.storage.s3.accessKey }}
{{- include "retyc-paste.fullname" . }}-s3
{{- end }}
{{- end }}

{{/* Public origin: publicUrl, else the first Ingress host. */}}
{{- define "retyc-paste.publicUrl" -}}
{{- if .Values.publicUrl }}
{{- .Values.publicUrl | trimSuffix "/" }}
{{- else if and .Values.ingress.enabled .Values.ingress.hosts }}
{{- printf "%s://%s" (ternary "https" "http" (not (empty .Values.ingress.tls))) (first .Values.ingress.hosts).host }}
{{- end }}
{{- end }}

{{/*
One configuration value as the string the application parses: lists are joined with
commas, and whole numbers are kept out of the exponent notation (1e+06) that Helm would
otherwise print for them.
*/}}
{{- define "retyc-paste.configValue" -}}
{{- if kindIs "slice" . }}
{{- $parts := list }}
{{- range . }}{{ $parts = append $parts (include "retyc-paste.configValue" .) }}{{ end }}
{{- join "," $parts }}
{{- else if and (kindIs "float64" .) (eq (floor .) .) }}
{{- int64 . }}
{{- else if kindIs "invalid" . }}
{{- else }}
{{- toString . }}
{{- end }}
{{- end }}

{{/* Fails the rendering on settings that cannot work. */}}
{{- define "retyc-paste.validate" -}}
{{- $shared := include "retyc-paste.sharedStorage" . }}
{{- if and (not $shared) (or .Values.autoscaling.enabled (gt (int .Values.replicaCount) 1)) }}
{{- fail "\n\nretyc-paste: several replicas need storage shared by every pod. With storage.type=local, each pod of a ReadWriteOnce volume (or of an emptyDir) would hold its own pastes, or fail to attach the volume. Either:\n  - use storage.type=s3, or\n  - set storage.persistence.accessModes={ReadWriteMany} with a StorageClass that supports it (NFS, CephFS...), or\n  - keep replicaCount=1 and autoscaling.enabled=false.\n" }}
{{- end }}
{{- if eq .Values.storage.type "s3" }}
{{- if or (not .Values.storage.s3.endpoint) (not .Values.storage.s3.bucket) }}
{{- fail "\n\nretyc-paste: storage.type=s3 requires storage.s3.endpoint and storage.s3.bucket.\n" }}
{{- end }}
{{- if and (not .Values.storage.s3.existingSecret) (ne (empty .Values.storage.s3.accessKey) (empty .Values.storage.s3.secretKey)) }}
{{- fail "\n\nretyc-paste: set both storage.s3.accessKey and storage.s3.secretKey (or storage.s3.existingSecret), or neither to use ambient credentials.\n" }}
{{- end }}
{{- end }}
{{- range $key, $_ := .Values.config }}
{{- if or (has $key (list "listen" "metrics_listen" "public_url" "storage" "data_dir" "head_html_file")) (hasPrefix "s3_" $key) }}
{{- fail (printf "\n\nretyc-paste: config.%s is managed by the chart. Use publicUrl, storage.*, or headHtml instead.\n" $key) }}
{{- end }}
{{- if ne $key (lower $key | replace "-" "_") }}
{{- fail (printf "\n\nretyc-paste: config.%s must be a snake_case configuration key, e.g. config.%s.\n" $key (lower $key | replace "-" "_")) }}
{{- end }}
{{- end }}
{{- end }}
