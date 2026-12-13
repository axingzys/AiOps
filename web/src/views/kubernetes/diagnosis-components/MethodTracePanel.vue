<template>
  <div class="method-trace-panel">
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
              :disabled="tracing"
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
              :disabled="tracing"
            >
              <template #prefix>
                <el-icon><Promotion /></el-icon>
              </template>
            </el-input>
          </div>
        </div>
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">条件表达式</span>
            <el-input
              v-model="condition"
              placeholder="OGNL 条件表达式 (可选, 如: params[0]>100)"
              style="width: 300px"
              size="default"
              clearable
              :disabled="tracing"
            >
              <template #prefix>
                <el-icon><Filter /></el-icon>
              </template>
            </el-input>
          </div>
          <div class="input-group">
            <span class="input-label">最大调用次数</span>
            <el-input-number
              v-model="maxCount"
              :min="1"
              :max="100"
              size="default"
              :disabled="tracing"
              style="width: 120px"
            />
          </div>
          <el-checkbox v-model="skipJDKMethod" :disabled="tracing">
            跳过JDK方法
          </el-checkbox>
        </div>
        <div class="toolbar-row actions">
          <el-button
            type="primary"
            @click="startTrace"
            :loading="starting"
            :disabled="tracing || !classPattern || !methodPattern"
          >
            <el-icon><VideoPlay /></el-icon>
            {{ starting ? '启动中...' : '开始追踪' }}
          </el-button>
          <el-button
            @click="stopTrace"
            :disabled="!tracing && !starting"
            type="danger"
          >
            <el-icon><VideoPause /></el-icon> 停止追踪
          </el-button>
          <el-button @click="clearOutput">
            <el-icon><Delete /></el-icon> 清空输出
          </el-button>
          <el-divider direction="vertical" />
          <el-tag v-if="tracing" type="success" effect="dark">
            <el-icon class="is-loading"><Loading /></el-icon>
            追踪中...
          </el-tag>
          <el-tag v-else type="info">未追踪</el-tag>
          <span class="trace-count" v-if="traceCount > 0">
            已捕获: {{ traceCount }} 次调用
          </span>
        </div>
      </div>

      <!-- 使用说明 -->
      <el-collapse v-model="showHelp" class="help-collapse">
        <el-collapse-item title="使用说明" name="help">
          <div class="help-content">
            <p><strong>trace 命令</strong> 可以追踪方法的调用路径和耗时，帮助分析性能问题。</p>
            <ul>
              <li><strong>类名</strong>: 支持通配符 * 匹配，如 <code>com.example.*</code> 或完整类名</li>
              <li><strong>方法名</strong>: 支持通配符 * 匹配，如 <code>get*</code> 或 <code>*</code></li>
              <li><strong>条件表达式</strong>: OGNL 表达式，如 <code>params[0]>100</code> 表示第一个参数大于100时才追踪</li>
              <li><strong>跳过JDK方法</strong>: 勾选后不追踪 JDK 内部方法调用，输出更简洁</li>
            </ul>
            <p class="tip">提示: 追踪高频方法时建议设置条件表达式或减少最大调用次数，避免影响应用性能。</p>
          </div>
        </el-collapse-item>
      </el-collapse>

      <!-- 追踪输出 -->
      <div class="output-section">
        <div class="section-header">
          <span>追踪输出</span>
          <span class="output-info">
            <el-tag size="small" type="info">{{ outputLineCount }} 行</el-tag>
          </span>
        </div>
        <div class="trace-output" ref="outputRef">
          <div v-if="!rawOutput && !tracing" class="empty-output">
            <el-empty description="等待追踪结果...">
              <template #image>
                <el-icon :size="40" color="#c0c4cc"><Search /></el-icon>
              </template>
            </el-empty>
          </div>
          <pre v-else>{{ cleanOutput }}</pre>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import { Connection, VideoPlay, VideoPause, Delete, Folder, Promotion, Filter, Search, Loading } from '@element-plus/icons-vue'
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
const condition = ref('')
const maxCount = ref(100)
const skipJDKMethod = ref(true)

// 状态
const command = useArthasCommand(props, 'trace')
const tracing = command.running
const starting = command.starting
const traceCount = command.count
const showHelp = ref<string[]>([])
const rawOutput = command.rawOutput
const outputRef = ref<HTMLElement | null>(null)

const cleanOutput = command.cleanOutput
const outputLineCount = computed(() => rawOutput.value.split('\n').length)

const startTrace = () => command.start({ classPattern: classPattern.value, methodPattern: methodPattern.value, condition: condition.value, maxCount: maxCount.value, skipJDKMethod: skipJDKMethod.value })
const stopTrace = command.stop
const clearOutput = command.clear

// 滚动到底部
const scrollToBottom = async () => {
  await nextTick()
  if (outputRef.value) {
    outputRef.value.scrollTop = outputRef.value.scrollHeight
  }
}

watch(rawOutput, scrollToBottom)
</script>

<style scoped>
.method-trace-panel {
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

.trace-count {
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

.help-content ul {
  margin: 8px 0;
  padding-left: 20px;
}

.help-content code {
  background: #f0f0f0;
  padding: 2px 6px;
  border-radius: 3px;
  font-family: 'Consolas', 'Monaco', monospace;
  font-size: 12px;
  color: #e6a23c;
}

.help-content .tip {
  background: #fdf6ec;
  padding: 8px 12px;
  border-radius: 4px;
  border-left: 3px solid #e6a23c;
  margin-top: 12px;
}

/* 输出区域 */
.output-section {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  overflow: hidden;
  flex: 1;
  display: flex;
  flex-direction: column;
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

.output-info {
  display: flex;
  gap: 8px;
  align-items: center;
}

.trace-output {
  flex: 1;
  overflow: auto;
  min-height: 300px;
  max-height: 500px;
}

.trace-output pre {
  margin: 0;
  padding: 16px;
  background: #1e1e1e;
  color: #d4d4d4;
  font-family: 'Consolas', 'Monaco', 'Menlo', monospace;
  font-size: 13px;
  line-height: 1.6;
  min-height: 100%;
  white-space: pre-wrap;
  word-break: break-all;
}

.empty-output {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 200px;
  background: #fafafa;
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
