<template>
  <div v-loading="loading" class="monitoring-workbench">
    <template v-if="capability || effectiveHostId">
      <!-- 区块 1：接入链路与通道体检 -->
      <section class="channel-strip" :class="`strip-${bannerTone}`">
        <div class="strip-top">
          <div class="strip-headline">
            <span class="signal-indicator" :class="`signal-${bannerTone}`"></span>
            <div>
              <div class="headline-row">
                <h3 class="headline-title">{{ headlineText }}</h3>
                <el-tag :type="bannerTagType" size="small" effect="plain">{{ statusBadgeText }}</el-tag>
              </div>
              <p class="headline-sub">{{ subHeadlineText }}</p>
            </div>
          </div>

          <div class="strip-actions">
            <el-button size="small" :loading="testingConnection" @click="runConnectionCheck">
              <el-icon><Connection /></el-icon>
              测试远程连接
            </el-button>
            <el-button
              v-if="canCollect"
              size="small"
              :loading="collecting || localCollecting"
              @click="triggerCollect"
            >
              <el-icon><Refresh /></el-icon>
              同步采集
            </el-button>
            <el-button
              v-if="!compact"
              size="small"
              @click="handleRunInspection"
            >
              <el-icon><DocumentChecked /></el-icon>
              单机巡检
            </el-button>
            <el-button
              v-if="canEdit"
              type="primary"
              size="small"
              @click="emit('open-wizard', 'recommendations')"
            >
              配置守护规则
            </el-button>
          </div>
        </div>

        <!-- 拓扑路径与预检证据条 -->
        <div class="topology-bar">
          <div class="topo-chain" aria-label="采集链路拓扑">
            <span class="topo-node">
              <strong>{{ hostEndpointLabel }}</strong>
              <em class="topo-role">{{ osLabel }}</em>
            </span>
            <span class="topo-arrow">→</span>
            <button
              v-if="gatewayInfo"
              type="button"
              class="topo-node topo-gateway-btn"
              :class="{ offline: !gatewayInfo.online || !gatewayInfo.enabled }"
              @click="openSiteGateways"
            >
              <strong>站点网关 {{ gatewayInfo.name }}</strong>
              <em class="topo-role">
                {{ !gatewayInfo.enabled ? '已停用' : gatewayInfo.online ? '在线' : '离线' }}
                <template v-if="gatewayInfo.isSelfHost"> · 本机自采集</template>
              </em>
            </button>
            <span v-else class="topo-node">
              <strong>{{ collectionChannelLabel }}</strong>
              <em class="topo-role">{{ agentVersionLabel }}</em>
            </span>
            <span class="topo-arrow">→</span>
            <span class="topo-node">
              <strong>{{ pipelineLabel }}</strong>
              <em class="topo-role">最近上报 {{ lastReportDisplay }}</em>
            </span>
          </div>

          <div class="channel-chips">
            <span v-if="!gatewayInfo?.isSelfHost && agentVersionRaw" class="meta-chip">
              Agent {{ shortVersion(agentVersionRaw) }}
              <el-button
                v-if="capability?.upgradeAvailable && canEdit"
                link
                type="primary"
                size="small"
                :loading="upgradingAgent"
                @click="triggerSafeUpgrade"
              >
                升级至 {{ shortVersion(capability.latestAgentVersion) }}
              </el-button>
            </span>

            <span
              v-if="maintenanceCheckDisplay"
              class="check-chip"
              :class="`chip-${maintenanceCheckDisplay.status}`"
              :title="maintenanceCheckDisplay.message || ''"
            >
              维护通道：{{ maintenanceCheckDisplay.status === 'passed' ? '连通正常' : '异常' }}
              <template v-if="maintenanceCheckDisplay.time"> · {{ maintenanceCheckDisplay.time }}</template>
            </span>

            <span
              v-if="desktopCheckDisplay"
              class="check-chip"
              :class="`chip-${desktopCheckDisplay.status}`"
              :title="desktopCheckDisplay.message || ''"
            >
              远程桌面：{{ desktopCheckDisplay.status === 'passed' ? '预检通过' : '预检失败' }}
              <template v-if="desktopCheckDisplay.time"> · {{ desktopCheckDisplay.time }}</template>
            </span>

            <span
              v-if="directConnectionResult"
              class="check-chip"
              :class="`chip-${directConnectionResult.status}`"
              :title="directConnectionResult.message"
            >
              {{ directConnectionResult.label }}：{{ directConnectionResult.message }}
            </span>
          </div>
        </div>

        <div v-if="connectionErrorDetail" class="connection-error-box">
          <span>连通性诊断详情：{{ connectionErrorDetail }}</span>
        </div>
      </section>

      <!-- 主工作区：左「告警与存活守护」，右「本机应用日志采集」 -->
      <div class="workbench-main-grid">
        <!-- 区块 2：本机告警与存活守护 -->
        <section class="panel-box guard-panel">
          <header class="panel-box-header">
            <div>
              <h4>本机告警与存活守护</h4>
              <p>
                生效规则 <strong>{{ enabledHostRules.length }}</strong> / {{ hostRules.length }} 条
                <template v-if="firingIncidents.length > 0">
                  · <span class="danger-count">正在告警 {{ firingIncidents.length }} 条</span>
                </template>
              </p>
            </div>
            <div class="header-links">
              <el-button text type="primary" size="small" @click="goToAlertRulesCenter">
                告警规则中心
              </el-button>
            </div>
          </header>

          <!-- 正在触发的活跃告警 -->
          <div v-if="firingIncidents.length > 0" class="firing-list">
            <div v-for="incident in firingIncidents" :key="incident.id" class="firing-item">
              <div class="firing-main">
                <el-tag
                  :type="incident.severity === 'critical' ? 'danger' : 'warning'"
                  size="small"
                  effect="dark"
                >
                  {{ incident.severity === 'critical' ? '严重告警' : '警告' }}
                </el-tag>
                <span class="firing-summary">
                  {{ incident.summary || `${formatMetricLabel(incident.metric)} 当前值 ${incident.currentValue ?? '-'} (阈值 ${incident.thresholdValue ?? '-'})` }}
                </span>
              </div>
              <div class="firing-side">
                <span class="firing-time">{{ formatShortTime(incident.startsAt || incident.firstTriggeredAt) }}</span>
                <el-tag v-if="incident.acknowledgedAt" size="small" type="info" effect="plain">
                  已确认
                </el-tag>
                <el-button
                  v-else
                  size="small"
                  type="danger"
                  plain
                  :loading="ackingIncidentId === incident.id"
                  @click="ackIncident(incident)"
                >
                  确认告警
                </el-button>
              </div>
            </div>
          </div>

          <!-- 基础四件套覆盖度速览 + 一键补齐 -->
          <div class="core-coverage-bar">
            <div class="coverage-capsules">
              <span
                v-for="item in coreCoverage"
                :key="item.spec.key"
                class="coverage-pill"
                :class="{ covered: item.covered }"
                :title="item.spec.description"
              >
                <span class="pill-dot"></span>
                <span>{{ item.spec.shortLabel }}</span>
                <strong v-if="item.enabledRule">
                  {{ item.enabledRule.threshold }}{{ item.spec.unit }}
                </strong>
                <em v-else>未开</em>
              </span>
            </div>
            <el-button
              v-if="uncoveredCoreCount > 0 && canEdit"
              size="small"
              type="primary"
              plain
              :loading="enablingCorePack"
              @click="enableMissingCoreGuards"
            >
              一键补齐基础守护 ({{ uncoveredCoreCount }})
            </el-button>
          </div>

          <!-- 规则分类筛选（规则较多时显示） -->
          <div v-if="hostRules.length > 4" class="rule-filter-pills">
            <button
              v-for="filter in ruleFilterOptions"
              :key="filter.key"
              type="button"
              :class="{ active: activeRuleFilter === filter.key }"
              @click="activeRuleFilter = filter.key"
            >
              {{ filter.label }} ({{ filter.count }})
            </button>
          </div>

          <!-- 本机生效规则清单 -->
          <div v-loading="guardsLoading" class="host-rule-list">
            <template v-if="filteredHostRules.length > 0">
              <div
                v-for="rule in filteredHostRules"
                :key="rule.id || rule.name"
                class="rule-item"
                :class="{ disabled: !rule.enabled }"
              >
                <div class="rule-item-main">
                  <div class="rule-title-line">
                    <span class="rule-cat-badge" :class="`cat-${categorizeHostRule(rule)}`">
                      {{ hostRuleCategoryLabel(rule) }}
                    </span>
                    <span class="rule-name">{{ rule.name }}</span>
                    <el-tag
                      :type="rule.severity === 'critical' ? 'danger' : 'warning'"
                      size="small"
                      effect="plain"
                    >
                      {{ rule.severity === 'critical' ? '严重' : '警告' }}
                    </el-tag>
                    <span class="rule-scope-chip" :class="{ dedicated: isDedicated(rule) }">
                      {{ ruleScopeText(rule, effectiveHostId) }}
                    </span>
                  </div>
                  <div class="rule-condition">{{ formatRuleConditionText(rule) }}</div>
                </div>

                <div class="rule-item-actions">
                  <template v-if="isDedicated(rule) && canEdit && rule.id">
                    <el-button
                      v-if="supportsQuickThreshold(rule)"
                      link
                      type="primary"
                      size="small"
                      @click="openThresholdEditor(rule)"
                    >
                      调阈值
                    </el-button>
                    <el-switch
                      :model-value="rule.enabled"
                      size="small"
                      :loading="togglingRuleId === rule.id"
                      @change="(val: any) => toggleRuleEnabled(rule, Boolean(val))"
                    />
                    <el-button
                      link
                      type="danger"
                      size="small"
                      @click="confirmDeleteRule(rule)"
                    >
                      删除
                    </el-button>
                  </template>
                  <template v-else>
                    <el-tag :type="rule.enabled ? 'success' : 'info'" size="small" effect="plain">
                      {{ rule.enabled ? '启用中' : '已停用' }}
                    </el-tag>
                  </template>
                </div>
              </div>
            </template>

            <div v-else class="empty-guard-box">
              <p>当前主机尚未配置专属监控告警或进程端口存活守护。</p>
              <div v-if="canEdit" class="empty-guard-actions">
                <el-button size="small" type="primary" :loading="enablingCorePack" @click="enableMissingCoreGuards">
                  一键开启 CPU / 内存 / 磁盘 / 离线守护
                </el-button>
              </div>
            </div>
          </div>

          <!-- 底部快捷添加存活守护入口 -->
          <footer v-if="canEdit" class="quick-guard-bar">
            <span class="quick-guard-label">新增存活探测：</span>
            <el-button size="small" plain @click="emit('open-wizard', 'process_port', 'port')">
              + 端口监听守护
            </el-button>
            <el-button size="small" plain @click="emit('open-wizard', 'process_port', 'process')">
              + 进程存活守护
            </el-button>
            <el-button size="small" plain @click="emit('open-wizard', 'http')">
              + HTTP 健康探测
            </el-button>
          </footer>
        </section>

        <!-- 区块 3：本机应用日志采集 -->
        <section class="panel-box log-panel">
          <header class="panel-box-header">
            <div>
              <h4>本机应用日志采集</h4>
              <p>
                已接入 <strong>{{ hostLogSources.length }}</strong> 个日志源
                <template v-if="firingLogAlertCount > 0">
                  · <span class="danger-count">日志告警 {{ firingLogAlertCount }}</span>
                </template>
              </p>
            </div>
            <div class="header-links">
              <el-button v-if="canEdit && effectiveHostId" size="small" type="primary" plain @click="openNewLogSource">
                + 新增日志源
              </el-button>
              <el-button text type="primary" size="small" @click="goToLogMonitorCenter">
                日志中心
              </el-button>
            </div>
          </header>

          <div v-loading="guardsLoading" class="log-source-list">
            <template v-if="hostLogSources.length > 0">
              <div v-for="item in hostLogSources" :key="item.source.id" class="log-source-card">
                <div class="log-card-top">
                  <div class="log-title-wrap">
                    <button type="button" class="log-name-link" @click="openLogReader(item.source.id)">
                      {{ item.source.name || item.source.application }}
                    </button>
                    <span class="log-app-code">{{ item.source.application }}</span>
                  </div>
                  <div class="log-badges">
                    <el-tag v-if="item.firingCount > 0" type="danger" size="small" effect="dark">
                      告警 {{ item.firingCount }}
                    </el-tag>
                    <el-tag :type="logHealthTone(item)" size="small" effect="plain">
                      {{ logHealthText(item) }}
                    </el-tag>
                  </div>
                </div>

                <div class="log-path-line">
                  {{ item.source.directory }}/{{ (item.source.files || []).join(', ') }}
                </div>

                <div class="log-card-bottom">
                  <div class="log-stats">
                    <span>已上传 {{ formatNumber(item.source.uploadedLines || 0) }} 行</span>
                    <span>规则 {{ item.ruleCount || 0 }} 条</span>
                    <span v-if="item.source.lastHeartbeatAt">
                      心跳 {{ formatShortTime(item.source.lastHeartbeatAt) }}
                    </span>
                  </div>
                  <div class="log-actions">
                    <el-button link type="primary" size="small" @click="openLogReader(item.source.id)">
                      检索日志
                    </el-button>
                    <el-button
                      v-if="item.canEdit && canEdit"
                      link
                      type="primary"
                      size="small"
                      @click="editExistingLogSource(item)"
                    >
                      编辑
                    </el-button>
                    <el-button
                      v-if="item.canEdit && canEdit"
                      link
                      :type="item.source.enabled ? 'warning' : 'success'"
                      size="small"
                      :loading="togglingLogId === item.source.id"
                      @click="toggleLogSource(item)"
                    >
                      {{ item.source.enabled ? '暂停' : '启动' }}
                    </el-button>
                  </div>
                </div>
              </div>
            </template>

            <div v-else class="empty-log-box">
              <div class="empty-log-title">尚未绑定本机应用日志采集</div>
              <p class="empty-log-desc">
                通过本机 Agent 持续采集 Java / Nginx 等业务日志文件，支持在线实时检索、上下文追踪与 ERROR 激增告警。
              </p>
              <div class="empty-log-actions">
                <el-button v-if="canEdit && effectiveHostId" size="small" type="primary" plain @click="openNewLogSource">
                  + 新增本机日志源
                </el-button>
                <el-button size="small" text type="primary" @click="goToLogMonitorCenter">
                  前往日志监控中心
                </el-button>
              </div>
            </div>
          </div>
        </section>
      </div>

      <!-- 区块 4：底层采集能力清单（无真异常时默认折叠，保持清爽） -->
      <section v-if="capability && capability.items?.length" class="matrix-panel">
        <button type="button" class="matrix-toggle" @click="matrixExpanded = !matrixExpanded">
          <div class="matrix-toggle-left">
            <span class="matrix-chevron" :class="{ open: matrixExpanded }">▸</span>
            <span class="matrix-heading">底层采集能力清单</span>
            <span class="matrix-pill pill-ok">{{ readyItemCount }} 项就绪</span>
            <span v-if="optionalItemCount > 0" class="matrix-pill pill-opt">
              {{ optionalItemCount }} 项按需可选
            </span>
            <span v-if="actionableIssueCount > 0" class="matrix-pill pill-warn">
              {{ actionableIssueCount }} 项需关注
            </span>
          </div>
          <span class="matrix-toggle-hint">{{ matrixExpanded ? '收起明细' : '展开明细' }}</span>
        </button>

        <div v-if="matrixExpanded" class="capability-grid">
          <div v-for="group in groupedItems" :key="group.key" class="capability-group">
            <div class="group-title">{{ group.title }}</div>
            <div class="capability-items">
              <div v-for="item in group.items" :key="item.key" class="capability-row">
                <div class="row-left">
                  <span class="status-dot" :class="dotClass(item)"></span>
                  <div class="row-text">
                    <div class="row-title">{{ item.title }}</div>
                    <div class="row-message">{{ item.message }}</div>
                    <div v-if="item.action && isActionableCapabilityItem(item)" class="row-action">
                      {{ item.action }}
                    </div>
                  </div>
                </div>
                <el-tag :type="itemTagType(item)" size="small" effect="plain">{{ itemStatusLabel(item) }}</el-tag>
              </div>
            </div>
          </div>
        </div>
      </section>
    </template>

    <el-empty v-else description="暂无监控与守护数据" :image-size="72" />

    <!-- 快捷调阈值对话框 -->
    <el-dialog
      v-model="thresholdDialogVisible"
      title="调整告警触发阈值"
      width="min(400px, 94vw)"
      append-to-body
    >
      <div v-if="editingRule" class="threshold-dialog-body">
        <div class="threshold-rule-name">{{ editingRule.name }}</div>
        <div class="threshold-input-row">
          <span>触发阈值</span>
          <el-input-number
            v-model="editingThresholdValue"
            :min="1"
            :max="editingRule.metric === 'agent_report_stale' ? 7200 : 100"
            :step="editingRule.metric === 'agent_report_stale' ? 30 : 5"
          />
          <span>{{ editingRule.metric === 'agent_report_stale' ? '秒' : '%' }}</span>
        </div>
      </div>
      <template #footer>
        <el-button @click="thresholdDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="savingThreshold" @click="saveThresholdEdit">保存</el-button>
      </template>
    </el-dialog>

    <!-- 内联新增 / 编辑本机应用日志源抽屉 -->
    <ApplicationLogSourceEditor
      ref="logSourceEditorRef"
      :hosts="editorHostOptions"
      @saved="refreshGuards"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Connection, DocumentChecked, Refresh } from '@element-plus/icons-vue'
