import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'

const runtimeErrors = new WeakMap<Page, string[]>()
test.beforeEach(({ page }) => {
  const errors: string[] = []
  runtimeErrors.set(page, errors)
  page.on('pageerror', error => errors.push(error.message))
})
test.afterEach(({ page }) => expect(runtimeErrors.get(page)).toEqual([]))

const hosts = [197, 195, 196, 198].map((suffix, index) => ({
  id: index + 1,
  name: `192.0.2.${suffix}`,
  ip: `192.0.2.${suffix}`,
  port: 22,
  groupId: 1,
  osType: 'linux',
  managementMode: 'ssh',
  status: 1,
}))

interface Session {
  hostId: number
  socket: WebSocketRoute
  input: string[]
  sizes: { cols: number; rows: number }[]
  output: (text: string) => void
}

async function openWorkspace(page: Page, options: { autoReady?: boolean } = {}) {
  const sessions: Session[] = []
  const unexpectedRequests: string[] = []
  await page.addInitScript(initialHosts => {
    localStorage.setItem('token', 'terminal-fixture-token')
    localStorage.removeItem('mfa_setup_required')
    if (!sessionStorage.getItem('terminal-fixture-initialized')) {
      sessionStorage.setItem('dblClickHosts', JSON.stringify(initialHosts))
      sessionStorage.setItem('terminal-fixture-initialized', 'true')
    }
  }, hosts.slice(0, 3))
  await page.route('**/api/**', async route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (!path.startsWith('/api/')) {
      await route.fallback()
      return
    }
    let data: unknown
    if (path === '/api/v1/system/config/security') data = { mfaEnforced: false }
    else if (path === '/api/v1/mfa/status') data = { isEnabled: true }
    else if (path === '/api/v1/system/config') data = { basic: { systemName: 'OpsHub' } }
    else if (path === '/api/v1/profile') data = { id: 42, username: 'terminal-test', roles: [{ code: 'admin', name: '管理员' }] }
    else if (path === '/api/v1/menus/user') data = []
    else if (path === '/api/v1/asset-groups/tree') data = [{ id: 1, name: '测试主机', children: [] }]
    else if (path === '/api/v1/hosts') data = { list: hosts }
    else if (path === '/api/v1/asset-permissions/user/host') data = { permissions: 127 }
    else if (/^\/api\/v1\/hosts\/\d+\/files$/.test(path)) data = { path: '/', files: [] }
    else if (/^\/api\/v1\/asset\/terminal\/\d+\/ticket$/.test(path) && request.method() === 'POST') {
      data = { ticket: 'test-ticket', path: path.replace('/ticket', ''), subprotocol: 'opshub-terminal' }
    } else {
      unexpectedRequests.push(`${request.method()} ${path}`)
      await route.fulfill({ status: 404, json: { code: 404, message: 'Unmocked request' } })
      return
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.routeWebSocket(/\/api\/v1\/asset\/terminal\/\d+/, socket => {
    const url = new URL(socket.url())
    const session: Session = {
      hostId: Number(url.pathname.split('/').at(-1)), socket, input: [],
      output: text => socket.send(Buffer.from(text)),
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
        if (payload.type === 'monitor_subscribe') return
      } catch { /* Terminal input is normally not JSON. */ }
      session.input.push(text)
    })
    if (options.autoReady !== false) {
      socket.send(JSON.stringify({ type: 'status', status: 'ready' }))
      session.output(`\r\nConnected to test host ${session.hostId}\r\n$ `)
    }
  })
  await page.goto('/terminal')
  if (options.autoReady !== false) await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(3)
  await expect.poll(() => sessions.length).toBe(3)
  expect(sessions).toHaveLength(3)
  // Ticket requests run concurrently. Browser WebSocket arrival order is not
  // the tab/host order; keep fixture assertions keyed to their intended hosts.
  sessions.sort((left, right) => left.hostId - right.hostId)
  return { sessions, unexpectedRequests }
}

const activeInput = (page: Page) => page.locator('.terminal-pane.is-active:visible .xterm-helper-textarea')
const syncSwitch = (page: Page) => page.getByRole('switch', { name: '同步输入' })
const toggleSync = (page: Page) => page.locator('.broadcast-controls .el-switch').click()
const status = (page: Page) => page.locator('.broadcast-status')
const received = (sessions: Session[]) => sessions.map(session => session.input.join(''))
const clearInput = (sessions: Session[]) => sessions.forEach(session => { session.input.length = 0 })
const pasteDialog = (page: Page) => page.getByRole('dialog', { name: '确认多行粘贴' })

