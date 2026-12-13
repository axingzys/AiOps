import request from '@/utils/request'

export type ScenarioType =
  | 'k8s_pod'
  | 'k8s_workload'
  | 'k8s_node'
  | 'k8s_trace'
  | 'host_incident'
  | 'site_topology'
  | 'database_diagnosis'
  | 'task_failure'
  | 'inspection_summary'

export type LayerKey =
  | 'L1_INSTANCE'
  | 'L2_CHANGE'
  | 'L3_LOG_TRACE'
  | 'L4_INFRA_NODE'
  | 'L5_NET_DEP'

export type LayerCollectionStatus =
  | 'anomaly'
  | 'healthy'
  | 'partial'
  | 'not_configured'
  | 'restricted'
  | 'timeout'

export interface DiagnosisTarget {
  scenario: ScenarioType
  clusterId?: number
  namespace?: string
  resourceKind?: string
  resourceName?: string
  applicationId?: string
  serviceName?: string
  serviceNamespace?: string
  callerService?: string
  endpoint?: string
  externalPeer?: string
  traceId?: string
  spanId?: string
  hostId?: number
  siteGatewayId?: number
  incidentId?: number
  occurrenceKey?: string
  incidentSource?: string
  databaseId?: number
  databaseName?: string
  taskType?: string
  taskId?: number
  inspectionId?: number
  isBatchInspect?: boolean
  windowMinutes?: number
  forceRefresh?: boolean
}

export interface ActionLink {
  type: string
  label: string
  routePath?: string
  hostId?: number
  hostName?: string
  hostIp?: string
  sessionId?: number
  offsetSeconds?: number
  clusterId?: number
  namespace?: string
  podName?: string
  containerName?: string
  serviceName?: string
  traceId?: string
  spanId?: string
}

export interface TopologyNode {
  role: string
  id: string
  name: string
  subtitle?: string
  status: 'healthy' | 'warning' | 'critical' | 'offline' | 'unknown'
  layer?: LayerKey
  action?: ActionLink
}

export interface FormattedMetric {
  label: string
  valueText: string
  state: 'normal' | 'elevated' | 'critical'
}

export interface EvidenceFact {
  id: string
  layer: LayerKey
  timestamp?: string
  category: string
  severity: 'critical' | 'warning' | 'info' | 'normal'
  title: string
  detailBlock?: string
  blockLang?: 'log' | 'diff' | 'sql' | 'yaml' | 'text'
  metrics?: FormattedMetric[]
  jumpLink?: ActionLink
}

export interface LayerSummary {
  key: LayerKey
  title: string
  status: LayerCollectionStatus
  headline: string
  durationMs: number
  facts: EvidenceFact[]
}

export interface CaseMemoryBrief {
  id: number
  symptomTitle: string
  rootCauseCategory: string
  confirmedCause: string
  resolutionAction: string
  confirmedBy: string
  createdAt: string
  matchReason: string
}

export interface ContextBundle {
  bundleId: string
  scenario: ScenarioType
  scenarioLabel: string
  targetKey: string
  targetScope: string
  subjectTitle: string
  subjectStatus: 'critical' | 'warning' | 'healthy' | 'unknown'
  subjectMeta: Record<string, string>
  quickActions?: ActionLink[]
  windowStart: string
  windowEnd: string
  collectedAt: string
  totalCostMs: number
  fingerprint: string
  topologyChain: TopologyNode[]
  layers: LayerSummary[]
  matchedCases?: CaseMemoryBrief[]
}

export interface DimensionCheck {
  dimension: 'config_release' | 'node_resource' | 'network_dependency' | 'app_runtime' | string
  label: string
  verdict: 'confirmed' | 'suspected' | 'ruled_out' | 'insufficient'
  reason: string
  evidenceIds: string[]
}

export interface CausalStep {
  step: number
  stage: string
  text: string
  evidenceId?: string
}

export interface HypothesisItem {
  title: string
  confidence: 'high' | 'medium' | 'low'
  evidenceIds: string[]
  counterOrGap?: string
  verificationStep?: string
}

