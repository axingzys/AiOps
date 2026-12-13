<template>
  <div class="terminal-page">
    <!-- 左侧分组和主机列表 -->
    <div v-show="!sidebarCollapsed" class="terminal-sidebar">
      <div class="sidebar-header">
        <div class="sidebar-title">
          <el-icon><Collection /></el-icon>
          <span>资产分组</span>
        </div>
        <div class="sidebar-hint">仅显示支持 SSH 的主机</div>
        <div class="search-box">
          <el-input
            v-model="searchKeyword"
            placeholder="搜索主机..."
            clearable
            size="small"
            class="search-input"
          >
            <template #prefix>
              <el-icon><Search /></el-icon>
            </template>
          </el-input>
        </div>
      </div>

      <div class="sidebar-content">
        <el-tree
          :data="filteredTreeData"
          :props="treeProps"
          :default-expanded-keys="['all']"
          :expand-on-click-node="false"
          :highlight-current="true"
          node-key="key"
          class="terminal-tree"
        >
          <template #default="{ node, data }">
            <div class="tree-node" @dblclick="handleNodeDblClick(data, $event)">
              <span class="node-icon">
                <el-icon v-if="data.type === 'group'"><Folder /></el-icon>
                <svg v-else class="host-svg-icon" viewBox="0 0 24 24" fill="currentColor">
                  <path d="M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.11-.9-2-2-2H4c-1.11 0-2 .89-2 2v10c0 1.1.89 2 2 2H0v2h24v-2h-4zM4 6h16v10H4V6z"/>
                </svg>
              </span>
              <span class="node-label">{{ node.label }}</span>
              <span v-if="data.type === 'group'" class="node-count">({{ data.hostCount || 0 }})</span>
              <span v-if="data.type === 'host'" class="node-status" :class="getStatusClass(data.status)"></span>
            </div>
          </template>
        </el-tree>
      </div>
    </div>

    <!-- 右侧终端区域 -->
    <div class="terminal-main" @keydown.capture="handleWorkspaceShortcut">
      <div class="workspace-view-toolbar">
        <el-button size="small" :aria-label="sidebarCollapsed ? '展开主机侧栏' : '收起主机侧栏'" @click="sidebarCollapsed = !sidebarCollapsed">
          <el-icon><Fold v-if="!sidebarCollapsed" /><Expand v-else /></el-icon>
          <span class="sidebar-toggle-label">主机</span>
        </el-button>
        <el-select v-model="layout" aria-label="终端布局" size="small" class="layout-select">
          <el-option label="单窗口" value="single" />
          <el-option label="左右分屏" value="columns" />
          <el-option label="上下分屏" value="rows" />
          <el-option label="四宫格" value="grid" />
        </el-select>
        <div class="view-tools">
          <el-button size="small" :disabled="!activeSession" aria-label="搜索终端内容" @click="openSearch"><el-icon><Search /></el-icon></el-button>
          <el-button size="small" aria-label="缩小终端字体" :disabled="fontSize <= 10" @click="fontSize -= 2">A−</el-button>
          <span class="font-size-label">{{ fontSize }}</span>
          <el-button size="small" aria-label="放大终端字体" :disabled="fontSize >= 28" @click="fontSize += 2">A+</el-button>
          <el-button size="small" :class="{ 'is-active': commandBarOpen }" @click="commandBarOpen = !commandBarOpen">命令栏</el-button>
        </div>
      </div>
      <div v-if="restorableTabs.length" class="restore-workspace">
        上次打开了 {{ restorableTabs.length }} 个会话
        <el-button link type="primary" size="small" @click="restoreWorkspace">恢复会话</el-button>
        <el-button link size="small" @click="dismissRestore">忽略</el-button>
      </div>
      <div class="broadcast-toolbar" :class="{ 'is-broadcasting': broadcastEnabled }">
        <div class="broadcast-controls">
          <span id="terminal-broadcast-label">同步输入</span>
          <el-switch
            :model-value="broadcastEnabled"
            :disabled="!broadcastEnabled && connectedTabs.length < 2"
            aria-label="同步输入"
            inline-prompt
            active-text="开"
            inactive-text="关"
            @change="toggleBroadcast"
          />
          <el-popover trigger="click" placement="bottom-start" :width="320">
            <template #reference>
              <el-button size="small" :disabled="connectedTabs.length === 0" class="broadcast-target-button">
                目标会话：{{ broadcastTargetIds.length }} 个
                <el-icon><ArrowDown /></el-icon>
              </el-button>
            </template>
            <div class="broadcast-target-header">
              <strong>选择同步会话</strong>
              <el-button link type="primary" size="small" @click="selectAllBroadcastTargets">全选已连接</el-button>
            </div>
            <el-checkbox-group v-model="broadcastTargetIds" class="broadcast-target-list" @change="targetsConfigured = true">
              <el-checkbox
                v-for="session in terminalTabs.filter(item => item.host)"
                :key="session.id"
                :value="session.id"
                :disabled="!session.connected"
              >
                <span class="broadcast-target-label">{{ session.label }}</span>
                <span class="broadcast-target-detail">{{ session.host.ip }}:{{ session.host.port }}{{ session.connected ? '' : ' · 未连接' }}</span>
              </el-checkbox>
            </el-checkbox-group>
            <div class="broadcast-target-hint">新打开的会话需手动勾选加入同步。</div>
          </el-popover>
        </div>
        <span class="broadcast-status" role="status" aria-live="polite">
          <template v-if="broadcastEnabled">
            同步输入中 · {{ broadcastTargetIds.length }} 个会话
            <span v-if="!isBroadcastTarget(activeTab)"> · 当前标签未参与同步</span>
          </template>
          <template v-else>输入只发送到当前会话</template>
        </span>
      </div>
      <div class="tabs-container">
        <el-tabs
          v-model="activeTab"
          type="card"
          class="terminal-tabs"
          @tab-click="handleTabClick"
          @tab-remove="handleTabRemove"
          @tab-change="handleTabChange"
        >
          <el-tab-pane
            v-for="tab in terminalTabs"
            :key="tab.id"
            :id="`terminal-label-pane-${tab.id}`"
            :name="tab.id"
            :closable="terminalTabs.length > 1"
          >
            <template #label>
              <span class="tab-label" :class="{ 'is-broadcast-target': isBroadcastTarget(tab.id) }">
                <svg class="tab-icon" viewBox="0 0 24 24" fill="currentColor">
                  <path d="M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.11-.9-2-2-2H4c-1.11 0-2 .89-2 2v10c0 1.1.89 2 2 2H0v2h24v-2h-4zM4 6h16v10H4V6z"/>
                </svg>
                <span class="tab-name">{{ tab.label }}</span>
                <span v-if="isBroadcastTarget(tab.id)" class="broadcast-tab-badge">同步</span>
                <div v-if="tab.connected" class="status-dot online"></div>
                <div v-else-if="tab.connecting" class="status-dot connecting"></div>
                <div v-else class="status-dot offline"></div>
              </span>
            </template>

          </el-tab-pane>
        </el-tabs>
        <div v-if="searchOpen" class="terminal-search-bar">
          <span class="search-session-label">查找：{{ activeSession?.label }}</span>
          <el-input ref="searchInputRef" v-model="searchQuery" aria-label="查找终端输出" placeholder="搜索当前会话输出" size="small" clearable @input="findInTerminal(false, true)" @keydown.enter.prevent="findInTerminal($event.shiftKey)" @keydown.esc.stop="closeSearch" />
          <span role="status" class="search-result">{{ searchResult }}</span>
          <el-button size="small" aria-label="上一个匹配" @click="findInTerminal(true)">↑</el-button>
          <el-button size="small" aria-label="下一个匹配" @click="findInTerminal(false)">↓</el-button>
          <el-button size="small" aria-label="关闭终端搜索" @click="closeSearch">×</el-button>
        </div>
        <div class="terminal-workspace" :class="{ 'has-monitor-panel': monitorVisible }">
        <div class="terminal-panes" :class="`layout-${layout}`" :data-pane-count="visibleTabIds.length">
          <section v-for="tab in terminalTabs" :key="tab.id" v-show="visibleTabIds.includes(tab.id)"
            :id="`pane-${tab.id}`" :aria-labelledby="`tab-${tab.id}`"
            class="terminal-pane" :class="{ 'is-active': activeTab === tab.id, 'fill-last-row': layout === 'grid' && visibleTabIds.length === 3 && visibleTabIds[2] === tab.id }" :data-tab-id="tab.id"
            :style="{ order: visibleTabIds.indexOf(tab.id) }" role="tabpanel"
            @pointerdown.capture="activatePane(tab.id, $event)" @focusin="activatePane(tab.id, $event)">
              <div class="tab-content">
                <div v-if="tab.host" class="terminal-connected">
                  <div class="workspace-toolbar">
                    <div class="active-host-context">
                      <span class="active-host-name" :title="tab.label">{{ tab.label }}</span>
                      <span class="active-host-address">{{ tab.host.ip }}:{{ tab.host.port }}<template v-if="tab.connected && tab.siteGateway"> · 经 {{ tab.siteGateway }}</template></span>
                    </div>
                    <div class="workspace-actions">
                      <span class="connection-label" :class="{ 'is-ready': tab.connected }">{{ tab.connected ? '已连接' : tab.connecting ? (tab.hostKey ? '待确认指纹' : '连接中') : '已断开' }}</span>
                      <el-button v-if="!tab.connected && !tab.connecting" size="small" @click="connectTerminal(tab.id)">重新连接</el-button>
                      <el-button v-if="tab.connecting" size="small" @click="cancelConnection(tab.id)">取消连接</el-button>
                      <el-dropdown trigger="click" @command="handleSessionAction(tab.id, $event)">
                        <el-button size="small" aria-label="会话操作">更多<el-icon><ArrowDown /></el-icon></el-button>
                        <template #dropdown>
                          <el-dropdown-menu>
                            <el-dropdown-item command="rename">重命名会话</el-dropdown-item>
                            <el-dropdown-item command="export">导出当前缓冲区</el-dropdown-item>
                          </el-dropdown-menu>
                        </template>
                      </el-dropdown>
                      <el-button
                        size="small"
                        :class="{ 'is-active': monitorVisible && activeTab === tab.id }"
                        :aria-expanded="monitorVisible && activeTab === tab.id"
                        aria-controls="terminal-monitor-panel"
                        data-monitor-toggle
                        :disabled="tab.host.osType === 'windows'"
                        :title="tab.host.osType === 'windows' ? '主机监控暂支持 Linux SSH' : '查看主机实时监控'"
                        @click="toggleMonitor(tab.id)"
                      >
                        <el-icon aria-hidden="true"><Monitor /></el-icon>
                        监控
                      </el-button>
                      <el-tooltip
                        :content="getFilePermissionHint(Number(tab.host.id))"
                        :disabled="!isFilePermissionDenied(Number(tab.host.id))"
                        placement="bottom"
                      >
                        <span class="permission-button-wrapper">
                          <el-button
                            size="small"
                            :class="{ 'is-active': filePanelOpen[tab.id] }"
                            :disabled="isFilePermissionDenied(Number(tab.host.id))"
                            :loading="isFilePermissionChecking(Number(tab.host.id))"
                            @click="toggleFilePanel(tab.id)"
                          >
                            <el-icon><FolderOpened /></el-icon>
                            文件
                          </el-button>
                        </span>
                      </el-tooltip>
                      <el-tooltip
                        :content="getFilePermissionHint(Number(tab.host.id))"
                        :disabled="!isFilePermissionDenied(Number(tab.host.id))"
                        placement="bottom"
                      >
                        <span class="permission-button-wrapper">
                          <el-button
                            type="primary"
                            size="small"
                            :disabled="isFilePermissionDenied(Number(tab.host.id))"
                            :loading="isFilePermissionChecking(Number(tab.host.id))"
                            @click="openQuickUpload(tab.id)"
                          >
                            <el-icon><Upload /></el-icon>
                            快速上传
                          </el-button>
                        </span>
                      </el-tooltip>
                    </div>
                  </div>

                  <div v-if="tab.hostKey" class="host-key-prompt" role="alert">
                    <strong>{{ !tab.hostKey.previousFingerprint ? '首次连接此主机' : tab.hostKey.previousFingerprint === tab.hostKey.fingerprint ? '主机连接地址已变更' : '主机指纹已变更' }}</strong>
                    <span>请通过可信渠道核对 {{ tab.hostKey.address }} 的 SSH 指纹。</span>
                    <span v-if="tab.hostKey.previousAddress && tab.hostKey.previousAddress !== tab.hostKey.address">原连接地址：{{ tab.hostKey.previousAddress }}</span>
                    <code v-if="tab.hostKey.previousFingerprint">原指纹：{{ tab.hostKey.previousFingerprint }}</code>
                    <code>当前指纹：{{ tab.hostKey.fingerprint }}</code>
                    <div>
                      <el-button size="small" type="warning" @click="confirmHostKey(tab.id)">{{ tab.hostKey.previousFingerprint ? '已核对，信任新指纹' : '信任并连接' }}</el-button>
                      <el-button size="small" @click="cancelConnection(tab.id)">取消连接</el-button>
                    </div>
                  </div>
                  <div v-else-if="tab.error" class="connection-error" role="status">{{ tab.error }}</div>
                  <div class="workspace-surface" :class="{ 'has-file-panel': filePanelOpen[tab.id] }">
                    <div
                      class="terminal-body"
                      @dragenter.prevent="handleTerminalDragEnter(tab.id, $event)"
                      @dragover.prevent
                      @dragleave.prevent="handleTerminalDragLeave(tab.id)"
                      @drop.prevent="handleTerminalDrop(tab, $event)"
                    >
                      <div :ref="el => setTerminalRef(tab.id, el)" class="xterm-container"></div>
                      <div v-if="dragDepth[tab.id] > 0" class="terminal-drop-overlay">
                        <div class="terminal-drop-card">
                          <el-icon><UploadFilled /></el-icon>
                          <strong>松开以上传到 {{ tab.host.name }}</strong>
                          <span>下一步可确认目标目录与同名文件策略</span>
                        </div>
                      </div>
                    </div>

                    <aside v-show="filePanelOpen[tab.id]" class="file-panel-shell">
                      <HostFilePanel
                        :ref="instance => setFilePanelRef(tab.id, instance)"
                        :host-id="Number(tab.host.id)"
                        :host-name="tab.host.name"
                        :host-os-type="tab.host.osType"
                        :session-key="tab.id"
                        :terminal-path="directory.states[tab.id]?.path"
                        :directory-status="tab.connected && !tab.directoryTracking ? 'unsupported' : directory.states[tab.id]?.status"
                        :active="Boolean(filePanelOpen[tab.id])"
                        compact
                        @close="closeFilePanel(tab.id)"
                        @queue-change="tasks => handleTransferQueue(tab.id, tasks)"
                      />
                    </aside>
                  </div>
                </div>
                <div v-else class="terminal-empty">
                  <div class="empty-icon">
                    <svg viewBox="0 0 24 24" fill="currentColor">
                      <path d="M20 18c1.1 0 1.99-.9 1.99-2L22 6c0-1.11-.9-2-2-2H4c-1.11 0-2 .89-2 2v10c0 1.1.89 2 2 2H0v2h24v-2h-4zM4 6h16v10H4V6z"/>
                    </svg>
                  </div>
                  <div class="empty-text">双击主机打开 SSH 终端</div>
                  <div class="empty-hint">左侧仅显示 Linux 主机和 SSH 兼容模式的 Windows 主机</div>
                </div>
              </div>

          </section>
          <div v-if="layout !== 'single' && visibleTabIds.length === 0" class="terminal-empty">双击左侧主机打开终端</div>
        </div>
        <aside v-if="monitorVisible && activeSession" id="terminal-monitor-panel" aria-label="主机实时监控" class="monitor-panel-shell">
          <TerminalMonitorPanel
            :key="activeSession.id"
            :host-name="activeSession.label"
            :host-address="`${activeSession.host.ip}:${activeSession.host.port}`"
            :connected="activeSession.connected"
            :paused="monitor.paused.value"
            :pause-reason="monitor.pauseReason.value"
            :status="monitor.status.value"
            :message="monitor.message.value"
            :snapshot="monitor.snapshot.value"
            :history="monitor.history.value"
            @close="closeMonitor"
            @toggle-pause="monitor.togglePause"
          />
        </aside>
        </div>
      </div>
      <div v-if="commandBarOpen" class="command-bar">
        <div class="command-bar-controls">
          <span>发送到</span>
          <el-select v-model="commandScope" aria-label="命令发送范围" size="small">
            <el-option label="当前会话" value="current" />
            <el-option :label="`选中会话（${broadcastTargetIds.length}）`" value="selected" />
          </el-select>
          <span class="command-target-summary">{{ commandTargetLabel }}</span>
          <el-button type="primary" size="small" :disabled="!commandDraft.trim() || commandTargetIds.length === 0" @click="sendCommand">发送命令</el-button>
        </div>
        <el-input v-model="commandDraft" type="textarea" :rows="2" resize="none" aria-label="待发送命令" placeholder="输入完整命令，Enter 发送，Shift+Enter 换行" @keydown="handleCommandKeydown" />
      </div>
    </div>
    <el-dialog
      :model-value="pendingPaste !== null"
      title="确认多行粘贴"
      width="min(640px, calc(100vw - 32px))"
      align-center
      append-to-body
      destroy-on-close
      :close-on-click-modal="false"
      :before-close="cancelPaste"
      @opened="pasteCancelButton?.ref?.focus()"
    >
      <template v-if="pendingPaste">
        <p class="paste-target-heading">目标会话（{{ pendingPaste.targets.length }}）</p>
        <ul class="paste-target-list" aria-label="粘贴目标会话" tabindex="0">
          <li v-for="target in pendingPaste.targets" :key="target.id">
            <span>{{ target.label }}</span>
            <span class="paste-target-address">{{ target.address }}</span>
          </li>
        </ul>
        <el-input
          v-model="pasteDraft"
          class="paste-editor"
          type="textarea"
          :autosize="{ minRows: 5, maxRows: 12 }"
          resize="none"
          aria-label="待粘贴内容"
          placeholder="输入要粘贴的内容"
        />
        <p v-if="pasteDraft.includes('\n')" class="paste-hint">
          {{ pasteDraft.endsWith('\n') ? '内容末尾带换行。' : '' }}换行可能触发远端命令执行。
        </p>
      </template>
      <template #footer>
        <el-button ref="pasteCancelButton" @click="cancelPaste">取消</el-button>
        <el-button v-if="pendingPaste" type="primary" :disabled="!pasteDraft" @click="confirmPaste">
          粘贴到 {{ pendingPaste.targets.length }} 个会话
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, shallowRef, computed, watch, onMounted, nextTick, onBeforeUnmount } from 'vue'
import type { ComponentPublicInstance } from 'vue'
import {
  Collection,
  Search,
  Folder,
  FolderOpened,
  Upload,
  UploadFilled,
  ArrowDown,
  Fold,
  Monitor,
  Expand
} from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, type ButtonInstance } from 'element-plus'
import { onBeforeRouteLeave, useRoute } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { SearchAddon } from '@xterm/addon-search'
import '@xterm/xterm/css/xterm.css'
import { getHostList } from '@/api/host'
import { getGroupTree, type AssetGroupNode } from '@/api/assetGroup'
import { getUserHostPermissions } from '@/api/assetPermission'
import { createTerminalConnectionTicket, terminalWebSocketProtocols } from '@/api/terminal'
import { PERMISSION, hasPermission } from '@/utils/permission'
import HostFilePanel from './components/HostFilePanel.vue'
import { bindTerminalInput } from './terminalInput'
import { terminalBufferText, uniqueTerminalLabel, readSavedTerminalTabs, type SavedTerminalTab } from './terminalWorkspace'
import TerminalMonitorPanel from './components/TerminalMonitorPanel.vue'
import { useTerminalMonitor } from './useTerminalMonitor'
import { useTerminalDirectory } from './useTerminalDirectory'

