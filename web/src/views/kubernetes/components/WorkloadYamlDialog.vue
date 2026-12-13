<template>
  <el-dialog
    :model-value="visible"
    :title="dialogTitle"
    :width="dialogWidth"
    :fullscreen="fullscreen"
    :close-on-click-modal="false"
    :lock-scroll="true"
    :before-close="handleBeforeClose"
    class="workload-yaml-dialog"
  >
    <div class="yaml-dialog-shell">
      <el-alert v-if="readonly" title="当前资源为只读权限，可以查看、复制和下载 YAML。" type="info" :closable="false" show-icon />
      <div class="yaml-toolbar">
        <el-radio-group v-model="mode" size="small" :disabled="loading || historyCompareActive">
          <el-radio-button label="view">
            <el-icon><View /></el-icon>
            查看
          </el-radio-button>
          <el-radio-button label="edit" :disabled="readonly">
            <el-icon><Edit /></el-icon>
            编辑
          </el-radio-button>
          <el-radio-button label="diff" :disabled="!yamlDirty && !historyCompareActive">
            <el-icon><Document /></el-icon>
            对比
          </el-radio-button>
        </el-radio-group>

        <div class="yaml-toolbar-actions">
          <el-button size="small" :icon="Refresh" :loading="loading" @click="handleRefreshYaml">
            刷新
          </el-button>
          <el-button size="small" :icon="MagicStick" :disabled="!canEditYaml" @click="handleFormatYaml">
            格式化
          </el-button>
          <el-button size="small" :icon="CopyDocument" :disabled="!yamlContent" @click="handleCopyYaml">
            复制
          </el-button>
          <el-button size="small" :icon="Download" :disabled="!yamlContent" @click="handleDownloadYaml">
            下载
          </el-button>
          <el-button size="small" :icon="Clock" :disabled="!workload || !clusterId" @click="openHistory">
            历史
          </el-button>
          <el-button v-if="historyCompareActive" size="small" type="primary" plain @click="exitHistoryCompare">
            返回当前
          </el-button>
          <el-button size="small" :icon="FullScreen" @click="fullscreen = !fullscreen">
            {{ fullscreen ? '退出全屏' : '全屏' }}
          </el-button>
          <el-checkbox v-if="mode !== 'view'" v-model="syncScroll" size="small">
            同步滚动
          </el-checkbox>
          <template v-if="mode === 'diff'">
            <el-button size="small" :disabled="diffChangeIndexes.length === 0" @click="goToPreviousDiff">
              上一处
            </el-button>
            <el-button size="small" :disabled="diffChangeIndexes.length === 0" @click="goToNextDiff">
              下一处
            </el-button>
          </template>
          <el-button size="small" type="warning" :loading="dryRunning" :disabled="readonly || historyCompareActive || !yamlDirty || validationErrors.length > 0" @click="handleDryRun">
            预检查
          </el-button>
          <el-button size="small" type="primary" :loading="saving" :disabled="saveDisabled" @click="handleSaveYaml">
            保存
          </el-button>
        </div>
      </div>

      <div class="yaml-meta-row">
        <el-tag size="small" effect="plain">{{ workload?.type || '-' }}</el-tag>
        <span>{{ workload?.namespace || '-' }} / {{ workload?.name || '-' }}</span>
        <span v-if="resourceVersion" class="yaml-resource-version">版本 {{ resourceVersion }}</span>
        <span v-if="historyCompareActive" class="yaml-history-compare-dot">历史对比模式</span>
        <span v-if="yamlDirty" class="yaml-dirty-dot">有未保存修改</span>
        <span class="yaml-save-note">当前保存接口仍使用 Merge Patch 语义，删除字段前建议先预检查。</span>
      </div>

      <el-alert
        v-if="serverError"
        type="error"
        :closable="true"
        show-icon
        class="yaml-alert"
        @close="serverError = ''"
      >
        <template #title>
          <span>{{ serverError }}</span>
        </template>
      </el-alert>

      <el-alert
        v-if="dryRunResult"
        :type="dryRunResult.valid ? 'success' : 'error'"
        :closable="true"
        show-icon
        class="yaml-alert"
        @close="dryRunResult = null"
      >
        <template #title>
          <span>{{ dryRunResult.message }}</span>
        </template>
        <div v-if="dryRunResult.rawError" class="yaml-alert-detail">{{ dryRunResult.rawError }}</div>
      </el-alert>

      <div v-if="validationErrors.length > 0" class="yaml-feedback yaml-feedback-error">
        <el-icon><CircleClose /></el-icon>
        <div>
          <div class="yaml-feedback-title">YAML 校验未通过</div>
          <div v-for="item in validationErrors" :key="item" class="yaml-feedback-line">{{ item }}</div>
        </div>
      </div>

      <div v-else-if="riskWarnings.length > 0" class="yaml-feedback yaml-feedback-warning">
        <el-icon><Warning /></el-icon>
        <div>
          <div class="yaml-feedback-title">检测到关键字段变更</div>
          <div v-for="item in riskWarnings" :key="item" class="yaml-feedback-line">{{ item }}</div>
        </div>
      </div>

      <div v-else-if="yamlDirty" class="yaml-feedback yaml-feedback-ok">
        <el-icon><CircleCheck /></el-icon>
        <div>YAML 基础校验通过，可以继续预检查或保存。</div>
      </div>

      <div v-loading="loading" class="yaml-editor-area">
        <template v-if="mode === 'view'">
          <div class="yaml-panel yaml-panel-single">
            <div class="yaml-panel-title">当前 YAML</div>
            <div class="yaml-viewer-shell">
              <div class="yaml-line-numbers">
                <div v-for="line in getLineCount(yamlContent)" :key="line" class="yaml-line-number">{{ line }}</div>
              </div>
              <pre class="yaml-highlighted-code" v-html="highlightYaml(yamlContent)"></pre>
            </div>
          </div>
        </template>

        <template v-else-if="mode === 'edit'">
          <div ref="splitContainerRef" class="yaml-split-editor" :style="splitGridStyle">
            <div class="yaml-panel">
              <div class="yaml-panel-title">原始 YAML</div>
              <div ref="editOriginalScrollRef" class="yaml-viewer-shell" @scroll="handleEditOriginalScroll">
                <div class="yaml-line-numbers">
                  <div v-for="line in getLineCount(originalYamlContent)" :key="line" class="yaml-line-number">{{ line }}</div>
                </div>
                <pre class="yaml-highlighted-code" v-html="highlightYaml(originalYamlContent)"></pre>
              </div>
            </div>
            <div class="yaml-split-resizer" @mousedown="startSplitDrag" @dblclick="resetSplitRatio"></div>
            <div class="yaml-panel">
              <div class="yaml-panel-title">当前编辑</div>
              <div class="yaml-edit-shell">
                <div ref="editLineNumbersRef" class="yaml-line-numbers">
                  <div v-for="line in yamlLineCount" :key="line" class="yaml-line-number">{{ line }}</div>
                </div>
                <div class="yaml-edit-scroll">
                  <pre ref="highlightLayerRef" class="yaml-highlight-layer" v-html="highlightYaml(yamlContent)"></pre>
                  <textarea
                    ref="editTextareaRef"
                    v-model="yamlContent"
                    :readonly="readonly"
                    class="yaml-input-layer"
                    spellcheck="false"
                    placeholder="请输入 YAML 内容"
                    @input="handleYamlInput"
                    @scroll="handleEditorScroll"
                  ></textarea>
                </div>
              </div>
            </div>
          </div>
        </template>

        <template v-else>
          <div ref="splitContainerRef" class="yaml-split-editor yaml-diff-split" :style="splitGridStyle">
            <div class="yaml-panel">
              <div class="yaml-panel-title">原始 YAML</div>
              <div ref="diffLeftScrollRef" class="yaml-diff-pane" @scroll="handleDiffScroll('left')">
                <div v-if="diffRows.length === 0" class="yaml-diff-empty">暂无变更</div>
                <div
                  v-for="(row, index) in diffRows"
                  :key="`left-${index}`"
                  class="yaml-diff-code-row"
                  :class="[getDiffRowClass(row, 'left'), { 'is-current': index === currentDiffRowIndex && row.type !== 'same' }]"
                  :data-diff-index="index"
                >
                  <span class="yaml-diff-line-number">{{ row.leftNumber || '' }}</span>
                  <code v-html="highlightYamlLine(row.leftText || '')"></code>
                </div>
              </div>
            </div>
            <div class="yaml-split-resizer" @mousedown="startSplitDrag" @dblclick="resetSplitRatio"></div>
            <div class="yaml-panel">
              <div class="yaml-panel-title">修改后 YAML</div>
              <div ref="diffRightScrollRef" class="yaml-diff-pane" @scroll="handleDiffScroll('right')">
                <div v-if="diffRows.length === 0" class="yaml-diff-empty">暂无变更</div>
                <div
                  v-for="(row, index) in diffRows"
                  :key="`right-${index}`"
                  class="yaml-diff-code-row"
                  :class="[getDiffRowClass(row, 'right'), { 'is-current': index === currentDiffRowIndex && row.type !== 'same' }]"
                  :data-diff-index="index"
                >
                  <span class="yaml-diff-line-number">{{ row.rightNumber || '' }}</span>
                  <code v-html="highlightYamlLine(row.rightText || '')"></code>
                </div>
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>

    <template #footer>
      <div class="yaml-footer">
        <div class="yaml-footer-status">
          <span v-if="historyCompareActive">正在查看历史变更对比</span>
          <span v-else-if="yamlDirty">已修改 {{ changedLineCount }} 行</span>
          <span v-else>当前 YAML 未修改</span>
        </div>
        <div class="yaml-footer-actions">
          <el-button @click="requestClose">关闭</el-button>
          <el-button type="warning" :loading="dryRunning" :disabled="readonly || historyCompareActive || !yamlDirty || validationErrors.length > 0" @click="handleDryRun">
            预检查
          </el-button>
          <el-button type="primary" :loading="saving" :disabled="saveDisabled" @click="handleSaveYaml">
            保存
          </el-button>
        </div>
      </div>
    </template>

    <el-drawer
      v-model="historyVisible"
      title="YAML 变更历史"
      size="760px"
      append-to-body
      class="yaml-history-drawer"
    >
      <div class="yaml-history-panel">
        <el-table
          v-loading="historyLoading"
          :data="historyItems"
          size="small"
          class="yaml-history-table"
          empty-text="暂无 YAML 变更历史"
        >
          <el-table-column label="时间" width="160">
            <template #default="{ row }">
              {{ formatHistoryTime(row.createdAt) }}
            </template>
          </el-table-column>
          <el-table-column label="操作" width="92">
            <template #default="{ row }">
              <el-tag size="small" :type="getOperationTagType(row.operation)">
                {{ getOperationLabel(row.operation) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作人" min-width="100">
            <template #default="{ row }">
              {{ row.operatorName || `#${row.operatorId || '-'}` }}
            </template>
          </el-table-column>
          <el-table-column label="状态" width="82">
            <template #default="{ row }">
              <el-tag size="small" :type="row.success ? 'success' : 'danger'">
                {{ row.success ? '成功' : '失败' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="摘要" min-width="220">
            <template #default="{ row }">
              <el-tooltip
                v-if="row.diffSummary || row.errorMessage"
                :content="row.diffSummary || row.errorMessage"
                placement="top"
                effect="light"
              >
                <span class="yaml-history-summary">{{ formatHistorySummary(row) }}</span>
              </el-tooltip>
              <span v-else class="yaml-history-empty">-</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="144" fixed="right">
            <template #default="{ row }">
              <el-button link type="primary" :disabled="!row.success" @click="compareHistory(row)">
                对比
              </el-button>
              <el-button
                link
                type="warning"
                :loading="rollbackLoadingId === row.id"
                :disabled="readonly || !row.success"
                @click="rollbackHistory(row)"
              >
                回滚
              </el-button>
            </template>
          </el-table-column>
        </el-table>

        <div class="yaml-history-pagination">
          <el-pagination
            v-model:current-page="historyPage"
            v-model:page-size="historyPageSize"
            layout="total, prev, pager, next"
            :total="historyTotal"
            small
            @current-change="loadHistory"
          />
        </div>
      </div>
    </el-drawer>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import axios from 'axios'
import * as yaml from 'js-yaml'
import {
  Clock,
  CircleCheck,
  CircleClose,
  CopyDocument,
  Document,
  Download,
  Edit,
  FullScreen,
  MagicStick,
  Refresh,
  View,
  Warning
} from '@element-plus/icons-vue'

interface WorkloadYamlTarget {
  name: string
  namespace: string
  type: string
}

interface ValidationResult {
  data: any
  errors: string[]
}

interface DryRunResult {
  valid: boolean
  message: string
  rawError?: string
}

interface WorkloadYamlHistory {
  id: number
  clusterId: number
  namespace: string
  resourceType: string
  resourceName: string
  operation: string
  operatorId?: number
  operatorName?: string
  beforeYaml?: string
  afterYaml?: string
  diffSummary?: string
  resourceVersionBefore?: string
  resourceVersionAfter?: string
  success: boolean
  errorMessage?: string
  createdAt: string
}

type YamlMode = 'view' | 'edit' | 'diff'
type DiffType = 'same' | 'add' | 'delete' | 'change'

interface DiffRow {
  type: DiffType
  leftNumber?: number
  rightNumber?: number
  leftText?: string
  rightText?: string
}

const props = defineProps<{
  visible: boolean
  readonly?: boolean
  clusterId?: number
  workload: WorkloadYamlTarget | null
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'saved'): void
}>()

const loading = ref(false)
const saving = ref(false)
const dryRunning = ref(false)
const fullscreen = ref(false)
const mode = ref<YamlMode>('view')
const originalYamlContent = ref('')
const yamlContent = ref('')
const resourceVersion = ref('')
const serverError = ref('')
const dryRunResult = ref<DryRunResult | null>(null)
const syncScroll = ref(true)
const splitRatio = ref(50)
const currentDiffRowIndex = ref(-1)
const historyVisible = ref(false)
const historyLoading = ref(false)
const historyItems = ref<WorkloadYamlHistory[]>([])
const historyTotal = ref(0)
const historyPage = ref(1)
const historyPageSize = ref(20)
const rollbackLoadingId = ref<number | null>(null)
const historyCompareActive = ref(false)
const historyCompareSnapshot = ref<{ originalYaml: string; yaml: string; resourceVersion: string } | null>(null)

const editTextareaRef = ref<HTMLTextAreaElement | null>(null)
const highlightLayerRef = ref<HTMLElement | null>(null)
const editLineNumbersRef = ref<HTMLElement | null>(null)
const editOriginalScrollRef = ref<HTMLElement | null>(null)
const splitContainerRef = ref<HTMLElement | null>(null)
const diffLeftScrollRef = ref<HTMLElement | null>(null)
const diffRightScrollRef = ref<HTMLElement | null>(null)
let scrollSyncing = false
let splitDragging = false
let disposed = false
let yamlLoadGeneration = 0

const dialogTitle = computed(() => `工作负载 YAML - ${props.workload?.name || ''}`)
const dialogWidth = computed(() => {
  if (fullscreen.value) return undefined
  return mode.value === 'view'
    ? 'min(1180px, calc(100vw - 48px))'
    : 'min(1560px, calc(100vw - 48px))'
})
const yamlDirty = computed(() => !historyCompareActive.value && yamlContent.value !== originalYamlContent.value)
const canEditYaml = computed(() => !props.readonly && mode.value === 'edit' && !!yamlContent.value)
const yamlLineCount = computed(() => Math.max(1, yamlContent.value.split('\n').length))

const validation = computed(() => validateYamlContent(yamlContent.value))
const originalValidation = computed(() => validateYamlContent(originalYamlContent.value, false))
const validationErrors = computed(() => validation.value.errors)
const riskWarnings = computed(() => {
  if (!yamlDirty.value || validationErrors.value.length > 0 || originalValidation.value.errors.length > 0) {
    return []
  }
  return buildRiskWarnings(originalValidation.value.data, validation.value.data)
})
const diffRows = computed(() => buildSideBySideDiff(originalYamlContent.value, yamlContent.value))
const diffChangeIndexes = computed(() => diffRows.value.map((row, index) => row.type !== 'same' ? index : -1).filter(index => index >= 0))
const changedLineCount = computed(() => diffRows.value.filter(row => row.type !== 'same').length)
const saveDisabled = computed(() => {
  return props.readonly || historyCompareActive.value || loading.value || saving.value || !yamlDirty.value || validationErrors.value.length > 0
})
const splitGridStyle = computed(() => ({
  '--yaml-left-ratio': `${splitRatio.value}%`,
  '--yaml-right-ratio': `${100 - splitRatio.value}%`
}))

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      loadYaml()
    } else yamlLoadGeneration++
  }
)

