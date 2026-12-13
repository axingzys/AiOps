<template>
  <div class="iron-desktop" :aria-busy="connecting">
    <div class="desktop-status" role="status" aria-live="polite">
      <span>{{ connectionLabel }}</span>
      <span>{{ desktopDisplayProfiles[activeMode].label }} · {{ remoteSize.width }} × {{ remoteSize.height }}</span>
      <span v-if="connected && fixedResolutionActive && !fixedSizeMismatch">固定分辨率</span>
      <span v-if="recordingLabel" :class="{ 'status-error': recordingState === 'failed' || recordingState === 'incomplete' }">{{ recordingLabel }}</span>
    </div>
    <div ref="surface" class="desktop-surface" aria-label="Windows 远程桌面" />
    <div v-if="connected && !clipboardVisible && remoteCopyNotice === 'text' && remoteText" class="clipboard-notice" role="status" aria-live="polite">
      <span class="clipboard-notice-text">Windows 已复制新文本</span>
      <el-button size="small" type="primary" @click="copyRemoteText">复制到本机</el-button>
      <el-button size="small" @click="openClipboard">剪贴板</el-button>
      <button type="button" class="clipboard-notice-close" aria-label="关闭剪贴板提示" @click="remoteCopyNotice = null">×</button>
    </div>
    <div v-else-if="connected && !clipboardVisible && remoteCopyNotice === 'files' && remoteFiles.length" class="clipboard-notice" role="status" aria-live="polite">
      <template v-if="remoteFiles.length === 1">
        <span class="clipboard-notice-text" :title="remoteFiles[0]!.displayPath">
          Windows 已复制文件：{{ remoteFiles[0]!.displayPath }}{{ remoteFiles[0]!.size > 0 ? ` (${formatClipboardBytes(remoteFiles[0]!.size)})` : '' }}
          <template v-if="singleRemoteFileRateText"> · {{ singleRemoteFileRateText }}</template>
        </span>
        <template v-if="!remoteFiles[0]!.oversized">
          <template v-if="fileStates[remoteFiles[0]!.fileIndex]?.status === 'downloading'">
            <el-button size="small" aria-label="暂停下载" @click="pauseRemoteFileDownload(remoteFiles[0]!.fileIndex)">暂停</el-button>
            <el-button size="small" type="danger" plain aria-label="取消下载" @click="cancelRemoteFileDownload(remoteFiles[0]!.fileIndex)">取消</el-button>
          </template>
          <template v-else-if="fileStates[remoteFiles[0]!.fileIndex]?.status === 'paused'">
            <el-button size="small" type="primary" aria-label="继续续传" @click="resumeRemoteFileDownload(remoteFiles[0]!.fileIndex)">
              继续续传 ({{ Math.round(fileStates[remoteFiles[0]!.fileIndex]!.percentage) }}%)
            </el-button>
            <el-button size="small" type="danger" plain aria-label="取消下载" @click="cancelRemoteFileDownload(remoteFiles[0]!.fileIndex)">取消</el-button>
          </template>
          <el-button
            v-else
            size="small"
            type="primary"
            @click="downloadRemoteFile(remoteFiles[0]!)"
          >
            {{ noticeDownloadLabel(remoteFiles[0]!) }}
          </el-button>
        </template>
        <span v-else class="clipboard-notice-warn">超过剪贴板下载上限</span>
      </template>
      <template v-else>
        <span class="clipboard-notice-text">Windows 已复制 {{ remoteFiles.length }} 个文件</span>
        <el-button
          v-if="downloadableRemoteFiles.length"
          size="small"
          type="primary"
          :loading="downloadingAllFiles"
          @click="downloadAllRemoteFiles"
        >
          全部下载 ({{ downloadableRemoteFiles.length }})
        </el-button>
      </template>
      <el-button size="small" @click="openClipboard">{{ remoteFiles.length > 1 ? '查看列表' : '剪贴板' }}</el-button>
      <button type="button" class="clipboard-notice-close" aria-label="关闭剪贴板提示" @click="remoteCopyNotice = null">×</button>
    </div>
    <div v-else-if="connected && !clipboardVisible && remoteCopyNotice === 'uploading' && uploadNoticeState" class="clipboard-notice" role="status" aria-live="polite">
      <span class="clipboard-notice-text" :title="uploadNoticeTitle">
        <template v-if="uploadNoticeState.activeTransferring">
          正在粘贴到 Windows：{{ uploadNoticeTitle }} · {{ Math.round(uploadNoticeState.percentage) }}%<template v-if="uploadNoticeRateText"> · {{ uploadNoticeRateText }}</template>
        </template>
        <template v-else>
          已准备粘贴文件：{{ uploadNoticeTitle }}（可在 Windows 资源管理器或桌面按 Ctrl+V）
        </template>
      </span>
      <button type="button" class="clipboard-notice-close" aria-label="关闭剪贴板提示" @click="remoteCopyNotice = null">×</button>
    </div>
    <p v-if="connected && resizeNeedsReconnect" class="resize-notice" role="status">Windows 暂未应用所选分辨率，可重新连接再试。</p>
    <div v-if="connecting || errorMessage" class="desktop-overlay">
      <p v-if="connecting">正在连接 Windows…</p>
      <el-alert v-else :title="errorMessage" type="error" :closable="false" show-icon />
    </div>
    <el-dialog v-model="clipboardVisible" title="剪贴板" width="min(600px, 94vw)" :close-on-click-modal="false">
      <p class="clipboard-help">焦点在远程桌面画面时，可直接按 Ctrl+V 粘贴本机文本（≤ 1 MiB）、截图（≤ 32 MiB）或文件（≤ 2 GiB）；也可在下方手动发送文本。</p>
      <label for="desktop-clipboard-local">发送到 Windows</label>
      <el-input id="desktop-clipboard-local" v-model="localText" type="textarea" :rows="3" :maxlength="1048576" placeholder="在此粘贴文本" />
      <div class="clipboard-actions">
        <el-button v-if="canReadClipboard" @click="readClipboard">读取本机剪贴板</el-button>
        <el-button type="primary" :disabled="!connected || !localText" :loading="sendingClipboard" @click="sendClipboard">发送文本</el-button>
      </div>
      <label for="desktop-clipboard-remote">Windows 已复制的文本</label>
      <el-input id="desktop-clipboard-remote" v-model="remoteText" type="textarea" :rows="3" readonly placeholder="在 Windows 中按 Ctrl+C 复制文本后，会自动同步到本机并显示在这里" />
      <div class="clipboard-actions">
        <el-button :disabled="!remoteText" @click="copyRemoteText">复制到本机</el-button>
      </div>
      <template v-if="fileDownloadEnabled">
        <div class="clipboard-section-header">
          <label class="clipboard-section-label">Windows 已复制的文件</label>
          <el-button
            v-if="downloadableRemoteFiles.length > 1"
            size="small"
            type="primary"
            plain
            :disabled="!connected"
            :loading="downloadingAllFiles"
            @click="downloadAllRemoteFiles"
          >
            全部下载 ({{ downloadableRemoteFiles.length }})
          </el-button>
        </div>
        <p v-if="!remoteFiles.length" class="clipboard-help clipboard-file-empty">
          在 Windows 资源管理器中选中文件按 Ctrl+C，即可在此断点续下到本机（无需安装 Agent，支持暂停/继续与失败分片自动重试）。
        </p>
        <ul v-else class="clipboard-file-list" aria-label="Windows 已复制的文件列表">
          <li v-for="file in remoteFiles" :key="file.fileIndex" class="clipboard-file-item">
            <div class="clipboard-file-meta">
              <span class="clipboard-file-name" :title="file.displayPath">{{ file.displayPath }}</span>
              <span class="clipboard-file-sub">
                <span>{{ file.size > 0 ? formatClipboardBytes(file.size) : '大小待读取' }}</span>
                <span v-if="file.oversized" class="clipboard-file-error">超过剪贴板下载上限，大文件请用「文件管理」传输</span>
                <span v-else-if="fileStates[file.fileIndex]?.status === 'downloading'">
                  下载中 {{ Math.round(fileStates[file.fileIndex]!.percentage) }}%
                  <template v-if="fileStates[file.fileIndex]?.speedLabel"> · {{ fileStates[file.fileIndex]!.speedLabel }}</template>
                  <template v-if="fileStates[file.fileIndex]?.etaLabel"> · {{ fileStates[file.fileIndex]!.etaLabel }}</template>
                </span>
                <span v-else-if="fileStates[file.fileIndex]?.status === 'paused'">
                  已暂停 {{ Math.round(fileStates[file.fileIndex]!.percentage) }}%
                  <template v-if="fileStates[file.fileIndex]?.error">（{{ fileStates[file.fileIndex]!.error }}）</template>
                </span>
                <span v-else-if="fileStates[file.fileIndex]?.status === 'done'" class="clipboard-file-done">已下载</span>
                <span v-else-if="fileStates[file.fileIndex]?.error" class="clipboard-file-error">
                  {{ fileStates[file.fileIndex]!.error }}
                </span>
              </span>
            </div>
            <div class="clipboard-file-actions">
              <template v-if="fileStates[file.fileIndex]?.status === 'downloading'">
                <el-button size="small" @click="pauseRemoteFileDownload(file.fileIndex)">暂停</el-button>
                <el-button size="small" type="danger" plain @click="cancelRemoteFileDownload(file.fileIndex)">取消</el-button>
              </template>
              <template v-else-if="fileStates[file.fileIndex]?.status === 'paused'">
                <el-button size="small" type="primary" :disabled="!connected" @click="resumeRemoteFileDownload(file.fileIndex)">继续续传</el-button>
                <el-button size="small" type="danger" plain @click="cancelRemoteFileDownload(file.fileIndex)">取消</el-button>
              </template>
              <el-button
                v-else
                size="small"
                type="primary"
                :disabled="!connected || file.oversized"
                @click="downloadRemoteFile(file)"
              >
                {{ fileStates[file.fileIndex]?.status === 'done' ? '重新下载' : '下载' }}
              </el-button>
            </div>
          </li>
        </ul>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import * as desktopRdpApi from '@/api/desktopRdp'
