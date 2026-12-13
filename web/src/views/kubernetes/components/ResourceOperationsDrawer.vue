<template>
  <el-drawer :model-value="modelValue" title="我的资源操作" size="min(960px, 96vw)" @update:model-value="emit('update:modelValue', $event)">
    <p class="hint">显示本人当前仍有权限查看的任务。任务完成表示执行流程结束，应用就绪状态需在资源详情确认。取消会请求停止后续步骤，不会回滚已提交的变更。</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div class="toolbar"><span>打开面板时每 3 秒刷新</span><el-button :loading="loading" @click="refresh">刷新任务</el-button></div>
    <el-table :data="items" v-loading="loading" empty-text="暂无可见操作" row-key="id" highlight-current-row @row-click="selectOperation">
      <el-table-column label="操作" min-width="140"><template #default="{ row }"><el-button link @click.stop="selectOperation(row)">{{ row.kind }}</el-button></template></el-table-column>
      <el-table-column label="目标" min-width="180"><template #default="{ row }">{{ row.target?.namespace ? `${row.target.namespace}/` : '' }}{{ row.target?.name || `集群 ${row.target?.clusterId}` }}</template></el-table-column>
      <el-table-column label="状态" min-width="150"><template #default="{ row }">{{ operationStatusLabel(row.status) }}{{ row.cancelRequested ? ' · 已请求取消' : '' }}</template></el-table-column>
      <el-table-column label="提交时间" min-width="175"><template #default="{ row }">{{ displayTimestamp(row.createdAt) }}</template></el-table-column>
    </el-table>
    <section v-if="selectedId" class="detail" aria-label="操作进度">
      <h3>操作进度</h3><p class="hint">任务 ID：{{ selectedId }}</p>
      <el-alert v-if="detailError" :title="detailError" type="error" :closable="false" />
      <template v-if="selected">
        <el-descriptions :column="2" border><el-descriptions-item label="状态">{{ operationStatusLabel(selected.status) }}</el-descriptions-item><el-descriptions-item label="更新时间">{{ displayTimestamp(selected.updatedAt) }}</el-descriptions-item><el-descriptions-item label="错误代码">{{ selected.errorCode || '无' }}</el-descriptions-item><el-descriptions-item label="取消请求">{{ selected.cancelRequested ? '已请求' : '无' }}</el-descriptions-item></el-descriptions>
        <el-alert v-if="selected.errorMessage" :title="selected.errorMessage" type="warning" :closable="false" />
        <div class="toolbar"><el-button v-if="isOperationActive(selected.status)" :disabled="selected.cancelRequested" :loading="cancelling" @click="cancel">请求取消任务</el-button><el-button v-if="resourceLocation(targetRef)" @click="viewTarget">查看目标资源</el-button><el-button v-if="selected.result?.inspectionId" @click="router.push('/kubernetes/cluster-inspection')">查看巡检报告</el-button></div>
        <p v-if="selected.kind.startsWith('storage.') && selected.result" class="hint">完成目标：{{storageCompletionLabel(String(selected.result.completionGoal||''))}} · 当前阶段：{{storageStageLabel(String(selected.result.stage||''))}}。对象创建、卷绑定、挂载和业务验证分别核实。</p>
        <section v-if="selected.kind === 'storage.snapshot.restore' && selected.status === 'Succeeded'" class="hint"><el-button :loading="reconcilingUse" @click="reconcileUse">核验恢复供卷与源依赖</el-button><p v-if="snapshotUse">{{snapshotUse.state === 'released' ? '已核验恢复供卷，不再持有源依赖' : '源依赖仍保留，供卷结果尚未核实'}} · {{snapshotUse.evidenceCode}}。挂载和应用数据验证需单独进行。</p></section>
        <template v-if="drainResult">
          <h4>节点排空结果</h4><p>{{ drainResult.message }}</p><p class="hint">已驱逐 {{ drainResult.evictedPods || 0 }} 个 Pod · {{ drainResult.cordoned ? '已禁止调度' : '未确认禁止调度' }}{{ drainResult.timedOut ? ' · 已超时' : '' }}。替代副本健康需要在工作负载中核实。</p>
          <el-table :data="drainResult.pods || []" empty-text="没有 Pod 处理记录"><el-table-column prop="namespace" label="命名空间" /><el-table-column prop="name" label="Pod" /><el-table-column prop="status" label="处理状态" /><el-table-column prop="message" label="说明" /></el-table>
        </template>
        <el-alert v-if="selected.kind === 'deployment-rollback' && selected.result?.healthy === true" title="已核验本次 Deployment 的目标代数与副本就绪状态；业务可用性仍需结合应用检查。" type="success" :closable="false" />
        <p v-if="selected.resolvedAt" class="hint">已于 {{ displayTimestamp(selected.resolvedAt) }} 记录人工核实并解除目标占用。该记录不改变原执行结果。</p>
        <section v-else-if="selected.status === 'NeedsAttention' && (!selected.kind.startsWith('storage.') || storageAdmin)" class="resolution" aria-label="人工核实操作结果">
          <h4>人工核实后解除占用</h4><p class="hint">先检查目标资源，并确认旧任务执行已经停止。以下内容是人工核实记录；系统不会据此自动验证资源状态、回滚、重试或将任务标记成功。此操作需要当前管理权限。</p>
          <p class="hint">原目标：{{ selected.target.kind }} {{ selected.target.namespace }}/{{ selected.target.name }}；UID：{{ selected.target.uid || '创建前不存在' }}</p>
          <el-checkbox v-model="resolutionAbsent" :disabled="resolving">已核实目标资源当前不存在</el-checkbox>
          <div v-if="!resolutionAbsent" class="resolution-fields"><label>当前资源 UID<el-input v-model="resolutionUID" :disabled="resolving" aria-label="人工核实 UID" /></label><label>当前 resourceVersion<el-input v-model="resolutionVersion" :disabled="resolving" aria-label="人工核实资源版本" /></label></div>
          <el-checkbox v-model="resolutionStopped" :disabled="resolving">已确认旧执行进程和在途变更已停止</el-checkbox>
          <el-checkbox v-model="resolutionConfirmed" :disabled="resolving">已亲自核实外部资源状态，确认解除此目标占用</el-checkbox>
          <el-button :disabled="!canResolve" :loading="resolving" @click="resolveOperation">记录核实并解除占用</el-button>
        </section>
        <p v-if="selected.status === 'NeedsAttention' && selected.kind.startsWith('storage.') && !storageAdmin && !selected.resolvedAt" class="hint">当前结果需要管理员核实。请复制任务 ID，在存储管理的动作策略中由管理员检查目标和源依赖；不要直接重新创建同名资源。<el-button link @click="copyTaskID">复制任务 ID</el-button></p>
      </template>
      <el-table :data="events" empty-text="暂无进度事件"><el-table-column prop="sequence" label="序号" width="70" /><el-table-column prop="message" label="进度记录" min-width="280" /><el-table-column label="时间" width="185"><template #default="{ row }">{{ displayTimestamp(row.createdAt) }}</template></el-table-column></el-table>
    </section>
  </el-drawer>
