<template>
  <el-dialog
    v-model="dialogVisible"
    :title="`文件浏览 - Pod: ${podName} | 容器: ${containerName}`"
    width="min(1680px, 94vw)"
    class="file-browser-dialog"
    :close-on-click-modal="false"
    :lock-scroll="true"
    align-center
    @close="handleClose"
  >
	    <div v-if="initialLoading" class="loading-container">
	      <el-icon class="is-loading"><Loading /></el-icon>
	      <span>{{ capabilitiesLoading ? '正在检测容器文件浏览能力...' : '加载中...' }}</span>
	    </div>

    <div v-else class="file-browser" @click="hideContextMenu">
      <!-- 路径导航 -->
      <div class="breadcrumb-container">
        <div class="breadcrumb-top">
          <el-breadcrumb v-if="!pathInputMode" separator="/">
            <el-breadcrumb-item @click="navigateToRoot">
              <el-icon><House /></el-icon>
              根目录
            </el-breadcrumb-item>
            <el-breadcrumb-item
              v-for="(segment, index) in pathSegments"
              :key="index"
              @click="navigateToSegment(index)"
            >
              {{ segment }}
            </el-breadcrumb-item>
          </el-breadcrumb>
          <el-input
            v-else
            v-model="pathInput"
            size="small"
            class="path-input"
            @keyup.enter="navigateToInputPath"
          />
          <div class="path-actions">
            <el-dropdown trigger="click" @command="openStoredPath">
              <el-button size="small" text>
                最近路径
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item
                    v-for="path in recentPaths"
                    :key="path"
                    :command="path"
                  >
                    {{ path }}
                  </el-dropdown-item>
                  <el-dropdown-item v-if="recentPaths.length === 0" disabled>暂无记录</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-dropdown trigger="click" @command="openStoredPath">
              <el-button size="small" text>
                收藏路径
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item
                    v-for="path in favoritePaths"
                    :key="path"
                    :command="path"
                  >
                    {{ path }}
                  </el-dropdown-item>
                  <el-dropdown-item v-if="favoritePaths.length === 0" disabled>暂无收藏</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button size="small" text @click.stop="toggleFavoriteCurrentPath">
              <el-icon>
                <StarFilled v-if="isCurrentPathFavorite" />
                <Star v-else />
              </el-icon>
              {{ isCurrentPathFavorite ? '已收藏' : '收藏' }}
            </el-button>
            <el-button size="small" text @click="togglePathInput">
              {{ pathInputMode ? '使用面包屑' : '输入路径' }}
            </el-button>
            <el-button size="small" text @click="copyCurrentPath">复制路径</el-button>
          </div>
        </div>
        <div class="current-path">{{ currentPathDisplay }}</div>
      </div>

      <div class="browser-main">
        <aside class="directory-panel">
          <div class="directory-header">
            <span>目录树</span>
	            <el-button size="small" text :disabled="!canListFiles" @click="reloadTree">
	              <el-icon><Refresh /></el-icon>
	            </el-button>
          </div>
          <el-scrollbar class="directory-scroll">
            <el-tree
              :key="treeReloadKey"
              class="directory-tree"
              node-key="path"
              lazy
              highlight-current
              :current-node-key="currentPath"
              :load="loadTreeNode"
              :props="treeProps"
              @node-click="handleTreeNodeClick"
            >
              <template #default="{ data }">
                <span class="tree-node-label">
                  <el-icon><Folder /></el-icon>
                  <span>{{ data.name }}</span>
                </span>
              </template>
            </el-tree>
          </el-scrollbar>
        </aside>

        <section class="content-panel">
          <!-- 工具栏 -->
          <div class="toolbar">
	            <el-button size="small" @click="refreshFiles" :loading="loading" :disabled="!canListFiles" :title="capabilityDisabledReason('list')">
	              <el-icon><Refresh /></el-icon>
	              刷新
	            </el-button>
	            <el-button size="small" @click="navigateUp" :disabled="currentPath === '/' || !canListFiles" :title="capabilityDisabledReason('list')">
	              <el-icon><Back /></el-icon>
	              返回上级
	            </el-button>
	            <el-button size="small" @click="createEntry('file')" :disabled="!canCreateFile" :title="capabilityDisabledReason('createFile')">
	              <el-icon><Plus /></el-icon>
	              新建文件
	            </el-button>
	            <el-button size="small" @click="createEntry('directory')" :disabled="!canCreateDirectory" :title="capabilityDisabledReason('createDirectory')">
	              <el-icon><Plus /></el-icon>
	              新建目录
	            </el-button>
            <el-upload
              :action="uploadUrl"
              :headers="uploadHeaders"
              :data="uploadData"
              :show-file-list="false"
              :on-success="handleUploadSuccess"
              :on-error="handleUploadError"
              :on-progress="handleUploadProgress"
              :before-upload="beforeUpload"
            >
              <el-button size="small" type="primary" :loading="uploading" :disabled="!canUploadFiles" :title="capabilityDisabledReason('upload')">
                <el-icon><Upload /></el-icon>
                上传文件
              </el-button>
            </el-upload>
	            <el-button size="small" @click="openTerminalAtCurrentPath" :disabled="!canOpenTerminal" :title="capabilityDisabledReason('terminal')">
	              <el-icon><Monitor /></el-icon>
	              当前路径终端
	            </el-button>
	            <el-button size="small" :disabled="selectedFiles.length === 0 || !canDownloadFiles" :title="capabilityDisabledReason('download')" @click="batchDownloadFiles">
	              <el-icon><Download /></el-icon>
	              批量下载
	            </el-button>
            <el-button size="small" :disabled="selectedFiles.length === 0 || !canDeleteFiles" :title="capabilityDisabledReason('delete')" @click="batchDeleteFiles">
              <el-icon><Delete /></el-icon>
              批量删除
            </el-button>
            <div class="toolbar-spacer" />
            <el-input
              v-model="filterKeyword"
              size="small"
              class="filter-input"
              clearable
              placeholder="过滤当前目录..."
            />
            <el-switch
              v-model="showHidden"
              size="small"
              inline-prompt
              active-text="隐藏"
              inactive-text="常规"
            />
          </div>

          <el-alert
            v-if="truncated"
            type="warning"
            show-icon
            :closable="false"
            class="limit-alert"
            title="当前目录条目较多，仅显示前 500 项，请使用过滤或进入子目录继续查看。"
          />
	          <el-alert
	            v-if="capabilityError"
	            type="warning"
	            show-icon
            :closable="false"
	            class="limit-alert"
	            :title="capabilityError"
	          />
	          <el-alert
	            v-if="capabilitiesLoaded && capabilities && canListFiles"
	            :type="capabilityAlertType"
	            show-icon
	            :closable="false"
	            class="limit-alert"
	            :title="capabilityModeText"
	          />
          <el-progress
            v-if="uploading"
            :percentage="uploadProgress"
            :stroke-width="6"
            class="upload-progress"
          />

	          <!-- 文件列表 -->
	          <div class="file-list-container">
	            <div v-if="showBrowserState" class="browser-state-panel" :class="`browser-state-${viewState}`">
	              <div class="browser-state-title">{{ browserStateTitle }}</div>
	              <div class="browser-state-description">{{ browserStateDescription }}</div>
	              <div v-if="stateMissingCommands.length" class="browser-state-detail">
	                缺失命令：{{ stateMissingCommands.join(', ') }}
	              </div>
	              <div v-if="browserError?.detail" class="browser-state-detail">
	                {{ browserError.detail }}
	              </div>
	              <div class="browser-state-actions">
	                <el-button size="small" @click="copyDiagnostics">复制诊断命令</el-button>
	                <el-button v-if="canListFiles" size="small" type="primary" @click="navigateToRoot">回到根目录</el-button>
	                <el-button size="small" @click="reopenBrowser">重新检测</el-button>
	              </div>
	            </div>
	            <el-table
	              v-else
	              :data="displayedFiles"
	              size="small"
	              class="file-table"
              height="100%"
              v-loading="loading"
              row-key="path"
              @selection-change="handleSelectionChange"
              @row-contextmenu="handleRowContextMenu"
            >
              <el-table-column type="selection" width="44" />
              <el-table-column width="50">
                <template #default="{ row }">
                  <el-icon class="file-icon" :class="getFileIconClass(row)">
                    <Folder v-if="row.isDir" />
                    <Document v-else />
                  </el-icon>
                </template>
              </el-table-column>
              <el-table-column label="名称" min-width="200">
                <template #default="{ row }">
                  <span
                    class="file-name"
                    :class="{ 'directory': row.isDir }"
                    @click="handleFileClick(row)"
                  >
                    {{ row.name }}
                  </span>
                  <span v-if="row.link" class="link-target"> -> {{ row.link }}</span>
                </template>
              </el-table-column>
              <el-table-column label="类型" width="100" sortable prop="type">
                <template #default="{ row }">
                  {{ formatType(row) }}
                </template>
              </el-table-column>
              <el-table-column label="权限" width="110" align="center" prop="mode">
                <template #default="{ row }">
                  <code class="permission-code">{{ row.mode || '-' }}</code>
                </template>
              </el-table-column>
              <el-table-column label="Owner" width="100" prop="user" show-overflow-tooltip />
              <el-table-column label="Group" width="100" prop="group" show-overflow-tooltip />
              <el-table-column label="大小" width="120" align="right" sortable prop="size">
                <template #default="{ row }">
                  {{ row.isDir ? '-' : formatSize(row.size) }}
                </template>
              </el-table-column>
              <el-table-column label="修改时间" width="170" sortable prop="modTime">
                <template #default="{ row }">
                  {{ formatDate(row.modTime) }}
                </template>
              </el-table-column>
              <el-table-column label="操作" width="150" align="center" fixed="right">
                <template #default="{ row }">
	                  <el-button
	                    v-if="row.isDir"
	                    type="primary"
	                    link
	                    size="small"
	                    @click="handleFileClick(row)"
	                    :disabled="!canListFiles"
	                    :title="capabilityDisabledReason('list')"
	                  >
                    进入
                  </el-button>
                  <el-button
                    v-if="!row.isDir"
                    type="primary"
                    link
                    size="small"
                    @click="previewFile(row)"
                    :loading="previewingPath === fileFullPath(row)"
                    :disabled="!canPreviewFiles"
                    :title="capabilityDisabledReason('preview')"
                  >
                    <el-icon><View /></el-icon>
                    预览
                  </el-button>
                  <el-button
                    v-if="!row.isDir"
                    type="primary"
                    link
                    size="small"
	                    @click="downloadFile(row)"
	                    :loading="downloadingFiles[row.name]"
	                    :disabled="!canDownloadFiles"
	                    :title="capabilityDisabledReason('download')"
	                  >
                    <el-icon><Download /></el-icon>
                    下载
                  </el-button>
                  <el-button type="primary" link size="small" @click="copyFilePath(row)">
                    复制
                  </el-button>
                  <el-dropdown trigger="click" placement="bottom-end" @command="(command) => handleFileAction(command, row)">
                    <el-button link size="small">
                      <el-icon><MoreFilled /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item command="preview" :disabled="row.isDir || !canPreviewFiles" :title="capabilityDisabledReason('preview')">
                          <el-icon><View /></el-icon>
                          预览
                        </el-dropdown-item>
                        <el-dropdown-item command="edit" :disabled="row.isDir || !canEditFiles" :title="capabilityDisabledReason('edit')">
                          <el-icon><EditPen /></el-icon>
                          编辑
                        </el-dropdown-item>
	                        <el-dropdown-item command="download" :disabled="row.isDir || !canDownloadFiles" :title="capabilityDisabledReason('download')">
	                          <el-icon><Download /></el-icon>
	                          下载
	                        </el-dropdown-item>
	                        <el-dropdown-item command="rename" :disabled="!canRenameFiles" :title="capabilityDisabledReason('rename')">
	                          <el-icon><EditPen /></el-icon>
	                          重命名
                        </el-dropdown-item>
                        <el-dropdown-item command="delete" :disabled="!canDeleteFiles" :title="capabilityDisabledReason('delete')">
                          <el-icon><Delete /></el-icon>
                          <span class="danger-action">删除</span>
                        </el-dropdown-item>
                        <el-dropdown-item command="copy">
                          复制路径
                        </el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </template>
              </el-table-column>
            </el-table>

	            <el-empty v-if="!showBrowserState && !loading && displayedFiles.length === 0" :description="files.length === 0 ? '目录为空' : '没有匹配的文件'" />
	          </div>

          <div
            v-if="contextMenu.visible && contextMenu.file"
            class="file-context-menu"
            :style="{ left: `${contextMenu.x}px`, top: `${contextMenu.y}px` }"
            @click.stop
	          >
	            <button v-if="contextMenu.file.isDir" type="button" :disabled="!canListFiles" :title="capabilityDisabledReason('list')" @click="runContextAction('open')">进入目录</button>
	            <button v-else type="button" :disabled="!canPreviewFiles" :title="capabilityDisabledReason('preview')" @click="runContextAction('preview')">预览</button>
	            <button v-if="!contextMenu.file.isDir" type="button" :disabled="!canEditFiles" :title="capabilityDisabledReason('edit')" @click="runContextAction('edit')">编辑</button>
	            <button v-if="!contextMenu.file.isDir" type="button" :disabled="!canDownloadFiles" :title="capabilityDisabledReason('download')" @click="runContextAction('download')">下载</button>
	            <button type="button" @click="runContextAction('copy')">复制路径</button>
	            <button type="button" :disabled="!canRenameFiles" :title="capabilityDisabledReason('rename')" @click="runContextAction('rename')">重命名</button>
            <button type="button" class="danger" :disabled="!canDeleteFiles" :title="capabilityDisabledReason('delete')" @click="runContextAction('delete')">删除</button>
          </div>
        </section>
      </div>
    </div>

    <el-dialog
      v-model="previewVisible"
      :title="previewTitle"
      width="min(1080px, 90vw)"
      append-to-body
      class="file-preview-dialog"
      @closed="cleanupPreviewUrl"
    >
      <div v-if="previewKind === 'image'" class="image-preview-shell">
        <img v-if="previewImageUrl" :src="previewImageUrl" alt="preview" />
      </div>
      <div v-else class="text-preview-shell">
        <div class="preview-meta">
          <span>{{ previewMeta }}</span>
          <el-button size="small" text @click="copyText(previewContent, '预览内容已复制')">复制内容</el-button>
        </div>
        <pre>{{ previewContent }}</pre>
      </div>
    </el-dialog>

    <el-dialog
      v-model="editVisible"
      :title="`编辑 - ${editPath}`"
      width="min(1080px, 90vw)"
      append-to-body
      class="file-edit-dialog"
      :close-on-click-modal="false"
    >
      <el-alert
        type="warning"
        show-icon
        :closable="false"
        title="仅适合编辑 1 MiB 以内的小文本文件；保存会直接覆盖容器内文件。"
      />
      <el-input
        v-model="editContent"
        type="textarea"
        :rows="24"
        spellcheck="false"
        class="file-edit-textarea"
      />
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" :loading="savingEdit" @click="saveEdit">保存</el-button>
      </template>
    </el-dialog>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Loading, House, Refresh, Back, Folder, Document, Download, Upload, Plus, Delete, EditPen, MoreFilled, View, Star, StarFilled, Monitor } from '@element-plus/icons-vue'