async function dispatchPaste(page: Page, text: string) {
  await activeInput(page).evaluate((element, value) => {
    const clipboardData = new DataTransfer()
    clipboardData.setData('text/plain', value)
    element.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
  }, text)
}

async function selectTab(page: Page, name: string) {
  const target = page.getByRole('tab', { name, exact: true })
  if (page.viewportSize()!.width >= 1024) {
    await target.click()
    return
  }
  // Element Plus scrolls a narrow tab strip with transforms. Use its keyboard
  // navigation instead of clicking a tab that is clipped outside the strip.
  const tabIds = await page.getByRole('tab').evaluateAll(tabs => tabs.map(tab => tab.id))
  const targetIndex = tabIds.indexOf((await target.getAttribute('id'))!)
  for (let step = 0; step < tabIds.length; step++) {
    const currentId = await page.getByRole('tab', { selected: true }).getAttribute('id')
    const currentIndex = tabIds.indexOf(currentId!)
    if (currentIndex === targetIndex) return
    const current = page.locator(`[id="${currentId}"]`)
    await current.press(currentIndex > targetIndex ? 'ArrowLeft' : 'ArrowRight')
    await expect(current).toHaveAttribute('aria-selected', 'false')
  }
  await expect(target).toHaveAttribute('aria-selected', 'true')
}

test('同步输入只发送一次，关闭后恢复当前会话，粘贴和中文输入也同步', async ({ page }) => {
  const { sessions, unexpectedRequests } = await openWorkspace(page)
  await expect(syncSwitch(page)).not.toBeChecked()
  await activeInput(page).pressSequentially('local')
  await expect.poll(() => received(sessions)).toEqual(['', '', 'local'])
  clearInput(sessions)

  await toggleSync(page)
  await expect(status(page)).toHaveText('同步输入中 · 3 个会话')
  await expect(page.locator('.broadcast-tab-badge')).toHaveCount(3)
  await activeInput(page).pressSequentially('free -h')
  await activeInput(page).press('Enter')
  await activeInput(page).press('Backspace')
  await activeInput(page).press('Control+c')
  await activeInput(page).press('ArrowUp')
  await expect.poll(() => received(sessions)).toEqual(Array(3).fill('free -h\r\x7f\x03\x1b[A'))

  clearInput(sessions)
  // Different shell paste modes must be respected independently by each tab.
  sessions[0].output('\x1b[?2004h\x1b[6n')
  await expect.poll(() => sessions[0].input.some(text => /\x1b\[\d+;\d+R/.test(text))).toBe(true)
  clearInput(sessions)
  await dispatchPaste(page, 'echo hello\r\n')
  const dialog = pasteDialog(page)
  await expect(dialog.getByText('内容末尾带换行。', { exact: false })).toBeVisible()
  expect(received(sessions)).toEqual(['', '', ''])
  await dialog.getByRole('button', { name: '粘贴到 3 个会话' }).click()
  await expect(dialog).toBeHidden()
  await expect.poll(() => received(sessions)).toEqual(['\x1b[200~echo hello\r\x1b[201~', 'echo hello\r', 'echo hello\r'])

  clearInput(sessions)
  await activeInput(page).evaluate(element => {
    const textarea = element as HTMLTextAreaElement
    textarea.value = ''
    textarea.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true }))
    textarea.value = '中文测试'
    textarea.dispatchEvent(new CompositionEvent('compositionupdate', { data: '中文测试', bubbles: true }))
    textarea.dispatchEvent(new InputEvent('input', { inputType: 'insertCompositionText', data: '中文测试', isComposing: true, bubbles: true }))
    textarea.dispatchEvent(new CompositionEvent('compositionend', { data: '中文测试', bubbles: true }))
  })
  await expect.poll(() => received(sessions)).toEqual(Array(3).fill('中文测试'))

  clearInput(sessions)
  await toggleSync(page)
  await selectTab(page, hosts[0].name)
  await activeInput(page).pressSequentially('single')
  await expect.poll(() => received(sessions)).toEqual(['single', '', ''])
  expect(unexpectedRequests).toEqual([])
})

