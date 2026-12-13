{{- define "opshub-logging.name" -}}
opshub-logging
{{- end -}}

{{- define "opshub-logging.fullname" -}}
{{- printf "%s-%s" .Release.Name "package" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "opshub-logging.labels" -}}
app.kubernetes.io/name: {{ include "opshub-logging.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: opshub-logging
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
capability.opshub.io/package-version: {{ .Chart.Version | quote }}
{{- end -}}

{{- define "opshub-logging.validate" -}}
{{- if not (has .Values.opshub.profile (list "kind" "production")) -}}
{{- fail "OPSHUB_PROFILE_REQUIRED: choose kind or production" -}}
{{- end -}}
{{- if or (not .Values.loki.enabled) (not .Values.alloy.enabled) -}}
{{- fail "PACKAGE_COMPONENT_REQUIRED: Loki and Alloy must both be enabled" -}}
{{- end -}}
{{- if ne .Values.loki.deploymentMode "Monolithic" -}}
{{- fail "LOKI_MODE_FORBIDDEN: only Monolithic is approved" -}}
{{- end -}}
{{- if ne (int .Values.loki.singleBinary.replicas) 1 -}}
{{- fail "LOKI_REPLICA_POLICY: the reviewed profile requires one replica" -}}
{{- end -}}
{{- if not .Values.loki.singleBinary.persistence.enabled -}}
{{- fail "LOKI_PVC_REQUIRED: persistent storage must be enabled" -}}
{{- end -}}
{{- if .Values.loki.singleBinary.persistence.enableStatefulSetAutoDeletePVC -}}
{{- fail "LOKI_PVC_RETENTION_REQUIRED: automatic PVC deletion is forbidden" -}}
{{- end -}}
{{- if .Values.loki.minio.enabled -}}
{{- fail "BUILTIN_MINIO_FORBIDDEN: use filesystem only in kind or external object storage in production" -}}
{{- end -}}
{{- if ne .Values.alloy.controller.type "daemonset" -}}
{{- fail "ALLOY_DAEMONSET_REQUIRED" -}}
{{- end -}}
{{- if not (contains "loki.source.kubernetes" .Values.alloy.alloy.configMap.content) -}}
{{- fail "ALLOY_POD_LOG_SOURCE_REQUIRED" -}}
{{- end -}}
{{- if ne .Values.loki.loki.image.digest "sha256:d70e4659623f3e109af669cae76fe2a5dd5be54e2298fe8aed380d982fbc2500" -}}
{{- fail "LOKI_IMAGE_DIGEST_REQUIRED" -}}
{{- end -}}
{{- if ne .Values.alloy.image.digest "sha256:b8ec653c44235fbe910879145dac3597d66b0aaecf60bcbbe82580767771a839" -}}
{{- fail "ALLOY_IMAGE_DIGEST_REQUIRED" -}}
{{- end -}}
{{- if eq .Values.opshub.profile "kind" -}}
  {{- if ne .Values.opshub.objectStorage.provider "filesystem" -}}
  {{- fail "KIND_FILESYSTEM_REQUIRED" -}}
  {{- end -}}
  {{- if ne .Values.loki.loki.storage.type "filesystem" -}}
  {{- fail "KIND_LOKI_FILESYSTEM_REQUIRED" -}}
  {{- end -}}
  {{- if .Values.opshub.objectStorage.existingSecretName -}}
  {{- fail "KIND_OBJECT_STORAGE_SECRET_FORBIDDEN" -}}
  {{- end -}}
{{- else -}}
  {{- if ne .Values.opshub.objectStorage.provider "s3" -}}
  {{- fail "PRODUCTION_EXTERNAL_OBJECT_STORAGE_REQUIRED" -}}
  {{- end -}}
  {{- if ne .Values.loki.loki.storage.type "s3" -}}
  {{- fail "PRODUCTION_FILESYSTEM_FORBIDDEN" -}}
  {{- end -}}
  {{- if not .Values.opshub.objectStorage.existingSecretName -}}
  {{- fail "PRODUCTION_OBJECT_STORAGE_SECRET_REF_REQUIRED" -}}
  {{- end -}}
  {{- $s3 := .Values.loki.loki.storage.s3 | default dict -}}
  {{- if or (ne (get $s3 "accessKeyId") "${AWS_ACCESS_KEY_ID}") (ne (get $s3 "secretAccessKey") "${AWS_SECRET_ACCESS_KEY}") -}}
  {{- fail "PRODUCTION_SECRET_MATERIAL_FORBIDDEN: object storage credentials must use environment references" -}}
  {{- end -}}
  {{- $sources := .Values.loki.singleBinary.extraEnvFrom -}}
  {{- if ne (len $sources) 1 -}}
  {{- fail "PRODUCTION_OBJECT_STORAGE_SECRET_MAPPING_REQUIRED" -}}
  {{- end -}}
  {{- $source := index $sources 0 -}}
  {{- if or (ne (len $source) 1) (ne (dig "secretRef" "name" "" $source) .Values.opshub.objectStorage.existingSecretName) -}}
  {{- fail "PRODUCTION_OBJECT_STORAGE_SECRET_MAPPING_MISMATCH" -}}
  {{- end -}}
{{- end -}}
{{- end -}}
