<template>
  <el-drawer
    :model-value="modelValue"
    title="日志详情"
    size="min(640px, 100vw)"
    :z-index="2450"
    append-to-body
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="line" class="line-details">
      <div class="detail-intro">
        <span class="detail-level" :class="normalizeLogLevel(line.level)">{{
          normalizeLogLevel(line.level).toUpperCase()
        }}</span
        ><time>{{
          new Date(line.timestamp).toLocaleString('zh-CN', { hour12: false, timeZone })
        }}</time
        ><span>{{ parsed.format }}</span>
      </div>
      <section v-if="traceNavigation && traceReference" class="detail-section">
        <div class="detail-section-heading">
          <h3>关联链路</h3>
          <button type="button" @click="line && emit('trace', line)">查看调用链</button>
        </div>
        <dl class="detail-grid">
          <dt>Trace ID</dt><dd><code>{{ traceReference.traceId }}</code></dd>
          <template v-if="traceReference.spanId"><dt>Span ID</dt><dd><code>{{ traceReference.spanId }}</code></dd></template>
        </dl>
      </section>
      <section class="detail-section">
        <h3>日志来源</h3>
        <dl class="detail-grid">
          <template v-for="row in sourceRows" :key="row.key">
            <dt>{{ row.label }}</dt>
            <dd>
              <span>{{ row.value || '—' }}</span>
              <span v-if="row.filter" class="field-actions">
                <button type="button" :disabled="disabled" :aria-label="`仅看此值：${row.label} ${row.value}`" @click="filterBy(row.filter, 'eq')">仅看此值</button>
                <button type="button" :disabled="disabled" :aria-label="`排除此值：${row.label} ${row.value}`" @click="filterBy(row.filter, 'neq')">排除此值</button>
              </span>
            </dd>
          </template>
          <dt>精确时间</dt>
          <dd>{{ line.timestamp }}</dd>
        </dl>
      </section>
      <section class="detail-section">
        <div class="detail-section-heading">
          <h3>日志原文</h3>
          <button type="button" @click="copy">
            <el-icon><CopyDocument /></el-icon>复制原文
          </button>
        </div>
        <pre class="raw-message">{{ line.message }}</pre>
      </section>
      <section v-if="parsed.fields.length" class="detail-section">
        <h3>
          识别字段 <span>{{ parsed.format }} · 最多展示 100 个字段</span>
        </h3>
        <dl class="detail-grid">
          <template
            v-for="(row, index) in fieldRows"
            :key="`${row.key}:${index}`"
            ><dt>{{ row.key }}</dt>
            <dd>
              <span>{{ row.value }}</span>
              <span v-if="row.filter" class="field-actions">
                <button type="button" :disabled="disabled" :aria-label="`仅看此值：${row.key} ${row.value}`" @click="filterBy(row.filter, 'eq')">仅看此值</button>
                <button type="button" :disabled="disabled" :aria-label="`排除此值：${row.key} ${row.value}`" @click="filterBy(row.filter, 'neq')">排除此值</button>
              </span>
            </dd></template
          >
        </dl>
      </section>
      <section
        v-if="Object.keys(line.labels || {}).length"
        class="detail-section"
      >
        <h3>
          日志标签 <span>{{ Object.keys(line.labels || {}).length }} 项</span>
        </h3>
        <dl class="detail-grid">
          <template v-for="row in labelRows" :key="row.key"
            ><dt>{{ row.key }}</dt>
            <dd>
              <span>{{ row.value }}</span>
              <span v-if="row.filter" class="field-actions">
                <button type="button" :disabled="disabled" :aria-label="`仅看此值：标签 ${row.key} ${row.value}`" @click="filterBy(row.filter, 'eq')">仅看此值</button>
                <button type="button" :disabled="disabled" :aria-label="`排除此值：标签 ${row.key} ${row.value}`" @click="filterBy(row.filter, 'neq')">排除此值</button>
              </span>
            </dd></template
          >
        </dl>
      </section>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import { CopyDocument } from '@element-plus/icons-vue'
