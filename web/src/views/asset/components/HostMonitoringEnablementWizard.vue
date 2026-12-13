<template>
  <el-dialog
    :model-value="visible"
    width="min(820px, 94vw)"
    class="monitoring-enable-wizard"
    append-to-body
    @update:model-value="handleVisibleChange"
    @closed="handleClosed"
  >
    <template #header>
      <div class="wizard-header">
        <div>
          <div class="wizard-title">配置主机监控与存活守护</div>
          <div class="wizard-subtitle">
            {{ hostName || '当前主机' }}
            <span v-if="hostIp" class="subtitle-ip">{{ hostIp }}</span>
          </div>
        </div>
        <el-tag type="success" effect="plain">基于平台原生采集即时生效</el-tag>
      </div>
    </template>

    <div class="wizard-tabs" role="tablist" aria-label="守护配置类型">
      <button
        v-for="tab in wizardTabs"
        :key="tab.key"
        type="button"
        role="tab"
        :aria-selected="activeMode === tab.key"
        :class="{ active: activeMode === tab.key }"
        @click="switchMode(tab.key)"
      >
        <span>{{ tab.label }}</span>
        <span v-if="tab.count > 0" class="mode-count">{{ tab.count }}</span>
      </button>
    </div>

    <div v-loading="loading || existingRulesLoading || localInventoryLoading" class="wizard-body">
      <!-- Tab 1: 基础资源与推荐规则 -->
      <template v-if="activeMode === 'recommendations'">
        <template v-if="readyRecommendations.length > 0 || existingRecommendations.length > 0">
          <div class="section-lead">
            <span>勾选需要开启的本机资源告警规则，创建前可直接调整触发阈值。</span>
            <el-button
              v-if="creatableRecommendations.length > 0"
              text
              type="primary"
              size="small"
              @click="toggleSelectAllRecommendations"
            >
              {{ selectedKeys.length === creatableRecommendations.length ? '取消全选' : '全选可创建项' }}
            </el-button>
          </div>

          <el-checkbox-group v-model="selectedKeys" class="recommendation-list">
            <div
              v-for="item in primaryRecommendations"
              :key="item.key"
              class="recommendation-row"
              :class="{ 'row-created': isCreated(item) || isRuleExisting(item) }"
            >
              <div class="recommendation-main">
                <el-checkbox :value="item.key" :label="item.key" :disabled="!canCreate(item)">
                  <span class="recommendation-title">{{ item.label }}</span>
                </el-checkbox>
                <div class="recommendation-tags">
                  <el-tag size="small" effect="plain">{{ item.category }}</el-tag>
                  <el-tag :type="readinessTagType(item)" size="small" effect="plain">{{ readinessText(item) }}</el-tag>
                </div>
              </div>
              <div class="recommendation-desc">{{ item.description }}</div>
              <div v-if="item.rule" class="rule-meta">
                <span>指标 {{ formatMetricLabel(String(item.rule.metric || '')) }}</span>
                <span class="threshold-editor" @click.stop>
                  阈值
                  <el-input-number
                    v-if="canCreate(item) && typeof customThresholds[item.key] === 'number'"
                    v-model="customThresholds[item.key]"
                    size="small"
                    :min="1"
                    :max="item.rule.metric === 'agent_report_stale' ? 3600 : 100"
                    :step="item.rule.metric === 'agent_report_stale' ? 30 : 5"
                    controls-position="right"
                  />
                  <strong v-else>{{ item.rule.threshold ?? '-' }}</strong>
                  {{ thresholdUnit(String(item.rule.metric || '')) }}
                </span>
                <span>级别 {{ severityText(item.rule.severity) }}</span>
                <span>窗口 {{ formatWindow(item.rule.windowSeconds) }}</span>
              </div>
            </div>
          </el-checkbox-group>
        </template>

        <el-empty
          v-else-if="blockedRecommendations.length === 0"
          description="暂无可用守护建议"
          :image-size="68"
        />

        <div v-if="blockedRecommendations.length > 0" class="blocked-collapse">
          <button type="button" class="blocked-toggle" @click="showBlocked = !showBlocked">
            <span>
              {{ showBlocked ? '收起' : '查看' }} {{ blockedRecommendations.length }} 项外部 Prometheus 扩展规则（当前环境未启用，不影响基础守护）
            </span>
          </button>
          <div v-if="showBlocked" class="blocked-list">
            <div v-for="item in blockedRecommendations" :key="item.key" class="recommendation-row row-disabled">
              <div class="recommendation-main">
                <span class="recommendation-title muted-title">{{ item.label }}</span>
                <div class="recommendation-tags">
                  <el-tag size="small" effect="plain" type="info">{{ item.category }}</el-tag>
                  <el-tag size="small" effect="plain" type="warning">需外部 Prometheus</el-tag>
                </div>
              </div>
              <div class="recommendation-desc muted-desc">{{ item.description }}</div>
              <div v-if="item.blockingReason" class="blocking-reason">{{ item.blockingReason }}</div>
            </div>
          </div>
        </div>
      </template>

      <!-- Tab 2: 进程与端口存活守护 -->
      <template v-else-if="activeMode === 'process_port'">
        <div class="guard-picker-toolbar">
          <el-radio-group v-model="guardTargetKind" size="small">
            <el-radio-button value="port">监听端口 ({{ availablePorts.length }})</el-radio-button>
            <el-radio-button value="process">运行进程 ({{ availableProcesses.length }})</el-radio-button>
          </el-radio-group>
          <el-input
            v-model="inventoryKeyword"
            size="small"
            clearable
            :placeholder="guardTargetKind === 'port' ? '搜索端口号或进程名...' : '搜索进程名或启动命令...'"
            class="picker-search"
          />
        </div>

        <template v-if="guardTargetKind === 'port'">
          <div class="custom-inline-box">
            <span class="custom-inline-label">快速填入自定义端口：</span>
            <el-select v-model="customPortForm.protocol" size="small" style="width: 86px">
              <el-option label="TCP" value="tcp" />
              <el-option label="UDP" value="udp" />
            </el-select>
            <el-input-number
              v-model="customPortForm.port"
              size="small"
              :min="1"
              :max="65535"
              placeholder="端口"
              controls-position="right"
              style="width: 126px"
            />
            <el-button size="small" type="primary" plain @click="createCustomPortRule" :loading="creating">
              直接添加端口守护
            </el-button>
          </div>

          <el-checkbox-group v-if="filteredPorts.length > 0" v-model="selectedPortKeys" class="candidate-grid">
            <div
              v-for="entry in filteredPorts"
              :key="entry.key"
              class="candidate-card"
              :class="{ 'is-guarded': entry.guarded }"
            >
              <el-checkbox :value="entry.key" :label="entry.key" :disabled="entry.guarded">
                <span class="candidate-mono">{{ entry.endpoint }}</span>
              </el-checkbox>
              <div class="candidate-meta">
                <span class="candidate-proc">{{ entry.processLabel }}</span>
                <el-tag v-if="entry.guarded" size="small" type="success" effect="plain">已守护</el-tag>
              </div>
            </div>
          </el-checkbox-group>
          <el-empty v-else description="当前未采集到匹配的监听端口，可使用上方自定义端口直接添加" :image-size="60" />
        </template>

        <template v-else>
          <div class="custom-inline-box">
            <span class="custom-inline-label">自定义进程匹配：</span>
            <el-input
              v-model="customProcessForm.name"
              size="small"
              placeholder="进程名，如 nginx / redis-server"
              style="width: 210px"
            />
            <el-input
              v-model="customProcessForm.cmdlineRegex"
              size="small"
              placeholder="可选：命令行特征，如 order-service.jar"
              style="width: 230px"
            />
            <el-button size="small" type="primary" plain @click="createCustomProcessRule" :loading="creating">
              直接添加进程守护
            </el-button>
          </div>

          <el-checkbox-group v-if="filteredProcesses.length > 0" v-model="selectedProcessKeys" class="candidate-list">
            <div
              v-for="entry in filteredProcesses"
              :key="entry.key"
              class="candidate-row"
              :class="{ 'is-guarded': entry.guarded }"
            >
              <div class="candidate-row-top">
                <el-checkbox :value="entry.key" :label="entry.key" :disabled="entry.guarded">
                  <span class="candidate-title">{{ entry.label }}</span>
                </el-checkbox>
                <div class="candidate-badges">
                  <span v-if="entry.row.pid" class="pid-chip">PID {{ entry.row.pid }}</span>
                  <el-tag v-if="entry.guarded" size="small" type="success" effect="plain">已守护</el-tag>
                </div>
              </div>
              <div v-if="entry.maskedCommand" class="candidate-cmd">{{ entry.maskedCommand }}</div>
            </div>
          </el-checkbox-group>
          <el-empty v-else description="当前未采集到匹配的运行进程，可使用上方自定义进程直接添加" :image-size="60" />
        </template>
      </template>

      <!-- Tab 3: HTTP 接口健康探测 -->
      <template v-else>
        <div class="http-probe-intro">
          由当前主机的 Agent 在本机发起定时 HTTP 请求（如 <code>http://127.0.0.1:8080/health</code>），无需向公网暴露业务端口即可验证服务假死或非 200 响应。
        </div>
        <el-form label-position="top" class="http-probe-form" @submit.prevent>
          <div class="http-form-grid">
            <el-form-item label="探测协议与方法">
              <div class="inline-pair">
                <el-select v-model="httpForm.scheme" style="width: 110px">
                  <el-option label="http://" value="http" />
                  <el-option label="https://" value="https" />
                </el-select>
                <el-select v-model="httpForm.method" style="width: 110px">
                  <el-option label="GET" value="GET" />
                  <el-option label="HEAD" value="HEAD" />
                  <el-option label="POST" value="POST" />
                </el-select>
              </div>
            </el-form-item>
            <el-form-item label="目标地址与端口" required>
              <div class="inline-pair">
                <el-input v-model="httpForm.address" placeholder="127.0.0.1" />
                <el-input-number
                  v-model="httpForm.port"
                  :min="1"
                  :max="65535"
                  controls-position="right"
                  style="width: 140px"
                />
              </div>
            </el-form-item>
            <el-form-item label="请求路径" required>
              <el-input v-model="httpForm.path" placeholder="/health 或 /actuator/health" />
            </el-form-item>
            <el-form-item label="期望状态码与超时（秒）">
              <div class="inline-pair">
                <el-input-number v-model="httpForm.expectedStatus" :min="100" :max="599" controls-position="right" />
                <el-input-number v-model="httpForm.timeoutSeconds" :min="1" :max="30" controls-position="right" />
              </div>
            </el-form-item>
            <el-form-item label="响应内容包含/正则（可选）">
              <el-input v-model="httpForm.bodyRegex" placeholder="例如 UP 或 ok（留空仅校验状态码）" />
            </el-form-item>
            <el-form-item label="告警级别与规则名称（可选）">
              <div class="inline-pair">
                <el-select v-model="httpForm.severity" style="width: 110px">
                  <el-option label="严重" value="critical" />
                  <el-option label="警告" value="warning" />
                </el-select>
                <el-input v-model="httpForm.name" placeholder="留空自动按探测地址生成" />
              </div>
            </el-form-item>
          </div>
          <div class="http-preview-bar">
            <span>探测预览：</span>
            <code>{{ httpForm.method }} {{ httpForm.scheme }}://{{ httpForm.address || '127.0.0.1' }}:{{ httpForm.port }}{{ normalizedHttpPath }}</code>
            <span>→ 期望 HTTP {{ httpForm.expectedStatus }}（超时 {{ httpForm.timeoutSeconds }}s）</span>
          </div>
        </el-form>
      </template>
    </div>

    <template #footer>
      <div class="wizard-footer">
        <el-button @click="handleVisibleChange(false)">关闭</el-button>
        <el-button
          v-if="activeMode === 'recommendations'"
          type="primary"
          :loading="creating"
          :disabled="selectedCreatableItems.length === 0"
          @click="createSelectedRules"
        >
          开启所选规则 ({{ selectedCreatableItems.length }})
        </el-button>
        <el-button
          v-else-if="activeMode === 'process_port'"
          type="primary"
          :loading="creating"
          :disabled="selectedGuardCandidateCount === 0"
          @click="createSelectedProcessPortRules"
        >
          创建存活守护 ({{ selectedGuardCandidateCount }})
        </el-button>
        <el-button
          v-else
          type="primary"
          :loading="creating"
          :disabled="!hostId || !httpForm.port"
          @click="createHttpProbeRule"
        >
          创建 HTTP 健康探测
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { HostMonitoringRecommendation } from '@/api/host'
import { getAgentInventory } from '@/api/agent'
import { createHostAlertRule, getHostAlertRules, type HostAlertRule } from '@/api/monitor-host'
import {
  buildHttpHealthAlertRulePayload,
  formatMetricLabel,
  type HttpHealthGuardForm
} from './hostMonitoringWorkbench'
import {
  buildProcessAlertRulePayload,
  buildProcessWatchID,
  escapeRegexLiteral,
  isGenericProcessName,
  maskSensitiveCommand,
  processDisplayName,
  ruleAppliesToHost,
  ruleMatchesProcessWatch,
  type ProcessAlertRow
} from './processAlertRuleQuickCreate'
import {
  buildPortAlertRulePayload,
  buildPortWatchID,
  normalizePortNumber,
  portDisplayName,
  portEndpointText,
  ruleMatchesPortWatch,
  type PortAlertRow
} from './portAlertRuleQuickCreate'

