<template>
  <div class="incident-cluster-board" :class="{ 'is-compact': compact }">
    <!-- 1. 站点恢复完整性待核查提醒 -->
    <div v-if="recoveryList.length" class="recovery-section">
      <div v-for="rec in recoveryList" :key="rec.siteGatewayId" class="recovery-card">
        <div class="rec-head">
          <div class="rec-title-group">
            <span class="rec-badge">部分恢复待核查</span>
            <strong class="rec-title">{{ rec.summary }}</strong>
          </div>
          <el-button
            size="small"
            class="cluster-diagnose-btn"
            @click="openDiagnosis(rec.diagnosisTarget)"
          >
            <el-icon style="margin-right: 4px"><MagicStick /></el-icon>
            穿透核查站点
          </el-button>
        </div>
        <div class="residual-chips">
          <button
            v-for="item in rec.residuals"
            :key="item.hostId"
            type="button"
            class="residual-chip"
            :title="item.reason"
            @click="openDiagnosis({ scenario: 'host_incident', hostId: item.hostId })"
          >
            <span class="res-dot" />
            <span class="res-host">{{ item.hostName }} ({{ item.hostIp }})</span>
            <span class="res-reason">{{ item.reason }}</span>
          </button>
        </div>
      </div>
    </div>

    <!-- 2. 活跃拓扑事件簇列表 -->
    <div v-if="clusters.length" class="cluster-list">
      <div
        v-for="cl in clusters"
        :key="cl.clusterKey"
        class="cluster-card"
        :class="`is-${cl.severity}`"
      >
        <div class="cluster-top">
          <div class="cluster-meta">
            <span class="pattern-tag">{{ cl.patternLabel }}</span>
            <span class="sev-tag" :class="`is-${cl.severity}`">
              {{ cl.severity === 'critical' ? '紧急' : '预警' }}
            </span>
            <span class="cluster-time">{{ cl.startedAt }}</span>
          </div>
          <el-button
            size="small"
            class="cluster-diagnose-btn"
            @click="openDiagnosis(cl.diagnosisTarget)"
          >
            <el-icon style="margin-right: 4px"><MagicStick /></el-icon>
            AI 全链路研判
          </el-button>
        </div>

        <div class="cluster-title">{{ cl.title }}</div>
        <div class="cluster-summary">{{ cl.summary }}</div>

        <div class="cluster-stats-row">
          <span class="stat-pill">强因果收敛 {{ cl.strongCount }} 项</span>
          <span v-if="cl.independentCount > 0" class="stat-pill is-indep">
            并发独立异常 {{ cl.independentCount }} 项（未掩盖）
          </span>
          <el-button
            v-if="cl.members?.length"
            link
            size="small"
            class="expand-link"
            @click="toggleExpand(cl.clusterKey)"
          >
            {{ expandedKeys[cl.clusterKey] ? '收起关联明细 ▴' : `展开 ${cl.members.length} 条关联明细 ▾` }}
          </el-button>
        </div>

        <div v-if="expandedKeys[cl.clusterKey] && cl.members?.length" class="member-list">
          <div
            v-for="(m, idx) in cl.members"
            :key="`${m.source}-${m.recordId}-${idx}`"
            class="member-row"
            :class="{ 'is-independent': m.relationType === 'concurrent_independent' }"
          >
            <div class="member-left">
              <span class="rel-badge" :class="m.relationType">
                {{ m.relationType === 'concurrent_independent' ? '独立故障' : '强关联' }}
              </span>
              <span v-if="m.hostName" class="member-host">{{ m.hostName }} ({{ m.hostIp }})</span>
              <span class="member-title">{{ m.title }}</span>
            </div>
            <el-button
              v-if="m.hostId"
              link
              size="small"
              class="member-diag-link"
              @click="openDiagnosis({ scenario: 'host_incident', hostId: m.hostId, occurrenceKey: m.occurrenceKey })"
            >
              单机研判
            </el-button>
          </div>
        </div>
      </div>
    </div>

    <!-- 无活跃告警且无盲区风险时的清爽状态卡 -->
    <div v-else-if="!recoveryList.length && !subHealthRisks.length" class="empty-cluster-box">
      <div class="empty-title">当前无活跃拓扑异常簇与亚健康盲区隐患</div>
      <div class="empty-sub">跨站点网关、虚拟化母机、纳管主机水位与近期平台作业均运行平稳</div>
    </div>

    <!-- 无活跃告警但存在未告警亚健康盲区时的引导条 -->
    <div v-else-if="!recoveryList.length && subHealthRisks.length" class="calm-alert-strip">
      <span class="calm-dot" />
      <span>当前无已触发的活跃告警风暴；主动巡航发现 <strong>{{ subHealthTotal || subHealthRisks.length }}</strong> 项未告警亚健康或采集盲区隐患：</span>
    </div>

    <!-- 3. 亚健康与未告警盲区主动巡航面板 -->
    <div v-if="subHealthRisks.length && !compact" class="subhealth-section">
      <div v-if="clusters.length || recoveryList.length" class="subhealth-head">
        <span class="subhealth-title">亚健康与未告警盲区主动巡航</span>
        <span class="subhealth-count">共发现 {{ subHealthTotal || subHealthRisks.length }} 项潜在隐患</span>
      </div>

      <div class="subhealth-grid">
        <div
          v-for="risk in subHealthRisks"
          :key="risk.riskKey"
          class="subhealth-card"
          :class="`is-${risk.severity}`"
        >
          <div class="sh-card-top">
            <div class="sh-badges">
              <span class="sh-cat-tag">{{ risk.categoryLabel }}</span>
              <span class="sh-metric-badge" :class="`is-${risk.severity}`">{{ risk.metricBadge }}</span>
            </div>
            <div class="sh-actions">
              <button
                type="button"
                class="sh-btn is-chat"
                @click="handleChatDeepDive(risk.chatPrompt)"
              >
                对话深潜
              </button>
              <button
                type="button"
                class="sh-btn is-diag"
                @click="openDiagnosis(risk.diagnosisTarget)"
              >
                五层研判
              </button>
            </div>
          </div>
          <div class="sh-title">{{ risk.title }}</div>
          <div class="sh-detail">{{ risk.detail }}</div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { reactive } from 'vue'
