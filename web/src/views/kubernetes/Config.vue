<template>
  <div class="config-container">
    <!-- 页面标题和操作按钮 -->
    <KubernetesPageHeader title="配置管理" description="管理 Kubernetes ConfigMaps、Secrets 和其他配置资源" :icon="Key">
      <template #actions>
        <el-select
          v-model="selectedClusterId"
          placeholder="选择集群"
          class="cluster-select"
          @change="handleClusterChange"
        >
          <template #prefix>
            <el-icon class="search-icon"><Platform /></el-icon>
          </template>
          <el-option
            v-for="cluster in clusterList"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
          />
        </el-select>
        <el-button class="black-button" @click="loadCurrentResources">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </template>
    </KubernetesPageHeader>

    <!-- 配置类型标签 -->
    <KubernetesViewBar aria-label="配置管理视图">
      <button
        type="button"
        v-for="type in configTypes"
        :key="type.value"
        :class="['k8s-view-tab', 'type-tab', { active: activeTab === type.value }]"
        :aria-pressed="activeTab === type.value"
        @click="handleTabChange(type.value)"
      >
        <el-icon class="type-icon">
          <component :is="type.icon" />
        </el-icon>
        <span class="type-label">{{ type.label }}</span>
        <span v-if="type.count !== undefined" class="type-count">({{ type.count }})</span>
      </button>
    </KubernetesViewBar>

    <!-- 内容区域 -->
    <div class="content-wrapper">
      <!-- ConfigMaps -->
      <ConfigMapList
        v-show="activeTab === 'configmaps' && selectedClusterId"
        :preference-active="activeTab === 'configmaps'"
        ref="configMapListRef"
        :clusterId="selectedClusterId"
        @edit="handleEditConfigMap"
        @yaml="handleEditConfigMapYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('configmaps', count)"
      />

      <!-- Secrets -->
      <SecretList
        v-show="activeTab === 'secrets' && selectedClusterId"
        :preference-active="activeTab === 'secrets'"
        ref="secretListRef"
        :clusterId="selectedClusterId"
        @edit="handleEditSecret"
        @yaml="handleEditSecretYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('secrets', count)"
      />

      <!-- ResourceQuotas -->
      <ResourceQuotaList
        v-show="activeTab === 'resourcequotas' && selectedClusterId"
        :preference-active="activeTab === 'resourcequotas'"
        ref="resourceQuotaListRef"
        :clusterId="selectedClusterId"
        @yaml="handleEditResourceQuotaYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('resourcequotas', count)"
      />

      <!-- LimitRanges -->
      <LimitRangeList
        v-show="activeTab === 'limitranges' && selectedClusterId"
        :preference-active="activeTab === 'limitranges'"
        ref="limitRangeListRef"
        :clusterId="selectedClusterId"
        @yaml="handleEditLimitRangeYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('limitranges', count)"
      />

      <!-- HPA -->
      <HPAList
        v-show="activeTab === 'hpa' && selectedClusterId"
        :preference-active="activeTab === 'hpa'"
        ref="hpaListRef"
        :clusterId="selectedClusterId"
        @yaml="handleEditHPAYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('hpa', count)"
      />

      <!-- PodDisruptionBudgets -->
      <PodDisruptionBudgetList
        v-show="activeTab === 'pdb' && selectedClusterId"
        :preference-active="activeTab === 'pdb'"
        ref="pdbListRef"
        :clusterId="selectedClusterId"
        @yaml="handleEditPDBYAML"
        @refresh="loadCurrentResources"
        @count-update="(count) => updateCount('pdb', count)"
      />
    </div>

    <ResourceYamlDialog
      v-model:visible="resourceYamlVisible"
      :target="selectedYamlTarget"
      @saved="loadCurrentResources"
    />
  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesViewBar from './components/KubernetesViewBar.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { ref, onMounted, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Platform,
  Refresh,
  Key,
  Lock,
  Histogram,
  Operation,
  TrendCharts
} from '@element-plus/icons-vue'
import { getClusterList, type Cluster, type ResourceYamlTarget } from '@/api/kubernetes'
import axios from 'axios'
import ResourceYamlDialog from './components/ResourceYamlDialog.vue'
import ConfigMapList from './config-components/ConfigMapList.vue'
import SecretList from './config-components/SecretList.vue'
import ResourceQuotaList from './config-components/ResourceQuotaList.vue'
import LimitRangeList from './config-components/LimitRangeList.vue'
import HPAList from './config-components/HPAList.vue'
import PodDisruptionBudgetList from './config-components/PodDisruptionBudgetList.vue'

// 配置类型定义
interface ConfigType {
  label: string
  value: string
  icon: any
  count: number
}