export type WizardTabMode = 'recommendations' | 'process_port' | 'http'

const props = defineProps<{
  visible: boolean
  hostId?: number
  hostName?: string
  hostIp?: string
  initialTab?: WizardTabMode
  initialGuardKind?: 'port' | 'process'
  recommendations: HostMonitoringRecommendation[]
  inventory?: {
    topProcesses?: ProcessAlertRow[]
    listeningPorts?: PortAlertRow[]
  } | null
  loading?: boolean
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'created', count: number): void
}>()

const activeMode = ref<WizardTabMode>('recommendations')
const guardTargetKind = ref<'port' | 'process'>('port')
const showBlocked = ref(false)
const inventoryKeyword = ref('')

const selectedKeys = ref<string[]>([])
const selectedPortKeys = ref<string[]>([])
const selectedProcessKeys = ref<string[]>([])
const customThresholds = reactive<Record<string, number>>({})

const creating = ref(false)
const existingRulesLoading = ref(false)
const existingRules = ref<HostAlertRule[]>([])
const createdKeys = ref(new Set<string>())

const localInventoryLoading = ref(false)
const fetchedInventory = ref<{ topProcesses: ProcessAlertRow[]; listeningPorts: PortAlertRow[] } | null>(null)

const customPortForm = reactive<{ protocol: string; port: number | undefined }>({
  protocol: 'tcp',
  port: undefined
})

