<template>
  <div class="nginx-analysis-container">
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon danger">
          <el-icon><Warning /></el-icon>
        </div>
        <div>
          <h2 class="page-title">安全分析</h2>
          <p class="page-subtitle">识别敏感路径访问、注入特征、扫描器 UA、高频 404 和异常探测行为</p>
        </div>
      </div>
      <div class="header-actions">
        <el-select v-model="filters.sourceId" placeholder="全部数据源" clearable filterable class="filter-source">
          <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
        </el-select>
        <el-date-picker
          v-model="dateRange"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          value-format="YYYY-MM-DD HH:mm:ss"
          class="filter-range"
        />
        <el-input-number
          v-model="filters.high404Threshold"
          :min="1"
          :max="10000"
          :step="10"
          controls-position="right"
          class="filter-threshold"
        />
        <el-button @click="openAlertRules">
          <el-icon style="margin-right: 6px;"><Bell /></el-icon>
          告警规则
        </el-button>
        <el-button @click="openSecurityRules">
          处置规则
        </el-button>
        <el-button class="black-button" :loading="loading" @click="loadData">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </div>
    </div>

    <el-alert
      v-if="summary?.sourceTable"
      class="source-alert"
      type="warning"
      :closable="false"
      show-icon
      :title="`当前查询来源：${summary.sourceTable}，高频 404 阈值：${filters.high404Threshold} 次/IP`"
    />

    <div class="metric-grid">
      <div class="metric-panel">
        <span class="metric-label">总请求数</span>
        <strong>{{ formatNumber(summary?.totalRequests) }}</strong>
      </div>
      <div class="metric-panel danger">
        <span class="metric-label">疑似风险请求</span>
        <strong>{{ formatNumber(summary?.suspiciousRequests) }}</strong>
        <small>{{ formatPercent(summary?.suspiciousRate) }}</small>
      </div>
      <div class="metric-panel">
        <span class="metric-label">攻击 IP</span>
        <strong>{{ formatNumber(summary?.attackIpCount) }}</strong>
      </div>
      <div class="metric-panel warning">
        <span class="metric-label">敏感路径</span>
        <strong>{{ formatNumber(summary?.sensitivePathHits) }}</strong>
      </div>
      <div class="metric-panel warning">
        <span class="metric-label">高频 404 IP</span>
        <strong>{{ formatNumber(summary?.high404IpCount) }}</strong>
      </div>
      <div class="metric-panel danger">
        <span class="metric-label">Bad Request</span>
        <strong>{{ formatNumber(summary?.badRequestCount) }}</strong>
      </div>
      <div class="metric-panel warning">
        <span class="metric-label">探测请求</span>
        <strong>{{ formatNumber(summary?.probeCount) }}</strong>
      </div>
      <div class="metric-panel warning">
        <span class="metric-label">扫描 UA</span>
        <strong>{{ formatNumber(summary?.scannerUaHits) }}</strong>
      </div>
      <div class="metric-panel">
        <span class="metric-label">海外请求</span>
        <strong>{{ formatNumber(summary?.overseasRequests) }}</strong>
      </div>
    </div>

    <div class="content-section" v-loading="loading">
      <div class="section-header">
        <h3>攻击 IP Top</h3>
      </div>
      <el-table :data="summary?.topAttackIps || []" class="modern-table" empty-text="暂无疑似攻击 IP">
        <el-table-column label="IP" prop="ip" width="170" />
        <el-table-column label="国家/地区" prop="country" width="130" show-overflow-tooltip />
        <el-table-column label="风险请求" prop="requests" width="110" align="right" />
        <el-table-column label="4xx" prop="status4xx" width="90" align="right" />
        <el-table-column label="5xx" prop="status5xx" width="90" align="right" />
        <el-table-column label="特征" min-width="260">
          <template #default="{ row }">
            <el-tag
              v-for="feature in row.features"
              :key="feature"
              size="small"
              effect="plain"
              class="feature-tag"
              :type="featureTagType(feature)"
            >
              {{ featureText(feature) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="首次出现" prop="firstSeen" width="180" />
        <el-table-column label="最近出现" prop="lastSeen" width="180" />
        <el-table-column label="处置" width="150" fixed="right">
          <template #default="{ row }">
            <el-button link type="warning" @click="createActionRule('ignore', 'ip', row.ip)">忽略</el-button>
            <el-button link type="danger" @click="createActionRule('blacklist', 'ip', row.ip)">拉黑</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="split-section">
      <div class="content-section half">
        <div class="section-header">
          <h3>风险路径 Top</h3>
        </div>
        <el-table :data="summary?.topAttackPaths || []" class="modern-table" empty-text="暂无风险路径" max-height="360">
          <el-table-column label="URI" prop="uri" min-width="220" show-overflow-tooltip />
          <el-table-column label="次数" prop="requests" width="90" align="right" />
          <el-table-column label="处置" width="90">
            <template #default="{ row }">
              <el-button link type="warning" @click="createActionRule('ignore', 'uri', row.uri)">忽略</el-button>
            </template>
          </el-table-column>
          <el-table-column label="特征" min-width="180">
            <template #default="{ row }">
              <el-tag
                v-for="feature in row.features"
                :key="feature"
                size="small"
                effect="plain"
                class="feature-tag"
                :type="featureTagType(feature)"
              >
                {{ featureText(feature) }}
              </el-tag>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div class="content-section half">
        <div class="section-header">
          <h3>风险特征分布</h3>
        </div>
        <el-table :data="summary?.featureDistribution || []" class="modern-table" empty-text="暂无风险特征" max-height="360">
          <el-table-column label="特征" prop="feature" min-width="180">
            <template #default="{ row }">
              <el-tag effect="dark" :type="featureTagType(row.feature)">{{ featureText(row.feature) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="次数" prop="count" width="120" align="right" />
        </el-table>
      </div>

      <div class="content-section half">
        <div class="section-header">
          <h3>安全事件分布</h3>
        </div>
        <el-table :data="summary?.securityEventDistribution || []" class="modern-table" empty-text="暂无安全事件" max-height="360">
          <el-table-column label="事件" prop="feature" min-width="180">
            <template #default="{ row }">
              <el-tag effect="dark" :type="featureTagType(row.feature)">{{ featureText(row.feature) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="次数" prop="count" width="120" align="right" />
        </el-table>
      </div>
    </div>

    <div class="content-section">
      <div class="section-header">
        <h3>风险时间分布</h3>
      </div>
      <el-table :data="summary?.timeDistribution || []" class="modern-table" empty-text="暂无风险时间分布">
        <el-table-column label="时间" prop="time" min-width="180" />
        <el-table-column label="风险请求数" prop="count" width="140" align="right" />
      </el-table>
    </div>

    <el-drawer v-model="alertRulesVisible" title="Nginx 告警规则" size="680px">
      <el-form label-position="top" class="rule-form">
        <div class="rule-grid">
          <el-form-item label="规则名称">
            <el-input v-model="alertRuleForm.name" placeholder="例如：5xx 占比过高" />
          </el-form-item>
          <el-form-item label="数据源">
            <el-select v-model="alertRuleForm.sourceId" placeholder="全部数据源" clearable filterable>
              <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
            </el-select>
          </el-form-item>
          <el-form-item label="指标">
            <el-select v-model="alertRuleForm.metric">
              <el-option label="5xx 数量" value="5xx_count" />
              <el-option label="5xx 占比(%)" value="5xx_rate" />
              <el-option label="4xx 数量" value="4xx_count" />
              <el-option label="QPS" value="qps" />
              <el-option label="QPS 突增率(%)" value="qps_spike_rate" />
              <el-option label="QPS 突降率(%)" value="qps_drop_rate" />
              <el-option label="Bot 占比(%)" value="bot_rate" />
              <el-option label="慢请求数量" value="slow_request_count" />
              <el-option label="单 IP 峰值请求数" value="top_ip_request_count" />
              <el-option label="敏感路径访问" value="sensitive_path_count" />
              <el-option label="平均响应时间" value="avg_response_time" />
              <el-option label="P95 响应时间" value="p95_response_time" />
              <el-option label="采集延迟(秒)" value="collect_delay_seconds" />
              <el-option label="解析失败率(%)" value="parse_failure_rate" />
              <el-option label="安全事件数" value="security_event_count" />
              <el-option label="Bad Request 数" value="bad_request_count" />
              <el-option label="扫描探测数" value="probe_count" />
            </el-select>
          </el-form-item>
          <el-form-item label="条件">
            <div class="condition-row">
              <el-select v-model="alertRuleForm.operator" class="operator-select">
                <el-option label=">" value=">" />
                <el-option label=">=" value=">=" />
                <el-option label="<" value="<" />
                <el-option label="<=" value="<=" />
                <el-option label="==" value="==" />
              </el-select>
              <el-input-number v-model="alertRuleForm.threshold" :min="0" :step="1" controls-position="right" />
            </div>
          </el-form-item>
          <el-form-item label="窗口分钟">
            <el-input-number v-model="alertRuleForm.windowMinutes" :min="1" :max="1440" controls-position="right" />
          </el-form-item>
          <el-form-item label="收敛冷却分钟">
            <el-input-number v-model="alertRuleForm.cooldownMinutes" :min="0" :max="1440" controls-position="right" />
          </el-form-item>
          <el-form-item label="静默到">
            <el-date-picker
              v-model="alertRuleForm.silencedUntil"
              type="datetime"
              value-format="YYYY-MM-DD HH:mm:ss"
              placeholder="可选，静默期间只评估不发送"
              style="width: 100%"
            />
          </el-form-item>
          <el-form-item label="监控通道 ID">
            <el-input v-model="alertRuleForm.channelIds" placeholder="为空使用全部启用通道，多个用逗号分隔" />
          </el-form-item>
        </div>
        <el-checkbox v-model="alertRuleForm.enabled">启用规则</el-checkbox>
        <div class="form-actions">
          <el-button class="black-button" :loading="savingAlertRule" @click="saveAlertRule">创建规则</el-button>
          <el-button @click="loadAlertRules">刷新</el-button>
        </div>
      </el-form>

      <el-table :data="alertRules" v-loading="alertRulesLoading" class="modern-table">
        <el-table-column label="名称" prop="name" min-width="150" show-overflow-tooltip />
        <el-table-column label="指标" prop="metric" width="150" />
        <el-table-column label="条件" width="120">
          <template #default="{ row }">{{ row.operator }} {{ row.threshold }}</template>
        </el-table-column>
        <el-table-column label="启用" width="80" align="center">
          <template #default="{ row }">
            <el-tag :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '是' : '否' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近值" prop="lastValue" width="100" align="right">
          <template #default="{ row }">{{ row.lastValue === undefined ? '-' : Number(row.lastValue).toFixed(3) }}</template>
        </el-table-column>
        <el-table-column label="错误" prop="lastError" min-width="140" show-overflow-tooltip />
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="evaluateRule(row)">执行</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div class="task-title">触发历史</div>
      <el-table :data="alertHistory" v-loading="alertHistoryLoading" class="modern-table" max-height="260">
        <el-table-column label="时间" prop="sentAt" width="170">
          <template #default="{ row }">{{ formatDateTime(row.sentAt) }}</template>
        </el-table-column>
        <el-table-column label="指标" prop="metric" width="150" />
        <el-table-column label="级别" prop="severity" width="90" />
        <el-table-column label="状态" prop="status" width="90" />
        <el-table-column label="当前值" width="110" align="right">
          <template #default="{ row }">{{ row.currentValue === undefined ? '-' : Number(row.currentValue).toFixed(3) }}</template>
        </el-table-column>
        <el-table-column label="消息" prop="message" min-width="240" show-overflow-tooltip />
        <el-table-column label="错误" prop="errorMsg" min-width="160" show-overflow-tooltip />
      </el-table>
    </el-drawer>

    <el-drawer v-model="securityRulesVisible" title="安全处置规则" size="640px">
      <el-alert
        type="info"
        :closable="false"
        show-icon
        title="忽略规则会从安全分析中过滤匹配项；黑名单规则作为处置建议记录，不会自动下发到 Nginx。"
        class="source-alert"
      />
      <el-table :data="securityRules" v-loading="securityRulesLoading" class="modern-table">
        <el-table-column label="动作" prop="action" width="90" />
        <el-table-column label="范围" prop="scope" width="90" />
        <el-table-column label="值" prop="value" min-width="180" show-overflow-tooltip />
        <el-table-column label="原因" prop="reason" min-width="160" show-overflow-tooltip />
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-tag :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '是' : '否' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="80" fixed="right">
          <template #default="{ row }">
            <el-button link type="danger" @click="deleteActionRule(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Bell, Refresh, Warning } from '@element-plus/icons-vue'
import {
  createNginxAlertRule,
  createNginxSecurityActionRule,
  deleteNginxSecurityActionRule,
  evaluateNginxAlertRule,
  getNginxAlertHistory,
  getNginxAlertRules,
  getNginxSecuritySummary,
  getNginxSecurityActionRules,
  getNginxSources,
  type NginxAlertHistory,
  type NginxAlertRule,
  type NginxSecuritySummary,
  type NginxSecurityActionRule,
  type NginxSource,
} from '@/api/nginx'

const loading = ref(false)
const alertRulesLoading = ref(false)
const alertHistoryLoading = ref(false)
const savingAlertRule = ref(false)
const alertRulesVisible = ref(false)
const securityRulesVisible = ref(false)
const securityRulesLoading = ref(false)
const sources = ref<NginxSource[]>([])
const summary = ref<NginxSecuritySummary | null>(null)
const alertRules = ref<NginxAlertRule[]>([])
const alertHistory = ref<NginxAlertHistory[]>([])
const securityRules = ref<NginxSecurityActionRule[]>([])
const dateRange = ref<[string, string] | null>(null)
const filters = ref({
  sourceId: undefined as number | undefined,
  high404Threshold: 20,
})

const alertRuleForm = ref<NginxAlertRule>({
  name: 'Nginx 5xx 告警',
  sourceId: undefined,
  metric: '5xx_count',
  operator: '>',
  threshold: 10,
  windowMinutes: 5,
  cooldownMinutes: 5,
  severity: 'warning',
  enabled: true,
  channelIds: '',
})

const featureLabels: Record<string, string> = {
	  abnormal_user_agent: '异常 UA',
	  absolute_uri_proxy_scan: '绝对 URI 代理扫描',
	  auth_probe: '鉴权探测',
	  bad_request: 'Bad Request',
	  client_closed_request: '客户端断开',
	  command_injection: '命令注入',
	  connect_tunnel_probe: 'CONNECT 隧道探测',
	  empty_request: '空 Request',
	  high_404: '高频 404',
	  long_uri: '超长 URI',
	  nginx_closed_connection: 'Nginx 主动关闭',
	  not_found_probe: '404 探测',
	  path_traversal: '路径穿越',
	  rate_limited: '限流拦截',
	  scanner_user_agent: '扫描器 UA',
	  security_relevant: '安全相关',
	  sensitive_path_probe: '敏感路径探测',
	  sensitive_path: '敏感路径',
	  server_error: '服务端错误',
	  sql_injection: 'SQL 注入',
	  xss: 'XSS',
	}

const loadSources = async () => {
  const res = await getNginxSources({ page: 1, pageSize: 1000 })
  sources.value = res?.list || []
}

const loadData = async () => {
  loading.value = true
  try {
    summary.value = await getNginxSecuritySummary({
      sourceId: filters.value.sourceId,
      startTime: dateRange.value?.[0],
      endTime: dateRange.value?.[1],
      high404Threshold: filters.value.high404Threshold,
    })
  } catch (error) {
    console.error('获取安全分析失败:', error)
    ElMessage.error('获取安全分析失败')
  } finally {
    loading.value = false
  }
}

const openAlertRules = async () => {
  alertRuleForm.value.sourceId = filters.value.sourceId
  alertRulesVisible.value = true
  await Promise.all([loadAlertRules(), loadAlertHistory()])
}

const loadAlertRules = async () => {
  alertRulesLoading.value = true
  try {
    const res = await getNginxAlertRules({ sourceId: filters.value.sourceId })
    alertRules.value = res?.list || []
  } catch (error) {
    console.error('获取告警规则失败:', error)
    ElMessage.error('获取告警规则失败')
  } finally {
    alertRulesLoading.value = false
  }
}

const loadAlertHistory = async () => {
  alertHistoryLoading.value = true
  try {
    const res = await getNginxAlertHistory({ sourceId: filters.value.sourceId, page: 1, pageSize: 20 })
    alertHistory.value = res?.list || []
  } catch (error) {
    console.error('获取告警触发历史失败:', error)
  } finally {
    alertHistoryLoading.value = false
  }
}

const saveAlertRule = async () => {
  if (!alertRuleForm.value.name.trim()) {
    ElMessage.warning('请填写规则名称')
    return
  }
  savingAlertRule.value = true
  try {
    await createNginxAlertRule(alertRuleForm.value)
    ElMessage.success('告警规则已创建')
    await loadAlertRules()
  } catch (error) {
    console.error('创建告警规则失败:', error)
    ElMessage.error('创建告警规则失败')
  } finally {
    savingAlertRule.value = false
  }
}

const evaluateRule = async (row: NginxAlertRule) => {
  if (!row.id) return
  try {
    await evaluateNginxAlertRule(row.id)
    ElMessage.success('规则已执行')
    await Promise.all([loadAlertRules(), loadAlertHistory()])
  } catch (error) {
    console.error('执行告警规则失败:', error)
    ElMessage.error('执行告警规则失败')
  }
}

const openSecurityRules = async () => {
  securityRulesVisible.value = true
  await loadSecurityRules()
}

const loadSecurityRules = async () => {
  securityRulesLoading.value = true
  try {
    const res = await getNginxSecurityActionRules({ sourceId: filters.value.sourceId, page: 1, pageSize: 100 })
    securityRules.value = res?.list || []
  } catch (error) {
    console.error('获取安全处置规则失败:', error)
    ElMessage.error('获取安全处置规则失败')
  } finally {
    securityRulesLoading.value = false
  }
}

const createActionRule = async (action: 'ignore' | 'blacklist', scope: 'ip' | 'uri' | 'feature', value: string) => {
  if (!value || value === '(unknown)') return
  try {
    const actionText = action === 'ignore' ? '忽略' : '加入黑名单建议'
    await ElMessageBox.confirm(`确定将 ${scope}=${value} ${actionText} 吗？`, '安全处置确认', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning',
    })
    await createNginxSecurityActionRule({
      sourceId: filters.value.sourceId,
      action,
      scope,
      value,
      reason: action === 'ignore' ? '安全分析页面手动忽略' : '安全分析页面加入黑名单建议',
      enabled: true,
    })
    ElMessage.success('处置规则已保存')
    await Promise.all([loadData(), loadSecurityRules()])
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('保存处置规则失败:', error)
      ElMessage.error('保存处置规则失败')
    }
  }
}

const deleteActionRule = async (row: NginxSecurityActionRule) => {
  if (!row.id) return
  try {
    await ElMessageBox.confirm(`确定删除处置规则「${row.value}」吗？`, '删除确认', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
    })
    await deleteNginxSecurityActionRule(row.id)
    ElMessage.success('处置规则已删除')
    await Promise.all([loadData(), loadSecurityRules()])
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('删除处置规则失败:', error)
      ElMessage.error('删除处置规则失败')
    }
  }
}

const featureText = (feature: string) => featureLabels[feature] || feature
const formatNumber = (value?: number) => Number(value || 0).toLocaleString()
const formatPercent = (value?: number) => `${Number(value || 0).toFixed(2)}%`
const formatDateTime = (value?: string) => value ? new Date(value).toLocaleString('zh-CN') : '-'

const featureTagType = (feature: string) => {
  if (['sql_injection', 'xss', 'command_injection', 'path_traversal', 'bad_request', 'empty_request', 'server_error'].includes(feature)) return 'danger'
  if (['sensitive_path', 'sensitive_path_probe', 'scanner_user_agent', 'high_404', 'connect_tunnel_probe', 'absolute_uri_proxy_scan', 'not_found_probe'].includes(feature)) return 'warning'
  if (feature === 'auth_probe') return 'info'
  return ''
}

onMounted(async () => {
  await loadSources()
  await loadData()
})
</script>

<style scoped>
.nginx-analysis-container {
  padding: 24px;
  background: #f5f7fa;
  min-height: 100vh;
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  margin-bottom: 20px;
}

.page-title-group {
  display: flex;
  align-items: center;
  gap: 14px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  border-radius: 8px;
  background: #111827;
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
}

.page-title-icon.danger {
  background: #7f1d1d;
}

.page-title {
  margin: 0;
  font-size: 24px;
  font-weight: 700;
  color: #111827;
}

.page-subtitle {
  margin: 4px 0 0;
  color: #6b7280;
  font-size: 14px;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  justify-content: flex-end;
}

.filter-source {
  width: 180px;
}

.filter-range {
  width: 360px;
}

.filter-threshold {
  width: 128px;
}

.black-button {
  background: #111827;
  border-color: #111827;
  color: #fff;
}

.black-button:hover {
  background: #374151;
  border-color: #374151;
  color: #fff;
}

.source-alert {
  margin-bottom: 16px;
}

.metric-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 14px;
  margin-bottom: 18px;
}

.metric-panel {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-height: 94px;
}

.metric-panel.warning {
  border-color: #f59e0b;
}

.metric-panel.danger {
  border-color: #dc2626;
}

.metric-label {
  color: #6b7280;
  font-size: 13px;
}

.metric-panel strong {
  font-size: 26px;
  color: #111827;
  line-height: 1.2;
}

.metric-panel small {
  color: #dc2626;
  font-weight: 600;
}

.content-section {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 18px;
  margin-bottom: 18px;
}

.section-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 14px;
}

.section-header h3 {
  margin: 0;
  font-size: 16px;
  color: #111827;
}

.split-section {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 18px;
}

.split-section .content-section {
  min-width: 0;
}

.feature-tag {
  margin-right: 6px;
  margin-bottom: 4px;
}

.task-title {
  margin: 18px 0 10px;
  font-size: 14px;
  font-weight: 600;
  color: #111827;
}

@media (max-width: 1100px) {
  .page-header {
    align-items: flex-start;
    flex-direction: column;
  }

  .header-actions {
    justify-content: flex-start;
  }

  .split-section {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 720px) {
  .nginx-analysis-container {
    padding: 16px;
  }

  .filter-source,
  .filter-range,
  .filter-threshold {
    width: 100%;
  }
}
</style>
