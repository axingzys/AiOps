<template>
  <el-dialog :model-value="modelValue" :title="`${actionLabel} Helm 应用`" width="min(930px, 96vw)" :close-on-click-modal="false" @update:model-value="emit('update:modelValue', $event)">
    <p class="context">{{ clusterName }} · {{ context?.namespace || '选择已有命名空间' }} / {{ context?.releaseName || '新 Release' }}</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <template v-if="!plan">
      <p class="hint">先生成计划并审核资源变更，再提交执行。当前支持 Secrets 存储的 Release，以及已有命名空间内的资源；不支持 hooks、CRD、lookup 和集群级资源。</p>
      <el-form label-position="top" :disabled="planning">
        <div class="form-row"><el-form-item label="已有命名空间"><el-input v-model="namespace" :disabled="context?.action !== 'install'" aria-label="变更命名空间" /></el-form-item><el-form-item label="Release 名称"><el-input v-model="releaseName" :disabled="context?.action !== 'install'" aria-label="变更 Release 名称" /></el-form-item></div>
        <template v-if="context?.action !== 'rollback'">
          <el-form-item label="Chart 包（.tgz，最大 2 MiB）"><input :key="fileInputKey" type="file" accept=".tgz,.tar.gz" :disabled="planning" aria-label="上传 Chart 包" @change="selectArchive" /><span class="hint">{{ archiveName }}</span></el-form-item>
          <el-form-item label="覆盖 Values（YAML，可选）"><el-input v-model="valuesYaml" type="textarea" :rows="6" placeholder="填写本次变更的 Values" aria-label="覆盖 Values" /></el-form-item>
          <el-alert v-if="context?.action === 'upgrade'" title="升级使用新 Chart 默认值和本次填写的 Values；不会沿用旧 Release 的自定义 Values，请提供完整的覆盖配置。" type="warning" :closable="false" />
          <p class="hint">Values 正文仅用于生成和执行计划，不会写入浏览器存储；计划仅展示脱敏的资源差异。</p>
        </template>
        <el-form-item v-else label="回滚目标修订">{{ context.targetRevision }}</el-form-item>
        <el-form-item label="执行超时（秒）"><el-input-number v-model="timeoutSeconds" :min="30" :max="600" :step="30" /></el-form-item>
      </el-form>
    </template>
    <template v-else>
      <el-descriptions :column="2" border><el-descriptions-item label="Release">{{ plan.namespace }}/{{ plan.releaseName }}</el-descriptions-item><el-descriptions-item label="动作">{{ actionLabel }}</el-descriptions-item><el-descriptions-item label="Chart">{{ plan.chart.name }} {{ plan.chart.version }}</el-descriptions-item><el-descriptions-item label="基于修订">{{ plan.baseRevision || '尚未安装' }}</el-descriptions-item><el-descriptions-item label="计划有效期">{{ displayTimestamp(plan.expiresAt) }}</el-descriptions-item><el-descriptions-item label="目标修订">{{ plan.targetRevision || '新修订' }}</el-descriptions-item></el-descriptions>
      <h3>资源变更摘要</h3><p>新增 {{ plan.summary.creates }} · 更新 {{ plan.summary.updates }} · 删除 {{ plan.summary.deletes }}</p>
      <p class="hint">以下展示资源身份和变更类型，配置字段与敏感正文已隐藏。</p>
      <el-table :data="plan.changes" max-height="320"><el-table-column label="变更" width="90"><template #default="{ row }">{{ changeLabel(row.change) }}</template></el-table-column><el-table-column prop="kind" label="类型" min-width="140" /><el-table-column prop="namespace" label="命名空间" min-width="150" /><el-table-column prop="name" label="名称" min-width="180" /></el-table>
      <h3>影响与风险</h3><el-alert v-for="risk in plan.risks" :key="risk" :title="risk" type="warning" :closable="false" /><p v-if="!plan.risks.length" class="hint">计划未列出额外风险；仍需确认资源变更符合预期。</p>
      <el-alert v-if="expired" title="计划已过期，请重新生成后确认。" type="warning" :closable="false" />
      <div class="confirmation"><el-checkbox v-model="acknowledged" :disabled="submitting">已审核上述变更与风险；取消任务不会自动回滚变更。</el-checkbox><label>输入 Release 名称确认<el-input v-model="confirmationName" :disabled="submitting" :placeholder="plan.releaseName" aria-label="确认 Release 名称" /></label></div>
      <p v-if="submissionAttempted" class="hint">重复点击提交会沿用同一操作标识，以便恢复上一次提交结果。</p>
    </template>
    <template #footer><el-button :disabled="submitting" @click="emit('update:modelValue', false)">关闭</el-button><el-button v-if="plan" :disabled="submitting" @click="editPlan">重新生成计划</el-button><el-button v-if="!plan" type="primary" :disabled="!canPlan" :loading="planning" @click="generatePlan">生成变更计划</el-button><el-button v-else type="primary" :disabled="!canSubmit" :loading="submitting" @click="submit">确认并提交任务</el-button></template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { createHelmPlan, submitHelmPlan, type HelmChangeContext, type HelmChangePlan } from '@/api/helmChanges'