const customProcessForm = reactive({
  name: '',
  cmdlineRegex: ''
})

const httpForm = reactive<HttpHealthGuardForm>({
  name: '',
  scheme: 'http',
  address: '127.0.0.1',
  port: 8080,
  path: '/health',
  method: 'GET',
  expectedStatus: 200,
  timeoutSeconds: 3,
  bodyRegex: '',
  severity: 'critical'
})

const normalizedHttpPath = computed(() => {
  const raw = String(httpForm.path || '/').trim()
  return raw.startsWith('/') ? raw : `/${raw}`
})

const hostContext = computed(() => ({
  id: props.hostId,
  name: props.hostName,
  ip: props.hostIp
}))

const effectiveInventory = computed(() => {
  const propProcs = props.inventory?.topProcesses || []
  const propPorts = props.inventory?.listeningPorts || []
  if (propProcs.length > 0 || propPorts.length > 0) {
    return { topProcesses: propProcs, listeningPorts: propPorts }
  }
  return fetchedInventory.value || { topProcesses: [], listeningPorts: [] }
})

const readyRecommendations = computed(() => props.recommendations.filter(item => item.readiness === 'ready'))
const blockedRecommendations = computed(() => props.recommendations.filter(item => item.readiness === 'blocked'))
const primaryRecommendations = computed(() => props.recommendations.filter(item => item.readiness !== 'blocked'))
const existingRecommendations = computed(() => primaryRecommendations.value.filter(item => isRuleExisting(item)))
const creatableRecommendations = computed(() => primaryRecommendations.value.filter(item => canCreate(item)))

