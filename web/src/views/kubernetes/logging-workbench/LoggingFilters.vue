<template>
  <fieldset class="filters">
    <div class="resource-row">
      <label
        ><span>业务命名空间</span
        ><el-select
          v-model="context.namespace"
          aria-label="业务命名空间"
          filterable
          allow-create
          default-first-option
          :loading="loading.namespace"
          :disabled="disabled"
          @change="resetNamespace"
          ><el-option
            v-for="name in options.namespace"
            :key="name"
            :value="name"
            :label="name" /></el-select
      ></label>
      <label
        ><span>查询范围</span
        ><el-select
          :disabled="disabled"
          v-model="context.scope"
          name="scope"
          aria-label="查询范围"
          @change="changeScope"
        >
          <el-option value="namespace" label="整个命名空间" />
          <el-option value="workload" label="工作负载 · 所有副本" />
          <el-option value="pod" label="指定 Pod" />
          <el-option value="container" label="指定容器" /> </el-select
      ></label>
      <template v-if="context.scope === 'workload'">
        <label
          ><span>工作负载类型</span
          ><el-select
            :disabled="disabled"
            v-model="context.workloadKind"
            aria-label="工作负载类型"
            @change="clearWorkloads"
          >
            <el-option
              v-for="kind in kinds"
              :key="kind"
              :value="kind"
              :label="kind"
            /> </el-select
        ></label>
        <label class="multi-resource"><span>工作负载（可多选）</span>
          <LoggingResourceSelect v-model="selectedWorkloads" :options="options.workload" :limit="20" label="工作负载名称" placeholder="搜索或输入名称" :loading="loading.workload" :disabled="disabled" />
        </label>
      </template>
      <label v-if="context.scope === 'pod'" class="multi-resource"><span>Pod（可多选）</span>
        <LoggingResourceSelect v-model="selectedPods" :options="options.pod" :limit="50" label="Pod 名称" placeholder="选择或输入历史 Pod" :loading="loading.pod" :disabled="disabled" />
      </label>
      <label v-if="context.scope === 'container'"><span>Pod</span>
        <el-select v-model="singlePod" aria-label="Pod 名称" filterable allow-create default-first-option clearable :loading="loading.pod" :disabled="disabled" placeholder="选择一个 Pod" @change="clearContainers">
          <el-option v-for="name in options.pod" :key="name" :value="name" :label="name" />
        </el-select>
      </label>
      <label v-if="context.scope === 'container'" class="multi-resource"><span>容器（可多选）</span>
        <LoggingResourceSelect v-model="selectedContainers" :options="options.container" :limit="20" label="容器名称" placeholder="选择或输入容器" :loading="loading.container" :disabled="disabled || !singlePod" />
      </label>
      <label
        ><span>日志级别</span
        ><el-select
          :disabled="disabled"
          v-model="context.level"
          aria-label="日志级别"
        >
          <el-option value="all" label="全部级别" />
          <el-option value="error" label="ERROR" />
          <el-option value="warn" label="WARN" />
          <el-option value="info" label="INFO" />
          <el-option value="debug" label="DEBUG" /> </el-select
      ></label>
    </div>
    <div class="search-row">
      <div class="search-field">
        <label for="logging-keyword"
          >关键词 <small>回车添加 · 最多 8 个</small></label
        >
        <div class="keyword-editor">
          <el-icon class="search-icon" aria-hidden="true"><Search /></el-icon>
          <span v-for="term in terms" :key="term" class="keyword-chip"
            >{{ term
            }}<button
              type="button"
              :disabled="disabled"
              :aria-label="`移除关键词 ${term}`"
              @click="terms = terms.filter((value) => value !== term)"
            >
              <el-icon><Close /></el-icon></button
          ></span>
          <input
            id="logging-keyword"
            v-model="draftKeyword"
            aria-label="关键词"
            :disabled="disabled || terms.length >= 8"
            maxlength="200"
            :placeholder="
              terms.length ? '继续添加…' : '搜索 timeout、请求 ID、错误信息…'
            "
            @keydown="keywordKey"
            @paste="onKeywordPaste"
            @blur="addKeyword"
          />
        </div>
      </div>
      <label class="mode-field"
        ><span>匹配方式</span
        ><el-select
          :disabled="disabled"
          v-model="context.keywordMode"
          aria-label="匹配方式"
        >
          <el-option value="contains" label="包含" />
          <el-option value="exclude" label="排除任一关键词" />
          <el-option value="regex" label="正则表达式" /> </el-select
      ></label>
      <label v-if="context.keywordMode !== 'exclude'" class="mode-field"
        ><span>组合条件</span
        ><el-select
          :disabled="disabled"
          v-model="context.keywordMatch"
          aria-label="组合条件"
        >
          <el-option value="all" label="全部满足 AND" />
          <el-option value="any" label="任一满足 OR" /> </el-select
      ></label>
      <label class="check"
        ><input
          :disabled="disabled"
          v-model="context.ignoreCase"
          type="checkbox"
        />忽略大小写</label
      >
    </div>
    <div v-if="regexSyntaxWarning" class="regex-warning" role="status" data-testid="regex-syntax-warning">
      <span>正则表达式提示：{{ regexSyntaxWarning }}</span>
      <button type="button" :disabled="disabled" @click="context.keywordMode = 'contains'">转为普通包含匹配</button>
    </div>
    <div v-if="context.filters?.length" class="field-filters" aria-label="字段筛选条件">
      <span class="field-filters-label">字段筛选 · 全部满足</span>
      <span v-for="(filter, index) in context.filters" :key="`${filter.source}:${filter.field}:${filter.operator}:${filter.value}`" class="field-filter-chip">
        <span>{{ loggingFieldFilterLabel(filter) }}</span>
        <button type="button" :disabled="disabled" :aria-label="`移除筛选：${loggingFieldFilterLabel(filter)}`" @click="removeFieldFilter(index)">
          <el-icon aria-hidden="true"><Close /></el-icon>
        </button>
      </span>
      <button type="button" class="clear-field-filters" :disabled="disabled" @click="clearFieldFilters">清除字段筛选</button>
    </div>
    <div class="query-footer">
      <div v-if="!live" class="time-controls">
        <span class="subtle time-label"
          ><el-icon><Clock /></el-icon>时间</span
        >
        <div class="time-presets" role="group" aria-label="时间范围">
          <button
            v-for="range in ranges"
            :key="range.value"
            type="button"
            :disabled="disabled"
            :aria-pressed="context.range === range.value"
            :class="{ active: context.range === range.value }"
            @click="context.range = range.value"
          >
            {{ range.label }}
          </button>
        </div>
        <template v-if="context.range === 'custom'"
          ><el-date-picker
            class="datetime-picker"
            :disabled="disabled"
            v-model="startLocal"
            type="datetime"
            :format="dateTimeFormat"
            :style="{ width: preciseTime ? '242px' : undefined }"
            value-format="YYYY-MM-DDTHH:mm:ss.SSS"
            aria-label="开始时间"
            placeholder="开始时间" /><span>至</span
          ><el-date-picker
            class="datetime-picker"
            :disabled="disabled"
            v-model="endLocal"
            type="datetime"
            :format="dateTimeFormat"
            :style="{ width: preciseTime ? '242px' : undefined }"
            value-format="YYYY-MM-DDTHH:mm:ss.SSS"
            aria-label="结束时间"
            placeholder="结束时间"
        /></template>
      </div>
      <span v-else class="subtle">每 2 秒获取新日志 · 支持暂停与自动滚动</span>
      <label class="limit-field"
        ><span>行数</span
        ><el-select
          :disabled="disabled"
          v-model.number="context.limit"
          aria-label="最多行数"
        >
          <el-option :value="100" label="100" />
          <el-option :value="500" label="500" />
          <el-option :value="1000" label="1000" /> </el-select
      ></label>
      <slot />
    </div>
    <p v-if="resourceNotice" class="resource-notice" role="status">
      {{ resourceNotice }}；也可直接输入资源名称。
    </p>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { Search, Close, Clock } from '@element-plus/icons-vue'
