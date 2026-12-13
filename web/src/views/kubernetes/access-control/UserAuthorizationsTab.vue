<template>
  <div class="user-authorizations-tab">
    <p class="access-description">为人员分配命名空间权限，生成可直接使用的 kubeconfig。相同用户名代表同一集群身份，多个命名空间的授权会叠加。</p>
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon class="notice" />
    <el-alert v-if="latest" :type="latest.state === 'active' ? 'success' : ['failed', 'needs_attention'].includes(latest.state) ? 'error' : 'info'" :closable="false" show-icon class="notice">
      <template #title>{{ latest.username }} · {{ latest.namespace }}：{{ namespaceAccessStateLabel(latest.state) }}</template>
      <div class="latest-content">
        <span>{{ latest.errorMessage || (latest.canDownload ? '授权已生效，可以下载配置交给对应人员。' : latest.state === 'revoked' ? '本记录的权限绑定已移除。其他来源的授权不受影响。' : latest.state === 'expired' ? '证书已过期，不能继续下载或使用此凭据。' : '可以关闭弹窗，后台会继续处理。列表将自动更新。') }}</span>
        <el-button v-if="latest.canDownload" link type="primary" :loading="busyId === latest.id" @click="download(latest)">下载 kubeconfig</el-button>
      </div>
    </el-alert>
    <el-table :data="items" v-loading="loading" empty-text="暂无用户授权，点击上方「新增用户授权」开通访问" :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }">
      <el-table-column label="用户名" min-width="150">
        <template #default="{ row }"><strong>{{ row.username }}</strong><div v-if="row.remark" class="muted remark">{{ row.remark }}</div></template>
      </el-table-column>
      <el-table-column label="命名空间" prop="namespace" min-width="170" />
      <el-table-column label="权限" min-width="160"><template #default="{ row }">{{ namespaceAccessRoleLabels[row.roleName as NamespaceAccessRoleName] }}</template></el-table-column>
      <el-table-column label="状态" min-width="150">
        <template #default="{ row }">
          <el-tooltip :disabled="!row.errorMessage" :content="row.errorMessage" placement="top" :show-after="200">
            <el-tag :type="row.state === 'active' ? 'success' : ['failed', 'needs_attention'].includes(row.state) ? 'danger' : 'info'">{{ namespaceAccessStateLabel(row.state) }}</el-tag>
          </el-tooltip>
        </template>
      </el-table-column>
      <el-table-column label="到期时间" min-width="180"><template #default="{ row }">{{ formatDate(row.expiresAt) }}</template></el-table-column>
      <el-table-column label="创建人" prop="creatorName" min-width="110" />
      <el-table-column label="操作" width="340" fixed="right">
        <template #default="{ row }">
          <el-button link type="primary" :disabled="!row.canDownload || busyId !== ''" @click="download(row)">下载</el-button>
          <el-button link :disabled="!row.canDownload || busyId !== ''" @click="edit(row)">修改权限</el-button>
          <el-button v-if="row.canRetry" link :disabled="busyId !== ''" @click="retry(row)">重试</el-button>
          <el-button link type="danger" :disabled="!row.canManage || row.state === 'revoked' || busyId !== ''" @click="revoke(row)">撤销</el-button>
          <el-button v-if="row.canDelete" link type="danger" :disabled="busyId !== ''" @click="remove(row)">删除</el-button>
          <el-button link @click="details(row)">详情</el-button>
        </template>
      </el-table-column>
    </el-table>
    <div class="pagination"><el-pagination v-model:current-page="page" v-model:page-size="pageSize" :total="total" :page-sizes="[10, 20, 50]" layout="total, sizes, prev, pager, next" /></div>

    <el-dialog v-model="dialogVisible" :title="editing ? '修改用户权限' : '新增用户授权'" width="min(620px, calc(100vw - 32px))" :close-on-click-modal="false" :before-close="closeForm" destroy-on-close>
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent>
        <el-form-item label="集群"><el-input :model-value="clusterName || String(clusterId)" disabled /></el-form-item>
        <div class="form-columns">
          <el-form-item label="用户名" prop="username"><el-input v-model="form.username" :disabled="!!editing || saving" maxlength="63" placeholder="例如 laiying" autocomplete="off" /></el-form-item>
          <el-form-item label="命名空间" prop="namespace"><el-select v-model="form.namespace" filterable :disabled="!!editing || saving" placeholder="选择已有命名空间"><el-option v-for="ns in namespaces" :key="ns.name" :label="ns.name" :value="ns.name" /></el-select></el-form-item>
        </div>
        <el-form-item label="权限" prop="roleName">
          <el-radio-group v-model="form.roleName" :disabled="saving || optionsLoading || !!optionsError" class="role-options">
            <el-radio-button value="view">只读</el-radio-button><el-radio-button value="edit">编辑</el-radio-button><el-radio-button value="admin">命名空间管理员</el-radio-button>
          </el-radio-group>
          <p class="role-description">{{ roleDescription }}</p>
        </el-form-item>
        <el-alert v-if="optionsError" :title="optionsError" type="error" :closable="false" show-icon class="notice" />
        <el-alert v-for="notice in optionsNotices" :key="notice" :title="notice" type="warning" :closable="false" show-icon class="notice" />
        <el-collapse v-if="selectedRole" class="rules-preview"><el-collapse-item title="查看集群中该角色的实际权限" name="rules">
          <el-table :data="selectedRole.rules" size="small" max-height="220">
            <el-table-column label="资源" min-width="190"><template #default="{ row }">{{ (row.resources || row.nonResourceURLs || []).join(', ') }}<div v-if="row.resourceNames?.length" class="muted">限定名称：{{ row.resourceNames.join(', ') }}</div></template></el-table-column>
            <el-table-column label="操作" min-width="160"><template #default="{ row }">{{ row.verbs.join(', ') }}</template></el-table-column>
            <el-table-column label="API 组" width="130"><template #default="{ row }">{{ row.apiGroups?.filter(Boolean).join(', ') || '核心资源' }}</template></el-table-column>
          </el-table>
        </el-collapse-item></el-collapse>
        <template v-if="!editing">
          <el-form-item label="有效期" prop="validityDays"><el-select v-model="form.validityDays" :disabled="saving"><el-option v-for="days in [30, 90, 365]" :key="days" :value="days" :label="`${days} 天`" /></el-select><p class="muted">实际到期时间以集群签发的证书为准。</p></el-form-item>
          <el-form-item label="备注"><el-input v-model="form.remark" type="textarea" maxlength="500" show-word-limit :disabled="saving" placeholder="可填写人员或授权用途" /></el-form-item>
        </template>
        <p class="muted">{{ editing ? '修改将同步更新 K8s 授权。若执行失败，系统会清理本记录的权限绑定，可核查后重试。' : '无需创建平台登录账号。配置默认进入所选命名空间，访问权限由集群授权决定。' }}</p>
      </el-form>
      <template #footer><el-button :disabled="saving" @click="dialogVisible = false">取消</el-button><el-button class="black-button" :loading="saving" :disabled="optionsLoading || !!optionsError" @click="submit">{{ editing ? '保存权限' : '创建授权并生成配置' }}</el-button></template>
    </el-dialog>

    <el-drawer v-model="detailVisible" title="用户授权详情" size="min(520px, 100vw)">
      <template v-if="selected">
        <el-descriptions :column="1" border><el-descriptions-item label="用户名">{{ selected.username }}</el-descriptions-item><el-descriptions-item label="命名空间">{{ selected.namespace }}</el-descriptions-item><el-descriptions-item label="权限">{{ namespaceAccessRoleLabels[selected.roleName] }}</el-descriptions-item><el-descriptions-item label="状态">{{ namespaceAccessStateLabel(selected.state) }}</el-descriptions-item><el-descriptions-item label="到期时间">{{ formatDate(selected.expiresAt) }}</el-descriptions-item><el-descriptions-item label="创建人">{{ selected.creatorName }}</el-descriptions-item><el-descriptions-item label="备注">{{ selected.remark || '—' }}</el-descriptions-item></el-descriptions>
        <el-alert v-if="selected.errorMessage" :title="selected.errorMessage" type="error" :closable="false" show-icon class="notice" />
        <p class="muted">撤销只移除本记录的授权，不会立即吊销证书，也不会删除其他来源的授权。</p>
        <el-button @click="operationId = selected.operationId; operationsVisible = true">查看后台任务</el-button>
        <h3 class="audit-title">操作记录</h3>
        <el-table :data="audits" empty-text="暂无操作记录"><el-table-column label="操作"><template #default="{ row }">{{ auditLabels[row.action] || row.action }}</template></el-table-column><el-table-column label="操作人 ID" prop="actorId" width="95" /><el-table-column label="时间" width="180"><template #default="{ row }">{{ formatDate(row.createdAt) }}</template></el-table-column></el-table>
      </template>
    </el-drawer>
    <ResourceOperationsDrawer v-model="operationsVisible" :operation-id="operationId" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import type { NamespaceInfo } from '@/api/kubernetes'
