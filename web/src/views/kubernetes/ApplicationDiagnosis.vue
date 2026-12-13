<template>
  <div class="app-diagnosis-container">
    <!-- 页面标题 -->
    <KubernetesPageHeader title="应用诊断" description="基于 Arthas 的 Java 应用诊断工具" :icon="Cpu" />

    <!-- 选择器栏 -->
    <div class="selector-bar k8s-page-toolbar">
      <div class="selector-inputs">
        <div class="selector-item">
          <span class="selector-label">集群</span>
          <el-select
            v-model="selectedCluster"
            placeholder="请选择集群"
            :disabled="attaching || ending"
            @change="handleClusterChange"
            class="selector-select"
          >
            <el-option
              v-for="cluster in clusters"
              :key="cluster.id"
              :label="cluster.name"
              :value="cluster.id"
            />
          </el-select>
        </div>

        <div class="selector-item">
          <span class="selector-label">命名空间</span>
          <el-select
            v-model="selectedNamespace"
            placeholder="请选择命名空间"
            @change="handleNamespaceChange"
            :disabled="!selectedCluster || attaching || ending"
            class="selector-select"
          >
            <el-option
              v-for="ns in namespaces"
              :key="ns.name"
              :label="ns.name"
              :value="ns.name"
            />
          </el-select>
        </div>

        <div class="selector-item">
          <span class="selector-label">Pod</span>
          <el-select
            v-model="selectedPod"
            placeholder="请选择Pod"
            @change="handlePodChange"
            :disabled="!selectedNamespace || attaching || ending"
            class="selector-select"
          >
            <el-option
              v-for="pod in pods"
              :key="pod.name"
              :label="pod.name"
              :value="pod.name"
            />
          </el-select>
        </div>

        <div class="selector-item">
          <span class="selector-label">容器</span>
          <el-select
            v-model="selectedContainer"
            placeholder="请选择容器"
            @change="handleContainerChange"
            :disabled="!selectedPod || attaching || ending"
            class="selector-select"
          >
            <el-option
              v-for="container in containers"
              :key="container"
              :label="container"
              :value="container"
            />
          </el-select>
        </div>

        <div class="selector-item">
          <span class="selector-label">进程</span>
          <el-select
            v-model="selectedProcess"
            placeholder="请选择进程"
            :disabled="!selectedContainer || attaching || ending"
            :loading="loadingProcesses"
            class="selector-select process-select"
            @change="handleProcessChange"
          >
            <el-option
              v-for="proc in processes"
              :key="proc.pid"
              :label="`${proc.pid} - ${proc.mainClass}`"
              :value="proc.pid"
            />
          </el-select>
        </div>
      </div>

      <div class="selector-actions">
        <el-button
          type="primary"
          :icon="attached ? Link : Download"
          @click="handleAttach"
          :disabled="!selectedProcess || attached || ending"
          :loading="attaching"
          class="attach-btn"
        >
          {{ attached ? '已连接' : (attaching ? '准备并连接' : '连接') }}
        </el-button>
        <el-button v-if="attached" :loading="ending" @click="handleEnd">结束诊断</el-button>
      </div>
    </div>

    <el-alert
      v-if="diagnosticNotice"
      :title="diagnosticNotice"
      :type="diagnosticError ? 'error' : 'info'"
      :closable="false"
      show-icon
      class="diagnostic-notice"
    />

    <!-- Tab 内容区 -->
    <div class="content-wrapper">
      <el-tabs v-model="activeTab" class="diagnosis-tabs" @tab-change="handleTabChange">
        <el-tab-pane label="控制面板" name="dashboard" lazy>
          <DashboardPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :attached="attached && !ending && activeTab === 'dashboard'"
          />
        </el-tab-pane>

        <el-tab-pane label="线程清单" name="threads" lazy>
          <ThreadListPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :attached="attached && !ending && activeTab === 'threads'"
          />
        </el-tab-pane>

        <el-tab-pane label="JVM信息" name="jvm" lazy>
          <JvmInfoPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :attached="attached && !ending && activeTab === 'jvm'"
          />
        </el-tab-pane>

        <el-tab-pane label="系统信息" name="sysinfo" lazy>
          <SystemInfoPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :attached="attached && !ending && activeTab === 'sysinfo'"
          />
        </el-tab-pane>

        <el-tab-pane label="线程堆栈" name="stack" lazy>
          <ThreadStackPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :attached="attached && !ending && activeTab === 'stack'"
          />
        </el-tab-pane>

        <el-tab-pane label="火焰图" name="flame" lazy>
          <FlameGraphPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :pod-uid="selectedPodUID"
            :attached="attached && !ending && activeTab === 'flame'"
          />
        </el-tab-pane>

        <el-tab-pane label="方法追踪" name="trace" lazy>
          <MethodTracePanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :pod-uid="selectedPodUID"
            :attached="attached && !ending && activeTab === 'trace'"
          />
        </el-tab-pane>

        <el-tab-pane label="方法监测" name="watch" lazy>
          <MethodWatchPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :pod-uid="selectedPodUID"
            :attached="attached && !ending && activeTab === 'watch'"
          />
        </el-tab-pane>

        <el-tab-pane label="方法监控" name="monitor" lazy>
          <MethodMonitorPanel
            :cluster-id="selectedCluster"
            :namespace="selectedNamespace"
            :pod="selectedPod"
            :container="selectedContainer"
            :process-id="selectedProcess"
            :pod-uid="selectedPodUID"
            :attached="attached && !ending && activeTab === 'monitor'"
          />
        </el-tab-pane>
      </el-tabs>
    </div>
  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Download, Link, Cpu } from '@element-plus/icons-vue'
