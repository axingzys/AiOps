import { mount, flushPromises } from '@vue/test-utils'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import ElementPlus from 'element-plus'
import Trace from './MethodTracePanel.vue'
import Watch from './MethodWatchPanel.vue'
import Monitor from './MethodMonitorPanel.vue'
import Flame from './FlameGraphPanel.vue'
import { ArthasOutputParser } from './composables/arthasOutput'
const mocks = vi.hoisted(() => ({ socket: null as any, profile: vi.fn(), stop: vi.fn() }))
vi.mock('@/api/arthas', () => ({
  createArthasWebSocket: () => mocks.socket, newArthasTaskId: () => 'a'.repeat(32),
  generateFlameGraph: (...args: any[]) => mocks.profile(...args), stopArthasTask: (...args: any[]) => mocks.stop(...args),
  arthasErrorMessage: (error: any) => error?.response?.data?.message || error.message
}))
const props = { clusterId: 1, namespace: 'test', pod: 'fixture', podUid: 'uid', container: 'app', processId: '1', attached: true }
function fake() { return mocks.socket = { readyState: 1, send: vi.fn(), close: vi.fn(), onopen: null, onmessage: null, onclose: null, onerror: null } }
function feed(ws: any, type: string, content = '') { ws.onmessage({ data: JSON.stringify({ type, content }) }) }
function mountPanel(component: any) { return mount(component, { props, global: { plugins: [ElementPlus] } }) }
async function start(component: any, label: string) {
  const ws = fake(), w = mountPanel(component)
  await w.find('input[placeholder*="类名"]').setValue('DiagnosticFixture')
  await w.find('input[placeholder*="方法名"]').setValue('safeProbe')
  await w.findAll('button').find(b => b.text().includes(label))!.trigger('click')
  ws.onopen(); await flushPromises(); return { w, ws }
}
beforeEach(() => { mocks.stop.mockResolvedValue({ data: { stopped: true } }); vi.clearAllMocks() })
describe('diagnostic results independent of network chunks', () => {
  it.each(['trace', 'watch', 'monitor'] as const)('parses %s identically one character at a time', kind => {
    const output = {
      trace: '\x1b[32m`---ts=2026-11-19 12:59:40;thread_name=probe\x1b[0m\r\n +---[1ms] DiagnosticFixture:leaf()\r\n',
      watch: 'ts=2026-11-19 12:59:41; [cost=0.704905ms] result=@ArrayList[\r\n @String[foo], @String[bar]\r\n]\r\n',
      monitor: ' 2026-11-19 12:59:47.951 DiagnosticFixture safeProbe 2 2 0 0.63 0.00%\r\n'
    }[kind]
    const a: any[] = [], b: any[] = []
    const p = new ArthasOutputParser(kind, r => a.push(r)), q = new ArthasOutputParser(kind, r => b.push(r))
    p.push(output); p.finish(); for (const ch of output) q.push(ch); q.finish()
    expect(a).toEqual(b); expect(a).toHaveLength(1)
    if (kind === 'monitor') expect(a[0]).toMatchObject({ class: 'DiagnosticFixture', method: 'safeProbe', avgRt: 0.63, minRt: null, maxRt: null })
  })
  it('rejects wrapped or shifted monitor rows', () => {
    const rows: any[] = [], p = new ArthasOutputParser('monitor', r => rows.push(r))
    p.push('2026-11-19 12:59:47.951\nDiagnosticFixture safeProbe 2 2 0 0.63 0.00%\n2026-11-19 12:59:47 DiagnosticFixture safeProbe 2 5 0 0.6 0.00%\n'); p.finish()
    expect(rows).toHaveLength(0)
  })
})
describe('method task lifecycle', () => {
  it('sends typed trace options and waits for actual server start and completion', async () => {
    const { w, ws } = await start(Trace, '开始追踪')
    expect(JSON.parse(ws.send.mock.calls[0][0]).spec).toMatchObject({ kind: 'trace', skipJDKMethod: true })
    expect(w.text()).not.toContain('追踪中')
    feed(ws, 'running'); await flushPromises(); expect(w.text()).toContain('追踪中')
    feed(ws, 'completed', '诊断完成'); await flushPromises(); expect(w.text()).not.toContain('追踪中'); expect(ws.close).toHaveBeenCalled(); w.unmount()
  })
  it.each([[Watch, '开始监测'], [Monitor, '开始监控']])('keeps stop pending until server acknowledgment', async (component, label) => {
    const { w, ws } = await start(component, label)
    feed(ws, 'running'); await flushPromises()
    await w.findAll('button').find(b => b.text().includes('停止'))!.trigger('click')
    expect(JSON.parse(ws.send.mock.lastCall[0])).toEqual({ type: 'stop' })
    expect(ws.close).not.toHaveBeenCalled()
    feed(ws, 'stopped', '诊断已停止'); await flushPromises(); expect(ws.close).toHaveBeenCalled(); w.unmount()
  })
  it('counts watch output lines and closes on a semantic error', async () => {
    const { w, ws } = await start(Watch, '开始监测')
    expect(JSON.parse(ws.send.mock.calls[0][0]).spec.sizeLimit).toBe(true)
    const lineCount = w.get('.output-info')
    expect(lineCount.text()).toBe('0 行')
    feed(ws, 'running')
    feed(ws, 'output', '\x1b[33mAffect(class count: 0, method count: 0)\x1b[0m\r\n')
    await flushPromises()
    expect(w.text()).toContain('监测中')
    expect(lineCount.text()).toBe('2 行')

    feed(ws, 'failed', '未匹配到类和方法'); await flushPromises()
    expect(w.text()).not.toContain('监测中')
    expect(w.text()).toContain('未匹配')
    expect(ws.close).toHaveBeenCalled()
    await w.findAll('button').find(b => b.text().includes('清空输出'))!.trigger('click')
    expect(lineCount.text()).toBe('0 行')
    w.unmount()
  })
  it('stops on a target change and discards a late result', async () => {
    const { w, ws } = await start(Monitor, '开始监控'); feed(ws, 'running')
    await w.setProps({ pod: 'other', podUid: 'other-uid' })
    expect(JSON.parse(ws.send.mock.lastCall[0])).toEqual({ type: 'stop' })
    feed(ws, 'output', '2026-11-19 12:59:47 DiagnosticFixture safeProbe 2 2 0 0.63 0.00%\n')
    await flushPromises(); expect(w.text()).toContain('0 条记录'); w.unmount()
  })
  it('does not claim stop success after an unexpected socket close', async () => {
    const { w, ws } = await start(Trace, '开始追踪'); feed(ws, 'running')
    await w.findAll('button').find(b => b.text().includes('停止'))!.trigger('click'); ws.onclose(); await flushPromises()
    expect(w.text()).toContain('未收到结束确认'); w.unmount()
  })
})
describe('flame graph task lifetime', () => {
  it('stops on the backend and keeps waiting for the partial HTML result', async () => {
    let resolve!: (v: any) => void
    mocks.profile.mockImplementation(() => new Promise(r => { resolve = r }))
    const w = mountPanel(Flame)
    await w.findAll('button').find(b => b.text().includes('开始采样'))!.trigger('click')
    const args = mocks.profile.mock.calls[0]; expect(args[0]).toMatchObject({ taskId: 'a'.repeat(32), podUid: 'uid' }); expect(args[1]).toBeInstanceOf(AbortSignal)
    await w.findAll('button').find(b => b.text().includes('停止'))!.trigger('click'); await flushPromises()
    expect(mocks.stop).toHaveBeenCalledWith('a'.repeat(32)); expect(w.text()).toContain('采样中')
    resolve({ data: '<html><body>samples: 12</body></html>' }); await flushPromises()
    expect(w.find('iframe').attributes('srcdoc')).toContain('samples: 12'); w.unmount()
  })
  it('cleans up when leaving and ignores the old HTTP result', async () => {
    let resolve!: (v: any) => void
    mocks.profile.mockImplementation(() => new Promise(r => { resolve = r }))
    const w = mountPanel(Flame)
    await w.findAll('button').find(b => b.text().includes('开始采样'))!.trigger('click')
    const signal = mocks.profile.mock.calls[0][1]
    await w.setProps({ attached: false }); expect(signal.aborted).toBe(true); expect(mocks.stop).toHaveBeenCalled()
    resolve({ data: '<html>stale samples</html>' }); await flushPromises(); expect(w.find('iframe').exists()).toBe(false); w.unmount()
  })
  it('shows the useful backend reason instead of a generic HTTP error', async () => {
    mocks.profile.mockRejectedValue({ message: 'Request failed 409', response: { data: { message: 'CPU 采样权限不足，请选择 Wall Clock' } } })
    const w = mountPanel(Flame)
    await w.findAll('button').find(b => b.text().includes('开始采样'))!.trigger('click'); await flushPromises()
    expect(w.text()).toContain('CPU 采样权限不足'); expect(w.text()).not.toContain('Request failed 409'); w.unmount()
  })
})
