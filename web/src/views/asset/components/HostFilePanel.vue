<template>
  <section
    class="host-file-panel"
    :class="{ 'is-compact': compact }"
    @dragenter.prevent.stop="handleDragEnter"
    @dragover.prevent.stop
    @dragleave.prevent.stop="handleDragLeave"
    @drop.prevent.stop="handleDrop"
  >
    <header v-if="showHeader" class="panel-header">
      <div class="panel-heading">
        <el-icon><FolderOpened /></el-icon>
        <div class="panel-title-copy">
          <strong>主机文件</strong>
          <span :title="hostName">{{ hostName }}</span>
        </div>
      </div>
      <el-button class="close-button" text circle aria-label="关闭文件侧栏" @click="emit('close')">
        <el-icon><Close /></el-icon>
      </el-button>
    </header>

    <div v-if="sessionKey" class="directory-follow" role="status">
      <span>{{ followLabel }}</span>
      <el-button v-if="!following" size="small" link type="primary" @click="resumeFollowing">恢复跟随</el-button>
      <el-button v-else size="small" link @click="pauseFollowing">手动浏览</el-button>
    </div>
    <div v-if="directoryError" class="directory-error" role="alert">{{ directoryError }}</div>
    <div class="path-section">
      <div class="path-toolbar">
        <el-button-group>
          <el-tooltip :content="rootLabel" placement="bottom">
            <el-button size="small" :aria-label="rootLabel" @click="navigateToRoot">
              <el-icon><HomeFilled /></el-icon>
            </el-button>
          </el-tooltip>
          <el-tooltip content="返回上级" placement="bottom">
            <el-button size="small" :disabled="isAtRoot" aria-label="返回上级" @click="navigateUp">
              <el-icon><Back /></el-icon>
            </el-button>
          </el-tooltip>
          <el-tooltip content="刷新" placement="bottom">
            <el-button size="small" :loading="loading" aria-label="刷新" @click="refreshFiles">
              <el-icon><Refresh /></el-icon>
            </el-button>
          </el-tooltip>
        </el-button-group>
        <el-button type="primary" size="small" :disabled="!canUpload" @click="openUploadPicker">
          <el-icon><Upload /></el-icon>
          上传
        </el-button>
      </div>

      <el-input
        ref="pathInputRef"
        :title="currentPath"
        v-model="pathInput"
        class="path-input"
        size="small"
        :placeholder="pathPlaceholder"
        aria-label="远程目标目录"
        clearable
        @keyup.enter="handlePathInput"
      >
        <template #prefix>
          <el-icon><Location /></el-icon>
        </template>
        <template #suffix>
          <el-button link :icon="CopyDocument" aria-label="复制完整路径" :disabled="!currentPath" @click="copyCurrentPath" />
        </template>
      </el-input>

      <div v-if="pathSegments.length" class="path-breadcrumb-wrap">
        <el-breadcrumb :separator-icon="ArrowRight" class="path-breadcrumb">
          <el-breadcrumb-item @click="navigateToRoot">{{ rootLabel }}</el-breadcrumb-item>
          <el-breadcrumb-item
            v-for="(segment, index) in pathSegments"
            :key="`${segment}-${index}`"
            @click="navigateToSegment(index)"
          >
            {{ segment }}
          </el-breadcrumb-item>
        </el-breadcrumb>
      </div>
    </div>

    <div class="file-list" v-loading="loading">
      <el-empty v-if="directoryError && !loading" :image-size="72" description="目录读取失败">
        <el-button size="small" type="primary" plain @click="refreshFiles">重试读取</el-button>
      </el-empty>
      <el-table
        v-else-if="files.length || loading"
        :data="files"
        class="file-table"
        height="100%"
        row-key="name"
        :header-cell-style="tableHeaderStyle"
      >
        <el-table-column min-width="170" label="名称">
          <template #default="{ row }">
            <button
              type="button"
              class="file-name"
              :class="{ 'is-directory': row.isDir }"
              :title="row.name"
              @click="handleFileClick(row)"
            >
              <el-icon>
                <Folder v-if="row.isDir" />
                <Document v-else />
              </el-icon>
              <span>{{ row.name }}</span>
            </button>
          </template>
        </el-table-column>
        <el-table-column label="大小" width="82" align="right">
          <template #default="{ row }">
            <span class="secondary-text">{{ row.isDir ? '-' : formatSize(row.size) }}</span>
          </template>
        </el-table-column>
        <el-table-column v-if="!compact" :label="permissionColumnLabel" width="130" align="center">
          <template #default="{ row }">
            <code class="permission-value">{{ row.mode || '-' }}</code>
          </template>
        </el-table-column>
        <el-table-column v-if="!compact" label="修改时间" width="178">
          <template #default="{ row }">
            <span class="secondary-text">{{ row.modTime || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="84" align="right">
          <template #default="{ row }">
            <div class="row-actions">
              <el-tooltip v-if="!desktopSessionId || !row.isDir" :content="row.isDir ? '下载目录' : '下载'" placement="top">
                <el-button
                  link
                  type="primary"
                  :loading="downloadingFiles[getDownloadKey(row)]"
                  :disabled="Boolean(desktopSessionId && !fileCapabilities?.download)"
                  :aria-label="row.isDir ? '下载目录' : '下载文件'"
                  @click="downloadFile(row)"
                >
                  <el-icon><Download /></el-icon>
                </el-button>
              </el-tooltip>
              <el-popconfirm
                v-if="!row.isDir && !desktopSessionId"
                :title="`确定删除 ${row.name} 吗？`"
                width="220"
                @confirm="deleteFile(row)"
              >
                <template #reference>
                  <el-button
                    link
                    type="danger"
                    :loading="deletingFiles[getDownloadKey(row)]"
                    aria-label="删除文件"
                  >
                    <el-icon><Delete /></el-icon>
                  </el-button>
                </template>
              </el-popconfirm>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <el-empty v-else :image-size="72" description="当前目录为空">
        <el-button type="primary" plain size="small" :disabled="!canUpload" @click="openUploadPicker">
          上传第一个文件
        </el-button>
      </el-empty>
    </div>

    <section v-if="transferQueue.length" class="transfer-queue">
      <button type="button" class="queue-header" @click="queueExpanded = !queueExpanded">
        <span class="queue-title">
          <el-icon><Sort /></el-icon>
          传输任务
          <span class="queue-count">{{ pendingTransferCount }}</span>
        </span>
        <span class="queue-summary">{{ queueSummary }}</span>
        <el-icon :class="{ 'is-collapsed': !queueExpanded }"><ArrowDown /></el-icon>
      </button>

      <div v-show="queueExpanded" class="queue-content">
        <article v-for="task in visibleTransferQueue" :key="task.id" class="transfer-item">
          <div class="transfer-meta">
            <div class="transfer-name" :title="task.remoteName">{{ task.remoteName }}</div>
            <div class="transfer-destination" :title="task.resultPath || task.targetPath">
              {{ task.resultPath || task.targetPath }}
            </div>
          </div>
          <div class="transfer-state" role="status">
            <span :class="['state-label', `is-${task.status}`]">{{ getTransferStatusText(task) }}</span>
            <el-button
              v-if="task.status === 'unknown'"
              link type="primary" size="small" :loading="checkingTransfers.has(task.id)"
              @click="checkTransfer(task)"
            >查询结果</el-button>
            <template v-else-if="task.status === 'remote_uploading'">
              <span class="remote-tab-hint">其他标签页</span>
            </template>
            <template v-else-if="task.status === 'needs_file'">
              <el-button link type="primary" size="small" @click="promptReattachFile(task)">选回文件续传</el-button>
              <el-button link type="danger" size="small" @click="cancelTransfer(task)">取消</el-button>
            </template>
            <template v-else-if="task.status === 'uploading' && task.resumable">
              <el-button link type="primary" size="small" @click="pauseTransfer(task)">暂停</el-button>
              <el-button link type="danger" size="small" @click="cancelTransfer(task)">取消</el-button>
            </template>
            <template v-else-if="task.status === 'paused'">
              <el-button link type="primary" size="small" @click="resumeTransfer(task)">继续</el-button>
              <el-button link type="danger" size="small" @click="cancelTransfer(task)">取消</el-button>
            </template>
            <el-button
              v-else-if="task.status === 'pending' || ((task.status === 'uploading' || task.status === 'processing') && (!desktopSessionId || fileCapabilities?.cancel))"
              link
              type="danger"
              size="small"
              @click="cancelTransfer(task)"
            >
              取消
            </el-button>
            <el-button
              v-else-if="(task.status === 'error' || task.status === 'cancelled') && task.direction !== 'download'"
              link
              type="primary"
              size="small"
              @click="retryTransfer(task)"
            >
              {{ task.resumable && task.status === 'error' ? '断点续传' : '重试' }}
            </el-button>
          </div>
          <el-progress
            :percentage="task.progress"
            :show-text="false"
            :stroke-width="4"
            :status="task.status === 'error' ? 'exception' : task.status === 'success' ? 'success' : undefined"
          />
          <div v-if="task.error" class="transfer-error" :title="task.error">{{ task.error }}</div>
        </article>

        <div v-if="transferQueue.length > visibleTransferQueue.length" class="queue-more">
          另有 {{ transferQueue.length - visibleTransferQueue.length }} 条历史任务
        </div>
        <div class="queue-footer">
          <el-button link size="small" @click="clearFinishedTransfers">清理已完成</el-button>
        </div>
      </div>
    </section>

    <input
      ref="fileInputRef"
      class="native-file-input"
      type="file"
      multiple
      @change="handleFileInputChange"
    />
    <input
      v-if="reattachingTask"
      ref="reattachFileInputRef"
      class="native-file-input"
      type="file"
      aria-label="选回原文件续传"
      @change="handleReattachFileChange"
    />

    <div v-if="dragDepth > 0" class="drop-overlay">
      <div class="drop-card">
        <el-icon><UploadFilled /></el-icon>
        <strong>上传到当前目录</strong>
        <span>{{ currentPath || rootLabel }}</span>
      </div>
    </div>

    <el-dialog
      v-model="uploadConfirmVisible"
      title="确认上传"
      width="min(520px, calc(100vw - 24px))"
      append-to-body
      :close-on-click-modal="false"
    >
      <div class="upload-confirmation">
        <div class="confirmation-summary">
          <el-icon><UploadFilled /></el-icon>
          <div>
            <strong>上传 {{ pendingFiles.length }} 个文件</strong>
            <span>目标主机：{{ hostName }}</span>
          </div>
        </div>
        <el-form label-position="top">
          <el-form-item label="目标目录">
            <el-input v-model="uploadTargetPath" placeholder="请输入远程目录" />
          </el-form-item>
          <el-form-item label="同名文件处理">
            <el-radio-group v-model="uploadConflictPolicy">
              <el-radio-button value="rename">自动重命名</el-radio-button>
              <el-radio-button value="skip">跳过</el-radio-button>
              <el-radio-button value="overwrite">覆盖</el-radio-button>
            </el-radio-group>
            <div class="upload-safety-hint">默认自动重命名，避免覆盖远程已有文件；单文件最大 {{ formatSize(maxUploadBytes) }}。</div>
          </el-form-item>
        </el-form>
        <div class="pending-file-list">
          <div v-for="file in pendingFiles.slice(0, 5)" :key="`${file.name}-${file.size}`">
            <span :title="file.name">{{ file.name }}</span>
            <span>{{ formatSize(file.size) }}</span>
          </div>
          <div v-if="pendingFiles.length > 5" class="pending-more">
            还有 {{ pendingFiles.length - 5 }} 个文件
          </div>
        </div>
      </div>
      <template #footer>
        <el-button @click="uploadConfirmVisible = false">取消</el-button>
        <el-button type="primary" :disabled="!normalizedUploadTarget" @click="confirmUpload">
          加入传输队列
        </el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  ArrowDown,
  ArrowRight,
  Back,
  Close,
  CopyDocument,
  Delete,
  Document,
  Download,
  Folder,
  FolderOpened,
  HomeFilled,
  Location,
  Refresh,
  Sort,
  Upload,
  UploadFilled
} from '@element-plus/icons-vue'
import { deleteHostFile, downloadHostFile, listHostFiles } from '@/api/host'
import { useUserStore } from '@/stores/user'
import {
  cancelDesktopFileTransfer, clearResumableTransferId, createDesktopTransferId, downloadDesktopFile,
  getDesktopFileTransfer, listDesktopFiles,
  reconcileDesktopTransfer, resolveResumableTransferId, startDesktopFileUpload, startDesktopRangeDownload,
  type DesktopFileCapabilities, type DesktopFileReceipt, type DesktopRangeDownloadHandle,
} from '@/api/desktopFiles'
import {
  TAB_ID,
  cacheTransferFile,
  clearFinishedPersistedTasks,
  deleteCachedTransferFile,
  isTaskOwnedByAnotherTab,
  isTaskUnfinished,
  listPersistedTasks,
  loadCachedTransferFile,
  markPersistedTaskIdbCached,
  releaseTabTransferLeases,
  removePersistedTask,
  subscribeTransferEvents,
  upsertPersistedTask,
  type PersistedTaskStatus,
} from '@/utils/desktopTransferStore'

interface FileInfo {
  name: string
  path?: string
  size: number
  mode: string
  isDir: boolean
  modTime: string
}

type ConflictPolicy = 'overwrite' | 'skip' | 'rename'
type TransferStatus =
  | 'pending'
  | 'uploading'
  | 'paused'
  | 'processing'
  | 'success'
  | 'error'
  | 'cancelled'
  | 'skipped'
  | 'cancelling'
  | 'unknown'
  | 'remote_uploading'
  | 'needs_file'

interface TransferTask {
  id: string
  file: File
  fileSize?: number
  lastModified?: number
  hasFileSource?: boolean
  direction?: 'upload' | 'download'
  resumable?: boolean
  fingerprint?: string
  speedLabel?: string
  etaLabel?: string
  resumedFromOffset?: number
  remoteName: string
  targetPath: string
  conflictPolicy: ConflictPolicy
  progress: number
  status: TransferStatus
  error: string
  resultPath?: string
}

interface UploadResponsePayload {
  code?: number
  message?: string
  msg?: string
  data?: {
    status?: 'uploaded' | 'skipped'
    filename?: string
    remotePath?: string
  }
}

const props = withDefaults(defineProps<{
  hostId: number
  hostName: string
  hostOsType?: string
  desktopSessionId?: number
  desktopUserId?: number
  sessionActive?: boolean
  fileCapabilities?: DesktopFileCapabilities
  active?: boolean
  compact?: boolean
  sessionKey?: string
  terminalPath?: string
  directoryStatus?: string
  initialPath?: string
  showHeader?: boolean
}>(), {
  hostOsType: '',
  desktopUserId: 0,
  sessionActive: true,
  active: true,
  compact: false,
  initialPath: '',
  showHeader: true,
  sessionKey: '',
  terminalPath: '',
  directoryStatus: 'waiting'
})

const emit = defineEmits<{
  close: []
  'path-change': [path: string]
  'queue-change': [tasks: Array<Pick<TransferTask, 'id' | 'remoteName' | 'status' | 'progress'>>]
}>()

const tableHeaderStyle = {
  background: '#f6f8fb',
  color: '#6b7280',
  fontWeight: '600',
  fontSize: '12px'
}

const userStore = useUserStore()
const loading = ref(false)
const files = ref<FileInfo[]>([])
const currentPath = ref('')
const following = ref(true)
const directoryError = ref('')
const pathInputRef = ref<{ input?: HTMLInputElement }>()
let listSequence = 0
const followLabel = computed(() => {
  if (!following.value) return '手动浏览'
  if (directoryError.value) return '目录读取失败'
  if (props.directoryStatus === 'error' || props.directoryStatus === 'unsupported') return '终端目录暂不可用'
  if (!props.terminalPath || props.directoryStatus !== 'ready') return '正在识别终端目录…'
  if (loading.value || currentPath.value !== props.terminalPath) return '正在定位终端目录…'
  return '跟随终端'
})
const pathInput = ref('')
const loadedHostId = ref<number | null>(null)
const downloadingFiles = ref<Record<string, boolean>>({})
const deletingFiles = ref<Record<string, boolean>>({})
const fileInputRef = ref<HTMLInputElement | null>(null)
const reattachFileInputRef = ref<HTMLInputElement | null>(null)
const reattachingTask = ref<TransferTask | null>(null)
const dragDepth = ref(0)

const pendingFiles = ref<File[]>([])
const uploadConfirmVisible = ref(false)
const uploadTargetPath = ref('')
const uploadConflictPolicy = ref<ConflictPolicy>('rename')
const transferQueue = ref<TransferTask[]>([])
const queueExpanded = ref(true)
const processingQueue = ref(false)
let disposed = false
let restoringTransfers = false
let pendingRestoreCheck = false
let leaseHeartbeatTimer: ReturnType<typeof setInterval> | null = null
let unsubscribeTransferBus: (() => void) | null = null
const lastPersistWriteAt = new Map<string, number>()
const cacheAbortControllers = new Map<string, AbortController>()
const cachePromises = new Map<string, Promise<boolean>>()
const activeRequests = new Map<string, XMLHttpRequest>()
const desktopUploads = new Map<string, ReturnType<typeof startDesktopFileUpload>>()
const desktopDownloads = new Map<string, DesktopRangeDownloadHandle>()
const checkingTransfers = ref(new Set<string>())
const effectiveUserId = computed(() => Number(props.desktopUserId || userStore.userInfo?.id || 0))
const maxUploadBytes = computed(() => {
  if (props.desktopSessionId && props.fileCapabilities?.resumableUpload && props.fileCapabilities?.maxResumableBytes) {
    return props.fileCapabilities.maxResumableBytes
  }
  return props.fileCapabilities?.maxUploadBytes || 512 * 1024 * 1024
})

const isWindowsHost = computed(() => props.hostOsType?.toLowerCase() === 'windows')
const scopedWindowsRoot = computed(() => isWindowsHost.value ? normalizeWindowsPath(props.fileCapabilities?.rootPath || '') : '')
const rootPath = computed(() => isWindowsHost.value ? scopedWindowsRoot.value : '~')
const rootLabel = computed(() => scopedWindowsRoot.value ? '授权目录' : isWindowsHost.value ? '驱动器' : '主目录')
const pathPlaceholder = computed(() => scopedWindowsRoot.value || (isWindowsHost.value ? '例如 C:\\Users\\Administrator' : '输入远程路径，回车跳转'))
const permissionColumnLabel = computed(() => isWindowsHost.value ? '属性' : '权限')
const isAtRoot = computed(() => isWindowsHost.value
  ? equalWindowsPaths(currentPath.value, rootPath.value)
  : currentPath.value === '~' || currentPath.value === '/')
const canUpload = computed(() => {
  if (loading.value || directoryError.value) return false
  if (props.sessionKey && following.value && (props.directoryStatus !== 'ready' || currentPath.value !== props.terminalPath)) return false
  return !(isWindowsHost.value && currentPath.value === '') && (!props.desktopSessionId || Boolean(props.fileCapabilities?.upload))
})
const normalizedUploadTarget = computed(() => normalizePath(uploadTargetPath.value))
const storageKey = computed(() => userStore.userInfo?.id
  ? `opshub:host-file-path:${userStore.userInfo.id}:${props.hostId}`
  : `opshub:desktop-file-path:${props.desktopSessionId || 'anonymous'}:${props.hostId}`)

const pendingTransferCount = computed(() => transferQueue.value.filter(task =>
  task.status === 'pending' ||
  task.status === 'uploading' ||
  task.status === 'paused' ||
  task.status === 'processing' ||
  task.status === 'cancelling' ||
  task.status === 'remote_uploading' ||
  task.status === 'needs_file'
).length)

const successfulTransferCount = computed(() => transferQueue.value.filter(task =>
  task.status === 'success' || task.status === 'skipped'
).length)

const queueSummary = computed(() => {
  if (pendingTransferCount.value > 0) return `${pendingTransferCount.value} 个进行中`
  return `${successfulTransferCount.value}/${transferQueue.value.length} 已完成`
})

const visibleTransferQueue = computed(() => props.desktopSessionId
  ? transferQueue.value.slice().reverse()
  : transferQueue.value.slice(-6).reverse())

const pathSegments = computed(() => {
  if (isAtRoot.value) return []
  if (isWindowsHost.value) {
    const normalized = normalizeWindowsPath(currentPath.value)
    const relative = scopedWindowsRoot.value ? normalized.slice(scopedWindowsRoot.value.length) : normalized
    return relative ? relative.split('\\').filter(Boolean) : []
  }
  const path = currentPath.value.startsWith('/')
    ? currentPath.value.slice(1)
    : currentPath.value.replace(/^~\/?/, '')
  return path ? path.split('/').filter(Boolean) : []
})

const normalizeWindowsPath = (path: string) => {
  const trimmed = (path || '').trim().split('/').join('\\')
  if (!trimmed) return ''
  if (/^[A-Za-z]:$/.test(trimmed)) return `${trimmed}\\`
  if (/^[A-Za-z]:[^\\]/.test(trimmed)) return `${trimmed.slice(0, 2)}\\${trimmed.slice(2)}`
  return trimmed.replace(/\\{2,}/g, '\\')
}

const equalWindowsPaths = (left: string, right: string) => (
  normalizeWindowsPath(left).replace(/\\$/, '').toLowerCase() === normalizeWindowsPath(right).replace(/\\$/, '').toLowerCase()
)

const normalizePath = (path: string) => {
  const trimmed = (path || '').trim()
  return isWindowsHost.value ? normalizeWindowsPath(trimmed) : trimmed
}

const getRememberedPath = () => {
  if (props.initialPath?.trim()) return normalizePath(props.initialPath)
  if (scopedWindowsRoot.value || props.sessionKey) return rootPath.value
  try {
    return normalizePath(localStorage.getItem(storageKey.value) || '') || rootPath.value
  } catch {
    return rootPath.value
  }
}

const rememberPath = (path: string) => {
  if (scopedWindowsRoot.value || props.sessionKey) return
  try {
    localStorage.setItem(storageKey.value, path)
  } catch {
    // Local storage may be disabled; the browser still works for this session.
  }
}

const loadFiles = async (path = currentPath.value || rootPath.value) => {
  if (!props.hostId) return
  const targetPath = normalizePath(path) || scopedWindowsRoot.value
  const sequence = ++listSequence
  directoryError.value = ''
  loading.value = true
  try {
    const response = props.desktopSessionId
      ? await listDesktopFiles(props.desktopSessionId, targetPath)
      : await listHostFiles(props.hostId, targetPath)
    if (sequence !== listSequence || disposed) return
    files.value = Array.isArray(response) ? response : []
    currentPath.value = targetPath
    pathInput.value = targetPath
    rememberPath(targetPath)
    loadedHostId.value = props.hostId
    emit('path-change', targetPath)
    void nextTick(() => { const input = pathInputRef.value?.input; if (input && document.activeElement !== input) input.scrollLeft = input.scrollWidth })
  } catch (error: any) {
    if (sequence !== listSequence || disposed) return
    directoryError.value = '无法打开目录 ' + targetPath + '，' + (error?.message || '请检查路径和访问权限')
    pathInput.value = targetPath
  } finally {
    if (sequence === listSequence) loading.value = false
  }
}

const copyCurrentPath = async () => {
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(currentPath.value)
    else {
      const input = pathInputRef.value?.input
      if (!input) return
      input.focus()
      input.select()
      if (!document.execCommand('copy')) throw new Error('copy')
    }
    ElMessage.success('完整路径已复制')
  } catch { ElMessage.warning('复制失败，可在路径栏选择并复制') }
}
const refreshFiles = () => loadFiles(directoryError.value ? pathInput.value : props.sessionKey && following.value && props.terminalPath ? props.terminalPath : currentPath.value || rootPath.value)

