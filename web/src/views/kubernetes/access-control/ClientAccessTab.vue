<template>
  <div class="client-access-tab">
    <div class="inventory-toolbar">
      <span class="inventory-total">已发现 {{ total }} 个访问身份</span>
      <div class="inventory-filters">
        <el-select v-model="kind" placeholder="全部身份类型" clearable aria-label="身份类型"><el-option label="用户" value="User" /><el-option label="服务账号" value="ServiceAccount" /><el-option label="用户组" value="Group" /></el-select>
        <el-select v-model="source" placeholder="全部来源" clearable aria-label="授权来源"><el-option v-for="(label, value) in clientSourceLabels" :key="value" :label="label" :value="value" /></el-select>
        <el-checkbox v-model="showSystem">显示系统身份</el-checkbox>
      </div>
    </div>
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon />
    <el-alert v-if="latest && latestVisible" :title="`${latest.name} · ${operationStatusLabel(latest.operation.status)}`" :type="operationAlertType" :closable="true" show-icon class="operation-result" @close="latest = null">
      <span>{{ latest.operation.errorMessage || (isOperationActive(latest.operation.status) ? '后台正在处理，可关闭页面。' : '请以当前集群授权范围为准。') }}</span>
      <el-button link @click="openTask(latest.operation.id)">查看任务</el-button>
    </el-alert>
    <el-table :data="items" v-loading="loading" row-key="id" empty-text="当前筛选下没有访问身份" :header-cell-style="{ background: '#f5f7fa', fontWeight: '600' }">
      <el-table-column label="访问身份" min-width="205"><template #default="{ row }"><strong>{{ row.subject.name }}</strong><div v-if="row.subject.namespace" class="identity-namespace">{{ row.subject.namespace }}</div><el-tag v-if="row.system" type="info" size="small">系统身份</el-tag></template></el-table-column>
      <el-table-column label="类型" width="115"><template #default="{ row }">{{ clientKindLabels[row.subject.kind] }}</template></el-table-column>
      <el-table-column label="授权范围" min-width="255"><template #default="{ row }"><div class="scope-tags"><el-tag v-for="namespace in row.namespaces.slice(0, 2)" :key="namespace" type="info">{{ namespace }}</el-tag><el-tag v-if="row.namespaces.length > 2" type="info">+{{ row.namespaces.length - 2 }}</el-tag><el-tag v-if="row.clusterBindingCount" type="warning">集群级 {{ row.clusterBindingCount }} 项</el-tag><span v-if="!row.bindings.length">无直接授权</span></div></template></el-table-column>
      <el-table-column label="授权来源" min-width="165"><template #default="{ row }"><div class="scope-tags"><el-tag v-for="value in row.sources" :key="value" type="info">{{ clientSourceLabels[value] || value }}</el-tag></div></template></el-table-column>
      <el-table-column label="客户端凭据" min-width="145"><template #default="{ row }"><el-tag :type="validCredentials(row).length ? 'success' : 'info'">{{ credentialSummary(row) }}</el-tag><el-button v-if="row.operationStatus" link :type="row.blocked ? 'danger' : 'primary'" :disabled="!row.operationId" @click="openTask(row.operationId)">{{ operationStatusLabel(row.operationStatus) }}</el-button></template></el-table-column>
      <el-table-column label="操作" width="285" fixed="right"><template #default="{ row }"><div class="row-actions"><el-button link type="primary" :disabled="!row.canManage || submitting" @click="openDetail(row, 'permissions')">管理权限</el-button><el-button link type="primary" :disabled="!row.canIssue || busy(row)" @click="openIssue(row)">重新签发</el-button><el-button link @click="openDetail(row, 'credentials')">详情</el-button></div></template></el-table-column>
    </el-table>
    <div class="pagination"><el-pagination v-model:current-page="page" v-model:page-size="pageSize" :total="total" :page-sizes="[20, 50, 100]" layout="total, sizes, prev, pager, next" /></div>

    <el-drawer v-model="detailVisible" :title="selected ? `客户端访问 · ${selected.subject.name}` : '客户端访问'" size="min(1120px, 95vw)">
      <div v-if="selected" v-loading="detailLoading">
        <el-descriptions :column="3" border><el-descriptions-item label="身份类型">{{ clientKindLabels[selected.subject.kind] }}</el-descriptions-item><el-descriptions-item label="所属集群">{{ clusterName || clusterId }}</el-descriptions-item><el-descriptions-item label="命名空间">{{ selected.subject.namespace || '—' }}</el-descriptions-item></el-descriptions>
        <el-tabs v-model="detailTab" class="detail-tabs">
          <el-tab-pane label="授权范围" name="permissions">
            <div class="section-heading"><h3>直接授权</h3><el-button class="black-button" :disabled="!selected.canManage || busy(selected)" @click="openGrant(selected)">追加命名空间权限</el-button></div>
            <el-table :data="selected.bindings" empty-text="暂无直接授权">
              <el-table-column label="作用范围" min-width="145"><template #default="{ row }">{{ row.namespace || '整个集群' }}</template></el-table-column>
              <el-table-column label="角色" min-width="155"><template #default="{ row }">{{ roleLabel(row.roleName) }}<div>{{ row.roleKind }}</div></template></el-table-column>
              <el-table-column label="绑定" prop="name" min-width="185" show-overflow-tooltip />
              <el-table-column label="来源" width="110"><template #default="{ row }">{{ clientSourceLabels[row.source] || row.source }}</template></el-table-column>
              <el-table-column label="操作" width="210"><template #default="{ row }"><el-button link @click="showRules(row)">规则</el-button><el-button link type="primary" :disabled="!row.canManage || busy(selected)" @click="openUpdate(row)">修改</el-button><el-button link type="danger" :disabled="!row.canManage || busy(selected)" @click="revokeBinding(row)">撤销</el-button></template></el-table-column>
            </el-table>
            <template v-if="selected.inheritedBindings.length"><h3 class="inherited-title">已知用户组授权</h3><el-table :data="selected.inheritedBindings"><el-table-column label="用户组" min-width="175"><template #default="{ row }">{{ row.subject.name }}</template></el-table-column><el-table-column label="作用范围" min-width="150"><template #default="{ row }">{{ row.namespace || '集群基础权限' }}</template></el-table-column><el-table-column label="角色" prop="roleName" min-width="175" /><el-table-column label="操作" width="80"><template #default="{ row }"><el-button link @click="showRules(row)">规则</el-button></template></el-table-column></el-table></template>
          </el-tab-pane>
          <el-tab-pane label="客户端凭据" name="credentials">
            <div class="section-heading"><h3>{{ selected.credentials.length ? `${selected.credentials.length} 条凭据记录` : '凭据未托管' }}</h3><el-button class="black-button" :disabled="!selected.canIssue || busy(selected)" @click="openIssue(selected)">重新签发</el-button></div>
            <el-table :data="selected.credentials" empty-text="可重新签发新凭据，已有授权继续保留">
              <el-table-column label="类型" min-width="150"><template #default="{ row }">{{ row.kind === 'x509' ? '客户端证书' : 'ServiceAccount Token' }}</template></el-table-column>
              <el-table-column label="来源" width="105"><template #default="{ row }">{{ clientSourceLabels[row.source] }}</template></el-table-column>
              <el-table-column label="状态" width="125"><template #default="{ row }"><el-tooltip :content="row.error" :disabled="!row.error"><el-tag :type="credentialTag(row)">{{ row.source === 'legacy' && row.state === 'failed' ? '历史授权失败' : clientCredentialStateLabels[row.state] || row.state }}</el-tag></el-tooltip></template></el-table-column>
              <el-table-column label="创建时间" min-width="170"><template #default="{ row }">{{ formatDate(row.createdAt) }}</template></el-table-column>
              <el-table-column label="到期时间" min-width="170"><template #default="{ row }">{{ formatDate(row.expiresAt) }}</template></el-table-column>
              <el-table-column label="操作" width="160"><template #default="{ row }"><el-button link type="primary" :disabled="!row.canDownload || !!downloading" :loading="downloading === row.id" @click="download(row)">下载配置</el-button><el-button v-if="row.operationId" link @click="openTask(row.operationId)">任务</el-button></template></el-table-column>
            </el-table>
          </el-tab-pane>
          <el-tab-pane label="操作记录" name="audits"><el-table :data="audits" v-loading="auditsLoading" empty-text="暂无操作记录"><el-table-column label="操作" min-width="140"><template #default="{ row }">{{ auditLabel(row.action) }}</template></el-table-column><el-table-column label="命名空间" prop="namespace" min-width="150" /><el-table-column label="绑定" prop="bindingName" min-width="180" show-overflow-tooltip /><el-table-column label="操作人 ID" prop="actorId" width="110" /><el-table-column label="时间" min-width="180"><template #default="{ row }">{{ formatDate(row.createdAt) }}</template></el-table-column></el-table></el-tab-pane>
        </el-tabs>
      </div>
    </el-drawer>

    <el-dialog v-model="grantVisible" :title="editingBinding ? '修改授权' : grantIdentity ? `追加授权 · ${grantIdentity.subject.name}` : '新增访问授权'" width="min(900px, 96vw)" :close-on-click-modal="false" :before-close="closeGrant">
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="访问身份"><el-input v-model="newUsername" :disabled="!!grantIdentity || submitting" placeholder="输入用户身份，例如 zouxinggang" maxlength="253" /></el-form-item>
        <el-alert v-if="formError" :title="formError" type="error" :closable="false" show-icon />
        <el-alert v-if="rolesError" :title="rolesError" type="error" :closable="false" show-icon />
        <el-table :data="grantRows" v-loading="rolesLoading" class="grant-editor">
          <el-table-column label="命名空间" min-width="230"><template #default="{ row }"><el-select v-if="!editingBinding || editingBinding.namespace" v-model="row.namespace" :disabled="!!editingBinding || submitting" filterable placeholder="选择已有命名空间" @change="row.role = defaultRole"><el-option v-for="namespace in namespaces" :key="namespace.name" :label="namespace.name" :value="namespace.name" /></el-select><span v-else>整个集群</span></template></el-table-column>
          <el-table-column label="授权角色" min-width="230"><template #default="{ row }"><el-select v-model="row.role" :disabled="submitting || !row.namespace && !editingBinding" filterable placeholder="选择角色"><el-option v-for="role in availableRoles(row.namespace)" :key="roleKey(role)" :label="`${role.kind} / ${roleLabel(role.name)}`" :value="roleKey(role)" /></el-select></template></el-table-column>
          <el-table-column label="操作" width="90"><template #default="{ $index }"><el-button v-if="!editingBinding && grantRows.length > 1" link type="danger" :disabled="submitting" @click="grantRows.splice($index, 1)">移除</el-button></template></el-table-column>
        </el-table>
        <el-button v-if="!editingBinding" :disabled="submitting || grantRows.length >= 16" class="add-namespace" @click="grantRows.push({ namespace: '', role: defaultRole })">添加命名空间</el-button>
        <div class="change-preview"><h3>变更预览</h3><p v-if="editingBinding">{{ editingBinding.namespace || '整个集群' }}：{{ roleLabel(editingBinding.roleName) }} → {{ selectedRoleLabel(grantRows[0]) }}；只修改此身份，保留其他成员。</p><p v-else>新增 {{ grantRows.length }} 项授权，{{ grantIdentity ? `原有 ${grantIdentity.bindings.length} 项绑定` : '现有授权' }}继续保留。</p><el-collapse><el-collapse-item title="查看所选角色的实际规则" name="rules"><div v-for="(row, index) in grantRows" :key="index"><strong>{{ row.namespace || '整个集群' }} · {{ selectedRoleLabel(row) }}</strong><RulesTable :rules="selectedRole(row)?.rules || []" /></div></el-collapse-item></el-collapse></div>
      </el-form>
      <template #footer><el-button :disabled="submitting" @click="grantVisible = false">取消</el-button><el-button class="black-button" :loading="submitting" :disabled="rolesLoading || !!rolesError" @click="submitGrant">提交变更</el-button></template>
    </el-dialog>

    <el-dialog v-model="issueVisible" :title="`重新签发 · ${issueIdentity?.subject.name || ''}`" width="min(560px, 96vw)" :close-on-click-modal="false" :before-close="closeIssue">
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="凭据类型"><el-input :model-value="issueIdentity?.subject.kind === 'ServiceAccount' ? 'ServiceAccount 短期 Token' : 'X.509 客户端证书'" disabled /></el-form-item>
        <el-form-item label="默认命名空间"><el-select v-model="issueNamespace" filterable :disabled="submitting"><el-option v-for="namespace in namespaces" :key="namespace.name" :label="namespace.name" :value="namespace.name" /></el-select></el-form-item>
        <el-form-item label="有效期"><el-select v-if="issueIdentity?.subject.kind === 'ServiceAccount'" v-model="tokenSeconds" :disabled="submitting"><el-option :value="3600" label="1 小时" /><el-option :value="21600" label="6 小时" /><el-option :value="86400" label="24 小时" /></el-select><el-select v-else v-model="validityDays" :disabled="submitting"><el-option v-for="days in [30, 90, 365]" :key="days" :value="days" :label="`${days} 天`" /></el-select></el-form-item>
        <el-alert v-if="issueError" :title="issueError" type="error" :closable="false" show-icon />
        <div class="change-preview"><p>新凭据使用此身份现有的授权，包含 {{ issueIdentity?.namespaces.length || 0 }} 个命名空间。</p><p>本次只签发新凭据，原授权和原证书继续保留。</p></div>
      </el-form>
      <template #footer><el-button :disabled="submitting" @click="issueVisible = false">取消</el-button><el-button class="black-button" :loading="submitting" :disabled="!issueNamespace" @click="submitIssue">签发新凭据</el-button></template>
    </el-dialog>
    <el-dialog v-model="rulesVisible" :title="rulesTitle" width="min(850px, 95vw)"><RulesTable :rules="displayedRules" /></el-dialog>
    <ResourceOperationsDrawer v-model="taskVisible" :operation-id="taskId" />
  </div>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, ElTable, ElTableColumn } from 'element-plus'