const selectedCreatableItems = computed(() => {
  const keys = new Set(selectedKeys.value)
  return primaryRecommendations.value.filter(item => keys.has(item.key) && canCreate(item))
})

const availablePorts = computed(() => {
  const seen = new Set<string>()
  const list: Array<{
    key: string
    watchId: string
    endpoint: string
    processLabel: string
    guarded: boolean
    row: PortAlertRow
  }> = []

  for (const row of effectiveInventory.value.listeningPorts || []) {
    const portNum = normalizePortNumber(row.port)
    if (!portNum) continue
    const watchId = buildPortWatchID(hostContext.value, row, { addressMode: 'any' })
    if (seen.has(watchId)) continue
    seen.add(watchId)
    const guarded = existingRules.value.some(rule => ruleMatchesPortWatch(rule, props.hostId, watchId))
    list.push({
      key: watchId,
      watchId,
      endpoint: portEndpointText(row, 'any'),
      processLabel: portDisplayName(row),
      guarded,
      row
    })
  }
  return list
})

const filteredPorts = computed(() => {
  const q = inventoryKeyword.value.trim().toLowerCase()
  if (!q) return availablePorts.value
  return availablePorts.value.filter(item =>
    `${item.endpoint} ${item.processLabel}`.toLowerCase().includes(q)
  )
})

