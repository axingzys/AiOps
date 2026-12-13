<template>
  <el-dialog
    :model-value="visible"
    :title="dialogTitle"
    :width="dialogWidth"
    :fullscreen="fullscreen"
    :close-on-click-modal="false"
    :lock-scroll="true"
    :before-close="handleBeforeClose"
    class="resource-yaml-dialog"
  >
    <div class="yaml-dialog-shell">
      <div class="yaml-toolbar">
        <el-radio-group v-model="mode" size="small" :disabled="loading || historyCompareActive">
          <el-radio-button label="view"><el-icon><View /></el-icon>查看</el-radio-button>
          <el-radio-button label="edit" :disabled="readonly"><el-icon><Edit /></el-icon>编辑</el-radio-button>
          <el-radio-button label="diff" :disabled="!yamlDirty && !historyCompareActive"><el-icon><Document /></el-icon>对比</el-radio-button>
        </el-radio-group>

        <div class="yaml-toolbar-actions">
          <el-button size="small" :icon="Refresh" :loading="loading" @click="handleRefreshYaml">刷新</el-button>
          <el-button size="small" :icon="MagicStick" :disabled="!canFormat" @click="handleFormatYaml">格式化</el-button>
          <el-button size="small" :icon="CopyDocument" :disabled="!yamlContent" @click="handleCopyYaml">复制</el-button>
          <el-button size="small" :icon="Download" :disabled="!yamlContent" @click="handleDownloadYaml">下载</el-button>
          <el-button size="small" :icon="Clock" :disabled="!targetWithIdentity" @click="openHistory">历史</el-button>
          <el-button v-if="historyCompareActive" size="small" type="primary" plain @click="exitHistoryCompare">返回当前</el-button>
          <el-button size="small" :icon="FullScreen" @click="fullscreen = !fullscreen">{{ fullscreen ? '退出全屏' : '全屏' }}</el-button>
          <el-checkbox v-if="mode !== 'view'" v-model="syncScroll" size="small">同步滚动</el-checkbox>
          <template v-if="mode === 'diff'">
            <el-button size="small" :disabled="diffChangeIndexes.length === 0" @click="goToPreviousDiff">上一处</el-button>
            <el-button size="small" :disabled="diffChangeIndexes.length === 0" @click="goToNextDiff">下一处</el-button>
          </template>
          <el-button size="small" type="warning" :loading="dryRunning" :disabled="dryRunDisabled" @click="handleDryRun">预检查</el-button>
          <el-button size="small" type="primary" :loading="saving" :disabled="saveDisabled" @click="handleSaveYaml">保存</el-button>
        </div>
      </div>

      <el-alert v-if="readonly" title="当前资源为只读权限，可以查看、复制和下载 YAML。" type="info" :closable="false" show-icon />
      <div class="yaml-identity-bar">
        <div class="identity-main">
          <el-tag size="small" effect="plain">{{ target?.kind || '-' }}</el-tag>
          <span>{{ identityText }}</span>
          <el-tag v-if="targetWithIdentity?.sensitive" size="small" type="warning">Sensitive / redacted</el-tag>
        </div>
        <div class="identity-meta">
          <span>Cluster: {{ targetWithIdentity?.clusterId || '-' }}</span>
          <span>API: {{ targetWithIdentity?.apiVersion || '-' }}</span>
          <span>Mode: mergePatch</span>
          <span>ResourceVersion: {{ resourceVersion || '-' }}</span>
          <el-tag size="small" :type="statusTagType">{{ statusText }}</el-tag>
        </div>
      </div>

      <YamlRiskWarnings
        :warnings="riskWarnings"
        :api-warnings="apiWarnings"
        :server-error="serverError"
        :dry-run-message="dryRunResult?.message"
        :dry-run-valid="dryRunResult?.valid"
        :sensitive="targetWithIdentity?.sensitive"
      />

      <div v-if="validationErrors.length > 0" class="yaml-feedback yaml-feedback-error">
        <el-icon><CircleClose /></el-icon>
        <div>
          <div class="yaml-feedback-title">YAML 校验未通过</div>
          <div v-for="item in validationErrors" :key="item" class="yaml-feedback-line">{{ item }}</div>
        </div>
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
          <el-button type="warning" :loading="dryRunning" :disabled="dryRunDisabled" @click="handleDryRun">预检查</el-button>
          <el-button type="primary" :loading="saving" :disabled="saveDisabled" @click="handleSaveYaml">保存</el-button>
        </div>
      </div>
    </template>

    <YamlHistoryDrawer
      v-model:visible="historyVisible"
      :readonly="readonly"
      :loading="historyLoading"
      :items="historyItems"
      :total="historyTotal"
      :page="historyPage"
      :page-size="historyPageSize"
      @page-change="handleHistoryPageChange"
      @compare="compareHistory"
      @rollback="rollbackHistory"
    />
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import * as yaml from 'js-yaml'
import {
  CircleClose,
  Clock,
  CopyDocument,
  Document,
  Download,
  Edit,
  FullScreen,
  MagicStick,
  Refresh,
  View
} from '@element-plus/icons-vue'
import type { ResourceYamlHistory, ResourceYamlTarget } from '@/api/kubernetes'
import { useResourceYaml } from '@/views/kubernetes/composables/useResourceYaml'
import { useYamlDiff, type DiffRow } from '@/views/kubernetes/composables/useYamlDiff'
import YamlHistoryDrawer from './YamlHistoryDrawer.vue'
import YamlRiskWarnings from './YamlRiskWarnings.vue'

