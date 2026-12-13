import { test, expect, type Page } from '@playwright/test'
import AxeBuilder from '@axe-core/playwright'
import { seedReadOnlySession } from './support/api-mock'

async function install(page: Page, multipleInstances = false) {
  await seedReadOnlySession(page)
  const calls: { path: string; query: URLSearchParams; body: any }[] = []
  const pg = { id: 9, name: 'PG 验收', dbType: 'postgresql', dbTypeText: 'PostgreSQL', host: '127.0.0.1', port: 5432, status: 'enabled', defaultDatabase: 'eb', showAllDatabases: true, permissions: 4095 }
  const instances = multipleInstances ? [pg, { ...pg, id: 10, name: 'PG 切换验证', port: 55432, defaultDatabase: 'opshub_e2e', showAllDatabases: false }] : [pg]
  let tasks: any[] = []
  await page.route('**/api/v1/**', async route => {
    const req = route.request(), url = new URL(req.url()), path = url.pathname, body = req.postDataJSON()
    calls.push({ path, query: url.searchParams, body })
    const ok = (data: unknown) => route.fulfill({ json: { code: 0, data } })
    if (path === '/api/v1/permissions/current') return ok({ codes: ['database:instance:view', 'database:diagnosis:view'], navigation: ['/asset/databases', '/monitor/databases'] })
    if (path.endsWith('/profile')) return ok({ id: 1, username: 'pg-tester', roles: [{ code: 'admin' }] })
    if (path.endsWith('/menus/user')) return ok([{ ID: 1, name: '资产管理', path: '/asset', status: 1, visible: 1, children: [{ ID: 2, name: '数据库管理', path: '/asset/databases', parentId: 1, status: 1, visible: 1 }] }])
    if (path.endsWith('/ui-permissions')) return ok({ tabInstances: true, tabSchemas: true, tabQuery: true, tabDiagnosis: true, metadataSync: true, queryExecute: true, capacityCollect: true })
    if (path.endsWith('/supported-types')) return ok([{ type: 'postgresql', name: 'PostgreSQL', metadataEnabled: true, queryEnabled: true, testEnabled: true }])
    if (path === '/api/v1/databases/instances') return ok({ list: instances, total: instances.length })
    if (path.endsWith('/system/config/database')) return ok({ writeEnabled: false, ddlEnabled: false, maxAffectedRows: 1000 })
    if (path.endsWith('/instances/9/databases') || path.endsWith('/databases/refresh')) return ok(['eb', 'event'].map(databaseName => ({ databaseName, instanceId: 9, isInitial: databaseName === 'eb', allowsConnections: true, hasConnectPrivilege: true, permissions: 4095, syncStatus: 'success', lastSyncAt: '2026-10-10T14:00:00Z' })))
    if (multipleInstances && path.endsWith('/instances/10/databases')) return ok([{ databaseName: 'opshub_e2e', instanceId: 10, isInitial: true, allowsConnections: true, hasConnectPrivilege: true, permissions: 4095, syncStatus: 'success' }])
    if (path.endsWith('/metadata-tasks')) {
      if (req.method() === 'POST') { tasks = body.databaseNames.map((databaseName: string, index: number) => ({ ID: index + 1, batchId: 'batch1', databaseName, status: index === 0 ? 'success' : 'failed', progress: 100, attempts: 1, message: index === 0 ? '同步成功' : '模拟连接失败' })); return ok({ batchId: 'batch1' }) }
      return ok(tasks)
    }
    if (path.endsWith('/metadata-tasks/retry')) { tasks = tasks.map(t => ({ ...t, status: 'success', attempts: t.status === 'failed' ? t.attempts + 1 : t.attempts })); return ok({ retried: 1 }) }
    if (path.endsWith('/browse')) {
      const kind = url.searchParams.get('kind'), db = url.searchParams.get('databaseName')
      if (multipleInstances && !(path.includes('/instances/10/') ? db === 'opshub_e2e' : db === 'eb' || db === 'event')) {
        return route.fulfill({ json: { code: 500, message: `读取失败: database "${db}" does not exist (SQLSTATE 3D000)` } })
      }
      const names = kind === 'schemas' ? ['public'] : kind === 'functions' ? ['calc_total'] : kind === 'views' ? ['customer_order_summary'] : kind === 'tables' ? ['audit_events', 'backup_markers', 'customers', 'order_items', 'orders', 'products', 'users'] : []
      const items = names.map((name, i) => ({ oid: 101 + i, kind: kind === 'functions' ? 'function' : kind === 'schemas' ? 'schema' : kind === 'views' ? 'view' : 'table', schemaName: 'public', name, signature: kind === 'functions' ? 'integer' : '', owner: 'postgres', description: name === 'audit_events' ? '业务审计事件' : '' }))
        .filter(item => !url.searchParams.get('search') || item.name.includes(url.searchParams.get('search')!))
      return ok({ databaseName: db, items, hasMore: false, offset: 0 })
    }
    if (path.endsWith('/browse/detail')) return ok({ databaseName: url.searchParams.get('databaseName'), object: { name: 'users', schemaName: 'public', kind: 'table', owner: 'postgres' }, columns: ['id', 'event_key', 'actor', 'action', 'entity_type', 'entity_id', 'event_payload', 'occurred_at'].map((name, i) => ({ name, type: i === 0 ? 'bigint' : i === 6 ? 'jsonb' : i === 7 ? 'timestamptz' : 'text', nullable: 'false', default_value: i === 7 ? 'now()' : '' })), indexes: [{ name: 'users_pkey', primary_key: 'true', unique_key: 'true', definition: 'CREATE UNIQUE INDEX users_pkey ON public.users USING btree (id)' }], properties: [], definition: url.searchParams.get('kind') === 'functions' ? 'CREATE FUNCTION public.calc_total(integer) RETURNS integer LANGUAGE sql AS $$ SELECT $1 $$;' : '' })
    if (path.endsWith('/tables')) return ok(['audit_events', 'backup_markers', 'customers', 'order_items', 'orders', 'products', 'users', 'customer_order_summary'].map((tableName, i) => ({ schemaName: 'public', tableName, tableType: i === 7 ? 'VIEW' : 'BASE TABLE', rowCount: i * 12, dataSizeBytes: 16384, indexSizeBytes: 32768, comment: tableName === 'audit_events' ? '业务审计事件' : '' })))
    if (path.endsWith('/columns')) return ok(['id', 'event_key', 'actor', 'action', 'entity_type', 'entity_id', 'event_payload', 'occurred_at'].map((columnName, i) => ({ columnName, dataType: i === 0 ? 'bigint(64,0)' : i === 6 ? 'jsonb' : i === 7 ? 'timestamptz' : 'text', isNullable: false, columnKey: i === 0 ? 'PRI' : '', defaultValue: i === 7 ? 'now()' : '' })))
    if (path.endsWith('/indexes')) return ok([{ indexName: 'users_pkey', columns: 'id', indexType: 'BTREE', isUnique: true }])
    if (path.endsWith('/ddl')) return ok({ ddl: 'CREATE TABLE "public"."users" ("id" bigint NOT NULL);' })
    if (path.endsWith('/table-relations')) return ok({ relations: [], nodes: [], links: [], summary: {} })
    if (path.endsWith('/dictionary/export')) return route.fulfill({ contentType: 'text/csv', body: '字段,类型\nid,bigint' })
    if (path.endsWith('/query')) return ok({ instanceId: 9, databaseName: body.databaseName, sqlText: body.sqlText, columns: ['db'], rows: [{ db: body.databaseName }], rowsReturned: 1, durationMs: 1, sqlType: 'SELECT' })
    if (path.endsWith('/schemas')) return ok([{ schemaName: 'public', tableCount: 8 }])
    if (path.endsWith('/query-history') || path.endsWith('/query/history')) return ok({ list: [], limit: 20 })
    if (path.endsWith('/capacity-trend')) return ok({ databaseName: url.searchParams.get('databaseName'), rangeText: '近 7 天', points: [], topSchemas: [], topTables: [], latestSizeText: '8 MB', message: '暂无采样' })
    if (path.endsWith('/capacity-snapshots')) return ok({ databaseName: url.searchParams.get('databaseName'), snapshotsCount: 1 })
    if (req.method() !== 'GET') return route.fulfill({ status: 403, json: { code: 403, message: 'Unexpected mutation' } })
    return ok({ list: [], items: [], total: 0 })
  })
  return calls
}