const pauseFollowing = () => {
  following.value = false
  listSequence++
  loading.value = false
  directoryError.value = ''
}
const navigateTo = (path: string) => {
  if (props.sessionKey) pauseFollowing()
  const nextPath = normalizePath(path)
  if (!nextPath && !isWindowsHost.value) {
    ElMessage.warning('请输入有效路径')
    return
  }
  loadFiles(nextPath)
}

const navigateToRoot = () => navigateTo(rootPath.value)
const handlePathInput = () => navigateTo(pathInput.value)

const getWindowsParentPath = (path: string) => {
  const normalized = normalizeWindowsPath(path).replace(/[\\]+$/, '')
  if (!normalized) return ''
  const segments = normalized.split('\\').filter(Boolean)
  if (segments.length <= 1) return ''
  const [drive, ...rest] = segments
  rest.pop()
  return rest.length ? `${drive}\\${rest.join('\\')}` : `${drive}\\`
}

const navigateUp = () => {
  if (isAtRoot.value) return
  if (isWindowsHost.value) {
    navigateTo(getWindowsParentPath(currentPath.value))
    return
  }

  const absolute = currentPath.value.startsWith('/')
  const segments = currentPath.value.split('/').filter(segment => segment && segment !== '~')
  segments.pop()
  navigateTo(absolute
    ? (segments.length ? `/${segments.join('/')}` : '/')
    : (segments.length ? `~/${segments.join('/')}` : '~'))
}

