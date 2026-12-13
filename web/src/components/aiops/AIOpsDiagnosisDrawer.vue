<template>
  <el-drawer
    v-model="drawerStore.visible"
    size="min(960px, 94vw)"
    direction="rtl"
    :with-header="false"
    class="aiops-diagnosis-drawer"
    @closed="handleClosed"
  >
    <div class="drawer-shell">
      <!-- 1. 顶部身份与直达排障操作栏 -->
      <header class="drawer-header">
        <div class="header-top-row">
          <div class="title-group">
            <span class="aiops-brand-pill">
              <el-icon><MagicStick /></el-icon>
              <span>{{ currentScenarioLabel }}</span>
            </span>
            <h3 class="subject-title">{{ subjectTitle }}</h3>
            <span v-if="subjectStatus" class="status-pill" :class="`is-${subjectStatus}`">
              {{ statusText(subjectStatus) }}
            </span>
          </div>
          <el-button circle text class="close-btn" aria-label="关闭抽屉" @click="drawerStore.close()">
            <el-icon :size="18"><Close /></el-icon>
          </el-button>
        </div>

        <div v-if="subjectMetaEntries.length" class="meta-strip">
          <span v-for="[k, v] in subjectMetaEntries" :key="k" class="meta-chip">
            <span class="meta-key">{{ k }}</span>
            <span class="meta-val">{{ v }}</span>
          </span>
        </div>

        <div class="action-toolbar">
          <div class="action-left">
            <span v-if="drawerStore.chatOnlyMode" class="chat-only-subhint">
              支持资产与告警检索、APM 调用拓扑与慢链路解包、K8s 日志穿透、数据库诊断及受控只读 SSH 上机核查
            </span>

            <el-select
              v-if="!drawerStore.chatOnlyMode && drawerStore.activeTarget"
              v-model="windowMinutes"
              size="small"
              class="window-select"
              :disabled="loading"
              @change="handleRefresh(false)"
            >
              <el-option :value="15" label="取证窗口：故障前 15 分钟" />
              <el-option :value="45" label="取证窗口：故障前 45 分钟 (推荐)" />
              <el-option :value="120" label="取证窗口：故障前 2 小时" />
              <el-option :value="360" label="取证窗口：故障前 6 小时" />
            </el-select>

            <el-button
              v-if="!drawerStore.chatOnlyMode && drawerStore.activeTarget"
              size="small"
              class="black-action-btn"
              :loading="loading"
              @click="handleRefresh(true)"
            >
              <el-icon style="margin-right: 4px"><Refresh /></el-icon>
              <span>重新取证并研判</span>
            </el-button>
          </div>

          <div class="action-right">
            <el-button
              v-if="drawerStore.chatOnlyMode"
              size="small"
              class="quick-nav-btn"
              @click="navigateRoute('/monitor/aiops?tab=chat')"
            >
              <span>打开完整智能研判工作台 ↗</span>
            </el-button>
            <template v-else>
              <template v-for="(act, idx) in quickActions" :key="idx">
                <el-button
                  v-if="act.type === 'webssh' && act.hostId"
                  size="small"
                  class="quick-nav-btn"
                  @click="openWebSSH(act.hostId, act.hostName, act.hostIp)"
                >
                  <el-icon style="margin-right: 4px"><Monitor /></el-icon>
                  <span>{{ act.label }} ↗</span>
                </el-button>
                <el-button
                  v-else-if="act.routePath"
                  size="small"
                  class="quick-nav-btn"
                  @click="navigateRoute(act.routePath)"
                >
                  <span>{{ act.label }} ↗</span>
                </el-button>
              </template>
            </template>
          </div>
        </div>
      </header>

      <!-- 纯交互式调查对话模式（从顶栏「AI 调查」快捷入口唤起） -->
      <div v-if="drawerStore.chatOnlyMode" class="drawer-body is-chat-only">
        <AIOpsChatPanel
          mode="workbench"
          class="drawer-full-chat"
          :anchor-target="drawerStore.activeTarget"
          :initial-prompt="drawerStore.initialChatPrompt"
        />
      </div>

      <!-- 主内容滚动区（五层穿透取证与四维研判模式） -->
      <div v-else ref="scrollBodyRef" class="drawer-body">
        <el-alert
          v-if="errorMsg"
          :title="errorMsg"
          type="warning"
          show-icon
          :closable="false"
          class="mb-12"
        />

        <!-- 2. 全链路穿透拓扑条与五层取证流水线 -->
        <section class="pipeline-card">
          <div class="section-head">
            <div class="section-title-wrap">
              <span class="section-title">五层全链路穿透取证流水线</span>
              <span v-if="bundle" class="cost-tag">并发取证耗时 {{ bundle.totalCostMs }} ms</span>
            </div>
            <span v-if="phaseText" class="live-phase" :class="{ 'is-pulsing': loading }">
              <span class="pulse-dot" />
              {{ phaseText }}
            </span>
          </div>

          <div class="layer-steps-grid">
            <button
              v-for="item in displayLayers"
              :key="item.key"
              type="button"
              class="layer-pill"
              :class="`is-${item.status}`"
              @click="focusLayer(item.key)"
            >
              <div class="layer-pill-top">
                <span class="layer-short">{{ shortLayerCode(item.key) }}</span>
                <span class="layer-badge">{{ layerStatusLabel(item.status) }}</span>
              </div>
              <div class="layer-pill-name">{{ shortLayerName(item.key) }}</div>
              <div class="layer-pill-count">
                {{ item.factCount }} 项事实 · {{ item.durationMs }}ms
              </div>
            </button>
          </div>

          <!-- 穿透解析拓扑链 -->
          <div v-if="bundle?.topologyChain?.length" class="topology-chain">
            <span class="topo-label">穿透拓扑路径：</span>
            <div class="topo-nodes">
              <template v-for="(node, idx) in bundle.topologyChain" :key="node.id + idx">
                <div
                  class="topo-node"
                  :class="`is-${node.status}`"
                  @click="node.layer && focusLayer(node.layer)"
                >
                  <span class="topo-role">{{ roleText(node.role) }}</span>
                  <div class="topo-main">
                    <span class="topo-name">{{ node.name }}</span>
                    <span v-if="node.subtitle" class="topo-sub">{{ node.subtitle }}</span>
                  </div>
                </div>
                <span v-if="idx < bundle.topologyChain.length - 1" class="topo-arrow">→</span>
              </template>
            </div>
          </div>
        </section>

        <!-- 3. 历史同指纹真实案例命中提示 -->
        <section v-if="bundle?.matchedCases?.length" class="matched-case-banner">
          <div class="case-banner-head">
            <el-icon><CollectionTag /></el-icon>
            <span>命中 {{ bundle.matchedCases.length }} 条已验证历史排障案例（Case Memory）</span>
          </div>
          <div v-for="mc in bundle.matchedCases" :key="mc.id" class="case-banner-item">
            <div class="case-item-top">
              <span class="case-tag">{{ mc.rootCauseCategory }}</span>
              <strong>{{ mc.symptomTitle }}</strong>
              <span class="case-meta">{{ mc.matchReason }} · {{ mc.confirmedBy }} 归档于 {{ mc.createdAt }}</span>
            </div>
            <div class="case-item-body">
              <div><span class="case-k">上次确认根因：</span>{{ mc.confirmedCause }}</div>
              <div><span class="case-k">生效处置措施：</span>{{ mc.resolutionAction }}</div>
            </div>
          </div>
        </section>

        <!-- 4. AI 四维交叉排他研判核心面板 -->
        <section v-if="!drawerStore.contextOnlyMode" class="ai-verdict-section">
          <div class="section-head">
            <div class="section-title-wrap">
              <span class="section-title">AI 四维交叉排他根因研判</span>
              <span v-if="diagnosis?.model" class="model-tag">
                {{ diagnosis.provider }} / {{ diagnosis.model }}
                <template v-if="diagnosis.llmLatencyMs"> · {{ (diagnosis.llmLatencyMs / 1000).toFixed(1) }}s</template>
                <template v-if="diagnosis.cached"> · 命中短期缓存</template>
              </span>
            </div>
            <el-button
              v-if="reasoningStream"
              link
              size="small"
              class="reason-toggle"
              @click="showReasoning = !showReasoning"
            >
              {{ showReasoning ? '收起深度推演链 ▴' : '查看深度推演链 ▾' }}
            </el-button>
          </div>

          <!-- 推理思考流折叠窗 (支持 deepseek-reasoner) -->
          <div v-if="reasoningStream && showReasoning" class="reasoning-box">
            <div class="reasoning-label">模型交叉推理过程（实时流）：</div>
            <pre class="reasoning-pre">{{ reasoningStream }}</pre>
          </div>

          <!-- 未启用大模型时的克制提示 -->
          <div v-if="diagnosis && !diagnosis.modelEnabled && !loading" class="offline-mode-card">
            <div class="offline-title">当前为「本地五层全链路取证模式」（未启用外部或内网大模型）</div>
            <div class="offline-desc">
              下方已为你自动穿透拉齐跨层排障现场证据。如需开启 AI 四维交叉排他研判，管理员可前往
              <el-button link type="primary" @click="navigateRoute('/system/config')">系统管理 → 系统配置 → 智能运维配置</el-button>
              一键接入 DeepSeek 或私有化模型。
            </div>
          </div>

          <!-- AI 正在推演骨架态 -->
          <div v-else-if="loading && !result" class="ai-loading-card">
            <el-skeleton :rows="4" animated />
            <div class="ai-loading-hint">
              已就绪五层真实上下文证据，正在执行跨层因果证伪与排他研判（你可先查阅下方原始日志与变更现场）...
            </div>
          </div>

          <!-- 正式结构化四维排他结论 -->
          <template v-if="result">
            <div class="verdict-hero">
              <div class="verdict-badges">
                <span class="cat-badge">{{ result.primaryCategoryText }}</span>
                <span class="conf-badge" :class="`is-${result.confidence}`">
                  置信度：{{ confidenceLabel(result.confidence) }}
                </span>
              </div>
              <p class="verdict-text">{{ result.verdict }}</p>
            </div>

            <!-- 2x2 四维交叉排他矩阵 -->
            <div class="dimension-matrix">
              <div
                v-for="dim in result.dimensionChecks"
                :key="dim.dimension"
                class="dim-card"
                :class="`is-${dim.verdict}`"
              >
                <div class="dim-card-head">
                  <span class="dim-name">{{ dim.label }}</span>
                  <span class="dim-verdict-tag">{{ verdictLabel(dim.verdict) }}</span>
                </div>
                <p class="dim-reason">{{ dim.reason }}</p>
                <div v-if="dim.evidenceIds?.length" class="evidence-anchors">
                  <span class="anchor-prefix">证据锚点：</span>
                  <button
                    v-for="eid in dim.evidenceIds"
                    :key="eid"
                    type="button"
                    class="eid-chip"
                    @click="scrollToEvidence(eid)"
                  >
                    {{ eid }}
                  </button>
                </div>
              </div>
            </div>

            <!-- 因果传导链 -->
            <div v-if="result.causalChain?.length" class="causal-chain-block">
              <div class="sub-block-title">故障因果传导链</div>
              <div class="causal-steps">
                <div v-for="step in result.causalChain" :key="step.step" class="causal-step">
                  <div class="step-index">{{ step.step }}</div>
                  <div class="step-content">
                    <div class="step-stage">
                      <span>{{ step.stage }}</span>
                      <button
                        v-if="step.evidenceId"
                        type="button"
                        class="eid-chip is-mini"
                        @click="scrollToEvidence(step.evidenceId)"
                      >
                        {{ step.evidenceId }}
                      </button>
                    </div>
                    <div class="step-text">{{ step.text }}</div>
                  </div>
                </div>
              </div>
            </div>

            <!-- 根因推断与反证缺口 -->
            <div v-if="result.hypotheses?.length" class="hypotheses-block">
              <div class="sub-block-title">核验推断与下一步建议</div>
              <div v-for="(hyp, hIdx) in result.hypotheses" :key="hIdx" class="hyp-card">
                <div class="hyp-top">
                  <span class="hyp-title">{{ hyp.title }}</span>
                  <span class="conf-badge" :class="`is-${hyp.confidence}`">
                    {{ confidenceLabel(hyp.confidence) }}
                  </span>
                </div>
                <div v-if="hyp.verificationStep" class="hyp-line">
                  <span class="hyp-k">建议核验：</span>{{ hyp.verificationStep }}
                </div>
                <div v-if="hyp.counterOrGap" class="hyp-line is-muted">
                  <span class="hyp-k">待确认点：</span>{{ hyp.counterOrGap }}
                </div>
                <div v-if="hyp.evidenceIds?.length" class="evidence-anchors mt-6">
                  <button
                    v-for="eid in hyp.evidenceIds"
                    :key="eid"
                    type="button"
                    class="eid-chip"
                    @click="scrollToEvidence(eid)"
                  >
                    {{ eid }}
                  </button>
                </div>
              </div>
            </div>

            <!-- AST 校验通过的只读排查命令卡片 -->
            <div v-if="result.recommendedCommands?.length" class="commands-block">
              <div class="sub-block-title">安全只读现场核验命令（已通过语法树白名单校验 · 仅人工确认执行）</div>
              <div v-for="(cmd, cIdx) in result.recommendedCommands" :key="cIdx" class="terminal-cmd-card">
                <div class="cmd-head">
                  <div class="cmd-purpose">
                    <span class="cmd-env">{{ cmd.env === 'k8s' ? 'K8s 只读' : 'Linux 只读' }}</span>
                    <span>{{ cmd.purpose }}</span>
                  </div>
                  <div class="cmd-actions">
                    <el-button link size="small" class="cmd-btn" @click="copyText(cmd.command)">复制命令</el-button>
                    <el-button
                      v-if="cmd.env === 'linux' && primarySSHAction?.hostId"
                      link
                      size="small"
                      class="cmd-btn is-gold"
                      @click="openWebSSH(primarySSHAction.hostId!, primarySSHAction.hostName, primarySSHAction.hostIp, cmd.command)"
                    >
                      带入 WebSSH ↗
                    </el-button>
                  </div>
                </div>
                <pre class="cmd-code">$ {{ cmd.command }}</pre>
              </div>
            </div>
          </template>
        </section>

        <!-- 4.5 继承当前五层现场上下文的交互式深潜追问 -->
        <section v-if="bundle && !loading" class="chat-followup-section">
          <AIOpsChatPanel
            mode="drawer"
            :base-run-id="diagnosis?.runId || 0"
            :anchor-target="drawerStore.activeTarget"
            :anchor-title="bundle.subjectTitle"
          />
        </section>

        <!-- 5. 五层全链路原始证据树 -->
        <section v-if="bundle?.layers?.length" class="raw-evidence-section">
          <div class="section-head">
            <div class="section-title-wrap">
              <span class="section-title">五层全链路现场证据明细</span>
              <span class="cost-tag">共 {{ totalFactCount }} 条结构化观测事实（已自动脱敏敏感凭据）</span>
            </div>
          </div>

          <el-collapse v-model="expandedLayers" class="evidence-collapse">
            <el-collapse-item
              v-for="layer in bundle.layers"
              :key="layer.key"
              :name="layer.key"
              :id="`aiops-layer-${layer.key}`"
            >
              <template #title>
                <div class="collapse-layer-head">
                  <span class="layer-dot" :class="`is-${layer.status}`" />
                  <span class="collapse-layer-title">{{ layer.title }}</span>
                  <span class="layer-status-chip" :class="`is-${layer.status}`">
                    {{ layerStatusLabel(layer.status) }}
                  </span>
                  <span class="collapse-layer-headline">{{ layer.headline }}</span>
                </div>
              </template>

              <div v-if="!layer.facts?.length" class="empty-layer-tip">
                该层无额外明细条目（{{ layer.headline }}）
              </div>

              <div v-else class="fact-list">
                <div
                  v-for="fact in layer.facts"
                  :key="fact.id"
                  :id="`aiops-fact-${fact.id}`"
                  class="fact-card"
                  :class="[`is-${fact.severity}`, { 'is-highlighted': highlightedFactId === fact.id }]"
                >
                  <div class="fact-top">
                    <div class="fact-meta-left">
                      <span class="fact-id">{{ fact.id }}</span>
                      <span class="fact-cat">{{ fact.category }}</span>
                      <span v-if="fact.timestamp" class="fact-time">{{ fact.timestamp }}</span>
                    </div>
                    <el-button
                      v-if="fact.jumpLink?.routePath"
                      size="small"
                      class="fact-jump-btn"
                      @click="navigateRoute(fact.jumpLink.routePath!)"
                    >
                      {{ fact.jumpLink.label }} ↗
                    </el-button>
                  </div>

                  <div class="fact-title">{{ fact.title }}</div>

                  <div v-if="fact.metrics?.length" class="fact-metrics-grid">
                    <div
                      v-for="(m, mIdx) in fact.metrics"
                      :key="mIdx"
                      class="metric-mini-card"
                      :class="`is-${m.state}`"
                    >
                      <span class="m-label">{{ m.label }}</span>
                      <strong class="m-val">{{ m.valueText }}</strong>
                    </div>
                  </div>

                  <div v-if="fact.detailBlock" class="code-block-wrap">
                    <div class="code-toolbar">
                      <span>{{ blockLangLabel(fact.blockLang) }}</span>
                      <el-button link size="small" class="cmd-btn" @click="copyText(fact.detailBlock!)">复制内容</el-button>
                    </div>
                    <pre class="code-pre" :class="`lang-${fact.blockLang || 'text'}`">{{ fact.detailBlock }}</pre>
                  </div>
                </div>
              </div>
            </el-collapse-item>
          </el-collapse>
        </section>
      </div>

      <!-- 6. 底部 10 秒结单归档经验栏 -->
      <footer v-if="bundle && !drawerStore.chatOnlyMode" class="drawer-footer">
        <div v-if="!archiveOpen" class="archive-collapsed-bar">
          <div class="archive-hint">
            <el-icon><CollectionTag /></el-icon>
            <span>已确认本次故障真实原因？花 10 秒归档后，下次同类特征异常将自动提示本次处置经验。</span>
          </div>
          <el-button size="small" class="black-action-btn" @click="openArchiveForm">
            确认根因并归档经验
          </el-button>
        </div>

        <div v-else class="archive-form-box">
          <div class="archive-form-head">
            <strong>归档已验证排障案例（Case Memory）</strong>
            <el-button link size="small" @click="archiveOpen = false">收起</el-button>
          </div>
          <div class="archive-grid">
            <el-select v-model="archiveForm.rootCauseCategory" size="small" placeholder="根因分类">
              <el-option value="config_change" label="配置与发版变更" />
              <el-option value="node_resource" label="节点与宿主机资源瓶颈" />
              <el-option value="network_dependency" label="网络与下游依赖故障" />
              <el-option value="app_runtime" label="应用代码与运行时异常" />
              <el-option value="hardware_storage" label="存储与硬件故障" />
              <el-option value="false_positive" label="监控阈值误报或瞬时毛刺" />
            </el-select>
            <el-input
              v-model="archiveForm.confirmedCause"
              size="small"
              placeholder="真实故障根因（已预填 AI 结论，可按实情修改）"
            />
          </div>
          <div class="archive-row-2">
            <el-input
              v-model="archiveForm.resolutionAction"
              size="small"
              placeholder="实际生效的恢复处置措施（如：回滚 ConfigMap order-config 的 DB_HOST 至 10.0.4.12:3306 后恢复）"
            />
            <el-button size="small" class="black-action-btn" :loading="archiving" @click="submitArchive">
              保存案例
            </el-button>
          </div>
        </div>
      </footer>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Close, CollectionTag, MagicStick, Monitor, Refresh } from '@element-plus/icons-vue'
