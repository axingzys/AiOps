import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'
import { BrowserDiagnostics, assertNoHorizontalOverflow, assertWithinViewport, attachFullPageScreenshot } from './support/quality-gates'

const diagnostics = new WeakMap<Page, BrowserDiagnostics>()
test.beforeEach(({ page }) => {
  const browser = new BrowserDiagnostics()
  diagnostics.set(page, browser)
  browser.install(page)
})
test.afterEach(({ page }) => diagnostics.get(page)!.assertClean())

const hosts = [21, 22, 23].map((suffix, index) => ({
  id: index + 1,
  name: `192.0.2.${suffix}`,
  ip: `192.0.2.${suffix}`,
  port: 22,
  groupId: 1,
  osType: 'linux',
  managementMode: 'ssh',
  status: 1,
}))

interface Subscription {
  type: 'monitor_subscribe'
  enabled: boolean
  subscriptionId: string
}

interface Session {
  hostId: number
  socket: WebSocketRoute
  subscriptions: Subscription[]
  input: string[]
  sizes: { cols: number; rows: number }[]
}

const GiB = 1024 ** 3
const snapshot = (hostname: string) => ({
  sampledAt: new Date().toISOString(),
  system: { hostname, os: 'Debian GNU/Linux 12', architecture: 'x86_64', kernel: '6.1.0-test', uptimeSeconds: 86400 * 12 + 7200 },
  cpu: { usagePercent: 37.5, cores: 8, load1: 0.42, load5: 0.35, load15: 0.28 },
  memory: { totalBytes: 16 * GiB, availableBytes: 10 * GiB, usedBytes: 6 * GiB, cachedBytes: 2 * GiB, swapTotalBytes: 2 * GiB, swapUsedBytes: 0 },
  network: [
    { name: 'eth0', receiveBytesPerSecond: 256 * 1024, transmitBytesPerSecond: 64 * 1024 },
    { name: 'docker0', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
  ],
  disks: [{ mount: '/', filesystem: '/dev/vda1', totalBytes: 100 * GiB, usedBytes: 41 * GiB, availableBytes: 59 * GiB, usagePercent: 41 }],
  disksSampledAt: new Date().toISOString(),
})

const latestSubscription = (session: Session) => session.subscriptions.at(-1)
const activeHostIds = (sessions: Session[]) => sessions.filter(session => latestSubscription(session)?.enabled).map(session => session.hostId)
const panel = (page: Page) => page.getByRole('complementary', { name: '主机实时监控' })
const activePane = (page: Page) => page.locator('.terminal-pane.is-active:visible')
const monitorButton = (page: Page) => activePane(page).getByRole('button', { name: '监控', exact: true })

function sendSnapshot(session: Session, hostname = `server-${session.hostId}`, subscriptionId = latestSubscription(session)!.subscriptionId) {
  session.socket.send(JSON.stringify({ type: 'monitor', subscriptionId, status: 'ready', snapshot: snapshot(hostname) }))
}

async function openWorkspace(page: Page, options: { autoSnapshot?: boolean } = {}) {
  const sessions: Session[] = []
  const unexpectedRequests: string[] = []
  await page.addInitScript(initialHosts => {
    localStorage.setItem('token', 'terminal-monitor-fixture-token')
    localStorage.removeItem('mfa_setup_required')
    sessionStorage.setItem('dblClickHosts', JSON.stringify(initialHosts))
  }, hosts)
  await page.route('**/api/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (!path.startsWith('/api/')) return route.fallback()
    let data: unknown
    if (path === '/api/v1/system/config/security') data = { mfaEnforced: false }
    else if (path === '/api/v1/mfa/status') data = { isEnabled: true }
    else if (path === '/api/v1/system/config') data = { basic: { systemName: 'OpsHub' } }
    else if (path === '/api/v1/profile') data = { id: 42, username: 'terminal-monitor-test', roles: [{ code: 'admin', name: '管理员' }] }
    else if (path === '/api/v1/menus/user') data = []
    else if (path === '/api/v1/asset-groups/tree') data = [{ id: 1, name: '测试主机', children: [] }]
    else if (path === '/api/v1/hosts') data = { list: hosts }
    else if (path === '/api/v1/asset-permissions/user/host') data = { permissions: 127 }
    else if (/^\/api\/v1\/hosts\/\d+\/files$/.test(path)) data = { path: '/', files: [] }
    else if (/^\/api\/v1\/asset\/terminal\/\d+\/ticket$/.test(path) && request.method() === 'POST') {
      data = { ticket: 'monitor-test-ticket', path: path.replace('/ticket', ''), subprotocol: 'opshub-terminal' }
    } else {
      unexpectedRequests.push(`${request.method()} ${path}`)
      return route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } })
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.routeWebSocket(/\/api\/v1\/asset\/terminal\/\d+/, socket => {
    const url = new URL(socket.url())
    const session: Session = {
      hostId: Number(url.pathname.split('/').at(-1)), socket, subscriptions: [], input: [],
      sizes: [{ cols: Number(url.searchParams.get('cols')), rows: Number(url.searchParams.get('rows')) }],
    }
    sessions.push(session)
    socket.onMessage(message => {
      const text = message.toString()
      try {
        const payload = JSON.parse(text)
        if (payload.type === 'resize') {
          session.sizes.push({ cols: payload.cols, rows: payload.rows })
          return
        }
        if (payload.type === 'monitor_subscribe') {
          session.subscriptions.push(payload)
          if (payload.enabled && options.autoSnapshot !== false) sendSnapshot(session)
          return
        }
      } catch { /* Shell input is not a control message. */ }
      session.input.push(text)
    })
    socket.send(JSON.stringify({ type: 'status', status: 'ready' }))
    socket.send(Buffer.from(`\r\nConnected to test host ${session.hostId}\r\n$ `))
  })
  await page.goto('/terminal')
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(3)
  await expect.poll(() => sessions.length).toBe(3)
  sessions.sort((left, right) => left.hostId - right.hostId)
  expect(unexpectedRequests).toEqual([])
  return { sessions, unexpectedRequests }
}