</template>

<script setup lang="ts">
import {storageCompletionLabel,storageStageLabel} from '../storage-workbench/storageWorkbenchModel'
import {reconcileSnapshotUse,type SnapshotUseStatus} from '@/api/storageSnapshots'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { ElMessageBox, ElMessage } from 'element-plus'
import { cancelResourceOperation, getResourceOperation, getResourceOperationEvents, isOperationActive, listResourceOperations, operationStatusLabel, resolveResourceOperation, type ResourceOperation, type ResourceOperationEvent } from '@/api/resourceOperations'
import { displayTimestamp, requestError, resourceLocation } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; operationId?: string; storageAdmin?:boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()
const router = useRouter()
const route=useRoute()
const items = ref<ResourceOperation[]>([]), selected = ref<ResourceOperation | null>(null), events = ref<ResourceOperationEvent[]>([])
const selectedId = ref(''), error = ref(''), detailError = ref(''), loading = ref(false), cancelling = ref(false)
interface DrainResult { message?: string; evictedPods?: number; cordoned?: boolean; timedOut?: boolean; pods?: Array<{ namespace: string; name: string; status: string; message: string }> }
const targetRef=computed(()=> (selected.value?.result?.createdRef || selected.value?.result?.target || selected.value?.target) as import('@/api/resourceExplorer').ResourceRef)
const snapshotUse=ref<SnapshotUseStatus>(),reconcilingUse=ref(false)
async function reconcileUse(){const op=selected.value;if(!op)return;reconcilingUse.value=true;try{snapshotUse.value=await reconcileSnapshotUse(op.target.clusterId,op.id)}catch(e){detailError.value=requestError(e)}finally{reconcilingUse.value=false}}
const drainResult = computed(() => selected.value?.kind === 'node-drain' ? selected.value.result as DrainResult | undefined : undefined)
const resolutionAbsent = ref(false), resolutionStopped = ref(false), resolutionConfirmed = ref(false), resolutionUID = ref(''), resolutionVersion = ref(''), resolving = ref(false)
const canResolve = computed(() => resolutionStopped.value && resolutionConfirmed.value && (resolutionAbsent.value || Boolean(resolutionUID.value.trim() && resolutionVersion.value.trim())))
let timer: ReturnType<typeof setTimeout> | null = null
let epoch = 0
let detailEpoch = 0