import {
  collectHostInfo,
  testHostConnection,
  type HostMonitoringCapability,
  type HostMonitoringCapabilityItem
} from '@/api/host'
import {
  preflightSiteGatewayDesktop,
  preflightSiteGatewayHost,
  safeUpgradeAgents
} from '@/api/agent'
import {
  acknowledgeHostAlertIncident,
  createHostAlertRule,
  deleteHostAlertRule,
  getHostAlertIncidents,
  getHostAlertRules,
  updateHostAlertRule,
  type HostAlertIncident,
  type HostAlertRule
} from '@/api/monitor-host'
import {
  listApplicationLogSources,
  setApplicationLogSourceState,
  type ApplicationLogItem
} from '@/api/applicationLogs'
import ApplicationLogSourceEditor from '@/plugins/monitor/components/ApplicationLogSourceEditor.vue'
import {
  buildMissingCoreGuardPayloads,
  categorizeHostRule,
  countActionableCapabilityIssues,
  evaluateCoreGuardCoverage,
  filterRulesForHost,
  formatMetricLabel,
  formatRuleConditionText,
  hostRuleCategoryLabel,
  isActionableCapabilityItem,
  isHostDedicatedRule,
  ruleScopeText
} from './hostMonitoringWorkbench'
import type { WizardTabMode } from './HostMonitoringEnablementWizard.vue'