async function openMonitor(page: Page) {
  if (!(await panel(page).isVisible())) await monitorButton(page).click()
  await expect(panel(page)).toBeVisible()
}

async function selectTab(page: Page, name: string) {
  const target = page.getByRole('tab', { name, exact: true })
  if (page.viewportSize()!.width >= 1024) return target.click()
  // Element Plus clips tabs on narrow viewports; its keyboard navigation
  // scrolls the selected tab into view without synthetic DOM clicks.
  const ids = await page.getByRole('tab').evaluateAll(tabs => tabs.map(tab => tab.id))
  const targetIndex = ids.indexOf((await target.getAttribute('id'))!)
  for (let step = 0; step < ids.length; step++) {
    const current = page.getByRole('tab', { selected: true })
    const currentIndex = ids.indexOf((await current.getAttribute('id'))!)
    if (currentIndex === targetIndex) return
    await current.press(currentIndex > targetIndex ? 'ArrowLeft' : 'ArrowRight')
  }
  await expect(target).toHaveAttribute('aria-selected', 'true')
}

async function chooseLayout(page: Page, name: string) {
  await page.locator('.layout-select .el-select__wrapper').click()
  await page.getByRole('option', { name, exact: true }).click()
}

async function setVisibility(page: Page, hidden: boolean) {
  // Headless Chromium does not consistently background tabs. Dispatch the
  // browser event with both visibility properties matching the target state.
  await page.evaluate(isHidden => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => isHidden })
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => isHidden ? 'hidden' : 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
  }, hidden)
}

