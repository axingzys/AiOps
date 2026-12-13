import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DesktopDiagnosticsDrawer from './DesktopDiagnosticsDrawer.vue'

const api = vi.hoisted(() => ({ getDesktopDiagnostics: vi.fn(), submitDesktopDiagnostics: vi.fn() }))
vi.mock('@/api/desktopRdp', () => api)

const mount = () => shallowMount(DesktopDiagnosticsDrawer, {
  props: { modelValue: true, sessionId: 42, connected: true, siteGatewayName: 'zhxf-93' },
  global: { stubs: {
    ElDrawer: { template: '<div><slot /></div>' },
    ElButton: { template: '<button><slot /></button>' },
  } },
})

beforeEach(() => {
  vi.resetAllMocks()
  api.submitDesktopDiagnostics.mockResolvedValue({})
})

describe('desktop diagnostics', () => {
  it('displays available metrics and records a stall for the connected session', async () => {
    api.getDesktopDiagnostics.mockResolvedValue({
      updatedAt: '2026-12-01T12:00:00Z',
      browser: { rttMs: 21, maxWriteMs: 4, sentBytes: 1024, receivedBytes: 0 },
      client: { recordingQueuedChunks: 0 },
    })
    const wrapper = mount()
    await flushPromises()
    expect(wrapper.text()).toContain('21 ms')
    expect(wrapper.text()).toContain('1.0 KiB')
    expect(wrapper.text()).toContain('0 B')
    expect(wrapper.text()).toContain('站点网关链路')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(api.submitDesktopDiagnostics).toHaveBeenCalledWith(42, { stallMarked: true })
    expect(wrapper.text()).toContain('已记录卡顿时间')
    wrapper.unmount()
  })

  it('clears the previous data and cancels an in-flight read when the drawer closes', async () => {
    api.getDesktopDiagnostics.mockReturnValue(new Promise(() => {}))
    const wrapper = mount()
    const signal = api.getDesktopDiagnostics.mock.calls[0]![1] as AbortSignal
    expect(signal.aborted).toBe(false)
    await wrapper.setProps({ modelValue: false })
    expect(signal.aborted).toBe(true)
    wrapper.unmount()
  })
})
