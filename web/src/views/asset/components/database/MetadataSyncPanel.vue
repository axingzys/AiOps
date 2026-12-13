<template>
  <div class="sync-panel" :style="structureColors">
    <el-button class="sync-status" :type="error || failed ? 'warning' : 'default'" @click="drawerOpen = true"><el-icon><List /></el-icon><span>{{ error ? '同步状态异常' : tasks.length ? statusText + ' ' + completed + '/' + tasks.length : '同步任务' }}</span></el-button>
    <el-button type="primary" :disabled="!currentDatabase || !eligible.includes(currentDatabase)" :loading="submitting" @click="start([currentDatabase!])"><el-icon><Refresh /></el-icon><span>同步本库</span></el-button>
    <el-drawer :style="structureColors" v-model="drawerOpen" title="元数据同步" size="min(620px, 100vw)" append-to-body class="metadata-sync-drawer">
      <p class="sync-description">同步任务在后台继续运行。同步完成后，结构快照会更新；关闭侧栏不影响任务。</p>
      <div class="sync-toolbar">
        <el-button type="primary" :disabled="!eligible.length || submitting" @click="start(eligible)">同步全部可管理库（{{ eligible.length }}）</el-button>
        <el-button v-if="failed" :disabled="!canRetry || submitting" @click="retry">重试失败库</el-button>
        <el-button link :loading="loading" @click="refresh">刷新进度</el-button>
      </div>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <template v-if="tasks.length">
        <p role="status" class="sync-summary">{{ statusText }} · {{ completed }}/{{ tasks.length }} 完成，{{ failed }} 失败</p>
        <el-progress :percentage="percentage" :status="completed === tasks.length ? (failed ? 'warning' : 'success') : undefined" />
        <h4>逐库同步详情</h4>
        <el-table :data="tasks" size="small" max-height="560" row-key="ID">
          <el-table-column prop="databaseName" label="数据库" min-width="120" show-overflow-tooltip />
          <el-table-column label="状态" width="90"><template #default="{ row }"><el-tag size="small" :type="row.status === 'failed' ? 'danger' : row.status === 'success' ? 'success' : 'info'">{{ labels[row.status as MetadataTask['status']] }}</el-tag></template></el-table-column>
          <el-table-column prop="attempts" label="尝试" width="56" />
          <el-table-column prop="message" label="详情" min-width="200" show-overflow-tooltip />
        </el-table>
      </template>
      <el-empty v-else-if="!loading" description="暂无同步任务" />
    </el-drawer>
  </div>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { List, Refresh } from '@element-plus/icons-vue'
import { structureColors } from './structureBrowserModel'
import { enqueueMetadata, listMetadataTasks, retryMetadataTasks, type MetadataTask } from '@/api/databaseWorkbench'
import type { DatabaseCatalogResult } from '@/api/database'
const props = defineProps<{ instanceId: number; databases: DatabaseCatalogResult[]; canSync: boolean; currentDatabase?: string }>()
const emit = defineEmits<{ completed: [] }>()
const labels = { queued: '排队中', running: '同步中', success: '成功', failed: '失败' }
const tasks = ref<MetadataTask[]>([])
const loading = ref(false), submitting = ref(false), error = ref('')
const batch = ref(''), drawerOpen = ref(false)
const eligible = computed(() => props.canSync ? props.databases.filter(d => d.allowsConnections && d.hasConnectPrivilege && !d.isTemplate && (d.permissions & (1 << 8)) !== 0).map(d => d.databaseName) : [])
const completed = computed(() => tasks.value.filter(t => t.status === 'success' || t.status === 'failed').length)
const failed = computed(() => tasks.value.filter(t => t.status === 'failed').length)
const canRetry = computed(() => props.canSync && tasks.value.some(t => t.status === 'failed' && eligible.value.includes(t.databaseName)))
const percentage = computed(() => tasks.value.length ? Math.round(tasks.value.reduce((sum, task) => sum + task.progress, 0) / tasks.value.length) : 0)
const statusText = computed(() => completed.value < tasks.value.length ? '后台同步中' : failed.value === 0 ? '全部成功' : failed.value === tasks.value.length ? '同步失败' : '部分成功')
let generation = 0, submissionVersion = 0, timer: ReturnType<typeof setTimeout> | undefined, notified = ''
async function refresh() {
  const version = ++generation, id = props.instanceId
  clearTimeout(timer); loading.value = true
  try {
    const rows = await listMetadataTasks(id, batch.value || undefined)
    if (version !== generation || id !== props.instanceId) return
    tasks.value = rows; error.value = ''
    if (rows.length) batch.value = rows[0].batchId
    if (rows.some(t => t.status === 'queued' || t.status === 'running')) timer = setTimeout(refresh, 2500)
    else if (rows.length && notified !== batch.value) { notified = batch.value; emit('completed') }
  } catch (e: any) {
    if (version === generation) { error.value = e?.message || '无法读取同步进度'; timer = setTimeout(refresh, 10000) }
  } finally { if (version === generation) loading.value = false }
}
async function start(names: string[]) {
  const allowed = [...new Set(names)].filter(name => eligible.value.includes(name))
  if (!allowed.length || submitting.value) return
  const id = props.instanceId, version = ++submissionVersion
  generation++; clearTimeout(timer)
  submitting.value = true; error.value = ''
  try { const result = await enqueueMetadata(id, allowed); if (version !== submissionVersion) return; batch.value = result.batchId; notified = ''; await refresh() }
  catch (e: any) { if (version === submissionVersion) { error.value = e?.message || '提交同步任务失败'; drawerOpen.value = true; timer = setTimeout(refresh, 10000) } }
  finally { if (version === submissionVersion) submitting.value = false }
}
async function retry() {
  if (!canRetry.value || submitting.value) return
  const id = props.instanceId, version = ++submissionVersion
  generation++; clearTimeout(timer); submitting.value = true; error.value = ''
  try { await retryMetadataTasks(id, batch.value); if (version !== submissionVersion) return; notified = ''; await refresh() }
  catch (e: any) { if (version === submissionVersion) { error.value = e?.message || '重试失败'; timer = setTimeout(refresh, 10000) } }
  finally { if (version === submissionVersion) submitting.value = false }
}
watch(() => props.instanceId, () => { generation++; submissionVersion++; clearTimeout(timer); submitting.value = false; error.value = ''; tasks.value = []; batch.value = ''; notified = ''; void refresh() }, { immediate: true })
onBeforeUnmount(() => { generation++; submissionVersion++; clearTimeout(timer) })
defineExpose({ start, refresh })
</script>
<style scoped>
.sync-panel { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sync-panel .el-button + .el-button { margin-left: 0; }
.sync-panel .el-icon { margin-right: 6px; }
.sync-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin-bottom: 16px; font-size: 13px; }
.sync-description { color: var(--el-text-color-regular); line-height: 1.7; margin: 0 0 20px; }
.sync-summary { font-size: 13px; margin-top: 20px; }
</style>
