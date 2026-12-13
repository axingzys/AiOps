import { onBeforeUnmount, reactive, watch, type Ref } from 'vue'

interface DirectoryTarget { id: string; connected: boolean; visible: boolean }
interface DirectoryState { path: string; status: string }
interface DirectoryControl { type: 'directory_subscribe'; enabled: boolean; subscriptionId: string }

export function useTerminalDirectory(targets: Readonly<Ref<DirectoryTarget[]>>, send: (id: string, message: DirectoryControl) => boolean) {
  const states = reactive<Record<string, DirectoryState>>({})
  let sequence = 0
  const subscriptions = new Map<string, { id: string; timer: ReturnType<typeof setTimeout> }>()
  const stop = (tabId: string) => {
    const subscription = subscriptions.get(tabId)
    if (!subscription) return
    clearTimeout(subscription.timer)
    subscriptions.delete(tabId)
    send(tabId, { type: 'directory_subscribe', enabled: false, subscriptionId: subscription.id })
  }
  const synchronize = () => {
    Object.keys(states).forEach(id => { if (!targets.value.some(target => target.id === id)) delete states[id] })
    const enabled = targets.value.filter(target => target.connected && target.visible && !document.hidden)
    subscriptions.forEach((_, id) => { if (!enabled.some(target => target.id === id)) stop(id) })
    targets.value.forEach(target => {
      if (!target.connected) states[target.id] = { path: '', status: 'waiting' }
    })
    enabled.forEach(target => {
      if (subscriptions.has(target.id)) return
      const id = target.id + '-directory-' + (++sequence)
      states[target.id] = { path: '', status: 'waiting' }
      const timer = setTimeout(() => {
        if (subscriptions.get(target.id)?.id === id) states[target.id] = { path: '', status: 'error' }
      }, 7000)
      subscriptions.set(target.id, { id, timer })
      if (!send(target.id, { type: 'directory_subscribe', enabled: true, subscriptionId: id })) {
        stop(target.id)
        states[target.id] = { path: '', status: 'error' }
      }
    })
  }
  watch(targets, synchronize, { immediate: true, deep: true })
  document.addEventListener('visibilitychange', synchronize)
  const receive = (tabId: string, event: { subscriptionId?: string; status?: string; path?: string }) => {
    const subscription = subscriptions.get(tabId)
    if (!subscription || subscription.id !== event.subscriptionId || document.hidden) return
    if (!['waiting', 'ready', 'error', 'unsupported'].includes(event.status || '')) return
    if (event.status === 'ready' && (typeof event.path !== 'string' || !event.path.startsWith('/') || event.path.length > 4096 || /[\x00\r\n]/.test(event.path))) return
    if (event.status !== 'waiting') clearTimeout(subscription.timer)
    // A pending response must not clear the unavailable state after its timeout.
    if (event.status === 'waiting' && states[tabId]?.status === 'error') return
    states[tabId] = { path: event.status === 'ready' ? event.path! : '', status: event.status! }
  }
  onBeforeUnmount(() => {
    document.removeEventListener('visibilitychange', synchronize)
    Array.from(subscriptions.keys()).forEach(stop)
  })
  return { states, receive }
}