test('终端快捷键区分复制和中断，编辑多行中文后确认只发一次，取消零发送', async ({ page }) => {
  const { sessions, unexpectedRequests } = await openWorkspace(page)
  const payloads = () => sessions.map(session => session.input)
  const modifier = process.platform === 'darwin' ? 'Meta' : 'Control'
  const selection = '复制验证'
  const pastedText = 'echo 你好\n  echo 第二行\n  echo 待删行\n'
  const editedText = 'echo 已编辑\n  echo 第二行'
  const sessionText = editedText.replace(/\n/g, '\r')
  const dialog = pasteDialog(page)

  await toggleSync(page)
  await page.getByRole('button', { name: '目标会话：3 个' }).click()
  await page.locator('.broadcast-target-list .el-checkbox').filter({ hasText: hosts[1].name }).click()
  await page.locator('#terminal-broadcast-label').click()
  await expect(status(page)).toHaveText('同步输入中 · 2 个会话')
  await activeInput(page).press('Control+c')
  await expect.poll(payloads).toEqual([['\x03'], [], ['\x03']])
  clearInput(sessions)

  // Exercise the browser clipboard via real keystrokes on ordinary HTTP.
  await page.evaluate(() => {
    const probe = document.createElement('textarea')
    probe.id = 'clipboard-probe'
    probe.style.cssText = 'position: fixed; bottom: 0; left: 0; width: 1px; height: 1px; opacity: 0;'
    document.body.append(probe)
  })
  const clipboard = page.locator('#clipboard-probe')
  await clipboard.fill(pastedText)
  await clipboard.press(`${modifier}+a`)
  await clipboard.press(`${modifier}+c`)
  await clipboard.fill('')

  sessions[2].output(`\r\n${selection}\r\n`)
  await activeInput(page).press('Control+f')
  await page.getByRole('textbox', { name: '查找终端输出' }).fill(selection)
  await expect(page.locator('.search-result')).toHaveText('1 / 1')
  await expect(page.locator('.terminal-pane.is-active .xterm-selection > div').first()).toBeVisible()
  await activeInput(page).press(`${modifier}+c`)
  await clipboard.press(`${modifier}+v`)
  await expect(clipboard).toHaveValue(selection)
  expect(payloads()).toEqual([[], [], []])

  await activeInput(page).press(`${modifier}+v`)
  await expect.poll(payloads).toEqual([[selection], [], [selection]])
  await expect(dialog).toBeHidden()
  clearInput(sessions)

  await clipboard.fill(pastedText)
  await clipboard.press(`${modifier}+a`)
  await clipboard.press(`${modifier}+c`)
  sessions[0].output('\x1b[?2004h\x1b[6n')
  await expect.poll(() => sessions[0].input.some(text => /\x1b\[\d+;\d+R/.test(text))).toBe(true)
  clearInput(sessions)
  await activeInput(page).press(`${modifier}+v`)
  await expect(dialog).toBeVisible()
  const targets = dialog.getByRole('list', { name: '粘贴目标会话' })
  await expect(targets.getByRole('listitem')).toHaveCount(2)
  await expect(targets.getByText(hosts[0].name, { exact: true })).toBeVisible()
  await expect(targets.getByText(hosts[2].name, { exact: true })).toBeVisible()
  await expect(targets.getByText(`${hosts[0].ip}:22`, { exact: true })).toBeVisible()
  await expect(targets.getByText(`${hosts[2].ip}:22`, { exact: true })).toBeVisible()
  const editor = dialog.getByRole('textbox', { name: '待粘贴内容' })
  const cancel = dialog.getByRole('button', { name: '取消', exact: true })
  await expect(cancel).toBeFocused()
  await expect(editor).toHaveValue(pastedText)
  await editor.click()
  await editor.fill('echo 取消后丢弃')
  await editor.press('End')
  await editor.press('Enter')
  await expect(editor).toHaveValue('echo 取消后丢弃\n')
  expect(payloads()).toEqual([[], [], []])
  await cancel.click()
  await expect(dialog).toBeHidden()
  expect(payloads()).toEqual([[], [], []])

  await activeInput(page).press(`${modifier}+v`)
  await expect(editor).toHaveValue(pastedText)
  const confirm = dialog.getByRole('button', { name: '粘贴到 2 个会话' })
  await editor.fill('')
  await expect(confirm).toBeDisabled()
  await editor.fill(editedText)
  await expect(dialog.getByText('内容末尾带换行。', { exact: false })).toBeHidden()
  expect(payloads()).toEqual([[], [], []])
  await confirm.click()
  await expect(dialog).toBeHidden()
  await expect.poll(payloads).toEqual([[`\x1b[200~${sessionText}\x1b[201~`], [], [sessionText]])

  await toggleSync(page)
  await expect(syncSwitch(page)).not.toBeChecked()
  clearInput(sessions)
  await activeInput(page).press(`${modifier}+v`)
  await expect(dialog.getByRole('button', { name: '粘贴到 1 个会话' })).toBeVisible()
  await editor.fill('echo 用 Esc 取消')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  expect(payloads()).toEqual([[], [], []])
  await activeInput(page).press(`${modifier}+v`)
  await expect(editor).toHaveValue(pastedText)
  await dialog.getByRole('button', { name: '粘贴到 1 个会话' }).click()
  await expect.poll(payloads).toEqual([[], [], [pastedText.replace(/\n/g, '\r')]])
  expect(unexpectedRequests).toEqual([])
})

test('可选择目标，断线自动移除，新打开的会话不会自动加入', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  await toggleSync(page)
  await page.getByRole('button', { name: '目标会话：3 个' }).click()
  await page.locator('.broadcast-target-list .el-checkbox').filter({ hasText: hosts[1].name }).click()
  await expect(page.getByRole('checkbox', { name: new RegExp(hosts[1].name) })).not.toBeChecked()
  await page.locator('#terminal-broadcast-label').click()
  await activeInput(page).pressSequentially('selected')
  await expect.poll(() => received(sessions)).toEqual(['selected', '', 'selected'])

  await showHosts(page)
  await page.locator('.tree-node').filter({ hasText: hosts[3].name }).dblclick()
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(4)
  if (page.viewportSize()!.width < 768) await page.getByRole('button', { name: '收起主机侧栏' }).click()
  await expect(status(page)).toContainText('2 个会话 · 当前标签未参与同步')
  clearInput(sessions)
  await activeInput(page).pressSequentially('new')
  await expect.poll(() => received(sessions)).toEqual(['', '', '', 'new'])

  await page.getByRole('button', { name: '目标会话：2 个' }).click()
  await page.getByRole('button', { name: '全选已连接' }).click()
  await page.locator('#terminal-broadcast-label').click()
  await expect(status(page)).toHaveText('同步输入中 · 4 个会话')
  sessions[1].socket.close({ code: 1000, reason: 'fixture disconnect' })
  await expect(status(page)).toHaveText('同步输入中 · 3 个会话')
  await expect(page.getByText(`${hosts[1].name} 已断开，已移出同步会话`, { exact: true })).toBeVisible()
  clearInput(sessions)
  await activeInput(page).pressSequentially('online')
  await expect.poll(() => received(sessions)).toEqual(['online', '', 'online', 'online'])

  // Closing a background tab must preserve the active source and target set.
  const backgroundTab = page.getByRole('tab', { name: `${hosts[0].name} 同步`, exact: true })
  if (page.viewportSize()!.width >= 1024) {
    await backgroundTab.hover()
    await backgroundTab.locator('.is-icon-close').click()
  } else {
    await backgroundTab.press('Delete')
  }
  await expect(status(page)).toHaveText('同步输入中 · 2 个会话')
  await expect(page.getByRole('tab', { name: `${hosts[3].name} 同步`, exact: true })).toHaveAttribute('aria-selected', 'true')
})

