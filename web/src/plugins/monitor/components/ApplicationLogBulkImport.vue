<template>
  <el-drawer v-model="visible" title="批量接入日志" size="min(1120px, 100vw)" append-to-body class="application-log-bulk-drawer" :close-on-click-modal="!working" :before-close="close">
    <el-steps :active="step" finish-status="success" simple class="bulk-steps"><el-step title="扫描目录" /><el-step title="选择应用" /><el-step title="接入结果" /></el-steps>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" class="bulk-error" />
    <template v-if="step === 0">
      <el-form label-position="top" class="scan-form" @submit.prevent="scan">
        <el-form-item label="作用主机" required><el-select v-model="form.hostId" filterable placeholder="选择 Agent 主机"><el-option v-for="h in hosts" :key="h.id" :label="`${h.name} (${h.ip})`" :value="h.id" /></el-select></el-form-item>
        <el-form-item label="公共目录" required><el-input v-model="form.root" placeholder="/usr/local/telewave/WorkSpace" /></el-form-item>
        <div class="bulk-grid"><el-form-item label="服务目录匹配"><el-input v-model="form.servicePattern" placeholder="twms-*" /></el-form-item><el-form-item label="日志子目录"><el-input v-model="form.logSubdir" placeholder="logs" /></el-form-item></div>
        <p v-if="scanPath" class="scan-path">扫描路径 <code>{{ scanPath }}</code></p>
      </el-form>
      <div v-if="scanning" class="scan-progress" role="status"><el-icon class="is-loading"><Loading /></el-icon><span>等待 Agent 扫描目录</span><el-button link @click="cancelScan">取消扫描</el-button></div>
    </template>
    <template v-else-if="step === 1">
      <div class="selection-heading"><strong>{{ candidates.length }} 个应用 · 已选 {{ selections.length }} 个</strong><el-input v-model="search" clearable placeholder="搜索应用或目录" aria-label="搜索扫描结果" /></div>
      <el-table ref="table" :data="filtered" row-key="application" max-height="400" @selection-change="rows => selections = rows" empty-text="没有匹配的日志目录">
        <el-table-column type="selection" reserve-selection :selectable="selectable" width="44" />
        <el-table-column label="应用 / 日志目录" min-width="275"><template #default="{ row }"><strong class="app-name">{{ row.application }}</strong><div class="directory">{{ row.directory }}</div></template></el-table-column>
        <el-table-column label="类型" width="90"><template #default="{ row }">{{ profileName(row.profile) }}</template></el-table-column>
        <el-table-column label="采集文件" min-width="255"><template #default="{ row }"><el-select v-if="selectable(row)" v-model="files[row.application]" multiple collapse-tags collapse-tags-tooltip placeholder="选择文件" aria-label="选择采集文件"><el-option v-for="f in row.files" :key="f.name" :value="f.name" :label="f.name" /></el-select><span v-else>{{ row.files.map(f => f.name).join('、') || '—' }}</span></template></el-table-column>
        <el-table-column label="最近更新" min-width="160"><template #default="{ row }">{{ latest(row) }}</template></el-table-column>
        <el-table-column label="接入状态" width="100"><template #default="{ row }"><el-tag :type="row.existingId ? 'success' : row.error ? 'danger' : row.files.length ? 'info' : 'warning'">{{ row.existingId ? '已接入' : row.error ? '不可接入' : row.files.length ? '可接入' : '空目录' }}</el-tag></template></el-table-column>
      </el-table>
      <el-collapse class="bulk-policy" v-model="policyOpen"><el-collapse-item title="规则模板与通知" name="templates"><div class="bulk-grid">
        <el-form-item v-for="profile in selectedProfiles" :key="profile" :label="`${profileName(profile)} 模板`"><el-select v-model="templateIds[profile]" clearable placeholder="仅采集日志"><el-option v-for="t in templates.filter(t => t.profile === profile)" :key="t.id" :label="t.name" :value="t.id!" /></el-select></el-form-item>
        <el-form-item label="通知通道"><el-select v-model="channelIds" multiple clearable placeholder="选择已有告警通道"><el-option v-for="c in channels" :key="c.id" :label="c.name" :value="c.id" /></el-select></el-form-item>
      </div></el-collapse-item></el-collapse>
    </template>
    <template v-else>
      <div class="result-counts"><span><strong>{{ results.filter(r => r.status === 'created').length }}</strong> 已接入</span><span><strong>{{ results.filter(r => r.status === 'skipped').length }}</strong> 已跳过</span><span><strong>{{ results.filter(r => r.status === 'failed').length }}</strong> 失败</span></div>
      <el-table :data="results" empty-text="没有执行结果"><el-table-column prop="application" label="应用" min-width="250" /><el-table-column label="结果" width="100"><template #default="{ row }"><el-tag :type="row.status === 'failed' ? 'danger' : row.status === 'created' ? 'success' : 'info'">{{ row.status === 'failed' ? '失败' : row.status === 'created' ? '已接入' : '已跳过' }}</el-tag></template></el-table-column><el-table-column prop="message" label="详情" min-width="280" /></el-table>
    </template>
    <template #footer><div class="bulk-footer"><span v-if="step === 1">{{ selections.length }} 个应用待接入</span><div><el-button :disabled="working" @click="close()">{{ step === 2 ? '完成' : '取消' }}</el-button><el-button v-if="step === 0" type="primary" :loading="scanning" :disabled="!form.hostId || !scanRoot" @click="scan">扫描目录</el-button><el-button v-if="step === 1" :disabled="working" @click="step = 0">重新扫描</el-button><el-button v-if="step === 1" type="primary" :loading="creating" :disabled="!selections.length" @click="create">接入所选应用</el-button><el-button v-if="step === 2 && results.some(r => r.status === 'failed')" @click="retry">重试失败项</el-button></div></div></template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref } from 'vue'
