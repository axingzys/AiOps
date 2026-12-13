<template>
  <div class="nd-workbench-chrome">
    <header class="nd-header">
      <div class="nd-heading">
        <el-button
          class="nd-back-btn"
          text
          circle
          :aria-label="backLabel"
          :title="backLabel"
          @click="emit('back')"
        >
          <el-icon><ArrowLeft /></el-icon>
        </el-button>

        <div class="nd-avatar" :class="`nd-avatar--${deviceType || 'switch'}`" aria-hidden="true">
          <el-icon v-if="deviceType === 'firewall'"><Lock /></el-icon>
          <el-icon v-else-if="deviceType === 'router'"><Connection /></el-icon>
          <el-icon v-else><Operation /></el-icon>
        </div>

        <div class="nd-copy">
          <div class="nd-title-row">
            <h1>{{ name || '网络设备详情' }}</h1>
            <span v-if="deviceType" class="nd-type-chip" :class="`is-${deviceType}`">
              {{ deviceTypeLabels[deviceType] }}
            </span>
            <span v-if="monitorStatus" class="nd-status-pill" :class="`tone-${collectionTone[monitorStatus]}`">
              <span class="nd-dot" />
              {{ collectionLabel[monitorStatus] }}
            </span>
            <span
              v-if="configConsistent === false"
              class="nd-status-pill tone-warning"
              title="运行配置与下次启动配置不一致，建议在设备上保存配置"
            >
              存在未保存变更
            </span>
            <span
              v-else-if="configConsistent === true"
              class="nd-status-pill tone-success"
            >
              配置已保存
            </span>
            <span
              v-if="hrpSummary"
              class="nd-status-pill tone-info"
              :title="`双机热备 (HRP): ${hrpSummary}`"
            >
              HRP · {{ hrpSummary }}
            </span>
            <span
              v-if="certExpiringSoon"
              class="nd-status-pill"
              :class="(certificate?.daysRemaining ?? 99) <= 7 ? 'tone-danger' : 'tone-warning'"
            >
              证书剩余 {{ certificate?.daysRemaining }} 天
            </span>
          </div>

          <div class="nd-meta-row">
            <span v-if="address" class="nd-endpoint-group">
              <code class="nd-endpoint">{{ address }}</code>
              <button
                type="button"
                class="nd-inline-action"
                title="复制管理地址"
                aria-label="复制管理地址"
                @click="copyAddress"
              >
                <el-icon><CopyDocument /></el-icon>
              </button>
              <a
                v-if="consoleUrl"
                :href="consoleUrl"
                target="_blank"
                rel="noopener noreferrer"
                class="nd-inline-action"
                title="新窗口打开设备 Web 控制台"
                aria-label="新窗口打开设备 Web 控制台"
              >
                <el-icon><TopRight /></el-icon>
              </a>
            </span>

            <template v-if="modelSummary">
              <span class="nd-sep" aria-hidden="true" />
              <span class="nd-meta-item" :title="modelSummary">{{ modelSummary }}</span>
            </template>

            <template v-if="health?.uptimeTicks != null">
              <span class="nd-sep nd-optional" aria-hidden="true" />
              <span class="nd-meta-item nd-optional">运行 {{ formatUptimeTicks(health.uptimeTicks) }}</span>
            </template>

            <template v-if="credentialName">
              <span class="nd-sep nd-optional" aria-hidden="true" />
              <span class="nd-meta-item nd-optional">凭据：{{ credentialName }}</span>
            </template>

            <template v-if="lastSuccessAt">
              <span class="nd-sep nd-optional" aria-hidden="true" />
              <span class="nd-meta-item nd-optional">采样 {{ timeText(lastSuccessAt) }}</span>
            </template>
          </div>
        </div>
      </div>

      <div class="nd-actions">
        <el-button :icon="Refresh" :loading="refreshing" @click="emit('refresh')">刷新</el-button>
        <el-button
          v-if="canInspect && deviceType === 'firewall'"
          :loading="inspecting"
          @click="emit('inspect')"
        >
          立即巡检
        </el-button>
        <el-button
          v-if="consoleUrl"
          @click="openConsole"
        >
          打开控制台
        </el-button>
        <el-button
          v-if="activeTab !== 'settings' && hasSettingsTab"
          class="asset-primary-action"
          :icon="Setting"
          @click="emit('open-settings')"
        >
          编辑设置
        </el-button>
      </div>
    </header>

    <nav class="nd-tabs" role="tablist" aria-label="网络设备工作台页签">
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        role="tab"
        :aria-selected="activeTab === tab.key"
        class="nd-tab-btn"
        :class="{ 'is-active': activeTab === tab.key }"
        @click="emit('select-tab', tab.key)"
      >
        <span>{{ tab.label }}</span>
        <span
          v-if="tab.badge != null && tab.badge !== ''"
          class="nd-tab-badge"
          :class="`is-${tab.badgeTone || 'info'}`"
        >
          {{ tab.badge }}
        </span>
      </button>
    </nav>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import {
  ArrowLeft,
  Connection,
  CopyDocument,
  Lock,
  Operation,
  Refresh,
  Setting,
  TopRight
} from '@element-plus/icons-vue'
import type { NetworkDeviceType } from '@/api/networkDevice'
import type {
  NetworkCollectionStatus,
  NetworkDeviceCertificate,
  NetworkDeviceHealth,
  NetworkFirewallInspection
} from '@/api/networkDeviceMonitoring'
import { collectionLabel, collectionTone, timeText } from '@/views/monitor/network-device/presentation'
import {
  deviceTypeLabels,
  formatUptimeTicks,
  resolveConsoleUrl,
  type NetworkWorkbenchTab,
  type NetworkWorkbenchTabOption
} from './networkDeviceModel'