test('终端自动应答只回到来源会话，切换标签和调整尺寸不会广播', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  await toggleSync(page)
  for (let index = 0; index < sessions.length; index++) {
    clearInput(sessions)
    sessions[index].output('\x1b[6n\x1b[c\x1b]10;?\x07')
    await expect.poll(() => sessions[index].input.length).toBeGreaterThanOrEqual(3)
    expect(sessions.filter((_, i) => i !== index).every(session => session.input.length === 0)).toBe(true)
  }

  clearInput(sessions)
  await selectTab(page, `${hosts[0].name} 同步`)
  await activeInput(page).press('Control+c')
  await expect.poll(() => received(sessions)).toEqual(Array(3).fill('\x03'))
  clearInput(sessions)
  const sizesBefore = sessions.map(session => session.sizes.length)
  const viewport = page.viewportSize()!
  await page.setViewportSize({ width: viewport.width, height: viewport.height - 120 })
  await expect.poll(() => sessions[0].sizes.length).toBeGreaterThan(sizesBefore[0])
  expect(sessions[1].sizes.length).toBe(sizesBefore[1])
  expect(sessions[2].sizes.length).toBe(sizesBefore[2])
  expect(received(sessions)).toEqual(['', '', ''])
})

test('发送失败不阻断其他会话，也不会自动重试或重新加入同步', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  await page.evaluate(() => {
    const send = WebSocket.prototype.send
    WebSocket.prototype.send = function (data) {
      if (new URL(this.url).pathname.endsWith('/terminal/2') && data === 'x') throw new Error('fixture send failure')
      send.call(this, data)
    }
  })
  await toggleSync(page)
  await activeInput(page).pressSequentially('x')
  await expect.poll(() => received(sessions)).toEqual(['x', '', 'x'])
  await expect(status(page)).toHaveText('同步输入中 · 2 个会话')
  await expect(page.getByText(`${hosts[1].name} 输入发送失败，请检查连接；本次输入不会自动重发`, { exact: true })).toBeVisible()
  await activeInput(page).pressSequentially('y')
  await expect.poll(() => received(sessions)).toEqual(['xy', '', 'xy'])
})

