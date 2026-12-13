<template>
  <el-dialog :model-value="modelValue" title="临时调试容器" width="min(1000px, 96vw)" :close-on-click-modal="false" @update:model-value="emit('update:modelValue', $event)">
    <p v-if="target" class="context">{{ target.clusterId }} / {{ target.namespace }} / {{ target.name }} · UID {{ target.uid }}</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-skeleton v-if="loading" :rows="4" animated />
    <template v-else-if="!session">
      <el-alert v-if="catalog && !catalog.enabled" title="临时调试未配置允许使用的镜像，请联系管理员配置后再试。" type="info" :closable="false" />
      <el-alert v-for="warning in catalog?.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
      <el-form v-if="catalog?.enabled && liveTarget" label-position="top"><el-form-item label="目标业务容器"><el-select v-model="container" :disabled="creating" aria-label="调试目标容器"><el-option v-for="name in containers" :key="name" :label="name" :value="name" /></el-select></el-form-item><el-form-item label="管理员允许的调试镜像"><el-select v-model="imageId" :disabled="creating" aria-label="允许的调试镜像"><el-option v-for="image in catalog.items" :key="image.id" :label="image.image" :value="image.id" /></el-select></el-form-item><el-checkbox v-model="acknowledged" :disabled="creating">确认向此 Pod 添加临时容器；记录会保留至 Pod 被删除。</el-checkbox></el-form>
      <p class="hint">仅允许预配置镜像，以非特权身份运行。会话最长 {{ catalog?.maxSessionSeconds || 900 }} 秒；提交成功后需等待容器进入 Running 才可连接。</p>
    </template>
    <template v-else>
      <el-descriptions :column="2" border><el-descriptions-item label="会话状态">{{ statusLabel(session.status) }}</el-descriptions-item><el-descriptions-item label="有效期">{{ displayTimestamp(session.expiresAt) }}</el-descriptions-item><el-descriptions-item label="临时容器">{{ session.containerName }}</el-descriptions-item><el-descriptions-item label="目标容器">{{ session.targetContainer }}</el-descriptions-item></el-descriptions>
      <p class="hint">会话 ID：{{ session.id }}</p><el-alert v-if="session.reason" :title="session.reason" type="info" :closable="false" /><el-alert v-for="warning in session.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
      <div class="actions"><el-button :loading="polling" @click="refreshSession">刷新状态</el-button><el-button :disabled="session.status !== 'Running' || terminalVisible" @click="terminalVisible = true">连接调试终端</el-button><el-button :loading="closing" :disabled="['Closed', 'Expired', 'TargetReplaced'].includes(session.status)" @click="closeSession">关闭会话</el-button></div>
      <DebugTerminal v-if="terminalVisible && modelValue && session.status === 'Running'" :key="session.id" :session="session" />
    </template>
    <p class="hint">关闭窗口仅断开终端。关闭会话只阻止后续连接，不删除业务 Pod 或临时容器记录，也不能据此判断调试进程已经停止。</p>
    <template #footer><el-button @click="emit('update:modelValue', false)">关闭窗口</el-button><el-button v-if="!session" type="primary" :loading="creating" :disabled="!catalog?.enabled || !liveTarget || !container || !imageId || !acknowledged" @click="createSession">提交临时调试</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { closeDebugSession, createDebugSession, getDebugImages, getDebugPod, getDebugSession, type DebugImageCatalog, type DebugSession } from '@/api/debugSessions'
