import { test, expect, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock, defaultLoggingStatus } from './support/workbench-api-mock'
import { assertNoHorizontalOverflow, assertNoSeriousAccessibilityViolations } from './support/quality-gates'

async function mockLoggingAdminPermission(page: Page) {
  await page.route('**/api/v1/permissions/current', route => route.fulfill({ json: {
    code: 0,
    data: { codes: ['kubernetes:logging:manage'], navigation: ['/kubernetes/logging'] },
  } }))
}

test('当前集群缺少只读配置时展示步骤并阻止连接测试', async ({ page }) => {
 const api = new WorkbenchApiMock({ loggingStatusResponses: [{ data: {
  ...defaultLoggingStatus, bound: false, mode: 'not_configured', config: { connectionGeneration: 0 },
  readOnlyAccess: { clusterId: 4, configured: false, errorCode: 'LOGGING_READONLY_NOT_CONFIGURED', message: '集群 ID 4：当前集群尚未配置日志专用只读访问，请为该集群配置独立凭据并重启后端' },
 } }] })
 await seedReadOnlySession(page)
 await api.install(page)
 await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ id: 1, code: 'admin', name: '管理员' }] } } }))
 await mockLoggingAdminPermission(page)
 await page.goto('/kubernetes/logging?clusterId=4')
 await expect(page.getByRole('alert').filter({ hasText: '日志访问尚未就绪' })).toBeVisible()
 await expect(page.getByRole('button', { name: '测试连接' })).toBeDisabled()
 await expect(page.getByRole('button', { name: '保存连接' })).toBeDisabled()
 await page.getByText('配置步骤（平台管理员）').click()
 await expect(page.getByText(/指定 --cluster-id 4/)).toBeVisible()
 await assertNoHorizontalOverflow(page)
 await assertNoSeriousAccessibilityViolations(page)
 api.assertSafeAndHandled()
})

test('接入已有 Loki：测试、修改失效、保存、查询及刷新保持绑定',async({page})=>{
 const bound={...defaultLoggingStatus,config:{dataScope:{mode:'dedicated'},endpoint:{type:'cluster_service',namespace:'log',serviceName:'loki',servicePort:3100,scheme:'http'},connectionGeneration:1},capabilities:{hasNamespaceLabel:true,supportsTail:true}}
 const empty={...bound,bound:false,mode:'not_configured',health:{ready:false,status:'not_configured'},config:{connectionGeneration:0}}
 const api=new WorkbenchApiMock({loggingStatusResponses:[{data:empty},{data:bound}]});await seedReadOnlySession(page);await api.install(page);await page.route('**/api/v1/profile',route=>route.fulfill({json:{code:0,data:{...mockUser,roles:[{id:1,code:"admin",name:"管理员"}]}}}))
 await mockLoggingAdminPermission(page)
 let tests=0,saves=0
 await page.route('**/logging-workbench/connection/test',async route=>{expect(route.request().method()).toBe('POST');expect(route.request().postDataJSON().endpoint.namespace).toBe('log');expect(route.request().postDataJSON().dataScope).toEqual({mode:'dedicated'});tests++;await route.fulfill({json:{code:0,data:bound}})})
 await page.route('**/logging-workbench/connection',async route=>{expect(route.request().method()).toBe('PUT');expect(route.request().postDataJSON().expectedGeneration).toBe(0);saves++;await route.fulfill({json:{code:0,data:bound}})})
 await page.goto('/kubernetes/logging?clusterId=4&namespace=apps')
 await expect(page.getByRole('heading',{name:'接入已有 Loki'})).toBeVisible()
 const save=page.getByRole('button',{name:'保存连接'}),testButton=page.getByRole('button',{name:'测试连接'})
 await expect(save).toBeDisabled();await expect(testButton).toBeDisabled();await page.getByLabel('数据范围',{exact:true}).selectOption('dedicated');await page.getByLabel('命名空间',{exact:true}).fill('log');await page.getByLabel('Service 名称',{exact:true}).fill('loki');await testButton.click();await expect(save).toBeEnabled()
 await page.getByLabel('Service 名称',{exact:true}).fill('loki-other');await expect(save).toBeDisabled()
 await page.getByLabel('Service 名称',{exact:true}).fill('loki');await testButton.click();await expect(save).toBeEnabled();await save.click()
 await expect(page.getByRole('heading',{name:'Loki 连接设置'})).toBeVisible();expect(tests).toBe(2);expect(saves).toBe(1)
 await page.getByRole('button',{name:'查询日志',exact:true}).click();await expect(page.getByText('workbench fixture ready')).toBeVisible()
 await page.reload();await page.getByRole('button',{name:'连接设置',exact:true}).click();await expect(page.getByRole('heading',{name:'Loki 连接设置'})).toBeVisible()
 await assertNoHorizontalOverflow(page);await assertNoSeriousAccessibilityViolations(page)
 api.assertSafeAndHandled()
})

