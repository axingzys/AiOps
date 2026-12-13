import { expect, test } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { assertNoHorizontalOverflow } from './support/quality-gates'
import { WorkbenchApiMock } from './support/workbench-api-mock'

test('主机详情「监控与守护」工作台消除伪异常角标并支持连接体检、基础守护、存活探测与日志联动', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('token', `e30.${btoa(JSON.stringify({ user_id: 1 }))}.test`)
  })

  const rules: any[] = [
    {
      id: 101,
      name: '珠海消防-10.42.188.94 CPU 持续偏高',
      hostId: 94,
      hostIds: [94],
      metric: 'cpu_usage',
      threshold: 85,
      recoverThreshold: 75,
      windowSeconds: 300,
      datasource: 'db_snapshot',
      severity: 'warning',
      enabled: true
    }
  ]

  const logSources: any[] = [
    {
      source: {
        id: 301,
        hostId: 94,
        name: '网关业务日志',
        application: 'twms-brace-zuul',
        directory: '/usr/local/telewave/twms-brace-zuul/logs',
        files: ['log_error.log', 'log_info.log'],
        enabled: true,
        collectorMode: 'agent',
        uploadedLines: 12840,
        lastHeartbeatAt: '2026-12-11T10:20:00Z'
      },
      hostName: '珠海消防-10.42.188.94',
      hostIp: '10.42.188.94',
      health: 'healthy',
      ruleCount: 2,
      firingCount: 0,
      canEdit: true
    }
  ]

  let preflightCalled = 0

  const api = new WorkbenchApiMock()
  await api.install(page)

  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const url = new URL(req.url())
    const pathname = url.pathname

    if (req.method() === 'GET' && pathname === '/api/v1/profile') {
      return route.fulfill({ json: { code: 0, data: { ...mockUser, roles: [{ code: 'admin' }] } } })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/permissions/current') {
      return route.fulfill({
        json: {
          code: 0,
          data: {
            codes: ['host-management'],
            navigation: ['/asset/hosts', '/monitor/host-alert-rules', '/monitor/application-logs']
          }
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/menus/user') {
      return route.fulfill({
        json: {
          code: 0,
          data: [{ ID: 100, name: '主机管理', path: '/asset/hosts', icon: 'Monitor', status: 1, visible: 1 }]
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/hosts/94') {
      return route.fulfill({
        json: {
          code: 0,
          data: {
            id: 94,
            name: '珠海消防-10.42.188.94',
            ip: '10.42.188.94',
            port: 11122,
            status: 1,
            osType: 'linux',
            machineType: 'physical',
            groupName: '珠海消防',
            agentId: 'agent-94',
            agentVersion: 'opshub-agent/0.2.25',
            agentSiteGatewayId: 3,
            agentLastReportAt: '2026-12-11 18:21:32'
          }
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/host-inspection-reports') {
      return route.fulfill({ json: { code: 0, data: { list: [], total: 0 } } })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/asset-permissions/user/host') {
      return route.fulfill({ json: { code: 0, data: { permissions: 127 } } })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/hosts/94/agent/capabilities') {
      return route.fulfill({
        json: {
          code: 0,
          data: {
            hostId: 94,
            overallStatus: 'ready',
            summary: '采集与监控守护链路运行正常',
            collectionMode: 'site_gateway_agent',
            pipelineMode: 'builtin_snapshot',
            latestAgentVersion: 'opshub-agent/0.2.25',
            upgradeAvailable: false,
            actionableIssueCount: 0,
            siteGateway: {
              id: 3,
              name: 'zhxf-93',
              online: true,
              enabled: true
            },
            generatedAt: '2026-12-11T18:25:00+08:00',
            items: [
              { key: 'agent', title: 'Agent 运行状态', category: 'agent', status: 'ready', severity: 'success', message: 'Agent 已在线，经由站点网关 zhxf-93 稳定上报。' },
              { key: 'prometheus', title: '平台内置快照采集', category: 'pipeline', status: 'ready', severity: 'success', message: '当前采用平台内置快照链路。', evidence: { mode: 'builtin_snapshot' } },
              { key: 'disk_pressure', title: '磁盘分区与容量快照', category: 'disk', status: 'ready', severity: 'success', message: '已通过内置快照采集各挂载分区容量。' },
              { key: 'filesystem', title: 'inode / 只读文件系统', category: 'disk', status: 'ready', severity: 'success', message: '已具备 inode 快照数据。' },
              { key: 'psi', title: 'Linux PSI IO', category: 'disk', status: 'not_configured', severity: 'info', message: '按需可选' },
              { key: 'jvm', title: 'JVM 运行时探测', category: 'runtime', status: 'not_configured', severity: 'info', message: '按需可选' }
            ]
          }
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/hosts/94/agent/monitoring-recommendations') {
      return route.fulfill({
        json: {
          code: 0,
          data: [
            {
              key: 'cpu_usage',
              label: 'CPU 持续偏高',
              description: '5 分钟平均 CPU 使用率达到 85% 时触发告警。',
              category: '基础资源守护',
              readiness: 'ready',
              rule: { hostId: 94, hostIds: [94], name: '珠海消防-10.42.188.94 CPU 持续偏高', metric: 'cpu_usage', threshold: 85, datasource: 'db_snapshot', severity: 'warning', windowSeconds: 300, enabled: true }
            }
          ]
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/agents/94/inventory') {
      return route.fulfill({
        json: {
          code: 0,
          data: {
            hostId: 94,
            listeningPorts: [{ protocol: 'tcp', port: 8801, processName: 'java', displayName: 'zuul.jar' }],
            topProcesses: [{ pid: 501, name: 'nginx', displayName: 'nginx', command: 'nginx: master process' }]
          }
        }
      })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/plugins/monitor/host-alert-rules') {
      return route.fulfill({ json: { code: 0, data: rules } })
    }
    if (req.method() === 'POST' && pathname === '/api/v1/plugins/monitor/host-alert-rules') {
      const body = req.postDataJSON()
      rules.push({ ...body, id: 200 + rules.length })
      return route.fulfill({ json: { code: 0, data: { id: 200 + rules.length } } })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/plugins/monitor/host-alert-incidents') {
      return route.fulfill({ json: { code: 0, data: { list: [], total: 0, page: 1, pageSize: 20 } } })
    }
    if (req.method() === 'GET' && pathname === '/api/v1/plugins/monitor/application-logs') {
      return route.fulfill({ json: { code: 0, data: { list: logSources, total: logSources.length } } })
    }
    if (req.method() === 'POST' && pathname === '/api/v1/plugins/monitor/application-logs/301/state') {
      const body = req.postDataJSON()
      logSources[0].source.enabled = Boolean(body.enabled)
      logSources[0].health = body.enabled ? 'healthy' : 'disabled'
      return route.fulfill({
        json: {
          code: 0,
          data: { source: logSources[0].source, changed: true, controlStatus: 'synced' }
        }
      })
    }
    if (req.method() === 'POST' && pathname === '/api/v1/hosts/94/agent/site-preflight') {
      preflightCalled += 1
      return route.fulfill({ json: { code: 0, data: { status: 'passed' } } })
    }
    return route.fallback()
  })

  await page.goto('/asset/hosts/94?tab=capability')

  const hostTabs = page.getByRole('tablist', { name: '主机详情分类' })
  const guardTab = hostTabs.getByRole('tab', { name: '监控与守护' })
  await expect(guardTab).toBeVisible()
  await expect(guardTab.locator('.tab-badge')).toHaveCount(0)

  await expect(page.getByText('采集与监控守护链路运行正常')).toBeVisible()
  await expect(page.getByText('站点网关 zhxf-93')).toBeVisible()
  await expect(page.getByText('twms-brace-zuul', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '测试远程连接' }).click()
  expect(preflightCalled).toBe(1)
  await expect(page.getByText(/维护通道：连通正常/)).toBeVisible()

  await page.getByRole('button', { name: /一键补齐基础守护/ }).click()
  await expect(page.getByText('基础四件套已覆盖 4/4 项')).toBeVisible()
  await expect(page.getByRole('button', { name: /一键补齐基础守护/ })).toHaveCount(0)

  await page.getByRole('button', { name: '+ HTTP 健康探测' }).click()
  const dialog = page.locator('.monitoring-enable-wizard')
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button', { name: '创建 HTTP 健康探测' }).click()
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(page.getByText(/http:\/\/127\.0\.0\.1:8080\/health 健康检查/)).toBeVisible()

  await page.getByRole('button', { name: /底层采集能力清单/ }).click()
  await expect(page.getByText('平台内置快照采集').last()).toBeVisible()
  await expect(page.getByText('按需可选').first()).toBeVisible()

  await assertNoHorizontalOverflow(page)
  api.assertSafeAndHandled()
})