const props = withDefaults(
  defineProps<{
    capability?: HostMonitoringCapability | null
    loading?: boolean
    host?: any | null
    compact?: boolean
    canCollect?: boolean
    canEdit?: boolean
    collecting?: boolean
  }>(),
  {
    capability: null,
    loading: false,
    host: null,
    compact: false,
    canCollect: true,
    canEdit: true,
    collecting: false
  }
)

const emit = defineEmits<{
  (event: 'open-wizard', tab?: WizardTabMode, guardKind?: 'port' | 'process'): void
  (event: 'collect'): void
  (event: 'run-inspection'): void
  (event: 'refresh'): void
  (event: 'guard-summary-change', summary: {
    firingIncidentCount: number
    activeRuleCount: number
    logSourceCount: number
  }): void
}>()

const router = useRouter()

const effectiveHostId = computed(() => Number(props.host?.id || props.capability?.hostId || 0))

const guardsLoading = ref(false)
const hostRules = ref<HostAlertRule[]>([])
const firingIncidents = ref<HostAlertIncident[]>([])
const hostLogSources = ref<ApplicationLogItem[]>([])

const activeRuleFilter = ref<'all' | 'resource' | 'service' | 'http_jvm'>('all')
const matrixExpanded = ref(false)

const testingConnection = ref(false)
const localCollecting = ref(false)
const upgradingAgent = ref(false)
const enablingCorePack = ref(false)
const ackingIncidentId = ref<number | null>(null)
const togglingRuleId = ref<number | null>(null)
const togglingLogId = ref<number | null>(null)

