<template>
  <section class="logging-histogram" :aria-labelledby="`${id}-title`" :aria-busy="loading">
    <header class="histogram-header">
      <div class="histogram-title-group">
        <h2 :id="`${id}-title`">日志量趋势</h2>
        <span class="histogram-description">全查询时段的匹配日志量，不受下方返回行数限制</span>
      </div>
      <div class="histogram-meta">
        <div v-if="(canZoomOut || canShiftRange) && !loading && !error" class="histogram-nav" role="group" aria-label="时间窗口调整">
          <button
            v-if="canZoomOut"
            type="button"
            class="range-button compact-nav-btn"
            :disabled="disabled"
            title="回退到缩小范围前的上一时段"
            @click="emit('zoom-out')"
          >↩ 回退上一时段</button>
          <button
            v-if="canShiftRange"
            type="button"
            class="range-button compact-nav-btn"
            :disabled="disabled"
            aria-label="前移一个时间窗口"
            title="向前平移相同时间跨度"
            @click="emit('shift-range', -1)"
          >◀ 前移</button>
          <button
            v-if="canShiftRange"
            type="button"
            class="range-button compact-nav-btn"
            :disabled="disabled"
            aria-label="后移一个时间窗口"
            title="向后平移相同时间跨度"
            @click="emit('shift-range', 1)"
          >后移 ▶</button>
        </div>
        <div v-if="result && !loading && !error" class="histogram-total">
          <strong>{{ result.totalLines.toLocaleString('zh-CN') }}</strong> 条匹配
        </div>
      </div>
    </header>

    <div v-if="loading" class="histogram-state" role="status">正在统计查询时段的日志量…</div>
    <div v-else-if="error" class="histogram-state histogram-error" role="alert">
      <span>日志量统计失败：{{ error }}</span>
      <button type="button" class="range-button" :disabled="disabled" @click="emit('retry')">重试统计</button>
    </div>
    <div v-else-if="!result" class="histogram-state" role="status">查询后显示日志量趋势</div>
    <template v-else>
      <p v-if="result.totalLines === 0" class="histogram-empty" role="status">此查询时段内没有匹配日志。</p>
      <template v-if="buckets.length">
        <div class="histogram-scale" aria-hidden="true">
          <span>{{ maximum.toLocaleString('zh-CN') }} 条 / 时间段</span>
          <span>{{ intervalLabel }}</span>
        </div>
        <div
          ref="chart"
          class="histogram-chart"
          role="group"
          aria-label="各时间段匹配日志量"
          :aria-describedby="`${id}-help`"
          @pointermove="moveSelection"
          @pointerup="finishSelection"
          @pointercancel="cancelSelection"
          @lostpointercapture="cancelSelection"
        >
          <button
            v-for="(bucket, index) in buckets"
            :key="bucket.start"
            type="button"
            class="histogram-bucket"
            :class="{ 'is-selected': isSelected(index) }"
            :disabled="disabled"
            :tabindex="index === focusedIndex ? 0 : -1"
            :aria-label="`${bucketLabel(bucket)}，${bucket.count.toLocaleString('zh-CN')} 条日志，查询此时间段`"
            :title="`${bucketLabel(bucket)} · ${bucket.count.toLocaleString('zh-CN')} 条`"
            @focus="focusedIndex = index"
            @pointerdown="startSelection($event, index)"
            @click="activateBucket($event, index)"
            @keydown="navigateBuckets($event, index)"
          >
            <span class="bucket-fill" :class="{ 'is-empty': bucket.count === 0 }" :style="{ height: `${bucket.count > 0 ? Math.max(3, bucket.count / maximum * 100) : 0}%` }" />
          </button>
        </div>
        <div class="histogram-axis" aria-hidden="true">
          <span>{{ formatTime(buckets[0]!.start) }}</span>
          <span>{{ formatTime(buckets[buckets.length - 1]!.end) }}</span>
        </div>
        <p :id="`${id}-help`" class="histogram-keyboard-help">聚焦图表后可用左右方向键选择，Enter 查询；也可展开下方时间范围选择。</p>
        <details class="histogram-range-disclosure">
          <summary>
            <span>选择时间范围</span>
            <span class="histogram-hint">点击柱形或拖选缩小范围</span>
          </summary>
          <form class="histogram-range" aria-label="选择日志趋势时间范围" @submit.prevent="selectRange(startIndex, endIndex)">
            <label>
              <span>起始时间段</span>
              <select v-model.number="startIndex" :disabled="disabled" @change="endIndex = Math.max(startIndex, endIndex)">
                <option v-for="(bucket, index) in buckets" :key="bucket.start" :value="index">{{ formatTime(bucket.start) }}</option>
              </select>
            </label>
            <label>
              <span>结束时间段</span>
              <select v-model.number="endIndex" :disabled="disabled" @change="startIndex = Math.min(startIndex, endIndex)">
                <option v-for="(bucket, index) in buckets" :key="bucket.end" :value="index">{{ formatTime(bucket.end) }}</option>
              </select>
            </label>
            <button type="submit" class="range-button" :disabled="disabled">查询所选范围</button>
          </form>
        </details>
      </template>
      <p v-else-if="result.totalLines > 0" class="histogram-state" role="status">暂无时间分布数据。</p>
      <p v-for="(warning, index) in result.warnings || []" :key="index" class="histogram-warning" role="status">{{ warning }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { LoggingHistogramResponse } from '@/api/kubernetes'

type Bucket = LoggingHistogramResponse['buckets'][number]
const props = defineProps<{
  result?: LoggingHistogramResponse
  loading?: boolean
  error?: string
  disabled?: boolean
  canZoomOut?: boolean
  canShiftRange?: boolean
}>()
const emit = defineEmits<{
  'select-range': [range: { start: string; end: string }]
  'zoom-out': []
  'shift-range': [direction: -1 | 1]
  retry: []
}>()
const id = useId()
const chart = ref<HTMLElement>()
const focusedIndex = ref(0)
const startIndex = ref(0)
const endIndex = ref(0)
const dragStart = ref<number>()
const dragEnd = ref<number>()
let pointerId: number | undefined

// Bound the number of interactive columns without discarding counts or time ranges.
const buckets = computed<Bucket[]>(() => {
  const source = props.result?.buckets || []
  if (source.length <= 60) return source
  return Array.from({ length: 60 }, (_, index) => {
    const first = Math.floor(index * source.length / 60)
    const end = Math.floor((index + 1) * source.length / 60)
    return {
      start: source[first]!.start,
      end: source[end - 1]!.end,
      count: source.slice(first, end).reduce((total, bucket) => total + bucket.count, 0),
    }
  })
})
const maximum = computed(() => Math.max(0, ...buckets.value.map(bucket => bucket.count)))
const intervalLabel = computed(() => {
  if (buckets.value.length !== props.result?.buckets.length) return '相邻时间段已合并展示'
  const seconds = (props.result?.intervalMs || 0) / 1000
  if (seconds >= 3600 && seconds % 3600 === 0) return `每 ${seconds / 3600} 小时`
  if (seconds >= 60 && seconds % 60 === 0) return `每 ${seconds / 60} 分钟`
  return `每 ${seconds} 秒`
})
const interactive = computed(() => !props.disabled && !props.loading && !props.error)

function formatTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', {
    month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
    ...(props.result && props.result.intervalMs < 1000 ? { fractionalSecondDigits: 3 as const } : {}),
  })
}
function bucketLabel(bucket: Bucket) {
  return `${formatTime(bucket.start)} 至 ${formatTime(bucket.end)}`
}
function selectRange(first: number, last: number) {
  if (!interactive.value) return
  const lower = buckets.value[Math.min(first, last)]
  const upper = buckets.value[Math.max(first, last)]
  if (lower && upper) emit('select-range', { start: lower.start, end: upper.end })
}
function activateBucket(event: MouseEvent, index: number) {
  // Pointer selection is handled on pointerup; detail=0 is keyboard / assistive activation.
  if (event.detail === 0) selectRange(index, index)
}
function navigateBuckets(event: KeyboardEvent, index: number) {
  if (event.key === 'Escape') {
    cancelSelection()
    return
  }
  const next = event.key === 'ArrowLeft' ? Math.max(0, index - 1)
    : event.key === 'ArrowRight' ? Math.min(buckets.value.length - 1, index + 1)
      : event.key === 'Home' ? 0 : event.key === 'End' ? buckets.value.length - 1 : undefined
  if (next === undefined) return
  event.preventDefault()
  focusedIndex.value = next
  chart.value?.querySelectorAll<HTMLButtonElement>('.histogram-bucket')[next]?.focus()
}
function startSelection(event: PointerEvent, index: number) {
  if (!interactive.value || event.button !== 0) return
  pointerId = event.pointerId
  dragStart.value = index
  dragEnd.value = index
  chart.value?.setPointerCapture?.(event.pointerId)
}
function indexAtPointer(event: PointerEvent) {
  const bounds = chart.value?.getBoundingClientRect()
  if (!bounds?.width) return dragEnd.value
  return Math.max(0, Math.min(buckets.value.length - 1,
    Math.floor((event.clientX - bounds.left) / bounds.width * buckets.value.length)))
}
function moveSelection(event: PointerEvent) {
  if (dragStart.value === undefined || pointerId !== event.pointerId) return
  dragEnd.value = indexAtPointer(event)
}
function finishSelection(event: PointerEvent) {
  if (dragStart.value === undefined || pointerId !== event.pointerId) return
  const first = dragStart.value
  const last = indexAtPointer(event) ?? first
  cancelSelection()
  startIndex.value = Math.min(first, last)
  endIndex.value = Math.max(first, last)
  selectRange(first, last)
}
function cancelSelection() {
  const capturedPointer = pointerId
  pointerId = undefined
  dragStart.value = undefined
  dragEnd.value = undefined
  if (capturedPointer !== undefined && chart.value?.hasPointerCapture?.(capturedPointer)) {
    chart.value.releasePointerCapture(capturedPointer)
  }
}
function isSelected(index: number) {
  return dragStart.value !== undefined && dragEnd.value !== undefined &&
    index >= Math.min(dragStart.value, dragEnd.value) && index <= Math.max(dragStart.value, dragEnd.value)
}
watch(() => [props.result, props.loading, props.error, props.disabled], () => {
  cancelSelection()
  focusedIndex.value = 0
  startIndex.value = 0
  endIndex.value = Math.max(0, buckets.value.length - 1)
}, { immediate: true })
</script>

