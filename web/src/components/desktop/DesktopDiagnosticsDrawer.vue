<template>
  <el-drawer :model-value="modelValue" title="会话诊断" size="min(480px, 100vw)" @update:model-value="emit('update:modelValue', $event)">
    <div class="diagnostics-meta">
      <span>会话 #{{ sessionId }}</span>
      <el-button size="small" :disabled="!connected" :loading="marking" @click="markStall">标记卡顿</el-button>
    </div>
    <p v-if="markMessage" class="diagnostics-status" role="status">{{ markMessage }}</p>
    <p v-if="loadError" class="diagnostics-status" role="status">暂时无法读取诊断，稍后会自动重试。</p>
    <p v-else-if="!data" class="diagnostics-status" role="status">{{ loading ? '正在读取诊断' : '暂无诊断数据' }}</p>
    <template v-if="data">
      <section v-for="link in links" :key="link.title" class="diagnostics-section">
        <h3>{{ link.title }}</h3>
        <dl>
          <div><dt>往返延迟</dt><dd>{{ milliseconds(link.sample?.rttMs) }}</dd></div>
          <div><dt>最长写入耗时</dt><dd>{{ milliseconds(link.sample?.maxWriteMs) }}</dd></div>
          <div><dt>平台发出</dt><dd>{{ bytes(link.sample?.sentBytes) }}</dd></div>
          <div><dt>平台收到</dt><dd>{{ bytes(link.sample?.receivedBytes) }}</dd></div>
        </dl>
      </section>
      <section class="diagnostics-section">
        <h3>浏览器与录屏</h3>
        <dl>
          <div><dt>最长主线程任务</dt><dd>{{ milliseconds(data.client?.maxLongTaskMs) }}</dd></div>
          <div><dt>长任务次数</dt><dd>{{ data.client?.longTaskCount ?? '—' }}</dd></div>
          <div><dt>分片上传最长耗时</dt><dd>{{ milliseconds(data.client?.maxRecordingUploadMs) }}</dd></div>
          <div><dt>上传完成分片</dt><dd>{{ data.client?.recordingUploads ?? '—' }}</dd></div>
          <div><dt>待上传分片</dt><dd>{{ data.client?.recordingQueuedChunks ?? '—' }}</dd></div>
          <div><dt>分片积压峰值</dt><dd>{{ data.client?.maxRecordingQueuedChunks ?? '—' }}</dd></div>
          <div><dt>待上传数据</dt><dd>{{ bytes(data.client?.recordingPendingBytes) }}</dd></div>
          <div><dt>最近标记卡顿</dt><dd>{{ formatTime(data.client?.lastStallAt) }}</dd></div>
        </dl>
      </section>
      <p class="diagnostics-status">最近更新 {{ formatTime(data.updatedAt) }}</p>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { getDesktopDiagnostics, submitDesktopDiagnostics, type DesktopSessionDiagnostics } from '@/api/desktopRdp'

const props = defineProps<{ modelValue: boolean; sessionId: number; connected: boolean; siteGatewayName: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()
const data = ref<DesktopSessionDiagnostics | null>(null)
const loading = ref(false)
const loadError = ref(false)
const marking = ref(false)
const markMessage = ref('')
let refresh: (() => Promise<void>) | undefined
const links = computed(() => [
  { title: '浏览器链路', sample: data.value?.browser },
  ...(props.siteGatewayName || data.value?.site ? [{ title: '站点网关链路', sample: data.value?.site }] : []),
])

const milliseconds = (value?: number) => value == null ? '—' : `${value.toLocaleString(undefined, { maximumFractionDigits: 1 })} ms`
const bytes = (value?: number) => {
  if (value == null) return '—'
  if (value < 1024) return `${value} B`
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / 1024 ** 2).toFixed(1)} MiB`
}
const formatTime = (value?: string) => {
  if (!value) return '—'
  const timestamp = new Date(value)
  return Number.isNaN(timestamp.getTime()) || timestamp.getUTCFullYear() < 1970 ? '—' : timestamp.toLocaleString('zh-CN', { hour12: false })
}

watch(() => [props.modelValue, props.sessionId] as const, ([visible, id], _, onCleanup) => {
  data.value = null
  loadError.value = false
  markMessage.value = ''
  marking.value = false
  if (!visible || !id) return

  const controller = new AbortController()
  let pending = false
  const load = async () => {
    if (pending || controller.signal.aborted) return
    pending = true
    try {
      const result = await getDesktopDiagnostics(id, controller.signal)
      if (!controller.signal.aborted) {
        data.value = result
        loadError.value = false
      }
    } catch {
      if (!controller.signal.aborted) loadError.value = true
    } finally {
      if (!controller.signal.aborted) loading.value = false
      pending = false
    }
  }
  refresh = load
  loading.value = true
  void load()
  const timer = setInterval(() => { void load() }, 5_000)
  onCleanup(() => {
    refresh = undefined
    clearInterval(timer)
    controller.abort()
  })
}, { immediate: true })

const markStall = async () => {
  if (marking.value || !props.connected || !props.sessionId || !refresh) return
  const load = refresh
  marking.value = true
  markMessage.value = ''
  try {
    await submitDesktopDiagnostics(props.sessionId, { stallMarked: true })
    if (load !== refresh) return
    markMessage.value = '已记录卡顿时间'
    void load()
  } catch {
    if (load === refresh) markMessage.value = '记录失败，请重试。'
  } finally {
    if (load === refresh) marking.value = false
  }
}
</script>

<style scoped>
.diagnostics-meta { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.diagnostics-section { margin-top: 16px; border-top: 1px solid var(--el-border-color-lighter); padding-top: 12px; }
.diagnostics-section h3 { margin: 0 0 10px; font-size: 14px; color: var(--el-text-color-primary); }
.diagnostics-section dl { margin: 0; display: grid; gap: 8px; }
.diagnostics-section dl > div { display: flex; justify-content: space-between; gap: 12px; font-size: 13px; }
.diagnostics-section dt, .diagnostics-status { color: var(--el-text-color-regular); }
.diagnostics-section dd { margin: 0; text-align: end; font-variant-numeric: tabular-nums; }
.diagnostics-status { font-size: 13px; margin: 12px 0; }
</style>
