import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import ElementPlus from 'element-plus'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Roles from './Roles.vue'
import RoleMenuMatrix from './roles/RoleMenuMatrix.vue'
import RoleMembersPanel from './roles/RoleMembersPanel.vue'
import ResourceReverseLookup from './roles/ResourceReverseLookup.vue'

const routerHarness = vi.hoisted(() => ({
  route: null as any,
  push: vi.fn(),
  replace: vi.fn(),
}))

const roleApiMocks = vi.hoisted(() => ({
  getRoleList: vi.fn(),
  getAllRoles: vi.fn(),
  getRole: vi.fn(),
  createRole: vi.fn(),
  updateRole: vi.fn(),
  deleteRole: vi.fn(),
  getRoleMenus: vi.fn(),
  assignRoleMenus: vi.fn(),
  getRoleUsers: vi.fn(),
  assignRoleUsers: vi.fn(),
  removeRoleUser: vi.fn(),
}))

const menuApiMocks = vi.hoisted(() => ({
  getMenuTree: vi.fn(),
}))

const userApiMocks = vi.hoisted(() => ({
  getUserList: vi.fn(),
  getUserEffectivePermissions: vi.fn(),
}))

const assetPermMocks = vi.hoisted(() => ({
  getAssetPermissions: vi.fn(),
  createAssetPermission: vi.fn(),
  updateAssetPermission: vi.fn(),
  deleteAssetPermission: vi.fn(),
  getAssetPermissionDetail: vi.fn(),
  previewAssetPermission: vi.fn(),
}))

const assetGroupMocks = vi.hoisted(() => ({
  getGroupTree: vi.fn(),
}))

const dbApiMocks = vi.hoisted(() => ({
  listDatabaseInstancePermissions: vi.fn(),
  listDatabaseInstances: vi.fn(),
  listInstanceDatabases: vi.fn(),
  upsertDatabaseInstancePermission: vi.fn(),
  deleteDatabaseInstancePermission: vi.fn(),
}))

const k8sApiMocks = vi.hoisted(() => ({
  getClusterList: vi.fn(),
  getNamespaces: vi.fn(),
}))

const memberAccessMocks = vi.hoisted(() => ({
  listMemberRoles: vi.fn(),
  listPlatformRoleTemplates: vi.fn(),
  createPlatformRoleTemplate: vi.fn(),
  removePlatformRoleTemplate: vi.fn(),
  memberAccessError: (e: any) => e?.message || 'err',
}))

vi.mock('vue-router', async () => {
  const { reactive: makeReactive } = await import('vue')
  routerHarness.route = makeReactive({ path: '/roles', query: {} as Record<string, unknown> })
  return {
    useRoute: () => routerHarness.route,
    useRouter: () => ({ push: routerHarness.push, replace: routerHarness.replace }),
  }
})

vi.mock('@/stores/permission', () => ({
  usePermissionStore: () => ({
    has: (code: string) => code === 'platform:permissions:manage' || code === 'database:permissions:manage',
  }),
}))

vi.mock('@/api/role', () => roleApiMocks)
vi.mock('@/api/menu', () => menuApiMocks)
vi.mock('@/api/user', () => userApiMocks)
vi.mock('@/api/assetPermission', () => assetPermMocks)
vi.mock('@/api/assetGroup', () => assetGroupMocks)
vi.mock('@/api/host', () => ({ getHostList: vi.fn().mockResolvedValue({ list: [], total: 0 }) }))
vi.mock('@/api/database', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/database')>(),
  ...dbApiMocks,
}))
vi.mock('@/api/kubernetes', () => k8sApiMocks)
vi.mock('@/api/memberAccess', () => memberAccessMocks)

const sampleRoles = [
  {
    ID: 2,
    name: '开发',
    code: 'kaifa',
    description: '研发排查与只读观测',
    status: 1,
    sort: 1,
    userCount: 4,
    menuCount: 12,
    assetGrantCount: 2,
    databaseGrantCount: 1,
    k8sGrantCount: 3,
  },
  {
    ID: 3,
    name: '已停用审计',
    code: 'legacy_audit',
    description: '旧版临时角色',
    status: 0,
    sort: 2,
    userCount: 0,
    menuCount: 5,
    assetGrantCount: 0,
    databaseGrantCount: 0,
    k8sGrantCount: 0,
  },
]

const sampleMenuTree = [
  {
    ID: 10,
    name: '资产管理',
    code: 'asset-management',
    type: 1,
    status: 1,
    children: [
      {
        ID: 11,
        name: '主机管理',
        code: 'host-management',
        type: 2,
        status: 1,
        children: [
          { ID: 12, name: '查看主机', code: 'host:view', type: 3, status: 1, children: [] },
          { ID: 13, name: '删除主机', code: 'host:delete', type: 3, status: 1, children: [] },
        ],
      },
      {
        ID: 14,
        name: '权限配置',
        code: 'asset_permission',
        type: 2,
        status: 1,
        children: [],
      },
    ],
  },
]

const wrappers: VueWrapper[] = []

