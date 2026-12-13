import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElInput, ElMessageBox, ElPagination, ElRadioGroup } from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { NamespaceAccessGrant } from '@/api/namespaceAccess'

const api = vi.hoisted(() => ({ list: vi.fn(), options: vi.fn(), create: vi.fn(), get: vi.fn(), change: vi.fn(), download: vi.fn(), audits: vi.fn(), remove: vi.fn() }))
vi.mock('@/api/namespaceAccess', async importOriginal => ({ ...await importOriginal<typeof import('@/api/namespaceAccess')>(), listNamespaceAccess: api.list, getNamespaceAccessOptions: api.options, createNamespaceAccess: api.create, getNamespaceAccess: api.get, changeNamespaceAccess: api.change, downloadNamespaceAccess: api.download, getNamespaceAccessAudits: api.audits, deleteNamespaceAccess: api.remove }))
import UserAuthorizationsTab from './UserAuthorizationsTab.vue'

const grant: NamespaceAccessGrant = { id: 'grant-1', clusterId: 3, username: 'laiying', namespace: 'ids-service-dev', roleName: 'view', validityDays: 90, remark: '', state: 'active', operationId: 'op-1', createdBy: 1, creatorName: 'admin', createdAt: '2026-10-04T00:00:00Z', expiresAt: '2027-01-02T00:00:00Z', canDownload: true, canManage: true, canRetry: false, canDelete: false }
const failedGrant = { ...grant, state: 'failed', canDownload: false, canRetry: true, canDelete: true }
const confirmResult = 'confirm' as Awaited<ReturnType<typeof ElMessageBox.confirm>>
const camelKNotice = '用户配置继承 camel-k 中 Kamelet 的 get/list/watch 公共只读权限；撤销本条授权不会移除它。'
const prepareDownload = () => {
  api.download.mockResolvedValue(new Blob(['apiVersion: v1\nkind: Config\n'], { type: 'application/yaml' }))
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:namespace-access-test')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
}
const mountTab = () => mount(UserAuthorizationsTab, {
  props: { clusterId: 3, clusterName: 'k8s', namespace: 'ids-service-dev', namespaces: [{ name: 'ids-service-dev' }] as any },
  global: {
    plugins: [ElementPlus],
    stubs: {
      ResourceOperationsDrawer: true,
      ElDialog: { props: ['modelValue'], template: '<section v-if="modelValue"><slot /><slot name="footer" /></section>' },
      ElDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot /></aside>' },
    },
  },
})

