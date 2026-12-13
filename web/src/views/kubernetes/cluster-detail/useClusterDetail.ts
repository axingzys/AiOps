import { computed, onScopeDispose, reactive, ref, watch, type Ref } from 'vue'
import {
  getClusterDetail,
  getClusterStats,
  getClusterNetworkInfo,
  getClusterComponentInfo,
  getNodes,
  getClusterEvents,
  getStorageSummary,
  type Cluster,
  type ClusterStats,
  type ClusterNetworkInfo,
  type ClusterComponentInfo,
  type NodeInfo,
  type EventInfo,
  type StorageSummaryResponse
} from '@/api/kubernetes'

const sections = ['info', 'stats', 'nodes', 'events', 'network', 'components', 'storage'] as const
export type ClusterDetailSection = typeof sections[number]

const sectionNames: Record<ClusterDetailSection, string> = {
  info: '集群信息',
  stats: '资源统计',
  nodes: '节点列表',
  events: '集群事件',
  network: '网络信息',
  components: '组件信息',
  storage: '存储信息'
}

function sectionError(error: unknown, section: ClusterDetailSection): string {
  const failure = error as {
    code?: unknown
    response?: { status?: number; data?: { code?: unknown } }
  }
  const status = Number(failure?.response?.data?.code || failure?.response?.status || failure?.code)
  if (status === 401) return '登录已过期，请重新登录'
  if (status === 403) return `没有${sectionNames[section]}的查看权限`
  if (status === 404 && section === 'info') return '集群不存在或已被移除'
  return `${sectionNames[section]}加载失败，请重试`
}

/** A section belongs to one refresh of one cluster; late responses cannot replace it. */
export function useClusterDetail(clusterId: Ref<number>) {
  const info = ref<Cluster | null>(null)
  const stats = ref<ClusterStats | null>(null)
  const nodes = ref<NodeInfo[]>([])
  const events = ref<EventInfo[]>([])
  const network = ref<ClusterNetworkInfo | null>(null)
  const components = ref<ClusterComponentInfo | null>(null)
  const storage = ref<StorageSummaryResponse | null>(null)
  const loading = reactive<Record<ClusterDetailSection, boolean>>({
    info: false, stats: false, nodes: false, events: false,
    network: false, components: false, storage: false
  })
  const errors = reactive<Record<ClusterDetailSection, string>>({
    info: '', stats: '', nodes: '', events: '', network: '', components: '', storage: ''
  })
  const updatedAt = ref('')
  const refreshing = computed(() => sections.some(section => loading[section]))
  let generation = 0
  let disposed = false
  const attempts: Record<ClusterDetailSection, number> = {
    info: 0, stats: 0, nodes: 0, events: 0, network: 0, components: 0, storage: 0
  }

  function clear(section: ClusterDetailSection) {
    switch (section) {
      case 'info': info.value = null; break
      case 'stats': stats.value = null; break
      case 'nodes': nodes.value = []; break
      case 'events': events.value = []; break
      case 'network': network.value = null; break
      case 'components': components.value = null; break
      case 'storage': storage.value = null; break
    }
    errors[section] = ''
  }

  async function load(section: ClusterDetailSection, id: number, run: number) {
    const attempt = ++attempts[section]
    const current = () => !disposed && run === generation && id === clusterId.value && attempt === attempts[section]
    if (!current()) return
    clear(section)
    loading[section] = true
    try {
      // Keep assignments behind the same guard as the request; the user can
      // switch clusters or start another refresh while any endpoint is pending.
      switch (section) {
        case 'info': {
          const result = await getClusterDetail(id)
          if (!current()) return
          if (!result || result.id !== id) throw new Error('Invalid cluster response')
          info.value = result
          break
        }
        case 'stats': {
          const result = await getClusterStats(id)
          if (!current()) return
          if (!result) throw new Error('Missing cluster statistics')
          stats.value = result
          break
        }
        case 'nodes': {
          const result = await getNodes(id)
          if (!current()) return
          if (result != null && !Array.isArray(result)) throw new Error('Invalid node list')
          nodes.value = result || []
          break
        }
        case 'events': {
          const result = await getClusterEvents(id)
          if (!current()) return
          if (result != null && !Array.isArray(result)) throw new Error('Invalid event list')
          events.value = result || []
          break
        }
        case 'network': {
          const result = await getClusterNetworkInfo(id)
          if (!current()) return
          if (!result) throw new Error('Missing network information')
          network.value = result
          break
        }
        case 'components': {
          const result = await getClusterComponentInfo(id)
          if (!current()) return
          if (!result) throw new Error('Missing component information')
          components.value = result
          break
        }
        case 'storage': {
          const result = await getStorageSummary(id)
          if (!current()) return
          if (!result) throw new Error('Missing storage information')
          storage.value = result
          break
        }
      }
    } catch (error) {
      if (current()) {
        errors[section] = sectionError(error, section)
        updatedAt.value = ''
      }
    } finally {
      if (current()) loading[section] = false
    }
  }

  async function refresh() {
    if (disposed) return
    const run = ++generation
    const id = clusterId.value
    updatedAt.value = ''
    for (const section of sections) {
      clear(section)
      loading[section] = false
    }
    if (!Number.isSafeInteger(id) || id <= 0) {
      errors.info = '集群地址无效，请返回集群列表'
      return
    }

    await load('info', id, run)
    if (disposed || run !== generation || id !== clusterId.value || !info.value || errors.info) return

    // Authorize/load the cluster first. Each resource then settles independently.
    await Promise.all(sections.filter(section => section !== 'info').map(section => load(section, id, run)))
    if (!disposed && run === generation && id === clusterId.value && !refreshing.value && sections.every(section => !errors[section])) {
      updatedAt.value = new Date().toISOString()
    }
  }

  async function retry(section: ClusterDetailSection) {
    if (disposed) return
    if (section === 'info' || !info.value || errors.info) {
      await refresh()
      return
    }
    if (loading[section]) return
    updatedAt.value = ''
    const run = generation
    const id = clusterId.value
    await load(section, id, run)
    if (!disposed && run === generation && id === clusterId.value && !refreshing.value && sections.every(key => !errors[key])) {
      updatedAt.value = new Date().toISOString()
    }
  }

  watch(clusterId, () => { void refresh() }, { immediate: true, flush: 'sync' })
  onScopeDispose(() => { disposed = true; generation++ })

  return { info, stats, nodes, events, network, components, storage, loading, errors, refreshing, updatedAt, refresh, retry }
}
