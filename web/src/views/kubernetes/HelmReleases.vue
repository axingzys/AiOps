<template>
  <main class="helm-releases-page k8s-page-flow" aria-labelledby="helm-releases-title">
    <KubernetesPageHeader
      title-id="helm-releases-title"
      title="Helm 应用"
      description="查看已安装 Release 的版本、状态和配置摘要，受控提交安装、升级与回滚任务。"
      :icon="Box"
    >
      <template #actions>
        <el-button @click="goBackToWorkloads">工作负载</el-button>
        <el-button @click="openOperations()">我的操作</el-button>
        <el-button class="black-button" :disabled="!helmClusterId || helmStorage !== 'secrets'" @click="openHelmInstall">安装应用</el-button>
      </template>
    </KubernetesPageHeader>

    <el-alert v-if="clusterError" :title="clusterError" type="error" :closable="false" show-icon />
    <el-empty v-else-if="!clustersLoading && !clusters.length" description="当前账号暂无已授权集群" />

    <section v-else class="surface" aria-label="Helm 应用">
      <KubernetesFilterBar as="form" class="helm-filters" aria-label="Helm 筛选条件" @submit.prevent="loadHelm">
        <label>
          集群
          <el-select v-model="helmClusterId" aria-label="Helm 集群">
            <el-option v-for="cluster in clusters" :key="cluster.id" :label="cluster.alias || cluster.name" :value="cluster.id" />
          </el-select>
        </label>
        <label>
          命名空间
          <el-input v-model="helmNamespace" clearable placeholder="全部授权命名空间" aria-label="Helm 命名空间" />
        </label>
        <label>
          Release 存储
          <el-select v-model="helmStorage" aria-label="Helm 存储方式">
            <el-option label="Secrets（默认）" value="secrets" />
            <el-option label="ConfigMaps" value="configmaps" />
          </el-select>
        </label>
        <template #actions>
          <el-button native-type="submit" class="black-button" :disabled="!helmClusterId" :loading="helmLoading">查询应用</el-button>
        </template>
      </KubernetesFilterBar>

      <el-alert v-if="helmError" :title="helmError" description="如果仅有命名空间权限，请填写可访问的命名空间后查询。" type="error" :closable="false" show-icon />
      <p v-if="helmStorage === 'configmaps'" class="muted">ConfigMaps 存储当前仅支持查看；变更仅支持 Secrets 存储。</p>
      <el-alert v-for="warning in helmData?.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />

      <el-table
        :data="helmData?.items || []"
        v-loading="helmLoading"
        :empty-text="helmError ? '应用列表读取失败' : helmData ? '当前范围没有 Helm Release' : '选择集群后查询应用'"
      >
        <el-table-column label="Release" min-width="200">
          <template #default="{ row }">
            <button type="button" class="name-button" @click="openRelease(row)">{{ row.name }}</button>
          </template>
        </el-table-column>
        <el-table-column prop="namespace" label="命名空间" min-width="150" />
        <el-table-column prop="revision" label="版本" width="85" />
        <el-table-column label="状态" min-width="130">
          <template #default="{ row }">
            <el-tag :type="releaseTagType(row.status)" size="small" effect="light">{{ row.status }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="Chart" min-width="190">
          <template #default="{ row }">{{ row.chart?.name || '-' }} <small class="muted">{{ row.chart?.version }}</small></template>
        </el-table-column>
        <el-table-column label="最近部署" min-width="185">
          <template #default="{ row }">{{ displayTimestamp(row.lastDeployed) }}</template>
        </el-table-column>
        <el-table-column label="查看" width="110">
          <template #default="{ row }">
            <el-button link @click="openRelease(row)">版本详情</el-button>
          </template>
        </el-table-column>
      </el-table>
      <p v-if="helmData" class="muted footer-note">共 {{ helmData.total }} 个 Release；部署状态来自 Helm 记录，不能单独证明业务已健康。</p>
    </section>

    <el-drawer v-model="releaseDrawerVisible" title="Helm Release 详情" size="min(850px, 95vw)">
      <p v-if="selectedRelease" class="resource-context">{{ clusterName(selectedRelease.clusterId) }} / {{ selectedRelease.namespace }} / {{ selectedRelease.name }}</p>
      <el-alert v-if="releaseError" :title="releaseError" type="error" :closable="false" show-icon />
      <el-skeleton v-if="releaseLoading" :rows="8" animated />
      <template v-else-if="releaseDetail">
        <el-alert v-for="warning in releaseDetail.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
        <el-descriptions :column="2" border>
          <el-descriptions-item label="版本">{{ releaseDetail.release.revision }}</el-descriptions-item>
          <el-descriptions-item label="状态">{{ releaseDetail.release.status }}</el-descriptions-item>
          <el-descriptions-item label="Chart">{{ releaseDetail.release.chart?.name }}</el-descriptions-item>
          <el-descriptions-item label="Chart 版本">{{ releaseDetail.release.chart?.version }}</el-descriptions-item>
        </el-descriptions>
        <h3>配置与资源摘要</h3>
        <p class="muted">Values 和 Notes {{ releaseDetail.values.present || releaseDetail.notes.present ? '包含内容，已隐藏正文' : '无可显示内容' }}。Manifest 仅显示资源类型统计。</p>
        <el-table :data="releaseDetail.manifest.resources || []">
          <el-table-column prop="apiVersion" label="API 版本" />
          <el-table-column prop="kind" label="资源类型" />
          <el-table-column prop="count" label="数量" width="90" />
        </el-table>
        <div v-if="selectedRelease?.storage === 'secrets'" class="drawer-actions">
          <el-button @click="openHelmChange('upgrade')">生成升级计划</el-button>
        </div>
      </template>
      <h3>版本历史</h3>
      <el-alert v-if="historyError" :title="historyError" type="warning" :closable="false" />
      <el-table :data="releaseHistory?.items || []" v-loading="historyLoading">
        <el-table-column prop="revision" label="版本" width="80" />
        <el-table-column prop="status" label="状态" />
        <el-table-column label="Chart">
          <template #default="{ row }">{{ row.chart?.version || '-' }}</template>
        </el-table-column>
        <el-table-column label="操作" width="170">
          <template #default="{ row }">
            <el-button link :disabled="releaseLoading" @click="loadReleaseVersion(row.revision)">详情</el-button>
            <el-button v-if="selectedRelease?.storage === 'secrets'" link @click="openHelmChange('rollback', row.revision)">回滚计划</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-drawer>

    <ResourceOperationsDrawer v-model="operationsVisible" :operation-id="operationId" />
    <HelmChangeDialog
      v-model="helmChangeVisible"
      :context="helmChangeContext"
      :cluster-name="helmChangeContext ? clusterName(helmChangeContext.clusterId) : ''"
      @submitted="helmSubmitted"
    />
  </main>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Box } from '@element-plus/icons-vue'
