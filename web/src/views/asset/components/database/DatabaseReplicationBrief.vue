<template>
  <section class="replication-brief" aria-label="复制状态" v-loading="loading">
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <template v-else-if="lastCheck">
      <el-descriptions title="最近一次复制检查" :column="2" border>
        <el-descriptions-item label="健康状态">{{ lastCheck.healthStatusText || lastCheck.healthStatus }}</el-descriptions-item>
        <el-descriptions-item label="检查时间">{{ lastCheck.checkedAt }}</el-descriptions-item>
        <el-descriptions-item label="节点角色">{{ lastCheck.roleDetectedText || '—' }}</el-descriptions-item>
        <el-descriptions-item label="复制延迟">{{ lagText }}</el-descriptions-item>
      </el-descriptions>
      <p v-if="lastCheck.message || lastCheck.errorMessage" class="replication-message">{{ lastCheck.errorMessage || lastCheck.message }}</p>
    </template>
    <el-empty v-else-if="!loading" :description="emptyMessage" :image-size="72" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getDatabaseReplicationStatus } from '@/api/database'

interface ReplicationCheck {
  engine: string
  healthStatus: string
  healthStatusText?: string
  roleDetectedText?: string
  roleDetected?: string
  checkedAt: string
  secondsBehindSource: number
  pgReplayLagMs: number
  message?: string
  errorMessage?: string
}

const props = defineProps<{ instanceId: number }>()
const lastCheck = ref<ReplicationCheck>()
const loading = ref(false)
const error = ref('')
const emptyMessage = ref('暂无复制检查记录')
const lagText = computed(() => {
  const check = lastCheck.value
  if (!check || check.healthStatus === 'unknown' || check.errorMessage || !['realtime_replica', 'standby', 'delayed_replica'].includes(check.roleDetected || '')) return '—'
  return check.engine === 'postgresql'
    ? check.pgReplayLagMs >= 0 ? `${check.pgReplayLagMs} 毫秒` : '—'
    : check.secondsBehindSource >= 0 ? `${check.secondsBehindSource} 秒` : '—'
})

watch(() => props.instanceId, async (id, _, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  loading.value = true
  lastCheck.value = undefined
  error.value = ''
  emptyMessage.value = '暂无复制检查记录'
  try {
    const result = await getDatabaseReplicationStatus(id) as { lastCheck?: ReplicationCheck; message?: string }
    if (!current) return
    lastCheck.value = result.lastCheck
    if (result.message) emptyMessage.value = result.message
  } catch (cause: unknown) {
    if (current) error.value = (cause as { message?: string })?.message || '复制状态查询失败'
  } finally {
    if (current) loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.replication-brief { min-height: 110px; padding: 16px 0; }
.replication-message { color: var(--el-text-color-secondary); overflow-wrap: anywhere; }
</style>