const props = withDefaults(defineProps<{
  name: string
  deviceType?: NetworkDeviceType
  address?: string
  credentialName?: string
  monitorStatus?: NetworkCollectionStatus
  lastSuccessAt?: string | null
  health?: NetworkDeviceHealth
  inspection?: NetworkFirewallInspection
  certificate?: NetworkDeviceCertificate
  tabs: NetworkWorkbenchTabOption[]
  activeTab: NetworkWorkbenchTab
  backLabel?: string
  refreshing?: boolean
  inspecting?: boolean
  canInspect?: boolean
}>(), {
  backLabel: '返回设备列表',
  refreshing: false,
  inspecting: false,
  canInspect: false
})

const emit = defineEmits<{
  back: []
  refresh: []
  inspect: []
  'select-tab': [tab: NetworkWorkbenchTab]
  'open-settings': []
}>()

const consoleUrl = computed(() => resolveConsoleUrl(props.address))
const hasSettingsTab = computed(() => props.tabs.some(item => item.key === 'settings'))
const configConsistent = computed(() => props.inspection?.configStatus?.consistent)
const hrpSummary = computed(() => {
  const raw = props.inspection?.hrp?.summary?.trim()
  return raw && raw !== '—' ? raw : ''
})
const certExpiringSoon = computed(() => {
  const days = props.certificate?.daysRemaining
  return days != null && days <= 30
})
const modelSummary = computed(() => {
  const parts = [props.health?.model, props.health?.version].filter(Boolean)
  return parts.join(' · ')
})

function openConsole() {
  if (!consoleUrl.value) return
  window.open(consoleUrl.value, '_blank', 'noopener,noreferrer')
}

async function copyAddress() {
  if (!props.address) return
  try {
    await navigator.clipboard.writeText(props.address)
    ElMessage.success('已复制管理地址')
  } catch {
    ElMessage.warning('当前浏览器不支持自动复制')
  }
}
</script>