import { getLoggingResources } from '@/api/kubernetes'
import LoggingResourceSelect from './LoggingResourceSelect.vue'
import { loggingResourceNames } from './loggingWorkbenchModel'
import { loggingFieldFilterLabel } from './loggingFieldFilters'
import { validateQueryRegexTerms } from './loggingEnhancements'
import type {
  LoggingRange,
  LoggingWorkbenchContext,
} from './loggingWorkbenchModel'

const props = defineProps<{
  clusterId: number
  context: LoggingWorkbenchContext
  disabled?: boolean
  live?: boolean
  validateRemembered?: boolean
}>()
const emit = defineEmits<{ 'resource-validity': [message: string]; 'selection-change': [] }>()
const kinds = ['Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob']
const ranges: { value: LoggingRange; label: string }[] = [
  { value: '5m', label: '5 分钟' },
  { value: '15m', label: '15 分钟' },
  { value: '1h', label: '1 小时' },
  { value: '6h', label: '6 小时' },
  { value: 'custom', label: '自定义' },
]
type Resource = 'namespace' | 'workload' | 'pod' | 'container'
const options = reactive<Record<Resource, string[]>>({
  namespace: [],
  workload: [],
  pod: [],
  container: [],
})
const loading = reactive<Record<Resource, boolean>>({
  namespace: false,
  workload: false,
  pod: false,
  container: false,
})
const generations: Record<Resource, number> = {
  namespace: 0,
  workload: 0,
  pod: 0,
  container: 0,
}
const resourceNotice = ref('')
const validation = reactive<Record<Resource, string>>({ namespace: '', workload: '', pod: '', container: '' })
watch(() => [props.validateRemembered, ...Object.values(validation)], () => {
  emit('resource-validity', props.validateRemembered ? Object.values(validation).find(Boolean) || '' : '')
}, { immediate: true })
let disposed = false
function removeFieldFilter(index: number) {
  if (props.disabled) return
  props.context.filters = (props.context.filters || []).filter((_, current) => current !== index)
}
function clearFieldFilters() {
  if (!props.disabled) props.context.filters = []
}
const terms = computed({
  get: () => [props.context.keyword, ...props.context.keywords].filter(Boolean),
  set: (values: string[]) => {
    props.context.keyword = ''
    props.context.keywords = values
  },
})
const draftKeyword = ref('')
const regexSyntaxWarning = computed(() =>
  props.context.keywordMode === 'regex'
    ? validateQueryRegexTerms(terms.value, draftKeyword.value, props.context.ignoreCase)
    : undefined,
)
function addKeyword() {
  const term = draftKeyword.value.trim()
  if (term && terms.value.length < 8 && !terms.value.includes(term))
    terms.value = [...terms.value, term]
  draftKeyword.value = ''
}
watch(
  () => [props.context.keyword, props.context.keywords],
  () => {
    draftKeyword.value = ''
  },
)
function onKeywordPaste(event: ClipboardEvent) {
  const raw = event.clipboardData?.getData('text')
  if (!raw || !/[\r\n\t]/.test(raw)) return
  event.preventDefault()
  const cleaned = raw.replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ').trim()
  if (!cleaned) return
  const input = event.target as HTMLInputElement | null
  const start = input?.selectionStart ?? draftKeyword.value.length
  const end = input?.selectionEnd ?? draftKeyword.value.length
  draftKeyword.value = `${draftKeyword.value.slice(0, start)}${cleaned}${draftKeyword.value.slice(end)}`.slice(0, 200)
}
function keywordKey(event: KeyboardEvent) {
  if (
    event.key === 'Enter' &&
    !event.isComposing &&
    !event.ctrlKey &&
    !event.metaKey
  ) {
    if (draftKeyword.value.trim()) {
      event.preventDefault()
      event.stopPropagation()
      addKeyword()
      return
    }
    const form = (event.target as HTMLElement | null)?.closest('form')
    if (form) {
      event.preventDefault()
      if (typeof form.requestSubmit === 'function') form.requestSubmit()
      else form.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }))
    }
  }
}
const preciseTime = computed(() => [props.context.start, props.context.end].some(value => {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) && (date.getSeconds() !== 0 || date.getMilliseconds() !== 0)
}))
const dateTimeFormat = computed(() => {
  const milliseconds = [props.context.start, props.context.end].some(value => new Date(value).getMilliseconds() > 0)
  return milliseconds ? 'YYYY-MM-DD HH:mm:ss.SSS' : preciseTime.value ? 'YYYY-MM-DD HH:mm:ss' : 'YYYY-MM-DD HH:mm'
})
function localTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime())
    ? ''
    : new Date(date.getTime() - date.getTimezoneOffset() * 60000)
        .toISOString()
        .slice(0, 23)
}
const startLocal = computed({
  get: () => localTime(props.context.start),
  set: (v: string) => {
    props.context.start = v ? new Date(v).toISOString() : ''
  },
})
const endLocal = computed({
  get: () => localTime(props.context.end),
  set: (v: string) => {
    props.context.end = v ? new Date(v).toISOString() : ''
  },
})
function resourceModel(key: 'pods' | 'containers' | 'workloadNames', legacy: 'pod' | 'container' | 'workloadName') {
  return computed({
    get: () => loggingResourceNames(props.context, key),
    set: (values: string[]) => { props.context[key] = values; props.context[legacy] = ''; emit('selection-change') },
  })
}
const selectedWorkloads = resourceModel('workloadNames', 'workloadName')
const selectedPods = resourceModel('pods', 'pod')
const selectedContainers = resourceModel('containers', 'container')
const singlePod = computed({ get: () => selectedPods.value.length === 1 ? selectedPods.value[0] : '', set: (value: string) => { selectedPods.value = value ? [value] : [] } })
function clearContainers() { selectedContainers.value = [] }
function clearWorkloads() { selectedWorkloads.value = [] }
function resetNamespace() {
  emit('selection-change')
  selectedPods.value = []
  clearContainers()
  clearWorkloads()
}
function changeScope() {
  emit('selection-change')
  if (props.context.scope === 'container' && selectedPods.value.length !== 1) { selectedPods.value = []; clearContainers() }
  if (props.context.scope === 'pod') clearContainers()
}
async function load(resource: Resource, enabled = true) {
  const generation = ++generations[resource]
  options[resource] = []
  loading[resource] = enabled
  validation[resource] = enabled && props.validateRemembered ? '正在校验上次选择的资源…' : ''
  if (!enabled) return
  try {
    const result = await getLoggingResources(props.clusterId, {
      resource,
      namespace: props.context.namespace,
      kind: props.context.workloadKind,
      pod: singlePod.value,
    })
    if (disposed || generation !== generations[resource]) return
    options[resource] = result.items
    validation[resource] = ''
    if (props.validateRemembered && !result.truncated) {
      const selected = resource === 'namespace' ? [props.context.namespace] : resource === 'workload' ? selectedWorkloads.value : resource === 'pod' ? selectedPods.value : selectedContainers.value
      const missing = selected.filter(name => name && !result.items.includes(name))
      if (missing.length) validation[resource] = `上次选择的资源已不存在或当前账号无权访问：${missing.join('、')}。请重新选择。`
    }
    if (result.truncated)
      resourceNotice.value = '资源较多，当前展示前 500 个候选'
  } catch {
    if (!disposed && generation === generations[resource]) {
      resourceNotice.value = '部分资源候选加载失败'
      validation[resource] = props.validateRemembered ? '无法校验上次选择的资源，请重新选择或刷新后重试。' : ''
    }
  } finally {
    if (!disposed && generation === generations[resource])
      loading[resource] = false
  }
}
watch(
  () => props.clusterId,
  () => {
    // The parent clears selections for an explicit cluster switch. A resource
    // deep link may also change clusters and must retain its incoming selection.
    resourceNotice.value = ''
    void load('namespace')
  },
  { immediate: true },
)
watch(
  () => [
    props.clusterId,
    props.context.namespace,
    props.context.scope,
    props.context.workloadKind,
  ],
  () => {
    void load(
      'workload',
      Boolean(props.context.namespace) && props.context.scope === 'workload',
    )
    void load(
      'pod',
      Boolean(props.context.namespace) &&
        ['pod', 'container'].includes(props.context.scope),
    )
  },
  { immediate: true },
)
watch(
  () => [
    props.clusterId,
    props.context.namespace,
    singlePod.value,
    props.context.scope,
  ],
  () => {
    void load(
      'container',
      Boolean(singlePod.value) && props.context.scope === 'container',
    )
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  disposed = true
})
</script>

