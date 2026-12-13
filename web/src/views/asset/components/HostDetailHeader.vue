<template>
  <header class="host-detail-header">
    <div class="host-heading">
      <el-button class="back-button" text circle aria-label="返回主机列表" @click="emit('back')">
        <el-icon><ArrowLeft /></el-icon>
      </el-button>

      <div class="host-avatar" :class="`host-avatar-${machineType}`">
        <el-icon v-if="machineType === 'physical'"><DataBoard /></el-icon>
        <el-icon v-else-if="machineType === 'virtual'"><CopyDocument /></el-icon>
        <el-icon v-else><QuestionFilled /></el-icon>
      </div>

      <div class="host-heading-copy">
        <div class="host-title-row">
          <h1>{{ host?.name || '主机详情' }}</h1>
          <span class="status-pill" :class="hostStatusTone">
            <span class="status-dot"></span>
            {{ host?.statusText || (host?.status === 1 ? '在线' : host?.status === 0 ? '离线' : '未知') }}
          </span>
          <span v-if="host?.selfGateway" class="status-pill" :class="host.selfGateway.online ? 'is-online' : 'is-unknown'" :title="host.selfGateway.name">
            <span class="status-dot"></span>
            {{ gatewayStatusText }}
          </span>
        </div>
        <div class="host-context">
          <span class="host-endpoint">{{ host?.ip || '-' }}:{{ host?.port || 22 }}</span>
          <span class="context-divider"></span>
          <span>{{ machineTypeText }}</span>
          <span class="context-divider"></span>
          <span>{{ host?.groupName || '未分组' }}</span>
          <span class="context-divider optional-divider"></span>
          <span class="optional-context">最后上报 {{ lastReportAt || '暂无' }}</span>
        </div>
      </div>
    </div>

    <div class="header-actions">
      <el-button :loading="refreshing" @click="emit('refresh')">
        <el-icon><Refresh /></el-icon>
        刷新
      </el-button>
      <el-button v-if="canTerminal" @click="emit('terminal')">
        <el-icon><Monitor /></el-icon>
        SSH终端
      </el-button>
      <el-button v-if="canEdit" @click="emit('edit')">
        <el-icon><Edit /></el-icon>
        编辑
      </el-button>
      <el-button v-if="canCollect" type="primary" :loading="collecting" @click="emit('collect')">
        <el-icon><Connection /></el-icon>
        重新采集
      </el-button>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import {
  ArrowLeft,
  Connection,
  CopyDocument,
  DataBoard,
  Edit,
  Monitor,
  QuestionFilled,
  Refresh
} from '@element-plus/icons-vue'

const props = withDefaults(defineProps<{
  host?: any
  collecting?: boolean
  refreshing?: boolean
  canCollect?: boolean
  canEdit?: boolean
  canTerminal?: boolean
}>(), {
  host: null,
  collecting: false,
  refreshing: false,
  canCollect: false,
  canEdit: false,
  canTerminal: false
})

const emit = defineEmits<{
  (event: 'back'): void
  (event: 'collect'): void
  (event: 'edit'): void
  (event: 'terminal'): void
  (event: 'refresh'): void
}>()

const hostStatusTone = computed(() => {
  if (props.host?.status === 1) return 'is-online'
  if (props.host?.status === 0) return 'is-offline'
  return 'is-unknown'
})
const gatewayStatusText = computed(() => {
  if (!props.host?.selfGateway?.enabled) return '网关停用'
  return props.host.selfGateway.online ? '网关在线' : '网关离线'
})
const lastReportAt = computed(() => props.host?.selfGateway?.lastReportAt || props.host?.agentLastReportAt)

const machineType = computed<'physical' | 'virtual' | 'unknown'>(() => {
  if (props.host?.machineType === 'physical' || props.host?.machineType === 'virtual') {
    return props.host.machineType
  }
  return 'unknown'
})

const machineTypeText = computed(() => {
  if (props.host?.machineTypeText) return props.host.machineTypeText
  if (machineType.value === 'physical') return '物理机'
  if (machineType.value === 'virtual') return '虚拟机'
  return '待识别'
})
</script>

<style scoped>
.host-detail-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  min-height: 78px;
  padding: 14px 18px;
  border: 1px solid #e5e7eb;
  border-radius: 12px 12px 0 0;
  background: #fff;
}

.host-heading {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.back-button {
  flex: 0 0 auto;
  color: #475569;
  font-size: 18px;
}

.back-button:hover {
  color: #2563eb;
  background: #eff6ff;
}

.host-avatar {
  display: flex;
  width: 48px;
  height: 48px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 12px;
  font-size: 23px;
}

.host-avatar-physical {
  color: #2563eb;
  background: #eff6ff;
}

.host-avatar-virtual {
  color: #7c3aed;
  background: #f5f3ff;
}

.host-avatar-unknown {
  color: #64748b;
  background: #f1f5f9;
}

.host-heading-copy {
  min-width: 0;
}

.host-title-row,
.host-context,
.header-actions {
  display: flex;
  align-items: center;
}

.host-title-row {
  gap: 10px;
}

.host-title-row h1 {
  min-width: 0;
  margin: 0;
  overflow: hidden;
  color: #0f172a;
  font-size: 22px;
  font-weight: 700;
  line-height: 1.3;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.status-pill {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 6px;
  min-height: 24px;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}

.status-pill.is-online {
  color: #15803d;
  background: #f0fdf4;
}

.status-pill.is-offline {
  color: #b91c1c;
  background: #fef2f2;
}

.status-pill.is-unknown {
  color: #475569;
  background: #f1f5f9;
}

.status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
}

.host-context {
  gap: 8px;
  min-width: 0;
  margin-top: 5px;
  overflow: hidden;
  color: #64748b;
  font-size: 12px;
  white-space: nowrap;
}

.host-endpoint {
  color: #334155;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.context-divider {
  width: 3px;
  height: 3px;
  flex: 0 0 auto;
  border-radius: 50%;
  background: #cbd5e1;
}

.optional-context {
  overflow: hidden;
  text-overflow: ellipsis;
}

.header-actions {
  flex: 0 0 auto;
  justify-content: flex-end;
  gap: 8px;
}

.header-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

@media (max-width: 1120px) {
  .host-detail-header {
    align-items: flex-start;
    flex-direction: column;
  }

  .header-actions {
    width: 100%;
    padding-left: 60px;
    justify-content: flex-start;
  }
}

@media (max-width: 720px) {
  .host-detail-header {
    padding: 12px;
  }

  .host-avatar {
    width: 42px;
    height: 42px;
  }

  .host-title-row h1 {
    font-size: 18px;
  }

  .optional-context,
  .optional-divider {
    display: none;
  }

  .header-actions {
    padding-left: 0;
    overflow-x: auto;
  }
}
</style>