interface HostFilePanelExpose {
  openUploadPicker: () => void
  prepareUpload: (files: File[] | FileList, targetPath?: string) => void
  refreshFiles: () => Promise<unknown>
  getCurrentPath: () => string
}

interface PendingTerminalPaste {
  sourceId: string
  activeTabId: string
  targets: { id: string; label: string; address: string; socket: WebSocket }[]
}

const userStore = useUserStore()
const route = useRoute()
const sidebarCollapsed = ref(window.innerWidth < 768)
const layout = ref<'single' | 'columns' | 'rows' | 'grid'>('single')
const splitTabIds = ref<string[]>([])
const fontSize = ref(16)
const commandBarOpen = ref(false)
const commandDraft = ref('')
const commandScope = ref<'current' | 'selected'>('current')
const targetsConfigured = ref(false)
const searchOpen = ref(false)
const searchQuery = ref('')
const searchResult = ref('')
const searchInputRef = ref<{ focus: () => void }>()
const searchAddons = new Map<string, SearchAddon>()
const sessionNumbers = new Map<string, number>()
const connectionAttempts = new Map<string, number>()
const connectionTimers = new Map<string, ReturnType<typeof setTimeout>>()
const transferCounts = ref<Record<string, number>>({})
const restorableTabs = ref<SavedTerminalTab[]>([])
const loadedWorkspaceKeys = new Set<string>()
let workspaceLoaded = false
const searchKeyword = ref('')
const activeTab = ref('1')
const terminalRefs = ref<Record<string, HTMLElement>>({})
const terminals = shallowRef<Record<string, Terminal>>({})
const fitAddons = shallowRef<Record<string, FitAddon>>({})
const wss = shallowRef<Record<string, WebSocket>>({})
const resizeCleanups = ref<Record<string, () => void>>({})
const inputBindings = new Map<string, ReturnType<typeof bindTerminalInput>>()
const lastTerminalSizes = new Map<string, { cols: number; rows: number }>()
const broadcastEnabled = ref(false)
const broadcastTargetIds = ref<string[]>([])
const pendingPaste = shallowRef<PendingTerminalPaste | null>(null)
const pasteDraft = ref('')
const pasteCancelButton = ref<ButtonInstance>()
const reportedInputFailures = new Set<string>()
let unmounted = false
let nextTabId = 1
const filePanelRefs = ref<Record<string, HostFilePanelExpose>>({})
const filePanelOpen = ref<Record<string, boolean>>({})
const dragDepth = ref<Record<string, number>>({})
const hostFilePermissions = ref<Map<number, number>>(new Map())
const filePermissionChecking = ref<Set<number>>(new Set())
const filePermissionRequests = new Map<number, Promise<boolean>>()

