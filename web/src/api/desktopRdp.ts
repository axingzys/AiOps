import request from '@/utils/request'
import type { DesktopConnectionMode } from '@/components/desktop/desktopDisplay'

export interface DesktopRecordingOptions {
  enabled: boolean
  maxChunkBytes?: number
  maxBytes?: number
  maxPendingBytes?: number
  timesliceMs?: number
  frameRate?: number
  videoBitsPerSecond?: number
}

export interface DesktopConnectResponse {
  sessionId: number
  sessionUuid: string
  gatewayUrl: string
  destination: string
  authToken: string
  username: string
  password: string
  domain?: string
  width?: number
  height?: number
  connectionMode?: DesktopConnectionMode
  fixedResolution?: boolean
  siteGatewayName?: string
  performanceFlags?: number
  clipboardEnabled?: boolean
  fileUploadEnabled?: boolean
  fileDownloadEnabled?: boolean
  recording?: DesktopRecordingOptions
}

export const connectDesktopSession = (id: number, dimensions: { width: number; height: number; connectionMode: DesktopConnectionMode; fixedResolution?: boolean }) =>
  request.post<DesktopConnectResponse>(`/api/v1/desktop-sessions/${id}/connect`, dimensions, { skipErrorMessage: true })

export const confirmDesktopConnected = (id: number) =>
  request.post(`/api/v1/desktop-sessions/${id}/connected`, {}, { skipErrorMessage: true })

const KEEPALIVE_MAX_CHUNK_BYTES = 60 * 1024

const postWithKeepalive = async (url: string, body: BodyInit, contentType: string) => {
  const token = typeof localStorage !== 'undefined' ? localStorage.getItem('token') : null
  const headers: Record<string, string> = { 'Content-Type': contentType }
  if (token) headers.Authorization = `Bearer ${token}`
  const response = await fetch(url, {
    method: 'POST',
    headers,
    body,
    credentials: 'include',
    keepalive: true,
  })
  if (!response.ok) {
    throw new Error(`HTTP ${response.status}`)
  }
  return response
}

export const uploadDesktopRecordingChunk = (
  id: number,
  seq: number,
  chunk: Blob,
  options?: { keepalive?: boolean; final?: boolean; complete?: boolean },
) => {
  if (options?.keepalive && typeof fetch === 'function' && chunk.size <= KEEPALIVE_MAX_CHUNK_BYTES) {
    const query = new URLSearchParams({ seq: String(seq) })
    if (options.final) {
      query.set('final', '1')
      query.set('complete', options.complete ? '1' : '0')
    }
    return postWithKeepalive(`/api/v1/desktop-sessions/${id}/recording/chunks?${query.toString()}`, chunk, 'application/octet-stream')
  }
  const params: Record<string, number> = { seq }
  if (options?.final) {
    params.final = 1
    params.complete = options.complete ? 1 : 0
  }
  return request.post(`/api/v1/desktop-sessions/${id}/recording/chunks`, chunk, {
    params, headers: { 'Content-Type': 'application/octet-stream' }, timeout: 60_000, skipErrorMessage: true,
  })
}

export const completeDesktopRecording = (id: number, result: { chunks: number; bytes: number; complete: boolean }, options?: { keepalive?: boolean }) => {
  if (options?.keepalive && typeof fetch === 'function') {
    return postWithKeepalive(`/api/v1/desktop-sessions/${id}/recording/complete`, JSON.stringify(result), 'application/json')
  }
  return request.post(`/api/v1/desktop-sessions/${id}/recording/complete`, result, { timeout: 30_000, skipErrorMessage: true })
}

export interface DesktopLinkDiagnostics {
  rttMs?: number
  sentBytes: number
  receivedBytes: number
  maxWriteMs: number
}

export interface DesktopClientDiagnostics {
  longTaskCount?: number
  maxLongTaskMs?: number
  recordingUploads?: number
  maxRecordingUploadMs?: number
  recordingQueuedChunks?: number
  maxRecordingQueuedChunks?: number
  recordingPendingBytes?: number
  lastStallAt?: string
}

export interface DesktopSessionDiagnostics {
  browser?: DesktopLinkDiagnostics
  site?: DesktopLinkDiagnostics
  client?: DesktopClientDiagnostics
  updatedAt: string
}

export const getDesktopDiagnostics = (id: number, signal?: AbortSignal) =>
  request.get<DesktopSessionDiagnostics | null>(`/api/v1/desktop-sessions/${id}/diagnostics`, { signal, timeout: 5_000, skipErrorMessage: true })

export const submitDesktopDiagnostics = (id: number, sample: Omit<DesktopClientDiagnostics, 'lastStallAt'> & { stallMarked?: boolean }, signal?: AbortSignal) =>
  request.post(`/api/v1/desktop-sessions/${id}/diagnostics`, sample, { signal, timeout: 3_000, skipErrorMessage: true })

export interface DesktopClipboardFileAuditPayload {
  transferId?: string
  direction: 'upload' | 'download'
  filename: string
  path?: string
  size: number
  status: 'uploaded' | 'downloaded' | 'cancelled' | 'failed'
  error?: string
}

export const reportDesktopClipboardFileAudit = (id: number, payload: DesktopClipboardFileAuditPayload) =>
  request.post(`/api/v1/desktop-sessions/${id}/files/clipboard-audit`, payload, { timeout: 5_000, skipErrorMessage: true })
