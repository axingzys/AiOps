import request from '@/utils/request'
import { readBlobBytes } from '@/components/desktop/desktopClipboard'
import { createTransferSpeedTracker, sha256Hex } from '@/components/desktop/desktopTransferControl'

export interface DesktopFileCapabilities {
  protocolVersion: number
  available: boolean
  reason?: string
  browse: boolean
  upload: boolean
  download: boolean
  cancel: boolean
  maxUploadBytes: number
  resumableUpload?: boolean
  rangeDownload?: boolean
  maxResumableBytes?: number
  recommendedChunkBytes?: number
  rootPath?: string
}

export type DesktopConflictPolicy = 'rename' | 'skip' | 'overwrite'
export type DesktopTransferState = 'queued' | 'uploading' | 'committing' | 'uploaded' | 'skipped' | 'cancelled' | 'failed' | 'unknown'
export interface DesktopFileReceipt {
  transferId: string
  status: DesktopTransferState
  filename?: string
  remotePath?: string
  size?: number
  offset?: number
  totalSize?: number
  resumable?: boolean
  conflictPolicy?: DesktopConflictPolicy
  transport?: string
  atomic?: boolean
  error?: string
}

export const DEFAULT_RESUMABLE_CHUNK_BYTES = 4 * 1024 * 1024
const RESUMABLE_STORAGE_KEY = 'opshub.desktop.resumable.v1'
const RESUMABLE_RECORD_TTL_MS = 24 * 60 * 60 * 1000
const MAX_RESUMABLE_RECORDS = 64

interface StoredResumableEntry {
  transferId: string
  updatedAt: number
}