test('宽屏默认展开当前主机监控，小屏手动开启且页面没有溢出', async ({ page }, testInfo) => {
  const { sessions } = await openWorkspace(page, { autoSnapshot: false })
  if (page.viewportSize()!.width >= 1440) {
    await expect(panel(page)).toBeVisible()
  } else {
    await expect(panel(page)).not.toBeVisible()
    expect(activeHostIds(sessions)).toEqual([])
    await openMonitor(page)
  }
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  // A minute of timestamped samples exercises the actual chart and produces
  // a useful visual artifact instead of a perpetual first-sample placeholder.
  const cpuSamples = [19, 22, 20, 24, 28, 27, 34, 30, 26, 31, 44, 39, 34, 38, 35, 33, 36, 41, 39, 37.5]
  const sampledAt = Date.now()
  for (const [index, usagePercent] of cpuSamples.entries()) {
    const metrics = snapshot('server-3')
    metrics.sampledAt = new Date(sampledAt - (cpuSamples.length - 1 - index) * 3000).toISOString()
    metrics.cpu.usagePercent = usagePercent
    metrics.network = [
      { name: 'eno1', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
      { name: 'eno2', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
      { name: 'eth0', receiveBytesPerSecond: 96 * 1024, transmitBytesPerSecond: 0 },
      { name: 'bond0', receiveBytesPerSecond: 0, transmitBytesPerSecond: 128 * 1024 },
      { name: 'docker0', receiveBytesPerSecond: 0, transmitBytesPerSecond: 0 },
    ]
    sessions[2].socket.send(JSON.stringify({ type: 'monitor', status: 'ready', subscriptionId: latestSubscription(sessions[2])!.subscriptionId, snapshot: metrics }))
  }
  await expect(panel(page)).toContainText('server-3')
  for (const content of ['Debian', 'CPU', '37.5', '内存', '网络', 'eth0', '磁盘']) {
    await expect(panel(page)).toContainText(content)
  }
  await expect(panel(page).locator('section h3')).toHaveText(['主机概况', '网络', 'CPU 与负载', '内存', '磁盘'])
  const network = panel(page).getByRole('region', { name: '网络', exact: true })
  const rows = network.locator('tbody tr')
  await expect(rows.locator('th')).toHaveText(['bond0', 'eth0'])
  await expect(rows.nth(0).locator('td')).toHaveText(['128.0 KiB/s', '0 B/s'])
  await expect(rows.nth(1).locator('td')).toHaveText(['0 B/s', '96.0 KiB/s'])
  await network.getByRole('button', { name: '查看全部 5 个网卡' }).click()
  await expect(rows.locator('th')).toHaveText(['eno1', 'eno2', 'eth0', 'bond0', 'docker0'])
  await network.getByRole('button', { name: '收起网卡' }).click()
  await expect(rows.locator('th')).toHaveText(['bond0', 'eth0'])
  await assertWithinViewport(panel(page))
  await assertNoHorizontalOverflow(page)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollHeight <= window.innerHeight)).toBe(true)
  await attachFullPageScreenshot(page, testInfo)
})

test('只订阅当前会话，切换主机和重新开启后拒绝迟到的旧数据', async ({ page }) => {
  const { sessions } = await openWorkspace(page, { autoSnapshot: false })
  await openMonitor(page)
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  const thirdSubscription = latestSubscription(sessions[2])!.subscriptionId
  expect(thirdSubscription).not.toBe('')
  sendSnapshot(sessions[2], 'third-host-before-switch')
  await expect(panel(page)).toContainText('third-host-before-switch')

  await selectTab(page, hosts[0].name)
  await expect.poll(() => activeHostIds(sessions)).toEqual([1])
  await expect(panel(page)).toContainText(hosts[0].ip)
  await expect(panel(page)).not.toContainText('third-host-before-switch')
  sendSnapshot(sessions[2], 'stale-third-host', thirdSubscription)
  sendSnapshot(sessions[0], 'wrong-subscription', thirdSubscription)
  sendSnapshot(sessions[0], 'first-host-current')
  await expect(panel(page)).toContainText('first-host-current')
  await expect(panel(page)).not.toContainText(/stale-third-host|wrong-subscription/)

  const firstSubscription = latestSubscription(sessions[0])!.subscriptionId
  await page.getByRole('button', { name: '关闭主机监控' }).click()
  await expect.poll(() => activeHostIds(sessions)).toEqual([])
  await openMonitor(page)
  await expect.poll(() => activeHostIds(sessions)).toEqual([1])
  expect(latestSubscription(sessions[0])!.subscriptionId).not.toBe(firstSubscription)
  sendSnapshot(sessions[0], 'first-host-reopened')
  sendSnapshot(sessions[0], 'stale-reopened-host', firstSubscription)
  await expect(panel(page)).toContainText('first-host-reopened')
  await expect(panel(page)).not.toContainText('stale-reopened-host')
})

test('折叠停止采样，文件和监控互斥，展开收起正确调整终端大小', async ({ page }) => {
  const { sessions, unexpectedRequests } = await openWorkspace(page)
  await openMonitor(page)
  await expect(panel(page)).toContainText('server-3')
  const monitorCols = sessions[2].sizes.at(-1)!.cols
  await page.getByRole('button', { name: '关闭主机监控' }).click()
  await expect(panel(page)).not.toBeVisible()
  await expect.poll(() => activeHostIds(sessions)).toEqual([])
  if (page.viewportSize()!.width >= 1440) {
    await expect.poll(() => sessions[2].sizes.at(-1)!.cols).toBeGreaterThan(monitorCols)
  }

  await activePane(page).getByRole('button', { name: '文件', exact: true }).click()
  await expect(activePane(page).locator('.file-panel-shell')).toBeVisible()
  await openMonitor(page)
  await expect(activePane(page).locator('.file-panel-shell')).not.toBeVisible()
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  // At narrow widths the monitor is an overlay with its own close button;
  // close it before accessing the terminal toolbar underneath.
  if (page.viewportSize()!.width < 1180) await page.getByRole('button', { name: '关闭主机监控' }).click()
  await activePane(page).getByRole('button', { name: '文件', exact: true }).click()
  await expect(panel(page)).not.toBeVisible()
  await expect(activePane(page).locator('.file-panel-shell')).toBeVisible()
  await expect.poll(() => activeHostIds(sessions)).toEqual([])
  await assertNoHorizontalOverflow(page)
  expect(unexpectedRequests).toEqual([])
  expect(sessions.every(session => session.input.length === 0)).toBe(true)
})