import { completeDesktopRecording, confirmDesktopConnected, connectDesktopSession, submitDesktopDiagnostics, uploadDesktopRecordingChunk } from '@/api/desktopRdp'
import {
  MAX_CLIPBOARD_FILE_BYTES,
  MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES,
  MAX_CLIPBOARD_TEXT_LENGTH,
  classifyPasteClipboardData,
  formatClipboardBytes,
  friendlyClipboardFileError,
  getUtf8ByteLength,
  normalizeRemoteClipboardFiles,
  promptDiskDownloadWritable,
  readBlobBytes,
  saveDownloadedClipboardBlob,
  writeLocalClipboardText,
  type DiskDownloadWritable,
  type RdpClipboardFileDescriptor,
  type RdpClipboardFileItem,
  type RdpClipboardTransferProgress,
} from './desktopClipboard'
import {
  createTransferSpeedTracker,
  extractDroppedEntries,
  type DroppedClipboardEntry,
} from './desktopTransferControl'
import { createDesktopRecorder, type RecordingState } from './desktopRecorder'
import {
  createIronRdpClient,
  type CliprdrDownloadController,
  type DesktopShortcutPreset,
  type IronRdpClient,
} from './ironRdpClient'
import { desktopDimensions, desktopDisplayProfiles, desktopFixedSize, isDesktopConnectionMode, type DesktopConnectionMode } from './desktopDisplay'
import { createDesktopResize, type DesktopResizeState, type DesktopSize } from './desktopResize'

interface ClipboardFileTransferState {
  status: 'idle' | 'downloading' | 'paused' | 'done' | 'error'
  percentage: number
  bytesTransferred?: number
  speedLabel?: string
  etaLabel?: string
  error?: string
}

interface ClipboardUploadNoticeState {
  batchKey: string
  fileCount: number
  directoryCount?: number
  currentFileName: string
  totalBytes: number
  percentage: number
  speedLabel?: string
  etaLabel?: string
  activeTransferring: boolean
}