test('工作区铺满导航下方，历史输出和文件面板不撑高外层', async ({ page }, testInfo) => {
  const { sessions, unexpectedRequests } = await openWorkspace(page)
  sessions[2].output(Array.from({ length: 150 }, (_, i) => `output line ${i}\r\n`).join('') + '$ ')

  const assertFits = async () => {
    await expect.poll(() => page.evaluate(() => {
      const main = document.querySelector('.el-main')!
      const workspace = document.querySelector('.terminal-page')!
      const pane = [...document.querySelectorAll<HTMLElement>('.terminal-pane')].find(el => el.offsetHeight > 0)!
      const terminal = pane.querySelector('.xterm-screen')!
      const header = document.querySelector('.el-header')!
      const root = document.documentElement
      return {
        outerScroll: root.scrollHeight > window.innerHeight || document.body.scrollHeight > window.innerHeight,
        mainScroll: main.scrollHeight > main.clientHeight,
        horizontalScroll: root.scrollWidth > window.innerWidth,
        top: Math.abs(workspace.getBoundingClientRect().top - header.getBoundingClientRect().bottom) < 1,
        bottom: Math.abs(workspace.getBoundingClientRect().bottom - window.innerHeight) < 1,
        terminalFits: terminal.getBoundingClientRect().bottom <= window.innerHeight,
        rootOverflow: getComputedStyle(root).overflowY,
      }
    })).toEqual({ outerScroll: false, mainScroll: false, horizontalScroll: false, top: true, bottom: true, terminalFits: true, rootOverflow: 'hidden' })
  }
  await assertFits()
  const renderedRows = page.locator('.terminal-pane.is-active:visible .xterm-rows')
  await expect(renderedRows).toContainText('output line 149')
  const bottomRows = await renderedRows.textContent()
  await page.locator('.terminal-pane.is-active:visible .xterm-screen').hover()
  await page.mouse.wheel(0, -800)
  await expect.poll(() => renderedRows.textContent()).not.toBe(bottomRows)
  await assertFits()
  const initialCols = sessions[2].sizes.at(-1)!.cols
  await page.locator('.terminal-pane.is-active:visible').getByRole('button', { name: '文件', exact: true }).click()
  await expect(page.locator('.terminal-pane.is-active:visible .file-panel-shell')).toBeVisible()
  await assertFits()
  if (page.viewportSize()!.width > 1180) {
    await expect.poll(() => sessions[2].sizes.at(-1)!.cols).toBeLessThan(initialCols)
  }
  await page.locator('.terminal-pane.is-active:visible').getByRole('button', { name: '文件', exact: true }).click()
  await toggleSync(page)
  await assertFits()
  await page.screenshot({ path: testInfo.outputPath('terminal-workspace.png') })
  expect(unexpectedRequests).toEqual([])

  // The global scroll override must be removed during client-side navigation.
  await page.evaluate(() => {
    window.history.pushState({}, '', '/profile')
    window.dispatchEvent(new PopStateEvent('popstate'))
  })
  await expect(page.getByRole('dialog', { name: '离开 Web 终端？' })).toBeVisible()
  await page.getByRole('button', { name: '离开并关闭连接' }).click()
  await expect(page.locator('html')).not.toHaveClass(/viewport-workspace/)
})

