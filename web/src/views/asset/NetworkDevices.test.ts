import { flushPromises, mount } from '@vue/test-utils'
import { computed, defineComponent, h, inject, provide } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NetworkDevices from './NetworkDevices.vue'

const TableRowsKey = Symbol('tableRows')
const passthroughStub = { template: '<div><slot /></div>' }
const silentStub = { template: '<div />' }

const elTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] } },
  setup(props, { slots }) {
    provide(TableRowsKey, computed(() => props.data))
    return () => h('div', { class: 'stub-el-table' }, slots.default?.())
  }
})

const elTableColumnStub = defineComponent({
  props: { label: String, prop: String },
  setup(props, { slots }) {
    const rows = inject(TableRowsKey, computed(() => [] as Record<string, unknown>[]))
    return () =>
      h(
        'div',
        { class: 'stub-el-col' },
        rows.value.map((row, $index) =>
          h(
            'div',
            { class: 'stub-el-cell' },
            slots.default ? slots.default({ row, $index }) : String(props.prop ? row?.[props.prop] ?? '' : '')
          )
        )
      )
  }
})

const routerMocks = vi.hoisted(() => ({
  push: vi.fn()
}))

const apiMocks = vi.hoisted(() => ({
  getNetworkDevices: vi.fn(),
  createNetworkDevice: vi.fn(),
  deleteNetworkDevice: vi.fn(),
  getNetworkMonitoring: vi.fn(),
  getCredentialOptions: vi.fn()
}))

vi.mock('vue-router', () => ({
  useRouter: () => routerMocks
}))

vi.mock('@/api/networkDevice', () => ({
  getNetworkDevices: apiMocks.getNetworkDevices,
  createNetworkDevice: apiMocks.createNetworkDevice,
  deleteNetworkDevice: apiMocks.deleteNetworkDevice
}))

vi.mock('@/api/networkDeviceMonitoring', () => ({
  getNetworkMonitoring: apiMocks.getNetworkMonitoring
}))

vi.mock('@/api/credential', () => ({
  getCredentialOptions: apiMocks.getCredentialOptions
}))

describe('NetworkDevices list page', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiMocks.getNetworkDevices.mockResolvedValue({
      list: [
        {
          id: 7,
          name: '华为防火墙 192.168.0.1',
          deviceType: 'firewall',
          address: 'https://192.168.0.1:8443',
          credentialId: 11,
          credentialName: '华为防火墙 192.168.0.1 Web 管理',
          remark: ''
        }
      ],
      total: 1,
      canManage: true,
      canBind: true,
      canMonitor: true
    })
    apiMocks.getNetworkMonitoring.mockResolvedValue([
      {
        id: 7,
        name: '华为防火墙 192.168.0.1',
        deviceType: 'firewall',
        address: 'https://192.168.0.1:8443',
        status: 'ok',
        keyCount: 3,
        keyAbnormal: 1,
        truncated: false,
        health: {
          sampledAt: '2026-12-11T10:20:00Z',
          model: 'USG6525E',
          version: 'V600R007C20SPC500',
          uptimeTicks: 100000,
          cpuPercent: 19,
          memoryPercent: 51,
          temperatureC: 36
        },
        ports: []
      }
    ])
    apiMocks.getCredentialOptions.mockResolvedValue([])
  })

  it('renders clickable device name link to unified workbench and live telemetry columns', async () => {
    const wrapper = mount(NetworkDevices, {
      global: {
        directives: { loading: {} },
        stubs: {
          RouterLink: {
            props: ['to'],
            template: '<a class="stub-link" :data-to="JSON.stringify(to)"><slot /></a>'
          },
          ElAlert: silentStub,
          ElButton: passthroughStub,
          ElDrawer: silentStub,
          ElForm: passthroughStub,
          ElFormItem: passthroughStub,
          ElIcon: passthroughStub,
          ElInput: silentStub,
          ElOption: silentStub,
          ElPagination: silentStub,
          ElSelect: silentStub,
          ElTable: elTableStub,
          ElTableColumn: elTableColumnStub,
          ElTag: passthroughStub
        }
      }
    })
    await flushPromises()

    const nameLink = wrapper.find('.device-name-link')
    expect(nameLink.exists()).toBe(true)
    expect(nameLink.text()).toBe('华为防火墙 192.168.0.1')
    expect(JSON.parse(nameLink.attributes('data-to')!)).toEqual({
      name: 'AssetNetworkDeviceDetail',
      params: { id: 7 }
    })

    expect(wrapper.text()).toContain('USG6525E · V600R007C20SPC500')
    expect(wrapper.text()).toContain('采集正常')
    expect(wrapper.text()).toContain('3 关键口')
    expect(wrapper.text()).toContain('1 异常')
    expect(wrapper.text()).toContain('19%')
    expect(wrapper.text()).toContain('51%')

    const actionLinks = wrapper.findAll('.device-action-link').map(a => ({
      text: a.text().trim(),
      to: JSON.parse(a.attributes('data-to')!)
    }))
    expect(actionLinks).toEqual([
      { text: '监控', to: { name: 'AssetNetworkDeviceDetail', params: { id: 7 }, query: { tab: 'monitor' } } },
      { text: '配置管理', to: { name: 'AssetNetworkDeviceDetail', params: { id: 7 }, query: { tab: 'config' } } },
      { text: '编辑', to: { name: 'AssetNetworkDeviceDetail', params: { id: 7 }, query: { tab: 'settings', section: 'basic' } } }
    ])
    wrapper.unmount()
  })
})
