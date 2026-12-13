<template>
  <div ref="desktopPage" class="desktop-page">
    <div class="desktop-header">
      <div class="desktop-title-group">
        <div class="desktop-title">{{ hostName || '远程桌面' }}</div>
        <div class="desktop-subtitle">
          <span>Windows 远程桌面</span>
          <span v-if="siteGatewayName">经站点网关 {{ siteGatewayName }}</span>
          <span class="desktop-upload-tip">文件管理可上传到 Windows 指定目录</span>
        </div>
      </div>
      <div class="desktop-actions">
        <label class="desktop-mode-control">
          <span>连接模式</span>
          <select v-model="selectedMode" aria-label="连接模式" :disabled="settingsDisabled">
            <option value="high_quality">高清</option>
            <option value="low_bandwidth">省带宽</option>
          </select>
        </label>
        <label v-if="selectedMode === 'low_bandwidth'" class="desktop-fixed-setting">
          <input v-model="selectedFixedResolution" type="checkbox" :disabled="settingsDisabled" />
          <span>固定 {{ desktopFixedSize.width }} × {{ desktopFixedSize.height }}</span>
        </label>
        <el-button v-if="connectionStarted && (settingsChanged || connectionEnded || resizeNeedsReconnect)" type="primary" :disabled="closing || (!connected && !connectionEnded)" :loading="reconnecting" @click="handleReconnect">{{ reconnecting ? '正在保存并重连' : settingsChanged && !connectionEnded ? '应用并重新连接' : '重新连接' }}</el-button>
        <el-button v-if="connectionStarted" :aria-expanded="diagnosticsVisible" @click="diagnosticsVisible = true">会话诊断</el-button>
        <el-button :disabled="(!connected && !remoteSessionActive) || Boolean(errorMessage)" :aria-expanded="filePanelVisible" @click="openFilePanel()">{{ persistedUnfinishedCount > 0 ? `文件管理 (${persistedUnfinishedCount})` : '文件管理' }}</el-button>
        <el-button :disabled="!connected" @click="desktopRef?.openClipboard()">剪贴板</el-button>
        <el-button :disabled="!connected" @click="desktopRef?.ctrlAltDel()">Ctrl+Alt+Del</el-button>
        <el-dropdown :disabled="!connected" trigger="click" @command="handleShortcutCommand">
          <el-button :disabled="!connected">组合键</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="ctrl_shift_esc">任务管理器 (Ctrl+Shift+Esc)</el-dropdown-item>
              <el-dropdown-item command="win_r">运行 (Win+R)</el-dropdown-item>
              <el-dropdown-item command="win_e">资源管理器 (Win+E)</el-dropdown-item>
              <el-dropdown-item command="win_d">显示桌面 (Win+D)</el-dropdown-item>
              <el-dropdown-item command="win">开始菜单 (Win)</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <el-button @click="handleFullscreen">{{ fullscreen ? '退出全屏' : '全屏' }}</el-button>
        <el-button type="danger" :disabled="reconnecting" :loading="closing" @click="handleClose">{{ closing ? '正在保存并关闭' : '关闭' }}</el-button>
      </div>
    </div>

    <div v-if="errorMessage" class="desktop-error">
      <el-result icon="error" title="桌面启动失败" :sub-title="errorMessage">
        <template #extra>
          <el-button @click="handleClose">关闭页面</el-button>
        </template>
      </el-result>
    </div>

    <div v-else ref="desktopBody" class="desktop-body" @dragenter.capture="handleDragOver" @dragover.capture="handleDragOver" @drop.capture="handleDrop">
      <IronRDPDesktop
        v-if="sessionId && connectionStarted"
        :key="sessionId"
        ref="desktopRef"
        :session-id="sessionId"
        :connection-mode="activeMode"
        :fixed-resolution="activeFixedResolution"
        @connected="handleConnected"
        @closed="handleDisconnected"
        @resize-retry="resizeNeedsReconnect = $event"
      />
      <div v-else class="desktop-connect-panel">
        <div class="desktop-connect-card">
          <h1>连接 Windows 远程桌面</h1>
          <p>{{ selectedProfile.description }}</p>
          <p class="desktop-connect-detail" v-if="fixedResolutionSelected">全屏时等比例显示，远程分辨率保持固定。</p>
          <p class="desktop-connect-detail" v-else>分辨率随窗口调整，最高 {{ desktopDisplayBounds.maxWidth }} × {{ desktopDisplayBounds.maxHeight }}。</p>
          <p v-if="remoteSessionActive" class="desktop-resume-banner" role="status">
            当前桌面已在原标签页连接；可直接点击右上角「文件管理」查看实时传输进度，或点击下方建立独立桌面会话。
          </p>
          <p v-else-if="persistedUnfinishedCount > 0" class="desktop-resume-banner" role="status">
            检测到 {{ persistedUnfinishedCount }} 个未完成的文件上传任务，连接桌面后将自动继续断点续传。
          </p>
          <el-button type="primary" :loading="preparing" :disabled="closing || !sessionId" @click="startConnection">{{ persistedUnfinishedCount > 0 && !remoteSessionActive ? '连接桌面并继续续传' : '连接桌面' }}</el-button>
          <p class="desktop-connect-detail">将记住本次选择；连接后切换模式会保存录像并重新连接。</p>
        </div>
      </div>
    </div>

    <el-drawer v-model="filePanelVisible" title="Windows 文件管理" size="min(640px, 100vw)" :close-on-click-modal="false" class="desktop-file-drawer">
      <div class="desktop-file-content" v-loading="fileLoading">
        <HostFilePanel
          v-if="fileCapabilities?.available && fileCapabilities.browse && desktopHostId"
          ref="filePanelRef"
          :host-id="desktopHostId"
          :host-name="hostName"
          host-os-type="windows"
          :desktop-session-id="sessionId"
          :desktop-user-id="desktopUserId"
          :session-active="connected || remoteSessionActive"
          :file-capabilities="fileCapabilities"
          :active="filePanelVisible"
          :show-header="false"
          compact
        />
        <el-empty v-else-if="!fileLoading" :description="fileUnavailableReason">
          <el-button @click="loadFileCapabilities">重新检查</el-button>
        </el-empty>
      </div>
    </el-drawer>
    <DesktopDiagnosticsDrawer v-if="diagnosticsVisible" v-model="diagnosticsVisible" :session-id="sessionId" :connected="connected" :site-gateway-name="siteGatewayName" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { closeDesktopSession, createDesktopSession, getDesktopSession, heartbeatDesktopSession } from '@/api/host'