<style scoped>
.nd-workbench-chrome {
  position: sticky;
  top: 0;
  z-index: 15;
  margin-bottom: 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  background: var(--el-bg-color);
  box-shadow: 0 2px 12px rgb(15 23 42 / 4%);
  overflow: hidden;
}

.nd-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 14px 18px;
}

.nd-heading {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  flex: 1;
}

.nd-back-btn {
  flex: none;
  color: #475569;
  font-size: 18px;
}

.nd-back-btn:hover {
  color: #0f172a;
  background: #f1f5f9;
}

.nd-avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 44px;
  height: 44px;
  border-radius: 10px;
  font-size: 20px;
}

.nd-avatar--firewall {
  color: #d4af37;
  border: 1px solid #d4af37;
  background: linear-gradient(135deg, #0f172a, #1e293b);
}

.nd-avatar--switch {
  color: #1d4ed8;
  border: 1px solid #bfdbfe;
  background: #eff6ff;
}

.nd-avatar--router {
  color: #0f766e;
  border: 1px solid #99f6e4;
  background: #f0fdfa;
}

.nd-copy {
  min-width: 0;
  flex: 1;
}

.nd-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.nd-title-row h1 {
  margin: 0;
  color: #0f172a;
  font-size: 20px;
  font-weight: 700;
  line-height: 1.3;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nd-type-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
  color: #334155;
  background: #f1f5f9;
}

.nd-type-chip.is-firewall {
  color: #92400e;
  background: #fef3c7;
}

.nd-type-chip.is-switch {
  color: #1e40af;
  background: #dbeafe;
}

.nd-type-chip.is-router {
  color: #115e59;
  background: #ccfbf1;
}

.nd-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
  line-height: 1.5;
}

.nd-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}

.nd-status-pill.tone-success {
  color: #15803d;
  background: #dcfce7;
}

.nd-status-pill.tone-warning {
  color: #b45309;
  background: #fef3c7;
}

.nd-status-pill.tone-danger {
  color: #b91c1c;
  background: #fee2e2;
}

.nd-status-pill.tone-info {
  color: #475569;
  background: #f1f5f9;
}

.nd-meta-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 5px;
  color: #64748b;
  font-size: 12px;
}

.nd-endpoint-group {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.nd-endpoint {
  color: #1e293b;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12.5px;
}

.nd-inline-action {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: #64748b;
  cursor: pointer;
  text-decoration: none;
}

.nd-inline-action:hover {
  color: #0f172a;
  background: #f1f5f9;
}

.nd-sep {
  width: 3px;
  height: 3px;
  border-radius: 50%;
  background: #cbd5e1;
}

.nd-meta-item {
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nd-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  flex: none;
}

.nd-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.nd-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 0 18px;
  border-top: 1px solid var(--el-border-color-lighter);
  background: #fafbfc;
  overflow-x: auto;
}

.nd-tab-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 11px 14px;
  border: 0;
  background: transparent;
  color: #475569;
  font-size: 13.5px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.15s ease;
}

.nd-tab-btn:hover {
  color: #0f172a;
}

.nd-tab-btn.is-active {
  color: #0f172a;
  font-weight: 650;
}

.nd-tab-btn.is-active::after {
  content: '';
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 0;
  height: 2.5px;
  border-radius: 2px 2px 0 0;
  background: #d4af37;
}

.nd-tab-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 6px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.nd-tab-badge.is-danger {
  color: #b91c1c;
  background: #fee2e2;
}

.nd-tab-badge.is-warning {
  color: #b45309;
  background: #fef3c7;
}

.nd-tab-badge.is-info {
  color: #334155;
  background: #e2e8f0;
}

@media (max-width: 980px) {
  .nd-header {
    flex-direction: column;
    align-items: flex-start;
  }
  .nd-actions {
    width: 100%;
    justify-content: flex-start;
  }
}

@media (max-width: 680px) {
  .nd-optional {
    display: none;
  }
}
</style>
