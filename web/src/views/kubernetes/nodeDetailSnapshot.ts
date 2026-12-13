import type { NodeInfo } from '@/api/kubernetes'

// A navigation hint only. Mutations always wait for a fresh node and permissions.
// Never persist cluster data or carry it across login sessions.
const snapshots = new Map<string, { time: number; node: Partial<NodeInfo> }>()
let session: string | null = null
function cacheKey(clusterId: number, nodeName: string) {
  const current = localStorage.getItem('token')
  if (session !== current) { snapshots.clear(); session = current }
  return current ? `${clusterId}/${nodeName}` : ''
}
export function rememberNodeSnapshot(clusterId: number, node: Partial<NodeInfo>) {
  const key = cacheKey(clusterId, node.name || '')
  if (!key || !node.uid || !node.name) return
  snapshots.delete(key)
  snapshots.set(key, { time: Date.now(), node: JSON.parse(JSON.stringify(node)) })
  if (snapshots.size > 20) snapshots.delete(snapshots.keys().next().value!)
}
export function readNodeSnapshot(clusterId: number, nodeName: string): Partial<NodeInfo> | undefined {
  const key = cacheKey(clusterId, nodeName), snapshot = snapshots.get(key)
  if (!snapshot) return
  if (Date.now() - snapshot.time > 30000) { snapshots.delete(key); return }
  return JSON.parse(JSON.stringify(snapshot.node))
}
export function forgetNodeSnapshot(clusterId: number, nodeName: string) {
  snapshots.delete(cacheKey(clusterId, nodeName))
}