import { getDesktopFileCapabilities, type DesktopFileCapabilities } from '@/api/desktopFiles'
import {
  TAB_ID,
  claimDesktopSessionLease,
  consumeDesktopReloadState,
  countUnfinishedPersistedTasks,
  isDesktopSessionOwnedByAnotherTab,
  refreshDesktopSessionLease,
  releaseDesktopSessionLease,
  releaseTabTransferLeases,
  saveDesktopReloadState,
  subscribeTransferEvents,
} from '@/utils/desktopTransferStore'
import HostFilePanel from './components/HostFilePanel.vue'
import IronRDPDesktop from '@/components/desktop/IronRDPDesktop.vue'
import type { DesktopShortcutPreset } from '@/components/desktop/ironRdpClient'
import DesktopDiagnosticsDrawer from '@/components/desktop/DesktopDiagnosticsDrawer.vue'
import {
  desktopDimensions, desktopDisplayBounds, desktopDisplayProfiles, desktopFixedSize,
  readDesktopConnectionMode, readDesktopFixedResolution, rememberDesktopConnectionMode, rememberDesktopFixedResolution, type DesktopConnectionMode,
} from '@/components/desktop/desktopDisplay'

const route = useRoute()
const router = useRouter()
const desktopPage = ref<HTMLElement | null>(null)
const desktopBody = ref<HTMLElement | null>(null)
const desktopRef = ref<InstanceType<typeof IronRDPDesktop> | null>(null)
const connected = ref(false)
const siteGatewayName = ref('')
const closing = ref(false)
const preparing = ref(true)
const reconnecting = ref(false)
const connectionStarted = ref(false)
const connectionEnded = ref(false)
const fullscreen = ref(false)
const selectedMode = ref<DesktopConnectionMode>('high_quality')
const activeMode = ref<DesktopConnectionMode>('high_quality')
const selectedFixedResolution = ref(false)
const activeFixedResolution = ref(false)
const resizeNeedsReconnect = ref(false)
const diagnosticsVisible = ref(false)
const fixedResolutionSelected = computed(() => selectedMode.value === 'low_bandwidth' && selectedFixedResolution.value)
const settingsDisabled = computed(() => preparing.value || closing.value || reconnecting.value || (connectionStarted.value && !connected.value && !connectionEnded.value))
const settingsChanged = computed(() => selectedMode.value !== activeMode.value || fixedResolutionSelected.value !== activeFixedResolution.value)
const selectedProfile = computed(() => desktopDisplayProfiles[selectedMode.value])
const desktopUserId = ref(0)
const ownsCurrentSession = ref(false)
const remoteSessionActive = ref(false)
const persistedUnfinishedCount = ref(0)
let pendingAutoOpenDrawer = false
let disposed = false
let recordingFailureShown = false
const filePanelRef = ref<InstanceType<typeof HostFilePanel> | null>(null)
const filePanelVisible = ref(false)
const fileLoading = ref(false)
const fileCapabilities = ref<DesktopFileCapabilities | null>(null)
const desktopHostId = ref(0)
const desktopHostName = ref('')
const fileUnavailableReason = ref('正在检查文件访问能力')
const errorMessage = ref('')
const closeSubmitted = ref(false)
let heartbeatTimer: ReturnType<typeof setInterval> | null = null
let leaseRefreshTimer: ReturnType<typeof setInterval> | null = null
let unsubscribeTransferBus: (() => void) | null = null
let closePromise: Promise<void> | undefined

