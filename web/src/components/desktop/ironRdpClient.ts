import type { FileTransferProvider, InputTransaction, Session, UserInteraction } from '@devolutions/iron-remote-desktop'
import {
  MAX_CLIPBOARD_FILE_BYTES,
  MAX_CLIPBOARD_IMAGE_BYTES,
  MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES,
  MAX_CLIPBOARD_TEXT_LENGTH,
  MAX_CLIPBOARD_UPLOAD_FILE_BYTES,
  type DiskDownloadWritable,
  type RdpClipboardFileDescriptor,
  type RdpClipboardTransferProgress,
} from './desktopClipboard'
import type { DroppedClipboardEntry } from './desktopTransferControl'
import type { DesktopSize } from './desktopResize'

let sdkPromise: Promise<typeof import('@devolutions/iron-remote-desktop-rdp')> | undefined
const loadSDK = () => {
  sdkPromise ??= Promise.all([
    import('@devolutions/iron-remote-desktop'),
    import('@devolutions/iron-remote-desktop-rdp'),
  ]).then(async ([, backend]) => {
    await backend.init('OFF')
    return backend
  }).catch(error => { sdkPromise = undefined; throw error })
  return sdkPromise
}

export interface IronRdpClipboardCallbacks {
  onRemoteNonText?: () => void
  onRemoteFiles?: (files: RdpClipboardFileDescriptor[]) => void
  onDownloadProgress?: (progress: RdpClipboardTransferProgress) => void
  onUploadProgress?: (progress: RdpClipboardTransferProgress) => void
  onUploadError?: (message: string, fileName?: string) => void
}

export interface IronRdpPasteKeystrokeOptions {
  releaseMetaFirst?: boolean
  leftCtrlHeld?: boolean
  rightCtrlHeld?: boolean
}

export type DesktopShortcutPreset =
  | 'ctrl_alt_del'
  | 'ctrl_shift_esc'
  | 'win_r'
  | 'win_e'
  | 'win_d'
  | 'win'

export interface CliprdrDownloadOptions {
  writable?: DiskDownloadWritable
  onAutoPaused?: (reason: string, bytesReceived: number, totalBytes: number) => void
}

export interface CliprdrDownloadController {
  transferId: number
  completion: Promise<Blob | null>
  streamedToDisk: boolean
  pause(): void
  resume(): void
  cancel(): void
  isPaused(): boolean
  getBytesReceived(): number
}

export interface IronRdpClient {
  ui: UserInteraction
  element: HTMLElement
  canvas(): HTMLCanvasElement | null
  displayControl(): unknown
  performanceFlags(flags: number): unknown
  fit(): void
  resize(size: DesktopSize): void
  setClipboardEnabled(enabled: boolean): void
  setFileUploadEnabled(enabled: boolean): void
  setFileDownloadEnabled(enabled: boolean): void
  sendText(text: string): Promise<void>
  sendImagePng(pngBytes: Uint8Array): Promise<void>
  uploadClipboardFiles(files: File[] | DroppedClipboardEntry[]): { transferIds: Map<number, number>; completion: Promise<void> }
  downloadClipboardFile(file: RdpClipboardFileDescriptor, fileIndex: number): { transferId: number; completion: Promise<Blob> }
  startClipboardFileDownload?(
    file: RdpClipboardFileDescriptor,
    fileIndex: number,
    options?: CliprdrDownloadOptions,
  ): CliprdrDownloadController
  sendShortcut?(preset: DesktopShortcutPreset): void
  triggerPasteKeystroke(options?: IronRdpPasteKeystrokeOptions): void
  dispose(): void
}