import { getClusterList, type Cluster } from '@/api/kubernetes'
import {
  getHelmRelease,
  getHelmReleaseHistory,
  listHelmReleases,
  type HelmReleaseDetail,
  type HelmReleaseList,
  type HelmReleaseSummary,
  type HelmStorage,
} from '@/api/resourceExplorer'
import type { HelmChangeContext } from '@/api/helmChanges'
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesFilterBar from './components/KubernetesFilterBar.vue'
import HelmChangeDialog from './components/HelmChangeDialog.vue'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { displayTimestamp, requestError } from './resourceExplorerModel'

const route = useRoute()
const router = useRouter()
const clusters = ref<Cluster[]>([])
const clustersLoading = ref(false)
const clusterError = ref('')
const helmClusterId = ref<number>()
const helmNamespace = ref('')
const helmStorage = ref<HelmStorage>('secrets')

const helmPreferences = useKubernetesPreferences({
  page: 'helm-releases',
  cluster: helmClusterId,
  namespace: helmNamespace,
  fields: {
    helmStorage: preferenceField(helmStorage, { query: 'storage', values: ['secrets', 'configmaps'] }),
  },
})

const helmData = ref<HelmReleaseList | null>(null)
const helmLoading = ref(false)
const helmError = ref('')
let helmEpoch = 0