import { changeNamespaceAccess, createNamespaceAccess, deleteNamespaceAccess, downloadNamespaceAccess, getNamespaceAccess, getNamespaceAccessAudits, getNamespaceAccessOptions, isNamespaceAccessPending, listNamespaceAccess, namespaceAccessRoleLabels, namespaceAccessStateLabel, type NamespaceAccessAudit, type NamespaceAccessGrant, type NamespaceAccessRequest, type NamespaceAccessRole, type NamespaceAccessRoleName } from '@/api/namespaceAccess'
import { newOperationKey } from '@/api/resourceOperations'
import ResourceOperationsDrawer from '../components/ResourceOperationsDrawer.vue'

const props = defineProps<{ clusterId: number; clusterName?: string; namespace?: string; namespaces: NamespaceInfo[]; searchName?: string }>()
const emit = defineEmits<{ 'count-update': [count: number] }>()
const items = ref<NamespaceAccessGrant[]>([]), total = ref(0), page = ref(1), pageSize = ref(20), loading = ref(false), loadError = ref('')
const latest = ref<NamespaceAccessGrant | null>(null), selected = ref<NamespaceAccessGrant | null>(null), audits = ref<NamespaceAccessAudit[]>([])
const dialogVisible = ref(false), detailVisible = ref(false), saving = ref(false), editing = ref<NamespaceAccessGrant | null>(null), busyId = ref('')
const optionsLoading = ref(false), optionsError = ref(''), roles = ref<NamespaceAccessRole[]>([]), formRef = ref<FormInstance>()
const optionsNotices = ref<string[]>([])
const operationsVisible = ref(false), operationId = ref('')
const form = reactive<NamespaceAccessRequest>({ username: '', namespace: '', roleName: 'view', validityDays: 90, remark: '', idempotencyKey: '' })
const selectedRole = computed(() => roles.value.find(role => role.name === form.roleName))
const roleDescription = computed(() => ({ view: '查看多数业务资源，不包含 Secrets 和容器执行权限。', edit: '管理多数业务资源，包含 Secrets 和容器执行。可使用命名空间内 ServiceAccount 的权限。', admin: '管理多数业务资源及本空间的 Role、RoleBinding，包含 Secrets 和容器执行。' })[form.roleName])
const auditLabels: Record<string, string> = { create: '创建授权', update: '修改权限', revoke: '申请撤销', retry: '重试任务', activated: '授权生效', revoked: '撤销完成', failed: '执行失败', download: '下载配置', delete: '删除记录' }
const rules: FormRules = { username: [{ required: true, message: '请输入用户名', trigger: 'blur' }, { validator: (_rule, value, callback) => /^[a-z][a-z0-9._-]{0,62}$/.test(value) && !['admin', 'root', 'kubernetes-admin'].includes(value) ? callback() : callback(new Error('以小写字母开头，可含数字、点、短横线及下划线，不能使用保留用户名')), trigger: 'blur' }], namespace: [{ required: true, message: '请选择已有命名空间', trigger: 'change' }], roleName: [{ required: true, message: '请选择权限', trigger: 'change' }] }
let disposed = false, listEpoch = 0, scopeEpoch = 0, detailEpoch = 0, optionEpoch = 0
let pollTimer: ReturnType<typeof setTimeout> | undefined, searchTimer: ReturnType<typeof setTimeout> | undefined
const actionKeys = new Map<string, string>()
const formatDate = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'
async function errorMessage(error: any) {
  if (error?.response?.data instanceof Blob) { try { return JSON.parse(await error.response.data.text()).message || '下载失败' } catch { return '下载失败，请重试' } }
  return error?.response?.data?.message || error?.message || '请求失败，请重试'
}
async function loadData(quiet = false) {
  const epoch = ++listEpoch, scope = scopeEpoch, cluster = props.clusterId
  clearTimeout(pollTimer)
  if (!quiet) loading.value = true
  try {
    const data = await listNamespaceAccess(cluster, { namespace: props.namespace, search: props.searchName, page: page.value, pageSize: pageSize.value })
    if (disposed || epoch !== listEpoch || scope !== scopeEpoch) return
    items.value = data.items || []; total.value = data.total; emit('count-update', data.total); loadError.value = ''
    const lastPage = Math.max(1, Math.ceil(data.total / pageSize.value))
    if (page.value > lastPage) { page.value = lastPage; return }
    const tracked = latest.value
    if (tracked) {
      const fresh = items.value.find(item => item.id === tracked.id) || await getNamespaceAccess(cluster, tracked.id)
      if (disposed || epoch !== listEpoch || scope !== scopeEpoch) return
      latest.value = fresh
    }
    if (selected.value) selected.value = items.value.find(item => item.id === selected.value?.id) || selected.value
  } catch (error) { if (!disposed && epoch === listEpoch) loadError.value = await errorMessage(error) }
  finally {
    if (!disposed && epoch === listEpoch) {
      loading.value = false
      if (items.value.some(item => isNamespaceAccessPending(item.state)) || (latest.value && isNamespaceAccessPending(latest.value.state))) pollTimer = setTimeout(() => void loadData(true), 2500)
    }
  }
}
async function loadOptions() {
  const epoch = ++optionEpoch, scope = scopeEpoch
  optionsLoading.value = true; optionsError.value = ''; roles.value = []; optionsNotices.value = []
  try {
    const result = await getNamespaceAccessOptions(props.clusterId)
    if (!disposed && epoch === optionEpoch && scope === scopeEpoch) { roles.value = result.roles; optionsNotices.value = result.notices || [] }
  }
  catch (error) { if (!disposed && epoch === optionEpoch && scope === scopeEpoch) optionsError.value = await errorMessage(error) }
  finally { if (epoch === optionEpoch) optionsLoading.value = false }
}
function handleCreate() {
  editing.value = null
  Object.assign(form, { username: '', namespace: props.namespace || '', roleName: 'view', validityDays: 90, remark: '', idempotencyKey: newOperationKey() })
  dialogVisible.value = true; void loadOptions()
}
function edit(row: NamespaceAccessGrant) {
  editing.value = row
  Object.assign(form, { username: row.username, namespace: row.namespace, roleName: row.roleName, validityDays: row.validityDays, remark: row.remark, idempotencyKey: newOperationKey() })
  dialogVisible.value = true; void loadOptions()
}
function closeForm(done: () => void) { if (!saving.value) done() }
async function submit() {
  if (saving.value || optionsLoading.value || optionsError.value || !(await formRef.value?.validate().catch(() => false))) return
  const scope = scopeEpoch, cluster = props.clusterId
  saving.value = true
  try {
    const grant = editing.value ? await changeNamespaceAccess(cluster, editing.value.id, 'update', { roleName: form.roleName, idempotencyKey: form.idempotencyKey }) : await createNamespaceAccess(cluster, { ...form })
    if (disposed || scope !== scopeEpoch) return
    latest.value = grant; dialogVisible.value = false; ElMessage.success('任务已提交，正在处理用户授权'); await loadData()
  } catch (error) { if (!disposed && scope === scopeEpoch) ElMessage.error(await errorMessage(error)) }
  finally { if (scope === scopeEpoch) saving.value = false }
}
async function runAction(row: NamespaceAccessGrant, action: 'revoke' | 'retry') {
  const scope = scopeEpoch, key = `${row.id}:${action}`
  if (busyId.value || disposed || row.clusterId !== props.clusterId) return
  if (!actionKeys.has(key)) actionKeys.set(key, newOperationKey())
  busyId.value = row.id
  try {
    const grant = await changeNamespaceAccess(row.clusterId, row.id, action, { idempotencyKey: actionKeys.get(key)! })
    if (disposed || scope !== scopeEpoch) return
    actionKeys.delete(key); latest.value = grant; ElMessage.success(action === 'revoke' ? '已提交撤销任务' : '已提交重试任务'); await loadData()
  } catch (error) { if (!disposed && scope === scopeEpoch) ElMessage.error(await errorMessage(error)) }
  finally { if (scope === scopeEpoch) busyId.value = '' }
}
async function revoke(row: NamespaceAccessGrant) {
  try { await ElMessageBox.confirm(`撤销 ${row.username} 在 ${row.namespace} 的本条授权？此操作移除本功能创建的绑定；证书及其他来源的授权不会被立即吊销。`, '撤销用户授权', { type: 'warning', confirmButtonText: '撤销授权', cancelButtonText: '取消' }) }
  catch { return }
  await runAction(row, 'revoke')
}
const retry = (row: NamespaceAccessGrant) => runAction(row, 'retry')
async function remove(row: NamespaceAccessGrant) {
  if (!row.canDelete || busyId.value || disposed || row.clusterId !== props.clusterId) return
  const scope = scopeEpoch
  try { await ElMessageBox.confirm(`删除 ${row.username} 在 ${row.namespace} 的授权记录？删除后记录将从列表移除，操作历史仍会保留。系统会先确认相关权限已清理。`, '删除授权记录', { type: 'warning', confirmButtonText: '删除记录', cancelButtonText: '取消' }) }
  catch { return }
  if (disposed || scope !== scopeEpoch || busyId.value) return
  busyId.value = row.id
  try {
    await deleteNamespaceAccess(row.clusterId, row.id)
    if (disposed || scope !== scopeEpoch) return
    listEpoch++; clearTimeout(pollTimer)
    if (latest.value?.id === row.id) latest.value = null
    if (selected.value?.id === row.id) { detailEpoch++; selected.value = null; detailVisible.value = false; audits.value = [] }
    if (operationId.value === row.operationId) operationsVisible.value = false
    actionKeys.delete(`${row.id}:retry`); actionKeys.delete(`${row.id}:revoke`)
    ElMessage.success('授权记录已删除'); await loadData()
  } catch (error) { if (!disposed && scope === scopeEpoch) ElMessage.error(await errorMessage(error)) }
  finally { if (scope === scopeEpoch) busyId.value = '' }
}
async function download(row: NamespaceAccessGrant) {
  if (!row.canDownload || busyId.value || disposed || row.clusterId !== props.clusterId) return
  const scope = scopeEpoch
  busyId.value = row.id
  try {
    const { notices = [] } = await getNamespaceAccessOptions(row.clusterId)
    if (disposed || scope !== scopeEpoch) return
    if (notices.length) {
      try {
        await ElMessageBox.confirm(`${row.username} 的配置将继承以下集群公共权限：\n\n${notices.join('\n\n')}`, '下载配置的公共权限', { type: 'warning', customClass: 'namespace-access-download-notice', confirmButtonText: '知晓并下载', cancelButtonText: '取消' })
      } catch { return }
      if (disposed || scope !== scopeEpoch) return
    }
    const blob = await downloadNamespaceAccess(row.clusterId, row.id)
    if (disposed || scope !== scopeEpoch) return
    const url = URL.createObjectURL(blob), link = document.createElement('a')
    link.href = url; link.download = `${row.username}-kubeconfig.yaml`; document.body.appendChild(link); link.click(); link.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (error) { if (!disposed && scope === scopeEpoch) ElMessage.error(await errorMessage(error)) }
  finally { if (scope === scopeEpoch) busyId.value = '' }
}
async function details(row: NamespaceAccessGrant) {
  const epoch = ++detailEpoch, scope = scopeEpoch
  selected.value = row; detailVisible.value = true; audits.value = []
  try { const result = await getNamespaceAccessAudits(row.clusterId, row.id); if (!disposed && epoch === detailEpoch && scope === scopeEpoch) audits.value = result.items }
  catch (error) { if (!disposed && epoch === detailEpoch && scope === scopeEpoch) ElMessage.error(await errorMessage(error)) }
}
watch(() => props.clusterId, () => {
  scopeEpoch++; optionEpoch++; detailEpoch++; clearTimeout(pollTimer); clearTimeout(searchTimer)
  latest.value = null; selected.value = null; items.value = []; total.value = 0; page.value = 1; loadError.value = ''; dialogVisible.value = false; detailVisible.value = false; operationsVisible.value = false; saving.value = false; busyId.value = ''; actionKeys.clear()
  void loadData()
}, { immediate: true })
watch([() => props.namespace, () => props.searchName], () => { page.value = 1; clearTimeout(searchTimer); searchTimer = setTimeout(() => void loadData(), 250) })
watch([page, pageSize], () => void loadData())
watch(() => [form.username, form.namespace, form.roleName, form.validityDays, form.remark], () => { if (!saving.value) form.idempotencyKey = newOperationKey() })
onBeforeUnmount(() => { disposed = true; listEpoch++; scopeEpoch++; detailEpoch++; optionEpoch++; clearTimeout(pollTimer); clearTimeout(searchTimer) })
defineExpose({ handleCreate, loadData })
</script>

<style scoped>
:global(.namespace-access-download-notice .el-message-box__message) { white-space: pre-line; }
.access-description { margin: 0 0 18px; color: #606266; line-height: 1.65; font-size: 13px; }
.notice { margin: 12px 0 18px; }
.latest-content { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; }
.muted { color: #909399; font-size: 12px; line-height: 1.65; margin: 6px 0; }
.remark { max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pagination { display: flex; justify-content: flex-end; margin-top: 22px; overflow-x: auto; }
.form-columns { display: grid; grid-template-columns: 1fr 1fr; gap: 18px; }
.form-columns .el-select, .role-options { width: 100%; }
.role-description { color: #606266; line-height: 1.7; margin: 10px 0 0; font-size: 13px; }
.rules-preview { margin-bottom: 22px; }
.black-button { background: #000; border-color: #000; color: #fff; }
.black-button:hover { background: #333; border-color: #333; }
.black-button.is-disabled { background: #777; border-color: #777; color: #fff; }
.audit-title { font-size: 15px; margin-top: 24px; }
@media (max-width: 640px) { .form-columns { grid-template-columns: 1fr; gap: 0; } }
</style>
