import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createDesktopRecorder } from './desktopRecorder'

class FakeRecorder extends EventTarget {
  static latest: FakeRecorder
  static isTypeSupported = () => true
  state = 'inactive'
  finalBlob?: Blob
  options?: MediaRecorderOptions
  constructor(_stream: MediaStream, options: MediaRecorderOptions) { super(); this.options = options; FakeRecorder.latest = this }
  start() { this.state = 'recording' }
  data(text: string) { this.dispatchEvent(Object.assign(new Event('dataavailable'), { data: new Blob([text]) })) }
  stop() {
    this.state = 'inactive'
    if (this.finalBlob) this.dispatchEvent(Object.assign(new Event('dataavailable'), { data: this.finalBlob }))
    this.dispatchEvent(new Event('stop'))
  }
}
const track = { stop: vi.fn(), addEventListener: vi.fn() }
const captureStream = vi.fn(() => ({ getTracks: () => [track], getVideoTracks: () => [track] }))
const canvas = { captureStream } as unknown as HTMLCanvasElement
const settle = async () => { for (let i = 0; i < 15; i++) await Promise.resolve() }
beforeEach(() => { vi.stubGlobal('MediaRecorder', FakeRecorder); vi.clearAllMocks() })
afterEach(() => vi.unstubAllGlobals())

