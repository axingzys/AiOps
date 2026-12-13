import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mount } from '@vue/test-utils'
import { launchHostWebSSH, openAIOpsDiagnosis, openAIOpsInvestigationChat, useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import AIOpsTriggerButton from './AIOpsTriggerButton.vue'
import AIOpsChatPanel from './AIOpsChatPanel.vue'
import { deriveContextualFollowUps, renderInvestigationMarkdown } from './aiopsMarkdown'
import IncidentClusterBoard from '@/plugins/monitor/components/IncidentClusterBoard.vue'
import * as aiopsApi from '@/api/aiops'

describe('Full-Chain AIOps frontend core interactions', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('opens drawer store from AIOpsTriggerButton with exact DiagnosisTarget', async () => {
    const store = useAIOpsDrawerStore()
    const wrapper = mount(AIOpsTriggerButton, {
      props: {
        mode: 'table',
        label: '研判',
        highlight: true,
        target: {
          scenario: 'k8s_pod',
          clusterId: 3,
          namespace: 'prod',
          resourceKind: 'Pod',
          resourceName: 'payment-api-7f89c',
        },
      },
      global: {
        stubs: {
          'el-button': {
            template: '<button class="stub-btn" @click="$emit(\'click\', $event)"><slot /></button>',
          },
          'el-icon': { template: '<i><slot /></i>' },
          MagicStick: { template: '<span />' },
        },
      },
    })

    expect(wrapper.text()).toContain('研判')
    await wrapper.find('button.stub-btn').trigger('click')

    expect(store.visible).toBe(true)
    expect(store.activeTarget).toEqual({
      scenario: 'k8s_pod',
      clusterId: 3,
      namespace: 'prod',
      resourceKind: 'Pod',
      resourceName: 'payment-api-7f89c',
    })
  })

  it('prefills WebSSH target and command without auto-executing via launchHostWebSSH', () => {
    const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
    launchHostWebSSH({
      hostId: 42,
      hostName: 'k8s-node-02',
      hostIp: '10.101.167.152',
      prefillCommand: 'df -Th',
    })

    const saved = JSON.parse(localStorage.getItem('aiops_pending_ssh_target') || '{}')
    expect(saved.hostId).toBe(42)
    expect(saved.prefillCommand).toBe('df -Th')
    expect(openSpy).toHaveBeenCalledWith('/terminal?hostId=42&prefillCmd=df+-Th', '_blank')
    openSpy.mockRestore()
  })

  it('renders topology clusters and partial recovery residuals in IncidentClusterBoard', async () => {
    const store = useAIOpsDrawerStore()
    const wrapper = mount(IncidentClusterBoard, {
      props: {
        clusters: [
          {
            clusterKey: 'site:5',
            patternType: 'site_gateway_outage',
            patternLabel: '站点通信链路收敛',
            severity: 'critical',
            title: '站点 zhxf-93 网关离线及 4 台主机采集中断',
            summary: '强因果收敛 4 项关联离线告警，保留 1 项并发独立磁盘异常',
            startedAt: '2026-12-12 14:20:00',
            strongCount: 4,
            independentCount: 1,
            diagnosisTarget: { scenario: 'site_topology', siteGatewayId: 5 },
            members: [],
          },
        ],
        recoveryList: [
          {
            siteGatewayId: 5,
            siteGatewayName: 'zhxf-93',
            totalHosts: 5,
            healthyHosts: 4,
            residualCount: 1,
            summary: '站点 zhxf-93 网关已恢复在线，仍有 1 台主机未恢复上报',
            diagnosisTarget: { scenario: 'site_topology', siteGatewayId: 5 },
            residuals: [
              {
                hostId: 99,
                hostName: 'web-03',
                hostIp: '10.42.188.95',
                reason: 'Agent 上报超时',
              },
            ],
          },
        ],
      },
      global: {
        stubs: {
          'el-button': {
            template: '<button class="stub-el-btn" @click="$emit(\'click\', $event)"><slot /></button>',
          },
          'el-icon': { template: '<i><slot /></i>' },
          MagicStick: { template: '<span />' },
        },
      },
    })

    expect(wrapper.text()).toContain('部分恢复待核查')
    expect(wrapper.text()).toContain('web-03 (10.42.188.95)')
    expect(wrapper.text()).toContain('并发独立异常 1 项（未掩盖）')

    await wrapper.find('.residual-chip').trigger('click')
    expect(store.visible).toBe(true)
    expect(store.activeTarget).toEqual({ scenario: 'host_incident', hostId: 99 })
  })

  it('switches store cleanly into chatOnlyMode via openChatOnly and resets on regular open', () => {
    const store = useAIOpsDrawerStore()
    store.openChatOnly('帮我检查 10.101.167.152 的磁盘占用')
    expect(store.visible).toBe(true)
    expect(store.chatOnlyMode).toBe(true)
    expect(store.activeTarget).toBeNull()
    expect(store.initialChatPrompt).toBe('帮我检查 10.101.167.152 的磁盘占用')

    store.open({ scenario: 'host_incident', hostId: 12 })
    expect(store.chatOnlyMode).toBe(false)
    expect(store.initialChatPrompt).toBe('')
    expect(store.activeTarget).toEqual({ scenario: 'host_incident', hostId: 12 })
  })

  it('renders AIOpsChatPanel welcome suggestions and pending SSH approval card', async () => {
    vi.spyOn(aiopsApi, 'getAIOpsChatSuggestions').mockResolvedValue([
      '检查当前平台有哪些活跃告警与离线主机',
      '去指定主机查看磁盘分区占用最大的目录',
    ] as any)
    vi.spyOn(aiopsApi, 'listAIOpsChatSessions').mockResolvedValue([
      {
        id: 7,
        title: '排查 10.101.167.152 磁盘告警',
        autoApproveSsh: false,
        status: 'awaiting_approval',
        updatedAt: '2026-12-12 17:00:00',
      },
    ] as any)
    vi.spyOn(aiopsApi, 'getAIOpsChatSessionDetail').mockResolvedValue({
      session: {
        id: 7,
        title: '排查 10.101.167.152 磁盘告警',
        autoApproveSsh: false,
        status: 'awaiting_approval',
        updatedAt: '2026-12-12 17:00:00',
      },
      quickSuggestions: ['查看 /var/log 下最近变大的日志文件'],
      messages: [
        {
          id: 101,
          sessionId: 7,
          role: 'user',
          content: '帮我去 10.101.167.152 看看哪个目录占满了 /var',
          createdAt: '16:59:10',
        },
        {
          id: 102,
          sessionId: 7,
          role: 'tool',
          content: '',
          toolCallId: 'call_ssh_9',
          toolName: 'run_host_readonly_ssh',
          toolMeta: {
            toolCallId: 'call_ssh_9',
            toolName: 'run_host_readonly_ssh',
            toolLabel: '上主机执行只读 SSH 排查命令',
            hostId: 15,
            hostName: 'xamxf-linux-152',
            hostIp: '10.101.167.152',
            viaSiteGateway: 'xamxf-154',
            command: 'du -xh --max-depth=1 /var',
            purpose: '定位 /var 下占用空间最大的子目录',
            approvalStatus: 'pending',
            exitCode: 0,
            durationMs: 0,
          },
          createdAt: '16:59:14',
        },
      ],
    })

    const wrapper = mount(AIOpsChatPanel, {
      props: { mode: 'workbench' },
      global: {
        directives: { loading: () => {} },
        stubs: {
          'el-button': {
            template: '<button class="stub-el-btn" @click="$emit(\'click\', $event)"><slot /></button>',
          },
          'el-icon': { template: '<i><slot /></i>' },
          'el-tooltip': { template: '<div><slot /></div>' },
          'el-switch': { template: '<input type="checkbox" />' },
          'el-checkbox': { template: '<label><slot /></label>' },
          'el-input': { template: '<textarea />' },
          ChatDotRound: { template: '<span />' },
          Download: { template: '<span />' },
          Plus: { template: '<span />' },
        },
      },
    })

    // Flush async onMounted promises
    await new Promise(resolve => setTimeout(resolve, 20))
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain('检查当前平台有哪些活跃告警与离线主机')
    expect(wrapper.text()).toContain('排查 10.101.167.152 磁盘告警')

    // Click the session in the sidebar to load the awaiting-approval conversation
    await wrapper.find('.session-item').trigger('click')
    await new Promise(resolve => setTimeout(resolve, 20))
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain('待批准上机只读排查')
    expect(wrapper.text()).toContain('xamxf-linux-152 (10.101.167.152)')
    expect(wrapper.text()).toContain('经站点网关 xamxf-154 穿透')
    expect(wrapper.text()).toContain('du -xh --max-depth=1 /var')
    expect(wrapper.text()).toContain('批准上机执行')
  })

  it('renders GFM Markdown tables, semantic status pills, runnable commands, and strips FOLLOWUPS markers', () => {
    const md = [
      '## 【核心结论】',
      '该节点共 **16 个容器**，内存峰值 88.9%。',
      '',
      '| 容器名 | 镜像 | 状态 | 端口映射 |',
      '|---|---|---|---|',
      '| geoserver | geoserver:2.28.2 | Up 4 days (healthy) | 8080→8080 |',
      '| p1c | p1:v1 | Exited (255) | 8081→80 |',
      '',
      '```bash',
      'docker logs p1c --tail 100',
      '```',
      '<<FOLLOWUPS: ["查看 p1c 退出前 100 行日志", "统计 /home/work 各目录磁盘占用"]>>',
    ].join('\n')

    const html = renderInvestigationMarkdown(md, { canWebSSH: true })
    expect(html).toContain('<table class="md-table">')
    expect(html).toContain('<th style="text-align:left">容器名</th>')
    expect(html).toContain('md-status-pill is-ok')
    expect(html).toContain('md-status-pill is-danger')
    expect(html).toContain('data-md-action="run"')
    expect(html).toContain('data-md-action="webssh"')
    expect(html).not.toContain('FOLLOWUPS')

    const fallbackFollowUps = deriveContextualFollowUps(md, undefined, '192.168.169.59')
    expect(fallbackFollowUps[0]).toContain('docker logs p1c --tail 100')

    // Deduplicates already-executed commands and strips leaked DSML tags
    const withDsmlAndRanCmd =
      '已执行 `docker ps -a`。\n```bash\ndu -xh --max-depth=2 /home/work 2>/dev/null | sort -rh | head -n 20\n```\n<｜｜DSML｜｜ calls><｜｜DSML｜｜ invoke name="run_host_readonly_ssh"></｜｜DSML｜｜ invoke></｜｜DSML｜｜ calls>'
    const ranSet = new Set(['docker ps -a'])
    const html2 = renderInvestigationMarkdown(withDsmlAndRanCmd, { executedCommands: ranSet })
    expect(html2).not.toContain('DSML')
    expect(html2).toContain('data-md-action="run"')
    const dedupFollowUps = deriveContextualFollowUps(withDsmlAndRanCmd, undefined, '192.168.169.204', ranSet)
    expect(dedupFollowUps).toHaveLength(1)
    expect(dedupFollowUps[0]).toContain('du -xh --max-depth=2 /home/work')
  })

  it('renders proactive sub-health blind-spot cards when 0 alerts are active', async () => {
    const wrapper = mount(IncidentClusterBoard, {
      props: {
        clusters: [],
        recoveryList: [],
        subHealthTotal: 1,
        subHealthRisks: [
          {
            riskKey: 'sub:res:6',
            category: 'high_resource',
            categoryLabel: '高水位未告警盲区',
            severity: 'warning',
            title: 'tw0znzh0as01 (192.168.169.210)',
            detail: '当前 CPU 0.9% · 内存 88.9% · 磁盘 40.5%（LINUX，当前无活跃告警覆盖）',
            metricBadge: '内存 88.9%',
            diagnosisTarget: { scenario: 'host_incident', hostId: 6 },
            chatPrompt: '请帮我深潜排查主机 tw0znzh0as01 内存高水位原因',
          },
        ],
      },
      global: {
        stubs: {
          'el-button': { template: '<button><slot /></button>' },
          'el-icon': { template: '<i><slot /></i>' },
          MagicStick: { template: '<span />' },
        },
      },
    })

    expect(wrapper.text()).toContain('高水位未告警盲区')
    expect(wrapper.text()).toContain('tw0znzh0as01 (192.168.169.210)')
    await wrapper.find('.sh-btn.is-chat').trigger('click')
    expect(wrapper.emitted('ask-chat')?.[0]).toEqual(['请帮我深潜排查主机 tw0znzh0as01 内存高水位原因'])
  })

  it('supports k8s_trace diagnosis and anchored investigation chat from Tracing Workbench', () => {
    const store = useAIOpsDrawerStore()
    openAIOpsDiagnosis({
      scenario: 'k8s_trace',
      clusterId: 4,
      namespace: 'apps',
      traceId: '863ac2e631d154f8928f12fafca6076f',
      spanId: '0000000000000001',
    })
    expect(store.visible).toBe(true)
    expect(store.chatOnlyMode).toBe(false)
    expect(store.activeTarget?.scenario).toBe('k8s_trace')
    expect(store.activeTarget?.traceId).toBe('863ac2e631d154f8928f12fafca6076f')

    openAIOpsInvestigationChat('请排查外部 PG 爆炸半径', {
      scenario: 'k8s_trace',
      clusterId: 4,
      namespace: 'apps',
      externalPeer: 'postgresql@192.168.169.204:54321',
    })
    expect(store.chatOnlyMode).toBe(true)
    expect(store.initialChatPrompt).toContain('外部 PG')
    expect(store.activeTarget?.externalPeer).toBe('postgresql@192.168.169.204:54321')
  })
})
