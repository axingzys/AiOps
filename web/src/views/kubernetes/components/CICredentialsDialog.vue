<template>
  <el-dialog :model-value="modelValue" title="CI 发布凭证" width="min(950px, 96vw)" :close-on-click-modal="false" @update:model-value="emit('update:modelValue', $event)">
    <p class="hint">凭证仅允许发布到绑定的 Deployment UID 和容器，镜像必须使用 SHA-256 摘要。流水线使用独立短期凭证；提交发布后可在“我的操作”核实结果。</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <section v-if="target" class="issue-section">
      <h3>签发目标</h3><p>{{ target.clusterId }} / {{ target.namespace }} / {{ target.name }} <small>UID：{{ target.uid }}</small></p>
      <el-skeleton v-if="targetLoading" :rows="2" animated />
      <el-form v-else-if="liveTarget" label-position="top" :disabled="issuing"><div class="fields"><el-form-item label="凭证名称"><el-input v-model="name" aria-label="CI 凭证名称" /></el-form-item><el-form-item label="目标容器"><el-select v-model="container" aria-label="CI 目标容器"><el-option v-for="item in containers" :key="item" :label="item" :value="item" /></el-select></el-form-item><el-form-item label="有效期（秒，最长 24 小时）"><el-input-number v-model="ttlSeconds" :min="60" :max="86400" :step="60" /></el-form-item></div><el-button :disabled="!name.trim() || !container || Boolean(token)" :loading="issuing" @click="issue">签发短期凭证</el-button></el-form>
    </section>
    <p v-else class="hint">从资源检索中打开 Deployment 身份，选择“签发 CI 凭证”可绑定发布目标。</p>
    <section v-if="token" class="token-section" aria-label="一次性发布凭证">
      <h3>仅本次显示的凭证</h3><p>请立即保存到流水线密钥变量 OPSHUB_CI_TOKEN。关闭窗口后不能再次查看。</p><el-input :model-value="token" type="textarea" readonly :rows="3" aria-label="一次性 CI 凭证" /><el-button @click="copyToken">复制凭证</el-button>
      <h4>流水线请求示例</h4><pre>{{ example }}</pre><p class="hint">镜像摘要、预期资源版本和幂等键需由流水线提供。相同请求的重试沿用幂等键；版本冲突需先核实目标变化。</p>
    </section>
    <div class="list-heading"><h3>我的发布凭证</h3><el-button :loading="loading" @click="loadList">刷新列表</el-button></div>
    <el-table :data="items" v-loading="loading" empty-text="暂无发布凭证"><el-table-column prop="name" label="名称" min-width="150" /><el-table-column label="目标" min-width="210"><template #default="{ row }">{{ row.target.namespace }}/{{ row.target.name }} · {{ row.container }}</template></el-table-column><el-table-column label="有效期" min-width="180"><template #default="{ row }">{{ displayTimestamp(row.expiresAt) }}</template></el-table-column><el-table-column label="状态" min-width="100"><template #default="{ row }">{{ row.revokedAt ? '已吊销' : Date.parse(row.expiresAt) <= Date.now() ? '已过期' : '有效' }}</template></el-table-column><el-table-column label="操作" width="90"><template #default="{ row }"><el-button link :disabled="Boolean(row.revokedAt) || revoking" @click="revoke(row)">吊销</el-button></template></el-table-column></el-table>
    <template #footer><el-button @click="emit('update:modelValue', false)">关闭</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { createCICredential, getDeploymentCITarget, listCICredentials, revokeCICredential, type CICredential } from '@/api/ciCredentials'