export async function createIronRdpClient(
  container: HTMLElement,
  signal: AbortSignal,
  onRemoteText: (text: string) => void,
  onDesktopResize: (size: DesktopSize) => void = () => {},
  clipboardCallbacks: IronRdpClipboardCallbacks = {},
): Promise<IronRdpClient> {
  const backend = await loadSDK()
  if (signal.aborted) throw new DOMException('Connection cancelled', 'AbortError')
  let session: Session | undefined
  let clipboardAllowed = true
  let fileUploadAllowed = false
  let fileDownloadAllowed = false
  let disposed = false
  let fileTransferProvider: InstanceType<typeof backend.RdpFileTransferProvider> | undefined
  let latestClipDataId: number | undefined
  let nextManagedStreamId = 0x2000_0000
  let nextManagedTransferId = 1

  interface ManagedDownloadStream {
    transferId: number
    fileInfo: RdpClipboardFileDescriptor
    fileIndex: number
    clipDataId?: number
    currentStreamId: number
    expectedSize?: number
    bytesReceived: number
    chunks: Uint8Array[]
    writable?: DiskDownloadWritable
    writeChain: Promise<void>
    paused: boolean
    cancelled: boolean
    settled: boolean
    retryCount: number
    timer?: ReturnType<typeof setTimeout>
    onAutoPaused?: (reason: string, bytesReceived: number, totalBytes: number) => void
    resolve: (result: Blob | null) => void
    reject: (error: Error) => void
    requestCurrentStep: () => void
  }

  const managedByStreamId = new Map<number, ManagedDownloadStream>()
  const activeManagedTransfers = new Set<ManagedDownloadStream>()
  const RESUMABLE_CHUNK_BYTES = 128 * 1024
  const CHUNK_TIMEOUT_MS = 15_000
  const RETRY_DELAYS_MS = [400, 1000, 2000]

  const clearManagedTimer = (state: ManagedDownloadStream) => {
    if (state.timer !== undefined) {
      clearTimeout(state.timer)
      state.timer = undefined
    }
  }

  const failManagedDownload = (state: ManagedDownloadStream, error: Error, abortWritable = true) => {
    if (state.settled) return
    state.settled = true
    clearManagedTimer(state)
    managedByStreamId.delete(state.currentStreamId)
    activeManagedTransfers.delete(state)
    state.chunks = []
    if (abortWritable && state.writable) {
      void state.writable.abort?.(error).catch(() => {
        void state.writable?.close().catch(() => {})
      })
    }
    state.reject(error)
  }

  const scheduleManagedRetryOrPause = (state: ManagedDownloadStream, reason: string) => {
    if (state.settled || state.cancelled || state.paused) return
    clearManagedTimer(state)
    managedByStreamId.delete(state.currentStreamId)

    if (state.retryCount < RETRY_DELAYS_MS.length) {
      const delay = RETRY_DELAYS_MS[state.retryCount]!
      state.retryCount++
      state.timer = setTimeout(() => {
        state.timer = undefined
        if (state.settled || state.cancelled || state.paused || disposed) return
        state.currentStreamId = ++nextManagedStreamId
        managedByStreamId.set(state.currentStreamId, state)
        state.requestCurrentStep()
      }, delay)
      return
    }

    // If partial bytes are already downloaded, auto-pause so the user can resume from the exact offset.
    if (state.bytesReceived > 0 && state.expectedSize !== undefined && state.onAutoPaused) {
      state.paused = true
      state.retryCount = 0
      state.onAutoPaused(reason, state.bytesReceived, state.expectedSize)
      return
    }

    failManagedDownload(state, new Error(reason))
  }

  const handleManagedContentsResponse = (resp: { streamId: number; isError: boolean; data: Uint8Array }): boolean => {
    const state = managedByStreamId.get(resp.streamId)
    if (!state) return false
    if (state.settled || state.cancelled) {
      managedByStreamId.delete(resp.streamId)
      return true
    }
    clearManagedTimer(state)
    if (resp.isError) {
      scheduleManagedRetryOrPause(state, 'Remote failed to provide file contents')
      return true
    }

    state.retryCount = 0
    const maxAllowed = state.writable ? MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES : MAX_CLIPBOARD_FILE_BYTES

    if (state.expectedSize === undefined) {
      if (!resp.data || resp.data.byteLength < 8) {
        failManagedDownload(state, new Error('Invalid SIZE response from remote clipboard'))
        return true
      }
      const view = new DataView(resp.data.buffer, resp.data.byteOffset, resp.data.byteLength)
      const declaredSize = Number(view.getBigUint64(0, true))
      if (!Number.isFinite(declaredSize) || declaredSize < 0 || declaredSize > maxAllowed) {
        failManagedDownload(state, new Error('File size exceeds maximum download limit'))
        return true
      }
      state.expectedSize = declaredSize
      if (declaredSize === 0) {
        state.settled = true
        managedByStreamId.delete(state.currentStreamId)
        activeManagedTransfers.delete(state)
        if (state.writable) {
          void state.writeChain.then(() => state.writable!.close()).then(() => state.resolve(null)).catch(err => {
            state.reject(err instanceof Error ? err : new Error(String(err)))
          })
        } else {
          state.resolve(new Blob([]))
        }
        return true
      }
      if (!state.paused) {
        state.requestCurrentStep()
      }
      return true
    }

    const remaining = state.expectedSize - state.bytesReceived
    if (resp.data.byteLength === 0 && remaining > 0) {
      scheduleManagedRetryOrPause(state, 'Remote returned empty file chunk before EOF')
      return true
    }
    const slice = resp.data.byteLength > remaining ? resp.data.subarray(0, remaining) : resp.data
    const copy = new Uint8Array(slice.byteLength)
    copy.set(slice)

    if (state.writable) {
      state.writeChain = state.writeChain.then(() => state.writable!.write(copy))
    } else {
      state.chunks.push(copy)
    }
    state.bytesReceived += copy.byteLength

    clipboardCallbacks.onDownloadProgress?.({
      transferId: state.transferId,
      fileIndex: state.fileIndex,
      fileName: state.fileInfo.name,
      bytesTransferred: state.bytesReceived,
      totalBytes: state.expectedSize,
      percentage: state.expectedSize === 0 ? 100 : Math.min(100, (state.bytesReceived / state.expectedSize) * 100),
    })

    if (state.bytesReceived >= state.expectedSize) {
      state.settled = true
      managedByStreamId.delete(state.currentStreamId)
      activeManagedTransfers.delete(state)
      if (state.writable) {
        void state.writeChain
          .then(() => state.writable!.close())
          .then(() => state.resolve(null))
          .catch(err => state.reject(err instanceof Error ? err : new Error(String(err))))
      } else {
        const blob = new Blob(state.chunks as BlobPart[])
        state.chunks = []
        state.resolve(blob)
      }
      return true
    }

    if (!state.paused && !state.cancelled) {
      state.requestCurrentStep()
    }
    return true
  }

  const handleManagedLocksExpired = (expiredIds: number[]) => {
    if (!expiredIds?.length) return
    const expiredSet = new Set(expiredIds)
    for (const state of Array.from(activeManagedTransfers)) {
      if (state.clipDataId !== undefined && expiredSet.has(state.clipDataId)) {
        failManagedDownload(state, new Error('Clipboard lock expired'))
      }
    }
  }
  const clipboardLimit = MAX_CLIPBOARD_TEXT_LENGTH
  // Keep the published component's keyboard/mouse handling while exposing text-only
  // clipboard access independent of navigator.clipboard permission/HTTPS support.
  class ClipboardSessionBuilder extends backend.Backend.SessionBuilder {
    private clipboardCallback?: Parameters<Session['onClipboardPaste']>[0] extends infer D ? (data: D) => void : never
    override remoteClipboardChangedCallback(callback: (data: any) => void) {
      this.clipboardCallback = callback
      return this
    }
    override canvasResizedCallback(callback: () => void) {
      super.canvasResizedCallback(() => {
        if (disposed || signal.aborted) return
        callback()
        fit()
        const size = session?.desktopSize()
        if (size) onDesktopResize({ width: size.width, height: size.height })
      })
      return this
    }
    override async connect() {
      if (clipboardAllowed) super.remoteClipboardChangedCallback(data => {
        let sawText = false
        let sawAny = false
        for (const item of data.items()) {
          sawAny = true
          if (item.mimeType() === 'text/plain') {
            const value = item.value()
            if (typeof value === 'string') {
              sawText = true
              onRemoteText(value.slice(0, clipboardLimit))
            }
          }
        }
        if (sawAny && !sawText) {
          clipboardCallbacks.onRemoteNonText?.()
        }
        this.clipboardCallback?.(data)
      })
      const connected = await super.connect()
      session = connected
      if (signal.aborted) connected.shutdown()
      return connected
    }
  }
  const element = document.createElement('iron-remote-desktop') as HTMLElement & { module: unknown; scale: string; verbose: boolean }
  element.module = { ...backend.Backend, SessionBuilder: ClipboardSessionBuilder }
  element.scale = 'fit'
  element.verbose = false
  element.style.cssText = 'display:block;width:100%;height:100%;min-height:0;overflow:hidden;'
  const canvas = () => element.shadowRoot?.querySelector('canvas') || null
  const fit = () => {
    const target = canvas()
    if (disposed || !target || !target.width || !target.height || !container.clientWidth || !container.clientHeight) return
    const scale = Math.min(container.clientWidth / target.width, container.clientHeight / target.height)
    element.style.setProperty('--opshub-desktop-width', `${target.width * scale}px`)
    element.style.setProperty('--opshub-desktop-height', `${target.height * scale}px`)
  }
  let ui: UserInteraction | undefined
  const dispose = () => {
    disposed = true
    for (const state of Array.from(activeManagedTransfers)) {
      failManagedDownload(state, new DOMException('Connection closed', 'AbortError'))
    }
    fileTransferProvider?.dispose()
    fileTransferProvider = undefined
    // Disable the SDK's delayed fit callback before removing its DOM, including
    // a handshake failure that never started session.run().
    ui?.setVisibility(false)
    try { ui?.shutdown() } catch { /* A failed handshake may have no live session. */ }
    element.remove()
  }
  const ready = new Promise<UserInteraction>((resolve, reject) => {
    const finish = () => { clearTimeout(timeout); element.removeEventListener('ready', onReady); signal.removeEventListener('abort', onAbort) }
    const onReady = (event: Event) => {
      ui = (event as CustomEvent<{ irgUserInteraction: UserInteraction }>).detail.irgUserInteraction
      finish()
      resolve(ui)
    }
    const onAbort = () => { finish(); dispose(); reject(new DOMException('Connection cancelled', 'AbortError')) }
    const timeout = setTimeout(() => { finish(); dispose(); reject(new Error('远程桌面组件加载超时')) }, 30_000)
    element.addEventListener('ready', onReady)
    signal.addEventListener('abort', onAbort, { once: true })
  })
  container.appendChild(element)
  ui = await ready
  // The upstream fit code uses window bounds and writes requested dimensions
  // before Windows acknowledges them. Own only layout, leaving its input and
  // canvas rendering intact. CSS variables always come from the actual canvas.
  const layout = document.createElement('style')
  layout.textContent = `
    :host > div { width: 100%; height: 100%; min-width: 0; min-height: 0; }
    .screen-wrapper { width: 100% !important; height: 100% !important; overflow: hidden !important;
      display: flex !important; align-items: center; justify-content: center; }
    .screen-viewer { flex: none; width: var(--opshub-desktop-width) !important;
      height: var(--opshub-desktop-height) !important; min-width: 0 !important; min-height: 0 !important;
      max-width: none !important; max-height: none !important; }
    canvas { display: block; width: 100%; height: 100%; }
  `
  element.shadowRoot!.appendChild(layout)
  // Upstream mousedown calls preventDefault() without focusing the canvas, leaving keyboard/paste
  // inactive when clicking back onto the desktop while the pointer is already inside the canvas.
  element.addEventListener('mousedown', () => {
    if (!disposed) canvas()?.focus({ preventScroll: true })
  }, true)
  ui.setEnableClipboard(true)
  ui.setEnableAutoClipboard(false)
  // The SDK keeps its canvas hidden until explicitly shown, even when the
  // session is receiving frames and canvas recording is working.
  ui.setVisibility(true)
  ui.setScale(1)
  fit()
  const syncFileTransferProvider = () => {
    const shouldEnable =
      clipboardAllowed &&
      (fileDownloadAllowed || fileUploadAllowed) &&
      typeof backend.RdpFileTransferProvider === 'function' &&
      typeof ui?.enableFileTransfer === 'function'

    if (!shouldEnable) {
      fileTransferProvider?.dispose()
      fileTransferProvider = undefined
    } else if (!fileTransferProvider) {
      class EnhancedRdpFileTransferProvider extends backend.RdpFileTransferProvider {
        constructor() {
          super({ chunkSize: 128 * 1024 })
          const self = this as unknown as {
            handleFilesAvailable?: (files: RdpClipboardFileDescriptor[], clipDataId?: number) => void
            handleFileContentsResponse?: (resp: { streamId: number; isError: boolean; data: Uint8Array }) => void
            handleLocksExpired?: (ids: number[]) => void
          }
          const origFilesAvailable = self.handleFilesAvailable?.bind(this)
          if (origFilesAvailable) {
            self.handleFilesAvailable = (files, clipDataId) => {
              latestClipDataId = clipDataId
              origFilesAvailable(files, clipDataId)
            }
          }
          const origContentsResponse = self.handleFileContentsResponse?.bind(this)
          if (origContentsResponse) {
            self.handleFileContentsResponse = resp => {
              if (handleManagedContentsResponse(resp)) return
              origContentsResponse(resp)
            }
          }
          const origLocksExpired = self.handleLocksExpired?.bind(this)
          if (origLocksExpired) {
            self.handleLocksExpired = ids => {
              handleManagedLocksExpired(ids)
              origLocksExpired(ids)
            }
          }
        }
      }
      const provider = new EnhancedRdpFileTransferProvider()
      provider.on('files-available', files => {
        if (disposed || signal.aborted || !clipboardAllowed) return
        if (fileDownloadAllowed) {
          clipboardCallbacks.onRemoteFiles?.(files)
        } else {
          clipboardCallbacks.onRemoteNonText?.()
        }
      })
      provider.on('download-progress', progress => {
        if (!disposed && !signal.aborted) {
          clipboardCallbacks.onDownloadProgress?.(progress)
        }
      })
      provider.on('upload-progress', progress => {
        if (!disposed && !signal.aborted) {
          clipboardCallbacks.onUploadProgress?.(progress)
        }
      })
      provider.on('error', err => {
        if (!disposed && !signal.aborted && err.direction === 'upload') {
          clipboardCallbacks.onUploadError?.(err.message, err.fileName)
        }
      })
      ui!.enableFileTransfer(provider as unknown as FileTransferProvider)
      fileTransferProvider = provider
    }
    ui!.setEnableClipboard(clipboardAllowed)
  }

  return {
    ui,
    element,
    canvas,
    fit,
    // Bypass ui.resize(): its dynamicResizeObservable stretches the viewer
    // immediately, even though the old framebuffer is still being rendered.
    resize(size) { session?.resize(size.width, size.height) },
    displayControl: () => backend.displayControl(true),
    performanceFlags: flags => backend.performanceFlags(flags),
    setClipboardEnabled(enabled: boolean) {
      clipboardAllowed = enabled
      syncFileTransferProvider()
    },
    setFileUploadEnabled(enabled: boolean) {
      fileUploadAllowed = enabled
      syncFileTransferProvider()
    },
    setFileDownloadEnabled(enabled: boolean) {
      fileDownloadAllowed = enabled
      syncFileTransferProvider()
    },
    async sendText(text: string) {
      if (!clipboardAllowed) throw new Error('当前会话未启用剪贴板')
      if (!session) throw new Error('远程桌面尚未连接')
      if (text.length > clipboardLimit) throw new Error('剪贴板文本超过 1 MiB 限制')
      const data = new backend.Backend.ClipboardData()
      data.addText('text/plain', text)
      await session.onClipboardPaste(data)
    },
    async sendImagePng(pngBytes: Uint8Array) {
      if (!clipboardAllowed) throw new Error('当前会话未启用剪贴板')
      if (!session) throw new Error('远程桌面尚未连接')
      if (pngBytes.byteLength > MAX_CLIPBOARD_IMAGE_BYTES) throw new Error('剪贴板图片超过 32 MiB 位图限制')
      const data = new backend.Backend.ClipboardData()
      data.addBinary('image/png', pngBytes)
      await session.onClipboardPaste(data)
    },
    uploadClipboardFiles(files: File[] | DroppedClipboardEntry[]) {
      if (!clipboardAllowed || !fileUploadAllowed || !fileTransferProvider) {
        throw new Error('当前会话未启用剪贴板文件上传')
      }
      if (!files.length) {
        throw new Error('没有可上传的文件')
      }
      for (const item of files) {
        const isDir = 'isDirectory' in item && item.isDirectory === true
        if (!isDir && item.size > MAX_CLIPBOARD_UPLOAD_FILE_BYTES) {
          throw new Error('File size exceeds maximum upload limit')
        }
      }
      const internal = fileTransferProvider as unknown as {
        uploadState?: {
          bytesServed?: Map<number, number>
          activeReaders?: Map<number, FileReader>
          readerTimeouts?: Map<number, ReturnType<typeof setTimeout>>
          resolve?: () => void
        }
      }
      if (internal.uploadState) {
        const activeReadersCount = internal.uploadState.activeReaders?.size ?? 0
        const anyBytesServed = Array.from(internal.uploadState.bytesServed?.values() ?? []).some(bytes => bytes > 0)
        if (activeReadersCount > 0 || anyBytesServed) {
          throw new Error('Upload already in progress')
        }
        for (const timer of internal.uploadState.readerTimeouts?.values() ?? []) {
          clearTimeout(timer)
        }
        internal.uploadState.readerTimeouts?.clear()
        internal.uploadState.resolve?.()
        internal.uploadState = undefined
      }
      return fileTransferProvider.uploadFiles(files as File[])
    },
    downloadClipboardFile(file: RdpClipboardFileDescriptor, fileIndex: number) {
      if (!clipboardAllowed || !fileDownloadAllowed || !fileTransferProvider) {
        throw new Error('当前会话未启用剪贴板文件下载')
      }
      if (file.size > MAX_CLIPBOARD_FILE_BYTES) {
        throw new Error('File size exceeds maximum download limit')
      }
      return fileTransferProvider.downloadFile(file, fileIndex)
    },
    startClipboardFileDownload(
      file: RdpClipboardFileDescriptor,
      fileIndex: number,
      options?: CliprdrDownloadOptions,
    ): CliprdrDownloadController {
      if (!clipboardAllowed || !fileDownloadAllowed || !fileTransferProvider) {
        throw new Error('当前会话未启用剪贴板文件下载')
      }
      const maxAllowed = options?.writable ? MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES : MAX_CLIPBOARD_FILE_BYTES
      if (file.size > maxAllowed) {
        throw new Error('File size exceeds maximum download limit')
      }

      // Fallback when running against lightweight E2E mock providers without extension hooks.
      const supportsManagedExtensions =
        Boolean(session) &&
        typeof backend.requestFileContents === 'function' &&
        typeof (fileTransferProvider as unknown as { handleFileContentsResponse?: unknown }).handleFileContentsResponse === 'function'

      if (!supportsManagedExtensions) {
        const { transferId, completion } = fileTransferProvider.downloadFile(file, fileIndex)
        const wrappedCompletion = completion.then(async blob => {
          if (options?.writable) {
            const bytes = new Uint8Array(await blob.arrayBuffer())
            await options.writable.write(bytes)
            await options.writable.close()
            return null
          }
          return blob
        })
        return {
          transferId,
          completion: wrappedCompletion,
          streamedToDisk: Boolean(options?.writable),
          pause() {},
          resume() {},
          cancel() {},
          isPaused: () => false,
          getBytesReceived: () => file.size,
        }
      }

      const transferId = nextManagedTransferId++
      const initialStreamId = ++nextManagedStreamId
      let resolveCompletion!: (result: Blob | null) => void
      let rejectCompletion!: (error: Error) => void
      const completion = new Promise<Blob | null>((resolve, reject) => {
        resolveCompletion = resolve
        rejectCompletion = reject
      })

      const state: ManagedDownloadStream = {
        transferId,
        fileInfo: file,
        fileIndex,
        clipDataId: latestClipDataId,
        currentStreamId: initialStreamId,
        bytesReceived: 0,
        chunks: [],
        writable: options?.writable,
        writeChain: Promise.resolve(),
        paused: false,
        cancelled: false,
        settled: false,
        retryCount: 0,
        onAutoPaused: options?.onAutoPaused,
        resolve: resolveCompletion,
        reject: rejectCompletion,
        requestCurrentStep: () => {
          if (state.settled || state.cancelled || state.paused || disposed || !session) return
          clearManagedTimer(state)
          const isSizeStep = state.expectedSize === undefined
          const flags = isSizeStep ? backend.FileContentsFlags.SIZE : backend.FileContentsFlags.RANGE
          const position = isSizeStep ? 0 : state.bytesReceived
          const size = isSizeStep ? 8 : Math.min(RESUMABLE_CHUNK_BYTES, Math.max(1, state.expectedSize! - state.bytesReceived))
          state.timer = setTimeout(() => {
            state.timer = undefined
            scheduleManagedRetryOrPause(state, '请求远端文件分片超时')
          }, CHUNK_TIMEOUT_MS)
          try {
            const ext = backend.requestFileContents({
              stream_id: state.currentStreamId,
              file_index: state.fileIndex,
              flags,
              position,
              size,
              ...(state.clipDataId !== undefined ? { clip_data_id: state.clipDataId } : {}),
            })
            session.invokeExtension(ext)
          } catch (err) {
            scheduleManagedRetryOrPause(state, err instanceof Error ? err.message : 'Failed to request file chunk')
          }
        },
      }

      managedByStreamId.set(initialStreamId, state)
      activeManagedTransfers.add(state)
      state.requestCurrentStep()

      return {
        transferId,
        completion,
        streamedToDisk: Boolean(options?.writable),
        pause() {
          if (state.settled || state.cancelled || state.paused) return
          state.paused = true
          clearManagedTimer(state)
          managedByStreamId.delete(state.currentStreamId)
        },
        resume() {
          if (state.settled || state.cancelled || !state.paused) return
          state.paused = false
          state.retryCount = 0
          state.currentStreamId = ++nextManagedStreamId
          managedByStreamId.set(state.currentStreamId, state)
          state.requestCurrentStep()
        },
        cancel() {
          if (state.settled || state.cancelled) return
          state.cancelled = true
          failManagedDownload(state, new DOMException('Download cancelled', 'AbortError'), true)
        },
        isPaused: () => state.paused,
        getBytesReceived: () => state.bytesReceived,
      }
    },
    sendShortcut(preset: DesktopShortcutPreset) {
      if (disposed || !session) return
      switch (preset) {
        case 'ctrl_alt_del':
          ui!.ctrlAltDel()
          return
        case 'win':
          ui!.metaKey()
          return
        case 'ctrl_shift_esc': {
          const tx = new backend.Backend.InputTransaction()
          tx.addEvent(backend.Backend.DeviceEvent.keyPressed(0x001d))
          tx.addEvent(backend.Backend.DeviceEvent.keyPressed(0x002a))
          tx.addEvent(backend.Backend.DeviceEvent.keyPressed(0x0001))
          tx.addEvent(backend.Backend.DeviceEvent.keyReleased(0x0001))
          tx.addEvent(backend.Backend.DeviceEvent.keyReleased(0x002a))
          tx.addEvent(backend.Backend.DeviceEvent.keyReleased(0x001d))
          session.applyInputs(tx as unknown as InputTransaction)
          return
        }
        case 'win_r':
        case 'win_e':
        case 'win_d': {
          const keyScancode = preset === 'win_r' ? 0x0013 : preset === 'win_e' ? 0x0012 : 0x0020
          const tx = new backend.Backend.InputTransaction()
          tx.addEvent(backend.Backend.DeviceEvent.keyPressed(0xe05b))
          tx.addEvent(backend.Backend.DeviceEvent.keyPressed(keyScancode))
          tx.addEvent(backend.Backend.DeviceEvent.keyReleased(keyScancode))
          tx.addEvent(backend.Backend.DeviceEvent.keyReleased(0xe05b))
          session.applyInputs(tx as unknown as InputTransaction)
          return
        }
      }
    },
    triggerPasteKeystroke(options?: IronRdpPasteKeystrokeOptions) {
      if (disposed || !session) return
      if (options?.releaseMetaFirst) {
        session.releaseAllInputs()
        ui!.ctrlV()
        return
      }
      if (options?.leftCtrlHeld || options?.rightCtrlHeld) {
        const ctrlScancode = options.leftCtrlHeld ? 0x001d : 0xe01d
        const tx = new backend.Backend.InputTransaction()
        tx.addEvent(backend.Backend.DeviceEvent.keyPressed(ctrlScancode))
        tx.addEvent(backend.Backend.DeviceEvent.keyPressed(0x002f))
        tx.addEvent(backend.Backend.DeviceEvent.keyReleased(0x002f))
        session.applyInputs(tx as unknown as InputTransaction)
        return
      }
      ui!.ctrlV()
    },
    dispose,
  }
}
