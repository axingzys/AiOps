<template>
  <div class="method-watch-panel">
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
              :disabled="watching"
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
              :disabled="watching"
            >
              <template #prefix>
                <el-icon><Promotion /></el-icon>
              </template>
            </el-input>
          </div>
        </div>
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">监测点</span>
            <el-checkbox-group v-model="watchPoints" :disabled="watching">
              <el-checkbox value="-b">方法入口 (before)</el-checkbox>
              <el-checkbox value="-e">方法异常 (exception)</el-checkbox>
              <el-checkbox value="-s">方法返回 (return)</el-checkbox>
              <el-checkbox value="-f">方法结束 (finish)</el-checkbox>
            </el-checkbox-group>
          </div>
        </div>
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">观察表达式</span>
            <el-input
              v-model="expression"
              placeholder="OGNL 表达式 (如: {params, returnObj, throwExp})"
              style="width: 350px"
              size="default"
              clearable
              :disabled="watching"
            >
              <template #prefix>
                <el-icon><View /></el-icon>
              </template>
            </el-input>
          </div>
          <div class="input-group">
            <span class="input-label">条件表达式</span>
            <el-input
              v-model="condition"
              placeholder="条件 (如: params[0]>100)"
              style="width: 200px"
              size="default"
              clearable
              :disabled="watching"
            >
              <template #prefix>
                <el-icon><Filter /></el-icon>
              </template>
            </el-input>
          </div>
        </div>
        <div class="toolbar-row">
          <div class="input-group">
            <span class="input-label">最大次数</span>
            <el-input-number
              v-model="maxCount"
              :min="1"
              :max="100"
              size="default"
              :disabled="watching"
              style="width: 120px"
            />
          </div>
          <div class="input-group">
            <span class="input-label">展开层数</span>
            <el-input-number
              v-model="expandLevel"
              :min="1"
              :max="4"
              size="default"
              :disabled="watching"
              style="width: 100px"
            />
          </div>
          <el-checkbox v-model="sizeLimit" :disabled="watching">
            限制单次结果大小（64 KiB）
          </el-checkbox>
        </div>
        <div class="toolbar-row actions">
          <el-button
            type="primary"
            @click="startWatch"
            :loading="starting"
            :disabled="watching || !classPattern || !methodPattern"
          >
            <el-icon><VideoPlay /></el-icon>
            {{ starting ? '启动中...' : '开始监测' }}
          </el-button>
          <el-button
            @click="stopWatch"
            :disabled="!watching && !starting"
            type="danger"
          >
            <el-icon><VideoPause /></el-icon> 停止监测
          </el-button>
          <el-button @click="clearOutput">
            <el-icon><Delete /></el-icon> 清空输出
          </el-button>
          <el-divider direction="vertical" />
          <el-tag v-if="watching" type="success" effect="dark">
            <el-icon class="is-loading"><Loading /></el-icon>
            监测中...
          </el-tag>
          <el-tag v-else type="info">未监测</el-tag>
          <span class="watch-count" v-if="watchCount > 0">
            已捕获: {{ watchCount }} 次调用
          </span>
        </div>
      </div>

      <!-- 使用说明 -->
      <el-collapse v-model="showHelp" class="help-collapse">
        <el-collapse-item title="使用说明" name="help">
          <div class="help-content">
            <p><strong>watch 命令</strong> 可以观察方法执行时的入参、返回值和异常信息。</p>

            <div class="help-section">
              <h4>监测点说明</h4>
              <ul>
                <li><strong>方法入口 (-b)</strong>: 在方法调用之前观察，此时入参可见但返回值为空</li>
                <li><strong>方法异常 (-e)</strong>: 在方法抛出异常时观察</li>
                <li><strong>方法返回 (-s)</strong>: 在方法正常返回时观察</li>
                <li><strong>方法结束 (-f)</strong>: 在方法结束时观察（无论正常返回还是抛出异常）</li>
              </ul>
            </div>

            <div class="help-section">
              <h4>观察表达式</h4>
              <p>使用 OGNL 表达式指定要观察的内容，常用变量:</p>
              <ul>
                <li><code>params</code> - 入参数组</li>
                <li><code>returnObj</code> - 返回值</li>
                <li><code>throwExp</code> - 异常对象</li>
                <li><code>target</code> - 当前对象</li>
                <li><code>clazz</code> - 类对象</li>
                <li><code>method</code> - 方法对象</li>
              </ul>
              <p>示例: <code>{params, returnObj}</code>, <code>params[0].name</code>, <code>target.field</code></p>
            </div>

            <p class="tip">提示: 展开层数控制对象打印的深度，层数越大输出越详细但可能影响性能。</p>
          </div>
        </el-collapse-item>
      </el-collapse>

      <!-- 快捷模板 -->
      <div class="template-bar">
        <span class="template-label">快捷模板:</span>
        <el-button size="small" @click="applyTemplate('params')" :disabled="watching">
          查看入参
        </el-button>
        <el-button size="small" @click="applyTemplate('return')" :disabled="watching">
          查看返回值
        </el-button>
        <el-button size="small" @click="applyTemplate('all')" :disabled="watching">
          查看全部
        </el-button>
        <el-button size="small" @click="applyTemplate('exception')" :disabled="watching">
          捕获异常
        </el-button>
        <el-button size="small" @click="applyTemplate('cost')" :disabled="watching">
          耗时分析
        </el-button>
      </div>

      <!-- 监测输出 -->
      <div class="output-section">
        <div class="section-header">
          <span>监测输出</span>
          <span class="output-info">
            <el-tag size="small" type="info">{{ outputLineCount }} 行</el-tag>
          </span>
        </div>
        <div class="watch-output" ref="outputRef">
          <div v-if="!rawOutput && !watching" class="empty-output">
            <el-empty description="等待监测结果...">
              <template #image>
                <el-icon :size="40" color="#c0c4cc"><View /></el-icon>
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
import { Connection, VideoPlay, VideoPause, Delete, Folder, Promotion, Filter, View, Loading } from '@element-plus/icons-vue'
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
const watchPoints = ref<string[]>(['-b', '-s']) // 默认监测入口和返回
const expression = ref('{params, returnObj, throwExp}')
const condition = ref('')
const maxCount = ref(100)
const expandLevel = ref(2)
const sizeLimit = ref(true)