import axios from 'axios'
import JSZip from 'jszip'
import * as yaml from 'js-yaml'

interface FileInfo {
  name: string
  size: string
  mode: string
  type?: string
  isDir: boolean
  modTime: string
  user: string
  group: string
  link: string
  path: string
}

interface DirectoryTreeNode {
  name: string
  path: string
  leaf?: boolean
}

interface FileCapabilities {
  canList?: boolean
  canReadFile?: boolean
  canDownload?: boolean
  canDownloadFile?: boolean
  canDownloadDirectory?: boolean
  canUpload?: boolean
  canUploadFile?: boolean
  canWrite?: boolean
  canCreateFile?: boolean
  canCreateDirectory?: boolean
  canRename?: boolean
  canDelete?: boolean
  canPreview?: boolean
  canEdit?: boolean
  canOpenTerminal?: boolean
  hasSh?: boolean
  hasLs?: boolean
  hasLsDirect?: boolean
  hasBase64?: boolean
  hasTar?: boolean
  mode?: FileBrowserMode
  unsupportedReason?: string
  missingCommands?: string[]
  availableCommands?: string[]
  disabledReasons?: Record<string, string>
  user?: string
  uid?: string
  gid?: string
  home?: string
  workdir?: string
}

type FileBrowserMode = 'full' | 'partial' | 'readonly' | 'listOnly' | 'unsupported' | 'unknown'