<style scoped>
.filters {
  border: 0;
  padding: 0;
  margin: 0;
  min-width: 0;
}
.resource-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  padding: 9px var(--k8s-page-padding) 8px;
}
.resource-row > label {
  flex: 1 1 155px;
}
.resource-row > label.multi-resource { flex-basis: 250px; }
label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  font-size: var(--k8s-page-caption-size);
  color: var(--k8s-text-secondary);
  font-weight: 500;
}
.search-row {
  display: flex;
  align-items: end;
  gap: 10px;
  padding: 0 var(--k8s-page-padding) 9px;
}
.search-field {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.search-field small {
  margin-left: 8px;
  font-size: 11px;
  font-weight: 400;
  color: #657183;
}
.search-field > label {
  flex-direction: row;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px;
}
.mode-field {
  width: 145px;
  flex-shrink: 0;
}
.check {
  flex-direction: row;
  gap: 6px;
  align-items: center;
  height: 32px;
  white-space: nowrap;
  font-size: 12px;
}
.check input {
  accent-color: #a47c28;
  width: 14px;
  height: 14px;
}
.keyword-editor {
  min-height: 32px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  padding: 3px 9px;
  border: 1px solid #d9dee6;
  border-radius: 6px;
  background: #fff;
  box-sizing: border-box;
}
.keyword-editor:focus-within {
  border-color: #a1803c;
  box-shadow: 0 0 0 2px #b58a2820;
}
.search-icon {
  color: #7c8695;
  flex-shrink: 0;
}
.keyword-editor input {
  flex: 1;
  min-width: 110px;
  width: 100%;
  padding: 0;
  height: 24px;
  border: 0;
  outline: none;
  background: transparent;
  color: #263141;
  font: inherit;
  font-size: var(--k8s-page-control-size);
}
.keyword-editor input::placeholder {
  color: #7a8492;
}
.keyword-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  overflow-wrap: anywhere;
  padding: 2px 6px;
  border: 1px solid #e5dcc8;
  border-radius: 4px;
  background: #f6f1e7;
  color: #785a22;
  font-size: 11px;
}
.keyword-chip button {
  display: inline-flex;
  border: 0;
  padding: 2px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.query-footer {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
  border-top: 1px solid #edf0f3;
  background: #fbfcfd;
  padding: 7px 18px;
}
.regex-warning {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin: 0 var(--k8s-page-padding) 9px;
  padding: 6px 12px;
  border: 1px solid #e2c893;
  border-radius: 6px;
  background: #fff9eb;
  color: #6b450b;
  font-size: 12px;
}
.regex-warning button {
  min-height: 26px;
  padding: 2px 10px;
  border: 1px solid #c3a160;
  border-radius: 5px;
  background: #fff;
  color: #5a3907;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.regex-warning button:hover:not(:disabled) {
  background: #f8efd9;
}
.field-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 0 18px 14px;
}
.field-filters-label {
  color: #606c7d;
  font-size: 12px;
}
.field-filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 2px 4px 2px 8px;
  border: 1px solid #e5dcc8;
  border-radius: 4px;
  background: #f6f1e7;
  color: #785a22;
  font-size: 12px;
}
.field-filter-chip > span {
  min-width: 0;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.field-filter-chip button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  min-width: 28px;
  min-height: 28px;
  padding: 4px;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.clear-field-filters {
  min-height: 32px;
  padding: 4px 8px;
  border: 0;
  background: transparent;
  color: #705521;
  font-size: 12px;
  cursor: pointer;
}
.time-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  flex: 1;
  min-width: 0;
}
.subtle {
  color: #606c7d;
  font-size: 12px;
}
.time-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.time-presets {
  display: flex;
  border: 1px solid #dfe3e9;
  border-radius: 6px;
  padding: 3px;
  background: #fff;
  gap: 2px;
}
.time-presets button {
  background: transparent;
  border: 0;
  border-radius: 4px;
  padding: 5px 10px;
  color: #606c7d;
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
}
.time-presets button.active {
  background: #262d38;
  color: #fff;
  box-shadow: 0 1px 3px #11182718;
}
.limit-field {
  flex-direction: row;
  align-items: center;
  margin-left: auto;
  white-space: nowrap;
}
.limit-field :deep(.el-select) {
  width: 86px;
}
.time-controls :deep(.datetime-picker) {
  width: 184px;
  min-width: 0;
}
.resource-notice {
  margin: 0;
  padding: 9px 18px;
  color: #805919;
  background: #fffbef;
  font-size: 12px;
}
:focus-visible {
  outline: 2px solid #9f7c27;
  outline-offset: 2px;
}
:deep(.el-select__wrapper),
:deep(.el-input__wrapper) {
  min-height: 32px;
  border-radius: 6px;
  box-shadow: 0 0 0 1px #d9dee6 inset;
  font-size: 12px;
}
:deep(.el-select) {
  width: 100%;
}
:deep(.el-select__wrapper.is-focused),
:deep(.el-input__wrapper.is-focus) {
  box-shadow: 0 0 0 1px #a1803c inset;
}
button:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}
@media (max-width: 1000px) {
  .search-row {
    flex-wrap: wrap;
  }
  .search-field {
    flex: 1 1 100%;
  }
  .mode-field {
    flex: 1;
    width: auto;
  }
}
@media (max-width: 600px) {
  .field-filters {
    padding: 0 12px 12px;
  }
  .resource-row {
    padding: 12px;
    gap: 10px;
  }
  .search-row {
    padding: 0 12px 12px;
    gap: 10px;
  }
  .resource-row > label {
    flex-basis: calc(50% - 10px);
  }
  .query-footer {
    padding: 12px;
    gap: 10px;
  }
  .time-controls {
    flex-basis: 100%;
  }
  .time-presets {
    max-width: 100%;
    flex-wrap: wrap;
  }
  .time-presets button {
    padding: 7px 8px;
  }
  .time-label {
    display: none;
  }
  .check {
    height: 30px;
  }
  .time-controls :deep(.datetime-picker) {
    flex: 1 1 140px;
  }
  :deep(.el-select__wrapper) {
    min-height: 40px;
  }
}
</style>