import { newOperationKey } from '@/api/resourceOperations'
import { displayTimestamp, requestError } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; context: HelmChangeContext | null; clusterName: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; submitted: [id: string] }>()
const namespace = ref(''), releaseName = ref(''), valuesYaml = ref(''), archive = ref(''), archiveName = ref(''), error = ref('')
const plan = ref<HelmChangePlan | null>(null), planning = ref(false), submitting = ref(false), acknowledged = ref(false), confirmationName = ref('')
const timeoutSeconds = ref(300), now = ref(Date.now()), fileInputKey = ref(0), submissionAttempted = ref(false)
let epoch = 0, archiveEpoch = 0
let idempotencyKey = ''
let timer: ReturnType<typeof setInterval> | null = null
const actionLabel = computed(() => ({ install: '安装', upgrade: '升级', rollback: '回滚' }[props.context?.action || 'install']))
const canPlan = computed(() => Boolean(props.context && namespace.value.trim() && releaseName.value.trim() && (props.context.action === 'rollback' ? (props.context.targetRevision || 0) > 0 : archive.value)))
const expired = computed(() => Boolean(plan.value && (!Number.isFinite(Date.parse(plan.value.expiresAt)) || now.value >= Date.parse(plan.value.expiresAt))))
const canSubmit = computed(() => Boolean(plan.value && !expired.value && acknowledged.value && confirmationName.value === plan.value.releaseName))
function changeLabel(change: string) { return ({ create: '新增', update: '更新', delete: '删除' } as Record<string, string>)[change] || change }

async function selectArchive(event: Event) {
  const input = event.target as HTMLInputElement, file = input.files?.[0], current = ++archiveEpoch
  archive.value = ''; archiveName.value = ''; error.value = ''
  if (!file) return
  if (file.size > 2 * 1024 * 1024 || !/\.(tgz|tar\.gz)$/i.test(file.name)) { error.value = '请选择不超过 2 MiB 的 .tgz Chart 包'; input.value = ''; return }
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    let binary = ''
    for (let offset = 0; offset < bytes.length; offset += 8192) binary += String.fromCharCode(...bytes.subarray(offset, offset + 8192))
    if (current === archiveEpoch) { archive.value = btoa(binary); archiveName.value = `${file.name}（${Math.ceil(file.size / 1024)} KiB）` }
  } catch { if (current === archiveEpoch) error.value = 'Chart 包读取失败，请重新选择' }
}
async function generatePlan() {
  const context = props.context
  if (!context || !canPlan.value || planning.value) return
  const current = epoch
  planning.value = true; error.value = ''
  try {
    const result = await createHelmPlan(context.clusterId, { action: context.action, namespace: namespace.value.trim(), releaseName: releaseName.value.trim(), timeoutSeconds: timeoutSeconds.value, ...(context.action === 'rollback' ? { targetRevision: context.targetRevision } : { chartArchive: archive.value, valuesYaml: valuesYaml.value }) })
    if (current !== epoch) return
    plan.value = result; acknowledged.value = false; confirmationName.value = ''; now.value = Date.now(); idempotencyKey = newOperationKey(); submissionAttempted.value = false
  } catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) planning.value = false }
}
function editPlan() { plan.value = null; acknowledged.value = false; confirmationName.value = ''; error.value = ''; idempotencyKey = ''; submissionAttempted.value = false }
async function submit() {
  const context = props.context, target = plan.value
  now.value = Date.now()
  if (!context || !target || !canSubmit.value || submitting.value) return
  const current = epoch
  submitting.value = true; submissionAttempted.value = true; error.value = ''
  try {
    const operation = await submitHelmPlan(context.clusterId, { planId: target.id, planDigest: target.digest, idempotencyKey })
    if (current !== epoch) return
    emit('submitted', operation.id); emit('update:modelValue', false)
  } catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) submitting.value = false }
}
function reset() { epoch++; archiveEpoch++; plan.value = null; archive.value = ''; archiveName.value = ''; valuesYaml.value = ''; error.value = ''; planning.value = false; submitting.value = false; acknowledged.value = false; confirmationName.value = ''; idempotencyKey = ''; submissionAttempted.value = false; fileInputKey.value++; if (timer) clearInterval(timer); timer = null }
watch(() => [props.modelValue, props.context] as const, ([visible, context]) => { reset(); if (visible && context) { namespace.value = context.namespace; releaseName.value = context.releaseName; timeoutSeconds.value = 300; timer = setInterval(() => { now.value = Date.now() }, 1000) } }, { immediate: true })
onBeforeUnmount(reset)
</script>

<style scoped>
.context { color: #374151; overflow-wrap: anywhere; }.hint { font-size: 13px; color: #6b7280; line-height: 1.7; }.form-row { display: flex; gap: 18px; }.form-row :deep(.el-form-item) { flex: 1; }.confirmation { border-top: 1px solid #e5e7eb; padding-top: 18px; margin-top: 20px; display: flex; flex-direction: column; gap: 14px; }.confirmation label { display: flex; flex-direction: column; gap: 8px; max-width: 400px; font-size: 13px; }.confirmation :deep(.el-checkbox) { height: auto; white-space: normal; }.confirmation :deep(.el-checkbox__label) { white-space: normal; }h3 { font-size: 16px; margin: 24px 0 12px; }:deep(.el-alert) { margin: 12px 0; }@media(max-width: 600px) { .form-row { flex-direction: column; gap: 0; } }
</style>
