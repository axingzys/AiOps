import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import {
  getHostInspectionTasks,
  type HostInspectionTaskQuery,
  type HostInspectionTaskSummary,
  type HostInspectionTaskVO
} from '@/api/hostInspection'

const deriveFallbackSummary = (list: HostInspectionTaskVO[], totalCount: number): HostInspectionTaskSummary => {
  let active = 0
  let risk = 0
  let insufficient = 0
  let failed = 0
  let clean = 0
  for (const task of list) {
    const isTaskActive = task.status === 'pending' || task.status === 'running'
    const hasFailed = (task.failedHosts || 0) > 0 || ['failed', 'timeout', 'canceled'].includes(task.status)
    const hasRisk = (task.riskHosts || 0) > 0
    const hasInsufficient = (task.unknownHosts || 0) > 0
    if (isTaskActive) active++
    if (hasRisk) risk++
    if (hasInsufficient) insufficient++
    if (hasFailed) failed++
    if (!isTaskActive && !hasRisk && !hasInsufficient && !hasFailed) clean++
  }
  return { total: totalCount, active, risk, insufficient, failed, clean }
}

export function useInspectionTasks(query: HostInspectionTaskQuery, active: Ref<boolean>) {
  const tasks = ref<HostInspectionTaskVO[]>([])
  const total = ref(0)
  const summary = ref<HostInspectionTaskSummary>({ total: 0, active: 0, risk: 0, insufficient: 0, failed: 0, clean: 0 })
  const loading = ref(false)
  const error = ref('')
  let timer: ReturnType<typeof setTimeout> | undefined
  let version = 0
  let inFlight = false
  let requested = false
  let disposed = false

  const clearTimer = () => { clearTimeout(timer); timer = undefined }
  const schedule = (delay: number) => {
    clearTimer()
    if (!disposed && active.value) timer = setTimeout(refresh, delay)
  }
  async function refresh() {
    clearTimer()
    if (disposed || !active.value) return
    if (inFlight) { requested = true; return }
    requested = false
    inFlight = true
    const requestVersion = version
    loading.value = true
    try {
      const result = await getHostInspectionTasks({ ...query })
      if (disposed || !active.value || requestVersion !== version) return
      const list = result.list || []
      const nextTotal = result.total || 0
      tasks.value = list
      total.value = nextTotal
      summary.value = result.summary || deriveFallbackSummary(list, nextTotal)
      error.value = ''
    } catch (cause: any) {
      if (!disposed && active.value && requestVersion === version) {
        error.value = cause?.message || '获取巡检任务失败，请重试'
      }
    } finally {
      inFlight = false
      if (!disposed) loading.value = false
      if (requested || requestVersion !== version) schedule(0)
      else if (error.value || tasks.value.some(task => ['pending', 'running'].includes(task.status))) schedule(5000)
    }
  }
  watch([() => ({ ...query }), active], () => {
    version++
    error.value = ''
    // Results from another filter are not a valid empty state or summary for this query.
    tasks.value = []
    // Keep the last total while loading; resetting it makes ElPagination clamp
    // a newly selected page back to page 1 before its response arrives.
    loading.value = active.value
    schedule(200)
  }, { immediate: true })
  onBeforeUnmount(() => { disposed = true; clearTimer() })
  return { tasks, total, summary, loading, error, refresh }
}
