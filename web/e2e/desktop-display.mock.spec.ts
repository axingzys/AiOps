import { expect, test, type Page } from '@playwright/test'

// Keep the published SDK's canvas, fit calculation and mouse handling. Only
// replace the RDP transport so this exercises the real page without Windows.
const rdpBackend = `
export async function init() {}
export function displayControl() { return {} }
export function performanceFlags(flags) { return { kind: 'performance_flags', flags } }
class DesktopSize { constructor(width, height) { this.width = width; this.height = height } }
class InputTransaction { events = []; addEvent(event) { this.events.push(event) } }
class ClipboardData {
  #items = [];
  addText(mimeType, text) { this.#items.push({ mimeType: () => mimeType, value: () => text }) }
  addBinary(mimeType, binary) { this.#items.push({ mimeType: () => mimeType, value: () => binary }) }
  items() { return this.#items }
  isEmpty() { return this.#items.length === 0 }
}
export class RdpFileTransferProvider {
  handlers = new Map();
  constructor() {
    window.desktopFixture.emitRemoteFiles = files => {
      for (const fn of this.handlers.get('files-available') || []) fn(files);
    };
  }
  getBuilderExtensions() { return [{ kind: 'cliprdr_file_transfer' }] }
  setSession() {}
  on(event, handler) {
    if (!this.handlers.has(event)) this.handlers.set(event, new Set());
    this.handlers.get(event).add(handler);
  }
  uploadFiles(files) {
    window.desktopFixture.fileUploads.push(files.map(f => ({ name: f.name, size: f.size })));
    const transferIds = new Map(files.map((_, idx) => [idx, idx + 100]));
    const completion = Promise.resolve().then(() => {
      files.forEach((f, idx) => {
        for (const fn of this.handlers.get('upload-progress') || []) {
          fn({ transferId: idx + 100, fileIndex: idx, fileName: f.name, bytesTransferred: f.size, totalBytes: f.size, percentage: 100 });
        }
      });
    });
    return { transferIds, completion };
  }
  downloadFile(file, fileIndex) {
    window.desktopFixture.fileDownloads.push({ name: file.name, fileIndex });
    return { transferId: fileIndex + 1, completion: Promise.resolve(new Blob(['rdp-file:' + file.name], { type: 'text/plain' })) };
  }
  dispose() { this.handlers.clear() }
}
const DeviceEvent = new Proxy({}, { get: (_, kind) => (...args) => ({ kind, args }) });
class SessionBuilder {
  options = {};
  extension(value) { (this.options.extensions ??= []).push(value); return this }
  remoteClipboardChangedCallback(callback) {
    this.options.remoteClipboardChangedCallback = callback;
    window.desktopFixture.emitRemoteText = text => {
      const data = new ClipboardData();
      data.addText('text/plain', text);
      callback(data);
    };
    return this;
  }
  canvasResizedCallback(callback) { this.options.canvasResizedCallback = callback; return this }
  constructor() {
    return new Proxy(this, { get(target, key, receiver) {
      if (key in target) return Reflect.get(target, key, receiver);
      return value => { target.options[key] = value; return receiver };
    } });
  }
  async connect() {
    const options = this.options, canvas = options.renderCanvas;
    let size = options.desktopSize, end, closed = false;
    const timers = [];
    const running = new Promise(resolve => { end = resolve });
    const paint = () => {
      const ctx = canvas.getContext('2d');
      ctx.fillStyle = '#1478c8'; ctx.fillRect(0, 0, canvas.width, canvas.height);
      ctx.fillStyle = '#102538'; ctx.fillRect(0, canvas.height - 40, canvas.width, 40);
      ctx.fillStyle = '#ffffff'; ctx.fillText('Windows desktop fixture', 20, 30);
    };
    timers.push(setTimeout(paint, 50));
    const acknowledge = (confirmed) => {
      if (closed) return;
      size = confirmed; canvas.width = size.width; canvas.height = size.height;
      options.canvasResizedCallback?.(); paint();
      window.desktopFixture.confirmed.push(size);
    };
    window.desktopFixture.acknowledgeNext = confirmed => {
      const requested = window.desktopFixture.pending.shift();
      if (requested) acknowledge(confirmed ?? requested);
    };
    window.desktopFixture.connections.push({ width: size.width, height: size.height, extensions: options.extensions });
    return {
      desktopSize: () => size, run: () => running,
      shutdown() { closed = true; timers.forEach(clearTimeout); end({ reason: () => 'closed' }) },
      resize(width, height) {
        const requested = { width, height };
        window.desktopFixture.resizes.push(requested);
        if (window.desktopFixture.holdResizes) window.desktopFixture.pending.push(requested);
        else timers.push(setTimeout(() => acknowledge(requested), 500));
      },
      applyInputs(transaction) { window.desktopFixture.inputs.push(...transaction.events) },
      releaseAllInputs() {}, synchronizeLockKeys() {}, supportsUnicodeKeyboardShortcuts: () => true,
      async onClipboardPaste(data) {
        window.desktopFixture.pastedClipboards.push(
          ...data.items().map(item => ({ mimeType: item.mimeType(), value: item.value() })),
        );
      }, invokeExtension() {},
    };
  }
}
export const Backend = { SessionBuilder, DesktopSize, InputTransaction, DeviceEvent, ClipboardData };
`

