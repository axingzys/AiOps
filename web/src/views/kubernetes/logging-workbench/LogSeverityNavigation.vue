<template>
  <div v-if="groups.error.length || groups.warn.length || activeLevel" ref="root" class="severity-navigation" @keydown.esc="onEscape">
    <button
      v-for="kind in kinds" v-show="groups[kind].length" :key="kind" type="button"
      class="severity-count" :class="[kind, { active: activeLevel === kind }]"
      :aria-label="`定位 ${kind.toUpperCase()} 日志（已加载 ${groups[kind].length} 条）`"
      :aria-pressed="activeLevel === kind" :disabled="loading"
      :title="`定位已加载日志中的 ${kind.toUpperCase()} 日志`"
      @click="chooseLevel(kind)"
    >{{ kind.toUpperCase() }} <strong>{{ groups[kind].length }}</strong></button>
    <div v-if="activeLevel" class="severity-controls" role="group" :aria-label="`${activeName} 日志导航`">
      <span class="severity-position" role="status" data-testid="log-severity-position">
        {{ activeName }} 第 {{ position + 1 }} / {{ entries.length }} 条
        <small v-if="selectionLost">选中日志已移出已加载范围</small>
        <small v-else-if="entries.length > 1 && position === entries.length - 1">已到最后一条</small>
      </span>
      <button type="button" :disabled="loading || position <= 0" :aria-label="`上一条 ${activeName}`" @click="select(position - 1)">上一条</button>
      <button type="button" :disabled="loading || !entries.length || position === entries.length - 1" :aria-label="`下一条 ${activeName}`" @click="select(position + 1)">下一条</button>
      <button v-if="entries.length > 1" ref="listButton" type="button" :disabled="loading" :aria-expanded="listOpen" :aria-label="`${activeName} 日志列表`" @click="toggleList">
        {{ activeLevel === 'error' ? '错误列表' : '警告列表' }}
      </button>
      <button type="button" :disabled="loading || !canReturn" @click="returnToReading">返回原阅读位置</button>
    </div>
    <section v-if="listOpen && activeLevel" class="severity-list" :aria-label="`${activeName} 日志列表内容`">
      <header><strong>{{ activeName }} 日志</strong><span>已加载 {{ entries.length }} 条</span><button type="button" aria-label="关闭日志级别列表" @click="closeList(true)">关闭</button></header>
      <div class="severity-list-rows">
        <button
          v-for="entry in pageEntries" :key="entry.index" type="button" class="severity-list-row"
          :class="{ selected: entry.index === selectedIndex }" :aria-current="entry.index === selectedIndex ? 'true' : undefined"
          :aria-label="`定位第 ${entry.position + 1} 条 ${activeName}`" :disabled="loading"
          @click="selectFromList(entry.position)"
        >
          <span class="severity-list-meta"><span class="severity-list-number">{{ entry.position + 1 }}</span><time :datetime="entry.line.timestamp">{{ formatTimestamp(entry.line.timestamp) }}</time><span class="severity-list-pod" :title="[entry.line.namespace, entry.line.pod, entry.line.container].filter(Boolean).join(' / ')">{{ entry.line.pod || entry.line.container || '来源未知' }}</span></span>
          <span class="severity-list-message">{{ entry.line.message.replace(/\s+/g, ' ').slice(0, 240) }}</span>
        </button>
      </div>
      <footer><span>仅显示已加载日志</span><div><button type="button" :disabled="listPage === 0" aria-label="上一页日志级别列表" @click="listPage--">上一页</button><span>{{ listPage + 1 }} / {{ pageCount }}</span><button type="button" :disabled="listPage + 1 >= pageCount" aria-label="下一页日志级别列表" @click="listPage++">下一页</button></div></footer>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onDeactivated, ref, watch } from 'vue'
import type { LoggingLogLine } from '@/api/kubernetes'
import { normalizeLogLevel } from './loggingPresentation'
import { isSameLoggingLine } from './loggingWorkbenchModel'

type Severity = 'error' | 'warn'
type Entry = { line: LoggingLogLine; index: number }
const kinds: Severity[] = ['error', 'warn']
const pageSize = 20
const props = defineProps<{
  lines: LoggingLogLine[]
  loading?: boolean
  live?: boolean
  canReturn: boolean
  formatTimestamp: (value: string) => string
}>()
const selection = defineModel<LoggingLogLine>('selection')
const emit = defineEmits<{ navigate: [index: number]; return: []; reset: [] }>()
const root = ref<HTMLElement>()
const listButton = ref<HTMLButtonElement>()
const activeLevel = ref<Severity>()
const listOpen = ref(false)
const listPage = ref(0)
const selectionLost = ref(false)
const groups = computed(() => props.lines.reduce((result, line, index) => {
  const kind = normalizeLogLevel(line.level)
  if (kind === 'error' || kind === 'warn') result[kind].push({ line, index })
  return result
}, { error: [], warn: [] } as Record<Severity, Entry[]>))
const entries = computed(() => activeLevel.value ? groups.value[activeLevel.value] : [])
const activeName = computed(() => activeLevel.value?.toUpperCase())
const position = computed(() => entries.value.findIndex(entry => entry.line === selection.value))
const selectedIndex = computed(() => entries.value[position.value]?.index)
const pageCount = computed(() => Math.max(1, Math.ceil(entries.value.length / pageSize)))
const pageEntries = computed(() => entries.value.slice(listPage.value * pageSize, (listPage.value + 1) * pageSize).map((entry, index) => ({ ...entry, position: listPage.value * pageSize + index })))