import { getClusterList, getNamespaces, getPods, getPodDetail } from '@/api/kubernetes'
import { listJavaProcesses, checkArthasInstalled, installArthas, executeArthasCommand, type JavaProcess, type ArthasCheckResult } from '@/api/arthas'

// 导入子组件
import DashboardPanel from './diagnosis-components/DashboardPanel.vue'
import ThreadListPanel from './diagnosis-components/ThreadListPanel.vue'
import JvmInfoPanel from './diagnosis-components/JvmInfoPanel.vue'
import SystemInfoPanel from './diagnosis-components/SystemInfoPanel.vue'
import ThreadStackPanel from './diagnosis-components/ThreadStackPanel.vue'
import FlameGraphPanel from './diagnosis-components/FlameGraphPanel.vue'
import MethodTracePanel from './diagnosis-components/MethodTracePanel.vue'
import MethodWatchPanel from './diagnosis-components/MethodWatchPanel.vue'
import MethodMonitorPanel from './diagnosis-components/MethodMonitorPanel.vue'

const route = useRoute()
const router = useRouter()


// 选择器数据
const clusters = ref<any[]>([])
const namespaces = ref<any[]>([])
const pods = ref<any[]>([])
const containers = ref<string[]>([])
const processes = ref<JavaProcess[]>([])

// 选中的值
const selectedCluster = ref<number | null>(null)
const selectedNamespace = ref<string>('')
const selectedPod = ref<string>('')
const selectedPodUID = ref('')
const selectedContainer = ref<string>('')
const selectedProcess = ref<string>('')

// 状态
const activeTab = ref('dashboard')
const attaching = ref(false)
const ending = ref(false)
const diagnosticNotice = ref('')
const diagnosticError = ref(false)
let connectionAttempt = 0
const selectionKey = () => [selectedCluster.value, selectedNamespace.value, selectedPod.value, selectedContainer.value, selectedProcess.value].join('/')
watch([selectedCluster, selectedNamespace, selectedPod, selectedContainer, selectedProcess], () => {
  connectionAttempt++
  attached.value = false
  diagnosticNotice.value = ''
  diagnosticError.value = false
})
onBeforeUnmount(() => { connectionAttempt++ })
const attached = ref(false)
const loadingProcesses = ref(false)

const pagePreferences = useKubernetesPreferences({ page: 'application-diagnosis', cluster: selectedCluster, namespace: selectedNamespace, fields: { activeTab: preferenceField(activeTab, { values: ['dashboard', 'threads', 'jvm', 'sysinfo', 'stack', 'flame', 'trace', 'watch', 'monitor'] }) }, onReset: () => handleNamespaceChange() })
const saveState = () => pagePreferences.persist()

// 加载集群列表
const loadClusters = async () => {
  try {
    const res = await getClusterList()
    clusters.value = res || []
    selectedCluster.value = pagePreferences.resolveCluster(clusters.value) || null
  } catch (error) {
  }
}

// 加载命名空间
const loadNamespaces = async () => {
  if (!selectedCluster.value) return
  try {
    const res = await getNamespaces(selectedCluster.value)
    namespaces.value = res || []
    pagePreferences.validateNamespaces(namespaces.value)
  } catch (error) {
  }
}

// 加载 Pods
const loadPods = async () => {
  if (!selectedCluster.value || !selectedNamespace.value) return
  try {
    const res = await getPods(selectedCluster.value, selectedNamespace.value)
    pods.value = res || []
  } catch (error) {
  }
}