const navigateToSegment = (index: number) => {
  const segments = pathSegments.value.slice(0, index + 1)
  if (isWindowsHost.value) {
    if (scopedWindowsRoot.value) {
      navigateTo([scopedWindowsRoot.value, ...segments].join('\\'))
      return
    }
    const [drive, ...rest] = segments
    navigateTo(rest.length ? `${drive}\\${rest.join('\\')}` : `${drive}\\`)
    return
  }
  navigateTo(currentPath.value.startsWith('/') ? `/${segments.join('/')}` : `~/${segments.join('/')}`)
}

const resolveFilePath = (file: FileInfo) => {
  if (file.path?.trim()) return file.path.trim()
  if (isWindowsHost.value) {
    return currentPath.value ? normalizeWindowsPath(`${currentPath.value}\\${file.name}`) : normalizeWindowsPath(file.name)
  }
  if (currentPath.value === '~' || currentPath.value === '/') {
    return `${currentPath.value === '~' ? '~/' : '/'}${file.name}`
  }
  return `${currentPath.value}/${file.name}`
}

const handleFileClick = (file: FileInfo) => {
  if (file.isDir) navigateTo(resolveFilePath(file))
}

const getDownloadKey = (file: FileInfo) => resolveFilePath(file)

const formatSize = (size: number) => {
  if (!size) return size === 0 ? '0 B' : '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.min(Math.floor(Math.log(size) / Math.log(1024)), units.length - 1)
  const value = size / Math.pow(1024, index)
  return `${value >= 10 || index === 0 ? Math.round(value) : value.toFixed(1)} ${units[index]}`
}