type YamlMode = 'view' | 'edit' | 'diff'
type RiskLevel = 'info' | 'warning' | 'danger'

interface ValidationResult {
  data: any
  errors: string[]
}

interface DryRunResult {
  valid: boolean
  message: string
  rawError?: string
}

interface RiskWarning {
  level: RiskLevel
  message: string
}

const props = defineProps<{
  visible: boolean
  readonly?: boolean
  target: ResourceYamlTarget | null
}>()

const emit = defineEmits<{
  (event: 'update:visible', value: boolean): void
  (event: 'saved'): void
}>()

const resourceYaml = useResourceYaml()
const { buildSideBySideDiff } = useYamlDiff()

const loading = ref(false)
const saving = ref(false)
const dryRunning = ref(false)
const fullscreen = ref(false)
const mode = ref<YamlMode>('view')
const originalYamlContent = ref('')
const yamlContent = ref('')
const resourceVersion = ref('')
const uid = ref('')
const redacted = ref(false)
const apiWarnings = ref<string[]>([])
const serverError = ref('')
const dryRunResult = ref<DryRunResult | null>(null)
const syncScroll = ref(true)
const splitRatio = ref(50)
const currentDiffRowIndex = ref(-1)
const historyVisible = ref(false)
const historyLoading = ref(false)
const historyItems = ref<ResourceYamlHistory[]>([])
const historyTotal = ref(0)
const historyPage = ref(1)
const historyPageSize = ref(20)
const rollbackLoadingId = ref<number | null>(null)
const historyCompareActive = ref(false)
const historyCompareSnapshot = ref<{ originalYaml: string; yaml: string; resourceVersion: string; uid: string } | null>(null)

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

