import { expect, test, type Page } from '@playwright/test'

async function openDesktop(page: Page, available = true) {
  const errors: string[] = []
  const uploads: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => {
    localStorage.setItem('token', 'desktop-files-fixture')
    localStorage.removeItem('mfa_setup_required')
  })
  await page.route('**/src/components/desktop/ironRdpClient.ts', route => route.fulfill({ contentType: 'text/javascript', body: `
    export async function createIronRdpClient(container) {
      const canvas = document.createElement('canvas'); container.appendChild(canvas);
      let end; const running = new Promise(resolve => { end = resolve });
      const builder = new Proxy({}, { get: (_, key) => key === 'build' ? () => ({}) : () => builder });
      const ui = { configBuilder: () => builder, connect: async () => ({ initialDesktopSize: { width: 1280, height: 720 }, run: () => running }), setEnableClipboard() {}, resize() {}, setScale() {}, shutdown() { end({}) }, ctrlAltDel() {} };
      return { ui, element: canvas, canvas: () => canvas, fit() {}, resize() {}, displayControl() {}, performanceFlags() {}, setClipboardEnabled() {}, async sendText() {}, dispose() { canvas.remove() } };
    }` }))
  await page.route('**/api/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    if (!path.startsWith('/api/')) { await route.fallback(); return }
    let data: unknown
    if (path === '/api/v1/system/config/security' || path === '/api/v1/system/mfa-policy') data = { mfaEnforced: false }
    else if (path === '/api/v1/mfa/status') data = { isEnabled: true }
    else if (path === '/api/v1/system/config' || path === '/api/v1/public/config') data = { basic: { systemName: 'OpsHub' } }
    else if (path === '/api/v1/profile') data = { id: 17, username: 'desktop-test', roles: [{ code: 'admin' }] }
    else if (path === '/api/v1/permissions/current') data = { isAdmin: true, permissions: ['*'] }
    else if (path === '/api/v1/menus/user') data = []
    else if (path === '/api/v1/desktop-sessions/42') data = { hostId: 99, hostName: 'Windows 测试机' }
    else if (/\/desktop-sessions\/42\/(heartbeat|close|connected|diagnostics)$/.test(path)) data = {}
    else if (path === '/api/v1/desktop-sessions/42/connect') data = { gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture', destination: 'windows:3389', authToken: 'fake-jwt', username: 'fake-proxy', password: 'fake-proxy', recording: { enabled: false } }
    else if (path === '/api/v1/desktop-sessions/42/files/capabilities') data = {
      protocolVersion: 2, available, reason: available ? '' : '请升级 Windows Agent 后使用文件管理',
      browse: available, upload: available, download: available, cancel: true, maxUploadBytes: 512 * 1024 * 1024,
    }
    else if (path === '/api/v1/desktop-sessions/42/files') data = url.searchParams.get('path')
      ? [] : [{ name: 'C:\\', path: 'C:\\', isDir: true, size: 0 }]
    else if (path === '/api/v1/desktop-sessions/42/files/upload') {
      const body = request.postData() || ''
      uploads.push(body)
      const transferId = body.match(/name="transferId"\r\n\r\n([^\r]+)/)?.[1]
      data = { transferId, status: 'uploaded', filename: 'release (1).zip', remotePath: 'C:\\Deploy\\release (1).zip', size: 7 }
    } else {
      errors.push(`${request.method()} ${path}`)
      await route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } })
      return
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.goto('/desktop?sessionId=42&hostName=Windows')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await page.getByRole('button', { name: '文件管理', exact: true }).click()
  return { errors, uploads }
}