import type { NamespaceInfo } from '@/api/kubernetes'
import type { NamespaceAccessRule } from '@/api/namespaceAccess'
import { clientCredentialStateLabels, clientKindLabels, clientSourceLabels, downloadClientCredential, getClientAccess, getClientAudits, getClientRoles, listClientAccess, submitClientAccess, type ClientAccessRequest, type ClientAudit, type ClientBinding, type ClientCredential, type ClientIdentity, type ClientRole } from '@/api/clientAccess'
import { getResourceOperation, isOperationActive, newOperationKey, operationStatusLabel, type ResourceOperation } from '@/api/resourceOperations'
import ResourceOperationsDrawer from '../components/ResourceOperationsDrawer.vue'

const props = defineProps<{ clusterId: number; clusterName?: string; namespace?: string; namespaces: NamespaceInfo[]; searchName?: string }>()
const items = ref<ClientIdentity[]>([]), total = ref(0), page = ref(1), pageSize = ref(20), loading = ref(false), loadError = ref('')
const kind = ref(''), source = ref(''), showSystem = ref(false), selected = ref<ClientIdentity | null>(null), detailVisible = ref(false), detailLoading = ref(false), detailTab = ref('permissions')
const audits = ref<ClientAudit[]>([]), auditsLoading = ref(false), latest = ref<{ id?: string; name: string; operation: ResourceOperation } | null>(null)
const submitting = ref(false), downloading = ref(''), roles = ref<ClientRole[]>([]), rolesLoading = ref(false), rolesError = ref('')
const grantVisible = ref(false), grantIdentity = ref<ClientIdentity | null>(null), editingBinding = ref<ClientBinding | null>(null), newUsername = ref(''), formError = ref('')
const defaultRole = 'ClusterRole//view'
const grantRows = ref<Array<{ namespace: string; role: string }>>([{ namespace: '', role: defaultRole }])
const issueVisible = ref(false), issueIdentity = ref<ClientIdentity | null>(null), issueNamespace = ref(''), validityDays = ref(90), tokenSeconds = ref(3600), issueError = ref('')
const rulesVisible = ref(false), rulesTitle = ref('权限规则'), displayedRules = ref<NamespaceAccessRule[]>([]), taskVisible = ref(false), taskId = ref('')
let disposed = false, scope = 0, listEpoch = 0, detailEpoch = 0, optionsEpoch = 0, actionEpoch = 0, requestKey = ''
let searchTimer: ReturnType<typeof setTimeout> | undefined, pollTimer: ReturnType<typeof setTimeout> | undefined
const latestVisible = computed(() => !!latest.value)
const operationAlertType = computed(() => latest.value?.operation.status === 'Succeeded' ? 'success' : ['Failed', 'Cancelled', 'NeedsAttention'].includes(latest.value?.operation.status || '') ? 'error' : 'info')
const roleNames: Record<string, string> = { view: '只读', edit: '编辑', admin: '命名空间管理员' }
const roleLabel = (name: string) => roleNames[name] || name
const roleKey = (role: ClientRole) => `${role.kind}/${role.namespace || ''}/${role.name}`
const selectedRole = (row: { role: string }) => roles.value.find(role => roleKey(role) === row.role)
const selectedRoleLabel = (row?: { role: string }) => row ? roleLabel(selectedRole(row)?.name || '待选择') : '待选择'
const availableRoles = (namespace: string) => roles.value.filter(role => role.kind === 'ClusterRole' || !!namespace && role.namespace === namespace)
const validCredentials = (row: ClientIdentity) => row.credentials.filter(credential => credential.canDownload)
const busy = (row: ClientIdentity) => submitting.value || row.pending || row.blocked
const credentialSummary = (row: ClientIdentity) => validCredentials(row).length ? `${validCredentials(row).length} 份有效` : row.credentials.some(c => c.state === 'pending') ? '签发中' : row.credentials.some(c => c.state === 'needs_attention') ? '需核查' : row.credentials.some(c => c.state === 'expired') ? '已过期' : '未托管'
const credentialTag = (credential: ClientCredential) => credential.canDownload ? 'success' : ['failed', 'needs_attention', 'invalid'].includes(credential.state) ? 'danger' : 'info'
const formatDate = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'
const auditNames: Record<string, string> = { grant: '提交追加授权', 'binding-update': '提交权限修改', 'binding-revoke': '提交权限撤销', issue: '申请新凭据', 'binding-added': '新增授权', 'binding-revoked': '撤销授权', 'already-present': '已有相同授权', 'credential-issued': '凭据签发完成', 'credential-downloaded': '下载凭据', create: '创建授权', update: '修改授权', revoke: '申请撤销', retry: '重试', activated: '授权生效', revoked: '授权撤销', failed: '执行失败', download: '下载凭据', delete: '删除历史记录' }
const auditLabel = (action: string) => `${action.startsWith('legacy:') ? '历史 · ' : ''}${auditNames[action.replace(/^legacy:/, '')] || action}`
const RulesTable = defineComponent({ props: { rules: { type: Array as () => NamespaceAccessRule[], required: true } }, setup: componentProps => () => h(ElTable, { data: componentProps.rules, size: 'small', maxHeight: 360 }, () => [h(ElTableColumn, { label: 'API 组', minWidth: 140 }, { default: ({ row }: { row: NamespaceAccessRule }) => (row.apiGroups || []).map(group => group || '核心资源').join(', ') }), h(ElTableColumn, { label: '资源', minWidth: 230 }, { default: ({ row }: { row: NamespaceAccessRule }) => `${(row.resources || row.nonResourceURLs || []).join(', ')}${row.resourceNames?.length ? ` [${row.resourceNames.join(', ')}]` : ''}` }), h(ElTableColumn, { label: '操作', minWidth: 180 }, { default: ({ row }: { row: NamespaceAccessRule }) => row.verbs.join(', ') })]) })
async function message(error: any) { if (error?.response?.data instanceof Blob) { try { return JSON.parse(await error.response.data.text()).message || '下载失败' } catch { return '下载失败' } } return error?.response?.data?.message || error?.message || '请求失败，请重试' }
function openTask(id: string) { taskId.value = id; taskVisible.value = true }
function schedulePoll() { clearTimeout(pollTimer); if (!disposed && (latest.value && isOperationActive(latest.value.operation.status) || items.value.some(row => row.pending || row.credentials.some(c => c.state === 'pending')) || selected.value?.pending)) pollTimer = setTimeout(() => void poll(), 2500) }
async function poll() {
  const current = scope, tracked = latest.value
  if (tracked && isOperationActive(tracked.operation.status)) { try { const op = await getResourceOperation(tracked.operation.id); if (!disposed && current === scope && latest.value?.operation.id === op.id) latest.value = { ...tracked, operation: op } } catch { /* Keep the saved task reference and retry. */ } }
  if (!disposed && current === scope) await loadData(true)
}
async function loadData(quiet = false) {
  const epoch = ++listEpoch, current = scope, cluster = props.clusterId
  if (!quiet) loading.value = true
  try {
    const result = await listClientAccess(cluster, { page: page.value, pageSize: pageSize.value, search: props.searchName, namespace: props.namespace, kind: kind.value, source: source.value, showSystem: showSystem.value })
    if (disposed || current !== scope || epoch !== listEpoch) return
    items.value = result.items || []; total.value = result.total; loadError.value = ''
    const lastPage = Math.max(1, Math.ceil(total.value / pageSize.value)); if (page.value > lastPage) { page.value = lastPage; return }
    if (detailVisible.value && selected.value) { const updated = items.value.find(row => row.id === selected.value?.id); if (updated) selected.value = updated; else await refreshDetail(selected.value.id, current) }
  } catch (error) { if (!disposed && current === scope && epoch === listEpoch) loadError.value = await message(error) }
  finally { if (!disposed && current === scope && epoch === listEpoch) { loading.value = false; schedulePoll() } }
}
async function refreshDetail(id: string, current = scope) {
  const epoch = ++detailEpoch; detailLoading.value = true
  try { const identity = await getClientAccess(props.clusterId, id); if (!disposed && current === scope && epoch === detailEpoch) selected.value = identity }
  catch (error) { if (!disposed && current === scope && epoch === detailEpoch) ElMessage.error(await message(error)) }
  finally { if (current === scope && epoch === detailEpoch) detailLoading.value = false }
}
async function openDetail(row: ClientIdentity, tab: string) { const current = scope; selected.value = row; detailTab.value = tab; detailVisible.value = true; await refreshDetail(row.id, current); if (!disposed && current === scope && tab === 'audits') await loadAudits() }
async function loadAudits() {
  const id = selected.value?.id, current = scope; if (!id) return; auditsLoading.value = true
  try { const result = await getClientAudits(props.clusterId, id); if (!disposed && current === scope && selected.value?.id === id) audits.value = result.items }
  catch (error) { if (!disposed && current === scope && selected.value?.id === id) ElMessage.error(await message(error)) }
  finally { if (current === scope) auditsLoading.value = false }
}
async function loadRoles() {
  const current = scope, epoch = ++optionsEpoch; rolesLoading.value = true; rolesError.value = ''; roles.value = []
  try { const result = await getClientRoles(props.clusterId); if (!disposed && current === scope && epoch === optionsEpoch) roles.value = result.roles || [] }
  catch (error) { if (!disposed && current === scope && epoch === optionsEpoch) rolesError.value = await message(error) }
  finally { if (current === scope && epoch === optionsEpoch) rolesLoading.value = false }
}
function handleCreate() { openGrant(null) }
function openGrant(identity: ClientIdentity | null) {
  grantIdentity.value = identity; editingBinding.value = null; newUsername.value = identity?.subject.name || ''; formError.value = ''; requestKey = newOperationKey(); grantRows.value = [{ namespace: props.namespace || '', role: defaultRole }]; grantVisible.value = true; void loadRoles()
}
function openUpdate(binding: ClientBinding) {
  if (!selected.value || !binding.canManage) return
  grantIdentity.value = selected.value; editingBinding.value = binding; newUsername.value = selected.value.subject.name; formError.value = ''; requestKey = newOperationKey(); grantRows.value = [{ namespace: binding.namespace || '', role: `${binding.roleKind}/${binding.roleKind === 'Role' ? binding.namespace || '' : ''}/${binding.roleName}` }]; grantVisible.value = true; void loadRoles()
}
function closeGrant(done: () => void) { if (!submitting.value) done() }
function closeIssue(done: () => void) { if (!submitting.value) done() }
function bindingRequest(binding: ClientBinding) { return { kind: binding.kind, name: binding.name, namespace: binding.namespace || '', uid: binding.uid, resourceVersion: binding.resourceVersion, hash: binding.hash } }
function roleRequest(row: { namespace: string; role: string }) { const role = selectedRole(row); if (!role) throw new Error('请选择有效角色'); return { namespace: row.namespace, roleKind: role.kind, roleName: role.name, roleHash: role.hash } }
async function dispatch(request: ClientAccessRequest, identity?: ClientIdentity | null) {
  const current = scope, epoch = ++actionEpoch; submitting.value = true
  try {
    const operation = await submitClientAccess(props.clusterId, request)
    if (disposed || current !== scope || epoch !== actionEpoch) return false
    latest.value = { id: identity?.id || operation.target.name, name: request.subject.name, operation }; schedulePoll(); ElMessage.success('后台任务已提交'); return true
  } finally { if (current === scope && epoch === actionEpoch) submitting.value = false }
}
async function submitGrant() {
  if (submitting.value) return
  const current = scope
  formError.value = ''
  try {
    if (!newUsername.value.trim()) throw new Error('请输入用户身份')
    if (grantRows.value.some(row => !row.namespace && !editingBinding.value)) throw new Error('请选择命名空间')
    const chosen = grantRows.value.map(roleRequest), subject = grantIdentity.value?.subject || { kind: 'User' as const, name: newUsername.value.trim() }
    if (editingBinding.value && chosen[0].roleKind === editingBinding.value.roleKind && chosen[0].roleName === editingBinding.value.roleName) throw new Error('请选择与当前绑定不同的角色')
    const request: ClientAccessRequest = { subject, action: editingBinding.value ? 'binding-update' : 'grant', idempotencyKey: requestKey, ...(editingBinding.value ? { binding: bindingRequest(editingBinding.value), role: chosen[0] } : { grants: chosen }) }
    if (await dispatch(request, grantIdentity.value)) { grantVisible.value = false; await loadData(true); if (!disposed && current === scope && latest.value?.id) { const identity = items.value.find(row => row.id === latest.value?.id); if (identity) { selected.value = identity; detailVisible.value = true; detailTab.value = 'permissions' } } }
  } catch (error) { const text = await message(error); if (!disposed && current === scope) formError.value = text }
}
function openIssue(identity: ClientIdentity) { issueIdentity.value = identity; issueNamespace.value = props.namespace || identity.namespaces[0] || identity.subject.namespace || (props.namespaces.some(ns => ns.name === 'default') ? 'default' : props.namespaces[0]?.name || ''); validityDays.value = 90; tokenSeconds.value = 3600; issueError.value = ''; requestKey = newOperationKey(); issueVisible.value = true }
async function submitIssue() {
  if (!issueIdentity.value || submitting.value || !issueNamespace.value) return
  const identity = issueIdentity.value, current = scope
  try { if (await dispatch({ subject: identity.subject, action: 'issue', defaultNamespace: issueNamespace.value, validityDays: validityDays.value, tokenSeconds: tokenSeconds.value, idempotencyKey: requestKey }, identity)) { issueVisible.value = false; await loadData(true); if (!disposed && current === scope) await openDetail(identity, 'credentials') } }
  catch (error) { const text = await message(error); if (!disposed && current === scope) issueError.value = text }
}
async function revokeBinding(binding: ClientBinding) {
  const identity = selected.value, current = scope; if (!identity || submitting.value || !binding.canManage) return
  try {
    await ElMessageBox.confirm(`撤销 ${identity.subject.name} 在 ${binding.namespace || '整个集群'} 的 ${roleLabel(binding.roleName)} 授权。${binding.subjectCount > 1 ? `同一绑定中的其他 ${binding.subjectCount - 1} 个成员保留。` : ''}其他绑定及凭据继续保留。`, '撤销所选授权', { confirmButtonText: '撤销授权', cancelButtonText: '取消', type: 'warning' })
    if (disposed || current !== scope || selected.value?.id !== identity.id) return
    if (await dispatch({ subject: identity.subject, action: 'binding-revoke', binding: bindingRequest(binding), idempotencyKey: newOperationKey() }, identity)) await loadData(true)
  } catch (error) { if (error !== 'cancel' && error !== 'close' && current === scope) ElMessage.error(await message(error)) }
}
function showRules(binding: ClientBinding) { displayedRules.value = binding.rules || []; rulesTitle.value = `${binding.roleKind} · ${binding.roleName}`; rulesVisible.value = true }
async function download(credential: ClientCredential) {
  const identity = selected.value, current = scope; if (!identity || !credential.canDownload || downloading.value) return
  downloading.value = credential.id
  try { const blob = await downloadClientCredential(props.clusterId, identity.id, credential); if (disposed || current !== scope || selected.value?.id !== identity.id) return; const url = URL.createObjectURL(blob), link = document.createElement('a'); link.href = url; link.download = `client-${credential.id}.yaml`; document.body.appendChild(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000) }
  catch (error) { if (!disposed && current === scope) ElMessage.error(await message(error)) }
  finally { if (current === scope) downloading.value = '' }
}
function clearScope() { scope++; actionEpoch++; detailEpoch++; optionsEpoch++; clearTimeout(searchTimer); clearTimeout(pollTimer); latest.value = null; selected.value = null; detailVisible.value = false; grantVisible.value = false; issueVisible.value = false; taskVisible.value = false; rulesVisible.value = false; formError.value = ''; issueError.value = ''; submitting.value = false; downloading.value = ''; detailLoading.value = false; audits.value = []; page.value = 1 }
watch(() => props.clusterId, () => { clearScope(); items.value = []; total.value = 0; roles.value = []; void loadData() }, { immediate: true })
watch([() => props.namespace, () => props.searchName, kind, source, showSystem], () => { clearScope(); searchTimer = setTimeout(() => void loadData(), 250) })
watch([page, pageSize], () => { latest.value = null; void loadData() })
watch(detailTab, tab => { if (tab === 'audits' && detailVisible.value) void loadAudits() })
watch([newUsername, grantRows, validityDays, tokenSeconds, issueNamespace], () => { if (!submitting.value) requestKey = newOperationKey() }, { deep: true })
onBeforeUnmount(() => { disposed = true; scope++; actionEpoch++; listEpoch++; detailEpoch++; optionsEpoch++; clearTimeout(searchTimer); clearTimeout(pollTimer) })
defineExpose({ handleCreate, loadData })
</script>