const availableProcesses = computed(() => {
  const seen = new Set<string>()
  const list: Array<{
    key: string
    watchId: string
    label: string
    maskedCommand: string
    commandRegex?: string
    guarded: boolean
    row: ProcessAlertRow
  }> = []

  for (const row of effectiveInventory.value.topProcesses || []) {
    const label = processDisplayName(row)
    if (!label || label === '未知进程') continue
    const commandRegex = isGenericProcessName(row.name) && row.displayName
      ? escapeRegexLiteral(row.displayName)
      : undefined
    const watchId = buildProcessWatchID(hostContext.value, row, commandRegex)
    if (seen.has(watchId)) continue
    seen.add(watchId)
    const guarded = existingRules.value.some(rule =>
      ruleMatchesProcessWatch(rule, props.hostId, 'process_missing', watchId)
    )
    list.push({
      key: watchId,
      watchId,
      label,
      maskedCommand: maskSensitiveCommand(row.command || ''),
      commandRegex,
      guarded,
      row
    })
  }
  return list
})

const filteredProcesses = computed(() => {
  const q = inventoryKeyword.value.trim().toLowerCase()
  if (!q) return availableProcesses.value
  return availableProcesses.value.filter(item =>
    `${item.label} ${item.maskedCommand}`.toLowerCase().includes(q)
  )
})

const selectedGuardCandidateCount = computed(() =>
  guardTargetKind.value === 'port' ? selectedPortKeys.value.length : selectedProcessKeys.value.length
)

const wizardTabs = computed(() => [
  { key: 'recommendations' as const, label: '资源与指标守护', count: creatableRecommendations.value.length },
  {
    key: 'process_port' as const,
    label: '进程与端口存活',
    count: availablePorts.value.length + availableProcesses.value.length
  },
  { key: 'http' as const, label: 'HTTP 健康探测', count: 0 }
])

const syncCustomThresholds = () => {
  for (const item of props.recommendations) {
    if (item.rule && typeof item.rule.threshold === 'number' && customThresholds[item.key] === undefined) {
      customThresholds[item.key] = item.rule.threshold
    }
  }
}

const ensureLocalInventory = async () => {
  const id = Number(props.hostId || 0)
  if (!id) return
  if ((props.inventory?.topProcesses?.length || 0) > 0 || (props.inventory?.listeningPorts?.length || 0) > 0) {
    return
  }
  if (fetchedInventory.value || localInventoryLoading.value) return
  localInventoryLoading.value = true
  try {
    const data: any = await getAgentInventory(id)
    fetchedInventory.value = {
      topProcesses: data?.topProcesses || [],
      listeningPorts: data?.listeningPorts || []
    }
  } catch {
    fetchedInventory.value = { topProcesses: [], listeningPorts: [] }
  } finally {
    localInventoryLoading.value = false
  }
}

const switchMode = async (mode: WizardTabMode) => {
  activeMode.value = mode
  if (mode === 'process_port') {
    await ensureLocalInventory()
  }
}

