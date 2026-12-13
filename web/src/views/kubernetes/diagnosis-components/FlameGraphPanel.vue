<template>
  <div class="flame-graph-panel">
    <div v-if="!attached" class="not-attached">
      <el-empty description="请先选择Pod并连接到进程">
        <template #image>
          <el-icon :size="60" color="#909399"><Connection /></el-icon>
        </template>
      </el-empty>
    </div>

    <div v-else class="panel-content">
      <!-- 工具栏 -->
      <div class="toolbar">
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">采样事件</span>
            <el-select :disabled="loading" v-model="eventType" size="small" style="width: 120px">
              <el-option label="CPU" value="cpu" />
              <el-option label="内存分配" value="alloc" />
              <el-option label="锁竞争" value="lock" />
              <el-option label="Wall Clock" value="wall" />
            </el-select>
          </div>

          <div class="input-group">
            <span class="input-label">采样时长</span>
            <el-input-number
              v-model="duration"
              :disabled="loading"
              :min="5"
              :max="120"
              size="small"
              style="width: 120px"
            />
            <span class="input-suffix">秒</span>
          </div>

          <el-checkbox :disabled="loading" v-model="includeThreads" size="small">
            按线程分组
          </el-checkbox>

          <el-button
            type="primary"
            size="small"
            @click="startProfiling"
            :loading="loading"
            :disabled="loading"
          >
            <el-icon><VideoPlay /></el-icon>
            {{ loading ? `采样中 (${countdown}s)` : '开始采样' }}
          </el-button>

          <el-button
            size="small"
            @click="stopProfiling"
            :disabled="!loading || stopping"
            type="danger"
          >
            <el-icon><VideoPause /></el-icon>
            {{ stopping ? '停止中' : '停止' }}
          </el-button>
        </div>

        <div class="toolbar-tips">
          <el-icon><InfoFilled /></el-icon>
          <span>提示：火焰图采样期间会对应用产生轻微性能影响，建议采样时长 10-60 秒</span>
        </div>
      </div>

      <!-- 采样进度 -->
      <div class="progress-section" v-if="loading">
        <el-progress
          :percentage="progressPercent"
          :stroke-width="8"
          :format="formatProgress"
          status="warning"
        />
        <p class="progress-text">正在采样分析，请稍候...</p>
      </div>

      <!-- 火焰图显示 -->
      <div class="flame-graph-section" v-if="flameGraphHtml && !loading">
        <div class="section-header">
          <span>火焰图结果</span>
          <div class="header-actions">
            <el-tag :type="isEmptyFlameGraph ? 'warning' : 'info'" size="small">
              {{ eventTypeLabel }} | {{ lastDuration }}秒
              <span v-if="isEmptyFlameGraph"> (无数据)</span>
            </el-tag>
            <el-button size="small" @click="openInNewWindow">
              <el-icon><FullScreen /></el-icon>
              新窗口打开
            </el-button>
            <el-button size="small" @click="downloadHtml">
              <el-icon><Download /></el-icon>
              下载 HTML
            </el-button>
          </div>
        </div>
        <!-- 空火焰图警告 -->
        <el-alert
          v-if="isEmptyFlameGraph"
          title="采样数据为空"
          type="warning"
          :closable="false"
          style="margin: 12px"
        >
          <template #default>
            <div>采样期间没有捕获到所选事件，可能的原因：</div>
            <ul style="margin: 8px 0 0 20px; padding: 0;">
              <li>应用在采样期间处于空闲状态</li>
              <li>采样时长太短</li>
              <li>应用在采样期间没有活动</li>
            </ul>
            <div style="margin-top: 8px;">建议：增加采样时长或选择 Wall Clock 事件重试</div>
          </template>
        </el-alert>
        <div class="flame-graph-container">
          <iframe
            ref="flameIframe"
            :srcdoc="flameGraphHtml"
            frameborder="0"
            width="100%"
            height="600"
            sandbox="allow-scripts allow-same-origin"
          ></iframe>
        </div>
      </div>

      <!-- 空状态 -->
      <div class="empty-state" v-if="!flameGraphHtml && !loading">
        <el-empty description="点击「开始采样」生成火焰图">
          <template #image>
            <div class="flame-icon">
              <el-icon :size="80" color="#f56c6c"><Histogram /></el-icon>
            </div>
          </template>
        </el-empty>
        <div class="event-type-guide">
          <h4>采样事件类型说明</h4>
          <div class="guide-items">
            <div class="guide-item">
              <el-tag type="danger" effect="plain">CPU</el-tag>
              <span>分析 CPU 热点，查看哪些方法消耗最多 CPU 时间</span>
            </div>
            <div class="guide-item">
              <el-tag type="warning" effect="plain">内存分配</el-tag>
              <span>分析内存分配热点，查看哪些方法分配最多内存</span>
            </div>
            <div class="guide-item">
              <el-tag type="primary" effect="plain">锁竞争</el-tag>
              <span>分析锁竞争情况，查看线程阻塞等待的位置</span>
            </div>
            <div class="guide-item">
              <el-tag type="info" effect="plain">Wall Clock</el-tag>
              <span>分析墙钟时间，包括 I/O 等待、sleep 等</span>
            </div>
          </div>
        </div>
      </div>

      <!-- 错误信息 -->
      <el-alert
        v-if="errorMessage"
        :title="errorMessage"
        type="error"
        show-icon
        closable
        @close="errorMessage = ''"
        style="margin-top: 16px"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Connection,
  VideoPlay,
  VideoPause,
  Download,
  FullScreen,
  InfoFilled,
  Histogram
} from '@element-plus/icons-vue'
import { generateFlameGraph, stopArthasTask, newArthasTaskId, arthasErrorMessage } from '@/api/arthas'