const ensureArchiveName = (name: string) => name.toLowerCase().endsWith('.zip') ? name : `${name}.zip`

const downloadFile = async (file: FileInfo) => {
  if (props.desktopSessionId && (file.isDir || !props.fileCapabilities?.download)) return
  const key = getDownloadKey(file)
  downloadingFiles.value[key] = true

  if (props.desktopSessionId && props.fileCapabilities?.rangeDownload && typeof startDesktopRangeDownload === 'function') {
    const taskId = `dl-${createDesktopTransferId()}`
    const dlTask: TransferTask = {
      id: taskId,
      file: new File([], file.name),
      direction: 'download',
      resumable: true,
      remoteName: `下载：${file.name}`,
      targetPath: key,
      conflictPolicy: 'rename',
      progress: 0,
      status: 'uploading',
      error: '',
    }
    transferQueue.value.push(dlTask)
    queueExpanded.value = true
    emitQueueChange()

    const handle = startDesktopRangeDownload({
      sessionId: props.desktopSessionId,
      path: key,
      expectedSize: file.size,
      onProgress: pct => { dlTask.progress = pct; emitQueueChange() },
      onRate: ({ speedLabel, etaLabel }) => { dlTask.speedLabel = speedLabel; dlTask.etaLabel = etaLabel },
      onPauseStateChange: isPaused => {
        dlTask.status = isPaused ? 'paused' : 'uploading'
        if (isPaused) { dlTask.speedLabel = ''; dlTask.etaLabel = '' }
        emitQueueChange()
      },
    })
    desktopDownloads.set(taskId, handle)
    try {
      const blob = await handle.done
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = file.name
      document.body.appendChild(link)
      link.click()
      link.remove()
      URL.revokeObjectURL(url)
      dlTask.status = 'success'
      dlTask.progress = 100
      dlTask.speedLabel = ''
      dlTask.etaLabel = ''
      emitQueueChange()
    } catch (error: any) {
      if (error?.name === 'AbortError') {
        dlTask.status = 'cancelled'
      } else {
        dlTask.status = 'error'
        dlTask.error = error?.message || '下载失败'
        ElMessage.error(`文件下载失败：${dlTask.error}`)
      }
      dlTask.speedLabel = ''
      dlTask.etaLabel = ''
      emitQueueChange()
    } finally {
      desktopDownloads.delete(taskId)
      downloadingFiles.value[key] = false
    }
    return
  }

  try {
    if (file.isDir) ElMessage.info('目录正在打包，请稍候…')
    const response = props.desktopSessionId
      ? await downloadDesktopFile(props.desktopSessionId, key)
      : await downloadHostFile(props.hostId, key)
    const blob = response instanceof Blob ? response : new Blob([response])
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = file.isDir ? ensureArchiveName(file.name) : file.name
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
  } catch (error: any) {
    ElMessage.error(`${file.isDir ? '目录' : '文件'}下载失败：${error?.message || '未知错误'}`)
  } finally {
    downloadingFiles.value[key] = false
  }
}

const deleteFile = async (file: FileInfo) => {
  const key = getDownloadKey(file)
  deletingFiles.value[key] = true
  try {
    await deleteHostFile(props.hostId, key)
    ElMessage.success('文件已删除')
    await refreshFiles()
  } catch (error: any) {
    ElMessage.error(`文件删除失败：${error?.message || '未知错误'}`)
  } finally {
    deletingFiles.value[key] = false
  }
}

const openUploadPicker = () => {
  if (!canUpload.value) {
    ElMessage.warning('请先进入一个可写目录')
    return
  }
  fileInputRef.value?.click()
}

const prepareUpload = (incomingFiles: File[] | FileList, targetPath?: string) => {
  if (props.sessionKey && !canUpload.value) {
    ElMessage.warning('请等待目录定位完成，或切换为手动浏览后选择目录')
    return
  }
  if (props.desktopSessionId && !props.fileCapabilities?.upload) {
    ElMessage.warning('当前会话暂不可上传文件')
    return
  }
  const nextFiles = Array.from(incomingFiles || []).filter(file => file instanceof File)
  if (!nextFiles.length) return
  const oversizedFiles = nextFiles.filter(file => file.size > maxUploadBytes.value)
  const acceptedFiles = nextFiles.filter(file => file.size <= maxUploadBytes.value)
  if (oversizedFiles.length) {
    const firstName = oversizedFiles[0]?.name || '文件'
    ElMessage.error(`${firstName}${oversizedFiles.length > 1 ? ` 等 ${oversizedFiles.length} 个文件` : ''}超过 ${formatSize(maxUploadBytes.value)}，未加入上传队列`)
  }
  if (!acceptedFiles.length) return
  pendingFiles.value = acceptedFiles
  uploadTargetPath.value = normalizePath(targetPath || currentPath.value || getRememberedPath())
  uploadConfirmVisible.value = true
}

const handleFileInputChange = (event: Event) => {
  const input = event.target as HTMLInputElement
  if (input.files?.length) prepareUpload(input.files)
  input.value = ''
}

const handleDragEnter = (event: DragEvent) => {
  if (event.dataTransfer?.types.includes('Files')) dragDepth.value += 1
}

const handleDragLeave = () => {
  dragDepth.value = Math.max(0, dragDepth.value - 1)
}

const handleDrop = (event: DragEvent) => {
  dragDepth.value = 0
  if (Array.from(event.dataTransfer?.items || []).some(item => item.webkitGetAsEntry?.()?.isDirectory)) {
    ElMessage.warning('暂不支持上传文件夹，请先压缩后再上传')
    return
  }
  if (event.dataTransfer?.files.length) prepareUpload(event.dataTransfer.files)
}

const splitFileName = (name: string) => {
  const index = name.lastIndexOf('.')
  if (index <= 0) return { stem: name, extension: '' }
  return { stem: name.slice(0, index), extension: name.slice(index) }
}

const chooseRemoteName = (name: string, reservedNames: Set<string>) => {
  if (!reservedNames.has(name)) return name
  const { stem, extension } = splitFileName(name)
  let index = 1
  let candidate = `${stem} (${index})${extension}`
  while (reservedNames.has(candidate)) {
    index += 1
    candidate = `${stem} (${index})${extension}`
  }
  return candidate
}

const emitQueueChange = () => emit('queue-change', transferQueue.value.map(task => ({
  id: task.id,
  remoteName: task.remoteName,
  status: task.status,
  progress: task.progress
})))

const toPersistedStatus = (status: TransferStatus): PersistedTaskStatus => {
  if (status === 'uploading' || status === 'remote_uploading') return 'uploading'
  if (status === 'paused') return 'paused'
  if (status === 'processing') return 'processing'
  if (status === 'success') return 'success'
  if (status === 'skipped') return 'skipped'
  if (status === 'cancelled' || status === 'cancelling') return 'cancelled'
  if (status === 'error') return 'error'
  return 'pending'
}

