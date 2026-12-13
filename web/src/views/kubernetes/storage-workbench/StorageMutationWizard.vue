<template>
  <el-drawer
    :model-value="modelValue"
    :title="storageActionLabel(action)"
    size="min(760px, 100vw)"
    class="storage-ui storage-drawer storage-mutation-wizard"
    :close-on-click-modal="!submitting"
    :before-close="beforeClose"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <el-steps :active="step" finish-status="success" align-center class="mutation-steps"
      ><el-step title="填写参数" /><el-step title="预检查" /><el-step title="确认任务"
    /></el-steps>
    <div v-if="error" ref="errorSummary" class="mutation-error" role="alert" tabindex="-1">
      <el-alert type="error" :closable="false" :title="error" />
    </div>
    <p v-if="target" class="mutation-target">
      目标 {{ target.namespace ? `${target.namespace}/` : '' }}{{ target.name }}<small>UID {{ target.uid }}</small>
    </p>
    <el-alert
      v-if="capability && !capability.available"
      class="capability-alert"
      type="info"
      :closable="false"
      show-icon
      :title="capability.message || '此动作当前不可用'"
    />
    <h3 ref="stepHeading" tabindex="-1" class="step-heading">
      {{ ['设置变更参数', '核对预检查结果', '确认目标与变更'][step] }}
    </h3>

    <el-form
      v-if="step === 0"
      ref="formRef"
      :model="form"
      :rules="rules"
      label-position="top"
      :disabled="submitting || uncertain"
      class="mutation-form"
      @submit.prevent="precheck"
    >
      <div class="form-grid">
        <template v-if="action !== 'pvc.expand' && action !== 'snapshot.delete'">
          <el-form-item v-if="action !== 'storageclass.create'" label="命名空间" prop="namespace"
            ><el-input v-model="form.namespace" :disabled="!!source" /><small v-if="source" class="field-help"
              >使用来源资源所在命名空间</small
            ></el-form-item
          >
          <el-form-item label="新资源名称" prop="name"
            ><el-input v-model="form.name" placeholder="例如 app-data"
          /></el-form-item>
        </template>
        <template v-if="['pvc.create', 'pvc.expand', 'snapshot.restore'].includes(action)">
          <el-form-item label="目标容量（例如 10Gi）" prop="capacity"
            ><el-input v-model="form.capacity" placeholder="例如 20Gi" /><small
              v-if="action === 'pvc.expand'"
              class="field-help"
              >填写扩容后的总容量{{
                currentCapacity !== undefined ? `，当前申请 ${formatStorageWorkbenchBytes(currentCapacity)}` : ''
              }}</small
            ></el-form-item
          >
          <template v-if="action !== 'pvc.expand'">
            <el-form-item label="存储类选择"
              ><el-select v-model="form.storageClassMode"
                ><el-option label="使用唯一默认存储类" value="default" /><el-option
                  label="明确指定存储类"
                  value="named" /><el-option
                  v-if="action !== 'snapshot.restore'"
                  label="无存储类（静态卷）"
                  value="none" /></el-select
            ></el-form-item>
            <el-form-item v-if="form.storageClassMode === 'named'" label="存储类名称" prop="storageClassName"
              ><el-input v-model="form.storageClassName"
            /></el-form-item>
            <el-form-item label="访问模式" prop="accessModes"
              ><el-select v-model="form.accessModes" multiple
                ><el-option
                  v-for="mode in accessModes"
                  :key="mode.value"
                  :label="mode.label"
                  :value="mode.value" /></el-select
            ></el-form-item>
          </template>
        </template>
        <template v-if="action === 'storageclass.create'">
          <el-form-item label="供卷模板"
            ><el-select v-model="form.template"
              ><el-option
                v-for="value in ['csi-generic', 'nfs-subdir', 'local-path']"
                :key="value"
                :label="value"
                :value="value" /></el-select
          ></el-form-item>
          <el-form-item label="供应器 / CSI Driver" prop="provisioner"
            ><el-input v-model="form.provisioner"
          /></el-form-item>
          <el-form-item label="回收策略"
            ><el-select v-model="form.reclaimPolicy"
              ><el-option label="保留后端数据（Retain）" value="Retain" /><el-option
                label="随卷回收（Delete）"
                value="Delete" /></el-select
          ></el-form-item>
          <el-form-item label="绑定方式"
            ><el-select v-model="form.bindingMode"
              ><el-option label="立即绑定（Immediate）" value="Immediate" /><el-option
                label="等待首次使用方"
                value="WaitForFirstConsumer" /></el-select
          ></el-form-item>
          <el-form-item label="扩容能力"><el-checkbox v-model="form.expansion">允许卷扩容</el-checkbox></el-form-item>
        </template>
        <el-form-item v-if="action === 'snapshot.create'" label="快照类名称" prop="snapshotClassName"
          ><el-input v-model="form.snapshotClassName"
        /></el-form-item>
      </div>
      <details v-if="['pvc.create', 'snapshot.restore', 'storageclass.create'].includes(action)" class="advanced-form">
        <summary>高级配置</summary>
        <div class="form-grid">
          <template v-if="action !== 'storageclass.create'">
            <el-form-item label="卷模式"
              ><el-select v-model="form.volumeMode"
                ><el-option label="文件系统（Filesystem）" value="Filesystem" /><el-option
                  label="块设备（Block）"
                  value="Block" /></el-select
            ></el-form-item>
            <el-form-item v-if="action === 'pvc.create'" label="静态 PV 名称（可选）"
              ><el-input v-model="form.volumeName" placeholder="指定现有静态 PV"
            /></el-form-item>
          </template>
          <template v-else>
            <el-form-item label="参数 JSON（非敏感参数）" prop="parameters" class="full-width"
              ><el-input v-model="form.parameters" type="textarea" :rows="4"
            /></el-form-item>
            <el-form-item label="挂载选项（逗号分隔）" class="full-width"
              ><el-input v-model="form.mountOptions"
            /></el-form-item>
            <el-form-item label="允许拓扑 JSON（可选）" prop="allowedTopologies" class="full-width"
              ><el-input v-model="form.allowedTopologies" type="textarea" :rows="3"
            /></el-form-item>
          </template>
        </div>
      </details>
      <p v-if="action === 'storageclass.create'" class="field-help">创建存储类前，集群需要已有对应的驱动或供应器。</p>
      <p v-if="action === 'snapshot.delete'" class="field-help">
        预检查将核对快照、绑定 Content 与当前删除策略，再展示本次删除的影响。
      </p>
      <p v-if="action === 'snapshot.restore'" class="field-help">恢复会创建新的 PVC，原卷和业务挂载保持原状。</p>
    </el-form>

    <section v-if="plan && step > 0" class="plan" aria-label="存储变更预检查计划">
      <div class="plan-meta">
        <el-tag :type="planExpired && !uncertain ? 'warning' : 'info'" size="small">{{
          planExpired && !uncertain ? '计划已过期' : uncertain ? '提交结果待核实' : '预检查完成'
        }}</el-tag
        ><span>有效至 {{ formatStorageWorkbenchTime(plan.expiresAt) }}</span>
      </div>
      <el-alert
        v-if="planExpired && !uncertain"
        type="warning"
        :closable="false"
        title="预检查计划已过期，请重新检查后确认。"
      />
      <template v-if="step === 1">
        <el-descriptions :column="1" border
          ><el-descriptions-item
            v-for="(value, key) in plan.summary"
            :key="key"
            :label="summaryLabels[String(key)] || String(key)"
            >{{ summaryValue(String(key), value) }}</el-descriptions-item
          ></el-descriptions
        >
        <el-alert v-for="risk in plan.risks" :key="risk" :title="risk" type="warning" :closable="false" show-icon />
        <details v-if="plan.yaml" class="storage-evidence">
          <summary>查看脱敏 YAML</summary>
          <pre class="storage-code">{{ plan.yaml }}</pre>
        </details>
      </template>
      <template v-else>
        <dl class="storage-facts">
          <div class="full-width">
            <dt>目标资源</dt>
            <dd>{{ plan.target.namespace ? `${plan.target.namespace}/` : '' }}{{ plan.target.name }}</dd>
          </div>
          <div class="full-width">
            <dt>任务完成目标</dt>
            <dd>{{ storageCompletionLabel(plan.completionGoal) }}</dd>
          </div>
        </dl>
        <el-alert v-for="risk in plan.risks" :key="risk" :title="risk" type="warning" :closable="false" />
        <el-checkbox v-model="reviewed" :disabled="submitting || uncertain">已核对目标身份、变更内容和风险</el-checkbox>
        <label class="confirmation-label"
          >输入目标名称确认<el-input
            v-model="confirmationName"
            :disabled="submitting || uncertain"
            :placeholder="plan.target.name"
            aria-label="确认存储目标名称"
            autocomplete="off"
        /></label>
        <p v-if="uncertain" class="field-help">提交结果尚未确认。使用原计划恢复结果，避免产生重复任务。</p>
      </template>
    </section>
    <template #footer>
      <el-button v-if="step > 0 && !uncertain" :disabled="submitting || planning" @click="step = step === 2 ? 1 : 0">{{
        step === 2 ? '返回预检查' : '修改参数'
      }}</el-button>
      <el-button
        v-if="step === 0 || (planExpired && !uncertain)"
        class="storage-primary"
        :loading="planning"
        :disabled="submitting || uncertain || !capability?.available"
        @click="precheck"
        >{{ step === 0 ? '生成预检查计划' : '重新预检查' }}</el-button
      >
      <el-button v-else-if="step === 1" class="storage-primary" @click="step = 2">继续确认</el-button>
      <el-button v-else class="storage-primary" :loading="submitting" :disabled="!canSubmit" @click="submit">{{
        uncertain ? '使用原计划恢复提交结果' : '确认并提交任务'
      }}</el-button>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import type { ResourceRef } from '@/api/resourceExplorer'