const syncPersistedTransferCount = () => {
  persistedUnfinishedCount.value = desktopHostId.value
    ? countUnfinishedPersistedTasks(desktopUserId.value, desktopHostId.value)
    : 0
}

type FileSystemEntryLike = {
  isDirectory: boolean
}

type TransferItemWithEntry = DataTransferItem & {
  webkitGetAsEntry?: () => FileSystemEntryLike | null
  getAsEntry?: () => FileSystemEntryLike | null
}

const sessionId = ref(Number(route.query.sessionId || 0))
const hostName = computed(() => desktopHostName.value || String(route.query.hostName || ''))

const loadFileCapabilities = async () => {
  if (fileLoading.value || !sessionId.value) return
  fileLoading.value = true
  const requestedSessionId = sessionId.value
  try {
    const [session, capabilities] = await Promise.all([
      getDesktopSession(sessionId.value), getDesktopFileCapabilities(sessionId.value)
    ])
    if (disposed || requestedSessionId !== sessionId.value) return
    desktopHostId.value = Number(session.hostId)
    desktopHostName.value = session.hostName || ''
    fileCapabilities.value = capabilities
    fileUnavailableReason.value = capabilities.reason || '当前主机暂不可访问文件，请检查 Windows Agent 是否在线并支持文件管理。'
  } catch (error: any) {
    if (disposed || requestedSessionId !== sessionId.value) return
    fileCapabilities.value = null
    fileUnavailableReason.value = error?.response?.data?.message || error?.message || '无法检查文件访问能力，请稍后重试。'
  } finally {
    fileLoading.value = false
  }
}

const openFilePanel = async (files: File[] = []) => {
  filePanelVisible.value = true
  if (!fileCapabilities.value) await loadFileCapabilities()
  await nextTick()
  if (files.length && fileCapabilities.value?.available && fileCapabilities.value.upload) {
    filePanelRef.value?.prepareUpload(files)
  }
}

const stopHeartbeat = () => {
  if (heartbeatTimer) {
    clearInterval(heartbeatTimer)
    heartbeatTimer = null
  }
  if (leaseRefreshTimer) {
    clearInterval(leaseRefreshTimer)
    leaseRefreshTimer = null
  }
}

