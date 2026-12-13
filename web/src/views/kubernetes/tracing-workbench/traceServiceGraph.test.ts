import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import type { TraceSpan } from '@/api/kubernetesTracing'
import { traceServiceGraph } from './traceServiceGraph'
import TraceServiceGraph from './TraceServiceGraph.vue'
const span = (id: string, service: string, parent = '', status: TraceSpan['status'] = 'ok'): TraceSpan => ({ spanId: id, parentSpanId: parent, serviceName: service, name: id, kind: 'server', status, startTime: '2026-10-18T01:00:00Z', durationNs: '100', offsetNs: '0', attributes: {}, resourceAttributes: {}, events: [] })

describe('visible trace service relationships', () => {
  it('aggregates only recorded parent-child relationships and keeps errors and orphan services', () => {
    const graph = traceServiceGraph([span('a', 'gateway'), span('b', 'orders', 'a'), span('c', 'orders', 'a', 'error'), span('d', 'orders', 'b'), span('e', 'orphan', 'missing')])
    expect(graph.edges).toEqual([{ source: 'gateway', target: 'orders', count: 2, errorCount: 1 }])
    expect(graph.nodes.find(node => node.name === 'orders')).toMatchObject({ internalCalls: 1, errorCount: 1 })
    expect(graph.nodes.find(node => node.name === 'orphan')).toMatchObject({ spanIds: ['e'], missingParents: 1 })
    expect(graph.missingParents).toBe(1)
  })
  it('renders a single service without inventing upstream relationships', () => {
    const view = mount(TraceServiceGraph, { props: { spans: [span('a', 'api')] } })
    expect(view.text()).toContain('当前链路仅包含一个已记录的服务')
    expect(view.text()).toContain('没有已记录的跨服务父子关系')
    view.unmount()
  })
  it('bounds diagram and accessible list size for a 5000-service trace and discloses omitted entries', () => {
    const spans = Array.from({ length: 5000 }, (_, i) => span(String(i), `service-${i}`, i ? String(i - 1) : ''))
    const view = mount(TraceServiceGraph, { props: { spans } })
    expect(view.findAll('.graph-node')).toHaveLength(30)
    expect(view.findAll('.graph-services button')).toHaveLength(30)
    expect(view.text()).toContain('30 / 5000 个服务')
    expect(view.findAll('tbody tr').length).toBeLessThanOrEqual(120)
    view.unmount()
  })
  it('highlights HTTP 4xx server spans and selects the anomalous span when clicking a service node', async () => {
    const okSpan = span('s1', 'ids-bff-client')
    const http412Span: TraceSpan = { ...span('s2', 'ids-bff-client', 's1', 'unset'), attributes: { 'http.response.status_code': '412' } }
    const view = mount(TraceServiceGraph, { props: { spans: [okSpan, http412Span] } })
    expect(view.text()).toContain('HTTP 412')
    await view.get('.graph-services button').trigger('click')
    expect(view.emitted('select')?.[0]).toEqual(['s2'])
    view.unmount()
  })
})