test.afterEach(async ({ page }) => { await page.goto('about:blank') })

test('PG 实例往返切换不携带上一实例的库名，也不弹出串库错误', async ({ page }) => {
  const calls = await install(page, true)
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  const workbench = page.locator('.structure-workbench')
  await expect(workbench.locator('.object-list').getByRole('button', { name: 'users', exact: true })).toBeVisible()
  for (const target of [
    { id: 10, name: 'PG 切换验证', databaseName: 'opshub_e2e' },
    { id: 9, name: 'PG 验收', databaseName: 'eb' },
    { id: 10, name: 'PG 切换验证', databaseName: 'opshub_e2e' },
    { id: 9, name: 'PG 验收', databaseName: 'eb' },
  ]) {
    await page.locator('.metadata-instance-select').click()
    await page.getByRole('option', { name: new RegExp(target.name) }).click()
    await expect(workbench.locator('.breadcrumb')).toContainText(`${target.name} / ${target.databaseName} / public`)
    await expect(workbench.locator('.object-list').getByRole('button', { name: 'users', exact: true })).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`instanceId=${target.id}(&|$)`))
    await expect(page).toHaveURL(new RegExp(`databaseName=${target.databaseName}(&|$)`))
  }
  const invalid = calls.filter(call => call.path.endsWith('/browse') && !(call.path.includes('/instances/10/')
    ? call.query.get('databaseName') === 'opshub_e2e'
    : ['eb', 'event'].includes(call.query.get('databaseName') || '')))
  expect(invalid.map(call => `${call.path}?${call.query}`)).toEqual([])
  await expect(page.locator('.el-message--error')).toHaveCount(0)
})