const sendHeartbeat = async () => {
  if (!sessionId.value || closeSubmitted.value || !ownsCurrentSession.value) return
  refreshDesktopSessionLease(sessionId.value)
  try {
    await heartbeatDesktopSession(sessionId.value)
  } catch {
    // 心跳失败交给后端过期扫描处理，避免干扰桌面操作
  }
}

const startHeartbeat = () => {
  stopHeartbeat()
  if (!ownsCurrentSession.value || !sessionId.value) return
  claimDesktopSessionLease(sessionId.value)
  void sendHeartbeat()
  heartbeatTimer = setInterval(() => {
    void sendHeartbeat()
  }, 30_000)
  leaseRefreshTimer = setInterval(() => {
    if (ownsCurrentSession.value && sessionId.value && !closeSubmitted.value) {
      refreshDesktopSessionLease(sessionId.value)
    }
  }, 4_000)
}

const submitCloseDuringUnload = () => {
  const token = localStorage.getItem('token')
  if (!token || !sessionId.value || !ownsCurrentSession.value) return false
  try {
    void fetch(`/api/v1/desktop-sessions/${sessionId.value}/close`, {
      method: 'POST', headers: { Authorization: `Bearer ${token}` }, credentials: 'include', keepalive: true,
    }).catch(() => {})
    return true
  } catch { return false }
}

type CloseMode = 'normal' | 'unload'

const closeSession = async (mode: CloseMode = 'normal') => {
  if (!ownsCurrentSession.value || closeSubmitted.value || !sessionId.value) return
  const closingId = sessionId.value
  stopHeartbeat()
  releaseDesktopSessionLease(closingId)

  if (mode === 'unload' && submitCloseDuringUnload()) {
    closeSubmitted.value = true
    return
  }
  if (closePromise) return closePromise
  closePromise = closeDesktopSession(closingId).then(() => { closeSubmitted.value = true }).catch(() => {
    // A pagehide request or the server expiry scanner can retry a failed close.
    closePromise = undefined
  })
  return closePromise
}

const hasDirectoryDrop = (dataTransfer: DataTransfer | null) => {
  if (!dataTransfer?.items?.length) return false

  for (const item of Array.from(dataTransfer.items)) {
    if (item.kind !== 'file') continue

    const itemWithEntry = item as TransferItemWithEntry
    const getEntry = itemWithEntry.webkitGetAsEntry || itemWithEntry.getAsEntry
    if (typeof getEntry !== 'function') continue

    const entry = getEntry.call(itemWithEntry)
    if (entry?.isDirectory) return true
  }

  return false
}

const hasFileDrop = (dataTransfer: DataTransfer | null) => {
  if (dataTransfer?.files?.length) return true
  if (!dataTransfer?.items?.length) return false
  return Array.from(dataTransfer.items).some((item) => item.kind === 'file')
}

const getDroppedFiles = (dataTransfer: DataTransfer | null) => {
  if (!dataTransfer?.files?.length) return []
  return Array.from(dataTransfer.files)
}

const stopDropEvent = (event: DragEvent) => {
  event.preventDefault()
  event.stopPropagation()
  if (typeof event.stopImmediatePropagation === 'function') {
    event.stopImmediatePropagation()
  }
}

const handleDragOver = (event: DragEvent) => {
  if (!hasFileDrop(event.dataTransfer)) return
  stopDropEvent(event)
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
}

const handleDrop = async (event: DragEvent) => {
  if (!hasFileDrop(event.dataTransfer)) return
  stopDropEvent(event)
  const dataTransfer = event.dataTransfer
  if (hasDirectoryDrop(dataTransfer)) {
    if (connected.value && desktopRef.value?.stageDroppedDataTransfer) {
      await desktopRef.value.stageDroppedDataTransfer(dataTransfer)
      return
    }
    ElMessage.warning('请先连接远程桌面后再拖拽文件夹')
    return
  }
  const files = getDroppedFiles(dataTransfer)
  if (!files.length) return

  if (!filePanelVisible.value && !fileCapabilities.value) {
    await loadFileCapabilities()
  }
  if (fileCapabilities.value?.available && fileCapabilities.value.upload) {
    void openFilePanel(files)
    return
  }
  if (connected.value && desktopRef.value?.stageDroppedDataTransfer) {
    await desktopRef.value.stageDroppedDataTransfer(dataTransfer)
    return
  }
  void openFilePanel(files)
}