function mountWithPlugins(component: any, options: Record<string, any> = {}) {
  const wrapper = mount(component, {
    ...options,
    global: {
      plugins: [ElementPlus],
      directives: { perm: () => {} },
      ...(options.global || {}),
    },
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('Role & Authorization Workbench', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routerHarness.route.query = reactive({})
    routerHarness.replace.mockImplementation(async ({ query }: any) => {
      routerHarness.route.query = { ...(query || {}) }
    })
    roleApiMocks.getRoleList.mockResolvedValue({ list: sampleRoles, total: sampleRoles.length })
    roleApiMocks.getRoleMenus.mockImplementation(async (id: number) => ({
      ID: id,
      menus: [{ ID: 10 }, { ID: 11 }, { ID: 12 }, { ID: 14 }],
    }))
    roleApiMocks.assignRoleMenus.mockResolvedValue(undefined)
    roleApiMocks.getRoleUsers.mockResolvedValue({
      list: [{ ID: 21, username: 'alice', realName: '爱丽丝', email: 'alice@example.com', status: 1, department: { name: '研发中心' } }],
      total: 1,
    })
    roleApiMocks.assignRoleUsers.mockResolvedValue(undefined)
    roleApiMocks.removeRoleUser.mockResolvedValue(undefined)
    menuApiMocks.getMenuTree.mockResolvedValue(sampleMenuTree)
    userApiMocks.getUserList.mockResolvedValue({ list: [], total: 0 })
    assetPermMocks.getAssetPermissions.mockResolvedValue({
      list: [{ id: 101, roleId: 2, roleName: '开发', assetGroupId: 5, assetGroupName: '生产应用', includeChildren: true, hostIds: [], permissions: 1 }],
      total: 1,
    })
    assetGroupMocks.getGroupTree.mockResolvedValue([{ id: 5, name: '生产应用', children: [] }])
    dbApiMocks.listDatabaseInstancePermissions.mockResolvedValue({ list: [], total: 0, permissionMode: 'auto_compat', permissionModeText: '自动兼容' })
    dbApiMocks.listDatabaseInstances.mockResolvedValue({ list: [], total: 0 })
    k8sApiMocks.getClusterList.mockResolvedValue([{ id: 1, name: 'prod-k8s', alias: '智能调度生产环境' }])
    k8sApiMocks.getNamespaces.mockResolvedValue([{ name: 'prod' }])
    memberAccessMocks.listMemberRoles.mockResolvedValue([])
    memberAccessMocks.listPlatformRoleTemplates.mockResolvedValue([])
  })

  afterEach(() => {
    wrappers.splice(0).forEach(w => w.unmount())
  })

  it('renders full-page Master-Detail layout with zero right-side permission drawer', async () => {
    const wrapper = mountWithPlugins(Roles)
    await flushPromises()

    expect(wrapper.find('.el-drawer').exists()).toBe(false)
    expect(wrapper.text()).toContain('角色与权限中心')
    expect(wrapper.text()).toContain('开发')
    expect(wrapper.text()).toContain('4 成员')
    expect(wrapper.text()).toContain('功能菜单与动作')
    expect(wrapper.text()).toContain('主机与分组')
    expect(wrapper.text()).toContain('数据库实例')
    expect(wrapper.text()).toContain('Kubernetes')
    expect(wrapper.text()).toContain('角色成员')
  })

  it('switches roles cleanly and displays disabled role notice', async () => {
    const wrapper = mountWithPlugins(Roles)
    await flushPromises()

    const roleButtons = wrapper.findAll('.rw-role-item')
    expect(roleButtons).toHaveLength(2)
    await roleButtons[1].trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('该角色当前已停用')
    expect(routerHarness.replace).toHaveBeenCalledWith({
      path: '/roles',
      query: { roleId: '3' },
    })
  })

  it('preserves hidden retired permissions and tracks dirty diff in RoleMenuMatrix', async () => {
    const wrapper = mountWithPlugins(RoleMenuMatrix, {
      props: { roleId: 2, canManage: true },
    })
    await flushPromises()

    // Retired asset_permission (id 14) is hidden from UI but preserved on save
    expect(wrapper.text()).not.toContain('权限配置')
    expect(wrapper.find('.rw-dirty-bar').exists()).toBe(false)

    // Click "全选本模块" to add id 13 (删除主机)
    const selectAllBtn = wrapper.findAll('button').find(btn => btn.text() === '全选本模块')
    expect(selectAllBtn).toBeDefined()
    await selectAllBtn!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.rw-dirty-bar').exists()).toBe(true)
    expect(wrapper.text()).toContain('+1 新增')

    const saveBtn = wrapper.findAll('button').find(btn => btn.text() === '保存菜单变更')
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(roleApiMocks.assignRoleMenus).toHaveBeenCalledWith(2, expect.arrayContaining([10, 11, 12, 13, 14]))
  })

  it('displays role members in RoleMembersPanel', async () => {
    const wrapper = mountWithPlugins(RoleMembersPanel, {
      props: { roleId: 2, roleName: '开发', canManage: true },
    })
    await flushPromises()

    expect(roleApiMocks.getRoleUsers).toHaveBeenCalledWith(2, expect.objectContaining({ page: 1 }))
    expect(wrapper.text()).toContain('爱丽丝')
    expect(wrapper.text()).toContain('研发中心')
  })

  it('supports reverse resource lookup and jumps back to role configuration', async () => {
    const wrapper = mountWithPlugins(ResourceReverseLookup, {
      props: { domain: 'hosts' },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('生产应用')
    expect(wrapper.text()).toContain('含子分组')

    const jumpBtn = wrapper.findAll('button').find(btn => btn.text() === '配置此角色')
    expect(jumpBtn).toBeDefined()
    await jumpBtn!.trigger('click')
    expect(wrapper.emitted('configure-role')?.[0]).toEqual([2, 'hosts'])
  })
})
