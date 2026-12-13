<template>
  <div class="instance-overview" :aria-label="`${engineName} 实例概况`">
    <header class="instance-heading">
      <div class="instance-meta">
        <h3>{{ instanceName }}</h3>
        <div class="instance-details">
          <span>{{ engineName }} {{ data?.latest?.version || version || '版本待获取' }}</span>
          <span v-if="endpoint" class="instance-endpoint">{{ endpoint }}</span>
          <span v-if="connectionMode">{{ connectionMode }}</span>
          <span v-if="samplingScope">{{ samplingScope }}</span>
          <span v-if="data?.status === 'ok'">连接 {{ formatNumber(data.latest?.latencyMs) }} ms</span>
        </div>
      </div>
      <div class="instance-actions">
        <slot name="actions" />
        <el-button v-if="canEditSettings && data && (data.enabled || data.status !== 'instance_disabled')" type="primary" plain @click="openSettings">
          {{ data.enabled ? '采集设置' : '启用采集' }}
        </el-button>
        <el-button :icon="Refresh" :loading="loading" @click="load()">刷新</el-button>
      </div>
    </header>

    <div v-if="error" class="overview-notice is-error" role="status">
      <span>{{ error }}</span>
      <el-button link type="primary" @click="load()">重试</el-button>
    </div>
    <el-skeleton v-else-if="loading && !data" :rows="5" animated class="overview-skeleton" />

    <template v-if="data && !error">
      <div class="instance-sampling" role="status">
        <span class="sampling-status" :class="statusTone">{{ statusText }}</span>
        <span v-if="data.collector === 'agent'">Agent · {{ data.agentHostName || data.agentHostId }}</span>
        <span v-if="agentCapacityText">{{ agentCapacityText }}</span>
        <span v-if="data.enabled">每 {{ data.intervalSeconds }} 秒采样</span>
        <span v-if="data.latest">{{ data.status === 'ok' ? '采样时间' : '上次成功' }} {{ formatDateTime(data.latest.at) }}</span>
        <span v-if="data.lastAttemptAt && data.status !== 'ok' && data.lastAttemptAt !== data.latest?.at">
          最近尝试 {{ formatDateTime(data.lastAttemptAt) }}
        </span>
      </div>

      <dl class="instance-metrics">
        <div class="performance-metric" v-for="metric in metrics" :key="metric.label">
          <dt>{{ metric.label }}</dt>
          <dd>
            <button v-if="metric.destination" type="button" class="metric-link" :aria-label="metric.accessibleName" @click="emit('open', metric.destination, metric.destination === 'capacity' ? data.capacityDatabase : undefined)">
              {{ metric.value }}
              <el-icon><ArrowRight /></el-icon>
            </button>
            <strong v-else>{{ metric.value }}</strong>
          </dd>
          <dd v-if="metric.detail" class="metric-detail">{{ metric.detail }}</dd>
        </div>
      </dl>

      <details v-if="collectionEvents.length" class="collection-events" :open="data.status !== 'ok'">
        <summary>采集事件（{{ data.collectionEvents?.length }}）</summary>
        <ul>
          <li v-for="event in collectionEvents" :key="event.startedAt">
            <strong>{{ databaseCollectionStatusText[event.status] || '采集异常' }}</strong>
            <span>{{ formatDateTime(event.startedAt) }} 开始，持续 {{ formatEventDuration(event.durationSeconds) }}</span>
            <span>{{ event.recoveredAt ? `${formatDateTime(event.recoveredAt)} 恢复` : '尚未恢复' }}</span>
          </li>
        </ul>
      </details>

      <section class="performance-trends" aria-labelledby="instance-performance-trends-title">
        <div class="trend-heading">
          <div>
            <h3 id="instance-performance-trends-title">性能趋势</h3>
            <span v-if="data.trendBucketSeconds && hasPoints" class="trend-resolution">历史按 1 分钟留存，图表每 {{ data.trendBucketSeconds / 60 }} 分钟显示一组均值和峰值</span>
            <span v-else-if="loadedRange === '24h' && hasPoints" class="trend-resolution">每分钟显示最近一次采样</span>
            <span v-if="failedSamples" class="trend-resolution"> · 采集失败 {{ failedSamples }} 次</span>
          </div>
          <el-radio-group v-model="range" size="small" aria-label="性能趋势时间范围">
            <el-radio-button value="15m">15 分钟</el-radio-button>
            <el-radio-button value="1h">1 小时</el-radio-button>
            <el-radio-button value="24h">24 小时</el-radio-button>
            <el-radio-button value="7d">近 7 天</el-radio-button>
            <el-radio-button value="15d">近 15 天</el-radio-button>
          </el-radio-group>
        </div>
        <el-skeleton v-if="loadedRange !== range && loading" :rows="4" animated class="overview-skeleton" />
        <div v-else-if="!hasPoints" class="trend-empty">
          <el-icon><DataLine /></el-icon>
          <strong>{{ emptyTitle }}</strong>
          <p>{{ emptyDescription }}</p>
        </div>
        <div v-else class="trend-grid">
          <InstancePerformanceChart
            v-for="chart in charts"
            :key="chart.title"
            :title="chart.title"
            :from="data.from"
            :to="data.to"
            :points="data.points"
            :bucket-seconds="data.trendBucketSeconds"
            :series="chart.series"
            :unit="chart.unit"
            :empty-text="chart.emptyText"
          />
        </div>
      </section>
    </template>

    <el-dialog v-model="settingsVisible" title="性能采集设置" width="min(440px, 92vw)" append-to-body :close-on-click-modal="!saving">
      <el-form label-position="top" @submit.prevent="save">
        <el-form-item label="后台采集">
          <el-switch v-model="draft.enabled" aria-label="后台采集" :disabled="saving" />
        </el-form-item>
        <template v-if="data">
          <el-form-item label="采集方式">
            <el-radio-group v-model="draft.collector" :disabled="saving">
              <el-radio-button value="server">OpsCenter 服务端</el-radio-button>
              <el-radio-button value="agent">主机 Agent</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <template v-if="draft.collector === 'agent'">
            <el-form-item label="采集主机">
              <el-select v-model="agentDraft.hostId" aria-label="采集主机" filterable remote
                :remote-method="searchAgents" :loading="loadingAgents" :disabled="saving || startingTrial" placeholder="搜索主机名或 IP">
                <el-option v-for="agent in agentOptions" :key="agent.hostId" :value="agent.hostId" :disabled="!agent.supported"
                  :label="`${agent.name === agent.address ? agent.name : `${agent.name} (${agent.address})`}${agent.supported ? '' : ' · 待升级'}`" />
              </el-select>
            </el-form-item>
            <el-form-item label="Agent 连接地址">
              <el-input v-model.trim="agentDraft.address" :disabled="saving || startingTrial" :placeholder="endpoint || '主机:端口'" />
            </el-form-item>
            <el-form-item label="Agent 本机凭据名称">
              <el-input v-model.trim="agentDraft.credentialRef" :disabled="saving || startingTrial" maxlength="64" />
            </el-form-item>
            <div class="instance-actions">
              <el-button :loading="startingTrial" :disabled="!agentDraft.hostId || !agentDraft.credentialRef || saving || trialWaiting" @click="startTrial">
                从 Agent 试采
              </el-button>
              <span v-if="trialMessage" role="status" :class="currentTrial?.result?.status === 'ok' ? 'is-ok' : ''">{{ trialMessage }}</span>
            </div>
            <el-form-item v-if="data?.canConfigureCapacity" label="由 Agent 采集容量快照">
              <el-switch v-model="draft.agentCapacityEnabled" :disabled="saving" aria-label="由 Agent 采集容量快照" />
              <p class="settings-note">自动每 6 小时采集，手动采集也使用同一 Agent。</p>
            </el-form-item>
          </template>
        </template>
        <el-form-item label="采样间隔">
          <el-radio-group v-model="draft.intervalSeconds" :disabled="saving || !draft.enabled">
            <el-radio-button :value="30">30 秒</el-radio-button>
            <el-radio-button :value="10">10 秒</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <p class="settings-note">原始样本保留 24 小时，分钟汇总保留至采样后 15 天。</p>
        <el-alert v-if="settingsError" type="error" :title="settingsError" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="settingsVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="draft.collector === 'agent' && !canSaveAgent" @click="save">保存设置</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ArrowRight, DataLine, Refresh } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import {
  getInstancePerformance, saveInstancePerformance, listInstancePerformanceAgents, startInstancePerformanceAgentTrial,
  type InstancePerformanceRange, type InstancePerformanceResult, type InstancePerformanceSettings,
  type InstancePerformanceEngine, type InstancePerformanceAgent, type InstancePerformanceAgentTarget
} from '@/api/instancePerformance'
import InstancePerformanceChart from './InstancePerformanceChart.vue'
import { engineNames, formatNumber, performanceCharts, performanceMetrics, type Destination } from './instancePerformancePresentation'
import { databaseCollectionStatusText } from '@/api/databaseMonitoring'