const syncTaskToStore = (
  task: TransferTask,
  options?: { force?: boolean; ownerTabId?: string; clearOwner?: boolean; bytesTransferred?: number },
) => {
  if (!props.desktopSessionId || !props.hostId || task.direction === 'download' || !task.resumable) return
  const now = Date.now()
  if (!options?.force) {
    const prev = lastPersistWriteAt.get(task.id) || 0
    if (now - prev < 350) return
  }
  lastPersistWriteAt.set(task.id, now)
  const totalBytes = task.fileSize ?? task.file.size
  const approxOffset = options?.bytesTransferred !== undefined
    ? options.bytesTransferred
    : Math.round((Math.min(100, Math.max(0, task.progress)) / 100) * totalBytes)
  const ownerTabId = options?.clearOwner
    ? undefined
    : (options?.ownerTabId ?? (desktopUploads.has(task.id) || task.status === 'paused' ? TAB_ID : undefined))
  upsertPersistedTask(
    {
      id: task.id,
      userId: effectiveUserId.value,
      hostId: props.hostId,
      fingerprint: task.fingerprint,
      fileName: task.file.name || task.remoteName,
      remoteName: task.remoteName,
      fileSize: totalBytes,
      fileType: task.file.type || 'application/octet-stream',
      lastModified: task.lastModified ?? task.file.lastModified ?? 0,
      targetPath: task.targetPath,
      conflictPolicy: task.conflictPolicy,
      progress: task.progress,
      offset: task.status === 'success' ? totalBytes : approxOffset,
      status: toPersistedStatus(task.status),
      error: task.error || undefined,
      resultPath: task.resultPath,
      ownerTabId,
      ownerLeaseAt: ownerTabId ? now : 0,
    },
    { speedLabel: task.speedLabel, etaLabel: task.etaLabel },
  )
}

const ensureLeaseHeartbeat = () => {
  if (leaseHeartbeatTimer) return
  leaseHeartbeatTimer = setInterval(() => {
    if (desktopUploads.size === 0) {
      if (leaseHeartbeatTimer) {
        clearInterval(leaseHeartbeatTimer)
        leaseHeartbeatTimer = null
      }
      return
    }
    for (const [taskId] of desktopUploads) {
      const task = transferQueue.value.find(item => item.id === taskId)
      if (task) syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
    }
  }, 3_000)
}

const startBackgroundIdbCache = (task: TransferTask, file: File): Promise<boolean> => {
  if (!task.resumable || task.direction === 'download') return Promise.resolve(false)
  cacheAbortControllers.get(task.id)?.abort()
  const controller = new AbortController()
  cacheAbortControllers.set(task.id, controller)
  const promise = cacheTransferFile(task.id, file, { signal: controller.signal })
    .then(cached => {
      if (cached && !disposed) {
        markPersistedTaskIdbCached(props.hostId, task.id)
      }
      return cached
    })
    .finally(() => {
      if (cacheAbortControllers.get(task.id) === controller) {
        cacheAbortControllers.delete(task.id)
      }
      if (cachePromises.get(task.id) === promise) {
        cachePromises.delete(task.id)
      }
    })
  cachePromises.set(task.id, promise)
  return promise
}

const confirmUpload = () => {
  const targetPath = normalizedUploadTarget.value
  if (!targetPath || !pendingFiles.value.length) return

  const targetIsCurrentPath = normalizePath(currentPath.value) === targetPath
  const reservedNames = new Set(targetIsCurrentPath ? files.value.map(file => file.name) : [])
  const now = Date.now()

  pendingFiles.value.forEach((file, index) => {
    let remoteName = file.name
    let status: TransferStatus = 'pending'
    if (!props.desktopSessionId && uploadConflictPolicy.value === 'skip' && reservedNames.has(remoteName)) {
      status = 'skipped'
    } else if (!props.desktopSessionId && uploadConflictPolicy.value === 'rename') {
      remoteName = chooseRemoteName(remoteName, reservedNames)
    }
    reservedNames.add(remoteName)

    const isDesktopResumable = Boolean(props.desktopSessionId && props.fileCapabilities?.resumableUpload)
    const resolved = isDesktopResumable
      ? resolveResumableTransferId(props.hostId, targetPath, file, uploadConflictPolicy.value)
      : null
    const taskId = resolved
      ? resolved.transferId
      : (props.desktopSessionId ? createDesktopTransferId() : `${now}-${index}-${Math.random().toString(36).slice(2, 8)}`)

    // Replace existing restored card in-place if user re-selected the exact same resumable file
    const existingTask = transferQueue.value.find(item => item.id === taskId)
    if (existingTask) {
      existingTask.file = file
      existingTask.fileSize = file.size
      existingTask.lastModified = file.lastModified
      existingTask.hasFileSource = true
      existingTask.status = status
      existingTask.error = ''
      syncTaskToStore(existingTask, { force: true, ownerTabId: TAB_ID })
      void startBackgroundIdbCache(existingTask, file)
      return
    }

    const newTask: TransferTask = {
      id: taskId,
      file,
      fileSize: file.size,
      lastModified: file.lastModified,
      hasFileSource: true,
      direction: 'upload',
      resumable: isDesktopResumable,
      fingerprint: resolved?.fingerprint,
      remoteName,
      targetPath,
      conflictPolicy: uploadConflictPolicy.value,
      progress: status === 'skipped' ? 100 : 0,
      status,
      error: ''
    }
    transferQueue.value.push(newTask)
    syncTaskToStore(newTask, { force: true, ownerTabId: TAB_ID })
    void startBackgroundIdbCache(newTask, file)
  })

  pendingFiles.value = []
  uploadConfirmVisible.value = false
  queueExpanded.value = true
  emitQueueChange()
  void processTransferQueue()
}

const parseUploadError = (xhr: XMLHttpRequest) => {
  try {
    const payload = JSON.parse(xhr.responseText || '{}') as UploadResponsePayload
    return payload.message || payload.msg || xhr.statusText || '上传失败'
  } catch {
    return xhr.statusText || '上传失败'
  }
}

const uploadHostTask = (task: TransferTask) => new Promise<void>((resolve) => {
  const formData = new FormData()
  formData.append('file', task.file, task.remoteName)
  formData.append('path', task.targetPath)
  formData.append('conflictPolicy', task.conflictPolicy)

  const xhr = new XMLHttpRequest()
  activeRequests.set(task.id, xhr)
  task.status = 'uploading'
  task.error = ''
  emitQueueChange()

  xhr.upload.addEventListener('progress', event => {
    if (!event.lengthComputable) return
    task.progress = Math.min(95, Math.round((event.loaded / event.total) * 95))
    emitQueueChange()
  })

  xhr.upload.addEventListener('load', () => {
    if (task.status !== 'cancelled') {
      task.status = 'processing'
      task.progress = Math.max(task.progress, 95)
      emitQueueChange()
    }
  })

  xhr.addEventListener('load', () => {
    activeRequests.delete(task.id)
    if (task.status === 'cancelled') {
      resolve()
      return
    }

    let payload: UploadResponsePayload = {}
    try {
      payload = JSON.parse(xhr.responseText || '{}') as UploadResponsePayload
    } catch {
      payload = {}
    }

    if (xhr.status >= 200 && xhr.status < 300 && (payload.code ?? 0) === 0) {
      const result = payload.data
      task.status = result?.status === 'skipped' ? 'skipped' : 'success'
      if (result?.filename) task.remoteName = result.filename
      if (result?.remotePath) task.resultPath = result.remotePath
      task.progress = 100
    } else {
      task.status = 'error'
      task.error = parseUploadError(xhr)
    }
    emitQueueChange()
    resolve()
  })

  xhr.addEventListener('error', () => {
    activeRequests.delete(task.id)
    task.status = 'error'
    task.error = '网络错误'
    emitQueueChange()
    resolve()
  })

  xhr.addEventListener('abort', () => {
    activeRequests.delete(task.id)
    task.status = 'cancelled'
    task.error = ''
    emitQueueChange()
    resolve()
  })

  xhr.open('POST', `/api/v1/hosts/${props.hostId}/files/upload`)
  const token = localStorage.getItem('token')
  if (token) xhr.setRequestHeader('Authorization', `Bearer ${token}`)
  xhr.send(formData)
})

const applyDesktopReceipt = (task: TransferTask, receipt: DesktopFileReceipt) => {
  task.status = receipt.status === 'uploaded' ? 'success'
    : receipt.status === 'skipped' ? 'skipped'
    : receipt.status === 'cancelled' ? 'cancelled'
    : receipt.status === 'failed' ? 'error' : 'unknown'
  task.error = receipt.error || ''
  if (receipt.filename) task.remoteName = receipt.filename
  if (receipt.remotePath) task.resultPath = receipt.remotePath
  if (task.status === 'success' || task.status === 'skipped') task.progress = 100
  if (task.status === 'success' || task.status === 'skipped' || task.status === 'cancelled') {
    cacheAbortControllers.get(task.id)?.abort()
    cacheAbortControllers.delete(task.id)
    void deleteCachedTransferFile(task.id)
    syncTaskToStore(task, { force: true, clearOwner: true })
  } else {
    syncTaskToStore(task, { force: true, clearOwner: true, bytesTransferred: receipt.offset })
  }
  emitQueueChange()
}