import {
  createStoragePlan,
  getStorageCapabilities,
  getStoragePlan,
  submitStoragePlan,
  storageActionLabel,
  type StorageAction,
  type StoragePlan,
  type StorageCapability,
  type StoragePlanInput
} from '@/api/storagePlans'
import {
  formatStorageWorkbenchBytes,
  formatStorageWorkbenchTime,
  storageCompletionLabel
} from './storageWorkbenchModel'
import { newOperationKey } from '@/api/resourceOperations'
import { requestError } from '../resourceExplorerModel'

const props = defineProps<{
  modelValue: boolean
  clusterId: number
  action: StorageAction
  target?: ResourceRef
  source?: ResourceRef
  currentCapacity?: string | number
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; submitted: [string] }>()
const formRef = ref<FormInstance>()
const errorSummary = ref<HTMLElement>(),
  stepHeading = ref<HTMLElement>()
const step = ref(0)
const summaryLabels: Record<string, string> = {
  capacity: '申请容量',
  storageClassMode: '存储类选择',
  resolvedStorageClass: '解析后的存储类',
  volumeMode: '卷模式',
  accessModes: '访问模式',
  volumeName: '静态 PV',
  bindingMode: '绑定方式',
  mustNotExist: '目标当前必须不存在',
  oldRequest: '原申请容量',
  targetRequest: '目标申请容量',
  reportedCapacityBytes: '控制器报告容量',
  driver: '驱动',
  uid: '原对象 UID',
  resourceVersion: '原对象版本',
  template: '模板',
  provisioner: '供应器',
  reclaimPolicy: '回收策略',
  allowExpansion: '允许扩容',
  source: '源对象',
  snapshotClass: '快照类',
  deletionPolicy: '快照删除策略',
  completionGoal: '任务完成目标',
  sourceSnapshot: '源快照',
  content: '绑定 Content',
  restoreSizeBytes: '最小恢复大小',
  targetCapacity: '目标容量',
  storageClass: '目标存储类',
  sourceVolumeMode: '来源卷模式',
  snapshot: '所选快照'
}
const accessModes = [
  { value: 'ReadWriteOnce', label: '单节点读写（RWO）' },
  { value: 'ReadWriteMany', label: '多节点读写（RWX）' },
  { value: 'ReadOnlyMany', label: '多节点只读（ROX）' },
  { value: 'ReadWriteOncePod', label: '单 Pod 读写（RWOP）' }
]
function summaryValue(key: string, value: unknown) {
  if (key.endsWith('Bytes')) return formatStorageWorkbenchBytes(value as string)
  if (key === 'completionGoal') return storageCompletionLabel(String(value))
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (typeof value === 'object' && value !== null && 'kind' in value && 'name' in value)
    return `${value.kind} / ${'namespace' in value && value.namespace ? String(value.namespace) + '/' : ''}${value.name} · UID ${'uid' in value && value.uid ? value.uid : '创建前不存在'}`
  return typeof value === 'object' ? JSON.stringify(value) : value
}
const initialForm = () => ({
  namespace: 'default',
  name: '',
  capacity: props.action === 'pvc.expand' ? '' : '10Gi',
  storageClassMode: 'default',
  storageClassName: '',
  volumeName: '',
  accessModes: ['ReadWriteOnce'],
  volumeMode: 'Filesystem',
  template: 'csi-generic',
  provisioner: '',
  parameters: '{}',
  mountOptions: '',
  allowedTopologies: '[]',
  reclaimPolicy: 'Retain',
  bindingMode: 'WaitForFirstConsumer',
  expansion: false,
  snapshotClassName: ''
})
const form = reactive(initialForm())
function jsonRule(array: boolean) {
  return (_rule: unknown, value: string, done: (error?: Error) => void) => {
    try {
      const parsed = JSON.parse(value)
      if (array ? !Array.isArray(parsed) : !parsed || typeof parsed !== 'object' || Array.isArray(parsed))
        throw new Error()
      done()
    } catch {
      done(new Error(array ? '请输入有效的 JSON 数组' : '请输入有效的 JSON 对象'))
    }
  }
}
const rules: FormRules = {
  namespace: [{ required: true, whitespace: true, message: '请输入命名空间', trigger: 'blur' }],
  name: [{ required: true, whitespace: true, message: '请输入新资源名称', trigger: 'blur' }],
  capacity: [{ required: true, whitespace: true, message: '请输入目标容量，例如 20Gi', trigger: 'blur' }],
  storageClassName: [{ required: true, whitespace: true, message: '请输入存储类名称', trigger: 'blur' }],
  provisioner: [{ required: true, whitespace: true, message: '请输入供应器或 CSI Driver', trigger: 'blur' }],
  snapshotClassName: [{ required: true, whitespace: true, message: '请输入快照类名称', trigger: 'blur' }],
  accessModes: [{ type: 'array', required: true, min: 1, message: '至少选择一种访问模式', trigger: 'change' }],
  parameters: [{ validator: jsonRule(false), trigger: 'blur' }],
  allowedTopologies: [{ validator: jsonRule(true), trigger: 'blur' }]
}
const plan = ref<StoragePlan>(),
  capability = ref<StorageCapability>(),
  error = ref(''),
  reviewed = ref(false),
  confirmationName = ref(''),
  planning = ref(false),
  submitting = ref(false),
  uncertain = ref(false)
