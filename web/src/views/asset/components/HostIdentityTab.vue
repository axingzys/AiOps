<template>
  <div class="identity-tab">
    <section class="identity-summary-card">
      <div class="identity-main">
        <div class="identity-icon" :class="`identity-${machineType}`">
          <el-icon v-if="machineType === 'physical'"><DataBoard /></el-icon>
          <el-icon v-else-if="machineType === 'virtual'"><CopyDocument /></el-icon>
          <el-icon v-else><QuestionFilled /></el-icon>
        </div>
        <div class="identity-copy">
          <span class="eyebrow">当前判定</span>
          <div class="identity-title-line">
            <h2>{{ machineTypeText }}</h2>
            <el-tag :type="stateTagType" effect="plain" size="small">{{ stateText }}</el-tag>
          </div>
          <p>{{ host?.machineTypeSourceText || '尚未获得识别来源' }} · 可信度 {{ confidenceText }}</p>
        </div>
      </div>

      <div class="identity-actions">
        <el-button v-if="canDetect" :loading="detecting" @click="emit('detect')">重新识别</el-button>
        <el-button v-if="canEdit" type="primary" plain @click="emit('confirm')">人工确认</el-button>
        <el-button v-if="canEdit && host?.machineTypeLocked" type="warning" plain @click="emit('restore')">恢复自动</el-button>
      </div>
    </section>

    <el-alert
      v-if="host?.machineTypeConflict"
      :title="host.machineTypeConflictMessage || '最新自动识别证据与当前人工判定冲突'"
      type="error"
      :closable="false"
      show-icon
    />

    <section class="evidence-card">
      <div class="section-heading">
        <div>
          <h2>当前判定证据</h2>
          <p>来自 Agent、云平台或虚拟化平台的最近一次有效信号</p>
        </div>
        <span class="detected-time">最近识别 {{ host?.machineTypeDetectedAt || '-' }}</span>
      </div>
      <div v-if="evidenceItems.length" class="evidence-grid">
        <div v-for="item in evidenceItems" :key="item.label" class="evidence-item">
          <span>{{ item.label }}</span>
          <strong>{{ item.value }}</strong>
        </div>
      </div>
      <el-empty v-else description="暂无结构化判定证据" :image-size="58" />
    </section>

    <section class="history-card">
      <div class="section-heading">
        <div>
          <h2>识别记录</h2>
          <p>保留自动判定、人工锁定及冲突事件</p>
        </div>
        <span class="event-count">{{ events.length }} 条记录</span>
      </div>

      <div v-loading="loading" class="history-body">
        <el-empty v-if="!events.length && !loading" description="暂无识别记录" :image-size="62" />
        <el-timeline v-else>
          <el-timeline-item
            v-for="event in events"
            :key="event.id"
            :timestamp="event.observedAt"
            :type="event.conflict ? 'danger' : (event.applied ? 'success' : 'info')"
            placement="top"
          >
            <article class="event-card">
              <div class="event-head">
                <div class="event-tags">
                  <el-tag size="small" :type="event.machineType === 'physical' ? 'primary' : (event.machineType === 'virtual' ? 'warning' : 'info')">
                    {{ event.machineTypeText || event.machineType }}
                  </el-tag>
                  <span>{{ event.sourceText || event.source }}</span>
                  <strong>{{ event.confidence || 0 }}%</strong>
                </div>
                <el-tag v-if="event.conflict" size="small" type="danger">冲突</el-tag>
                <el-tag v-else-if="event.applied" size="small" type="success">已采用</el-tag>
                <el-tag v-else size="small" type="info">仅留档</el-tag>
              </div>
              <p v-if="event.decisionReason">{{ event.decisionReason }}</p>
              <div v-if="formatEvidence(event.evidence)" class="event-evidence">{{ formatEvidence(event.evidence) }}</div>
            </article>
          </el-timeline-item>
        </el-timeline>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { CopyDocument, DataBoard, QuestionFilled } from '@element-plus/icons-vue'
import type { HostMachineIdentityEvent } from '@/api/host'

const props = withDefaults(defineProps<{
  host?: any
  events?: HostMachineIdentityEvent[]
  loading?: boolean
  detecting?: boolean
  canDetect?: boolean
  canEdit?: boolean
}>(), {
  host: null,
  events: () => [],
  loading: false,
  detecting: false,
  canDetect: false,
  canEdit: false
})

const emit = defineEmits<{
  (event: 'detect'): void
  (event: 'confirm'): void
  (event: 'restore'): void
}>()

const machineType = computed<'physical' | 'virtual' | 'unknown'>(() => {
  if (props.host?.machineType === 'physical' || props.host?.machineType === 'virtual') return props.host.machineType
  return 'unknown'
})

const machineTypeText = computed(() => {
  if (props.host?.machineTypeText) return props.host.machineTypeText
  if (machineType.value === 'physical') return '物理机'
  if (machineType.value === 'virtual') return '虚拟机'
  return '待识别'
})

const confidenceText = computed(() => props.host?.machineTypeConfidence ? `${props.host.machineTypeConfidence}%` : '-')

const stateText = computed(() => {
  if (props.host?.machineTypeConflict) return '存在冲突'
  if (props.host?.machineTypeLocked) return '人工锁定'
  return '自动判定'
})