const props = withDefaults(defineProps<{ sessionId: number; connectionMode?: DesktopConnectionMode; fixedResolution?: boolean }>(), { connectionMode: 'high_quality' })
const emit = defineEmits<{ connected: [siteGatewayName?: string]; closed: []; error: [message: string]; 'resize-retry': [needed: boolean] }>()
const surface = ref<HTMLElement>()
const connecting = ref(true)
const connected = ref(false)
const errorMessage = ref('')
const recordingState = ref<RecordingState>()
const activeMode = ref(props.connectionMode)
const remoteSize = ref(desktopDimensions(1280, 720))
const resizeState = ref<DesktopResizeState>('idle')
const clipboardVisible = ref(false)
const localText = ref('')
const remoteText = ref('')
const remoteFiles = ref<RdpClipboardFileItem[]>([])
const fileStates = ref<Record<number, ClipboardFileTransferState>>({})
const remoteCopyNotice = ref<'text' | 'files' | 'uploading' | null>(null)
const uploadNoticeState = ref<ClipboardUploadNoticeState | null>(null)
const downloadingAllFiles = ref(false)
const sendingClipboard = ref(false)
const clipboardEnabled = ref(true)
const fileUploadEnabled = ref(true)
const fileDownloadEnabled = ref(true)
const canReadClipboard = Boolean(window.isSecureContext && navigator.clipboard?.readText)
const controller = new AbortController()
let client: IronRdpClient | undefined
let recorder: ReturnType<typeof createDesktopRecorder> | undefined
let shutdownPromise: Promise<void> | undefined
let resizeObserver: ResizeObserver | undefined
let resizer: ReturnType<typeof createDesktopResize> | undefined
let closedEmitted = false
let diagnosticsTimer: ReturnType<typeof setInterval> | undefined
let diagnosticsRequest: Promise<unknown> | undefined
let longTaskObserver: PerformanceObserver | undefined
let longTaskCount = 0
let maxLongTaskMs = 0
let clipboardFileGeneration = 0
let clipboardUploadGeneration = 0
let uploadPerFileBytes = new Map<number, number>()
const uploadSpeedTracker = createTransferSpeedTracker()
const downloadControllers = new Map<number, CliprdrDownloadController>()
const downloadSpeedTrackers = new Map<number, ReturnType<typeof createTransferSpeedTracker>>()
let remoteClipboardKind: 'unknown' | 'text' | 'files' | 'other' = 'unknown'
let remoteClipboardKnownText = ''
let localClipboardDirty = true
let leftCtrlHeld = false
let rightCtrlHeld = false
let lastPasteUsedMeta = false
let interceptedPasteKeyUp = false
let pendingPasteFallbackTimer: ReturnType<typeof setTimeout> | undefined
let pasteListenersAttached = false
let focusPreSyncInFlight = false
const connectionLabel = computed(() => connecting.value ? '正在连接' : connected.value ? '已连接' : '连接已结束')
const recordingLabel = computed(() => ({ starting: '准备浏览器录像', recording: '浏览器录像中', saving: '正在保存录像，请稍候', complete: '浏览器录像已保存', incomplete: '浏览器录像不完整', failed: '录像保存失败' })[recordingState.value || ''] || '')
const recordingFailed = computed(() => recordingState.value === 'failed' || recordingState.value === 'incomplete')
const downloadableRemoteFiles = computed(() => remoteFiles.value.filter(file => !file.oversized))
const uploadNoticeTitle = computed(() => {
  const state = uploadNoticeState.value
  if (!state) return ''
  if (state.fileCount <= 1 && !state.directoryCount) return state.currentFileName
  if (state.directoryCount) {
    return `${state.currentFileName} 等 ${state.fileCount} 个文件（含 ${state.directoryCount} 个目录）`
  }
  return `${state.currentFileName} 等 ${state.fileCount} 个文件`
})
const uploadNoticeRateText = computed(() => {
  const state = uploadNoticeState.value
  if (!state?.activeTransferring) return ''
  return [state.speedLabel, state.etaLabel].filter(Boolean).join(' · ')
})
const singleRemoteFileRateText = computed(() => {
  if (remoteFiles.value.length !== 1) return ''
  const state = fileStates.value[remoteFiles.value[0]!.fileIndex]
  if (!state) return ''
  if (state.status === 'downloading') {
    return [
      `${Math.round(state.percentage)}%`,
      state.speedLabel,
      state.etaLabel,
    ].filter(Boolean).join(' · ')
  }
  if (state.status === 'paused') {
    return `已暂停 ${Math.round(state.percentage)}%`
  }
  return ''
})

const fixedResolutionActive = computed(() => props.fixedResolution && activeMode.value === 'low_bandwidth')
const fixedSizeMismatch = computed(() => fixedResolutionActive.value && (remoteSize.value.width !== desktopFixedSize.width || remoteSize.value.height !== desktopFixedSize.height))
const resizeNeedsReconnect = computed(() => resizeState.value === 'fallback' || fixedSizeMismatch.value)
watch(resizeNeedsReconnect, needed => emit('resize-retry', needed))
watch(clipboardVisible, visible => {
  if (!visible && connected.value) {
    client?.canvas()?.focus({ preventScroll: true })
  }
})

const dimensions = () => fixedResolutionActive.value ? desktopFixedSize : desktopDimensions(surface.value?.clientWidth || 1280, surface.value?.clientHeight || 720)

const isFileDownloading = (fileIndex: number) => fileStates.value[fileIndex]?.status === 'downloading'

const reportClipboardAudit = (payload: desktopRdpApi.DesktopClipboardFileAuditPayload) => {
  if (!props.sessionId || typeof desktopRdpApi.reportDesktopClipboardFileAudit !== 'function') return
  void desktopRdpApi.reportDesktopClipboardFileAudit(props.sessionId, payload).catch(() => {})
}

const noticeDownloadLabel = (file: RdpClipboardFileItem) => {
  const state = fileStates.value[file.fileIndex]
  if (state?.status === 'downloading') return `下载中 ${Math.round(state.percentage)}%`
  return '下载到本机'
}

const handleRemoteText = async (text: string) => {
  if (!clipboardEnabled.value) return
  remoteText.value = text
  remoteClipboardKind = 'text'
  remoteClipboardKnownText = text
  if (!text) return
  const copied = await writeLocalClipboardText(text, {
    restoreFocus: () => {
      if (clipboardVisible.value) return document.activeElement instanceof HTMLElement ? document.activeElement : null
      if (client?.element && document.activeElement === client.element) {
        return client.canvas() || client.element
      }
      return document.activeElement instanceof HTMLElement ? document.activeElement : null
    },
  })
  if (copied) {
    localClipboardDirty = false
    if (remoteCopyNotice.value === 'text') remoteCopyNotice.value = null
    ElMessage.success({ message: 'Windows 复制的文本已同步到本机剪贴板', grouping: true, duration: 2000 })
  } else {
    if (!document.hidden) localClipboardDirty = false
    if (!clipboardVisible.value) {
      remoteCopyNotice.value = 'text'
    }
  }
}

const handleRemoteNonText = () => {
  if (!clipboardEnabled.value) return
  remoteClipboardKind = 'other'
  remoteClipboardKnownText = ''
  if (!document.hidden) {
    localClipboardDirty = false
  }
}

const handleRemoteFiles = (files: RdpClipboardFileDescriptor[]) => {
  if (!clipboardEnabled.value) return
  remoteClipboardKind = 'files'
  remoteClipboardKnownText = ''
  if (!document.hidden) {
    localClipboardDirty = false
  }
  if (!fileDownloadEnabled.value) return
  for (const ctrl of downloadControllers.values()) ctrl.cancel()
  downloadControllers.clear()
  downloadSpeedTrackers.clear()
  clipboardFileGeneration++
  fileStates.value = {}
  const { items, skippedDirectories } = normalizeRemoteClipboardFiles(files)
  remoteFiles.value = items
  if (!items.length) {
    if (remoteCopyNotice.value === 'files') remoteCopyNotice.value = null
    if (skippedDirectories > 0) {
      ElMessage.info({ message: '所选文件夹为空或仅包含目录结构，请在 Windows 中选择具体文件按 Ctrl+C 复制', grouping: true })
    }
    return
  }
  if (!clipboardVisible.value) {
    remoteCopyNotice.value = 'files'
  }
}

const handleDownloadProgress = (progress: RdpClipboardTransferProgress) => {
  const activeController = downloadControllers.get(progress.fileIndex)
  const maxAllowed = activeController?.streamedToDisk ? MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES : MAX_CLIPBOARD_FILE_BYTES
  if (progress.totalBytes > maxAllowed) {
    const target = remoteFiles.value.find(item => item.fileIndex === progress.fileIndex)
    if (target) target.oversized = true
  }
  const current = fileStates.value[progress.fileIndex]
  if (current?.status !== 'downloading') return
  let tracker = downloadSpeedTrackers.get(progress.fileIndex)
  if (!tracker) {
    tracker = createTransferSpeedTracker()
    downloadSpeedTrackers.set(progress.fileIndex, tracker)
  }
  const rate = tracker.update(progress.bytesTransferred, progress.totalBytes)
  fileStates.value = {
    ...fileStates.value,
    [progress.fileIndex]: {
      status: 'downloading',
      percentage: progress.percentage,
      bytesTransferred: progress.bytesTransferred,
      speedLabel: rate.speedLabel,
      etaLabel: rate.etaLabel,
    },
  }
}