const targetWithIdentity = computed<ResourceYamlTarget | null>(() => {
  if (!props.target) return null
  return {
    ...props.target,
    uid: uid.value || props.target.uid,
    resourceVersion: resourceVersion.value || props.target.resourceVersion,
    sensitive: redacted.value || props.target.sensitive
  }
})
const dialogTitle = computed(() => `${props.target?.kind || 'Resource'} YAML - ${props.target?.name || ''}`)
const dialogWidth = computed(() => {
  if (fullscreen.value) return undefined
  return mode.value === 'view'
    ? 'min(1180px, calc(100vw - 48px))'
    : 'min(1560px, calc(100vw - 48px))'
})
const identityText = computed(() => {
  const target = targetWithIdentity.value
  if (!target) return '-'
  return target.namespaced ? `${target.namespace || '-'} / ${target.name}` : target.name
})
const yamlDirty = computed(() => !historyCompareActive.value && yamlContent.value !== originalYamlContent.value)
const canFormat = computed(() => !props.readonly && mode.value === 'edit' && !!yamlContent.value)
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
const statusText = computed(() => {
  if (saving.value) return '保存中'
  if (serverError.value && serverError.value.includes('其他操作修改')) return '保存冲突，需要刷新'
  if (!yamlDirty.value) return '未修改'
  if (dryRunResult.value?.valid) return '预检查通过'
  if (dryRunResult.value && !dryRunResult.value.valid) return '预检查失败'
  return '已修改，未预检查'
})
const statusTagType = computed(() => {
  if (statusText.value.includes('通过')) return 'success'
  if (statusText.value.includes('失败') || statusText.value.includes('冲突')) return 'danger'
  if (statusText.value.includes('已修改')) return 'warning'
  return 'info'
})
const dryRunDisabled = computed(() => props.readonly || historyCompareActive.value || loading.value || dryRunning.value || !yamlDirty.value || validationErrors.value.length > 0)
const saveDisabled = computed(() => props.readonly || historyCompareActive.value || loading.value || saving.value || !yamlDirty.value || validationErrors.value.length > 0 || (dryRunResult.value !== null && dryRunResult.value.valid === false))
const splitGridStyle = computed(() => ({
  '--yaml-left-ratio': `${splitRatio.value}%`,
  '--yaml-right-ratio': `${100 - splitRatio.value}%`
}))

watch(
  () => props.visible,
  (visible) => {
    if (visible) loadYaml()
    else yamlLoadGeneration++
  }
)

watch(
  () => props.target,
  () => {
    if (props.visible) loadYaml()
  }
)

watch(() => props.readonly, (readonly) => { if (readonly) mode.value = 'view' })
watch(mode, (value) => { if (props.readonly && value === 'edit') mode.value = 'view' })
const mutationIdentity = () => JSON.stringify(props.target)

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
  if (!props.target) return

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
  apiWarnings.value = []
  redacted.value = false
  resourceVersion.value = ''
  uid.value = ''
  historyCompareActive.value = false
  historyCompareSnapshot.value = null

  try {
    const data = await resourceYaml.loadYaml(props.target)
    if (!isCurrent()) return
    const nextYaml = data.yaml || ''
    originalYamlContent.value = nextYaml
    yamlContent.value = nextYaml
    resourceVersion.value = data.resourceVersion || data.target?.resourceVersion || ''
    uid.value = data.uid || data.target?.uid || ''
    redacted.value = !!data.redacted || !!data.target?.sensitive
    apiWarnings.value = data.warnings || []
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
  const target = targetWithIdentity.value || props.target

  if (!content.trim()) {
    return { data, errors: ['YAML 内容不能为空'] }
  }
  if (content.split('\n').some((line, index) => index > 0 && line.trim() === '---')) {
    errors.push('第一版不支持多文档 YAML')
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
  } else if (target) {
    if (!data.metadata.name) {
      errors.push('缺少 metadata.name')
    } else if (strictIdentity && data.metadata.name !== target.name) {
      errors.push(`metadata.name 必须为 ${target.name}`)
    }

    if (target.namespaced) {
      if (!data.metadata.namespace) {
        errors.push(`metadata.namespace 必须为 ${target.namespace}`)
      } else if (strictIdentity && data.metadata.namespace !== target.namespace) {
        errors.push(`metadata.namespace 必须为 ${target.namespace}`)
      }
    } else if (data.metadata.namespace) {
      errors.push('集群级资源不能设置 metadata.namespace')
    }
  }
  if (strictIdentity && target?.kind && data.kind && data.kind !== target.kind) {
    errors.push(`kind 必须为 ${target.kind}`)
  }
  if (strictIdentity && target?.apiVersion && data.apiVersion && data.apiVersion !== target.apiVersion) {
    errors.push(`apiVersion 必须为 ${target.apiVersion}`)
  }
  return { data, errors }
}

