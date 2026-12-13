import { onActivated, onDeactivated, onUnmounted, ref, shallowRef, watch } from 'vue'

const activeStatuses = new Set(['pending', 'running'])

/** Poll after the previous request settles, preserving the visible result on transient errors. */
export function useInspectionDetail<T>(options: {
  id: () => number | undefined
  enabled: () => boolean
  key?: () => unknown
  fetch: (id: number) => Promise<T>
  status: (data: T) => string
  keepPolling?: (data: T) => boolean
  errorMessage: string
}) {
  const data = shallowRef<T | null>(null)
  const loading = ref(false)
  const refreshing = ref(false)
  const error = ref('')
  let timer: ReturnType<typeof setTimeout> | undefined
  let generation = 0
  let inFlight = false
  let reloadPending = false
  let disposed = false
  let suspended = false

  const stopTimer = () => {
    if (timer !== undefined) clearTimeout(timer)
    timer = undefined
  }

  const refresh = async () => {
    stopTimer()
    const id = options.id()
    if (disposed || suspended || !options.enabled() || !id) return
    if (inFlight) return
    inFlight = true
    const requestGeneration = generation
    loading.value = data.value === null
    refreshing.value = true
    try {
      const result = await options.fetch(id)
      if (requestGeneration !== generation || disposed || suspended || !options.enabled()) return
      data.value = result
      error.value = ''
    } catch (cause: any) {
      if (requestGeneration !== generation || disposed || suspended || !options.enabled()) return
      error.value = cause?.message || options.errorMessage
    } finally {
      inFlight = false
      if (requestGeneration === generation) {
        loading.value = false
        refreshing.value = false
      }
      if (reloadPending) {
        reloadPending = false
        void refresh()
      } else if (!disposed && !suspended && options.enabled() && requestGeneration === generation &&
        (!data.value || activeStatuses.has(options.status(data.value)) || options.keepPolling?.(data.value))) {
        timer = setTimeout(() => void refresh(), data.value && !activeStatuses.has(options.status(data.value)) ? 30000 : 3000)
      }
    }
  }

  watch(() => [options.enabled(), options.id(), options.key?.()], () => {
    generation++
    stopTimer()
    data.value = null
    error.value = ''
    loading.value = Boolean(options.enabled() && options.id())
    refreshing.value = false
    reloadPending = inFlight
    if (!inFlight) void refresh()
  }, { immediate: true })

  onDeactivated(() => {
    suspended = true
    generation++
    stopTimer()
  })
  onActivated(() => {
    if (!suspended) return
    suspended = false
    reloadPending = inFlight
    if (!inFlight) void refresh()
  })
  onUnmounted(() => {
    disposed = true
    generation++
    stopTimer()
  })

  return { data, loading, refreshing, error, refresh }
}
