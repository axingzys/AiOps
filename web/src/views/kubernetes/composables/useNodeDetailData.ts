import { computed, onBeforeUnmount, ref, watch, type Ref } from 'vue'
import type { EventInfo, NodeInfo, PodInfo } from '@/api/kubernetes'
import { getNodeDetail, getNodeEvents, getNodePods, getNodeUsage } from '@/api/nodeDetail'
import { requestError } from '../resourceExplorerModel'
import { forgetNodeSnapshot, readNodeSnapshot, rememberNodeSnapshot } from '../nodeDetailSnapshot'

export function useNodeDetailData(clusterId: Ref<number>, nodeName: Ref<string>) {
  const nodeInfo = ref<Partial<NodeInfo>>({}), pods = ref<PodInfo[]>([]), events = ref<EventInfo[]>([])
  const nodeLoading = ref(false), podsLoading = ref(false), eventsLoading = ref(false), metricsLoading = ref(false)
  const nodeFresh = ref(false), podsFresh = ref(false), podsLoaded = ref(false), eventsLoaded = ref(false)
  const nodeError = ref(''), podsError = ref(''), eventsError = ref(''), metricsError = ref('')
  const cpuUsage = ref<number>(), memoryUsage = ref<number>()
  const podCount = computed(() => podsLoaded.value ? pods.value.length : nodeInfo.value.podCount)
  let generation = 0, eventGeneration = 0
  let controller: AbortController | undefined
  let requestSession: string | null = null
  const scope = computed(() => `${clusterId.value}/${nodeName.value}`)

  async function loadEvents() {
    if (!nodeFresh.value || !nodeInfo.value.uid) return
    const current = generation, attempt = ++eventGeneration
    const valid = () => current === generation && attempt === eventGeneration && requestSession === localStorage.getItem('token')
    eventsLoading.value = true; eventsError.value = ''
    try {
      const result = await getNodeEvents(clusterId.value, nodeName.value, nodeInfo.value.uid, controller?.signal)
      if (!valid()) return
      events.value = (result || []).filter(event => event.involvedObject?.kind === 'Node' && event.involvedObject.name === nodeName.value)
      eventsLoaded.value = true
    } catch (error) { if (valid()) eventsError.value = requestError(error) }
    finally { if (valid()) eventsLoading.value = false }
  }

  function refreshData() {
    controller?.abort()
    controller = new AbortController()
    const current = ++generation, id = clusterId.value, name = nodeName.value, signal = controller.signal
    requestSession = localStorage.getItem('token')
    const session = requestSession
    let rejected = false
    const valid = () => current === generation && !rejected && session === localStorage.getItem('token')
    nodeLoading.value = true; podsLoading.value = true; metricsLoading.value = true; eventsLoading.value = true
    nodeFresh.value = false; podsFresh.value = false
    nodeError.value = ''; podsError.value = ''; metricsError.value = ''; eventsError.value = ''

    const metadata = getNodeDetail(id, name, signal).then(node => {
      if (!valid()) return
      if (!node?.uid || node.name !== name) throw new Error('节点不存在或身份信息不完整，请返回列表查看')
      const sameNode = nodeInfo.value.uid === node.uid
      if (nodeInfo.value.uid && !sameNode) {
        events.value = []; eventsLoaded.value = false
        if (!podsFresh.value) { pods.value = []; podsLoaded.value = false }
      }
      nodeInfo.value = { ...(sameNode ? nodeInfo.value : {}), ...node }
      if (podsFresh.value) nodeInfo.value.podCount = pods.value.length
      nodeFresh.value = true
      rememberNodeSnapshot(id, nodeInfo.value)
      void loadEvents()
    }).catch(error => {
      if (!valid()) return
      nodeError.value = requestError(error)
      const code = error?.response?.data?.code || error?.code || error?.response?.status
      if ([401, 403, 404].includes(Number(code))) {
        rejected = true; controller?.abort()
        forgetNodeSnapshot(id, name); nodeInfo.value = {}; pods.value = []; events.value = []
        podsLoaded.value = false; podsFresh.value = false; eventsLoaded.value = false
        cpuUsage.value = undefined; memoryUsage.value = undefined
        podsLoading.value = false; metricsLoading.value = false
      }
      eventsLoading.value = false
      eventsError.value = '节点信息未确认，暂不能读取节点事件'
    }).finally(() => { if (current === generation) nodeLoading.value = false })

    void getNodePods(id, name, signal).then(result => {
      if (!valid()) return
      pods.value = result || []; podsLoaded.value = true; podsFresh.value = true
      if (nodeFresh.value) { nodeInfo.value.podCount = pods.value.length; rememberNodeSnapshot(id, nodeInfo.value) }
    }).catch(error => {
      if (!valid()) return
      podsError.value = requestError(error)
    }).finally(() => { if (valid()) podsLoading.value = false })

    void getNodeUsage(id, name, signal).then(usage => {
      if (!valid()) return
      cpuUsage.value = toPercent(usage.cpuUsage); memoryUsage.value = toPercent(usage.memoryUsage)
      if (cpuUsage.value == null || memoryUsage.value == null) metricsError.value = '暂无指标'
    }).catch(() => { if (valid()) metricsError.value = '指标更新失败，请刷新重试' })
      .finally(() => { if (valid()) metricsLoading.value = false })
    // Callers only wait for metadata; slow Pods, events and metrics render separately.
    return metadata
  }

  watch(scope, () => {
    nodeInfo.value = readNodeSnapshot(clusterId.value, nodeName.value) || {}
    pods.value = []; events.value = []; podsLoaded.value = false; eventsLoaded.value = false
    cpuUsage.value = undefined; memoryUsage.value = undefined
    void refreshData()
  }, { immediate: true })
  onBeforeUnmount(() => { generation++; controller?.abort() })
  return { nodeInfo, pods, events, nodeLoading, podsLoading, eventsLoading, metricsLoading, nodeFresh, podsFresh, podsLoaded, eventsLoaded, nodeError, podsError, eventsError, metricsError, cpuUsage, memoryUsage, podCount, refreshData, loadEvents }
}

function toPercent(value?: number) {
  return typeof value === 'number' && Number.isFinite(value) ? Number((value * 100).toFixed(1)) : undefined
}
