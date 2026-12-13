import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ getCurrentClusterAccess: vi.fn(), listMemberGrants: vi.fn(), listMemberRoles: vi.fn(), searchPlatformMembers: vi.fn(), createMemberGrant: vi.fn(), revokeMemberGrant: vi.fn(), previewMemberMigration: vi.fn(), memberAccessError: (error: any) => error.message }))
vi.mock('@/api/memberAccess', () => api)
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
import MyPermissionsTab from './MyPermissionsTab.vue'
import PlatformMembersTab from './PlatformMembersTab.vue'
const global = { stubs: {
  ElAlert: { props: ['title'], template: '<p role="alert">{{ title }}</p>' }, ElTable: { props: ['data'], template: '<div>{{ JSON.stringify(data) }}</div>' },
  ElTableColumn: true, ElTag: { template: '<span><slot /></span>' }, ElDialog: true, ElEmpty: { props: ['description'], template: '<p>{{ description }}</p>' }, ElInput: true,
  ElCollapse: true, ElCollapseItem: true, ElForm: true, ElFormItem: true, ElSelect: true, ElOption: true, ElOptionGroup: true, ElRadioGroup: true, ElRadioButton: true, ElCheckbox: true,
  ElButton: { template: '<button><slot /></button>' }
}, directives: { loading: () => {} } }
const access = (clusterId: number) => ({ clusterId, userId: 2, platformAdmin: false, credentialReady: true, allNamespaces: false, namespaces: ['apps'], clusterActions: [], namespaceActions: { apps: ['pods.view'] }, grants: [{ id: 1, roleName: `role-${clusterId}`, roleNamespace: 'apps', roleType: 'Role', scope: 'namespace', legacy: false }], warnings: [] })
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }
describe('member access safe state', () => {
  beforeEach(() => { Object.values(api).forEach(value => { if (vi.isMockFunction(value)) value.mockReset() }); api.listMemberRoles.mockResolvedValue([]); api.listMemberGrants.mockResolvedValue([]) })
  it('clears old effective permissions when a refresh is denied', async () => {
    api.getCurrentClusterAccess.mockResolvedValueOnce(access(4)).mockRejectedValueOnce(new Error('当前账号无权访问'))
    const wrapper = mount(MyPermissionsTab, { props: { clusterId: 4 }, global }); await flushPromises()
    expect(wrapper.text()).toContain('role-4')
    await (wrapper.vm as any).loadData(); await flushPromises()
    expect(wrapper.text()).toContain('当前账号无权访问'); expect(wrapper.text()).not.toContain('role-4'); wrapper.unmount()
  })
  it('discards permissions returned after switching clusters', async () => {
    const first = deferred<any>(); api.getCurrentClusterAccess.mockReturnValueOnce(first.promise).mockResolvedValueOnce(access(5))
    const wrapper = mount(MyPermissionsTab, { props: { clusterId: 4 }, global }); await wrapper.setProps({ clusterId: 5 }); await flushPromises(); first.resolve(access(4)); await flushPromises()
    expect(wrapper.text()).toContain('role-5'); expect(wrapper.text()).not.toContain('role-4'); wrapper.unmount()
  })
  it('does not retain members from a previously accessible cluster after a denial', async () => {
    api.listMemberGrants.mockResolvedValueOnce([{ id: 1, username: 'old-member', realName: '', roleName: 'old-role', roleNamespace: 'apps', scope: 'namespace', legacy: false }]).mockRejectedValueOnce(new Error('成员授权管理仅限管理员'))
    const wrapper = mount(PlatformMembersTab, { props: { clusterId: 4, namespaces: [] }, global }); await flushPromises(); expect(wrapper.text()).toContain('old-member')
    await wrapper.setProps({ clusterId: 5 }); await flushPromises(); expect(wrapper.text()).toContain('成员授权管理仅限管理员'); expect(wrapper.text()).not.toContain('old-member'); expect(api.createMemberGrant).not.toHaveBeenCalled(); wrapper.unmount()
  })
  it('discards delayed member lists when the scope changes', async () => {
    const first = deferred<any>(); api.listMemberGrants.mockReturnValueOnce(first.promise).mockResolvedValueOnce([])
    const wrapper = mount(PlatformMembersTab, { props: { clusterId: 4, namespaces: [] }, global }); await wrapper.setProps({ clusterId: 5 }); await flushPromises(); first.resolve([{ id: 1, username: 'late-member', roleName: 'old-role', roleNamespace: 'apps' }]); await flushPromises()
    expect(wrapper.text()).not.toContain('late-member'); wrapper.unmount()
  })
  it('does not grant into another cluster when form validation completes after a scope switch', async () => {
    const validation = deferred<boolean>()
    const wrapper = mount(PlatformMembersTab, { props: { clusterId: 4, namespaces: [{ name: 'apps', status: 'Active', age: '1d', labels: {} }] }, global }); await flushPromises()
    const vm = (wrapper.vm as any).$?.setupState
    vm.dialogVisible = true
    vm.roles = [{ name: 'opshub-v2-namespace-viewer', displayName: '只读', scope: 'namespace', scopes: ['namespace'], sensitive: false, rules: [] }]
    Object.assign(vm.form, { clusterId: 4, userId: 2, scope: 'namespace', namespaces: ['apps'], roleName: 'opshub-v2-namespace-viewer' })
    vm.formRef = { validate: () => validation.promise }
    const pending = vm.submit()
    await wrapper.setProps({ clusterId: 5 }); validation.resolve(true); await pending; await flushPromises()
    expect(api.createMemberGrant).not.toHaveBeenCalled(); wrapper.unmount()
  })
})
