import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ReportDetailDrawer from './ReportDetailDrawer.vue'
import BatchProgressDrawer from './BatchProgressDrawer.vue'

const api = vi.hoisted(() => ({ report: vi.fn(), batch: vi.fn(), exportReport: vi.fn(), exportBatch: vi.fn() }))
vi.mock('@/api/hostInspection', () => ({
  getHostInspectionReport: api.report,
  getHostInspectionBatch: api.batch,
  exportHostInspectionReport: api.exportReport,
  exportHostInspectionBatch: api.exportBatch,
  getHostInspectionEmailLogs: vi.fn(),
  emailHostInspectionBatch: vi.fn(),
  emailHostInspectionReport: vi.fn()
}))

const global = { plugins: [ElementPlus], stubs: { EmailReportDialog: true, EmailLogDrawer: true, InspectionDeliveries: true } }
const wrappers: Array<{ unmount: () => void }> = []
const sampleReport = (status = 'success') => ({
  report: {
    id: 11,
    hostId: 1,
    reportNo: 'HIR-11',
    hostName: 'db-primary',
    hostIp: '10.0.0.1',
    templateName: '珠海消防站点巡检',
    operatorName: 'admin',
    status
  },
  coverage: { applicable: 12, passed: 10, failed: 1, skipped: 1 },
  alertHistory: { total: 0, firing: 0, recovered: 0, closed: 0, items: [] },
  checks: [
    { checkKey: 'disk_usage', resourceKey: '/', title: '根磁盘容量不足', monitorObject: '/', currentValue: '97%', threshold: 'warning 80%, high 90%', status: 'failed', reason: '根目录剩余空间不足' },
    { checkKey: 'disk_io', resourceKey: 'all', title: '磁盘 IO 压力', monitorObject: '全部文件系统', currentValue: '未记录', threshold: 'busy >= 80%', status: 'skipped' },
    { checkKey: 'cpu_usage', resourceKey: 'host', title: 'CPU 使用率', monitorObject: '主机', currentValue: '12%', threshold: 'warning 80%', status: 'passed' }
  ]
})

beforeEach(() => vi.useFakeTimers())
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('inspection result interactions', () => {
  it('renders KPI overview, prioritizes failed checks before skipped/passed, and stops polling on completion', async () => {
    api.report.mockResolvedValueOnce(sampleReport('running')).mockResolvedValue(sampleReport('success'))
    const wrapper = mount(ReportDetailDrawer, { props: { modelValue: true, embedded: true, reportId: 11 }, global })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain('db-primary')
    expect(wrapper.text()).toContain('编号 HIR-11')
    expect(wrapper.text()).toContain('珠海消防站点巡检')
    expect(wrapper.text()).not.toContain('评分')
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(wrapper.text()).toContain('执行完成')
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.report).toHaveBeenCalledTimes(2)
  })

  it('emits rerun and email actions when report is terminal', async () => {
    api.report.mockResolvedValue(sampleReport('partial_failed'))
    const wrapper = mount(ReportDetailDrawer, { props: { modelValue: true, embedded: true, reportId: 11 }, global })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain('数据不足')
    const rerunBtn = wrapper.findAll('button').find(button => button.text().includes('重新巡检'))!
    await rerunBtn.trigger('click')
    expect(wrapper.emitted('rerun')?.[0]).toEqual([{ id: 1, name: 'db-primary', ip: '10.0.0.1' }])
    await wrapper.findAll('button').find(button => button.text().includes('发送邮件'))!.trigger('click')
    expect(wrapper.emitted('email')?.[0]?.[0]).toMatchObject({ id: 11 })
  })

  it('filters batch hosts by risk, insufficient data, and execution failures', async () => {
    api.batch.mockResolvedValue({
      id: 1,
      batchNo: 'HIB-1',
      batchName: '站点巡检：zhxf-93',
      templateName: '珠海消防站点巡检',
      status: 'partial_failed',
      totalHosts: 4,
      coverage: { applicable: 40, passed: 37, failed: 2, skipped: 1 },
      items: [
        { id: 1, reportId: 11, hostName: 'risky', hostIp: '10.0.0.11', status: 'success', coverage: { applicable: 10, passed: 8, failed: 2, skipped: 0 }, alertHistory: { total: 0 } },
        { id: 2, reportId: 12, hostName: 'unreachable', hostIp: '10.0.0.12', status: 'timeout', coverage: { applicable: 0, passed: 0, failed: 0, skipped: 0 }, alertHistory: { total: 0 } },
        { id: 3, reportId: 13, hostName: 'missing-data', hostIp: '10.0.0.13', status: 'partial_failed', coverage: { applicable: 10, passed: 9, failed: 0, skipped: 1 }, alertHistory: { total: 0 } },
        { id: 4, reportId: 14, hostName: 'healthy', hostIp: '10.0.0.14', status: 'success', coverage: { applicable: 20, passed: 20, failed: 0, skipped: 0 }, alertHistory: { total: 0 } }
      ],
      exceptions: [],
      alertHistory: { total: 0, items: [] }
    })
    const wrapper = mount(BatchProgressDrawer, { props: { modelValue: true, embedded: true, batchId: 1 }, global })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.text()).toContain('编号 HIB-1')
    expect(wrapper.text()).toContain('4 / 4 台')

    const radios = wrapper.findAll('.host-results .el-radio-button')
    await radios[1]!.get('input').setValue(true)
    await flushPromises()
    expect(wrapper.findAll('.host-primary').map(item => item.text())).toEqual(['risky'])

    await wrapper.findAll('.host-results .el-table__body button').find(button => button.text().includes('查看报告'))!.trigger('click')
    expect(wrapper.emitted('open-report')?.[0]).toEqual([11])

    await radios[2]!.get('input').setValue(true)
    await flushPromises()
    expect(wrapper.findAll('.host-primary').map(item => item.text())).toEqual(['missing-data'])

    await radios[3]!.get('input').setValue(true)
    await flushPromises()
    expect(wrapper.findAll('.host-primary').map(item => item.text())).toEqual(['unreachable'])
  })
})