test('桌面文件面板选择 Windows 目标目录后上传，展示实际落盘路径', async ({ page }) => {
  const { errors, uploads } = await openDesktop(page)
  const drawer = page.getByRole('dialog', { name: 'Windows 文件管理' })
  await expect(drawer).toBeVisible()
  await expect(drawer.getByRole('button', { name: '上传', exact: true })).toBeDisabled()
  await drawer.getByRole('textbox', { name: '远程目标目录' }).fill('C:\\Deploy')
  await drawer.getByRole('textbox', { name: '远程目标目录' }).press('Enter')
  await expect(drawer.getByRole('button', { name: '上传', exact: true })).toBeEnabled()
  await drawer.locator('input[type="file"]').setInputFiles({ name: 'release.zip', mimeType: 'application/zip', buffer: Buffer.from('payload') })
  const confirmation = page.getByRole('dialog', { name: '确认上传' })
  await expect(confirmation).toBeVisible()
  await expect(confirmation.getByText('目标主机：Windows 测试机')).toBeVisible()
  await confirmation.getByRole('button', { name: '加入传输队列' }).click()
  await expect(drawer.getByText('C:\\Deploy\\release (1).zip', { exact: true })).toBeVisible()
  expect(uploads).toHaveLength(1)
  expect(uploads[0]!.indexOf('name="path"')).toBeLessThan(uploads[0]!.indexOf('name="file"'))
  expect(uploads[0]!.indexOf('name="transferId"')).toBeLessThan(uploads[0]!.indexOf('name="file"'))
  await expect(page.locator('.iron-desktop')).toBeAttached()
  await expect(page.locator('body')).not.toContainText('映射盘')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  expect(errors).toEqual([])
})

test('Agent 不可用时说明原因，远程桌面仍然保留', async ({ page }) => {
  const { errors } = await openDesktop(page, false)
  await expect(page.getByText('请升级 Windows Agent 后使用文件管理')).toBeVisible()
  await expect(page.locator('.iron-desktop')).toBeAttached()
  await expect(page.locator('.host-file-panel')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('协议 v3 支持从服务端已有断点偏移量自动续传剩余分片并校验 SHA-256', async ({ page }) => {
  const errors: string[] = []
  const chunkOffsets: string[] = []
  const chunkHashes: string[] = []
  const receivedChunks: Buffer[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => {
    localStorage.setItem('token', 'desktop-files-v3-fixture')
    localStorage.removeItem('mfa_setup_required')
  })
  await page.route('**/src/components/desktop/ironRdpClient.ts', route => route.fulfill({ contentType: 'text/javascript', body: `
    export async function createIronRdpClient(container) {
      const canvas = document.createElement('canvas'); container.appendChild(canvas);
      let end; const running = new Promise(resolve => { end = resolve });
      const builder = new Proxy({}, { get: (_, key) => key === 'build' ? () => ({}) : () => builder });
      const ui = { configBuilder: () => builder, connect: async () => ({ initialDesktopSize: { width: 1280, height: 720 }, run: () => running }), setEnableClipboard() {}, resize() {}, setScale() {}, shutdown() { end({}) }, ctrlAltDel() {} };
      return { ui, element: canvas, canvas: () => canvas, fit() {}, resize() {}, displayControl() {}, performanceFlags() {}, setClipboardEnabled() {}, async sendText() {}, dispose() { canvas.remove() } };
    }` }))

  const fullFile = Buffer.from('ALREADY_ON_DISK__REMAINING_NEW_BYTES_12345')
  const preExistingOffset = 'ALREADY_ON_DISK__'.length

  await page.route('**/api/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    if (!path.startsWith('/api/')) { await route.fallback(); return }
    let data: unknown
    if (path === '/api/v1/system/config/security' || path === '/api/v1/system/mfa-policy') data = { mfaEnforced: false }
    else if (path === '/api/v1/mfa/status') data = { isEnabled: true }
    else if (path === '/api/v1/system/config' || path === '/api/v1/public/config') data = { basic: { systemName: 'OpsHub' } }
    else if (path === '/api/v1/profile') data = { id: 17, username: 'desktop-test', roles: [{ code: 'admin' }] }
    else if (path === '/api/v1/permissions/current') data = { isAdmin: true, permissions: ['*'] }
    else if (path === '/api/v1/menus/user') data = []
    else if (path === '/api/v1/desktop-sessions/42') data = { hostId: 99, hostName: 'Windows 测试机' }
    else if (/\/desktop-sessions\/42\/(heartbeat|close|connected|diagnostics)$/.test(path)) data = {}
    else if (path === '/api/v1/desktop-sessions/42/connect') data = { gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture', destination: 'windows:3389', authToken: 'fake-jwt', username: 'fake-proxy', password: 'fake-proxy', recording: { enabled: false } }
    else if (path === '/api/v1/desktop-sessions/42/files/capabilities') data = {
      protocolVersion: 3, available: true, browse: true, upload: true, download: true, cancel: true,
      resumableUpload: true, rangeDownload: true, maxUploadBytes: 512 * 1024 * 1024, maxResumableBytes: 4 * 1024 * 1024 * 1024, recommendedChunkBytes: 256 * 1024,
    }
    else if (path === '/api/v1/desktop-sessions/42/files') data = url.searchParams.get('path')
      ? [] : [{ name: 'C:\\', path: 'C:\\', isDir: true, size: 0 }]
    else if (/^\/api\/v1\/desktop-sessions\/42\/files\/transfers\/[^/]+$/.test(path) && request.method() === 'PUT') {
      const transferId = path.split('/').pop()!
      data = {
        transferId,
        status: 'uploading',
        filename: 'patch.msu',
        remotePath: 'C:\\Deploy\\patch.msu',
        size: fullFile.length,
        totalSize: fullFile.length,
        offset: preExistingOffset,
        resumable: true,
      }
    } else if (/^\/api\/v1\/desktop-sessions\/42\/files\/transfers\/[^/]+\/chunks$/.test(path) && request.method() === 'PATCH') {
      const parts = path.split('/')
      const transferId = parts[parts.length - 2]!
      chunkOffsets.push(request.headers()['x-upload-offset'] || '')
      chunkHashes.push(request.headers()['x-chunk-sha256'] || '')
      const raw = request.postDataBuffer() || Buffer.alloc(0)
      receivedChunks.push(raw)
      await route.fulfill({
        status: 200,
        json: {
          code: 0,
          data: {
            transferId,
            status: 'uploaded',
            filename: 'patch.msu',
            remotePath: 'C:\\Deploy\\patch.msu',
            size: fullFile.length,
            totalSize: fullFile.length,
            offset: fullFile.length,
            resumable: true,
          },
        },
      })
      return
    } else {
      errors.push(`${request.method()} ${path}`)
      await route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } })
      return
    }
    await route.fulfill({ json: { code: 0, data } })
  })

  await page.goto('/desktop?sessionId=42&hostName=Windows')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await page.getByRole('button', { name: '文件管理', exact: true }).click()

  const drawer = page.getByRole('dialog', { name: 'Windows 文件管理' })
  await drawer.getByRole('textbox', { name: '远程目标目录' }).fill('C:\\Deploy')
  await drawer.getByRole('textbox', { name: '远程目标目录' }).press('Enter')
  await drawer.locator('input[type="file"]').setInputFiles({
    name: 'patch.msu',
    mimeType: 'application/octet-stream',
    buffer: fullFile,
  })
  await page.getByRole('dialog', { name: '确认上传' }).getByRole('button', { name: '加入传输队列' }).click()
  await expect(drawer.getByText('C:\\Deploy\\patch.msu', { exact: true })).toBeVisible()

  expect(chunkOffsets).toEqual([String(preExistingOffset)])
  expect(chunkHashes[0]).toMatch(/^[0-9a-f]{64}$/)
  expect(Buffer.concat(receivedChunks).toString()).toBe('REMAINING_NEW_BYTES_12345')
  expect(errors).toEqual([])
})