const livePreflight = reactive<{
  maintenance: { status: 'passed' | 'failed'; message?: string; checkedAt: string } | null
  desktop: { status: 'passed' | 'failed'; message?: string; checkedAt: string } | null
}>({
  maintenance: null,
  desktop: null
})
const directConnectionResult = ref<{
  status: 'passed' | 'failed'
  label: string
  message: string
} | null>(null)
const connectionErrorDetail = ref('')

const thresholdDialogVisible = ref(false)
const editingRule = ref<HostAlertRule | null>(null)
const editingThresholdValue = ref(85)
const savingThreshold = ref(false)

const logSourceEditorRef = ref<InstanceType<typeof ApplicationLogSourceEditor> | null>(null)

let guardLoadSerial = 0

const editorHostOptions = computed(() => {
  if (!effectiveHostId.value) return []
  return [{
    id: effectiveHostId.value,
    name: String(props.host?.name || `主机 #${effectiveHostId.value}`),
    ip: String(props.host?.ip || props.host?.primaryPrivateIp || '')
  }]
})

const actionableIssueCount = computed(() => countActionableCapabilityIssues(props.capability))
const readyItemCount = computed(() => (props.capability?.items || []).filter(item => item.status === 'ready').length)
const optionalItemCount = computed(() =>
  (props.capability?.items || []).filter(item => item.status !== 'ready' && !isActionableCapabilityItem(item)).length
)

const gatewayInfo = computed(() => {
  if (props.capability?.siteGateway) return props.capability.siteGateway
  if (props.host?.selfGateway) {
    return {
      id: props.host.selfGateway.id,
      name: props.host.selfGateway.name,
      online: props.host.selfGateway.online,
      enabled: props.host.selfGateway.enabled,
      isSelfHost: true,
      lastReportAt: props.host.selfGateway.lastReportAt
    }
  }
  return null
})

const hostEndpointLabel = computed(() => {
  const ip = props.host?.ip || props.host?.primaryPrivateIp || props.host?.primaryPublicIp
  const port = props.host?.port
  if (ip && port) return `${ip}:${port}`
  if (ip) return String(ip)
  return props.host?.name || `主机 #${effectiveHostId.value}`
})

const osLabel = computed(() => {
  const os = String(props.host?.osType || '').toLowerCase()
  if (os === 'windows') return 'Windows'
  if (os === 'linux') return 'Linux'
  return props.host?.os || '主机节点'
})

const agentVersionRaw = computed(() => {
  const agentItem = (props.capability?.items || []).find(item => item.key === 'agent')
  return String(props.host?.agentVersion || agentItem?.evidence?.version || '').trim()
})

const agentVersionLabel = computed(() => {
  if (agentVersionRaw.value) return `版本 ${shortVersion(agentVersionRaw.value)}`
  return props.host?.agentId ? '已注册' : '待部署'
})

const collectionChannelLabel = computed(() => {
  if (props.capability?.collectionMode === 'site_gateway_self' || props.host?.selfGateway) {
    return '站点网关自采集'
  }
  if (props.host?.agentId || agentVersionRaw.value) {
    return 'Agent 直连上报'
  }
  return '未安装 Agent'
})

const pipelineLabel = computed(() =>
  props.capability?.pipelineMode === 'prometheus' ? 'Prometheus 时序引擎' : '平台内置快照采集'
)

const lastReportDisplay = computed(() => {
  const raw =
    props.host?.selfGateway?.lastReportAt ||
    props.host?.agentLastReportAt ||
    props.host?.lastCollectAt ||
    (props.capability?.items || []).find(item => item.key === 'agent')?.evidence?.lastReportAt
  return formatShortTime(raw)
})

const maintenanceCheckDisplay = computed(() => {
  const src = livePreflight.maintenance || props.capability?.maintenancePreflight
  if (!src || !src.status) return null
  return {
    status: src.status === 'passed' ? 'passed' : 'failed',
    message: src.message || '',
    time: formatShortTime(src.checkedAt)
  }
})

const desktopCheckDisplay = computed(() => {
  const src = livePreflight.desktop || props.capability?.desktopPreflight
  if (!src || !src.status) return null
  return {
    status: src.status === 'passed' ? 'passed' : 'failed',
    message: src.message || '',
    time: formatShortTime(src.checkedAt)
  }
})

const firingLogAlertCount = computed(() =>
  hostLogSources.value.reduce((sum, item) => sum + Number(item.firingCount || 0), 0)
)

const enabledHostRules = computed(() => hostRules.value.filter(rule => rule.enabled))
const coreCoverage = computed(() => evaluateCoreGuardCoverage(hostRules.value))
const uncoveredCoreCount = computed(() => coreCoverage.value.filter(item => !item.covered).length)

const bannerTone = computed<'healthy' | 'warning' | 'danger'>(() => {
  if (firingIncidents.value.length > 0 || firingLogAlertCount.value > 0) return 'danger'
  if (props.capability?.overallStatus === 'action_required') return 'danger'
  if (actionableIssueCount.value > 0) return 'warning'
  return 'healthy'
})

const bannerTagType = computed(() => {
  if (bannerTone.value === 'danger') return 'danger'
  if (bannerTone.value === 'warning') return 'warning'
  return 'success'
})

const statusBadgeText = computed(() => {
  if (firingIncidents.value.length > 0) return `${firingIncidents.value.length} 项告警触发中`
  if (firingLogAlertCount.value > 0) return `${firingLogAlertCount.value} 项日志告警`
  if (actionableIssueCount.value > 0) return `${actionableIssueCount.value} 项通道待处理`
  return '链路就绪'
})

const headlineText = computed(() => {
  if (firingIncidents.value.length > 0) {
    return `当前主机存在 ${firingIncidents.value.length} 条未恢复告警，请及时核实处理`
  }
  if (props.capability?.summary) {
    return props.capability.summary
  }
  return '采集与监控守护链路运行正常'
})

