<template>
  <div class="overview-tab">
    <div class="attention-strip" :class="attentionItems.length ? 'has-attention' : 'is-healthy'">
      <div class="attention-copy">
        <el-icon><WarningFilled v-if="attentionItems.length" /><CircleCheckFilled v-else /></el-icon>
        <div>
          <strong>{{ attentionItems.length ? '需要关注' : host?.status === 1 ? '当前状态正常' : '等待采集' }}</strong>
          <span>{{ attentionSummary }}</span>
        </div>
      </div>
      <div v-if="attentionItems.length" class="attention-tags">
        <span v-for="item in attentionItems" :key="item.label" class="attention-tag" :class="`is-${item.tone}`">
          {{ item.label }}
        </span>
      </div>
    </div>

    <section class="metric-grid" aria-label="主机核心指标">
      <article v-for="metric in metrics" :key="metric.key" class="metric-card" :class="[`metric-${metric.tone}`, { 'metric-agent': metric.key === 'agent' }]">
        <div class="metric-card-topline">
          <span class="metric-icon"><el-icon><component :is="metric.icon" /></el-icon></span>
          <span class="metric-label">{{ metric.label }}</span>
          <strong>{{ metric.value }}</strong>
        </div>
        <div class="metric-meta">{{ metric.meta }}</div>
        <el-progress
          v-if="metric.percent !== null"
          :percentage="metric.percent"
          :stroke-width="5"
          :show-text="false"
          :color="metric.color"
        />
        <div v-else class="metric-status-line" :class="metric.tone"></div>
      </article>
    </section>
    <p v-if="host?.status !== 1 && host?.lastCollectAt" class="historical-metrics">
      资源数据采集于 {{ host.lastCollectAt }}
    </p>

    <div class="overview-layout">
      <section class="surface-card host-profile-card">
        <div class="surface-header">
          <div>
            <h2>主机档案</h2>
            <p>资产属性、连接方式与系统配置</p>
          </div>
          <el-tag size="small" effect="plain">{{ host?.type === 'cloud' ? (host?.cloudProviderText || '云主机') : '自建主机' }}</el-tag>
        </div>

        <div class="profile-section">
          <h3>资产信息</h3>
          <dl class="detail-grid">
            <div v-for="item in assetDetails" :key="item.label" class="detail-item">
              <dt>{{ item.label }}</dt>
              <dd :class="{ mono: item.mono }">{{ item.value }}</dd>
            </div>
          </dl>
        </div>

        <div class="profile-section">
          <h3>系统信息</h3>
          <dl class="detail-grid">
            <div v-for="item in systemDetails" :key="item.label" class="detail-item">
              <dt>{{ item.label }}</dt>
              <dd :class="{ mono: item.mono }">{{ item.value }}</dd>
            </div>
          </dl>
        </div>

        <div v-if="host?.tags?.length" class="profile-section compact-section">
          <h3>标签</h3>
          <div class="tag-list">
            <el-tag v-for="tag in host.tags" :key="tag" size="small" effect="plain">{{ tag }}</el-tag>
          </div>
        </div>
      </section>

      <aside class="overview-aside">
        <section class="surface-card inspection-card">
          <div class="surface-header compact-header">
            <div>
              <h2>最近巡检</h2>
              <p>{{ inspectionTime }}</p>
            </div>
            <span class="inspection-badge" :class="inspectionTone">{{ riskLevelText }}</span>
          </div>
          <template v-if="latestInspection">
            <div class="inspection-facts">
              <div><span>风险等级</span><strong>{{ riskLevelText }}</strong></div>
              <div><span>风险项</span><strong>{{ latestInspection.findingTotal || 0 }}</strong></div>
              <div><span>巡检状态</span><strong>{{ inspectionStatusText }}</strong></div>
              <div><span>模式</span><strong>{{ latestInspection.collectMode || '-' }}</strong></div>
            </div>
            <div class="card-actions">
              <el-button size="small" type="primary" plain @click="emit('run-inspection')">重新巡检</el-button>
              <el-button size="small" @click="emit('open-inspection')">查看报告</el-button>
              <el-button size="small" text @click="emit('open-history')">历史记录</el-button>
            </div>
          </template>
          <el-empty v-else description="暂无巡检报告" :image-size="54">
            <el-button size="small" type="primary" @click="emit('run-inspection')">立即巡检</el-button>
          </el-empty>
        </section>

        <section class="surface-card identity-card">
          <div class="surface-header compact-header">
            <div>
              <h2>机器识别</h2>
              <p>{{ host?.machineTypeSourceText || '尚未识别' }}</p>
            </div>
            <el-tag :type="host?.machineTypeConflict ? 'danger' : (host?.machineTypeLocked ? 'warning' : 'success')" size="small" effect="plain">
              {{ host?.machineTypeConflict ? '存在冲突' : (host?.machineTypeLocked ? '人工锁定' : '自动判定') }}
            </el-tag>
          </div>
          <div class="identity-result">
            <strong>{{ machineTypeText }}</strong>
            <span>可信度 {{ host?.machineTypeConfidence ? `${host.machineTypeConfidence}%` : '-' }}</span>
          </div>
          <el-progress
            :percentage="normalizePercent(host?.machineTypeConfidence)"
            :stroke-width="7"
            :show-text="false"
            :color="host?.machineTypeConflict ? '#dc2626' : '#2563eb'"
          />
          <button type="button" class="detail-link" @click="emit('open-identity')">查看判定证据与历史 →</button>
        </section>

        <section v-if="host?.credential" class="surface-card credential-card">
          <div class="surface-header compact-header">
            <div>
              <h2>认证信息</h2>
              <p>仅展示凭证引用，不暴露敏感内容</p>
            </div>
          </div>
          <dl class="compact-list">
            <div><dt>凭证名称</dt><dd>{{ host.credential.name || '-' }}</dd></div>
            <div><dt>认证方式</dt><dd>{{ host.credential.typeText || '-' }}</dd></div>
            <div v-if="host.credential.username"><dt>用户名</dt><dd>{{ host.credential.username }}</dd></div>
          </dl>
        </section>

        <section v-if="host?.description" class="surface-card note-card">
          <div class="surface-header compact-header"><div><h2>备注</h2></div></div>
          <p class="note-content">{{ host.description }}</p>
        </section>
      </aside>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import {
  CircleCheckFilled,
  Coin,
  Connection,
  Cpu,
  DataLine,
  DocumentChecked,
  WarningFilled
} from '@element-plus/icons-vue'