function readResumableStore(): Record<string, StoredResumableEntry> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(RESUMABLE_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, StoredResumableEntry>
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function writeResumableStore(store: Record<string, StoredResumableEntry>) {
  if (typeof localStorage === 'undefined') return
  try {
    const now = Date.now()
    const entries = Object.entries(store)
      .filter(([, item]) => item && typeof item.transferId === 'string' && now - item.updatedAt < RESUMABLE_RECORD_TTL_MS)
      .sort((a, b) => b[1].updatedAt - a[1].updatedAt)
      .slice(0, MAX_RESUMABLE_RECORDS)
    localStorage.setItem(RESUMABLE_STORAGE_KEY, JSON.stringify(Object.fromEntries(entries)))
  } catch {
    // Ignore storage quota errors cleanly.
  }
}

export function buildResumableFingerprint(
  hostId: number,
  targetPath: string,
  file: Pick<File, 'name' | 'size' | 'lastModified'>,
  conflictPolicy: DesktopConflictPolicy,
): string {
  const normalizedPath = targetPath.trim().replace(/\//g, '\\').replace(/\\+$/, '').toLowerCase()
  return `${hostId}|${normalizedPath}|${file.name}|${file.size}|${file.lastModified}|${conflictPolicy}`
}

export function resolveResumableTransferId(
  hostId: number,
  targetPath: string,
  file: Pick<File, 'name' | 'size' | 'lastModified'>,
  conflictPolicy: DesktopConflictPolicy,
): { transferId: string; fingerprint: string; isExisting: boolean } {
  const fingerprint = buildResumableFingerprint(hostId, targetPath, file, conflictPolicy)
  const store = readResumableStore()
  const existing = store[fingerprint]
  const now = Date.now()
  if (existing && now - existing.updatedAt < RESUMABLE_RECORD_TTL_MS && /^[0-9a-f-]{36}$/i.test(existing.transferId)) {
    existing.updatedAt = now
    writeResumableStore(store)
    return { transferId: existing.transferId, fingerprint, isExisting: true }
  }
  const transferId = createDesktopTransferId()
  store[fingerprint] = { transferId, updatedAt: now }
  writeResumableStore(store)
  return { transferId, fingerprint, isExisting: false }
}

export function clearResumableTransferId(fingerprint?: string) {
  if (!fingerprint) return
  const store = readResumableStore()
  if (fingerprint in store) {
    delete store[fingerprint]
    writeResumableStore(store)
  }
}

export const createDesktopTransferId = () => {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  // getRandomValues is also available on deployments served over plain HTTP.
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6]! & 0x0f) | 0x40
  bytes[8] = (bytes[8]! & 0x3f) | 0x80
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

const desktopFileOperationTimeout = 25_000
const fileBase = (sessionId: number) => `/api/v1/desktop-sessions/${sessionId}/files`
export const getDesktopFileCapabilities = (sessionId: number) =>
  request.get<DesktopFileCapabilities>(`${fileBase(sessionId)}/capabilities`, { timeout: desktopFileOperationTimeout, skipErrorMessage: true })
export const listDesktopFiles = (sessionId: number, path: string) =>
  request.get(`${fileBase(sessionId)}`, { params: { path }, timeout: desktopFileOperationTimeout, skipErrorMessage: true })
export const downloadDesktopFile = (sessionId: number, path: string) =>
  request.get<Blob>(`${fileBase(sessionId)}/download`, { params: { path }, responseType: 'blob', timeout: 30 * 60 * 1000, skipErrorMessage: true })
export const getDesktopFileTransfer = (sessionId: number, transferId: string, resumable = false) =>
  request.get<DesktopFileReceipt>(`${fileBase(sessionId)}/transfers/${encodeURIComponent(transferId)}`, {
    ...(resumable ? { params: { resumable: 1 } } : {}),
    timeout: desktopFileOperationTimeout,
    skipErrorMessage: true,
  })
export const cancelDesktopFileTransfer = (sessionId: number, transferId: string, resumable = false) =>
  request.delete<DesktopFileReceipt>(`${fileBase(sessionId)}/transfers/${encodeURIComponent(transferId)}`, {
    ...(resumable ? { params: { resumable: 1 } } : {}),
    timeout: desktopFileOperationTimeout,
    skipErrorMessage: true,
  })

export const isFinalDesktopReceipt = (receipt: DesktopFileReceipt) =>
  ['uploaded', 'skipped', 'cancelled', 'failed'].includes(receipt.status)

export interface DesktopUploadOptions {
  sessionId: number
  transferId: string
  file: File
  path: string
  conflictPolicy: DesktopConflictPolicy
  resumable?: boolean
  fingerprint?: string
  chunkBytes?: number
  onProgress: (percentage: number, bytesTransferred?: number) => void
  onCommitting: () => void
  onRate?: (info: { speedLabel: string; etaLabel: string; resumedOffset?: number }) => void
  onPauseStateChange?: (paused: boolean) => void
}

export interface DesktopUploadHandle {
  done: Promise<DesktopFileReceipt>
  pause: () => void
  resume: () => void
  isPaused: () => boolean
  cancel: () => Promise<DesktopFileReceipt>
  dispose: () => void
}

export const buildDesktopUploadForm = (options: DesktopUploadOptions) => {
  const body = new FormData()
  // The backend validates these fields before streaming the file part.
  body.append('path', options.path)
  body.append('conflictPolicy', options.conflictPolicy)
  body.append('transferId', options.transferId)
  body.append('size', String(options.file.size))
  body.append('file', options.file, options.file.name)
  return body
}

export async function reconcileDesktopTransfer(sessionId: number, transferId: string, resumable = false): Promise<DesktopFileReceipt> {
  try {
    const receipt = await getDesktopFileTransfer(sessionId, transferId, resumable)
    if (receipt?.transferId === transferId && isFinalDesktopReceipt(receipt)) return receipt
    return {
      transferId,
      status: 'unknown',
      offset: receipt?.offset,
      totalSize: receipt?.totalSize,
      resumable: receipt?.resumable,
      error: receipt?.error || '暂未确认最终结果，请查询结果后再决定下一步。',
    }
  } catch {
    return { transferId, status: 'unknown', error: '无法确认 Windows 是否已完成写入，请恢复连接后查询结果。' }
  }
}

function startLegacyV2FileUpload(options: DesktopUploadOptions): DesktopUploadHandle {
  const xhr = new XMLHttpRequest()
  const speedTracker = createTransferSpeedTracker()
  let finished = false
  let cancellationRequested = false
  let recovering: Promise<DesktopFileReceipt> | undefined
  let resolveDone!: (receipt: DesktopFileReceipt) => void
  const done = new Promise<DesktopFileReceipt>(resolve => { resolveDone = resolve })
  const settle = (receipt: DesktopFileReceipt) => {
    if (finished) return
    finished = true
    resolveDone(receipt)
  }
  const recover = () => {
    if (finished) return done
    recovering ??= reconcileDesktopTransfer(options.sessionId, options.transferId, false)
    void recovering.then(settle)
    return done
  }

  xhr.upload.addEventListener('progress', event => {
    if (!finished && !cancellationRequested && event.lengthComputable) {
      const pct = Math.min(95, Math.round((event.loaded / event.total) * 95))
      options.onProgress(pct, event.loaded)
      const rate = speedTracker.update(event.loaded, event.total)
      options.onRate?.({ speedLabel: rate.speedLabel, etaLabel: rate.etaLabel })
    }
  })
  xhr.upload.addEventListener('load', () => {
    if (!finished && !cancellationRequested) options.onCommitting()
  })
  xhr.addEventListener('load', () => {
    if (finished) return
    let payload: { code?: number; message?: string; data?: DesktopFileReceipt } = {}
    try { payload = JSON.parse(xhr.responseText || '{}') } catch { /* Reconcile a missing receipt. */ }
    const receipt = payload.data
    if (xhr.status >= 200 && xhr.status < 300 && [0, 200].includes(payload.code ?? -1) && receipt?.transferId === options.transferId && isFinalDesktopReceipt(receipt)) {
      settle(receipt)
    } else if ([400, 401, 403, 413].includes(payload.code || xhr.status)) {
      settle({ transferId: options.transferId, status: 'failed', error: payload.message || '上传请求被拒绝' })
    } else {
      void recover()
    }
  })
  for (const event of ['error', 'abort', 'timeout']) xhr.addEventListener(event, () => { void recover() })
  xhr.open('POST', `${fileBase(options.sessionId)}/upload`)
  xhr.timeout = 30 * 60 * 1000
  const token = typeof localStorage !== 'undefined' ? localStorage.getItem('token') : null
  if (token) xhr.setRequestHeader('Authorization', `Bearer ${token}`)
  xhr.send(buildDesktopUploadForm(options))

  return {
    done,
    pause() {},
    resume() {},
    isPaused: () => false,
    async cancel() {
      if (finished) return done
      cancellationRequested = true
      try {
        const receipt = await cancelDesktopFileTransfer(options.sessionId, options.transferId, false)
        if (receipt?.transferId === options.transferId && isFinalDesktopReceipt(receipt)) settle(receipt)
      } catch { /* Cancellation may have raced a successful commit. Query the receipt. */ }
      xhr.abort()
      return recover()
    },
    dispose() { xhr.abort() },
  }
}

const RESUMABLE_RETRY_DELAYS_MS = [600, 1500, 3000, 5000]

function waitAbortableMs(ms: number, shouldStop: () => boolean): Promise<void> {
  return new Promise(resolve => {
    if (shouldStop()) {
      resolve()
      return
    }
    const timer = setTimeout(resolve, ms)
    void timer
  })
}

function startResumableV3FileUpload(options: DesktopUploadOptions): DesktopUploadHandle {
  const chunkSize = Math.max(256 * 1024, Math.min(16 * 1024 * 1024, options.chunkBytes || DEFAULT_RESUMABLE_CHUNK_BYTES))
  const speedTracker = createTransferSpeedTracker()
  let activeXhr: XMLHttpRequest | null = null
  let finished = false
  let disposed = false
  let paused = false
  let cancellationRequested = false
  let resumeWaiter: (() => void) | null = null
  let resolveDone!: (receipt: DesktopFileReceipt) => void
  const done = new Promise<DesktopFileReceipt>(resolve => { resolveDone = resolve })

  const settle = (receipt: DesktopFileReceipt) => {
    if (finished) return
    finished = true
    if (receipt.status === 'uploaded' || receipt.status === 'skipped' || receipt.status === 'cancelled') {
      clearResumableTransferId(options.fingerprint)
    }
    if (resumeWaiter) {
      const wake = resumeWaiter
      resumeWaiter = null
      wake()
    }
    resolveDone(receipt)
  }

  const waitWhilePaused = async () => {
    while (paused && !finished && !disposed && !cancellationRequested) {
      await new Promise<void>(resolve => { resumeWaiter = resolve })
    }
  }

  const sendXhr = <T>(config: {
    method: string
    url: string
    headers?: Record<string, string>
    body: Document | XMLHttpRequestBodyInit | null
    timeoutMs?: number
    onUploadProgress?: (loaded: number) => void
    onUploadLoaded?: () => void
  }): Promise<{ status: number; payload: { code?: number; message?: string; data?: T } }> =>
    new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      activeXhr = xhr
      xhr.open(config.method, config.url)
      xhr.timeout = config.timeoutMs ?? 5 * 60 * 1000
      const token = typeof localStorage !== 'undefined' ? localStorage.getItem('token') : null
      if (token) xhr.setRequestHeader('Authorization', `Bearer ${token}`)
      for (const [k, v] of Object.entries(config.headers || {})) {
        xhr.setRequestHeader(k, v)
      }
      if (config.onUploadProgress) {
        xhr.upload.addEventListener('progress', event => {
          if (event.lengthComputable && !paused && !cancellationRequested && !finished) {
            config.onUploadProgress!(event.loaded)
          }
        })
      }
      if (config.onUploadLoaded) {
        xhr.upload.addEventListener('load', () => {
          if (!paused && !cancellationRequested && !finished) config.onUploadLoaded!()
        })
      }
      xhr.addEventListener('load', () => {
        if (activeXhr === xhr) activeXhr = null
        let payload: { code?: number; message?: string; data?: T } = {}
        try { payload = JSON.parse(xhr.responseText || '{}') } catch { payload = {} }
        resolve({ status: xhr.status, payload })
      })
      const fail = (kind: string) => {
        if (activeXhr === xhr) activeXhr = null
        reject(new Error(kind))
      }
      xhr.addEventListener('error', () => fail('network_error'))
      xhr.addEventListener('timeout', () => fail('timeout'))
      xhr.addEventListener('abort', () => fail('aborted'))
      xhr.send(config.body)
    })

  const run = async () => {
    const totalBytes = options.file.size
    let offset = 0
    let retryAttempt = 0

    // Step 1: Initialize or resume transfer session on Agent / Site Gateway
    while (!finished && !disposed && !cancellationRequested) {
      await waitWhilePaused()
      if (finished || disposed || cancellationRequested) return
      try {
        const { status, payload } = await sendXhr<DesktopFileReceipt>({
          method: 'PUT',
          url: `${fileBase(options.sessionId)}/transfers/${encodeURIComponent(options.transferId)}`,
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            transferId: options.transferId,
            path: options.path,
            filename: options.file.name,
            size: totalBytes,
            conflictPolicy: options.conflictPolicy,
          }),
          timeoutMs: desktopFileOperationTimeout,
        })
        const receipt = payload.data
        if (status >= 200 && status < 300 && [0, 200].includes(payload.code ?? 0) && receipt?.transferId === options.transferId) {
          if (isFinalDesktopReceipt(receipt)) {
            options.onProgress(100, totalBytes)
            settle(receipt)
            return
          }
          offset = Math.max(0, Math.min(totalBytes, Number(receipt.offset ?? 0)))
          retryAttempt = 0
          if (offset > 0 && totalBytes > 0) {
            const pct = Math.min(95, Math.round((offset / totalBytes) * 95))
            options.onProgress(pct, offset)
            options.onRate?.({ speedLabel: '', etaLabel: '', resumedOffset: offset })
          }
          break
        }
        if ([400, 401, 403, 413].includes(payload.code || status)) {
          clearResumableTransferId(options.fingerprint)
          settle({ transferId: options.transferId, status: 'failed', error: payload.message || '初始化断点续传被拒绝' })
          return
        }
        if (status === 409) {
          // Stale or cancelled transferId in localStorage: clear fingerprint so retry allocates fresh ID.
          clearResumableTransferId(options.fingerprint)
          settle({ transferId: options.transferId, status: 'failed', error: payload.message || '续传会话已失效，请点击重试' })
          return
        }
        throw new Error(payload.message || `HTTP ${status}`)
      } catch (err: any) {
        if (paused) continue
        if (cancellationRequested || disposed || finished) return
        if (retryAttempt < RESUMABLE_RETRY_DELAYS_MS.length) {
          const delay = RESUMABLE_RETRY_DELAYS_MS[retryAttempt++]!
          await waitAbortableMs(delay, () => finished || disposed || cancellationRequested || paused)
          continue
        }
        settle({ transferId: options.transferId, status: 'failed', error: '网络波动无法连接文件服务，点击重试可从断点继续' })
        return
      }
    }

    // Step 2: Stream chunks sequentially with X-Upload-Offset + X-Chunk-Sha256
    while (offset < totalBytes && !finished && !disposed && !cancellationRequested) {
      await waitWhilePaused()
      if (finished || disposed || cancellationRequested) return

      const chunkEnd = Math.min(totalBytes, offset + chunkSize)
      const slice = options.file.slice(offset, chunkEnd)
      const isFinalChunk = chunkEnd >= totalBytes

      let chunkBytes: Uint8Array
      let chunkHash: string
      try {
        chunkBytes = await readBlobBytes(slice)
        chunkHash = await sha256Hex(chunkBytes)
      } catch {
        settle({ transferId: options.transferId, status: 'failed', error: '读取本地文件分片失败，请确认文件未被移动或删除' })
        return
      }

      await waitWhilePaused()
      if (finished || disposed || cancellationRequested) return

      try {
        const chunkBaseOffset = offset
        const { status, payload } = await sendXhr<DesktopFileReceipt>({
          method: 'PATCH',
          url: `${fileBase(options.sessionId)}/transfers/${encodeURIComponent(options.transferId)}/chunks`,
          headers: {
            'Content-Type': 'application/octet-stream',
            'X-Upload-Offset': String(chunkBaseOffset),
            'X-Chunk-Sha256': chunkHash,
          },
          body: slice,
          timeoutMs: 10 * 60 * 1000,
          onUploadProgress: loaded => {
            const currentBytes = Math.min(totalBytes, chunkBaseOffset + loaded)
            const pct = totalBytes > 0 ? Math.min(95, Math.round((currentBytes / totalBytes) * 95)) : 95
            options.onProgress(pct, currentBytes)
            const rate = speedTracker.update(currentBytes, totalBytes)
            options.onRate?.({ speedLabel: rate.speedLabel, etaLabel: rate.etaLabel })
          },
          onUploadLoaded: () => {
            if (isFinalChunk) options.onCommitting()
          },
        })

        const receipt = payload.data
        if ((status === 200 || status === 202) && [0, 200, 202].includes(payload.code ?? 0) && receipt?.transferId === options.transferId) {
          retryAttempt = 0
          if (isFinalDesktopReceipt(receipt)) {
            options.onProgress(100, totalBytes)
            settle(receipt)
            return
          }
          const nextOffset = Number(receipt.offset ?? chunkEnd)
          offset = nextOffset > offset ? nextOffset : chunkEnd
          const pct = totalBytes > 0 ? Math.min(95, Math.round((offset / totalBytes) * 95)) : 95
          options.onProgress(pct, offset)
          continue
        }

        // Authoritative offset recovery on HTTP 409 Conflict
        if (status === 409 && receipt?.transferId === options.transferId && typeof receipt.offset === 'number') {
          if (isFinalDesktopReceipt(receipt)) {
            settle(receipt)
            return
          }
          offset = Math.max(0, Math.min(totalBytes, receipt.offset))
          speedTracker.reset()
          retryAttempt = 0
          continue
        }

        if ([400, 401, 403, 413].includes(payload.code || status)) {
          settle({ transferId: options.transferId, status: 'failed', error: payload.message || '上传分片被拒绝' })
          return
        }

        throw new Error(payload.message || `HTTP ${status}`)
      } catch {
        if (paused) {
          speedTracker.reset()
          continue
        }
        if (cancellationRequested || disposed || finished) return

        if (retryAttempt < RESUMABLE_RETRY_DELAYS_MS.length) {
          const delay = RESUMABLE_RETRY_DELAYS_MS[retryAttempt++]!
          await waitAbortableMs(delay, () => finished || disposed || cancellationRequested || paused)
          if (finished || disposed || cancellationRequested || paused) continue
          // Sync authoritative offset from server before resending chunk (may even have committed on final chunk!)
          try {
            const latest = await getDesktopFileTransfer(options.sessionId, options.transferId, true)
            if (latest?.transferId === options.transferId) {
              if (isFinalDesktopReceipt(latest)) {
                settle(latest)
                return
              }
              if (typeof latest.offset === 'number' && latest.offset >= 0 && latest.offset <= totalBytes) {
                offset = latest.offset
              }
            }
          } catch {
            // Keep current offset and retry chunk.
          }
          continue
        }

        // Preserve resumable fingerprint in localStorage so clicking Retry or reconnecting resumes from `offset`!
        settle({
          transferId: options.transferId,
          status: 'failed',
          offset,
          totalSize: totalBytes,
          resumable: true,
          error: `网络中断，已保存断点进度（${Math.round((offset / Math.max(1, totalBytes)) * 100)}%），点击重试即可继续续传`,
        })
        return
      }
    }
  }

  void run()

  return {
    done,
    pause() {
      if (finished || disposed || cancellationRequested || paused) return
      paused = true
      options.onPauseStateChange?.(true)
      activeXhr?.abort()
    },
    resume() {
      if (finished || disposed || cancellationRequested || !paused) return
      paused = false
      speedTracker.reset()
      options.onPauseStateChange?.(false)
      if (resumeWaiter) {
        const wake = resumeWaiter
        resumeWaiter = null
        wake()
      }
    },
    isPaused: () => paused,
    async cancel() {
      if (finished) return done
      cancellationRequested = true
      paused = false
      activeXhr?.abort()
      clearResumableTransferId(options.fingerprint)
      try {
        const receipt = await cancelDesktopFileTransfer(options.sessionId, options.transferId, true)
        if (receipt?.transferId === options.transferId && isFinalDesktopReceipt(receipt)) {
          settle(receipt)
          return done
        }
      } catch {
        // Query final status if cancellation raced final commit.
      }
      const reconciled = await reconcileDesktopTransfer(options.sessionId, options.transferId, true)
      settle(reconciled)
      return done
    },
    dispose() {
      disposed = true
      activeXhr?.abort()
      if (resumeWaiter) {
        const wake = resumeWaiter
        resumeWaiter = null
        wake()
      }
    },
  }
}