type FileBrowserViewState =
  | 'idle'
  | 'capabilityLoading'
  | 'unsupported'
  | 'forbidden'
  | 'loadingFiles'
  | 'ready'
  | 'empty'
  | 'pathError'
  | 'error'

interface ContainerFileErrorState {
  code: string
  message: string
  detail?: string
}

const props = defineProps<{
  visible: boolean
  clusterId: number | string
  namespace: string
  podName: string
  containerName: string
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  'open-terminal': [payload: { path: string; podName: string; namespace: string; containerName: string }]
}>()

const dialogVisible = computed({
  get: () => props.visible,
  set: (val) => emit('update:visible', val)
})

const loading = ref(false)
const uploading = ref(false)
const uploadProgress = ref(0)
const uploadOverwrite = ref(false)
const downloadingFiles = ref<Record<string, boolean>>({})
const files = ref<FileInfo[]>([])
const selectedFiles = ref<FileInfo[]>([])
const capabilities = ref<FileCapabilities | null>(null)
const capabilitiesLoading = ref(false)
const capabilitiesLoaded = ref(false)
const capabilityError = ref('')
const browserError = ref<ContainerFileErrorState | null>(null)
const currentPath = ref('/')
const truncated = ref(false)
const filterKeyword = ref('')
const showHidden = ref(false)
const pathInputMode = ref(false)
const pathInput = ref('/')
const treeReloadKey = ref(0)
const previewVisible = ref(false)
const previewTitle = ref('')
const previewKind = ref<'text' | 'image'>('text')
const previewContent = ref('')
const previewMeta = ref('')
const previewImageUrl = ref('')
const previewingPath = ref('')
const editVisible = ref(false)
const editPath = ref('')
const editContent = ref('')
const savingEdit = ref(false)
const recentPaths = ref<string[]>([])
const favoritePaths = ref<string[]>([])
const contextMenu = ref<{
  visible: boolean
  x: number
  y: number
  file: FileInfo | null
}>({
  visible: false,
  x: 0,
  y: 0,
  file: null
})
let listAbortController: AbortController | null = null
let capabilityRequestSeq = 0
let listRequestSeq = 0
let treeSessionSeq = 0

const maxUploadBytes = 100 * 1024 * 1024
const maxEditBytes = 1 * 1024 * 1024
const treeProps = {
  label: 'name',
  isLeaf: 'leaf'
}

const capabilityEnabled = (primaryKey: keyof FileCapabilities, legacyKey?: keyof FileCapabilities) => {
  const caps = capabilities.value
  if (!caps) return false
  const primary = caps[primaryKey]
  if (typeof primary === 'boolean') return primary
  if (legacyKey) {
    const legacy = caps[legacyKey]
    if (typeof legacy === 'boolean') return legacy
  }
  return false
}

const inferMode = (caps: FileCapabilities | null): FileBrowserMode => {
  if (!caps) return 'unknown'
  if (caps.mode) return caps.mode
  if (!caps.canList) return 'unsupported'

  const readCapabilities = [
    caps.canReadFile,
    caps.canPreview,
    caps.canDownloadFile ?? caps.canDownload
  ]
  const writeCapabilities = [
    caps.canUploadFile ?? caps.canUpload,
    caps.canCreateFile,
    caps.canCreateDirectory,
    caps.canRename,
    caps.canDelete,
    caps.canEdit
  ]
  const hasAnyRead = readCapabilities.some(Boolean)
  const hasAnyWrite = writeCapabilities.some(Boolean)
  const hasAllCoreWrite = [
    caps.canUploadFile ?? caps.canUpload,
    caps.canCreateFile,
    caps.canCreateDirectory,
    caps.canRename,
    caps.canDelete
  ].every(Boolean)

  if (hasAnyRead && hasAllCoreWrite) return 'full'
  if (hasAnyRead && hasAnyWrite) return 'partial'
  if (hasAnyRead) return 'readonly'
  return 'listOnly'
}

const browserMode = computed(() => inferMode(capabilities.value))
const canListFiles = computed(() => capabilityEnabled('canList'))
const canDownloadFiles = computed(() => capabilityEnabled('canDownloadFile', 'canDownload'))
const canUploadFiles = computed(() => capabilityEnabled('canUploadFile', 'canUpload'))
const canCreateFile = computed(() => capabilityEnabled('canCreateFile'))
const canCreateDirectory = computed(() => capabilityEnabled('canCreateDirectory'))
const canRenameFiles = computed(() => capabilityEnabled('canRename'))
const canDeleteFiles = computed(() => capabilityEnabled('canDelete'))
const canPreviewFiles = computed(() => capabilityEnabled('canPreview'))
const canEditFiles = computed(() => capabilityEnabled('canEdit'))
const canOpenTerminal = computed(() => capabilityEnabled('canOpenTerminal'))
const capabilityDisabledReason = (key: string) => capabilities.value?.disabledReasons?.[key] || ''
const viewState = computed<FileBrowserViewState>(() => {
  if (!dialogVisible.value) return 'idle'
  if (capabilitiesLoading.value) return 'capabilityLoading'
  if (browserError.value?.code === 'EXEC_FORBIDDEN') return 'forbidden'
  if (browserError.value && isPathErrorCode(browserError.value.code)) return 'pathError'
  if (browserError.value && isUnsupportedErrorCode(browserError.value.code)) return 'unsupported'
  if (browserError.value) return 'error'
  if (!capabilitiesLoaded.value) return 'capabilityLoading'
  if (!canListFiles.value) return 'unsupported'
  if (loading.value && files.value.length === 0) return 'loadingFiles'
  if (files.value.length === 0) return 'empty'
  return 'ready'
})
const initialLoading = computed(() => viewState.value === 'capabilityLoading' || viewState.value === 'loadingFiles')
const showBrowserState = computed(() => ['unsupported', 'forbidden', 'pathError', 'error'].includes(viewState.value))
const stateMissingCommands = computed(() => capabilities.value?.missingCommands || [])
const browserStateTitle = computed(() => {
  if (viewState.value === 'forbidden') return '当前账号无容器 exec 权限'
  if (viewState.value === 'pathError') return browserError.value?.message || '路径不存在'
  if (viewState.value === 'unsupported') return '该容器不支持当前文件浏览模式'
  return '文件浏览暂不可用'
})
const browserStateDescription = computed(() => {
  if (viewState.value === 'forbidden') {
    return '文件浏览依赖 Kubernetes pods/exec 权限，请联系管理员检查当前账号在该 namespace 下的 RBAC 配置。'
  }
  if (viewState.value === 'pathError') {
    return '当前路径不存在或不是目录，可以返回上一级或回到根目录后继续浏览。'
  }
  if (viewState.value === 'unsupported') {
    return '当前文件浏览需要在目标容器内执行基础命令。该容器镜像缺少必要工具，无法通过直连 exec 模式浏览文件。'
  }
  return browserError.value?.message || '请查看详情或重新检测。'
})
const capabilityModeText = computed(() => {
  const modeText: Record<FileBrowserMode, string> = {
    full: '完整功能',
    partial: '部分功能可用',
    readonly: '只读浏览',
    listOnly: '仅可列目录',
    unsupported: '不支持',
    unknown: '检测中'
  }
  return `容器文件能力：${modeText[browserMode.value]}`
})
const capabilityAlertType = computed(() => {
  if (browserMode.value === 'full') return 'success'
  if (browserMode.value === 'readonly' || browserMode.value === 'partial' || browserMode.value === 'listOnly') return 'warning'
  return 'info'
})
const isCurrentPathFavorite = computed(() => favoritePaths.value.includes(currentPath.value))

const pathSegments = computed(() => {
  const path = currentPath.value.startsWith('/') ? currentPath.value.slice(1) : currentPath.value
  return path ? path.split('/').filter(p => p) : []
})

const currentPathDisplay = computed(() => {
  return currentPath.value || '/'
})

const displayedFiles = computed(() => {
  const keyword = filterKeyword.value.trim().toLowerCase()
  return files.value.filter(file => {
    if (!showHidden.value && file.name.startsWith('.')) {
      return false
    }
    if (!keyword) {
      return true
    }
    return file.name.toLowerCase().includes(keyword)
      || (file.user || '').toLowerCase().includes(keyword)
      || (file.group || '').toLowerCase().includes(keyword)
      || (file.link || '').toLowerCase().includes(keyword)
  })
})