export interface RecommendedCommand {
  env: 'k8s' | 'linux'
  purpose: string
  command: string
}

export interface EliminationResult {
  verdict: string
  primaryCategory: string
  primaryCategoryText: string
  confidence: 'high' | 'medium' | 'low'
  dimensionChecks: DimensionCheck[]
  causalChain: CausalStep[]
  hypotheses: HypothesisItem[]
  recommendedCommands: RecommendedCommand[]
}

export interface DiagnosisResponse {
  runId: number
  status: 'context_only' | 'completed' | 'degraded' | 'failed'
  modelEnabled: boolean
  cached: boolean
  provider?: string
  model?: string
  contextCostMs: number
  llmLatencyMs: number
  reasoningText?: string
  errorMessage?: string
  bundle: ContextBundle
  result?: EliminationResult
}

export interface TopologyClusterMember {
  source: string
  recordId: number
  hostId?: number
  hostName?: string
  hostIp?: string
  title: string
  severity: string
  relationType: 'strong_causal' | 'concurrent_independent'
  startedAt: string
  occurrenceKey?: string
}

export interface TopologyIncidentCluster {
  clusterKey: string
  patternType: string
  patternLabel: string
  severity: string
  title: string
  summary: string
  startedAt: string
  strongCount: number
  independentCount: number
  diagnosisTarget: DiagnosisTarget
  members: TopologyClusterMember[]
}

export interface RecoveryCompletenessCard {
  siteGatewayId: number
  siteGatewayName: string
  totalHosts: number
  healthyHosts: number
  residualCount: number
  summary: string
  diagnosisTarget: DiagnosisTarget
  residuals: Array<{
    hostId: number
    hostName: string
    hostIp: string
    reason: string
  }>
}

export interface SubHealthRiskItem {
  riskKey: string
  category: 'high_resource' | 'telemetry_blind_spot' | 'task_failure' | string
  categoryLabel: string
  severity: 'critical' | 'warning'
  title: string
  detail: string
  metricBadge: string
  updatedAt?: string
  diagnosisTarget: DiagnosisTarget
  chatPrompt: string
}

export interface TopologyClustersResponse {
  generatedAt: string
  rawIncidentTotal: number
  clusterCount: number
  clusters: TopologyIncidentCluster[]
  recoveryCheckList: RecoveryCompletenessCard[]
  subHealthTotal?: number
  subHealthRisks?: SubHealthRiskItem[]
}

export interface AIOpsConfig {
  enabled: boolean
  provider: string
  baseUrl: string
  model: string
  enableStreaming: boolean
  timeoutSeconds: number
  allowPrivateEndpoint: boolean
  enableSceneSnapshot: boolean
  snapshotRetentionDays: number
  runAuditRetentionDays: number
  keyConfigured: boolean
}

export interface AIOpsConfigSavePayload extends AIOpsConfig {
  apiKey?: string
  clearApiKey?: boolean
}

export interface ConnectivityTestResult {
  success: boolean
  latencyMs: number
  model: string
  verdict: string
  message: string
}

export interface WorkbenchOptionItem {
  id: number
  name: string
  subtitle?: string
  status?: string
}

export interface WorkbenchMetaResponse {
  modelEnabled: boolean
  provider: string
  model: string
  enableStreaming: boolean
  activeClusterCount: number
  rawIncidentTotal: number
  recoverySiteCount: number
  subHealthCount?: number
  todayRunCount: number
  caseMemoryCount: number
  k8sClusters: WorkbenchOptionItem[]
  hosts: WorkbenchOptionItem[]
  siteGateways: WorkbenchOptionItem[]
  databaseInstances: WorkbenchOptionItem[]
}

export const getAIOpsConfig = () =>
  request.get<AIOpsConfig>('/api/v1/system/config/aiops')

export const saveAIOpsConfig = (data: AIOpsConfigSavePayload) =>
  request.put<AIOpsConfig>('/api/v1/system/config/aiops', data)

export const testAIOpsConnectivity = (data: AIOpsConfigSavePayload) =>
  request.post<ConnectivityTestResult>('/api/v1/system/config/aiops/test', data)