const props = defineProps<{
  clusterId: number | null
  namespace: string
  pod: string
  container: string
  processId: string
  podUid?: string
  attached: boolean
}>()

const loading = ref(false)
const duration = ref(30)
const eventType = ref('cpu')
const includeThreads = ref(false)
const flameGraphHtml = ref('')
const errorMessage = ref('')
const countdown = ref(0)
const lastDuration = ref(0)
const flameIframe = ref<HTMLIFrameElement | null>(null)
const isEmptyFlameGraph = ref(false)
const stopping = ref(false)
let taskId = '', generation = 0
let requestAbort: AbortController | null = null

let countdownTimer: ReturnType<typeof setInterval> | null = null

// 进度百分比
const progressPercent = computed(() => {
  if (!loading.value || duration.value === 0) return 0
  return Math.min(100, Math.round(((duration.value - countdown.value) / duration.value) * 100))
})

// 事件类型标签
const eventTypeLabel = computed(() => {
  const labels: Record<string, string> = {
    'cpu': 'CPU采样',
    'alloc': '内存分配',
    'lock': '锁竞争',
    'wall': 'Wall Clock'
  }
  return labels[eventType.value] || eventType.value
})

// 格式化进度
const formatProgress = (percentage: number) => {
  return `${percentage}%`
}

function clearTimer() { if (countdownTimer) clearInterval(countdownTimer); countdownTimer = null }
function dispose() {
  generation++
  if (taskId) void stopArthasTask(taskId).catch(() => {})
  requestAbort?.abort(); requestAbort = null; taskId = ''
  clearTimer(); loading.value = false; stopping.value = false
}
const startProfiling = async () => {
  if (!props.attached || !props.clusterId || !props.namespace || !props.pod || !props.container) {
    ElMessage.warning('请先选择进程并连接'); return
  }
  if (loading.value) return
  const ticket = ++generation
  const id = newArthasTaskId(); taskId = id
  const controller = new AbortController(); requestAbort = controller
  loading.value = true; stopping.value = false; errorMessage.value = ''; flameGraphHtml.value = ''
  isEmptyFlameGraph.value = false; countdown.value = duration.value; lastDuration.value = duration.value
  countdownTimer = setInterval(() => { if (countdown.value > 0) countdown.value-- }, 1000)
  try {
    const res = await generateFlameGraph({
      clusterId: props.clusterId, namespace: props.namespace, pod: props.pod, container: props.container,
      processId: props.processId, podUid: props.podUid, taskId: id,
      duration: String(duration.value), event: eventType.value, includeThreads: String(includeThreads.value)
    }, controller.signal)
    if (ticket !== generation) return
    const output = typeof res === 'string' ? res : (res?.data || '')
    const html = extractHtmlContent(output)
    if (!html) { errorMessage.value = '服务端未返回有效火焰图'; return }
    flameGraphHtml.value = html
    isEmptyFlameGraph.value = !html.includes('samples') && !html.includes('<rect') && html.length < 3000
    ElMessage.success(stopping.value ? '采样已停止，已返回当前结果' : '火焰图生成成功')
  } catch (error: any) {
    if (ticket !== generation || controller.signal.aborted) return
    const message = arthasErrorMessage(error)
    if (stopping.value && message.includes('采样已停止')) ElMessage.info(message)
    else errorMessage.value = message
  } finally {
    if (ticket === generation) { clearTimer(); loading.value = false; stopping.value = false; taskId = ''; requestAbort = null }
  }
}
const stopProfiling = async () => {
  if (!taskId || stopping.value) return
  stopping.value = true
  const ticket = generation
  try { await stopArthasTask(taskId) }
  catch (error: any) {
    if (ticket === generation && loading.value) {
      errorMessage.value = arthasErrorMessage(error); stopping.value = false
      // A request that has not registered yet is cancelled through its HTTP context.
      if (error?.response?.status === 404) requestAbort?.abort()
    }
  }
}