const setTerminalRef = (tabId: string, el: Element | ComponentPublicInstance | null) => {
  if (el instanceof HTMLElement) {
    terminalRefs.value[tabId] = el
    return
  }
  if (el === null) {
    delete terminalRefs.value[tabId]
  }
}

const setFilePanelRef = (tabId: string, instance: Element | ComponentPublicInstance | null) => {
  if (instance) {
    filePanelRefs.value[tabId] = instance as unknown as HostFilePanelExpose
    return
  }
  delete filePanelRefs.value[tabId]
}

// 终端标签页
interface TerminalTab {
  id: string
  label: string
  host: any
  connected: boolean
  connecting: boolean
  directoryTracking?: boolean
  siteGateway?: string
  error?: string
  hostKey?: { fingerprint: string; previousFingerprint?: string; address: string; previousAddress?: string }
}

const terminalTabs = ref<TerminalTab[]>([
  {
    id: '1',
    label: '新建终端',
    host: null,
    connected: false,
    connecting: false
  }
])

const activeSession = computed(() => terminalTabs.value.find(tab => tab.id === activeTab.value && tab.host))
const monitorPreferenceKey = 'opshub-terminal-monitor-open'
const readMonitorPreference = () => {
  try {
    const saved = localStorage.getItem(monitorPreferenceKey)
    return window.innerWidth >= 1180 && (saved === 'true' || (saved !== 'false' && window.innerWidth >= 1440))
  } catch { return window.innerWidth >= 1440 }
}
const monitorOpen = ref(readMonitorPreference())
const monitorVisible = computed(() => monitorOpen.value && Boolean(activeSession.value)
  && activeSession.value?.host.osType !== 'windows' && !filePanelOpen.value[activeTab.value])
const monitorTarget = computed(() => activeSession.value ? {
  id: activeSession.value.id, connected: activeSession.value.connected,
  supported: activeSession.value.host.osType !== 'windows',
} : undefined)
const monitor = useTerminalMonitor(monitorTarget, monitorVisible, (tabId, message) => {
  const ws = wss.value[tabId]
  if (ws?.readyState !== WebSocket.OPEN) return false
  try { ws.send(JSON.stringify(message)); return true } catch { return false }
})
const rememberMonitorPreference = () => {
  try { localStorage.setItem(monitorPreferenceKey, String(monitorOpen.value)) } catch { /* Storage is optional. */ }
}
const closeMonitor = () => {
  monitorOpen.value = false
  rememberMonitorPreference()
  void nextTick(() => document.querySelector<HTMLButtonElement>(`#pane-${activeTab.value} [data-monitor-toggle]`)?.focus())
}
const toggleMonitor = (tabId: string) => {
  const wasOpen = monitorVisible.value && activeTab.value === tabId
  activeTab.value = tabId
  if (wasOpen) closeMonitor()
  else {
    // Files may keep transferring while hidden; only one side panel is visible.
    Object.keys(filePanelOpen.value).forEach(id => { filePanelOpen.value[id] = false })
    monitorOpen.value = true
    rememberMonitorPreference()
  }
}
watch(layout, value => { if (value !== 'single') monitorOpen.value = false })
watch(monitorVisible, () => { visibleTabIds.value.forEach(scheduleTerminalFit) })
const connectedTabs = computed(() => terminalTabs.value.filter(tab => tab.host && tab.connected))
const visibleTabIds = computed(() => layout.value === 'single' ? [activeTab.value] : splitTabIds.value)
const directory = useTerminalDirectory(computed(() => terminalTabs.value.filter(tab => tab.host).map(tab => ({
  id: tab.id, connected: tab.connected,
  visible: Boolean(tab.directoryTracking) && Boolean(filePanelOpen.value[tab.id]) && visibleTabIds.value.includes(tab.id),
}))), (tabId, message) => {
  const ws = wss.value[tabId]
  if (ws?.readyState !== WebSocket.OPEN) return false
  try { ws.send(JSON.stringify(message)); return true } catch { return false }
})
watch([layout, activeTab, () => terminalTabs.value.map(tab => tab.id).join(',')], () => {
  if (layout.value !== 'single') {
    const ids = terminalTabs.value.filter(tab => tab.host).map(tab => tab.id)
    const limit = layout.value === 'grid' ? 4 : 2
    const selected = splitTabIds.value.filter(id => ids.includes(id)).slice(0, limit)
    if (ids.includes(activeTab.value) && !selected.includes(activeTab.value)) {
      if (selected.length >= limit) selected[selected.length - 1] = activeTab.value
      else selected.push(activeTab.value)
    }
    for (const id of ids) if (selected.length < limit && !selected.includes(id)) selected.push(id)
    splitTabIds.value = selected
  }
  visibleTabIds.value.forEach(scheduleTerminalFit)
})
const activatePane = (id: string, event?: Event) => {
  // The monitor button must observe its pre-click state before selecting a pane.
  if (event?.target instanceof Element && event.target.closest('[data-monitor-toggle]')) return
  if (activeTab.value !== id) activeTab.value = id
}
const isBroadcastTarget = (tabId: string) => broadcastEnabled.value && broadcastTargetIds.value.includes(tabId)
const selectAllBroadcastTargets = () => {
  targetsConfigured.value = true
  broadcastTargetIds.value = connectedTabs.value.map(tab => tab.id)
}
const toggleBroadcast = (enabled: string | number | boolean) => {
  if (enabled === true && !targetsConfigured.value) selectAllBroadcastTargets()
  if (enabled === true && !broadcastTargetIds.value.length) {
    ElMessage.info('请先选择同步目标会话')
    return
  }
  broadcastEnabled.value = enabled === true
}
const removeBroadcastTarget = (tabId: string) => {
  broadcastTargetIds.value = broadcastTargetIds.value.filter(id => id !== tabId)
}
watch(() => broadcastTargetIds.value.length, count => {
  if (count === 0) broadcastEnabled.value = false
})
const commandTargetIds = computed(() => (commandScope.value === 'selected'
  ? broadcastTargetIds.value : [activeTab.value]).filter(id => connectedTabs.value.some(tab => tab.id === id)))
const commandTargetLabel = computed(() => commandTargetIds.value.map(id => terminalTabs.value.find(tab => tab.id === id)?.label).join('、') || '请选择已连接的会话')
const sendCommand = () => {
  if (!commandDraft.value.trim() || !commandTargetIds.value.length) return
  const targets = [...new Set(commandTargetIds.value)]
  const text = commandDraft.value.replace(/\r\n/g, '\n').replace(/\n+$/, '')
  let sent = 0
  for (const id of targets) {
    // paste() uses each terminal's own bracketed-paste mode. Its onData goes
    // directly to this session and is never broadcast a second time.
    inputBindings.get(id)?.paste(text)
    if (!reportedInputFailures.has(id) && sendSessionInput(id, '\r')) sent++
  }
  if (sent === targets.length) commandDraft.value = ''
  ElMessage({ type: sent === targets.length ? 'success' : 'warning', message: `命令已发送到 ${sent}/${targets.length} 个会话${sent === targets.length ? '' : '，失败输入不会自动重发'}` })
}
const handleCommandKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing && event.keyCode !== 229) {
    event.preventDefault()
    sendCommand()
  }
}

const reportInputFailure = (tabId: string) => {
  removeBroadcastTarget(tabId)
  if (unmounted || reportedInputFailures.has(tabId)) return
  reportedInputFailures.add(tabId)
  const label = terminalTabs.value.find(tab => tab.id === tabId)?.label || '终端'
  ElMessage.warning(`${label} 输入发送失败，请检查连接；本次输入不会自动重发`)
}