export function startDesktopFileUpload(options: DesktopUploadOptions): DesktopUploadHandle {
  if (options.resumable) {
    return startResumableV3FileUpload(options)
  }
  return startLegacyV2FileUpload(options)
}

export interface DesktopRangeDownloadOptions {
  sessionId: number
  path: string
  expectedSize?: number
  onProgress?: (percentage: number, bytesReceived: number, totalBytes: number) => void
  onRate?: (info: { speedLabel: string; etaLabel: string }) => void
  onPauseStateChange?: (paused: boolean) => void
}

export interface DesktopRangeDownloadHandle {
  done: Promise<Blob>
  pause: () => void
  resume: () => void
  isPaused: () => boolean
  cancel: () => void
}

export function startDesktopRangeDownload(options: DesktopRangeDownloadOptions): DesktopRangeDownloadHandle {
  const speedTracker = createTransferSpeedTracker()
  let abortCtrl: AbortController | null = null
  let paused = false
  let cancelled = false
  let finished = false
  let resumeWaiter: (() => void) | null = null

  let resolveDone!: (blob: Blob) => void
  let rejectDone!: (err: Error) => void
  const done = new Promise<Blob>((resolve, reject) => {
    resolveDone = resolve
    rejectDone = reject
  })

  const waitWhilePaused = async () => {
    while (paused && !cancelled && !finished) {
      await new Promise<void>(resolve => { resumeWaiter = resolve })
    }
  }

  const run = async () => {
    let chunks: Uint8Array[] = []
    let bytesReceived = 0
    let totalBytes = options.expectedSize && options.expectedSize > 0 ? options.expectedSize : 0
    let etag = ''
    let retryAttempt = 0

    while (!cancelled && !finished) {
      await waitWhilePaused()
      if (cancelled || finished) return

      abortCtrl = new AbortController()
      const headers: Record<string, string> = {}
      const token = typeof localStorage !== 'undefined' ? localStorage.getItem('token') : null
      if (token) headers.Authorization = `Bearer ${token}`
      if (bytesReceived > 0) {
        headers.Range = `bytes=${bytesReceived}-`
        if (etag) headers['If-Range'] = etag
      }

      try {
        const url = `${fileBase(options.sessionId)}/download?path=${encodeURIComponent(options.path)}`
        const resp = await fetch(url, { method: 'GET', headers, signal: abortCtrl.signal, credentials: 'include' })
        if (!resp.ok && resp.status !== 206) {
          let errMsg = `下载失败 (HTTP ${resp.status})`
          try {
            const errJson = await resp.json()
            if (errJson?.message) errMsg = errJson.message
          } catch { /* ignore */ }
          if ([400, 401, 403, 404, 416].includes(resp.status)) {
            finished = true
            rejectDone(new Error(errMsg))
            return
          }
          throw new Error(errMsg)
        }

        // If server returned 200 OK instead of 206 Partial Content (e.g. file changed or legacy v2 Agent), restart from byte 0 cleanly.
        if (resp.status === 200 && bytesReceived > 0) {
          chunks = []
          bytesReceived = 0
          speedTracker.reset()
        }

        const respEtag = resp.headers.get('ETag')
        if (respEtag) etag = respEtag
        const contentRange = resp.headers.get('Content-Range')
        if (contentRange) {
          const match = contentRange.match(/\/(\d+)$/)
          if (match) totalBytes = Number(match[1])
        } else if (resp.status === 200) {
          const len = Number(resp.headers.get('Content-Length') || 0)
          if (len > 0) totalBytes = len
        }

        if (!resp.body || typeof resp.body.getReader !== 'function') {
          const blob = await resp.blob()
          finished = true
          options.onProgress?.(100, blob.size, blob.size)
          resolveDone(blob)
          return
        }

        const reader = resp.body.getReader()
        while (true) {
          const { done: streamDone, value } = await reader.read()
          if (streamDone) break
          if (value && value.byteLength > 0) {
            const copy = new Uint8Array(value.byteLength)
            copy.set(value)
            chunks.push(copy)
            bytesReceived += copy.byteLength
            retryAttempt = 0
            const pct = totalBytes > 0 ? Math.min(100, Math.round((bytesReceived / totalBytes) * 100)) : 0
            options.onProgress?.(pct, bytesReceived, totalBytes)
            const rate = speedTracker.update(bytesReceived, totalBytes)
            options.onRate?.({ speedLabel: rate.speedLabel, etaLabel: rate.etaLabel })
          }
        }

        if (totalBytes > 0 && bytesReceived < totalBytes) {
          throw new Error('下载流提前中断')
        }

        finished = true
        options.onProgress?.(100, bytesReceived, totalBytes || bytesReceived)
        const finalBlob = new Blob(chunks as BlobPart[])
        chunks = []
        resolveDone(finalBlob)
        return
      } catch (err: any) {
        if (cancelled) {
          finished = true
          chunks = []
          rejectDone(new DOMException('Download cancelled', 'AbortError'))
          return
        }
        if (paused) {
          speedTracker.reset()
          continue
        }
        if (retryAttempt < RESUMABLE_RETRY_DELAYS_MS.length) {
          const delay = RESUMABLE_RETRY_DELAYS_MS[retryAttempt++]!
          await waitAbortableMs(delay, () => cancelled || paused || finished)
          continue
        }
        finished = true
        chunks = []
        rejectDone(err instanceof Error ? err : new Error('下载中断，请重试'))
        return
      }
    }
  }

  void run()

  return {
    done,
    pause() {
      if (finished || cancelled || paused) return
      paused = true
      options.onPauseStateChange?.(true)
      abortCtrl?.abort()
    },
    resume() {
      if (finished || cancelled || !paused) return
      paused = false
      speedTracker.reset()
      options.onPauseStateChange?.(false)
      if (resumeWaiter) {
        const wake = resumeWaiter
        resumeWaiter = null
        wake()
      }
    },
    isPaused: () => paused,
    cancel() {
      if (finished || cancelled) return
      cancelled = true
      paused = false
      abortCtrl?.abort()
      if (resumeWaiter) {
        const wake = resumeWaiter
        resumeWaiter = null
        wake()
      }
    },
  }
}