import { Loading } from '@element-plus/icons-vue'
import { bulkCreateApplicationLogs, getApplicationLogDiscovery, getApplicationLogTemplates, startApplicationLogDiscovery } from '@/api/applicationLogs'
import type { ApplicationLogBulkResult, ApplicationLogDiscoveredSource, ApplicationLogTemplate } from '@/api/applicationLogs'

defineProps<{ hosts: { id: number; name: string; ip: string }[]; channels: { id: number; name: string }[] }>()
const emit = defineEmits<{ completed: [] }>()
const visible = ref(false), step = ref(0), scanning = ref(false), creating = ref(false), error = ref(''), search = ref(''), jobId = ref('')
const form = reactive({ hostId: undefined as number | undefined, root: '', servicePattern: 'twms-*', logSubdir: 'logs' })
const scanRoot = computed(() => form.root.trim().replace(/\/+$/, ''))
const scanPath = computed(() => {
  const pattern = form.servicePattern.trim(), subdir = form.logSubdir.trim()
  return scanRoot.value && pattern && subdir ? `${scanRoot.value}/${pattern}/${subdir}` : ''
})
const candidates = ref<ApplicationLogDiscoveredSource[]>([]), selections = ref<ApplicationLogDiscoveredSource[]>([]), templates = ref<ApplicationLogTemplate[]>([]), results = ref<ApplicationLogBulkResult[]>([])
const files = reactive<Record<string, string[]>>({}), templateIds = reactive<Record<string, number>>({}), channelIds = ref<number[]>([]), policyOpen = ref(['templates'])
const table = ref(), working = computed(() => scanning.value || creating.value)
const filtered = computed(() => candidates.value.filter(c => `${c.application} ${c.directory}`.toLowerCase().includes(search.value.toLowerCase())))
const selectedProfiles = computed(() => [...new Set(selections.value.map(c => c.profile))])
let generation = 0, timer: ReturnType<typeof setTimeout> | undefined
const errorText = (e: any) => e?.response?.data?.message || e?.message || '操作失败，请重试'
const profileName = (s: string) => ({ java: 'Java', nginx: 'Nginx', generic: '逐行日志', empty: '空目录' }[s] || s)
const selectable = (c: ApplicationLogDiscoveredSource) => !c.existingId && !c.error && c.files.length > 0
function latest(c: ApplicationLogDiscoveredSource) { const times = c.files.map(f => new Date(f.modifiedAt).getTime()).filter(Number.isFinite); return times.length ? new Date(Math.max(...times)).toLocaleString('zh-CN', { hour12: false }) : '—' }
async function open(hostId?: number) { visible.value = true; step.value = 0; error.value = ''; form.hostId = hostId; results.value = []; candidates.value = []; selections.value = []; channelIds.value = []; try { templates.value = (await getApplicationLogTemplates()).list; for (const p of ['java', 'nginx', 'generic']) templateIds[p] = templates.value.find(t => t.profile === p)?.id || 0 } catch (e) { error.value = errorText(e) } }
function cancelScan() { ++generation; if (timer) clearTimeout(timer); scanning.value = false }
function close(done?: () => void) { if (creating.value) return; cancelScan(); visible.value = false; if (done) done() }
async function scan() {
  if (scanning.value || !form.hostId || !scanRoot.value) return
  cancelScan(); const version = generation; scanning.value = true; error.value = ''; search.value = ''
  try {
    const job = await startApplicationLogDiscovery({ hostId: form.hostId, root: scanRoot.value, servicePattern: form.servicePattern.trim(), logSubdir: form.logSubdir.trim() })
    if (version !== generation) return
    jobId.value = job.id
    const started = Date.now()
    const poll = async () => {
      if (version !== generation) return
      try {
        const view = await getApplicationLogDiscovery(job.id)
        if (version !== generation) return
        if (view.status === 'completed') {
          candidates.value = view.result?.candidates || []; selections.value = []; Object.keys(files).forEach(k => delete files[k])
          for (const row of candidates.value) files[row.application] = row.profile === 'java' ? row.files.filter(f => ['log_error.log', 'log_warn.log'].includes(f.name)).map(f => f.name) : row.files.filter(f => /^(error|access|host\.access|proxy\.access|websocket\.access)\.log$/.test(f.name)).slice(0, 8).map(f => f.name)
          scanning.value = false; step.value = 1; await nextTick(); table.value?.clearSelection(); return
        }
        if (view.status !== 'pending') throw new Error(view.result?.error || '扫描任务已过期，请重新扫描')
        if (Date.now() - started > 120000) throw new Error('Agent 尚未返回扫描结果，请检查 Agent 连接后重试')
        timer = setTimeout(() => void poll(), 2000)
      } catch (e) { if (version === generation) { error.value = errorText(e); scanning.value = false } }
    }
    await poll()
  } catch (e) { if (version === generation) { error.value = errorText(e); scanning.value = false } }
}
async function create() {
  if (!selections.value.length || creating.value) return
  if (selections.value.some(c => !files[c.application]?.length || files[c.application].length > 8)) { error.value = '请为所选应用选择 1 至 8 个日志文件'; return }
  creating.value = true; error.value = ''
  try { const response = await bulkCreateApplicationLogs({ discoveryId: jobId.value, selections: selections.value.map(c => ({ application: c.application, files: files[c.application] })), templateIds, channelIds: channelIds.value, enabled: true }); results.value = response.list; step.value = 2; emit('completed') } catch (e) { error.value = errorText(e) } finally { creating.value = false }
}
async function retry() { const failed = new Set(results.value.filter(r => r.status === 'failed').map(r => r.application)); step.value = 1; selections.value = []; await nextTick(); table.value?.clearSelection(); for (const c of candidates.value) if (failed.has(c.application)) table.value?.toggleRowSelection(c, true) }
onBeforeUnmount(cancelScan)
defineExpose({ open })
</script>