const configTypes = ref<ConfigType[]>([
  { label: 'ConfigMaps', value: 'configmaps', icon: Key, count: 0 },
  { label: 'Secrets', value: 'secrets', icon: Lock, count: 0 },
  { label: 'ResourceQuotas', value: 'resourcequotas', icon: Histogram, count: 0 },
  { label: 'LimitRanges', value: 'limitranges', icon: Operation, count: 0 },
  { label: 'HPA', value: 'hpa', icon: TrendCharts, count: 0 },
  { label: 'PodDisruptionBudgets', value: 'pdb', icon: Lock, count: 0 },
])

const clusterList = ref<Cluster[]>([])
const selectedClusterId = ref<number>()
const activeTab = ref('configmaps')
const pagePreferences = useKubernetesPreferences({ page: 'config', cluster: selectedClusterId, fields: { activeTab: preferenceField(activeTab, { query: 'tab', values: ['configmaps', 'secrets', 'resourcequotas', 'limitranges', 'hpa', 'pdb'] }) } })
const resourceYamlVisible = ref(false)
const selectedYamlTarget = ref<ResourceYamlTarget | null>(null)

// 子组件引用
const configMapListRef = ref()
const secretListRef = ref()
const resourceQuotaListRef = ref()
const limitRangeListRef = ref()
const hpaListRef = ref()
const pdbListRef = ref()

// 加载集群列表
const loadClusters = async () => {
  try {
    const data = await getClusterList()
    clusterList.value = data || []
    if (clusterList.value.length > 0) {
      selectedClusterId.value = pagePreferences.resolveCluster(clusterList.value)
    }
  } catch (error) {
    ElMessage.error('获取集群列表失败')
  }
}

// 切换集群
const handleClusterChange = async () => {
  // The shared preference layer records the selected cluster.
}

// Tab 切换
const handleTabChange = (tab: string) => {
  activeTab.value = tab
}

// 加载当前资源
const loadCurrentResources = async () => {
  if (!selectedClusterId.value) return

  // 根据当前激活的 tab 刷新对应的子组件数据
  switch (activeTab.value) {
    case 'configmaps':
      await configMapListRef.value?.loadConfigMaps?.()
      break
    case 'secrets':
      await secretListRef.value?.loadSecrets?.()
      break
    case 'resourcequotas':
      await resourceQuotaListRef.value?.loadResourceQuotas?.()
      break
    case 'limitranges':
      await limitRangeListRef.value?.loadLimitRanges?.()
      break
    case 'hpa':
      await hpaListRef.value?.loadHPAs?.()
      break
    case 'pdb':
      await pdbListRef.value?.loadPDBs?.()
      break
  }
}

// ConfigMap 操作
const handleEditConfigMap = (configMap: any) => {
  ElMessage.info('编辑 ConfigMap 功能开发中...')
}

const handleEditConfigMapYAML = (configMap: any) => {
  openResourceYaml({
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'configmaps',
    kind: 'ConfigMap',
    namespace: configMap.namespace,
    namespaced: true,
    name: configMap.name
  })
}

// Secret 操作
const handleEditSecret = (secret: any) => {
  ElMessage.info('编辑 Secret 功能开发中...')
}

const handleEditSecretYAML = (secret: any) => {
  openResourceYaml({
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'secrets',
    kind: 'Secret',
    namespace: secret.namespace,
    namespaced: true,
    name: secret.name,
    sensitive: true
  })
}

const handleEditResourceQuotaYAML = (row: any) => {
  openResourceYaml({
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'resourcequotas',
    kind: 'ResourceQuota',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditLimitRangeYAML = (row: any) => {
  openResourceYaml({
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'limitranges',
    kind: 'LimitRange',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditHPAYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'autoscaling',
    apiVersion: 'autoscaling/v1',
    version: 'v1',
    resource: 'horizontalpodautoscalers',
    kind: 'HorizontalPodAutoscaler',
    namespace: row.namespace,
    namespaced: true,
    name: row.name
  })
}

const handleEditPDBYAML = (row: any) => {
  openResourceYaml({
    apiGroup: 'policy',
    apiVersion: 'policy/v1',
    version: 'v1',
    resource: 'poddisruptionbudgets',
    kind: 'PodDisruptionBudget',
    namespace: row.namespace,
    namespaced: true,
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

// 更新数量
const updateCount = (type: string, count: number) => {
  const configType = configTypes.value.find(t => t.value === type)
  if (configType) {
    configType.count = count
  }
}

onMounted(() => {
  loadClusters()

})
</script>

<style scoped>
.config-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */






.cluster-select {
  width: 280px;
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

/* 配置类型标签栏 */




.type-icon {
  font-size: 16px;
}


.type-count {
  font-size: 12px;
  opacity: 0.8;
  margin-left: 2px;
}

/* 内容区域 */
.content-wrapper {
  background: transparent;
}

.cluster-select :deep(.el-input__wrapper) {
  border-radius: 8px;
}
</style>
