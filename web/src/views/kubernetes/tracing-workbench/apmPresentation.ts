import { ref, shallowRef, watch, type WatchSource } from 'vue'
import { tracingError } from './tracingModel'

const numberFormats = [0, 1, 2].map(digits => new Intl.NumberFormat('zh-CN', { maximumFractionDigits: digits }))
export function metric(value: number | null | undefined, digits = 2) {
  return typeof value === 'number' && Number.isFinite(value) ? numberFormats[digits]!.format(value) : '—'
}
export function requestCount(value: number | null | undefined) {
  return typeof value === 'number' && value > 0 && value < 1 ? '<1' : metric(value, 0)
}
const clock = new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' })
export function observedTime(value?: string) {
  return value && Number.isFinite(Date.parse(value)) ? clock.format(new Date(value)) : '—'
}

// Scope changes clear old evidence synchronously. Aborted transports can still settle.
export function useApmResult<T>(key: WatchSource<string>, load: (signal: AbortSignal) => Promise<T>) {
  const result = shallowRef<T | null>(null)
  const failure = ref('')
  const loading = ref(false)
  const revision = ref(0)
  watch([key, revision], async ([scope], previous, cleanup) => {
    const controller = new AbortController()
    cleanup(() => controller.abort())
    if (scope !== previous?.[0]) result.value = null
    failure.value = ''
    loading.value = Boolean(scope)
    if (!scope) return
    try {
      const response = await load(controller.signal)
      if (!controller.signal.aborted) result.value = response
    } catch (error) {
      if (controller.signal.aborted) return
      const { message, status } = tracingError(error)
      if ([401, 403, 404].includes(status)) result.value = null
      failure.value = message
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  }, { immediate: true, flush: 'sync' })
  return { result, failure, loading, refresh: () => { revision.value++ } }
}
