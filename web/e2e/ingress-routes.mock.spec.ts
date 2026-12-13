import { expect, test } from '@playwright/test'
import type { IngressInfo, IngressPath } from '../src/api/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'
import { WorkbenchApiMock } from './support/workbench-api-mock'

const base = '/api/v1/plugins/kubernetes/resources'
const example: IngressPath = { host: 'api.example.test', path: '/api', pathType: 'Prefix', service: 'api', port: 0, portName: 'http' }
const solo: IngressInfo = {
  name: 'solo-ingress', namespace: 'apps', ingressClass: 'nginx', age: '3d',
  hosts: [example.host], paths: [example], tls: [{ hosts: [example.host], secretName: 'api-tls' }],
  labels: {}, addresses: [],
}
const secondHost = 'other.example.test'
const expression = '/orders(/|$)(.*)'
const many: IngressInfo = {
  ...solo, name: 'many-ingress', hosts: [example.host, example.host, secondHost],
  paths: [
    { ...example, path: expression, pathType: 'ImplementationSpecific', service: 'orders' },
    { ...example, host: secondHost, path: expression, pathType: 'ImplementationSpecific', service: 'orders' },
    ...Array.from({ length: 13 }, (_, index) => ({ ...example, path: `/route-${index + 3}` })),
  ],
  regexPaths: true,
  defaultBackend: { service: 'fallback', port: 8080 },
}

test('Ingress 列表最多预览三条路径，抽屉可搜索并复制完整规则或访问地址', async ({ page }, testInfo) => {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)
  const fallbackClipboard = testInfo.project.name === 'desktop-1440'
  await page.addInitScript(useFallback => {
    const captured: string[] = []
    Object.defineProperty(window, '__ingressCopied', { value: captured })
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (value: string) => {
      if (useFallback) throw new Error('Clipboard API unavailable')
      captured.push(value)
    } } })
    if (useFallback) {
      document.execCommand = command => {
        const input = document.activeElement
        if (command !== 'copy' || !(input instanceof HTMLTextAreaElement) || !input.closest('[role="dialog"]')) return false
        captured.push(input.value.slice(input.selectionStart, input.selectionEnd))
        return true
      }
    }
  }, fallbackClipboard)
  let listCalls = 0
  await page.route('**/api/v1/plugins/kubernetes/resources/**', route => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const success = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    expect(request.method()).toBe('GET')
    if (path === `${base}/ingresses`) {
      listCalls++
      return success([solo, many])
    }
    if (path === `${base}/namespaces`) return success([{ name: 'apps' }])
    if (['services', 'networkpolicies', 'endpoints'].some(resource => path === `${base}/${resource}`)) return success([])
    return route.fallback()
  })

  await page.goto('/kubernetes/network?clusterId=4&tab=ingresses')
  const nameButton = page.getByRole('button', { name: many.name, exact: true })
  const manyRow = page.getByRole('row').filter({ has: nameButton })
  const preview = manyRow.locator('.path-preview')
  const more = preview.getByRole('button', { name: '查看全部 15 条路径' })
  await expect(preview.locator('.path-item')).toHaveCount(3)
  await expect(preview.locator('.path-item').first()).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
  await expect(manyRow.locator('.host-count')).toHaveText('+1')
  await expect(preview).not.toContainText('/route-15')
  const existingListCalls = listCalls

  await more.click()
  const drawer = page.getByRole('dialog', { name: 'Ingress 路由' })
  const search = drawer.getByRole('textbox', { name: '搜索 Ingress 路由' })
  await expect(drawer.getByRole('status')).toHaveText('共 15 条路径')
  await expect(drawer.getByText('fallback:8080', { exact: true })).toBeVisible()
  await search.fill(expression)
  await expect(drawer.getByRole('status')).toHaveText('匹配 2 / 共 15 条路径')
  await search.fill(secondHost)
  const matchedRule = drawer.getByRole('row').filter({ hasText: secondHost })
  await expect(drawer.getByRole('status')).toHaveText('匹配 1 / 共 15 条路径')
  await expect(matchedRule.getByRole('cell', { name: 'http', exact: true })).toBeVisible()
  await matchedRule.getByRole('button', { name: '复制原始规则' }).click()

  const copied = () => page.evaluate(() => (window as Window & { __ingressCopied?: string[] }).__ingressCopied ?? [])
  await expect.poll(copied).toHaveLength(1)
  expect(JSON.parse((await copied())[0]!)).toMatchObject({ host: secondHost, path: expression, pathType: 'ImplementationSpecific' })
  await page.keyboard.press('Escape')
  await expect(drawer).toBeHidden()

  await page.getByRole('button', { name: solo.name, exact: true }).click()
  await expect(search).toHaveValue('')
  await drawer.getByRole('button', { name: '复制访问 URL' }).click()
  await expect.poll(copied).toHaveLength(2)
  expect((await copied())[1]).toBe('https://api.example.test/api')
  expect(listCalls).toBe(existingListCalls)
  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
})
