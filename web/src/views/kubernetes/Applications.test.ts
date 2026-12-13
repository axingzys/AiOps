import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { reactive } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
const api = vi.hoisted(() => ({ list: vi.fn(), timeline: vi.fn(), notes: vi.fn(), preview: vi.fn(), bind: vi.fn(), create: vi.fn(), update: vi.fn(), remove: vi.fn(), unbind: vi.fn(), note: vi.fn(), deleteNote: vi.fn() }))
const state = vi.hoisted(() => ({ route: { query: {} as Record<string, string> }, push: vi.fn(), replace: vi.fn() }))
const messagebox = vi.hoisted(() => ({ confirm: vi.fn() }))
vi.mock('element-plus', async importOriginal => {
  const actual = await importOriginal<typeof import('element-plus')>()
  return { ...actual, ElMessageBox: { ...actual.ElMessageBox, confirm: messagebox.confirm } }
})
vi.mock('vue-router', () => ({ useRoute: () => state.route, useRouter: () => ({ push: state.push, replace: state.replace }) }))
vi.mock('@/api/applications', () => ({ listApplications: api.list, getApplicationTimeline: api.timeline, listApplicationNotes: api.notes, previewApplicationBinding: api.preview, createApplicationBinding: api.bind, createApplication: api.create, updateApplication: api.update, deleteApplication: api.remove, deleteApplicationBinding: api.unbind, createApplicationNote: api.note, deleteApplicationNote: api.deleteNote }))
import Applications from './Applications.vue'
const when = '2026-10-03T01:00:00Z', window = { from: '2026-10-03T00:00:00Z', to: '2026-10-03T01:00:00Z' }
const app = { id: 'application-id', name: 'checkout', owner: 'ops', environment: 'staging', businessSystem: 'shop', description: '', visibility: 'shared' as const, canManage: true, createdAt: when, updatedAt: when }
const binding = { bindingId: 'binding-id', kind: 'external', status: 'ready', displayName: 'orders-db', externalRef: { kind: 'database', id: 7, identity: 'original-db-identity' }, verifiedAt: when }
const snapshot = () => ({ contextId: 'context-id', window, bindings: [binding], sources: ['available', 'empty', 'forbidden', 'unavailable', 'linked'].map((status, i) => ({ source: `source-${i}`, bindingId: binding.bindingId, status, collectedAt: when, items: [], truncated: false, ...(status === 'linked' ? { link: { path: '/asset/databases', query: { instanceId: '7', tab: 'audit' } } } : {}) })), items: [{ id: 'observation', source: 'kubernetes.observations', bindingId: binding.bindingId, kind: 'Pod', title: '当前状态', status: 'observed', severity: 'info', eventTime: null, receivedAt: null, collectedAt: when, timeBasis: 'collected_at' }], notes: [], notesAreUserStatements: true, notesTruncated: false, collectedAt: when })
const mountPage = () => mount(Applications, { global: { plugins: [ElementPlus], stubs: { ElDialog: { props: ['modelValue'], template: '<section v-if="modelValue"><slot /><slot name="footer" /></section>' } } } })
const button = (wrapper: ReturnType<typeof mountPage>, text: string) => wrapper.findAll('button').find(value => value.text().trim() === text)!
describe('application identities and evidence presentation', () => {
  beforeEach(() => {
    Object.values(api).forEach(mock => mock.mockReset()); messagebox.confirm.mockReset(); state.push.mockReset(); state.replace.mockReset(); state.route = reactive({ query: { applicationId: app.id, contextId: 'context-id', evidenceApplicationId: app.id, evidenceFrom: window.from, evidenceTo: window.to } })
    api.list.mockResolvedValue({ items: [app], truncated: false }); api.timeline.mockResolvedValue(snapshot()); api.preview.mockResolvedValue({ ...binding, bindingId: '' }); api.bind.mockResolvedValue(binding); api.note.mockResolvedValue({ id: 'note-id' })
  })
  it('distinguishes all source coverage states and all three timestamps without inventing event time', async () => {
    const wrapper = mountPage(); await flushPromises()
    for (const text of ['已采集证据', '窗口内没有证据', '当前无权读取', '来源暂不可用', '仅提供来源入口，未采集数据', '事件时间', '接收时间', '采集时间', '来源未提供']) expect(wrapper.text()).toContain(text)
    expect(api.timeline).toHaveBeenCalledWith(app.id, { from: new Date(window.from).toISOString(), to: new Date(window.to).toISOString() })
    await button(wrapper, '打开来源入口').trigger('click')
    expect(state.push).toHaveBeenCalledWith(expect.objectContaining({ path: '/asset/databases', query: expect.objectContaining({ instanceId: '7', evidenceApplicationId: app.id, evidenceFrom: window.from, evidenceTo: window.to }) }))
    wrapper.unmount()
  })
  it('requires identity preview, invalidates it when input changes and posts only the reviewed identity', async () => {
    const wrapper = mountPage(); await flushPromises(); await button(wrapper, '添加绑定').trigger('click')
    await wrapper.find('select[aria-label="资产类型"]').setValue('database'); await wrapper.find('input[aria-label="资产 ID"]').setValue('7')
    expect(button(wrapper, '确认绑定').attributes('disabled')).toBeDefined()
    await button(wrapper, '核实目标身份').trigger('submit'); await flushPromises()
    expect(api.preview).toHaveBeenCalledWith(app.id, { kind: 'external', externalRef: { kind: 'database', id: 7, identity: '' } })
    await wrapper.find('input[type="checkbox"]').setValue(true); await wrapper.find('input[aria-label="资产 ID"]').setValue('8')
    expect(button(wrapper, '确认绑定').attributes('disabled')).toBeDefined()
    await wrapper.find('input[aria-label="资产 ID"]').setValue('7'); await button(wrapper, '核实目标身份').trigger('submit'); await flushPromises(); await wrapper.find('input[type="checkbox"]').setValue(true); await button(wrapper, '确认绑定').trigger('click'); await flushPromises()
    expect(api.bind).toHaveBeenCalledWith(app.id, { kind: 'external', externalRef: binding.externalRef })
    wrapper.unmount()
  })
  it('clears cached identities when revalidation fails, hides forbidden target names and explains stale UID', async () => {
    const wrapper = mountPage(); await flushPromises(); expect(wrapper.text()).toContain('orders-db')
    api.timeline.mockResolvedValue({ ...snapshot(), bindings: [{ ...binding, status: 'forbidden' }, { ...binding, bindingId: 'stale-binding', status: 'stale' }], sources: [], items: [] })
    await wrapper.find('form.window-form').trigger('submit'); await flushPromises()
    expect(wrapper.text()).not.toContain('orders-db'); expect(wrapper.text()).not.toContain('original-db-identity'); expect(wrapper.text()).toContain('无权读取，身份已隐藏'); expect(wrapper.text()).toContain('目标已重建或身份变化，请重新绑定')
    api.timeline.mockRejectedValue({ response: { status: 403, data: { message: '无权读取应用' } } }); await wrapper.find('form.window-form').trigger('submit'); await flushPromises()
    expect(wrapper.text()).toContain('无权读取应用'); expect(wrapper.text()).not.toContain('original-db-identity')
    wrapper.unmount()
  })
  it('rejects windows longer than a day and keeps user assessments separate from collected evidence', async () => {
    const wrapper = mountPage(); await flushPromises()
    await wrapper.find('input[aria-label="证据窗口结束"]').setValue('2026-10-05T12:00:00')
    expect(button(wrapper, '读取固定窗口').attributes('disabled')).toBeDefined()
    await wrapper.find('form.window-form').trigger('submit'); await flushPromises(); expect(api.timeline).toHaveBeenCalledTimes(1)
    await wrapper.find('select[aria-label="记录类型"]').setValue('assessment'); await wrapper.find('textarea[aria-label="处置记录内容"]').setValue('待核实：可能与配置变更有关'); await wrapper.find('form.note-form').trigger('submit'); await flushPromises()
    expect(api.note).toHaveBeenCalledWith(app.id, 'assessment', '待核实：可能与配置变更有关')
    expect(wrapper.text()).toContain('不是自动采集的证据或已验证结论')
    wrapper.unmount()
  })
  it('saves all application ownership metadata with team-shared default and exposes failures in the editor', async () => {
    const wrapper = mountPage(); await flushPromises(); await button(wrapper, '新建应用').trigger('click')
    for (const [label, value] of [['应用名称', 'payments'], ['应用负责人', 'platform'], ['应用环境', 'test'], ['业务系统', 'billing']]) await wrapper.find(`input[aria-label="${label}"]`).setValue(value)
    api.create.mockRejectedValue({ response: { data: { message: '创建失败' } } }); await wrapper.find('form.stacked-form').trigger('submit'); await flushPromises()
    expect(api.create).toHaveBeenCalledWith({ name: 'payments', owner: 'platform', environment: 'test', businessSystem: 'billing', description: '', visibility: 'shared' }); expect(wrapper.text()).toContain('创建失败')
    wrapper.unmount()
  })

  it('applies same-application URL window changes and ignores a superseded timeline response', async () => {
    const wrapper = mountPage(); await flushPromises()
    let oldResponse!: (value: unknown) => void
    api.timeline.mockImplementationOnce(() => new Promise(resolve => { oldResponse = resolve }))
    await wrapper.find('form.window-form').trigger('submit')
    state.route.query = { ...state.route.query, evidenceFrom: '2026-10-03T01:00:00Z', evidenceTo: '2026-10-03T02:00:00Z' }; await flushPromises()
    expect(api.timeline).toHaveBeenLastCalledWith(app.id, { from: '2026-10-03T01:00:00.000Z', to: '2026-10-03T02:00:00.000Z' })
    oldResponse({ ...snapshot(), bindings: [{ ...binding, displayName: 'obsolete-snapshot-name' }] }); await flushPromises()
    expect(wrapper.text()).not.toContain('obsolete-snapshot-name')
    wrapper.unmount()
  })

  it('does not navigate back to the application when a pending save finishes after leaving the page', async () => {
    const wrapper = mountPage(); await flushPromises(); await button(wrapper, '新建应用').trigger('click'); await wrapper.find('input[aria-label="应用名称"]').setValue('new-app')
    let finish!: (value: unknown) => void; api.create.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await wrapper.find('form.stacked-form').trigger('submit'); wrapper.unmount(); state.replace.mockClear()
    finish({ ...app, id: 'new-app-id', name: 'new-app' }); await flushPromises()
    expect(state.replace).not.toHaveBeenCalled()
  })

  it('does not redirect or reload the old page when a confirmed deletion finishes after navigation', async () => {
    messagebox.confirm.mockResolvedValue('confirm')
    const wrapper = mountPage(); await flushPromises()
    let finish!: (value: unknown) => void; api.remove.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await button(wrapper, '删除应用').trigger('click'); await flushPromises(); expect(api.remove).toHaveBeenCalledWith(app.id)
    wrapper.unmount(); state.replace.mockClear(); api.list.mockClear(); finish(undefined); await flushPromises()
    expect(state.replace).not.toHaveBeenCalled(); expect(api.list).not.toHaveBeenCalled()
  })
})