async function chooseLayout(page: Page, name: string) {
  await page.locator('.layout-select .el-select__wrapper').click()
  await page.getByRole('option', { name, exact: true }).click()
}

async function showHosts(page: Page) {
  if (await page.getByRole('button', { name: '展开主机侧栏' }).isVisible()) await page.getByRole('button', { name: '展开主机侧栏' }).click()
  const group = page.getByRole('treeitem', { name: /^测试主机/ }).locator('.el-tree-node__expand-icon').first()
  if (!(await group.getAttribute('class'))?.includes('expanded')) await group.click()
}

async function hideHostsOnMobile(page: Page) {
  if (page.viewportSize()!.width < 768 && await page.getByRole('button', { name: '收起主机侧栏' }).isVisible()) {
    await page.getByRole('button', { name: '收起主机侧栏' }).click()
  }
}

test('SSH 就绪前禁用输入，错误可见，指纹确认只发给对应会话', async ({ page }) => {
  const { sessions } = await openWorkspace(page, { autoReady: false })
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(0)
  await expect(syncSwitch(page)).toBeDisabled()
  // Even SSH output containing a JSON-looking string cannot spoof readiness.
  sessions[2].output(JSON.stringify({ type: 'status', status: 'ready' }))
  await activeInput(page).pressSequentially('must-not-send')
  expect(received(sessions)).toEqual(['', '', ''])
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(0)
  sessions[2].socket.send(JSON.stringify({ type: 'status', status: 'host_key', fingerprint: 'SHA256:current', previousFingerprint: 'SHA256:old' }))
  await expect(page.getByText('主机指纹已变更')).toBeVisible()
  await expect(page.getByText('原指纹：SHA256:old')).toBeVisible()
  await page.getByRole('button', { name: '已核对，信任新指纹' }).click()
  await expect.poll(() => received(sessions)).toEqual(['', '', JSON.stringify({ type: 'host_key_response', fingerprint: 'SHA256:current', accept: true })])
  clearInput(sessions)
  sessions[2].socket.send(JSON.stringify({ type: 'status', status: 'error', message: 'SSH 身份认证失败' }))
  await expect(page.locator('.terminal-pane.is-active .connection-error')).toHaveText('SSH 身份认证失败')
  await expect(page.getByRole('button', { name: '重新连接' })).toBeVisible()
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(0)
  // A late ticket/socket result from a cancelled attempt cannot replace a retry.
  await page.getByRole('button', { name: '重新连接' }).click()
  await expect.poll(() => sessions.length).toBe(4)
  await page.getByRole('button', { name: '取消连接', exact: true }).click()
  sessions[3].socket.send(JSON.stringify({ type: 'status', status: 'ready' }))
  await expect(page.locator('.terminal-pane.is-active .connection-label')).toHaveText('已断开')
})

test('断线原地重连保留历史，不恢复同步目标，不重发历史命令', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  sessions[2].output('\r\nHISTORY-BEFORE-RECONNECT\r\n')
  await toggleSync(page)
  await activeInput(page).pressSequentially('previous-command')
  await expect.poll(() => received(sessions)).toEqual(Array(3).fill('previous-command'))
  clearInput(sessions)
  await dispatchPaste(page, 'pending-command\r')
  await expect(pasteDialog(page)).toBeVisible()
  sessions[2].socket.close()
  await expect(pasteDialog(page)).toBeHidden()
  await expect(page.getByText('粘贴目标会话已变化，请重新粘贴', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '重新连接' }).click()
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(3)
  await expect.poll(() => sessions.length).toBe(4)
  await expect(status(page)).toContainText('2 个会话 · 当前标签未参与同步')
  expect(received(sessions)).toEqual(['', '', '', ''])
  await activeInput(page).pressSequentially('after')
  await expect.poll(() => received(sessions)).toEqual(['', '', '', 'after'])
  await page.getByRole('button', { name: '搜索终端内容' }).click()
  await page.getByRole('textbox', { name: '查找终端输出' }).fill('HISTORY-BEFORE-RECONNECT')
  await expect(page.locator('.search-result')).toHaveText('1 / 1')
})