test('Loki 测试失败不能保存',async({page})=>{
 const api=new WorkbenchApiMock({loggingStatusResponses:[{data:{...defaultLoggingStatus,bound:false,mode:'not_configured'}}]});await seedReadOnlySession(page);await api.install(page);await page.route('**/api/v1/profile',route=>route.fulfill({json:{code:0,data:{...mockUser,roles:[{id:1,code:"admin",name:"管理员"}]}}}))
 await mockLoggingAdminPermission(page)
 await page.route('**/logging-workbench/connection/test',route=>route.fulfill({status:422,json:{code:422,message:'连接测试失败：未配置目标 Service 的只读访问'}}))
 await page.goto('/kubernetes/logging?clusterId=4');await page.getByLabel('数据范围',{exact:true}).selectOption('dedicated');await page.getByLabel('命名空间',{exact:true}).fill('log');await page.getByLabel('Service 名称',{exact:true}).fill('loki');await page.getByRole('button',{name:'测试连接'}).click()
 await expect(page.getByRole('alert').filter({hasText:'连接测试失败'})).toBeVisible();await expect(page.getByRole('button',{name:'保存连接'})).toBeDisabled()
})

test('共享 Loki 必须确认集群范围，修改范围后重新测试', async ({ page }) => {
 const api = new WorkbenchApiMock({ loggingStatusResponses: [{ data: { ...defaultLoggingStatus, bound: false, mode: 'not_configured', config: { connectionGeneration: 0 } } }] })
 await seedReadOnlySession(page)
 await api.install(page)
 await page.route('**/api/v1/profile', route => route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ id: 1, code: 'admin', name: '管理员' }] } } }))
 await mockLoggingAdminPermission(page)
 const scope = { mode: 'shared', clusterLabel: 'cluster_id', clusterValue: 'k8s-20' }
 await page.route('**/logging-workbench/connection/test', async route => {
  expect(route.request().postDataJSON().dataScope).toEqual(scope)
  await route.fulfill({ json: { code: 0, data: { ...defaultLoggingStatus, config: { dataScope: scope, connectionGeneration: 0 } } } })
 })
 await page.goto('/kubernetes/logging?clusterId=4')
 const testButton = page.getByRole('button', { name: '测试连接' })
 await page.getByLabel('数据范围', { exact: true }).selectOption('shared')
 await expect(testButton).toBeDisabled()
 await page.getByLabel('集群标签', { exact: true }).fill('cluster_id')
 await page.getByLabel('当前集群的标签值', { exact: true }).fill('k8s-20')
 await page.getByLabel('命名空间', { exact: true }).fill('log')
 await page.getByLabel('Service 名称', { exact: true }).fill('loki')
 await testButton.click()
 await expect(page.getByRole('button', { name: '保存连接' })).toBeEnabled()
 await page.getByLabel('当前集群的标签值', { exact: true }).fill('k8s-21')
 await expect(page.getByRole('button', { name: '保存连接' })).toBeDisabled()
 await assertNoHorizontalOverflow(page)
 await assertNoSeriousAccessibilityViolations(page)
 api.assertSafeAndHandled()
})