function stop() { epoch++; detailEpoch++; if (timer) clearTimeout(timer); timer = null; loading.value = false }
async function refresh() {
  if (!props.modelValue || loading.value) return
  if (cancelling.value || resolving.value) { if (timer) clearTimeout(timer); timer = setTimeout(refresh, 3000); return }
  const current = epoch
  loading.value = true; error.value = ''
  try { const result = await listResourceOperations(); if (current === epoch) items.value = result.items || [] }
  catch (err: any) { if (current === epoch) { items.value = []; error.value = requestError(err); if ([401, 403].includes(err.response?.status)) { selected.value = null; events.value = [] } } }
  finally { if (current === epoch) loading.value = false }
  if (current !== epoch) return
  if (selectedId.value) await loadSelected()
  if (current === epoch && props.modelValue) { if (timer) clearTimeout(timer); timer = setTimeout(refresh, 3000) }
}
async function loadSelected() {
  const id = selectedId.value, current = ++detailEpoch
  if (!id) return
  try {
    const operation = await getResourceOperation(id)
    if (current !== detailEpoch) return
    selected.value = operation; detailError.value = ''
    const after = events.value.length ? events.value[events.value.length - 1].sequence : 0
    const result = await getResourceOperationEvents(id, after)
    if (current !== detailEpoch) return
    const merged = new Map(events.value.map(event => [event.sequence, event]))
    for (const event of result.items || []) merged.set(event.sequence, event)
    events.value = [...merged.values()].sort((a, b) => a.sequence - b.sequence).slice(-500)
  } catch (err: any) { if (current === detailEpoch) { selected.value = null; events.value = []; detailError.value = requestError(err); if ([401, 403, 404].includes(err.response?.status)) items.value = items.value.filter(item => item.id !== id) } }
}
function selectOperation(operation: ResourceOperation) { selectedId.value = operation.id; selected.value = null; events.value = []; void loadSelected() }
async function cancel() {
  const target = selected.value
  if (!target || !isOperationActive(target.status) || target.cancelRequested) return
  const current = detailEpoch
  try { await ElMessageBox.confirm('取消只会请求停止后续步骤，不会恢复已经更改的资源。确认请求取消此任务？', '取消任务', { confirmButtonText: '请求取消', cancelButtonText: '继续执行', type: 'warning' }) } catch { return }
  cancelling.value = true
  try { const result = await cancelResourceOperation(target.id); if (current === detailEpoch) selected.value = result; await refresh() }
  catch (err: any) { if (current === detailEpoch) detailError.value = requestError(err) }
  finally { cancelling.value = false }
}
async function copyTaskID(){if(!selectedId.value)return;try{await navigator.clipboard.writeText(selectedId.value);ElMessage.success('已复制任务 ID')}catch{ElMessage.error('请手动复制上方任务 ID')}}
function viewTarget() { const location = selected.value && resourceLocation(targetRef.value); if (location) void router.push({...location,query:{...route.query,...location.query,operationId:undefined}}) }
async function resolveOperation() {
  const target = selected.value, current = detailEpoch
  if (!target || !canResolve.value || resolving.value || target.status !== 'NeedsAttention' || target.resolvedAt) return
  resolving.value = true; detailError.value = ''
  try {
    const result = await resolveResourceOperation(target.id, { acknowledgement: 'I_VERIFIED_EXTERNAL_STATE', expectedTargetUID: target.target.uid, observedUID: resolutionAbsent.value ? '' : resolutionUID.value.trim(), observedResourceVersion: resolutionAbsent.value ? '' : resolutionVersion.value.trim(), resourceAbsent: resolutionAbsent.value, executionStopped: resolutionStopped.value })
    if (current === detailEpoch) selected.value = result
    await refresh()
  } catch (err: any) { if (current === detailEpoch) detailError.value = requestError(err) }
  finally { resolving.value = false }
}
function resetResolution() { resolutionAbsent.value = false; resolutionStopped.value = false; resolutionConfirmed.value = false; resolutionUID.value = ''; resolutionVersion.value = '' }
watch(selectedId,()=>{snapshotUse.value=undefined;resetResolution()})
watch(() => [props.modelValue, props.operationId] as const, ([visible, id]) => {
  stop(); resetResolution(); items.value = []; selected.value = null; events.value = []; error.value = ''; detailError.value = ''; selectedId.value = id || ''
  if (visible) void refresh()
}, { immediate: true })
onBeforeUnmount(stop)
</script>

<style scoped>
.hint { font-size: 13px; color: #6b7280; line-height: 1.7; overflow-wrap: anywhere; }.toolbar { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; margin: 16px 0; font-size: 13px; color: #6b7280; }.detail { border-top: 1px solid #e5e7eb; margin-top: 28px; padding-top: 10px; }:deep(.el-alert) { margin: 12px 0; }
.resolution { display: flex; flex-direction: column; align-items: flex-start; gap: 10px; background: #fffbeb; border: 1px solid #fde68a; padding: 16px; margin: 20px 0; border-radius: 6px; }.resolution h4, .resolution p { margin: 0; }.resolution-fields { display: flex; gap: 16px; flex-wrap: wrap; }.resolution-fields label { display: flex; flex-direction: column; gap: 7px; font-size: 13px; }.resolution :deep(.el-checkbox) { height: auto; }.resolution :deep(.el-checkbox__label) { white-space: normal; }
</style>