watch(
  () => [props.clusterId, props.workload],
  () => {
    if (props.visible) {
      loadYaml()
    }
  }
)

watch(() => props.readonly, (readonly) => { if (readonly) mode.value = 'view' })
watch(mode, (value) => { if (props.readonly && value === 'edit') mode.value = 'view' })
const mutationIdentity = () => JSON.stringify({ clusterId: props.clusterId, workload: props.workload })

watch(yamlContent, () => {
  serverError.value = ''
  dryRunResult.value = null
  currentDiffRowIndex.value = -1
})

onBeforeUnmount(() => {
  disposed = true
  stopSplitDrag()
})

async function loadYaml() {
  if (!props.workload || !props.clusterId) return

  const generation = ++yamlLoadGeneration, identity = mutationIdentity()
  const isCurrent = () => !disposed && props.visible && generation === yamlLoadGeneration && identity === mutationIdentity()
  originalYamlContent.value = ''
  yamlContent.value = ''
  dryRunning.value = false
  saving.value = false
  rollbackLoadingId.value = null
  historyItems.value = []
  historyTotal.value = 0
  historyVisible.value = false
  loading.value = true
  serverError.value = ''
  dryRunResult.value = null
  resourceVersion.value = ''
  historyCompareActive.value = false
  historyCompareSnapshot.value = null

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml`,
      {
        params: {
          clusterId: props.clusterId,
          type: props.workload.type
        },
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    if (!isCurrent()) return
    const jsonData = response.data.data?.items
    resourceVersion.value = response.data.data?.resourceVersion || ''
    const nextYaml = jsonData
      ? yaml.dump(jsonData, {
          indent: 2,
          lineWidth: -1,
          noRefs: true,
          sortKeys: false
        })
      : ''

    originalYamlContent.value = nextYaml
    yamlContent.value = nextYaml
    mode.value = 'view'
    historyItems.value = []
    historyTotal.value = 0
    await nextTick()
    handleEditorScroll()
  } catch (error: any) {
    if (!isCurrent()) return
    const message = error.response?.data?.message || error.message || '获取 YAML 失败'
    serverError.value = `获取 YAML 失败：${message}`
    ElMessage.error(serverError.value)
  } finally {
    if (isCurrent()) loading.value = false
  }
}

async function handleRefreshYaml() {
  if (yamlDirty.value) {
    const confirmed = await confirmDiscardChanges('当前 YAML 有未保存修改，刷新后修改内容会丢失。是否继续？')
    if (!confirmed) return
  }
  await loadYaml()
}

function handleYamlInput() {
  handleEditorScroll()
}

function handleEditorScroll() {
  const textarea = editTextareaRef.value
  if (!textarea) return

  if (highlightLayerRef.value) {
    highlightLayerRef.value.scrollTop = textarea.scrollTop
    highlightLayerRef.value.scrollLeft = textarea.scrollLeft
  }
  if (editLineNumbersRef.value) {
    editLineNumbersRef.value.scrollTop = textarea.scrollTop
  }
  syncEditScrollFromTextarea(textarea)
}

function syncEditScrollFromTextarea(textarea: HTMLTextAreaElement) {
  if (!syncScroll.value || scrollSyncing || !editOriginalScrollRef.value) return
  scrollSyncing = true
  editOriginalScrollRef.value.scrollTop = textarea.scrollTop
  editOriginalScrollRef.value.scrollLeft = textarea.scrollLeft
  requestAnimationFrame(() => {
    scrollSyncing = false
  })
}

function handleEditOriginalScroll(event: Event) {
  if (!syncScroll.value || scrollSyncing || !editTextareaRef.value) return
  const source = event.target as HTMLElement
  scrollSyncing = true
  editTextareaRef.value.scrollTop = source.scrollTop
  editTextareaRef.value.scrollLeft = source.scrollLeft
  handleEditorScroll()
  requestAnimationFrame(() => {
    scrollSyncing = false
  })
}

function handleDiffScroll(side: 'left' | 'right') {
  if (!syncScroll.value || scrollSyncing) return
  const source = side === 'left' ? diffLeftScrollRef.value : diffRightScrollRef.value
  const target = side === 'left' ? diffRightScrollRef.value : diffLeftScrollRef.value
  if (!source || !target) return

  scrollSyncing = true
  target.scrollTop = source.scrollTop
  target.scrollLeft = source.scrollLeft
  requestAnimationFrame(() => {
    scrollSyncing = false
  })
}

function startSplitDrag(event: MouseEvent) {
  if (!splitContainerRef.value) return
  splitDragging = true
  document.body.classList.add('yaml-split-dragging')
  window.addEventListener('mousemove', handleSplitDrag)
  window.addEventListener('mouseup', stopSplitDrag)
  handleSplitDrag(event)
}

function handleSplitDrag(event: MouseEvent) {
  if (!splitDragging || !splitContainerRef.value) return
  const rect = splitContainerRef.value.getBoundingClientRect()
  if (rect.width <= 0) return
  const ratio = ((event.clientX - rect.left) / rect.width) * 100
  splitRatio.value = Math.min(70, Math.max(30, Math.round(ratio)))
}

function stopSplitDrag() {
  if (!splitDragging) return
  splitDragging = false
  document.body.classList.remove('yaml-split-dragging')
  window.removeEventListener('mousemove', handleSplitDrag)
  window.removeEventListener('mouseup', stopSplitDrag)
}

function resetSplitRatio() {
  splitRatio.value = 50
}

function goToPreviousDiff() {
  if (diffChangeIndexes.value.length === 0) return
  const currentIndex = diffChangeIndexes.value.findIndex(index => index === currentDiffRowIndex.value)
  const previousIndex = currentIndex <= 0 ? diffChangeIndexes.value.length - 1 : currentIndex - 1
  scrollToDiffRow(diffChangeIndexes.value[previousIndex])
}

function goToNextDiff() {
  if (diffChangeIndexes.value.length === 0) return
  const currentIndex = diffChangeIndexes.value.findIndex(index => index === currentDiffRowIndex.value)
  const nextIndex = currentIndex < 0 || currentIndex >= diffChangeIndexes.value.length - 1 ? 0 : currentIndex + 1
  scrollToDiffRow(diffChangeIndexes.value[nextIndex])
}

function scrollToDiffRow(index: number) {
  currentDiffRowIndex.value = index
  const rowHeight = 20
  const top = Math.max(0, index * rowHeight - 80)
  if (diffLeftScrollRef.value) diffLeftScrollRef.value.scrollTop = top
  if (diffRightScrollRef.value) diffRightScrollRef.value.scrollTop = top
}

function getDiffRowClass(row: DiffRow, side: 'left' | 'right') {
  if (row.type === 'change') return 'is-change'
  if (row.type === 'delete') return side === 'left' ? 'is-delete' : 'is-placeholder'
  if (row.type === 'add') return side === 'right' ? 'is-add' : 'is-placeholder'
  return 'is-same'
}

function validateYamlContent(content: string, strictIdentity = true): ValidationResult {
  const errors: string[] = []
  let data: any = null

  if (!content.trim()) {
    return { data, errors: ['YAML 内容不能为空'] }
  }

  try {
    data = yaml.load(content)
  } catch (error: any) {
    const mark = error?.mark
    const position = mark ? `第 ${mark.line + 1} 行，第 ${mark.column + 1} 列` : ''
    return { data, errors: [`YAML 语法错误${position ? `（${position}）` : ''}: ${error.message || error}`] }
  }

  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    errors.push('YAML 顶层必须是 Kubernetes 对象')
    return { data, errors }
  }

  if (!data.apiVersion) errors.push('缺少 apiVersion')
  if (!data.kind) errors.push('缺少 kind')
  if (!data.metadata || typeof data.metadata !== 'object') {
    errors.push('缺少 metadata')
  } else {
    if (!data.metadata.name) {
      errors.push('缺少 metadata.name')
    } else if (strictIdentity && props.workload?.name && data.metadata.name !== props.workload.name) {
      errors.push(`metadata.name 必须为 ${props.workload.name}`)
    }

    if (!data.metadata.namespace) {
      errors.push('缺少 metadata.namespace')
    } else if (strictIdentity && props.workload?.namespace && data.metadata.namespace !== props.workload.namespace) {
      errors.push(`metadata.namespace 必须为 ${props.workload.namespace}`)
    }
  }

  if (strictIdentity && props.workload?.type && data.kind && data.kind !== props.workload.type) {
    errors.push(`kind 必须为 ${props.workload.type}`)
  }

  return { data, errors }
}

function buildRiskWarnings(original: any, current: any): string[] {
  const warnings: string[] = []
  addFieldChange(warnings, original, current, 'spec.replicas', '副本数变化，可能触发扩缩容')
  addFieldChange(warnings, original, current, 'spec.selector', 'selector 变化，多数工作负载创建后不可修改')
  addFieldChange(warnings, original, current, 'spec.template.metadata.labels', 'Pod 模板标签变化，可能影响 selector 匹配')
  addFieldChange(warnings, original, current, 'spec.template.spec.volumes', '卷配置变化，可能影响 Pod 挂载')
  addFieldChange(warnings, original, current, 'spec.template.spec.nodeSelector', 'nodeSelector 变化，会影响调度')
  addFieldChange(warnings, original, current, 'spec.template.spec.affinity', 'affinity 变化，会影响调度')
  addFieldChange(warnings, original, current, 'spec.template.spec.tolerations', 'tolerations 变化，会影响调度')
  addFieldChange(warnings, original, current, 'spec.template.spec.serviceAccountName', 'serviceAccountName 变化，会影响运行权限')

  const originalContainers = normalizeContainers(getByPath(original, 'spec.template.spec.containers'))
  const currentContainers = normalizeContainers(getByPath(current, 'spec.template.spec.containers'))
  const containerNames = Array.from(new Set([...Object.keys(originalContainers), ...Object.keys(currentContainers)]))

  containerNames.forEach((name) => {
    const before = originalContainers[name]
    const after = currentContainers[name]
    if (!before || !after) {
      warnings.push(`容器 ${name} ${before ? '被删除' : '被新增'}，会触发 Pod 模板变化`)
      return
    }
    if (!isSameValue(before.image, after.image)) {
      warnings.push(`容器 ${name} 镜像变化：${before.image || '-'} -> ${after.image || '-'}`)
    }
    if (!isSameValue(before.env, after.env)) {
      warnings.push(`容器 ${name} 环境变量变化，会改变应用运行配置`)
    }
    if (!isSameValue(before.resources, after.resources)) {
      warnings.push(`容器 ${name} 资源 requests/limits 变化`)
    }
    if (!isSameValue(before.ports, after.ports)) {
      warnings.push(`容器 ${name} 端口变化，可能影响服务暴露`)
    }
    if (!isSameValue(before.volumeMounts, after.volumeMounts)) {
      warnings.push(`容器 ${name} volumeMounts 变化，可能影响挂载路径`)
    }
  })

  return warnings
}

function addFieldChange(warnings: string[], original: any, current: any, path: string, message: string) {
  const before = getByPath(original, path)
  const after = getByPath(current, path)
  if (!isSameValue(before, after)) {
    warnings.push(`${path}：${message}`)
  }
}

function normalizeContainers(containers: any): Record<string, any> {
  if (!Array.isArray(containers)) return {}
  return containers.reduce((acc, item, index) => {
    const name = item?.name || `#${index + 1}`
    acc[name] = item || {}
    return acc
  }, {} as Record<string, any>)
}

