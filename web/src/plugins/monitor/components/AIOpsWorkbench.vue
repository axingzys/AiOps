<template>
  <div class="aiops-workbench-page">
    <!-- 顶部页面栏 -->
    <header class="wb-header">
      <div class="wb-title-block">
        <div class="wb-icon-box">
          <el-icon :size="20"><MagicStick /></el-icon>
        </div>
        <div>
          <h2 class="wb-title">智能研判工作台</h2>
          <p class="wb-subtitle">
            跨容器编排、配置变更、崩溃日志、节点宿主机与数据库的五层上下文自动穿透取证与四维排他研判中心
          </p>
        </div>
      </div>

      <div class="wb-header-right">
        <div class="engine-badge" :class="meta.modelEnabled ? 'is-online' : 'is-local'">
          <span class="engine-dot" />
          <span v-if="meta.modelEnabled">AI 推理已启用：{{ meta.provider }} / {{ meta.model }}</span>
          <span v-else>本地五层取证模式（未启用大模型）</span>
        </div>
        <el-button
          v-if="activeTab !== 'chat'"
          size="default"
          class="primary-chat-jump-btn"
          @click="switchToChatTab"
        >
          <el-icon style="margin-right: 4px"><ChatDotRound /></el-icon>
          AI 调查对话
        </el-button>
        <el-button size="default" :loading="refreshing" @click="refreshAll">
          <el-icon style="margin-right: 4px"><Refresh /></el-icon>
          刷新态势
        </el-button>
      </div>
    </header>

    <!-- 顶部态势指标摘要 (复用 monitor-summary 体系) -->
    <div class="monitor-summary">
      <div class="stat-card">
        <div class="stat-icon stat-icon-danger"><el-icon><WarningFilled /></el-icon></div>
        <div>
          <div class="stat-label">活跃拓扑异常簇</div>
          <div class="stat-value">
            {{ clustersData.clusterCount }}
            <span class="stat-sub">聚合 {{ clustersData.rawIncidentTotal }} 告警</span>
          </div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-warning"><el-icon><Connection /></el-icon></div>
        <div>
          <div class="stat-label">盲区隐患与待复核站点</div>
          <div class="stat-value">
            {{ (clustersData.subHealthTotal || 0) + clustersData.recoveryCheckList.length }}
            <span class="stat-sub">
              亚健康 {{ clustersData.subHealthTotal || 0 }} · 站点 {{ clustersData.recoveryCheckList.length }}
            </span>
          </div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-primary"><el-icon><MagicStick /></el-icon></div>
        <div>
          <div class="stat-label">今日全链路研判</div>
          <div class="stat-value">{{ meta.todayRunCount }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-success"><el-icon><CollectionTag /></el-icon></div>
        <div>
          <div class="stat-label">已沉淀排障经验案例</div>
          <div class="stat-value">{{ meta.caseMemoryCount }}</div>
        </div>
      </div>
    </div>

    <!-- 主内容页签 -->
    <div class="wb-main-card">
      <el-tabs v-model="activeTab" class="wb-tabs" @tab-change="handleTabChange">
        <!-- 页签 1：主动穿透取证 + 实时拓扑事件簇 -->
        <el-tab-pane name="live" label="实时拓扑事件簇与主动研判">
          <div class="live-grid">
            <!-- 左栏：快速选择任意目标发起五层穿透研判 -->
            <aside class="picker-panel">
              <div class="panel-head">
                <span class="panel-title">主动发起五层全链路穿透取证</span>
                <span class="panel-hint">选择任意资源一键自动拉齐跨层现场</span>
              </div>

              <div class="domain-segmented">
                <button
                  v-for="d in domainTabs"
                  :key="d.key"
                  type="button"
                  class="seg-btn"
                  :class="{ active: pickerDomain === d.key }"
                  @click="pickerDomain = d.key"
                >
                  {{ d.label }}
                </button>
              </div>

              <!-- K8s 容器选择器 -->
              <div v-if="pickerDomain === 'k8s'" class="picker-form">
                <div class="field-item">
                  <label>目标集群</label>
                  <el-select
                    v-model="k8sForm.clusterId"
                    placeholder="选择 Kubernetes 集群"
                    filterable
                    style="width: 100%"
                    @change="onClusterChange"
                  >
                    <el-option
                      v-for="cl in meta.k8sClusters"
                      :key="cl.id"
                      :label="cl.name"
                      :value="cl.id"
                    />
                  </el-select>
                </div>

                <div class="field-item">
                  <label>资源层级</label>
                  <el-radio-group v-model="k8sForm.kind" size="small" @change="onK8sKindChange">
                    <el-radio-button value="Pod">Pod 实例</el-radio-button>
                    <el-radio-button value="Deployment">Deployment</el-radio-button>
                  </el-radio-group>
                </div>

                <div class="field-item">
                  <label>命名空间</label>
                  <el-select
                    v-model="k8sForm.namespace"
                    placeholder="选择命名空间"
                    filterable
                    :loading="k8sLoadingNs"
                    style="width: 100%"
                    @change="loadK8sResources"
                  >
                    <el-option v-for="ns in namespaceOptions" :key="ns" :label="ns" :value="ns" />
                  </el-select>
                </div>

                <div class="field-item">
                  <label>{{ k8sForm.kind === 'Pod' ? '目标 Pod (异常优先排前)' : '目标 Deployment' }}</label>
                  <el-select
                    v-model="k8sForm.resourceName"
                    placeholder="选择或输入名称"
                    filterable
                    allow-create
                    :loading="k8sLoadingRes"
                    style="width: 100%"
                  >
                    <el-option
                      v-for="r in k8sResourceOptions"
                      :key="r.name"
                      :label="r.label"
                      :value="r.name"
                    />
                  </el-select>
                </div>
              </div>

              <!-- 主机资产选择器 -->
              <div v-else-if="pickerDomain === 'host'" class="picker-form">
                <div class="field-item">
                  <label>选择纳管主机</label>
                  <el-select
                    v-model="selectedHostId"
                    placeholder="搜索主机名称或 IP"
                    filterable
                    style="width: 100%"
                  >
                    <el-option
                      v-for="h in meta.hosts"
                      :key="h.id"
                      :label="`${h.name} (${h.subtitle || ''}) [${h.status}]`"
                      :value="h.id"
                    />
                  </el-select>
                </div>
              </div>

              <!-- 跨网段站点网关选择器 -->
              <div v-else-if="pickerDomain === 'site'" class="picker-form">
                <div class="field-item">
                  <label>选择跨网段站点网关</label>
                  <el-select
                    v-model="selectedSiteId"
                    placeholder="选择站点网关"
                    filterable
                    style="width: 100%"
                  >
                    <el-option
                      v-for="s in meta.siteGateways"
                      :key="s.id"
                      :label="`${s.name} (${s.status === 'online' ? '在线' : '离线'})`"
                      :value="s.id"
                    />
                  </el-select>
                </div>
              </div>

              <!-- 数据库实例选择器 -->
              <div v-else-if="pickerDomain === 'db'" class="picker-form">
                <div class="field-item">
                  <label>选择数据库实例</label>
                  <el-select
                    v-model="selectedDbId"
                    placeholder="选择数据库实例"
                    filterable
                    style="width: 100%"
                  >
                    <el-option
                      v-for="d in meta.databaseInstances"
                      :key="d.id"
                      :label="`${d.name} (${d.subtitle || ''})`"
                      :value="d.id"
                    />
                  </el-select>
                </div>
              </div>

              <div class="field-item mt-10">
                <label>穿透取证时间窗</label>
                <el-select v-model="pickerWindow" style="width: 100%">
                  <el-option :value="15" label="故障前 15 分钟" />
                  <el-option :value="45" label="故障前 45 分钟 (推荐)" />
                  <el-option :value="120" label="故障前 2 小时" />
                  <el-option :value="360" label="故障前 6 小时" />
                </el-select>
              </div>

              <div class="picker-actions">
                <el-button class="primary-launch-btn" :disabled="!canLaunchPicker" @click="launchFromPicker(false)">
                  <el-icon style="margin-right: 5px"><MagicStick /></el-icon>
                  穿透取证并启动 AI 研判
                </el-button>
                <el-button class="chat-launch-btn" :disabled="!canLaunchPicker" @click="launchPickerIntoChat">
                  <el-icon style="margin-right: 5px"><ChatDotRound /></el-icon>
                  带此目标进入 AI 调查对话
                </el-button>
                <el-button class="secondary-launch-btn" :disabled="!canLaunchPicker" @click="launchFromPicker(true)">
                  仅穿透拉取五层现场证据
                </el-button>
              </div>
            </aside>

            <!-- 右栏：实时拓扑事件簇、站点恢复核查与亚健康主动巡航 -->
            <section class="clusters-panel">
              <div class="panel-head">
                <span class="panel-title">实时拓扑事件簇 & 未告警亚健康隐患主动巡航</span>
                <span class="panel-hint">零侵入在线聚类，无活跃告警时自动识别高水位与采集盲区隐患</span>
              </div>
              <IncidentClusterBoard
                :clusters="clustersData.clusters"
                :recovery-list="clustersData.recoveryCheckList"
                :sub-health-risks="clustersData.subHealthRisks || []"
                :sub-health-total="clustersData.subHealthTotal || 0"
                @ask-chat="launchChatWithPrompt"
              />
            </section>
          </div>
        </el-tab-pane>

        <!-- 页签 1.5：全链路 AI 交互式调查对话 -->
        <el-tab-pane name="chat" label="AI 调查对话">
          <AIOpsChatPanel mode="workbench" :initial-prompt="pendingChatPrompt" />
        </el-tab-pane>

        <!-- 页签 1.8：只读上机 SSH 命令安全审计 -->
        <el-tab-pane name="ssh-audits" label="只读上机命令审计">
          <div class="filter-bar">
            <el-input
              v-model="auditsFilter.keyword"
              placeholder="搜索主机名称、IP、执行命令或操作账号..."
              clearable
              style="width: 320px"
              @keyup.enter="loadSSHAudits(1)"
              @clear="loadSSHAudits(1)"
            />
            <el-button @click="loadSSHAudits(1)">查询</el-button>
          </div>

          <el-table :data="auditsList" v-loading="auditsLoading" border stripe size="small">
            <el-table-column type="expand">
              <template #default="{ row }">
                <div class="audit-expand-box">
                  <div class="audit-expand-label">只读命令回显快照（已自动脱敏 · 最大保留 4KB 预览）：</div>
                  <pre class="audit-expand-pre">{{ row.outputPreview || '（无标准输出或无匹配项）' }}</pre>
                </div>
              </template>
            </el-table-column>
            <el-table-column prop="createdAt" label="执行时间" width="160" />
            <el-table-column prop="username" label="触发用户" width="105" />
            <el-table-column label="目标主机 / 链路" min-width="195" show-overflow-tooltip>
              <template #default="{ row }">
                <span>{{ row.hostName || '—' }} ({{ row.hostIp || ('ID:' + row.hostId) }})</span>
                <el-tag v-if="row.viaSiteGateway" size="small" type="warning" effect="plain" style="margin-left: 6px">
                  网关 {{ row.viaSiteGateway }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="执行只读命令" min-width="240" show-overflow-tooltip>
              <template #default="{ row }">
                <code class="audit-cmd-inline">{{ row.command }}</code>
              </template>
            </el-table-column>
            <el-table-column prop="purpose" label="排查目的" min-width="180" show-overflow-tooltip />
            <el-table-column label="授权方式" width="125">
              <template #default="{ row }">
                <el-tag
                  size="small"
                  :type="row.approvalMode === 'blocked' ? 'danger' : row.approvalMode === 'manual_approved' ? 'success' : 'info'"
                  effect="plain"
                >
                  {{ formatApprovalMode(row.approvalMode) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="返回码 / 耗时" width="130">
              <template #default="{ row }">
                <span v-if="row.errorMessage" class="audit-err-text" :title="row.errorMessage">异常 ({{ row.durationMs }}ms)</span>
                <span v-else>exit={{ row.exitCode }} · {{ row.durationMs }}ms</span>
              </template>
            </el-table-column>
          </el-table>

          <div class="pager-row" v-if="auditsTotal > auditsPageSize">
            <el-pagination
              background
              layout="total, prev, pager, next"
              :total="auditsTotal"
              :page-size="auditsPageSize"
              :current-page="auditsPage"
              @current-change="loadSSHAudits"
            />
          </div>
        </el-tab-pane>

        <!-- 页签 2：历史研判记录 -->
        <el-tab-pane name="runs" label="历史全链路研判记录">
          <div class="filter-bar">
            <el-input
              v-model="runsFilter.keyword"
              placeholder="搜索诊断目标或结论关键词..."
              clearable
              style="width: 280px"
              @keyup.enter="loadRuns(1)"
              @clear="loadRuns(1)"
            />
            <el-select v-model="runsFilter.scenario" placeholder="全部场景" clearable style="width: 200px" @change="loadRuns(1)">
              <el-option value="k8s_pod" label="K8s Pod 全链路研判" />
              <el-option value="k8s_workload" label="K8s 工作负载与应用" />
              <el-option value="k8s_trace" label="K8s 调用链与 APM 拓扑穿透" />
              <el-option value="k8s_node" label="K8s 节点与宿主机穿透" />
              <el-option value="host_incident" label="主机与告警现场研判" />
              <el-option value="site_topology" label="跨网段站点拓扑事件簇" />
              <el-option value="database_diagnosis" label="数据库与宿主机 IO 联合" />
              <el-option value="task_failure" label="任务失败归因" />
              <el-option value="inspection_summary" label="巡检风险聚类综述" />
            </el-select>
            <el-button @click="loadRuns(1)">查询</el-button>
          </div>

          <el-table :data="runsList" v-loading="runsLoading" border stripe size="small">
            <el-table-column prop="createdAt" label="研判时间" width="160" />
            <el-table-column prop="scenarioLabel" label="研判场景" width="175" />
            <el-table-column prop="subjectTitle" label="目标对象" min-width="190" show-overflow-tooltip />
            <el-table-column label="主因定性" width="145">
              <template #default="{ row }">
                <el-tag v-if="row.primaryCategory" size="small" effect="plain">{{ row.categoryLabel }}</el-tag>
                <span v-else class="muted-dash">仅本地取证</span>
              </template>
            </el-table-column>
            <el-table-column prop="verdictSummary" label="核心结论摘要" min-width="260" show-overflow-tooltip />
            <el-table-column label="耗时" width="135">
              <template #default="{ row }">
                <span>{{ row.contextCostMs }}ms / {{ row.llmLatencyMs ? `${(row.llmLatencyMs / 1000).toFixed(1)}s` : '—' }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="operatorName" label="操作人" width="100" />
            <el-table-column label="操作" width="150" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="drawerStore.openHistoryRun(row.id)">
                  查看现场
                </el-button>
                <el-button link type="danger" size="small" @click="handleDeleteRun(row.id)">
                  删除
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="pager-row" v-if="runsTotal > runsPageSize">
            <el-pagination
              background
              layout="total, prev, pager, next"
              :total="runsTotal"
              :page-size="runsPageSize"
              :current-page="runsPage"
              @current-change="loadRuns"
            />
          </div>
        </el-tab-pane>

        <!-- 页签 3：已验证排障案例记忆库 -->
        <el-tab-pane name="cases" label="排障案例记忆库 (Case Memory)">
          <div class="filter-bar">
            <el-input
              v-model="casesFilter.keyword"
              placeholder="搜索故障现象、确认根因或处置措施..."
              clearable
              style="width: 300px"
              @keyup.enter="loadCases(1)"
              @clear="loadCases(1)"
            />
            <el-select v-model="casesFilter.category" placeholder="全部根因分类" clearable style="width: 190px" @change="loadCases(1)">
              <el-option value="config_change" label="配置与发版变更" />
              <el-option value="node_resource" label="节点与宿主机资源瓶颈" />
              <el-option value="network_dependency" label="网络与下游依赖故障" />
              <el-option value="app_runtime" label="应用代码与运行时异常" />
              <el-option value="hardware_storage" label="存储与硬件异常" />
            </el-select>
            <el-button @click="loadCases(1)">查询</el-button>
          </div>

          <el-table :data="casesList" v-loading="casesLoading" border stripe size="small">
            <el-table-column prop="createdAt" label="归档时间" width="155" />
            <el-table-column prop="scenarioLabel" label="适用场景" width="165" />
            <el-table-column prop="symptomTitle" label="故障对象 / 现象" min-width="180" show-overflow-tooltip />
            <el-table-column prop="categoryLabel" label="确认根因分类" width="145" />
            <el-table-column prop="confirmedCause" label="真实故障根因" min-width="230" show-overflow-tooltip />
            <el-table-column prop="resolutionAction" label="生效处置措施" min-width="230" show-overflow-tooltip />
            <el-table-column prop="hitCount" label="命中复用" width="85" align="center" />
            <el-table-column prop="confirmedBy" label="确认人" width="95" />
            <el-table-column label="操作" width="80" fixed="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" @click="handleDeleteCase(row.id)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="pager-row" v-if="casesTotal > casesPageSize">
            <el-pagination
              background
              layout="total, prev, pager, next"
              :total="casesTotal"
              :page-size="casesPageSize"
              :current-page="casesPage"
              @current-change="loadCases"
            />
          </div>
        </el-tab-pane>
      </el-tabs>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ChatDotRound, CollectionTag, Connection, MagicStick, Refresh, WarningFilled } from '@element-plus/icons-vue'
import {
  deleteAIOpsCase,
  deleteAIOpsRun,
  getAIOpsTopologyClusters,
  getAIOpsWorkbenchMeta,
  listAIOpsCases,
  listAIOpsHostCommandAudits,
  listAIOpsRuns,
  type DiagnosisTarget,
  type HostCommandAuditItem,
  type TopologyClustersResponse,
  type WorkbenchMetaResponse,
} from '@/api/aiops'
import { getDeployments, getNamespaces, getPods } from '@/api/kubernetes'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import AIOpsChatPanel from '@/components/aiops/AIOpsChatPanel.vue'
import IncidentClusterBoard from './IncidentClusterBoard.vue'

const drawerStore = useAIOpsDrawerStore()
const route = useRoute()

const activeTab = ref('live')
const refreshing = ref(false)
const pendingChatPrompt = ref('')

const meta = reactive<WorkbenchMetaResponse>({
  modelEnabled: false,
  provider: 'deepseek',
  model: 'deepseek-chat',
  enableStreaming: true,
  activeClusterCount: 0,
  rawIncidentTotal: 0,
  recoverySiteCount: 0,
  todayRunCount: 0,
  caseMemoryCount: 0,
  k8sClusters: [],
  hosts: [],
  siteGateways: [],
  databaseInstances: [],
})

const clustersData = reactive<TopologyClustersResponse>({
  generatedAt: '',
  rawIncidentTotal: 0,
  clusterCount: 0,
  clusters: [],
  recoveryCheckList: [],
  subHealthTotal: 0,
  subHealthRisks: [],
})

const domainTabs = [
  { key: 'k8s', label: 'K8s 容器' },
  { key: 'host', label: '主机资产' },
  { key: 'site', label: '站点网关' },
  { key: 'db', label: '数据库' },
] as const

const pickerDomain = ref<'k8s' | 'host' | 'site' | 'db'>('k8s')
const pickerWindow = ref(45)

const k8sForm = reactive({
  clusterId: undefined as number | undefined,
  kind: 'Pod' as 'Pod' | 'Deployment',
  namespace: 'default',
  resourceName: '',
})
const namespaceOptions = ref<string[]>([])
const k8sResourceOptions = ref<Array<{ name: string; label: string; abnormal: boolean }>>([])
const k8sLoadingNs = ref(false)
const k8sLoadingRes = ref(false)

const selectedHostId = ref<number | undefined>()
const selectedSiteId = ref<number | undefined>()
const selectedDbId = ref<number | undefined>()

const canLaunchPicker = computed(() => {
  if (pickerDomain.value === 'k8s') {
    return Boolean(k8sForm.clusterId && k8sForm.namespace && k8sForm.resourceName.trim())
  }
  if (pickerDomain.value === 'host') return Boolean(selectedHostId.value)
  if (pickerDomain.value === 'site') return Boolean(selectedSiteId.value)
  if (pickerDomain.value === 'db') return Boolean(selectedDbId.value)
  return false
})

async function onClusterChange() {
  if (!k8sForm.clusterId) return
  k8sLoadingNs.value = true
  k8sForm.resourceName = ''
  try {
    const list: any = await getNamespaces(k8sForm.clusterId, { skipErrorMessage: true })
    const names = Array.isArray(list) ? list.map((x: any) => x.name || x).filter(Boolean) : []
    namespaceOptions.value = names
    if (names.length && !names.includes(k8sForm.namespace)) {
      k8sForm.namespace = names.includes('default') ? 'default' : names[0]
    }
    await loadK8sResources()
  } catch {
    namespaceOptions.value = ['default']
  } finally {
    k8sLoadingNs.value = false
  }
}

function onK8sKindChange() {
  k8sForm.resourceName = ''
  loadK8sResources()
}

async function loadK8sResources() {
  if (!k8sForm.clusterId || !k8sForm.namespace) return
  k8sLoadingRes.value = true
  try {
    if (k8sForm.kind === 'Pod') {
      const pods: any = await getPods(k8sForm.clusterId, k8sForm.namespace)
      const items = (Array.isArray(pods) ? pods : []).map((p: any) => {
        const st = p.status || p.phase || ''
        const restarts = Number(p.restarts || p.restartCount || 0)
        const abnormal = st !== 'Running' && st !== 'Succeeded' || restarts > 0
        return {
          name: p.name,
          abnormal,
          label: `${abnormal ? '⚠ ' : ''}${p.name} [${st}${restarts ? ` · 重启${restarts}` : ''}]`,
        }
      })
      items.sort((a, b) => Number(b.abnormal) - Number(a.abnormal))
      k8sResourceOptions.value = items
      if (items.length && !k8sForm.resourceName) {
        k8sForm.resourceName = items[0].name
      }
    } else {
      const deps: any = await getDeployments(k8sForm.clusterId, k8sForm.namespace)
      const items = (Array.isArray(deps) ? deps : []).map((d: any) => {
        const ready = Number(d.readyReplicas ?? 0)
        const total = Number(d.replicas ?? 0)
        const abnormal = ready < total
        return {
          name: d.name,
          abnormal,
          label: `${abnormal ? '⚠ ' : ''}${d.name} [就绪 ${ready}/${total}]`,
        }
      })
      items.sort((a, b) => Number(b.abnormal) - Number(a.abnormal))
      k8sResourceOptions.value = items
      if (items.length && !k8sForm.resourceName) {
        k8sForm.resourceName = items[0].name
      }
    }
  } catch {
    k8sResourceOptions.value = []
  } finally {
    k8sLoadingRes.value = false
  }
}

function launchFromPicker(contextOnly: boolean) {
  let target: DiagnosisTarget | null = null
  if (pickerDomain.value === 'k8s' && k8sForm.clusterId) {
    target = {
      scenario: k8sForm.kind === 'Pod' ? 'k8s_pod' : 'k8s_workload',
      clusterId: k8sForm.clusterId,
      namespace: k8sForm.namespace,
      resourceKind: k8sForm.kind,
      resourceName: k8sForm.resourceName.trim(),
      windowMinutes: pickerWindow.value,
    }
  } else if (pickerDomain.value === 'host' && selectedHostId.value) {
    target = {
      scenario: 'host_incident',
      hostId: selectedHostId.value,
      windowMinutes: pickerWindow.value,
    }
  } else if (pickerDomain.value === 'site' && selectedSiteId.value) {
    target = {
      scenario: 'site_topology',
      siteGatewayId: selectedSiteId.value,
      windowMinutes: pickerWindow.value,
    }
  } else if (pickerDomain.value === 'db' && selectedDbId.value) {
    target = {
      scenario: 'database_diagnosis',
      databaseId: selectedDbId.value,
      windowMinutes: pickerWindow.value,
    }
  }
  if (target) {
    drawerStore.open(target, { contextOnly })
  }
}

function launchChatWithPrompt(prompt: string) {
  pendingChatPrompt.value = ''
  activeTab.value = 'chat'
  setTimeout(() => {
    pendingChatPrompt.value = prompt
  }, 10)
}

function launchPickerIntoChat() {
  let prompt = ''
  if (pickerDomain.value === 'k8s' && k8sForm.clusterId && k8sForm.resourceName.trim()) {
    const cl = meta.k8sClusters.find(c => c.id === k8sForm.clusterId)
    prompt = `请帮我穿透核查 Kubernetes 集群 [${cl?.name || k8sForm.clusterId}] 命名空间 ${k8sForm.namespace} 下的 ${k8sForm.kind} [${k8sForm.resourceName.trim()}] 的运行状态、近期事件与异常日志`
  } else if (pickerDomain.value === 'host' && selectedHostId.value) {
    const h = meta.hosts.find(x => x.id === selectedHostId.value)
    prompt = `请帮我全面检查主机 ${h?.name || ''} (${h?.subtitle || selectedHostId.value}) 的实时资源水位、Top 进程、磁盘分区及是否存在异常服务或容器`
  } else if (pickerDomain.value === 'site' && selectedSiteId.value) {
    const s = meta.siteGateways.find(x => x.id === selectedSiteId.value)
    prompt = `请帮我核查跨网段站点网关 [${s?.name || selectedSiteId.value}] 的在线状态以及下辖所有主机的采集与告警情况`
  } else if (pickerDomain.value === 'db' && selectedDbId.value) {
    const d = meta.databaseInstances.find(x => x.id === selectedDbId.value)
    prompt = `请帮我检查数据库实例 [${d?.name || selectedDbId.value}] (databaseId=${selectedDbId.value}) 当前是否存在锁等待、慢 SQL 或连接异常`
  }
  if (prompt) {
    launchChatWithPrompt(prompt)
  }
}

// Runs history tab
const runsLoading = ref(false)
const runsList = ref<any[]>([])
const runsTotal = ref(0)
const runsPage = ref(1)
const runsPageSize = 15
const runsFilter = reactive({ keyword: '', scenario: '' })

async function loadRuns(page = 1) {
  runsPage.value = page
  runsLoading.value = true
  try {
    const res: any = await listAIOpsRuns({
      page,
      pageSize: runsPageSize,
      keyword: runsFilter.keyword || undefined,
      scenario: runsFilter.scenario || undefined,
    })
    runsList.value = res?.list || res?.data || []
    runsTotal.value = Number(res?.total || 0)
  } finally {
    runsLoading.value = false
  }
}

async function handleDeleteRun(id: number) {
  await ElMessageBox.confirm('确定删除该条历史研判记录？', '删除确认', { type: 'warning' })
  await deleteAIOpsRun(id)
  ElMessage.success('已删除研判记录')
  await loadRuns(runsPage.value)
  await refreshAll()
}

// Case Memories tab
const casesLoading = ref(false)
const casesList = ref<any[]>([])
const casesTotal = ref(0)
const casesPage = ref(1)
const casesPageSize = 15
const casesFilter = reactive({ keyword: '', category: '' })

async function loadCases(page = 1) {
  casesPage.value = page
  casesLoading.value = true
  try {
    const res: any = await listAIOpsCases({
      page,
      pageSize: casesPageSize,
      keyword: casesFilter.keyword || undefined,
      category: casesFilter.category || undefined,
    })
    casesList.value = res?.list || res?.data || []
    casesTotal.value = Number(res?.total || 0)
  } finally {
    casesLoading.value = false
  }
}

async function handleDeleteCase(id: number) {
  await ElMessageBox.confirm('确定删除该条排障案例记忆记录？', '删除确认', { type: 'warning' })
  await deleteAIOpsCase(id)
  ElMessage.success('已删除案例记录')
  await loadCases(casesPage.value)
  await refreshAll()
}

// Host Read-Only SSH Audits tab
const auditsLoading = ref(false)
const auditsList = ref<HostCommandAuditItem[]>([])
const auditsTotal = ref(0)
const auditsPage = ref(1)
const auditsPageSize = 15
const auditsFilter = reactive({ keyword: '' })

async function loadSSHAudits(page = 1) {
  auditsPage.value = page
  auditsLoading.value = true
  try {
    const res: any = await listAIOpsHostCommandAudits({
      page,
      pageSize: auditsPageSize,
      keyword: auditsFilter.keyword || undefined,
    })
    auditsList.value = res?.list || res?.data || []
    auditsTotal.value = Number(res?.total || 0)
  } finally {
    auditsLoading.value = false
  }
}

function formatApprovalMode(mode: string): string {
  const map: Record<string, string> = {
    manual_approved: '人工点击批准',
    session_auto: '会话自动授权',
    blocked: '安全护栏拦截',
  }
  return map[mode] || mode
}

function switchToChatTab() {
  activeTab.value = 'chat'
}

function syncTabFromQuery() {
  const qTab = String(route.query.tab || '')
  if (['live', 'chat', 'ssh-audits', 'runs', 'cases'].includes(qTab)) {
    activeTab.value = qTab
    handleTabChange(qTab)
  }
}

function handleTabChange(name: any) {
  if (name === 'runs') loadRuns(1)
  if (name === 'cases') loadCases(1)
  if (name === 'ssh-audits') loadSSHAudits(1)
}

async function refreshAll() {
  refreshing.value = true
  try {
    const [m, c] = await Promise.all([getAIOpsWorkbenchMeta(), getAIOpsTopologyClusters()])
    Object.assign(meta, m)
    Object.assign(clustersData, c)
    if (!k8sForm.clusterId && meta.k8sClusters.length) {
      k8sForm.clusterId = meta.k8sClusters[0].id
      onClusterChange()
    } else if (!meta.k8sClusters.length && meta.hosts.length && pickerDomain.value === 'k8s') {
      pickerDomain.value = 'host'
    }
    if (!selectedHostId.value && meta.hosts.length) selectedHostId.value = meta.hosts[0].id
    if (!selectedSiteId.value && meta.siteGateways.length) selectedSiteId.value = meta.siteGateways[0].id
    if (!selectedDbId.value && meta.databaseInstances.length) selectedDbId.value = meta.databaseInstances[0].id
  } finally {
    refreshing.value = false
  }
}

watch(
  () => route.query.tab,
  () => {
    syncTabFromQuery()
  }
)

onMounted(() => {
  syncTabFromQuery()
  refreshAll()
})
</script>

<style scoped>
.aiops-workbench-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.wb-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 16px 20px;
  background: #ffffff;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
}
.wb-title-block { display: flex; align-items: center; gap: 14px; }
.wb-icon-box {
  width: 42px;
  height: 42px;
  border-radius: 10px;
  background: #111827;
  color: #fde68a;
  display: grid;
  place-items: center;
}
.wb-title { margin: 0; font-size: 18px; font-weight: 600; color: #0f172a; }
.wb-subtitle { margin: 3px 0 0; font-size: 12.5px; color: #64748b; }

.wb-header-right { display: flex; align-items: center; gap: 10px; }
.engine-badge {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 6px 12px;
  border-radius: 999px;
  font-size: 12.5px;
  font-weight: 500;
}
.engine-badge.is-online { background: #f0fdf4; border: 1px solid #bbf7d0; color: #166534; }
.engine-badge.is-local { background: #f8fafc; border: 1px solid #e2e8f0; color: #475569; }
.engine-dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; }

.stat-sub { font-size: 12px; font-weight: 400; color: #64748b; margin-left: 4px; }

.wb-main-card {
  padding: 14px 20px 20px;
  background: #ffffff;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
}

.live-grid {
  display: grid;
  grid-template-columns: 350px minmax(0, 1fr);
  gap: 18px;
  align-items: start;
}

.picker-panel {
  padding: 16px;
  border-radius: 10px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
}
.clusters-panel { min-width: 0; }

.panel-head { display: flex; flex-direction: column; gap: 2px; margin-bottom: 12px; }
.panel-title { font-size: 14px; font-weight: 600; color: #0f172a; }
.panel-hint { font-size: 12px; color: #64748b; }

.domain-segmented {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 4px;
  padding: 4px;
  border-radius: 8px;
  background: #e2e8f0;
  margin-bottom: 14px;
}
.seg-btn {
  padding: 6px 4px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
}
.seg-btn.active {
  background: #ffffff;
  color: #0f172a;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.picker-form { display: flex; flex-direction: column; gap: 11px; }
.field-item { display: flex; flex-direction: column; gap: 5px; }
.field-item label { font-size: 12px; font-weight: 600; color: #334155; }
.mt-10 { margin-top: 11px; }

.picker-actions {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 16px;
}
.primary-launch-btn {
  width: 100%;
  margin: 0 !important;
  background: #111827 !important;
  border-color: #111827 !important;
  color: #ffffff !important;
  border-radius: 8px;
  font-weight: 600;
}
.primary-launch-btn:hover { background: #1f2937 !important; }
.chat-launch-btn {
  width: 100%;
  margin: 0 !important;
  border-radius: 8px;
  border-color: #ebd594 !important;
  background: #fffcf2 !important;
  color: #7c580b !important;
  font-weight: 600;
}
.chat-launch-btn:hover:not(:disabled) {
  background: #111827 !important;
  border-color: #111827 !important;
  color: #fde68a !important;
}
.secondary-launch-btn {
  width: 100%;
  margin: 0 !important;
  border-radius: 8px;
}

.filter-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}
.pager-row { display: flex; justify-content: flex-end; margin-top: 14px; }
.muted-dash { color: #94a3b8; font-size: 12px; }

.primary-chat-jump-btn {
  background: #111827 !important;
  border-color: #111827 !important;
  color: #fde68a !important;
  font-weight: 600;
}
.primary-chat-jump-btn:hover {
  background: #1f2937 !important;
  border-color: #1f2937 !important;
  color: #fef08a !important;
}

.audit-cmd-inline {
  padding: 2px 6px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}

.audit-err-text {
  color: #dc2626;
  font-weight: 500;
}

.audit-expand-box {
  padding: 10px 16px;
  background: #f8fafc;
}
.audit-expand-label {
  font-size: 12px;
  font-weight: 600;
  color: #475569;
  margin-bottom: 6px;
}
.audit-expand-pre {
  margin: 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: #0f172a;
  color: #e2e8f0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  max-height: 280px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

@media (max-width: 1080px) {
  .live-grid { grid-template-columns: 1fr; }
}
</style>
