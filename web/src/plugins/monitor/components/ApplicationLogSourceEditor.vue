<template>
  <el-drawer v-model="visible" :title="form.id ? '编辑日志源' : '新增日志源'" size="min(560px, 100vw)"
    append-to-body class="application-log-source-drawer" :show-close="!saving"
    :close-on-click-modal="!saving" :close-on-press-escape="!saving">
    <el-form label-position="top" :disabled="saving" @submit.prevent="save">
      <el-form-item label="名称" required><el-input v-model="form.name" maxlength="120" /></el-form-item>
      <el-form-item label="作用主机" required>
        <el-select v-model="form.hostId" filterable :disabled="!!form.id" placeholder="选择主机">
          <el-option v-for="host in hosts" :key="host.id" :label="`${host.name} (${host.ip})`" :value="host.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="采集方式">Agent</el-form-item>
      <el-form-item label="应用标识" required>
        <el-input v-model="form.application" :disabled="!!form.id" placeholder="例如 twms-brace-zuul" maxlength="120" />
      </el-form-item>
      <el-form-item label="宿主机日志目录" required>
        <el-input v-model="form.directory" placeholder="/usr/local/telewave/WorkSpace/twms-brace-zuul/logs"
          @change="form.id && scan()" />
      </el-form-item>
      <el-form-item label="日志格式">
        <el-select v-model="form.format">
          <el-option label="Java 多行日志" value="java" />
          <el-option label="逐行日志（Nginx 等）" value="line" />
        </el-select>
      </el-form-item>
      <el-form-item label="日志文件" required>
        <template v-if="form.id">
          <div class="file-picker">
            <el-select v-model="selectedFiles" multiple filterable :multiple-limit="8" :loading="scanning"
              :disabled="!scanResult || !scanResult.files.length" placeholder="选择已扫描的日志文件"
              aria-label="选择已扫描的日志文件">
              <el-option v-for="file in scanResult?.files || []" :key="file.name" :label="file.name" :value="file.name">
                <span>{{ file.name }}</span>
                <span class="file-meta">{{ formatSize(file.size) }} · {{ formatDate(file.modifiedAt) }}</span>
              </el-option>
            </el-select>
            <el-button :loading="scanning" @click="scan">扫描文件</el-button>
          </div>
          <p v-if="scanning" class="file-note" role="status">等待 Agent 返回日志文件</p>
          <p v-else-if="scanError" class="file-note file-error" role="alert">{{ scanError }}</p>
          <p v-else-if="scanResult" class="file-note" role="status">
            扫描到 {{ scanResult.files.length }} 个日志文件 · {{ formatDate(scanResult.scannedAt) }}
          </p>
          <div v-if="scanResult && missingFiles.length" class="file-note file-error" role="alert">
            <span>文件不存在或不可扫描</span>
            <el-tag v-for="name in missingFiles" :key="name" type="danger" closable
              @close="form.files = form.files.filter(file => file !== name)">{{ name }}</el-tag>
          </div>
          <p v-else-if="!scanResult && form.files.length" class="file-note">
            当前配置 {{ form.files.join('、') }}
          </p>
        </template>
        <el-select v-else v-model="form.files" multiple filterable allow-create default-first-option
          :multiple-limit="8" placeholder="输入文件名并按回车">
          <el-option v-for="name in form.files" :key="name" :label="name" :value="name" />
        </el-select>
      </el-form-item>
      <el-form-item label="启动采集"><el-switch v-model="form.enabled" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="saving" :disabled="!canSave" @click="save">保存日志源</el-button>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getApplicationLogDiscovery, saveApplicationLogSource, startApplicationLogDiscovery } from '@/api/applicationLogs'
import type { ApplicationLogDiscoveredSource, ApplicationLogSource } from '@/api/applicationLogs'

defineProps<{ hosts: { id: number; name: string; ip: string }[] }>()
const emit = defineEmits<{ saved: [] }>()

const newForm = () => ({
  id: undefined as number | undefined,
  hostId: undefined as number | undefined,
  name: '', application: '', directory: '', files: ['log_error.log', 'log_warn.log', 'log_info.log'],
  format: 'java', enabled: true, collectorMode: 'agent',
})
const form = reactive(newForm())
const visible = ref(false)
const saving = ref(false)
const scanning = ref(false)
const scanError = ref('')
const scanResult = ref<{
  id: string
  expiresAt: string
  scannedAt: string
  files: ApplicationLogDiscoveredSource['files']
}>()
const directory = computed(() => form.directory.trim().replace(/\/+$/, ''))
let original: { directory: string; files: string[] } | undefined
let generation = 0
let pollTimer: ReturnType<typeof setTimeout> | undefined

