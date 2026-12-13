<template>
  <section class="history-panel">
    <el-form v-if="canEdit" class="history-form" label-position="top" @submit.prevent="submit">
      <el-form-item label="补采文件">
        <el-select v-model="file" placeholder="选择采集文件" aria-label="补采文件">
          <el-option v-for="name in source.files" :key="name" :value="name" :label="name" />
        </el-select>
      </el-form-item>
      <el-form-item label="补采时间">
        <el-date-picker v-model="jobRange" type="datetimerange" range-separator="至"
          start-placeholder="开始时间" end-placeholder="结束时间" :disabled-date="outsideJobDays" />
      </el-form-item>
      <el-button type="primary" :disabled="!canStart" :loading="busy" @click="submit">开始补采</el-button>
    </el-form>
    <p v-if="canEdit && !capable" class="hint">开始补采需要 Agent 0.2.24 或更高版本。</p>
    <p v-else-if="canEdit && !source.enabled" class="hint">启动日志源后可以补采历史。</p>
    <p v-else-if="canEdit && cutoff <= minimum" class="hint">日志源接入时间已超出 14 天留存窗口。</p>
    <p v-else-if="canEdit" class="hint">按原始时间补采接入前的日志，每次最多读取文件末尾 64 MiB。补采日志可在下方查询。</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />

    <el-table :data="jobs" empty-text="暂无补采任务" class="history-jobs">
      <el-table-column prop="file" label="文件" min-width="145" />
      <el-table-column label="时间范围" min-width="275">
        <template #default="{ row }">{{ formatTime(row.startAt) }} 至 {{ formatTime(row.endAt) }}</template>
      </el-table-column>
      <el-table-column label="状态" min-width="145">
        <template #default="{ row }">
          <el-tag :type="row.status === 'failed' ? 'danger' : row.status === 'completed' ? 'success' : 'info'">{{ statusText[row.status as ApplicationLogBackfill['status']] }}</el-tag>
          <el-progress v-if="row.snapshotBytes && active(row)" :percentage="progress(row)" :stroke-width="5" />
          <p v-if="row.lastError" class="hint">{{ row.lastError }}</p>
        </template>
      </el-table-column>
      <el-table-column label="补采结果" min-width="150">
        <template #default="{ row }">
          <div>已入库 {{ row.imported }} 条</div>
          <div v-if="row.skipped" class="hint">跳过 {{ row.skipped }} 条</div>
          <div v-if="row.snapshotBytes > maxReadBytes" class="hint">已限制到文件末尾 64 MiB</div>
        </template>
      </el-table-column>
      <el-table-column label="操作" min-width="160">
        <template #default="{ row }">
          <el-button v-if="row.imported" link type="primary" @click="queryJob(row)">查看日志</el-button>
          <template v-if="canEdit && active(row)">
            <el-button v-if="row.status === 'paused'" link type="primary" :disabled="busy" @click="changeState(row, 'resume')">继续</el-button>
            <el-button v-else link :disabled="busy" @click="changeState(row, 'pause')">暂停</el-button>
            <el-button link :disabled="busy" @click="changeState(row, 'cancel')">取消任务</el-button>
          </template>
        </template>
      </el-table-column>
    </el-table>

    <div class="history-query">
      <el-date-picker v-model="queryRange" type="datetimerange" range-separator="至"
        start-placeholder="开始时间" end-placeholder="结束时间" />
      <el-select v-model="level" clearable placeholder="全部级别" aria-label="历史日志级别">
        <el-option v-for="name in ['ERROR', 'WARN', 'INFO', 'DEBUG']" :key="name" :value="name" :label="name" />
      </el-select>
      <el-input v-model="pattern" clearable placeholder="搜索历史日志" @keyup.enter="search" />
      <el-button :loading="querying" :disabled="!queryRange?.length" @click="search">查询历史</el-button>
    </div>
    <el-alert v-if="truncated" title="结果超过 500 条，请缩小时间范围" type="warning" :closable="false" />
    <ApplicationLogReader title="历史日志" :lines="lines" :loading="querying" :queried="queried" :context-enabled="false" />
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  listApplicationLogBackfills, queryApplicationLogs, setApplicationLogBackfillState, startApplicationLogBackfill,
} from '@/api/applicationLogs'
import type { ApplicationLogBackfill, ApplicationLogBackfillAction, ApplicationLogLine, ApplicationLogSource } from '@/api/applicationLogs'
import ApplicationLogReader from './ApplicationLogReader.vue'

const props = defineProps<{ source: ApplicationLogSource; canEdit: boolean; agentVersion?: string }>()
const maxReadBytes = 64 * 1024 * 1024
const day = 24 * 60 * 60 * 1000
const cutoff = computed(() => props.source.createdAt ? Date.parse(props.source.createdAt) : 0)
const minimum = ref(Date.now() - 14 * day + 120000)
const capable = computed(() => {
  const version = props.agentVersion?.match(/^opshub-agent\/(\d+)\.(\d+)\.(\d+)$/)
  return !!version && (Number(version[1]) > 0 || Number(version[2]) > 2 || (Number(version[2]) === 2 && Number(version[3]) >= 24))
})
type DateRange = [Date, Date] | null
const defaultRange = (): DateRange => cutoff.value > minimum.value
  ? [new Date(Math.max(cutoff.value - day, minimum.value)), new Date(cutoff.value)]
  : null