export const listAIOpsSystemRuns = (params?: { page?: number; pageSize?: number; status?: string; scenario?: string }) =>
  request.get('/api/v1/system/config/aiops/runs', { params })

export const getAIOpsWorkbenchMeta = () =>
  request.get<WorkbenchMetaResponse>('/api/v1/plugins/monitor/aiops/workbench-meta')

export const getAIOpsTopologyClusters = (params?: { scopeType?: string; scopeId?: number }) =>
  request.get<TopologyClustersResponse>('/api/v1/plugins/monitor/aiops/clusters', { params })

export const collectAIOpsContext = (target: DiagnosisTarget) =>
  request.post<ContextBundle>('/api/v1/plugins/monitor/aiops/context', target)

export const runAIOpsDiagnosisSync = (target: DiagnosisTarget) =>
  request.post<DiagnosisResponse>('/api/v1/plugins/monitor/aiops/diagnose', target, { timeout: 130000 })

export const getLatestAIOpsForTarget = (targetKey: string) =>
  request.get<DiagnosisResponse | null>('/api/v1/plugins/monitor/aiops/latest', { params: { targetKey } })

export const listAIOpsRuns = (params?: { page?: number; pageSize?: number; scenario?: string; keyword?: string }) =>
  request.get('/api/v1/plugins/monitor/aiops/runs', { params })

export const getAIOpsRunDetail = (id: number) =>
  request.get<DiagnosisResponse>(`/api/v1/plugins/monitor/aiops/runs/${id}`)

export const deleteAIOpsRun = (id: number) =>
  request.delete(`/api/v1/plugins/monitor/aiops/runs/${id}`)

export const listAIOpsCases = (params?: { page?: number; pageSize?: number; scenario?: string; category?: string; keyword?: string }) =>
  request.get('/api/v1/plugins/monitor/aiops/cases', { params })

export const archiveAIOpsCase = (data: {
  runId?: number
  scenario?: ScenarioType
  targetScope?: string
  fingerprint?: string
  symptomTitle?: string
  rootCauseCategory: string
  confirmedCause: string
  resolutionAction: string
}) => request.post('/api/v1/plugins/monitor/aiops/cases', data)

export const deleteAIOpsCase = (id: number) =>
  request.delete(`/api/v1/plugins/monitor/aiops/cases/${id}`)

export interface LayerProgressPayload {
  layer: LayerKey
  title: string
  status: LayerCollectionStatus
  headline: string
  durationMs: number
  factCount: number
}

export interface StreamDiagnosisCallbacks {
  onLayerProgress?: (p: LayerProgressPayload) => void
  onContextReady?: (bundle: ContextBundle) => void
  onReasoningDelta?: (delta: string) => void
  onResultReady?: (res: DiagnosisResponse) => void
  onError?: (message: string) => void
}

export async function streamAIOpsDiagnosis(
  target: DiagnosisTarget,
  callbacks: StreamDiagnosisCallbacks,
  signal?: AbortSignal
): Promise<void> {
  const token = localStorage.getItem('token')
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Accept: 'text/event-stream',
  }
  if (token) {
    headers.Authorization = `Bearer ${token}`
  }

  const resp = await fetch('/api/v1/plugins/monitor/aiops/diagnose/stream', {
    method: 'POST',
    headers,
    credentials: 'include',
    body: JSON.stringify(target),
    signal,
  })

  if (!resp.ok) {
    let msg = `请求失败 (HTTP ${resp.status})`
    try {
      const errBody = await resp.json()
      if (errBody?.message) msg = errBody.message
    } catch {
      /* ignore non-JSON error body */
    }
    throw new Error(msg)
  }

  if (!resp.body) {
    // Fallback if stream unsupported
    const fallback = await runAIOpsDiagnosisSync(target)
    callbacks.onContextReady?.(fallback.bundle)
    callbacks.onResultReady?.(fallback)
    return
  }

  const reader = resp.body.getReader()
  const decoder = new TextDecoder('utf-8')
  let buffer = ''

  const processBlock = (block: string) => {
    const lines = block.split('\n')
    let eventName = 'message'
    const dataLines: string[] = []
    for (const rawLine of lines) {
      const line = rawLine.replace(/\r$/, '')
      if (line.startsWith('event:')) {
        eventName = line.slice(6).trim()
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trim())
      }
    }
    if (!dataLines.length) return
    const payloadText = dataLines.join('\n')
    try {
      const parsed = JSON.parse(payloadText)
      switch (eventName) {
        case 'layer_progress':
          callbacks.onLayerProgress?.(parsed)
          break
        case 'context_ready':
          callbacks.onContextReady?.(parsed)
          break
        case 'reasoning_delta':
          if (parsed?.delta) callbacks.onReasoningDelta?.(parsed.delta)
          break
        case 'result_ready':
          callbacks.onResultReady?.(parsed)
          break
        case 'error':
          callbacks.onError?.(parsed?.message || '全链路研判执行异常')
          break
      }
    } catch {
      /* ignore malformed partial JSON */
    }
  }

  while (true) {
    const { value, done } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    let sepIdx = buffer.indexOf('\n\n')
    while (sepIdx !== -1) {
      const block = buffer.slice(0, sepIdx)
      buffer = buffer.slice(sepIdx + 2)
      if (block.trim()) processBlock(block)
      sepIdx = buffer.indexOf('\n\n')
    }
  }
  if (buffer.trim()) {
    processBlock(buffer)
  }
}

