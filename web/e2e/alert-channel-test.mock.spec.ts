import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const base = '/api/v1/plugins/monitor/alerts/channels'

async function setup(page: Page) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  await page.route('**/api/v1/profile', route => route.fulfill({
    json: { code: 0, data: { ...mockUser, roles: [{ code: 'admin' }] } },
  }))
  await page.route('**/api/v1/menus/user', route => route.fulfill({
    json: { code: 0, data: [{ ID: 100, name: '告警通道', path: '/monitor/alert-channels', status: 1, visible: 1 }] },
  }))

  const state = { reject: false, sends: [] as { path: string; body: unknown }[] }
  await page.route(url => url.pathname === base || url.pathname.startsWith(base + '/'), async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path === base && req.method() === 'GET') {
      return route.fulfill({ json: { code: 0, data: [
        { id: 9, name: '飞书模拟群', channelType: 'feishu', enabled: true, config: '{"feishuWebhook":"https://example.test/webhook/example"}' },
        { id: 10, name: '邮件模拟通道', channelType: 'email', enabled: true, config: '{"smtpHost":"smtp.example.test","smtpPort":465}' },
      ] } })
    }
    if (path.endsWith('/test') && req.method() === 'POST') {
      state.sends.push({ path, body: req.postDataJSON() })
      if (state.reject) {
        return route.fulfill({ status: 502, json: { code: 502, message: 'SMTP 服务器拒收（状态码 550）', data: { elapsedMs: 24 } } })
      }
      return route.fulfill({ json: { code: 0, data: { message: '通知服务已接收测试消息', elapsedMs: 36 } } })
    }
    return route.fallback()
  })
  await page.goto('/monitor/alert-channels')
  await expect(page.getByRole('heading', { name: '告警通道配置' })).toBeVisible()
  return { state, api, dialog: page.getByRole('dialog', { name: '测试告警通道' }) }
}

test('发送且仅测试当前通道，显示通知服务回执', async ({ page }) => {
  const { state, api, dialog } = await setup(page)
  await page.getByRole('button', { name: '测试 飞书模拟群' }).click()
  await expect(dialog.getByText('飞书模拟群', { exact: true })).toBeVisible()
  expect(state.sends).toEqual([])
  await dialog.getByRole('button', { name: '发送测试通知' }).click()
  await expect(dialog.getByText('通知服务已接收测试消息')).toBeVisible()
  await expect(dialog.getByText('耗时 36 ms')).toBeVisible()
  expect(state.sends).toEqual([{ path: base + '/9/test', body: {} }])
  api.assertSafeAndHandled()
})

test('邮件明确选择测试收件人，拒收后可以重试', async ({ page }) => {
  const { state, api, dialog } = await setup(page)
  state.reject = true
  await page.getByRole('button', { name: '测试 邮件模拟通道' }).click()
  const to = dialog.getByRole('textbox', { name: '测试收件邮箱' })
  const send = dialog.getByRole('button', { name: '发送测试通知' })
  await expect(send).toBeDisabled()
  await to.fill('test@example.com')
  await send.click()
  await expect(dialog.getByText('SMTP 服务器拒收（状态码 550）')).toBeVisible()
  await expect(dialog.getByText('耗时 24 ms')).toBeVisible()
  state.reject = false
  await send.click()
  await expect(dialog.getByText('通知服务已接收测试消息')).toBeVisible()
  expect(state.sends).toEqual(Array(2).fill({ path: base + '/10/test', body: { recipient: 'test@example.com' } }))
  api.assertSafeAndHandled()
})
