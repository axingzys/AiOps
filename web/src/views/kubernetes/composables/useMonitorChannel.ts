import { onBeforeUnmount, onMounted, ref, shallowRef, watch, type Ref } from 'vue'

/** One independently refreshed channel. Identity changes and hidden tabs invalidate in-flight work. */
export function useMonitorChannel<T>(options: {
  enabled: () => boolean
  identity: () => string
  interval: Ref<number>
  fetch: (signal: AbortSignal, options: { silent: boolean }) => Promise<T>
  merge?: (previous: T | null, incoming: T) => T
  retryDelay?: (result: T | null) => number | undefined
}) {
  const data = shallowRef<T | null>(null)
  const loading = ref(false)
  const refreshing = ref(false)
  const error = ref('')
  const errorStatus = ref<number>()
  let generation = 0
  let controller: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  const visible = () => typeof document === 'undefined' || document.visibilityState !== 'hidden'
  const cancel = () => {
    generation++
    controller?.abort()
    controller = undefined
    clearTimeout(timer)
    timer = undefined
    refreshing.value = false
    loading.value = false
  }
  const schedule = () => {
    clearTimeout(timer)
    if (!disposed && !refreshing.value && options.enabled() && visible() && options.interval.value > 0) {
      timer = setTimeout(() => void refresh(false, true), (options.retryDelay?.(data.value) ?? options.interval.value) * 1000)
    }
  }
  const refresh = async (reset = false, automatic = false) => {
    cancel()
    if (reset) { data.value = null; error.value = ''; errorStatus.value = undefined }
    if (disposed || !options.enabled() || !visible()) return
    const requestGeneration = generation
    controller = new AbortController()
    const signal = controller.signal
    loading.value = data.value === null
    refreshing.value = true
    try {
      const result = await options.fetch(signal, { silent: automatic && data.value !== null })
      if (requestGeneration !== generation || signal.aborted) return
      data.value = options.merge ? options.merge(data.value, result) : result
      error.value = ''
      errorStatus.value = undefined
    } catch (cause: any) {
      if (requestGeneration !== generation || signal.aborted) return
      errorStatus.value = cause.response?.status
      // Never retain data after an authorization failure or explicit unbind.
      if ([401, 403, 404, 409].includes(cause.response?.status)) data.value = null
      error.value = cause.response?.data?.message || cause.message || '获取监控数据失败，请重试'
    } finally {
      if (requestGeneration === generation) {
        refreshing.value = false
        loading.value = false
        schedule()
      }
    }
  }
  watch(() => [options.enabled(), options.identity()], () => {
    void refresh(true)
  }, { flush: 'sync' })
  watch(options.interval, schedule)
  const onVisibility = () => {
    if (!visible()) cancel()
    else if (options.enabled() && options.interval.value > 0) void refresh(false, true)
  }
  onMounted(() => {
    document.addEventListener('visibilitychange', onVisibility)
    if (options.enabled()) void refresh()
  })
  onBeforeUnmount(() => {
    disposed = true
    cancel()
    document.removeEventListener('visibilitychange', onVisibility)
  })
  return { data, loading, refreshing, error, errorStatus, refresh, cancel }
}