const sendSessionInput = (tabId: string, data: string) => {
  const ws = wss.value[tabId]
  if (!terminalTabs.value.find(tab => tab.id === tabId)?.connected || ws?.readyState !== WebSocket.OPEN) {
    reportInputFailure(tabId)
    return false
  }
  try {
    ws.send(data)
    reportedInputFailures.delete(tabId)
    return true
  } catch {
    reportInputFailure(tabId)
    return false
  }
}

const inputTargets = (sourceId: string, userInput: boolean) => {
  if (userInput && activeTab.value === sourceId && isBroadcastTarget(sourceId)) {
    // Do not send commands to other machines from a disconnected source tab.
    if (wss.value[sourceId]?.readyState !== WebSocket.OPEN) return [sourceId]
    return [...new Set(broadcastTargetIds.value)]
  }
  return [sourceId]
}

const sendTerminalInput = (sourceId: string, data: string, userInput: boolean) => {
  if (!data || unmounted || !terminalTabs.value.find(tab => tab.id === sourceId)?.connected) return
  for (const targetId of inputTargets(sourceId, userInput)) sendSessionInput(targetId, data)
}

const pasteIntoSessions = (targetIds: string[], text: string) => {
  for (const targetId of targetIds) {
    if (wss.value[targetId]?.readyState !== WebSocket.OPEN) {
      reportInputFailure(targetId)
      continue
    }
    inputBindings.get(targetId)?.paste(text)
  }
}

const pasteTerminalInput = (sourceId: string, text: string) => {
  if (!text || unmounted || pendingPaste.value) return
  const targetIds = inputTargets(sourceId, true)
  if (!/[\r\n]/.test(text)) {
    pasteIntoSessions(targetIds, text)
    return
  }

  const targets: PendingTerminalPaste['targets'] = []
  for (const id of targetIds) {
    const session = connectedTabs.value.find(tab => tab.id === id)
    const socket = wss.value[id]
    if (!session || socket?.readyState !== WebSocket.OPEN || !inputBindings.has(id)) {
      reportInputFailure(id)
      return
    }
    targets.push({ id, label: session.label, address: `${session.host.ip}:${session.host.port}`, socket })
  }
  pasteDraft.value = text.replace(/\r\n?/g, '\n')
  pendingPaste.value = { sourceId, activeTabId: activeTab.value, targets }
}

const pasteTargetsMatch = (paste: PendingTerminalPaste) => {
  if (activeTab.value !== paste.activeTabId || unmounted) return false
  const targetIds = inputTargets(paste.sourceId, true)
  return targetIds.length === paste.targets.length && paste.targets.every(({ id, socket }) =>
    targetIds.includes(id) && wss.value[id] === socket && socket.readyState === WebSocket.OPEN &&
    connectedTabs.value.some(tab => tab.id === id) && inputBindings.has(id))
}

const cancelPaste = () => {
  pendingPaste.value = null
  pasteDraft.value = ''
}
const cancelPasteForChangedTargets = () => {
  cancelPaste()
  ElMessage.warning('粘贴目标会话已变化，请重新粘贴')
}
const confirmPaste = () => {
  const paste = pendingPaste.value
  const text = pasteDraft.value
  if (!paste || !text) return
  if (!pasteTargetsMatch(paste)) {
    cancelPasteForChangedTargets()
    return
  }
  cancelPaste()
  pasteIntoSessions(paste.targets.map(target => target.id), text)
}
watch(() => pendingPaste.value && pasteTargetsMatch(pendingPaste.value), matches => {
  if (matches === false && pendingPaste.value) cancelPasteForChangedTargets()
})

// 树形配置
const treeProps = {
  children: 'children',
  label: 'label',
  value: 'id'
}

// 加载分组树
const groupTree = ref<AssetGroupNode[]>([])
const allHosts = ref<any[]>([])

const isSSHCapableHost = (host: any) => {
  return host?.sshAccessEnabled ?? (host?.osType !== 'windows' || host?.managementMode === 'ssh')
}

const sshCapableHosts = computed(() => allHosts.value.filter(isSSHCapableHost))

const loadGroupTree = async () => {
  try {
    const data = await getGroupTree()
    groupTree.value = data || []
  } catch (error) {
  }
}

const loadAllHosts = async () => {
  try {
    const res = await getHostList({ page: 1, pageSize: 10000 })
    allHosts.value = res.list || []
  } catch (error) {
    allHosts.value = []
  }
}

// 构建带主机的树形数据
const treeData = computed(() => {
  const hostsByGroup = new Map<number, any[]>()
  for (const host of sshCapableHosts.value) {
    const groupId = host.groupId || 0
    const node = { ...host, key: `host-${host.id}`, type: 'host', label: host.name }
    const members = hostsByGroup.get(groupId)
    if (members) members.push(node)
    else hostsByGroup.set(groupId, [node])
  }

  const buildGroups = (groups: AssetGroupNode[]): any[] => {
    return groups.map(group => {
      const members = hostsByGroup.get(group.id) || []
      hostsByGroup.delete(group.id)
      const subgroups = buildGroups(group.children || [])
      return {
        key: `group-${group.id}`,
        type: 'group',
        label: group.name,
        hostCount: members.length + subgroups.reduce((count, child) => count + child.hostCount, 0),
        children: [...subgroups, ...members]
      }
    })
  }

  const groups = buildGroups(groupTree.value)
  const ungrouped = [...hostsByGroup.values()].flat()
  return [{
    key: 'all',
    type: 'group',
    label: '全部主机',
    hostCount: sshCapableHosts.value.length,
    children: [{
      key: 'ungrouped',
      type: 'group',
      label: '未分组',
      hostCount: ungrouped.length,
      children: ungrouped
    }, ...groups]
  }]
})

// 过滤后的树形数据
const filteredTreeData = computed(() => {
  if (!searchKeyword.value) {
    return treeData.value
  }

  const keyword = searchKeyword.value.toLowerCase()
  const filterTree = (nodes: any[]): any[] => {
    const result: any[] = []
    for (const node of nodes) {
      const matchName = node.label?.toLowerCase().includes(keyword)
      const matchIp = node.ip?.toLowerCase().includes(keyword)

      let filteredChildren: any[] = []
      if (node.children && node.children.length > 0) {
        filteredChildren = filterTree(node.children)
      }

      if ((matchName || matchIp) || filteredChildren.length > 0) {
        result.push({
          ...node,
          children: filteredChildren.length > 0 ? filteredChildren : node.children
        })
      }
    }
    return result
  }

  return filterTree(treeData.value)
})

// 获取状态样式类
const getStatusClass = (status: number) => {
  if (status === 1) return 'online'
  if (status === 0) return 'offline'
  return 'unknown'
}

// 双击节点
const handleNodeDblClick = (data: any, event: Event) => {
  event.preventDefault()
  event.stopPropagation()

  if (data.type === 'host' || (data.ip && data.port)) {
    openTerminal(data)
  }
}

// 打开新的终端标签页
const openTerminal = async (host: any) => {
  if (unmounted) return
  if (!isSSHCapableHost(host)) {
    ElMessage.warning('该主机不支持 SSH 终端，请使用远程桌面或切换为 SSH 兼容模式')
    return
  }

  const tabId = String(++nextTabId)

  const label = uniqueTerminalLabel(host.name || host.ip, terminalTabs.value.map(tab => tab.label), sessionNumbers)

  const newTab: TerminalTab = {
    id: tabId,
    label: label,
    host: host,
    connected: false,
    connecting: true
  }


  // 直接添加新标签页，每次双击都打开新标签
  terminalTabs.value.push(newTab)
  filePanelOpen.value[tabId] = false
  dragDepth.value[tabId] = 0

  // 切换到新标签页
  activeTab.value = tabId


  await nextTick()
  await initTerminal(tabId)
  if (activeTab.value === tabId) terminals.value[tabId]?.focus()
  return tabId
}

const fitTerminal = (tabId: string) => {
  const el = terminalRefs.value[tabId]
  const fitAddon = fitAddons.value[tabId]
  const term = terminals.value[tabId]
  if (!fitAddon || !term || !el?.clientWidth || !el.clientHeight || unmounted) return

  try {
    fitAddon.fit()
    const ws = wss.value[tabId]
    if (ws?.readyState === WebSocket.OPEN && terminalTabs.value.find(tab => tab.id === tabId)?.connected) {
      const previous = lastTerminalSizes.get(tabId)
      if (previous?.cols === term.cols && previous?.rows === term.rows) return
      ws.send(JSON.stringify({
        type: 'resize',
        cols: term.cols,
        rows: term.rows
      }))
      lastTerminalSizes.set(tabId, { cols: term.cols, rows: term.rows })
    }
  } catch {
    // The terminal may still be hidden while Element Plus switches panes.
  }
}

const scheduleTerminalFit = (tabId: string) => {
  void nextTick(() => {
    window.requestAnimationFrame(() => fitTerminal(tabId))
    window.setTimeout(() => fitTerminal(tabId), 220)
  })
}

const isFilePermissionDenied = (hostId: number) => {
  return hostFilePermissions.value.has(hostId)
    && !hasPermission(hostFilePermissions.value.get(hostId) || 0, PERMISSION.FILE)
}

const isFilePermissionChecking = (hostId: number) => filePermissionChecking.value.has(hostId)

const getFilePermissionHint = (hostId: number) => {
  return isFilePermissionDenied(hostId) ? '当前账号没有这台主机的文件管理权限' : ''
}