const clockNow = ref(Date.now())
let key = '',
  epoch = 0,
  controller: AbortController | undefined,
  capEpoch = 0,
  capController: AbortController | undefined,
  expiryTimer: ReturnType<typeof setInterval> | undefined
const planExpired = computed(
  () =>
    !!plan.value &&
    (!Number.isFinite(Date.parse(plan.value.expiresAt)) || Date.parse(plan.value.expiresAt) <= clockNow.value)
)
const canSubmit = computed(
  () =>
    step.value === 2 &&
    !!plan.value &&
    reviewed.value &&
    confirmationName.value === plan.value.target.name &&
    !planning.value &&
    !submitting.value &&
    (uncertain.value || !planExpired.value)
)
function input(): StoragePlanInput {
  const action = props.action
  const result: StoragePlanInput = { action }
  if (action === 'pvc.expand' || action === 'snapshot.delete') result.target = props.target
  else {
    result.namespace = form.namespace
    result.name = form.name
  }
  if (props.source) result.source = props.source
  if (['pvc.create', 'pvc.expand', 'snapshot.restore'].includes(action)) {
    result.capacity = form.capacity
    if (action !== 'pvc.expand') {
      result.accessModes = form.accessModes
      result.volumeMode = form.volumeMode
      result.storageClassMode = form.storageClassMode
      if (form.storageClassMode === 'named') result.storageClassName = form.storageClassName
      if (action === 'pvc.create') result.volumeName = form.volumeName
    }
  }
  if (action === 'snapshot.create') result.snapshotClassName = form.snapshotClassName
  if (action === 'storageclass.create') {
    delete result.namespace
    delete result.name
    result.template = {
      name: form.name,
      template: form.template,
      provisioner: form.provisioner,
      parameters: JSON.parse(form.parameters),
      allowedTopologies: JSON.parse(form.allowedTopologies),
      mountOptions: form.mountOptions
        .split(',')
        .map((value) => value.trim())
        .filter(Boolean),
      reclaimPolicy: form.reclaimPolicy,
      volumeBindingMode: form.bindingMode,
      allowVolumeExpansion: form.expansion
    }
  }
  return result
}
function invalidate() {
  ++epoch
  controller?.abort()
  plan.value = undefined
  planning.value = false
  reviewed.value = false
  confirmationName.value = ''
  key = ''
  step.value = 0
}
async function focusError() {
  await nextTick()
  errorSummary.value?.focus()
}
async function loadCapabilities() {
  if (!props.modelValue) return
  const current = ++capEpoch
  capController?.abort()
  capController = new AbortController()
  capability.value = undefined
  try {
    const result = await getStorageCapabilities(
      props.clusterId,
      props.target?.namespace || form.namespace,
      props.target?.name || '',
      capController.signal
    )
    if (current === capEpoch) capability.value = result.actions[props.action]
  } catch (cause) {
    if (current === capEpoch) error.value = requestError(cause)
  }
}
async function precheck() {
  if (!capability.value?.available || submitting.value || uncertain.value) return
  error.value = ''
  if (formRef.value && !(await formRef.value.validate().catch(() => false))) {
    error.value = '请先修正标记的表单字段。'
    const advanced = formRef.value.$el.querySelector('details:has(.is-error)') as HTMLDetailsElement | null
    if (advanced) advanced.open = true
    await focusError()
    return
  }
  invalidate()
  const current = epoch
  controller = new AbortController()
  planning.value = true
  try {
    const data = JSON.parse(JSON.stringify(input())) as StoragePlanInput
    const result = await createStoragePlan(props.clusterId, data, controller.signal)
    if (current !== epoch) return
    plan.value = result
    clockNow.value = Date.now()
    key = newOperationKey()
    step.value = 1
  } catch (cause) {
    if (current === epoch) {
      error.value = requestError(cause)
      await focusError()
    }
  } finally {
    if (current === epoch) planning.value = false
  }
}
async function submit() {
  if (!canSubmit.value || !plan.value) return
  const currentPlan = plan.value,
    current = epoch
  submitting.value = true
  error.value = ''
  try {
    if (uncertain.value) {
      const recovered = await getStoragePlan(props.clusterId, currentPlan.id)
      if (current !== epoch) return
      if (recovered.operationId) {
        uncertain.value = false
        emit('submitted', recovered.operationId)
        emit('update:modelValue', false)
        return
      }
    }
    const operation = await submitStoragePlan(props.clusterId, currentPlan, key)
    if (current !== epoch) return
    uncertain.value = false
    emit('submitted', operation.id)
    emit('update:modelValue', false)
  } catch (cause: any) {
    if (current !== epoch) return
    error.value = requestError(cause)
    uncertain.value = !cause.response || cause.response.status >= 500
    if (!uncertain.value && [403, 404, 409, 428].includes(cause.response?.status)) invalidate()
    await focusError()
  } finally {
    submitting.value = false
  }
}
async function beforeClose(done: () => void) {
  if (submitting.value) return
  if (uncertain.value) {
    try {
      await ElMessageBox.confirm('尚未确认提交结果。关闭后可在“我的存储任务”中恢复读取。确认关闭？', '提交结果待核实', {
        type: 'warning'
      })
    } catch {
      return
    }
  }
  done()
}
watch(
  () => JSON.stringify(form),
  () => {
    if (!submitting.value && !uncertain.value) invalidate()
  },
  { flush: 'sync' }
)
watch(
  () => form.namespace,
  () => {
    void loadCapabilities()
  }
)
watch(
  () => [props.modelValue, props.clusterId, props.action, props.target?.uid, props.source?.uid],
  () => {
    invalidate()
    ++capEpoch
    capController?.abort()
    uncertain.value = false
    error.value = ''
    capability.value = undefined
    if (props.modelValue) {
      Object.assign(form, initialForm(), { namespace: props.source?.namespace || props.target?.namespace || 'default' })
      void loadCapabilities()
    }
  },
  { immediate: true }
)
watch(step, async () => {
  await nextTick()
  stepHeading.value?.focus()
})
watch(
  () => plan.value?.expiresAt,
  (value) => {
    if (expiryTimer) clearInterval(expiryTimer)
    if (value)
      expiryTimer = setInterval(() => {
        clockNow.value = Date.now()
      }, 1000)
  }
)
onBeforeUnmount(() => {
  ++epoch
  ++capEpoch
  controller?.abort()
  capController?.abort()
  if (expiryTimer) clearInterval(expiryTimer)
})
</script>
<style scoped>
.mutation-steps {
  margin-bottom: 28px;
}
.mutation-steps :deep(.el-step__title) {
  font-size: 13px;
}
.step-heading {
  font-size: 17px;
  margin: 0 0 20px;
}
.mutation-error,
.capability-alert {
  margin-bottom: 18px;
}
.mutation-target {
  margin: 0 0 20px;
  overflow-wrap: anywhere;
}
.mutation-target small {
  display: block;
  color: var(--storage-muted);
  font-size: 12px;
  margin-top: 4px;
}
.form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 20px;
}
.full-width {
  grid-column: 1 / -1;
}
.mutation-form :deep(.el-select) {
  width: 100%;
}
.field-help {
  display: block;
  font-size: 12px;
  line-height: 1.7;
  color: var(--storage-muted);
  margin: 6px 0 0;
}
.advanced-form {
  border-top: 1px solid var(--storage-border);
  padding-top: 14px;
  margin-bottom: 16px;
}
.advanced-form summary {
  cursor: pointer;
  margin-bottom: 16px;
}
.plan {
  display: grid;
  gap: 18px;
}
.plan-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--storage-muted);
}
.plan :deep(.el-checkbox) {
  height: auto;
}
.plan :deep(.el-checkbox__label) {
  white-space: normal;
  line-height: 1.6;
}
.confirmation-label {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
@media (max-width: 640px) {
  .form-grid {
    grid-template-columns: 1fr;
  }
  .mutation-steps {
    margin-bottom: 20px;
  }
}
</style>