const props = defineProps<{
  instanceId: number
  instanceName: string
  engine: InstancePerformanceEngine
  endpoint?: string
  version?: string
  canConfigure: boolean
}>()

const emit = defineEmits<{ open: [destination: Destination, databaseName?: string] }>()
const range = defineModel<InstancePerformanceRange>('range', { default: '1h' })
const loadedRange = ref<InstancePerformanceRange>()
const data = ref<InstancePerformanceResult>()
const collectionEvents = computed(() => [...(data.value?.collectionEvents || [])].reverse().slice(0, 5))
const formatEventDuration = (seconds: number) => seconds < 60 ? `${seconds} 秒` : `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`
const loading = ref(false)
const error = ref('')
const settingsVisible = ref(false)
const settingsError = ref('')
const saving = ref(false)
const draft = reactive<InstancePerformanceSettings>({ enabled: true, intervalSeconds: 30, collector: 'server' })
const agentDraft = reactive<{hostId?: number; address: string; credentialRef: string}>({ address: '', credentialRef: '' })
const agents = ref<InstancePerformanceAgent[]>([])
const loadingAgents = ref(false)
const startingTrial = ref(false)
let agentSearchGeneration = 0
const matchingTarget = (target?: InstancePerformanceAgentTarget) =>
  !!target && target.hostId === agentDraft.hostId && target.address === (agentDraft.address || props.endpoint) &&
  target.credentialRef === agentDraft.credentialRef
