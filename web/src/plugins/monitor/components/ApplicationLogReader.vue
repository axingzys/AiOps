<template>
  <section class="application-log-reader" :aria-busy="loading">
    <header><span>{{ title || '查询结果' }} <strong>{{ lines.length }}</strong> 条</span><div class="reader-actions"><el-checkbox v-model="wrap">自动换行</el-checkbox><el-button :disabled="!lines.length" @click="exportLines('text')">导出 TXT</el-button><el-button :disabled="!lines.length" @click="exportLines('json')">导出 JSON</el-button></div></header>
    <el-skeleton v-if="loading && !lines.length" :rows="6" animated />
    <el-empty v-else-if="!lines.length" :description="queried ? '此时间范围内没有匹配日志' : '请选择条件查询日志'" :image-size="64" />
    <ol v-else class="log-lines" :class="{ nowrap: !wrap }">
      <li v-for="(line, index) in lines" :key="`${line.timestamp}:${index}`">
        <div class="line-meta"><time>{{ time(line.timestamp) }}</time><span class="log-level" :class="normalizeLogLevel(line.level)">{{ line.level || 'LOG' }}</span><div class="line-actions"><button type="button" @click="showDetails(line)">详情</button><button v-if="contextEnabled" type="button" @click="emit('context', line)">上下文</button><button type="button" @click="copy(line.message)">复制</button></div></div>
        <pre class="message" :class="{ expanded: expanded.has(index) }">{{ line.message }}</pre><button v-if="line.message.includes('\n') || line.message.length > 300" type="button" class="expand-line" @click="toggle(index)">{{ expanded.has(index) ? '收起' : '展开完整日志' }}</button>
      </li>
    </ol>
    <el-drawer v-model="detailsVisible" title="日志详情" size="min(700px, 100vw)" append-to-body>
      <template v-if="selected"><dl class="detail-meta"><dt>时间</dt><dd>{{ time(selected.timestamp) }}</dd><dt>级别</dt><dd>{{ selected.level || 'LOG' }}</dd><dt v-if="selected.labels?.filename">文件</dt><dd v-if="selected.labels?.filename">{{ selected.labels.filename }}</dd></dl><div class="details-heading"><h3>日志原文</h3><el-button @click="copy(selected.message)">复制</el-button></div><pre class="detail-message">{{ selected.message }}</pre><template v-if="fields.fields.length"><h3>识别字段</h3><dl class="detail-fields"><template v-for="([key, value], index) in fields.fields" :key="index"><dt>{{ key }}</dt><dd>{{ value }}</dd></template></dl></template></template>
    </el-drawer>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { ApplicationLogLine } from '@/api/applicationLogs'
import { copyLogText, inspectLogFields, normalizeLogLevel } from '@/views/kubernetes/logging-workbench/loggingPresentation'
const props = withDefaults(defineProps<{ lines: ApplicationLogLine[]; loading?: boolean; queried?: boolean; title?: string; contextEnabled?: boolean }>(), { contextEnabled: true })
const emit = defineEmits<{ context: [line: ApplicationLogLine] }>()
const wrap = ref(true), expanded = ref(new Set<number>()), detailsVisible = ref(false), selected = ref<ApplicationLogLine>()
const fields = computed(() => inspectLogFields(selected.value?.message || ''))
const time = (v: string) => new Date(v).toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' })
function toggle(i: number) { const next = new Set(expanded.value); if (next.has(i)) next.delete(i); else next.add(i); expanded.value = next }
function showDetails(line: ApplicationLogLine) { selected.value = line; detailsVisible.value = true }
async function copy(value: string) { if (await copyLogText(value)) ElMessage.success('已复制'); else ElMessage.error('复制失败') }
function exportLines(format: string) { const text = format === 'json' ? JSON.stringify(props.lines, null, 2) : props.lines.map(line => `${line.timestamp} ${line.level || 'LOG'} ${line.message}`).join('\n\n'); const url = URL.createObjectURL(new Blob([text], { type: format === 'json' ? 'application/json;charset=utf-8' : 'text/plain;charset=utf-8' })); const a = document.createElement('a'); a.href = url; a.download = `application-logs-${Date.now()}.${format === 'json' ? 'json' : 'txt'}`; a.click(); URL.revokeObjectURL(url) }
watch(() => props.lines, () => { expanded.value = new Set() })
</script>
<style scoped>
.application-log-reader{min-width:0;color:#334155}header,.reader-actions,.line-meta,.line-actions,.details-heading{display:flex;align-items:center;gap:14px}header{justify-content:space-between;flex-wrap:wrap;padding:14px 0;border-bottom:1px solid #e5eaf1}header strong{margin:0 5px}.reader-actions{flex-wrap:wrap}.log-lines{list-style:none;padding:0;margin:0}.log-lines li{padding:15px 0;border-bottom:1px solid #edf0f5}.line-meta{font-size:13px;color:#64748b;flex-wrap:wrap}.line-meta time{font-variant-numeric:tabular-nums}.line-actions{margin-left:auto}.line-actions button,.expand-line{border:0;background:transparent;color:#2563eb;padding:2px 0;cursor:pointer;font-size:13px}.line-actions button:focus-visible,.expand-line:focus-visible{outline:2px solid #2563eb;outline-offset:4px}.log-level{font-size:12px;font-weight:600;padding:2px 6px;border-radius:3px;background:#f1f5f9}.log-level.error{color:#b91c1c;background:#fef2f2}.log-level.warn{color:#a16207;background:#fffbeb}.log-level.info{color:#2563eb;background:#eff6ff}.message{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:13px;line-height:1.75;margin:10px 0 4px;white-space:pre-wrap;overflow-wrap:anywhere;max-height:5.25em;overflow:hidden;color:#334155}.message.expanded{max-height:none}.nowrap .message{white-space:pre;overflow-x:auto}.detail-message{background:#f6f8fb;border:1px solid #e5eaf1;border-radius:6px;padding:16px;white-space:pre-wrap;overflow-wrap:anywhere;line-height:1.75;color:#334155}.detail-meta,.detail-fields{display:grid;grid-template-columns:72px minmax(0,1fr);gap:12px}.detail-meta dt,.detail-fields dt{color:#64748b}.detail-meta dd,.detail-fields dd{margin:0;overflow-wrap:anywhere}.details-heading{justify-content:space-between}.details-heading h3{font-size:16px}@media(max-width:700px){.line-actions{margin-left:0}.reader-actions{gap:8px}.message{font-size:12px}}
</style>