import type { ResourceRef } from '@/api/resourceExplorer'
import { newOperationKey } from '@/api/resourceOperations'
import { displayTimestamp, requestError } from '../resourceExplorerModel'
import DebugTerminal from './DebugTerminal.vue'
const props = defineProps<{ modelValue: boolean; target: ResourceRef | null }>()
const emit = defineEmits<{ 'update:modelValue': [visible: boolean] }>()
const catalog = ref<DebugImageCatalog | null>(null), liveTarget = ref<ResourceRef | null>(null), session = ref<DebugSession | null>(null), containers = ref<string[]>([]), container = ref(''), imageId = ref(''), acknowledged = ref(false)
const loading = ref(false), creating = ref(false), polling = ref(false), closing = ref(false), terminalVisible = ref(false), error = ref('')
let epoch = 0, key = '', signature = '', targetIdentity = ''
let timer: ReturnType<typeof setTimeout> | null = null
const statusLabel = (status: string) => ({ Creating: '创建请求处理中', Waiting: '等待容器运行', Running: '可连接', Terminated: '容器已终止', Failed: '创建失败', NeedsAttention: '需要核实', Closed: '会话已关闭', Expired: '会话已过期', TargetReplaced: 'Pod 已重建' } as Record<string, string>)[status] || status
function stop() { epoch++; if (timer) clearTimeout(timer); timer = null; terminalVisible.value = false; loading.value = false; polling.value = false; creating.value = false; closing.value = false }
function schedule() { if (timer) clearTimeout(timer); if (props.modelValue && session.value && ['Creating', 'Waiting', 'Running'].includes(session.value.status)) timer = setTimeout(refreshSession, 3000) }
async function createSession() {
  const target = liveTarget.value, current = epoch
  if (!target || !catalog.value?.enabled || !acknowledged.value || creating.value) return
  const body = { namespace: target.namespace, podName: target.name, podUid: target.uid, resourceVersion: target.resourceVersion, targetContainer: container.value, imageId: imageId.value }
  if (signature !== JSON.stringify(body)) { signature = JSON.stringify(body); key = newOperationKey() }
  creating.value = true; error.value = ''
  try { const result = await createDebugSession(target.clusterId, { ...body, idempotencyKey: key }); if (current === epoch) { session.value = result; schedule() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) creating.value = false }
}
async function refreshSession() {
  const target = session.value, current = epoch
  if (!target || polling.value || closing.value) return
  polling.value = true
  try { const result = await getDebugSession(target.clusterId, target.id); if (current === epoch) { session.value = result; error.value = ''; if (result.status !== 'Running') terminalVisible.value = false; schedule() } }
  catch (err: any) { if (current === epoch) { error.value = requestError(err); terminalVisible.value = false; session.value = { ...target, status: 'NeedsAttention', reason: '当前会话状态尚未确认，请刷新后再连接' } } }
  finally { if (current === epoch) polling.value = false }
}
async function closeSession() {
  const target = session.value
  if (!target || closing.value) return
  const current = ++epoch
  if (timer) clearTimeout(timer)
  timer = null; polling.value = false; closing.value = true; terminalVisible.value = false
  try { const result = await closeDebugSession(target.clusterId, target.id); if (current === epoch) { session.value = result; error.value = ''; schedule() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) closing.value = false }
}
watch(() => [props.modelValue, props.target] as const, async ([visible, target]) => {
  stop(); if (!visible || !target) return
  const identity = `${target.clusterId}/${target.uid}`
  if (targetIdentity === identity && session.value) { void refreshSession(); return }
  targetIdentity = identity; session.value = null; catalog.value = null; liveTarget.value = null; containers.value = []; acknowledged.value = false; key = ''; signature = ''; error.value = ''
  const current = epoch; loading.value = true
  try { const [images, pod] = await Promise.all([getDebugImages(target.clusterId), getDebugPod(target)]); if (current === epoch) { catalog.value = images; liveTarget.value = pod.target; containers.value = pod.containers; container.value = pod.containers[0] || ''; imageId.value = images.items[0]?.id || '' } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) loading.value = false }
}, { immediate: true })
onBeforeUnmount(stop)
</script>
<style scoped>
.context { overflow-wrap: anywhere; font-size: 13px; }.hint { font-size: 13px; line-height: 1.7; color: #6b7280; overflow-wrap: anywhere; }.el-select { width: 100%; }.actions { display: flex; gap: 10px; flex-wrap: wrap; margin: 16px 0; }:deep(.el-alert) { margin: 12px 0; }:deep(.el-checkbox) { height: auto; }:deep(.el-checkbox__label) { white-space: normal; }
</style>