const pauseRemoteFileDownload = (fileIndex: number) => {
  const ctrl = downloadControllers.get(fileIndex)
  const current = fileStates.value[fileIndex]
  if (!ctrl || current?.status !== 'downloading') return
  ctrl.pause()
  fileStates.value = {
    ...fileStates.value,
    [fileIndex]: {
      ...current,
      status: 'paused',
      speedLabel: '',
      etaLabel: '',
    },
  }
}

const resumeRemoteFileDownload = (fileIndex: number) => {
  const ctrl = downloadControllers.get(fileIndex)
  const current = fileStates.value[fileIndex]
  if (!ctrl || current?.status !== 'paused') return
  downloadSpeedTrackers.get(fileIndex)?.reset()
  ctrl.resume()
  fileStates.value = {
    ...fileStates.value,
    [fileIndex]: {
      ...current,
      status: 'downloading',
      error: undefined,
    },
  }
}

const cancelRemoteFileDownload = (fileIndex: number) => {
  const ctrl = downloadControllers.get(fileIndex)
  const target = remoteFiles.value.find(item => item.fileIndex === fileIndex)
  downloadControllers.delete(fileIndex)
  downloadSpeedTrackers.delete(fileIndex)
  ctrl?.cancel()
  fileStates.value = {
    ...fileStates.value,
    [fileIndex]: {
      status: 'idle',
      percentage: 0,
    },
  }
  if (target) {
    reportClipboardAudit({
      direction: 'download',
      filename: target.name,
      path: target.displayPath,
      size: target.size,
      status: 'cancelled',
    })
  }
}

const downloadRemoteFile = async (file: RdpClipboardFileItem): Promise<boolean> => {
  if (!connected.value || !clipboardEnabled.value || !fileDownloadEnabled.value) return false
  if (!client?.startClipboardFileDownload && !client?.downloadClipboardFile) return false
  if (file.oversized) {
    ElMessage.warning(friendlyClipboardFileError('exceeds maximum download limit', file.name))
    return false
  }
  if (fileStates.value[file.fileIndex]?.status === 'paused') {
    resumeRemoteFileDownload(file.fileIndex)
    return false
  }
  if (isFileDownloading(file.fileIndex)) return false

  let resolvedWritable: DiskDownloadWritable | undefined
  if (file.requiresDiskStream) {
    const picked = await promptDiskDownloadWritable(file.name)
    if (picked === 'cancelled') return false
    if (!picked) {
      ElMessage.warning(`文件「${file.name}」超过 256 MiB 浏览器内存上限，请使用「文件管理」下载`)
      return false
    }
    resolvedWritable = picked
  }

  const generation = clipboardFileGeneration
  const tracker = createTransferSpeedTracker()
  downloadSpeedTrackers.set(file.fileIndex, tracker)
  fileStates.value = {
    ...fileStates.value,
    [file.fileIndex]: { status: 'downloading', percentage: 0, bytesTransferred: 0 },
  }
  try {
    let ctrl: CliprdrDownloadController
    if (client.startClipboardFileDownload) {
      ctrl = client.startClipboardFileDownload(file.raw, file.fileIndex, {
        ...(resolvedWritable ? { writable: resolvedWritable } : {}),
        onAutoPaused: (_reason, bytesReceived, totalBytes) => {
          if (generation !== clipboardFileGeneration || controller.signal.aborted) return
          const pct = totalBytes > 0 ? Math.min(100, (bytesReceived / totalBytes) * 100) : 0
          fileStates.value = {
            ...fileStates.value,
            [file.fileIndex]: {
              status: 'paused',
              percentage: pct,
              bytesTransferred: bytesReceived,
              error: '网络抖动已自动暂停，可点击继续续传',
            },
          }
          ElMessage.warning({ message: `下载 ${file.name} 遇到网络波动已自动暂停，点击「继续续传」可接着下载`, grouping: true })
        },
      })
    } else {
      const legacy = client.downloadClipboardFile!(file.raw, file.fileIndex)
      ctrl = {
        transferId: legacy.transferId,
        completion: legacy.completion,
        streamedToDisk: false,
        pause() {},
        resume() {},
        cancel() {},
        isPaused: () => false,
        getBytesReceived: () => file.size,
      }
    }
    downloadControllers.set(file.fileIndex, ctrl)
    const blob = await ctrl.completion
    downloadControllers.delete(file.fileIndex)
    downloadSpeedTrackers.delete(file.fileIndex)
    if (generation !== clipboardFileGeneration || controller.signal.aborted) return false
    if (blob) {
      if (blob.size > MAX_CLIPBOARD_FILE_BYTES) {
        file.oversized = true
        throw new Error('File size exceeds maximum download limit')
      }
      saveDownloadedClipboardBlob(blob, file.name)
    }
    const finalSize = blob?.size ?? file.size
    fileStates.value = {
      ...fileStates.value,
      [file.fileIndex]: { status: 'done', percentage: 100, bytesTransferred: finalSize },
    }
    reportClipboardAudit({
      transferId: String(ctrl.transferId),
      direction: 'download',
      filename: file.name,
      path: file.displayPath,
      size: finalSize,
      status: 'downloaded',
    })
    if (remoteFiles.value.length === 1 && remoteCopyNotice.value === 'files') {
      remoteCopyNotice.value = null
    }
    ElMessage.success({ message: `已下载 ${file.name}`, grouping: true })
    return true
  } catch (error: any) {
    downloadControllers.delete(file.fileIndex)
    downloadSpeedTrackers.delete(file.fileIndex)
    if (generation !== clipboardFileGeneration || controller.signal.aborted) return false
    if (error?.name === 'AbortError' || /cancelled/i.test(String(error?.message || ''))) {
      return false
    }
    const message = friendlyClipboardFileError(error, file.name)
    fileStates.value = {
      ...fileStates.value,
      [file.fileIndex]: { status: 'error', percentage: 0, error: message },
    }
    reportClipboardAudit({
      direction: 'download',
      filename: file.name,
      path: file.displayPath,
      size: file.size,
      status: 'failed',
      error: message,
    })
    ElMessage.error({ message, grouping: true })
    return false
  }
}

const handleUploadProgress = (progress: RdpClipboardTransferProgress) => {
  const current = uploadNoticeState.value
  if (!current) return
  uploadPerFileBytes.set(
    progress.fileIndex,
    Math.min(progress.bytesTransferred, progress.totalBytes || progress.bytesTransferred),
  )
  let totalTransferred = 0
  for (const bytes of uploadPerFileBytes.values()) totalTransferred += bytes
  const percentage = current.totalBytes > 0
    ? Math.min(100, (totalTransferred / current.totalBytes) * 100)
    : progress.percentage
  const rate = uploadSpeedTracker.update(totalTransferred, current.totalBytes)
  uploadNoticeState.value = {
    ...current,
    currentFileName: progress.fileName || current.currentFileName,
    percentage,
    speedLabel: rate.speedLabel,
    etaLabel: rate.etaLabel,
    activeTransferring: true,
  }
}