function getByPath(obj: any, path: string): any {
  return path.split('.').reduce((current, key) => {
    if (current === undefined || current === null) return undefined
    return current[key]
  }, obj)
}

function isSameValue(left: any, right: any): boolean {
  return stableSerialize(left) === stableSerialize(right)
}

function stableSerialize(value: any): string {
  if (value === undefined) return 'undefined'
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  if (Array.isArray(value)) return `[${value.map(stableSerialize).join(',')}]`
  return `{${Object.keys(value).sort().map(key => `${JSON.stringify(key)}:${stableSerialize(value[key])}`).join(',')}}`
}

function handleFormatYaml() {
  if (props.readonly) return
  const result = validateYamlContent(yamlContent.value, false)
  if (result.errors.length > 0) {
    ElMessage.warning(result.errors[0])
    return
  }

  yamlContent.value = yaml.dump(result.data, {
    indent: 2,
    lineWidth: -1,
    noRefs: true,
    sortKeys: false
  })
  nextTick(handleEditorScroll)
}

async function handleCopyYaml() {
  try {
    await navigator.clipboard.writeText(yamlContent.value)
    ElMessage.success('YAML 已复制')
  } catch {
    ElMessage.error('复制失败，请手动复制')
  }
}

function handleDownloadYaml() {
  const filename = `${props.workload?.namespace || 'namespace'}-${props.workload?.type || 'workload'}-${props.workload?.name || 'resource'}.yaml`
  const blob = new Blob([yamlContent.value], { type: 'application/x-yaml;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename.replace(/[^\w.-]+/g, '-')
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

async function handleDryRun() {
  if (disposed || props.readonly || !props.visible) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  if (!props.workload || !props.clusterId) return
  if (validationErrors.value.length > 0) {
    ElMessage.warning(validationErrors.value[0])
    return
  }

  dryRunning.value = true
  dryRunResult.value = null
  serverError.value = ''

  try {
    const result = await requestDryRun(yamlContent.value)
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    dryRunResult.value = result
    ElMessage.success('预检查通过')
  } catch (error: any) {
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    dryRunResult.value = normalizeDryRunError(error)
    ElMessage.error(dryRunResult.value.message)
  } finally {
    if (identity === mutationIdentity() && generation === yamlLoadGeneration) dryRunning.value = false
  }
}

async function requestDryRun(targetYaml: string): Promise<DryRunResult> {
  if (disposed || props.readonly || !props.visible) throw new Error('当前资源为只读权限')
  if (!props.workload || !props.clusterId) {
    throw new Error('缺少工作负载或集群信息')
  }

  const token = localStorage.getItem('token')
  const response = await axios.post(
    `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml/dry-run`,
    {
      clusterId: props.clusterId,
      type: props.workload.type,
      yaml: targetYaml,
      resourceVersion: resourceVersion.value
    },
    {
      headers: { Authorization: `Bearer ${token}` }
    }
  )

  return {
    valid: true,
    message: response.data?.message || response.data?.data?.message || '预检查通过，未修改集群资源'
  }
}

function normalizeDryRunError(error: any): DryRunResult {
  if (error?.valid === false && error.message) return error as DryRunResult
  const data = error.response?.data
  return {
    valid: false,
    message: data?.message || error.message || '预检查失败',
    rawError: data?.data?.rawError || data?.error
  }
}

async function handleSaveYaml() {
  if (disposed || props.readonly || !props.visible) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  if (!props.workload || !props.clusterId) return
  if (validationErrors.value.length > 0) {
    ElMessage.warning(validationErrors.value[0])
    return
  }

  if (riskWarnings.value.length > 0) {
    const confirmed = await confirmRiskSave()
    if (!confirmed) return
  }

  if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
  saving.value = true
  serverError.value = ''

  try {
    const token = localStorage.getItem('token')
    const response = await axios.put(
      `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml`,
      {
        clusterId: props.clusterId,
        type: props.workload.type,
        yaml: yamlContent.value,
        resourceVersion: resourceVersion.value,
        diffSummary: riskWarnings.value
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    const data = response.data?.data || {}
    const nextYaml = data.yaml || yamlContent.value
    originalYamlContent.value = nextYaml
    yamlContent.value = nextYaml
    resourceVersion.value = data.resourceVersion || resourceVersion.value
    ElMessage.success('保存成功')
    emit('saved')
    emit('update:visible', false)
  } catch (error: any) {
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    const message = error.response?.data?.message || error.message || '保存 YAML 失败'
    serverError.value = `保存 YAML 失败：${message}`
    ElMessage.error(serverError.value)
  } finally {
    if (identity === mutationIdentity() && generation === yamlLoadGeneration) saving.value = false
  }
}

async function openHistory() {
  historyVisible.value = true
  historyPage.value = 1
  await loadHistory()
}

async function loadHistory() {
  if (!props.workload || !props.clusterId) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  const isCurrent = () => !disposed && props.visible && identity === mutationIdentity() && generation === yamlLoadGeneration
  historyLoading.value = true

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml/history`,
      {
        params: {
          clusterId: props.clusterId,
          type: props.workload.type,
          page: historyPage.value,
          pageSize: historyPageSize.value
        },
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    if (!isCurrent()) return
    historyItems.value = response.data?.data?.items || []
    historyTotal.value = response.data?.data?.total || 0
  } catch (error: any) {
    if (!isCurrent()) return
    ElMessage.error(error.response?.data?.message || error.message || '加载 YAML 历史失败')
  } finally {
    if (isCurrent()) historyLoading.value = false
  }
}

async function fetchHistoryDetail(id: number): Promise<WorkloadYamlHistory> {
  if (!props.workload || !props.clusterId) {
    throw new Error('缺少工作负载或集群信息')
  }

  const token = localStorage.getItem('token')
  const response = await axios.get(
    `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml/history/${id}`,
    {
      params: {
        clusterId: props.clusterId,
        type: props.workload.type
      },
      headers: { Authorization: `Bearer ${token}` }
    }
  )
  return response.data?.data
}

async function compareHistory(row: WorkloadYamlHistory) {
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  const isCurrent = () => !disposed && props.visible && identity === mutationIdentity() && generation === yamlLoadGeneration
  if (yamlDirty.value) {
    const confirmed = await confirmDiscardChanges('当前 YAML 有未保存修改，对比历史会暂时替换编辑区内容。是否继续？')
    if (!confirmed) return
  }

  if (!isCurrent()) return
  try {
    const detail = await fetchHistoryDetail(row.id)
    if (!isCurrent()) return
    if (!detail?.afterYaml) {
      ElMessage.warning('该历史记录没有可对比的 YAML 内容')
      return
    }
    historyCompareSnapshot.value = {
      originalYaml: originalYamlContent.value,
      yaml: yamlContent.value,
      resourceVersion: resourceVersion.value
    }
    originalYamlContent.value = detail.beforeYaml || ''
    yamlContent.value = detail.afterYaml
    historyCompareActive.value = true
    mode.value = 'diff'
    historyVisible.value = false
    dryRunResult.value = null
    await nextTick()
    scrollToDiffRow(diffChangeIndexes.value[0] ?? 0)
  } catch (error: any) {
    if (!isCurrent()) return
    ElMessage.error(error.response?.data?.message || error.message || '加载历史详情失败')
  }
}

function exitHistoryCompare() {
  const snapshot = historyCompareSnapshot.value
  if (snapshot) {
    originalYamlContent.value = snapshot.originalYaml
    yamlContent.value = snapshot.yaml
    resourceVersion.value = snapshot.resourceVersion
  }
  historyCompareActive.value = false
  historyCompareSnapshot.value = null
  mode.value = 'view'
  dryRunResult.value = null
  nextTick(handleEditorScroll)
}

async function rollbackHistory(row: WorkloadYamlHistory) {
  if (disposed || props.readonly || !props.visible) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  if (!props.workload || !props.clusterId) return
  if (yamlDirty.value) {
    const discardConfirmed = await confirmDiscardChanges('当前 YAML 有未保存修改，回滚会丢弃这些修改。是否继续？')
    if (!discardConfirmed) return
  }

  try {
    const detail = await fetchHistoryDetail(row.id)
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    if (!detail?.afterYaml) {
      ElMessage.warning('该历史记录没有可回滚的 YAML 内容')
      return
    }

    await ElMessageBox.confirm(
      `将先预检查，再把 ${props.workload.namespace}/${props.workload.name} 回滚到历史记录 #${row.id}。是否继续？`,
      '确认回滚',
      {
        type: 'warning',
        confirmButtonText: '预检查并回滚',
        cancelButtonText: '取消'
      }
    )

    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    rollbackLoadingId.value = row.id
    const preflightResult = await requestDryRun(detail.afterYaml)

    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    dryRunResult.value = preflightResult
    const token = localStorage.getItem('token')
    const response = await axios.post(
      `/api/v1/plugins/kubernetes/resources/workloads/${props.workload.namespace}/${props.workload.name}/yaml/rollback`,
      {
        clusterId: props.clusterId,
        type: props.workload.type,
        historyId: row.id,
        resourceVersion: resourceVersion.value
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    const data = response.data?.data || {}
    const nextYaml = data.yaml || detail.afterYaml
    originalYamlContent.value = nextYaml
    yamlContent.value = nextYaml
    resourceVersion.value = data.resourceVersion || resourceVersion.value
    mode.value = 'view'
    historyVisible.value = false
    ElMessage.success('回滚配置已提交，请在工作负载详情确认就绪状态')
    emit('saved')
    await loadHistory()
  } catch (error: any) {
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    if (error === 'cancel' || error === 'close') return
    const result = normalizeDryRunError(error)
    if (result.message !== '预检查失败' || error.response?.data?.code === 409 || error.response?.data?.data?.rawError) {
      dryRunResult.value = result
    }
    ElMessage.error(error.response?.data?.message || error.message || '回滚失败')
  } finally {
    if (identity === mutationIdentity() && generation === yamlLoadGeneration) rollbackLoadingId.value = null
  }
}

function getOperationLabel(operation: string) {
  const labels: Record<string, string> = {
    update: '保存',
    rollback: '回滚',
    'dry-run': '预检查'
  }
  return labels[operation] || operation || '-'
}

function getOperationTagType(operation: string) {
  if (operation === 'rollback') return 'warning'
  if (operation === 'dry-run') return 'info'
  return 'primary'
}

function formatHistoryTime(value: string) {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

function formatHistorySummary(row: WorkloadYamlHistory) {
  const text = row.diffSummary || row.errorMessage || ''
  const firstLine = text.split('\n').find(item => item.trim()) || ''
  return firstLine.length > 42 ? `${firstLine.slice(0, 42)}...` : firstLine || '-'
}

async function confirmRiskSave(): Promise<boolean> {
  const summary = riskWarnings.value.slice(0, 8).map((item, index) => `${index + 1}. ${item}`).join('\n')
  const suffix = riskWarnings.value.length > 8 ? `\n...还有 ${riskWarnings.value.length - 8} 项变更` : ''
  try {
    await ElMessageBox.confirm(
      `本次 YAML 修改包含关键字段变更：\n\n${summary}${suffix}\n\n这些变更可能触发 Pod 重建或滚动更新。是否继续保存？`,
      '保存前确认',
      {
        type: 'warning',
        confirmButtonText: '继续保存',
        cancelButtonText: '返回编辑'
      }
    )
    return true
  } catch {
    return false
  }
}

async function confirmDiscardChanges(message: string): Promise<boolean> {
  try {
    await ElMessageBox.confirm(message, '未保存修改', {
      type: 'warning',
      confirmButtonText: '继续',
      cancelButtonText: '返回编辑'
    })
    return true
  } catch {
    return false
  }
}

async function requestClose(): Promise<boolean> {
  if (yamlDirty.value) {
    const confirmed = await confirmDiscardChanges('当前 YAML 有未保存修改，关闭后修改内容会丢失。是否继续？')
    if (!confirmed) return false
  }
  emit('update:visible', false)
  return true
}

function handleBeforeClose(done: () => void) {
  requestClose().then((closed) => {
    if (closed) done()
  })
}

function highlightYaml(content: string): string {
  return content.split('\n').map(highlightYamlLine).join('\n') || '&nbsp;'
}

function getLineCount(content: string): number {
  return Math.max(1, content.split('\n').length)
}

function highlightYamlLine(line: string): string {
  if (!line) return ''
  const trimmed = line.trim()
  if (trimmed.startsWith('#')) {
    return `<span class="yaml-token-comment">${escapeHtml(line)}</span>`
  }

  const keyMatch = line.match(/^(\s*)(-\s*)?([A-Za-z0-9_.\/-]+)(\s*:\s*)(.*)$/)
  if (keyMatch) {
    const [, indent, dash = '', key, colon, value = ''] = keyMatch
    return `${escapeHtml(indent)}${dash ? `<span class="yaml-token-dash">${escapeHtml(dash)}</span>` : ''}<span class="yaml-token-key">${escapeHtml(key)}</span>${escapeHtml(colon)}${highlightYamlValue(value, key)}`
  }

  const listMatch = line.match(/^(\s*-\s*)(.*)$/)
  if (listMatch) {
    return `<span class="yaml-token-dash">${escapeHtml(listMatch[1])}</span>${highlightYamlValue(listMatch[2] || '')}`
  }

  return escapeHtml(line)
}

function highlightYamlValue(value: string, key = ''): string {
  if (!value) return ''
  const leading = value.match(/^\s*/)?.[0] || ''
  const raw = value.slice(leading.length)
  const commentIndex = raw.indexOf(' #')
  const mainValue = commentIndex >= 0 ? raw.slice(0, commentIndex) : raw
  const comment = commentIndex >= 0 ? raw.slice(commentIndex) : ''
  const trimmed = mainValue.trim()
  let className = 'yaml-token-string'

  if (key === 'image') {
    className = 'yaml-token-image'
  } else if (/^(true|false)$/i.test(trimmed)) {
    className = 'yaml-token-boolean'
  } else if (/^(null|~)$/i.test(trimmed)) {
    className = 'yaml-token-null'
  } else if (/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(trimmed)) {
    className = 'yaml-token-number'
  }

  return `${escapeHtml(leading)}<span class="${className}">${escapeHtml(mainValue)}</span>${comment ? `<span class="yaml-token-comment">${escapeHtml(comment)}</span>` : ''}`
}

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function buildSideBySideDiff(original: string, modified: string): DiffRow[] {
  if (original === modified) return []

  const left = original.split('\n')
  const right = modified.split('\n')
  const lcs = buildLcsTable(left, right)
  const ops: Array<{ type: 'same' | 'delete' | 'add'; text: string; leftNumber?: number; rightNumber?: number }> = []
  let i = 0
  let j = 0

  while (i < left.length && j < right.length) {
    if (left[i] === right[j]) {
      ops.push({ type: 'same', text: left[i], leftNumber: i + 1, rightNumber: j + 1 })
      i++
      j++
    } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
      ops.push({ type: 'delete', text: left[i], leftNumber: i + 1 })
      i++
    } else {
      ops.push({ type: 'add', text: right[j], rightNumber: j + 1 })
      j++
    }
  }
  while (i < left.length) {
    ops.push({ type: 'delete', text: left[i], leftNumber: i + 1 })
    i++
  }
  while (j < right.length) {
    ops.push({ type: 'add', text: right[j], rightNumber: j + 1 })
    j++
  }

  return compactDiffOps(ops)
}

function buildLcsTable(left: string[], right: string[]): number[][] {
  const table = Array.from({ length: left.length + 1 }, () => Array(right.length + 1).fill(0))
  for (let i = left.length - 1; i >= 0; i--) {
    for (let j = right.length - 1; j >= 0; j--) {
      table[i][j] = left[i] === right[j] ? table[i + 1][j + 1] + 1 : Math.max(table[i + 1][j], table[i][j + 1])
    }
  }
  return table
}

function compactDiffOps(ops: Array<{ type: 'same' | 'delete' | 'add'; text: string; leftNumber?: number; rightNumber?: number }>): DiffRow[] {
  const rows: DiffRow[] = []
  let index = 0

  while (index < ops.length) {
    const current = ops[index]
    if (current.type === 'same') {
      rows.push({
        type: 'same',
        leftNumber: current.leftNumber,
        rightNumber: current.rightNumber,
        leftText: current.text,
        rightText: current.text
      })
      index++
      continue
    }

    const deleted: typeof ops = []
    const added: typeof ops = []
    while (ops[index]?.type === 'delete') {
      deleted.push(ops[index])
      index++
    }
    while (ops[index]?.type === 'add') {
      added.push(ops[index])
      index++
    }

    const max = Math.max(deleted.length, added.length)
    for (let offset = 0; offset < max; offset++) {
      const left = deleted[offset]
      const right = added[offset]
      rows.push({
        type: left && right ? 'change' : left ? 'delete' : 'add',
        leftNumber: left?.leftNumber,
        rightNumber: right?.rightNumber,
        leftText: left?.text,
        rightText: right?.text
      })
    }
  }

  return rows
}
</script>

<style scoped>
:global(.el-dialog.workload-yaml-dialog) {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 64px);
  max-height: calc(100vh - 64px);
  margin-top: 32px !important;
  margin-bottom: 32px;
  transition: width 0.18s ease;
}

:global(.el-dialog.workload-yaml-dialog.is-fullscreen) {
  height: 100vh;
  max-height: 100vh;
  margin: 0 !important;
}

:global(.el-dialog.workload-yaml-dialog .el-dialog__header),
:global(.el-dialog.workload-yaml-dialog .el-dialog__footer) {
  flex: 0 0 auto;
}

:global(.el-dialog.workload-yaml-dialog .el-dialog__body) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  overflow: hidden;
  padding: 16px 20px;
}

:global(.yaml-split-dragging) {
  cursor: col-resize;
  user-select: none;
}

.yaml-dialog-shell {
  display: flex;
  flex-direction: column;
  gap: 12px;
  flex: 1;
  min-height: 0;
  width: 100%;
}

.yaml-toolbar,
.yaml-toolbar-actions,
.yaml-footer,
.yaml-footer-actions {
  display: flex;
  align-items: center;
}

.yaml-toolbar {
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}

.yaml-toolbar-actions {
  gap: 8px;
  flex-wrap: wrap;
}

.yaml-meta-row {
  display: flex;
  align-items: center;
  gap: 10px;
  color: #4b5563;
  font-size: 13px;
  flex-wrap: wrap;
}

.yaml-dirty-dot {
  color: #b7791f;
  font-weight: 600;
}

.yaml-resource-version {
  color: #64748b;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.yaml-history-compare-dot {
  color: #2563eb;
  font-weight: 600;
}

.yaml-save-note {
  color: #6b7280;
}

.yaml-alert {
  margin: 0;
}

.yaml-alert-detail {
  margin-top: 6px;
  color: #6b7280;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  white-space: pre-wrap;
}

.yaml-feedback {
  display: flex;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 6px;
  font-size: 13px;
  line-height: 1.5;
}

.yaml-feedback-error {
  color: #991b1b;
  background: #fef2f2;
  border: 1px solid #fecaca;
}

.yaml-feedback-warning {
  color: #92400e;
  background: #fffbeb;
  border: 1px solid #fde68a;
}

.yaml-feedback-ok {
  color: #166534;
  background: #f0fdf4;
  border: 1px solid #bbf7d0;
}

.yaml-feedback-title {
  font-weight: 700;
  margin-bottom: 2px;
}

.yaml-feedback-line {
  word-break: break-word;
}

.yaml-editor-area {
  flex: 1;
  min-height: 0;
  overflow: hidden;
}

.yaml-split-editor {
  display: grid;
  grid-template-columns:
    minmax(260px, var(--yaml-left-ratio))
    8px
    minmax(260px, var(--yaml-right-ratio));
  gap: 0;
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.yaml-split-resizer {
  position: relative;
  cursor: col-resize;
  background: transparent;
}

.yaml-split-resizer::before {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  left: 3px;
  width: 2px;
  background: #d9e2ec;
  border-radius: 999px;
}

.yaml-split-resizer:hover::before {
  background: #409eff;
}

.yaml-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border: 1px solid #d9e2ec;
  border-radius: 8px;
  overflow: hidden;
  background: #ffffff;
}

.yaml-panel-single {
  height: 100%;
  min-height: 0;
}

.yaml-panel-title {
  padding: 10px 12px;
  color: #1f2937;
  font-size: 13px;
  font-weight: 700;
  background: #f8fafc;
  border-bottom: 1px solid #e5e7eb;
}

.yaml-viewer-shell,
.yaml-edit-shell {
  display: flex;
  flex: 1;
  min-height: 0;
  background: #ffffff;
}

.yaml-viewer-shell {
  overflow: auto;
}

.yaml-edit-shell {
  overflow: hidden;
}

.yaml-line-numbers {
  width: 48px;
  flex: 0 0 48px;
  padding: 14px 8px;
  color: #94a3b8;
  text-align: right;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 20px;
  background: #f8fafc;
  border-right: 1px solid #e5e7eb;
  user-select: none;
  overflow: hidden;
  position: sticky;
  left: 0;
  z-index: 2;
  align-self: flex-start;
}

.yaml-line-number {
  height: 20px;
}

.yaml-highlighted-code,
.yaml-highlight-layer,
.yaml-input-layer {
  box-sizing: border-box;
  margin: 0;
  padding: 14px 16px;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 20px;
  letter-spacing: 0;
  tab-size: 2;
  white-space: pre;
}

.yaml-highlighted-code {
  flex: 0 0 auto;
  min-width: max-content;
  min-height: 100%;
  overflow: visible;
  color: #111827;
  background: #ffffff;
}

.yaml-edit-scroll {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: #ffffff;
}

.yaml-highlight-layer,
.yaml-input-layer {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  overflow: auto;
}

.yaml-highlight-layer {
  pointer-events: none;
  color: #111827;
  background: #ffffff;
}

.yaml-input-layer {
  z-index: 1;
  color: transparent;
  -webkit-text-fill-color: transparent;
  caret-color: #111827;
  background: transparent;
  border: 0;
  outline: 0;
  resize: none;
}

.yaml-input-layer::selection {
  background: rgba(96, 165, 250, 0.35);
}

:deep(.yaml-token-key) {
  color: #1d4ed8;
  font-weight: 700;
}

:deep(.yaml-token-string) {
  color: #047857;
}

:deep(.yaml-token-number) {
  color: #7c3aed;
}

:deep(.yaml-token-boolean) {
  color: #c2410c;
  font-weight: 700;
}

:deep(.yaml-token-null) {
  color: #6b7280;
  font-style: italic;
}

:deep(.yaml-token-comment) {
  color: #9ca3af;
}

:deep(.yaml-token-dash) {
  color: #64748b;
}

:deep(.yaml-token-image) {
  color: #0e7490;
  font-weight: 700;
}

.yaml-diff-pane {
  flex: 1;
  overflow: auto;
  min-height: 0;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 20px;
}

.yaml-diff-empty {
  padding: 40px 16px;
  color: #6b7280;
  text-align: center;
}

.yaml-diff-code-row {
  display: flex;
  width: max-content;
  min-width: 100%;
  height: 20px;
  overflow: visible;
  border-bottom: 1px solid #f1f5f9;
}

.yaml-diff-line-number {
  flex: 0 0 48px;
  padding: 0 8px;
  color: #94a3b8;
  text-align: right;
  background: #f8fafc;
  border-right: 1px solid #e5e7eb;
  user-select: none;
  position: sticky;
  left: 0;
  z-index: 2;
}

.yaml-diff-code-row code {
  display: block;
  flex: 0 0 auto;
  min-width: max-content;
  padding: 0 10px;
  white-space: pre;
  overflow: visible;
}

.yaml-diff-code-row.is-add {
  background: #ecfdf5;
}

.yaml-diff-code-row.is-delete {
  background: #fef2f2;
}

.yaml-diff-code-row.is-change {
  background: #fffbeb;
}

.yaml-diff-code-row.is-placeholder {
  background: #fafafa;
}

.yaml-diff-code-row.is-current {
  box-shadow: inset 0 0 0 2px rgba(64, 158, 255, 0.55);
}

.yaml-footer {
  justify-content: space-between;
  gap: 16px;
}

.yaml-footer-status {
  color: #6b7280;
  font-size: 13px;
}

.yaml-footer-actions {
  gap: 8px;
}

.yaml-history-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
}

.yaml-history-table {
  width: 100%;
}

.yaml-history-summary {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  vertical-align: middle;
  white-space: nowrap;
}

.yaml-history-empty {
  color: #94a3b8;
}

.yaml-history-pagination {
  display: flex;
  justify-content: flex-end;
}

@media (max-width: 980px) {
  .yaml-split-editor {
    grid-template-columns: 1fr;
    gap: 12px;
    overflow: auto;
  }

  .yaml-split-resizer {
    display: none;
  }

  .yaml-toolbar {
    align-items: flex-start;
  }

  .yaml-footer {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