const handleShortcutCommand = (command: DesktopShortcutPreset) => {
  desktopRef.value?.sendShortcut(command)
}

const handleConnected = (gatewayName = '') => {
  connected.value = true
  siteGatewayName.value = gatewayName
  syncPersistedTransferCount()
  if (pendingAutoOpenDrawer || persistedUnfinishedCount.value > 0) {
    pendingAutoOpenDrawer = false
    void openFilePanel()
  }
}

const handleDisconnected = () => {
  connected.value = false
  siteGatewayName.value = ''
  connectionEnded.value = true
  if (!reconnecting.value) void closeSession('normal')
}

const startConnection = async () => {
  if (preparing.value || closing.value || !sessionId.value) return
  if (!ownsCurrentSession.value && desktopHostId.value) {
    preparing.value = true
    try {
      const dimensions = fixedResolutionSelected.value
        ? desktopFixedSize
        : desktopDimensions(desktopBody.value?.clientWidth || 1280, desktopBody.value?.clientHeight || 720)
      const next = await createDesktopSession(desktopHostId.value, dimensions)
      if (disposed) {
        void closeDesktopSession(next.sessionId).catch(() => {})
        return
      }
      sessionId.value = Number(next.sessionId)
      ownsCurrentSession.value = true
      remoteSessionActive.value = false
      closeSubmitted.value = false
      closePromise = undefined
      connectionEnded.value = false
      recordingFailureShown = false
      fileCapabilities.value = null
      await router.replace({ path: '/desktop', query: { sessionId: String(sessionId.value), hostName: hostName.value } })
      if (disposed) return
      startHeartbeat()
    } catch (error: any) {
      ElMessage.error(error?.response?.data?.message || error?.message || '创建桌面会话失败，请重试')
      return
    } finally {
      preparing.value = false
    }
  }
  activeMode.value = selectedMode.value
  activeFixedResolution.value = fixedResolutionSelected.value
  resizeNeedsReconnect.value = false
  rememberDesktopConnectionMode(desktopUserId.value, activeMode.value)
  if (activeMode.value === 'low_bandwidth') rememberDesktopFixedResolution(desktopUserId.value, selectedFixedResolution.value)
  connectionStarted.value = true
}

const handleReconnect = async () => {
  if (reconnecting.value || closing.value || !desktopHostId.value) return
  reconnecting.value = true
  syncPersistedTransferCount()
  const reopenDrawer = filePanelVisible.value || persistedUnfinishedCount.value > 0
  filePanelVisible.value = false
  diagnosticsVisible.value = false
  try {
    // A consumed RDP ticket and a WebM recording belong to one session. Finish
    // both before creating a replacement so recordings never get concatenated.
    await desktopRef.value?.shutdown()
    if (ownsCurrentSession.value) {
      await closeSession('normal')
      if (disposed) return
      if (desktopRef.value?.recordingFailed) {
        ElMessage.error('当前录像未完整保存，请先查看录像提示。')
        return
      }
      if (!closeSubmitted.value) throw new Error('旧桌面会话尚未确认关闭，请重试')
    }
    const dimensions = fixedResolutionSelected.value ? desktopFixedSize : desktopDimensions(desktopBody.value?.clientWidth || 1280, desktopBody.value?.clientHeight || 720)
    const next = await createDesktopSession(desktopHostId.value, dimensions)
    if (disposed) { void closeDesktopSession(next.sessionId).catch(() => {}); return }
    connectionStarted.value = false
    sessionId.value = Number(next.sessionId)
    ownsCurrentSession.value = true
    remoteSessionActive.value = false
    closeSubmitted.value = false
    closePromise = undefined
    connectionEnded.value = false
    recordingFailureShown = false
    fileCapabilities.value = null
    pendingAutoOpenDrawer = reopenDrawer
    await router.replace({ path: '/desktop', query: { sessionId: String(sessionId.value), hostName: hostName.value } })
    if (disposed) return
    await nextTick()
    startHeartbeat()
    await startConnection()
  } catch (error: any) {
    ElMessage.error(error?.response?.data?.message || error?.message || '重新连接失败，请重试')
  } finally {
    reconnecting.value = false
  }
}

