import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  buildDesktopUploadForm,
  createDesktopTransferId,
  reconcileDesktopTransfer,
  resolveResumableTransferId,
  startDesktopFileUpload,
  startDesktopRangeDownload,
  type DesktopUploadOptions,
} from './desktopFiles'
import { sha256HexSync } from '@/components/desktop/desktopTransferControl'

const api = vi.hoisted(() => ({ get: vi.fn(), delete: vi.fn() }))
vi.mock('@/utils/request', () => ({ default: api }))

class UploadRequest extends EventTarget {
  static instances: UploadRequest[] = []
  upload = new EventTarget()
  status = 200
  responseText = ''
  timeout = 0
  method = ''
  body?: any
  url = ''
  headers: Record<string, string> = {}
  constructor() { super(); UploadRequest.instances.push(this) }
  open(method: string, url: string) { this.method = method; this.url = url }
  setRequestHeader(key: string, value: string) { this.headers[key] = value }
  send(body: any) { this.body = body }
  abort() { this.dispatchEvent(new Event('abort')) }
  respond(data: unknown, code = 0) {
    this.responseText = JSON.stringify({ code, data })
    this.dispatchEvent(new Event('load'))
  }
}

const options = (): DesktopUploadOptions => ({
  sessionId: 42,
  transferId: '8a103cac-ac01-431d-a1f5-651593233860',
  file: new File(['payload'], '发布包.zip'),
  path: 'D:\\Deploy',
  conflictPolicy: 'rename',
  onProgress: vi.fn(),
  onCommitting: vi.fn(),
})
const current = () => UploadRequest.instances[UploadRequest.instances.length - 1]!

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('XMLHttpRequest', UploadRequest)
  UploadRequest.instances = []
})