// ==================== Interactive Agentic Investigation Chat ====================

export interface ChatToolMeta {
  toolCallId: string
  toolName: string
  toolLabel: string
  targetLabel?: string
  hostId?: number
  hostName?: string
  hostIp?: string
  viaSiteGateway?: string
  command?: string
  purpose?: string
  approvalStatus: 'running' | 'auto' | 'pending' | 'approved' | 'skipped' | 'blocked' | 'error'
  exitCode: number
  durationMs: number
  summary?: string
  outputPreview?: string
}

export interface ChatMessageItem {
  id: number
  sessionId: number
  role: 'user' | 'assistant' | 'tool'
  content: string
  reasoningText?: string
  toolCallId?: string
  toolName?: string
  toolMeta?: ChatToolMeta
  followUps?: string[]
  createdAt: string
}

export interface ChatSessionItem {
  id: number
  title: string
  anchorScenario?: string
  anchorTargetKey?: string
  anchorTarget?: DiagnosisTarget
  baseRunId?: number
  autoApproveSsh: boolean
  status: string
  updatedAt: string
}

export interface ChatSessionDetailResponse {
  session: ChatSessionItem
  messages: ChatMessageItem[]
  quickSuggestions: string[]
}

export interface HostCommandAuditItem {
  id: number
  sessionId: number
  userId: number
  username: string
  clientIp: string
  hostId: number
  hostName: string
  hostIp: string
  viaSiteGateway?: string
  command: string
  purpose: string
  approvalMode: string
  exitCode: number
  durationMs: number
  outputPreview?: string
  errorMessage?: string
  createdAt: string
}

export const getAIOpsChatSuggestions = (scenario?: string) =>
  request.get<string[]>('/api/v1/plugins/monitor/aiops/chat/suggestions', { params: { scenario } })

export const listAIOpsChatSessions = (params?: { baseRunId?: number; keyword?: string; limit?: number }) =>
  request.get<ChatSessionItem[]>('/api/v1/plugins/monitor/aiops/chat/sessions', { params })

export const getAIOpsChatSessionDetail = (sessionId: number) =>
  request.get<ChatSessionDetailResponse>(`/api/v1/plugins/monitor/aiops/chat/sessions/${sessionId}`)

export const renameAIOpsChatSession = (sessionId: number, title: string) =>
  request.patch<ChatSessionItem>(`/api/v1/plugins/monitor/aiops/chat/sessions/${sessionId}`, { title })

export const deleteAIOpsChatSession = (sessionId: number) =>
  request.delete(`/api/v1/plugins/monitor/aiops/chat/sessions/${sessionId}`)

export const listAIOpsHostCommandAudits = (params?: { page?: number; pageSize?: number; keyword?: string }) =>
  request.get('/api/v1/plugins/monitor/aiops/chat/ssh-audits', { params })