const subHeadlineText = computed(() => {
  const parts: string[] = []
  parts.push(`基础四件套已覆盖 ${4 - uncoveredCoreCount.value}/4 项`)
  parts.push(`本机生效告警规则 ${enabledHostRules.value.length} 条`)
  parts.push(`应用日志采集 ${hostLogSources.value.length} 个`)
  return parts.join(' · ')
})

const ruleFilterOptions = computed(() => {
  const resource = hostRules.value.filter(rule => categorizeHostRule(rule) === 'resource').length
  const service = hostRules.value.filter(rule => ['process', 'port'].includes(categorizeHostRule(rule))).length
  const httpJvm = hostRules.value.filter(rule => ['http_jvm', 'advanced'].includes(categorizeHostRule(rule))).length
  return [
    { key: 'all' as const, label: '全部', count: hostRules.value.length },
    { key: 'resource' as const, label: '基础资源', count: resource },
    { key: 'service' as const, label: '进程与端口', count: service },
    { key: 'http_jvm' as const, label: 'HTTP / 扩展', count: httpJvm }
  ]
})

const filteredHostRules = computed(() => {
  if (activeRuleFilter.value === 'all') return hostRules.value
  if (activeRuleFilter.value === 'resource') {
    return hostRules.value.filter(rule => categorizeHostRule(rule) === 'resource')
  }
  if (activeRuleFilter.value === 'service') {
    return hostRules.value.filter(rule => ['process', 'port'].includes(categorizeHostRule(rule)))
  }
  return hostRules.value.filter(rule => ['http_jvm', 'advanced'].includes(categorizeHostRule(rule)))
})

const groupTitles: Record<string, string> = {
  agent: '接入通道',
  pipeline: '采集存储链路',
  disk: '磁盘与文件系统',
  process: '进程快照',
  runtime: '运行时探测'
}
const groupOrder = ['agent', 'pipeline', 'disk', 'process', 'runtime']

const groupedItems = computed(() => {
  const groups = new Map<string, HostMonitoringCapabilityItem[]>()
  for (const item of props.capability?.items || []) {
    const key = item.category || 'other'
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(item)
  }
  return [...groups.entries()]
    .sort((a, b) => {
      const ia = groupOrder.indexOf(a[0])
      const ib = groupOrder.indexOf(b[0])
      return (ia >= 0 ? ia : 99) - (ib >= 0 ? ib : 99)
    })
    .map(([key, items]) => ({
      key,
      title: groupTitles[key] || '其他能力',
      items
    }))
})

const emitSummary = () => {
  emit('guard-summary-change', {
    firingIncidentCount: firingIncidents.value.length + firingLogAlertCount.value,
    activeRuleCount: enabledHostRules.value.length,
    logSourceCount: hostLogSources.value.length
  })
}

async function refreshGuards() {
  const id = effectiveHostId.value
  if (!id) {
    hostRules.value = []
    firingIncidents.value = []
    hostLogSources.value = []
    emitSummary()
    return
  }

  const serial = ++guardLoadSerial
  guardsLoading.value = true
  try {
    const [rulesRes, incidentsRes, logsRes] = await Promise.allSettled([
      getHostAlertRules({ skipErrorMessage: true }),
      getHostAlertIncidents({ hostId: id, status: 'firing', page: 1, pageSize: 20 }, { skipErrorMessage: true }),
      listApplicationLogSources({ skipErrorMessage: true })
    ])
    if (serial !== guardLoadSerial || effectiveHostId.value !== id) return

    hostRules.value = rulesRes.status === 'fulfilled'
      ? filterRulesForHost(Array.isArray(rulesRes.value) ? rulesRes.value : [], id)
      : []

    firingIncidents.value = incidentsRes.status === 'fulfilled'
      ? (incidentsRes.value?.list || []).filter(item => Number(item.hostId) === id && item.status === 'firing')
      : []

    hostLogSources.value = logsRes.status === 'fulfilled'
      ? (logsRes.value?.list || []).filter(item => Number(item.source?.hostId) === id)
      : []

    emitSummary()
  } finally {
    if (serial === guardLoadSerial) {
      guardsLoading.value = false
    }
  }
}

watch(
  () => effectiveHostId.value,
  () => {
    livePreflight.maintenance = null
    livePreflight.desktop = null
    directConnectionResult.value = null
    connectionErrorDetail.value = ''
    activeRuleFilter.value = 'all'
    matrixExpanded.value = actionableIssueCount.value > 0
    void refreshGuards()
  },
  { immediate: true }
)

watch(
  () => props.capability?.generatedAt,
  () => {
    if (actionableIssueCount.value > 0) {
      matrixExpanded.value = true
    }
    void refreshGuards()
  }
)

defineExpose({ refreshGuards })

const isDedicated = (rule: HostAlertRule) => isHostDedicatedRule(rule, effectiveHostId.value)

const supportsQuickThreshold = (rule: HostAlertRule) =>
  ['cpu_usage', 'memory_usage', 'disk_usage', 'agent_report_stale', 'inode_usage', 'jvm_heap_usage', 'process_cpu_usage', 'process_memory_usage'].includes(rule.metric)

const openThresholdEditor = (rule: HostAlertRule) => {
  editingRule.value = rule
  editingThresholdValue.value = Number(rule.threshold || 80)
  thresholdDialogVisible.value = true
}

const saveThresholdEdit = async () => {
  const rule = editingRule.value
  if (!rule?.id) return
  savingThreshold.value = true
  try {
    const updated: HostAlertRule = {
      ...rule,
      threshold: editingThresholdValue.value,
      recoverThreshold: rule.metric === 'agent_report_stale'
        ? editingThresholdValue.value
        : typeof rule.recoverThreshold === 'number'
          ? Math.max(1, Math.min(editingThresholdValue.value - 5, rule.recoverThreshold))
          : null
    }
    await updateHostAlertRule(rule.id, updated)
    thresholdDialogVisible.value = false
    ElMessage.success('阈值已更新')
    await refreshGuards()
  } catch (error: any) {
    ElMessage.error(error?.message || '更新阈值失败')
  } finally {
    savingThreshold.value = false
  }
}

const toggleRuleEnabled = async (rule: HostAlertRule, enabled: boolean) => {
  if (!rule.id) return
  togglingRuleId.value = rule.id
  try {
    await updateHostAlertRule(rule.id, { ...rule, enabled })
    ElMessage.success(enabled ? '规则已启用' : '规则已停用')
    await refreshGuards()
  } catch (error: any) {
    ElMessage.error(error?.message || '更新规则状态失败')
  } finally {
    togglingRuleId.value = null
  }
}

const confirmDeleteRule = async (rule: HostAlertRule) => {
  if (!rule.id) return
  try {
    await ElMessageBox.confirm(`确认删除本机守护规则「${rule.name}」？`, '删除监控规则', {
      type: 'warning',
      confirmButtonText: '删除',
      cancelButtonText: '取消'
    })
    await deleteHostAlertRule(rule.id)
    ElMessage.success('规则已删除')
    await refreshGuards()
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') {
      ElMessage.error(error?.message || '删除规则失败')
    }
  }
}