watch(
  () => props.visible,
  async visible => {
    if (!visible) return
    activeMode.value = props.initialTab || 'recommendations'
    if (props.initialGuardKind) {
      guardTargetKind.value = props.initialGuardKind
    }
    showBlocked.value = false
    syncCustomThresholds()
    await refreshExistingRules()
    if (activeMode.value === 'process_port') {
      await ensureLocalInventory()
    }
    selectDefaultItems()
  }
)

watch(
  () => props.recommendations,
  () => {
    syncCustomThresholds()
    if (props.visible) {
      selectDefaultItems()
    }
  },
  { deep: true }
)

const handleVisibleChange = (value: boolean) => {
  emit('update:visible', value)
}

const handleClosed = () => {
  selectedKeys.value = []
  selectedPortKeys.value = []
  selectedProcessKeys.value = []
  inventoryKeyword.value = ''
  fetchedInventory.value = null
}

const refreshExistingRules = async () => {
  existingRulesLoading.value = true
  try {
    existingRules.value = await getHostAlertRules()
  } catch (error: any) {
    existingRules.value = []
    ElMessage.warning(error.message || '获取现有告警规则失败')
  } finally {
    existingRulesLoading.value = false
  }
}

const selectDefaultItems = () => {
  selectedKeys.value = creatableRecommendations.value.map(item => item.key)
}

const toggleSelectAllRecommendations = () => {
  if (selectedKeys.value.length === creatableRecommendations.value.length) {
    selectedKeys.value = []
  } else {
    selectDefaultItems()
  }
}

const canCreate = (item: HostMonitoringRecommendation) => {
  return item.readiness === 'ready' && !!item.rule && !isCreated(item) && !isRuleExisting(item)
}

const isCreated = (item: HostMonitoringRecommendation) => {
  return createdKeys.value.has(item.key)
}

const coreSingleMetrics = new Set(['cpu_usage', 'memory_usage', 'disk_usage', 'agent_report_stale'])

const isRuleExisting = (item: HostMonitoringRecommendation) => {
  const rule = item.rule
  if (!rule) return false
  const name = String(rule.name || '')
  const metric = String(rule.metric || '')
  return existingRules.value.some(existing => {
    if (!ruleAppliesToHost(existing, props.hostId)) return false
    if (coreSingleMetrics.has(metric) && existing.metric === metric) {
      return true
    }
    return existing.name === name && existing.metric === metric
  })
}

const createSelectedRules = async () => {
  const items = selectedCreatableItems.value
  if (items.length === 0) return
  creating.value = true
  let created = 0
  try {
    for (const item of items) {
      const payload = { ...(item.rule as HostAlertRule) }
      const custom = customThresholds[item.key]
      if (typeof custom === 'number' && Number.isFinite(custom) && custom > 0) {
        payload.threshold = custom
        if (payload.metric === 'agent_report_stale') {
          payload.recoverThreshold = custom
        } else if (typeof payload.recoverThreshold === 'number') {
          payload.recoverThreshold = Math.max(1, Math.min(custom - 5, payload.recoverThreshold))
        }
      }
      await createHostAlertRule(payload)
      created += 1
      const next = new Set(createdKeys.value)
      next.add(item.key)
      createdKeys.value = next
    }
    ElMessage.success(`已开启 ${created} 条监控守护规则`)
    selectedKeys.value = selectedKeys.value.filter(key => !createdKeys.value.has(key))
    emit('created', created)
    await refreshExistingRules()
    selectDefaultItems()
  } finally {
    creating.value = false
  }
}

const createSelectedProcessPortRules = async () => {
  if (!props.hostId) return
  creating.value = true
  let created = 0
  try {
    if (guardTargetKind.value === 'port') {
      const keySet = new Set(selectedPortKeys.value)
      const targets = availablePorts.value.filter(item => keySet.has(item.key) && !item.guarded)
      for (const target of targets) {
        const payload = buildPortAlertRulePayload(hostContext.value, target.row, { addressMode: 'any' })
        await createHostAlertRule(payload)
        created += 1
      }
      selectedPortKeys.value = []
    } else {
      const keySet = new Set(selectedProcessKeys.value)
      const targets = availableProcesses.value.filter(item => keySet.has(item.key) && !item.guarded)
      for (const target of targets) {
        const payload = buildProcessAlertRulePayload(
          hostContext.value,
          target.row,
          'process_missing',
          target.commandRegex ? { commandRegex: target.commandRegex } : undefined
        )
        await createHostAlertRule(payload)
        created += 1
      }
      selectedProcessKeys.value = []
    }
    if (created > 0) {
      ElMessage.success(`已创建 ${created} 条存活守护规则`)
      emit('created', created)
      await refreshExistingRules()
    }
  } catch (error: any) {
    ElMessage.error(error?.message || '创建存活守护规则失败')
  } finally {
    creating.value = false
  }
}