describe('desktop Agent file transport', () => {
  it('generates UUIDs when randomUUID is unavailable on an HTTP deployment', () => {
    vi.stubGlobal('crypto', { getRandomValues: (bytes: Uint8Array) => bytes.fill(7) })
    expect(createDesktopTransferId()).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  })

  it('puts authorization metadata before file bytes and preserves the original filename', () => {
    const upload = options()
    const form = buildDesktopUploadForm(upload)
    expect([...form.keys()]).toEqual(['path', 'conflictPolicy', 'transferId', 'size', 'file'])
    expect(form.get('path')).toBe('D:\\Deploy')
    expect(form.get('size')).toBe('7')
    expect((form.get('file') as File).name).toBe('发布包.zip')
  })

  it('waits for the Windows receipt after browser upload and uses the actual committed path', async () => {
    const upload = options()
    const handle = startDesktopFileUpload(upload)
    const resolved = vi.fn()
    void handle.done.then(resolved)
    current().upload.dispatchEvent(new Event('load'))
    await Promise.resolve()
    expect(upload.onCommitting).toHaveBeenCalledOnce()
    expect(resolved).not.toHaveBeenCalled()
    const receipt = { transferId: upload.transferId, status: 'uploaded', filename: '发布包 (1).zip', remotePath: 'D:\\Deploy\\发布包 (1).zip' }
    current().respond(receipt)
    expect(await handle.done).toEqual(receipt)
    expect(current().url).toBe('/api/v1/desktop-sessions/42/files/upload')
  })

  it('queries the receipt after a lost response instead of retrying the upload', async () => {
    const upload = options()
    const receipt = { transferId: upload.transferId, status: 'uploaded', remotePath: 'D:\\Deploy\\发布包.zip' }
    api.get.mockResolvedValueOnce(receipt)
    const handle = startDesktopFileUpload(upload)
    current().dispatchEvent(new Event('error'))
    expect(await handle.done).toEqual(receipt)
    expect(api.get).toHaveBeenCalledWith(`/api/v1/desktop-sessions/42/files/transfers/${upload.transferId}`, expect.anything())
    expect(UploadRequest.instances).toHaveLength(1)
  })

  it('does not report success from a response without a matching receipt', async () => {
    api.get.mockRejectedValueOnce(new Error('offline'))
    const handle = startDesktopFileUpload(options())
    current().respond({ status: 'uploaded', transferId: 'another-transfer' })
    expect((await handle.done).status).toBe('unknown')
  })

  it('reports an already committed file when cancellation races a successful write', async () => {
    const upload = options()
    const receipt = { transferId: upload.transferId, status: 'uploaded', filename: '发布包.zip' }
    api.delete.mockResolvedValueOnce(receipt)
    const handle = startDesktopFileUpload(upload)
    expect(await handle.cancel()).toEqual(receipt)
    expect(await handle.done).toEqual(receipt)
    expect(api.delete).toHaveBeenCalledWith(`/api/v1/desktop-sessions/42/files/transfers/${upload.transferId}`, expect.anything())
  })

  it('keeps an unconfirmed cancellation unknown rather than claiming it was cancelled', async () => {
    api.delete.mockRejectedValueOnce(new Error('offline'))
    api.get.mockRejectedValueOnce(new Error('offline'))
    const handle = startDesktopFileUpload(options())
    expect((await handle.cancel()).status).toBe('unknown')
    expect((await handle.done).status).toBe('unknown')
  })

  it('accepts cancellation only from a matching server receipt', async () => {
    const upload = options()
    api.delete.mockResolvedValueOnce({ transferId: upload.transferId, status: 'cancelled' })
    const handle = startDesktopFileUpload(upload)
    expect((await handle.cancel()).status).toBe('cancelled')
  })

  it('shows a permission rejection from an HTTP 200 business error as failed', async () => {
    const handle = startDesktopFileUpload(options())
    current().responseText = JSON.stringify({ code: 403, message: '没有文件权限' })
    current().dispatchEvent(new Event('load'))
    expect(await handle.done).toMatchObject({ status: 'failed', error: '没有文件权限' })
    expect(api.get).not.toHaveBeenCalled()
  })

  it('does not turn an in-progress receipt into a final success or cancellation', async () => {
    const upload = options()
    api.get.mockResolvedValueOnce({ transferId: upload.transferId, status: 'committing' })
    expect((await reconcileDesktopTransfer(upload.sessionId, upload.transferId)).status).toBe('unknown')
  })

  it('resumes v3 chunked uploads from server offset, validates chunk SHA-256, and clears localStorage on commit', async () => {
    localStorage.clear()
    const payloadBytes = new TextEncoder().encode('0123456789ABCDEF')
    const file = new File([payloadBytes], 'win2016-patch.msu', { lastModified: 1700000000000 })
    const resolved = resolveResumableTransferId(99, 'D:\\Deploy', file, 'rename')
    expect(resolved.isExisting).toBe(false)
    expect(resolveResumableTransferId(99, 'D:\\Deploy', file, 'rename').transferId).toBe(resolved.transferId)

    const onProgress = vi.fn()
    const handle = startDesktopFileUpload({
      sessionId: 42,
      transferId: resolved.transferId,
      file,
      path: 'D:\\Deploy',
      conflictPolicy: 'rename',
      resumable: true,
      fingerprint: resolved.fingerprint,
      chunkBytes: 256 * 1024,
      onProgress,
      onCommitting: vi.fn(),
    })

    await Promise.resolve()
    // 1. PUT init returns existing server offset = 10
    expect(current().method).toBe('PUT')
    expect(current().url).toBe(`/api/v1/desktop-sessions/42/files/transfers/${resolved.transferId}`)
    current().respond({
      transferId: resolved.transferId,
      status: 'uploading',
      offset: 10,
      totalSize: 16,
      resumable: true,
    })

    // Wait for async Blob read + SHA-256 digest of remaining 6 bytes ("ABCDEF")
    await vi.waitFor(() => {
      expect(UploadRequest.instances).toHaveLength(2)
    })
    const patchReq = current()
    expect(patchReq.method).toBe('PATCH')
    expect(patchReq.url).toBe(`/api/v1/desktop-sessions/42/files/transfers/${resolved.transferId}/chunks`)
    expect(patchReq.headers['X-Upload-Offset']).toBe('10')
    expect(patchReq.headers['X-Chunk-Sha256']).toBe(sha256HexSync(new TextEncoder().encode('ABCDEF')))

    patchReq.respond({
      transferId: resolved.transferId,
      status: 'uploaded',
      filename: 'win2016-patch.msu',
      remotePath: 'D:\\Deploy\\win2016-patch.msu',
      size: 16,
      offset: 16,
      totalSize: 16,
      resumable: true,
    })

    const finalReceipt = await handle.done
    expect(finalReceipt.status).toBe('uploaded')
    // Completed fingerprint is removed so next upload of same file gets a fresh ID
    expect(resolveResumableTransferId(99, 'D:\\Deploy', file, 'rename').isExisting).toBe(false)
  })

  it('resumes Range downloads with If-Range after pause and resume', async () => {
    const fetchCalls: Array<{ url: string; headers: Record<string, string> }> = []
    let firstStreamAbortSignal: AbortSignal | undefined

    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      const headers = (init?.headers || {}) as Record<string, string>
      fetchCalls.push({ url, headers })
      if (fetchCalls.length === 1) {
        firstStreamAbortSignal = init?.signal || undefined
        let sentFirst = false
        return {
          ok: true,
          status: 200,
          headers: new Headers({ 'Content-Length': '10', ETag: '"a-999"' }),
          body: {
            getReader: () => ({
              read: () => new Promise<{ done: boolean; value?: Uint8Array }>((resolve, reject) => {
                if (!sentFirst) {
                  sentFirst = true
                  resolve({ done: false, value: new TextEncoder().encode('01234') })
                  return
                }
                firstStreamAbortSignal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true })
              }),
            }),
          },
        }
      }
      return {
        ok: true,
        status: 206,
        headers: new Headers({ 'Content-Range': 'bytes 5-9/10', 'Content-Length': '5', ETag: '"a-999"' }),
        body: {
          getReader: () => {
            let done = false
            return {
              read: async () => {
                if (done) return { done: true }
                done = true
                return { done: false, value: new TextEncoder().encode('56789') }
              },
            }
          },
        },
      }
    }))

    const dl = startDesktopRangeDownload({
      sessionId: 42,
      path: 'D:\\ISO\\test.bin',
      expectedSize: 10,
    })

    await vi.waitFor(() => expect(fetchCalls).toHaveLength(1))
    await Promise.resolve()
    dl.pause()
    expect(dl.isPaused()).toBe(true)
    dl.resume()

    const blob = await dl.done
    expect(fetchCalls).toHaveLength(2)
    expect(fetchCalls[1]!.headers.Range).toBe('bytes=5-')
    expect(fetchCalls[1]!.headers['If-Range']).toBe('"a-999"')
    expect(new TextDecoder().decode(new Uint8Array(await blob.arrayBuffer()))).toBe('0123456789')
    vi.unstubAllGlobals()
  })
})