describe('desktop browser recording transport', () => {
  it.each([[4, 800_000], [8, 2_000_000]])('applies the negotiated recording frame rate and target bitrate (%d, %d)', async (frameRate, videoBitsPerSecond) => {
    const recorder = createDesktopRecorder(canvas, { upload: vi.fn(), complete: vi.fn() }, { state: vi.fn(), failure: vi.fn() }, { frameRate, videoBitsPerSecond })
    expect(captureStream).toHaveBeenCalledWith(frameRate)
    expect(FakeRecorder.latest.options?.videoBitsPerSecond).toBe(videoBitsPerSecond)
    await recorder.stop()
  })
  it('serializes chunks, splits large blobs and waits for final data before marking complete', async () => {
    let release!: () => void
    const first = new Promise<void>(resolve => { release = resolve })
    const upload = vi.fn(async (seq: number, _blob: Blob) => { if (seq === 0) await first })
    const complete = vi.fn().mockResolvedValue({})
    const recorder = createDesktopRecorder(canvas, { upload, complete }, { state: vi.fn(), failure: vi.fn() }, { maxChunkBytes: 3 })
    FakeRecorder.latest.data('abcde')
    FakeRecorder.latest.finalBlob = new Blob(['xy'])
    const stopped = recorder.stop()
    await settle()
    expect(upload).toHaveBeenCalledTimes(1)
    expect(complete).not.toHaveBeenCalled()
    expect(recorder.diagnostics()).toMatchObject({ recordingUploads: 0, recordingPendingBytes: 7, recordingQueuedChunks: 3, maxRecordingQueuedChunks: 3 })
    release()
    await stopped
    expect(upload.mock.calls.map(([seq, blob]) => [seq, blob.size])).toEqual([[0, 3], [1, 2], [2, 2]])
    expect(complete).toHaveBeenCalledWith({ chunks: 3, bytes: 7, complete: true })
    expect(recorder.diagnostics()).toMatchObject({ recordingUploads: 3, recordingPendingBytes: 0, recordingQueuedChunks: 0, maxRecordingQueuedChunks: 3, maxRecordingUploadMs: expect.any(Number) })
    expect(track.stop).toHaveBeenCalled()
  })

  it('marks only confirmed chunks on upload failure and signals connection termination', async () => {
    const upload = vi.fn().mockResolvedValueOnce({}).mockRejectedValueOnce(new Error('network lost'))
    const complete = vi.fn().mockResolvedValue({})
    const failure = vi.fn()
    const recorder = createDesktopRecorder(canvas, { upload, complete }, { state: vi.fn(), failure }, { maxChunkBytes: 3 })
    FakeRecorder.latest.data('abcdefghi')
    await settle()
    await recorder.stop()
    expect(upload).toHaveBeenCalledTimes(2)
    expect(failure).toHaveBeenCalledOnce()
    expect(complete).toHaveBeenCalledWith({ chunks: 1, bytes: 3, complete: false })
  })

  it.each([
    [{ maxBytes: 3 }, '容量限制'], [{ maxPendingBytes: 3 }, '上传速度不足'],
  ])('stops when recording exceeds its limits %o', async (limits, reason) => {
    const failure = vi.fn(), complete = vi.fn().mockResolvedValue({}), upload = vi.fn()
    const recorder = createDesktopRecorder(canvas, { upload, complete }, { state: vi.fn(), failure }, limits)
    FakeRecorder.latest.data('large')
    await recorder.stop()
    expect(failure).toHaveBeenCalledWith(expect.stringContaining(reason))
    expect(upload).not.toHaveBeenCalled()
    expect(complete).toHaveBeenCalledWith({ chunks: 0, bytes: 0, complete: false })
  })

  it('reports an unconfirmed final receipt and never displays complete', async () => {
    const state = vi.fn(), failure = vi.fn()
    const recorder = createDesktopRecorder(canvas, { upload: vi.fn().mockResolvedValue({}), complete: vi.fn().mockRejectedValue(new Error('lost response')) }, { state, failure })
    FakeRecorder.latest.data('video')
    await recorder.stop()
    expect(state).not.toHaveBeenCalledWith('complete')
    expect(state).toHaveBeenLastCalledWith('failed')
    expect(failure).toHaveBeenCalledWith(expect.stringContaining('无法确认'))
  })

  it('flushes on route disposal but marks the recording incomplete and finalizes only once', async () => {
    const complete = vi.fn().mockResolvedValue({})
    const recorder = createDesktopRecorder(canvas, { upload: vi.fn().mockResolvedValue({}), complete }, { state: vi.fn(), failure: vi.fn() })
    FakeRecorder.latest.data('video')
    await Promise.all([recorder.stop(false), recorder.stop(true)])
    expect(complete).toHaveBeenCalledOnce()
    expect(complete).toHaveBeenCalledWith({ chunks: 1, bytes: 5, complete: false })
  })

  it('paces quiet capture tracks and dispatches single-request atomic keepalive finalization synchronously on pagehide', async () => {
    vi.useFakeTimers()
    const requestFrame = vi.fn()
    const requestData = vi.fn()
    const pacedTrack = { stop: vi.fn(), addEventListener: vi.fn(), requestFrame }
    const pacedCanvas = {
      captureStream: vi.fn(() => ({ getTracks: () => [pacedTrack], getVideoTracks: () => [pacedTrack] })),
    } as unknown as HTMLCanvasElement
    let releaseFinalUpload!: () => void
    const upload = vi.fn(() => new Promise<void>(resolve => { releaseFinalUpload = resolve }))
    const complete = vi.fn().mockResolvedValue({})
    const recorder = createDesktopRecorder(pacedCanvas, { upload, complete }, { state: vi.fn(), failure: vi.fn() }, { timesliceMs: 1000 })
    ;(FakeRecorder.latest as unknown as { requestData: () => void }).requestData = requestData

    await vi.advanceTimersByTimeAsync(2100)
    expect(requestFrame).toHaveBeenCalledTimes(2)
    expect(requestData).toHaveBeenCalledTimes(1)

    FakeRecorder.latest.finalBlob = new Blob(['tail'])
    const stopping = recorder.stop(true, { keepalive: true })
    // Must be dispatched synchronously before any microtask/network await so Chrome keepalive survives tab teardown!
    expect(upload).toHaveBeenCalledTimes(1)
    expect(upload).toHaveBeenCalledWith(0, expect.any(Blob), { keepalive: true, final: true, complete: true })
    releaseFinalUpload()
    await stopping
    expect(complete).not.toHaveBeenCalled()
  })

  it('dispatches synchronous keepalive complete when stop produces no trailing bytes during pagehide', async () => {
    const upload = vi.fn().mockResolvedValue({})
    let releaseComplete!: () => void
    const complete = vi.fn(() => new Promise<void>(resolve => { releaseComplete = resolve }))
    const recorder = createDesktopRecorder(canvas, { upload, complete }, { state: vi.fn(), failure: vi.fn() })
    FakeRecorder.latest.data('chunk0')
    await settle()
    expect(upload).toHaveBeenCalledTimes(1)

    const stopping = recorder.stop(true, { keepalive: true })
    expect(complete).toHaveBeenCalledTimes(1)
    expect(complete).toHaveBeenCalledWith({ chunks: 1, bytes: 6, complete: true }, { keepalive: true })
    releaseComplete()
    await stopping
  })
})