import type { ResourceRef } from '@/api/resourceExplorer'
import { displayTimestamp, requestError } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; target: ResourceRef | null }>()
const emit = defineEmits<{ 'update:modelValue': [visible: boolean] }>()
const items = ref<CICredential[]>([]), liveTarget = ref<ResourceRef | null>(null), containers = ref<string[]>([]), container = ref(''), name = ref(''), ttlSeconds = ref(3600)
const token = ref(''), issued = ref<CICredential | null>(null), error = ref(''), loading = ref(false), targetLoading = ref(false), issuing = ref(false), revoking = ref(false)
let epoch = 0, listEpoch = 0
const example = computed(() => [
  `# 使用流水线密钥变量中的短期 CI 凭证，先读取绑定目标的当前资源版本`,
  `curl '${window.location.origin}/api/v1/public/kubernetes/ci/target' -H "Authorization: Bearer $OPSHUB_CI_TOKEN"`,
  `# 将上一步 target.resourceVersion 填入 expectedResourceVersion，并替换镜像摘要与提交 SHA`,
  `curl -X POST '${window.location.origin}/api/v1/public/kubernetes/ci/releases' -H "Authorization: Bearer $OPSHUB_CI_TOKEN" -H 'Content-Type: application/json' -d '${JSON.stringify({ image: 'registry.example/app@sha256:' + '0'.repeat(64), expectedResourceVersion: 'CURRENT_RESOURCE_VERSION', idempotencyKey: 'unique-build-and-target-id', source: { commit: '0123456789abcdef0123456789abcdef01234567', repository: 'repository-name', buildUrl: 'https://ci.example/build/123' } })}'`,
].join('\n'))
async function loadList() { const current = ++listEpoch; loading.value = true; try { const result = await listCICredentials(); if (current === listEpoch) items.value = result.items || [] } catch (err: any) { if (current === listEpoch) { items.value = []; error.value = requestError(err) } } finally { if (current === listEpoch) loading.value = false } }
async function issue() {
  const target = liveTarget.value, current = epoch
  if (!target || issuing.value || token.value || !name.value.trim() || !containers.value.includes(container.value)) return
  issuing.value = true; error.value = ''
  try { const result = await createCICredential({ name: name.value.trim(), target, container: container.value, ttlSeconds: ttlSeconds.value }); if (current === epoch) { token.value = result.token; issued.value = result.credential; await loadList() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) issuing.value = false }
}
async function revoke(credential: CICredential) {
  const current = epoch
  try { await ElMessageBox.confirm(`吊销 ${credential.name} 后，流水线不能再用它发起或查询发布。已提交变更不会撤销。`, '吊销发布凭证', { confirmButtonText: '吊销', cancelButtonText: '取消', type: 'warning' }) } catch { return }
  revoking.value = true
  try { await revokeCICredential(credential.id); if (current === epoch) { if (issued.value?.id === credential.id) { token.value = ''; issued.value = null }; await loadList() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) revoking.value = false }
}
async function copyToken() { try { await navigator.clipboard.writeText(token.value); ElMessage.success('已复制，请保存到流水线密钥变量') } catch { error.value = '无法复制，请手动选中凭证保存' } }
function reset() { epoch++; listEpoch++; token.value = ''; issued.value = null; items.value = []; liveTarget.value = null; containers.value = []; container.value = ''; name.value = ''; error.value = ''; loading.value = false; targetLoading.value = false; issuing.value = false; revoking.value = false }
watch(() => [props.modelValue, props.target] as const, async ([visible, target]) => {
  reset(); if (!visible) return; ttlSeconds.value = 3600; void loadList()
  if (!target) return
  const current = epoch; targetLoading.value = true
  try { const data = await getDeploymentCITarget(target); if (current === epoch) { liveTarget.value = data.target; containers.value = data.containers; container.value = data.containers[0] || ''; name.value = `${target.name}-ci` } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) targetLoading.value = false }
}, { immediate: true })
onBeforeUnmount(reset)
</script>
<style scoped>
.hint, small { color: #6b7280; font-size: 13px; line-height: 1.7; }small { display: block; overflow-wrap: anywhere; }.fields { display: flex; gap: 14px; flex-wrap: wrap; }.fields :deep(.el-form-item) { flex: 1; min-width: 180px; }.token-section { padding: 16px; border: 1px solid #fcd34d; background: #fffbeb; border-radius: 6px; margin: 20px 0; }.token-section :deep(.el-button) { margin-top: 12px; }pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12px; line-height: 1.7; }.list-heading { display: flex; align-items: center; justify-content: space-between; margin-top: 20px; }:deep(.el-alert) { margin: 12px 0; }h3 { font-size: 16px; }
</style>
