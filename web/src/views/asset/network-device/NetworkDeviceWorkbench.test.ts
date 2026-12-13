import { flushPromises, mount } from '@vue/test-utils'
import { computed, defineComponent, h, inject, provide, reactive } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NetworkDeviceWorkbench from './NetworkDeviceWorkbench.vue'

const routeState = reactive<{
  params: Record<string, string>
  query: Record<string, string>
}>({
  params: { id: '7' },
  query: {}
})

const routerMocks = vi.hoisted(() => ({
  push: vi.fn((target: { query?: Record<string, string> } | string) => {
    if (typeof target === 'object' && target.query) {
      for (const key of Object.keys(routeState.query)) delete routeState.query[key]
      Object.assign(routeState.query, target.query)
    }
  }),
  replace: vi.fn((target: { query?: Record<string, string> }) => {
    if (target.query) {
      for (const key of Object.keys(routeState.query)) delete routeState.query[key]
      Object.assign(routeState.query, target.query)
    }
  })
}))

const apiMocks = vi.hoisted(() => ({
  getNetworkDevice: vi.fn(),
  updateNetworkDevice: vi.fn(),
  deleteNetworkDevice: vi.fn(),
  getFirewallConfiguration: vi.fn(),
  previewFirewallPortMapping: vi.fn(),
  getNetworkMonitorDetail: vi.fn(),
  getNetworkTraffic: vi.fn(),
  getNetworkVPN: vi.fn(),
  listNetworkLinkChannels: vi.fn(),
  listVPNPortalProbes: vi.fn(),
  saveNetworkMonitorSettings: vi.fn(),
  saveNetworkVPNSettings: vi.fn(),
  saveNetworkVPNPortal: vi.fn(),
  saveNetworkAlertPolicy: vi.fn(),
  saveNetworkKeyInterface: vi.fn(),
  triggerNetworkInspection: vi.fn(),
  getCredentialOptions: vi.fn()
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => routerMocks
}))

vi.mock('@/stores/permission', () => ({
  usePermissionStore: () => ({
    ready: true,
    has: () => true,
    allowsNavigation: () => true
  })
}))

vi.mock('@/api/networkDevice', () => ({
  getNetworkDevice: apiMocks.getNetworkDevice,
  updateNetworkDevice: apiMocks.updateNetworkDevice,
  deleteNetworkDevice: apiMocks.deleteNetworkDevice,
  getFirewallConfiguration: apiMocks.getFirewallConfiguration,
  previewFirewallPortMapping: apiMocks.previewFirewallPortMapping
}))

vi.mock('@/api/networkDeviceMonitoring', () => ({
  getNetworkMonitorDetail: apiMocks.getNetworkMonitorDetail,
  getNetworkTraffic: apiMocks.getNetworkTraffic,
  getNetworkVPN: apiMocks.getNetworkVPN,
  listNetworkLinkChannels: apiMocks.listNetworkLinkChannels,
  listVPNPortalProbes: apiMocks.listVPNPortalProbes,
  saveNetworkMonitorSettings: apiMocks.saveNetworkMonitorSettings,
  saveNetworkVPNSettings: apiMocks.saveNetworkVPNSettings,
  saveNetworkVPNPortal: apiMocks.saveNetworkVPNPortal,
  saveNetworkAlertPolicy: apiMocks.saveNetworkAlertPolicy,
  saveNetworkKeyInterface: apiMocks.saveNetworkKeyInterface,
  triggerNetworkInspection: apiMocks.triggerNetworkInspection
}))

vi.mock('@/api/credential', () => ({
  getCredentialOptions: apiMocks.getCredentialOptions
}))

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

const elResultStub = defineComponent({
  props: { title: String, subTitle: String },
  setup(props, { slots }) {
    return () => h('div', { class: 'stub-el-result' }, [h('div', props.title), h('div', props.subTitle), slots.extra?.()])
  }
})

const elTabPaneStub = defineComponent({
  props: { label: String, name: String },
  setup(props, { slots }) {
    return () => h('div', { class: 'stub-el-tab-pane' }, [h('span', props.label), slots.default?.()])
  }
})