<style scoped>
.logging-histogram {
  min-width: 0;
  padding: 8px 14px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 8px;
  color: var(--el-text-color-primary);
  background: var(--el-bg-color);
}
.histogram-header, .histogram-scale, .histogram-axis {
  display: flex;
  justify-content: space-between;
  gap: 8px 12px;
}
.histogram-header { align-items: center; flex-wrap: wrap; }
.histogram-title-group { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 10px; min-width: 0; }
.histogram-header h2 { margin: 0; font-size: 13px; line-height: 20px; font-weight: 600; }
.histogram-description { margin: 0; color: var(--el-text-color-regular); font-size: 12px; line-height: 1.4; }
.histogram-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.histogram-nav { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 5px; }
.compact-nav-btn { min-height: 26px !important; padding: 2px 8px !important; font-size: 11px !important; }
.histogram-total { display: flex; align-items: center; gap: 4px; white-space: nowrap; font-size: 12px; line-height: 22px; }
.histogram-total strong { font-size: 17px; font-variant-numeric: tabular-nums; }
.histogram-scale, .histogram-axis { font-size: 12px; line-height: 16px; color: var(--el-text-color-regular); }
.histogram-scale { margin-top: 6px; margin-bottom: 3px; }
.histogram-chart {
  display: flex;
  align-items: stretch;
  height: 54px;
  gap: 2px;
  border-bottom: 1px solid var(--el-border-color);
  background: repeating-linear-gradient(to top, transparent 0, transparent calc(50% - 1px), var(--el-border-color-extra-light) calc(50% - 1px), var(--el-border-color-extra-light) 50%);
  touch-action: pan-y;
  user-select: none;
}
.histogram-bucket {
  display: flex;
  align-items: flex-end;
  flex: 1 1 0;
  min-width: 0;
  padding: 0;
  border: 0;
  border-radius: 3px 3px 0 0;
  cursor: crosshair;
  background: transparent;
}
.bucket-fill { display: block; width: 100%; border-radius: 2px 2px 0 0; background: var(--el-color-primary); pointer-events: none; }
.bucket-fill.is-empty { min-height: 2px; background: var(--el-border-color); }
.histogram-bucket:hover, .histogram-bucket.is-selected { background: var(--el-color-primary-light-9); }
.histogram-bucket.is-selected .bucket-fill { background: var(--el-color-primary-dark-2); }
.histogram-bucket:focus-visible, .range-button:focus-visible, select:focus-visible, summary:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.histogram-bucket:disabled { opacity: .6; cursor: not-allowed; }
.histogram-axis { margin-top: 4px; font-variant-numeric: tabular-nums; }
.histogram-axis span { min-width: 0; overflow-wrap: anywhere; }
.histogram-axis span:last-child { text-align: right; }
.histogram-keyboard-help { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
.histogram-range-disclosure { margin-top: 6px; font-size: 12px; line-height: 18px; }
.histogram-range-disclosure summary { cursor: pointer; }
.histogram-hint { margin-left: 12px; color: var(--el-text-color-regular); }
.histogram-range { display: flex; align-items: end; flex-wrap: wrap; gap: 10px; margin-top: 8px; }
.histogram-range label { display: grid; gap: 4px; min-width: 0; font-size: 12px; }
.histogram-range select, .range-button {
  min-height: 32px;
  max-width: 100%;
  box-sizing: border-box;
  border: 1px solid var(--el-border-color);
  border-radius: 5px;
  background: var(--el-bg-color);
  color: var(--el-text-color-primary);
  font: inherit;
  font-size: 12px;
  padding: 5px 9px;
}
.range-button { cursor: pointer; }
.range-button:hover:not(:disabled) { color: var(--el-color-primary); border-color: var(--el-color-primary); }
.range-button:disabled, select:disabled { cursor: not-allowed; color: var(--el-text-color-placeholder); }
.histogram-state { min-height: 68px; display: flex; align-items: center; justify-content: center; gap: 12px; flex-wrap: wrap; font-size: 13px; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
.histogram-error { color: var(--el-color-danger); }
.histogram-empty, .histogram-warning { margin: 12px 0 0; font-size: 12px; line-height: 1.5; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
.histogram-warning { color: var(--el-color-warning-dark-2); }
@media (max-width: 600px) {
  .logging-histogram { padding: 10px 12px; }
  .histogram-range { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
  .histogram-range select { width: 100%; min-height: 40px; padding: 5px; }
  .histogram-range .range-button { grid-column: 1 / -1; min-height: 40px; }
}
</style>
