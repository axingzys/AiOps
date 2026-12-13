<template>
  <el-drawer
    class="storage-ui storage-drawer"
    :model-value="modelValue"
    title="存储动作策略"
    size="min(800px,100vw)"
    @update:model-value="emit('update:modelValue', $event)"
    ><el-alert v-if="error" type="error" :closable="false" :title="error" />
    <p class="hint">
      部署开关与这里的共享策略同时启用才允许写入。停用阻止后续变更，不会撤销已经提交到 Kubernetes 的请求。
    </p>
    <el-button :loading="loading" @click="reload">刷新策略与实例确认</el-button
    ><template v-if="status"
      ><p>
        共享版本 {{ status.revision }} ·
        {{ status.allInstancesAcknowledged ? '所有登记实例已确认' : '仍有实例未确认' }} · 在途任务 {{ status.inFlight }}
      </p>
      <el-alert
        v-if="status.instancesTruncated"
        type="warning"
        title="实例清单达到上限，不能确认所有实例已停用"
        :closable="false"
      /><el-table class="storage-table" :data="status.policies"
        ><el-table-column label="动作"
          ><template #default="{ row }">{{ storageActionLabel(row.action) }}</template></el-table-column
        ><el-table-column label="共享策略"
          ><template #default="{ row }">{{ row.enabled ? '启用' : '停用' }}</template></el-table-column
        ><el-table-column label="变更"
          ><template #default="{ row }"
            ><el-button :disabled="loading" @click="change(row)">{{
              row.enabled ? '停用' : '启用'
            }}</el-button></template
          ></el-table-column
        ></el-table
      ><el-table class="storage-table" :data="status.instances"
        ><el-table-column prop="id" label="执行实例" min-width="260" /><el-table-column
          prop="revision"
          label="确认版本"
        /><el-table-column prop="lastSeenAt" label="最后观察时间" min-width="190" /><el-table-column label="人工处置"
          ><template #default="{ row }"
            ><el-button :disabled="loading" link @click="retire(row.id)">已核实停机，注销实例</el-button></template
          ></el-table-column
        ></el-table
      ></template
    >
    <section class="verification">
      <h3>按任务 ID 核实占用</h3>
      <p class="hint">管理员仅取得目标身份与当前读取结果。这里不展示其他操作者的任务正文或历史。</p>
      <el-input v-model="operationId" placeholder="输入待核实的存储任务 ID" /><el-button
        :disabled="loading || !operationId"
        @click="verify"
        >读取核实上下文</el-button
      ><template v-if="verification"
        ><p>
          {{ verification.kind }} · {{ verification.target.namespace }}/{{ verification.target.name }} ·
          {{ verification.status }}
        </p>
        <p>
          当前
          {{
            verification.resourceAbsent
              ? '对象不存在'
              : `UID ${verification.liveRef?.uid} · RV ${verification.liveRef?.resourceVersion}`
          }}
        </p>
        <el-checkbox v-model="stopped">已亲自核实旧进程及在途请求停止</el-checkbox
        ><el-checkbox v-model="externalVerified">已亲自核实外部资源结果</el-checkbox
        ><el-button
          :disabled="
            !stopped ||
            !externalVerified ||
            loading ||
            verification.status !== 'NeedsAttention' ||
            verification.resolved
          "
          @click="release"
          >记录核实并解除目标占用</el-button
        ><el-alert
          v-if="verification.sourceDependencyHeld"
          type="warning"
          :closable="false"
          title="此恢复任务仍持有源快照依赖，解除目标占用不会自动释放源依赖。"
        /><el-checkbox v-if="verification.sourceDependencyHeld" v-model="dependencyVerified"
          >已亲自核实目标供卷结果或其他外部处理，确认该任务不再需要源快照</el-checkbox
        ><el-button
          v-if="verification.sourceDependencyHeld"
          :disabled="
            !stopped ||
            !externalVerified ||
            !dependencyVerified ||
            loading ||
            ['Pending', 'Running'].includes(verification.status)
          "
          @click="releaseDependency"
          >记录核实并释放源依赖</el-button
        ></template
      >
    </section></el-drawer
  >
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { ElMessageBox } from 'element-plus'
import { releaseSnapshotUse } from '@/api/storageSnapshots'
import { resolveResourceOperation } from '@/api/resourceOperations'
import {
  getStorageVerification,
  type StorageVerification,
  getStoragePolicies,
  updateStoragePolicy,
  retireStorageInstance,
  storageActionLabel,
  type StoragePolicy,
  type StoragePolicyStatus
} from '@/api/storagePlans'
import { requestError } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; clusterId: number }>(),
  emit = defineEmits<{ 'update:modelValue': [boolean] }>()
