import type { Application, ApplicationBinding, ApplicationNote, ApplicationTimeline, BindingInput, EvidenceLink, EvidenceWindow } from '@/api/applications'
import type { ResourceRef } from '@/api/resourceExplorer'

const scalar = (value: unknown) => typeof value === 'string' ? value : ''
const identifier = /^[A-Za-z0-9_.-]+$/
export function validEvidenceWindow(window: EvidenceWindow): boolean {
  const from = Date.parse(window.from), to = Date.parse(window.to)
  return Number.isFinite(from) && Number.isFinite(to) && to > from && to - from <= 86_400_000
}
export function readEvidenceContext(query: Record<string, unknown>) {
  const applicationId = scalar(query.evidenceApplicationId), contextId = scalar(query.contextId)
  const window = { from: scalar(query.evidenceFrom), to: scalar(query.evidenceTo) }
  if (!identifier.test(applicationId) || applicationId.length > 64 || !identifier.test(contextId) || contextId.length > 128 || !validEvidenceWindow(window)) return null
  return { applicationId, contextId, window }
}
export function evidenceContextQuery(query: Record<string, unknown>): Record<string, string> {
  const context = readEvidenceContext(query)
  return context ? { contextId: context.contextId, evidenceApplicationId: context.applicationId, evidenceFrom: context.window.from, evidenceTo: context.window.to, from: context.window.from, to: context.window.to } : {}
}

const resourceFields: Array<keyof Omit<ResourceRef, 'clusterId'>> = ['apiGroup', 'version', 'resource', 'kind', 'namespace', 'name', 'uid', 'resourceVersion']
export function applicationBindingLocation(ref: ResourceRef) {
  return { path: '/kubernetes/applications', query: Object.fromEntries([['bindClusterId', String(ref.clusterId)], ...resourceFields.map(key => [`bind${key[0]!.toUpperCase()}${key.slice(1)}`, ref[key]])]) }
}
export function resourceBindingFromQuery(query: Record<string, unknown>): ResourceRef | null {
  const clusterId = Number(scalar(query.bindClusterId))
  if (!Number.isSafeInteger(clusterId) || clusterId <= 0) return null
  const values = Object.fromEntries(resourceFields.map(key => [key, scalar(query[`bind${key[0]!.toUpperCase()}${key.slice(1)}`])])) as Omit<ResourceRef, 'clusterId'>
  if (resourceFields.some(key => values[key].length > 253 || (values[key] !== '' && !identifier.test(values[key])))) return null
  if (!values.version || !values.resource || !values.kind || !values.name || !values.uid || !values.resourceVersion) return null
  return { clusterId, ...values }
}
// Dropping identity fields here also protects against stale UI copies after authorization changes.
export function visibleBinding(binding: ApplicationBinding): ApplicationBinding {
  return binding.status === 'ready' ? binding : { bindingId: binding.bindingId, kind: binding.kind, status: binding.status }
}
export function confirmedBindingInput(binding: ApplicationBinding | null): BindingInput | null {
  if (binding?.status !== 'ready') return null
  if (binding.kind === 'kubernetes' && binding.resourceRef?.uid) return { kind: 'kubernetes', resourceRef: { ...binding.resourceRef } }
  if (binding.kind === 'external' && binding.externalRef?.identity) return { kind: 'external', externalRef: { ...binding.externalRef } }
  return null
}

const internalEvidencePaths = [
  /^\/asset\/hosts\/[1-9]\d*$/, /^\/asset\/(host-inspections|databases)$/,
  /^\/kubernetes\/(logging|tracing|explorer|workloads|nodes|network|storage|custom-resources|cluster-inspection|application-diagnosis)$/,
  /^\/kubernetes\/clusters\/[1-9]\d*$/, /^\/kubernetes\/clusters\/[1-9]\d*\/nodes\/[A-Za-z0-9_.-]+$/,
]
const linkQueryKeys = new Set(['clusterId', 'clusterIds', 'namespace', 'kind', 'kinds', 'name', 'q', 'uid', 'resource', 'resourceVersion', 'apiGroup', 'version', 'tab', 'view', 'open', 'podName', 'pod', 'scope', 'workloadKind', 'workloadName', 'mode', 'serviceName', 'serviceNamespace', 'apmView', 'start', 'end', 'range', 'container', 'instanceId', 'hostId', 'assetIdentity', 'recordId', 'operationId', 'from', 'to', 'detailKind', 'detailNamespace', 'detailName', 'detailUID', 'detailTab', 'volumeType'])
export function safeEvidenceLink(link: EvidenceLink | undefined, timeline: Pick<ApplicationTimeline, 'contextId' | 'window'>, applicationId: string) {
  if (!link || !internalEvidencePaths.some(pattern => pattern.test(link.path)) || !readEvidenceContext({ contextId: timeline.contextId, evidenceApplicationId: applicationId, evidenceFrom: timeline.window.from, evidenceTo: timeline.window.to })) return null
  const query: Record<string, string> = {}
  for (const [key, value] of Object.entries(link.query || {})) if (linkQueryKeys.has(key) && typeof value === 'string' && value.length <= 512 && !/[\u0000-\u001f]/.test(value)) query[key] = value
  return { path: link.path, query: { ...query, contextId: timeline.contextId, evidenceApplicationId: applicationId, evidenceFrom: timeline.window.from, evidenceTo: timeline.window.to, from: timeline.window.from, to: timeline.window.to } }
}