export interface StreamChatCallbacks {
  onSessionInit?: (payload: { session: ChatSessionItem; userMessage: ChatMessageItem }) => void
  onReasoningDelta?: (delta: string) => void
  onContentDelta?: (delta: string) => void
  onToolStart?: (meta: ChatToolMeta) => void
  onToolDone?: (msg: ChatMessageItem) => void
  onPendingApproval?: (msg: ChatMessageItem) => void
  onTurnDone?: (payload: { session: ChatSessionItem; message: ChatMessageItem }) => void
  onError?: (message: string) => void
}

async function consumeChatSSE(
  url: string,
  body: Record<string, any>,
  callbacks: StreamChatCallbacks,
  signal?: AbortSignal
): Promise<void> {
  const token = localStorage.getItem('token')
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    Accept: 'text/event-stream',
  }
  if (token) {
    headers.Authorization = `Bearer ${token}`
  }
  const resp = await fetch(url, {
    method: 'POST',
    headers,
    credentials: 'include',
    body: JSON.stringify(body),
    signal,
  })
  if (!resp.ok) {
    let msg = `对话请求失败 (HTTP ${resp.status})`
    try {
      const errBody = await resp.json()
      if (errBody?.message) msg = errBody.message
    } catch {
      /* ignore */
    }
    throw new Error(msg)
  }
  if (!resp.body) {
    throw new Error('浏览器不支持流式响应读取')
  }

  const reader = resp.body.getReader()
  const decoder = new TextDecoder('utf-8')
  let buffer = ''

  const processBlock = (block: string) => {
    const lines = block.split('\n')
    let eventName = 'message'
    const dataLines: string[] = []
    for (const rawLine of lines) {
      const line = rawLine.replace(/\r$/, '')
      if (line.startsWith('event:')) {
        eventName = line.slice(6).trim()
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trim())
      }
    }
    if (!dataLines.length) return
    try {
      const parsed = JSON.parse(dataLines.join('\n'))
      switch (eventName) {
        case 'session_init':
          callbacks.onSessionInit?.(parsed)
          break
        case 'reasoning_delta':
          if (parsed?.delta) callbacks.onReasoningDelta?.(parsed.delta)
          break
        case 'content_delta':
          if (parsed?.delta) callbacks.onContentDelta?.(parsed.delta)
          break
        case 'tool_start':
          callbacks.onToolStart?.(parsed)
          break
        case 'tool_done':
          callbacks.onToolDone?.(parsed)
          break
        case 'pending_approval':
          callbacks.onPendingApproval?.(parsed)
          break
        case 'turn_done':
          callbacks.onTurnDone?.(parsed)
          break
        case 'error':
          callbacks.onError?.(parsed?.message || '调查对话执行异常')
          break
      }
    } catch {
      /* ignore malformed partial JSON */
    }
  }

  while (true) {
    const { value, done } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    let sepIdx = buffer.indexOf('\n\n')
    while (sepIdx !== -1) {
      const block = buffer.slice(0, sepIdx)
      buffer = buffer.slice(sepIdx + 2)
      if (block.trim()) processBlock(block)
      sepIdx = buffer.indexOf('\n\n')
    }
  }
  if (buffer.trim()) {
    processBlock(buffer)
  }
}

export function streamAIOpsChatMessage(
  payload: {
    sessionId?: number
    message: string
    baseRunId?: number
    anchorTarget?: DiagnosisTarget | null
    autoApproveSsh?: boolean
  },
  callbacks: StreamChatCallbacks,
  signal?: AbortSignal
): Promise<void> {
  return consumeChatSSE('/api/v1/plugins/monitor/aiops/chat/message/stream', payload, callbacks, signal)
}

export function streamAIOpsChatApprove(
  payload: {
    sessionId: number
    messageId: number
    approve: boolean
    autoApproveSession?: boolean
  },
  callbacks: StreamChatCallbacks,
  signal?: AbortSignal
): Promise<void> {
  return consumeChatSSE('/api/v1/plugins/monitor/aiops/chat/approve/stream', payload, callbacks, signal)
}