test('页面进入后台停止采样，回到前台创建新订阅', async ({ page }) => {
  const { sessions } = await openWorkspace(page, { autoSnapshot: false })
  await openMonitor(page)
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  const previousId = latestSubscription(sessions[2])!.subscriptionId
  sendSnapshot(sessions[2], 'before-background')
  await expect(panel(page)).toContainText('before-background')
  await setVisibility(page, true)
  await expect.poll(() => activeHostIds(sessions)).toEqual([])
  await setVisibility(page, false)
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  expect(latestSubscription(sessions[2])!.subscriptionId).not.toBe(previousId)
  sendSnapshot(sessions[2], 'foreground-current')
  sendSnapshot(sessions[2], 'background-stale', previousId)
  await expect(panel(page)).toContainText('foreground-current')
  await expect(panel(page)).not.toContainText('background-stale')
})

test('采集失败不显示伪造的零值也不影响输入，断连明确显示停止状态', async ({ page }) => {
  const { sessions } = await openWorkspace(page, { autoSnapshot: false })
  await openMonitor(page)
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  sessions[2].socket.send(JSON.stringify({
    type: 'monitor', subscriptionId: latestSubscription(sessions[2])!.subscriptionId,
    status: 'error', message: '监控采集暂不可用',
  }))
  await expect(panel(page)).toContainText('暂不可用')
  await expect(panel(page)).not.toContainText(/\b0(?:\.0)?%/)
  await expect(activePane(page).locator('.connection-label')).toHaveText('已连接')
  // Focusing the terminal directly also works when a narrow monitor overlays
  // part of its output; the monitoring failure must not disable shell input.
  await activePane(page).locator('.xterm-helper-textarea').pressSequentially('uptime')
  await expect.poll(() => sessions[2].input.join('')).toBe('uptime')
  sendSnapshot(sessions[2])
  await expect(panel(page)).toContainText('37.5')
  sessions[2].socket.close({ code: 1000, reason: 'fixture disconnect' })
  await expect(activePane(page).locator('.connection-label')).toHaveText('已断开')
  await expect(panel(page)).toContainText('已断开')
})

test('分屏默认收起，手动开启后仅跟随当前选中的窗口', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  await chooseLayout(page, '左右分屏')
  await expect(panel(page)).not.toBeVisible()
  await expect.poll(() => activeHostIds(sessions)).toEqual([])
  await expect(page.locator('.terminal-pane:visible')).toHaveCount(2)
  await openMonitor(page)
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  await expect(panel(page)).toHaveCount(1)
  const otherPane = page.locator('.terminal-pane:visible:not(.is-active)')
  const otherHost = await otherPane.locator('.active-host-name').textContent()
  const otherHostId = hosts.find(host => host.name === otherHost)!.id
  // Selecting an inactive pane through its monitor button must preserve the
  // open panel. Pointer/focus handlers must not first activate the pane and
  // make the subsequent click look like a request to close its monitor.
  const otherMonitor = otherPane.getByRole('button', { name: '监控', exact: true })
  if (page.viewportSize()!.width >= 1180) await otherMonitor.click()
  else await otherMonitor.press('Enter')
  await expect.poll(() => activeHostIds(sessions)).toEqual([otherHostId])
  await expect(panel(page)).toContainText(`server-${otherHostId}`)
  await expect(panel(page)).toHaveCount(1)
  await page.locator('.terminal-pane:visible:not(.is-active) .xterm-helper-textarea').focus()
  await expect.poll(() => activeHostIds(sessions)).toEqual([3])
  await expect(panel(page)).toContainText('server-3')
  await assertWithinViewport(panel(page))
  await assertNoHorizontalOverflow(page)
})
