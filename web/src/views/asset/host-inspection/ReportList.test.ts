import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ReportList from './ReportList.vue'
import ScheduleList from './ScheduleList.vue'
import { buildTaskOutcomeChips, formatScheduleCycle, formatTaskDuration } from './reportPresentation'

const mocks = vi.hoisted(() => ({
  getTasks: vi.fn(),
  getReports: vi.fn(),
  getSchedules: vi.fn(),
  getScheduleRuns: vi.fn(),
  runScheduleNow: vi.fn(),
  toggleSchedule: vi.fn(),
  deleteSchedule: vi.fn(),
  getChannels: vi.fn(),
  getHostList: vi.fn(),
  exportBatch: vi.fn(),
  exportReport: vi.fn()
}))

vi.mock('@/api/hostInspection', () => ({
  getHostInspectionTasks: mocks.getTasks,
  getHostInspectionReports: mocks.getReports,
  getHostInspectionSchedules: mocks.getSchedules,
  getHostInspectionScheduleRuns: mocks.getScheduleRuns,
  runHostInspectionScheduleNow: mocks.runScheduleNow,
  toggleHostInspectionSchedule: mocks.toggleSchedule,
  deleteHostInspectionSchedule: mocks.deleteSchedule,
  exportHostInspectionBatch: mocks.exportBatch,
  exportHostInspectionReport: mocks.exportReport
}))

vi.mock('@/api/alert-config', () => ({
  getAlertChannels: mocks.getChannels
}))

vi.mock('@/api/host', () => ({
  getHostList: mocks.getHostList
}))

const wrappers: Array<{ unmount: () => void }> = []

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  mocks.getChannels.mockResolvedValue([])
})

afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
  vi.useRealTimers()
})