const currentTrial = computed(() => matchingTarget(data.value?.agentTrial) ? data.value?.agentTrial : undefined)
const trialWaiting = computed(() => !!currentTrial.value && !currentTrial.value.result && new Date(currentTrial.value.expiresAt).getTime() > Date.now())
const usingCurrentAgent = computed(() => data.value?.collector === 'agent' && matchingTarget(data.value.agentTarget))
const readyTrial = computed(() => currentTrial.value?.result?.status === 'ok' && new Date(currentTrial.value.expiresAt).getTime() > Date.now())
const canSaveAgent = computed(() => usingCurrentAgent.value || readyTrial.value)
const agentOptions = computed(() => {
  const active = data.value?.agentTarget
  const trial = data.value?.agentTrial
  const target = agentDraft.hostId === active?.hostId ? active : agentDraft.hostId === trial?.hostId ? trial : undefined
  if (!target || agents.value.some(agent => agent.hostId === target.hostId)) return agents.value
  return [{ hostId: target.hostId, name: target.hostName, address: target.hostName, version: '', supported: true }, ...agents.value]
})
let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let disposed = false

const statuses: Record<InstancePerformanceResult['status'], [string, string]> = {
  ok: ['采集正常', 'is-ok'],
  disabled: ['采集未启用', ''],
  instance_disabled: ['实例已禁用', ''],
  waiting: ['等待首次采样', 'is-pending'],
  stale: ['采样已过期', 'is-pending'],
  unreachable: ['连接失败', 'is-error'],
  permission_denied: ['采集凭据或权限不可用', 'is-error'],
  sample_failed: ['指标采集失败', 'is-error'],
  incomplete: ['采样不完整', 'is-pending'],
  credential_missing: ['未配置 Agent 本机凭据', 'is-error'],
  identity_mismatch: ['Agent 连接目标与当前实例不一致', 'is-error']
}
const trialMessage = computed(() => {
  const trial = currentTrial.value
  if (!trial) return ''
  if (trialWaiting.value) return '等待 Agent 试采结果'
  if (new Date(trial.expiresAt).getTime() <= Date.now()) return '试采已过期，请重新试采'
  if (trial.result?.status === 'ok') {
    return `试采通过 · ${engineName.value} ${trial.result.version} · ${formatNumber(trial.result.latencyMs)} ms`
  }
  return trial.result ? statuses[trial.result.status]?.[0] || '试采失败' : ''
})
const agentCapacityText = computed(() => {
  if (!data.value?.agentCapacityEnabled || data.value.capacityStatus === 'denied') return ''
  const status = data.value.agentCapacityStatus
  if (status === 'ok') return '容量快照由 Agent 采集'
  if (status === 'pending' || status === 'waiting') return 'Agent 容量待采集'
  if (status === 'timed_out') return 'Agent 容量采样超时'
  return 'Agent 容量采样失败'
})
const statusText = computed(() => data.value ? statuses[data.value.status][0] : '')
const statusTone = computed(() => data.value ? statuses[data.value.status][1] : '')
const hasPoints = computed(() => data.value?.points.some(point => point.values != null || point.aggregate != null))
const failedSamples = computed(() => data.value?.points.reduce((total, point) => total + (point.aggregate?.failedCount || 0), 0) || 0)
const emptyTitle = computed(() => data.value?.status === 'disabled' ? '尚未开启性能采集' : '该时段暂无性能数据')
const emptyDescription = computed(() => {
  if (data.value?.status === 'disabled') return canEditSettings.value ? '启用后开始记录实例指标。' : '由有实例管理权限的用户开启采集。'
  if (data.value?.status === 'instance_disabled') return '启用实例后可以继续采样。'
  if (data.value?.status === 'waiting') return '连接数将在首次采样后显示，速率需要两次采样。'
  if (data.value?.status === 'permission_denied') return '检查实例绑定的连接凭据和读取状态的权限。'
  if (data.value?.status === 'unreachable') return '检查数据库的地址和连接状态。'
  if (data.value?.status === 'incomplete') return '检查 Redis 主节点的可达性和槽位分配。'
  return '可切换到更长的时间范围，或等待下一次采样。'
})
const clockFormatter = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'
})
function formatDateTime(value: string) { return clockFormatter.format(new Date(value)) }

