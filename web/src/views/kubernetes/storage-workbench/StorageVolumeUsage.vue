<template>
  <div class="storage-cell storage-volume-usage" :class="{ 'is-detailed': detailed }">
    <div class="usage-head">
      <strong class="capacity-value">{{ primaryCapacity }}</strong>
      <small v-if="showAllocatedDiff" class="capacity-sub">分配 {{ formatStorageWorkbenchBytes(volume.capacityBytes) }}</small>
      <el-tag v-if="progress?.stale" size="small" type="warning" effect="plain">数据已过期</el-tag>
    </div>

    <template v-if="progress">
      <div class="usage-meta">
        <span>
          {{ progress.stale ? '上次占用' : '本卷占用' }}
          <strong>{{ formatStorageWorkbenchBytes(volume.usage?.usedBytes) }}</strong>
        </span>
      </div>
      <el-progress
        v-if="progress.percent !== undefined"
        :percentage="Math.min(100, Math.max(0, progress.percent))"
        :show-text="false"
        :stroke-width="5"
        :status="progress.basis !== 'request' && progress.percent >= 90 ? 'warning' : undefined"
        :class="{ 'usage-stale': progress.stale }"
        :aria-label="`${volume.name} ${progress.label}`"
        :aria-valuetext="`${progress.stale ? '上次采集，数据已过期；' : ''}${progress.percent.toFixed(1)}%；已用 ${formatStorageWorkbenchBytes(volume.usage?.usedBytes)}，${progress.basis === 'request' ? '申请容量，非硬配额' : '容量'} ${formatStorageWorkbenchBytes(progress.capacity)}`"
      />
      <small v-if="progress.percent !== undefined" class="usage-ratio" :class="percentToneClass">
        {{ progress.label }} {{ progress.percent.toFixed(1) }}%<span v-if="progress.basis === 'request'"> · 非硬配额</span>
      </small>
      <small v-if="progress.stale && reason">{{ reason }}</small>
      <small v-if="detailed && volume.usage?.collectedAt">采集于 {{ formatStorageWorkbenchTime(volume.usage.collectedAt) }}</small>
      <small v-if="detailed && volume.usage?.measurement === 'directory_allocated_bytes'">
        统计本 PVC 目录占用的磁盘空间，每 15 分钟更新；申请容量不会自动限制 NFS 写入。
      </small>
    </template>

    <template v-else-if="shared">
      <span class="shared-pill" :title="sharedTooltip">共享存储后端</span>
    </template>

    <small v-else class="usage-reason" :title="reason">{{ compactReason }}</small>

    <div v-if="detailed && backend?.usedBytes !== undefined" class="backend-usage">
      <div class="backend-usage-head">
        <strong>共享文件系统</strong>
        <span>已用 {{ formatStorageWorkbenchBytes(backend.usedBytes) }} / {{ formatStorageWorkbenchBytes(backend.capacityBytes) }}</span>
      </div>
      <el-progress
        v-if="backend.usagePercent !== undefined"
        :percentage="Math.min(100, Math.max(0, backend.usagePercent))"
        :stroke-width="6"
        :show-text="false"
        aria-label="共享文件系统使用率"
      />
      <small>这是共享后端的整体用量，不计入本卷独立占用。</small>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { StorageWorkbenchVolume } from '@/api/storageWorkbench'
import {
  formatStorageWorkbenchBytes,
  formatStorageWorkbenchTime,
  storageWorkbenchUsageIsShared,
  storageWorkbenchUsageProgress,
  storageWorkbenchVolumeUsageReasonLabel
} from './storageWorkbenchModel'

const props = defineProps<{ volume: StorageWorkbenchVolume; detailed?: boolean }>()

const shared = computed(() => storageWorkbenchUsageIsShared(props.volume.usage))
const progress = computed(() => storageWorkbenchUsageProgress(props.volume))
const backend = computed(
  () =>
    props.volume.usage?.backend ||
    (props.volume.usage?.sharedBackend || props.volume.usage?.scope === 'backend' ? props.volume.usage : undefined)
)

const primaryCapacity = computed(() =>
  formatStorageWorkbenchBytes(props.volume.kind === 'claim' ? props.volume.requestedBytes : props.volume.capacityBytes)
)

const showAllocatedDiff = computed(
  () =>
    props.volume.kind === 'claim' &&
    props.volume.capacityBytes !== undefined &&
    String(props.volume.requestedBytes) !== String(props.volume.capacityBytes)
)

const percentToneClass = computed(() => {
  const p = progress.value
  if (!p || p.percent === undefined || p.basis === 'request') return ''
  if (p.percent >= 90) return 'is-danger'
  if (p.percent >= 75) return 'is-warning'
  return ''
})

const reason = computed(
  () =>
    storageWorkbenchVolumeUsageReasonLabel(props.volume) ||
    {
      not_supported: '不支持文件系统用量',
      error: '用量采集异常',
      partial: '用量指标不完整',
      collected: '待采集独立占用'
    }[props.volume.usage?.status || ''] ||
    '待采集用量'
)

const compactReason = computed(() => {
  if (props.detailed) return reason.value
  if (reason.value === '无活跃使用方，暂无实时用量') return '未挂载 · 无实时用量'
  if (reason.value === '当前 PVC 指标缺失') return '暂无实时指标'
  return reason.value
})

const sharedTooltip = computed(() => {
  const b = backend.value
  if (b?.usedBytes !== undefined && b?.capacityBytes !== undefined) {
    return `共享后端整体已用 ${formatStorageWorkbenchBytes(b.usedBytes)} / ${formatStorageWorkbenchBytes(b.capacityBytes)}，单卷独立占用请进详情查看`
  }
  return '当前卷位于共享存储后端，仅提供后端级指标'
})
</script>

<style scoped>
.storage-volume-usage {
  gap: 3px;
}

.usage-head {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
}

.capacity-value {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--storage-text);
  font-variant-numeric: tabular-nums;
}

.capacity-sub {
  color: var(--storage-muted);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.usage-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  color: var(--storage-muted);
  font-variant-numeric: tabular-nums;
}

.usage-meta strong {
  color: var(--storage-text);
  font-weight: 600;
}

.usage-ratio {
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.usage-ratio.is-warning {
  color: #b45309;
  font-weight: 500;
}

.usage-ratio.is-danger {
  color: #b91c1c;
  font-weight: 600;
}

.storage-volume-usage .el-progress {
  margin: 2px 0;
  width: min(100%, 240px);
}

.storage-volume-usage.is-detailed .el-progress {
  width: 100%;
}

.usage-stale {
  opacity: 0.55;
}

.shared-pill {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  padding: 1px 7px;
  border-radius: 4px;
  background: var(--storage-soft);
  color: var(--storage-muted);
  font-size: 11.5px;
  line-height: 18px;
}

.usage-reason {
  color: var(--storage-muted);
  font-size: 11.5px;
}

.backend-usage {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px;
  margin-top: 8px;
  border: 1px solid var(--storage-border);
  background: var(--storage-soft);
  border-radius: 8px;
  font-size: 12px;
}

.backend-usage-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-variant-numeric: tabular-nums;
}
</style>