const storageScope = computed(() => {
  return [
    'opshub',
    'container-file-browser',
    props.clusterId,
    props.namespace,
    props.podName,
    props.containerName
  ].map(item => String(item || '')).join(':')
})

const storageKey = (name: string) => `${storageScope.value}:${name}`

const readStoredPathList = (name: string): string[] => {
  try {
    const raw = localStorage.getItem(storageKey(name))
    const parsed = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed.filter(item => typeof item === 'string') : []
  } catch {
    return []
  }
}

const writeStoredPathList = (name: string, paths: string[]) => {
  localStorage.setItem(storageKey(name), JSON.stringify(paths.slice(0, 12)))
}

const loadStoredPaths = () => {
  recentPaths.value = readStoredPathList('recent-paths')
  favoritePaths.value = readStoredPathList('favorite-paths')
}

const rememberRecentPath = (path: string) => {
  const normalized = normalizePath(path)
  const next = [normalized, ...recentPaths.value.filter(item => item !== normalized)].slice(0, 12)
  recentPaths.value = next
  writeStoredPathList('recent-paths', next)
}

// 上传相关的计算属性
const uploadUrl = computed(() => {
  return '/api/v1/plugins/kubernetes/pods/files/upload'
})

const uploadHeaders = computed(() => {
  const token = localStorage.getItem('token')
  return {
    Authorization: `Bearer ${token}`
  }
})

const uploadData = computed(() => {
  return {
    cluster_id: props.clusterId,
    namespace: props.namespace,
    podName: props.podName,
    containerName: props.containerName,
    path: currentPath.value,
    overwrite: uploadOverwrite.value ? 'true' : 'false'
  }
})

const authHeaders = () => {
  const token = localStorage.getItem('token')
  return { Authorization: `Bearer ${token}` }
}

const getFileIconClass = (file: FileInfo) => {
  if (file.isDir) {
    return 'icon-directory'
  }
  if (file.type === 'symlink' || file.link) {
    return 'icon-link'
  }
  return 'icon-file'
}

const formatType = (file: FileInfo): string => {
  if (file.isDir || file.type === 'directory') return '目录'
  if (file.type === 'symlink' || file.link) return '软链接'
  return '文件'
}

const formatSize = (size: string): string => {
  if (!size || size === '-') return '-'

  // 后端返回的是字节数字符串，需要格式化
  const bytes = parseInt(size)
  if (isNaN(bytes)) return size

  if (bytes === 0) return '0 B'

  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const k = 1024
  const i = Math.floor(Math.log(bytes) / Math.log(k))

  return (bytes / Math.pow(k, i)).toFixed(i > 0 ? 1 : 0) + ' ' + units[i]
}

const formatDate = (dateStr: string): string => {
  if (!dateStr) return '-'
  const date = new Date(dateStr)
  if (Number.isNaN(date.getTime())) {
    return dateStr
  }
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit'
  })
}

const friendlyContainerFileError = (errorCode?: string, message?: string): string => {
  const map: Record<string, string> = {
    FILE_NOT_FOUND: '文件不存在',
    PATH_NOT_FOUND: '路径不存在',
    PATH_NOT_DIRECTORY: '当前路径不是目录',
    PATH_IS_DIRECTORY: '目标路径是目录',
    PATH_IS_FILE: '目标路径不是目录',
    PATH_EXISTS: '目标路径已存在',
    DIRECTORY_NOT_EMPTY: '目录非空，当前不支持递归删除',
    PERMISSION_DENIED: '没有权限访问该路径或执行容器命令',
    EXEC_FORBIDDEN: '当前账号无容器 exec 权限',
    POD_NOT_FOUND: 'Pod 不存在',
    POD_NOT_RUNNING: 'Pod 当前不是 Running 状态',
    CONTAINER_NOT_FOUND: '容器不存在',
    CONTAINER_NOT_RUNNING: '容器未运行',
    FILE_TOO_LARGE: '文件超过允许下载大小',
    UPLOAD_TOO_LARGE: '上传文件超过 100 MiB 限制',
    COMMAND_NOT_FOUND: '容器内缺少必要命令',
    SHELL_NOT_FOUND: '容器内缺少 shell，无法执行当前文件操作',
    LIST_COMMAND_NOT_FOUND: '容器内缺少 ls，无法列出目录',
    BASE64_NOT_FOUND: '容器内缺少 base64，无法执行当前文件操作',
    TAR_NOT_FOUND: '容器内缺少 tar，无法执行当前文件操作',
    EXEC_TIMEOUT: '容器命令执行超时',
    COMMAND_TIMEOUT: '容器命令执行超时',
    UNSUPPORTED_CONTAINER: '该容器不支持当前文件浏览模式',
    UNSUPPORTED_OPERATION: '当前操作暂不支持',
    HIGH_RISK_PATH: '高危系统路径被拒绝'
  }
  if (errorCode && map[errorCode]) return map[errorCode]
  return message || '操作失败'
}

const parseContainerFileError = async (error: any, fallback: string): Promise<ContainerFileErrorState> => {
  if (error?.name === 'CanceledError' || error?.code === 'ERR_CANCELED') {
    return { code: 'CANCELED', message: '' }
  }
  const data = error?.response?.data
  if (data instanceof Blob) {
    try {
      const text = await data.text()
      const parsed = JSON.parse(text)
      const code = parsed.errorCode || 'UNKNOWN_ERROR'
      const rawMessage = parsed.msg || parsed.message || fallback
      return {
        code,
        message: friendlyContainerFileError(code, rawMessage),
        detail: rawMessage
      }
    } catch {
      return { code: 'UNKNOWN_ERROR', message: fallback }
    }
  }
  const code = data?.errorCode || 'UNKNOWN_ERROR'
  const rawMessage = data?.msg || data?.message || error?.message || fallback
  return {
    code,
    message: friendlyContainerFileError(code, rawMessage),
    detail: rawMessage
  }
}

const extractErrorMessage = async (error: any, fallback: string): Promise<string> => {
  const parsed = await parseContainerFileError(error, fallback)
  return parsed.message
}

const isUnsupportedErrorCode = (errorCode?: string) => {
  return [
    'COMMAND_NOT_FOUND',
    'SHELL_NOT_FOUND',
    'LIST_COMMAND_NOT_FOUND',
    'BASE64_NOT_FOUND',
    'TAR_NOT_FOUND',
    'UNSUPPORTED_CONTAINER',
    'CONTAINER_NOT_RUNNING',
    'POD_NOT_RUNNING'
  ].includes(errorCode || '')
}

const isPathErrorCode = (errorCode?: string) => {
  return ['PATH_NOT_FOUND', 'PATH_NOT_DIRECTORY', 'PATH_IS_FILE'].includes(errorCode || '')
}

const normalizePath = (path: string): string => {
  const trimmed = (path || '/').trim()
  if (!trimmed) return '/'
  const withRoot = trimmed.startsWith('/') ? trimmed : `/${trimmed}`
  const parts = withRoot.split('/').filter(Boolean)
  return parts.length ? `/${parts.join('/')}` : '/'
}

const fetchDirectory = async (path: string, signal?: AbortSignal) => {
  const response = await axios.get('/api/v1/plugins/kubernetes/pods/files', {
    params: {
      clusterId: props.clusterId,
      namespace: props.namespace,
      podName: props.podName,
      containerName: props.containerName,
      path
    },
    headers: authHeaders(),
    timeout: 60000,
    signal
  })
  if (response.data.code === 0 && response.data.data) {
    return {
      files: response.data.data.files || [],
      path: response.data.data.path || path,
      truncated: !!response.data.data.truncated
    }
  }
  throw { response: { data: response.data } }
}