const handleClose = async () => {
  if (closing.value || reconnecting.value) return
  closing.value = true
  await desktopRef.value?.shutdown()
  await closeSession('normal')
  if (desktopRef.value?.recordingFailed && !recordingFailureShown) {
    recordingFailureShown = true
    closing.value = false
    ElMessage.error('桌面已断开，但录像未完整保存。请查看页面提示，再关闭此页。')
    return
  }
  window.close()
  router.push('/asset/hosts')
}

const handleFullscreen = async () => {
  const element = desktopPage.value
  if (!element) return
  try {
    if (document.fullscreenElement) await document.exitFullscreen()
    else await element.requestFullscreen()
  } catch {
    ElMessage.info('浏览器暂不支持全屏，请使用浏览器的全屏功能')
  }
}
const handleFullscreenChange = () => { fullscreen.value = document.fullscreenElement === desktopPage.value }

const hasActiveManagedDesktop = () =>
  ownsCurrentSession.value && connected.value && !closing.value && !reconnecting.value

const handleBeforeUnload = (event: BeforeUnloadEvent) => {
  if (filePanelRef.value?.hasActiveLocalTransfers?.() || hasActiveManagedDesktop()) {
    event.preventDefault()
    event.returnValue = ''
  }
}

const handlePageHide = () => {
  if (ownsCurrentSession.value && connected.value && !closing.value && sessionId.value) {
    saveDesktopReloadState({
      sessionId: sessionId.value,
      hostId: desktopHostId.value,
      drawerOpen: filePanelVisible.value || Boolean(filePanelRef.value?.hasActiveLocalTransfers?.()),
    })
  }
  if (ownsCurrentSession.value && !closing.value) {
    void desktopRef.value?.shutdown(true, { keepalive: true })
  }
  releaseTabTransferLeases()
  void closeSession('unload')
}

onMounted(async () => {
  window.addEventListener('beforeunload', handleBeforeUnload)
  window.addEventListener('pagehide', handlePageHide)
  document.addEventListener('fullscreenchange', handleFullscreenChange)
  unsubscribeTransferBus = subscribeTransferEvents(event => {
    if (disposed) return
    syncPersistedTransferCount()
    if (event.type === 'tab-released' && event.tabId !== TAB_ID && remoteSessionActive.value) {
      // Original tab closed or reloaded; prompt / switch cleanly when user connects here.
      if (!isDesktopSessionOwnedByAnotherTab(sessionId.value)) {
        remoteSessionActive.value = false
      }
    }
  })

  if (!sessionId.value) {
    errorMessage.value = '缺少桌面会话 ID'
    preparing.value = false
    return
  }

  let autoReconnectFromReload = false
  try {
    const session = await getDesktopSession(sessionId.value)
    if (disposed) return
    desktopHostId.value = Number(session.hostId)
    desktopHostName.value = session.hostName || ''
    desktopUserId.value = Number(session.userId || 0)
    selectedMode.value = readDesktopConnectionMode(desktopUserId.value)
    selectedFixedResolution.value = readDesktopFixedResolution(desktopUserId.value)
    syncPersistedTransferCount()

    const reloadState = consumeDesktopReloadState(sessionId.value)
    const anotherTabOwns = isDesktopSessionOwnedByAnotherTab(sessionId.value)
    const status = typeof session.status === 'string' ? session.status : ''

    if (!anotherTabOwns && (!status || status === 'creating')) {
      ownsCurrentSession.value = true
      remoteSessionActive.value = false
      startHeartbeat()
    } else if (anotherTabOwns || status === 'active') {
      // Cloned / duplicated tab: never disturb or close the original tab's active session.
      ownsCurrentSession.value = false
      remoteSessionActive.value = status === 'active'
      if (remoteSessionActive.value && persistedUnfinishedCount.value > 0) {
        void openFilePanel()
      }
    } else {
      // Closed/expired session (e.g. after F5 reload or revisiting URL).
      ownsCurrentSession.value = false
      remoteSessionActive.value = false
      if (reloadState) {
        pendingAutoOpenDrawer = reloadState.drawerOpen || persistedUnfinishedCount.value > 0
        autoReconnectFromReload = true
      }
    }
  } catch (error: any) {
    if (!disposed) errorMessage.value = error?.response?.data?.message || '无法加载桌面会话，请重新打开远程桌面'
  } finally {
    preparing.value = false
  }

  if (autoReconnectFromReload && !disposed && !errorMessage.value) {
    await startConnection()
  }
})