<style>
.application-log-bulk-drawer .scan-path{margin:0;color:#526176;overflow-wrap:anywhere}.application-log-bulk-drawer .scan-path code{margin-left:8px}
.application-log-bulk-drawer{--el-color-primary:#2563eb;--el-color-primary-light-9:#eff6ff;color:#26364a}.application-log-bulk-drawer .el-button--primary{background:#2563eb!important;border-color:#2563eb!important}.application-log-bulk-drawer .el-select{width:100%}.application-log-bulk-drawer .bulk-steps{margin:0 0 28px;background:#f5f7fb}.application-log-bulk-drawer .bulk-error{margin-bottom:20px}.application-log-bulk-drawer .scan-form{max-width:780px}.application-log-bulk-drawer .bulk-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.application-log-bulk-drawer .scan-progress{display:flex;align-items:center;gap:12px;padding:22px 0;color:#526176}.application-log-bulk-drawer .selection-heading{display:flex;justify-content:space-between;gap:20px;align-items:center;margin:0 0 18px}.application-log-bulk-drawer .selection-heading .el-input{max-width:320px}.application-log-bulk-drawer .app-name{font-weight:500}.application-log-bulk-drawer .directory{margin-top:6px;color:#64748b;overflow-wrap:anywhere}.application-log-bulk-drawer th.el-table__cell{background:#f5f7fb;color:#526176}.application-log-bulk-drawer .el-table__cell{padding:13px 0}.application-log-bulk-drawer .bulk-policy{margin-top:24px}.application-log-bulk-drawer .el-collapse-item__header{font-size:16px;font-weight:600}.application-log-bulk-drawer .bulk-footer{display:flex;align-items:center;justify-content:space-between;gap:16px}.application-log-bulk-drawer .bulk-footer>div{margin-left:auto}.application-log-bulk-drawer .result-counts{display:flex;gap:40px;padding:6px 0 28px}.application-log-bulk-drawer .result-counts strong{font-size:26px;font-weight:600;margin-right:7px}@media(max-width:650px){.application-log-bulk-drawer .bulk-grid{grid-template-columns:1fr}.application-log-bulk-drawer .selection-heading{align-items:flex-start;flex-direction:column}.application-log-bulk-drawer .bulk-footer{align-items:flex-end;flex-direction:column}}
</style>