const metrics = computed(() => performanceMetrics(props.engine, data.value))
const charts = computed(() => performanceCharts[props.engine])
const engineName = computed(() => engineNames[props.engine])
const samplingScope = computed(() => {
  if (props.engine === 'postgresql') return '实例汇总'
  const latest = data.value?.latest
  if (latest?.mode === 'cluster') return `${latest.primaryCount ?? '—'} 个主节点汇总`
  if (latest?.mode === 'sentinel') return 'Sentinel 当前主节点'
  if (props.engine === 'redis' && latest?.role === 'replica') return '当前副本节点'
  if (props.engine === 'redis' && latest?.role === 'primary') return '当前主节点'
  return ''
})
const connectionMode = computed(() => {
  const latest = data.value?.latest
  if (!latest || props.engine === 'redis') return ''
  if (latest.role === 'standby') return '备库 / 只读'
  return latest.readOnly ? '只读模式' : '读写模式'
})
const canEditSettings = computed(() => props.canConfigure && data.value?.canConfigure === true)

function errorText(cause: unknown, fallback: string) {
  const failure = cause as { response?: { status?: number; data?: { message?: string } }; code?: number; message?: string }
  if (failure?.response?.status === 403 || failure?.code === 403) {
    return failure?.response?.data?.message || failure?.message || '无权访问该实例的性能数据'
  }
  return failure?.response?.data?.message || (typeof failure?.code === 'number' ? failure.message : '') || fallback
}