test('上传中途支持克隆标签页实时同步进度且不误关会话，刷新页面后从 IndexedDB 免重选自动续传完成', async ({ context, page }) => {
  const errors: string[] = []
  let session42Status: 'creating' | 'active' | 'closed' = 'creating'
  let session42CloseCalls = 0
  let serverOffset = 0
  let holdSecondChunk = true
  let releaseSecondChunk: (() => void) | null = null
  const committedBytes: Buffer[] = []

  const chunk1 = Buffer.alloc(256 * 1024, 0x41) // 'A' * 256 KiB
  const chunk2 = Buffer.alloc(128 * 1024, 0x42) // 'B' * 128 KiB
  const fullPayload = Buffer.concat([chunk1, chunk2])

  await context.addInitScript(() => {
    localStorage.setItem('token', 'desktop-reload-clone-fixture')
    localStorage.removeItem('mfa_setup_required')
  })

  await context.route('**/src/components/desktop/ironRdpClient.ts', route => route.fulfill({
    contentType: 'text/javascript',
    body: `
    export async function createIronRdpClient(container) {
      const canvas = document.createElement('canvas'); container.appendChild(canvas);
      let end; const running = new Promise(resolve => { end = resolve });
      const builder = new Proxy({}, { get: (_, key) => key === 'build' ? () => ({}) : () => builder });
      const ui = { configBuilder: () => builder, connect: async () => ({ initialDesktopSize: { width: 1280, height: 720 }, run: () => running }), setEnableClipboard() {}, resize() {}, setScale() {}, shutdown() { end({}) }, ctrlAltDel() {} };
      return { ui, element: canvas, canvas: () => canvas, fit() {}, resize() {}, displayControl() {}, performanceFlags() {}, setClipboardEnabled() {}, async sendText() {}, dispose() { canvas.remove() } };
    }`,
  }))

  await context.route('**/api/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    if (!path.startsWith('/api/')) { await route.fallback(); return }

    if (path === '/api/v1/system/config/security' || path === '/api/v1/system/mfa-policy') {
      await route.fulfill({ json: { code: 0, data: { mfaEnforced: false } } }); return
    }
    if (path === '/api/v1/mfa/status') {
      await route.fulfill({ json: { code: 0, data: { isEnabled: true } } }); return
    }
    if (path === '/api/v1/system/config' || path === '/api/v1/public/config') {
      await route.fulfill({ json: { code: 0, data: { basic: { systemName: 'OpsHub' } } } }); return
    }
    if (path === '/api/v1/profile') {
      await route.fulfill({ json: { code: 0, data: { id: 17, username: 'desktop-test', roles: [{ code: 'admin' }] } } }); return
    }
    if (path === '/api/v1/permissions/current') {
      await route.fulfill({ json: { code: 0, data: { isAdmin: true, permissions: ['*'] } } }); return
    }
    if (path === '/api/v1/menus/user') {
      await route.fulfill({ json: { code: 0, data: [] } }); return
    }
    if (path === '/api/v1/hosts/99/desktop/sessions' && request.method() === 'POST') {
      await route.fulfill({ json: { code: 0, data: { sessionId: 43 } } }); return
    }
    if (path === '/api/v1/desktop-sessions/42' && request.method() === 'GET') {
      await route.fulfill({ json: { code: 0, data: { id: 42, hostId: 99, hostName: '192.168.173.253', userId: 17, status: session42Status } } }); return
    }
    if (path === '/api/v1/desktop-sessions/43' && request.method() === 'GET') {
      await route.fulfill({ json: { code: 0, data: { id: 43, hostId: 99, hostName: '192.168.173.253', userId: 17, status: 'active' } } }); return
    }
    if (path === '/api/v1/desktop-sessions/42/connected') {
      session42Status = 'active'
      await route.fulfill({ json: { code: 0, data: {} } }); return
    }
    if (path === '/api/v1/desktop-sessions/42/close') {
      session42CloseCalls += 1
      session42Status = 'closed'
      await route.fulfill({ json: { code: 0, data: {} } }); return
    }
    if (/^\/api\/v1\/desktop-sessions\/(42|43)\/(heartbeat|connected|diagnostics|close)$/.test(path)) {
      await route.fulfill({ json: { code: 0, data: {} } }); return
    }
    if (/^\/api\/v1\/desktop-sessions\/(42|43)\/connect$/.test(path)) {
      await route.fulfill({
        json: {
          code: 0,
          data: {
            gatewayUrl: '/api/v1/public/desktop-sessions/42/tunnel?ticket=fixture',
            destination: 'windows:3389',
            authToken: 'fake-jwt',
            username: 'fake-proxy',
            password: 'fake-proxy',
            recording: { enabled: false },
          },
        },
      }); return
    }
    if (/^\/api\/v1\/desktop-sessions\/(42|43)\/files\/capabilities$/.test(path)) {
      await route.fulfill({
        json: {
          code: 0,
          data: {
            protocolVersion: 3, available: true, browse: true, upload: true, download: true, cancel: true,
            resumableUpload: true, rangeDownload: true,
            maxUploadBytes: 512 * 1024 * 1024, maxResumableBytes: 4 * 1024 * 1024 * 1024,
            recommendedChunkBytes: 256 * 1024,
          },
        },
      }); return
    }
    if (/^\/api\/v1\/desktop-sessions\/(42|43)\/files$/.test(path)) {
      const items = url.searchParams.get('path') ? [] : [{ name: 'C:\\', path: 'C:\\', isDir: true, size: 0 }]
      await route.fulfill({ json: { code: 0, data: items } }); return
    }
    const transferMatch = path.match(/^\/api\/v1\/desktop-sessions\/(?:42|43)\/files\/transfers\/([^/]+)$/)
    if (transferMatch && (request.method() === 'PUT' || request.method() === 'GET')) {
      const transferId = transferMatch[1]!
      const done = serverOffset >= fullPayload.length
      await route.fulfill({
        json: {
          code: 0,
          data: {
            transferId,
            status: done ? 'uploaded' : 'uploading',
            filename: 'daka.zip',
            remotePath: 'C:\\Users\\admin\\daka.zip',
            size: fullPayload.length,
            totalSize: fullPayload.length,
            offset: serverOffset,
            resumable: true,
          },
        },
      }); return
    }
    const chunkMatch = path.match(/^\/api\/v1\/desktop-sessions\/(?:42|43)\/files\/transfers\/([^/]+)\/chunks$/)
    if (chunkMatch && request.method() === 'PATCH') {
      const transferId = chunkMatch[1]!
      const uploadOffset = Number(request.headers()['x-upload-offset'] || '0')
      const raw = request.postDataBuffer() || Buffer.alloc(0)

      if (uploadOffset === 256 * 1024 && holdSecondChunk) {
        await new Promise<void>(resolve => { releaseSecondChunk = resolve })
        try { await route.abort('aborted') } catch { /* Page already reloading */ }
        return
      }

      if (uploadOffset === serverOffset) {
        committedBytes.push(raw)
        serverOffset += raw.length
      }
      const done = serverOffset >= fullPayload.length
      await route.fulfill({
        status: done ? 200 : 202,
        json: {
          code: 0,
          data: {
            transferId,
            status: done ? 'uploaded' : 'uploading',
            filename: 'daka.zip',
            remotePath: 'C:\\Users\\admin\\daka.zip',
            size: fullPayload.length,
            totalSize: fullPayload.length,
            offset: serverOffset,
            resumable: true,
          },
        },
      }); return
    }

    errors.push(`${request.method()} ${path}`)
    await route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } })
  })

  page.on('pageerror', error => errors.push(error.message))
  await page.goto('/desktop?sessionId=42&hostName=192.168.173.253')
  await page.getByRole('button', { name: '连接桌面', exact: true }).click()
  await page.getByRole('button', { name: '文件管理', exact: true }).click()

  const drawer = page.getByRole('dialog', { name: 'Windows 文件管理' })
  await drawer.getByRole('textbox', { name: '远程目标目录' }).fill('C:\\Users\\admin')
  await drawer.getByRole('textbox', { name: '远程目标目录' }).press('Enter')
  await drawer.locator('input[type="file"]').setInputFiles({
    name: 'daka.zip',
    mimeType: 'application/zip',
    buffer: fullPayload,
  })
  await page.getByRole('dialog', { name: '确认上传' }).getByRole('button', { name: '加入传输队列' }).click()

  // Wait until Chunk 1 (256 KiB) has landed on server and Chunk 2 is held in-flight
  await expect.poll(() => serverOffset).toBe(256 * 1024)

  // 1. Clone tab (/desktop?sessionId=42): mirrors active task and closing cloned tab does NOT close session 42
  const clonedPage = await context.newPage()
  clonedPage.on('pageerror', error => errors.push(error.message))
  await clonedPage.goto('/desktop?sessionId=42&hostName=192.168.173.253')
  const clonedDrawer = clonedPage.getByRole('dialog', { name: 'Windows 文件管理' })
  await expect(clonedDrawer.getByText('daka.zip')).toBeVisible()
  await expect(clonedDrawer.getByText(/同步上传中/)).toBeVisible()
  await clonedPage.close()
  expect(session42CloseCalls).toBe(0)

  // 2. Refresh original page (F5): auto-accept beforeunload, release held chunk on reload, auto-reconnects to #43 & finishes from IndexedDB!
  page.on('dialog', dialog => { void dialog.accept() })
  holdSecondChunk = false
  releaseSecondChunk?.()
  await page.reload()

  await expect(page).toHaveURL(/sessionId=43/)
  const reloadedDrawer = page.getByRole('dialog', { name: 'Windows 文件管理' })
  await expect(reloadedDrawer.getByText('C:\\Users\\admin\\daka.zip', { exact: true })).toBeVisible({ timeout: 12_000 })
  expect(serverOffset).toBe(fullPayload.length)
  expect(Buffer.concat(committedBytes).equals(fullPayload)).toBe(true)
  expect(errors).toEqual([])
})