test('PG 工作台保留对象上下文，快照导出和查询指向当前库', async ({ page }, testInfo) => {
  const calls = await install(page)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  const workbench = page.getByRole('region', { name: '结构浏览工作台' })
  await expect(workbench).toBeVisible()
  await expect(workbench.locator('.object-list').getByRole('button', { name: 'audit_events', exact: true })).toBeVisible()
  expect(calls.some(c => c.path.endsWith('/browse/detail'))).toBe(false)
  await workbench.locator('.object-list').getByRole('button', { name: 'audit_events', exact: true }).click()
  await expect(workbench.getByRole('heading', { name: 'audit_events', exact: true })).toBeVisible()
  await expect(workbench.locator('.object-details').getByText('bigint', { exact: true })).toBeVisible()
  await expect(page).toHaveURL(/browseMode=live/)
  await page.locator('.metadata-toolbar .el-radio-button').filter({ hasText: '结构快照' }).click()
  await expect(workbench.getByRole('heading', { name: 'audit_events', exact: true })).toBeVisible()
  await expect(workbench.getByText('主键', { exact: true })).toBeVisible()
  await expect(workbench.getByText('BASE TABLE', { exact: true })).toHaveCount(0)
  const height = await workbench.locator('.object-details .el-table__body tr').first().evaluate(row => row.getBoundingClientRect().height)
  expect(height).toBe(36)
  await page.screenshot({ path: testInfo.outputPath('pg-structure-workbench.png'), fullPage: true })
  await workbench.getByRole('tab', { name: 'DDL', exact: true }).click()
  await expect(workbench.getByText(/依据结构快照生成/)).toBeVisible()
  await expect(workbench.locator('pre')).toContainText('CREATE TABLE')
  const ddl = calls.filter(c => c.path.endsWith('/ddl')).at(-1)!
  expect(ddl.query.get('databaseName')).toBe('event')
  expect(ddl.query.get('schemaName')).toBe('public')
  await workbench.getByRole('tab', { name: '表关系', exact: true }).click()
  await expect.poll(() => calls.filter(c => c.path.endsWith('/table-relations')).at(-1)?.query.get('databaseName')).toBe('event')
  const download = page.waitForEvent('download')
  await workbench.getByRole('button', { name: '导出字典', exact: true }).click()
  await download
  expect(calls.filter(c => c.path.endsWith('/dictionary/export')).at(-1)?.query.get('tableName')).toBe('audit_events')
  await page.reload()
  await expect(workbench.getByRole('heading', { name: 'audit_events', exact: true })).toBeVisible()
  await page.locator('.metadata-toolbar .el-radio-button').filter({ hasText: '实时目录' }).click()
  await expect(workbench.getByRole('heading', { name: 'audit_events', exact: true })).toBeVisible()
  await workbench.locator('.object-details').getByRole('button', { name: '查询', exact: true }).click()
  await expect(page.locator('.query-console textarea').first()).toHaveValue('SELECT * FROM "public"."audit_events" LIMIT 100;')
  expect(calls.some(c => c.path.endsWith('/query'))).toBe(false)
  await expect(page).toHaveURL(/databaseName=event/)
  expect(errors).toEqual([])
})