describe('host inspection workbench presentation & interactions', () => {
  it('formats schedule cycle without raw Asia/Shanghai noise and formats task duration', () => {
    expect(formatScheduleCycle({
      scheduleType: 'daily',
      scheduleTime: '08:00',
      weekdays: [],
      cronExpr: '',
      timezone: 'Asia/Shanghai'
    })).toBe('每天 08:00')

    expect(formatScheduleCycle({
      scheduleType: 'weekly',
      scheduleTime: '09:30',
      weekdays: [1, 3, 5],
      cronExpr: '',
      timezone: 'Asia/Shanghai'
    })).toBe('每周一、三、五 09:30')

    expect(formatScheduleCycle({
      scheduleType: 'weekly',
      scheduleTime: '08:30',
      weekdays: [1, 2, 3, 4, 5],
      cronExpr: '',
      timezone: 'Asia/Shanghai'
    })).toBe('工作日 08:30')

    expect(formatTaskDuration('2026-12-10 16:43:45', '2026-12-10 16:43:53')).toBe('耗时 8s')

    expect(buildTaskOutcomeChips({
      kind: 'batch',
      status: 'success',
      totalHosts: 6,
      riskHosts: 0,
      failedHosts: 0,
      unknownHosts: 0
    })).toEqual([{ tone: 'success', text: '全部正常 (6 台)' }])

    expect(buildTaskOutcomeChips({
      kind: 'batch',
      status: 'partial_failed',
      totalHosts: 6,
      riskHosts: 2,
      failedHosts: 0,
      unknownHosts: 1
    })).toEqual([
      { tone: 'danger', text: '2 台有异常' },
      { tone: 'warning', text: '1 台数据不足' }
    ])
  })

  it('renders cross-page summary pills, template metadata, and filters by result pill in ReportList', async () => {
    mocks.getTasks.mockResolvedValue({
      list: [
        {
          kind: 'batch',
          id: 91,
          no: 'HIB-20261210-01',
          name: '站点巡检：zhxf-93',
          status: 'success',
          triggerType: 'manual',
          totalHosts: 6,
          completedHosts: 6,
          failedHosts: 0,
          riskHosts: 0,
          unknownHosts: 0,
          collectMode: 'quick',
          metricWindow: '30d',
          templateName: '珠海消防站点巡检',
          templateVersion: 1,
          operatorName: 'admin',
          createdAt: '2026-12-10 16:43:53',
          startedAt: '2026-12-10 16:43:45',
          finishedAt: '2026-12-10 16:43:53'
        }
      ],
      total: 1,
      summary: { total: 24, active: 0, risk: 7, insufficient: 3, failed: 1, clean: 14 },
      page: 1,
      pageSize: 10
    })

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/asset/host-inspections', component: ReportList }]
    })
    await router.push('/asset/host-inspections')
    await router.isReady()

    const wrapper = mount(ReportList, {
      global: {
        plugins: [ElementPlus, router],
        stubs: {
          RunInspectionDialog: true,
          BatchInspectionDialog: true,
          ScheduleList: true,
          TemplateManager: true
        }
      }
    })
    wrappers.push(wrapper)
    await vi.advanceTimersByTimeAsync(250)
    await flushPromises()

    expect(wrapper.text()).toContain('全部报告')
    expect(wrapper.text()).toContain('24')
    expect(wrapper.text()).toContain('珠海消防站点巡检')
    expect(wrapper.text()).toContain('全部正常 (6 台)')
    expect(wrapper.text()).toContain('耗时 8s')
    expect(wrapper.text()).not.toContain('台已结束')
    expect(wrapper.text()).not.toContain('本页概况')

    const riskPill = wrapper.findAll('.insp-filter-pill').find(btn => btn.text().includes('有异常'))!
    await riskPill.trigger('click')
    await vi.advanceTimersByTimeAsync(250)
    await flushPromises()

    expect(mocks.getTasks).toHaveBeenLastCalledWith(expect.objectContaining({ result: 'risk', page: 1 }))
  })

  it('renders clean 6-column ScheduleList with template, cycle, delivery summary, and direct report link', async () => {
    mocks.getSchedules.mockResolvedValue({
      list: [
        {
          id: 5,
          name: '珠海站点每日巡检',
          enabled: true,
          targetType: 'site_gateways',
          siteGatewayNames: ['zhxf-93'],
          includeGatewaySelf: true,
          hostCount: 6,
          templateName: '珠海消防站点巡检',
          collectMode: 'quick',
          metricWindow: '24h',
          concurrency: 5,
          scheduleType: 'daily',
          scheduleTime: '08:00',
          weekdays: [],
          cronExpr: '',
          timezone: 'Asia/Shanghai',
          nextRunAt: '2026-12-11 08:00:00',
          lastRunAt: '2026-12-10 08:00:05',
          lastBatchId: 88,
          lastStatus: 'success',
          lastError: '',
          notifyEnabled: false,
          notifyChannelIds: [],
          notifyStatuses: [],
          notifyEmailReportEnabled: false,
          notifyEmailReportStatuses: [],
          notifyEmailReportScope: 'batch_summary',
          notifyEmailReceiverEmails: [],
          lastNotifiedBatchId: 0,
          lastNotifyStatus: '',
          lastNotifyError: '',
          remark: '',
          createdByName: 'admin',
          createdAt: '2026-12-01 10:00:00',
          updatedAt: '2026-12-10 08:00:05'
        }
      ],
      total: 1
    })

    const wrapper = mount(ScheduleList, {
      global: {
        plugins: [ElementPlus],
        stubs: { ScheduleDialog: true }
      }
    })
    wrappers.push(wrapper)
    await flushPromises()

    expect(wrapper.text()).toContain('珠海站点每日巡检')
    expect(wrapper.text()).toContain('珠海消防站点巡检')
    expect(wrapper.text()).toContain('每天 08:00')
    expect(wrapper.text()).not.toContain('Asia/Shanghai')
    expect(wrapper.text()).toContain('未开启通知与邮件报告')

    const viewReportBtn = wrapper.findAll('button').find(b => b.text() === '查看报告')!
    await viewReportBtn.trigger('click')
    expect(wrapper.emitted('open-batch')?.[0]).toEqual([88])
  })
})
