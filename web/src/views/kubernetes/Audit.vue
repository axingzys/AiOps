<template>
  <div class="audit-container">
    <!-- 页面标题和操作按钮 -->
    <KubernetesPageHeader title="终端审计" description="查看用户终端操作记录和会话回放" :icon="Monitor">
      <template #actions>
        <el-button class="black-button" @click="loadSessions">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </template>
    </KubernetesPageHeader>

    <!-- 搜索栏 -->
    <div class="search-bar k8s-page-toolbar">
      <el-input
        v-model="searchTarget"
        placeholder="搜索节点、Pod 或用户"
        clearable
        class="search-input"
        @input="handleSearch"
      >
        <template #prefix>
          <el-icon class="search-icon"><Search /></el-icon>
        </template>
      </el-input>
    </div>

    <!-- 终端会话列表 -->
    <div class="table-wrapper">
      <el-table
        :data="paginatedSessions"
        v-loading="loading"
        class="modern-table"
        size="default"
      >
        <el-table-column label="ID" prop="id" width="80" align="center">
          <template #default="{ row }">
            <span class="id-text">#{{ row.id }}</span>
          </template>
        </el-table-column>

        <el-table-column label="集群" prop="clusterName" min-width="150">
          <template #default="{ row }">
            <div class="cluster-cell">
              <el-icon class="cluster-icon"><Platform /></el-icon>
              <span>{{ row.clusterName }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="命名空间" prop="namespace" width="150">
          <template #default="{ row }">{{ row.targetType === 'node' ? '—' : row.namespace }}</template>
        </el-table-column>

        <el-table-column label="终端目标" min-width="220">
          <template #default="{ row }">
            <div class="pod-cell">
              <el-icon class="pod-icon"><component :is="row.targetType === 'node' ? Monitor : Box" /></el-icon>
              <el-tag size="small" type="info">{{ row.targetType === 'node' ? '节点' : 'Pod' }}</el-tag>
              <span class="pod-name">{{ terminalTargetName(row) }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="Container" prop="containerName" width="150">
          <template #default="{ row }">
            <el-tag v-if="row.targetType !== 'node'" size="small" type="info">{{ row.containerName }}</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>

        <el-table-column label="用户" prop="username" width="120">
          <template #default="{ row }">
            <div class="user-cell">
              <el-icon class="user-icon"><User /></el-icon>
              <span>{{ row.username }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="时长" prop="duration" width="100" align="center">
          <template #default="{ row }">
            <span class="duration-text">{{ formatDuration(row.duration) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="创建时间" prop="createdAt" width="180">
          <template #default="{ row }">
            {{ formatTime(row.createdAt) }}
          </template>
        </el-table-column>

        <el-table-column label="录制状态" width="110">
          <template #default="{ row }">
            <el-tag v-if="row.status === 'recording'" size="small" type="info">录制中</el-tag>
            <el-tag v-else-if="row.status === 'failed'" size="small" type="warning">未完整</el-tag>
            <span v-else>已完成</span>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="120" fixed="right" align="center">
          <template #default="{ row }">
            <div class="action-buttons">
              <el-tooltip content="播放" placement="top">
                <el-button link class="action-btn" :disabled="row.status === 'recording'" @click="handlePlay(row)">
                  <el-icon :size="18"><VideoPlay /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="filteredSessions.length"
          layout="total, sizes, prev, pager, next"
        />
      </div>
    </div>

    <!-- 播放弹窗 -->
    <el-dialog
      v-model="playDialogVisible"
      :title="`终端回放 - ${selectedSession ? terminalTargetName(selectedSession) : ''}`"
      width="min(1500px, 92vw)"
      class="play-dialog"
      @close="handleClosePlay"
    >
      <div class="play-container">
        <div class="play-info">
          <div class="info-item">
            <span class="info-label">集群:</span>
            <span class="info-value">{{ selectedSession?.clusterName || '-' }}</span>
          </div>
          <div v-if="selectedSession?.targetType !== 'node'" class="info-item">
            <span class="info-label">命名空间</span>
            <span class="info-value">{{ selectedSession?.namespace }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">{{ selectedSession?.targetType === 'node' ? '节点' : 'Pod' }}</span>
            <span class="info-value">{{ selectedSession ? terminalTargetName(selectedSession) : '—' }}</span>
          </div>
          <div v-if="selectedSession?.targetType !== 'node'" class="info-item">
            <span class="info-label">容器</span>
            <span class="info-value">{{ selectedSession?.containerName }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">用户:</span>
            <span class="info-value">{{ selectedSession?.username }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">时长:</span>
            <span class="info-value">{{ selectedSession ? formatDuration(selectedSession.duration) : '-' }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">大小:</span>
            <span class="info-value">{{ selectedSession ? formatFileSize(selectedSession.fileSize) : '-' }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">时间:</span>
            <span class="info-value">{{ selectedSession ? formatTime(selectedSession.createdAt) : '' }}</span>
          </div>
        </div>
        <div class="player-wrapper" v-if="playDialogVisible">
          <AsciinemaPlayer
            v-if="recordingUrl"
            :src="recordingUrl"
            :cols="120"
            :rows="32"
            height="100%"
            min-height="460px"
            fit="both"
            terminal-font-size="16px"
            :autoplay="true"
            :preload="true"
          />
        </div>
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { ref, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Search,
  Refresh,
  Platform,
  Box,
  User,
  VideoPlay,
  Monitor
} from '@element-plus/icons-vue'
import request from '@/utils/request'
import axios from 'axios'
import AsciinemaPlayer from '@/components/AsciinemaPlayer.vue'

interface TerminalSession {
  id: number
  clusterId: number
  clusterName: string
  targetType?: 'pod' | 'node'
  nodeName?: string
  status?: 'recording' | 'completed' | 'failed'
  namespace: string
  podName: string
  containerName: string
  userId: number
  username: string
  duration: number
  fileSize: number
  createdAt: string
}

const loading = ref(false)
const sessionList = ref<TerminalSession[]>([])

// 搜索
const searchTarget = ref('')
const terminalTargetName = (row: TerminalSession) => row.targetType === 'node' ? row.nodeName || '—' : row.podName

// 分页
const currentPage = ref(1)
const pageSize = ref(10)
useKubernetesPreferences({ page: 'audit', fields: { searchPod: preferenceField(searchTarget, { session: true }), pageSize: preferenceField(pageSize, { validate: value => Number.isInteger(value) && value > 0 && value <= 1000 }) }, onReset: () => { currentPage.value = 1 } })

// 播放弹窗
const playDialogVisible = ref(false)
const selectedSession = ref<TerminalSession | null>(null)
const recordingUrl = ref('')

// 过滤后的列表
const filteredSessions = computed(() => {
  const text = searchTarget.value.trim().toLowerCase()
  if (!text) return sessionList.value
  return sessionList.value.filter(session =>
    [terminalTargetName(session), session.username].some(value => value.toLowerCase().includes(text))
  )
})

// 分页后的列表
const paginatedSessions = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  const end = start + pageSize.value
  return filteredSessions.value.slice(start, end)
})

// 格式化时长
const formatDuration = (seconds: number) => {
  if (!seconds) return '-'
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const s = seconds % 60

  if (h > 0) {
    return `${h}h ${m}m ${s}s`
  }
  if (m > 0) {
    return `${m}m ${s}s`
  }
  return `${s}s`
}

// 格式化文件大小
const formatFileSize = (bytes: number) => {
  if (!bytes) return '-'
  const units = ['B', 'KB', 'MB', 'GB']
  let size = bytes
  let unitIndex = 0

  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024
    unitIndex++
  }

  return `${size.toFixed(1)} ${units[unitIndex]}`
}

// 格式化时间
const formatTime = (timeStr: string) => {
  if (!timeStr) return '-'
  const date = new Date(timeStr)
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit'
  })
}

// 加载会话列表
const loadSessions = async () => {
  loading.value = true
  try {
    const response = await request.get(`/api/v1/plugins/kubernetes/terminal/sessions`)
    // 响应拦截器已经返回了 res.data，所以 response 直接就是数组
    sessionList.value = response || []
  } catch (error: any) {
    sessionList.value = []
    // 如果是404或空列表，显示友好的提示
    if (error.response?.status === 404 || error.response?.data?.data?.length === 0) {
      ElMessage.info('暂无终端会话记录')
    } else {
      ElMessage.error('获取终端会话列表失败')
    }
  } finally {
    loading.value = false
  }
}

// 处理搜索
const handleSearch = () => {
  currentPage.value = 1
}

// 播放会话
const handlePlay = async (row: TerminalSession) => {
  selectedSession.value = row

  try {
    // 使用原生 axios 获取录制文件，因为后端直接返回文件内容（不是标准响应格式）
    const token = localStorage.getItem('token')
    const response = await axios.get<Blob>(`/api/v1/plugins/kubernetes/terminal/sessions/${row.id}/play`, {
      headers: {
        Authorization: `Bearer ${token}`
      },
      responseType: 'blob'
    })

    if (recordingUrl.value) URL.revokeObjectURL(recordingUrl.value)
    recordingUrl.value = URL.createObjectURL(response.data)

    playDialogVisible.value = true
  } catch (error: any) {
    ElMessage.error('获取录制文件失败')
  }
}

// 关闭播放弹窗
const handleClosePlay = () => {
  if (recordingUrl.value) {
    URL.revokeObjectURL(recordingUrl.value)
    recordingUrl.value = ''
  }
  selectedSession.value = null
}

onMounted(() => {
  loadSessions()
})
</script>

<style scoped>
.audit-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */






.black-button {
  background-color: #000000 !important;
  color: #ffffff !important;
  border-color: #000000 !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 500;
}

.black-button:hover {
  background-color: #333333 !important;
  border-color: #333333 !important;
}

/* 搜索栏 */
.search-bar {
  margin-bottom: 16px;
  padding: 12px 16px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  gap: 16px;
}

.search-input {
  width: 320px;
}

.search-icon {
  color: #d4af37;
}

/* 表格容器 */
.table-wrapper {
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.modern-table {
  width: 100%;
}

.modern-table :deep(.el-table__body-wrapper) {
  border-radius: 0 0 12px 12px;
}

.modern-table :deep(.el-table__row) {
  transition: background-color 0.2s ease;
  height: 56px !important;
}

.modern-table :deep(.el-table__row td) {
  height: 56px !important;
}

.modern-table :deep(.el-table__row:hover) {
  background-color: #f8fafc !important;
}

.id-text {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  color: #909399;
}

.cluster-cell, .pod-cell, .user-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cluster-icon, .pod-icon, .user-icon {
  color: #d4af37;
  font-size: 16px;
}

.pod-name {
  font-weight: 600;
  color: #d4af37;
}

.duration-text {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 13px;
  color: #606266;
}

/* 操作按钮 */
.action-buttons {
  display: flex;
  gap: 4px;
  justify-content: center;
}

.action-btn {
  color: #d4af37;
  padding: 4px;
}

.action-btn:hover {
  color: #bfa13f;
}

.action-btn.danger {
  color: #f56c6c;
}

.action-btn.danger:hover {
  color: #f78989;
}

/* 分页 */
.pagination-wrapper {
  display: flex;
  justify-content: flex-end;
  padding: 16px 20px;
  background: #fff;
  border-top: 1px solid #f0f0f0;
}

/* 播放弹窗 */
.play-dialog :deep(.el-dialog__header) {
  background: linear-gradient(135deg, #000000 0%, #1a1a1a 100%);
  color: #d4af37;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
}

.play-dialog :deep(.el-dialog__title) {
  color: #d4af37;
  font-size: 16px;
  font-weight: 600;
}

.play-dialog :deep(.el-dialog__body) {
  padding: 16px 20px 20px;
  background-color: #ffffff;
  max-height: calc(100vh - 96px);
  overflow: hidden;
}

.play-container {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-height: calc(100vh - 136px);
  min-height: 0;
}

.play-info {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 16px;
  padding: 10px 12px;
  background: #f8fafc;
  border-radius: 8px;
  border: 1px solid #e4e7ed;
  flex-shrink: 0;
}

.info-item {
  display: flex;
  gap: 6px;
  align-items: center;
}

.info-label {
  color: #667085;
  font-weight: 600;
  font-size: 12px;
  min-width: auto;
}

.info-value {
  color: #111827;
  font-size: 12px;
  font-weight: 500;
}

.player-wrapper {
  background: #000;
  border-radius: 8px;
  border: 1px solid #273244;
  overflow: hidden;
  height: min(740px, 72vh);
  min-height: 460px;
  flex-shrink: 1;
}
</style>