const loadCapabilities = async (): Promise<FileCapabilities | null> => {
  const seq = ++capabilityRequestSeq
  capabilityError.value = ''
  capabilitiesLoading.value = true
  capabilitiesLoaded.value = false
  browserError.value = null
  try {
    const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/capabilities', {
      params: {
        clusterId: props.clusterId,
        namespace: props.namespace,
        podName: props.podName,
        containerName: props.containerName
      },
      headers: authHeaders(),
      timeout: 20000
    })
    if (seq !== capabilityRequestSeq) return null
    if (response.data.code === 0) {
      const nextCaps = (response.data.data || {}) as FileCapabilities
      capabilities.value = nextCaps
      capabilitiesLoaded.value = true
      if (!nextCaps.canList) {
        browserError.value = {
          code: nextCaps.unsupportedReason || 'UNSUPPORTED_CONTAINER',
          message: friendlyContainerFileError(nextCaps.unsupportedReason || 'UNSUPPORTED_CONTAINER'),
          detail: nextCaps.disabledReasons?.list
        }
        files.value = []
        truncated.value = false
        return nextCaps
      }
      return nextCaps
    } else {
      capabilities.value = null
      capabilitiesLoaded.value = true
      const parsed = await parseContainerFileError({ response: { data: response.data } }, '文件能力探测失败')
      capabilityError.value = parsed.message
      browserError.value = parsed
    }
  } catch (error: any) {
    if (seq !== capabilityRequestSeq) return null
    capabilities.value = null
    capabilitiesLoaded.value = true
    const parsed = await parseContainerFileError(error, '文件能力探测失败')
    capabilityError.value = parsed.message
    browserError.value = isUnsupportedErrorCode(parsed.code) || parsed.code === 'EXEC_FORBIDDEN'
      ? parsed
      : { ...parsed, code: parsed.code || 'UNKNOWN_ERROR' }
    files.value = []
    truncated.value = false
  } finally {
    if (seq === capabilityRequestSeq) {
      capabilitiesLoading.value = false
    }
  }
  return null
}

const loadFiles = async () => {
  if (!canListFiles.value) {
    files.value = []
    truncated.value = false
    return
  }
  if (listAbortController) {
    listAbortController.abort()
  }
  const requestSeq = ++listRequestSeq
  const controller = new AbortController()
  listAbortController = controller
  loading.value = true
  browserError.value = null
  try {
    const data = await fetchDirectory(currentPath.value, controller.signal)
    if (requestSeq !== listRequestSeq || !dialogVisible.value) return
    files.value = data.files
    truncated.value = data.truncated
    currentPath.value = data.path
    pathInput.value = data.path
    selectedFiles.value = []
    rememberRecentPath(data.path)
  } catch (error: any) {
    if (error?.name === 'CanceledError' || error?.code === 'ERR_CANCELED') {
      return
    }
    const parsed = await parseContainerFileError(error, '获取文件列表失败')
    if (requestSeq !== listRequestSeq || !dialogVisible.value) return
    if (parsed.code !== 'CANCELED') {
      browserError.value = parsed
    }
    files.value = []
    truncated.value = false
  } finally {
    if (listAbortController === controller && requestSeq === listRequestSeq) {
      loading.value = false
      listAbortController = null
    }
  }
}

const joinPath = (basePath: string, name: string): string => {
  const normalizedBase = normalizePath(basePath)
  return normalizedBase === '/' ? `/${name}` : `${normalizedBase}/${name}`
}

const directoriesToTreeNodes = (items: FileInfo[], basePath: string): DirectoryTreeNode[] => {
  return items
    .filter(file => file.isDir && (showHidden.value || !file.name.startsWith('.')))
    .sort((a, b) => a.name.localeCompare(b.name))
    .map(file => ({
      name: file.name,
      path: file.path || joinPath(basePath, file.name),
      leaf: false
    }))
}

const loadTreeNode = async (node: any, resolve: (data: DirectoryTreeNode[]) => void) => {
  const sessionSeq = treeSessionSeq
  if (!canListFiles.value) {
    resolve([])
    return
  }
  if (node.level === 0) {
    resolve([{ name: '/', path: '/', leaf: false }])
    return
  }
  const path = node.data?.path || '/'
  try {
    const data = await fetchDirectory(path)
    if (sessionSeq !== treeSessionSeq || !dialogVisible.value) {
      resolve([])
      return
    }
    resolve(directoriesToTreeNodes(data.files, data.path || path))
  } catch (error: any) {
    if (sessionSeq !== treeSessionSeq || !dialogVisible.value) {
      resolve([])
      return
    }
    const message = await extractErrorMessage(error, `目录 ${path} 加载失败`)
    if (message) {
      ElMessage.warning(message)
    }
    resolve([])
  }
}

const handleTreeNodeClick = (data: DirectoryTreeNode) => {
  if (!canListFiles.value || !data?.path || data.path === currentPath.value) return
  currentPath.value = normalizePath(data.path)
  pathInput.value = currentPath.value
  loadFiles()
}

const reloadTree = () => {
  if (!canListFiles.value) return
  treeReloadKey.value += 1
}

const refreshAfterWrite = () => {
  reloadTree()
  loadFiles()
}

const refreshFiles = () => {
  if (!canListFiles.value) return
  loadFiles()
}

const navigateToRoot = () => {
  if (!canListFiles.value) return
  currentPath.value = '/'
  pathInput.value = '/'
  loadFiles()
}

const navigateUp = () => {
  if (currentPath.value === '/' || !canListFiles.value) return
  const pathParts = currentPath.value.split('/').filter(p => p)
  pathParts.pop()
  currentPath.value = '/' + pathParts.join('/')
  if (currentPath.value === '') currentPath.value = '/'
  pathInput.value = currentPath.value
  loadFiles()
}

const navigateToSegment = (index: number) => {
  if (!canListFiles.value) return
  const segments = pathSegments.value.slice(0, index + 1)
  currentPath.value = '/' + segments.join('/')
  pathInput.value = currentPath.value
  loadFiles()
}

const togglePathInput = () => {
  pathInput.value = currentPath.value
  pathInputMode.value = !pathInputMode.value
}

const navigateToInputPath = () => {
  if (!canListFiles.value) return
  currentPath.value = normalizePath(pathInput.value)
  pathInput.value = currentPath.value
  pathInputMode.value = false
  loadFiles()
}

const copyText = async (value: string, successMessage: string) => {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success(successMessage)
  } catch {
    ElMessage.error('复制失败')
  }
}

const copyCurrentPath = () => {
  copyText(currentPath.value, '当前路径已复制')
}

const copyDiagnostics = () => {
  const shellProbe = `kubectl -n ${props.namespace} exec ${props.podName} -c ${props.containerName} -- sh -c 'echo shell-ok'`
  const listProbe = `kubectl -n ${props.namespace} exec ${props.podName} -c ${props.containerName} -- ls -lan ${currentPath.value}`
  const base64Probe = `kubectl -n ${props.namespace} exec ${props.podName} -c ${props.containerName} -- base64 --help`
  copyText([shellProbe, listProbe, base64Probe].join('\n'), '诊断命令已复制')
}

const openStoredPath = (path: string) => {
  if (!path || !canListFiles.value) return
  currentPath.value = normalizePath(path)
  pathInput.value = currentPath.value
  loadFiles()
}

const toggleFavoriteCurrentPath = () => {
  const path = normalizePath(currentPath.value)
  const exists = favoritePaths.value.includes(path)
  const next = exists
    ? favoritePaths.value.filter(item => item !== path)
    : [path, ...favoritePaths.value].slice(0, 12)
  favoritePaths.value = next
  writeStoredPathList('favorite-paths', next)
  ElMessage.success(exists ? '已取消收藏' : '路径已收藏')
}

const openTerminalAtCurrentPath = () => {
  if (!canOpenTerminal.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.terminal || '当前容器终端不可用')
    return
  }
  emit('open-terminal', {
    path: currentPath.value,
    podName: props.podName,
    namespace: props.namespace,
    containerName: props.containerName
  })
}

const fileFullPath = (file: FileInfo): string => {
  if (file.path) return file.path
  return currentPath.value === '/' ? `/${file.name}` : `${currentPath.value}/${file.name}`
}

const fileExtension = (name: string) => {
  const index = name.lastIndexOf('.')
  return index >= 0 ? name.slice(index + 1).toLowerCase() : ''
}

const isImageFile = (name: string) => {
  return ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg'].includes(fileExtension(name))
}

const isJsonFile = (name: string) => fileExtension(name) === 'json'
const isYamlFile = (name: string) => ['yaml', 'yml'].includes(fileExtension(name))

const formatPreviewContent = (file: FileInfo, content: string): string => {
  try {
    if (isJsonFile(file.name)) {
      return JSON.stringify(JSON.parse(content), null, 2)
    }
    if (isYamlFile(file.name)) {
      return yaml.dump(yaml.load(content), { lineWidth: -1, noRefs: true })
    }
  } catch {
    return content
  }
  return content
}

const cleanupPreviewUrl = () => {
  if (previewImageUrl.value) {
    URL.revokeObjectURL(previewImageUrl.value)
    previewImageUrl.value = ''
  }
}