async function expectFittedDesktop(page: Page) {
  const canvas = page.locator('iron-remote-desktop canvas')
  await expect(canvas).toBeVisible()
  await expect.poll(() => page.evaluate(() => {
    const main = document.querySelector('.el-main')!
    const surface = document.querySelector('.desktop-surface')!.getBoundingClientRect()
    const renderer = document.querySelector('iron-remote-desktop')!.shadowRoot!.querySelector('canvas')!
    const canvas = renderer.getBoundingClientRect()
    return document.documentElement.scrollHeight <= innerHeight + 1
      && document.documentElement.scrollWidth <= innerWidth + 1
      && main.scrollHeight <= main.clientHeight + 1 && main.scrollWidth <= main.clientWidth + 1
      && surface.height > 100 && canvas.width > 0 && canvas.height > 0
      && canvas.left >= surface.left - 1 && canvas.top >= surface.top - 1
      && canvas.right <= surface.right + 1 && canvas.bottom <= surface.bottom + 1
      && Math.abs(canvas.width / canvas.height - renderer.width / renderer.height) < 0.005
      && Math.abs(canvas.left + canvas.width / 2 - surface.left - surface.width / 2) < 1
      && Math.abs(canvas.top + canvas.height / 2 - surface.top - surface.height / 2) < 1
  })).toBe(true)
}