const handleUploadError = (_message: string, fileName?: string) => {
  const label = fileName ? `「${fileName}」` : ''
  if (remoteCopyNotice.value === 'uploading') remoteCopyNotice.value = null
  uploadNoticeState.value = null
  ElMessage.error({ message: `粘贴文件${label}传输失败，请在本地重新复制后再试`, grouping: true })
}

const waitMs = (ms: number) => new Promise<void>(resolve => setTimeout(resolve, ms))

const isDesktopSurfaceFocused = (): boolean => {
  if (!client?.element) return false
  const active = document.activeElement
  if (!active) return false
  if (active === client.element || client.element.contains(active)) return true
  if (surface.value && (active === surface.value || surface.value.contains(active))) return true
  return false
}

const clearPendingPasteFallback = () => {
  if (pendingPasteFallbackTimer !== undefined) {
    clearTimeout(pendingPasteFallbackTimer)
    pendingPasteFallbackTimer = undefined
  }
}

const triggerRemotePaste = (forceReleaseMeta = false) => {
  if (!connected.value || controller.signal.aborted) return
  client?.triggerPasteKeystroke?.({
    releaseMetaFirst: forceReleaseMeta || lastPasteUsedMeta,
    leftCtrlHeld,
    rightCtrlHeld,
  })
}

const buildEntriesBatchKey = (entries: Array<File | DroppedClipboardEntry>) =>
  entries.map(entry => {
    const rel = 'path' in entry && entry.path ? `${entry.path}\\` : ''
    const dirFlag = 'isDirectory' in entry && entry.isDirectory ? 'D:' : 'F:'
    return `${dirFlag}${rel}${entry.name}:${entry.size}:${entry.lastModified}`
  }).join('|')

const stageClipboardUploadBatch = (
  entries: File[] | DroppedClipboardEntry[],
  options?: { autoTriggerPaste?: boolean; directoryCount?: number; fileCount?: number; totalBytes?: number },
): boolean => {
  if (!connected.value || !clipboardEnabled.value) return false
  if (!fileUploadEnabled.value || !client?.uploadClipboardFiles) {
    ElMessage.warning({ message: '当前会话未启用或无权限粘贴上传文件', grouping: true })
    return false
  }
  if (uploadNoticeState.value?.activeTransferring) {
    ElMessage.info({ message: '当前已有文件正在粘贴传输，请等待传输完成', grouping: true })
    return false
  }
  const batchKey = buildEntriesBatchKey(entries)
  if (uploadNoticeState.value && !uploadNoticeState.value.activeTransferring && uploadNoticeState.value.batchKey === batchKey) {
    if (options?.autoTriggerPaste) triggerRemotePaste()
    return true
  }

  const nonDirItems = entries.filter(item => !('isDirectory' in item && item.isDirectory))
  const fileCount = options?.fileCount ?? nonDirItems.length
  const directoryCount = options?.directoryCount ?? (entries.length - nonDirItems.length)
  const totalBytes = options?.totalBytes ?? nonDirItems.reduce((sum, item) => sum + Math.max(0, item.size), 0)
  const firstName = (nonDirItems[0]?.name || entries[0]?.name || 'file').trim()

  const generation = ++clipboardUploadGeneration
  uploadPerFileBytes = new Map()
  uploadSpeedTracker.reset()
  uploadNoticeState.value = {
    batchKey,
    fileCount,
    ...(directoryCount > 0 ? { directoryCount } : {}),
    currentFileName: firstName,
    totalBytes,
    percentage: 0,
    activeTransferring: false,
  }
  remoteCopyNotice.value = 'uploading'

  try {
    const { completion } = client.uploadClipboardFiles(entries)
    remoteClipboardKind = 'files'
    remoteClipboardKnownText = ''
    localClipboardDirty = false

    void completion.then(() => {
      if (generation !== clipboardUploadGeneration || controller.signal.aborted) return
      const didTransfer = Boolean(uploadNoticeState.value?.activeTransferring) || nonDirItems.every(item => item.size === 0)
      if (!didTransfer) return
      if (remoteCopyNotice.value === 'uploading') remoteCopyNotice.value = null
      uploadNoticeState.value = null
      reportClipboardAudit({
        direction: 'upload',
        filename: fileCount <= 1 ? firstName : `${firstName} 等 ${fileCount} 个文件`,
        size: totalBytes,
        status: 'uploaded',
      })
      ElMessage.success({
        message: fileCount <= 1 && directoryCount === 0
          ? `已粘贴文件 ${firstName}`
          : `已粘贴 ${fileCount} 个文件${directoryCount > 0 ? `（含 ${directoryCount} 个目录）` : ''}`,
        grouping: true,
      })
    }).catch(error => {
      if (generation !== clipboardUploadGeneration || controller.signal.aborted) return
      if (remoteCopyNotice.value === 'uploading') remoteCopyNotice.value = null
      uploadNoticeState.value = null
      const raw = error instanceof Error ? error.message : String(error ?? '')
      if (/already in progress/i.test(raw)) {
        ElMessage.info({ message: '当前已有文件正在粘贴传输，请等待传输完成', grouping: true })
        return
      }
      reportClipboardAudit({
        direction: 'upload',
        filename: firstName,
        size: totalBytes,
        status: 'failed',
        error: raw,
      })
      ElMessage.error({ message: '粘贴文件传输失败，请重试', grouping: true })
    })

    if (options?.autoTriggerPaste) {
      void waitMs(80).then(() => triggerRemotePaste())
    }
    return true
  } catch (error) {
    if (remoteCopyNotice.value === 'uploading') remoteCopyNotice.value = null
    uploadNoticeState.value = null
    const raw = error instanceof Error ? error.message : String(error ?? '')
    if (/already in progress/i.test(raw)) {
      ElMessage.info({ message: '当前已有文件正在粘贴传输，请等待传输完成', grouping: true })
      return false
    }
    ElMessage.error({ message: '发起文件粘贴失败，请重试', grouping: true })
    return false
  }
}

const stageDroppedDataTransfer = async (dataTransfer: DataTransfer | null): Promise<boolean> => {
  if (!connected.value || !clipboardEnabled.value) return false
  if (!fileUploadEnabled.value) {
    ElMessage.warning({ message: '当前会话未启用或无权限上传文件', grouping: true })
    return false
  }
  const extracted = await extractDroppedEntries(dataTransfer)
  if (!extracted.entries.length || extracted.fileCount === 0) {
    if (extracted.directoryCount > 0) {
      ElMessage.info({ message: '所拖拽的文件夹为空，请选择包含文件的目录或文件', grouping: true })
    }
    return false
  }
  if (extracted.oversizedFile) {
    ElMessage.warning({
      message: `文件「${extracted.oversizedFile.name}」超过 2 GiB 剪贴板传输上限，请使用「文件管理」分片断点续传`,
      grouping: true,
    })
    return false
  }
  if (extracted.truncated) {
    ElMessage.warning({ message: '拖拽目录条目过多，已按安全上限截断，建议压缩为 .zip 后传输', grouping: true })
  }
  const ok = stageClipboardUploadBatch(extracted.entries, {
    autoTriggerPaste: false,
    fileCount: extracted.fileCount,
    directoryCount: extracted.directoryCount,
    totalBytes: extracted.totalBytes,
  })
  if (ok) {
    client?.canvas()?.focus({ preventScroll: true })
    ElMessage.success({
      message: extracted.directoryCount > 0
        ? `已将文件夹（${extracted.fileCount} 个文件）挂入 Windows 剪贴板，在目标窗口按 Ctrl+V 即可粘贴`
        : `已将 ${extracted.fileCount} 个文件挂入 Windows 剪贴板，在目标目录按 Ctrl+V 即可粘贴`,
      grouping: true,
      duration: 4000,
    })
  }
  return ok
}

