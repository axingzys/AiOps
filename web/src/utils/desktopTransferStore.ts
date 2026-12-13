import type { DesktopConflictPolicy } from '@/api/desktopFiles'

function generateRuntimeTabId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    const bytes = crypto.getRandomValues(new Uint8Array(16))
    bytes[6] = (bytes[6]! & 0x0f) | 0x40
    bytes[8] = (bytes[8]! & 0x3f) | 0x80
    const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
  }
  return `tab-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

export const TAB_ID = generateRuntimeTabId()

export const MAX_IDB_CACHED_FILE_BYTES = 512 * 1024 * 1024 // 512 MiB auto-resume cache threshold on plain HTTP
export const IDB_CHUNK_BYTES = 8 * 1024 * 1024 // 8 MiB per IndexedDB blob slice
const MAX_IDB_TOTAL_BYTES = 1024 * 1024 * 1024 // 1 GiB LRU cap across cached files
const RECORD_TTL_MS = 24 * 60 * 60 * 1000 // 24h TTL matching Agent staging retention
const MAX_PERSISTED_TASKS = 64

export const SESSION_LEASE_TTL_MS = 12_000
export const TASK_LEASE_TTL_MS = 10_000
const RELOAD_STATE_TTL_MS = 20_000

const QUEUE_STORAGE_KEY = 'opshub.desktop.transferQueue.v1'
const SESSION_LEASE_KEY = 'opshub.desktop.sessionLease.v1'
const RELOAD_STATE_KEY = 'opshub.desktop.reloadState.v1'
const BROADCAST_CHANNEL_NAME = 'opshub.desktop.transfers.v1'

const IDB_NAME = 'opshub_desktop_transfers_v1'
const IDB_VERSION = 1
const IDB_STORE_FILES = 'files'
const IDB_STORE_CHUNKS = 'chunks'

export type PersistedTaskStatus =
  | 'pending'
  | 'uploading'
  | 'paused'
  | 'processing'
  | 'success'
  | 'error'
  | 'cancelled'
  | 'skipped'

export interface PersistedDesktopUploadTask {
  id: string
  userId: number
  hostId: number
  fingerprint?: string
  fileName: string
  remoteName: string
  fileSize: number
  fileType?: string
  lastModified: number
  targetPath: string
  conflictPolicy: DesktopConflictPolicy
  progress: number
  offset: number
  status: PersistedTaskStatus
  error?: string
  resultPath?: string
  ownerTabId?: string
  ownerLeaseAt?: number
  hasIdbCache?: boolean
  updatedAt: number
}

export type DesktopTransferBroadcastEvent =
  | {
      type: 'task-updated'
      tabId: string
      userId: number
      hostId: number
      task: PersistedDesktopUploadTask
      speedLabel?: string
      etaLabel?: string
    }
  | {
      type: 'task-removed'
      tabId: string
      userId: number
      hostId: number
      taskId: string
    }
  | {
      type: 'tab-released'
      tabId: string
      userId?: number
      hostId?: number
    }
  | {
      type: 'session-claimed'
      tabId: string
      sessionId: number
    }

interface SessionLeaseRecord {
  tabId: string
  updatedAt: number
}

export interface DesktopReloadState {
  sessionId: number
  hostId: number
  drawerOpen: boolean
  timestamp: number
}

interface IdbFileMetaRecord {
  transferId: string
  fileName: string
  fileSize: number
  fileType: string
  lastModified: number
  chunkCount: number
  complete: boolean
  updatedAt: number
  fileHandle?: FileSystemFileHandle
}

interface IdbChunkRecord {
  key: string
  transferId: string
  index: number
  blob: Blob
}

// Fallback memory cache used when IndexedDB is unavailable (e.g. unit test DOM environments).
const memoryFileFallback = new Map<string, { file: File; updatedAt: number }>()

function safeReadJson<T>(storage: Storage | undefined, key: string, fallback: T): T {
  if (!storage) return fallback
  try {
    const raw = storage.getItem(key)
    if (!raw) return fallback
    const parsed = JSON.parse(raw) as T
    return parsed && typeof parsed === 'object' ? parsed : fallback
  } catch {
    return fallback
  }
}

function safeWriteJson(storage: Storage | undefined, key: string, value: unknown) {
  if (!storage) return
  try {
    storage.setItem(key, JSON.stringify(value))
  } catch {
    // Ignore storage quota errors cleanly.
  }
}

function getLocalStorage(): Storage | undefined {
  return typeof localStorage !== 'undefined' ? localStorage : undefined
}

function getSessionStorage(): Storage | undefined {
  return typeof sessionStorage !== 'undefined' ? sessionStorage : undefined
}

// ============================================================================
// BroadcastChannel + storage event coordination across browser tabs
// ============================================================================

let sharedChannel: BroadcastChannel | null = null
const subscribers = new Set<(event: DesktopTransferBroadcastEvent) => void>()
let storageListenerBound = false

function ensureChannel(): BroadcastChannel | null {
  if (sharedChannel) return sharedChannel
  if (typeof BroadcastChannel === 'undefined') return null
  try {
    sharedChannel = new BroadcastChannel(BROADCAST_CHANNEL_NAME)
    sharedChannel.onmessage = (msg: MessageEvent<DesktopTransferBroadcastEvent>) => {
      if (!msg?.data || typeof msg.data !== 'object') return
      for (const fn of subscribers) {
        try {
          fn(msg.data)
        } catch {
          // Isolate subscriber errors.
        }
      }
    }
  } catch {
    sharedChannel = null
  }
  return sharedChannel
}

function bindStorageFallback() {
  if (storageListenerBound || typeof window === 'undefined') return
  storageListenerBound = true
  window.addEventListener('storage', (event: StorageEvent) => {
    if (event.key === QUEUE_STORAGE_KEY) {
      for (const fn of subscribers) {
        try {
          fn({ type: 'tab-released', tabId: 'storage-sync' })
        } catch {
          // Ignore.
        }
      }
    }
  })
}

export function publishTransferEvent(event: DesktopTransferBroadcastEvent) {
  const channel = ensureChannel()
  try {
    channel?.postMessage(event)
  } catch {
    // Ignore structured clone or closed channel errors.
  }
  for (const fn of subscribers) {
    try {
      fn(event)
    } catch {
      // Isolate subscriber errors.
    }
  }
}

export function subscribeTransferEvents(handler: (event: DesktopTransferBroadcastEvent) => void): () => void {
  ensureChannel()
  bindStorageFallback()
  subscribers.add(handler)
  return () => {
    subscribers.delete(handler)
  }
}

// ============================================================================
// Desktop Session Ownership Lease & F5 Reload State
// ============================================================================

function readSessionLeases(): Record<string, SessionLeaseRecord> {
  const raw = safeReadJson<Record<string, SessionLeaseRecord>>(getLocalStorage(), SESSION_LEASE_KEY, {})
  const now = Date.now()
  const cleaned: Record<string, SessionLeaseRecord> = {}
  for (const [k, v] of Object.entries(raw)) {
    if (v && typeof v.tabId === 'string' && now - v.updatedAt < SESSION_LEASE_TTL_MS) {
      cleaned[k] = v
    }
  }
  return cleaned
}

export function claimDesktopSessionLease(sessionId: number, tabId = TAB_ID) {
  if (!sessionId) return
  const leases = readSessionLeases()
  leases[String(sessionId)] = { tabId, updatedAt: Date.now() }
  safeWriteJson(getLocalStorage(), SESSION_LEASE_KEY, leases)
  publishTransferEvent({ type: 'session-claimed', tabId, sessionId })
}

export function refreshDesktopSessionLease(sessionId: number, tabId = TAB_ID) {
  if (!sessionId) return
  const leases = readSessionLeases()
  const existing = leases[String(sessionId)]
  if (existing && existing.tabId !== tabId) return
  leases[String(sessionId)] = { tabId, updatedAt: Date.now() }
  safeWriteJson(getLocalStorage(), SESSION_LEASE_KEY, leases)
}

export function releaseDesktopSessionLease(sessionId: number, tabId = TAB_ID) {
  if (!sessionId) return
  const leases = readSessionLeases()
  const existing = leases[String(sessionId)]
  if (existing && existing.tabId === tabId) {
    delete leases[String(sessionId)]
    safeWriteJson(getLocalStorage(), SESSION_LEASE_KEY, leases)
  }
}

export function isDesktopSessionOwnedByAnotherTab(sessionId: number, tabId = TAB_ID): boolean {
  if (!sessionId) return false
  const leases = readSessionLeases()
  const existing = leases[String(sessionId)]
  return Boolean(existing && existing.tabId !== tabId && Date.now() - existing.updatedAt < SESSION_LEASE_TTL_MS)
}

export function saveDesktopReloadState(state: Omit<DesktopReloadState, 'timestamp'>) {
  const storage = getSessionStorage()
  if (!storage || !state.sessionId) return
  safeWriteJson(storage, RELOAD_STATE_KEY, {
    ...state,
    timestamp: Date.now(),
  } satisfies DesktopReloadState)
}

export function consumeDesktopReloadState(urlSessionId: number): DesktopReloadState | null {
  const storage = getSessionStorage()
  if (!storage || !urlSessionId) return null
  const state = safeReadJson<DesktopReloadState | null>(storage, RELOAD_STATE_KEY, null)
  try {
    storage.removeItem(RELOAD_STATE_KEY)
  } catch {
    // Ignore.
  }
  if (!state || state.sessionId !== urlSessionId) return null
  if (Date.now() - state.timestamp > RELOAD_STATE_TTL_MS) return null
  if (isDesktopSessionOwnedByAnotherTab(urlSessionId)) return null
  return state
}

// ============================================================================
// Persisted Resumable Task Queue (localStorage)
// ============================================================================

function readAllPersistedTasks(): PersistedDesktopUploadTask[] {
  const list = safeReadJson<PersistedDesktopUploadTask[]>(getLocalStorage(), QUEUE_STORAGE_KEY, [])
  if (!Array.isArray(list)) return []
  const now = Date.now()
  return list.filter(
    item =>
      item &&
      typeof item.id === 'string' &&
      typeof item.hostId === 'number' &&
      now - (item.updatedAt || 0) < RECORD_TTL_MS,
  )
}

function writeAllPersistedTasks(tasks: PersistedDesktopUploadTask[]) {
  const sorted = tasks
    .slice()
    .sort((a, b) => (b.updatedAt || 0) - (a.updatedAt || 0))
    .slice(0, MAX_PERSISTED_TASKS)
    .reverse()
  safeWriteJson(getLocalStorage(), QUEUE_STORAGE_KEY, sorted)
}

export function matchesUserAndHost(task: PersistedDesktopUploadTask, userId: number, hostId: number): boolean {
  if (task.hostId !== hostId) return false
  if (userId > 0 && task.userId > 0) return task.userId === userId
  return true
}

export function isTaskUnfinished(status: PersistedTaskStatus): boolean {
  return status === 'pending' || status === 'uploading' || status === 'paused' || status === 'processing' || status === 'error'
}

export function isTaskOwnedByAnotherTab(task: PersistedDesktopUploadTask, tabId = TAB_ID): boolean {
  if (!task.ownerTabId || task.ownerTabId === tabId) return false
  if (!task.ownerLeaseAt) return false
  return Date.now() - task.ownerLeaseAt < TASK_LEASE_TTL_MS
}

export function listPersistedTasks(userId: number, hostId: number): PersistedDesktopUploadTask[] {
  if (!hostId) return []
  return readAllPersistedTasks().filter(task => matchesUserAndHost(task, userId, hostId))
}

export function countUnfinishedPersistedTasks(userId: number, hostId: number): number {
  return listPersistedTasks(userId, hostId).filter(task => isTaskUnfinished(task.status)).length
}

export function upsertPersistedTask(
  task: Omit<PersistedDesktopUploadTask, 'updatedAt'> & { updatedAt?: number },
  rateInfo?: { speedLabel?: string; etaLabel?: string },
): PersistedDesktopUploadTask {
  const all = readAllPersistedTasks()
  const record: PersistedDesktopUploadTask = {
    ...task,
    updatedAt: task.updatedAt ?? Date.now(),
  }
  const idx = all.findIndex(item => item.id === record.id && item.hostId === record.hostId)
  if (idx >= 0) {
    // Preserve hasIdbCache if previously marked true unless explicitly false
    if (all[idx]?.hasIdbCache && record.hasIdbCache === undefined) {
      record.hasIdbCache = true
    }
    all[idx] = record
  } else {
    all.push(record)
  }
  writeAllPersistedTasks(all)
  publishTransferEvent({
    type: 'task-updated',
    tabId: TAB_ID,
    userId: record.userId,
    hostId: record.hostId,
    task: record,
    speedLabel: rateInfo?.speedLabel,
    etaLabel: rateInfo?.etaLabel,
  })
  return record
}

export function markPersistedTaskIdbCached(hostId: number, taskId: string) {
  const all = readAllPersistedTasks()
  const target = all.find(item => item.id === taskId && item.hostId === hostId)
  if (!target) return
  target.hasIdbCache = true
  target.updatedAt = Date.now()
  writeAllPersistedTasks(all)
}

export function removePersistedTask(userId: number, hostId: number, taskId: string) {
  const all = readAllPersistedTasks()
  const next = all.filter(item => !(item.id === taskId && matchesUserAndHost(item, userId, hostId)))
  if (next.length !== all.length) {
    writeAllPersistedTasks(next)
    publishTransferEvent({ type: 'task-removed', tabId: TAB_ID, userId, hostId, taskId })
  }
}

export function clearFinishedPersistedTasks(userId: number, hostId: number) {
  const all = readAllPersistedTasks()
  const removedIds: string[] = []
  const next = all.filter(item => {
    if (matchesUserAndHost(item, userId, hostId) && !isTaskUnfinished(item.status)) {
      removedIds.push(item.id)
      return false
    }
    return true
  })
  if (removedIds.length) {
    writeAllPersistedTasks(next)
    for (const id of removedIds) {
      void deleteCachedTransferFile(id)
      publishTransferEvent({ type: 'task-removed', tabId: TAB_ID, userId, hostId, taskId: id })
    }
  }
}

export function releaseTabTransferLeases(tabId = TAB_ID) {
  const all = readAllPersistedTasks()
  let changed = false
  for (const item of all) {
    if (item.ownerTabId === tabId) {
      item.ownerTabId = undefined
      item.ownerLeaseAt = 0
      if (item.status === 'uploading' || item.status === 'processing') {
        item.status = 'pending'
      }
      item.updatedAt = Date.now()
      changed = true
    }
  }
  if (changed) {
    writeAllPersistedTasks(all)
  }
  publishTransferEvent({ type: 'tab-released', tabId })
}

// ============================================================================
// IndexedDB Chunked File Cache (supports plain HTTP auto-resume up to 512 MiB
// and HTTPS FileSystemFileHandle up to 4 GiB)
// ============================================================================

let idbPromise: Promise<IDBDatabase | null> | null = null

function openTransferDb(): Promise<IDBDatabase | null> {
  if (idbPromise) return idbPromise
  if (typeof indexedDB === 'undefined' || !indexedDB) {
    return Promise.resolve(null)
  }
  idbPromise = new Promise<IDBDatabase | null>(resolve => {
    try {
      const req = indexedDB.open(IDB_NAME, IDB_VERSION)
      req.onupgradeneeded = () => {
        const db = req.result
        if (!db.objectStoreNames.contains(IDB_STORE_FILES)) {
          db.createObjectStore(IDB_STORE_FILES, { keyPath: 'transferId' })
        }
        if (!db.objectStoreNames.contains(IDB_STORE_CHUNKS)) {
          const chunkStore = db.createObjectStore(IDB_STORE_CHUNKS, { keyPath: 'key' })
          chunkStore.createIndex('by_transfer', 'transferId', { unique: false })
        }
      }
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => {
        idbPromise = null
        resolve(null)
      }
      req.onblocked = () => {
        idbPromise = null
        resolve(null)
      }
    } catch {
      idbPromise = null
      resolve(null)
    }
  })
  return idbPromise
}

function idbReq<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error || new Error('idb_request_failed'))
  })
}

function idbTxDone(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error || new Error('idb_tx_failed'))
    tx.onabort = () => reject(tx.error || new Error('idb_tx_aborted'))
  })
}

async function deleteTransferFromDb(db: IDBDatabase, transferId: string): Promise<void> {
  const tx = db.transaction([IDB_STORE_FILES, IDB_STORE_CHUNKS], 'readwrite')
  tx.objectStore(IDB_STORE_FILES).delete(transferId)
  const chunkStore = tx.objectStore(IDB_STORE_CHUNKS)
  const idx = chunkStore.index('by_transfer')
  const keys = await idbReq(idx.getAllKeys(IDBKeyRange.only(transferId)))
  for (const key of keys) {
    chunkStore.delete(key)
  }
  await idbTxDone(tx)
}

async function pruneAndEvictIdbCache(db: IDBDatabase, incomingBytes: number, keepTransferId: string): Promise<void> {
  try {
    const readTx = db.transaction(IDB_STORE_FILES, 'readonly')
    const allFiles = (await idbReq(readTx.objectStore(IDB_STORE_FILES).getAll())) as IdbFileMetaRecord[]
    const now = Date.now()
    let totalBytes = 0
    const activeSurvivors: IdbFileMetaRecord[] = []

    for (const meta of allFiles) {
      if (meta.transferId === keepTransferId) continue
      if (now - (meta.updatedAt || 0) >= RECORD_TTL_MS) {
        await deleteTransferFromDb(db, meta.transferId)
      } else {
        totalBytes += meta.fileSize || 0
        activeSurvivors.push(meta)
      }
    }

    if (totalBytes + incomingBytes > MAX_IDB_TOTAL_BYTES) {
      activeSurvivors.sort((a, b) => (a.updatedAt || 0) - (b.updatedAt || 0))
      for (const candidate of activeSurvivors) {
        if (totalBytes + incomingBytes <= MAX_IDB_TOTAL_BYTES) break
        await deleteTransferFromDb(db, candidate.transferId)
        totalBytes = Math.max(0, totalBytes - (candidate.fileSize || 0))
      }
    }
  } catch {
    // Best-effort cache pruning.
  }
}

export async function cacheTransferFile(
  transferId: string,
  file: File,
  options?: { fileHandle?: FileSystemFileHandle; signal?: AbortSignal },
): Promise<boolean> {
  if (!transferId) return false
  if (!options?.fileHandle && file.size > MAX_IDB_CACHED_FILE_BYTES) {
    return false
  }

  const db = await openTransferDb()
  if (!db) {
    if (file.size <= MAX_IDB_CACHED_FILE_BYTES) {
      memoryFileFallback.set(transferId, { file, updatedAt: Date.now() })
      return true
    }
    return false
  }

  try {
    if (options?.fileHandle) {
      const tx = db.transaction(IDB_STORE_FILES, 'readwrite')
      tx.objectStore(IDB_STORE_FILES).put({
        transferId,
        fileName: file.name,
        fileSize: file.size,
        fileType: file.type || 'application/octet-stream',
        lastModified: file.lastModified || 0,
        chunkCount: 0,
        complete: true,
        updatedAt: Date.now(),
        fileHandle: options.fileHandle,
      } satisfies IdbFileMetaRecord)
      await idbTxDone(tx)
      return true
    }

    // Check if already completely cached for this exact transferId & size.
    const checkTx = db.transaction(IDB_STORE_FILES, 'readonly')
    const existing = (await idbReq(checkTx.objectStore(IDB_STORE_FILES).get(transferId))) as IdbFileMetaRecord | undefined
    if (existing?.complete && existing.fileSize === file.size && existing.fileName === file.name) {
      return true
    }

    await pruneAndEvictIdbCache(db, file.size, transferId)

    const chunkCount = file.size === 0 ? 0 : Math.ceil(file.size / IDB_CHUNK_BYTES)
    const preTx = db.transaction(IDB_STORE_FILES, 'readwrite')
    preTx.objectStore(IDB_STORE_FILES).put({
      transferId,
      fileName: file.name,
      fileSize: file.size,
      fileType: file.type || 'application/octet-stream',
      lastModified: file.lastModified || 0,
      chunkCount,
      complete: false,
      updatedAt: Date.now(),
    } satisfies IdbFileMetaRecord)
    await idbTxDone(preTx)

    for (let index = 0; index < chunkCount; index++) {
      if (options?.signal?.aborted) {
        await deleteTransferFromDb(db, transferId)
        return false
      }
      const start = index * IDB_CHUNK_BYTES
      const end = Math.min(file.size, start + IDB_CHUNK_BYTES)
      const slice = file.slice(start, end)
      // Materialize actual bytes so Chromium writes independent disk blob data
      // rather than referencing an ephemeral <input type="file"> handle.
      const buffer = await slice.arrayBuffer()
      if (options?.signal?.aborted) {
        await deleteTransferFromDb(db, transferId)
        return false
      }
      const chunkTx = db.transaction(IDB_STORE_CHUNKS, 'readwrite')
      chunkTx.objectStore(IDB_STORE_CHUNKS).put({
        key: `${transferId}:${index}`,
        transferId,
        index,
        blob: new Blob([buffer]),
      } satisfies IdbChunkRecord)
      await idbTxDone(chunkTx)
    }

    const doneTx = db.transaction(IDB_STORE_FILES, 'readwrite')
    doneTx.objectStore(IDB_STORE_FILES).put({
      transferId,
      fileName: file.name,
      fileSize: file.size,
      fileType: file.type || 'application/octet-stream',
      lastModified: file.lastModified || 0,
      chunkCount,
      complete: true,
      updatedAt: Date.now(),
    } satisfies IdbFileMetaRecord)
    await idbTxDone(doneTx)
    return true
  } catch {
    return false
  }
}

export async function loadCachedTransferFile(
  transferId: string,
  options?: { requestPermission?: boolean },
): Promise<File | null> {
  if (!transferId) return null

  const db = await openTransferDb()
  if (!db) {
    const mem = memoryFileFallback.get(transferId)
    if (mem && Date.now() - mem.updatedAt < RECORD_TTL_MS) return mem.file
    return null
  }

  try {
    const metaTx = db.transaction(IDB_STORE_FILES, 'readonly')
    const meta = (await idbReq(metaTx.objectStore(IDB_STORE_FILES).get(transferId))) as IdbFileMetaRecord | undefined
    if (!meta || !meta.complete) return null
    if (Date.now() - (meta.updatedAt || 0) >= RECORD_TTL_MS) {
      await deleteTransferFromDb(db, transferId)
      return null
    }

    if (meta.fileHandle) {
      const handleWithPerm = meta.fileHandle as FileSystemFileHandle & {
        queryPermission?: (desc?: { mode?: 'read' | 'readwrite' }) => Promise<PermissionState>
        requestPermission?: (desc?: { mode?: 'read' | 'readwrite' }) => Promise<PermissionState>
      }
      let perm: PermissionState = 'granted'
      if (typeof handleWithPerm.queryPermission === 'function') {
        perm = await handleWithPerm.queryPermission({ mode: 'read' })
      }
      if (perm !== 'granted' && options?.requestPermission && typeof handleWithPerm.requestPermission === 'function') {
        perm = await handleWithPerm.requestPermission({ mode: 'read' })
      }
      if (perm !== 'granted') return null
      return await meta.fileHandle.getFile()
    }

    const chunkTx = db.transaction(IDB_STORE_CHUNKS, 'readonly')
    const chunkStore = chunkTx.objectStore(IDB_STORE_CHUNKS)
    const blobs: Blob[] = []
    let totalBytes = 0
    for (let index = 0; index < meta.chunkCount; index++) {
      const record = (await idbReq(chunkStore.get(`${transferId}:${index}`))) as IdbChunkRecord | undefined
      if (!record?.blob) return null
      blobs.push(record.blob)
      totalBytes += record.blob.size
    }
    if (totalBytes !== meta.fileSize) return null
    return new File(blobs, meta.fileName, {
      type: meta.fileType || 'application/octet-stream',
      lastModified: meta.lastModified || 0,
    })
  } catch {
    return null
  }
}

export async function deleteCachedTransferFile(transferId: string): Promise<void> {
  if (!transferId) return
  memoryFileFallback.delete(transferId)
  const db = await openTransferDb()
  if (!db) return
  try {
    await deleteTransferFromDb(db, transferId)
  } catch {
    // Ignore cleanup errors.
  }
}

export function clearTransferMemoryFallbackForTests() {
  memoryFileFallback.clear()
}