export const bindingStatusLabels: Record<string, string> = { ready: '身份已核实', forbidden: '无权读取，身份已隐藏', missing: '目标已不存在，身份已隐藏', stale: '目标已重建或身份变化，请重新绑定', unavailable: '目标暂不可核实，身份已隐藏' }
export const evidenceStatusLabels: Record<string, string> = { available: '已采集证据', empty: '窗口内没有证据', forbidden: '当前无权读取', unavailable: '来源暂不可用', linked: '仅提供来源入口，未采集数据' }
export const evidenceSourceLabels: Record<string, string> = { binding: '资源身份核实', 'kubernetes.events': 'Kubernetes 事件', 'kubernetes.observations': 'Kubernetes 当前状态', 'resource-operations': '平台操作任务', 'custom-resource-audit': '扩展资源变更审计', 'kubernetes.logs': '容器日志 (Loki)', 'kubernetes.tracing': '链路追踪 (APM)', 'kubernetes.diagnosis': 'Java 应用诊断 (Arthas)', 'kubernetes.metrics': '集群指标', 'kubernetes.resource-details': 'Kubernetes 资源详情', 'host-details': '主机详情', 'host-metrics': '主机性能入口', 'host-records': '主机巡检记录', 'database-details': '数据库详情', 'database-metrics': '数据库性能入口', 'database-records': '数据库操作记录' }
export const warningLabels: Record<string, string> = { current_observation_not_historical: '本次读取的当前状态，不能代表故障发生时的状态。', target_stale: '目标身份已变化，需要重新核实绑定。', target_missing: '目标已不存在。', source_unavailable: '此来源暂时无法读取。', query_limit: '查询达到上限，部分证据未返回。', source_not_configured: '此来源尚未配置。', linked_not_collected: '此来源只提供跳转入口，尚未采集证据。', unsupported_resource_kind: '当前资源类型不适用此观测入口。', current_status_of_records_created_in_window: '显示在窗口内创建的记录及其当前状态，不能据此推断历史完成时间。', source_page_uses_own_filters: '来源页面使用自身筛选条件，跳转保留故障上下文。', not_collected_source_page_uses_own_filters: '尚未采集数据；来源页面使用自身筛选条件。', partial_authorization: '部分证据无权读取，已隐藏。', kubernetes_event_retention_is_not_complete_history: 'Kubernetes 事件有保留期限，不代表完整历史。', events_collection_truncated: '事件读取达到上限，部分证据未返回。', events_not_currently_accessible: '当前无法读取 Kubernetes 事件。', no_supported_current_observation_for_resource: '此类资源暂无可展示的当前状态摘要。', invalid_source_link: '来源入口不符合内部跳转规则。' }
export const timeBasisLabel = (basis: string) => ({ event_time: '来源事件时间', received_at: '平台接收时间', collected_at: '本次采集时间，非历史发生时间', current_observation: '当前观测，非历史事件', eventTime: '来源事件时间', receivedAt: '平台接收时间', collectedAt: '本次采集时间', record_created_at: '平台记录创建时间，不代表操作完成时间', persisted_event_time: '平台操作事件记录时间', audit_created_at: '审计记录创建时间', event_series_last_observed: 'Kubernetes 事件序列最近观测时间', event_last_timestamp: 'Kubernetes 事件最近发生时间', event_first_timestamp: 'Kubernetes 事件首次发生时间', k8s_event_object_created: 'Kubernetes 事件对象创建时间' }[basis] || basis || '来源未说明')
export const noteCategoryLabels = { fact: '事实', assessment: '判断', action: '措施', verification: '验证' }
export const visibilityLabels = { shared: '团队共享', private: '仅自己可见' }
export const evidenceTime = (value?: string | null) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '来源未提供'

export type BindingArchitectureLayer = 'network' | 'workload' | 'storage' | 'infra'
export const bindingLayerLabels: Record<BindingArchitectureLayer, string> = {
  network: '流量与服务入口',
  workload: '工作负载与容器',
  storage: '配置与存储',
  infra: '节点、主机与数据库依赖',
}