function buildRiskWarnings(original: any, current: any): RiskWarning[] {
  const target = targetWithIdentity.value || props.target
  const warnings: RiskWarning[] = []
  if (!target) return warnings

  addChange(warnings, original, current, 'metadata.name', '不允许修改资源名称', 'danger')
  addChange(warnings, original, current, 'metadata.namespace', '不允许移动命名空间', 'danger')
  addChange(warnings, original, current, 'metadata.uid', '不允许修改 UID', 'danger')
  addChange(warnings, original, current, 'status', 'status 由 API Server 管理，保存时会忽略', 'info')

  if (target.kind === 'Namespace') {
    addChange(warnings, original, current, 'spec.finalizers', '可能影响命名空间删除流程', 'warning')
    const labels = current?.metadata?.labels || {}
    Object.keys(labels).forEach((key) => {
      if (key.startsWith('pod-security.kubernetes.io/') && !isSameValue(original?.metadata?.labels?.[key], labels[key])) {
        warnings.push({ level: 'warning', message: `${key} 变化，可能影响 Pod Security Admission` })
      }
    })
  }
  if (target.kind === 'Node') {
    addChange(warnings, original, current, 'metadata.labels', '节点标签变化会影响调度、亲和性和平台资源归类', 'warning')
    addChange(warnings, original, current, 'metadata.annotations', '节点注解变化可能影响 CNI、CSI 或运维组件', 'warning')
    addChange(warnings, original, current, 'metadata.finalizers', '节点 finalizers 变化可能影响节点删除流程', 'danger')
    addChange(warnings, original, current, 'spec.taints', '节点污点变化会影响 Pod 调度或驱逐行为', 'warning')
    addChange(warnings, original, current, 'spec.unschedulable', '调度状态变化会影响新 Pod 是否能调度到该节点', 'warning')
    addChange(warnings, original, current, 'spec.podCIDR', 'PodCIDR 通常由控制面管理，修改风险高', 'danger')
    addChange(warnings, original, current, 'spec.podCIDRs', 'PodCIDRs 通常由控制面管理，修改风险高', 'danger')
    addChange(warnings, original, current, 'spec.providerID', 'providerID 变化可能影响云厂商控制器识别节点', 'danger')
  }
  if (target.kind === 'Service') {
    ;['spec.clusterIP', 'spec.clusterIPs', 'spec.ipFamilies', 'spec.ipFamilyPolicy', 'spec.ports', 'spec.type'].forEach((path) => {
      addChange(warnings, original, current, path, `${path} 变化可能影响服务访问或触发不可变字段错误`, 'warning')
    })
  }
  if (target.kind === 'PersistentVolumeClaim') {
    addChange(warnings, original, current, 'spec.storageClassName', 'PVC 绑定后通常不可修改', 'warning')
    addChange(warnings, original, current, 'spec.accessModes', '访问模式变化可能失败', 'warning')
    addChange(warnings, original, current, 'spec.resources.requests.storage', 'PVC 容量变化需要确认，缩容通常不支持', 'warning')
  }
  if (target.kind === 'Role' || target.kind === 'ClusterRole') {
    addChange(warnings, original, current, 'rules', '权限规则变化会影响访问范围', 'danger')
  }
  if (target.kind === 'RoleBinding' || target.kind === 'ClusterRoleBinding') {
    addChange(warnings, original, current, 'roleRef', 'roleRef 创建后不可修改，通常需要删除重建', 'danger')
    addChange(warnings, original, current, 'subjects', '绑定主体变化会影响权限授予对象', 'warning')
  }
  if (target.kind === 'StorageClass') {
    ;['provisioner', 'parameters', 'reclaimPolicy', 'volumeBindingMode'].forEach((path) => {
      addChange(warnings, original, current, path, `${path} 变化会影响存储供给行为`, 'warning')
    })
  }
  if (target.kind === 'PersistentVolume') {
    addChange(warnings, original, current, 'spec.claimRef', 'PV 绑定关系变化风险高', 'warning')
    addChange(warnings, original, current, 'spec.capacity', 'PV 容量变化需要确认', 'warning')
  }
  if (target.kind === 'Secret') {
    addChange(warnings, original, current, 'type', 'Secret 类型变化可能影响引用方', 'warning')
    addChange(warnings, original, current, 'data', 'Secret data 变化只展示 key，不展示 value', 'warning')
    addChange(warnings, original, current, 'stringData', 'Secret stringData 变化只展示 key，不展示 value', 'warning')
  }
  if (target.kind === 'Endpoints') {
    warnings.push({ level: 'warning', message: 'Endpoints 可能被 controller 覆盖，编辑前请确认不是自动管理资源' })
  }

  return warnings
}

