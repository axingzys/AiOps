import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { DatabaseInstanceResult, DatabaseTopologyResult } from '@/api/database'
import DatabaseTopologyWorkbench from './DatabaseTopologyWorkbench.vue'

const chartMocks = vi.hoisted(() => {
  const handlers = new Map<string, (params: unknown) => void>()
  const chart = {
    clear: vi.fn(),
    dispose: vi.fn(),
    getDom: vi.fn(),
    off: vi.fn((event: string) => handlers.delete(event)),
    on: vi.fn((event: string, handler: (params: unknown) => void) => handlers.set(event, handler)),
    resize: vi.fn(),
    setOption: vi.fn(),
  }
  return { chart, handlers, init: vi.fn() }
})

vi.mock('echarts', () => ({
  init: chartMocks.init,
}))

const passthroughStub = defineComponent({
  inheritAttrs: false,
  template: '<div><slot /></div>',
})

const silentStub = defineComponent({ template: '<div />' })

const buttonStub = defineComponent({
  emits: ['click'],
  template: '<button type="button" @click="$emit(\'click\')"><slot /></button>',
})

const instance = {
  id: 11,
  name: 'mysql-primary',
  dbType: 'mysql',
  dbTypeText: 'MySQL',
  endpoint: '10.0.0.11:3306',
  host: '10.0.0.11',
  port: 3306,
} as DatabaseInstanceResult

const topologyResult: DatabaseTopologyResult = {
  instanceId: 11,
  instanceName: 'mysql-primary',
  dbType: 'mysql',
  dbTypeText: 'MySQL',
  topologyType: 'replication',
  topologyTypeText: '主从复制',
  collectedAt: '2026-09-05T10:00:00Z',
  cards: [
    { key: 'node_count', label: '节点', value: '2', description: '已识别节点' },
    { key: 'protection_window', label: '保护窗口', value: '24h', description: '退役字段' },
  ],
  nodes: [
    {
      id: 'instance:11',
      name: 'mysql-primary',
      role: 'primary',
      roleText: '主节点',
      address: '10.0.0.11:3306',
      state: 'healthy',
      version: '8.0',
      slots: '',
      lagBytes: 0,
      lagText: '',
      message: '',
      metrics: { instance_id: '11', last_checked_at: '2026-09-05T10:00:00Z' },
      updatedAt: '2026-09-05T10:00:00Z',
    },
    {
      id: 'instance:12',
      name: 'mysql-replica',
      role: 'replica',
      roleText: '副本',
      address: '10.0.0.12:3306',
      state: 'healthy',
      version: '8.0',
      slots: '',
      lagBytes: 0,
      lagText: '1s',
      message: '',
      metrics: { instance_id: '12', replica_id: '91' },
      updatedAt: '2026-09-05T10:00:00Z',
    },
  ],
  links: [{
    source: 'instance:11',
    target: 'instance:12',
    sourceName: 'mysql-primary',
    targetName: 'mysql-replica',
    label: 'async replication',
    state: 'healthy',
    lagText: '1s',
    metrics: { replica_instance_id: '12', replica_id: '91' },
  }],
  shards: [],
  findings: [],
  message: '拓扑采集成功',
}

const mountWorkbench = (props: Record<string, unknown> = {}) => mount(DatabaseTopologyWorkbench, {
  props: {
    modelValue: 11,
    instances: [instance],
    result: topologyResult,
    active: true,
    ...props,
  },
  global: {
    stubs: {
      ElAlert: passthroughStub,
      ElButton: buttonStub,
      ElDescriptions: passthroughStub,
      ElDescriptionsItem: passthroughStub,
      ElDialog: passthroughStub,
      ElDrawer: passthroughStub,
      ElEmpty: passthroughStub,
      ElInput: passthroughStub,
      ElOption: passthroughStub,
      ElSelect: passthroughStub,
      ElTable: passthroughStub,
      ElTableColumn: silentStub,
      ElTag: passthroughStub,
    },
    directives: { loading: {} },
  },
})

describe('DatabaseTopologyWorkbench', () => {
  beforeEach(() => {
    chartMocks.handlers.clear()
    chartMocks.init.mockImplementation((element: HTMLElement) => {
      chartMocks.chart.getDom.mockReturnValue(element)
      return chartMocks.chart
    })
  })

  it('keeps collection and relationship mutation controls behind replica-check permission', async () => {
    const withoutPermission = mountWorkbench({ canCheck: false })
    await flushPromises()
    expect(withoutPermission.text()).not.toContain('标记复制关系')
    expect(withoutPermission.text()).not.toContain('采集当前实例')
    expect(withoutPermission.text()).not.toContain('立即采集相关实例')
    withoutPermission.unmount()

    const withPermission = mountWorkbench({ canCheck: true })
    await flushPromises()
    expect(withPermission.text()).toContain('标记复制关系')
    expect(withPermission.text()).toContain('采集当前实例')
    expect(withPermission.text()).toContain('立即采集相关实例')
    withPermission.unmount()
  })

  it('filters retired protection cards while preserving topology status cards', async () => {
    const wrapper = mountWorkbench()
    await flushPromises()

    expect(wrapper.text()).toContain('已识别节点')
    expect(wrapper.text()).not.toContain('退役字段')
    wrapper.unmount()
  })

  it('forwards ECharts node and link clicks through typed selection events', async () => {
    const wrapper = mountWorkbench()
    await flushPromises()

    const click = chartMocks.handlers.get('click')
    expect(click).toBeTypeOf('function')
    click?.({ dataType: 'node', data: { name: 'instance:11' } })
    click?.({ dataType: 'edge', data: { source: 'instance:11', target: 'instance:12' } })

    expect(wrapper.emitted('select-node')?.[0]).toEqual([topologyResult.nodes[0]])
    expect(wrapper.emitted('select-link')?.[0]).toEqual([topologyResult.links[0]])
    wrapper.unmount()
  })

  it('emits the managed instance id from detail actions', async () => {
    const wrapper = mountWorkbench({
      canCheck: true,
      canViewRaw: true,
      detailVisible: true,
      selectedNode: topologyResult.nodes[1],
    })
    await flushPromises()

    const buttons = wrapper.findAll('button')
    await buttons.find(button => button.text() === '采集该实例')?.trigger('click')
    await buttons.find(button => button.text() === '原始采集')?.trigger('click')

    expect(wrapper.emitted('detail-check')?.[0]).toEqual([12])
    expect(wrapper.emitted('detail-raw')?.[0]).toEqual([12])
    wrapper.unmount()
  })
})