const stateTagType = computed(() => {
  if (props.host?.machineTypeConflict) return 'danger'
  if (props.host?.machineTypeLocked) return 'warning'
  return 'success'
})

const normalizeEvidence = (evidence: Record<string, any> | undefined) => {
  if (!evidence || typeof evidence !== 'object') return {}
  return evidence.details && typeof evidence.details === 'object' ? evidence.details : evidence
}

const evidenceItems = computed(() => {
  const details = normalizeEvidence(props.host?.machineTypeEvidence)
  const items: Array<{ label: string; value: string }> = []
  const mappings = [
    ['判定原因', details.reason],
    ['平台', details.provider],
    ['实例规格', details.instanceType],
    ['虚拟化角色', details.role],
    ['管理 IP', details.managementIp],
    ['DMI 厂商', details.dmiSystemVendor || details.systemVendor],
    ['DMI 产品', details.dmiProductName || details.productName],
    ['机箱类型', details.dmiChassisType || details.chassisType]
  ]
  for (const [label, value] of mappings) {
    if (value !== undefined && value !== null && value !== '') items.push({ label: String(label), value: String(value) })
  }
  if (Array.isArray(details.signals)) {
    details.signals.slice(0, 6).forEach((signal: any) => {
      items.push({ label: signal.key || 'Signal', value: String(signal.value ?? '-') })
    })
  }
  return items
})

const formatEvidence = (evidence: Record<string, any> | undefined) => {
  const details = normalizeEvidence(evidence)
  const parts: string[] = []
  if (details.reason) parts.push(String(details.reason))
  if (details.provider) parts.push(`平台 ${details.provider}`)
  if (details.instanceType) parts.push(`规格 ${details.instanceType}`)
  if (details.managementIp) parts.push(`管理 IP ${details.managementIp}`)
  if (Array.isArray(details.signals)) {
    parts.push(...details.signals.slice(0, 3).map((item: any) => `${item.key || 'signal'}=${item.value || '-'}`))
  }
  return parts.join(' · ')
}
</script>

<style scoped>
.identity-tab {
  display: flex;
  flex-direction: column;
  gap: 16px;
  container-type: inline-size;
}

.identity-summary-card,
.evidence-card,
.history-card {
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #fff;
}

.identity-summary-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 18px;
}

.identity-main,
.identity-title-line,
.identity-actions,
.event-head,
.event-tags {
  display: flex;
  align-items: center;
}

.identity-main {
  gap: 14px;
  min-width: 0;
}

.identity-icon {
  display: flex;
  width: 52px;
  height: 52px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 12px;
  font-size: 24px;
}

.identity-physical {
  color: #2563eb;
  background: #eff6ff;
}

.identity-virtual {
  color: #7c3aed;
  background: #f5f3ff;
}

.identity-unknown {
  color: #64748b;
  background: #f1f5f9;
}

.identity-copy {
  min-width: 0;
}

.eyebrow {
  color: #94a3b8;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
}

.identity-title-line {
  gap: 10px;
  margin-top: 3px;
}

.identity-title-line h2 {
  margin: 0;
  color: #0f172a;
  font-size: 24px;
}

.identity-copy p {
  margin: 4px 0 0;
  color: #64748b;
  font-size: 12px;
}

.identity-actions {
  flex: 0 0 auto;
  gap: 8px;
}

.identity-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.section-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  min-height: 64px;
  padding: 13px 16px;
  border-bottom: 1px solid #eef2f7;
}

.section-heading h2 {
  margin: 0;
  color: #0f172a;
  font-size: 15px;
}

.section-heading p {
  margin: 3px 0 0;
  color: #94a3b8;
  font-size: 11px;
}

.detected-time,
.event-count {
  flex: 0 0 auto;
  color: #64748b;
  font-size: 12px;
}

.evidence-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  padding: 16px;
}

.evidence-item {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 5px;
  padding: 11px 12px;
  border-radius: 8px;
  background: #f8fafc;
}

.evidence-item span {
  color: #94a3b8;
  font-size: 11px;
}

.evidence-item strong {
  overflow-wrap: anywhere;
  color: #334155;
  font-size: 13px;
  font-weight: 600;
}

.history-body {
  min-height: 160px;
  padding: 18px 20px 2px;
}

.event-card {
  padding: 11px 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.event-head {
  justify-content: space-between;
  gap: 12px;
}

.event-tags {
  flex-wrap: wrap;
  gap: 8px;
  color: #475569;
  font-size: 12px;
}

.event-tags strong {
  color: #0f172a;
}

.event-card p,
.event-evidence {
  margin: 8px 0 0;
  color: #475569;
  font-size: 12px;
  line-height: 1.55;
}

.event-evidence {
  padding: 7px 9px;
  border-radius: 6px;
  color: #64748b;
  background: #f8fafc;
}

@container (max-width: 760px) {
  .identity-summary-card,
  .section-heading {
    align-items: flex-start;
    flex-direction: column;
  }

  .identity-actions {
    width: 100%;
    flex-wrap: wrap;
  }

  .evidence-grid {
    grid-template-columns: 1fr;
  }
}
</style>