function addChange(warnings: RiskWarning[], original: any, current: any, path: string, message: string, level: RiskLevel) {
  if (!isSameValue(getByPath(original, path), getByPath(current, path))) {
    warnings.push({ level, message: `${path}：${message}` })
  }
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
  yamlContent.value = yaml.dump(result.data, { indent: 2, lineWidth: -1, noRefs: true, sortKeys: false })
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
  const target = targetWithIdentity.value || props.target
  const filename = `${target?.namespace || 'cluster'}-${target?.kind || 'resource'}-${target?.name || 'resource'}.yaml`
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
  const target = targetWithIdentity.value
  if (!target) return
  if (validationErrors.value.length > 0) {
    ElMessage.warning(validationErrors.value[0])
    return
  }

  dryRunning.value = true
  dryRunResult.value = null
  serverError.value = ''

  try {
    const data = await resourceYaml.dryRunYaml({
      target,
      yaml: yamlContent.value,
      mode: 'mergePatch',
      diffSummary: riskWarnings.value.map(item => item.message)
    })
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    dryRunResult.value = {
      valid: data.valid,
      message: data.message || '预检查通过，未修改集群资源'
    }
    apiWarnings.value = data.warnings || []
    ElMessage.success('预检查通过')
  } catch (error: any) {
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    dryRunResult.value = normalizeDryRunError(error)
    ElMessage.error(dryRunResult.value.message)
  } finally {
    if (identity === mutationIdentity() && generation === yamlLoadGeneration) dryRunning.value = false
  }
}

function normalizeDryRunError(error: any): DryRunResult {
  const data = error.response?.data || error.response?.data?.data
  const payload = error.response?.data?.data
  return {
    valid: false,
    message: data?.message || error.message || '预检查失败',
    rawError: payload?.rawError || data?.error
  }
}

async function handleSaveYaml() {
  if (disposed || props.readonly || !props.visible) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  const target = targetWithIdentity.value
  if (!target) return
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
    const data = await resourceYaml.saveYaml({
      target,
      yaml: yamlContent.value,
      mode: 'mergePatch',
      diffSummary: riskWarnings.value.map(item => item.message)
    })
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    originalYamlContent.value = data.yaml || yamlContent.value
    yamlContent.value = originalYamlContent.value
    resourceVersion.value = data.resourceVersion || resourceVersion.value
    uid.value = data.uid || uid.value
    apiWarnings.value = data.warnings || []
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
  const target = targetWithIdentity.value
  if (!target) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  const isCurrent = () => !disposed && props.visible && identity === mutationIdentity() && generation === yamlLoadGeneration
  historyLoading.value = true
  try {
    const data = await resourceYaml.loadHistory(target, historyPage.value, historyPageSize.value)
    if (!isCurrent()) return
    historyItems.value = data.items || []
    historyTotal.value = data.total || 0
  } catch (error: any) {
    if (!isCurrent()) return
    ElMessage.error(error.response?.data?.message || error.message || '加载 YAML 历史失败')
  } finally {
    if (isCurrent()) historyLoading.value = false
  }
}

function handleHistoryPageChange(page: number) {
  historyPage.value = page
  loadHistory()
}

async function fetchHistoryDetail(id: number): Promise<ResourceYamlHistory> {
  const target = targetWithIdentity.value
  if (!target) throw new Error('缺少资源信息')
  return resourceYaml.loadHistoryDetail(target, id)
}

async function compareHistory(row: ResourceYamlHistory) {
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
      resourceVersion: resourceVersion.value,
      uid: uid.value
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
    uid.value = snapshot.uid
  }
  historyCompareActive.value = false
  historyCompareSnapshot.value = null
  mode.value = 'view'
  dryRunResult.value = null
  nextTick(handleEditorScroll)
}