const releaseDrawerVisible = ref(false)
const selectedRelease = ref<{ clusterId: number; namespace: string; name: string; storage: HelmStorage } | null>(null)
const releaseDetail = ref<HelmReleaseDetail | null>(null)
const releaseHistory = ref<HelmReleaseList | null>(null)
const releaseLoading = ref(false)
const historyLoading = ref(false)
const releaseError = ref('')
const historyError = ref('')
let releaseEpoch = 0
let historyEpoch = 0

const operationsVisible = ref(false)
const operationId = ref('')
const helmChangeVisible = ref(false)
const helmChangeContext = ref<HelmChangeContext | null>(null)

function clusterName(id: number) {
  const cluster = clusters.value.find(item => item.id === id)
  return cluster?.alias || cluster?.name || `集群 ${id}`
}

function releaseTagType(status?: string) {
  const normalized = (status || '').toLowerCase()
  if (normalized === 'deployed') return 'success'
  if (normalized.includes('fail')) return 'danger'
  if (normalized.includes('pending')) return 'warning'
  return 'info'
}

function openOperations(id = '') {
  operationId.value = id
  operationsVisible.value = true
}

function goBackToWorkloads() {
  const query: Record<string, string> = {}
  if (helmClusterId.value) query.clusterId = String(helmClusterId.value)
  if (helmNamespace.value.trim()) query.namespace = helmNamespace.value.trim()
  void router.push({ path: '/kubernetes/workloads', query })
}

function openHelmInstall() {
  if (!helmClusterId.value || helmStorage.value !== 'secrets') return
  helmChangeContext.value = { clusterId: helmClusterId.value, action: 'install', namespace: helmNamespace.value.trim(), releaseName: '' }
  helmChangeVisible.value = true
}

function openHelmChange(action: 'upgrade' | 'rollback', targetRevision?: number) {
  const target = selectedRelease.value
  if (!target || target.storage !== 'secrets') return
  helmChangeContext.value = { clusterId: target.clusterId, namespace: target.namespace, releaseName: target.name, action, targetRevision }
  helmChangeVisible.value = true
}

function helmSubmitted(id: string) {
  ElMessage.success('Helm 变更已提交，请查看任务进度和资源就绪状态')
  releaseDrawerVisible.value = false
  openOperations(id)
}

async function syncLocation() {
  const query: Record<string, string> = {}
  if (helmClusterId.value) query.clusterId = String(helmClusterId.value)
  if (helmNamespace.value.trim()) query.namespace = helmNamespace.value.trim()
  query.storage = helmStorage.value
  await router.replace({ path: '/kubernetes/helm', query })
}

async function loadHelm() {
  if (!helmClusterId.value) return
  const epoch = ++helmEpoch
  const clusterId = helmClusterId.value
  helmLoading.value = true
  helmError.value = ''
  helmData.value = null
  try {
    const result = await listHelmReleases(clusterId, helmNamespace.value.trim(), helmStorage.value)
    if (epoch !== helmEpoch) return
    helmData.value = result
    await syncLocation()
  } catch (error: any) {
    if (epoch === helmEpoch) helmError.value = requestError(error)
  } finally {
    if (epoch === helmEpoch) helmLoading.value = false
  }
}