test('连续方向键保持标签焦点，同主机重新开窗编号唯一并支持重命名', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  const controls = await page.getByRole('tab', { selected: true }).getAttribute('aria-controls')
  await expect(page.locator(`[id="${controls}"]`)).toHaveCount(1)
  await expect(page.getByRole('tabpanel', { name: hosts[2].name, exact: true })).toBeVisible()
  await page.getByRole('tab', { selected: true }).focus()
  await page.keyboard.press('ArrowLeft')
  await expect(page.getByRole('tab', { selected: true })).toBeFocused()
  await page.keyboard.press('ArrowLeft')
  await expect(page.getByRole('tab', { selected: true })).toBeFocused()
  await page.keyboard.press('ArrowRight')
  expect(received(sessions)).toEqual(['', '', ''])
  await page.keyboard.press('Enter')
  await expect(activeInput(page)).toBeFocused()
  await showHosts(page)
  await page.locator('.tree-node').filter({ hasText: hosts[0].name }).dblclick()
  await expect(page.getByRole('tab', { name: `${hosts[0].name} (2)`, exact: true })).toBeVisible()
  await page.getByRole('tab', { name: hosts[0].name, exact: true }).press('Delete')
  await page.locator('.tree-node').filter({ hasText: hosts[0].name }).dblclick()
  await hideHostsOnMobile(page)
  await expect(page.getByRole('tab', { name: `${hosts[0].name} (2)`, exact: true })).toHaveCount(1)
  await expect(page.getByRole('tab', { name: `${hosts[0].name} (3)`, exact: true })).toHaveCount(1)
  await page.locator('.terminal-pane.is-active').getByRole('button', { name: '会话操作' }).click()
  await page.getByRole('menuitem', { name: '重命名会话' }).click()
  const dialog = page.getByRole('dialog', { name: '重命名会话' })
  await dialog.getByRole('textbox').fill('生产环境 · 节点一')
  await dialog.getByRole('button', { name: '保存' }).click()
  await expect(page.getByRole('tab', { name: '生产环境 · 节点一', exact: true })).toHaveCount(1)
})

test('分屏复用会话，当前面板输入独立，整行发送尊重目标和各自粘贴模式', async ({ page }, testInfo) => {
  const { sessions } = await openWorkspace(page)
  const pageErrors: string[] = []
  page.on('pageerror', error => pageErrors.push(error.message))
  await chooseLayout(page, '四宫格')
  await expect(page.locator('.terminal-pane:visible')).toHaveCount(3)
  await page.locator('.terminal-pane[data-tab-id="2"] .xterm-helper-textarea').pressSequentially('pane-one')
  await expect.poll(() => received(sessions)).toEqual(['pane-one', '', ''])
  clearInput(sessions)
  await chooseLayout(page, '左右分屏')
  await expect(page.locator('.terminal-pane:visible')).toHaveCount(2)
  await chooseLayout(page, '上下分屏')
  await expect(page.locator('.terminal-pane:visible')).toHaveCount(2)
  await chooseLayout(page, '四宫格')
  expect(sessions).toHaveLength(3)
  // Choose targets before enabling broadcast; command sending is independent.
  await page.getByRole('button', { name: '目标会话：0 个' }).click()
  await page.locator('.broadcast-target-list .el-checkbox').filter({ hasText: hosts[0].name }).click()
  await page.locator('.broadcast-target-list .el-checkbox').filter({ hasText: hosts[2].name }).click()
  await page.locator('#terminal-broadcast-label').click()
  await expect(syncSwitch(page)).not.toBeChecked()
  sessions[0].output('\x1b[?2004h\x1b[6n')
  await expect.poll(() => sessions[0].input.length).toBeGreaterThan(0)
  clearInput(sessions)
  await page.getByRole('button', { name: '命令栏', exact: true }).click()
  await page.locator('.command-bar-controls .el-select__wrapper').click()
  await page.getByRole('option', { name: '选中会话（2）' }).click()
  const draft = page.getByRole('textbox', { name: '待发送命令' })
  await draft.fill('echo 完整命令')
  expect(received(sessions)).toEqual(['', '', ''])
  await draft.press('Enter')
  await expect.poll(() => received(sessions)).toEqual(['\x1b[200~echo 完整命令\x1b[201~\r', '', 'echo 完整命令\r'])
  await expect(draft).toHaveValue('')
  clearInput(sessions)
  // Turning realtime sync on preserves the previously chosen target set.
  await toggleSync(page)
  await expect(status(page)).toHaveText('同步输入中 · 2 个会话')
  await draft.fill('second')
  await page.getByRole('button', { name: '发送命令', exact: true }).click()
  await expect.poll(() => received(sessions)).toEqual(['\x1b[200~second\x1b[201~\r', '', 'second\r'])
  expect(sessions).toHaveLength(3)
  expect(pageErrors).toEqual([])
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollHeight <= innerHeight && document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: testInfo.outputPath('terminal-split-command.png') })
})

