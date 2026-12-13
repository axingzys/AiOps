import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Desktop from './Desktop.vue'
import {
  claimDesktopSessionLease,
  saveDesktopReloadState,
  upsertPersistedTask,
} from '@/utils/desktopTransferStore'

const api = vi.hoisted(() => ({ getDesktopSession: vi.fn(), getDesktopFileCapabilities: vi.fn(), heartbeatDesktopSession: vi.fn(), closeDesktopSession: vi.fn(), createDesktopSession: vi.fn() }))
const lifecycle = vi.hoisted(() => ({ shutdown: vi.fn(), replace: vi.fn(), recordingFailed: false }))
vi.mock('@/api/host', () => api)
vi.mock('@/api/desktopFiles', () => ({ getDesktopFileCapabilities: api.getDesktopFileCapabilities }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { sessionId: '42', hostName: 'Windows' } }), useRouter: () => ({ push: vi.fn(), replace: lifecycle.replace }) }))
const passthrough = { template: '<div><slot /></div>' }
const mountDesktop = () => shallowMount(Desktop, {
  global: {
    directives: { loading: {} },
    stubs: {
      IronRDPDesktop: {
        name: 'IronRDPDesktop', props: ['sessionId', 'connectionMode', 'fixedResolution'], emits: ['connected', 'closed', 'resize-retry'],
        mounted() { this.$emit('connected') },
        methods: { async shutdown() { await lifecycle.shutdown(); this.$emit('closed') } },
        computed: { recordingFailed() { return lifecycle.recordingFailed } }, template: '<div />',
      },
      HostFilePanel: { name: 'HostFilePanel', props: ['hostId', 'desktopSessionId', 'fileCapabilities'], template: '<div>文件目录</div>' },
      ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
      ElButton: { template: '<button><slot /></button>' },
      ElDropdown: passthrough,
      ElDropdownMenu: passthrough,
      ElDropdownItem: passthrough,
      ElEmpty: { props: ['description'], template: '<div>{{ description }}<slot /></div>' }, ElResult: passthrough,
    },
  },
})

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  api.getDesktopSession.mockResolvedValue({ hostId: 99, hostName: 'Windows 生产机', userId: 7 })
  api.closeDesktopSession.mockResolvedValue({})
  api.heartbeatDesktopSession.mockResolvedValue({})
  api.createDesktopSession.mockResolvedValue({ sessionId: 43 })
  lifecycle.shutdown.mockResolvedValue(undefined)
  lifecycle.recordingFailed = false
})

const connect = async (wrapper: ReturnType<typeof mountDesktop>) => {
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text() === '连接桌面')!.trigger('click')
  await flushPromises()
}

describe('desktop connection modes', () => {
  it('allows choosing before connecting and remembers the selection for this user', async () => {
    const wrapper = mountDesktop()
    await flushPromises()
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).exists()).toBe(false)
    await wrapper.get('select').setValue('low_bandwidth')
    await connect(wrapper)
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).props('connectionMode')).toBe('low_bandwidth')
    expect(localStorage.getItem('desktop.connection-mode.7')).toBe('low_bandwidth')
    wrapper.unmount()
    const next = mountDesktop()
    await flushPromises()
    expect((next.get('select').element as HTMLSelectElement).value).toBe('low_bandwidth')
    next.unmount()
  })

  it('flushes the old recording and closes its session before creating a new one', async () => {
    const wrapper = mountDesktop()
    await connect(wrapper)
    let finishRecording!: () => void
    lifecycle.shutdown.mockReturnValue(new Promise<void>(resolve => { finishRecording = resolve }))
    await wrapper.get('select').setValue('low_bandwidth')
    await wrapper.get('input[type=checkbox]').setValue(true)
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).props('connectionMode')).toBe('high_quality')
    await wrapper.findAll('button').find(button => button.text() === '应用并重新连接')!.trigger('click')
    await flushPromises()
    expect(api.closeDesktopSession).not.toHaveBeenCalled()
    expect(api.createDesktopSession).not.toHaveBeenCalled()
    finishRecording(); await flushPromises()
    expect(api.closeDesktopSession).toHaveBeenCalledWith(42)
    expect(api.closeDesktopSession.mock.invocationCallOrder[0]).toBeLessThan(api.createDesktopSession.mock.invocationCallOrder[0]!)
    expect(api.createDesktopSession).toHaveBeenCalledWith(99, { width: 1280, height: 720 })
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).props()).toMatchObject({ sessionId: 43, connectionMode: 'low_bandwidth', fixedResolution: true })
    expect(localStorage.getItem('desktop.fixed-resolution.7')).toBe('true')
    expect(lifecycle.replace).toHaveBeenCalledWith({ path: '/desktop', query: { sessionId: '43', hostName: 'Windows 生产机' } })
    wrapper.unmount()
  })

  it.each(['recording', 'close'])('does not open a replacement when %s fails', async failure => {
    const wrapper = mountDesktop()
    await connect(wrapper)
    if (failure === 'recording') lifecycle.recordingFailed = true
    else api.closeDesktopSession.mockRejectedValueOnce(new Error('offline'))
    await wrapper.get('select').setValue('low_bandwidth')
    await wrapper.findAll('button').find(button => button.text() === '应用并重新连接')!.trigger('click')
    await flushPromises()
    expect(api.createDesktopSession).not.toHaveBeenCalled()
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).props('sessionId')).toBe(42)
    wrapper.unmount()
  })
})

