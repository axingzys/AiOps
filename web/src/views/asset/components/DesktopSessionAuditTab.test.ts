import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ElementPlus from 'element-plus'
import DesktopSessionAuditTab from './DesktopSessionAuditTab.vue'

const api = vi.hoisted(() => ({ getDesktopSessions: vi.fn(), downloadDesktopSessionRecording: vi.fn(), deleteDesktopSession: vi.fn() }))
vi.mock('@/api/host', () => api)
const mount = () => shallowMount(DesktopSessionAuditTab, { global: {
  plugins: [ElementPlus],
  stubs: { ElDialog: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' } },
} })
beforeEach(() => {
  vi.clearAllMocks()
  api.getDesktopSessions.mockResolvedValue({ list: [], total: 0 })
  api.downloadDesktopSessionRecording.mockResolvedValue(new Blob(['webm'], { type: 'video/webm' }))
  URL.createObjectURL = vi.fn().mockReturnValue('blob:recording-fixture')
  URL.revokeObjectURL = vi.fn()
})

describe('desktop recording playback', () => {
  it('uses cookie-authenticated same-origin streaming and labels incomplete browser recording', async () => {
    const wrapper = mount()
    await (wrapper.vm as any).handlePlay({ id: 42, provider: 'ironrdp', recordingFormat: 'webm', recordingSource: 'browser', recordingComplete: false, recordingAvailable: true })
    await flushPromises()
    expect(api.downloadDesktopSessionRecording).not.toHaveBeenCalled()
    expect(wrapper.find('video').attributes('src')).toBe('/api/v1/desktop-sessions/42/recording/play')
    expect(wrapper.findAllComponents({ name: 'ElAlert' }).map(alert => alert.attributes('title')).join(' ')).toContain('录像不完整')
    expect(wrapper.findComponent({ name: 'GuacamoleRecordingPlayer' }).exists()).toBe(false)
    wrapper.unmount()
  })

  it('preserves legacy Guacamole playback and does not load it as WebM', async () => {
    const wrapper = mount()
    await (wrapper.vm as any).handlePlay({ id: 7, provider: 'guacamole', recordingAvailable: true })
    await flushPromises()
    expect(api.downloadDesktopSessionRecording).not.toHaveBeenCalled()
    expect(wrapper.find('video').exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'GuacamoleRecordingPlayer' }).attributes('src')).toBe('/api/v1/desktop-sessions/7/recording/play')
    wrapper.unmount()
  })
})