const checkTransfer = async (task: TransferTask) => {
  if (!props.desktopSessionId || checkingTransfers.value.has(task.id)) return
  checkingTransfers.value.add(task.id)
  try {
    applyDesktopReceipt(task, await reconcileDesktopTransfer(props.desktopSessionId, task.id, Boolean(task.resumable)))
    if (task.status === 'success' && props.active) await refreshFiles()
  } finally {
    checkingTransfers.value.delete(task.id)
  }
}

const uploadTask = async (task: TransferTask) => {
  if (!props.desktopSessionId) return uploadHostTask(task)
  if (task.hasFileSource === false) {
    task.status = 'needs_file'
    emitQueueChange()
    return
  }
  task.status = 'uploading'
  task.error = ''
  task.speedLabel = ''
  task.etaLabel = ''
  syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
  emitQueueChange()
  const pendingCache = cachePromises.get(task.id)
  if (pendingCache) {
    let headStartTimer: ReturnType<typeof setTimeout> | undefined
    await Promise.race([
      pendingCache,
      new Promise<void>(resolve => {
        headStartTimer = setTimeout(resolve, 180)
      }),
    ])
    if (headStartTimer !== undefined) clearTimeout(headStartTimer)
    if (disposed) return
  }
  const upload = startDesktopFileUpload({
    sessionId: props.desktopSessionId,
    transferId: task.id,
    file: task.file,
    path: task.targetPath,
    conflictPolicy: task.conflictPolicy,
    resumable: Boolean(task.resumable),
    fingerprint: task.fingerprint,
    chunkBytes: props.fileCapabilities?.recommendedChunkBytes,
    onProgress: (percentage, bytesTransferred) => {
      task.progress = percentage
      syncTaskToStore(task, { ownerTabId: TAB_ID, bytesTransferred })
      emitQueueChange()
    },
    onCommitting: () => {
      task.status = 'processing'
      task.progress = 95
      task.speedLabel = ''
      task.etaLabel = ''
      syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
      emitQueueChange()
    },
    onRate: ({ speedLabel, etaLabel, resumedOffset }) => {
      task.speedLabel = speedLabel
      task.etaLabel = etaLabel
      if (resumedOffset && resumedOffset > 0) task.resumedFromOffset = resumedOffset
      syncTaskToStore(task, { ownerTabId: TAB_ID })
    },
    onPauseStateChange: isPaused => {
      task.status = isPaused ? 'paused' : 'uploading'
      if (isPaused) { task.speedLabel = ''; task.etaLabel = '' }
      syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
      emitQueueChange()
    },
  })
  desktopUploads.set(task.id, upload)
  ensureLeaseHeartbeat()
  try {
    applyDesktopReceipt(task, await upload.done)
  } finally {
    task.speedLabel = ''
    task.etaLabel = ''
    desktopUploads.delete(task.id)
  }
}

const processTransferQueue = async () => {
  if (processingQueue.value) return
  if (props.desktopSessionId && (props.sessionActive === false || !props.fileCapabilities?.upload)) return
  processingQueue.value = true
  let completed = 0
  try {
    let task = transferQueue.value.find(item => item.status === 'pending' && item.hasFileSource !== false)
    while (task && !disposed) {
      if (props.desktopSessionId && props.sessionActive === false) break
      await uploadTask(task)
      if (task.status === 'success') completed += 1
      task = transferQueue.value.find(item => item.status === 'pending' && item.hasFileSource !== false)
    }
  } finally {
    processingQueue.value = false
    if (completed > 0 && !disposed) {
      ElMessage.success(`${completed} 个文件上传完成`)
      if (props.active) await refreshFiles()
    }
  }
}

const pauseTransfer = (task: TransferTask) => {
  desktopUploads.get(task.id)?.pause()
  desktopDownloads.get(task.id)?.pause()
}

const promptReattachFile = (task: TransferTask) => {
  reattachingTask.value = task
  void nextTick(() => {
    if (reattachFileInputRef.value) {
      reattachFileInputRef.value.value = ''
      reattachFileInputRef.value.click()
    }
  })
}

const handleReattachFileChange = (event: Event) => {
  const input = event.target as HTMLInputElement
  const picked = input.files?.[0]
  input.value = ''
  const task = reattachingTask.value
  reattachingTask.value = null
  if (!picked || !task) return
  const expectedSize = task.fileSize ?? task.file.size
  if (expectedSize > 0 && picked.size !== expectedSize) {
    ElMessage.error(`文件大小不一致：请选择原文件「${task.remoteName}」（${formatSize(expectedSize)}）`)
    return
  }
  task.file = picked
  task.fileSize = picked.size
  task.lastModified = picked.lastModified
  task.hasFileSource = true
  task.error = ''
  task.status = 'pending'
  syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
  void startBackgroundIdbCache(task, picked)
  emitQueueChange()
  void processTransferQueue()
}

const resumeTransfer = (task: TransferTask) => {
  const activeUpload = desktopUploads.get(task.id)
  if (activeUpload) {
    activeUpload.resume()
    return
  }
  const activeDownload = desktopDownloads.get(task.id)
  if (activeDownload) {
    activeDownload.resume()
    return
  }
  // Restored paused task across page refresh / tab takeover
  if (task.hasFileSource === false) {
    promptReattachFile(task)
    return
  }
  task.status = 'pending'
  task.error = ''
  syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
  emitQueueChange()
  void processTransferQueue()
}

const cancelTransfer = (task: TransferTask) => {
  cacheAbortControllers.get(task.id)?.abort()
  cacheAbortControllers.delete(task.id)
  const desktopDownload = desktopDownloads.get(task.id)
  if (desktopDownload) {
    desktopDownload.cancel()
    return
  }
  const desktopUpload = desktopUploads.get(task.id)
  if (desktopUpload) {
    task.status = 'cancelling'
    emitQueueChange()
    void desktopUpload.cancel()
    return
  }
  const request = activeRequests.get(task.id)
  if (request) {
    request.abort()
    return
  }
  if (task.status === 'pending' || task.status === 'paused' || task.status === 'needs_file' || task.status === 'error') {
    if (props.desktopSessionId && task.resumable) {
      void cancelDesktopFileTransfer(props.desktopSessionId, task.id, true).catch(() => {})
    }
    clearResumableTransferId(task.fingerprint)
    void deleteCachedTransferFile(task.id)
    removePersistedTask(effectiveUserId.value, props.hostId, task.id)
    task.status = 'cancelled'
    task.error = ''
    emitQueueChange()
  }
}

const retryTransfer = (task: TransferTask) => {
  if (props.desktopSessionId) {
    if (task.hasFileSource === false) {
      promptReattachFile(task)
      return
    }
    if (task.resumable && task.status === 'error') {
      const resolved = resolveResumableTransferId(props.hostId, task.targetPath, task.file, task.conflictPolicy)
      task.id = resolved.transferId
      task.fingerprint = resolved.fingerprint
    } else {
      clearResumableTransferId(task.fingerprint)
      void deleteCachedTransferFile(task.id)
      removePersistedTask(effectiveUserId.value, props.hostId, task.id)
      task.id = createDesktopTransferId()
      if (task.resumable) {
        const resolved = resolveResumableTransferId(props.hostId, task.targetPath, task.file, task.conflictPolicy)
        task.id = resolved.transferId
        task.fingerprint = resolved.fingerprint
      }
      task.progress = 0
    }
    task.remoteName = task.file.name
    syncTaskToStore(task, { force: true, ownerTabId: TAB_ID })
    void startBackgroundIdbCache(task, task.file)
  } else {
    task.progress = 0
  }
  task.resultPath = undefined
  task.status = 'pending'
  task.error = ''
  emitQueueChange()
  void processTransferQueue()
}

const clearFinishedTransfers = () => {
  clearFinishedPersistedTasks(effectiveUserId.value, props.hostId)
  transferQueue.value = transferQueue.value.filter(task =>
    task.status === 'pending' ||
    task.status === 'uploading' ||
    task.status === 'paused' ||
    task.status === 'processing' ||
    task.status === 'error' ||
    task.status === 'cancelling' ||
    task.status === 'unknown' ||
    task.status === 'remote_uploading' ||
    task.status === 'needs_file'
  )
  emitQueueChange()
}