describe('desktop file drawer', () => {
  it('keeps the desktop usable and explains that its Agent needs upgrading', async () => {
    api.getDesktopFileCapabilities.mockResolvedValue({ available: false, reason: '请升级 Windows Agent 后使用文件管理' })
    const wrapper = mountDesktop()
    await connect(wrapper)
    await wrapper.findAll('button').find(button => button.text() === '文件管理')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('请升级 Windows Agent 后使用文件管理')
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'HostFilePanel' }).exists()).toBe(false)
    expect(wrapper.text()).not.toContain('映射盘')
    wrapper.unmount()
  })

  it('uses the server session host and passes capabilities to the shared file panel', async () => {
    const capabilities = { protocolVersion: 2, available: true, browse: true, upload: false, download: true, cancel: true, maxUploadBytes: 1024 }
    api.getDesktopFileCapabilities.mockResolvedValue(capabilities)
    const wrapper = mountDesktop()
    await connect(wrapper)
    await wrapper.findAll('button').find(button => button.text() === '文件管理')!.trigger('click')
    await flushPromises()
    const panel = wrapper.findComponent({ name: 'HostFilePanel' })
    expect(panel.props('hostId')).toBe(99)
    expect(panel.props('desktopSessionId')).toBe(42)
    expect(panel.props('fileCapabilities')).toEqual(capabilities)
    expect(wrapper.findComponent({ name: 'IronRDPDesktop' }).exists()).toBe(true)
    wrapper.unmount()
  })

  it('isolates cloned tabs from closing the original session and allocates a new session on connect', async () => {
    claimDesktopSessionLease(42, 'tab-original')
    upsertPersistedTask({
      id: 'aaaa1111-1111-4111-8111-111111111111',
      userId: 7,
      hostId: 99,
      fileName: 'bundle.zip',
      remoteName: 'bundle.zip',
      fileSize: 8 * 1024 * 1024,
      lastModified: 1700000000,
      targetPath: 'C:\\Users\\admin',
      conflictPolicy: 'rename',
      progress: 50,
      offset: 4 * 1024 * 1024,
      status: 'uploading',
      ownerTabId: 'tab-original',
      ownerLeaseAt: Date.now(),
    })
    api.getDesktopSession.mockResolvedValue({ hostId: 99, hostName: 'Windows 生产机', userId: 7, status: 'active' })
    api.getDesktopFileCapabilities.mockResolvedValue({
      protocolVersion: 3, available: true, browse: true, upload: true, download: true, cancel: true,
      resumableUpload: true, maxUploadBytes: 512 * 1024 * 1024,
    })

    const cloned = mountDesktop()
    await flushPromises()
    // Cloned tab auto-opens file drawer to mirror active upload without sending heartbeat or closing session 42
    expect(api.heartbeatDesktopSession).not.toHaveBeenCalled()
    expect(cloned.text()).toContain('文件管理 (1)')
    expect(cloned.findComponent({ name: 'HostFilePanel' }).exists()).toBe(true)

    // Unmounting cloned tab must NOT close original tab's session 42
    cloned.unmount()
    expect(api.closeDesktopSession).not.toHaveBeenCalled()
  })

  it('auto-allocates a replacement session and reopens file drawer after F5 page reload', async () => {
    upsertPersistedTask({
      id: 'bbbb2222-2222-4222-8222-222222222222',
      userId: 7,
      hostId: 99,
      fileName: 'installer.msi',
      remoteName: 'installer.msi',
      fileSize: 4 * 1024 * 1024,
      lastModified: 1700000000,
      targetPath: 'C:\\Users\\admin',
      conflictPolicy: 'rename',
      progress: 35,
      offset: 1_500_000,
      status: 'pending',
    })
    saveDesktopReloadState({ sessionId: 42, hostId: 99, drawerOpen: true })
    api.getDesktopSession.mockResolvedValue({ hostId: 99, hostName: 'Windows 生产机', userId: 7, status: 'closed' })
    api.getDesktopFileCapabilities.mockResolvedValue({
      protocolVersion: 3, available: true, browse: true, upload: true, download: true, cancel: true,
      resumableUpload: true, maxUploadBytes: 512 * 1024 * 1024,
    })

    const reloaded = mountDesktop()
    await flushPromises()
    expect(api.createDesktopSession).toHaveBeenCalledWith(99, expect.objectContaining({ width: 1280, height: 720 }))
    expect(lifecycle.replace).toHaveBeenCalledWith({ path: '/desktop', query: { sessionId: '43', hostName: 'Windows 生产机' } })
    expect(reloaded.findComponent({ name: 'IronRDPDesktop' }).props('sessionId')).toBe(43)
    expect(reloaded.findComponent({ name: 'HostFilePanel' }).exists()).toBe(true)
    reloaded.unmount()
  })
})