const preSyncLocalTextOnFocus = async () => {
  if (
    focusPreSyncInFlight ||
    !connected.value ||
    !clipboardEnabled.value ||
    clipboardVisible.value ||
    !localClipboardDirty ||
    !window.isSecureContext ||
    !navigator.clipboard?.readText
  ) {
    return
  }
  focusPreSyncInFlight = true
  try {
    const text = await navigator.clipboard.readText()
    if (!connected.value || controller.signal.aborted || !text) return
    if (getUtf8ByteLength(text) > MAX_CLIPBOARD_TEXT_LENGTH || text.length > MAX_CLIPBOARD_TEXT_LENGTH) return
    localText.value = text
    if (remoteClipboardKind === 'text' && remoteClipboardKnownText === text) return
    await client?.sendText(text)
    remoteClipboardKind = 'text'
    remoteClipboardKnownText = text
  } catch {
    // Ignore permission denials silently; direct Ctrl+V paste event works without permission.
  } finally {
    focusPreSyncInFlight = false
  }
}

const onWindowKeyDown = (event: KeyboardEvent) => {
  if (event.code === 'ControlLeft') leftCtrlHeld = true
  else if (event.code === 'ControlRight') rightCtrlHeld = true

  if (!connected.value || !clipboardEnabled.value || clipboardVisible.value || !isDesktopSurfaceFocused()) {
    return
  }
  if (event.altKey || event.shiftKey || event.code !== 'KeyV') {
    return
  }
  const isCtrlV = event.ctrlKey && !event.metaKey
  const isCmdV = event.metaKey && !event.ctrlKey
  if (!isCtrlV && !isCmdV) return

  // Preserve intra-Windows file/bitmap copy-paste when the user copied non-text inside Windows
  // and never switched away from the remote desktop tab/window.
  if (!localClipboardDirty && (remoteClipboardKind === 'files' || remoteClipboardKind === 'other')) {
    if (isCmdV) {
      interceptedPasteKeyUp = true
      event.preventDefault()
      event.stopImmediatePropagation()
      triggerRemotePaste(true)
    }
    return
  }

  lastPasteUsedMeta = isCmdV
  interceptedPasteKeyUp = true
  // Stop <iron-remote-desktop>'s bubble listener from calling preventDefault() or sending a premature V key,
  // allowing the browser's native ClipboardEvent('paste') to fire even on plain HTTP.
  event.stopImmediatePropagation()
  clearPendingPasteFallback()
  pendingPasteFallbackTimer = setTimeout(() => {
    pendingPasteFallbackTimer = undefined
    triggerRemotePaste()
  }, 120)
}

const onWindowKeyUp = (event: KeyboardEvent) => {
  if (event.code === 'ControlLeft') leftCtrlHeld = false
  else if (event.code === 'ControlRight') rightCtrlHeld = false

  if (event.code === 'KeyV' && interceptedPasteKeyUp) {
    interceptedPasteKeyUp = false
    event.preventDefault()
    event.stopImmediatePropagation()
  }
}

const onWindowBlur = () => {
  leftCtrlHeld = false
  rightCtrlHeld = false
  interceptedPasteKeyUp = false
  clearPendingPasteFallback()
  localClipboardDirty = true
}

const onWindowFocus = () => {
  void preSyncLocalTextOnFocus()
}

const onVisibilityChange = () => {
  if (document.hidden) {
    onWindowBlur()
  }
}

const onLocalDocumentCopy = () => {
  if (!isDesktopSurfaceFocused()) {
    localClipboardDirty = true
  }
}

const handleDesktopPaste = async (clipboardData: DataTransfer | null) => {
  const classified = classifyPasteClipboardData(clipboardData)

  switch (classified.kind) {
    case 'directory':
      ElMessage.warning({ message: '暂不支持直接粘贴文件夹，请先压缩为 .zip 后再复制粘贴', grouping: true })
      return

    case 'oversized-text':
      ElMessage.warning({ message: '粘贴文本超过 1 MiB 上限，请保存为 .txt 文件后再复制粘贴', grouping: true })
      return

    case 'oversized-file':
      ElMessage.warning({
        message: `文件「${classified.fileName}」超过 2 GiB 剪贴板粘贴上限，请分卷压缩或通过内网/对象存储传输`,
        grouping: true,
      })
      return

    case 'text': {
      localText.value = classified.text
      if (remoteClipboardKind === 'text' && remoteClipboardKnownText === classified.text) {
        localClipboardDirty = false
        triggerRemotePaste()
        return
      }
      try {
        await client?.sendText(classified.text)
        remoteClipboardKind = 'text'
        remoteClipboardKnownText = classified.text
        localClipboardDirty = false
        await waitMs(60)
        triggerRemotePaste()
      } catch {
        ElMessage.error({ message: '粘贴文本到 Windows 失败，请重试', grouping: true })
      }
      return
    }

    case 'image': {
      if (!client?.sendImagePng) return
      try {
        const bytes = await readBlobBytes(classified.blob)
        await client.sendImagePng(bytes)
        remoteClipboardKind = 'other'
        remoteClipboardKnownText = ''
        localClipboardDirty = false
        await waitMs(80)
        triggerRemotePaste()
      } catch {
        ElMessage.error({ message: '粘贴截图到 Windows 失败，请重试', grouping: true })
      }
      return
    }

    case 'files': {
      if (!fileUploadEnabled.value || !client?.uploadClipboardFiles) {
        ElMessage.warning({ message: '当前会话未启用或无权限粘贴上传文件', grouping: true })
        return
      }
      if (classified.downgradedFromOversizedImage && !uploadNoticeState.value?.activeTransferring) {
        ElMessage.info({
          message: '图片超过 32 MiB 位图上限，已自动转为文件流式粘贴（可在 Windows 资源管理器或桌面粘贴为文件）',
          grouping: true,
          duration: 4000,
        })
      }
      stageClipboardUploadBatch(classified.files, { autoTriggerPaste: true })
      return
    }

    case 'empty':
      triggerRemotePaste()
      return
  }
}

const onWindowPaste = (event: ClipboardEvent) => {
  if (!connected.value || !clipboardEnabled.value || clipboardVisible.value) return
  if (!isDesktopSurfaceFocused() && pendingPasteFallbackTimer === undefined) return
  clearPendingPasteFallback()
  event.preventDefault()
  event.stopImmediatePropagation()
  void handleDesktopPaste(event.clipboardData)
}