import type { LoggingFieldFilter, LoggingLogLine } from '@/api/kubernetes'
import { createLoggingFieldFilter, loggingMessageFieldFilters } from './loggingFieldFilters'
import { logTraceReference } from './loggingTraceNavigation'
import {
  copyLogText,
  inspectLogFields,
  normalizeLogLevel,
} from './loggingPresentation'
const props = defineProps<{ modelValue: boolean; line?: LoggingLogLine; disabled?: boolean; traceNavigation?: boolean; timeZone?: string }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; filter: [LoggingFieldFilter]; trace: [LoggingLogLine] }>()
const traceReference = computed(() => logTraceReference(props.line))
const parsed = computed(() => inspectLogFields(props.line?.message || ''))
const sourceRows = computed(() => ([
  { key: 'namespace', label: '命名空间', value: props.line?.namespace },
  { key: 'pod', label: 'Pod', value: props.line?.pod },
  { key: 'container', label: '容器', value: props.line?.container },
]).map(row => ({ ...row, filter: row.value ? createLoggingFieldFilter('label', row.key, row.value) : undefined })))
const fieldRows = computed(() => {
  const filters = loggingMessageFieldFilters(props.line?.message || '')
  return parsed.value.fields.map(([key, value]) => ({ key, value, filter: filters.find(filter => filter.field === key && filter.value === value) }))
})
const labelRows = computed(() => Object.entries(props.line?.labels || {}).map(([key, value]) => ({ key, value, filter: createLoggingFieldFilter('label', key, value) })))
function filterBy(filter: LoggingFieldFilter, operator: LoggingFieldFilter['operator']) {
  if (!props.disabled) emit('filter', { ...filter, operator })
}
async function copy() {
  if (await copyLogText(props.line?.message || ''))
    ElMessage.success('日志已复制')
  else ElMessage.warning('复制失败，请选中原文后复制')
}
</script>

<style scoped>
.line-details {
  display: grid;
  gap: 22px;
  color: #273142;
}
.detail-intro {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  color: #667183;
  font-size: 12px;
}
.detail-level {
  font-size: 11px;
  padding: 3px 7px;
  border-radius: 4px;
  background: #edf0f5;
  color: #526176;
  font-weight: 600;
}
.detail-level.error {
  color: #a32635;
  background: #fcecef;
}
.detail-level.warn {
  color: #805319;
  background: #fcf3df;
}
.detail-level.info {
  color: #246b55;
  background: #e6f4ee;
}
.detail-section {
  min-width: 0;
}
.detail-section h3 {
  margin: 0 0 12px;
  font-size: 13px;
  font-weight: 600;
  color: #273142;
}
.detail-section h3 span {
  color: #687386;
  margin-left: 7px;
  font-weight: 400;
  font-size: 11px;
}
.detail-section-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.detail-section-heading h3 {
  margin: 0;
}
.detail-section-heading button {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: #705521;
  font-size: 12px;
  border: 1px solid #ded6c6;
  padding: 6px 10px;
  border-radius: 5px;
  background: #fffdf7;
  cursor: pointer;
}
.detail-grid {
  display: grid;
  grid-template-columns: minmax(90px, 120px) minmax(0, 1fr);
  margin: 0;
  border: 1px solid #e4e8ee;
  border-radius: 7px;
  overflow: hidden;
}
.detail-grid dt,
.detail-grid dd {
  padding: 10px 12px;
  border-bottom: 1px solid #e9ecf1;
  font-size: 12px;
  line-height: 1.65;
  overflow-wrap: anywhere;
}
.detail-grid dt {
  color: #657083;
  background: #f8f9fb;
}
.detail-grid dd {
  margin: 0;
  font-family: ui-monospace, SFMono-Regular, Consolas, monospace;
  white-space: pre-wrap;
}
.field-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 6px;
  white-space: normal;
}
.field-actions button {
  min-height: 28px;
  border: 1px solid #ded6c6;
  border-radius: 4px;
  padding: 3px 8px;
  background: #fffdf7;
  color: #705521;
  font-family: inherit;
  font-size: 12px;
  line-height: 1.5;
  cursor: pointer;
}
.field-actions button:hover:not(:disabled) {
  background: #f6f1e7;
}
.field-actions button:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}
.detail-grid dt:nth-last-child(2),
.detail-grid dd:last-child {
  border-bottom: 0;
}
.raw-message {
  background: #171f2b !important;
  color: #e0e7f0 !important;
  padding: 15px;
  border-radius: 7px;
  font:
    12px/1.85 ui-monospace,
    SFMono-Regular,
    Consolas,
    monospace;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 320px;
  overflow: auto;
  margin: 0;
}
:focus-visible {
  outline: 2px solid #9f7c27;
  outline-offset: 2px;
}
@media (max-width: 500px) {
  .detail-grid {
    grid-template-columns: 95px minmax(0, 1fr);
  }
}
</style>