const previewFile = async (file: FileInfo) => {
  if (file.isDir) return
  if (!canPreviewFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.preview || '当前容器文件预览不可用')
    return
  }
  const filePath = fileFullPath(file)
  previewingPath.value = filePath
  cleanupPreviewUrl()
  previewTitle.value = `预览 - ${filePath}`
  previewMeta.value = ''
  previewContent.value = ''
  previewKind.value = isImageFile(file.name) ? 'image' : 'text'
  try {
    if (isImageFile(file.name)) {
      const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/download', {
        params: {
          cluster_id: props.clusterId,
          namespace: props.namespace,
          podName: props.podName,
          containerName: props.containerName,
          path: filePath
        },
        headers: authHeaders(),
        responseType: 'blob',
        timeout: 120000
      })
      previewImageUrl.value = URL.createObjectURL(response.data)
      previewVisible.value = true
      return
    }

    const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/preview', {
      params: {
        clusterId: props.clusterId,
        namespace: props.namespace,
        podName: props.podName,
        containerName: props.containerName,
        path: filePath,
        maxBytes: maxEditBytes
      },
      headers: authHeaders(),
      timeout: 120000
    })
    const data = response.data.data || {}
    const content = String(data.content || '')
    previewContent.value = formatPreviewContent(file, content)
    previewMeta.value = `${formatSize(String(data.size || file.size || 0))}${data.truncated ? '，内容已截断' : ''}`
    previewVisible.value = true
  } catch (error: any) {
    const message = await extractErrorMessage(error, '预览失败')
    if (message) ElMessage.error(message)
  } finally {
    previewingPath.value = ''
  }
}

const editFile = async (file: FileInfo) => {
  if (file.isDir) return
  if (!canEditFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.edit || '当前容器文件编辑不可用')
    return
  }
  const filePath = fileFullPath(file)
  previewingPath.value = filePath
  try {
    const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/preview', {
      params: {
        clusterId: props.clusterId,
        namespace: props.namespace,
        podName: props.podName,
        containerName: props.containerName,
        path: filePath,
        maxBytes: maxEditBytes
      },
      headers: authHeaders(),
      timeout: 120000
    })
    const data = response.data.data || {}
    if (data.truncated) {
      ElMessage.warning('文件超过 1 MiB 在线编辑限制，已拒绝编辑')
      return
    }
    editPath.value = filePath
    editContent.value = String(data.content || '')
    editVisible.value = true
  } catch (error: any) {
    const message = await extractErrorMessage(error, '打开编辑器失败')
    if (message) ElMessage.error(message)
  } finally {
    previewingPath.value = ''
  }
}

const saveEdit = async () => {
  if (!editPath.value) return
  if (new Blob([editContent.value]).size > maxEditBytes) {
    ElMessage.warning('在线编辑内容不能超过 1 MiB')
    return
  }
  savingEdit.value = true
  try {
    await axios.post('/api/v1/plugins/kubernetes/pods/files/save', {
      ...fileWritePayload(editPath.value),
      content: editContent.value
    }, {
      headers: authHeaders(),
      timeout: 45000
    })
    ElMessage.success('保存成功')
    editVisible.value = false
    refreshAfterWrite()
  } catch (error: any) {
    const message = await extractErrorMessage(error, '保存失败')
    if (message) ElMessage.error(message)
  } finally {
    savingEdit.value = false
  }
}

const fileWritePayload = (path: string, targetPath = '', overwrite = false) => ({
  clusterId: props.clusterId,
  namespace: props.namespace,
  podName: props.podName,
  containerName: props.containerName,
  path,
  targetPath,
  overwrite
})

const promptEntryName = async (title: string, inputValue = '') => {
  try {
    const result = await ElMessageBox.prompt(title, '文件操作', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      inputValue,
      inputPlaceholder: '请输入名称',
      inputPattern: /^[^/\u0000-\u001f\u007f]+$/,
      inputErrorMessage: '名称不能为空，且不能包含 / 或控制字符'
    })
    return String(result.value || '').trim()
  } catch {
    return ''
  }
}

const createEntry = async (type: 'file' | 'directory') => {
  const allowed = type === 'file' ? canCreateFile.value : canCreateDirectory.value
  if (!allowed) {
    const reasonKey = type === 'file' ? 'createFile' : 'createDirectory'
    ElMessage.warning(capabilities.value?.disabledReasons?.[reasonKey] || '当前容器文件创建不可用')
    return
  }
  const name = await promptEntryName(type === 'file' ? '新建文件' : '新建目录')
  if (!name) return
  try {
    const url = type === 'file'
      ? '/api/v1/plugins/kubernetes/pods/files/create'
      : '/api/v1/plugins/kubernetes/pods/files/mkdir'
    await axios.post(url, fileWritePayload(currentPath.value, name), {
      headers: authHeaders(),
      timeout: 45000
    })
    ElMessage.success(type === 'file' ? '文件创建成功' : '目录创建成功')
    refreshAfterWrite()
  } catch (error: any) {
    const message = await extractErrorMessage(error, type === 'file' ? '文件创建失败' : '目录创建失败')
    if (message) ElMessage.error(message)
  }
}

const renameFile = async (file: FileInfo) => {
  if (!canRenameFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.rename || '当前容器文件重命名不可用')
    return
  }
  const newName = await promptEntryName(`重命名 ${file.name}`, file.name)
  if (!newName || newName === file.name) return
  const targetPath = joinPath(currentPath.value, newName)
  try {
    await axios.post('/api/v1/plugins/kubernetes/pods/files/rename', fileWritePayload(fileFullPath(file), targetPath), {
      headers: authHeaders(),
      timeout: 45000
    })
    ElMessage.success('重命名成功')
    refreshAfterWrite()
  } catch (error: any) {
    const message = await extractErrorMessage(error, '重命名失败')
    if (message) ElMessage.error(message)
  }
}

