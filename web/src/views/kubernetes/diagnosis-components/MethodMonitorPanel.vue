<template>
  <div class="method-monitor-panel">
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
            <span class="input-label">类名</span>
            <el-input
              v-model="classPattern"
              placeholder="类名表达式 (如: com.example.service.*)"
              style="width: 300px"
              size="default"
              clearable
              :disabled="monitoring"
            >
              <template #prefix>
                <el-icon><Folder /></el-icon>
              </template>
            </el-input>
          </div>
          <div class="input-group">
            <span class="input-label">方法名</span>
            <el-input
              v-model="methodPattern"
              placeholder="方法名 (如: doSomething)"
              style="width: 200px"
              size="default"
              clearable
              :disabled="monitoring"
            >
              <template #prefix>
                <el-icon><Promotion /></el-icon>
              </template>
            </el-input>
          </div>
        </div>
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">统计周期</span>
            <el-input-number
              v-model="interval"
              :min="1"
              :max="60"
              size="default"
              :disabled="monitoring"
              style="width: 120px"
            />
            <span class="input-suffix">秒</span>
          </div>
          <div class="input-group">
            <span class="input-label">最大周期数</span>
            <el-input-number
              v-model="maxCycles"
              :min="1"
              :max="100"
              size="default"
              :disabled="monitoring"
              style="width: 120px"
            />
          </div>
          <div class="input-group">
            <span class="input-label">条件表达式</span>
            <el-input
              v-model="condition"
              placeholder="OGNL 条件 (可选)"
              style="width: 200px"
              size="default"
              clearable
              :disabled="monitoring"
            >
              <template #prefix>
                <el-icon><Filter /></el-icon>
              </template>
            </el-input>
          </div>
        </div>
        <div class="toolbar-row actions">
          <el-button
            type="primary"
            @click="startMonitor"
            :loading="starting"
            :disabled="monitoring || !classPattern || !methodPattern"
          >
            <el-icon><VideoPlay /></el-icon>
            {{ starting ? '启动中...' : '开始监控' }}
          </el-button>
          <el-button
            @click="stopMonitor"
            :disabled="!monitoring && !starting"
            type="danger"
          >
            <el-icon><VideoPause /></el-icon> 停止监控
          </el-button>
          <el-button @click="clearData">
            <el-icon><Delete /></el-icon> 清空数据
          </el-button>
          <el-divider direction="vertical" />
          <el-tag v-if="monitoring" type="success" effect="dark">
            <el-icon class="is-loading"><Loading /></el-icon>
            监控中...
          </el-tag>
          <el-tag v-else type="info">未监控</el-tag>
          <span class="cycle-count" v-if="monitorData.length > 0">
            已统计: {{ monitorData.length }} 个周期
          </span>
        </div>
      </div>

      <!-- 使用说明 -->
      <el-collapse v-model="showHelp" class="help-collapse">
        <el-collapse-item title="使用说明" name="help">
          <div class="help-content">
            <p><strong>monitor 命令</strong> 可以监控方法的执行统计信息，包括调用次数、成功率、平均响应时间等。</p>
            <ul>
              <li><strong>统计周期</strong>: 每隔多少秒输出一次统计结果</li>
              <li><strong>最大周期数</strong>: 统计多少个周期后自动停止</li>
              <li><strong>条件表达式</strong>: OGNL 表达式，只统计满足条件的调用</li>
            </ul>
            <div class="help-section">
              <h4>统计指标说明</h4>
              <ul>
                <li><strong>调用次数</strong>: 该周期内方法被调用的总次数</li>
                <li><strong>成功</strong>: 正常返回的次数</li>
                <li><strong>失败</strong>: 抛出异常的次数</li>
                <li><strong>平均RT</strong>: 平均响应时间 (毫秒)</li>
                <li><strong>RT范围</strong>: 最小/最大响应时间</li>
              </ul>
            </div>
            <p class="tip">提示: 监控高频调用的方法时，建议适当增大统计周期，减少输出频率。</p>
          </div>
        </el-collapse-item>
      </el-collapse>

      <!-- 统计数据表格 -->
      <div class="data-section">
        <div class="section-header">
          <span>监控数据</span>
          <span class="data-info">
            <el-tag size="small" type="info">{{ monitorData.length }} 条记录</el-tag>
          </span>
        </div>
        <el-table
          :data="monitorData"
          border
          stripe
          max-height="400"
          v-loading="starting"
          empty-text="等待监控数据..."
          class="monitor-table"
        >
          <el-table-column prop="timestamp" label="时间" width="180" fixed>
            <template #default="{ row }">
              <span class="timestamp">{{ row.timestamp }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="class" label="类名" min-width="250" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="class-name">{{ row.class }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="method" label="方法名" width="150" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="method-name">{{ row.method }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="total" label="调用次数" width="100" align="center">
            <template #default="{ row }">
              <span class="total-count">{{ row.total }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="success" label="成功" width="80" align="center">
            <template #default="{ row }">
              <span class="success-count">{{ row.success }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="fail" label="失败" width="80" align="center">
            <template #default="{ row }">
              <span :class="['fail-count', { 'has-fail': row.fail > 0 }]">{{ row.fail }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="failRate" label="失败率" width="90" align="center">
            <template #default="{ row }">
              <el-tag :type="getFailRateType(row.failRate)" size="small">{{ row.failRate }}%</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="avgRt" label="平均RT(ms)" width="110" align="center">
            <template #default="{ row }">
              <span :class="['avg-rt', { 'slow': row.avgRt > 1000 }]">{{ row.avgRt }}</span>
            </template>
          </el-table-column>
          <el-table-column label="RT范围(ms)" width="140" align="center">
            <template #default="{ row }">
              <span class="rt-range">{{ row.minRt == null ? '—' : row.minRt }} ~ {{ row.maxRt == null ? '—' : row.maxRt }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <!-- 原始输出 -->
      <el-collapse v-model="showRawOutput" class="raw-output-collapse">
        <el-collapse-item title="原始输出" name="raw">
          <div class="raw-output">
            <pre>{{ cleanOutput }}</pre>
          </div>
        </el-collapse-item>
      </el-collapse>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import { Connection, VideoPlay, VideoPause, Delete, Folder, Promotion, Filter, Loading } from '@element-plus/icons-vue'
import { useArthasCommand } from './composables/useArthasCommand'

const props = defineProps<{
  clusterId: number | null
  namespace: string
  pod: string
  container: string
  processId: string
  podUid?: string
  attached: boolean
}>()

// 表单数据
const classPattern = ref('')
const methodPattern = ref('')
const interval = ref(5)
const maxCycles = ref(20)
const condition = ref('')

// 状态
const command = useArthasCommand(props, 'monitor')
const monitoring = command.running
const starting = command.starting
const showHelp = ref<string[]>([])
const showRawOutput = ref<string[]>([])
const rawOutput = command.rawOutput

const monitorData = command.records

const cleanOutput = command.cleanOutput

// 获取失败率标签类型
const getFailRateType = (rate: string): string => {
  const rateNum = parseFloat(rate)
  if (rateNum === 0) return 'success'
  if (rateNum < 5) return 'warning'
  return 'danger'
}

const startMonitor = () => command.start({ classPattern: classPattern.value, methodPattern: methodPattern.value, condition: condition.value, interval: interval.value, maxCycles: maxCycles.value, maxCount: maxCycles.value })
const stopMonitor = command.stop
const clearData = command.clear

</script>

<style scoped>
.method-monitor-panel {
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
  background: #f8f9fa;
  border-radius: 8px;
  padding: 16px;
  border: 1px solid #e9ecef;
}

.toolbar-row {
  display: flex;
  gap: 16px;
  align-items: center;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.toolbar-row:last-child {
  margin-bottom: 0;
}

.toolbar-row.actions {
  padding-top: 12px;
  border-top: 1px solid #e9ecef;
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
  font-weight: 500;
}

.input-suffix {
  font-size: 13px;
  color: #909399;
}

.cycle-count {
  font-size: 13px;
  color: #67c23a;
  font-weight: 500;
  margin-left: 8px;
}

/* 帮助折叠面板 */
.help-collapse {
  border: 1px solid #e4e7ed;
  border-radius: 6px;
}

.help-collapse :deep(.el-collapse-item__header) {
  padding: 0 16px;
  font-size: 13px;
  color: #606266;
}

.help-content {
  padding: 0 8px;
  font-size: 13px;
  color: #606266;
  line-height: 1.8;
}

.help-section {
  margin: 12px 0;
  padding: 12px;
  background: #f5f7fa;
  border-radius: 4px;
}

.help-section h4 {
  margin: 0 0 8px 0;
  font-size: 13px;
  color: #303133;
}

.help-content ul {
  margin: 8px 0;
  padding-left: 20px;
}

.help-content .tip {
  background: #fdf6ec;
  padding: 8px 12px;
  border-radius: 4px;
  border-left: 3px solid #e6a23c;
  margin-top: 12px;
}

/* 数据区域 */
.data-section {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 8px;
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

.data-info {
  display: flex;
  gap: 8px;
  align-items: center;
}

/* 表格样式 */
.monitor-table {
  font-size: 13px;
}

.timestamp {
  font-family: 'Consolas', 'Monaco', monospace;
  color: #909399;
  font-size: 12px;
}

.class-name {
  font-family: 'Consolas', 'Monaco', monospace;
  color: #606266;
  font-size: 12px;
}

.method-name {
  font-family: 'Consolas', 'Monaco', monospace;
  color: #409eff;
  font-weight: 500;
}

.total-count {
  font-weight: 600;
  color: #303133;
}

.success-count {
  color: #67c23a;
  font-weight: 500;
}

.fail-count {
  color: #909399;
  font-weight: 500;
}

.fail-count.has-fail {
  color: #f56c6c;
}

.avg-rt {
  font-weight: 500;
  color: #303133;
}

.avg-rt.slow {
  color: #e6a23c;
}

.rt-range {
  font-size: 12px;
  color: #909399;
}

/* 原始输出折叠面板 */
.raw-output-collapse {
  border: 1px solid #e4e7ed;
  border-radius: 6px;
}

.raw-output-collapse :deep(.el-collapse-item__header) {
  padding: 0 16px;
  font-size: 13px;
  color: #909399;
}

.raw-output {
  max-height: 300px;
  overflow: auto;
}

.raw-output pre {
  margin: 0;
  padding: 12px;
  background: #1e1e1e;
  color: #d4d4d4;
  font-family: 'Consolas', 'Monaco', monospace;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
}

/* 加载动画 */
.is-loading {
  animation: rotating 1s linear infinite;
}

@keyframes rotating {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

/* 响应式 */
@media (max-width: 992px) {
  .toolbar-row {
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
  }

  .input-group {
    width: 100%;
  }

  .input-group :deep(.el-input) {
    width: 100% !important;
  }
}
</style>
