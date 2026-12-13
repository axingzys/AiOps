import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import HostFilePanel from './HostFilePanel.vue'
import type { DesktopFileReceipt, DesktopUploadOptions } from '@/api/desktopFiles'
import { ElMessage } from 'element-plus'

const api = vi.hoisted(() => ({
  listHostFiles: vi.fn(), downloadHostFile: vi.fn(), deleteHostFile: vi.fn(),
  createDesktopTransferId: () => crypto.randomUUID(), listDesktopFiles: vi.fn(), downloadDesktopFile: vi.fn(), reconcileDesktopTransfer: vi.fn(), startDesktopFileUpload: vi.fn(),
}))
vi.mock('@/api/host', () => api)
vi.mock('@/api/desktopFiles', () => api)
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ userInfo: { id: 17 } }) }))
vi.mock('element-plus', () => ({ ElMessage: { error: vi.fn(), warning: vi.fn(), info: vi.fn(), success: vi.fn() } }))
const passthrough = { template: '<div><slot /></div>' }
const mountPanel = (overrides: Partial<InstanceType<typeof HostFilePanel>['$props']> = {}) => shallowMount(HostFilePanel, {
  props: {
    hostId: 99, hostName: 'Windows 生产机', hostOsType: 'windows', desktopSessionId: 42,
    fileCapabilities: { protocolVersion: 2, available: true, browse: true, upload: true, download: true, cancel: true, maxUploadBytes: 512 * 1024 * 1024 },
    ...overrides,
  },
  global: {
    directives: { loading: {} },
    stubs: {
      ElButton: passthrough, ElDialog: passthrough, ElForm: passthrough, ElFormItem: passthrough, ElEmpty: passthrough,
      ElIcon: passthrough, ElTooltip: passthrough, ElButtonGroup: passthrough, ElInput: true,
      ElBreadcrumbItem: passthrough, ElBreadcrumb: passthrough, ElTable: true, ElTableColumn: true,
      ElPopconfirm: true, ElProgress: true, ElRadioButton: passthrough, ElRadioGroup: passthrough,
    },
  },
})
const state = (wrapper: ReturnType<typeof mountPanel>) => (wrapper.vm as any).$?.setupState

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  api.listDesktopFiles.mockResolvedValue([])
})