export function classifyBindingLayer(binding: ApplicationBinding): BindingArchitectureLayer {
  if (binding.kind === 'external') return 'infra'
  const kind = binding.resourceRef?.kind || ''
  if (['Service', 'Ingress', 'HTTPRoute', 'Gateway', 'Endpoints', 'EndpointSlice'].includes(kind)) return 'network'
  if (['PersistentVolumeClaim', 'PersistentVolume', 'ConfigMap', 'Secret', 'StorageClass'].includes(kind)) return 'storage'
  if (kind === 'Node') return 'infra'
  return 'workload'
}

export function inferEnvironmentFromNamespace(ns: string): string {
  const lower = ns.trim().toLowerCase()
  if (!lower) return ''
  if (/(^|[-_])(prod|production)($|[-_])/.test(lower)) return 'prod'
  if (/(^|[-_])(stag|staging|uat|pre)($|[-_])/.test(lower)) return 'staging'
  if (/(^|[-_])(test|qa|sit)($|[-_])/.test(lower)) return 'test'
  if (/(^|[-_])(dev|develop)($|[-_])/.test(lower)) return 'dev'
  return ''
}

export function buildIncidentMarkdownReport(
  app: Application,
  timeline: ApplicationTimeline,
  notes: ApplicationNote[],
): string {
  const lines: string[] = []
  const vis = app.visibility === 'shared' ? '团队共享' : '仅自己可见'
  lines.push(`# 故障取证简报：${app.name}`)
  lines.push('')
  lines.push(`- **环境 / 业务系统**：${app.environment || '未标注'} / ${app.businessSystem || '未标注'}`)
  lines.push(`- **负责人 / 可见范围**：${app.owner || '未填写'} / ${vis}`)
  lines.push(`- **锁定证据窗口**：${evidenceTime(timeline.window.from)} — ${evidenceTime(timeline.window.to)}`)
  lines.push(`- **本次采集时间**：${evidenceTime(timeline.collectedAt)}${timeline.partial ? '（注意：部分来源受限或截断，证据范围不完整）' : ''}`)
  lines.push('')

  lines.push(`## 1. 绑定资源核实状态（共 ${timeline.bindings.length} 项）`)
  if (!timeline.bindings.length) {
    lines.push('- 尚未绑定资源')
  } else {
    for (const b of timeline.bindings) {
      const label = b.status === 'ready'
        ? `${b.displayName || b.resourceRef?.name || '已核实资源'}（${b.resourceRef ? `${b.resourceRef.kind} · 集群 ${b.resourceRef.clusterId}/${b.resourceRef.namespace || '集群级'}` : `${b.externalRef?.kind === 'database' ? '数据库' : '主机'} #${b.externalRef?.id}`}）`
        : `${b.kind === 'external' ? '外部资产' : 'Kubernetes 资源'} [${b.bindingId}]`
      lines.push(`- **${label}**：${bindingStatusLabels[b.status] || b.status}`)
    }
  }
  lines.push('')

  const warnings = timeline.items.filter(item => item.severity === 'warning' || item.severity === 'error' || item.status === 'failed')
  lines.push(`## 2. 关键证据与状态观测（共 ${timeline.items.length} 条，异常/告警 ${warnings.length} 条）`)
  if (!timeline.items.length) {
    lines.push('- 当前固定窗口内无已采集证据')
  } else {
    for (const item of timeline.items.slice(0, 30)) {
      const tag = item.severity === 'warning' ? '[告警]' : item.timeBasis === 'collected_at' ? '[当前观测]' : '[事件]'
      const ts = item.eventTime ? `事件时间 ${evidenceTime(item.eventTime)}` : item.receivedAt ? `接收时间 ${evidenceTime(item.receivedAt)}` : `采集时间 ${evidenceTime(item.collectedAt)}`
      lines.push(`- ${tag} **${item.title}**（${evidenceSourceLabels[item.source] || item.source} · ${ts}）`)
    }
  }
  lines.push('')

  lines.push(`## 3. 人工处置记录（用户陈述，非自动采集证据，共 ${notes.length} 条）`)
  if (!notes.length) {
    lines.push('- 暂无人工处置记录')
  } else {
    for (const n of notes) {
      const cat = noteCategoryLabels[n.category] || n.category
      const author = n.authorName ? ` · ${n.authorName}` : ''
      lines.push(`- **[${cat}]** (${evidenceTime(n.createdAt)}${author})：${n.text.replace(/\r?\n/g, ' ')}`)
    }
  }
  return lines.join('\n')
}