const ensureHostFilePermission = async (hostId: number) => {
  if (!Number.isInteger(hostId) || hostId <= 0) {
    ElMessage.error('主机信息无效，无法校验文件管理权限')
    return false
  }

  if (hostFilePermissions.value.has(hostId)) {
    const allowed = hasPermission(hostFilePermissions.value.get(hostId) || 0, PERMISSION.FILE)
    if (!allowed) ElMessage.warning('当前账号没有这台主机的文件管理权限')
    return allowed
  }

  const existingRequest = filePermissionRequests.get(hostId)
  if (existingRequest) return existingRequest

  filePermissionChecking.value.add(hostId)
  const request = (async () => {
    try {
      const response = await getUserHostPermissions(hostId)
      const permissions = Number(response?.permissions)
      if (!Number.isInteger(permissions) || permissions < 0) {
        throw new Error('权限响应无效')
      }

      hostFilePermissions.value.set(hostId, permissions)
      const allowed = hasPermission(permissions, PERMISSION.FILE)
      if (!allowed) ElMessage.warning('当前账号没有这台主机的文件管理权限')
      return allowed
    } catch (error: any) {
      // 校验异常保持“未知”状态，绝不按有权限放行；用户下次操作可重新校验。
      ElMessage.error(`文件管理权限校验失败：${error?.message || '请稍后重试'}`)
      return false
    } finally {
      filePermissionChecking.value.delete(hostId)
      filePermissionRequests.delete(hostId)
    }
  })()

  filePermissionRequests.set(hostId, request)
  return request
}

const toggleFilePanel = async (tabId: string) => {
  if (filePanelOpen.value[tabId]) {
    closeFilePanel(tabId)
    return
  }

  const tab = terminalTabs.value.find(item => item.id === tabId)
  if (!tab?.host || !await ensureHostFilePermission(Number(tab.host.id))) return
  monitorOpen.value = false
  filePanelOpen.value[tabId] = true
  scheduleTerminalFit(tabId)
}

const closeFilePanel = (tabId: string) => {
  filePanelOpen.value[tabId] = false
  scheduleTerminalFit(tabId)
}

const openQuickUpload = async (tabId: string) => {
  const tab = terminalTabs.value.find(item => item.id === tabId)
  if (!tab?.host || !await ensureHostFilePermission(Number(tab.host.id))) return
  monitorOpen.value = false
  filePanelOpen.value[tabId] = true
  await nextTick()
  filePanelRefs.value[tabId]?.openUploadPicker()
  scheduleTerminalFit(tabId)
}

const isFileDrag = (event: DragEvent) => Array.from(event.dataTransfer?.types || []).includes('Files')

const handleTerminalDragEnter = (tabId: string, event: DragEvent) => {
  if (!isFileDrag(event)) return
  dragDepth.value[tabId] = (dragDepth.value[tabId] || 0) + 1
}

const handleTerminalDragLeave = (tabId: string) => {
  dragDepth.value[tabId] = Math.max(0, (dragDepth.value[tabId] || 0) - 1)
}

const handleTerminalDrop = async (tab: TerminalTab, event: DragEvent) => {
  dragDepth.value[tab.id] = 0
  const files = Array.from(event.dataTransfer?.files || [])
  if (!files.length) return
  if (!tab.host || !await ensureHostFilePermission(Number(tab.host.id))) return

  monitorOpen.value = false
  filePanelOpen.value[tab.id] = true
  await nextTick()
  filePanelRefs.value[tab.id]?.prepareUpload(files)
  scheduleTerminalFit(tab.id)
}

const handleTabChange = (tabId: string | number) => {
  scheduleTerminalFit(String(tabId))
  if (searchOpen.value) void nextTick(() => findInTerminal(false, true))
}
const handleTabClick = (tab: { paneName?: string | number }, event: Event) => {
  // Arrow navigation must retain focus in the tab strip.
  if (event instanceof MouseEvent && event.detail > 0) {
    void nextTick(() => terminals.value[String(tab.paneName)]?.focus())
  }
}

const clearConnectionTimer = (tabId: string) => {
  clearTimeout(connectionTimers.get(tabId))
  connectionTimers.delete(tabId)
}
const cancelConnection = (tabId: string) => {
  monitor.resetSession(tabId)
  connectionAttempts.set(tabId, (connectionAttempts.get(tabId) || 0) + 1)
  clearConnectionTimer(tabId)
  removeBroadcastTarget(tabId)
  wss.value[tabId]?.close()
  delete wss.value[tabId]
  const tab = terminalTabs.value.find(item => item.id === tabId)
  if (tab) {
    tab.connecting = false
    tab.connected = false
    tab.hostKey = undefined
    tab.error = '连接已取消，可重新连接'
  }
  if (terminals.value[tabId]) terminals.value[tabId].options.disableStdin = true
}
const confirmHostKey = (tabId: string) => {
  const tab = terminalTabs.value.find(item => item.id === tabId)
  if (!tab?.hostKey || wss.value[tabId]?.readyState !== WebSocket.OPEN) return
  try {
    wss.value[tabId].send(JSON.stringify({ type: 'host_key_response', fingerprint: tab.hostKey.fingerprint, accept: true }))
    tab.hostKey = undefined
  } catch { cancelConnection(tabId) }
}

const connectTerminal = async (tabId: string) => {
  const tab = terminalTabs.value.find(item => item.id === tabId)
  const term = terminals.value[tabId]
  if (!tab?.host || !term || unmounted || tab.connected) return
  cancelConnection(tabId)
  const attempt = connectionAttempts.get(tabId)!
  const isAlive = () => !unmounted && connectionAttempts.get(tabId) === attempt && terminalTabs.value.includes(tab)
  tab.connecting = true
  tab.directoryTracking = false
  tab.error = ''
  term.options.disableStdin = true
  // Leave alternate screen and reset input modes from the old shell, retaining
  // the normal buffer so a reconnect does not discard the session's history.
  term.write('\x1b[?1049l\x1b[?1l\x1b[?2004l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1004l\x1b[0m\r\n')
  term.writeln('\x1b[90m正在建立 SSH 连接…\x1b[0m')
  lastTerminalSizes.delete(tabId)
  const fail = (message: string) => {
    if (!isAlive()) return
    clearConnectionTimer(tabId)
    tab.error = message
    tab.hostKey = undefined
    tab.connected = false
    tab.connecting = false
    term.options.disableStdin = true
    removeBroadcastTarget(tabId)
  }
  const armTimeout = (delay: number) => {
    clearConnectionTimer(tabId)
    connectionTimers.set(tabId, setTimeout(() => {
      fail('连接超时，请检查网络或主机状态后重新连接')
      wss.value[tabId]?.close()
      connectionAttempts.set(tabId, attempt + 1)
    }, delay))
  }
  armTimeout(45000)
  try {
    const ticket = await createTerminalConnectionTicket(Number(tab.host.id))
    if (!isAlive() || !tab.connecting) return
    if (!ticket?.ticket || !ticket?.path || !ticket?.subprotocol) throw new Error('服务端未返回有效的终端连接凭据')
    const ticketUrl = new URL(ticket.path, window.location.origin)
    if (ticketUrl.origin !== window.location.origin) throw new Error('服务端返回了非同源终端地址')
    ticketUrl.protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    ticketUrl.searchParams.set('cols', String(term.cols))
    ticketUrl.searchParams.set('rows', String(term.rows))
    ticketUrl.searchParams.set('events', '1')
    ticketUrl.searchParams.set('directory', '1')
    const ws = new WebSocket(ticketUrl.toString(), terminalWebSocketProtocols(ticket))
    ws.binaryType = 'arraybuffer'
    wss.value[tabId] = ws
    ws.onopen = () => { if (!isAlive()) ws.close() }
    ws.onmessage = event => {
      if (!isAlive()) return
      // SSH output is binary. Only server-generated text frames carry status;
      // remote output that looks like JSON can never mark a session ready.
      if (typeof event.data === 'string') {
        let message: any
        try { message = JSON.parse(event.data) } catch { return }
        if (message?.type === 'directory') { directory.receive(tabId, message); return }
        if (message?.type === 'monitor') { monitor.receive(tabId, message); return }
        if (message?.type !== 'status') return
        if (message.status === 'host_key' && typeof message.fingerprint === 'string') {
          tab.hostKey = {
            fingerprint: message.fingerprint, previousFingerprint: message.previousFingerprint,
            address: message.address || `${tab.host.ip}:${tab.host.port}`, previousAddress: message.previousAddress,
          }
          armTimeout(95000)
        } else if (message.status === 'ready' && tab.connecting) {
          clearConnectionTimer(tabId)
          tab.directoryTracking = message.directoryTracking === true
          tab.connected = true
          tab.connecting = false
          tab.siteGateway = typeof message.siteGateway === 'string' ? message.siteGateway : undefined
          tab.hostKey = undefined
          tab.error = ''
          term.options.disableStdin = false
          reportedInputFailures.delete(tabId)
          term.writeln('\x1b[32m✓ SSH 连接成功\x1b[0m')
          scheduleTerminalFit(tabId)
        } else if (message.status === 'error') {
          fail(typeof message.message === 'string' ? message.message : 'SSH 连接失败')
          ws.close()
        }
      } else if (event.data instanceof ArrayBuffer && tab.connected) {
        term.write(new Uint8Array(event.data))
      }
    }
    ws.onerror = () => fail('连接中断，请检查网络、登录状态或主机权限后重新连接')
    ws.onclose = () => {
      if (!isAlive()) return
      const wasBroadcastTarget = isBroadcastTarget(tabId)
      fail(tab.error || '连接已关闭，可在此标签重新连接')
      if (wasBroadcastTarget) ElMessage.warning(`${tab.label} 已断开，已移出同步会话`)
      term.writeln('\r\n\x1b[33m连接已关闭\x1b[0m')
    }
  } catch (error: any) {
    fail(error?.message || '无法建立连接，请检查登录状态、主机权限或服务端配置')
  }
}