import { MagicStick } from '@element-plus/icons-vue'
import type {
  DiagnosisTarget,
  RecoveryCompletenessCard,
  SubHealthRiskItem,
  TopologyIncidentCluster,
} from '@/api/aiops'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'

const props = withDefaults(
  defineProps<{
    clusters: TopologyIncidentCluster[]
    recoveryList?: RecoveryCompletenessCard[]
    subHealthRisks?: SubHealthRiskItem[]
    subHealthTotal?: number
    compact?: boolean
  }>(),
  {
    recoveryList: () => [],
    subHealthRisks: () => [],
    subHealthTotal: 0,
    compact: false,
  }
)

const emit = defineEmits<{
  (e: 'ask-chat', prompt: string): void
}>()

const drawerStore = useAIOpsDrawerStore()
const expandedKeys = reactive<Record<string, boolean>>({})

function toggleExpand(key: string) {
  expandedKeys[key] = !expandedKeys[key]
}

function openDiagnosis(target: DiagnosisTarget) {
  drawerStore.open(target)
}

function handleChatDeepDive(prompt: string) {
  if (props.compact) {
    drawerStore.openChatOnly(prompt)
  } else {
    emit('ask-chat', prompt)
  }
}
</script>

<style scoped>
.incident-cluster-board {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.recovery-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.recovery-card {
  padding: 12px 14px;
  border-radius: 10px;
  background: #fffbeb;
  border: 1px solid #fcd34d;
}

.rec-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}
.rec-title-group { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.rec-badge {
  padding: 2px 8px;
  border-radius: 5px;
  background: #f59e0b;
  color: #ffffff;
  font-size: 11.5px;
  font-weight: 600;
}
.rec-title { font-size: 13px; color: #78350f; }

.residual-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.residual-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 7px;
  border: 1px solid #fde68a;
  background: #ffffff;
  cursor: pointer;
  font-size: 12px;
  color: #0f172a;
}
.residual-chip:hover { border-color: #d97706; }
.res-dot { width: 6px; height: 6px; border-radius: 50%; background: #d97706; }
.res-host { font-weight: 600; }
.res-reason { color: #64748b; max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.empty-cluster-box {
  padding: 28px 16px;
  text-align: center;
  border-radius: 10px;
  border: 1px dashed #cbd5e1;
  background: #f8fafc;
}
.empty-title { font-size: 13.5px; font-weight: 600; color: #334155; }
.empty-sub { font-size: 12px; color: #64748b; margin-top: 4px; }

.calm-alert-strip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 13px;
  border-radius: 9px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 12.5px;
  color: #334155;
}
.calm-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #15803d;
  flex-shrink: 0;
}

.cluster-list { display: flex; flex-direction: column; gap: 10px; }
.cluster-card {
  padding: 13px 15px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  border-left: 4px solid #d97706;
}
.cluster-card.is-critical { border-left-color: #dc2626; }

.cluster-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}
.cluster-meta { display: flex; align-items: center; gap: 7px; }
.pattern-tag {
  padding: 2px 8px;
  border-radius: 5px;
  background: #f1f5f9;
  color: #334155;
  font-size: 11.5px;
  font-weight: 600;
}
.sev-tag {
  padding: 1px 7px;
  border-radius: 5px;
  font-size: 11.5px;
  font-weight: 600;
}
.sev-tag.is-critical { background: #fef2f2; color: #b91c1c; }
.sev-tag.is-warning { background: #fffbeb; color: #b45309; }
.cluster-time { font-size: 11.5px; color: #94a3b8; font-variant-numeric: tabular-nums; }

.cluster-diagnose-btn {
  background: #111827 !important;
  border-color: #111827 !important;
  color: #ffffff !important;
  border-radius: 7px;
  font-weight: 500;
}
.cluster-diagnose-btn:hover { background: #1f2937 !important; }

.cluster-title { font-size: 14px; font-weight: 600; color: #0f172a; margin-bottom: 4px; }
.cluster-summary { font-size: 12.5px; color: #475569; line-height: 1.5; }

.cluster-stats-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 9px;
}
.stat-pill {
  padding: 2px 8px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11.5px;
  font-weight: 500;
}
.stat-pill.is-indep {
  background: #fef2f2;
  color: #b91c1c;
  border: 1px solid #fecaca;
}
.expand-link { margin-left: auto; }

.member-list {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed #e2e8f0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.member-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 9px;
  border-radius: 6px;
  background: #f8fafc;
  font-size: 12px;
}
.member-row.is-independent {
  background: #fff8f8;
  border: 1px solid #fee2e2;
}
.member-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
  min-width: 0;
}
.rel-badge {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
  background: #e2e8f0;
  color: #334155;
}
.rel-badge.concurrent_independent {
  background: #fee2e2;
  color: #b91c1c;
}
.member-host { font-weight: 600; color: #0f172a; }
.member-title { color: #475569; }

/* 亚健康与未告警盲区主动巡航卡片 */
.subhealth-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-top: 4px;
}
.subhealth-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 6px;
}
.subhealth-title {
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}
.subhealth-count {
  font-size: 12px;
  color: #64748b;
}
.subhealth-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(310px, 1fr));
  gap: 10px;
}
.subhealth-card {
  padding: 11px 14px;
  border-radius: 9px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  border-left: 3px solid #d97706;
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.subhealth-card.is-critical {
  border-left-color: #b91c1c;
}
.sh-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.sh-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.sh-cat-tag {
  padding: 1.5px 7px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11px;
  font-weight: 600;
}
.sh-metric-badge {
  padding: 1.5px 7px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.sh-metric-badge.is-critical {
  background: #fee2e2;
  color: #b91c1c;
}
.sh-metric-badge.is-warning {
  background: #fef3c7;
  color: #b45309;
}
.sh-actions {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
}
.sh-btn {
  padding: 3px 8px;
  border-radius: 5px;
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #1e293b;
  transition: all 0.15s;
}
.sh-btn.is-chat {
  border-color: #ebd594;
  background: #fffcf2;
  color: #7c580b;
}
.sh-btn.is-chat:hover {
  background: #111827;
  border-color: #111827;
  color: #fde68a;
}
.sh-btn.is-diag:hover {
  border-color: #0f172a;
  color: #0f172a;
}
.sh-title {
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}
.sh-detail {
  font-size: 12px;
  color: #64748b;
  line-height: 1.5;
}

.incident-cluster-board.is-compact .cluster-card {
  padding: 10px 12px;
}
</style>