test('PG 后台同步侧栏按需打开，支持部分成功与重试', async ({ page }, testInfo) => {
  const calls = await install(page)
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  await expect(page.locator('.structure-workbench')).toBeVisible()
  await expect(page.getByRole('heading', { name: '元数据同步', exact: true })).toBeHidden()
  await page.getByRole('button', { name: '同步任务', exact: true }).click()
  await page.getByRole('button', { name: /同步全部可管理库/ }).click()
  await expect(page.locator('.sync-summary')).toContainText('部分成功')
  await page.screenshot({ path: testInfo.outputPath('pg-sync-drawer.png'), fullPage: true })
  await page.getByRole('button', { name: '重试失败库' }).click()
  await expect(page.locator('.sync-summary')).toContainText('全部成功')
  expect(calls.find(c => c.path.endsWith('/metadata-tasks') && c.body)?.body.databaseNames).toEqual(['eb', 'event'])
  await page.locator('.el-drawer__close-btn:visible').click()
  await expect(page.locator('.structure-workbench')).toBeVisible()
})

test('PG 对象导航切库和窄屏布局', async ({ page }, testInfo) => {
  const calls = await install(page)
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  const workbench = page.locator('.structure-workbench')
  await expect(workbench.locator('.object-list').getByRole('button', { name: 'users', exact: true })).toBeVisible()
  if (page.viewportSize()!.width <= 1100) await workbench.getByRole('button', { name: '对象导航', exact: true }).click()
  const navigation = page.locator('.object-navigation:visible')
  await navigation.getByText('eb', { exact: true }).click()
  await expect.poll(() => calls.filter(c => c.path.endsWith('/browse') && c.query.get('kind') === 'tables').at(-1)?.query.get('databaseName')).toBe('eb')
  await navigation.getByText('函数 / 存储过程', { exact: true }).click()
  await workbench.locator('.object-list').getByRole('button', { name: /calc_total.*integer/ }).click()
  await expect(workbench.locator('pre')).toContainText('CREATE FUNCTION')
  await page.locator('.metadata-toolbar .el-radio-button').filter({ hasText: '结构快照' }).click()
  await expect(workbench.getByText(/结构快照未保存函数/)).toBeVisible()
  await workbench.getByRole('button', { name: '切换实时目录', exact: true }).click()
  await expect(workbench.locator('pre')).toContainText('CREATE FUNCTION')
  await expect(page).toHaveURL(/objectOid=101/)
  await page.reload()
  await expect(workbench.locator('pre')).toContainText('CREATE FUNCTION')
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)
  expect(overflow).toBe(false)
  await page.screenshot({ path: testInfo.outputPath('pg-responsive-workbench.png'), fullPage: true })
})