// 加载容器
const loadContainers = async () => {
  if (!selectedCluster.value || !selectedNamespace.value || !selectedPod.value) return
  try {
    const res = await getPodDetail(selectedCluster.value, selectedNamespace.value, selectedPod.value)
    selectedPodUID.value = res?.metadata?.uid || ''
    const containerList = res?.spec?.containers?.map((c: any) => c.name) || []
    const initContainers = res?.spec?.initContainers?.map((c: any) => c.name) || []
    containers.value = [...containerList, ...initContainers]
  } catch (error) {
  }
}

// 加载进程
const loadProcesses = async () => {
  if (!selectedCluster.value || !selectedNamespace.value || !selectedPod.value || !selectedContainer.value) return

  loadingProcesses.value = true
  try {
    const res = await listJavaProcesses({
      clusterId: selectedCluster.value,
      namespace: selectedNamespace.value,
      pod: selectedPod.value,
      container: selectedContainer.value
    })
    processes.value = Array.isArray(res) ? res : (res?.data || [])
    if (processes.value.length === 0) {
      ElMessage.warning('未检测到Java进程，请确保容器中有运行的Java应用')
    }
  } catch (error: any) {
    processes.value = []
    diagnosticNotice.value = error.message || 'Java 进程读取失败，请检查 Pod 状态和容器执行权限'
    diagnosticError.value = true
  } finally {
    loadingProcesses.value = false
  }
}

// 集群变更
const handleClusterChange = async () => {
  selectedPod.value = ''
  selectedContainer.value = ''
  selectedProcess.value = ''
  namespaces.value = []
  pods.value = []
  containers.value = []
  processes.value = []
  attached.value = false

  await loadNamespaces()
  if (pagePreferences.validateNamespaces(namespaces.value)) await loadPods()
  saveState()
}

// 命名空间变更
const handleNamespaceChange = async () => {
  selectedPod.value = ''
  selectedContainer.value = ''
  selectedProcess.value = ''
  pods.value = []
  containers.value = []
  processes.value = []
  attached.value = false

  await loadPods()
  saveState()
}

// Pod变更
const handlePodChange = async () => {
  selectedContainer.value = ''
  selectedProcess.value = ''
  containers.value = []
  processes.value = []
  attached.value = false

  await loadContainers()
  saveState()
}

// 容器变更
const handleContainerChange = async () => {
  selectedProcess.value = ''
  processes.value = []
  attached.value = false

  await loadProcesses()
  saveState()
}

// 进程变更
const handleProcessChange = () => {
  attached.value = false
  saveState()
}

// Tab 变更
const handleTabChange = (tab: string) => {
  saveState()
}

// Only a successful JVM handshake can mark the selected process as connected.
const handleAttach = async () => {
  if (attached.value || attaching.value || !selectedCluster.value || !selectedProcess.value) return
  const params = { clusterId: selectedCluster.value, namespace: selectedNamespace.value, pod: selectedPod.value, container: selectedContainer.value, processId: selectedProcess.value, podUid: selectedPodUID.value }
  const key = selectionKey()
  const attempt = ++connectionAttempt
  const current = () => attempt === connectionAttempt && key === selectionKey()
  attaching.value = true
  diagnosticError.value = false
  diagnosticNotice.value = '正在检查 Java 版本、Attach 能力和资源余量…'
  try {
    const checkRes = await checkArthasInstalled(params)
    if (!current()) return
    const check: ArthasCheckResult = checkRes?.hasJava !== undefined ? checkRes : checkRes?.data
    if (!check?.canDiagnose) {
      diagnosticError.value = true
      diagnosticNotice.value = check?.reason || '无法确认 Java 诊断能力，请重新检测'
      return
    }
    diagnosticNotice.value = check.diagnosticMode === 'platform_java17'
      ? `已检测到 Java ${check.javaVersion} JRE，正在准备平台诊断工具并连接进程 ${params.processId}…`
      : `已检测到 Java ${check.javaVersion}，正在连接进程 ${params.processId}…`
    const result = await installArthas(params)
    if (!current()) return
    const connection = result?.connected !== undefined ? result : result?.data
    if (connection?.connected !== true || connection?.processId !== params.processId) {
      throw new Error('工具准备完成，但尚未确认目标 JVM 连接，请重试')
    }
    attached.value = true
    diagnosticNotice.value = `已连接 Java ${connection.javaVersion} · 进程 ${params.processId}${connection.diagnosticMode === 'platform_java17' ? ' · 使用平台诊断工具' : ''}`
    saveState()
    ElMessage.success('连接成功')
  } catch (error: any) {
    if (current()) {
      diagnosticError.value = true
      diagnosticNotice.value = error.message || '连接失败，请检查 Pod 状态和诊断权限'
    }
  } finally {
    attaching.value = false
  }
}