const dependencyVerified = ref(false)
async function releaseDependency() {
  const v = verification.value
  if (!v || !stopped.value || !externalVerified.value || !dependencyVerified.value) return
  loading.value = true
  try {
    await releaseSnapshotUse(props.clusterId, v.id, v.target, v.liveRef)
    await verify()
  } catch (e) {
    error.value = requestError(e)
  } finally {
    loading.value = false
  }
}
const operationId = ref(''),
  verification = ref<StorageVerification>(),
  stopped = ref(false),
  externalVerified = ref(false)
async function verify() {
  verification.value = undefined
  stopped.value = false
  externalVerified.value = false
  dependencyVerified.value = false
  error.value = ''
  try {
    verification.value = await getStorageVerification(props.clusterId, operationId.value.trim())
  } catch (e) {
    error.value = requestError(e)
  }
}
async function release() {
  const v = verification.value
  if (!v || !stopped.value || !externalVerified.value) return
  loading.value = true
  try {
    await resolveResourceOperation(v.id, {
      acknowledgement: 'I_VERIFIED_EXTERNAL_STATE',
      executionStopped: true,
      expectedTargetUID: v.target.uid,
      observedUID: v.liveRef?.uid || '',
      observedResourceVersion: v.liveRef?.resourceVersion || '',
      resourceAbsent: v.resourceAbsent
    })
    await verify()
  } catch (e) {
    error.value = requestError(e)
  } finally {
    loading.value = false
  }
}
const status = ref<StoragePolicyStatus>(),
  error = ref(''),
  loading = ref(false)
let epoch = 0
async function reload() {
  const current = ++epoch
  loading.value = true
  error.value = ''
  try {
    const data = await getStoragePolicies(props.clusterId)
    if (current === epoch) status.value = data
  } catch (e) {
    if (current === epoch) {
      status.value = undefined
      error.value = requestError(e)
    }
  } finally {
    if (current === epoch) loading.value = false
  }
}
async function change(p: StoragePolicy) {
  try {
    await ElMessageBox.confirm(
      `确认${p.enabled ? '停用' : '启用'}“${storageActionLabel(p.action)}”？已发送的请求不会自动回滚。`,
      '修改共享动作策略',
      { type: 'warning' }
    )
  } catch {
    return
  }
  loading.value = true
  try {
    await updateStoragePolicy(props.clusterId, p, !p.enabled)
    await reload()
  } catch (e) {
    error.value = requestError(e)
    loading.value = false
  }
}
async function retire(id: string) {
  try {
    await ElMessageBox.confirm(
      '必须亲自确认此实例进程已停止，且不存在在途执行。最后观察时间过期不等于进程已停止。确认注销？',
      '记录实例停机核实',
      { type: 'warning', confirmButtonText: '已核实停止，注销' }
    )
  } catch {
    return
  }
  loading.value = true
  try {
    await retireStorageInstance(props.clusterId, id)
    await reload()
  } catch (e) {
    error.value = requestError(e)
    loading.value = false
  }
}
watch(
  () => [props.modelValue, props.clusterId],
  () => {
    ++epoch
    verification.value = undefined
    operationId.value = ''
    status.value = undefined
    error.value = ''
    if (props.modelValue) void reload()
  },
  { immediate: true }
)
</script>
<style scoped>
.hint {
  color: var(--storage-muted);
  font-size: 13px;
  line-height: 1.7;
}
.verification {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 26px;
}
.verification :deep(.el-checkbox__label) {
  white-space: normal;
}
.el-table {
  margin-top: 18px;
}
</style>