// 状态
const command = useArthasCommand(props, 'watch')
const watching = command.running
const starting = command.starting
const watchCount = command.count
const showHelp = ref<string[]>([])
const rawOutput = command.rawOutput
const outputRef = ref<HTMLElement | null>(null)

const cleanOutput = command.cleanOutput
const outputLineCount = computed(() => {
  const output = cleanOutput.value
  if (!output) return 0
  const lineCount = output.split('\n').length
  return output.endsWith('\n') ? lineCount - 1 : lineCount
})

// 应用快捷模板
const applyTemplate = (template: string) => {
  switch (template) {
    case 'params':
      expression.value = 'params'
      watchPoints.value = ['-b']
      break
    case 'return':
      expression.value = 'returnObj'
      watchPoints.value = ['-s']
      break
    case 'all':
      expression.value = '{params, returnObj, throwExp}'
      watchPoints.value = ['-b', '-s', '-e']
      break
    case 'exception':
      expression.value = '{throwExp, throwExp.message, throwExp.stackTrace}'
      watchPoints.value = ['-e']
      break
    case 'cost':
      expression.value = '{params, returnObj, #cost}'
      watchPoints.value = ['-f']
      break
  }
}

const startWatch = () => command.start({ classPattern: classPattern.value, methodPattern: methodPattern.value, condition: condition.value, expression: expression.value, watchPoints: watchPoints.value, maxCount: maxCount.value, expandLevel: expandLevel.value, sizeLimit: sizeLimit.value })
const stopWatch = command.stop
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
.method-watch-panel {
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

.watch-count {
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

/* 模板栏 */
.template-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 16px;
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 6px;
}

.template-label {
  font-size: 13px;
  color: #909399;
  font-weight: 500;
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

.watch-output {
  flex: 1;
  overflow: auto;
  min-height: 300px;
  max-height: 500px;
}

.watch-output pre {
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

  .template-bar {
    flex-wrap: wrap;
  }
}
</style>
