import { flushPromises, shallowMount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import IronRDPDesktop from './IronRDPDesktop.vue'
import type { DesktopConnectionMode } from './desktopDisplay'

const mocks = vi.hoisted(() => ({
  create: vi.fn(), connectAPI: vi.fn(), confirm: vi.fn(), createRecorder: vi.fn(), upload: vi.fn(), complete: vi.fn(), diagnostics: vi.fn(), clipboardAudit: vi.fn(),
}))
vi.mock('./ironRdpClient', () => ({ createIronRdpClient: mocks.create }))
vi.mock('./desktopRecorder', () => ({ createDesktopRecorder: mocks.createRecorder }))
vi.mock('@/api/desktopRdp', () => ({
  connectDesktopSession: mocks.connectAPI,
  confirmDesktopConnected: mocks.confirm,
  uploadDesktopRecordingChunk: mocks.upload,
  completeDesktopRecording: mocks.complete,
  submitDesktopDiagnostics: mocks.diagnostics,
  reportDesktopClipboardFileAudit: mocks.clipboardAudit,
}))
const builder: any = new Proxy({}, { get: (_, key) => key === 'build' ? () => ({}) : () => builder })
const client = {
  element: document.createElement('div'),
  ui: { configBuilder: () => builder, connect: vi.fn(), shutdown: vi.fn(), resize: vi.fn(), setScale: vi.fn(), ctrlAltDel: vi.fn() },
  canvas: () => document.createElement('canvas'),
  displayControl: () => ({}),
  performanceFlags: vi.fn(),
  setClipboardEnabled: vi.fn(),
  setFileUploadEnabled: vi.fn(),
  setFileDownloadEnabled: vi.fn(),
  sendText: vi.fn(),
  sendImagePng: vi.fn(),
  uploadClipboardFiles: vi.fn(),
  downloadClipboardFile: vi.fn(),
  startClipboardFileDownload: vi.fn(),
  sendShortcut: vi.fn(),
  triggerPasteKeystroke: vi.fn(),
  dispose: vi.fn(),
  fit: vi.fn(),
  resize: vi.fn(),
}
const stop = vi.fn()
let resized: () => void
const mount = (connectionMode: DesktopConnectionMode = 'high_quality', fixedResolution = false) => shallowMount(IronRDPDesktop, {
  props: { sessionId: 42, connectionMode, fixedResolution },
  global: { stubs: { ElAlert: true, ElDialog: true, ElInput: true, ElButton: true } },
})
beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('ResizeObserver', class { constructor(callback: () => void) { resized = callback } observe() {} disconnect() {} })
  mocks.create.mockResolvedValue(client)
  mocks.connectAPI.mockResolvedValue({ gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture', username: 'proxy-user', password: 'proxy-password', destination: 'windows:3389', authToken: 'session-jwt', recording: { enabled: true } })
  mocks.confirm.mockResolvedValue({})
  mocks.diagnostics.mockResolvedValue({})
  mocks.clipboardAudit.mockResolvedValue({})
  client.ui.connect.mockResolvedValue({ initialDesktopSize: { width: 1280, height: 720 }, run: () => new Promise(() => {}) })
  stop.mockResolvedValue(undefined)
  mocks.createRecorder.mockImplementation((_canvas, _sink, callbacks) => {
    callbacks.state('recording')
    return { stop, diagnostics: () => ({ recordingUploads: 2, recordingQueuedChunks: 0 }) }
  })
})
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

describe('IronRDP desktop lifecycle', () => {
  it.each([
    ['low_bandwidth', 0xaf, 4, 800_000],
    ['high_quality', 0x180, 8, 2_000_000],
  ] as const)('keeps the same resolution while applying %s RDP effects and recording settings', async (mode, flags, frameRate, videoBitsPerSecond) => {
    let width = 3840, height = 2160
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(() => height)
    client.ui.connect.mockResolvedValue({ initialDesktopSize: { width: 2560, height: 1440 }, run: () => new Promise(() => {}) })
    const wrapper = mount(mode)
    await flushPromises()
    expect(mocks.connectAPI).toHaveBeenCalledWith(42, { width: 2560, height: 1440, connectionMode: mode })
    expect(client.performanceFlags).toHaveBeenCalledWith(flags)
    expect(mocks.createRecorder.mock.calls[0]![3]).toMatchObject({ frameRate, videoBitsPerSecond })
    vi.useFakeTimers()
    width = 1920; height = 1200
    resized(); await vi.advanceTimersByTimeAsync(300)
    expect(client.resize).toHaveBeenLastCalledWith({ width: 1920, height: 1200 })
    expect(wrapper.text()).toContain('2560 × 1440')
    mocks.create.mock.calls[0]![3]({ width: 1920, height: 1200 })
    await flushPromises()
    expect(wrapper.text()).toContain('1920 × 1200')
    width = 3840; height = 2160
    resized(); await vi.advanceTimersByTimeAsync(300)
    expect(client.resize).toHaveBeenLastCalledWith({ width: 2560, height: 1440 })
    resized(); await vi.advanceTimersByTimeAsync(300)
    expect(client.resize).toHaveBeenCalledTimes(2)
    expect(client.ui.resize).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('requests a fixed picture at connect and only refits the canvas on a larger viewport', async () => {
    const wrapper = mount('low_bandwidth', true)
    await flushPromises()
    expect(mocks.connectAPI).toHaveBeenCalledWith(42, { width: 1280, height: 720, connectionMode: 'low_bandwidth', fixedResolution: true })
    expect(wrapper.get('.desktop-status').text()).toContain('固定分辨率')
    expect(wrapper.get('.desktop-status').text()).toContain('1280 × 720')
    vi.useFakeTimers()
    resized()
    await vi.advanceTimersByTimeAsync(300)
    expect(client.fit).toHaveBeenCalled()
    expect(client.resize).not.toHaveBeenCalled()
    mocks.create.mock.calls[0]![3]({ width: 1366, height: 768 })
    await flushPromises()
    expect(wrapper.get('.desktop-status').text()).toContain('1366 × 768')
    expect(wrapper.get('.resize-notice').text()).toContain('重新连接')
    expect(wrapper.emitted('resize-retry')).toEqual([[true]])
    wrapper.unmount()
  })
  it('confirms the handshake before recording and flushes before reporting closure', async () => {
    const wrapper = mount()
    await flushPromises()
    expect(wrapper.emitted('connected')).toHaveLength(1)
    expect(client.ui.connect.mock.invocationCallOrder[0]).toBeLessThan(mocks.confirm.mock.invocationCallOrder[0]!)
    expect(mocks.confirm.mock.invocationCallOrder[0]).toBeLessThan(mocks.createRecorder.mock.invocationCallOrder[0]!)
    expect(wrapper.text()).toContain('浏览器录像中')
    let release!: () => void
    stop.mockReturnValue(new Promise<void>(resolve => { release = resolve }))
    const closing = (wrapper.vm as any).shutdown()
    await flushPromises()
    expect(wrapper.emitted('closed')).toBeUndefined()
    release(); await closing
    expect(stop).toHaveBeenCalledWith(true)
    expect(wrapper.emitted('closed')).toHaveLength(1)
    expect(mocks.diagnostics).toHaveBeenCalledWith(42, expect.objectContaining({ recordingUploads: 2, recordingQueuedChunks: 0 }))
    wrapper.unmount()
    expect(client.dispose).toHaveBeenCalledOnce()
  })

  it('terminates the desktop and marks its recording incomplete if uploading fails', async () => {
    const wrapper = mount()
    await flushPromises()
    mocks.createRecorder.mock.calls[0]![2].failure('录像上传失败，会话已停止')
    await flushPromises()
    expect(client.ui.shutdown).toHaveBeenCalled()
    expect(stop).toHaveBeenCalledWith(false)
    expect(wrapper.emitted('error')).toEqual([['录像上传失败，会话已停止']])
    expect(wrapper.emitted('closed')).toHaveLength(1)
    wrapper.unmount()
  })

  it('preserves a complete recording when the remote RDP session disconnects cleanly after recording starts', async () => {
    let rejectRun!: (reason?: unknown) => void
    client.ui.connect.mockResolvedValue({
      initialDesktopSize: { width: 1280, height: 720 },
      run: () => new Promise((_, reject) => { rejectRun = reject }),
    })
    const wrapper = mount()
    await flushPromises()
    rejectRun(new Error('peer reset'))
    await flushPromises()
    expect(stop).toHaveBeenCalledWith(true)
    expect(wrapper.emitted('error')).toHaveLength(1)
    expect(wrapper.emitted('closed')).toHaveLength(1)
    wrapper.unmount()
  })

  it('does not send proxy credentials to a cross-origin tunnel', async () => {
    mocks.connectAPI.mockResolvedValue({ gatewayUrl: 'https://unexpected.example/tunnel', recording: { enabled: false } })
    const wrapper = mount()
    await flushPromises()
    expect(client.ui.connect).not.toHaveBeenCalled()
    expect(mocks.confirm).not.toHaveBeenCalled()
    expect(wrapper.emitted('error')).toHaveLength(1)
    wrapper.unmount()
  })

  it('shuts down an established transport if server connection confirmation fails', async () => {
    mocks.confirm.mockRejectedValue(new Error('session is closed'))
    const wrapper = mount()
    await flushPromises()
    expect(client.ui.shutdown).toHaveBeenCalled()
    expect(mocks.createRecorder).not.toHaveBeenCalled()
    expect(wrapper.emitted('connected')).toBeUndefined()
    wrapper.unmount()
  })

  it('preserves the safe backend explanation when connection preparation is denied', async () => {
    mocks.connectAPI.mockRejectedValue({ response: { data: { message: '没有该主机的桌面访问权限' } } })
    const wrapper = mount()
    await flushPromises()
    expect(wrapper.emitted('error')).toEqual([['没有该主机的桌面访问权限']])
    expect(client.ui.connect).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('auto-syncs Windows copied text to local clipboard over HTTP and falls back to notice when blocked', async () => {
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: false })
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
    let allowExecCopy = true
    let copied = ''
    ;(document as Document & { execCommand: (cmd: string) => boolean }).execCommand = vi.fn(() => {
      if (!allowExecCopy) return false
      copied = (document.activeElement as HTMLTextAreaElement | null)?.value || ''
      return true
    })

    const wrapper = mount()
    await flushPromises()
    const onRemoteText = mocks.create.mock.calls[0]![2] as (text: string) => void

    onRemoteText('dffsfsdf')
    await flushPromises()
    expect(copied).toBe('dffsfsdf')
    expect(wrapper.find('.clipboard-notice').exists()).toBe(false)

    allowExecCopy = false
    onRemoteText('pending-manual-copy')
    await flushPromises()
    expect(wrapper.find('.clipboard-notice').exists()).toBe(true)
    expect(wrapper.get('.clipboard-notice').text()).toContain('Windows 已复制新文本')
    wrapper.unmount()
  })

  it('respects fileDownloadEnabled policy and downloads remote copied files via RDP CLIPRDR', async () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:rdp-file')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    client.downloadClipboardFile.mockReturnValue({
      transferId: 7,
      completion: Promise.resolve(new Blob(['yaml-body'])),
    })
    client.startClipboardFileDownload.mockImplementation((file: any, fileIndex: number) => {
      const legacy = client.downloadClipboardFile(file, fileIndex)
      return {
        transferId: legacy.transferId,
        completion: legacy.completion,
        streamedToDisk: false,
        pause: vi.fn(),
        resume: vi.fn(),
        cancel: vi.fn(),
        isPaused: () => false,
        getBytesReceived: () => file.size,
      }
    })

    const wrapper = mount()
    await flushPromises()
    expect(client.setFileDownloadEnabled).toHaveBeenCalledWith(true)

    const callbacks = mocks.create.mock.calls[0]![4] as {
      onRemoteFiles: (files: Array<{ name: string; size: number; lastModified: number }>) => void
    }
    callbacks.onRemoteFiles([{ name: 'clash配置.yaml', size: 9, lastModified: 0 }])
    await flushPromises()
    expect(wrapper.get('.clipboard-notice').text()).toContain('clash配置.yaml')

    const downloadBtn = wrapper.find('.clipboard-notice el-button-stub[type="primary"]')
    await downloadBtn.trigger('click')
    await flushPromises()
    expect(client.downloadClipboardFile).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'clash配置.yaml', size: 9 }),
      0,
    )
    expect(clickSpy).toHaveBeenCalledOnce()
    expect(wrapper.find('.clipboard-notice').exists()).toBe(false)
    wrapper.unmount()

    vi.clearAllMocks()
    mocks.create.mockResolvedValue(client)
    mocks.connectAPI.mockResolvedValue({
      gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture',
      username: 'proxy-user',
      password: 'proxy-password',
      destination: 'windows:3389',
      authToken: 'session-jwt',
      fileDownloadEnabled: false,
      recording: { enabled: false },
    })
    mocks.confirm.mockResolvedValue({})
    client.ui.connect.mockResolvedValue({ initialDesktopSize: { width: 1280, height: 720 }, run: () => new Promise(() => {}) })
    const deniedWrapper = mount()
    await flushPromises()
    expect(client.setFileDownloadEnabled).toHaveBeenCalledWith(false)
    deniedWrapper.unmount()
  })

  it('pastes local text directly on Ctrl+V over HTTP and preserves intra-Windows file copy until window blurs', async () => {
    vi.useFakeTimers()
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: false })
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
    client.sendText.mockResolvedValue(undefined)

    const wrapper = mount()
    await flushPromises()
    client.element.tabIndex = 0
    document.body.appendChild(client.element)
    client.element.focus()

    try {
      const keyDown = new KeyboardEvent('keydown', { code: 'KeyV', key: 'v', ctrlKey: true, bubbles: true, cancelable: true })
      let reachedBubble = false
      window.addEventListener('keydown', () => { reachedBubble = true }, { once: true })
      window.dispatchEvent(keyDown)
      expect(reachedBubble).toBe(false)
      expect(keyDown.defaultPrevented).toBe(false)

      const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent
      Object.defineProperty(pasteEvent, 'clipboardData', {
        value: {
          getData: (type: string) => (type === 'text/plain' ? 'direct-http-paste' : ''),
          files: [],
          items: [],
        },
      })
      window.dispatchEvent(pasteEvent)
      await flushPromises()
      expect(client.sendText).toHaveBeenCalledWith('direct-http-paste')
      await vi.advanceTimersByTimeAsync(70)
      expect(client.triggerPasteKeystroke).toHaveBeenCalledTimes(1)

      // Remote Windows copies a file while window never blurs -> Ctrl+V passes straight through to Windows.
      const callbacks = mocks.create.mock.calls[0]![4] as {
        onRemoteFiles: (files: Array<{ name: string; size: number; lastModified: number }>) => void
      }
      callbacks.onRemoteFiles([{ name: '1.ovpn', size: 128, lastModified: 0 }])
      let intraWindowsReachedBubble = false
      const bubbleCheck = () => { intraWindowsReachedBubble = true }
      window.addEventListener('keydown', bubbleCheck, { once: true })
      window.dispatchEvent(new KeyboardEvent('keydown', { code: 'KeyV', key: 'v', ctrlKey: true, bubbles: true, cancelable: true }))
      window.removeEventListener('keydown', bubbleCheck)
      expect(intraWindowsReachedBubble).toBe(true)

      // Once user switches to a local app (window blur), Ctrl+V intercepts local paste again.
      window.dispatchEvent(new Event('blur'))
      let postBlurReachedBubble = false
      const postBlurCheck = () => { postBlurReachedBubble = true }
      window.addEventListener('keydown', postBlurCheck, { once: true })
      window.dispatchEvent(new KeyboardEvent('keydown', { code: 'KeyV', key: 'v', ctrlKey: true, bubbles: true, cancelable: true }))
      window.removeEventListener('keydown', postBlurCheck)
      expect(postBlurReachedBubble).toBe(false)
    } finally {
      wrapper.unmount()
      client.element.remove()
    }
  })

  it('pastes screenshots as PNG bitmaps, auto-downgrades >32 MiB images to streaming file upload, and enforces fileUploadEnabled', async () => {
    vi.useFakeTimers()
    client.sendImagePng.mockResolvedValue(undefined)
    let resolveUpload!: () => void
    client.uploadClipboardFiles.mockImplementation(() => ({
      transferIds: new Map([[0, 101]]),
      completion: new Promise<void>(resolve => { resolveUpload = resolve }),
    }))

    const wrapper = mount()
    await flushPromises()
    expect(client.setFileUploadEnabled).toHaveBeenCalledWith(true)
    client.element.tabIndex = 0
    document.body.appendChild(client.element)
    client.element.focus()

    const dispatchPasteFiles = (files: File[]) => {
      const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent
      Object.defineProperty(pasteEvent, 'clipboardData', {
        value: {
          getData: () => '',
          files,
          items: files.map(file => ({ kind: 'file', getAsFile: () => file })),
        },
      })
      window.dispatchEvent(pasteEvent)
    }

    try {
      // 1. Screenshot <= 32 MiB sends image/png bitmap and triggers remote Ctrl+V
      const smallShot = new File([new Uint8Array([137, 80, 78, 71])], 'image.png', { type: 'image/png' })
      dispatchPasteFiles([smallShot])
      await flushPromises()
      await vi.advanceTimersByTimeAsync(90)
      expect(client.sendImagePng).toHaveBeenCalledOnce()
      expect(client.triggerPasteKeystroke).toHaveBeenCalledTimes(1)

      // 2. Oversized image (> 32 MiB) auto-downgrades to streaming file upload with live progress
      const hugeShot = new File(['png'], 'image.png', { type: 'image/png' })
      Object.defineProperty(hugeShot, 'size', { value: 40 * 1024 * 1024 })
      dispatchPasteFiles([hugeShot])
      await flushPromises()
      expect(client.uploadClipboardFiles).toHaveBeenCalledWith([hugeShot])
      expect(wrapper.get('.clipboard-notice').text()).toContain('image.png')

      const callbacks = mocks.create.mock.calls[0]![4] as {
        onUploadProgress: (progress: { transferId: number; fileIndex: number; fileName: string; bytesTransferred: number; totalBytes: number; percentage: number }) => void
      }
      callbacks.onUploadProgress({
        transferId: 101,
        fileIndex: 0,
        fileName: 'image.png',
        bytesTransferred: 20 * 1024 * 1024,
        totalBytes: 40 * 1024 * 1024,
        percentage: 50,
      })
      await flushPromises()
      expect(wrapper.get('.clipboard-notice').text()).toContain('正在粘贴到 Windows')
      expect(wrapper.get('.clipboard-notice').text()).toContain('50%')
      await vi.advanceTimersByTimeAsync(90)
      expect(client.triggerPasteKeystroke).toHaveBeenCalledTimes(2)

      resolveUpload()
      await flushPromises()
      expect(wrapper.find('.clipboard-notice').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      client.element.remove()
    }

    // 3. fileUploadEnabled: false blocks local file paste upload
    vi.clearAllMocks()
    mocks.create.mockResolvedValue(client)
    mocks.connectAPI.mockResolvedValue({
      gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture',
      username: 'proxy-user',
      password: 'proxy-password',
      destination: 'windows:3389',
      authToken: 'session-jwt',
      fileUploadEnabled: false,
      recording: { enabled: false },
    })
    mocks.confirm.mockResolvedValue({})
    client.ui.connect.mockResolvedValue({ initialDesktopSize: { width: 1280, height: 720 }, run: () => new Promise(() => {}) })
    const restricted = mount()
    await flushPromises()
    expect(client.setFileUploadEnabled).toHaveBeenCalledWith(false)
    client.element.tabIndex = 0
    document.body.appendChild(client.element)
    client.element.focus()
    try {
      dispatchPasteFiles([new File(['abc'], 'secret.zip', { type: 'application/zip' })])
      await flushPromises()
      expect(client.uploadClipboardFiles).not.toHaveBeenCalled()
    } finally {
      restricted.unmount()
      client.element.remove()
    }
  })

  it('supports pause/resume on CLIPRDR downloads, folder drag-and-drop staging, system shortcuts, and clipboard audit', async () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:resumable-rdp')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    let finishDownload!: (blob: Blob) => void
    const pauseSpy = vi.fn()
    const resumeSpy = vi.fn()
    client.startClipboardFileDownload.mockImplementation(() => ({
      transferId: 88,
      completion: new Promise<Blob>(resolve => { finishDownload = resolve }),
      streamedToDisk: false,
      pause: pauseSpy,
      resume: resumeSpy,
      cancel: vi.fn(),
      isPaused: () => false,
      getBytesReceived: () => 512,
    }))
    client.uploadClipboardFiles.mockReturnValue({
      transferIds: new Map([[0, 201]]),
      completion: Promise.resolve(),
    })

    const wrapper = mount()
    await flushPromises()

    // 1. System shortcut preset forwarding (e.g. Task Manager Ctrl+Shift+Esc)
    ;(wrapper.vm as any).sendShortcut('ctrl_shift_esc')
    expect(client.sendShortcut).toHaveBeenCalledWith('ctrl_shift_esc')

    // 2. Recursive folder drag-and-drop staging without Agent
    const nestedFile = new File(['hello'], 'app.conf')
    const folderEntry = {
      isFile: false,
      isDirectory: true,
      name: 'conf-dir',
      createReader: () => {
        let read = false
        return {
          readEntries: (cb: (items: any[]) => void) => {
            if (!read) {
              read = true
              cb([{ isFile: true, isDirectory: false, name: 'app.conf', file: (fCb: (f: File) => void) => fCb(nestedFile) }])
            } else {
              cb([])
            }
          },
        }
      },
    }
    const staged = await (wrapper.vm as any).stageDroppedDataTransfer({
      items: [{ kind: 'file', webkitGetAsEntry: () => folderEntry, getAsFile: () => null }],
      files: [],
    })
    expect(staged).toBe(true)
    expect(client.uploadClipboardFiles).toHaveBeenCalledWith([
      expect.objectContaining({ name: 'conf-dir', isDirectory: true }),
      expect.objectContaining({ name: 'app.conf', path: 'conf-dir', size: 5 }),
    ])

    // 3. Pause / Resume CLIPRDR download + audit report
    const callbacks = mocks.create.mock.calls[0]![4] as {
      onRemoteFiles: (files: Array<{ name: string; size: number; lastModified: number }>) => void
      onDownloadProgress: (progress: { transferId: number; fileIndex: number; fileName: string; bytesTransferred: number; totalBytes: number; percentage: number }) => void
    }
    callbacks.onRemoteFiles([{ name: 'archive.tar.gz', size: 1024, lastModified: 0 }])
    await flushPromises()

    await wrapper.find('.clipboard-notice el-button-stub[type="primary"]').trigger('click')
    callbacks.onDownloadProgress({ transferId: 88, fileIndex: 0, fileName: 'archive.tar.gz', bytesTransferred: 512, totalBytes: 1024, percentage: 50 })
    await flushPromises()

    const pauseBtn = wrapper.find('.clipboard-notice el-button-stub[aria-label="暂停下载"]')
    await pauseBtn.trigger('click')
    expect(pauseSpy).toHaveBeenCalledOnce()

    const resumeBtn = wrapper.find('.clipboard-notice el-button-stub[aria-label="继续续传"]')
    await resumeBtn.trigger('click')
    expect(resumeSpy).toHaveBeenCalledOnce()

    finishDownload(new Blob(['done']))
    await flushPromises()
    expect(mocks.clipboardAudit).toHaveBeenCalledWith(42, expect.objectContaining({
      direction: 'download',
      filename: 'archive.tar.gz',
      status: 'downloaded',
    }))
    wrapper.unmount()
  })
})