test('搜索、缩放、侧栏折叠和导出保持输入与连接不变', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  sessions[2].output('\r\nneedle 第一处\r\n中文第二行\r\nneedle 第二处\r\n')
  await activeInput(page).press('Control+f')
  await expect(page.getByRole('textbox', { name: '查找终端输出' })).toBeFocused()
  await page.getByRole('textbox', { name: '查找终端输出' }).fill('needle')
  await expect(page.locator('.search-result')).toHaveText('1 / 2')
  await page.getByRole('button', { name: '下一个匹配' }).click()
  await expect(page.locator('.search-result')).toHaveText('2 / 2')
  await page.getByRole('button', { name: '关闭终端搜索' }).click()
  const oldCols = sessions[2].sizes.at(-1)!.cols
  await page.getByRole('button', { name: '放大终端字体' }).click()
  await expect.poll(() => sessions[2].sizes.at(-1)!.cols).toBeLessThan(oldCols)
  await page.getByRole('button', { name: '缩小终端字体' }).click()
  await expect.poll(() => sessions[2].sizes.at(-1)!.cols).toBe(oldCols)
  const initiallyHidden = await page.getByRole('button', { name: '展开主机侧栏' }).isVisible()
  await page.getByRole('button', { name: initiallyHidden ? '展开主机侧栏' : '收起主机侧栏' }).click()
  await page.getByRole('button', { name: initiallyHidden ? '收起主机侧栏' : '展开主机侧栏' }).click()
  await page.locator('.terminal-pane.is-active').getByRole('button', { name: '会话操作' }).click()
  const downloadPromise = page.waitForEvent('download')
  await page.getByRole('menuitem', { name: '导出当前缓冲区' }).click()
  const download = await downloadPromise
  const stream = await download.createReadStream()
  const chunks: Buffer[] = []
  for await (const chunk of stream!) chunks.push(Buffer.from(chunk))
  const content = Buffer.concat(chunks).toString('utf8')
  expect(content).toContain('needle 第一处')
  expect(content).toContain('中文第二行')
  expect(received(sessions)).toEqual(['', '', ''])
  expect(sessions).toHaveLength(3)
})

test('离开可取消，刷新有保护，保存的会话需手动恢复且不会恢复同步', async ({ page }) => {
  const { sessions } = await openWorkspace(page)
  await toggleSync(page)
  await page.evaluate(() => {
    window.history.pushState({}, '', '/profile')
    window.dispatchEvent(new PopStateEvent('popstate'))
  })
  await page.getByRole('button', { name: '留在终端' }).click()
  await expect(page.locator('.terminal-page')).toBeVisible()
  expect(sessions).toHaveLength(3)
  expect(await page.evaluate(() => {
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  })).toBe(true)
  // Reload a page that has retained the per-user metadata, accepting the native
  // browser prompt. No session is silently reconnected or re-added to sync.
  await page.evaluate(() => window.history.replaceState({}, '', '/terminal'))
  page.once('dialog', dialog => dialog.accept())
  await page.reload()
  await expect(page.getByText('上次打开了 3 个会话')).toBeVisible()
  expect(sessions).toHaveLength(3)
  await page.getByRole('button', { name: '恢复会话', exact: true }).click()
  await expect(page.locator('.tab-label .status-dot.online')).toHaveCount(3)
  await expect.poll(() => sessions.length).toBe(6)
  await expect(syncSwitch(page)).not.toBeChecked()
  await expect(page.getByRole('button', { name: '目标会话：0 个' })).toBeVisible()
})