function schedule() {
  clearTimeout(timer)
  const result = data.value
  if (settingsVisible.value && trialWaiting.value && !disposed) {
    timer = setTimeout(() => void load(true), 2000)
    return
  }
  if (disposed || document.hidden || !result?.enabled || result.status === 'instance_disabled' || error.value) return
  let seconds = result.status === 'waiting' ? 3 : range.value === '24h' ? 60 : result.intervalSeconds
  if (result.trendBucketSeconds) seconds = 300
  timer = setTimeout(() => void load(true), seconds * 1000)
}

async function load(silent = false) {
  if (disposed) return
  clearTimeout(timer)
  request?.abort()
  const requestedRange = range.value
  const controller = new AbortController()
  request = controller
  loading.value = !silent
  error.value = ''
  try {
    const result = await getInstancePerformance(props.instanceId, requestedRange, controller.signal)
    if (!controller.signal.aborted) {
      data.value = result
      loadedRange.value = requestedRange
    }
  } catch (cause) {
    if (!controller.signal.aborted) error.value = errorText(cause, '性能数据读取失败')
  } finally {
    if (request === controller && !disposed) {
      loading.value = false
      schedule()
    }
  }
}

function openSettings() {
  draft.enabled = data.value?.enabled || data.value?.status === 'disabled'
  draft.intervalSeconds = data.value?.intervalSeconds ?? 30
  draft.collector = data.value?.collector || 'server'
  draft.agentCapacityEnabled = data.value?.agentCapacityEnabled || false
  const target = data.value?.agentTarget || data.value?.agentTrial
  agentDraft.hostId = target?.hostId
  agentDraft.address = target?.address || props.endpoint || ''
  agentDraft.credentialRef = target?.credentialRef || ''
  void searchAgents('')
  settingsError.value = ''
  settingsVisible.value = true
}

async function searchAgents(keyword: string) {
  const generation = ++agentSearchGeneration
  loadingAgents.value = true
  try {
    const result = await listInstancePerformanceAgents(props.instanceId, keyword)
    if (generation === agentSearchGeneration) agents.value = result || []
  } catch (cause) {
    if (generation === agentSearchGeneration) settingsError.value = errorText(cause, '查询 Agent 失败')
  } finally {
    if (generation === agentSearchGeneration) loadingAgents.value = false
  }
}

async function startTrial() {
  if (!agentDraft.hostId || startingTrial.value || saving.value) return
  startingTrial.value = true
  settingsError.value = ''
  try {
    const trial = await startInstancePerformanceAgentTrial(props.instanceId, {
      hostId: agentDraft.hostId, address: agentDraft.address, credentialRef: agentDraft.credentialRef
    })
    if (disposed) return
    agentDraft.address = trial.address
    if (data.value) data.value.agentTrial = trial
    await load(true)
  } catch (cause) {
    if (!disposed) settingsError.value = errorText(cause, '启动试采失败')
  } finally {
    startingTrial.value = false
  }
}

async function save() {
  if (saving.value || (draft.collector === 'agent' && !canSaveAgent.value)) return
  saving.value = true
  settingsError.value = ''
  try {
    await saveInstancePerformance(props.instanceId, {
      ...draft,
      trialRevision: draft.collector === 'agent' && readyTrial.value ? currentTrial.value?.revision : undefined,
      agentCapacityEnabled: draft.collector === 'agent' && data.value?.canConfigureCapacity &&
        draft.agentCapacityEnabled !== data.value.agentCapacityEnabled ? draft.agentCapacityEnabled : undefined
    })
    if (disposed) return
    settingsVisible.value = false
    ElMessage.success('采集设置已保存')
    await load()
  } catch (cause) {
    if (!disposed) settingsError.value = errorText(cause, '采集设置保存失败')
  } finally {
    saving.value = false
  }
}

function visibilityChanged() {
  if (document.hidden) clearTimeout(timer)
  else if (data.value?.enabled) void load(true)
}

watch(range, () => { void load() })
onMounted(() => {
  document.addEventListener('visibilitychange', visibilityChanged)
  void load()
})
onBeforeUnmount(() => {
  disposed = true
  request?.abort()
  clearTimeout(timer)
  document.removeEventListener('visibilitychange', visibilityChanged)
})
</script>

