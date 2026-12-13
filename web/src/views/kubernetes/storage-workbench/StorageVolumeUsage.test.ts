import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ElementPlus from 'element-plus'
import type { StorageWorkbenchVolume } from '@/api/storageWorkbench'
import StorageVolumeUsage from './StorageVolumeUsage.vue'
import { storageWorkbenchUsageProgress } from './storageWorkbenchModel'

const volume: StorageWorkbenchVolume = {
  id: 'claim:loki', kind: 'claim', name: 'loki', phase: 'Bound', requestedBytes: String(5 * 1024 ** 3), capacityBytes: String(5 * 1024 ** 3),
  consumerStatus: 'collected', consumerCount: 0, findings: [],
  usage: { status: 'collected', scope: 'pvc', measurement: 'directory_allocated_bytes', capacityBasis: 'request', usedBytes: String(140 * 1024 ** 3), collectedAt: '2026-10-11T06:00:00Z' }
}
const render = (v = volume, detailed = false) => mount(StorageVolumeUsage, { props: { volume: v, detailed }, global: { plugins: [ElementPlus] } })

describe('PVC actual usage progress', () => {
  it('keeps an over-request actual percentage without claiming the volume is full', () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('140 GiB')
    expect(wrapper.text()).toContain('相对申请容量 2800.0%')
    expect(wrapper.text()).toContain('非硬配额')
    const progress = wrapper.get('[role="progressbar"]')
    expect(progress.attributes('aria-valuenow')).toBe('100')
    expect(progress.attributes('aria-valuetext')).toContain('2800.0%')
    expect(wrapper.find('.is-warning').exists()).toBe(false)
  })

  it('distinguishes observed zero from missing, negative and shared measurements', () => {
    const zero = { ...volume, usage: { ...volume.usage, usedBytes: '0' } }
    expect(storageWorkbenchUsageProgress(zero)?.percent).toBe(0)
    expect(render(zero).text()).toContain('本卷占用 0 B')
    for (const usedBytes of [undefined, '-1', 'NaN', '']) {
      expect(storageWorkbenchUsageProgress({ ...volume, usage: { ...volume.usage, usedBytes } })).toBeUndefined()
    }
    const shared = { ...volume, usage: { status: 'collected', scope: 'backend', sharedBackend: true, usedBytes: String(558 * 1024 ** 3), capacityBytes: String(600 * 1024 ** 3), usagePercent: 93 } }
    expect(render(shared).find('[role="progressbar"]').exists()).toBe(false)
    expect(render(shared).text()).not.toContain('558 GiB')
    expect(render(shared, true).text()).toContain('共享文件系统')
    expect(render(shared, true).text()).toContain('558 GiB')
  })

  it('retains a stale measurement with its timestamp and failure reason', () => {
    const stale = { ...volume, usage: { ...volume.usage, status: 'stale', reason: 'directory_scan_timeout' } }
    const wrapper = render(stale)
    expect(wrapper.text()).toContain('上次占用 140 GiB')
    expect(wrapper.text()).toContain('数据已过期')
    expect(wrapper.text()).toContain('目录采集超时')
    expect(wrapper.get('[role="progressbar"]').attributes('aria-valuetext')).toContain('数据已过期')
  })

  it('shows actual bytes without inventing a denominator and supports confirmed quotas', () => {
    const noCapacity = { ...volume, requestedBytes: '0' }
    expect(render(noCapacity).text()).toContain('140 GiB')
    expect(render(noCapacity).find('[role="progressbar"]').exists()).toBe(false)
    const quota = { ...volume, usage: { ...volume.usage, capacityBasis: 'quota', capacityBytes: String(200 * 1024 ** 3) } }
    expect(render(quota).text()).toContain('配额使用率 70.0%')
  })
})