const enableMissingCoreGuards = async () => {
  const id = effectiveHostId.value
  if (!id) return
  enablingCorePack.value = true
  try {
    const plan = buildMissingCoreGuardPayloads(
      {
        id,
        name: props.host?.name,
        ip: props.host?.ip,
        primaryPrivateIp: props.host?.primaryPrivateIp
      },
      hostRules.value
    )
    let count = 0
    for (const rule of plan.toEnable) {
      if (rule.id) {
        await updateHostAlertRule(rule.id, rule)
        count += 1
      }
    }
    for (const payload of plan.toCreate) {
      await createHostAlertRule(payload)
      count += 1
    }
    if (count > 0) {
      ElMessage.success(`已开启 ${count} 项基础资源守护`)
      await refreshGuards()
    } else {
      ElMessage.info('基础资源四件套已全部处于启用状态')
    }
  } catch (error: any) {
    ElMessage.error(error?.message || '开启基础守护失败')
  } finally {
    enablingCorePack.value = false
  }
}

const ackIncident = async (incident: HostAlertIncident) => {
  ackingIncidentId.value = incident.id
  try {
    await acknowledgeHostAlertIncident(incident.id, { note: '在主机监控与守护工作台确认' })
    ElMessage.success('已确认该告警')
    await refreshGuards()
  } catch (error: any) {
    ElMessage.error(error?.message || '确认告警失败')
  } finally {
    ackingIncidentId.value = null
  }
}

const runConnectionCheck = async () => {
  const id = effectiveHostId.value
  if (!id) return
  testingConnection.value = true
  connectionErrorDetail.value = ''
  directConnectionResult.value = null
  const nowIso = new Date().toISOString()

  try {
    const gw = gatewayInfo.value
    const desktopEnabled = Boolean(props.host?.desktopEnabled)
    const errors: string[] = []

    if (gw && !gw.isSelfHost) {
      try {
        await preflightSiteGatewayHost(id)
        livePreflight.maintenance = { status: 'passed', checkedAt: nowIso }
      } catch (err: any) {
        const msg = err?.response?.data?.message || err?.message || '站点网关维护通道预检失败'
        livePreflight.maintenance = { status: 'failed', message: msg, checkedAt: nowIso }
        errors.push(`维护通道：${msg}`)
      }
      if (desktopEnabled) {
        try {
          await preflightSiteGatewayDesktop(id)
          livePreflight.desktop = { status: 'passed', checkedAt: nowIso }
        } catch (err: any) {
          const msg = err?.response?.data?.message || err?.message || '远程桌面通道预检失败'
          livePreflight.desktop = { status: 'failed', message: msg, checkedAt: nowIso }
          errors.push(`远程桌面：${msg}`)
        }
      }
    } else if (gw && gw.isSelfHost) {
      if (desktopEnabled) {
        try {
          await preflightSiteGatewayDesktop(id)
          livePreflight.desktop = { status: 'passed', checkedAt: nowIso }
        } catch (err: any) {
          const msg = err?.response?.data?.message || err?.message || '网关本机远程桌面预检失败'
          livePreflight.desktop = { status: 'failed', message: msg, checkedAt: nowIso }
          errors.push(msg)
        }
      } else {
        directConnectionResult.value = gw.online && gw.enabled
          ? { status: 'passed', label: '网关回连', message: `站点网关 ${gw.name} 在线正常` }
          : { status: 'failed', label: '网关回连', message: `站点网关 ${gw.name} 离线或已停用` }
        if (!gw.online || !gw.enabled) errors.push(directConnectionResult.value.message)
      }
    } else {
      try {
        await testHostConnection(id)
        directConnectionResult.value = {
          status: 'passed',
          label: osLabel.value === 'Windows' ? 'WinRM / 管控' : 'SSH 连通',
          message: '连接验证通过'
        }
      } catch (err: any) {
        const msg = err?.response?.data?.message || err?.message || '远程连接失败'
        directConnectionResult.value = {
          status: 'failed',
          label: osLabel.value === 'Windows' ? 'WinRM / 管控' : 'SSH 连通',
          message: '连接失败'
        }
        errors.push(msg)
      }
    }

    if (errors.length > 0) {
      connectionErrorDetail.value = errors.join('；')
      ElMessage.warning('连通性测试发现异常，请查看诊断详情')
    } else {
      ElMessage.success('远程连接与通道校验通过')
    }
  } finally {
    testingConnection.value = false
  }
}

const triggerCollect = async () => {
  if (props.host) {
    emit('collect')
    return
  }
  const id = effectiveHostId.value
  if (!id) return
  localCollecting.value = true
  try {
    await collectHostInfo(id)
    ElMessage.success('同步采集完成')
    emit('refresh')
    await refreshGuards()
  } catch (error: any) {
    ElMessage.error(error?.message || '采集失败')
  } finally {
    localCollecting.value = false
  }
}

const triggerSafeUpgrade = async () => {
  const id = effectiveHostId.value
  if (!id) return
  upgradingAgent.value = true
  try {
    const requestId = `host-${id}-${Date.now()}`
    await safeUpgradeAgents({ hostIds: [id], requestId })
    ElMessage.success('已提交 Agent 安全升级任务，稍后将自动完成滚动切换')
    emit('refresh')
  } catch (error: any) {
    ElMessage.error(error?.message || '提交 Agent 升级任务失败')
  } finally {
    upgradingAgent.value = false
  }
}

const handleRunInspection = () => {
  emit('run-inspection')
}

const openSiteGateways = () => {
  router.push('/asset/site-gateways')
}

const goToAlertRulesCenter = () => {
  router.push('/monitor/host-alert-rules')
}

const goToLogMonitorCenter = () => {
  const query = effectiveHostId.value ? { hostId: String(effectiveHostId.value) } : undefined
  router.push({ path: '/monitor/application-logs', query })
}

const openLogReader = (sourceId: number) => {
  router.push({ path: '/monitor/application-logs', query: { sourceId: String(sourceId) } })
}

const openNewLogSource = () => {
  if (!effectiveHostId.value) return
  logSourceEditorRef.value?.open({ hostId: effectiveHostId.value })
}

const editExistingLogSource = (item: ApplicationLogItem) => {
  logSourceEditorRef.value?.open(item.source)
}

const toggleLogSource = async (item: ApplicationLogItem) => {
  togglingLogId.value = item.source.id
  try {
    const res = await setApplicationLogSourceState(item.source.id, !item.source.enabled)
    ElMessage.success(res.source?.enabled ? '已提交启动采集' : '已提交暂停采集')
    await refreshGuards()
  } catch (error: any) {
    ElMessage.error(error?.message || '切换日志采集状态失败')
  } finally {
    togglingLogId.value = null
  }
}

