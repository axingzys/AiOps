import { defineComponent } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { StorageInventory } from '@/api/storageCSI'
import { useStorageInventory } from './useStorageInventory'

const inventory = (name: string): StorageInventory => ({
  items: [
    {
      ref: {
        clusterId: 4,
        apiGroup: 'storage.k8s.io',
        version: 'v1',
        resource: 'csidrivers',
        kind: 'CSIDriver',
        name,
        namespace: '',
        uid: name,
        resourceVersion: '1'
      },
      overview: {}
    }
  ],
  total: 1,
  totalComplete: true,
  page: 1,
  pageSize: 20,
  observedAt: '2026-10-11T08:00:00Z',
  sources: []
})
function setup(load: (signal: AbortSignal) => Promise<StorageInventory>) {
  let state!: ReturnType<typeof useStorageInventory>
  const meta = vi.fn()
  const wrapper = mount(
    defineComponent({
      setup() {
        state = useStorageInventory(load, '此 API 未安装', meta)
        return () => null
      }
    })
  )
  return { state, meta, wrapper }
}

describe('storage inventory scope and freshness', () => {
  it('keeps a labeled stale snapshot for network errors but clears revoked data', async () => {
    const load = vi
      .fn()
      .mockResolvedValueOnce(inventory('driver-a'))
      .mockRejectedValueOnce(new Error('network unavailable'))
      .mockRejectedValueOnce({ response: { status: 403 } })
    const { state, wrapper } = setup(load)
    await state.reload()
    await state.reload()
    expect(state.data.value?.items[0]?.ref.name).toBe('driver-a')
    expect(state.stale.value).toBe(true)
    expect(state.error.value).toContain('操作已禁用')
    await state.reload()
    expect(state.data.value).toBeUndefined()
    expect(state.stale.value).toBe(false)
    expect(state.error.value).toContain('没有读取')
    wrapper.unmount()
  })

  it('ignores an old scope response even when the transport does not honor cancellation', async () => {
    let resolveOld!: (value: StorageInventory) => void
    const load = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise<StorageInventory>((resolve) => {
            resolveOld = resolve
          })
      )
      .mockResolvedValueOnce(inventory('driver-new'))
    const { state, meta, wrapper } = setup(load)
    const oldRequest = state.reload()
    const oldSignal = load.mock.calls[0]![0] as AbortSignal
    state.reset()
    await state.reload()
    resolveOld(inventory('driver-old'))
    await oldRequest
    expect(oldSignal.aborted).toBe(true)
    expect(state.data.value?.items[0]?.ref.name).toBe('driver-new')
    expect(meta).toHaveBeenCalledTimes(1)
    expect(state.loading.value).toBe(false)
    wrapper.unmount()
  })

  it('reports partial coverage and distinguishes an unavailable API from an empty result', async () => {
    const load = vi
      .fn()
      .mockResolvedValueOnce({ ...inventory('partial'), totalComplete: false })
      .mockRejectedValueOnce({ response: { status: 404 } })
    const { state, meta, wrapper } = setup(load)
    await state.reload()
    expect(meta.mock.calls[0]![0].dataStatus.kubernetesApi).toBe('partial')
    await state.reload()
    expect(state.error.value).toBe('此 API 未安装')
    expect(state.data.value).toBeUndefined()
    wrapper.unmount()
  })
})