const attachDesktopClipboardListeners = () => {
  if (pasteListenersAttached) return
  pasteListenersAttached = true
  window.addEventListener('keydown', onWindowKeyDown, true)
  window.addEventListener('keyup', onWindowKeyUp, true)
  window.addEventListener('paste', onWindowPaste, true)
  window.addEventListener('blur', onWindowBlur)
  window.addEventListener('focus', onWindowFocus)
  document.addEventListener('visibilitychange', onVisibilityChange)
  document.addEventListener('copy', onLocalDocumentCopy, true)
  document.addEventListener('cut', onLocalDocumentCopy, true)
}

const detachDesktopClipboardListeners = () => {
  if (!pasteListenersAttached) return
  pasteListenersAttached = false
  clearPendingPasteFallback()
  window.removeEventListener('keydown', onWindowKeyDown, true)
  window.removeEventListener('keyup', onWindowKeyUp, true)
  window.removeEventListener('paste', onWindowPaste, true)
  window.removeEventListener('blur', onWindowBlur)
  window.removeEventListener('focus', onWindowFocus)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  document.removeEventListener('copy', onLocalDocumentCopy, true)
  document.removeEventListener('cut', onLocalDocumentCopy, true)
}

const downloadAllRemoteFiles = async () => {
  if (downloadingAllFiles.value || !downloadableRemoteFiles.value.length) return
  downloadingAllFiles.value = true
  const generation = clipboardFileGeneration
  try {
    let allSucceeded = true
    for (const file of downloadableRemoteFiles.value) {
      if (generation !== clipboardFileGeneration || !connected.value) break
      const ok = await downloadRemoteFile(file)
      if (!ok) allSucceeded = false
    }
    if (allSucceeded && generation === clipboardFileGeneration && remoteCopyNotice.value === 'files') {
      remoteCopyNotice.value = null
    }
  } finally {
    downloadingAllFiles.value = false
  }
}

const collectLongTasks = (entries: PerformanceEntry[]) => {
  longTaskCount += entries.length
  for (const entry of entries) maxLongTaskMs = Math.max(maxLongTaskMs, Math.round(entry.duration))
}

const publishDiagnostics = () => {
  if (diagnosticsRequest) return
  const sample = {
    ...recorder?.diagnostics(),
    ...(longTaskObserver ? { longTaskCount, maxLongTaskMs } : {}),
  }
  if (!Object.keys(sample).length) return
  diagnosticsRequest = submitDesktopDiagnostics(props.sessionId, sample).catch(() => {})
    .finally(() => { diagnosticsRequest = undefined })
}

const startDiagnostics = () => {
  if (typeof PerformanceObserver !== 'undefined' && PerformanceObserver.supportedEntryTypes?.includes('longtask')) {
    try {
      longTaskObserver = new PerformanceObserver(entries => collectLongTasks(entries.getEntries()))
      longTaskObserver.observe({ type: 'longtask' })
    } catch { longTaskObserver = undefined }
  }
  diagnosticsTimer = setInterval(publishDiagnostics, 15_000)
}

const shutdown = (complete = true, options?: { keepalive?: boolean }): Promise<void> => {
  if (shutdownPromise) {
    if (options?.keepalive) {
      void recorder?.stop(complete, { keepalive: true })
    }
    return shutdownPromise
  }
  detachDesktopClipboardListeners()
  for (const ctrl of downloadControllers.values()) ctrl.cancel()
  downloadControllers.clear()
  downloadSpeedTrackers.clear()
  clearInterval(diagnosticsTimer)
  if (longTaskObserver) {
    collectLongTasks(longTaskObserver.takeRecords())
    longTaskObserver.disconnect()
  }
  if (connected.value && !options?.keepalive) publishDiagnostics()
  connecting.value = false
  connected.value = false
  remoteCopyNotice.value = null
  uploadNoticeState.value = null
  controller.abort()
  resizeObserver?.disconnect()
  resizer?.dispose()
  try { client?.ui.shutdown() } catch { /* A failed handshake has no active session. */ }
  const recorderStopPromise = options?.keepalive
    ? recorder?.stop(complete, { keepalive: true })
    : undefined
  shutdownPromise = Promise.resolve().then(async () => {
    if (recorderStopPromise) await recorderStopPromise
    else await recorder?.stop(complete)
    client?.dispose()
    if (!closedEmitted) { closedEmitted = true; emit('closed') }
  })
  return shutdownPromise
}

const fail = (message: string, recordingComplete = false) => {
  errorMessage.value = message
  emit('error', message)
  void shutdown(recordingComplete)
}

const friendlyConnectionError = (error: any) => {
  const backendMessage = error?.response?.data?.message
  if (typeof backendMessage === 'string' && backendMessage) return backendMessage
  const kind = typeof error?.kind === 'function' ? error.kind() : undefined
  if (kind === 1 || kind === 2 || kind === 3) return 'Windows 登录失败，请检查该主机绑定的凭据和远程登录权限'
  if (kind === 4 || kind === 5) return '无法建立远程桌面通道，请检查网关和目标主机连接'
  return '远程桌面连接失败或已中断，请重新发起连接'
}

onMounted(async () => {
  try {
    const updateSize = (size: DesktopSize) => {
      if (resizer) resizer.acknowledge(size)
      else remoteSize.value = size
    }
    attachDesktopClipboardListeners()
    client = await createIronRdpClient(
      surface.value!,
      controller.signal,
      text => { void handleRemoteText(text) },
      updateSize,
      {
        onRemoteNonText: handleRemoteNonText,
        onRemoteFiles: handleRemoteFiles,
        onDownloadProgress: handleDownloadProgress,
        onUploadProgress: handleUploadProgress,
        onUploadError: handleUploadError,
      },
    )
    if (controller.signal.aborted) return
    const response = await connectDesktopSession(props.sessionId, {
      ...dimensions(), connectionMode: activeMode.value, ...(fixedResolutionActive.value ? { fixedResolution: true } : {}),
    })
    if (controller.signal.aborted) return
    if (isDesktopConnectionMode(response.connectionMode)) activeMode.value = response.connectionMode
    remoteSize.value = desktopDimensions(response.width || dimensions().width, response.height || dimensions().height)
    const gateway = new URL(response.gatewayUrl, window.location.href)
    if (gateway.origin !== window.location.origin) throw new Error('Invalid desktop gateway origin')
    gateway.protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    clipboardEnabled.value = response.clipboardEnabled !== false
    fileUploadEnabled.value = clipboardEnabled.value && response.fileUploadEnabled !== false
    fileDownloadEnabled.value = clipboardEnabled.value && response.fileDownloadEnabled !== false
    client.setClipboardEnabled(clipboardEnabled.value)
    client.setFileUploadEnabled?.(fileUploadEnabled.value)
    client.setFileDownloadEnabled?.(fileDownloadEnabled.value)
    const builder = client.ui.configBuilder()
      .withUsername(response.username).withPassword(response.password)
      .withDestination(response.destination).withProxyAddress(gateway.href).withAuthToken(response.authToken)
      .withDesktopSize(remoteSize.value)
      .withExtension(client.displayControl())
      .withExtension(client.performanceFlags(response.performanceFlags ?? desktopDisplayProfiles[activeMode.value].performanceFlags))
    if (response.domain) builder.withServerDomain(response.domain)
    const session = await client.ui.connect(builder.build())
    if (controller.signal.aborted) { client.dispose(); return }
    remoteSize.value = { width: session.initialDesktopSize.width, height: session.initialDesktopSize.height }
    client.fit()
    await confirmDesktopConnected(props.sessionId)
    if (controller.signal.aborted) { client.dispose(); return }
    if (response.recording?.enabled) {
      const canvas = client.canvas()
      if (!canvas) throw new Error('远程桌面画布未就绪，无法开始录像')
      const { enabled: _, ...limits } = response.recording
      const profile = desktopDisplayProfiles[activeMode.value]
      try { recorder = createDesktopRecorder(canvas, {
        upload: (seq, chunk, opts) => uploadDesktopRecordingChunk(props.sessionId, seq, chunk, opts),
        complete: (result, opts) => completeDesktopRecording(props.sessionId, result, opts),
      }, { state: state => { recordingState.value = state }, failure: msg => fail(msg, false) }, { frameRate: profile.frameRate, videoBitsPerSecond: profile.videoBitsPerSecond, ...limits }) }
      catch (error) { fail(error instanceof Error ? error.message : '浏览器无法开始录像，请使用新版 Chrome 或 Edge'); return }
    }
    connecting.value = false
    connected.value = true
    void preSyncLocalTextOnFocus()
    startDiagnostics()
    emit('connected', response.siteGatewayName)
    if (!fixedResolutionActive.value) {
      resizer = createDesktopResize(remoteSize.value, {
        request: size => client?.resize(size),
        confirmed: size => { remoteSize.value = size },
        state: state => { resizeState.value = state },
      })
    }
    resizeObserver = new ResizeObserver(() => {
      if (!connected.value || !surface.value?.clientWidth || !surface.value.clientHeight) return
      client?.fit()
      resizer?.viewport(dimensions())
    })
    resizeObserver.observe(surface.value!)
    void session.run().then(() => shutdown(true)).catch(error => {
      if (!shutdownPromise) fail(friendlyConnectionError(error), Boolean(recorder) && !recordingFailed.value)
    })
  } catch (error: any) {
    if (!controller.signal.aborted) fail(friendlyConnectionError(error))
  }
})