describe('namespace access lifecycle', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    Object.values(api).forEach(mock => mock.mockReset())
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue(confirmResult)
    api.list.mockResolvedValue({ items: [grant], total: 1 })
    api.options.mockResolvedValue({ roles: ['view', 'edit', 'admin'].map(name => ({ name, available: true, rules: [{ resources: ['pods'], verbs: ['get', 'list'], apiGroups: [''] }] })) })
    api.audits.mockResolvedValue({ items: [] })
    api.get.mockResolvedValue(grant)
  })

  it('enables downloads only for server-verified active grants', async () => {
    api.list.mockResolvedValue({ items: [grant, { ...grant, id: 'pending', username: 'pending-user', state: 'issuing', canDownload: false, canManage: false }, { ...grant, id: 'revoked', username: 'revoked-user', state: 'revoked', canDownload: false, canManage: false }], total: 3 })
    const wrapper = mountTab(); await flushPromises()
    const downloads = wrapper.findAll('button').filter(button => button.text() === '下载')
    expect(downloads).toHaveLength(3)
    expect(downloads[0]!.attributes('disabled')).toBeUndefined()
    expect(downloads[1]!.attributes('disabled')).toBeDefined()
    expect(downloads[2]!.attributes('disabled')).toBeDefined()
    expect(api.download).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps a stable submission key after a lost response and defaults to view for 90 days', async () => {
    api.create.mockRejectedValue(new Error('连接中断'))
    const wrapper = mountTab(); await flushPromises()
    wrapper.vm.handleCreate(); await flushPromises()
    wrapper.findAllComponents(ElInput).find(input => input.props('placeholder') === '例如 laiying')!.vm.$emit('update:modelValue', 'alice')
    await flushPromises()
    const submit = wrapper.findAll('button').find(button => button.text() === '创建授权并生成配置')!
    await submit.trigger('click'); await flushPromises()
    await submit.trigger('click'); await flushPromises()
    expect(api.create).toHaveBeenCalledTimes(2)
    expect(api.create.mock.calls[0]![0]).toBe(3)
    expect(api.create.mock.calls[0]![1]).toMatchObject({ username: 'alice', namespace: 'ids-service-dev', roleName: 'view', validityDays: 90 })
    expect(api.create.mock.calls[0]![1].idempotencyKey).toBe(api.create.mock.calls[1]![1].idempotencyKey)
    wrapper.findComponent(ElRadioGroup).vm.$emit('update:modelValue', 'edit'); await flushPromises()
    await submit.trigger('click'); await flushPromises()
    expect(api.create.mock.calls[2]![1].idempotencyKey).not.toBe(api.create.mock.calls[0]![1].idempotencyKey)
    wrapper.unmount()
  })

  it('keeps the completed new grant accessible even when the current list filter hides it', async () => {
    api.list.mockResolvedValue({ items: [], total: 0 })
    api.create.mockResolvedValue(grant)
    const wrapper = mountTab(); await flushPromises()
    wrapper.vm.handleCreate(); await flushPromises()
    wrapper.findAllComponents(ElInput).find(input => input.props('placeholder') === '例如 laiying')!.vm.$emit('update:modelValue', 'laiying'); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '创建授权并生成配置')!.trigger('click'); await flushPromises()
    expect(api.get).toHaveBeenCalledWith(3, 'grant-1')
    expect(wrapper.text()).toContain('授权已生效，可以下载配置')
    expect(wrapper.findAll('button').some(button => button.text() === '下载 kubeconfig')).toBe(true)
    wrapper.unmount()
  })

  it('discards a slow response from the previously selected cluster', async () => {
    let resolveOld!: (value: unknown) => void
    api.list.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve })).mockResolvedValue({ items: [], total: 0 })
    const wrapper = mountTab(); await flushPromises()
    await wrapper.setProps({ clusterId: 4, clusterName: 'another-cluster' }); await flushPromises()
    resolveOld({ items: [grant], total: 1 }); await flushPromises()
    expect(wrapper.text()).not.toContain('laiying')
    expect(api.list.mock.calls[api.list.mock.calls.length - 1]![0]).toBe(4)
    wrapper.unmount()
  })

  it('blocks creation when the encryption/role preflight is unavailable', async () => {
    api.options.mockRejectedValue(new Error('用户授权加密密钥不可用'))
    const wrapper = mountTab(); await flushPromises(); wrapper.vm.handleCreate(); await flushPromises()
    expect(wrapper.text()).toContain('用户授权加密密钥不可用')
    expect(wrapper.findAll('button').find(button => button.text() === '创建授权并生成配置')!.attributes('disabled')).toBeDefined()
    expect(api.create).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('discloses inherited monitoring and catalog access and clears both when the cluster changes', async () => {
    const roles = [{ name: 'view', available: true, rules: [] }]
    const notice = '此集群向所有已认证用户开放 Kuboard 监控入口：kuboard / http:metrics-scraper:8000'
    api.options.mockResolvedValueOnce({ roles, notices: [notice, camelKNotice] }).mockResolvedValue({ roles })
    const wrapper = mountTab(); await flushPromises(); wrapper.vm.handleCreate(); await flushPromises()
    expect(wrapper.findAll('.el-alert--warning').map(alert => alert.text())).toEqual([notice, camelKNotice])
    expect(wrapper.findAll('button').find(button => button.text() === '创建授权并生成配置')!.attributes('disabled')).toBeUndefined()
    await wrapper.setProps({ clusterId: 4 }); await flushPromises(); wrapper.vm.handleCreate(); await flushPromises()
    expect(wrapper.text()).not.toContain(notice)
    expect(wrapper.text()).not.toContain(camelKNotice)
    wrapper.unmount()
  })

  it('downloads without a confirmation when the cluster has no public permissions', async () => {
    prepareDownload()
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click'); await flushPromises()
    expect(api.options).toHaveBeenCalledWith(3)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(api.download).toHaveBeenCalledWith(3, 'grant-1')
    expect(URL.createObjectURL).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('refreshes public notices for each download and waits for acknowledgement', async () => {
    prepareDownload()
    const monitoringNotice = '用户配置也继承 Kuboard 公共监控权限。'
    api.options.mockResolvedValueOnce({ roles: [], notices: [camelKNotice] }).mockResolvedValue({ roles: [], notices: [camelKNotice, monitoringNotice] })
    let confirm!: (value: typeof confirmResult) => void
    vi.mocked(ElMessageBox.confirm).mockImplementation(() => new Promise(resolve => { confirm = resolve }))
    const wrapper = mountTab(); await flushPromises()
    const download = () => wrapper.findAll('button').find(button => button.text() === '下载')!
    await download().trigger('click'); await flushPromises()
    expect(ElMessageBox.confirm).toHaveBeenCalledWith(expect.stringContaining(camelKNotice), '下载配置的公共权限', expect.objectContaining({ confirmButtonText: '知晓并下载' }))
    expect(api.download).not.toHaveBeenCalled()
    await download().trigger('click'); await flushPromises()
    expect(api.options).toHaveBeenCalledTimes(1)
    confirm(confirmResult); await flushPromises()
    expect(api.download).toHaveBeenCalledTimes(1)
    await download().trigger('click'); await flushPromises()
    expect(api.options).toHaveBeenCalledTimes(2)
    expect(ElMessageBox.confirm).toHaveBeenLastCalledWith(expect.stringContaining(monitoringNotice), '下载配置的公共权限', expect.anything())
    expect(api.download).toHaveBeenCalledTimes(1)
    confirm(confirmResult); await flushPromises()
    expect(api.download).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('cancels a download without requesting credential content', async () => {
    api.options.mockResolvedValue({ roles: [], notices: [camelKNotice] })
    vi.mocked(ElMessageBox.confirm).mockRejectedValue('cancel')
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click'); await flushPromises()
    expect(api.download).not.toHaveBeenCalled()
    expect(wrapper.findAll('button').find(button => button.text() === '下载')!.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('blocks download when live public permissions cannot be read', async () => {
    api.options.mockRejectedValue(new Error('检查 Camel K 公共目录权限失败：集群凭据权限不足'))
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click'); await flushPromises()
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(api.download).not.toHaveBeenCalled()
    expect(wrapper.findAll('button').find(button => button.text() === '下载')!.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('discards public notices from a previous cluster before requesting a download', async () => {
    let resolveOptions!: (value: unknown) => void
    api.options.mockImplementationOnce(() => new Promise(resolve => { resolveOptions = resolve }))
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click')
    api.list.mockResolvedValue({ items: [], total: 0 })
    await wrapper.setProps({ clusterId: 4 }); await flushPromises()
    resolveOptions({ roles: [], notices: [camelKNotice] }); await flushPromises()
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(api.download).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('does not download after switching clusters while acknowledgement is open', async () => {
    api.options.mockResolvedValue({ roles: [], notices: [camelKNotice] })
    let confirm!: (value: typeof confirmResult) => void
    vi.mocked(ElMessageBox.confirm).mockImplementation(() => new Promise(resolve => { confirm = resolve }))
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click'); await flushPromises()
    api.list.mockResolvedValue({ items: [], total: 0 })
    await wrapper.setProps({ clusterId: 4 }); await flushPromises()
    confirm(confirmResult); await flushPromises()
    expect(api.download).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('does not save credential content if server preflight rejects a changed Role', async () => {
    prepareDownload()
    api.options.mockResolvedValue({ roles: [], notices: [camelKNotice] })
    api.download.mockRejectedValue({ response: { data: { message: '检测到额外授权：RoleBinding camel-k/camel-k-kamelet-viewer' } } })
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '下载')!.trigger('click'); await flushPromises()
    expect(api.download).toHaveBeenCalledWith(3, 'grant-1')
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('only offers deletion when the server permits it and cancellation preserves the record', async () => {
    api.list.mockResolvedValue({ items: [grant, { ...failedGrant, id: 'failed' }, { ...grant, id: 'running', state: 'issuing', canDownload: false }, { ...grant, id: 'uncertain', state: 'needs_attention', canDownload: false }], total: 4 })
    vi.mocked(ElMessageBox.confirm).mockRejectedValue('cancel')
    const wrapper = mountTab(); await flushPromises()
    const buttons = wrapper.findAll('button').filter(button => button.text() === '删除')
    expect(buttons).toHaveLength(1)
    await buttons[0]!.trigger('click'); await flushPromises()
    expect(ElMessageBox.confirm).toHaveBeenCalledWith(expect.stringContaining('laiying 在 ids-service-dev'), '删除授权记录', expect.anything())
    expect(api.remove).not.toHaveBeenCalled()
    expect(wrapper.findAll('.el-table__row')).toHaveLength(4)
    wrapper.unmount()
  })

  it('removes a failed record and clears its latest status and detail drawer', async () => {
    api.list.mockResolvedValue({ items: [failedGrant], total: 1 })
    api.change.mockResolvedValue(failedGrant)
    api.get.mockResolvedValue(failedGrant)
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '重试')!.trigger('click'); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '详情')!.trigger('click'); await flushPromises()
    expect(wrapper.find('aside').exists()).toBe(true)
    expect(wrapper.find('.latest-content').exists()).toBe(true)
    api.list.mockResolvedValue({ items: [], total: 0 })
    api.remove.mockResolvedValue(undefined)
    await wrapper.findAll('button').find(button => button.text() === '删除')!.trigger('click'); await flushPromises()
    expect(api.remove).toHaveBeenCalledWith(3, 'grant-1')
    expect(wrapper.find('aside').exists()).toBe(false)
    expect(wrapper.find('.latest-content').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('laiying')
    const counts = wrapper.emitted('count-update')!
    expect(counts[counts.length - 1]).toEqual([0])
    wrapper.unmount()
  })

  it('keeps a record when backend cleanup checks block deletion', async () => {
    api.list.mockResolvedValue({ items: [failedGrant], total: 1 })
    api.remove.mockRejectedValue({ response: { data: { message: '仍存在授权绑定，请先撤销授权再删除记录' } } })
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '删除')!.trigger('click'); await flushPromises()
    expect(api.remove).toHaveBeenCalledWith(3, 'grant-1')
    expect(wrapper.text()).toContain('laiying')
    expect(wrapper.findAll('button').find(button => button.text() === '删除')!.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('does not delete after switching clusters while confirmation is open', async () => {
    api.list.mockResolvedValue({ items: [failedGrant], total: 1 })
    let confirm!: (value: typeof confirmResult) => void
    vi.mocked(ElMessageBox.confirm).mockImplementation(() => new Promise(resolve => { confirm = resolve }))
    const wrapper = mountTab(); await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '删除')!.trigger('click')
    api.list.mockResolvedValue({ items: [], total: 0 })
    await wrapper.setProps({ clusterId: 4 }); await flushPromises()
    confirm(confirmResult); await flushPromises()
    expect(api.remove).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('returns to the previous page after deleting the last record on a page', async () => {
    api.list.mockResolvedValue({ items: [failedGrant], total: 21 })
    const wrapper = mountTab(); await flushPromises()
    wrapper.findComponent(ElPagination).vm.$emit('update:current-page', 2); await flushPromises()
    api.list.mockResolvedValueOnce({ items: [], total: 20 }).mockResolvedValue({ items: [grant], total: 20 })
    api.remove.mockResolvedValue(undefined)
    await wrapper.findAll('button').find(button => button.text() === '删除')!.trigger('click'); await flushPromises()
    expect(api.list.mock.calls[api.list.mock.calls.length - 1]![1].page).toBe(1)
    expect(wrapper.findComponent(ElPagination).props('currentPage')).toBe(1)
    wrapper.unmount()
  })
})
