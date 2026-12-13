import request from '@/utils/request'
import type { LoggingContextQueryParams, LoggingQueryResponse, LoggingStatus } from './kubernetes'

export interface TracingConnection {
  kind?: 'service' | 'external'
  externalSourceId?: string
  namespace?: string
  serviceName?: string
  port?: number
  dataScope: { mode: 'dedicated' | 'shared'; clusterAttribute?: string; clusterValue?: string }
}

export interface TracingStatus {
  configured: boolean
  canManage: boolean
  generation: number
  connection?: TracingConnection
  readOnlyConfigured: boolean
  availableServices?: { namespace: string; name: string; port: string }[]
  externalSources?: TracingExternalSource[]
  externalSourcesState?: 'unconfigured' | 'ready' | 'invalid'
  capabilities?: { traceById: boolean; search: boolean; diagnostics: boolean }
  state: 'unconfigured' | 'configured' | 'unavailable'
  message: string
  allowedNamespaces: string[]
  allNamespaces: boolean
  limits: { maxSpans: number; maxRangeHours: number }
  tested?: boolean
}

export interface TracingExternalSource {
  id: string
  name: string
  endpointOrigin: string
  tenantConfigured: boolean
  authMode: 'none' | 'bearer' | 'basic'
  tlsMode: 'system' | 'custom-ca' | 'mtls' | 'plain-http'
  dataScope: { mode: 'shared'; clusterAttribute: string; clusterValue: string }
}

export type ApmTraceSignal = 'browser' | 'topology'

export interface TracingSearchParams {
  namespace: string
  serviceName?: string
  serviceNamespace?: string
  endpoint?: string
  instance?: string
  apmSignal?: ApmTraceSignal
  callerServiceName?: string
  callerServiceNamespace?: string
  minDurationMs?: number
  maxDurationMs?: number
  errorOnly?: boolean
  start: string
  end: string
  limit?: number
}

export interface TracingSearchItem {
  traceId: string
  matchingSpanId?: string
  rootServiceName: string
  rootTraceName: string
  startTime: string
  durationNs: string
  spanCount: number
  serviceCount: number
  errorCount: number
}

export interface TracingSearchResult {
  results: TracingSearchItem[]
  warnings: string[]
  truncated: boolean
}

export interface TracingDiagnostics {
  checkedAt: string
  state: 'ready' | 'degraded' | 'unconfigured'
  capabilities: { traceById: boolean; search: boolean; diagnostics: boolean }
  checks: { key: string; status: 'pass' | 'warning' | 'error' | 'unknown'; title: string; message: string }[]
  suggestions: string[]
}

export interface TraceLogContext {
  namespace: string
  pod?: string
  container?: string
  traceId: string
  spanId: string
  start: string
  end: string
}

export interface TraceSpan {
  spanId: string
  parentSpanId?: string
  serviceName: string
  name: string
  kind: string
  status: 'unset' | 'ok' | 'error'
  startTime: string
  durationNs: string
  offsetNs: string
  attributes: Record<string, unknown>
  resourceAttributes: Record<string, unknown>
  events: { name: string; time: string; attributes: Record<string, unknown> }[]
  logsContext?: TraceLogContext
}

export interface TraceResult {
  traceId: string
  startTime: string
  durationNs: string
  spanCount: number
  serviceCount: number
  rootSpanIds: string[]
  spans: TraceSpan[]
  warnings: string[]
}

const base = (clusterId: number) => `/api/v1/plugins/kubernetes/clusters/${clusterId}/tracing-workbench`
export const getTracingStatus = (clusterId: number, signal?: AbortSignal) => request<TracingStatus>({ url: `${base(clusterId)}/status`, signal, skipErrorMessage: true })
export const testTracingConnection = (clusterId: number, data: TracingConnection, signal?: AbortSignal) => request<TracingStatus>({ url: `${base(clusterId)}/connection/test`, method: 'post', data, signal, timeout: 30000, skipErrorMessage: true })
export const saveTracingConnection = (clusterId: number, data: TracingConnection & { expectedGeneration: number }, signal?: AbortSignal) => request<TracingStatus>({ url: `${base(clusterId)}/connection`, method: 'put', data, signal, timeout: 30000, skipErrorMessage: true })
export const unbindTracingConnection = (clusterId: number, expectedGeneration: number, signal?: AbortSignal) => request<TracingStatus>({ url: `${base(clusterId)}/connection`, method: 'delete', data: { expectedGeneration }, signal, skipErrorMessage: true })
export const queryTrace = (clusterId: number, traceId: string, params: { start: string; end: string; namespace?: string; apmSignal?: ApmTraceSignal }, signal?: AbortSignal) => request<TraceResult>({ url: `${base(clusterId)}/traces/${encodeURIComponent(traceId)}`, params, signal, timeout: 75000, skipErrorMessage: true })
export const searchTraces = (clusterId: number, params: TracingSearchParams, signal?: AbortSignal) => request<TracingSearchResult>({ url: `${base(clusterId)}/search`, params, signal, timeout: 60000, skipErrorMessage: true })
export const getTracingDiagnostics = (clusterId: number, params: { namespace?: string; start: string; end: string }, signal?: AbortSignal) => request<TracingDiagnostics>({ url: `${base(clusterId)}/diagnostics`, params, signal, timeout: 60000, skipErrorMessage: true })

// Reuse the controlled log-query API; quiet errors belong to this workbench's state panel.
export const getTracingLoggingStatus = (clusterId: number, signal?: AbortSignal) => request<LoggingStatus>({ url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/status`, signal, skipErrorMessage: true })
export const queryTracingLogs = (clusterId: number, data: LoggingContextQueryParams, signal?: AbortSignal) => request<LoggingQueryResponse>({ url: `/api/v1/plugins/kubernetes/clusters/${clusterId}/logging-workbench/context-query`, method: 'post', data, signal, skipErrorMessage: true })
