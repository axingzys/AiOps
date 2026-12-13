import { test, expect } from '@playwright/test'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow } from './support/quality-gates'

const ref = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'deployment-original', resourceVersion: '12' }
const observedAt = '2026-10-03T01:00:00Z'

test('跨集群部分失败仍可查看授权资源及关系证据', async ({ page }) => {
  await seedReadOnlySession(page)
  await new WorkbenchApiMock().install(page)
  await page.route('**/resources/search?**', route => route.fulfill({ json: { code: 0, data: { items: [{ ref, status: '2/3 Ready', observedAt }], total: 1, partial: true, statuses: [{ clusterId: 4, status: 'forbidden', message: '部分资源类型或命名空间不可读' }], snapshotAt: observedAt } } }))
  await page.route('**/resource-graph?**', async route => {
    expect(new URL(route.request().url()).searchParams.get('uid')).toBe(ref.uid)
    await route.fulfill({ json: { code: 0, data: { nodes: [{ id: 'deployment', ref, status: '2/3 Ready' }], edges: [], observedAt, partial: true, truncated: false, warnings: ['部分依赖不可读'] } } })
  })
  await page.goto('/kubernetes/explorer?clusterIds=4&namespace=apps')
  await expect(page.getByText('部分结果', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'checkout', exact: true })).toBeVisible()
  await page.getByRole('button', { name: '资源关系', exact: true }).last().click()
  await expect(page.getByText('部分依赖不可读', { exact: true })).toBeVisible()
  await expect(page.getByText('关系范围不完整', { exact: true })).toBeVisible()
  await assertNoHorizontalOverflow(page)
})

test('Helm namespace 拒绝后显示明确的可恢复提示', async ({ page }) => {
  await seedReadOnlySession(page)
  await new WorkbenchApiMock().install(page)
  await page.route('**/helm/releases?**', route => route.fulfill({ status: 403, json: { code: 403, message: '当前用户没有读取 Helm 存储的权限' } }))
  await page.goto('/kubernetes/explorer?view=helm&clusterId=4')
  await expect(page.getByText('当前用户没有读取 Helm 存储的权限', { exact: true })).toBeVisible()
  await expect(page.getByText('如果仅有命名空间权限，请填写可访问的命名空间后查询。')).toBeVisible()
  await assertNoHorizontalOverflow(page)
})
