import { expect, test, type Page } from '@playwright/test'
import { mockUser } from './fixtures/kubernetes'
import { seedReadOnlySession } from './support/api-mock'
import { WorkbenchApiMock } from './support/workbench-api-mock'

interface MockUserRow {
  ID: number
  username: string
  realName: string
  email: string
  phone: string
  status: number
  source: 'local' | 'ldap'
  departmentId: number
  department?: { ID: number; deptName: string; name: string }
  roles: Array<{ ID: number; name: string; code: string; status: number }>
  positions: Array<{ ID: number; postName: string }>
  lastLoginAt: string | null
  CreatedAt: string
  isLocked: boolean
  remainingSeconds?: number
  mfaEnabled: boolean
  isPlatformAdmin: boolean
  personalHostGrantCount?: number
  personalMenuGrantCount?: number
}

function createUsersFixture(): MockUserRow[] {
  const recent = new Date(Date.now() - 3 * 3600 * 1000).toISOString()
  const stale = new Date(Date.now() - 48 * 86400 * 1000).toISOString()
  return [
    {
      ID: 1,
      username: 'admin',
      realName: '系统管理员',
      email: 'admin@opshub.com',
      phone: '13800138000',
      status: 1,
      source: 'local',
      departmentId: 1,
      department: { ID: 1, deptName: '总公司', name: '总公司' },
      roles: [{ ID: 1, name: '超级管理员', code: 'admin', status: 1 }],
      positions: [{ ID: 10, postName: '平台架构师' }],
      lastLoginAt: recent,
      CreatedAt: '2026-01-10T08:00:00Z',
      isLocked: false,
      mfaEnabled: true,
      isPlatformAdmin: true,
    },
    {
      ID: 2,
      username: 'liuqihong',
      realName: '刘启宏',
      email: 'liuqihong@qq.com',
      phone: '13912345678',
      status: 1,
      source: 'local',
      departmentId: 2,
      department: { ID: 2, deptName: '平台运维部', name: '平台运维部' },
      roles: [{ ID: 2, name: '运维工程师', code: 'ops_engineer', status: 1 }],
      positions: [{ ID: 11, postName: 'SRE工程师' }],
      lastLoginAt: recent,
      CreatedAt: '2026-03-15T08:00:00Z',
      isLocked: false,
      mfaEnabled: true,
      isPlatformAdmin: false,
      personalHostGrantCount: 1,
      personalMenuGrantCount: 0,
    },
    {
      ID: 3,
      username: 'yangdekun',
      realName: '',
      email: 'yangdekun@qq.com',
      phone: '',
      status: 1,
      source: 'local',
      departmentId: 0,
      roles: [],
      positions: [],
      lastLoginAt: null,
      CreatedAt: '2026-06-01T08:00:00Z',
      isLocked: true,
      remainingSeconds: 240,
      mfaEnabled: false,
      isPlatformAdmin: false,
    },
    {
      ID: 4,
      username: 'ldap_auditor',
      realName: '张审计',
      email: 'auditor@corp.local',
      phone: '',
      status: 0,
      source: 'ldap',
      departmentId: 0,
      roles: [{ ID: 3, name: '只读审计员', code: 'auditor', status: 1 }],
      positions: [],
      lastLoginAt: stale,
      CreatedAt: '2026-04-20T08:00:00Z',
      isLocked: false,
      mfaEnabled: false,
      isPlatformAdmin: false,
    },
  ]
}

