<template>
  <div class="access-control-container">
    <KubernetesPageHeader title="访问控制" description="管理平台成员、授权范围和集群访问凭据" :icon="Lock">
      <template #actions>
        <el-select v-model="selectedClusterId" placeholder="选择集群" class="cluster-select" aria-label="选择集群" @change="handleClusterChange"><el-option v-for="cluster in clusterList" :key="cluster.id" :label="cluster.alias || cluster.name" :value="cluster.id" /></el-select><el-button class="black-button" @click="loadData"><el-icon><Refresh /></el-icon>刷新</el-button>
      </template>
    </KubernetesPageHeader>
    <KubernetesViewBar as="div" class="access-types-bar" role="tablist" aria-label="访问控制功能"><button v-for="tab in visibleTabs" :key="tab.value" type="button" role="tab" :aria-selected="activeTab === tab.value" :class="['k8s-view-tab', 'type-tab', { active: activeTab === tab.value }]" @click="handleTabChange(tab.value)">{{ tab.label }}</button></KubernetesViewBar>
    <el-alert v-if="pageError" :title="pageError" type="error" :closable="false" show-icon class="page-error" />
    <el-alert v-if="namespaceError && isAdmin && ['members', 'credentials', 'advanced'].includes(activeTab)" :title="namespaceError" type="warning" :closable="false" show-icon class="page-error" />
    <KubernetesViewBar as="div" v-if="activeTab === 'advanced' && isAdmin" class="access-types-bar advanced-tabs" role="tablist" aria-label="原生 RBAC 资源"><button v-for="tab in advancedTabs" :key="tab.value" type="button" role="tab" :aria-selected="advancedTab === tab.value" :class="['k8s-view-tab', 'type-tab', { active: advancedTab === tab.value }]" @click="advancedTab = tab.value">{{ tab.label }}</button></KubernetesViewBar>
    <div v-if="selectedClusterId && isAdmin && ['credentials', 'advanced'].includes(activeTab)" class="action-bar k8s-page-toolbar">
      <div class="search-section"><el-input v-model="searchName" placeholder="搜索名称..." clearable class="search-input" /><el-select v-if="activeTab === 'credentials' || !['clusterroles', 'clusterrolebindings'].includes(advancedTab)" v-model="selectedNamespace" placeholder="所有命名空间" clearable class="namespace-select" @change="handleNamespaceChange"><el-option label="所有命名空间" value="" /><el-option v-for="ns in namespaceList" :key="ns.name" :label="ns.name" :value="ns.name" /></el-select></div>
      <el-button class="black-button" @click="handleCreate"><el-icon><Plus /></el-icon>{{ createButtonText }}</el-button>
    </div>
    <div class="content-wrapper">
      <el-empty v-if="!selectedClusterId && !pageError" :description="clustersLoading ? '正在加载可访问集群' : '暂无可访问集群，请联系管理员授权'" />
      <template v-if="selectedClusterId">
        <PlatformMembersTab v-if="activeTab === 'members' && isAdmin" ref="membersRef" :cluster-id="selectedClusterId" :cluster-name="currentClusterName" :namespaces="namespaceList" />
        <RoleTemplatesTab v-if="activeTab === 'templates' && isAdmin" ref="templatesRef" />
        <MyPermissionsTab v-if="activeTab === 'mine'" ref="permissionsRef" :cluster-id="selectedClusterId" />
        <ClientAccessTab v-if="activeTab === 'credentials' && isAdmin" ref="userAuthorizationsTabRef" :cluster-id="selectedClusterId" :cluster-name="currentClusterName" :namespace="selectedNamespace" :namespaces="namespaceList" :search-name="searchName" />
        <template v-if="activeTab === 'advanced' && isAdmin">
          <el-alert title="高级 RBAC 直接管理 Kubernetes 原生资源。修改绑定可能影响平台之外的用户与服务账号。" type="info" :closable="false" show-icon class="page-error" />
          <ServiceAccountsTab v-if="advancedTab === 'serviceaccounts'" ref="serviceAccountsTabRef" :cluster-id="selectedClusterId" :namespace="selectedNamespace" :search-name="searchName" @yaml="handleEditServiceAccountYAML" />
          <RolesTab v-if="advancedTab === 'roles'" ref="rolesTabRef" :cluster-id="selectedClusterId" :namespace="selectedNamespace || ''" :search-name="searchName" @yaml="handleEditRoleYAML" />
          <RoleBindingsTab v-if="advancedTab === 'rolebindings'" ref="roleBindingsTabRef" :cluster-id="selectedClusterId" :namespace="selectedNamespace || ''" :search-name="searchName" @yaml="handleEditRoleBindingYAML" />
          <ClusterRolesTab v-if="advancedTab === 'clusterroles'" ref="clusterRolesTabRef" :cluster-id="selectedClusterId" :search-name="searchName" @yaml="handleEditClusterRoleYAML" />
          <ClusterRoleBindingsTab v-if="advancedTab === 'clusterrolebindings'" ref="clusterRoleBindingsTabRef" :cluster-id="selectedClusterId" :search-name="searchName" @yaml="handleEditClusterRoleBindingYAML" />
        </template>
      </template>
    </div>
    <ResourceYamlDialog v-if="isAdmin && activeTab === 'advanced'" v-model:visible="resourceYamlVisible" :target="selectedYamlTarget" @saved="loadData" />
  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesViewBar from './components/KubernetesViewBar.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Lock, Refresh, Plus } from '@element-plus/icons-vue'