describe('NetworkDeviceWorkbench', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeState.params = { id: '7' }
    for (const key of Object.keys(routeState.query)) delete routeState.query[key]

    apiMocks.getNetworkDevice.mockResolvedValue({
      device: {
        id: 7,
        name: '华为防火墙 192.168.0.1',
        deviceType: 'firewall',
        address: 'https://192.168.0.1:8443',
        credentialId: 11,
        credentialName: '华为防火墙 192.168.0.1 Web 管理',
        remark: '边界防火墙'
      },
      canManage: true,
      canBind: true,
      canMonitor: true
    })

    apiMocks.getNetworkMonitorDetail.mockResolvedValue({
      device: {
        id: 7,
        name: '华为防火墙 192.168.0.1',
        deviceType: 'firewall',
        address: 'https://192.168.0.1:8443',
        status: 'ok',
        lastSuccessAt: '2026-12-11T10:20:00Z',
        keyCount: 2,
        keyAbnormal: 1,
        truncated: false,
        health: {
          sampledAt: '2026-12-11T10:20:00Z',
          model: 'USG6525E',
          version: 'V600R007C20SPC500',
          uptimeTicks: 8640000,
          cpuPercent: 22,
          memoryPercent: 48,
          temperatureC: 37
        },
        ports: [
          { index: 1, name: 'GigabitEthernet1/0/1', key: true, state: 'up', speed: 1_000_000_000, inBps: 12_000_000, outBps: 8_000_000, zone: 'untrust' },
          { index: 2, name: 'GigabitEthernet1/0/2', key: true, state: 'down', speed: 1_000_000_000, zone: 'trust' }
        ]
      },
      canConfigure: true,
      canManage: true,
      canConfigureLinkAlerts: true,
      canConfigurePortal: true,
      linkChannelId: 0,
      linkEvents: [],
      deviceAlerts: [],
      settings: { enabled: true, credentialId: 21, port: 161, auth: 'SHA', privacy: 'AES', context: '' },
      telemetry: {
        inspectedAt: '2026-12-11T10:19:00Z',
        certificate: { notAfter: '2027-01-01T00:00:00Z', daysRemaining: 21 },
        inspection: {
          hrp: { role: 'active', summary: 'Active / Standby 正常' },
          configStatus: { consistent: false, manualSavedAt: '2026-12-01 12:00:00' },
          natAddressGroups: [
            { id: '1', name: 'snat_pool_1', mode: 'pat', status: 'active', referenceCount: 2, sections: ['203.0.113.10-203.0.113.12'] }
          ]
        }
      }
    })

    apiMocks.getNetworkTraffic.mockResolvedValue({ range: '1h', points: [], event: null })
    apiMocks.getFirewallConfiguration.mockResolvedValue({
      name: '华为防火墙 192.168.0.1',
      address: 'https://192.168.0.1:8443',
      model: 'USG6525E',
      version: 'V600R007C20SPC500',
      lastReadAt: '2026-12-11T10:15:00Z',
      vpnGateways: ['default_gw'],
      mappings: [
        { name: 'portal_8443', protocol: 'tcp', address: '203.0.113.10', port: 8443, insideAddress: '10.0.0.15', insidePort: 443, zone: 'untrust' }
      ]
    })
    apiMocks.getNetworkVPN.mockResolvedValue({
      status: 'ok',
      count: 6,
      canViewUsers: true,
      canConfigure: true,
      settings: { enabled: true, credentialId: 31, port: 22, fingerprint: 'a'.repeat(64) }
    })
    apiMocks.getCredentialOptions.mockResolvedValue([
      { id: 11, name: '华为防火墙 192.168.0.1 Web 管理' },
      { id: 21, name: '只读 SNMP v2c' },
      { id: 31, name: '防火墙只读 SSH' }
    ])
    apiMocks.listNetworkLinkChannels.mockResolvedValue([])
    apiMocks.listVPNPortalProbes.mockResolvedValue([])
  })

  function mountWorkbench() {
    return mount(NetworkDeviceWorkbench, {
      global: {
        directives: { loading: {} },
        stubs: {
          RouterLink: { template: '<a><slot /></a>' },
          NetworkDeviceHealth: silentStub,
          NetworkDeviceTraffic: silentStub,
          NetworkDeviceSessions: silentStub,
          NetworkDeviceVPN: silentStub,
          NetworkVPNPortal: silentStub,
          NetworkLinkAlerts: silentStub,
          ElAlert: silentStub,
          ElButton: passthroughStub,
          ElCheckbox: passthroughStub,
          ElDrawer: silentStub,
          ElEmpty: silentStub,
          ElForm: passthroughStub,
          ElFormItem: passthroughStub,
          ElIcon: passthroughStub,
          ElInput: silentStub,
          ElInputNumber: silentStub,
          ElOption: silentStub,
          ElPagination: silentStub,
          ElRadioButton: passthroughStub,
          ElRadioGroup: passthroughStub,
          ElResult: elResultStub,
          ElSelect: silentStub,
          ElSkeleton: silentStub,
          ElSwitch: silentStub,
          ElTable: elTableStub,
          ElTableColumn: elTableColumnStub,
          ElTabs: passthroughStub,
          ElTabPane: elTabPaneStub,
          ElTag: passthroughStub
        }
      }
    })
  }

  it('renders unified firewall header pills, faceplate port strip, and all four workbench tabs', async () => {
    const wrapper = mountWorkbench()
    await flushPromises()

    expect(wrapper.text()).toContain('华为防火墙 192.168.0.1')
    expect(wrapper.text()).toContain('存在未保存变更')
    expect(wrapper.text()).toContain('HRP · Active / Standby 正常')
    expect(wrapper.text()).toContain('证书剩余 21 天')
    expect(wrapper.text()).toContain('USG6525E · V600R007C20SPC500')

    const tabLabels = wrapper.findAll('[role="tab"]').map(btn => btn.text())
    expect(tabLabels.some(t => t.includes('监控与接口'))).toBe(true)
    expect(tabLabels.some(t => t.includes('VPN 与安全巡检'))).toBe(true)
    expect(tabLabels.some(t => t.includes('配置管理') && t.includes('未保存'))).toBe(true)
    expect(tabLabels.some(t => t.includes('编辑与设置'))).toBe(true)

    expect(wrapper.text()).toContain('面板端口矩阵')
    expect(wrapper.text()).toContain('GE1/0/1')
    expect(wrapper.text()).toContain('GE1/0/2')
    wrapper.unmount()
  })

  it('switches cleanly between configuration management and unified settings ledger', async () => {
    const wrapper = mountWorkbench()
    await flushPromises()

    const configTabBtn = wrapper.findAll('[role="tab"]').find(btn => btn.text().includes('配置管理'))!
    await configTabBtn.trigger('click')
    await flushPromises()

    expect(apiMocks.getFirewallConfiguration).toHaveBeenCalledWith(7)
    expect(wrapper.text()).toContain('配置保存与运行合规')
    expect(wrapper.text()).toContain('DNAT 端口映射 (1)')
    expect(wrapper.text()).toContain('SNAT 地址池 (1)')
    expect(wrapper.text()).toContain('VPN 虚拟网关 (1)')

    const settingsTabBtn = wrapper.findAll('[role="tab"]').find(btn => btn.text().includes('编辑与设置'))!
    await settingsTabBtn.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('基础台账与管理凭据')
    expect(wrapper.text()).toContain('SNMP 监控采集')
    expect(wrapper.text()).toContain('防火墙 SSH 深度采集与入口探测')
    expect(wrapper.text()).toContain('告警阈值与通知策略')
    expect(wrapper.text()).toContain('删除设备')
    wrapper.unmount()
  })

  it('displays not-found state when API rejects with OpsHub business 404 code', async () => {
    apiMocks.getNetworkDevice.mockRejectedValueOnce({ code: 404, message: '网络设备不存在' })
    apiMocks.getNetworkMonitorDetail.mockRejectedValueOnce({ code: 404, message: '网络设备不存在' })
    const wrapper = mountWorkbench()
    await flushPromises()

    expect(wrapper.text()).toContain('该网络设备不存在或已被删除')
    wrapper.unmount()
  })
})