async function openRelease(release: HelmReleaseSummary) {
  if (!helmClusterId.value) return
  selectedRelease.value = { clusterId: helmClusterId.value, namespace: release.namespace, name: release.name, storage: helmStorage.value }
  releaseDrawerVisible.value = true
  releaseHistory.value = null
  historyError.value = ''
  const context = selectedRelease.value
  const epoch = ++historyEpoch
  historyLoading.value = true
  const versionRequest = loadReleaseVersion(release.revision)
  try {
    const history = await getHelmReleaseHistory(context.clusterId, context.namespace, context.name, context.storage)
    if (epoch === historyEpoch) releaseHistory.value = history
  } catch (error: any) {
    if (epoch === historyEpoch) historyError.value = requestError(error)
  } finally {
    if (epoch === historyEpoch) historyLoading.value = false
  }
  await versionRequest
}

async function loadReleaseVersion(revision: number) {
  const context = selectedRelease.value
  if (!context) return
  const epoch = ++releaseEpoch
  releaseLoading.value = true
  releaseError.value = ''
  releaseDetail.value = null
  try {
    const detail = await getHelmRelease(context.clusterId, context.namespace, context.name, context.storage, revision)
    if (epoch === releaseEpoch) releaseDetail.value = detail
  } catch (error: any) {
    if (epoch === releaseEpoch) releaseError.value = requestError(error)
  } finally {
    if (epoch === releaseEpoch) releaseLoading.value = false
  }
}

watch([helmClusterId, helmNamespace, helmStorage], () => {
  helmEpoch++
  releaseEpoch++
  historyEpoch++
  helmData.value = null
  helmLoading.value = false
  helmError.value = ''
  releaseDrawerVisible.value = false
  releaseDetail.value = null
  releaseHistory.value = null
  releaseLoading.value = false
  historyLoading.value = false
})

watch(releaseDrawerVisible, visible => {
  if (!visible) {
    releaseEpoch++
    historyEpoch++
    releaseLoading.value = false
    historyLoading.value = false
  }
})

onMounted(async () => {
  clustersLoading.value = true
  clusterError.value = ''
  try {
    clusters.value = (await getClusterList()) || []
    helmClusterId.value = helmPreferences.resolveCluster(clusters.value)
    if (typeof route.query.namespace === 'string' && route.query.namespace.trim()) {
      helmNamespace.value = route.query.namespace.trim()
    }
    if (route.query.storage === 'configmaps' || route.query.storage === 'secrets') {
      helmStorage.value = route.query.storage
    }
    await nextTick()
    if (helmClusterId.value) await loadHelm()
  } catch (error: any) {
    clusters.value = []
    clusterError.value = requestError(error)
  } finally {
    clustersLoading.value = false
  }
})

onBeforeUnmount(() => {
  helmEpoch++
  releaseEpoch++
  historyEpoch++
})
</script>

<style scoped>
.helm-releases-page { color: var(--k8s-text-primary); }
.surface { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 20px 24px; min-width: 0; }
.helm-filters { box-shadow: none; padding: 0; margin-bottom: 16px; border: 0; background: transparent; }
.helm-filters label { display: flex; flex-direction: column; gap: 6px; font-size: var(--k8s-page-caption-size); color: var(--k8s-text-secondary); width: 210px; }
.helm-filters :deep(.el-select) { width: 100%; }
.black-button { background: #111827; border-color: #111827; color: #fff; }
.black-button:hover { background: #333; border-color: #333; color: #fff; }
.black-button:disabled { background: #9ca3af; border-color: #9ca3af; }
.name-button { border: 0; padding: 0; background: none; cursor: pointer; font: inherit; font-weight: 600; color: #111827; text-align: left; overflow-wrap: anywhere; }
.name-button:hover { text-decoration: underline; }
.muted { color: #6b7280; font-size: 13px; }
.footer-note { margin-top: 14px; }
.resource-context { font-size: 13px; overflow-wrap: anywhere; color: #4b5563; }
.drawer-actions { display: flex; gap: 10px; flex-wrap: wrap; margin-top: 18px; }
h3 { font-size: 15px; margin-top: 22px; }
:deep(.el-alert) { margin: 10px 0; }
@media (max-width: 768px) {
  .surface { padding: 16px; }
  .helm-filters label { width: 100%; }
}
</style>