import {
  archiveAIOpsCase,
  collectAIOpsContext,
  getAIOpsRunDetail,
  streamAIOpsDiagnosis,
  type ContextBundle,
  type DiagnosisResponse,
  type LayerCollectionStatus,
  type LayerKey,
} from '@/api/aiops'
import { launchHostWebSSH, useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import AIOpsChatPanel from './AIOpsChatPanel.vue'

const drawerStore = useAIOpsDrawerStore()
const router = useRouter()

const loading = ref(false)
const phaseText = ref('')
const errorMsg = ref('')
const windowMinutes = ref(45)

const bundle = ref<ContextBundle | null>(null)
const diagnosis = ref<DiagnosisResponse | null>(null)
const reasoningStream = ref('')
const showReasoning = ref(false)
const expandedLayers = ref<string[]>([])
const highlightedFactId = ref('')
const scrollBodyRef = ref<HTMLElement | null>(null)

const layerProgressMap = reactive<
  Record<LayerKey, { status: LayerCollectionStatus; durationMs: number; factCount: number }>
>({
  L1_INSTANCE: { status: 'partial', durationMs: 0, factCount: 0 },
  L2_CHANGE: { status: 'partial', durationMs: 0, factCount: 0 },
  L3_LOG_TRACE: { status: 'partial', durationMs: 0, factCount: 0 },
  L4_INFRA_NODE: { status: 'partial', durationMs: 0, factCount: 0 },
  L5_NET_DEP: { status: 'partial', durationMs: 0, factCount: 0 },
})

const archiveOpen = ref(false)
const archiving = ref(false)
const archiveForm = reactive({
  rootCauseCategory: 'config_change',
  confirmedCause: '',
  resolutionAction: '',
})

let abortCtrl: AbortController | null = null

const orderedLayerKeys: LayerKey[] = [
  'L1_INSTANCE',
  'L2_CHANGE',
  'L3_LOG_TRACE',
  'L4_INFRA_NODE',
  'L5_NET_DEP',
]

const displayLayers = computed(() =>
  orderedLayerKeys.map(key => {
    const found = bundle.value?.layers?.find(l => l.key === key)
    if (found) {
      return {
        key,
        status: found.status,
        durationMs: found.durationMs,
        factCount: found.facts?.length || 0,
      }
    }
    return {
      key,
      status: layerProgressMap[key].status,
      durationMs: layerProgressMap[key].durationMs,
      factCount: layerProgressMap[key].factCount,
    }
  })
)

const result = computed(() => diagnosis.value?.result || null)
const currentScenarioLabel = computed(() =>
  drawerStore.chatOnlyMode ? 'AI 全链路交互式调查' : (bundle.value?.scenarioLabel || 'AI 全链路拓扑穿透研判')
)
const subjectTitle = computed(() =>
  drawerStore.chatOnlyMode ? '跨主机 · K8s · 数据库智能深潜对话' : (bundle.value?.subjectTitle || '正在穿透解析目标拓扑...')
)
const subjectStatus = computed(() => (drawerStore.chatOnlyMode ? '' : (bundle.value?.subjectStatus || '')))
const subjectMetaEntries = computed(() =>
  drawerStore.chatOnlyMode ? [] : Object.entries(bundle.value?.subjectMeta || {})
)
const quickActions = computed(() => bundle.value?.quickActions || [])
const primarySSHAction = computed(() => quickActions.value.find(a => a.type === 'webssh' && a.hostId))
const totalFactCount = computed(() =>
  (bundle.value?.layers || []).reduce((acc, l) => acc + (l.facts?.length || 0), 0)
)

function resetState() {
  errorMsg.value = ''
  bundle.value = null
  diagnosis.value = null
  reasoningStream.value = ''
  showReasoning.value = false
  expandedLayers.value = []
  highlightedFactId.value = ''
  archiveOpen.value = false
  for (const k of orderedLayerKeys) {
    layerProgressMap[k] = { status: 'partial', durationMs: 0, factCount: 0 }
  }
}

function autoExpandAnomalyLayers(b: ContextBundle) {
  const anom = (b.layers || []).filter(l => l.status === 'anomaly').map(l => l.key)
  expandedLayers.value = anom.length ? anom : ['L1_INSTANCE', 'L2_CHANGE']
}

async function startRun(forceRefresh = false) {
  if (abortCtrl) {
    abortCtrl.abort()
    abortCtrl = null
  }
  resetState()
  loading.value = true

  try {
    if (drawerStore.activeHistoryRunId > 0) {
      phaseText.value = '正在加载历史研判快照...'
      const hist = await getAIOpsRunDetail(drawerStore.activeHistoryRunId)
      diagnosis.value = hist
      bundle.value = hist.bundle
      reasoningStream.value = hist.reasoningText || ''
      autoExpandAnomalyLayers(hist.bundle)
      phaseText.value = ''
      return
    }

    if (!drawerStore.activeTarget) return
    const payload = {
      ...drawerStore.activeTarget,
      windowMinutes: windowMinutes.value,
      forceRefresh,
    }

    if (drawerStore.contextOnlyMode) {
      phaseText.value = '正在并发穿透采集 L1~L5 现场证据...'
      const ctxBundle = await collectAIOpsContext(payload)
      bundle.value = ctxBundle
      autoExpandAnomalyLayers(ctxBundle)
      phaseText.value = ''
      return
    }

    abortCtrl = new AbortController()
    phaseText.value = '正在并发穿透采集 L1~L5 现场证据...'

    await streamAIOpsDiagnosis(
      payload,
      {
        onLayerProgress(p) {
          layerProgressMap[p.layer] = {
            status: p.status,
            durationMs: p.durationMs,
            factCount: p.factCount,
          }
        },
        onContextReady(ctxBundle) {
          bundle.value = ctxBundle
          autoExpandAnomalyLayers(ctxBundle)
          phaseText.value = '五层证据已就绪 · AI 正在执行四维交叉排他推演...'
        },
        onReasoningDelta(delta) {
          reasoningStream.value += delta
        },
        onResultReady(res) {
          diagnosis.value = res
          bundle.value = res.bundle
          if (res.reasoningText && !reasoningStream.value) {
            reasoningStream.value = res.reasoningText
          }
          if (res.errorMessage) {
            errorMsg.value = `大模型推理降级（已完整保留五层真实证据）：${res.errorMessage}`
          }
          phaseText.value = ''
        },
        onError(msg) {
          errorMsg.value = msg
          phaseText.value = ''
        },
      },
      abortCtrl.signal
    )
  } catch (err: any) {
    if (err?.name === 'AbortError') return
    errorMsg.value = err?.message || '全链路取证或研判请求失败'
    phaseText.value = ''
  } finally {
    loading.value = false
  }
}

watch(
  () => drawerStore.openNonce,
  () => {
    if (drawerStore.visible) {
      if (drawerStore.chatOnlyMode) {
        if (abortCtrl) {
          abortCtrl.abort()
          abortCtrl = null
        }
        resetState()
        loading.value = false
        phaseText.value = ''
        return
      }
      windowMinutes.value = drawerStore.activeTarget?.windowMinutes || 45
      startRun(false)
    }
  }
)

function handleRefresh(force: boolean) {
  startRun(force)
}

function handleClosed() {
  if (abortCtrl) {
    abortCtrl.abort()
    abortCtrl = null
  }
  loading.value = false
  phaseText.value = ''
}

function focusLayer(key: LayerKey) {
  if (!expandedLayers.value.includes(key)) {
    expandedLayers.value = [...expandedLayers.value, key]
  }
  nextTick(() => {
    const el = document.getElementById(`aiops-layer-${key}`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  })
}

function scrollToEvidence(eid: string) {
  if (!bundle.value) return
  const targetLayer = bundle.value.layers.find(l => l.facts?.some(f => f.id === eid))
  if (targetLayer && !expandedLayers.value.includes(targetLayer.key)) {
    expandedLayers.value = [...expandedLayers.value, targetLayer.key]
  }
  highlightedFactId.value = eid
  nextTick(() => {
    const el = document.getElementById(`aiops-fact-${eid}`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    setTimeout(() => {
      if (highlightedFactId.value === eid) highlightedFactId.value = ''
    }, 2200)
  })
}

function openWebSSH(hostId: number, hostName?: string, hostIp?: string, prefillCommand?: string) {
  launchHostWebSSH({
    hostId,
    hostName,
    hostIp,
    prefillCommand,
    recommendedCommands: result.value?.recommendedCommands || [],
  })
}

function navigateRoute(routePath: string) {
  drawerStore.close()
  router.push(routePath)
}

async function copyText(txt: string) {
  try {
    await navigator.clipboard.writeText(txt)
    ElMessage.success('已复制到剪贴板')
  } catch {
    ElMessage.warning('复制失败，请手动选中复制')
  }
}

function openArchiveForm() {
  archiveForm.rootCauseCategory = result.value?.primaryCategory || 'config_change'
  if (archiveForm.rootCauseCategory === 'unknown') {
    archiveForm.rootCauseCategory = 'config_change'
  }
  archiveForm.confirmedCause = result.value?.verdict || ''
  archiveForm.resolutionAction = ''
  archiveOpen.value = true
}

async function submitArchive() {
  if (!archiveForm.confirmedCause.trim() || !archiveForm.resolutionAction.trim()) {
    ElMessage.warning('请填写已确认的真实根因与实际恢复处置措施')
    return
  }
  archiving.value = true
  try {
    await archiveAIOpsCase({
      runId: diagnosis.value?.runId,
      scenario: bundle.value?.scenario,
      targetScope: bundle.value?.targetScope,
      fingerprint: bundle.value?.fingerprint,
      symptomTitle: bundle.value?.subjectTitle,
      rootCauseCategory: archiveForm.rootCauseCategory,
      confirmedCause: archiveForm.confirmedCause.trim(),
      resolutionAction: archiveForm.resolutionAction.trim(),
    })
    ElMessage.success('排障经验已归档至案例记忆库')
    archiveOpen.value = false
  } finally {
    archiving.value = false
  }
}

function shortLayerCode(k: LayerKey): string {
  return k.split('_')[0]
}

function shortLayerName(k: LayerKey): string {
  const map: Record<LayerKey, string> = {
    L1_INSTANCE: '实例与编排态',
    L2_CHANGE: '配置与变更态',
    L3_LOG_TRACE: '日志与调用链',
    L4_INFRA_NODE: '节点与宿主机',
    L5_NET_DEP: '网络与依赖对账',
  }
  return map[k] || k
}

function layerStatusLabel(s: LayerCollectionStatus): string {
  const map: Record<LayerCollectionStatus, string> = {
    anomaly: '发现异常',
    healthy: '核查正常',
    partial: '部分采集',
    not_configured: '未接入',
    restricted: '权限受限',
    timeout: '采集超时',
  }
  return map[s] || s
}

function statusText(s: string): string {
  const map: Record<string, string> = {
    critical: '严重异常',
    warning: '异常关注',
    healthy: '运行正常',
    unknown: '待核实',
  }
  return map[s] || s
}

function verdictLabel(v: string): string {
  const map: Record<string, string> = {
    confirmed: '已确认主因',
    suspected: '高度疑似',
    ruled_out: '已排除',
    insufficient: '证据不足',
  }
  return map[v] || v
}

function confidenceLabel(c: string): string {
  const map: Record<string, string> = {
    high: '高',
    medium: '中',
    low: '低',
  }
  return map[c] || c
}

function roleText(role: string): string {
  const map: Record<string, string> = {
    upstream: '上游入口',
    pod: '容器实例',
    workload: '工作负载',
    config: '关联配置',
    k8s_node: 'K8s 节点',
    asset_host: '资产宿主机',
    hypervisor: '虚拟化母机',
    site_gateway: '站点网关',
    downstream_db: '下游数据层',
    probe: '拨测监控',
  }
  return map[role] || role
}

function blockLangLabel(lang?: string): string {
  const map: Record<string, string> = {
    log: '崩溃 / 错误日志片段',
    diff: '版本 / 配置变更对比 (Diff)',
    sql: '参数化 SQL 指纹 (已保留真实表列名)',
    yaml: '资源配置片段',
    text: '现场快照输出',
  }
  return map[lang || 'text'] || '证据详情'
}
</script>

<style scoped>
.drawer-shell {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: #f6f8fb;
  color: #0f172a;
}

.drawer-header {
  flex: none;
  padding: 18px 22px 14px;
  background: #ffffff;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.header-top-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  min-width: 0;
}

.aiops-brand-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 10px;
  border-radius: 999px;
  background: #fbf3da;
  border: 1px solid #f0dc9d;
  color: #7c580b;
  font-size: 12px;
  font-weight: 600;
}

.subject-title {
  margin: 0;
  font-size: 17px;
  font-weight: 600;
  color: #0f172a;
}

.status-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}
.status-pill.is-critical { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
.status-pill.is-warning { background: #fffbeb; color: #b45309; border: 1px solid #fde68a; }
.status-pill.is-healthy { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }

.meta-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
}

.meta-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 6px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 12px;
}
.meta-key { color: #64748b; }
.meta-val { color: #0f172a; font-weight: 500; font-variant-numeric: tabular-nums; }

.action-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}
.action-left, .action-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.window-select { width: 225px; }

.black-action-btn {
  background: #111827 !important;
  border-color: #111827 !important;
  color: #ffffff !important;
  border-radius: 7px;
  font-weight: 500;
}
.black-action-btn:hover {
  background: #1f2937 !important;
  border-color: #1f2937 !important;
}

.quick-nav-btn {
  border-radius: 7px;
  font-weight: 500;
}

.drawer-body {
  flex: 1;
  overflow-y: auto;
  padding: 16px 22px 24px;
}

.drawer-body.is-chat-only {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  padding: 14px 18px 18px;
}

.drawer-full-chat {
  flex: 1;
  min-height: 0 !important;
  max-height: none !important;
  height: 100%;
}

.chat-only-subhint {
  font-size: 12px;
  color: #64748b;
}

.chat-followup-section {
  margin-bottom: 14px;
}

.mb-12 { margin-bottom: 12px; }
.mt-6 { margin-top: 6px; }

.pipeline-card,
.ai-verdict-section,
.raw-evidence-section {
  background: #ffffff;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 12px;
  padding: 16px 18px;
  margin-bottom: 14px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
}

.section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}
.section-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}
.section-title {
  font-size: 14px;
  font-weight: 600;
  color: #0f172a;
}
.cost-tag, .model-tag {
  font-size: 12px;
  color: #64748b;
  background: #f1f5f9;
  padding: 2px 8px;
  border-radius: 6px;
  font-variant-numeric: tabular-nums;
}