describe('desktop session file panel', () => {
  it('starts at the Windows drives and requires a target directory before upload', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    expect(api.listDesktopFiles).toHaveBeenCalledWith(42, '')
    expect(api.listHostFiles).not.toHaveBeenCalled()
    expect(state(wrapper).canUpload).toBe(false)
    state(wrapper).prepareUpload([new File(['test'], 'release.zip')])
    expect(state(wrapper).uploadConfirmVisible).toBe(true)
    expect(state(wrapper).normalizedUploadTarget).toBe('')
    state(wrapper).confirmUpload()
    expect(api.startDesktopFileUpload).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('opens the authorized gateway directory and keeps its breadcrumbs inside that directory', async () => {
    const root = 'C:\\ProgramData\\OpsHub\\Transfers\\Incoming'
    localStorage.setItem('opshub:host-file-path:17:99', 'D:\\Previous')
    const wrapper = mountPanel({
      fileCapabilities: {
        protocolVersion: 2, available: true, browse: true, upload: true,
        download: false, cancel: true, maxUploadBytes: 512 * 1024 * 1024, rootPath: root,
      },
    })
    await flushPromises()
    expect(api.listDesktopFiles).toHaveBeenCalledWith(42, root)
    expect(state(wrapper).canUpload).toBe(true)
    expect(state(wrapper).isAtRoot).toBe(true)
    state(wrapper).navigateUp()
    expect(api.listDesktopFiles).toHaveBeenCalledTimes(1)

    await state(wrapper).navigateTo(root + '\\补丁\\待安装')
    await flushPromises()
    expect(state(wrapper).pathSegments).toEqual(['补丁', '待安装'])
    state(wrapper).navigateToSegment(0)
    await flushPromises()
    expect(api.listDesktopFiles).toHaveBeenLastCalledWith(42, root + '\\补丁')
    expect(localStorage.getItem('opshub:host-file-path:17:99')).toBe('D:\\Previous')
    wrapper.unmount()
  })

  it('lets Windows resolve name conflicts and displays its actual committed destination', async () => {
    let resolveReceipt!: (receipt: DesktopFileReceipt) => void
    let submitted!: DesktopUploadOptions
    api.startDesktopFileUpload.mockImplementation((options: DesktopUploadOptions) => {
      submitted = options
      return { done: new Promise(resolve => { resolveReceipt = resolve }), cancel: vi.fn(), dispose: vi.fn() }
    })
    const wrapper = mountPanel()
    await flushPromises()
    api.listDesktopFiles.mockResolvedValueOnce([{ name: 'release.zip', isDir: false, size: 4 }])
    await state(wrapper).navigateTo('D:\\Deploy')
    await flushPromises()
    state(wrapper).prepareUpload([new File(['test'], 'release.zip')])
    state(wrapper).confirmUpload()
    expect(submitted.file.name).toBe('release.zip')
    expect(submitted.conflictPolicy).toBe('rename')
    expect(submitted.path).toBe('D:\\Deploy')
    expect(submitted.sessionId).toBe(42)
    expect(localStorage.getItem('opshub:host-file-path:17:99')).toBe('D:\\Deploy')
    submitted.onCommitting()
    await flushPromises()
    expect(wrapper.text()).toContain('等待 Windows 确认写入')
    resolveReceipt({ transferId: submitted.transferId, status: 'uploaded', filename: 'release (2).zip', remotePath: 'D:\\Deploy\\release (2).zip' })
    await flushPromises()
    expect(wrapper.text()).toContain('release (2).zip')
    expect(wrapper.text()).toContain('D:\\Deploy\\release (2).zip')
    expect(state(wrapper).transferQueue[0].status).toBe('success')
    wrapper.unmount()
  })

  it('does not start queued uploads after the desktop file panel is destroyed', async () => {
    let finish!: (receipt: DesktopFileReceipt) => void
    api.startDesktopFileUpload.mockImplementation((options: DesktopUploadOptions) => ({
      done: new Promise(resolve => { finish = resolve }), cancel: vi.fn(),
      dispose: () => finish({ transferId: options.transferId, status: 'unknown' }),
    }))
    const wrapper = mountPanel()
    await flushPromises()
    state(wrapper).prepareUpload([new File(['a'], 'first.zip'), new File(['b'], 'second.zip')], 'C:\\Temp')
    state(wrapper).confirmUpload()
    expect(api.startDesktopFileUpload).toHaveBeenCalledOnce()
    wrapper.unmount()
    await flushPromises()
    expect(api.startDesktopFileUpload).toHaveBeenCalledOnce()
  })

  it('does not save an error response as a downloaded file or request directory downloads', async () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click')
    api.downloadDesktopFile.mockRejectedValueOnce(new Error('文件权限不足'))
    const wrapper = mountPanel()
    await flushPromises()
    await state(wrapper).downloadFile({ name: 'release.zip', path: 'C:\\Temp\\release.zip', isDir: false })
    expect(api.downloadDesktopFile).toHaveBeenCalledWith(42, 'C:\\Temp\\release.zip')
    expect(click).not.toHaveBeenCalled()
    await state(wrapper).downloadFile({ name: 'Temp', path: 'C:\\Temp', isDir: true })
    expect(api.downloadDesktopFile).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('keeps unknown results visible and queries the same transfer before allowing a retry', async () => {
    api.startDesktopFileUpload.mockImplementation((options: DesktopUploadOptions) => ({
      done: Promise.resolve({ transferId: options.transferId, status: 'unknown', error: '连接中断' }), cancel: vi.fn(), dispose: vi.fn(),
    }))
    const wrapper = mountPanel()
    await flushPromises()
    state(wrapper).prepareUpload([new File(['test'], 'release.zip')], 'C:\\Temp')
    state(wrapper).confirmUpload()
    await flushPromises()
    const task = state(wrapper).transferQueue[0]
    expect(wrapper.text()).toContain('结果待确认')
    expect(wrapper.text()).toContain('查询结果')
    expect(wrapper.text()).not.toContain('重试')
    state(wrapper).clearFinishedTransfers()
    expect(state(wrapper).transferQueue).toHaveLength(1)
    api.reconcileDesktopTransfer.mockResolvedValueOnce({ transferId: task.id, status: 'uploaded', filename: 'release.zip', remotePath: 'C:\\Temp\\release.zip' })
    await state(wrapper).checkTransfer(task)
    expect(api.reconcileDesktopTransfer).toHaveBeenCalledWith(42, task.id, false)
    expect(task.status).toBe('success')
    expect(api.startDesktopFileUpload).toHaveBeenCalledOnce()
    wrapper.unmount()
  })
})

describe('SSH session directory following', () => {
  const sshPanel = (extra: Partial<InstanceType<typeof HostFilePanel>['$props']> = {}) => mountPanel({
    desktopSessionId: undefined, fileCapabilities: undefined, hostOsType: 'linux',
    sessionKey: 'ssh-1', directoryStatus: 'ready', terminalPath: '/root', ...extra,
  })
  it('distinguishes a failed directory read from an empty directory and retries the failed path', async () => {
    api.listHostFiles.mockResolvedValue([])
    const wrapper = sshPanel()
    await flushPromises()
    api.listHostFiles.mockRejectedValueOnce(new Error('站点网关不可用'))
    await state(wrapper).navigateTo('/tmp/retry')
    await flushPromises()
    expect(state(wrapper).canUpload).toBe(false)
    expect(wrapper.text()).toContain('无法打开目录 /tmp/retry，站点网关不可用')
    expect(wrapper.find('[description="目录读取失败"]').exists()).toBe(true)
    expect(wrapper.find('[description="当前目录为空"]').exists()).toBe(false)
    expect(ElMessage.error).not.toHaveBeenCalled()
    await state(wrapper).refreshFiles()
    expect(api.listHostFiles).toHaveBeenLastCalledWith(99, '/tmp/retry')
    expect(state(wrapper).directoryError).toBe('')
    expect(state(wrapper).canUpload).toBe(true)
    expect(wrapper.find('[description="当前目录为空"]').exists()).toBe(true)
    wrapper.unmount()
  })
  it('follows the actual shell path and pauses for manual navigation until resumed', async () => {
    api.listHostFiles.mockResolvedValue([])
    const wrapper = sshPanel()
    await flushPromises()
    expect(state(wrapper).currentPath).toBe('/root')
    await wrapper.setProps({ terminalPath: '/tmp/a b' })
    await flushPromises()
    expect(state(wrapper).currentPath).toBe('/tmp/a b')
    await state(wrapper).navigateTo('/var/log')
    await wrapper.setProps({ terminalPath: '/opt' })
    await flushPromises()
    expect(state(wrapper).currentPath).toBe('/var/log')
    expect(wrapper.text()).toContain('手动浏览')
    state(wrapper).resumeFollowing()
    await flushPromises()
    expect(state(wrapper).currentPath).toBe('/opt')
    wrapper.unmount()
  })
  it('discards a late directory response and keeps an already selected upload destination', async () => {
    api.listHostFiles.mockResolvedValue([])
    const wrapper = sshPanel()
    await flushPromises()
    state(wrapper).prepareUpload([new File(['data'], 'deploy.txt')])
    expect(state(wrapper).uploadTargetPath).toBe('/root')
    let resolveOld!: (value: unknown[]) => void
    api.listHostFiles.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    await wrapper.setProps({ terminalPath: '/old' })
    await wrapper.setProps({ terminalPath: '/new' })
    await flushPromises()
    resolveOld([])
    await flushPromises()
    expect(state(wrapper).currentPath).toBe('/new')
    expect(state(wrapper).uploadTargetPath).toBe('/root')
    wrapper.unmount()
  })
  it('keeps sessions on the same host independent and blocks uploads to an unknown directory', async () => {
    api.listHostFiles.mockResolvedValue([])
    localStorage.setItem('opshub:host-file-path:17:99', '/old-host-directory')
    const first = sshPanel()
    const second = sshPanel({ sessionKey: 'ssh-2', terminalPath: '/tmp' })
    await flushPromises()
    await state(first).navigateTo('/var')
    expect(state(second).currentPath).toBe('/tmp')
    await second.setProps({ directoryStatus: 'error', terminalPath: '' })
    expect(state(second).canUpload).toBe(false)
    expect(second.text()).toContain('终端目录暂不可用')
    first.unmount(); second.unmount()
  })
})