const createCustomPortRule = async () => {
  const port = normalizePortNumber(customPortForm.port)
  if (!props.hostId || !port) {
    ElMessage.warning('请输入 1-65535 之间的有效端口号')
    return
  }
  creating.value = true
  try {
    const payload = buildPortAlertRulePayload(
      hostContext.value,
      { protocol: customPortForm.protocol, port },
      { addressMode: 'any' }
    )
    await createHostAlertRule(payload)
    customPortForm.port = undefined
    ElMessage.success(`已添加端口 ${customPortForm.protocol.toUpperCase()} *:${port} 监听守护`)
    emit('created', 1)
    await refreshExistingRules()
  } catch (error: any) {
    ElMessage.error(error?.message || '添加端口守护失败')
  } finally {
    creating.value = false
  }
}

const createCustomProcessRule = async () => {
  const name = customProcessForm.name.trim()
  const cmdRegex = customProcessForm.cmdlineRegex.trim()
  if (!props.hostId || (!name && !cmdRegex)) {
    ElMessage.warning('请填写进程名称或命令行特征')
    return
  }
  creating.value = true
  try {
    const payload = buildProcessAlertRulePayload(
      hostContext.value,
      { name: name || 'process', displayName: name || cmdRegex },
      'process_missing',
      cmdRegex ? { commandRegex: cmdRegex } : undefined
    )
    await createHostAlertRule(payload)
    customProcessForm.name = ''
    customProcessForm.cmdlineRegex = ''
    ElMessage.success('已添加进程存活守护')
    emit('created', 1)
    await refreshExistingRules()
  } catch (error: any) {
    ElMessage.error(error?.message || '添加进程守护失败')
  } finally {
    creating.value = false
  }
}

const createHttpProbeRule = async () => {
  if (!props.hostId) return
  creating.value = true
  try {
    const payload = buildHttpHealthAlertRulePayload(hostContext.value, httpForm)
    await createHostAlertRule(payload)
    ElMessage.success('已创建本机 HTTP 健康探测规则')
    httpForm.name = ''
    emit('created', 1)
    await refreshExistingRules()
  } catch (error: any) {
    ElMessage.error(error?.message || '创建 HTTP 健康探测失败')
  } finally {
    creating.value = false
  }
}

const thresholdUnit = (metric: string) => {
  if (metric === 'agent_report_stale') return '秒'
  if (metric.includes('usage') || metric.includes('pressure')) return '%'
  return ''
}

const readinessText = (item: HostMonitoringRecommendation) => {
  if (isCreated(item)) return '已开启'
  if (isRuleExisting(item)) return '已守护'
  if (item.readiness === 'ready') return '可开启'
  if (item.readiness === 'blocked') return '需前置条件'
  return item.readiness || '未知'
}

const readinessTagType = (item: HostMonitoringRecommendation) => {
  if (isCreated(item) || isRuleExisting(item)) return 'success'
  if (item.readiness === 'ready') return 'primary'
  if (item.readiness === 'blocked') return 'warning'
  return 'info'
}

const severityText = (value?: any) => {
  if (value === 'critical') return '严重'
  if (value === 'warning') return '警告'
  return value || '-'
}

const formatWindow = (seconds?: any) => {
  const value = Number(seconds || 0)
  if (!value) return '-'
  if (value % 60 === 0) return `${value / 60}分钟`
  return `${value}秒`
}
</script>

<style scoped>
.wizard-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding-right: 32px;
}

.wizard-title {
  font-size: 16px;
  font-weight: 700;
  color: #0f172a;
}

.wizard-subtitle {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 3px;
  font-size: 12px;
  color: #64748b;
}

.subtitle-ip {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: #475569;
}

.wizard-tabs {
  display: flex;
  gap: 6px;
  padding-bottom: 12px;
  margin-bottom: 14px;
  border-bottom: 1px solid #e2e8f0;
}