const jobRange = ref<DateRange>(defaultRange())
const queryRange = ref<DateRange>(defaultRange())
const file = ref(props.source.files.includes('log_warn.log') ? 'log_warn.log' : props.source.files[0] || '')
const jobs = ref<ApplicationLogBackfill[]>([])
const busy = ref(false)
const error = ref('')
const lines = ref<ApplicationLogLine[]>([])
const level = ref('')
const pattern = ref('')
const querying = ref(false)
const queried = ref(false)
const truncated = ref(false)
const statusText = { queued: '等待 Agent', running: '补采中', paused: '已暂停', completed: '已完成', failed: '失败', cancelled: '已取消' }
const active = (row: ApplicationLogBackfill) => ['queued', 'running', 'paused'].includes(row.status)
let disposed = false
let loadingJobs = false
let timer: ReturnType<typeof setInterval> | undefined
let queryGeneration = 0

const canStart = computed(() => {
  const range = jobRange.value
  return props.canEdit && props.source.enabled && capable.value && props.source.files.includes(file.value) &&
    !!range && range[0] < range[1] && range[0].getTime() >= minimum.value &&
    range[1].getTime() <= cutoff.value && !jobs.value.some(active)
})
const outsideJobDays = (date: Date) => date.getTime() >= cutoff.value || date.getTime() + day < minimum.value
const formatTime = (value: string) => new Date(value).toLocaleString('zh-CN', { hour12: false })
const errorText = (err: any) => err?.response?.data?.message || err?.message || '历史日志操作失败'

function progress(row: ApplicationLogBackfill) {
  const first = Math.max(0, row.snapshotBytes - maxReadBytes)
  return Math.max(0, Math.min(100, Math.floor((row.offset - first) * 100 / Math.max(row.snapshotBytes - first, 1))))
}

async function loadJobs() {
  if (loadingJobs) return
  loadingJobs = true
  try {
    const result = await listApplicationLogBackfills(props.source.id)
    if (disposed) return
    jobs.value = result.list
    const serverMinimum = Date.parse(result.minimumTime)
    if (Number.isFinite(serverMinimum)) minimum.value = serverMinimum
  } catch (err) {
    if (!disposed) error.value = errorText(err)
  } finally {
    loadingJobs = false
  }
}

async function submit() {
  if (!canStart.value || busy.value || !jobRange.value) return
  busy.value = true
  error.value = ''
  try {
    const [start, end] = jobRange.value
    const result = await startApplicationLogBackfill(props.source.id, { file: file.value, startAt: start.toISOString(), endAt: end.toISOString() })
    if (!disposed) {
      jobs.value = [result, ...jobs.value]
      queryRange.value = [start, end]
    }
  } catch (err) {
    if (!disposed) error.value = errorText(err)
  } finally {
    busy.value = false
  }
}

async function changeState(row: ApplicationLogBackfill, action: ApplicationLogBackfillAction) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await setApplicationLogBackfillState(props.source.id, row.id, action)
    if (!disposed) jobs.value = jobs.value.map(item => item.id === result.id ? result : item)
  } catch (err) {
    if (!disposed) error.value = errorText(err)
  } finally {
    busy.value = false
  }
}

async function search() {
  if (!queryRange.value) return
  const [start, end] = queryRange.value
  const version = ++queryGeneration
  querying.value = true
  error.value = ''
  try {
    const result = await queryApplicationLogs(props.source.id, {
      historical: true, start: start.toISOString(), end: end.toISOString(), level: level.value,
      pattern: pattern.value, limit: 500,
    })
    if (disposed || version !== queryGeneration) return
    lines.value = result.lines
    truncated.value = result.truncated
    queried.value = true
  } catch (err) {
    if (!disposed && version === queryGeneration) error.value = errorText(err)
  } finally {
    if (!disposed && version === queryGeneration) querying.value = false
  }
}

function queryJob(row: ApplicationLogBackfill) {
  queryRange.value = [new Date(Math.max(Date.parse(row.startAt), minimum.value)), new Date(row.endAt)]
  void search()
}

onMounted(() => {
  void loadJobs()
  timer = setInterval(() => {
    if (jobs.value.some(row => row.status === 'queued' || row.status === 'running')) void loadJobs()
  }, 5000)
})
onBeforeUnmount(() => {
  disposed = true
  if (timer) clearInterval(timer)
})
</script>

<style scoped>
.history-form, .history-query { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 12px; }
.history-form :deep(.el-form-item) { margin-bottom: 0; }
.history-form :deep(.el-select) { width: 210px; }
.history-query { align-items: center; margin: 20px 0 12px; }
.history-query :deep(.el-select) { width: 120px; }
.history-query :deep(.el-input) { max-width: 245px; }
.history-jobs { margin: 12px 0; }
.hint { color: #64748b; font-size: 12px; margin: 6px 0; }
</style>