const logHealthText = (row: ApplicationLogItem) => {
  if (row.controlStatus === 'error') return '同步失败'
  if (row.controlStatus === 'pending') return row.source.enabled ? '启动同步中' : '暂停同步中'
  const map: Record<string, string> = {
    healthy: '采集正常',
    waiting: '等待接入',
    backfilling: '补传中',
    error: '采集异常',
    stale: '心跳超时',
    disabled: '已暂停'
  }
  return map[row.health] || '待核实'
}

const logHealthTone = (row: ApplicationLogItem): 'success' | 'warning' | 'danger' | 'info' => {
  if (row.controlStatus === 'error' || row.health === 'error') return 'danger'
  if (row.controlStatus === 'pending' || ['stale', 'backfilling', 'waiting'].includes(row.health)) return 'warning'
  if (row.health === 'healthy') return 'success'
  return 'info'
}

const dotClass = (item: HostMonitoringCapabilityItem) => {
  if (item.status === 'ready') return 'dot-ready'
  if (item.status === 'error' || item.severity === 'critical') return 'dot-error'
  if (isActionableCapabilityItem(item)) return 'dot-warn'
  return 'dot-optional'
}

const itemTagType = (item: HostMonitoringCapabilityItem): 'success' | 'danger' | 'warning' | 'info' => {
  if (item.status === 'ready') return 'success'
  if (item.status === 'error' || item.severity === 'critical') return 'danger'
  if (isActionableCapabilityItem(item)) return 'warning'
  return 'info'
}

const itemStatusLabel = (item: HostMonitoringCapabilityItem) => {
  if (item.status === 'ready') return '就绪'
  if (item.status === 'error') return '异常'
  if (item.status === 'unsupported') return '不适用'
  if (!isActionableCapabilityItem(item)) return '按需可选'
  if (item.status === 'collecting') return '等待样本'
  if (item.status === 'not_configured') return '未配置'
  if (item.status === 'missing') return '待升级'
  return item.status || '未知'
}

const shortVersion = (ver?: string) => {
  const text = String(ver || '').trim()
  if (!text) return '-'
  const idx = text.lastIndexOf('/')
  return idx >= 0 ? text.slice(idx + 1) : text
}

const formatNumber = (val: number) => Number(val || 0).toLocaleString('zh-CN')

const formatShortTime = (raw?: string | null) => {
  const text = String(raw || '').trim()
  if (!text) return '-'
  const parsed = new Date(text)
  if (Number.isNaN(parsed.getTime())) return text
  return parsed.toLocaleString('zh-CN', {
    hour12: false,
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit'
  })
}
</script>

<style scoped>
.monitoring-workbench {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-height: 160px;
  container-type: inline-size;
  color: #0f172a;
}

/* 区块 1：接入链路与通道体检 */
.channel-strip {
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  padding: 14px 16px;
  background: #ffffff;
}

.strip-healthy {
  border-color: #bbf7d0;
  background: linear-gradient(180deg, #f0fdf4 0%, #ffffff 68%);
}

.strip-warning {
  border-color: #fde68a;
  background: linear-gradient(180deg, #fffbeb 0%, #ffffff 68%);
}

.strip-danger {
  border-color: #fecaca;
  background: linear-gradient(180deg, #fef2f2 0%, #ffffff 68%);
}

.strip-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
}

.strip-headline {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  min-width: 0;
}

.signal-indicator {
  width: 10px;
  height: 10px;
  margin-top: 6px;
  border-radius: 50%;
  flex: 0 0 auto;
  background: #16a34a;
  box-shadow: 0 0 0 4px rgba(22, 163, 74, 0.14);
}

.signal-warning {
  background: #d97706;
  box-shadow: 0 0 0 4px rgba(217, 119, 6, 0.14);
}

.signal-danger {
  background: #dc2626;
  box-shadow: 0 0 0 4px rgba(220, 38, 38, 0.16);
}

.headline-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.headline-title {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  color: #0f172a;
}

.headline-sub {
  margin: 4px 0 0;
  font-size: 12.5px;
  color: #475569;
  font-variant-numeric: tabular-nums;
}

.strip-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.strip-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.topology-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
  margin-top: 13px;
  padding-top: 12px;
  border-top: 1px solid rgba(148, 163, 184, 0.22);
}

.topo-chain {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.topo-node {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border: 1px solid #e2e8f0;
  border-radius: 7px;
  background: #ffffff;
  font-size: 12px;
}

.topo-node strong {
  font-weight: 700;
  color: #0f172a;
}

.topo-role {
  font-style: normal;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.topo-gateway-btn {
  appearance: none;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  border-color: #bfdbfe;
  background: #eff6ff;
}

.topo-gateway-btn:hover {
  border-color: #60a5fa;
}

.topo-gateway-btn.offline {
  border-color: #fecaca;
  background: #fef2f2;
}

.topo-arrow {
  color: #94a3b8;
  font-size: 13px;
}

.channel-chips {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.meta-chip,
.check-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 9px;
  border-radius: 6px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #334155;
}

.chip-passed {
  border-color: #bbf7d0;
  background: #f0fdf4;
  color: #15803d;
}

.chip-failed {
  border-color: #fecaca;
  background: #fef2f2;
  color: #b91c1c;
}

.connection-error-box {
  margin-top: 10px;
  padding: 8px 12px;
  border-radius: 7px;
  border: 1px solid #fecaca;
  background: #fef2f2;
  color: #b91c1c;
  font-size: 12px;
  line-height: 1.5;
}

/* 主工作区双栏网格 */
.workbench-main-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
  gap: 14px;
  align-items: start;
}

.panel-box {
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  background: #ffffff;
  overflow: hidden;
}

.panel-box-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 15px;
  border-bottom: 1px solid #f1f5f9;
}

.panel-box-header h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: #0f172a;
}

.panel-box-header p {
  margin: 3px 0 0;
  font-size: 12px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.danger-count {
  color: #dc2626;
  font-weight: 700;
}

.header-links {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 0 0 auto;
}

/* 活跃告警横幅 */
.firing-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 15px;
  background: #fef2f2;
  border-bottom: 1px solid #fecaca;
}

.firing-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.firing-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.firing-summary {
  font-size: 12.5px;
  font-weight: 600;
  color: #991b1b;
}

.firing-side {
  display: flex;
  align-items: center;
  gap: 8px;
}

.firing-time {
  font-size: 11.5px;
  color: #b91c1c;
  font-variant-numeric: tabular-nums;
}