const props = withDefaults(defineProps<{
  host?: any
  latestInspection?: any
}>(), {
  host: null,
  latestInspection: null
})

const emit = defineEmits<{
  (event: 'run-inspection'): void
  (event: 'open-inspection'): void
  (event: 'open-history'): void
  (event: 'open-identity'): void
}>()

const normalizePercent = (value: unknown) => {
  const number = Number(value)
  if (!Number.isFinite(number)) return 0
  return Math.min(100, Math.max(0, Number(number.toFixed(1))))
}

const formatBytes = (value: unknown) => {
  const number = Number(value)
  if (!Number.isFinite(number) || number <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = number
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 ? 0 : 1)} ${units[index]}`
}

const toneForUsage = (value: unknown) => {
  const number = normalizePercent(value)
  if (number >= 90) return 'danger'
  if (number >= 70) return 'warning'
  return 'normal'
}

const colorForTone = (tone: string) => {
  if (tone === 'danger') return '#ef4444'
  if (tone === 'warning') return '#f59e0b'
  return '#22c55e'
}

const attentionItems = computed(() => {
  const items: Array<{ label: string; tone: 'danger' | 'warning' }> = []
  const checks = props.host?.status === 1 ? [
    { label: 'CPU', value: props.host?.cpuUsage },
    { label: '内存', value: props.host?.memoryUsage },
    { label: '磁盘', value: props.host?.diskUsage }
  ] : []
  for (const check of checks) {
    const value = normalizePercent(check.value)
    if (value >= 90) items.push({ label: `${check.label} ${value}%`, tone: 'danger' })
    else if (value >= 70) items.push({ label: `${check.label} ${value}%`, tone: 'warning' })
  }
  if (props.host?.status === 0) {
    items.unshift({ label: props.host.selfGateway ? '本机采集超时' : '主机离线', tone: 'danger' })
  } else if (props.host?.status === -1) {
    const label = props.host.selfGateway ? props.host.statusText : '采集状态未知'
    items.unshift({ label, tone: 'warning' })
  }
  if (props.latestInspection?.riskLevel === 'critical' || props.latestInspection?.riskLevel === 'high') {
    items.push({ label: `巡检${riskLevelText.value}`, tone: 'danger' })
  }
  return items
})

const attentionSummary = computed(() => {
  if (!attentionItems.value.length) return '核心资源与连接状态暂未发现明显异常'
  return `发现 ${attentionItems.value.length} 项需要处理的状态，建议优先查看严重项`
})

const metrics = computed(() => {
  const cpuTone = toneForUsage(props.host?.cpuUsage)
  const memoryTone = toneForUsage(props.host?.memoryUsage)
  const diskTone = toneForUsage(props.host?.diskUsage)
  const inspectionMetricTone = inspectionTone.value === 'is-danger' ? 'danger' : inspectionTone.value === 'is-warning' ? 'warning' : 'normal'
  const gateway = props.host?.selfGateway
  const lastReportAt = gateway?.lastReportAt || props.host?.agentLastReportAt
  const agentTone = gateway ? (props.host.status === 1 ? 'normal' : 'warning') : (lastReportAt ? 'normal' : 'warning')
  return [
    {
      key: 'inspection', label: '巡检风险', icon: DocumentChecked, value: riskLevelText.value,
      meta: props.latestInspection ? `发现 ${props.latestInspection.findingTotal || 0} 项异常` : '暂无巡检报告', percent: null,
      tone: inspectionMetricTone, color: colorForTone(inspectionMetricTone)
    },
    {
      key: 'cpu', label: 'CPU', icon: Cpu, value: `${normalizePercent(props.host?.cpuUsage)}%`,
      meta: `${props.host?.cpuCores || '-'} 核`, percent: normalizePercent(props.host?.cpuUsage), tone: cpuTone, color: colorForTone(cpuTone)
    },
    {
      key: 'memory', label: '内存', icon: DataLine, value: `${normalizePercent(props.host?.memoryUsage)}%`,
      meta: `${formatBytes(props.host?.memoryUsed)} / ${formatBytes(props.host?.memoryTotal)}`,
      percent: normalizePercent(props.host?.memoryUsage), tone: memoryTone, color: colorForTone(memoryTone)
    },
    {
      key: 'disk', label: '本地磁盘', icon: Coin, value: `${normalizePercent(props.host?.diskUsage)}%`,
      meta: `${formatBytes(props.host?.diskUsed)} / ${formatBytes(props.host?.diskTotal)}`,
      percent: normalizePercent(props.host?.diskUsage), tone: diskTone, color: colorForTone(diskTone)
    },
    {
      key: 'agent', label: gateway ? '网关自采集' : 'Agent', icon: Connection,
      value: gateway ? props.host.collectStatusText : props.host?.agentVersion || '未安装',
      meta: lastReportAt ? `上报 ${lastReportAt}` : '暂无上报记录',
      percent: null, tone: agentTone, color: colorForTone(agentTone)
    }
  ]
})

const assetDetails = computed(() => [
  { label: '资源形态', value: machineTypeText.value },
  { label: '资源来源', value: props.host?.type === 'cloud' ? (props.host?.cloudProviderText || '云主机') : '自建主机' },
  { label: props.host?.selfGateway ? '采集方式' : '管理方式', value: props.host?.managementModeText || '-' },
  { label: 'SSH 用户', value: props.host?.sshUser || '-', mono: true },
  { label: '内网 IP', value: props.host?.primaryPrivateIp || '-', mono: true },
  { label: '公网 IP', value: props.host?.primaryPublicIp || '-', mono: true },
  { label: '最近连接', value: props.host?.lastSeen || '未连接' },
  { label: '创建时间', value: props.host?.createTime || '-' }
])

const systemDetails = computed(() => [
  { label: '操作系统', value: props.host?.os || '-' },
  { label: '内核版本', value: props.host?.kernel || '-', mono: true },
  { label: '系统架构', value: props.host?.arch || '-' },
  { label: '主机名', value: props.host?.hostname || '-', mono: true },
  props.host?.selfGateway
    ? { label: '站点网关', value: props.host.selfGateway.name }
    : { label: 'Agent 版本', value: props.host?.agentVersion || '-' },
  { label: '最后上报', value: props.host?.selfGateway?.lastReportAt || props.host?.agentLastReportAt || '-' }
])

const machineTypeText = computed(() => {
  if (props.host?.machineTypeText) return props.host.machineTypeText
  if (props.host?.machineType === 'physical') return '物理机'
  if (props.host?.machineType === 'virtual') return '虚拟机'
  return '待识别'
})

const riskLevelText = computed(() => {
  const report = props.latestInspection
  if (!report) return '未巡检'
  if (['pending', 'running'].includes(report.status)) return '待评估'
  if (report.riskLevel === 'low' && report.dataSourceStatus !== 'ok') return '待核实'
  const map: Record<string, string> = { low: '低风险', medium: '中风险', high: '高风险', critical: '严重', unknown: '待核实' }
  return map[report.riskLevel] || '待核实'
})

const inspectionStatusText = computed(() => {
  const map: Record<string, string> = {
    pending: '等待中', running: '巡检中', success: '成功', partial_failed: '部分失败', failed: '失败', timeout: '超时'
  }
  return map[props.latestInspection?.status] || props.latestInspection?.status || '-'
})

const inspectionTime = computed(() => props.latestInspection?.generatedAt || props.latestInspection?.createdAt || '暂无报告')

const inspectionTone = computed(() => {
  if (!props.latestInspection || ['pending', 'running'].includes(props.latestInspection.status)) return 'is-neutral'
  if (['high', 'critical'].includes(props.latestInspection.riskLevel)) return 'is-danger'
  if (props.latestInspection.riskLevel === 'medium') return 'is-warning'
  return props.latestInspection.riskLevel === 'low' && props.latestInspection.dataSourceStatus === 'ok' ? 'is-normal' : 'is-neutral'
})
</script>

<style scoped>
.overview-tab {
  display: flex;
  flex-direction: column;
  gap: 16px;
  container-type: inline-size;
}

.historical-metrics {
  margin: -6px 0 0;
  color: #64748b;
  font-size: 12px;
}

.attention-strip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  min-height: 58px;
  padding: 10px 14px;
  border: 1px solid;
  border-radius: 10px;
}

.attention-strip.has-attention {
  border-color: #fed7aa;
  background: #fffaf0;
}

.attention-strip.is-healthy {
  border-color: #bbf7d0;
  background: #f0fdf4;
}

.attention-copy {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.attention-copy > .el-icon {
  flex: 0 0 auto;
  color: #d97706;
  font-size: 20px;
}

.is-healthy .attention-copy > .el-icon {
  color: #16a34a;
}

.attention-copy div {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.attention-copy strong {
  color: #1e293b;
  font-size: 14px;
}

.attention-copy span {
  color: #64748b;
  font-size: 12px;
}

.attention-tags,
.tag-list,
.card-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.attention-tag {
  padding: 4px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}

.attention-tag.is-danger {
  color: #b91c1c;
  background: #fee2e2;
}

.attention-tag.is-warning {
  color: #b45309;
  background: #fef3c7;
}

.metric-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr)) minmax(240px, 1fr);
  gap: 12px;
}

.metric-card {
  min-width: 0;
  padding: 13px 14px;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #fff;
}

.metric-card-topline {
  display: grid;
  grid-template-columns: 26px minmax(0, 1fr) auto;
  align-items: center;
  gap: 7px;
}

.metric-icon {
  display: inline-flex;
  width: 26px;
  height: 26px;
  align-items: center;
  justify-content: center;
  border-radius: 7px;
  color: #2563eb;
  background: #eff6ff;
}

.metric-label {
  overflow: hidden;
  color: #475569;
  font-size: 12px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-card-topline strong {
  max-width: 110px;
  overflow: hidden;
  color: #0f172a;
  font-size: 17px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-agent .metric-card-topline {
  grid-template-columns: 26px auto minmax(0, 1fr);
}

.metric-agent .metric-card-topline strong {
  min-width: 0;
  max-width: none;
  overflow: visible;
  font-size: 14px;
  text-align: left;
  white-space: nowrap;
}

.metric-meta {
  min-height: 18px;
  margin: 8px 0 7px;
  overflow: hidden;
  color: #64748b;
  font-size: 11px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.metric-status-line {
  height: 5px;
  border-radius: 999px;
  background: #22c55e;
}

.metric-status-line.warning {
  background: #f59e0b;
}

.metric-status-line.danger {
  background: #ef4444;
}

.overview-layout {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(300px, 0.9fr);
  align-items: start;
  gap: 16px;
}

.overview-aside {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 16px;
}

.surface-card {
  min-width: 0;
  overflow: hidden;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #fff;
}

.surface-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 58px;
  padding: 12px 16px;
  border-bottom: 1px solid #eef2f7;
}

.surface-header h2,
.profile-section h3 {
  margin: 0;
  color: #0f172a;
  font-weight: 700;
}

.surface-header h2 {
  font-size: 15px;
}

.surface-header p {
  margin: 3px 0 0;
  color: #94a3b8;
  font-size: 11px;
}

.compact-header {
  align-items: flex-start;
}

.profile-section {
  padding: 15px 16px;
  border-bottom: 1px solid #f1f5f9;
}

.profile-section:last-child {
  border-bottom: 0;
}

.profile-section h3 {
  margin-bottom: 12px;
  color: #475569;
  font-size: 12px;
  text-transform: uppercase;
}

.detail-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 28px;
  margin: 0;
}

.detail-item {
  display: grid;
  grid-template-columns: 88px minmax(0, 1fr);
  gap: 12px;
  align-items: center;
  min-height: 42px;
  border-bottom: 1px dashed #edf2f7;
}

.detail-item dt,
.detail-item dd {
  margin: 0;
  font-size: 13px;
}

.detail-item dt {
  color: #94a3b8;
}

.detail-item dd {
  min-width: 0;
  overflow-wrap: anywhere;
  color: #334155;
  font-weight: 500;
}

.detail-item dd.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}

.compact-section {
  padding-bottom: 16px;
}

.inspection-badge {
  display: inline-flex;
  width: 44px;
  height: 44px;
  align-items: center;
  justify-content: center;
  border-radius: 10px;
  color: #334155;
  background: #f1f5f9;
  font-size: 20px;
  font-weight: 800;
}

.inspection-badge.is-normal {
  color: #15803d;
  background: #dcfce7;
}

.inspection-badge.is-warning {
  color: #b45309;
  background: #fef3c7;
}

.inspection-badge.is-danger {
  color: #b91c1c;
  background: #fee2e2;
}

.inspection-facts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  padding: 14px 16px 8px;
}

.inspection-facts > div {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.inspection-facts span,
.compact-list dt {
  color: #94a3b8;
  font-size: 11px;
}

.inspection-facts strong,
.compact-list dd {
  color: #334155;
  font-size: 13px;
  font-weight: 600;
}

.card-actions {
  padding: 10px 16px 14px;
}

.card-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.identity-result {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px 10px;
}

.identity-result strong {
  color: #0f172a;
  font-size: 22px;
}

.identity-result span {
  color: #64748b;
  font-size: 12px;
}

.identity-card :deep(.el-progress) {
  margin: 0 16px;
}

.detail-link {
  appearance: none;
  margin: 10px 16px 14px;
  padding: 0;
  border: 0;
  color: #2563eb;
  background: transparent;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.compact-list {
  margin: 0;
  padding: 8px 16px 14px;
}

.compact-list > div {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 8px 0;
  border-bottom: 1px dashed #edf2f7;
}

.compact-list > div:last-child {
  border-bottom: 0;
}

.compact-list dt,
.compact-list dd {
  margin: 0;
}

.note-content {
  margin: 0;
  padding: 14px 16px;
  color: #475569;
  font-size: 13px;
  line-height: 1.65;
  white-space: pre-wrap;
}

@container (max-width: 1040px) {
  .metric-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@container (max-width: 920px) {
  .overview-layout {
    grid-template-columns: 1fr;
  }
}

@container (max-width: 740px) {
  .metric-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@container (max-width: 680px) {
  .attention-strip {
    align-items: flex-start;
    flex-direction: column;
  }

  .metric-grid,
  .detail-grid {
    grid-template-columns: 1fr;
  }
}
.inspection-badge { width: auto; height: auto; min-height: 32px; min-width: 52px; padding: 6px 10px; border-radius: 6px; font-size: 14px; }
</style>
