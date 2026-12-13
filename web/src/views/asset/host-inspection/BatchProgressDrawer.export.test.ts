import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { afterEach, describe, expect, it, vi } from 'vitest'
import BatchProgressDrawer from './BatchProgressDrawer.vue'
import ReportDetailDrawer from './ReportDetailDrawer.vue'

const mocks = vi.hoisted(() => ({
  getBatch: vi.fn(),
  getReport: vi.fn(),
  exportBatch: vi.fn(),
  exportReport: vi.fn(),
  downloadBlob: vi.fn()
}))

vi.mock('@/api/hostInspection', () => ({
  getHostInspectionBatch: mocks.getBatch,
  getHostInspectionReport: mocks.getReport,
  exportHostInspectionBatch: mocks.exportBatch,
  exportHostInspectionReport: mocks.exportReport,
  getHostInspectionEmailLogs: vi.fn(),
  emailHostInspectionBatch: vi.fn(),
  emailHostInspectionReport: vi.fn()
}))

vi.mock('@/utils/download', () => ({
  downloadBlob: mocks.downloadBlob
}))

const globalConfig = {
  plugins: [ElementPlus],
  stubs: {
    EmailReportDialog: true,
    EmailLogDrawer: true,
    InspectionDeliveries: true,
    InspectionOverview: true,
    InspectionBatchExceptions: true,
    InspectionAlertHistory: true,
    InspectionMonitoringSummary: true,
    InspectionChecks: true,
    InspectionProcesses: true
  }
}

const wrappers: Array<{ unmount: () => void }> = []
afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
  vi.clearAllMocks()
})

describe('host inspection export options', () => {
  it('supports PDF, Word, and Excel export commands in BatchProgressDrawer', async () => {
    mocks.getBatch.mockResolvedValue({
      id: 70,
      batchNo: 'HIB-70',
      batchName: '客户巡检批次',
      status: 'success',
      totalHosts: 2,
      items: [],
      alertHistory: { items: [], total: 0 }
    })
    mocks.exportBatch.mockResolvedValue({ data: new Blob(['ok']) })

    const wrapper = mount(BatchProgressDrawer, {
      props: { modelValue: true, embedded: true, batchId: 70 },
      global: globalConfig
    })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as any
    await vm.handleCommand('pdf')
    expect(mocks.exportBatch).toHaveBeenCalledWith(70, 'pdf', 'batch_summary')
    expect(mocks.downloadBlob).toHaveBeenCalledWith(expect.anything(), 'HIB-70.pdf')

    await vm.handleCommand('all-pdf')
    expect(mocks.exportBatch).toHaveBeenCalledWith(70, 'pdf', 'batch_summary_and_single_reports_zip')
    expect(mocks.downloadBlob).toHaveBeenCalledWith(expect.anything(), 'HIB-70.zip')

    await vm.handleCommand('docx')
    expect(mocks.exportBatch).toHaveBeenCalledWith(70, 'docx', 'batch_summary')

    await vm.handleCommand('xlsx')
    expect(mocks.exportBatch).toHaveBeenCalledWith(70, 'xlsx', 'batch_summary')
  })

  it('supports PDF, Word, and Excel export commands in ReportDetailDrawer', async () => {
    mocks.getReport.mockResolvedValue({
      report: { id: 15, reportNo: 'HIR-15', hostName: 'app-01', hostIp: '10.0.0.15', status: 'success' },
      alertHistory: { items: [], total: 0 },
      checks: []
    })
    mocks.exportReport.mockResolvedValue({ data: new Blob(['ok']) })

    const wrapper = mount(ReportDetailDrawer, {
      props: { modelValue: true, embedded: true, reportId: 15 },
      global: globalConfig
    })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as any
    await vm.handleCommand('pdf')
    expect(mocks.exportReport).toHaveBeenCalledWith(15, 'pdf')
    expect(mocks.downloadBlob).toHaveBeenCalledWith(expect.anything(), 'HIR-15.pdf')

    await vm.handleCommand('docx')
    expect(mocks.exportReport).toHaveBeenCalledWith(15, 'docx')

    await vm.handleCommand('xlsx')
    expect(mocks.exportReport).toHaveBeenCalledWith(15, 'xlsx')
  })

  it('shows site gateway column and self tag when batch contains site-gateway hosts', async () => {
    mocks.getBatch.mockResolvedValue({
      id: 71,
      batchNo: 'HIB-71',
      batchName: '站点巡检：zhxf-93',
      siteGatewayNames: ['zhxf-93'],
      status: 'success',
      totalHosts: 2,
      items: [
        {
          id: 1,
          hostId: 102,
          reportId: 11,
          hostName: 'zhxf-gw',
          hostIp: '10.42.188.93',
          siteGatewayId: 3,
          siteGatewayName: 'zhxf-93',
          siteGatewayRole: 'self',
          status: 'success',
          alertHistory: { items: [], total: 0 }
        },
        {
          id: 2,
          hostId: 103,
          reportId: 12,
          hostName: 'zh-1',
          hostIp: '10.42.188.95',
          siteGatewayId: 3,
          siteGatewayName: 'zhxf-93',
          siteGatewayRole: 'member',
          status: 'success',
          alertHistory: { items: [], total: 0 }
        }
      ],
      alertHistory: { items: [], total: 0 }
    })

    const wrapper = mount(BatchProgressDrawer, {
      props: { modelValue: true, embedded: true, batchId: 71 },
      global: globalConfig
    })
    wrappers.push(wrapper)
    await flushPromises()

    expect(wrapper.text()).toContain('站点巡检：zhxf-93')
    expect(wrapper.text()).toContain('站点网关')
    expect(wrapper.text()).toContain('zhxf-93')
    expect(wrapper.text()).toContain('本机')
  })
})