/* 基础四件套覆盖度 */
.core-coverage-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 10px 15px;
  background: #f8fafc;
  border-bottom: 1px solid #f1f5f9;
}

.coverage-capsules {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.coverage-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 9px;
  border-radius: 999px;
  border: 1px dashed #cbd5e1;
  background: #ffffff;
  font-size: 12px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.coverage-pill.covered {
  border-style: solid;
  border-color: #bbf7d0;
  background: #f0fdf4;
  color: #166534;
}

.coverage-pill .pill-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #cbd5e1;
}

.coverage-pill.covered .pill-dot {
  background: #16a34a;
}

.coverage-pill em {
  font-style: normal;
  color: #94a3b8;
}

.rule-filter-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 9px 15px 0;
}

.rule-filter-pills button {
  appearance: none;
  padding: 4px 10px;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  background: #fff;
  color: #475569;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.rule-filter-pills button.active {
  border-color: #0f172a;
  background: #0f172a;
  color: #fff;
}

.host-rule-list {
  display: flex;
  flex-direction: column;
  max-height: 360px;
  overflow-y: auto;
}

.rule-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 15px;
  border-bottom: 1px solid #f1f5f9;
}

.rule-item:last-child {
  border-bottom: 0;
}

.rule-item.disabled {
  opacity: 0.62;
}

.rule-item-main {
  min-width: 0;
}

.rule-title-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.rule-title-line :deep(.el-tag),
.rule-cat-badge,
.rule-scope-chip {
  flex-shrink: 0;
}

.rule-cat-badge {
  padding: 2px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
  background: #f1f5f9;
  color: #334155;
}

.cat-process,
.cat-port {
  background: #eff6ff;
  color: #1d4ed8;
}

.cat-http_jvm {
  background: #f5f3ff;
  color: #6d28d9;
}

.rule-name {
  font-size: 13px;
  font-weight: 700;
  color: #0f172a;
}

.rule-scope-chip {
  font-size: 11px;
  color: #64748b;
}

.rule-scope-chip.dedicated {
  color: #0369a1;
}

.rule-condition {
  margin-top: 3px;
  font-size: 12px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.rule-item-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 0 0 auto;
}

.empty-guard-box,
.empty-log-box {
  padding: 24px 16px;
  text-align: center;
}

.empty-guard-box p {
  margin: 0 0 12px;
  font-size: 13px;
  color: #64748b;
}

.quick-guard-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 15px;
  border-top: 1px solid #f1f5f9;
  background: #f8fafc;
}

.quick-guard-bar :deep(.el-button + .el-button) {
  margin-left: 0;
}

.quick-guard-label {
  font-size: 12px;
  font-weight: 600;
  color: #475569;
}

/* 应用日志采集区 */
.log-source-list {
  display: flex;
  flex-direction: column;
  max-height: 410px;
  overflow-y: auto;
}

.log-source-card {
  padding: 12px 15px;
  border-bottom: 1px solid #f1f5f9;
}

.log-source-card:last-child {
  border-bottom: 0;
}

.log-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.log-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
  min-width: 0;
}

.log-name-link {
  appearance: none;
  border: 0;
  background: none;
  padding: 0;
  font: inherit;
  font-size: 13.5px;
  font-weight: 700;
  color: #1d4ed8;
  cursor: pointer;
}

.log-name-link:hover {
  text-decoration: underline;
}

.log-app-code {
  padding: 1px 6px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11.5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.log-badges {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 0 0 auto;
}

.log-path-line {
  margin-top: 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #64748b;
  overflow-wrap: anywhere;
}

.log-card-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

.log-stats {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  font-size: 12px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.log-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.empty-log-title {
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}

.empty-log-desc {
  max-width: 360px;
  margin: 6px auto 14px;
  font-size: 12.5px;
  line-height: 1.55;
  color: #64748b;
}

.empty-log-actions {
  display: flex;
  justify-content: center;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* 区块 4：底层采集能力清单（折叠条） */
.matrix-panel {
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  background: #ffffff;
  overflow: hidden;
}

.matrix-toggle {
  appearance: none;
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 15px;
  border: 0;
  background: #f8fafc;
  color: #334155;
  font: inherit;
  cursor: pointer;
  text-align: left;
}

.matrix-toggle:hover {
  background: #f1f5f9;
}

.matrix-toggle-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.matrix-chevron {
  display: inline-block;
  font-size: 13px;
  color: #64748b;
  transition: transform 0.15s ease;
}

.matrix-chevron.open {
  transform: rotate(90deg);
}

.matrix-heading {
  font-size: 13px;
  font-weight: 700;
  color: #0f172a;
}

.matrix-pill {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.pill-ok {
  background: #dcfce7;
  color: #166534;
}

.pill-opt {
  background: #e2e8f0;
  color: #475569;
}

.pill-warn {
  background: #fef3c7;
  color: #b45309;
}

.matrix-toggle-hint {
  font-size: 12px;
  color: #64748b;
  flex: 0 0 auto;
}

.capability-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  padding: 14px 15px;
  border-top: 1px solid #e2e8f0;
}

.capability-group {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  overflow: hidden;
  background: #fff;
}

.group-title {
  padding: 8px 12px;
  font-size: 12.5px;
  font-weight: 700;
  color: #334155;
  background: #f8fafc;
  border-bottom: 1px solid #e2e8f0;
}

.capability-items {
  display: flex;
  flex-direction: column;
}

.capability-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 9px 12px;
  border-bottom: 1px solid #f1f5f9;
}

.capability-row:last-child {
  border-bottom: 0;
}

.row-left {
  display: flex;
  gap: 9px;
  min-width: 0;
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  margin-top: 6px;
  flex: 0 0 auto;
}

.dot-ready {
  background: #16a34a;
}

.dot-error {
  background: #dc2626;
}

.dot-warn {
  background: #d97706;
}

.dot-optional {
  background: #94a3b8;
}

.row-text {
  min-width: 0;
}

.row-title {
  font-size: 13px;
  font-weight: 700;
  color: #0f172a;
}

.row-message,
.row-action {
  margin-top: 2px;
  font-size: 12px;
  line-height: 1.45;
  color: #64748b;
}

.row-action {
  color: #1d4ed8;
}

.threshold-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.threshold-rule-name {
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}

.threshold-input-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
  color: #334155;
}

@container (max-width: 920px) {
  .workbench-main-grid {
    grid-template-columns: 1fr;
  }
}

@container (max-width: 720px) {
  .capability-grid {
    grid-template-columns: 1fr;
  }

  .strip-top {
    flex-direction: column;
  }

  .rule-item {
    flex-direction: column;
    align-items: flex-start;
  }

  .rule-item-actions {
    width: 100%;
    justify-content: flex-end;
  }
}
</style>
