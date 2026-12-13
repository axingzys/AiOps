import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Dashboard from './Dashboard.vue'
import { useUserStore } from '@/stores/user'
import { usePermissionStore } from '@/stores/permission'
import type { DashboardSummaryResponse } from '@/api/dashboard'
import type { MonitorOverviewPulseResult } from '@/api/monitorOverview'

const pushMock = vi.fn()
const getSummaryMock = vi.fn()
const getPulseMock = vi.fn()
const openDiagnosisMock = vi.fn()
const openChatMock = vi.fn()
const launchSshMock = vi.fn()

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: pushMock
  })
}))

vi.mock('@/api/dashboard', () => ({
  getDashboardSummary: () => getSummaryMock()
}))

vi.mock('@/api/monitorOverview', () => ({
  getMonitorOverviewPulse: () => getPulseMock()
}))

vi.mock('@/stores/aiopsDrawer', () => ({
  openAIOpsDiagnosis: (...args: unknown[]) => openDiagnosisMock(...args),
  openAIOpsInvestigationChat: (...args: unknown[]) => openChatMock(...args),
  launchHostWebSSH: (...args: unknown[]) => launchSshMock(...args)
}))

vi.mock('echarts', () => {
  class FakeLinearGradient {
    constructor(..._args: unknown[]) {}
  }
  return {
    init: () => ({
      setOption: vi.fn(),
      resize: vi.fn(),
      dispose: vi.fn()
    }),
    graphic: {
      LinearGradient: FakeLinearGradient
    }
  }
})

function buildSampleSummary(): DashboardSummaryResponse {
  return {
    generatedAt: '2026-12-13T04:00:00Z',
    accountSecurity: {
      mfaEnabled: false,
      expiringPersonalGrants: 1,
      isPlatformAdmin: false
    },
    domains: {
      compute: {
        authorized: true,
        totalHosts: 24,
        onlineHosts: 22,
        offlineHosts: 2,
        linuxHosts: 20,
        windowsHosts: 4,
        totalGateways: 2,
        onlineGateways: 2,
        totalAgents: 22,
        healthyAgents: 22
      },
      kubernetes: {
        authorized: true,
        totalClusters: 3,
        healthyClusters: 3,
        abnormalClusters: 0,
        totalNodes: 18,
        totalPods: 312
      },
      dataAndVirt: {
        authorized: false,
        databasesAuthorized: false,
        totalDatabases: 0,
        enabledDatabases: 0,
        virtAuthorized: false,
        totalVirtPlatforms: 0,
        totalVirtGuests: 0
      },
      networkAndCerts: {
        authorized: true,
        networkAuthorized: true,
        totalNetworkDevices: 5,
        firewallCount: 2,
        switchRouterCount: 3,
        sslAuthorized: true,
        totalCertificates: 8,
        expiringCertificates: 1,
        credentialsAuthorized: true,
        totalCredentials: 14,
        riskCredentials: 0
      },
      cloudAndBilling: {
        authorized: false,
        cloudAuthorized: false,
        totalCloudAccounts: 0,
        enabledCloudAccounts: 0,
        billingAuthorized: false,
        billingMonth: '2026-12',
        monthlyAmount: 0,
        currency: 'CNY'
      },
      operations: {
        authorized: true,
        inspectionsAuthorized: true,
        inspectedHosts7d: 18,
        riskHosts7d: 2,
        totalReports7d: 42,
        tasksAuthorized: true,
        totalTasks7d: 9,
        successTasks7d: 8,
        failedTasks7d: 1
      }
    },
    governance: [
      {
        key: 'inspect:host-9',
        category: 'inspection_task',
        categoryLabel: '巡检与作业',
        severity: 'critical',
        title: '核心网关节点磁盘水位超 92%',
        target: '10.101.167.152',
        detail: '最新主机巡检发现 /var 分区高危告警',
        occurredAt: '2026-12-13T03:50:00Z',
        jumpPath: '/asset/host-inspections',
        hostId: 9
      },
      {
        key: 'ssl:cert-3',
        category: 'cert_cred',
        categoryLabel: '证书与凭据',
        severity: 'warning',
        title: '证书 center.telewave.com.cn 临期',
        target: 'center.telewave.com.cn',
        detail: '距离过期剩余 9 天',
        occurredAt: '2026-12-13T03:40:00Z',
        jumpPath: '/ssl-cert/certificates'
      }
    ],
    activityPulse: {
      authorized: true,
      todayTotal: 46,
      todayMutations: 12,
      weekTotal: 280,
      weekMutations: 63,
      trend: [
        { date: '12-07', fullDate: '2026-12-07', total: 30, mutations: 6 },
        { date: '12-08', fullDate: '2026-12-08', total: 42, mutations: 8 },
        { date: '12-09', fullDate: '2026-12-09', total: 38, mutations: 9 },
        { date: '12-10', fullDate: '2026-12-10', total: 45, mutations: 11 },
        { date: '12-11', fullDate: '2026-12-11', total: 41, mutations: 10 },
        { date: '12-12', fullDate: '2026-12-12', total: 38, mutations: 7 },
        { date: '12-13', fullDate: '2026-12-13', total: 46, mutations: 12 }
      ],
      recentChanges: [
        {
          id: 101,
          username: 'admin',
          module: '网络设备',
          action: '更新配置',
          description: '备份华为防火墙运行配置快照',
          method: 'POST',
          status: 200,
          createdAt: '2026-12-13T03:55:00Z'
        }
      ]
    },
    recentFootprints: [
      {
        key: 'ssh:55',
        kind: 'ssh',
        kindLabel: 'SSH 终端',
        title: 'prod-gateway-152',
        subtitle: '10.101.167.152 · root',
        status: 'ok',
        timestamp: '2026-12-13T03:52:00Z',
        jumpPath: '/asset/connections',
        hostId: 9
      }
    ]
  }
}