const deleteFile = async (file: FileInfo) => {
  if (!canDeleteFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.delete || '当前容器文件删除不可用')
    return
  }
  const filePath = fileFullPath(file)
  try {
    await ElMessageBox.confirm(
      file.isDir
        ? `确定删除空目录 "${file.name}" 吗？非空目录会被后端拒绝。`
        : `确定删除文件 "${file.name}" 吗？此操作不可恢复。`,
      '删除确认',
      {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
    await axios.delete('/api/v1/plugins/kubernetes/pods/files', {
      data: fileWritePayload(filePath),
      headers: authHeaders(),
      timeout: 45000
    })
    ElMessage.success('删除成功')
    refreshAfterWrite()
  } catch (error: any) {
    if (error === 'cancel') return
    const message = await extractErrorMessage(error, '删除失败')
    if (message) ElMessage.error(message)
  }
}

const handleFileAction = (command: string, file: FileInfo) => {
  if (command === 'preview') {
    previewFile(file)
  } else if (command === 'edit') {
    editFile(file)
  } else if (command === 'download') {
    downloadFile(file)
  } else if (command === 'rename') {
    renameFile(file)
  } else if (command === 'delete') {
    deleteFile(file)
  } else if (command === 'copy') {
    copyFilePath(file)
  }
}

const copyFilePath = (file: FileInfo) => {
  copyText(fileFullPath(file), '文件路径已复制')
}

const handleFileClick = (file: FileInfo) => {
  if (file.isDir) {
    if (!canListFiles.value) return
    // 进入目录
    const newPath = fileFullPath(file)
    currentPath.value = newPath
    pathInput.value = newPath
    loadFiles()
  } else {
    previewFile(file)
  }
}

const handleSelectionChange = (selection: FileInfo[]) => {
  selectedFiles.value = selection
}

const hideContextMenu = () => {
  contextMenu.value.visible = false
}

const handleRowContextMenu = (row: FileInfo, _column: unknown, event: MouseEvent) => {
  event.preventDefault()
  contextMenu.value = {
    visible: true,
    x: event.clientX,
    y: event.clientY,
    file: row
  }
}

const runContextAction = (command: string) => {
  const file = contextMenu.value.file
  hideContextMenu()
  if (!file) return
  if (command === 'open') {
    handleFileClick(file)
  } else if (command === 'download') {
    downloadFile(file)
  } else {
    handleFileAction(command, file)
  }
}

const batchDeleteFiles = async () => {
  if (!selectedFiles.value.length || !canDeleteFiles.value) return
  try {
    await ElMessageBox.confirm(
      `确定删除选中的 ${selectedFiles.value.length} 个条目吗？目录必须为空，否则会被后端拒绝。`,
      '批量删除确认',
      {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }

  let success = 0
  const failures: string[] = []
  for (const file of selectedFiles.value) {
    try {
      await axios.delete('/api/v1/plugins/kubernetes/pods/files', {
        data: fileWritePayload(fileFullPath(file)),
        headers: authHeaders(),
        timeout: 45000
      })
      success += 1
    } catch (error: any) {
      const message = await extractErrorMessage(error, '删除失败')
      failures.push(`${file.name}: ${message}`)
    }
  }
  if (failures.length) {
    ElMessage.warning(`批量删除完成：成功 ${success} 个，失败 ${failures.length} 个。${failures.slice(0, 3).join('；')}`)
  } else {
    ElMessage.success(`已删除 ${success} 个条目`)
  }
  refreshAfterWrite()
}

const batchDownloadFiles = async () => {
  if (!canDownloadFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.download || '当前容器文件下载不可用')
    return
  }
  const targets = selectedFiles.value.filter(file => !file.isDir)
  if (!targets.length) {
    ElMessage.warning('请选择至少一个文件，目录暂不支持批量下载')
    return
  }
  const zip = new JSZip()
  const token = localStorage.getItem('token')
  try {
    for (const file of targets) {
      const filePath = fileFullPath(file)
      const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/download', {
        params: {
          cluster_id: props.clusterId,
          namespace: props.namespace,
          podName: props.podName,
          containerName: props.containerName,
          path: filePath
        },
        headers: { Authorization: `Bearer ${token}` },
        responseType: 'blob',
        timeout: 120000
      })
      zip.file(filePath.replace(/^\/+/, '') || file.name, response.data)
    }
    const blob = await zip.generateAsync({ type: 'blob' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `${props.podName}-${props.containerName}-files.zip`
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
    ElMessage.success('批量下载已生成 zip')
  } catch (error: any) {
    const message = await extractErrorMessage(error, '批量下载失败')
    if (message) ElMessage.error(message)
  }
}

const downloadFile = async (file: FileInfo) => {
  if (!canDownloadFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.download || '当前容器文件下载不可用')
    return
  }
  try {
    const token = localStorage.getItem('token')
    const filePath = fileFullPath(file)

    // 标记该文件正在下载
    downloadingFiles.value[file.name] = true

    const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/download', {
      params: {
        cluster_id: props.clusterId,
        namespace: props.namespace,
        podName: props.podName,
        containerName: props.containerName,
        path: filePath
      },
      headers: { Authorization: `Bearer ${token}` },
      responseType: 'blob',
      timeout: 120000 // 120秒超时
    })

    // 创建下载链接
    const url = window.URL.createObjectURL(new Blob([response.data]))
    const link = document.createElement('a')
    link.href = url
    link.setAttribute('download', file.name)
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.URL.revokeObjectURL(url)

    ElMessage.success(`文件 ${file.name} 下载成功`)
  } catch (error: any) {
    const errorMsg = await extractErrorMessage(error, '下载文件失败')
    ElMessage.error(errorMsg)
  } finally {
    // 清除下载状态
    downloadingFiles.value[file.name] = false
  }
}

// 上传前处理
const beforeUpload = async (file: File) => {
  if (!canUploadFiles.value) {
    ElMessage.warning(capabilities.value?.disabledReasons?.upload || '当前容器文件上传不可用')
    return false
  }
  if (file.size > maxUploadBytes) {
    ElMessage.error('上传文件超过 100 MiB 限制')
    return false
  }
  uploadOverwrite.value = false
  const exists = files.value.some(item => item.name === file.name)
  if (exists) {
    try {
      await ElMessageBox.confirm(
        `${joinPath(currentPath.value, file.name)} 已存在，是否覆盖？`,
        '覆盖确认',
        {
          confirmButtonText: '覆盖',
          cancelButtonText: '取消',
          type: 'warning'
        }
      )
      uploadOverwrite.value = true
    } catch {
      return false
    }
  }
  uploadProgress.value = 0
  uploading.value = true
  return true
}

const handleUploadProgress = (event: any) => {
  const percent = Number(event?.percent || 0)
  uploadProgress.value = Math.max(0, Math.min(100, Math.round(percent)))
}

// 上传成功处理
const handleUploadSuccess = (response: any) => {
  uploading.value = false
  uploadProgress.value = 0
  uploadOverwrite.value = false

  if (response.code === 0) {
    ElMessage.success(response.msg || '文件上传成功')
    refreshAfterWrite()
  } else {
    ElMessage.error(response.msg || '文件上传失败')
  }
}

// 上传失败处理
const handleUploadError = (error: any) => {
  uploading.value = false
  uploadProgress.value = 0
  uploadOverwrite.value = false
  extractErrorMessage(error, '文件上传失败').then((message) => {
    if (message) ElMessage.error(message)
  })
}

const openBrowser = async () => {
  if (!props.clusterId) {
    ElMessage.error('集群ID未设置')
    return
  }
  treeSessionSeq += 1
  listRequestSeq += 1
  if (listAbortController) {
    listAbortController.abort()
    listAbortController = null
  }
  currentPath.value = '/'
  pathInput.value = '/'
  pathInputMode.value = false
  filterKeyword.value = ''
  selectedFiles.value = []
  files.value = []
  truncated.value = false
  capabilityError.value = ''
  browserError.value = null
  capabilities.value = null
  capabilitiesLoaded.value = false
  loading.value = false
  loadStoredPaths()

  const nextCaps = await loadCapabilities()
  if (nextCaps?.canList) {
    reloadTree()
    await loadFiles()
  }
}

const reopenBrowser = () => {
  openBrowser()
}

const handleClose = () => {
  if (listAbortController) {
    listAbortController.abort()
    listAbortController = null
  }
  capabilityRequestSeq += 1
  listRequestSeq += 1
  treeSessionSeq += 1
  dialogVisible.value = false
  currentPath.value = '/'
  pathInput.value = '/'
  pathInputMode.value = false
  filterKeyword.value = ''
  truncated.value = false
  capabilityError.value = ''
  browserError.value = null
  capabilities.value = null
  capabilitiesLoaded.value = false
  capabilitiesLoading.value = false
  loading.value = false
  uploadProgress.value = 0
  uploadOverwrite.value = false
  selectedFiles.value = []
  hideContextMenu()
  cleanupPreviewUrl()
  previewVisible.value = false
  editVisible.value = false
  editPath.value = ''
  editContent.value = ''
  files.value = []
}

// 监听 visible 变化，加载数据
watch(() => props.visible, (newVal) => {
  if (newVal) {
    openBrowser()
  }
})
</script>

<style scoped>
/* 对话框样式 - 简洁黑白风格 */
:deep(.el-dialog) {
  background: #fff;
  border: 1px solid #e0e0e0;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.1);
  display: flex;
  flex-direction: column;
  max-height: calc(100vh - 96px);
  overflow: hidden;
}

:deep(.el-dialog__header) {
  background: #fff;
  border-bottom: 1px solid #e0e0e0;
  padding: 16px 20px;
  border-radius: 8px 8px 0 0;
}

:deep(.el-dialog__title) {
  color: #000;
  font-size: 16px;
  font-weight: 600;
}

:deep(.el-dialog__headerbtn .el-dialog__close) {
  color: #909399;
  font-size: 18px;
}

:deep(.el-dialog__headerbtn .el-dialog__close:hover) {
  color: #000;
}

:deep(.el-dialog__body) {
  background: #fff;
  padding: 16px 20px 20px;
  color: #000;
  flex: 1;
  min-height: 0;
  overflow: hidden;
}

/* 加载容器 */
.loading-container {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: min(760px, calc(100vh - 190px));
  gap: 16px;
  font-size: 14px;
  color: #606266;
  background: #f5f5f5;
  border-radius: 8px;
}

.loading-container .el-icon {
  font-size: 32px;
  color: #409eff;
}

/* 文件浏览器容器 */
.file-browser {
  display: flex;
  flex-direction: column;
  height: min(780px, calc(100vh - 190px));
  min-height: 520px;
  padding: 0;
  overflow: hidden;
}

.browser-main {
  display: grid;
  grid-template-columns: 260px minmax(0, 1fr);
  gap: 12px;
  flex: 1;
  min-height: 0;
  overflow: hidden;
}

.directory-panel,
.content-panel {
  min-height: 0;
}