const initTerminal = async (tabId: string) => {
  await nextTick()
  const el = terminalRefs.value[tabId]
  if (!el || unmounted || terminals.value[tabId]) return
  // xterm can initialize hidden with its default geometry. ResizeObserver fits
  // it when shown; rapidly opening background tabs must never abandon setup.
  const term = new Terminal({
    cursorBlink: true,
    allowProposedApi: true,
    disableStdin: true,
    scrollback: 10000,
    fontSize: fontSize.value,
    fontFamily: 'Menlo, Monaco, "Courier New", monospace',
    theme: {
      background: '#1e1e1e',
      foreground: '#d4d4d4',
      cursor: '#d4d4d4',
      black: '#1e1e1e',
      red: '#f14c4c',
      green: '#23d18b',
      yellow: '#e5e510',
      blue: '#409eff',
      magenta: '#d16969',
      cyan: '#4ec9b0',
      white: '#d4d4d4',
      brightBlack: '#808080',
      brightRed: '#f14c4c',
      brightGreen: '#23d18b',
      brightYellow: '#dcdb77',
      brightBlue: '#409eff',
      brightMagenta: '#d16969',
      brightCyan: '#4ec9b0',
      brightWhite: '#ffffff',
    }
  })
  const fitAddon = new FitAddon()
  const searchAddon = new SearchAddon()
  term.loadAddon(fitAddon)
  term.loadAddon(searchAddon)
  term.open(el)
  terminals.value[tabId] = term
  fitAddons.value[tabId] = fitAddon
  searchAddons.set(tabId, searchAddon)
  searchAddon.onDidChangeResults(result => {
    if (activeTab.value === tabId) searchResult.value = result.resultCount
      ? result.resultIndex < 0 ? '匹配较多，请缩小范围' : `${result.resultIndex + 1} / ${result.resultCount}` : '无匹配'
  })
  inputBindings.set(tabId, bindTerminalInput(term, el,
    (data, userInput) => sendTerminalInput(tabId, data, userInput),
    text => pasteTerminalInput(tabId, text)))
  let resizeFrame = 0
  const observer = new ResizeObserver(() => {
    cancelAnimationFrame(resizeFrame)
    resizeFrame = requestAnimationFrame(() => fitTerminal(tabId))
  })
  observer.observe(el)
  resizeCleanups.value[tabId] = () => { observer.disconnect(); cancelAnimationFrame(resizeFrame) }
  fitTerminal(tabId)
  void connectTerminal(tabId)
}

// 关闭指定标签
const closeTerminal = (tabId: string) => {
  const tab = terminalTabs.value.find(t => t.id === tabId)
  if (!tab) return
  cancelConnection(tabId)
  connectionAttempts.delete(tabId)
  searchAddons.delete(tabId)
  delete transferCounts.value[tabId]
  removeBroadcastTarget(tabId)
  inputBindings.get(tabId)?.dispose()
  inputBindings.delete(tabId)
  reportedInputFailures.delete(tabId)
  lastTerminalSizes.delete(tabId)

  // 清理resize监听器
  if (resizeCleanups.value[tabId]) {
    resizeCleanups.value[tabId]()
    delete resizeCleanups.value[tabId]
  }

  // 关闭WebSocket
  if (wss.value[tabId]) {
    wss.value[tabId].close()
    delete wss.value[tabId]
  }

  // 销毁终端
  if (terminals.value[tabId]) {
    terminals.value[tabId]?.dispose()
    delete terminals.value[tabId]
  }
  delete fitAddons.value[tabId]

  delete filePanelRefs.value[tabId]
  delete filePanelOpen.value[tabId]
  delete dragDepth.value[tabId]

  // 删除标签
  const index = terminalTabs.value.findIndex(t => t.id === tabId)
  if (index > -1) {
    terminalTabs.value.splice(index, 1)
  }

  // 如果没有标签了，添加一个默认的空标签
  if (terminalTabs.value.length === 0) {
    terminalTabs.value.push({
      id: String(++nextTabId),
      label: '新建终端',
      host: null,
      connected: false,
      connecting: false
    })
  }

  if (activeTab.value === tabId) {
    activeTab.value = terminalTabs.value[Math.max(0, index - 1)]?.id || terminalTabs.value[0]?.id || ''
    scheduleTerminalFit(activeTab.value)
  }
}

const findInTerminal = (previous = false, incremental = false) => {
  const addon = searchAddons.get(activeTab.value)
  if (!addon || !searchQuery.value) {
    addon?.clearDecorations()
    searchResult.value = ''
    return
  }
  const options = { incremental, decorations: {
    matchBackground: '#695022', matchOverviewRuler: '#c79641',
    activeMatchBackground: '#94661d', activeMatchColorOverviewRuler: '#f2c879',
  } }
  const found = previous ? addon.findPrevious(searchQuery.value, options) : addon.findNext(searchQuery.value, options)
  if (!found) searchResult.value = '无匹配'
}
const openSearch = () => {
  if (!activeSession.value) return
  searchOpen.value = true
  void nextTick(() => { searchInputRef.value?.focus(); findInTerminal(false, true) })
}
const closeSearch = () => {
  searchOpen.value = false
  searchAddons.forEach(addon => addon.clearDecorations())
  terminals.value[activeTab.value]?.focus()
}
const handleWorkspaceShortcut = (event: KeyboardEvent) => {
  if (pendingPaste.value) {
    event.preventDefault()
    event.stopPropagation()
    return
  }
  if (event.key === 'Enter' && (event.target as HTMLElement)?.closest('[role="tab"]')) {
    event.preventDefault()
    event.stopPropagation()
    terminals.value[activeTab.value]?.focus()
    return
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f' && activeSession.value) {
    event.preventDefault()
    event.stopPropagation()
    openSearch()
  }
}
watch(fontSize, size => {
  Object.values(terminals.value).forEach(term => { term.options.fontSize = size })
  visibleTabIds.value.forEach(scheduleTerminalFit)
})