function buildSamplePulse(): MonitorOverviewPulseResult {
  return {
    generatedAt: '2026-12-13T04:00:00Z',
    posture: 'warning',
    postureText: '需关注预警',
    healthScore: 91,
    canViewOverview: true,
    totalAssetHosts: 24,
    onlineAssetHosts: 22,
    offlineAssetHosts: 2,
    monitoredHosts: 22,
    onlineMonitoredHosts: 22,
    offlineMonitoredHosts: 0,
    totalSiteGateways: 2,
    onlineSiteGateways: 2,
    offlineSiteGateways: 0,
    activeAlertTotal: 1,
    criticalAlertCount: 0,
    warningAlertCount: 1,
    expiringCertCount: 1
  }
}

describe('Dashboard holographic workbench', () => {
  let wrapper: VueWrapper | undefined

  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    pushMock.mockReset()
    getSummaryMock.mockReset()
    getPulseMock.mockReset()
    openDiagnosisMock.mockReset()
    openChatMock.mockReset()
    launchSshMock.mockReset()

    // Ensure reduced motion in happy-dom so RollingNumber settles synchronously
    vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: query.includes('prefers-reduced-motion'),
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn()
    }))

    const userStore = useUserStore()
    userStore.setUserInfo({
      username: 'admin',
      realName: '张工',
      roles: [{ name: 'SRE 架构师' }]
    })

    const permStore = usePermissionStore()
    vi.spyOn(permStore, 'load').mockResolvedValue(true)
    vi.spyOn(permStore, 'has').mockImplementation(code =>
      ['host-management', 'asset_network_devices', '_kubernetes_kubernetes_explorer'].includes(code)
    )
    vi.spyOn(permStore, 'allowsNavigation').mockImplementation(path =>
      ['/asset/hosts', '/asset/connections', '/asset/network-devices', '/kubernetes/explorer'].includes(path)
    )

    getSummaryMock.mockResolvedValue(buildSampleSummary())
    getPulseMock.mockResolvedValue(buildSamplePulse())
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  function mountDeck() {
    return mount(Dashboard, {
      global: {
        stubs: {
          'el-icon': { template: '<i class="el-icon-stub"><slot /></i>' }
        }
      }
    })
  }

  it('renders identity hero, authorized panoramic domains, governance inbox, and audit timeline', async () => {
    wrapper = mountDeck()
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('张工')
    expect(text).toContain('SRE 架构师')
    expect(text).toContain('未开启 MFA 两步验证')
    expect(text).toContain('91')

    // Authorized domains rendered (including smart operations card); unauthorized domains hidden
    expect(text).toContain('主机与专网接入')
    expect(text).toContain('容器与云原生')
    expect(text).toContain('网络与证书凭据')
    expect(text).toContain('巡检与自动化作业')
    expect(text).toContain('42 份')
    expect(text).not.toContain('数据库与虚拟化')
    expect(text).not.toContain('多云与费用治理')

    // Governance & footprints & audit change stream
    expect(text).toContain('核心网关节点磁盘水位超 92%')
    expect(text).toContain('备份华为防火墙运行配置快照')
    expect(text).toContain('prod-gateway-152')
  })

  it('dispatches host diagnosis vs general AI investigation chat from governance items and reconnects SSH', async () => {
    wrapper = mountDeck()
    await flushPromises()

    const aiButtons = wrapper.findAll('.gov-ai-btn')
    expect(aiButtons.length).toBe(3)

    // First item is critical host inspection with hostId=9 -> openAIOpsDiagnosis
    await aiButtons[0].trigger('click')
    expect(openDiagnosisMock).toHaveBeenCalledWith({
      scenario: 'host_incident',
      hostId: 9
    })

    // SSL cert warning item has no hostId/clusterId/databaseId -> openAIOpsInvestigationChat
    const certRow = wrapper.findAll('.gov-row').find(r => r.text().includes('center.telewave.com.cn'))
    expect(certRow).toBeTruthy()
    await certRow!.find('.gov-ai-btn').trigger('click')
    expect(openChatMock).toHaveBeenCalledTimes(1)
    expect(String(openChatMock.mock.calls[0][0])).toContain('center.telewave.com.cn')

    // 1-click SSH reconnect on recent footprint
    const reconnectBtn = wrapper.find('.fp-reconnect-btn')
    await reconnectBtn.trigger('click')
    expect(launchSshMock).toHaveBeenCalledWith({
      hostId: 9,
      hostName: 'prod-gateway-152'
    })
  })

  it('switches between dark and light holographic themes and opens Ctrl+K command palette', async () => {
    wrapper = mountDeck()
    await flushPromises()

    const deck = wrapper.find('[data-testid="holo-dashboard-deck"]')
    expect(deck.classes()).toContain('theme-dark')

    // Toggle theme via hero control button
    const themeBtn = wrapper.find('button[aria-label="切换仪表盘明暗舱主题"]')
    await themeBtn.trigger('click')
    expect(deck.classes()).toContain('theme-light')
    expect(localStorage.getItem('opshub:dashboard:theme')).toBe('light')

    // Press Ctrl+K to open command palette teleported to body
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }))
    await flushPromises()

    const palette = document.body.querySelector('[data-testid="holo-command-palette"]')
    expect(palette).toBeTruthy()
    expect(palette?.textContent).toContain('网络设备')

    const input = palette!.querySelector('input.palette-input') as HTMLInputElement
    input.value = '检查核心交换机丢包原因'
    input.dispatchEvent(new Event('input'))
    await flushPromises()

    const modal = palette!.querySelector('.holo-palette-modal') as HTMLElement
    modal.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await flushPromises()

    expect(openChatMock).toHaveBeenCalledWith('检查核心交换机丢包原因')
    expect(document.body.querySelector('[data-testid="holo-command-palette"]')).toBeNull()
  })
})
