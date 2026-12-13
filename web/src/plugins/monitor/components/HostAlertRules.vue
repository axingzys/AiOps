<template>
  <div class="host-alert-rules-container">
    <AssetPageHeader title="主机告警" description="为 Agent 主机配置窗口阈值、恢复闭环和 Prometheus 指标告警，支持 Linux / Windows">
      <template #icon><el-icon><Bell /></el-icon></template>
      <template #actions>
        <el-button :icon="Refresh" :loading="loading" @click="loadData">刷新</el-button>
        <el-button class="asset-primary-action" :icon="Plus" @click="handleAdd">新增规则</el-button>
      </template>
    </AssetPageHeader>

    <div class="monitor-summary">
      <div class="stat-card">
        <div class="stat-icon stat-icon-primary" aria-hidden="true"><el-icon><Histogram /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">规则总数</div>
          <div class="stat-value">{{ stats.total }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-success" aria-hidden="true"><el-icon><CircleCheck /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">已启用</div>
          <div class="stat-value">{{ stats.enabled }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-muted" aria-hidden="true"><el-icon><SwitchButton /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">已停用</div>
          <div class="stat-value">{{ stats.disabled }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-danger" aria-hidden="true"><el-icon><Bell /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">当前告警</div>
          <div class="stat-value">{{ stats.firing }}</div>
        </div>
      </div>
    </div>

    <div class="asset-table-panel">
      <el-table
        v-loading="loading"
        :data="tableData"
        class="asset-list-table"
      >
        <el-table-column label="规则名称" prop="name" min-width="180" />

        <el-table-column label="作用主机" min-width="180">
          <template #default="{ row }">
            <span>{{ getRuleHostScopeText(row) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="告警指标" width="180">
          <template #default="{ row }">
            <div class="metric-tag-cell">
              <el-tag>{{ getMetricText(row.metric) }}</el-tag>
              <small v-if="row.dimensionKey && row.dimensionValue">{{ row.dimensionKey }}={{ row.dimensionValue }}</small>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="数据源" width="120">
          <template #default="{ row }">{{ getDatasourceText(row.datasource) }}</template>
        </el-table-column>

        <el-table-column label="告警通道" min-width="180">
          <template #default="{ row }">
            <span>{{ getChannelNames(row.channelIds) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="阈值" width="130">
          <template #default="{ row }">{{ formatThreshold(row.metric, row.threshold) }}</template>
        </el-table-column>

        <el-table-column label="触发条件" width="140">
          <template #default="{ row }">{{ row.triggerCount || 1 }}/{{ row.triggerTotal || 1 }} 次命中</template>
        </el-table-column>

        <el-table-column label="恢复条件" width="160">
          <template #default="{ row }">
            {{ formatRecover(row.metric, row.recoverThreshold) }} / {{ row.recoverCount || 1 }} 次
          </template>
        </el-table-column>

        <el-table-column label="重复通知间隔" width="140">
          <template #default="{ row }">{{ row.repeatInterval || row.alertInterval || 0 }} 秒</template>
        </el-table-column>

        <el-table-column label="级别" width="100" align="center">
          <template #default="{ row }">
            <el-tag :type="row.severity === 'critical' ? 'danger' : 'warning'">
              {{ row.severity === 'critical' ? '严重' : '告警' }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-switch
              :model-value="row.enabled"
              :aria-label="`启用规则 ${row.name}`"
              inline-prompt
              active-text="开"
              inactive-text="关"
              @change="handleToggle(row, $event)"
            />
          </template>
        </el-table-column>

        <el-table-column label="本次启用时间" width="180"><template #default="{ row }">{{ row.enabledAt ? formatReportTime(row.enabledAt) : '未记录' }}</template></el-table-column>
        <el-table-column label="更新时间" prop="updatedAt" width="180" />

        <el-table-column label="操作" width="180" fixed="right" align="center">
          <template #default="{ row }">
            <el-button link type="primary" :aria-label="`编辑规则 ${row.name}`" @click="handleEdit(row)">
              <el-icon><Edit /></el-icon>
            </el-button>
            <el-button link type="danger" :aria-label="`删除规则 ${row.name}`" @click="handleDelete(row)">
              <el-icon><Delete /></el-icon>
            </el-button>
            <el-button link type="primary" @click="openRuleHistory(row)">记录</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-drawer v-model="ruleHistoryVisible" title="规则记录" size="min(960px, 96vw)">
      <div v-loading="ruleHistoryLoading">
        <h3>{{ ruleHistoryTarget?.name }}</h3>
        <el-tag :type="ruleHistoryTarget?.enabled ? 'success' : 'info'">{{ ruleHistoryTarget?.enabled ? '已启用' : '已停用' }}</el-tag>
        <p>本次启用时间　{{ ruleHistoryTarget?.enabledAt ? formatReportTime(ruleHistoryTarget.enabledAt) : '未记录' }}</p>
        <el-alert v-if="ruleHistoryError" :title="ruleHistoryError" type="error" :closable="false" />
        <el-table :data="ruleHistory" empty-text="暂无规则记录">
          <el-table-column label="时间" min-width="180"><template #default="{ row }">{{ formatReportTime(row.occurredAt) }}</template></el-table-column>
          <el-table-column label="操作" min-width="125"><template #default="{ row }">{{ inspectionRuleAction(row) }}</template></el-table-column>
          <el-table-column label="版本" width="75"><template #default="{ row }">{{ row.revision || '—' }}</template></el-table-column>
          <el-table-column prop="target" label="监控对象" min-width="150" />
          <el-table-column prop="condition" label="告警条件" min-width="250" />
          <el-table-column label="启用状态" min-width="105"><template #default="{ row }">{{ row.enabled ? '已启用' : '已停用' }}</template></el-table-column>
        </el-table>
      </div>
    </el-drawer>

    <div class="asset-table-panel incident-wrapper">
      <div class="incident-header">
        <div>
          <div class="incident-title">告警事件</div>
          <div class="incident-subtitle">{{ incidentHostID ? `${getHostName(incidentHostID)} 的告警事件` : '查看当前告警与历史恢复记录' }}</div>
        </div>
        <div class="incident-actions">
          <el-button v-if="incidentHostID" size="small" @click="clearIncidentHost">查看全部主机</el-button>
          <el-radio-group v-model="incidentStatus" size="small" @change="loadIncidents">
            <el-radio-button label="firing">当前告警</el-radio-button>
            <el-radio-button label="resolved">历史恢复</el-radio-button>
          </el-radio-group>
          <el-button size="small" aria-label="刷新告警事件" @click="loadIncidents">
            <el-icon><Refresh /></el-icon>
          </el-button>
        </div>
      </div>
      <el-table
        v-loading="incidentLoading"
        :data="incidentData"
        class="asset-list-table"
      >
        <el-table-column label="主机" min-width="180">
          <template #default="{ row }">
            <div class="incident-host">
              <span>{{ row.resourceName || '-' }}</span>
              <small>{{ row.resourceTarget || '-' }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="指标" width="170">
          <template #default="{ row }">
            <div class="metric-tag-cell">
              <span>{{ getMetricText(row.metric) }}</span>
              <small v-if="row.dimensionKey && row.dimensionValue">{{ row.dimensionKey }}={{ row.dimensionValue }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag :type="row.status === 'firing' ? 'danger' : 'success'">
              {{ row.status === 'firing' ? '告警中' : '已恢复' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="确认" width="100" align="center">
          <template #default="{ row }">
            <el-tag v-if="row.acknowledgedAt" type="info">已确认</el-tag>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="级别" width="90" align="center">
          <template #default="{ row }">
            <el-tag :type="row.severity === 'critical' ? 'danger' : 'warning'">
              {{ row.severity === 'critical' ? '严重' : '告警' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="当前值" width="120">
          <template #default="{ row }">{{ formatThreshold(row.metric, row.currentValue) }}</template>
        </el-table-column>
        <el-table-column label="触发/恢复" width="150">
          <template #default="{ row }">
            {{ formatThreshold(row.metric, row.thresholdValue) }} / {{ formatRecover(row.metric, row.recoverThresholdValue) }}
          </template>
        </el-table-column>
        <el-table-column label="计数" width="130">
          <template #default="{ row }">
            {{ row.consecutiveTriggerCount || 0 }} / {{ row.consecutiveRecoverCount || 0 }}
          </template>
        </el-table-column>
        <el-table-column label="开始时间" prop="startsAt" width="180" />
        <el-table-column label="恢复时间" prop="resolvedAt" width="180" />
        <el-table-column label="摘要" prop="summary" min-width="260" show-overflow-tooltip />
        <el-table-column label="操作" width="175" fixed="right" align="center">
          <template #default="{ row }">
            <div style="display: inline-flex; align-items: center; gap: 6px;">
              <AIOpsTriggerButton
                v-if="row.hostId"
                mode="table"
                label="研判"
                :highlight="row.status === 'firing'"
                :target="{
                  scenario: 'host_incident',
                  hostId: Number(row.hostId),
                  incidentId: Number(row.id),
                }"
              />
              <el-button
                v-if="row.status === 'firing' && !row.acknowledgedAt"
                link
                type="primary"
                @click="handleAckIncident(row)"
              >
                确认
              </el-button>
              <el-button
                v-else-if="row.status === 'firing'"
                link
                type="warning"
                @click="handleUnackIncident(row)"
              >
                取消确认
              </el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <HostAlertRuleEditor
      v-model="dialogVisible"
      :rule="editingRule"
      :hosts="hostOptions"
      :channels="channelOptions"
      :templates="templateOptions"
      :options-loading="loading"
      :templates-error="templatesError"
      @retry-templates="loadTemplates"
      @saved="loadData"
    />
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import AIOpsTriggerButton from '@/components/aiops/AIOpsTriggerButton.vue'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Bell,
  CircleCheck,
  Delete,
  Edit,
  Histogram,
  Plus,
  Refresh,
  SwitchButton
} from '@element-plus/icons-vue'
import {
  acknowledgeHostAlertIncident,
  deleteHostAlertRule,
  getHostAlertIncidents,
  getHostAlertRuleTemplates,
  getHostAlertRuleHistory,
  getHostAlertRules,
  getHostAlertRuleStats,
  listAssignableMonitorHosts,
  unacknowledgeHostAlertIncident,
  updateHostAlertRule,
  type AssignableMonitorHost,
  type HostAlertIncident,
  type HostAlertRule,
  type HostAlertRuleTemplate
} from '@/api/monitor-host'
import { getAlertChannels, type AlertChannel } from '@/api/alert-config'
import HostAlertRuleEditor from './HostAlertRuleEditor.vue'
import { formatRecover, formatThreshold, getDatasourceText, getMetricText } from './hostAlertRuleMetrics'
import { formatReportTime } from '@/views/asset/host-inspection/reportPresentation'
import { inspectionRuleAction, type InspectionRuleEvent } from '@/api/inspectionRule'

const loading = ref(false)
const incidentLoading = ref(false)
const dialogVisible = ref(false)
const editingRule = ref<HostAlertRule | null>(null)
const route = useRoute()
const router = useRouter()
const incidentStatus = ref<'firing' | 'resolved'>(route.query.status === 'resolved' ? 'resolved' : 'firing')
const incidentHostID = computed(() => {
  const raw = route.query.hostId
  const id = Number(Array.isArray(raw) ? raw[0] : raw)
  return Number.isSafeInteger(id) && id > 0 ? id : undefined
})
const templatesError = ref(false)

const stats = reactive({
  total: 0,
  enabled: 0,
  disabled: 0,
  firing: 0
})

const tableData = ref<HostAlertRule[]>([])
const incidentData = ref<HostAlertIncident[]>([])
const hostOptions = ref<AssignableMonitorHost[]>([])
const channelOptions = ref<AlertChannel[]>([])
const templateOptions = ref<HostAlertRuleTemplate[]>([])
const ruleHistoryVisible = ref(false)
const ruleHistoryLoading = ref(false)
const ruleHistoryError = ref('')
const ruleHistoryTarget = ref<HostAlertRule | null>(null)
const ruleHistory = ref<InspectionRuleEvent[]>([])
let ruleHistoryGeneration = 0
const openRuleHistory = async (rule: HostAlertRule) => {
  const generation = ++ruleHistoryGeneration
  ruleHistoryTarget.value = rule
  ruleHistory.value = []
  ruleHistoryError.value = ''
  ruleHistoryVisible.value = true
  ruleHistoryLoading.value = true
  try {
    const result = await getHostAlertRuleHistory(rule.id!)
    if (generation === ruleHistoryGeneration) ruleHistory.value = result || []
  } catch {
    if (generation === ruleHistoryGeneration) ruleHistoryError.value = '加载规则记录失败'
  } finally {
    if (generation === ruleHistoryGeneration) ruleHistoryLoading.value = false
  }
}

const normalizeAssignableHosts = (hosts: AssignableMonitorHost[] = []) => {
  return hosts
    .map((item) => {
      const id = Number(item.id ?? item.ID ?? 0)
      return {
        ...item,
        id
      }
    })
    .filter(item => item.id > 0)
}

const normalizeHostIds = (hostIds?: Array<number | string | null | undefined>) => {
  const seen = new Set<number>()
  const result: number[] = []
  ;(hostIds || []).forEach((value) => {
    const id = Number(value || 0)
    if (!id || seen.has(id)) return
    seen.add(id)
    result.push(id)
  })
  return result
}

const ruleHostIds = (rule: HostAlertRule) => {
  const ids = normalizeHostIds(rule.hostIds || [])
  if (ids.length) return ids
  return rule.hostId ? [Number(rule.hostId)] : []
}

const getHostName = (hostId?: number | null) => {
  if (!hostId) return '全部 Agent 主机'
  const host = hostOptions.value.find(item => item.id === hostId)
  return host ? `${host.name} (${host.primaryPrivateIp || host.ip})` : `主机 #${hostId}`
}

const getRuleHostScopeText = (rule: HostAlertRule) => {
  const ids = ruleHostIds(rule)
  if (!ids.length) return '全部 Agent 主机'
  if (ids.length === 1) return getHostName(ids[0])
  const names = ids
    .slice(0, 2)
    .map(id => getHostName(id))
  if (ids.length === 2) return names.join('、')
  return `${names.join('、')} 等 ${ids.length} 台`
}

const getChannelNames = (channelIds?: number[]) => {
  const selected = (channelIds || []).filter(Boolean)
  if (!selected.length) {
    return '全部已启用通道'
  }
  const names = selected
    .map(channelId => channelOptions.value.find(item => item.id === channelId)?.name)
    .filter(Boolean)
  return names.length ? names.join('、') : '已选通道'
}

const loadData = async () => {
  loading.value = true
  try {
    const [rulesData, statsData, hostsData, channelsData] = await Promise.all([
      getHostAlertRules(),
      getHostAlertRuleStats(),
      listAssignableMonitorHosts(),
      getAlertChannels()
    ])
    tableData.value = rulesData || []
    hostOptions.value = normalizeAssignableHosts(hostsData || [])
    channelOptions.value = channelsData || []
    Object.assign(stats, statsData || { total: 0, enabled: 0, disabled: 0, firing: 0 })
    loadIncidents()
  } catch (error: any) {
    ElMessage.error('加载主机告警规则失败')
  } finally {
    loading.value = false
  }
}

const loadTemplates = async () => {
  templatesError.value = false
  try {
    templateOptions.value = await getHostAlertRuleTemplates() || []
  } catch (error: any) {
    templatesError.value = true
  }
}

const loadIncidents = async () => {
  incidentLoading.value = true
  try {
    const data = await getHostAlertIncidents({
      status: incidentStatus.value,
      hostId: incidentHostID.value,
      page: 1,
      pageSize: 20
    })
    incidentData.value = data?.list || []
  } catch (error: any) {
    ElMessage.error('加载告警事件失败')
  } finally {
    incidentLoading.value = false
  }
}

const handleAdd = () => {
  editingRule.value = null
  dialogVisible.value = true
}

const handleEdit = (row: HostAlertRule) => {
  editingRule.value = row
  dialogVisible.value = true
}

const handleToggle = async (row: HostAlertRule, value: string | number | boolean) => {
  try {
    await updateHostAlertRule(row.id!, {
      ...row,
      enabled: Boolean(value)
    })
    ElMessage.success('状态已更新')
    loadData()
  } catch (error: any) {
    ElMessage.error('更新状态失败')
  }
}

const handleDelete = async (row: HostAlertRule) => {
  try {
    await ElMessageBox.confirm(`确定删除规则“${row.name}”吗？`, '提示', { type: 'warning' })
    await deleteHostAlertRule(row.id!)
    ElMessage.success('删除成功')
    loadData()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('删除失败')
    }
  }
}

const handleAckIncident = async (row: HostAlertIncident) => {
  try {
    const { value } = await ElMessageBox.prompt('确认后将停止该事件的重复通知，恢复通知不受影响。', '确认告警', {
      inputPlaceholder: '确认说明（可选）',
      confirmButtonText: '确认',
      cancelButtonText: '取消'
    })
    await acknowledgeHostAlertIncident(row.id, { operator: 'manual', note: value || '' })
    ElMessage.success('已确认')
    loadIncidents()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('确认失败')
    }
  }
}

const handleUnackIncident = async (row: HostAlertIncident) => {
  try {
    await unacknowledgeHostAlertIncident(row.id)
    ElMessage.success('已取消确认')
    loadIncidents()
  } catch (error: any) {
    ElMessage.error('取消确认失败')
  }
}

const clearIncidentHost = () => router.replace({
  query: { ...route.query, hostId: undefined, status: incidentStatus.value }
})

watch(() => [route.query.hostId, route.query.status], () => {
  incidentStatus.value = route.query.status === 'resolved' ? 'resolved' : 'firing'
  loadIncidents()
})

onMounted(() => {
  loadTemplates()
  loadData()
})
</script>

<style scoped>
.incident-wrapper { margin-top: 12px; }

.incident-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 14px 16px;
  border-bottom: 1px solid #f0f0f0;
}

.incident-title {
  font-size: 15px;
  font-weight: 600;
  color: #111827;
}

.incident-subtitle {
  margin-top: 2px;
  font-size: 12px;
  color: #909399;
}

.incident-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.incident-host {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.incident-host small {
  color: #909399;
}

.metric-tag-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
  line-height: 1.3;
}

.metric-tag-cell small {
  color: #909399;
  font-size: 12px;
}

</style>
