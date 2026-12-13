<template>
  <el-dialog :model-value="modelValue" title="创建巡检批次" width="min(760px, 96vw)" :close-on-click-modal="false" @update:model-value="emit('update:modelValue', $event)">
    <p class="hint">每个集群分别创建任务，权限不足或执行失败的集群会单独显示；整个批次不会因此被当作全部成功。</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <template v-if="!batch">
      <el-form label-position="top"><el-form-item label="待巡检集群"><el-select v-model="clusterIds" multiple filterable :disabled="submitting" aria-label="巡检集群"><el-option v-for="cluster in clusters" :key="cluster.id" :label="cluster.alias || cluster.name" :value="cluster.id" /></el-select></el-form-item><el-form-item label="巡检范围"><el-checkbox-group v-model="checks" :disabled="submitting"><el-checkbox v-for="option in options" :key="option.key" :value="option.key">{{ option.label }}</el-checkbox></el-checkbox-group></el-form-item></el-form>
      <p v-if="retryKey" class="hint">上次提交未确认结果。直接重试会沿用同一个批次标识，避免重复创建任务。</p>
    </template>
    <template v-else>
      <p>批次 {{ batch.id }} · <strong>{{ operationStatusLabel(batch.status) }}</strong></p>
      <el-table :data="batch.children"><el-table-column label="集群"><template #default="{ row }">{{ clusterName(row.clusterId) }}</template></el-table-column><el-table-column label="状态"><template #default="{ row }">{{ operationStatusLabel(row.status) }}</template></el-table-column><el-table-column label="结果" min-width="180"><template #default="{ row }">{{ row.errorMessage || row.errorCode || '查看任务进度' }}</template></el-table-column><el-table-column label="任务" width="100"><template #default="{ row }"><el-button v-if="row.operationId" link @click="emit('operation', row.operationId)">查看进度</el-button></template></el-table-column></el-table>
      <p class="hint">关闭此对话框不会停止任务；之后可从“我的操作”继续查看。</p>
    </template>
    <template #footer><el-button @click="emit('update:modelValue', false)">关闭</el-button><el-button v-if="batch" :loading="polling" @click="loadBatch">刷新批次</el-button><el-button v-else type="primary" :disabled="!clusterIds.length || !checks.length" :loading="submitting" @click="submit">提交巡检批次</el-button></template>
  </el-dialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import type { Cluster } from '@/api/kubernetes'
import { createInspectionBatch, getInspectionBatch, isOperationActive, newOperationKey, operationStatusLabel, type InspectionBatch, type InspectionOptions } from '@/api/resourceOperations'
import { requestError } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; clusters: Cluster[]; initialClusterIds: number[] }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; operation: [id: string] }>()
const options: Array<{ key: keyof InspectionOptions; label: string }> = [{ key: 'checkCluster', label: '集群' }, { key: 'checkNodes', label: '节点' }, { key: 'checkWorkloads', label: '工作负载' }, { key: 'checkNetwork', label: '网络' }, { key: 'checkStorage', label: '存储' }, { key: 'checkSecurity', label: '安全' }, { key: 'checkConfig', label: '配置' }, { key: 'checkCapacity', label: '容量' }, { key: 'checkEvents', label: '事件' }]
const clusterIds = ref<number[]>([]), checks = ref<string[]>(options.map(option => option.key)), batch = ref<InspectionBatch | null>(null)
const submitting = ref(false), polling = ref(false), error = ref(''), retryKey = ref('')
let epoch = 0
let retrySignature = ''
let timer: ReturnType<typeof setTimeout> | null = null
function clusterName(id: number) { const cluster = props.clusters.find(item => item.id === id); return cluster?.alias || cluster?.name || `集群 ${id}` }
function stop() { epoch++; if (timer) clearTimeout(timer); timer = null; polling.value = false; submitting.value = false }
async function submit() {
  if (submitting.value || !clusterIds.value.length || !checks.value.length) return
  const request = { clusterIds: [...clusterIds.value], options: Object.fromEntries(options.map(option => [option.key, checks.value.includes(option.key)])) as unknown as InspectionOptions }
  const signature = JSON.stringify(request)
  if (signature !== retrySignature || !retryKey.value) { retrySignature = signature; retryKey.value = newOperationKey() }
  const current = epoch
  submitting.value = true; error.value = ''
  try { const result = await createInspectionBatch({ ...request, idempotencyKey: retryKey.value }); if (current === epoch) { batch.value = result; retryKey.value = ''; schedule() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) submitting.value = false }
}
function schedule() { if (timer) clearTimeout(timer); if (batch.value && isOperationActive(batch.value.status) && props.modelValue) timer = setTimeout(loadBatch, 3000) }
async function loadBatch() {
  const current = epoch, id = batch.value?.id
  if (!id || polling.value) return
  polling.value = true
  try { const result = await getInspectionBatch(id); if (current === epoch) { batch.value = result; error.value = ''; schedule() } }
  catch (err: any) { if (current === epoch) { error.value = requestError(err); if ([401, 403, 404].includes(err.response?.status)) batch.value = null } }
  finally { if (current === epoch) polling.value = false }
}
watch(() => props.modelValue, visible => { stop(); if (visible) { clusterIds.value = props.initialClusterIds.filter(id => props.clusters.some(cluster => cluster.id === id)); checks.value = options.map(option => option.key); batch.value = null; error.value = '' } }, { immediate: true })
onBeforeUnmount(stop)
</script>

<style scoped>
.hint { color: #6b7280; font-size: 13px; line-height: 1.7; }.el-select { width: 100%; }:deep(.el-alert) { margin-bottom: 18px; }
</style>