async function openUsersWorkbench(page: Page) {
  await seedReadOnlySession(page)
  const api = new WorkbenchApiMock()
  await api.install(page)

  const users = createUsersFixture()
  const queries: URLSearchParams[] = []
  const writes: Array<{ method: string; path: string; body: any }> = []

  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname
    const method = req.method()
    const ok = (data: unknown) => route.fulfill({ json: { code: 0, data } })

    if (path === '/api/v1/profile') {
      return ok({ ...mockUser, ID: 1, id: 1, username: 'admin', roles: [{ code: 'admin' }] })
    }
    if (path === '/api/v1/permissions/current') {
      return ok({
        codes: ['users', 'roles', 'login-logs', 'operation-logs', 'platform:administer', 'platform:permissions:manage'],
        navigation: ['/users', '/roles'],
      })
    }
    if (path === '/api/v1/menus/user') {
      return ok([
        {
          ID: 10,
          name: '系统管理',
          path: '/system',
          status: 1,
          visible: 1,
          children: [
            { ID: 11, parentId: 10, name: '用户管理', path: '/users', status: 1, visible: 1 },
            { ID: 12, parentId: 10, name: '角色管理', path: '/roles', status: 1, visible: 1 },
          ],
        },
      ])
    }
    if (path === '/api/v1/departments/tree') {
      return ok([
        {
          id: 1,
          parentId: 0,
          deptType: 1,
          deptName: '总公司',
          code: 'hq',
          userCount: 2,
          directUserCount: 1,
          children: [
            { id: 2, parentId: 1, deptType: 3, deptName: '平台运维部', code: 'ops', userCount: 1, directUserCount: 1 },
          ],
        },
      ])
    }
    if (path === '/api/v1/roles/all') {
      return ok([
        { ID: 1, name: '超级管理员', code: 'admin', status: 1, userCount: 1 },
        { ID: 2, name: '运维工程师', code: 'ops_engineer', status: 1, userCount: 1 },
        { ID: 3, name: '只读审计员', code: 'auditor', status: 1, userCount: 1 },
      ])
    }
    if (path === '/api/v1/positions') {
      return ok({
        list: [
          { ID: 10, postName: '平台架构师', postCode: 'arch' },
          { ID: 11, postName: 'SRE工程师', postCode: 'sre' },
        ],
        total: 2,
      })
    }

    if (path === '/api/v1/users' && method === 'GET') {
      queries.push(url.searchParams)
      let filtered = [...users]
      const deptScope = url.searchParams.get('deptScope')
      const deptId = Number(url.searchParams.get('departmentId') || 0)
      if (deptScope === 'unassigned') filtered = filtered.filter(u => !u.departmentId)
      else if (deptId > 0) {
        filtered =
          deptScope === 'direct'
            ? filtered.filter(u => u.departmentId === deptId)
            : filtered.filter(u => (deptId === 1 ? [1, 2].includes(u.departmentId) : u.departmentId === deptId))
      }
      if (url.searchParams.get('withoutRole') === 'true') filtered = filtered.filter(u => u.roles.length === 0)
      const roleId = Number(url.searchParams.get('roleId') || 0)
      if (roleId > 0) filtered = filtered.filter(u => u.roles.some(r => r.ID === roleId))
      const status = url.searchParams.get('status')
      if (status === 'locked') filtered = filtered.filter(u => u.isLocked)
      else if (status === 'active') filtered = filtered.filter(u => u.status === 1)
      else if (status === 'disabled') filtered = filtered.filter(u => u.status === 0)
      if (url.searchParams.get('mfa') === 'disabled') filtered = filtered.filter(u => !u.mfaEnabled)

      return ok({
        list: filtered,
        total: filtered.length,
        page: 1,
        pageSize: 20,
        facets: {
          total: users.length,
          active: users.filter(u => u.status === 1).length,
          disabled: users.filter(u => u.status === 0).length,
          locked: users.filter(u => u.isLocked).length,
          unassignedDept: users.filter(u => !u.departmentId).length,
          withoutRole: users.filter(u => u.roles.length === 0).length,
          mfaEnabled: users.filter(u => u.mfaEnabled).length,
          mfaUnenrolled: users.filter(u => !u.mfaEnabled).length,
          inactive30d: 2,
          ldap: 1,
          mfaPolicyEnabled: true,
          mfaPolicyEnforced: false,
          passwordMinLength: 8,
        },
      })
    }

    if (path === '/api/v1/users' && method === 'POST') {
      const body = req.postDataJSON()
      writes.push({ method, path, body })
      const created: MockUserRow = {
        ID: 99,
        username: body.username,
        realName: body.realName || '',
        email: body.email,
        phone: body.phone || '',
        status: body.status ?? 1,
        source: 'local',
        departmentId: body.departmentId || 0,
        department: body.departmentId === 2 ? { ID: 2, deptName: '平台运维部', name: '平台运维部' } : undefined,
        roles: (body.roleIds || []).includes(2) ? [{ ID: 2, name: '运维工程师', code: 'ops_engineer', status: 1 }] : [],
        positions: (body.positionIds || []).includes(11) ? [{ ID: 11, postName: 'SRE工程师' }] : [],
        lastLoginAt: null,
        CreatedAt: new Date().toISOString(),
        isLocked: false,
        mfaEnabled: false,
        isPlatformAdmin: false,
        personalHostGrantCount: body.copyPersonalPermissionsFromUserId === 2 ? 1 : 0,
        personalMenuGrantCount: 0,
      }
      users.unshift(created)
      return ok(created)
    }

    if (path === '/api/v1/users/batch/department' && method === 'POST') {
      const body = req.postDataJSON()
      writes.push({ method, path, body })
      for (const u of users) {
        if (body.userIds.includes(u.ID)) {
          u.departmentId = body.departmentId
          u.department = body.departmentId === 2 ? { ID: 2, deptName: '平台运维部', name: '平台运维部' } : undefined
        }
      }
      return ok(null)
    }

    if (/^\/api\/v1\/users\/\d+$/.test(path) && method === 'GET') {
      const uid = Number(path.split('/').pop())
      return ok(users.find(u => u.ID === uid) || users[0])
    }

    if (path === '/api/v1/menus/tree' && method === 'GET') {
      return ok([
        {
          ID: 100,
          name: '资产与监控',
          code: 'asset_root',
          path: '/asset',
          type: 1,
          status: 1,
          children: [
            {
              ID: 101,
              parentId: 100,
              name: '主机管理',
              code: 'hosts',
              path: '/asset/hosts',
              type: 2,
              status: 1,
              children: [
                { ID: 102, parentId: 101, name: '执行站点巡检', code: 'host:inspection:run', path: '', type: 3, status: 1, children: [] },
                { ID: 103, parentId: 101, name: '告警规则编辑', code: 'host:alert:edit', path: '', type: 3, status: 1, children: [] },
              ],
            },
          ],
        },
      ])
    }

    if (path === '/api/v1/asset-groups/tree' && method === 'GET') {
      return ok([{ ID: 10, name: '珠海消防', children: [] }])
    }

    if (path === '/api/v1/users/host-candidates' && method === 'GET') {
      return ok({
        list: [
          { id: 501, name: 'order-service-01', ip: '10.0.1.11', groupId: 10, groupName: '订单组' },
          { id: 502, name: 'zhxf-linux-152', ip: '10.101.167.152', groupId: 11, groupName: '珠海消防' },
        ],
        total: 2,
      })
    }

    if (/^\/api\/v1\/users\/\d+\/personal-permissions$/.test(path) && method === 'GET') {
      const targetUser = users.find(u => u.ID === 2)!
      return ok({
        hostGrants: [
          {
            id: 901,
            userId: 2,
            scopeType: 'hosts',
            assetGroupId: 0,
            includeChildren: false,
            hostIds: [501],
            hosts: [{ id: 501, name: 'order-service-01', ip: '10.0.1.11', groupId: 10, groupName: '订单组' }],
            isAllHosts: false,
            permissions: 25,
            expiresAt: null,
            isExpired: false,
            remark: '负责订单服务排障',
          },
        ],
        menuGrants: {
          menuIds: targetUser.personalMenuGrantCount ? [102] : [],
          roleMenuMap: { 100: ['运维工程师'], 101: ['运维工程师'] },
          expiresAt: null,
          isExpired: false,
          remark: '技术骨干附加巡检权限',
        },
      })
    }

    if (/^\/api\/v1\/users\/\d+\/personal-permissions\/menus$/.test(path) && method === 'PUT') {
      const body = req.postDataJSON()
      writes.push({ method, path, body })
      const targetUser = users.find(u => u.ID === 2)!
      targetUser.personalMenuGrantCount = (body.menuIds || []).length
      return ok(null)
    }

    if (/^\/api\/v1\/users\/\d+\/effective-permissions$/.test(path)) {
      return ok({
        userId: 2,
        username: 'liuqihong',
        enabled: true,
        platformAdmin: false,
        menus: [{ resource: '主机管理', scope: '/asset/hosts', actions: ['查看', '终端连接'], sources: ['运维工程师'] }],
        hosts: [{ resource: 'A机柜', scope: '含子分组', actions: ['SSH', '巡检'], sources: ['运维工程师'] }],
        databases: [],
        kubernetes: [],
      })
    }

    if (path === '/api/v1/audit/login-logs') {
      return ok({
        list: [
          { id: 1, username: 'liuqihong', loginType: 'web', loginStatus: 'success', loginTime: '2026-12-10 20:15:00', ip: '10.10.1.8', location: '内网' },
        ],
        total: 1,
      })
    }

    if (path === '/api/v1/audit/operation-logs') {
      return ok({
        list: [
          { id: 1, username: 'liuqihong', module: '主机管理', action: '执行巡检', description: '触发珠海站点巡检', ip: '10.10.1.8', createdAt: '2026-12-10 20:20:00' },
        ],
        total: 1,
      })
    }

    return route.fallback()
  })

  await page.goto('/users')
  await expect(page.locator('.ug-user-link')).toHaveCount(4)
  return { api, queries, writes, lastQuery: () => queries.at(-1)! }
}