async function setupDesktop(page: Page) {
  const errors: string[] = []
  const requests: { path: string; body: any }[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => {
    localStorage.setItem('token', 'desktop-display-fixture')
    localStorage.removeItem('mfa_setup_required')
    ;(window as any).desktopFixture = { connections: [], resizes: [], confirmed: [], pending: [], holdResizes: false, inputs: [], recordings: [], captures: [], blobs: [], fileDownloads: [], fileUploads: [], pastedClipboards: [] }
    const NativeRecorder = window.MediaRecorder
    window.MediaRecorder = class extends NativeRecorder {
      constructor(stream: MediaStream, options?: MediaRecorderOptions) {
        super(stream, options)
        ;(window as any).desktopFixture.recordings.push(options)
        this.addEventListener('dataavailable', event => {
          if (event.data.size) (window as any).desktopFixture.blobs.push(event.data)
        })
      }
    }
    const capture = HTMLCanvasElement.prototype.captureStream
    HTMLCanvasElement.prototype.captureStream = function(fps?: number) {
      ;(window as any).desktopFixture.captures.push(fps)
      return capture.call(this, fps)
    }
  })
  await page.route(/@devolutions_iron-remote-desktop-rdp\.js/, route => route.fulfill({ contentType: 'text/javascript', body: rdpBackend }))
  await page.route('**/api/**', async route => {
    const request = route.request(), path = new URL(request.url()).pathname
    if (!path.startsWith('/api/')) { await route.fallback(); return }
    let data: unknown
    if (path === '/api/v1/system/config/security' || path === '/api/v1/system/mfa-policy') data = { mfaEnforced: false }
    else if (path === '/api/v1/mfa/status') data = { isEnabled: true }
    else if (path === '/api/v1/system/config' || path === '/api/v1/public/config') data = { basic: { systemName: 'OpsHub' } }
    else if (path === '/api/v1/profile') data = { id: 17, username: 'desktop-test', roles: [{ code: 'admin' }] }
    else if (path === '/api/v1/permissions/current') data = { isAdmin: true, permissions: ['*'] }
    else if (path === '/api/v1/menus/user') data = []
    else if (/^\/api\/v1\/desktop-sessions\/\d+$/.test(path)) data = { hostId: 99, hostName: 'Windows 测试机', userId: 17 }
    else if (/\/desktop-sessions\/\d+\/connect$/.test(path)) {
      const body = request.postDataJSON()
      requests.push({ path, body })
      data = { ...body, performanceFlags: body.connectionMode === 'low_bandwidth' ? 0xaf : 0x180, gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture', destination: 'windows:3389', authToken: 'fake-jwt', username: 'fake-proxy', password: 'fake-proxy', recording: { enabled: true, frameRate: body.connectionMode === 'low_bandwidth' ? 4 : 8, videoBitsPerSecond: body.connectionMode === 'low_bandwidth' ? 800_000 : 2_000_000 } }
    } else if (/\/desktop-sessions\/\d+\/recording\/complete$/.test(path)) {
      requests.push({ path, body: request.postDataJSON() }); data = {}
    } else if (/\/desktop-sessions\/\d+\/files\/clipboard-audit$/.test(path)) {
      requests.push({ path, body: request.postDataJSON() }); data = { recorded: true }
    } else if (/\/desktop-sessions\/\d+\/(heartbeat|close|connected|diagnostics|recording\/chunks)$/.test(path)) {
      requests.push({ path, body: null }); data = {}
    } else if (path === '/api/v1/hosts/99/desktop/sessions') {
      requests.push({ path, body: request.postDataJSON() }); data = { sessionId: 43 }
    } else {
      errors.push(`${request.method()} ${path}`)
      await route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } }); return
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  return { errors, requests }
}

test('连接模式使用相同分辨率并传入 RDP 性能参数，页面适配视口、全屏及鼠标坐标，重连先保存录像', async ({ page }, testInfo) => {
  const { errors, requests } = await setupDesktop(page)

  await page.goto('/desktop?sessionId=42&hostName=Windows')
  await expect(page.getByRole('button', { name: '连接桌面', exact: true })).toBeEnabled()
  expect(requests.some(request => request.path.endsWith('/connect'))).toBe(false)
  await page.getByRole('combobox', { name: '连接模式' }).selectOption('low_bandwidth')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await expect(page.getByText('浏览器录像中', { exact: true })).toBeVisible()
  await expectFittedDesktop(page)
  const first = requests.find(request => request.path.endsWith('/connect'))!.body
  expect(first.connectionMode).toBe('low_bandwidth')
  expect(first.width).toBeLessThanOrEqual(2560)
  expect(first.height).toBeLessThanOrEqual(1440)
  expect(await page.evaluate(() => (window as any).desktopFixture.connections[0].extensions)).toContainEqual({ kind: 'performance_flags', flags: 0xaf })
  expect(await page.evaluate(() => (window as any).desktopFixture.captures[0])).toBe(4)
  expect(await page.evaluate(() => (window as any).desktopFixture.recordings[0].videoBitsPerSecond)).toBe(800_000)

  const canvas = page.locator('iron-remote-desktop canvas')
  const bounds = (await canvas.boundingBox())!
  await canvas.hover({ position: { x: bounds.width * 0.9, y: bounds.height * 0.9 } })
  const mouse = await page.evaluate(() => (window as any).desktopFixture.inputs.filter((event: any) => event.kind === 'mouseMove').at(-1))
  const pixels = await canvas.evaluate((element: HTMLCanvasElement) => ({ width: element.width, height: element.height }))
  expect(Math.abs(mouse.args[0] - pixels.width * 0.9)).toBeLessThan(4)
  expect(Math.abs(mouse.args[1] - pixels.height * 0.9)).toBeLessThan(4)

  await page.getByRole('button', { name: '全屏', exact: true }).click()
  await expect(page.getByRole('button', { name: '退出全屏', exact: true })).toBeVisible()
  await expectFittedDesktop(page)
  await page.getByRole('button', { name: '剪贴板', exact: true }).click()
  await expect(page.getByRole('dialog', { name: '剪贴板' })).toBeVisible()
  await page.getByRole('dialog', { name: '剪贴板' }).locator('.el-dialog__headerbtn').click()
  await page.getByRole('button', { name: '退出全屏', exact: true }).click()
  await expectFittedDesktop(page)

  await page.getByRole('combobox', { name: '连接模式' }).selectOption('high_quality')
  await expectFittedDesktop(page)
  await page.getByRole('button', { name: '应用并重新连接', exact: true }).click()
  await expect(page).toHaveURL(/sessionId=43/)
  await expect(page.getByText('浏览器录像中', { exact: true })).toBeVisible()
  await expectFittedDesktop(page)
  const second = requests.filter(request => request.path.endsWith('/connect'))[1]!.body
  expect({ width: second.width, height: second.height }).toEqual({ width: first.width, height: first.height })
  expect(await page.evaluate(() => (window as any).desktopFixture.connections[1].extensions)).toContainEqual({ kind: 'performance_flags', flags: 0x180 })
  const completed = requests.findIndex(request => request.path === '/api/v1/desktop-sessions/42/recording/complete')
  const created = requests.findIndex(request => request.path === '/api/v1/hosts/99/desktop/sessions')
  expect(completed).toBeGreaterThanOrEqual(0)
  expect(requests[completed]!.body.complete).toBe(true)
  expect(created).toBeGreaterThan(completed)
  expect(await page.evaluate(() => (window as any).desktopFixture.captures)).toEqual([4, 8])
  expect(await page.evaluate(() => localStorage.getItem('desktop.connection-mode.17'))).toBe('high_quality')

  await page.screenshot({ path: testInfo.outputPath('desktop-fitted.png') })
  await page.setViewportSize({ width: 3840, height: 2160 })
  await expect.poll(() => canvas.evaluate((element: HTMLCanvasElement) => element.width)).toBeLessThanOrEqual(2560)
  await expect.poll(() => page.evaluate(() => (window as any).desktopFixture.resizes.at(-1)?.width)).toBe(2560)
  await expectFittedDesktop(page)
  expect(errors).toEqual([])
})

test('拖动浏览器期间等比例居中，延迟确认后收敛到最后尺寸，鼠标和录像保持可用', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop-1440', 'The resize sequence explicitly changes viewports')
  const { errors, requests } = await setupDesktop(page)
  await page.goto('/desktop?sessionId=42&hostName=Windows')
  await page.getByRole('combobox', { name: '连接模式' }).selectOption('low_bandwidth')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await expect(page.getByText('浏览器录像中', { exact: true })).toBeVisible()
  await expectFittedDesktop(page)
  const canvas = page.locator('iron-remote-desktop canvas')
  const original = await canvas.evaluate((c: HTMLCanvasElement) => ({ width: c.width, height: c.height }))
  await page.evaluate(() => { (window as any).desktopFixture.holdResizes = true })
  await page.setViewportSize({ width: 1000, height: 1200 })
  await expect.poll(() => page.evaluate(() => (window as any).desktopFixture.resizes.length)).toBe(1)
  await expectFittedDesktop(page)
  expect(await canvas.evaluate((c: HTMLCanvasElement) => ({ width: c.width, height: c.height }))).toEqual(original)
  await expect(page.locator('.desktop-status')).toContainText(`${original.width} × ${original.height}`)

  for (const viewport of [{ width: 800, height: 1000 }, { width: 1600, height: 800 }, { width: 1928, height: 1270 }]) {
    await page.setViewportSize(viewport)
    await expectFittedDesktop(page)
  }
  // Leave time for debounce to expire while the first request is outstanding.
  await page.waitForTimeout(350)
  expect(await page.evaluate(() => (window as any).desktopFixture.resizes.length)).toBe(1)
  // A server can confirm a slightly different size than was requested.
  await page.evaluate(() => (window as any).desktopFixture.acknowledgeNext({ width: 992, height: 1000 }))
  await expect(page.locator('.desktop-status')).toContainText('992 × 1000')
  await expectFittedDesktop(page)
  await expect.poll(() => page.evaluate(() => (window as any).desktopFixture.resizes.length)).toBe(2)
  await page.evaluate(() => (window as any).desktopFixture.acknowledgeNext())
  await expectFittedDesktop(page)
  const final = await canvas.evaluate((c: HTMLCanvasElement) => ({ width: c.width, height: c.height }))
  await expect(page.locator('.desktop-status')).toContainText(`${final.width} × ${final.height}`)
  const surface = (await page.locator('.desktop-surface').boundingBox())!
  const bounds = (await canvas.boundingBox())!
  expect(Math.abs(surface.width - bounds.width)).toBeLessThan(4)
  expect(Math.abs(surface.height - bounds.height)).toBeLessThan(4)
  await canvas.hover({ position: { x: bounds.width * 0.85, y: bounds.height * 0.85 } })
  const mouse = await page.evaluate(() => (window as any).desktopFixture.inputs.filter((event: any) => event.kind === 'mouseMove').at(-1))
  expect(Math.abs(mouse.args[0] - final.width * 0.85)).toBeLessThan(4)
  expect(Math.abs(mouse.args[1] - final.height * 0.85)).toBeLessThan(4)
  expect(await canvas.evaluate((c: HTMLCanvasElement) => Array.from(c.getContext('2d')!.getImageData(c.width - 5, c.height - 5, 1, 1).data))).toEqual([16, 37, 56, 255])
  await page.screenshot({ path: testInfo.outputPath('desktop-resize-confirmed.png') })

  // Finalize through the real UI so the variable-size capture must be playable.
  await page.getByRole('combobox', { name: '连接模式' }).selectOption('high_quality')
  await page.getByRole('button', { name: '应用并重新连接', exact: true }).click()
  await expect(page).toHaveURL(/sessionId=43/)
  const saved = requests.find(request => request.path === '/api/v1/desktop-sessions/42/recording/complete')
  expect(saved?.body.complete).toBe(true)
  const recording = await page.evaluate(async () => {
    const video = document.createElement('video')
    video.muted = true
    const url = URL.createObjectURL(new Blob((window as any).desktopFixture.blobs, { type: 'video/webm' }))
    video.src = url
    await new Promise<void>((resolve, reject) => { video.onloadeddata = () => resolve(); video.onerror = () => reject(new Error('recording cannot be decoded')) })
    const result = { width: video.videoWidth, height: video.videoHeight, ready: video.readyState }
    video.removeAttribute('src'); video.load(); URL.revokeObjectURL(url)
    return result
  })
  expect(recording.width).toBeGreaterThan(0)
  expect(recording.height).toBeGreaterThan(0)
  expect(recording.ready).toBeGreaterThanOrEqual(2)
  expect(errors).toEqual([])
})