const handleSessionAction = async (tabId: string, action: string) => {
  const tab = terminalTabs.value.find(item => item.id === tabId)
  const term = terminals.value[tabId]
  if (!tab || !term) return
  if (action === 'rename') {
    try {
      const { value } = await ElMessageBox.prompt('为这个会话设置名称', '重命名会话', {
        inputValue: tab.label, confirmButtonText: '保存', cancelButtonText: '取消',
        inputValidator: value => {
          const name = value?.trim()
          if (!name || name.length > 80) return '请输入 1–80 个字符'
          if (terminalTabs.value.some(item => item.id !== tabId && item.label === name)) return '此会话名称已存在'
          return true
        },
      })
      if (!unmounted) tab.label = value.trim()
    } catch { /* cancelled */ }
  } else if (action === 'export') {
    const url = URL.createObjectURL(new Blob([terminalBufferText(term.buffer.active)], { type: 'text/plain;charset=utf-8' }))
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `${tab.label.replace(/[\\/:*?"<>|\x00-\x1f]/g, '_')}-${new Date().toISOString().replace(/[:.]/g, '-')}.txt`
    anchor.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
}
const handleTransferQueue = (id: string, tasks: { status: string }[]) => {
  transferCounts.value[id] = tasks.filter(task => ['pending', 'uploading', 'processing'].includes(task.status)).length
}
const needsLeaveWarning = computed(() => terminalTabs.value.some(tab => tab.connected || tab.connecting)
  || Object.values(transferCounts.value).some(count => count > 0))
const handleBeforeUnload = (event: BeforeUnloadEvent) => {
  if (!needsLeaveWarning.value) return
  event.preventDefault()
  event.returnValue = ''
}
onBeforeRouteLeave(async () => {
  if (!userStore.isLogin) return true
  if (!needsLeaveWarning.value) return true
  try {
    await ElMessageBox.confirm('离开将关闭当前 SSH 连接，并中断进行中的文件传输。下次可从保存的主机列表重新连接。', '离开 Web 终端？', {
      type: 'warning', confirmButtonText: '离开并关闭连接', cancelButtonText: '留在终端',
    })
    return true
  } catch { return false }
})
const handleTabRemove = async (tabId: string) => {
  if (transferCounts.value[tabId] > 0) {
    try {
      await ElMessageBox.confirm('此会话有文件正在传输，关闭会中断传输。', '关闭会话？', {
        type: 'warning', confirmButtonText: '关闭会话', cancelButtonText: '取消',
      })
    } catch { return }
  }
  closeTerminal(tabId)
}

const workspaceStorageKey = () => {
  const user = userStore.userInfo
  return user?.id || user?.username ? `opshub-terminal-tabs:${user.id || user.username}` : ''
}
const saveWorkspace = () => {
  const key = workspaceStorageKey()
  if (!workspaceLoaded || !key || restorableTabs.value.length) return
  try {
    // Store only host references and labels in this browser tab, never tokens,
    // command drafts, scrollback or the broadcast selection.
    sessionStorage.setItem(key, JSON.stringify(terminalTabs.value.filter(tab => tab.host)
      .map(tab => ({ hostId: Number(tab.host.id), label: tab.label }))))
  } catch { /* Browser storage may be disabled. */ }
}
const loadSavedWorkspace = () => {
  const key = workspaceStorageKey()
  if (!workspaceLoaded || !key || loadedWorkspaceKeys.has(key) || unmounted) return
  loadedWorkspaceKeys.add(key)
  try {
    if (terminalTabs.value.some(tab => tab.host) || sessionStorage.getItem('dblClickHosts')) {
      saveWorkspace()
      return
    }
    restorableTabs.value = readSavedTerminalTabs(sessionStorage.getItem(key))
      .filter(item => allHosts.value.some(host => Number(host.id) === item.hostId && isSSHCapableHost(host)))
  } catch { /* Storage is optional. */ }
}
// Layout loads the profile independently of the host list. Read/save metadata
// once identity is available, regardless of which HTTP request finishes first.
watch(() => userStore.userInfo?.id || userStore.userInfo?.username, () => {
  loadSavedWorkspace()
  saveWorkspace()
})
watch(() => terminalTabs.value.map(tab => `${tab.id}:${tab.label}`).join('|'), saveWorkspace)
const dismissRestore = () => { restorableTabs.value = []; saveWorkspace() }
const restoreWorkspace = async () => {
  const saved = [...restorableTabs.value]
  restorableTabs.value = []
  for (const item of saved) {
    const host = allHosts.value.find(host => Number(host.id) === item.hostId)
    if (!host || unmounted) continue
    const id = await openTerminal(host)
    const tab = terminalTabs.value.find(tab => tab.id === id)
    if (tab && !terminalTabs.value.some(other => other.id !== id && other.label === item.label)) tab.label = item.label
  }
  saveWorkspace()
}

// 初始化
onMounted(async () => {
  window.addEventListener('beforeunload', handleBeforeUnload)
  await Promise.allSettled([loadGroupTree(), loadAllHosts()])
  if (unmounted) return
  workspaceLoaded = true
  loadSavedWorkspace()

  // 检查是否有从 Hosts 页面双击传来的主机列表
  const dblClickHosts = sessionStorage.getItem('dblClickHosts')
  if (dblClickHosts) {
    try {
      const hosts = JSON.parse(dblClickHosts)
      if (Array.isArray(hosts) && hosts.length > 0) {
        // 清空 sessionStorage
        sessionStorage.removeItem('dblClickHosts')
        restorableTabs.value = []

        // 为每个主机打开一个终端标签
        for (const host of hosts) {
          if (!isSSHCapableHost(host)) {
            ElMessage.warning(`${host.name || host.ip || '该主机'} 不支持 SSH 终端，已跳过`)
            continue
          }
          // 等待一下，避免同时打开多个连接
          if (unmounted) return
          await openTerminal(host)
        }
      }
    } catch (e) {
    }
  }

  // 检查是否从全链路智能研判工作台跳转并附带只读诊断命令草稿（仅预填到命令栏，绝不自动回车执行）
  let pendingHostId = Number(route.query.hostId || 0)
  let pendingPrefillCmd = typeof route.query.prefillCmd === 'string' ? route.query.prefillCmd.trim() : ''
  const rawPendingAIOps = localStorage.getItem('aiops_pending_ssh_target')
  if (rawPendingAIOps) {
    localStorage.removeItem('aiops_pending_ssh_target')
    try {
      const parsed = JSON.parse(rawPendingAIOps)
      if (parsed && typeof parsed === 'object' && (!parsed.createdAt || Date.now() - Number(parsed.createdAt) < 120000)) {
        if (!pendingHostId && Number(parsed.hostId) > 0) {
          pendingHostId = Number(parsed.hostId)
        }
        if (!pendingPrefillCmd && typeof parsed.prefillCommand === 'string') {
          pendingPrefillCmd = parsed.prefillCommand.trim()
        }
      }
    } catch {
      /* ignore malformed localStorage payload */
    }
  }
  if (pendingHostId > 0) {
    const targetHost = allHosts.value.find(h => Number(h.id) === pendingHostId)
    if (targetHost && isSSHCapableHost(targetHost)) {
      restorableTabs.value = []
      await openTerminal(targetHost)
      if (pendingPrefillCmd) {
        commandBarOpen.value = true
        commandDraft.value = pendingPrefillCmd
        ElMessage.info('已将只读排查命令预填至下方命令栏，请人工确认后点击「发送命令」执行')
      }
    } else if (targetHost) {
      ElMessage.warning(`${targetHost.name || targetHost.ip || '目标主机'} 当前不支持 SSH 终端`)
    }
  }
})

// 组件销毁时关闭所有连接
onBeforeUnmount(() => {
  saveWorkspace()
  unmounted = true
  cancelPaste()
  window.removeEventListener('beforeunload', handleBeforeUnload)
  connectionTimers.forEach(timer => clearTimeout(timer))
  connectionTimers.clear()
  connectionAttempts.clear()
  searchAddons.clear()
  broadcastEnabled.value = false
  broadcastTargetIds.value = []
  inputBindings.forEach(binding => binding.dispose())
  inputBindings.clear()
  // 清理所有resize监听器
  Object.keys(resizeCleanups.value).forEach(tabId => {
    if (resizeCleanups.value[tabId]) {
      resizeCleanups.value[tabId]()
    }
  })
  resizeCleanups.value = {}

  // 关闭所有WebSocket
  Object.keys(wss.value).forEach(tabId => {
    if (wss.value[tabId]) {
      wss.value[tabId].close()
    }
  })

  // 销毁所有终端
  Object.values(terminals.value).forEach(term => {
    term?.dispose()
  })
})
</script>

<style scoped>
.terminal-page {
  position: relative;
  display: flex;
  flex: 1;
  height: 100%;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: #1e1e1e;
}

/* 左侧边栏 */
.terminal-sidebar {
  width: 280px;
  min-width: 280px;
  background: #252526;
  border-right: 1px solid #3c3c3c;
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.sidebar-header {
  padding: 16px;
  border-bottom: 1px solid #3c3c3c;
}

.sidebar-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #cccccc;
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 12px;
}

.sidebar-title .el-icon {
  font-size: 18px;
  color: #4ec9b0;
}

.host-count {
  margin-left: auto;
  font-size: 12px;
  color: #858585;
  font-weight: normal;
}

.sidebar-hint {
  color: #858585;
  font-size: 12px;
  line-height: 18px;
  margin: -4px 0 10px;
}

.search-box {
  margin-top: 8px;
}

.search-input {
  width: 100%;
}

.search-input :deep(.el-input__wrapper) {
  background: #3c3c3c;
  border: 1px solid #4e4e4e;
  box-shadow: none;
  border-radius: 6px;
}

.search-input :deep(.el-input__wrapper:hover) {
  border-color: #5e5e5e;
}

.search-input :deep(.el-input__wrapper.is-focus) {
  border-color: #4ec9b0;
}

.search-input :deep(.el-input__inner) {
  color: #cccccc;
}

.search-input :deep(.el-input__inner::placeholder) {
  color: #858585;
}

.search-input :deep(.el-input__prefix) {
  color: #858585;
}

.sidebar-content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
}

.sidebar-content::-webkit-scrollbar {
  width: 8px;
}

.sidebar-content::-webkit-scrollbar-track {
  background: #1e1e1e;
}

.sidebar-content::-webkit-scrollbar-thumb {
  background: #4e4e4e;
  border-radius: 4px;
}

.sidebar-content::-webkit-scrollbar-thumb:hover {
  background: #5e5e5e;
}

/* 树形结构样式 */
.terminal-tree {
  background: transparent;
  color: #cccccc;
}

.terminal-tree :deep(.el-tree-node__content) {
  height: auto;
  padding: 4px 0;
  background: transparent;
  border-radius: 4px;
  transition: background-color 0.2s ease;
}

.terminal-tree :deep(.el-tree-node__content:hover) {
  background: rgba(255, 255, 255, 0.05);
}

.terminal-tree :deep(.is-current > .el-tree-node__content) {
  background: rgba(78, 201, 176, 0.1);
}

.tree-node {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  padding: 4px 8px;
  border-radius: 4px;
}

.node-icon {
  font-size: 16px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}

.node-icon .el-icon {
  color: #858585;
}

.host-svg-icon {
  width: 16px;
  height: 16px;
  color: #858585;
}

.node-label {
  flex: 1;
  font-size: 13px;
  color: #cccccc;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-count {
  font-size: 11px;
  color: #858585;
  margin-left: 4px;
}

.node-status {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}

.node-status.online {
  background: #4ec9b0;
  box-shadow: 0 0 4px rgba(78, 201, 176, 0.4);
}

.node-status.offline {
  background: #858585;
}

.node-status.unknown {
  background: #dcdcaa;
}

/* 右侧主区域 */
.terminal-main {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: #1e1e1e;
  overflow: hidden;
}

.broadcast-toolbar {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px 16px;
  padding: 6px 12px;
  border-bottom: 1px solid #3c3c3c;
  background: #252526;
  color: #bcbcbc;
  font-size: 12px;
}

.broadcast-toolbar.is-broadcasting {
  border-bottom-color: #86632c;
  background: #392f20;
  color: #f2c879;
}

.broadcast-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.broadcast-controls :deep(.el-switch) {
  --el-switch-on-color: #bd852e;
}

.broadcast-target-button {
  border-color: #60523b;
  color: #f2c879;
  background: transparent;
}

.broadcast-target-button.is-disabled {
  border-color: #444;
  color: #858585;
  background: transparent;
}

.broadcast-target-button .el-icon {
  margin-left: 6px;
}

.broadcast-status {
  line-height: 20px;
}

.broadcast-target-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}

.broadcast-target-list {
  display: flex;
  flex-direction: column;
  max-height: min(300px, 45vh);
  overflow-y: auto;
}

.broadcast-target-list :deep(.el-checkbox) {
  height: auto;
  margin: 0;
  padding: 7px 0;
}

.broadcast-target-list :deep(.el-checkbox__label) {
  min-width: 0;
}