const handleEnd = async () => {
  if (!attached.value || !selectedCluster.value || ending.value) return
  ending.value = true
  const key = selectionKey()
  try {
    await executeArthasCommand({ clusterId: selectedCluster.value, namespace: selectedNamespace.value, pod: selectedPod.value, container: selectedContainer.value, processId: selectedProcess.value, command: 'stop' })
    if (key === selectionKey()) {
      attached.value = false
      diagnosticNotice.value = '诊断已结束，可再次连接'
      diagnosticError.value = false
    }
  } catch (error: any) {
    diagnosticNotice.value = error.message || '结束诊断失败，请重试'
    diagnosticError.value = true
  } finally { ending.value = false }
}

onMounted(async () => {
  await loadClusters()
  await loadNamespaces()
  if (pagePreferences.validateNamespaces(namespaces.value)) await loadPods()
})
</script>

<style scoped>
.diagnostic-notice { margin-bottom: 12px; }
.app-diagnosis-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */





/* 选择器栏 */
.selector-bar {
  margin-bottom: 12px;
  padding: 16px 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

.selector-inputs {
  display: flex;
  gap: 16px;
  flex: 1;
  flex-wrap: wrap;
  align-items: center;
}

.selector-item {
  display: flex;
  align-items: center;
  gap: 8px;
}

.selector-label {
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
  font-weight: 500;
}

.selector-select {
  width: 150px;
}

.process-select {
  width: 200px;
}

.selector-actions {
  display: flex;
  gap: 10px;
}

.attach-btn {
  background: #000000;
  border-color: #000000;
  color: #ffffff;
}

.attach-btn:hover {
  background: #333333;
  border-color: #333333;
  color: #ffffff;
}

.attach-btn:disabled {
  background: #f5f7fa;
  border-color: #dcdfe6;
  color: #c0c4cc;
}

/* 选择器样式 */
.selector-bar :deep(.el-select .el-input__wrapper) {
  border-radius: 6px;
  border: 1px solid #dcdfe6;
  box-shadow: none;
  transition: all 0.3s ease;
  background-color: #fff;
}

.selector-bar :deep(.el-select .el-input__wrapper:hover) {
  border-color: #111827;
}

.selector-bar :deep(.el-select .el-input.is-focus .el-input__wrapper) {
  border-color: #111827;
  box-shadow: 0 0 0 2px rgba(17, 24, 39, 0.08);
}

/* 内容区域 */
.content-wrapper {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

/* Tab 样式 */
.diagnosis-tabs {
  padding: 0;
}

:deep(.diagnosis-tabs .el-tabs__header) {
  margin: 0;
  padding: 0 20px;
  background: #fafbfc;
  border-bottom: 1px solid #e4e7eb;
}

:deep(.diagnosis-tabs .el-tabs__nav-wrap::after) {
  display: none;
}

:deep(.diagnosis-tabs .el-tabs__item) {
  padding: 0 20px;
  height: 48px;
  line-height: 48px;
  font-size: 13px;
  color: #606266;
  font-weight: 500;
  transition: all 0.2s ease;
}

:deep(.diagnosis-tabs .el-tabs__item:hover) {
  color: #111827;
}

:deep(.diagnosis-tabs .el-tabs__item.is-active) {
  color: #111827;
  background: transparent;
  font-weight: 600;
}

:deep(.diagnosis-tabs .el-tabs__active-bar) {
  background-color: #111827;
  height: 3px;
}

:deep(.diagnosis-tabs .el-tabs__content) {
  padding: 20px;
}

/* 响应式布局 */
@media (max-width: 1200px) {
  .selector-inputs {
    gap: 12px;
  }

  .selector-select {
    width: 130px;
  }

  .process-select {
    width: 180px;
  }
}

@media (max-width: 992px) {
  .selector-bar {
    flex-direction: column;
    align-items: flex-start;
  }

  .selector-inputs {
    width: 100%;
  }

  .selector-actions {
    width: 100%;
    justify-content: flex-end;
  }
}

@media (max-width: 768px) {
  .selector-item {
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    width: calc(50% - 8px);
  }

  .selector-select,
  .process-select {
    width: 100%;
  }

  :deep(.diagnosis-tabs .el-tabs__item) {
    padding: 0 12px;
    font-size: 12px;
  }
}
</style>