const available = computed(() => new Set(scanResult.value?.files.map(file => file.name) || []))
const missingFiles = computed(() => form.files.filter(name => !available.value.has(name)))
const selectedFiles = computed({
  get: () => form.files.filter(name => available.value.has(name)),
  set: (names: string[]) => { form.files = [...names, ...missingFiles.value] },
})
const filesChanged = computed(() => !original || directory.value !== original.directory ||
  form.files.join('\0') !== original.files.join('\0'))
const canSave = computed(() => !!form.hostId && !!form.name.trim() && !!form.application.trim() &&
  !!directory.value && form.files.length > 0 && form.files.length <= 8 &&
  (!form.id || (scanResult.value ? !missingFiles.value.length : !filesChanged.value)))

function clearScan() {
  generation++
  if (pollTimer) clearTimeout(pollTimer)
  scanning.value = false
  scanResult.value = undefined
  scanError.value = ''
}
watch([visible, directory], clearScan, { flush: 'sync' })
onBeforeUnmount(clearScan)

async function open(source?: Partial<ApplicationLogSource>) {
  Object.assign(form, newForm(), source && {
    id: source.id,
    hostId: source.hostId,
    name: source.name ?? '',
    application: source.application ?? '',
    directory: source.directory ?? '',
    files: source.files?.length ? [...source.files] : ['log_error.log', 'log_warn.log', 'log_info.log'],
    enabled: source.enabled ?? true,
    format: source.format || 'java',
  })
  original = source?.id ? { directory: directory.value, files: [...form.files] } : undefined
  visible.value = true
  if (source?.id) {
    await nextTick()
    void scan()
  }
}

// The deployed Agent scans an exact child and relative subdirectory. Use the
// current directory's final two components so package/logs and logs both work.
async function scan() {
  if (!visible.value || !form.hostId || saving.value || scanning.value) return
  clearScan()
  const requested = directory.value
  const split = requested.split('/')
  const logSubdir = split.pop() || ''
  const servicePattern = split.pop() || ''
  const root = split.join('/')
  const segment = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}$/
  if (!requested.startsWith('/') || root.length < 5 || root.length > 900 ||
      split.slice(1).some(part => !part || part === '.' || part === '..') ||
      !segment.test(servicePattern) || !segment.test(logSubdir)) {
    scanError.value = '此目录无法使用当前 Agent 的目录扫描，请核对日志目录'
    return
  }
  const version = generation
  scanning.value = true
  const started = Date.now()
  const errorMessage = (err: any) => err?.response?.data?.message || err?.message || '扫描文件失败，请重试'
  function fail(err: unknown) {
    if (version !== generation) return
    scanning.value = false
    scanError.value = errorMessage(err)
  }
  try {
    const job = await startApplicationLogDiscovery({ hostId: form.hostId, root, servicePattern, logSubdir })
    if (version !== generation) return
    const poll = async () => {
      try {
        const status = await getApplicationLogDiscovery(job.id)
        if (version !== generation) return
        if (status.status === 'completed') {
          const match = status.result?.candidates.find(row => row.directory === requested)
          if (!match) throw new Error('Agent 未找到该日志目录')
          if (match.error) throw new Error(match.error)
          scanResult.value = { id: job.id, expiresAt: status.expiresAt, scannedAt: status.result!.scannedAt, files: match.files }
          scanning.value = false
          return
        }
        if (status.status !== 'pending') throw new Error(status.result?.error || '扫描任务已过期，请重新扫描')
        if (Date.now() - started > 90000) throw new Error('Agent 尚未返回文件，请检查连接后重试')
        pollTimer = setTimeout(() => void poll(), 2000)
      } catch (err) {
        fail(err)
      }
    }
    await poll()
  } catch (err) {
    fail(err)
  }
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

const formatDate = (date: string) => new Date(date).toLocaleString('zh-CN', { hour12: false })

async function save() {
  if (!canSave.value || saving.value) return
  if (scanResult.value && Date.parse(scanResult.value.expiresAt) <= Date.now()) {
    clearScan()
    scanError.value = '扫描结果已过期，请重新扫描'
    return
  }
  saving.value = true
  try {
    await saveApplicationLogSource({
      ...form, directory: directory.value, format: form.format === 'java' ? '' : form.format,
      discoveryId: scanResult.value?.id,
    })
    visible.value = false
    ElMessage.success('日志源已保存，Agent 将自动应用配置')
    emit('saved')
  } finally {
    saving.value = false
  }
}

defineExpose({ open })
</script>

<style scoped>
.file-picker { display: flex; align-items: center; gap: 8px; width: 100%; }
.file-picker .el-select { flex: 1; min-width: 0; }
.file-meta { margin-left: 12px; color: #64748b; font-size: 12px; }
.file-note { width: 100%; margin: 4px 0 0; color: #64748b; font-size: 12px; line-height: 1.6; }
.file-note .el-tag { margin-left: 6px; }
.file-error { color: #b91c1c; }
</style>