.broadcast-target-label,
.broadcast-target-detail {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.broadcast-target-detail,
.broadcast-target-hint {
  color: #909399;
  font-size: 12px;
}

.broadcast-target-hint {
  margin-top: 10px;
}

.broadcast-tab-badge {
  padding: 1px 4px;
  border: 1px solid #86632c;
  border-radius: 3px;
  color: #f2c879;
  font-size: 10px;
  line-height: 16px;
}

.tabs-container {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.terminal-tabs {
  flex: none;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.terminal-tabs :deep(.el-tabs__header) {
  flex: none;
  background: #2d2d30;
  border-bottom: 1px solid #3c3c3c;
  margin: 0;
  padding: 0 8px;
}

.terminal-tabs :deep(.el-tabs__nav-wrap) {
  padding: 8px 0 0;
}

.terminal-tabs :deep(.el-tabs__nav) {
  border: none;
}

.terminal-tabs :deep(.el-tabs__item) {
  color: #cccccc;
  border: 1px solid #3c3c3c;
  border-bottom: none;
  padding: 0 12px;
  height: 36px;
  line-height: 34px;
  margin-right: 4px;
  border-radius: 6px 6px 0 0;
  background: #3c3c3c;
  transition: all 0.2s ease;
  font-size: 12px;
}

.terminal-tabs :deep(.el-tabs__item:hover) {
  background: #4e4e4e;
}

.terminal-tabs :deep(.el-tabs__item.is-active) {
  color: #cccccc;
  background: #1e1e1e;
  border-color: #3c3c3c;
  border-bottom: 1px solid #1e1e1e;
}

.terminal-tabs :deep(.el-tabs__active-bar) {
  display: none;
}

.terminal-tabs :deep(.el-tabs__content) {
  display: none;
}

.terminal-tabs :deep(.el-tab-pane) {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.tab-label {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tab-icon {
  width: 14px;
  height: 14px;
}

.tab-name {
  font-size: 12px;
}

.status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.status-dot.online {
  background: #4ec9b0;
  box-shadow: 0 0 4px rgba(78, 201, 176, 0.6);
}

.status-dot.connecting {
  background: #e5e510;
  animation: pulse 1s ease-in-out infinite;
}

.status-dot.offline {
  background: #858585;
}

@keyframes pulse {
  0%, 100% {
    opacity: 1;
  }
  50% {
    opacity: 0.4;
  }
}

.tab-content {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.terminal-connected {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.workspace-toolbar {
  z-index: 5;
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  min-height: 46px;
  padding: 6px 12px;
  border-bottom: 1px solid #3c3c3c;
  color: #d4d4d4;
  background: #252526;
}

.active-host-context {
  display: flex;
  align-items: baseline;
  min-width: 0;
  gap: 9px;
}

.active-host-name {
  overflow: hidden;
  color: #f0f0f0;
  font-size: 13px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.active-host-address {
  flex: none;
  color: #858585;
  font-family: Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
}

.workspace-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.permission-button-wrapper {
  display: inline-flex;
}

.workspace-actions :deep(.el-button) {
  margin-left: 0;
  border-color: #4b4b4e;
  color: #d4d4d4;
  background: #333336;
}

.workspace-actions :deep(.el-button:hover),
.workspace-actions :deep(.el-button.is-active) {
  border-color: #409eff;
  color: #dcecff;
  background: rgba(64, 158, 255, 0.18);
}

.workspace-actions :deep(.el-button--primary) {
  border-color: #409eff;
  color: #ffffff;
  background: #1677d2;
}

.workspace-actions :deep(.el-button--primary:hover) {
  background: #2387e2;
}

.workspace-surface {
  position: relative;
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.terminal-body {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: #1e1e1e;
}

.file-panel-shell {
  z-index: 8;
  flex: 0 0 410px;
  width: 410px;
  min-width: 380px;
  max-width: 440px;
  height: 100%;
  border-left: 1px solid #3c3c3c;
  background: #ffffff;
}

.terminal-drop-overlay {
  position: absolute;
  z-index: 10;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px;
  background: rgba(22, 28, 36, 0.84);
  pointer-events: none;
}

.terminal-drop-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  width: min(520px, 80%);
  padding: 42px 24px;
  border: 2px dashed #409eff;
  border-radius: 14px;
  color: #eef7ff;
  background: rgba(32, 42, 54, 0.94);
  box-shadow: 0 16px 48px rgba(0, 0, 0, 0.3);
}

.terminal-drop-card .el-icon {
  margin-bottom: 13px;
  color: #69b1ff;
  font-size: 42px;
}

.terminal-drop-card strong {
  font-size: 16px;
}

.terminal-drop-card span {
  margin-top: 7px;
  color: #aeb8c5;
  font-size: 12px;
}

.xterm-container {
  width: 100%;
  height: 100%;
  padding: 0;
  box-sizing: border-box;
}

.xterm-container :deep(.xterm) {
  height: 100%;
}

.xterm-container :deep(.xterm .xterm-viewport) {
  background-color: #1e1e1e !important;
}

.xterm-container :deep(.xterm .xterm-screen) {
  padding: 0;
}

.terminal-empty {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  background: #1e1e1e;
}

.empty-icon {
  width: 64px;
  height: 64px;
  margin-bottom: 16px;
  opacity: 0.3;
}

.empty-icon svg {
  width: 100%;
  height: 100%;
  fill: #cccccc;
}

.empty-text {
  font-size: 14px;
  color: #858585;
  margin-bottom: 8px;
}

.empty-hint {
  font-size: 12px;
  color: #606060;
}

/* 关闭按钮样式 */
.terminal-tabs :deep(.is-icon-close) {
  color: #858585;
  transition: color 0.2s ease;
}

.terminal-tabs :deep(.is-icon-close:hover) {
  color: #cccccc;
}

@media (max-width: 1440px) {
  .terminal-sidebar {
    width: 244px;
    min-width: 244px;
  }

  .file-panel-shell {
    flex-basis: 380px;
    width: 380px;
  }
}

@media (max-width: 1180px) {
  .file-panel-shell {
    position: absolute;
    top: 0;
    right: 0;
    bottom: 0;
    width: min(420px, calc(100% - 42px));
    min-width: 0;
    max-width: none;
    box-shadow: -12px 0 30px rgba(0, 0, 0, 0.32);
  }
}

@media (max-width: 760px) {
  .terminal-sidebar {
    width: 190px;
    min-width: 190px;
  }

  .active-host-address {
    display: none;
  }

  .workspace-actions :deep(.el-button) {
    padding-right: 9px;
    padding-left: 9px;
  }

  .file-panel-shell {
    width: 100%;
  }
}
.workspace-view-toolbar,
.terminal-search-bar,
.command-bar-controls,
.restore-workspace {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  flex: none;
  gap: 8px;
  padding: 7px 12px;
  color: #ccc;
  background: #252526;
  border-bottom: 1px solid #3c3c3c;
  font-size: 12px;
}
.view-tools { display: flex; align-items: center; gap: 6px; margin-left: auto; }
.view-tools :deep(.el-button), .workspace-view-toolbar :deep(.el-button),
.terminal-search-bar :deep(.el-button) { margin: 0; background: #333336; border-color: #4b4b4e; color: #ddd; }
.view-tools :deep(.el-button.is-active) { color: #87bfff; border-color: #409eff; }
.layout-select { width: 116px; }
.workspace-view-toolbar :deep(.el-select__wrapper),
.command-bar :deep(.el-select__wrapper), .terminal-search-bar :deep(.el-input__wrapper) {
  background: #333336; box-shadow: 0 0 0 1px #4b4b4e inset;
}
.workspace-view-toolbar :deep(.el-select__selected-item),
.command-bar :deep(.el-select__selected-item), .terminal-search-bar :deep(.el-input__inner) { color: #ddd; }
.terminal-panes {
  display: grid; flex: 1; min-width: 0; min-height: 0; overflow: hidden;
  grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); gap: 3px; background: #454545;
}
.terminal-workspace { position: relative; display: flex; flex: 1; min-width: 0; min-height: 0; overflow: hidden; }
.monitor-panel-shell { flex: 0 0 320px; width: 320px; min-width: 0; min-height: 0; overflow: hidden; border-left: 1px solid #3c3c3c; background: #252526; }
@media (max-width: 1180px) {
  .monitor-panel-shell { position: absolute; z-index: 10; inset: 0 0 0 auto; width: min(320px, 100%); box-shadow: -12px 0 30px #0005; }
}
.terminal-panes.layout-columns { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.terminal-panes.layout-rows { grid-template-rows: repeat(2, minmax(0, 1fr)); }
.terminal-panes.layout-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); grid-template-rows: repeat(2, minmax(0, 1fr)); }
.terminal-panes[data-pane-count="1"] { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); }
.terminal-panes.layout-grid[data-pane-count="2"] { grid-template-rows: minmax(0, 1fr); }
.terminal-pane.fill-last-row { grid-column: span 2; }
.terminal-pane { min-width: 0; min-height: 0; overflow: hidden; background: #1e1e1e; border: 1px solid transparent; }
.terminal-pane.is-active { border-color: #4b83a8; }
.layout-single .terminal-pane { border: 0; }
.connection-label { color: #d9aa64; font-size: 11px; }
.connection-label.is-ready { color: #4ec9b0; }
.connection-error { flex: none; color: #f2c879; background: #392f20; padding: 8px 12px; font-size: 12px; overflow-wrap: anywhere; max-height: 100px; overflow-y: auto; }
.host-key-prompt { display: flex; flex-direction: column; gap: 8px; flex: none; max-height: 60%; overflow: auto; padding: 12px; background: #392f20; color: #f2c879; font-size: 12px; }
.host-key-prompt code { overflow-wrap: anywhere; }
.terminal-search-bar :deep(.el-input) { flex: 1; min-width: 140px; }
.search-session-label { max-width: 180px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.search-result { min-width: 36px; }
.command-bar { flex: none; padding: 0 12px 10px; background: #252526; border-top: 1px solid #454545; }
.command-bar-controls { padding: 8px 0; border: 0; }
.command-bar-controls :deep(.el-select) { width: 160px; }
.command-target-summary { flex: 1; min-width: 100px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: #aab3ba; }
.command-bar :deep(.el-textarea__inner) { background: #1e1e1e; color: #eee; box-shadow: 0 0 0 1px #555 inset; font-family: Menlo, Monaco, monospace; }
.paste-target-heading { margin: 0 0 6px; font-weight: 600; }
.paste-target-list {
  list-style: none;
  padding: 0;
  margin: 0;
  max-height: 7.5rem;
  overflow-y: auto;
}
.paste-target-list li {
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 12px;
  padding: 4px 0;
  overflow-wrap: anywhere;
}
.paste-target-address { color: var(--el-text-color-secondary); }
.paste-editor { margin: 12px 0 8px; }
.paste-editor :deep(.el-textarea__inner) { font-family: Menlo, Monaco, monospace; }
.paste-hint { margin: 0; color: var(--el-text-color-secondary); }
.terminal-panes:not(.layout-single) .file-panel-shell { position: absolute; inset: 0 0 0 auto; width: min(410px, 100%); min-width: 0; max-width: 100%; }
@media (max-width: 760px) {
  .terminal-sidebar { position: absolute; z-index: 20; top: 42px; bottom: 0; left: 0; width: min(280px, 85%); box-shadow: 8px 0 28px #0008; }
  .workspace-view-toolbar { gap: 5px; padding: 6px; }
  .view-tools { gap: 4px; }
  .view-tools :deep(.el-button) { padding: 5px 7px; }
  .sidebar-toggle-label, .font-size-label { display: none; }
  .layout-select { width: 104px; }
  .terminal-panes:not(.layout-single) { grid-template-columns: minmax(0, 1fr); grid-template-rows: none; grid-auto-rows: minmax(240px, 1fr); overflow-y: auto; }
  .terminal-pane.fill-last-row { grid-column: auto; }
  .workspace-toolbar { padding: 6px 8px; gap: 5px; }
  .workspace-actions { gap: 5px; }
  .search-session-label { display: none; }
  .command-target-summary { flex-basis: 100%; order: 1; }
}
</style>