test('PG 无连接权限时不读取对象、不回退到初始库', async ({ page }) => {
  const calls = await install(page)
  await page.route('**/instances/9/databases', route => route.fulfill({ json: { code: 0, data: ['eb', 'event'].map(databaseName => ({ databaseName, instanceId: 9, isInitial: databaseName === 'eb', allowsConnections: true, hasConnectPrivilege: databaseName === 'eb', permissions: 1, syncStatus: 'pending' })) } }))
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  await expect(page.locator('.structure-workbench').getByText(/当前数据库不可访问/)).toBeVisible()
  await expect(page.getByRole('button', { name: '同步本库', exact: true })).toBeDisabled()
  expect(calls.some(call => call.path.endsWith('/browse') || call.path.endsWith('/browse/detail'))).toBe(false)
  await expect(page).toHaveURL(/databaseName=event/)
})

test('PG 工作台支持键盘与基本可访问性', async ({ page }) => {
  await install(page)
  await page.goto('/asset/databases?tab=schemas&instanceId=9&databaseName=event')
  const workbench = page.locator('.structure-workbench')
  const object = workbench.locator('.object-list').getByRole('button', { name: 'audit_events', exact: true })
  await expect(object).toBeVisible()
  await object.focus(); await page.keyboard.press('Enter')
  await expect(workbench.getByRole('heading', { name: 'audit_events', exact: true })).toBeVisible()
  await expect(workbench.getByText('bigint', { exact: true })).toBeVisible()
  const result = await new AxeBuilder({ page }).include('.structure-workbench').withTags(['wcag2a', 'wcag2aa', 'wcag21aa']).analyze()
  expect(result.violations.map(v => ({ id: v.id, nodes: v.nodes.map(n => ({ html: n.html, reason: n.failureSummary })) }))).toEqual([])
  if (page.viewportSize()!.width <= 1100) await workbench.getByRole('button', { name: '对象导航', exact: true }).click()
  const navigation = page.locator('.object-navigation:visible')
  const views = navigation.getByRole('treeitem', { name: '视图', exact: true })
  await views.focus(); await page.keyboard.press('Enter')
  await expect(workbench.locator('.object-list').getByRole('button', { name: 'customer_order_summary', exact: true })).toBeVisible()
})

test('PG SQL 标签保留查询结果，容量选择使用独立数据库', async ({ page }, testInfo) => {
  const calls = await install(page)
  await page.goto('/asset/databases?tab=query&instanceId=9&databaseName=event')
  await expect(page.getByRole('button', { name: '+ 新建查询' })).toBeVisible()
  const editor = page.locator('.query-console textarea').first()
  await editor.fill('SELECT current_database() AS db')
  await page.getByRole('button', { name: '执行查询', exact: true }).click()
  await expect.poll(() => calls.filter(c => c.path.endsWith('/query')).length).toBe(1)
  await page.getByRole('button', { name: '+ 新建查询' }).click()
  await expect(editor).toHaveValue('')
  await editor.fill('SELECT 2')
  await page.getByRole('tab', { name: 'SQL 1', exact: true }).click()
  await expect(editor).toHaveValue('SELECT current_database() AS db')
  await page.screenshot({ path: testInfo.outputPath('pg-sql-tabs.png'), fullPage: true })
  await page.getByRole('tab', { name: '诊断', exact: true }).click()
  await expect(page.locator('.capacity-section')).toBeVisible()
  await page.locator('.capacity-section .el-select').click()
  await page.getByRole('option', { name: 'event', exact: true }).click()
  await expect.poll(() => calls.filter(c => c.path.endsWith('/capacity-trend')).at(-1)?.query.get('databaseName')).toBe('event')
  await page.getByRole('button', { name: '采集容量', exact: true }).click()
  await expect.poll(() => calls.find(c => c.path.endsWith('/capacity-snapshots'))?.query.get('databaseName')).toBe('event')
})