const getTransferStatusText = (task: TransferTask) => {
  if (task.status === 'remote_uploading') {
    const parts = [`同步上传中 ${task.progress}%`]
    if (task.speedLabel) parts.push(task.speedLabel)
    if (task.etaLabel) parts.push(task.etaLabel)
    return parts.join(' · ')
  }
  if (task.status === 'needs_file') {
    return task.progress > 0 ? `已传 ${task.progress}% · 待选回原文件` : '待选回原文件续传'
  }
  if (task.status === 'uploading') {
    const parts = [`${task.progress}%`]
    if (task.resumedFromOffset && task.progress < 100) parts.unshift('续传')
    if (task.speedLabel) parts.push(task.speedLabel)
    if (task.etaLabel) parts.push(task.etaLabel)
    return parts.join(' · ')
  }
  if (task.status === 'paused') {
    return `已暂停 ${task.progress}%`
  }
  return ({
    pending: '等待中',
    processing: props.desktopSessionId ? '等待 Windows 确认写入' : '服务端处理中',
    cancelling: '正在确认取消结果',
    unknown: '结果待确认',
    success: '完成',
    error: '失败',
    cancelled: '已取消',
    skipped: '已跳过'
  } as Record<string, string>)[task.status] || task.status
}

const restorePersistedTransfers = async () => {
  if (!props.desktopSessionId || !props.hostId || disposed) return
  if (restoringTransfers) {
    pendingRestoreCheck = true
    return
  }
  restoringTransfers = true
  try {
    const persistedList = listPersistedTasks(effectiveUserId.value, props.hostId)
    if (!persistedList.length) return

    let hasRunnable = false
    for (const persisted of persistedList) {
      if (disposed) return
      if (desktopUploads.has(persisted.id)) continue

      let local = transferQueue.value.find(item => item.id === persisted.id)
      if (!local) {
        local = {
          id: persisted.id,
          file: new File([], persisted.fileName, {
            type: persisted.fileType || 'application/octet-stream',
            lastModified: persisted.lastModified || 0,
          }),
          fileSize: persisted.fileSize,
          lastModified: persisted.lastModified,
          hasFileSource: false,
          direction: 'upload',
          resumable: true,
          fingerprint: persisted.fingerprint,
          remoteName: persisted.remoteName,
          targetPath: persisted.targetPath,
          conflictPolicy: persisted.conflictPolicy,
          progress: persisted.progress,
          resumedFromOffset: persisted.offset > 0 ? persisted.offset : undefined,
          status: persisted.status,
          error: persisted.error || '',
          resultPath: persisted.resultPath,
        }
        transferQueue.value.push(local)
      }

      if (!isTaskUnfinished(persisted.status)) {
        local.status = persisted.status
        local.progress = persisted.progress
        local.resultPath = persisted.resultPath
        continue
      }

      if (isTaskOwnedByAnotherTab(persisted)) {
        local.status = persisted.status === 'paused' ? 'paused' : 'remote_uploading'
        local.progress = persisted.progress
        local.error = ''
        continue
      }

      // Reconcile authoritative disk offset on Windows Agent / Site Gateway
      try {
        const receipt = await getDesktopFileTransfer(props.desktopSessionId, persisted.id, true)
        if (disposed) return
        if (receipt?.transferId === persisted.id) {
          if (receipt.status === 'uploaded' || receipt.status === 'skipped') {
            local.status = receipt.status === 'skipped' ? 'skipped' : 'success'
            local.progress = 100
            if (receipt.filename) local.remoteName = receipt.filename
            if (receipt.remotePath) local.resultPath = receipt.remotePath
            clearResumableTransferId(local.fingerprint)
            void deleteCachedTransferFile(local.id)
            syncTaskToStore(local, { force: true, clearOwner: true })
            continue
          }
          if (receipt.status === 'cancelled') {
            local.status = 'cancelled'
            clearResumableTransferId(local.fingerprint)
            void deleteCachedTransferFile(local.id)
            syncTaskToStore(local, { force: true, clearOwner: true })
            continue
          }
          if (typeof receipt.offset === 'number' && receipt.offset >= 0 && persisted.fileSize > 0) {
            local.resumedFromOffset = receipt.offset > 0 ? receipt.offset : undefined
            local.progress = Math.min(95, Math.round((receipt.offset / persisted.fileSize) * 95))
          }
        }
      } catch {
        // Keep persisted progress if Agent receipt isn't initialized yet or temporarily unreachable.
      }

      if (!local.hasFileSource) {
        const cachedFile = await loadCachedTransferFile(persisted.id)
        if (disposed) return
        if (cachedFile && cachedFile.size === persisted.fileSize) {
          local.file = cachedFile
          local.hasFileSource = true
        }
      }

      if (!local.hasFileSource) {
        local.status = 'needs_file'
        local.error = ''
      } else if (persisted.status === 'paused') {
        local.status = 'paused'
        local.error = ''
      } else {
        local.status = 'pending'
        local.error = ''
        hasRunnable = true
      }
    }

    queueExpanded.value = true
    emitQueueChange()
    if (hasRunnable && props.sessionActive !== false && props.fileCapabilities?.upload) {
      void processTransferQueue()
    }
  } finally {
    restoringTransfers = false
    if (pendingRestoreCheck && !disposed) {
      pendingRestoreCheck = false
      void restorePersistedTransfers()
    }
  }
}

const resumeFollowing = () => {
  following.value = true
  directoryError.value = ''
  if (props.directoryStatus === 'ready' && props.terminalPath) void loadFiles(props.terminalPath)
}
watch(() => [props.terminalPath, props.directoryStatus, props.active], () => {
  if (!props.sessionKey || !props.active || !following.value || props.directoryStatus !== 'ready' || !props.terminalPath) return
  if (currentPath.value !== props.terminalPath) void loadFiles(props.terminalPath)
})
watch(() => props.hostId, () => {
  listSequence++
  loading.value = false
  following.value = true
  directoryError.value = ''
  currentPath.value = props.sessionKey && props.directoryStatus === 'ready' && props.terminalPath ? props.terminalPath : getRememberedPath()
  pathInput.value = currentPath.value
  files.value = []
  loadedHostId.value = null
  if (props.active) void loadFiles(currentPath.value)
}, { immediate: true })

watch(() => [props.desktopSessionId, props.hostId, props.sessionActive, props.fileCapabilities?.upload], () => {
  if (props.desktopSessionId && props.hostId && props.fileCapabilities?.available) {
    void restorePersistedTransfers()
  }
}, { immediate: true })

unsubscribeTransferBus = subscribeTransferEvents(event => {
  if (disposed || !props.desktopSessionId || !props.hostId) return
  if (event.tabId === TAB_ID) return

  if (event.type === 'tab-released') {
    void restorePersistedTransfers()
    return
  }
  if (event.type === 'task-removed') {
    if (event.hostId !== props.hostId) return
    if (!desktopUploads.has(event.taskId)) {
      transferQueue.value = transferQueue.value.filter(item => item.id !== event.taskId)
      emitQueueChange()
    }
    return
  }
  if (event.type === 'task-updated') {
    if (event.hostId !== props.hostId) return
    if (effectiveUserId.value > 0 && event.userId > 0 && event.userId !== effectiveUserId.value) return
    if (desktopUploads.has(event.task.id)) return

    let local = transferQueue.value.find(item => item.id === event.task.id)
    if (!local) {
      local = {
        id: event.task.id,
        file: new File([], event.task.fileName, {
          type: event.task.fileType || 'application/octet-stream',
          lastModified: event.task.lastModified || 0,
        }),
        fileSize: event.task.fileSize,
        lastModified: event.task.lastModified,
        hasFileSource: false,
        direction: 'upload',
        resumable: true,
        fingerprint: event.task.fingerprint,
        remoteName: event.task.remoteName,
        targetPath: event.task.targetPath,
        conflictPolicy: event.task.conflictPolicy,
        progress: event.task.progress,
        status: 'remote_uploading',
        error: '',
      }
      transferQueue.value.push(local)
      queueExpanded.value = true
    }

    local.progress = event.task.progress
    local.remoteName = event.task.remoteName
    local.resultPath = event.task.resultPath
    local.error = event.task.error || ''
    if (!isTaskUnfinished(event.task.status)) {
      local.status = event.task.status
      local.speedLabel = ''
      local.etaLabel = ''
      if (event.task.status === 'success' && props.active) void refreshFiles()
    } else if (isTaskOwnedByAnotherTab(event.task)) {
      local.status = event.task.status === 'paused' ? 'paused' : 'remote_uploading'
      local.speedLabel = event.speedLabel || ''
      local.etaLabel = event.etaLabel || ''
    } else {
      void restorePersistedTransfers()
      return
    }
    emitQueueChange()
  }
})

