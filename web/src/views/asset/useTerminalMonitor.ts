import { computed, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import type { TerminalMonitorHistoryPoint, TerminalMonitorMessage, TerminalMonitorSnapshot, TerminalMonitorStatus } from './terminalMonitor'

interface MonitorTarget { id: string; connected: boolean; supported: boolean }
type SendControl = (tabId: string, message: { type: 'monitor_subscribe'; enabled: boolean; subscriptionId: string }) => boolean

/** One subscription follows the visible, focused SSH session. Never routes through terminal input/broadcast. */
export function useTerminalMonitor(target: Readonly<Ref<MonitorTarget | undefined>>, enabled: Readonly<Ref<boolean>>, send: SendControl) {
  const status = ref<TerminalMonitorStatus>('idle')
  const message = ref('')
  const snapshot = shallowRef<TerminalMonitorSnapshot>()
  const history = ref<TerminalMonitorHistoryPoint[]>([])
  const manuallyPaused = ref(false)
  const pageVisible = ref(!document.hidden)
  const paused = computed(() => manuallyPaused.value || !pageVisible.value)
  const pauseReason = computed(() => !pageVisible.value ? '页面在后台，已暂停采样' : '')
  let subscription: { tabId: string; id: string } | undefined
  let sequence = 0
  let lastTargetId: string | undefined
  let responseTimer: ReturnType<typeof setTimeout> | undefined
  let disposed = false

  const clearTimer = () => { clearTimeout(responseTimer); responseTimer = undefined }
  const stop = () => {
    clearTimer()
    const previous = subscription
    subscription = undefined
    if (previous) send(previous.tabId, { type: 'monitor_subscribe', enabled: false, subscriptionId: previous.id })
  }
  const resetSession = (tabId: string) => {
    if (target.value?.id !== tabId && subscription?.tabId !== tabId) return
    stop()
    snapshot.value = undefined
    history.value = []
    status.value = 'idle'
    message.value = ''
  }
  const armResponseTimeout = () => {
    clearTimer()
    responseTimer = setTimeout(() => {
      if (!subscription || disposed) return
      status.value = 'error'
      message.value = '监控数据暂不可用，等待采样恢复'
    }, 12000)
  }

  watch([() => target.value?.id, () => target.value?.connected, () => target.value?.supported, enabled, paused], () => {
    const current = target.value
    if (current?.id !== lastTargetId) {
      stop()
      snapshot.value = undefined
      history.value = []
      message.value = ''
      status.value = 'idle'
      lastTargetId = current?.id
    }
    if (disposed || !current?.connected || !current.supported || !enabled.value || paused.value) {
      stop()
      return
    }
    if (subscription?.tabId === current.id) return
    const id = `${current.id}-${++sequence}`
    subscription = { tabId: current.id, id }
    status.value = 'loading'
    message.value = ''
    if (!send(current.id, { type: 'monitor_subscribe', enabled: true, subscriptionId: id })) {
      subscription = undefined
      status.value = 'error'
      message.value = '监控数据暂不可用，请重新打开监控'
      return
    }
    armResponseTimeout()
  }, { immediate: true })

  const receive = (tabId: string, event: TerminalMonitorMessage) => {
    if (disposed || !enabled.value || paused.value || !target.value?.connected || target.value.id !== tabId
      || subscription?.tabId !== tabId || subscription.id !== event.subscriptionId) return
    if (!['ready', 'error', 'unsupported'].includes(event.status)) return
    if (event.status === 'ready') {
      if (!event.snapshot || !Number.isFinite(Date.parse(event.snapshot.sampledAt))) return
      // Never let out-of-order frames move a chart or its timestamp backwards.
      if (snapshot.value && Date.parse(event.snapshot.sampledAt) < Date.parse(snapshot.value.sampledAt)) return
      snapshot.value = event.snapshot
      const timestamp = Date.parse(event.snapshot.sampledAt)
      history.value = history.value.filter(point => {
        const at = Date.parse(point.sampledAt)
        return at > timestamp - 60000 && at !== timestamp
      }).concat({ sampledAt: event.snapshot.sampledAt, usagePercent: event.snapshot.cpu?.usagePercent ?? null }).slice(-21)
    }
    status.value = event.status
    message.value = event.message || (event.status === 'error' ? '监控数据暂不可用，等待采样恢复' : '')
    if (event.status === 'unsupported') stop()
    else armResponseTimeout()
  }

  const onVisibilityChange = () => { pageVisible.value = !document.hidden }
  document.addEventListener('visibilitychange', onVisibilityChange)
  onBeforeUnmount(() => {
    disposed = true
    stop()
    document.removeEventListener('visibilitychange', onVisibilityChange)
  })
  return { status, message, snapshot, history, paused, pauseReason, receive, resetSession,
    togglePause: () => { manuallyPaused.value = !manuallyPaused.value } }
}