function select(next: number) {
  const entry = entries.value[next]
  if (props.loading || !entry) return
  selectionLost.value = false
  selection.value = entry.line
  emit('navigate', entry.index)
}
function chooseLevel(kind: Severity) {
  closeList()
  activeLevel.value = kind
  select(position.value >= 0 ? position.value : 0)
}
function closeList(focus = false) {
  listOpen.value = false
  if (focus) listButton.value?.focus()
}
async function toggleList() {
  if (listOpen.value) return closeList()
  listPage.value = Math.floor(Math.max(position.value, 0) / pageSize)
  listOpen.value = true
  await nextTick()
  const selected = root.value?.querySelector<HTMLButtonElement>('.severity-list-row[aria-current="true"]')
  const target = selected || root.value?.querySelector<HTMLButtonElement>('.severity-list-row')
  target?.focus()
}
function selectFromList(next: number) {
  select(next)
  closeList(true)
}
function reset() {
  closeList()
  activeLevel.value = undefined
  selection.value = undefined
  selectionLost.value = false
  emit('reset')
}
function returnToReading() {
  const kind = activeLevel.value
  emit('return')
  reset()
  if (kind) root.value?.querySelector<HTMLButtonElement>(`.severity-count.${kind}`)?.focus()
}
function onEscape(event: KeyboardEvent) {
  if (!listOpen.value) return
  event.preventDefault()
  event.stopPropagation()
  closeList(true)
}
watch(listOpen, (open, _, onCleanup) => {
  if (!open) return
  const outside = (event: PointerEvent) => {
    if (event.target instanceof Node && !root.value?.contains(event.target)) closeList()
  }
  document.addEventListener('pointerdown', outside)
  onCleanup(() => document.removeEventListener('pointerdown', outside))
})
watch(pageCount, count => { listPage.value = Math.min(listPage.value, count - 1) })
watch(() => props.loading, loading => { if (loading) closeList() })
watch(() => props.canReturn, (value, previous) => { if (previous && !value) reset() })
watch(() => props.lines, (current, previous) => {
  const retained = new Set(current)
  // A fresh query must release the previous resource's selection and summaries.
  if (!current.length || (!props.live && previous.length && !previous.some(line => retained.has(line)))) {
    reset()
    return
  }
  if (selection.value && !retained.has(selection.value)) {
    const previousSelection = selection.value
    const replacement = current.find(line => isSameLoggingLine(line, previousSelection))
    selection.value = replacement
    selectionLost.value = !replacement
  }
})
onDeactivated(() => closeList())
</script>

<style scoped>
.severity-navigation { position: relative; display: flex; align-items: center; flex-wrap: wrap; gap: 7px; min-width: 0; max-width: 100%; }
button { min-height: 28px; padding: 3px 8px; border: 1px solid #48566b; border-radius: 5px; background: transparent; color: #d5dfed; font: inherit; cursor: pointer; white-space: nowrap; }
button:hover { background: #2c394d; color: #fff; }
button:disabled { opacity: .45; cursor: not-allowed; }
button:focus-visible { outline: 2px solid #a6c7ff; outline-offset: 2px; }
.severity-count { display: inline-flex; align-items: center; gap: 5px; }
.severity-count strong { font-variant-numeric: tabular-nums; }
.severity-count.error { color: #ffabb0; border-color: #75434c; background: #392731; }
.severity-count.warn { color: #f3cd87; border-color: #74603d; background: #352e24; }
.severity-count.active { box-shadow: inset 0 0 0 1px currentColor; }
.severity-controls { display: flex; align-items: center; flex-wrap: wrap; gap: 5px; padding-left: 7px; border-left: 1px solid #48566b; }
.severity-position { display: flex; flex-wrap: wrap; gap: 7px; margin-right: 3px; color: #e4ebf6; font-variant-numeric: tabular-nums; }
.severity-position small { color: #aab8cd; font-size: inherit; }
.severity-list { position: absolute; top: calc(100% + 8px); left: 0; z-index: 15; width: min(560px, calc(100vw - 80px)); background: #1a2331; border: 1px solid #48566b; border-radius: 7px; box-shadow: 0 10px 30px #080d17a0; overflow: hidden; }
.severity-list header, .severity-list footer { display: flex; flex-wrap: wrap; align-items: center; gap: 9px; padding: 8px 10px; color: #bac7d9; }
.severity-list header { border-bottom: 1px solid #354257; }
.severity-list header strong { color: #eef3fb; }
.severity-list header button { margin-left: auto; }
.severity-list footer { border-top: 1px solid #354257; justify-content: space-between; }
.severity-list footer div { display: flex; align-items: center; gap: 7px; }
.severity-list-rows { max-height: min(300px, 35dvh); overflow: auto; scrollbar-color: #485569 #18202d; }
.severity-list-row { display: block; width: 100%; padding: 9px 12px; border: 0; border-bottom: 1px solid #2d394c; border-radius: 0; text-align: left; white-space: normal; }
.severity-list-row.selected { background: #293a52; box-shadow: inset 3px 0 #a6c7ff; }
.severity-list-row:focus-visible { outline-offset: -2px; }
.severity-list-meta { display: flex; align-items: center; gap: 9px; margin-bottom: 4px; color: #aebdd2; }
.severity-list-number { min-width: 15px; color: #dbe5f4; font-variant-numeric: tabular-nums; }
.severity-list-meta time { white-space: nowrap; }
.severity-list-pod { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.severity-list-message { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; color: #e0e7f2; line-height: 1.6; }
@media (max-width: 760px) { .severity-navigation { width: 100%; } .severity-list { width: 100%; box-sizing: border-box; } .severity-controls { border-left: 0; padding-left: 0; } }
</style>
