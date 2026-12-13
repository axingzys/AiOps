export type RecordingState = 'starting' | 'recording' | 'saving' | 'complete' | 'incomplete' | 'failed'
export interface RecordingLimits {
  maxChunkBytes: number
  maxBytes: number
  maxPendingBytes: number
  timesliceMs: number
  frameRate: number
  videoBitsPerSecond: number
}
export interface RecordingTransportOptions {
  keepalive?: boolean
  final?: boolean
  complete?: boolean
}
export interface RecordingSink {
  upload(seq: number, chunk: Blob, options?: RecordingTransportOptions): Promise<unknown>
  complete(result: { chunks: number; bytes: number; complete: boolean }, options?: RecordingTransportOptions): Promise<unknown>
}
export interface RecordingCallbacks {
  state(state: RecordingState): void
  failure(message: string): void
}

export const defaultRecordingLimits: RecordingLimits = {
  maxChunkBytes: 8 * 1024 * 1024,
  maxBytes: 2 * 1024 * 1024 * 1024,
  maxPendingBytes: 64 * 1024 * 1024,
  timesliceMs: 2000,
  frameRate: 8,
  videoBitsPerSecond: 2_000_000,
}

/** Browser-generated WebM, uploaded in order. It is not an independent server recording. */
export function createDesktopRecorder(canvas: HTMLCanvasElement, sink: RecordingSink, callbacks: RecordingCallbacks, overrides: Partial<RecordingLimits> = {}) {
  const limits = { ...defaultRecordingLimits, ...overrides }
  for (const value of Object.values(limits)) {
    if (!Number.isSafeInteger(value) || value <= 0) throw new Error('录像限制配置无效')
  }
  if (typeof MediaRecorder === 'undefined' || typeof canvas.captureStream !== 'function') throw new Error('当前浏览器不支持桌面录像，请使用新版 Chrome 或 Edge')
  const mimeType = ['video/webm;codecs=vp8', 'video/webm'].find(value => MediaRecorder.isTypeSupported(value))
  if (!mimeType) throw new Error('当前浏览器不支持 WebM 录像，请使用新版 Chrome 或 Edge')
  const stream = canvas.captureStream(limits.frameRate)
  let recorder: MediaRecorder
  try { recorder = new MediaRecorder(stream, { mimeType, videoBitsPerSecond: limits.videoBitsPerSecond }) }
  catch (error) { stream.getTracks().forEach(track => track.stop()); throw error }
  let fatal = false
  let isStopping = false
  let stopComplete = true
  let finishing: Promise<void> | undefined
  let useKeepalive = false
  let atomicFinalDispatched = false
  let atomicFinalCompleted = false
  let syncCompletePromise: Promise<unknown> | undefined
  let tail = Promise.resolve()
  let receivedBytes = 0
  let pendingBytes = 0
  let pendingChunks = 0
  let maxPendingChunks = 0
  let maxUploadMs = 0
  let nextSequence = 0
  let uploadedChunks = 0
  let uploadedBytes = 0
  let lastDataAt = Date.now()
  let paceTimer: ReturnType<typeof setInterval> | undefined
  const clearPacing = () => {
    if (paceTimer !== undefined) {
      clearInterval(paceTimer)
      paceTimer = undefined
    }
  }
  let stopped!: () => void
  const stoppedPromise = new Promise<void>(resolve => { stopped = resolve })
  const fail = (message: string) => {
    if (fatal) return
    fatal = true
    clearPacing()
    callbacks.state('failed')
    if (recorder.state !== 'inactive') recorder.stop()
    callbacks.failure(message)
  }
  recorder.addEventListener('dataavailable', event => {
    const blob = event.data
    if (fatal || blob.size === 0) return
    lastDataAt = Date.now()
    if (receivedBytes + blob.size > limits.maxBytes) { fail('录像已达到容量限制，会话已停止'); return }
    if (pendingBytes + blob.size > limits.maxPendingBytes) { fail('录像上传速度不足，会话已停止以避免丢失录像'); return }
    receivedBytes += blob.size
    for (let offset = 0; offset < blob.size; offset += limits.maxChunkBytes) {
      const endOffset = Math.min(offset + limits.maxChunkBytes, blob.size)
      const isLastSlice = endOffset >= blob.size
      const chunk = blob.slice(offset, endOffset, mimeType)
      const seq = nextSequence++
      const canDispatchAtomicKeepaliveFinal =
        isStopping && useKeepalive && isLastSlice && pendingChunks === 0 && !atomicFinalDispatched && !fatal &&
        uploadedBytes + chunk.size === receivedBytes
      pendingBytes += chunk.size
      pendingChunks++
      maxPendingChunks = Math.max(maxPendingChunks, pendingChunks)

      if (canDispatchAtomicKeepaliveFinal) {
        atomicFinalDispatched = true
        const startedAt = performance.now()
        const finalCompleteFlag = stopComplete && !fatal
        let directUpload: Promise<unknown>
        try {
          directUpload = Promise.resolve(sink.upload(seq, chunk, {
            keepalive: true,
            final: true,
            complete: finalCompleteFlag,
          }))
        } catch (err) {
          directUpload = Promise.reject(err)
        }
        tail = directUpload.then(() => {
          maxUploadMs = Math.max(maxUploadMs, Math.round(performance.now() - startedAt))
          uploadedChunks++
          uploadedBytes += chunk.size
          atomicFinalCompleted = true
        }).catch(() => { fail('录像上传失败，会话已停止；已收到的片段会标记为不完整') })
          .finally(() => {
            pendingBytes -= chunk.size
            pendingChunks--
          })
        continue
      }

      tail = tail.then(async () => {
        if (fatal) return
        const startedAt = performance.now()
        if (useKeepalive) await sink.upload(seq, chunk, { keepalive: true })
        else await sink.upload(seq, chunk)
        maxUploadMs = Math.max(maxUploadMs, Math.round(performance.now() - startedAt))
        uploadedChunks++
        uploadedBytes += chunk.size
      }).catch(() => { fail('录像上传失败，会话已停止；已收到的片段会标记为不完整') })
        .finally(() => {
          pendingBytes -= chunk.size
          pendingChunks--
        })
    }
  })
  recorder.addEventListener('error', () => fail('浏览器录像中断，会话已停止'))
  recorder.addEventListener('stop', () => {
    clearPacing()
    stream.getTracks().forEach(track => track.stop())
    if (isStopping && useKeepalive && !atomicFinalDispatched && !syncCompletePromise && pendingChunks === 0) {
      const saved = stopComplete && !fatal && uploadedBytes > 0 && uploadedBytes === receivedBytes
      try {
        syncCompletePromise = Promise.resolve(sink.complete({ chunks: uploadedChunks, bytes: uploadedBytes, complete: saved }, { keepalive: true }))
      } catch (err) {
        syncCompletePromise = Promise.reject(err)
      }
    }
    stopped()
    if (!isStopping && !fatal) fail('浏览器录像意外停止，会话已停止')
  })
  stream.getVideoTracks().forEach(track => track.addEventListener('ended', () => {
    if (!isStopping) fail('桌面录像来源已中断，会话已停止')
  }))
  callbacks.state('starting')
  try {
    recorder.start(limits.timesliceMs)
    callbacks.state('recording')
    paceTimer = setInterval(() => {
      if (fatal || isStopping || recorder.state !== 'recording') return
      stream.getVideoTracks().forEach(track => {
        const capTrack = track as MediaStreamTrack & { requestFrame?: () => void }
        if (typeof capTrack.requestFrame === 'function') {
          try { capTrack.requestFrame() } catch { /* ignore */ }
        }
      })
      if (Date.now() - lastDataAt >= limits.timesliceMs * 2 && typeof recorder.requestData === 'function') {
        try { recorder.requestData() } catch { /* ignore */ }
      }
    }, limits.timesliceMs)
  }
  catch (error) { clearPacing(); stream.getTracks().forEach(track => track.stop()); throw error }

  return {
    diagnostics() {
      return {
        recordingUploads: uploadedChunks,
        maxRecordingUploadMs: uploadedChunks ? maxUploadMs : undefined,
        recordingQueuedChunks: pendingChunks,
        maxRecordingQueuedChunks: maxPendingChunks,
        recordingPendingBytes: pendingBytes,
      }
    },
    async stop(complete = true, options?: RecordingTransportOptions) {
      if (options?.keepalive) useKeepalive = true
      if (finishing) return finishing
      isStopping = true
      stopComplete = complete
      clearPacing()
      if (!fatal) callbacks.state('saving')
      // Call recorder.stop() synchronously so pagehide dispatches keepalive requests before JS context teardown.
      if (recorder.state !== 'inactive') recorder.stop()
      else stopped()
      finishing = (async () => {
        await stoppedPromise
        await tail
        try {
          const saved = stopComplete && !fatal && uploadedBytes > 0 && uploadedBytes === receivedBytes
          if (atomicFinalCompleted) {
            callbacks.state(saved ? 'complete' : 'incomplete')
            return
          }
          if (syncCompletePromise) {
            await syncCompletePromise
            callbacks.state(saved ? 'complete' : 'incomplete')
            return
          }
          const payload = { chunks: uploadedChunks, bytes: uploadedBytes, complete: saved }
          if (useKeepalive) await sink.complete(payload, { keepalive: true })
          else await sink.complete(payload)
          callbacks.state(saved ? 'complete' : 'incomplete')
        } catch {
          fail('无法确认录像保存结果，请稍后在会话记录中检查')
          callbacks.state('failed')
        }
      })()
      return finishing
    },
  }
}