async function rollbackHistory(row: ResourceYamlHistory) {
  if (disposed || props.readonly || !props.visible) return
  const identity = mutationIdentity(), generation = yamlLoadGeneration
  const target = targetWithIdentity.value
  if (!target) return
  if (target.sensitive || row.redacted) {
    ElMessage.warning('敏感资源第一版不支持回滚')
    return
  }
  if (rollbackLoadingId.value) return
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
      `将先预检查，再把 ${identityText.value} 回滚到该历史版本 #${row.id}。是否继续？`,
      '确认回滚到该历史版本',
      {
        type: 'warning',
        confirmButtonText: '预检查并回滚',
        cancelButtonText: '取消'
      }
    )

    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    rollbackLoadingId.value = row.id
    const data = await resourceYaml.rollbackYaml(target, row.id, resourceVersion.value)
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    originalYamlContent.value = data.yaml || detail.afterYaml
    yamlContent.value = originalYamlContent.value
    resourceVersion.value = data.resourceVersion || resourceVersion.value
    uid.value = data.uid || uid.value
    mode.value = 'view'
    historyVisible.value = false
    ElMessage.success('回滚成功')
    emit('saved')
    await loadHistory()
  } catch (error: any) {
    if (disposed || props.readonly || !props.visible || identity !== mutationIdentity() || generation !== yamlLoadGeneration) return
    if (error === 'cancel' || error === 'close') return
    const message = error.response?.data?.message || error.message || '回滚失败'
    serverError.value = message
    ElMessage.error(message)
  } finally {
    if (identity === mutationIdentity() && generation === yamlLoadGeneration) rollbackLoadingId.value = null
  }
}