onBeforeUnmount(() => {
  disposed = true
  stopHeartbeat()
  unsubscribeTransferBus?.()
  unsubscribeTransferBus = null
  window.removeEventListener('beforeunload', handleBeforeUnload)
  window.removeEventListener('pagehide', handlePageHide)
  document.removeEventListener('fullscreenchange', handleFullscreenChange)
  releaseTabTransferLeases()
  void closeSession('unload')
})
</script>

<style scoped>
.desktop-page {
  flex: 1;
  width: 100%;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: #0f172a;
}

.desktop-header {
  flex-shrink: 0;
  min-height: 64px;
  padding: 10px 20px;
  gap: 12px;
  flex-wrap: wrap;
  display: flex;
  align-items: center;
  justify-content: space-between;
  border-bottom: 1px solid rgba(148, 163, 184, 0.2);
  background: rgba(15, 23, 42, 0.92);
  color: #e2e8f0;
}

.desktop-title {
  font-size: 16px;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.desktop-subtitle {
  margin-top: 4px;
  font-size: 12px;
  color: #94a3b8;
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
}

.desktop-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}

.desktop-actions :deep(.el-button + .el-button) { margin-left: 0; }
.desktop-mode-control { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.desktop-mode-control select { min-height: 32px; padding: 4px 24px 4px 10px; border: 1px solid #64748b; border-radius: 4px; background: #1e293b; color: #f1f5f9; font: inherit; cursor: pointer; }
.desktop-mode-control select:focus-visible { outline: 2px solid #60a5fa; outline-offset: 2px; }
.desktop-mode-control select:disabled { opacity: 0.6; cursor: default; }
.desktop-fixed-setting { display: flex; align-items: center; gap: 6px; min-height: 32px; font-size: 13px; }
.desktop-fixed-setting input { accent-color: #60a5fa; }
.desktop-fixed-setting input:focus-visible { outline: 2px solid #60a5fa; outline-offset: 2px; }
.desktop-page:fullscreen { width: 100vw; height: 100dvh; }
.desktop-connect-panel { height: 100%; overflow: auto; display: grid; align-items: center; justify-items: center; padding: 24px; box-sizing: border-box; color: #e2e8f0; }
.desktop-connect-card { max-width: 540px; }
.desktop-connect-card h1 { margin: 0 0 16px; font-size: 22px; }
.desktop-connect-card p { font-size: 14px; line-height: 1.7; }
.desktop-connect-card .el-button { margin: 12px 0; }
.desktop-connect-detail { color: #94a3b8; }
.desktop-resume-banner {
  margin: 10px 0;
  padding: 10px 12px;
  border: 1px solid rgba(96, 165, 250, 0.45);
  border-radius: 6px;
  background: rgba(30, 58, 138, 0.35);
  color: #bfdbfe;
  font-size: 13px;
  line-height: 1.5;
}

.desktop-upload-tip {
  color: #60a5fa;
}

.desktop-body {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.desktop-error {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #f8fafc;
}

.desktop-file-content {
  height: 100%;
  min-height: 240px;
}

:deep(.desktop-file-drawer .el-drawer__body) {
  padding: 0;
  overflow: hidden;
}

@media (max-width: 640px) {
  .desktop-header {
    height: auto;
    min-height: 64px;
    padding: 12px;
    gap: 12px;
    flex-wrap: wrap;
  }
  .desktop-actions { gap: 8px; }
  .desktop-actions :deep(.el-button), .desktop-mode-control select { min-height: 44px; }
  .desktop-fixed-setting { min-height: 44px; }
}
</style>