// 从输出中提取 HTML 内容
const extractHtmlContent = (output: string): string => {
  // 移除 ANSI 转义码
  let cleaned = output
    .replace(/\x1b\[[0-9;]*m/g, '')
    .replace(/\x1b\[[0-9;]*m/g, '')
    .replace(/\[\d+;\d+m/g, '')
    .replace(/\[\d+m/g, '')

  // 首先尝试从标记中提取
  const startMarker = '---FLAMEGRAPH_START---'
  const endMarker = '---FLAMEGRAPH_END---'

  const markerStart = cleaned.indexOf(startMarker)
  const markerEnd = cleaned.indexOf(endMarker)

  if (markerStart !== -1 && markerEnd !== -1 && markerEnd > markerStart) {
    const htmlContent = cleaned.substring(markerStart + startMarker.length, markerEnd).trim()
    if (htmlContent) {
      return htmlContent
    }
  }

  // 回退：查找 HTML 内容
  // profiler 输出的 HTML 可能以 <!DOCTYPE html> 或 <html> 开头
  const htmlStart = cleaned.indexOf('<!DOCTYPE html>')
  const htmlStartAlt = cleaned.indexOf('<html')

  let startIndex = -1
  if (htmlStart !== -1) {
    startIndex = htmlStart
  } else if (htmlStartAlt !== -1) {
    startIndex = htmlStartAlt
  }

  if (startIndex === -1) {
    return ''
  }

  // 查找 HTML 结束
  const htmlEnd = cleaned.lastIndexOf('</html>')
  if (htmlEnd === -1) {
    return ''
  }

  return cleaned.substring(startIndex, htmlEnd + 7)
}

// 在新窗口打开
const openInNewWindow = () => {
  if (!flameGraphHtml.value) return

  const newWindow = window.open('', '_blank')
  if (newWindow) {
    newWindow.document.write(flameGraphHtml.value)
    newWindow.document.close()
  }
}

// 下载 HTML
const downloadHtml = () => {
  if (!flameGraphHtml.value) return

  const blob = new Blob([flameGraphHtml.value], { type: 'text/html' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `flamegraph-${eventType.value}-${Date.now()}.html`
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

onUnmounted(dispose)
watch(() => [props.attached, props.clusterId, props.namespace, props.pod, props.podUid, props.container, props.processId], () => {
  dispose(); flameGraphHtml.value = ''; errorMessage.value = ''; isEmptyFlameGraph.value = false
})
</script>

<style scoped>
.flame-graph-panel {
  min-height: 400px;
}

.not-attached {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 400px;
}

.panel-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

/* 工具栏 */
.toolbar {
  padding: 16px;
  background: #f8f9fa;
  border-radius: 6px;
  border: 1px solid #e9ecef;
}

.toolbar-row {
  display: flex;
  gap: 16px;
  align-items: center;
  flex-wrap: wrap;
}

.input-group {
  display: flex;
  align-items: center;
  gap: 8px;
}

.input-label {
  font-size: 13px;
  color: #606266;
  white-space: nowrap;
}

.input-suffix {
  font-size: 13px;
  color: #909399;
}

.toolbar-tips {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid #e9ecef;
  font-size: 12px;
  color: #909399;
}

/* 进度 */
.progress-section {
  padding: 24px;
  background: #fff;
  border-radius: 6px;
  border: 1px solid #ebeef5;
  text-align: center;
}

.progress-text {
  margin-top: 12px;
  font-size: 14px;
  color: #606266;
}

/* 火焰图区域 */
.flame-graph-section {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 6px;
  overflow: hidden;
}

.section-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px 16px;
  background: #f5f7fa;
  border-bottom: 1px solid #ebeef5;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.header-actions {
  display: flex;
  gap: 8px;
  align-items: center;
}

.flame-graph-container {
  width: 100%;
  height: 600px;
  overflow: hidden;
}

.flame-graph-container iframe {
  width: 100%;
  height: 100%;
  border: none;
}

/* 空状态 */
.empty-state {
  padding: 40px 20px;
  background: #fff;
  border-radius: 6px;
  border: 1px solid #ebeef5;
}

.flame-icon {
  display: flex;
  justify-content: center;
  opacity: 0.6;
}

.event-type-guide {
  max-width: 600px;
  margin: 24px auto 0;
  padding: 20px;
  background: #f8f9fa;
  border-radius: 6px;
}

.event-type-guide h4 {
  margin: 0 0 16px 0;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.guide-items {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.guide-item {
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 13px;
  color: #606266;
}

.guide-item .el-tag {
  flex-shrink: 0;
  width: 80px;
  text-align: center;
}
</style>