.directory-panel {
  display: flex;
  flex-direction: column;
  border: 1px solid #e0e0e0;
  border-radius: 8px;
  background: #fff;
  overflow: hidden;
}

.directory-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 40px;
  padding: 0 12px;
  border-bottom: 1px solid #e0e0e0;
  background: #f8fafc;
  color: #111827;
  font-size: 13px;
  font-weight: 600;
  flex-shrink: 0;
}

.directory-scroll {
  flex: 1;
  min-height: 0;
}

.directory-tree {
  padding: 8px 6px;
}

.directory-tree :deep(.el-tree-node__content) {
  height: 32px;
  border-radius: 4px;
}

.directory-tree :deep(.el-tree-node__content:hover),
.directory-tree :deep(.is-current > .el-tree-node__content) {
  background: #eef6ff;
}

.tree-node-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  color: #111827;
}

.tree-node-label span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.content-panel {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

/* 面包屑导航 */
.breadcrumb-container {
  margin-bottom: 12px;
  padding: 12px 16px;
  background: #f5f5f5;
  border: 1px solid #e0e0e0;
  border-radius: 6px;
  flex-shrink: 0;
}

.breadcrumb-top {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 28px;
}

.breadcrumb-container :deep(.el-breadcrumb) {
  flex: 1;
}

.breadcrumb-container :deep(.el-breadcrumb__item) {
  cursor: pointer;
  color: #606266;
  transition: color 0.2s;
}

.breadcrumb-container :deep(.el-breadcrumb__item:hover) {
  color: #000;
}

.breadcrumb-container :deep(.el-breadcrumb__item__inner) {
  cursor: pointer;
  font-weight: 500;
}

.breadcrumb-container :deep(.el-breadcrumb__item:last-child .el-breadcrumb__inner) {
  color: #000;
  font-weight: 600;
}

.current-path {
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 12px;
  color: #000;
  padding: 6px 12px;
  background: #fff;
  border: 1px solid #dcdfe6;
  border-radius: 4px;
  display: inline-block;
  margin-top: 8px;
  max-width: 100%;
  word-break: break-all;
}

.path-input {
  flex: 1;
  max-width: 720px;
}

.path-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-left: auto;
}

/* 工具栏 */
.toolbar {
  display: flex;
  gap: 10px;
  margin-bottom: 12px;
  align-items: center;
  flex-shrink: 0;
}

.toolbar-spacer {
  flex: 1;
}

.filter-input {
  width: 260px;
}

.limit-alert {
  margin-bottom: 12px;
  flex-shrink: 0;
}

.upload-progress {
  margin: 0 0 12px;
  flex-shrink: 0;
}

.toolbar :deep(.el-button) {
  background: #fff;
  border: 1px solid #dcdfe6;
  color: #606266;
  transition: all 0.2s;
}

.toolbar :deep(.el-button:hover) {
  border-color: #000;
  color: #000;
}

.toolbar :deep(.el-button:disabled) {
  background: #f5f5f5;
  border-color: #e0e0e0;
  color: #c0c4cc;
}

.toolbar :deep(.el-button--primary) {
  background: #000;
  border-color: #000;
  color: #fff;
}

.toolbar :deep(.el-button--primary:hover) {
  background: #333;
  border-color: #333;
}

/* 上传组件 */
.toolbar :deep(.el-upload) {
  display: inline-block;
}

/* 文件列表容器 */
.file-list-container {
  border: 1px solid #e0e0e0;
  border-radius: 8px;
  overflow: hidden;
  background: #fff;
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.file-table {
  width: 100%;
  flex: 1;
}

.browser-state-panel {
  flex: 1;
  min-height: 280px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 32px;
  text-align: center;
  color: #303133;
  background: #fff;
}

.browser-state-title {
  font-size: 16px;
  font-weight: 600;
  color: #111827;
}

.browser-state-description {
  max-width: 560px;
  line-height: 1.7;
  color: #606266;
}

.browser-state-detail {
  max-width: 640px;
  padding: 6px 10px;
  border-radius: 4px;
  background: #f5f7fa;
  color: #606266;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 12px;
  word-break: break-all;
}

.browser-state-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 4px;
}

.file-table :deep(.el-table__inner-wrapper) {
  height: 100%;
}

.file-table :deep(.el-scrollbar__view) {
  min-height: 100%;
}

.file-table :deep(.el-table__header-wrapper) {
  background: #f5f5f5;
  position: sticky;
  top: 0;
  z-index: 2;
}

.file-table :deep(.el-table__header th) {
  background: transparent;
  color: #000;
  font-weight: 600;
  border-bottom: 1px solid #e0e0e0;
  padding: 12px 12px;
}

.file-table :deep(.el-table__body tr) {
  background: #fff;
  transition: background-color 0.2s;
}

.file-table :deep(.el-table__body tr:hover) {
  background: #f5f5f5;
}

.file-table :deep(.el-table__body td) {
  border-bottom: 1px solid #f0f0f0;
  padding: 12px 12px;
  color: #000;
}

.file-table :deep(.el-table__empty-block) {
  background: transparent;
  color: #909399;
}

/* 文件图标 */
.file-icon {
  font-size: 18px;
}

.icon-directory {
  color: #000;
}

.icon-file {
  color: #909399;
}

.icon-link {
  color: #7c3aed;
}

/* 文件名样式 */
.file-name {
  cursor: pointer;
  word-break: break-all;
  transition: color 0.2s;
}

.file-name.directory {
  color: #000;
  font-weight: 600;
}

.file-name.directory:hover {
  color: #409eff;
  text-decoration: underline;
}

.link-target {
  color: #909399;
  margin-left: 6px;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 12px;
}

/* 权限代码 */
.permission-code {
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 12px;
  padding: 3px 8px;
  background: #f5f5f5;
  border: 1px solid #e0e0e0;
  border-radius: 3px;
  color: #606266;
}

/* 下载按钮 */
.file-table :deep(.el-button--primary.is-link) {
  color: #000;
}

.file-table :deep(.el-button--primary.is-link:hover) {
  color: #409eff;
}

.danger-action {
  color: #f56c6c;
}

.file-context-menu {
  position: fixed;
  z-index: 3000;
  min-width: 150px;
  padding: 6px;
  background: #fff;
  border: 1px solid #dcdfe6;
  border-radius: 6px;
  box-shadow: 0 8px 24px rgba(15, 23, 42, 0.16);
}

.file-context-menu button {
  display: block;
  width: 100%;
  padding: 8px 10px;
  border: 0;
  background: transparent;
  color: #111827;
  text-align: left;
  border-radius: 4px;
  cursor: pointer;
}

.file-context-menu button:hover {
  background: #f3f4f6;
}

.file-context-menu button:disabled {
  color: #c0c4cc;
  cursor: not-allowed;
}

.file-context-menu button.danger {
  color: #f56c6c;
}

.text-preview-shell,
.image-preview-shell {
  max-height: min(720px, calc(100vh - 220px));
  overflow: auto;
}

.text-preview-shell pre {
  min-height: 420px;
  margin: 0;
  padding: 16px;
  background: #111827;
  color: #f8fafc;
  border-radius: 6px;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-wrap;
  word-break: break-word;
}

.preview-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
  color: #606266;
  font-size: 12px;
}

.image-preview-shell {
  display: flex;
  align-items: center;
  justify-content: center;
  background: #f8fafc;
  border-radius: 6px;
  padding: 16px;
}

.image-preview-shell img {
  max-width: 100%;
  max-height: min(680px, calc(100vh - 260px));
  object-fit: contain;
}

.file-edit-dialog :deep(.el-alert) {
  margin-bottom: 12px;
}

.file-edit-textarea :deep(.el-textarea__inner) {
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.55;
}

/* 空状态 */
.not-applicable {
  color: #c0c4cc;
}

/* Empty 组件样式 */
.file-list-container :deep(.el-empty) {
  padding: 40px 20px;
}

.file-list-container :deep(.el-empty__description p) {
  color: #909399;
}

@media (max-width: 960px) {
  .file-browser {
    height: min(820px, calc(100vh - 160px));
  }

  .browser-main {
    grid-template-columns: 1fr;
  }

  .directory-panel {
    max-height: 190px;
  }

  .toolbar {
    flex-wrap: wrap;
  }

  .filter-input {
    width: 100%;
  }
}

/* Dialog 关闭按钮 */
:deep(.el-dialog__footer) {
  border-top: 1px solid #e0e0e0;
  background: #f5f5f5;
}
</style>