<style scoped>
.collection-events { padding: 10px 14px; border: 1px solid var(--el-border-color); border-radius: 6px; }
.collection-events summary { cursor: pointer; font-weight: 600; }
.collection-events ul { padding: 0; margin: 8px 0 0; list-style: none; }
.collection-events li { display: flex; flex-wrap: wrap; gap: 6px 18px; padding-block: 6px; font-size: 13px; }
.collection-events li + li { border-top: 1px solid var(--el-border-color-lighter); }
.instance-overview {
  --db-ink: #19283e;
  --db-muted: #52647d;
  --db-edge: #dce5f0;
  --db-blue: #245dc9;
  display: grid;
  gap: 14px;
  min-width: 0;
  padding: 16px;
  background: #f4f7fb;
  border: 1px solid var(--db-edge);
  border-radius: 8px;
  color: var(--db-ink);
}
.instance-heading, .trend-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}
.instance-heading h3, .trend-heading h3 { font-size: 18px; font-weight: 650; margin: 0; overflow-wrap: anywhere; }
.instance-details, .instance-actions, .instance-sampling {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
}
.instance-meta { min-width: 0; }
.instance-details, .instance-sampling, .metric-detail, .trend-resolution {
  color: var(--db-muted);
  font-size: 13px;
}
.instance-details { margin-top: 6px; }
.instance-endpoint { overflow-wrap: anywhere; }
.instance-actions { gap: 6px; }
.instance-actions :deep(.el-button + .el-button) { margin-left: 0; }
.sampling-status { padding: 3px 8px; border-radius: 4px; background: #e8edf4; color: #35455f; font-weight: 600; }
.sampling-status.is-ok { background: #e3f3eb; color: #185a3a; }
.sampling-status.is-pending { background: #fff0d5; color: #754602; }
.sampling-status.is-error, .overview-notice.is-error { color: #912d37; background: #fcecef; }
.overview-notice { display: flex; align-items: center; justify-content: space-between; padding: 8px 12px; border-radius: 6px; }
.overview-skeleton { padding: 12px 4px; }
.instance-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(0, 1fr));
  margin: 0;
  background: #fff;
  border: 1px solid var(--db-edge);
  border-radius: 8px;
  overflow: hidden;
}
.performance-metric { padding: 13px 14px 12px; min-width: 0; border-right: 1px solid var(--db-edge); }
.performance-metric:last-child { border-right: 0; }
.performance-metric dt { color: var(--db-muted); font-size: 13px; }
.performance-metric dd { margin: 5px 0 0; }
.performance-metric strong, .metric-link { font-size: 21px; font-weight: 650; font-variant-numeric: tabular-nums; line-height: 1.3; }
.metric-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--db-blue);
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
  text-align: left;
}
.metric-link:hover { text-decoration: underline; }
.metric-link:focus-visible { outline: 2px solid var(--db-blue); outline-offset: 3px; }
.metric-link .el-icon { font-size: 14px; }
.metric-detail { overflow-wrap: anywhere; }
.trend-heading { margin: 2px 0 12px; }
.trend-resolution { display: block; margin-top: 3px; }
.trend-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.trend-empty {
  display: grid;
  justify-items: center;
  align-content: center;
  min-height: 198px;
  padding: 24px;
  border: 1px solid var(--db-edge);
  border-radius: 8px;
  background: #fff;
  text-align: center;
  gap: 8px;
}
.trend-empty .el-icon { font-size: 24px; color: var(--db-blue); }
.trend-empty p, .settings-note { color: #52647d; font-size: 13px; margin: 0; }
@media (max-width: 1350px) {
  .instance-metrics { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .performance-metric:nth-child(3n) { border-right: 0; }
  .performance-metric:nth-child(n+4) { border-top: 1px solid var(--db-edge); }
}
@media (max-width: 900px) {
  .trend-grid { grid-template-columns: 1fr; }
}
@media (max-width: 560px) {
  .instance-overview { padding: 12px; }
  .instance-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .performance-metric:nth-child(n) { border-right: 1px solid var(--db-edge); border-top: 0; }
  .performance-metric:nth-child(2n) { border-right: 0; }
  .performance-metric:nth-child(n+3) { border-top: 1px solid var(--db-edge); }
}
</style>