watch(() => props.active, active => {
  if (active && loadedHostId.value !== props.hostId) void loadFiles(currentPath.value || getRememberedPath())
})

onBeforeUnmount(() => {
  disposed = true
  if (leaseHeartbeatTimer) {
    clearInterval(leaseHeartbeatTimer)
    leaseHeartbeatTimer = null
  }
  unsubscribeTransferBus?.()
  unsubscribeTransferBus = null
  cacheAbortControllers.forEach(controller => controller.abort())
  cacheAbortControllers.clear()
  activeRequests.forEach(request => request.abort())
  activeRequests.clear()
  desktopUploads.forEach(upload => upload.dispose())
  desktopUploads.clear()
  desktopDownloads.forEach(download => download.cancel())
  desktopDownloads.clear()
  releaseTabTransferLeases(TAB_ID)
})

const hasActiveLocalTransfers = () =>
  desktopUploads.size > 0 || desktopDownloads.size > 0 || activeRequests.size > 0

defineExpose({
  openUploadPicker,
  prepareUpload,
  refreshFiles,
  hasActiveLocalTransfers,
  getCurrentPath: () => currentPath.value
})
</script>

<style scoped lang="scss">
.directory-follow { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 7px 12px; background: #f6f8fb; color: #52647d; font-size: 12px; }
.directory-error { padding: 8px 12px; color: #b42318; background: #fff1f0; font-size: 12px; overflow-wrap: anywhere; }
.host-file-panel {
  position: relative;
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  min-height: 0;
  overflow: hidden;
  color: #1f2937;
  background: #ffffff;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-height: 58px;
  padding: 10px 12px 10px 14px;
  border-bottom: 1px solid #e5e7eb;
}

.panel-heading,
.queue-title,
.confirmation-summary {
  display: flex;
  align-items: center;
  gap: 10px;
}

.panel-heading > .el-icon {
  width: 32px;
  height: 32px;
  border-radius: 8px;
  color: #1677ff;
  background: #eaf3ff;
}

.panel-title-copy {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.panel-title-copy strong {
  font-size: 14px;
}

.panel-title-copy span {
  max-width: 250px;
  overflow: hidden;
  color: #8b95a5;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path-section {
  padding: 12px;
  border-bottom: 1px solid #e8ebf0;
  background: #fbfcfe;
}

.path-toolbar {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}

.path-input :deep(.el-input__wrapper) {
  box-shadow: 0 0 0 1px #dfe3ea inset;
}

.path-input :deep(.el-input__inner) {
  font-family: Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}

.path-breadcrumb-wrap {
  margin-top: 8px;
  overflow-x: auto;
}

.path-breadcrumb {
  width: max-content;
  font-size: 12px;
}

.path-breadcrumb :deep(.el-breadcrumb__inner) {
  color: #5f6b7a;
  cursor: pointer;
}

.file-list {
  flex: 1;
  min-height: 150px;
  overflow: hidden;
}

.file-table {
  width: 100%;
}

.file-table :deep(.el-table__cell) {
  padding: 7px 0;
}

.file-name {
  display: flex;
  align-items: center;
  width: 100%;
  min-width: 0;
  padding: 0;
  border: 0;
  color: #273244;
  background: transparent;
  font: inherit;
  text-align: left;
}

.file-name .el-icon {
  flex: none;
  margin-right: 8px;
  color: #8d98a8;
  font-size: 17px;
}

.file-name span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.file-name.is-directory {
  color: #1677ff;
  cursor: pointer;
}

.file-name.is-directory .el-icon {
  color: #409eff;
}

.secondary-text {
  color: #7b8492;
  font-size: 12px;
  white-space: nowrap;
}

.permission-value {
  padding: 3px 7px;
  border-radius: 5px;
  color: #606b7b;
  background: #f3f5f8;
  font-size: 12px;
}

.row-actions {
  display: flex;
  justify-content: flex-end;
  padding-right: 8px;
}

.transfer-queue {
  flex: none;
  border-top: 1px solid #dfe4eb;
  background: #ffffff;
}

.queue-header {
  display: flex;
  align-items: center;
  width: 100%;
  min-height: 38px;
  padding: 0 12px;
  border: 0;
  color: #344054;
  background: #f7f9fc;
  cursor: pointer;
}

.queue-title {
  font-size: 12px;
  font-weight: 600;
}

.queue-count {
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 9px;
  color: #1677ff;
  background: #e7f1ff;
  line-height: 18px;
  text-align: center;
}

.queue-summary {
  flex: 1;
  color: #8a94a3;
  font-size: 11px;
  text-align: right;
}

.queue-header > .el-icon {
  margin-left: 8px;
  transition: transform 0.2s ease;
}

.queue-header > .el-icon.is-collapsed {
  transform: rotate(180deg);
}

.queue-content {
  max-height: 230px;
  overflow-y: auto;
}

.transfer-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 4px 10px;
  padding: 8px 12px;
  border-top: 1px solid #f0f2f5;
}

.transfer-meta {
  min-width: 0;
}

.transfer-name,
.transfer-destination,
.transfer-error {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.transfer-name {
  color: #344054;
  font-size: 12px;
  font-weight: 600;
}

.transfer-destination {
  color: #98a1af;
  font-family: Menlo, Monaco, Consolas, monospace;
  font-size: 10px;
}

.transfer-state {
  display: flex;
  align-items: center;
  gap: 5px;
}

.state-label {
  color: #7b8492;
  font-size: 11px;
  white-space: nowrap;
}

.state-label.is-success,
.state-label.is-skipped {
  color: #16a34a;
}

.state-label.is-error {
  color: #dc2626;
}

.state-label.is-remote_uploading {
  color: #2563eb;
}

.state-label.is-needs_file {
  color: #d97706;
}

.remote-tab-hint {
  padding: 1px 6px;
  border-radius: 4px;
  color: #2563eb;
  background: #eff6ff;
  font-size: 10px;
  white-space: nowrap;
}

.transfer-item :deep(.el-progress) {
  grid-column: 1 / -1;
}

.transfer-error {
  grid-column: 1 / -1;
  color: #dc2626;
  font-size: 10px;
}

.queue-more,
.queue-footer {
  padding: 5px 12px;
  color: #98a1af;
  font-size: 11px;
  text-align: center;
}

.queue-footer {
  text-align: right;
}

.native-file-input {
  display: none;
}

.drop-overlay {
  position: absolute;
  z-index: 20;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(240, 247, 255, 0.92);
  pointer-events: none;
}

.drop-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  width: 100%;
  padding: 32px 18px;
  border: 2px dashed #409eff;
  border-radius: 12px;
  color: #1677ff;
}

.drop-card .el-icon {
  margin-bottom: 10px;
  font-size: 34px;
}

.drop-card span {
  max-width: 100%;
  margin-top: 6px;
  overflow: hidden;
  color: #718096;
  font: 11px Menlo, Monaco, Consolas, monospace;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.confirmation-summary {
  padding: 14px;
  margin-bottom: 18px;
  border: 1px solid #dceaff;
  border-radius: 8px;
  color: #1677ff;
  background: #f3f8ff;
}

.confirmation-summary > .el-icon {
  font-size: 28px;
}

.confirmation-summary div {
  display: flex;
  flex-direction: column;
}

.upload-safety-hint {
  margin-top: 7px;
  color: #8a94a3;
  font-size: 12px;
  line-height: 1.5;
}

.confirmation-summary span {
  margin-top: 3px;
  color: #718096;
  font-size: 12px;
}

.pending-file-list {
  max-height: 150px;
  overflow: auto;
  border: 1px solid #ebeef3;
  border-radius: 7px;
}

.pending-file-list > div {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 8px 11px;
  border-bottom: 1px solid #f1f3f5;
  color: #667085;
  font-size: 12px;
}

.pending-file-list > div:last-child {
  border-bottom: 0;
}

.pending-file-list span:first-child {
  overflow: hidden;
  color: #344054;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pending-more {
  justify-content: center !important;
  color: #98a1af !important;
}

.is-compact .path-section {
  padding: 10px;
}

.is-compact .file-table :deep(.el-table__cell) {
  padding: 6px 0;
}

@media (max-width: 640px) {
  .upload-confirmation :deep(.el-radio-group) {
    display: flex;
    width: 100%;
  }

  .upload-confirmation :deep(.el-radio-button) {
    flex: 1;
  }

  .upload-confirmation :deep(.el-radio-button__inner) {
    width: 100%;
    padding-right: 8px;
    padding-left: 8px;
  }
}
</style>