const readClipboard = async () => {
  try { localText.value = (await navigator.clipboard.readText()).slice(0, MAX_CLIPBOARD_TEXT_LENGTH) }
  catch { ElMessage.info('浏览器未允许读取剪贴板，请手动粘贴到输入框') }
}
const sendClipboard = async () => {
  if (!connected.value || !clipboardEnabled.value) return
  sendingClipboard.value = true
  try {
    await client?.sendText(localText.value)
    remoteClipboardKind = 'text'
    remoteClipboardKnownText = localText.value
    localClipboardDirty = false
    ElMessage.success('文本已发送，请在 Windows 目标窗口按 Ctrl+V')
  }
  catch { ElMessage.error('发送剪贴板文本失败，请重试') }
  finally { sendingClipboard.value = false }
}
const copyRemoteText = async () => {
  if (!remoteText.value) return
  const copied = await writeLocalClipboardText(remoteText.value)
  if (copied) {
    if (remoteCopyNotice.value === 'text') remoteCopyNotice.value = null
    ElMessage.success('已复制到本机剪贴板')
    return
  }
  const textarea = document.getElementById('desktop-clipboard-remote') as HTMLTextAreaElement | null
  textarea?.focus()
  textarea?.select()
  ElMessage.info('浏览器未允许自动写入剪贴板，已选中文本，请按 Ctrl+C 复制')
}
const openClipboard = () => {
  if (!clipboardEnabled.value) { ElMessage.info('当前桌面会话未启用剪贴板'); return }
  remoteCopyNotice.value = null
  clipboardVisible.value = true
}
const ctrlAltDel = () => { if (connected.value) client?.ui.ctrlAltDel() }
const sendShortcut = (preset: DesktopShortcutPreset) => {
  if (!connected.value) return
  if (client?.sendShortcut) {
    client.sendShortcut(preset)
  } else if (preset === 'ctrl_alt_del') {
    client?.ui.ctrlAltDel()
  }
  client?.canvas()?.focus({ preventScroll: true })
}
onBeforeUnmount(() => { void shutdown(false) })
defineExpose({ shutdown, openClipboard, ctrlAltDel, sendShortcut, stageDroppedDataTransfer, recordingFailed })
</script>

<style scoped>
.iron-desktop { position: relative; height: 100%; min-width: 0; min-height: 0; overflow: hidden; display: flex; flex-direction: column; background: #020617; color: #cbd5e1; }
.desktop-status { display: flex; flex-shrink: 0; gap: 16px; padding: 5px 12px; font-size: 12px; background: #111827; flex-wrap: wrap; }
.desktop-surface { flex: 1; min-width: 0; min-height: 0; overflow: hidden; }
.clipboard-notice { position: absolute; top: 40px; right: 12px; z-index: 5; max-width: min(560px, calc(100% - 24px)); display: flex; align-items: center; gap: 8px; padding: 8px 12px; border-radius: 6px; border: 1px solid rgba(148, 163, 184, 0.3); background: rgba(15, 23, 42, 0.94); color: #f8fafc; font-size: 12px; box-shadow: 0 8px 24px rgba(2, 6, 23, 0.45); }
.clipboard-notice-text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.clipboard-notice-warn { color: #fca5a5; white-space: nowrap; }
.clipboard-notice-close { border: none; background: transparent; color: #94a3b8; font-size: 16px; line-height: 1; padding: 0 2px; cursor: pointer; }
.clipboard-notice-close:hover { color: #f8fafc; }
.resize-notice { position: absolute; bottom: 12px; left: 12px; max-width: calc(100% - 24px); margin: 0; padding: 8px 12px; border-radius: 4px; background: #111827; color: #f8fafc; font-size: 12px; pointer-events: none; }
.desktop-overlay { position: absolute; inset: 32px 0 0; display: flex; align-items: center; justify-content: center; padding: 24px; background: rgba(2, 6, 23, 0.75); }
.desktop-overlay :deep(.el-alert) { max-width: 600px; }
.status-error { color: #fca5a5; }
.clipboard-help { color: var(--el-text-color-secondary); font-size: 13px; line-height: 1.6; }
.clipboard-actions { display: flex; justify-content: flex-end; gap: 8px; margin: 12px 0 20px; flex-wrap: wrap; }
.clipboard-section-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 8px; }
.clipboard-section-label { margin-bottom: 0; }
.clipboard-file-empty { margin: 0; }
.clipboard-file-list { list-style: none; margin: 0; padding: 0; max-height: 220px; overflow-y: auto; border: 1px solid var(--el-border-color-lighter); border-radius: 6px; }
.clipboard-file-item { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 12px; border-bottom: 1px solid var(--el-border-color-lighter); }
.clipboard-file-item:last-child { border-bottom: none; }
.clipboard-file-meta { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.clipboard-file-actions { display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
.clipboard-file-name { font-size: 13px; color: var(--el-text-color-primary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.clipboard-file-sub { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 12px; color: var(--el-text-color-secondary); }
.clipboard-file-done { color: var(--el-color-success); }
.clipboard-file-error { color: var(--el-color-danger); }
label { display: block; margin-bottom: 8px; }
</style>
