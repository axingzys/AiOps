import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ processes: vi.fn(), check: vi.fn(), install: vi.fn(), command: vi.fn() }))
vi.mock('@/api/arthas', () => ({ listJavaProcesses: api.processes, checkArthasInstalled: api.check, installArthas: api.install, executeArthasCommand: api.command }))
vi.mock('@/api/kubernetes', () => ({
  getClusterList: async () => [{ id: 1, name: 'k8s' }],
  getNamespaces: async () => [{ name: 'demo' }],
  getPods: async () => [{ name: 'java-pod' }],
  getPodDetail: async () => ({ metadata: { uid: 'pod-identity' }, spec: { containers: [{ name: 'app' }] } }),
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({}) }))
vi.mock('./composables/useKubernetesPreferences', () => ({
  preferenceField: (model: unknown) => model,
  useKubernetesPreferences: (options: any) => {
    options.namespace.value = 'demo'
    return { resolveCluster: () => 1, validateNamespaces: () => true, persist: vi.fn() }
  },
}))
import ApplicationDiagnosis from './ApplicationDiagnosis.vue'

const panel = { props: ['attached'], template: '<p class="panel-state">{{ attached ? "JVM panel connected" : "JVM panel disconnected" }}</p>' }
const mountPage = () => mount(ApplicationDiagnosis, { global: { plugins: [ElementPlus], stubs: {
  ElSelect: { props: ['modelValue', 'disabled'], emits: ['update:modelValue', 'change'], template: '<select :value="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.value); $emit(\'change\')"><slot /></select>' },
  ElOption: { props: ['value', 'label'], template: '<option :value="value">{{ label }}</option>' },
  DashboardPanel: panel, ThreadListPanel: panel, JvmInfoPanel: panel, SystemInfoPanel: panel, ThreadStackPanel: panel,
  FlameGraphPanel: panel, MethodTracePanel: panel, MethodWatchPanel: panel, MethodMonitorPanel: panel,
} } })
async function selectProcess(wrapper: ReturnType<typeof mountPage>) {
  await flushPromises()
  await wrapper.findAll('select')[2].setValue('java-pod'); await flushPromises()
  await wrapper.findAll('select')[3].setValue('app'); await flushPromises()
  await wrapper.findAll('select')[4].setValue('1'); await flushPromises()
}
const attach = (wrapper: ReturnType<typeof mountPage>) => wrapper.find('button.attach-btn').trigger('click')
const capability = { hasJava: true, hasArthas: false, javaMajor: 17, javaVersion: '17.0.19', hasAttach: false, toolkitAvailable: true, canDiagnose: true, diagnosticMode: 'platform_java17', reason: '使用平台诊断工具' }

describe('Java diagnosis connection capability', () => {
  beforeEach(() => {
    Object.values(api).forEach(mock => mock.mockReset())
    api.processes.mockResolvedValue([{ pid: '1', mainClass: 'java' }])
    api.check.mockResolvedValue(capability)
    api.install.mockResolvedValue({ connected: true, processId: '1', javaVersion: '17.0.19', diagnosticMode: 'platform_java17' })
    api.command.mockResolvedValue('Arthas server is going to shutdown')
  })
  it('connects a Java 17 JRE through the platform and waits for the real handshake', async () => {
    let finish!: (value: unknown) => void
    api.install.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountPage(); await selectProcess(wrapper); await attach(wrapper); await flushPromises()
    expect(api.check).toHaveBeenCalledWith(expect.objectContaining({ processId: '1', podUid: 'pod-identity' }))
    expect(api.install).toHaveBeenCalledWith(expect.objectContaining({ processId: '1', container: 'app', pod: 'java-pod' }))
    expect(wrapper.text()).toContain('正在准备平台诊断工具')
    expect(wrapper.text()).not.toContain('JVM panel connected')
    finish({ connected: true, processId: '1', javaVersion: '17.0.19', diagnosticMode: 'platform_java17' }); await flushPromises()
    expect(wrapper.text()).toContain('JVM panel connected')
    expect(wrapper.text()).toContain('已连接 Java 17.0.19')
    await wrapper.findAll('button').find(b => b.text() === '结束诊断')!.trigger('click'); await flushPromises()
    expect(api.command).toHaveBeenCalledWith(expect.objectContaining({ command: 'stop', processId: '1' }))
    expect(wrapper.text()).toContain('诊断已结束')
    wrapper.unmount()
  })
  it('deactivates streaming panels before waiting for Arthas stop', async () => {
    let finish!: (value: unknown) => void
    api.command.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountPage(); await selectProcess(wrapper); await attach(wrapper); await flushPromises()
    expect(wrapper.text()).toContain('JVM panel connected')
    await wrapper.findAll('button').find(b => b.text() === '结束诊断')!.trigger('click'); await flushPromises()
    expect(wrapper.text()).not.toContain('JVM panel connected')
    finish('Arthas server is going to shutdown'); await flushPromises()
    expect(wrapper.text()).toContain('诊断已结束')
    wrapper.unmount()
  })
  it('does not treat cached files as an attached JVM', async () => {
    api.check.mockResolvedValue({ ...capability, hasArthas: true })
    api.install.mockResolvedValue({ connected: false, processId: '1' })
    const wrapper = mountPage(); await selectProcess(wrapper); await attach(wrapper); await flushPromises()
    expect(api.install).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('尚未确认目标 JVM 连接')
    expect(wrapper.text()).not.toContain('JVM panel connected')
    wrapper.unmount()
  })
  it('shows the missing Attach/toolkit reason without claiming Java is absent', async () => {
    api.check.mockResolvedValue({ ...capability, canDiagnose: false, reason: '平台 Java 17 诊断工具包不可用，请检查平台镜像' })
    const wrapper = mountPage(); await selectProcess(wrapper); await attach(wrapper); await flushPromises()
    expect(wrapper.text()).toContain('平台 Java 17 诊断工具包不可用')
    expect(wrapper.text()).not.toContain('容器中未检测到Java环境')
    expect(api.install).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('preserves an execution failure as an execution failure', async () => {
    api.processes.mockRejectedValue(new Error('Java 进程读取失败，请检查 Pod 状态和容器执行权限'))
    const wrapper = mountPage(); await flushPromises()
    await wrapper.findAll('select')[2].setValue('java-pod'); await flushPromises()
    await wrapper.findAll('select')[3].setValue('app'); await flushPromises()
    expect(wrapper.text()).toContain('Java 进程读取失败')
    expect(wrapper.text()).not.toContain('该容器未检测到Java环境')
    expect(api.install).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
