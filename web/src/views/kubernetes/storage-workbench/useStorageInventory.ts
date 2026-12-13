import { onBeforeUnmount, ref, shallowRef } from 'vue'
import type { StorageInventory } from '@/api/storageCSI'
import type { StorageWorkbenchDataStatus } from '@/api/storageWorkbench'
import { storageWorkbenchErrorMessage } from './storageWorkbenchModel'

export type StorageInventoryMeta = { snapshotAt: string; dataStatus: StorageWorkbenchDataStatus | 'ok' | 'error' }

export function useStorageInventory(
  load: (signal: AbortSignal) => Promise<StorageInventory>,
  missingMessage: string,
  onMeta: (meta: StorageInventoryMeta) => void
) {
  const data = shallowRef<StorageInventory>()
  const loading = ref(false)
  const error = ref('')
  const stale = ref(false)
  let sequence = 0
  let controller: AbortController | undefined

  function reset() {
    ++sequence
    controller?.abort()
    data.value = undefined
    stale.value = false
    error.value = ''
    loading.value = false
  }

  async function reload() {
    controller?.abort()
    controller = new AbortController()
    const signal = controller.signal
    const current = ++sequence
    loading.value = true
    error.value = ''
    try {
      const result = await load(signal)
      if (current !== sequence || signal.aborted) return
      data.value = result
      stale.value = false
      const partial =
        result.totalComplete === false ||
        result.sources?.some((source) => source.truncated || !['ready', 'empty', 'complete'].includes(source.state))
      onMeta({
        snapshotAt: result.observedAt,
        dataStatus: partial ? { kubernetesApi: 'partial', metrics: 'not_collected' } : 'ok'
      })
    } catch (cause) {
      if (current !== sequence || signal.aborted) return
      const status = (cause as { response?: { status?: number } }).response?.status
      error.value = status === 404 ? missingMessage : storageWorkbenchErrorMessage(cause, '当前来源读取失败')
      if ([403, 404, 409].includes(status || 0)) {
        data.value = undefined
        stale.value = false
      } else {
        stale.value = !!data.value
        if (stale.value) error.value += '；保留上次快照，当前状态未核实，操作已禁用'
      }
      onMeta({ snapshotAt: data.value?.observedAt || '', dataStatus: 'error' })
    } finally {
      if (current === sequence) loading.value = false
    }
  }

  onBeforeUnmount(reset)
  return { data, loading, error, stale, reload, reset }
}
