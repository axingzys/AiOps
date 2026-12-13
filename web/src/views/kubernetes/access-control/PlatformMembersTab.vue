<template>
  <section class="platform-members" v-loading="loading">
    <div class="members-toolbar"><p>平台角色授权已统一收口至「系统管理 → 角色管理」；此处查看集群生效成员，并处理单人例外授权与旧版授权迁移。</p><div class="member-actions"><el-button @click="goToRoleManagement">前往角色管理配置</el-button><el-button type="primary" @click="openCreate">新增例外成员授权</el-button></div></div>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" class="notice" />
    <el-alert v-if="grants.some(row => row.legacy)" title="存在旧版授权。旧授权继续保留；迁移预览不会修改权限，新旧角色同时存在时权限会叠加。" type="warning" show-icon :closable="false" class="notice" />
    <el-input v-model="search" placeholder="搜索成员、角色或命名空间" clearable class="member-search" />
    <el-table :data="filteredGrants" empty-text="暂无成员授权" class="members-table">
      <el-table-column label="平台成员" min-width="145"><template #default="{ row }"><strong>{{ row.realName || row.username }}</strong><div class="muted">{{ row.username }}</div><el-tag v-if="row.userStatus !== undefined && row.userStatus !== 1" type="warning" size="small">账号已停用</el-tag></template></el-table-column>
      <el-table-column label="授权范围" min-width="165"><template #default="{ row }">{{ row.scope === 'cluster' ? '整个集群' : row.roleNamespace }}</template></el-table-column>
      <el-table-column label="角色" min-width="200"><template #default="{ row }">{{ roles.find(role => role.name === row.roleName)?.displayName || row.roleName }}<div v-if="row.warning" class="warning">{{ row.warning }}</div></template></el-table-column>
      <el-table-column label="授权来源" min-width="135"><template #default="{ row }">{{ row.sourceRoleId ? (row.platformRoleName || `平台角色 #${row.sourceRoleId}`) : '个人授权' }}</template></el-table-column>
      <el-table-column label="状态" width="110"><template #default="{ row }"><el-tag :type="row.legacy ? 'warning' : 'success'">{{ row.legacy ? '旧版授权' : '已绑定' }}</el-tag></template></el-table-column>
      <el-table-column label="授权时间" min-width="170"><template #default="{ row }">{{ formatDate(row.createdAt) }}</template></el-table-column>
      <el-table-column label="操作" width="190" fixed="right"><template #default="{ row }"><el-button v-if="row.legacy" link type="primary" :disabled="!!busy" @click="previewMigration(row)">迁移预览</el-button><el-button v-if="!row.sourceRoleId" link type="danger" :disabled="!!busy" :loading="busy === `revoke:${row.id}`" @click="revoke(row)">撤销</el-button></template></el-table-column>
    </el-table>
    <p class="muted">这里只列出平台管理的授权记录。其他 RoleBinding、ClusterRoleBinding 或身份组赋予的权限可能继续生效。</p>

    <el-dialog v-model="dialogVisible" title="新增成员授权" width="min(700px, calc(100vw - 32px))" :close-on-click-modal="false" :before-close="closeForm" destroy-on-close>
      <el-alert v-if="formError" :title="formError" type="error" show-icon :closable="false" class="notice" />
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent>
        <el-form-item label="集群"><el-input :model-value="clusterName || String(clusterId)" disabled /></el-form-item>
        <el-form-item label="平台用户" prop="userId"><el-select v-model="form.userId" filterable remote :remote-method="searchUsers" :loading="usersLoading" :disabled="saving" placeholder="搜索已有平台账号" style="width: 100%"><el-option v-for="user in users" :key="user.id" :label="`${user.realName || user.username} (${user.username})`" :value="user.id" /></el-select></el-form-item>
        <el-form-item label="授权范围" prop="scope"><el-radio-group v-model="form.scope" :disabled="saving"><el-radio-button value="namespace">指定命名空间</el-radio-button><el-radio-button value="cluster">整个集群</el-radio-button></el-radio-group></el-form-item>
        <el-form-item v-if="form.scope === 'namespace'" label="命名空间" prop="namespaces"><el-select v-model="form.namespaces" multiple filterable :disabled="saving" placeholder="选择一个或多个命名空间" style="width: 100%"><el-option v-for="ns in namespaces" :key="ns.name" :label="ns.name" :value="ns.name" /></el-select></el-form-item>
        <el-form-item label="角色模板" prop="roleName"><el-select v-model="form.roleName" :loading="optionsLoading" :disabled="saving || optionsLoading" placeholder="选择角色" style="width: 100%"><el-option-group label="常规角色"><el-option v-for="role in availableRoles.filter(role => !role.sensitive)" :key="role.name" :label="role.displayName" :value="role.name" /></el-option-group><el-option-group label="敏感能力（单独授权）"><el-option v-for="role in availableRoles.filter(role => role.sensitive)" :key="role.name" :label="role.displayName" :value="role.name" /></el-option-group></el-select></el-form-item>
        <el-alert v-if="form.scope === 'cluster'" title="集群范围授权对整个集群生效，请核对角色规则。命名空间授权不会自动赋予节点权限。" type="info" :closable="false" show-icon class="notice" />
        <MemberRoleRules v-if="selectedRole" :role="selectedRole" />
        <el-form-item v-if="selectedRole?.sensitive" class="sensitive-confirm"><el-checkbox v-model="sensitiveConfirmed" :disabled="saving">我确认单独授予此敏感能力</el-checkbox></el-form-item>
        <p class="muted">授权按角色叠加。日志、终端和 Secrets 使用独立角色；节点运维与命名空间业务操作分别授权。</p>
      </el-form>
      <el-alert v-if="result" :title="`已成功 ${result.succeeded} 项，失败 ${result.failed} 项`" :type="result.failed ? 'warning' : 'success'" :closable="false" class="notice" />
      <el-table v-if="result?.failed" :data="result.results.filter(item => !item.success)" size="small"><el-table-column label="范围" prop="namespace" min-width="120" /><el-table-column label="失败原因" prop="error" min-width="220" /></el-table>
      <template #footer><el-button :disabled="saving" @click="dialogVisible = false">取消</el-button><el-button type="primary" :loading="saving" :disabled="optionsLoading || !selectedRole || (selectedRole.sensitive && !sensitiveConfirmed)" @click="submit">确认授权</el-button></template>
    </el-dialog>

    <el-dialog v-model="previewVisible" title="旧版授权迁移预览" width="min(740px, calc(100vw - 32px))">
      <template v-if="migration"><el-alert :title="migration.warning || '预览不会修改权限。请核对新角色后新增授权，再单独撤销旧授权。'" type="warning" :closable="false" show-icon /><p>当前角色：<strong>{{ migration.binding.roleName }}</strong></p><el-collapse v-if="migration.currentRules?.length"><el-collapse-item title="查看当前角色实际规则" name="current"><MemberRoleRules :role="{ name: migration.binding.roleName, displayName: migration.binding.roleName, description: '', scope: migration.binding.scope, scopes: [migration.binding.scope], sensitive: false, rules: migration.currentRules }" /></el-collapse-item></el-collapse><p>建议角色：<strong>{{ migration.recommendedRole?.displayName || migration.recommendedRoleName || '需要管理员核对后选择' }}</strong></p><MemberRoleRules v-if="migration.recommendedRole" :role="migration.recommendedRole" /><p class="muted">新增建议角色不会撤销旧授权。请验证访问结果，再从成员列表单独撤销旧授权。</p></template>
      <template #footer><el-button @click="previewVisible = false">关闭</el-button><el-button v-if="migration?.recommendedRoleName" type="primary" @click="openMigrationForm">填写新增授权</el-button></template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import type { NamespaceInfo } from '@/api/kubernetes'