async function confirmRiskSave(): Promise<boolean> {
  const dangerCount = riskWarnings.value.filter(item => item.level === 'danger').length
  const summary = riskWarnings.value.slice(0, 8).map((item, index) => `${index + 1}. [${item.level}] ${item.message}`).join('\n')
  const suffix = riskWarnings.value.length > 8 ? `\n...还有 ${riskWarnings.value.length - 8} 项变更` : ''
  try {
    await ElMessageBox.confirm(
      `本次 YAML 修改包含 ${riskWarnings.value.length} 项风险提示，其中 danger ${dangerCount} 项：\n\n${summary}${suffix}\n\n当前保存模式是 mergePatch，并会先由后端和 API Server 校验。是否继续保存？`,
      '保存前确认',
      {
        type: dangerCount > 0 ? 'error' : 'warning',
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
  if (key === 'image') className = 'yaml-token-image'
  else if (/^(true|false)$/i.test(trimmed)) className = 'yaml-token-boolean'
  else if (/^(null|~)$/i.test(trimmed)) className = 'yaml-token-null'
  else if (/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(trimmed)) className = 'yaml-token-number'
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
</script>

<style scoped>
:global(.el-dialog.resource-yaml-dialog) {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 64px);
  max-height: calc(100vh - 64px);
  margin-top: 32px !important;
  margin-bottom: 32px;
  transition: width 0.18s ease;
}

:global(.el-dialog.resource-yaml-dialog.is-fullscreen) {
  height: 100vh;
  max-height: 100vh;
  margin: 0 !important;
}

:global(.el-dialog.resource-yaml-dialog .el-dialog__header),
:global(.el-dialog.resource-yaml-dialog .el-dialog__footer) {
  flex: 0 0 auto;
}

:global(.el-dialog.resource-yaml-dialog .el-dialog__body) {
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
  gap: 8px;
  flex-wrap: wrap;
}

.yaml-toolbar {
  justify-content: space-between;
}

.yaml-identity-bar {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 10px;
  border: 1px solid #ebeef5;
  border-radius: 6px;
  background: #f8fafc;
  font-size: 12px;
  color: #606266;
}

.identity-main,
.identity-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.yaml-feedback {
  display: flex;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 6px;
  font-size: 12px;
}

.yaml-feedback-error {
  color: #f56c6c;
  background: #fef0f0;
}

.yaml-feedback-title {
  font-weight: 600;
  margin-bottom: 4px;
}

.yaml-feedback-line {
  line-height: 1.5;
}

.yaml-editor-area {
  flex: 1;
  min-height: 0;
}

.yaml-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border: 1px solid #dcdfe6;
  border-radius: 6px;
  overflow: hidden;
  background: #fff;
}

.yaml-panel-single {
  height: 100%;
}

.yaml-panel-title {
  flex: 0 0 auto;
  padding: 8px 10px;
  font-size: 12px;
  font-weight: 600;
  color: #606266;
  background: #f5f7fa;
  border-bottom: 1px solid #ebeef5;
}

.yaml-split-editor {
  display: grid;
  grid-template-columns: minmax(260px, var(--yaml-left-ratio)) 8px minmax(260px, var(--yaml-right-ratio));
  height: 100%;
  min-height: 0;
}

.yaml-split-resizer {
  cursor: col-resize;
  background: transparent;
}

.yaml-split-resizer:hover {
  background: #dcdfe6;
}

.yaml-viewer-shell,
.yaml-edit-shell {
  display: flex;
  flex: 1;
  min-height: 0;
  background: #fff;
}

.yaml-viewer-shell {
  overflow: auto;
}

.yaml-edit-shell {
  overflow: hidden;
}

.yaml-line-numbers {
  flex: 0 0 42px;
  padding: 10px 6px;
  text-align: right;
  color: #909399;
  background: #f7f8fa;
  border-right: 1px solid #ebeef5;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 20px;
  user-select: none;
}

.yaml-highlighted-code,
.yaml-highlight-layer,
.yaml-input-layer,
.yaml-diff-code-row code {
  box-sizing: border-box;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 20px;
  letter-spacing: 0;
  tab-size: 2;
}

.yaml-highlighted-code {
  margin: 0;
  padding: 10px 12px;
  white-space: pre;
  min-width: max-content;
}

.yaml-edit-scroll {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.yaml-highlight-layer,
.yaml-input-layer {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  padding: 10px 12px;
  white-space: pre;
  overflow: auto;
}

.yaml-highlight-layer {
  pointer-events: none;
  color: #1f2937;
  background: #fff;
}

.yaml-input-layer {
  z-index: 1;
  border: 0;
  resize: none;
  outline: none;
  background: transparent;
  color: transparent;
  -webkit-text-fill-color: transparent;
  caret-color: #303133;
}

.yaml-input-layer::selection {
  background: rgba(64, 158, 255, 0.28);
}

.yaml-diff-pane {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 8px 0;
  background: #fff;
}

.yaml-diff-code-row {
  display: flex;
  min-height: 20px;
  white-space: pre;
}

.yaml-diff-line-number {
  flex: 0 0 42px;
  padding: 0 6px;
  text-align: right;
  color: #909399;
  background: #f7f8fa;
  border-right: 1px solid #ebeef5;
  user-select: none;
}

.yaml-diff-code-row code {
  display: block;
  padding: 0 10px;
  min-width: max-content;
}

.yaml-diff-empty {
  padding: 24px;
  text-align: center;
  color: #909399;
}

.is-add {
  background: #ecfdf3;
}

.is-delete {
  background: #fef0f0;
}

.is-change {
  background: #fff7e6;
}

.is-placeholder {
  background: #fafafa;
}

.is-current {
  outline: 1px solid #409eff;
  outline-offset: -1px;
}

.yaml-footer {
  justify-content: space-between;
  width: 100%;
}

.yaml-footer-status {
  color: #606266;
  font-size: 12px;
}

:deep(.yaml-token-key) {
  color: #7c3aed;
}

:deep(.yaml-token-string) {
  color: #374151;
}

:deep(.yaml-token-number) {
  color: #2563eb;
}

:deep(.yaml-token-boolean) {
  color: #059669;
}

:deep(.yaml-token-null),
:deep(.yaml-token-comment) {
  color: #909399;
}

:deep(.yaml-token-dash) {
  color: #d97706;
}

:deep(.yaml-token-image) {
  color: #0f766e;
}
</style>