.wizard-tabs button {
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 14px;
  border: 1px solid #e2e8f0;
  border-radius: 7px;
  background: #f8fafc;
  color: #475569;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.wizard-tabs button:hover {
  border-color: #cbd5e1;
  color: #0f172a;
}

.wizard-tabs button.active {
  border-color: #0f172a;
  background: #0f172a;
  color: #ffffff;
}

.mode-count {
  padding: 1px 6px;
  border-radius: 999px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  background: rgba(15, 23, 42, 0.08);
  color: inherit;
}

.wizard-tabs button.active .mode-count {
  background: rgba(255, 255, 255, 0.2);
}

.wizard-body {
  min-height: 290px;
  max-height: 62vh;
  overflow-y: auto;
  padding-right: 2px;
}

.section-lead {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  font-size: 12.5px;
  color: #475569;
}

.recommendation-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.recommendation-row {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 12px 14px;
  background: #fff;
}

.recommendation-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.recommendation-title {
  font-weight: 700;
  color: #0f172a;
}

.muted-title {
  color: #64748b;
}

.recommendation-tags {
  display: flex;
  gap: 6px;
  flex: 0 0 auto;
}

.recommendation-desc {
  margin: 5px 0 0 24px;
  font-size: 12.5px;
  color: #475569;
  line-height: 1.5;
}

.muted-desc {
  margin-left: 0;
  color: #64748b;
}

.rule-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 9px 0 0 24px;
}

.rule-meta > span {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 8px;
  border-radius: 6px;
  background: #f1f5f9;
  color: #334155;
  font-size: 12px;
}

.threshold-editor :deep(.el-input-number--small) {
  width: 92px;
}

.blocked-collapse {
  margin-top: 14px;
  border-top: 1px dashed #e2e8f0;
  padding-top: 10px;
}

.blocked-toggle {
  appearance: none;
  border: 0;
  background: none;
  padding: 4px 0;
  color: #64748b;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.blocked-toggle:hover {
  color: #1d4ed8;
}

.blocked-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 8px;
}

.blocking-reason {
  margin-top: 6px;
  color: #b45309;
  font-size: 12px;
}

.row-disabled {
  background: #f8fafc;
}

.row-created {
  border-color: #bbf7d0;
  background: #f0fdf4;
}

.guard-picker-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.picker-search {
  width: 260px;
}

.custom-inline-box {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 12px;
  margin-bottom: 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}

.custom-inline-label {
  font-size: 12.5px;
  font-weight: 600;
  color: #334155;
}

.candidate-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.candidate-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}

.candidate-card.is-guarded,
.candidate-row.is-guarded {
  border-color: #bbf7d0;
  background: #f0fdf4;
}

.candidate-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 700;
  color: #0f172a;
}

.candidate-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.candidate-proc {
  font-size: 12px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 140px;
}

.candidate-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.candidate-row {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #fff;
}

.candidate-row-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.candidate-title {
  font-weight: 700;
  color: #0f172a;
}

.candidate-badges {
  display: flex;
  align-items: center;
  gap: 6px;
}

.pid-chip {
  padding: 2px 6px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.candidate-cmd {
  margin: 5px 0 0 24px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #64748b;
  word-break: break-all;
}

.http-probe-intro {
  padding: 10px 12px;
  margin-bottom: 14px;
  border: 1px solid #dbeafe;
  border-radius: 8px;
  background: #eff6ff;
  color: #1e3a8a;
  font-size: 12.5px;
  line-height: 1.55;
}

.http-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px 16px;
}

.inline-pair {
  display: flex;
  gap: 8px;
  width: 100%;
}

.http-preview-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
  font-size: 12.5px;
  color: #475569;
}

.http-preview-bar code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 600;
  color: #0f172a;
}

.wizard-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

@media (max-width: 768px) {
  .wizard-tabs {
    flex-wrap: wrap;
  }

  .candidate-grid,
  .http-form-grid {
    grid-template-columns: 1fr;
  }

  .picker-search {
    width: 100%;
  }

  .recommendation-main {
    align-items: flex-start;
    flex-direction: column;
  }

  .recommendation-desc,
  .rule-meta,
  .candidate-cmd {
    margin-left: 0;
  }
}
</style>