test('双视角导航、安全态势快筛、模板克隆开户与全景详情抽屉联动正常', async ({ page }, testInfo) => {
  const { api, writes, lastQuery } = await openUsersWorkbench(page)

  // 1. 表格直接展示角色、未分配角色提醒、锁定状态、MFA 状态，并消除「未填写姓名/从未登录」刷屏噪音
  await expect(page.locator('.ug-table')).toContainText('超级管理员')
  await expect(page.locator('.ug-table')).toContainText('未分配角色')
  await expect(page.locator('.ug-table')).toContainText('锁定中')
  await expect(page.locator('.ug-table')).toContainText('MFA 已绑')
  await expect(page.locator('.ug-table')).not.toContainText('未填写姓名')
  await expect(page.locator('.ug-table')).not.toContainText('从未登录')
  await expect(page.locator('.ug-empty-dash[title="尚未产生登录记录"]')).toHaveCount(1)

  await page.screenshot({ path: testInfo.outputPath('users-workbench-overview.png'), fullPage: true })

  // 2. 左侧「未分配部门」与父部门「仅本部门」级联筛选
  const rail = page.locator('.ug-rail')
  await rail.getByRole('button', { name: /未分配部门/ }).click()
  await expect.poll(() => lastQuery().get('deptScope')).toBe('unassigned')
  await expect(page.locator('.ug-user-link')).toHaveCount(2)

  await rail.locator('.ug-dept-tree').getByText('总公司', { exact: true }).click()
  await expect.poll(() => lastQuery().get('departmentId')).toBe('1')
  expect(lastQuery().get('deptScope')).toBe('subtree')
  await expect(page.locator('.ug-user-link')).toHaveCount(2)

  await page.getByText('仅本部门（不含子部门）').click()
  await expect.poll(() => lastQuery().get('deptScope')).toBe('direct')
  await expect(page.locator('.ug-user-link')).toHaveCount(1)

  // 3. 切换「角色视图」并筛选「未分配角色」
  await rail.getByRole('tab', { name: /角色视图/ }).click()
  await rail.getByRole('button', { name: /未分配角色/ }).click()
  await expect.poll(() => lastQuery().get('withoutRole')).toBe('true')
  await expect(page.locator('.ug-user-link')).toHaveText(['yangdekun'])

  // 重置回全部用户
  await page.getByRole('button', { name: '重置筛选' }).click()
  await expect(page.locator('.ug-user-link')).toHaveCount(4)

  // 4. 参照现有用户新建 + 随机生成强密码 + 校验岗位/角色一并提交 + 弹出开户通知凭证
  const liuRow = page.locator('.ug-table .el-table__row').filter({ hasText: '刘启宏' })
  await liuRow.locator('button[aria-label="liuqihong 更多用户操作"]').click()
  await page.locator('.el-dropdown__popper:visible .el-dropdown-menu__item', { hasText: '参照此用户新建' }).click()

  const createDialog = page.getByRole('dialog', { name: '新增用户' })
  await expect(createDialog).toBeVisible()
  await createDialog.getByPlaceholder('登录账号（如 zhangsan）').fill('new_sre')
  await createDialog.getByPlaceholder('员工姓名（选填，便于检索）').fill('新同事')
  await createDialog.getByPlaceholder('name@example.com').fill('new_sre@opshub.com')
  await createDialog.getByRole('button', { name: '随机生成' }).click()
  await expect(createDialog).toContainText('高强度')
  await expect(createDialog).toContainText('同时复制参照用户的个人专属授权')
  await createDialog.getByRole('button', { name: '创建用户' }).click()

  expect(writes[0]?.path).toBe('/api/v1/users')
  expect(writes[0]?.body.departmentId).toBe(2)
  expect(writes[0]?.body.roleIds).toEqual([2])
  expect(writes[0]?.body.positionIds).toEqual([11])
  expect(writes[0]?.body.copyPersonalPermissionsFromUserId).toBe(2)

  const noticeDialog = page.getByRole('dialog', { name: /开户通知凭证/ })
  await expect(noticeDialog).toBeVisible()
  await expect(noticeDialog).toContainText('new_sre')
  await expect(noticeDialog).toContainText('运维工程师')
  await noticeDialog.getByRole('button', { name: '关闭', exact: true }).click()

  // 5. 点击表格「+个人授权 1」徽标直达「个人专属授权」工作区，核对个人主机授权并勾选附加按钮权限
  await liuRow.getByRole('button', { name: '+个人授权 1' }).click()
  const drawer = page.locator('.el-drawer')
  await expect(drawer).toBeVisible()
  await expect(drawer).toContainText('order-service-01 (10.0.1.11)')
  await expect(drawer).toContainText('角色已含：运维工程师')
  await drawer.getByText('执行站点巡检').click()
  await drawer.getByRole('button', { name: '保存附加功能权限' }).click()
  expect(writes[1]?.path).toBe('/api/v1/users/2/personal-permissions/menus')
  expect(writes[1]?.body.menuIds).toEqual([102])
  await expect(liuRow.getByRole('button', { name: '+个人授权 2' })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('users-personal-grants.png'), fullPage: true })

  // 6. 切换至「概览与组织」「生效权限透视」与「登录与操作轨迹」核对全景信息
  await drawer.getByRole('tab', { name: '概览与组织' }).click()
  await expect(drawer).toContainText('平台运维部')
  await expect(drawer).toContainText('SRE工程师')

  await drawer.getByRole('tab', { name: '生效权限透视' }).click()
  await expect(drawer).toContainText('主机管理')
  await expect(drawer).toContainText('终端连接')

  await drawer.getByRole('tab', { name: '登录与操作轨迹' }).click()
  await expect(drawer).toContainText('10.10.1.8')
  await expect(drawer).toContainText('触发珠海站点巡检')

  await page.screenshot({ path: testInfo.outputPath('users-detail-drawer.png'), fullPage: true })
  api.assertSafeAndHandled()
})