.live-phase {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: #8c6816;
  font-weight: 500;
}
.pulse-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #d97706;
}
.live-phase.is-pulsing .pulse-dot {
  animation: aiops-pulse 1.2s infinite ease-in-out;
}
@keyframes aiops-pulse {
  0%, 100% { opacity: 0.35; transform: scale(0.9); }
  50% { opacity: 1; transform: scale(1.25); }
}

.layer-steps-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 8px;
}

.layer-pill {
  text-align: left;
  padding: 9px 10px;
  border-radius: 9px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  cursor: pointer;
  transition: all 0.16s ease;
}
.layer-pill:hover { transform: translateY(-1px); box-shadow: 0 2px 6px rgba(15, 23, 42, 0.06); }
.layer-pill.is-anomaly { background: #fef2f2; border-color: #fecaca; }
.layer-pill.is-healthy { background: #f0fdf4; border-color: #bbf7d0; }

.layer-pill-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 4px;
}
.layer-short { font-size: 11px; font-weight: 700; color: #475569; }
.layer-badge { font-size: 11px; font-weight: 600; }
.layer-pill.is-anomaly .layer-badge { color: #b91c1c; }
.layer-pill.is-healthy .layer-badge { color: #15803d; }
.layer-pill-name { font-size: 12.5px; font-weight: 600; color: #0f172a; }
.layer-pill-count { margin-top: 3px; font-size: 11px; color: #64748b; font-variant-numeric: tabular-nums; }

.topology-chain {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px dashed #e2e8f0;
}
.topo-label { font-size: 12px; color: #64748b; font-weight: 500; }
.topo-nodes { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.topo-node {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 8px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  cursor: pointer;
  font-size: 12px;
}
.topo-node.is-critical { border-color: #fca5a5; background: #fef2f2; }
.topo-node.is-warning { border-color: #fcd34d; background: #fffbeb; }
.topo-node.is-healthy { border-color: #bbf7d0; background: #f0fdf4; }
.topo-role { font-size: 11px; color: #64748b; background: rgba(255,255,255,0.75); padding: 1px 5px; border-radius: 4px; }
.topo-main { display: flex; flex-direction: column; line-height: 1.25; }
.topo-name { font-weight: 600; color: #0f172a; }
.topo-sub { font-size: 11px; color: #64748b; }
.topo-arrow { color: #94a3b8; font-weight: 600; }

.matched-case-banner {
  background: #fffdf5;
  border: 1px solid #f0dc9d;
  border-radius: 12px;
  padding: 13px 16px;
  margin-bottom: 14px;
}
.case-banner-head {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: #7c580b;
  margin-bottom: 8px;
}
.case-banner-item {
  padding: 8px 10px;
  background: #ffffff;
  border-radius: 8px;
  border: 1px solid #f3e8c2;
  font-size: 12.5px;
}
.case-banner-item + .case-banner-item { margin-top: 8px; }
.case-item-top { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 4px; }
.case-tag { background: #fbf3da; color: #8c6816; padding: 1px 7px; border-radius: 4px; font-size: 11px; font-weight: 600; }
.case-meta { color: #64748b; font-size: 11.5px; margin-left: auto; }
.case-item-body { color: #334155; line-height: 1.55; }
.case-k { color: #64748b; font-weight: 500; }

.reasoning-box {
  background: #0f172a;
  color: #cbd5e1;
  border-radius: 9px;
  padding: 10px 14px;
  margin-bottom: 12px;
  max-height: 210px;
  overflow-y: auto;
}
.reasoning-label { font-size: 11.5px; color: #94a3b8; margin-bottom: 6px; }
.reasoning-pre { margin: 0; white-space: pre-wrap; font-size: 12px; line-height: 1.55; font-family: 'JetBrains Mono', Consolas, monospace; }

.offline-mode-card, .ai-loading-card {
  padding: 14px;
  border-radius: 10px;
  background: #f8fafc;
  border: 1px dashed #cbd5e1;
}
.offline-title { font-size: 13.5px; font-weight: 600; color: #1e293b; margin-bottom: 4px; }
.offline-desc, .ai-loading-hint { font-size: 12.5px; color: #64748b; line-height: 1.55; margin-top: 8px; }

.verdict-hero {
  padding: 14px 16px;
  border-radius: 10px;
  background: linear-gradient(135deg, #fffdf7 0%, #fef9e7 100%);
  border: 1px solid #eed799;
  margin-bottom: 14px;
}
.verdict-badges { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
.cat-badge {
  padding: 2px 9px;
  border-radius: 6px;
  background: #111827;
  color: #fef3c7;
  font-size: 12px;
  font-weight: 600;
}
.conf-badge {
  padding: 2px 8px;
  border-radius: 6px;
  font-size: 11.5px;
  font-weight: 600;
}
.conf-badge.is-high { background: #dcfce7; color: #166534; }
.conf-badge.is-medium { background: #fef3c7; color: #92400e; }
.conf-badge.is-low { background: #f1f5f9; color: #475569; }
.verdict-text { margin: 0; font-size: 14px; font-weight: 600; line-height: 1.6; color: #0f172a; }

.dimension-matrix {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-bottom: 14px;
}
.dim-card {
  padding: 12px 14px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
}
.dim-card.is-confirmed { background: #fef2f2; border-color: #fecaca; }
.dim-card.is-suspected { background: #fffbeb; border-color: #fde68a; }
.dim-card.is-ruled_out { background: #f0fdf4; border-color: #bbf7d0; }
.dim-card.is-insufficient { background: #f8fafc; border-style: dashed; border-color: #cbd5e1; }

.dim-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}
.dim-name { font-size: 13px; font-weight: 600; color: #0f172a; }
.dim-verdict-tag { font-size: 11.5px; font-weight: 700; padding: 1px 7px; border-radius: 5px; }
.dim-card.is-confirmed .dim-verdict-tag { background: #fee2e2; color: #b91c1c; }
.dim-card.is-suspected .dim-verdict-tag { background: #fef3c7; color: #b45309; }
.dim-card.is-ruled_out .dim-verdict-tag { background: #dcfce7; color: #15803d; }
.dim-card.is-insufficient .dim-verdict-tag { background: #e2e8f0; color: #475569; }

.dim-reason { margin: 0 0 8px; font-size: 12.5px; line-height: 1.55; color: #334155; }

.evidence-anchors { display: flex; align-items: center; flex-wrap: wrap; gap: 5px; }
.anchor-prefix { font-size: 11.5px; color: #64748b; }
.eid-chip {
  padding: 1px 7px;
  border-radius: 5px;
  border: 1px solid #cbd5e1;
  background: #ffffff;
  color: #0f172a;
  font-size: 11.5px;
  font-weight: 600;
  font-family: 'JetBrains Mono', Consolas, monospace;
  cursor: pointer;
  transition: all 0.14s ease;
}
.eid-chip:hover { background: #111827; border-color: #111827; color: #fde68a; }
.eid-chip.is-mini { padding: 0 5px; font-size: 11px; }

.sub-block-title {
  font-size: 13px;
  font-weight: 600;
  color: #1e293b;
  margin: 12px 0 8px;
}

.causal-steps { display: flex; flex-direction: column; gap: 8px; }
.causal-step {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
}
.step-index {
  flex: none;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: #111827;
  color: #ffffff;
  font-size: 12px;
  font-weight: 600;
  display: grid;
  place-items: center;
}
.step-stage { display: flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 600; color: #7c580b; }
.step-text { font-size: 12.5px; color: #1e293b; margin-top: 2px; }

.hyp-card {
  padding: 10px 12px;
  border-radius: 9px;
  border: 1px solid #e2e8f0;
  background: #fcfcfd;
  margin-bottom: 8px;
}
.hyp-top { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 4px; }
.hyp-title { font-size: 13px; font-weight: 600; color: #0f172a; }
.hyp-line { font-size: 12.5px; color: #334155; line-height: 1.55; margin-top: 3px; }
.hyp-line.is-muted { color: #64748b; }
.hyp-k { font-weight: 600; }

.terminal-cmd-card {
  border-radius: 9px;
  overflow: hidden;
  background: #0f172a;
  border: 1px solid #1e293b;
  margin-bottom: 8px;
}
.cmd-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 12px;
  background: #1e293b;
  font-size: 12px;
  color: #cbd5e1;
}
.cmd-purpose { display: flex; align-items: center; gap: 8px; }
.cmd-env {
  padding: 1px 6px;
  border-radius: 4px;
  background: rgba(251, 191, 36, 0.16);
  color: #fbbf24;
  font-size: 11px;
  font-weight: 600;
}
.cmd-btn { color: #94a3b8 !important; font-size: 12px; }
.cmd-btn:hover { color: #ffffff !important; }
.cmd-btn.is-gold { color: #fbbf24 !important; }
.cmd-code {
  margin: 0;
  padding: 9px 12px;
  color: #f8fafc;
  font-size: 12.5px;
  font-family: 'JetBrains Mono', Consolas, monospace;
  overflow-x: auto;
}

.collapse-layer-head {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding-right: 10px;
  min-width: 0;
}
.layer-dot { width: 8px; height: 8px; border-radius: 50%; flex: none; background: #94a3b8; }
.layer-dot.is-anomaly { background: #dc2626; }
.layer-dot.is-healthy { background: #16a34a; }
.collapse-layer-title { font-weight: 600; font-size: 13.5px; color: #0f172a; flex: none; }
.layer-status-chip {
  font-size: 11px;
  padding: 1px 7px;
  border-radius: 999px;
  flex: none;
  background: #f1f5f9;
  color: #475569;
}
.layer-status-chip.is-anomaly { background: #fee2e2; color: #b91c1c; }
.layer-status-chip.is-healthy { background: #dcfce7; color: #15803d; }
.collapse-layer-headline {
  font-size: 12px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.fact-list { display: flex; flex-direction: column; gap: 10px; padding-top: 4px; }
.fact-card {
  padding: 11px 13px;
  border-radius: 9px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  transition: all 0.25s ease;
}
.fact-card.is-critical { border-left: 3px solid #dc2626; background: #fffafa; }
.fact-card.is-warning { border-left: 3px solid #d97706; background: #fffdf7; }
.fact-card.is-normal { border-left: 3px solid #16a34a; }
.fact-card.is-highlighted {
  box-shadow: 0 0 0 3px #f59e0b;
  background: #fef9c3;
}

.fact-top { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 5px; }
.fact-meta-left { display: flex; align-items: center; gap: 7px; }
.fact-id {
  padding: 1px 6px;
  border-radius: 4px;
  background: #111827;
  color: #fde68a;
  font-size: 11px;
  font-weight: 700;
  font-family: 'JetBrains Mono', Consolas, monospace;
}
.fact-cat { font-size: 12px; font-weight: 600; color: #475569; }
.fact-time { font-size: 11.5px; color: #94a3b8; font-variant-numeric: tabular-nums; }
.fact-title { font-size: 13px; color: #0f172a; line-height: 1.55; }

.fact-metrics-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 8px;
  margin-top: 8px;
}
.metric-mini-card {
  padding: 6px 10px;
  border-radius: 7px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  display: flex;
  flex-direction: column;
}
.metric-mini-card.is-critical { border-color: #fca5a5; background: #fef2f2; }
.metric-mini-card.is-elevated { border-color: #fcd34d; background: #fffbeb; }
.m-label { font-size: 11px; color: #64748b; }
.m-val { font-size: 13px; color: #0f172a; font-variant-numeric: tabular-nums; }

.code-block-wrap {
  margin-top: 8px;
  border-radius: 8px;
  overflow: hidden;
  background: #0f172a;
}
.code-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 4px 10px;
  background: #1e293b;
  color: #94a3b8;
  font-size: 11.5px;
}
.code-pre {
  margin: 0;
  padding: 10px 12px;
  max-height: 240px;
  overflow: auto;
  color: #e2e8f0;
  font-size: 12px;
  line-height: 1.55;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: 'JetBrains Mono', Consolas, monospace;
}

.drawer-footer {
  flex: none;
  padding: 12px 22px;
  background: #ffffff;
  border-top: 1px solid var(--el-border-color-lighter);
}
.archive-collapsed-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.archive-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: #475569;
}
.archive-form-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  margin-bottom: 8px;
}
.archive-grid {
  display: grid;
  grid-template-columns: 180px 1fr;
  gap: 8px;
  margin-bottom: 8px;
}
.archive-row-2 {
  display: grid;
  grid-template-columns: 1fr auto;
  gap: 8px;
}

@media (max-width: 760px) {
  .layer-steps-grid { grid-template-columns: repeat(2, 1fr); }
  .dimension-matrix { grid-template-columns: 1fr; }
  .archive-grid { grid-template-columns: 1fr; }
}
</style>