import { createMemberGrant, listMemberGrants, listMemberRoles, memberAccessError, previewMemberMigration, revokeMemberGrant, searchPlatformMembers, type GrantRequest, type GrantResult, type MemberGrant, type MemberMigrationPreview, type MemberRole, type PlatformMember } from '@/api/memberAccess'
import MemberRoleRules from './MemberRoleRules.vue'
const router = useRouter()
const props = defineProps<{ clusterId: number; clusterName?: string; namespaces: NamespaceInfo[] }>()
const goToRoleManagement = () => { void router?.push({ path: '/roles', query: { tab: 'kubernetes' } }) }
const grants = ref<MemberGrant[]>([]), roles = ref<MemberRole[]>([]), users = ref<PlatformMember[]>([]), search = ref('')
const loading = ref(false), error = ref(''), busy = ref(''), dialogVisible = ref(false), saving = ref(false), optionsLoading = ref(false), usersLoading = ref(false), formError = ref(''), sensitiveConfirmed = ref(false)
const formRef = ref<FormInstance>(), result = ref<GrantResult>(), migration = ref<MemberMigrationPreview>(), previewVisible = ref(false)
const form = reactive<GrantRequest>({ clusterId: props.clusterId, userId: 0, scope: 'namespace', namespaces: [], roleName: '' })
const filteredGrants = computed(() => grants.value.filter(row => `${row.username} ${row.realName} ${row.roleName} ${row.roleNamespace} ${row.platformRoleName || ''}`.toLowerCase().includes(search.value.toLowerCase())))
const availableRoles = computed(() => roles.value.filter(role => (role.scopes || [role.scope]).includes(form.scope)))
const selectedRole = computed(() => availableRoles.value.find(role => role.name === form.roleName))
const rules: FormRules = { userId: [{ validator: (_rule, value, callback) => value > 0 ? callback() : callback(new Error('请选择已有平台用户')), trigger: 'change' }], roleName: [{ required: true, message: '请选择角色', trigger: 'change' }], namespaces: [{ type: 'array', required: true, min: 1, message: '请选择至少一个命名空间', trigger: 'change' }] }
const formatDate = (value: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'
let disposed = false, scopeEpoch = 0, listEpoch = 0, optionsEpoch = 0, userEpoch = 0
async function loadData() {
  const epoch = ++listEpoch, cluster = props.clusterId; loading.value = true; error.value = ''; grants.value = []
  try { const data = await listMemberGrants(cluster); if (!disposed && epoch === listEpoch && cluster === props.clusterId) grants.value = data || [] }
  catch (failure) { if (!disposed && epoch === listEpoch) error.value = memberAccessError(failure) }
  finally { if (!disposed && epoch === listEpoch) loading.value = false }
}
async function searchUsers(keyword = '') {
  const epoch = ++userEpoch, scope = scopeEpoch; usersLoading.value = true
  try { const data = await searchPlatformMembers(keyword); if (!disposed && epoch === userEpoch && scope === scopeEpoch) users.value = data.items || [] }
  catch (failure) { if (!disposed && epoch === userEpoch && scope === scopeEpoch) { users.value = []; formError.value = memberAccessError(failure) } }
  finally { if (!disposed && epoch === userEpoch && scope === scopeEpoch) usersLoading.value = false }
}
async function loadOptions() {
  const epoch = ++optionsEpoch, scope = scopeEpoch; optionsLoading.value = true
  try { const data = await listMemberRoles(); if (!disposed && epoch === optionsEpoch && scope === scopeEpoch) roles.value = data || [] }
  catch (failure) { if (!disposed && epoch === optionsEpoch && scope === scopeEpoch) { roles.value = []; formError.value = memberAccessError(failure) } }
  finally { if (!disposed && epoch === optionsEpoch && scope === scopeEpoch) optionsLoading.value = false }
}
function openCreate() {
  Object.assign(form, { clusterId: props.clusterId, userId: 0, scope: 'namespace', namespaces: [], roleName: '' }); result.value = undefined; formError.value = ''; sensitiveConfirmed.value = false; dialogVisible.value = true
  void loadOptions(); void searchUsers()
}
function closeForm(done: () => void) { if (!saving.value) done() }
async function submit() {
  const scope = scopeEpoch, cluster = props.clusterId
  if (disposed || !dialogVisible.value || saving.value || optionsLoading.value || !selectedRole.value || (selectedRole.value.sensitive && !sensitiveConfirmed.value) || !await formRef.value?.validate().catch(() => false)) return
  if (disposed || !dialogVisible.value || scope !== scopeEpoch || cluster !== props.clusterId || saving.value || !selectedRole.value || (selectedRole.value.sensitive && !sensitiveConfirmed.value)) return
  saving.value = true; formError.value = ''; result.value = undefined
  try {
    const response = await createMemberGrant({ ...form, clusterId: cluster, namespaces: form.scope === 'cluster' ? [] : [...form.namespaces] })
    if (disposed || scope !== scopeEpoch) return
    result.value = response
    if (!response.failed) { dialogVisible.value = false; ElMessage.success(`已完成 ${response.succeeded} 项授权`) }
    else if (form.scope === 'namespace') form.namespaces = response.results.filter(item => !item.success).map(item => item.namespace)
    await loadData()
  } catch (failure) { if (!disposed && scope === scopeEpoch) formError.value = memberAccessError(failure) }
  finally { if (!disposed && scope === scopeEpoch) saving.value = false }
}
async function revoke(row: MemberGrant) {
  if (busy.value || row.sourceRoleId) return
  const scope = scopeEpoch
  try { await ElMessageBox.confirm(`撤销 ${row.realName || row.username} 在 ${row.scope === 'cluster' ? '整个集群' : row.roleNamespace} 的 ${row.roleName} 授权？其他角色和其他来源的授权继续保留。`, '撤销成员授权', { type: 'warning', confirmButtonText: '撤销授权', cancelButtonText: '取消' }) } catch { return }
  if (disposed || scope !== scopeEpoch || busy.value) return
  busy.value = `revoke:${row.id}`
  try { await revokeMemberGrant(row.clusterId, row.id); if (!disposed && scope === scopeEpoch) { ElMessage.success('授权已撤销'); await loadData() } }
  catch (failure) { if (!disposed && scope === scopeEpoch) error.value = memberAccessError(failure) }
  finally { if (!disposed && scope === scopeEpoch) busy.value = '' }
}
async function previewMigration(row: MemberGrant) {
  if (busy.value) return
  const scope = scopeEpoch; busy.value = `preview:${row.id}`; migration.value = undefined
  try { const data = await previewMemberMigration(row.clusterId, row.id); if (!disposed && scope === scopeEpoch) { migration.value = data; previewVisible.value = true } }
  catch (failure) { if (!disposed && scope === scopeEpoch) error.value = memberAccessError(failure) }
  finally { if (!disposed && scope === scopeEpoch) busy.value = '' }
}
async function openMigrationForm() {
  if (!migration.value) return
  const target = migration.value, scope = scopeEpoch; previewVisible.value = false; openCreate()
  await loadOptions()
  if (disposed || scope !== scopeEpoch || !dialogVisible.value) return
  Object.assign(form, { userId: target.binding.userId, scope: target.binding.scope, namespaces: target.binding.roleNamespace ? [target.binding.roleNamespace] : [] })
  form.roleName = target.recommendedRoleName
  if (!users.value.some(user => user.id === target.binding.userId)) users.value.push({ id: target.binding.userId, username: target.binding.username, realName: target.binding.realName })
}
watch(() => form.scope, () => { if (!availableRoles.value.some(role => role.name === form.roleName)) form.roleName = ''; sensitiveConfirmed.value = false })
watch(() => form.roleName, () => { sensitiveConfirmed.value = false })
watch(() => props.clusterId, () => {
  scopeEpoch++; listEpoch++; optionsEpoch++; userEpoch++; grants.value = []; users.value = []; roles.value = []; busy.value = ''; error.value = ''; dialogVisible.value = false; previewVisible.value = false; migration.value = undefined; saving.value = false; optionsLoading.value = false; usersLoading.value = false; result.value = undefined
  void loadData()
}, { immediate: true })
onBeforeUnmount(() => { disposed = true; scopeEpoch++; listEpoch++; optionsEpoch++; userEpoch++ })
defineExpose({ loadData, handleCreate: openCreate })
</script>

<style scoped>
.platform-members { min-width: 0; } .members-toolbar { display: flex; justify-content: space-between; gap: 20px; align-items: flex-start; margin-bottom: 16px; } .member-actions { display: flex; flex: none; flex-wrap: wrap; } .members-toolbar p { margin: 0; color: #606266; line-height: 1.7; max-width: 720px; } .notice { margin: 0 0 16px; } .member-search { max-width: 380px; margin-bottom: 14px; } .members-table { width: 100%; } .muted { color: #909399; line-height: 1.7; font-size: 12px; margin: 8px 0; } .warning { color: #a66512; line-height: 1.6; font-size: 12px; margin-top: 5px; } .sensitive-confirm { margin: 16px 0 0; } @media (max-width: 640px) { .members-toolbar { flex-direction: column; gap: 12px; } .members-toolbar .el-button { align-self: flex-end; } }
</style>