<style scoped>
.inventory-toolbar, .inventory-filters, .section-heading, .row-actions, .scope-tags { display: flex; align-items: center; gap: 10px; }
.inventory-toolbar { justify-content: space-between; margin-bottom: 18px; flex-wrap: wrap; }
.inventory-total { font-size: 16px; font-weight: 600; }
.inventory-filters { flex-wrap: wrap; }
.inventory-filters .el-select { width: 160px; }
.scope-tags { gap: 6px; flex-wrap: wrap; }
.identity-namespace { margin-top: 5px; color: var(--el-text-color-secondary); }
.row-actions { gap: 10px; }
.row-actions .el-button + .el-button { margin-left: 0; }
.pagination { display: flex; justify-content: flex-end; margin-top: 20px; }
.operation-result { margin: 14px 0; }
.section-heading { justify-content: space-between; margin: 16px 0; }
.section-heading h3, .change-preview h3 { margin: 0; font-size: 16px; }
.detail-tabs { margin-top: 20px; }
.inherited-title { font-size: 16px; margin-top: 28px; }
.grant-editor .el-select, .el-form-item .el-select { width: 100%; }
.add-namespace { margin-top: 14px; }
.change-preview { background: var(--el-fill-color-light); padding: 18px; border-radius: 8px; margin-top: 20px; line-height: 1.7; }
.change-preview p { margin: 8px 0; }
@media (max-width: 768px) { .inventory-filters { width: 100%; }.inventory-filters .el-select { flex: 1; min-width: 130px; }.section-heading { flex-wrap: wrap; } }
</style>