import { getClusterList, getNamespaces, type Cluster, type NamespaceInfo, type ResourceYamlTarget } from '@/api/kubernetes'
import { memberAccessError } from '@/api/memberAccess'
import { usePermissionStore } from '@/stores/permission'
import PlatformMembersTab from './access-control/PlatformMembersTab.vue'
import RoleTemplatesTab from './access-control/RoleTemplatesTab.vue'
import MyPermissionsTab from './access-control/MyPermissionsTab.vue'
import ClientAccessTab from './access-control/ClientAccessTab.vue'
import ServiceAccountsTab from './access-control/ServiceAccountsTab.vue'
import RolesTab from './access-control/RolesTab.vue'
import RoleBindingsTab from './access-control/RoleBindingsTab.vue'
import ClusterRolesTab from './access-control/ClusterRolesTab.vue'
import ClusterRoleBindingsTab from './access-control/ClusterRoleBindingsTab.vue'
import ResourceYamlDialog from './components/ResourceYamlDialog.vue'
const route = useRoute(), router = useRouter(), permissions = usePermissionStore()
const isAdmin = computed(() => permissions.has('kubernetes:member:manage'))
const tabs = [{ value: 'members', label: '集群成员与例外授权' }, { value: 'templates', label: '角色模板' }, { value: 'mine', label: '我的权限' }, { value: 'credentials', label: '客户端访问凭据' }, { value: 'advanced', label: '高级 RBAC' }]
const advancedTabs = [{ value: 'serviceaccounts', label: 'ServiceAccounts' }, { value: 'roles', label: 'Roles' }, { value: 'rolebindings', label: 'RoleBindings' }, { value: 'clusterroles', label: 'ClusterRoles' }, { value: 'clusterrolebindings', label: 'ClusterRoleBindings' }]
const visibleTabs = computed(() => tabs.filter(tab => isAdmin.value || tab.value === 'mine'))
const activeTab = ref('mine'), advancedTab = ref('serviceaccounts'), selectedClusterId = ref<number>(), selectedNamespace = ref<string>('')
const clusterList = ref<Cluster[]>([]), namespaceList = ref<NamespaceInfo[]>([]), searchName = ref(''), pageError = ref(''), namespaceError = ref(''), clustersLoading = ref(false)
const pagePreferences = useKubernetesPreferences({ page: 'access', cluster: selectedClusterId, namespace: selectedNamespace, fields: { activeTab: preferenceField(activeTab, { query: 'tab', values: ['members', 'templates', 'mine', 'credentials', 'advanced'] }), advancedTab: preferenceField(advancedTab, { values: advancedTabs.map(tab => tab.value) }), searchName: preferenceField(searchName, { session: true }) } })
const resourceYamlVisible = ref(false), selectedYamlTarget = ref<ResourceYamlTarget | null>(null)
const membersRef = ref(), templatesRef = ref(), permissionsRef = ref(), userAuthorizationsTabRef = ref(), serviceAccountsTabRef = ref(), rolesTabRef = ref(), roleBindingsTabRef = ref(), clusterRolesTabRef = ref(), clusterRoleBindingsTabRef = ref()
const currentClusterName = computed(() => clusterList.value.find(cluster => cluster.id === selectedClusterId.value)?.name)
const activeRef = computed(() => ({ members: membersRef.value, templates: templatesRef.value, mine: permissionsRef.value, credentials: userAuthorizationsTabRef.value, serviceaccounts: serviceAccountsTabRef.value, roles: rolesTabRef.value, rolebindings: roleBindingsTabRef.value, clusterroles: clusterRolesTabRef.value, clusterrolebindings: clusterRoleBindingsTabRef.value })[activeTab.value === 'advanced' ? advancedTab.value : activeTab.value])
const createButtonText = computed(() => activeTab.value === 'credentials' ? '新增访问授权' : `新增 ${{ serviceaccounts: 'ServiceAccount', roles: 'Role', rolebindings: 'RoleBinding', clusterroles: 'ClusterRole', clusterrolebindings: 'ClusterRoleBinding' }[advancedTab.value] || ''}`)
let disposed = false, clusterEpoch = 0, namespaceEpoch = 0
function applyTab() {
  const requested = String(route.query.tab ?? activeTab.value), normalized = requested === 'userauthorizations' ? 'credentials' : requested
  activeTab.value = visibleTabs.value.some(tab => tab.value === normalized) ? normalized : isAdmin.value ? 'members' : 'mine'
}
function applyCluster() {
  selectedClusterId.value = pagePreferences.resolveCluster(clusterList.value)
  pageError.value = ''
}
async function loadClusters() {
  const epoch = ++clusterEpoch; clustersLoading.value = true; pageError.value = ''
  try { const list = await getClusterList(); if (!disposed && epoch === clusterEpoch) { clusterList.value = list || []; applyCluster() } }
  catch (failure) { if (!disposed && epoch === clusterEpoch) { clusterList.value = []; selectedClusterId.value = undefined; pageError.value = memberAccessError(failure) } }
  finally { if (!disposed && epoch === clusterEpoch) clustersLoading.value = false }
}
async function loadNamespaces() {
  const epoch = ++namespaceEpoch, cluster = selectedClusterId.value; namespaceList.value = []; namespaceError.value = ''
  if (!cluster || !isAdmin.value) return
  try { const list = await getNamespaces(cluster); if (!disposed && epoch === namespaceEpoch && cluster === selectedClusterId.value) { namespaceList.value = list || []; pagePreferences.validateNamespaces(namespaceList.value) } }
  catch (failure) { if (!disposed && epoch === namespaceEpoch) namespaceError.value = `命名空间加载失败：${memberAccessError(failure)}` }
}
function syncRoute() { void router.replace({ path: '/kubernetes/access', query: { ...(selectedClusterId.value ? { clusterId: String(selectedClusterId.value) } : {}), tab: activeTab.value, namespace: selectedNamespace.value } }) }
function handleClusterChange() { pageError.value = ''; syncRoute() }
function handleTabChange(tab: string) { activeTab.value = tab; resourceYamlVisible.value = false; syncRoute() }
function handleNamespaceChange() { syncRoute() }
function handleCreate() { activeRef.value?.handleCreate?.() }
async function loadData() { if (!selectedClusterId.value) await loadClusters(); else { if (isAdmin.value && namespaceError.value) await loadNamespaces(); await activeRef.value?.loadData?.() } }
watch([() => route.query.tab, isAdmin], applyTab, { immediate: true })
watch(() => route.query.clusterId, () => { if (!clustersLoading.value) applyCluster() })
watch([selectedClusterId, isAdmin], () => { resourceYamlVisible.value = false; selectedYamlTarget.value = null; void loadNamespaces() })
const handleEditServiceAccountYAML = (row: any) => {
  openResourceYaml({
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'serviceaccounts',
    kind: 'ServiceAccount',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditRoleYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'rbac.authorization.k8s.io',
    apiVersion: 'rbac.authorization.k8s.io/v1',
    version: 'v1',
    resource: 'roles',
    kind: 'Role',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditRoleBindingYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'rbac.authorization.k8s.io',
    apiVersion: 'rbac.authorization.k8s.io/v1',
    version: 'v1',
    resource: 'rolebindings',
    kind: 'RoleBinding',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditClusterRoleYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'rbac.authorization.k8s.io',
    apiVersion: 'rbac.authorization.k8s.io/v1',
    version: 'v1',
    resource: 'clusterroles',
    kind: 'ClusterRole',
    namespaced: false,
    name: row.name
  })
}

const handleEditClusterRoleBindingYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'rbac.authorization.k8s.io',
    apiVersion: 'rbac.authorization.k8s.io/v1',
    version: 'v1',
    resource: 'clusterrolebindings',
    kind: 'ClusterRoleBinding',
    namespaced: false,
    name: row.name
  })
}

const openResourceYaml = (partial: Omit<ResourceYamlTarget, 'clusterId'>) => {
  if (!selectedClusterId.value) return
  selectedYamlTarget.value = {
    clusterId: selectedClusterId.value,
    ...partial
  }
  resourceYamlVisible.value = true
}

onMounted(loadClusters)
onBeforeUnmount(() => { disposed = true; clusterEpoch++; namespaceEpoch++ })
</script>
<style scoped>
.access-control-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */






.cluster-select {
  width: 280px;
}

.namespace-select {
  width: 240px;
}

.black-button {
  background-color: #000000 !important;
  color: #ffffff !important;
  border-color: #000000 !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 500;
}

.black-button:hover {
  background-color: #333333 !important;
  border-color: #333333 !important;
}

.search-icon {
  color: #d4af37;
}

/* 操作栏 */
.action-bar {
  display: flex;
  align-items: center;
  margin-bottom: 12px;
  padding: 12px 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.search-section {
  display: flex;
  gap: 12px;
  flex: 1;
}

.search-input {
  width: 280px;
}

/* 访问控制类型标签栏 */

.type-tab {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  background: #1a1a1a;
  border: 1px solid #1a1a1a;
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.3s ease;
  white-space: nowrap;
  color: #e0e0e0;
  font-size: 14px;
  user-select: none;
}

.type-tab:hover {
  background: #333;
  border-color: #333;
  transform: translateY(-1px);
}

.type-tab.active {
  background: #d4af37;
  color: #1a1a1a;
  border-color: #d4af37;
  box-shadow: 0 4px 12px rgba(212, 175, 55, 0.4);
  font-weight: 600;
}

.type-tab.active .type-icon {
  color: #1a1a1a;
}

.type-icon {
  font-size: 18px;
  color: #d4af37;
  transition: color 0.3s ease;
}

.type-tab:not(.active) .type-icon {
  color: #d4af37;
}

.type-label {
  font-size: 14px;
}

.type-count {
  font-size: 12px;
  opacity: 0.8;
  margin-left: 2px;
}

/* 内容区域 */
.content-wrapper {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  padding: 16px;
  min-height: 400px;
  min-width: 0;
}
.page-error { margin-bottom: 14px; }
.advanced-tabs .type-tab { background: #f5f7fa; color: #606266; border-color: #dcdfe6; }
.advanced-tabs .type-tab.active { color: #303133; border-color: #d4af37; background: #fff9e7; }
.type-tab { font-family: inherit; }
@media (max-width: 760px) {
  .cluster-select { flex: 1; width: 0; min-width: 0; }
  .action-bar { flex-wrap: wrap; gap: 12px; padding: 12px; }
  .search-section { width: 100%; flex-basis: 100%; flex-wrap: wrap; }
  .search-input, .namespace-select { width: 100%; }
  .action-bar > .el-button { margin-left: auto; }
  .content-wrapper { padding: 12px; }
}
</style>