test('HTTP 非安全上下文下支持本机直粘、同步复制 Windows 文本，并支持通过 RDP 剪贴板传输文件', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: false })
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
  })
  const { errors, requests } = await setupDesktop(page)
  await page.goto('/desktop?sessionId=42&hostName=Windows')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await expectFittedDesktop(page)

  // Verify system shortcut dropdown sends Task Manager (Ctrl+Shift+Esc) scancodes (0x1d + 0x2a + 0x01)
  await page.getByRole('button', { name: '组合键', exact: true }).click()
  await page.getByRole('menuitem', { name: '任务管理器 (Ctrl+Shift+Esc)' }).click()
  await expect.poll(() => page.evaluate(() =>
    (window as any).desktopFixture.inputs.some((event: any) => event.kind === 'keyPressed' && event.args[0] === 0x0001),
  )).toBe(true)

  // Simulate user copying text in a local app, switching back to the desktop canvas, and pressing Ctrl+V directly.
  await page.evaluate(() => {
    const helper = document.createElement('textarea')
    helper.value = 'local-direct-paste'
    document.body.appendChild(helper)
    helper.focus()
    helper.select()
    document.execCommand('copy')
    helper.remove()
    window.dispatchEvent(new Event('blur'))
  })
  await page.locator('iron-remote-desktop canvas').click()
  await page.keyboard.press('Control+KeyV')
  await expect.poll(() => page.evaluate(() => (window as any).desktopFixture.pastedClipboards)).toEqual([
    { mimeType: 'text/plain', value: 'local-direct-paste' },
  ])
  await expect.poll(() => page.evaluate(() =>
    (window as any).desktopFixture.inputs.some((event: any) => event.kind === 'keyPressed' && event.args[0] === 0x002f),
  )).toBe(true)

  await page.locator('iron-remote-desktop canvas').click()
  await page.evaluate(() => (window as any).desktopFixture.emitRemoteText('dffsfsdf'))
  await page.getByRole('button', { name: '剪贴板', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '剪贴板' })
  await expect(dialog).toBeVisible()
  await expect(dialog.locator('#desktop-clipboard-remote')).toHaveValue('dffsfsdf')
  await expect(dialog.getByRole('button', { name: '复制到本机', exact: true })).toBeEnabled()
  await dialog.locator('.el-dialog__headerbtn').click()
  await expect(dialog).toBeHidden()

  // Simulate pasting a local file directly onto the focused remote desktop canvas over HTTP.
  await page.locator('iron-remote-desktop canvas').click()
  await page.evaluate(() => {
    const file = new File(['server: 10.101.167.154'], 'local-config.yaml', { type: 'application/x-yaml' })
    const dt = new DataTransfer()
    dt.items.add(file)
    window.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: dt }))
  })
  await expect.poll(() => page.evaluate(() => (window as any).desktopFixture.fileUploads)).toEqual([
    [{ name: 'local-config.yaml', size: 22 }],
  ])

  const downloadPromise = page.waitForEvent('download')
  await page.evaluate(() => (window as any).desktopFixture.emitRemoteFiles([
    { name: 'clash配置.yaml', size: 23, lastModified: 0, isDirectory: false },
  ]))
  await expect(page.locator('.clipboard-notice')).toContainText('clash配置.yaml')
  await page.locator('.clipboard-notice').getByRole('button', { name: '下载到本机', exact: true }).click()
  const download = await downloadPromise
  expect(download.suggestedFilename()).toBe('clash配置.yaml')
  expect(await page.evaluate(() => (window as any).desktopFixture.fileDownloads)).toEqual([
    { name: 'clash配置.yaml', fileIndex: 0 },
  ])
  await expect.poll(() => requests.filter(req => req.path.endsWith('/files/clipboard-audit')).map(req => req.body.direction)).toEqual([
    'upload',
    'download',
  ])
  expect(errors).toEqual([])
})
