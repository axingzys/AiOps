<template>
  <div class="nginx-task-container">
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><Tickets /></el-icon>
        </div>
        <div>
          <h2 class="page-title">采集任务</h2>
          <p class="page-subtitle">查看自动采集、手动采集和失败批次</p>
        </div>
      </div>
      <div class="header-actions">
        <el-button type="primary" plain @click="openBackfillDialog">
          <el-icon style="margin-right: 6px;"><UploadFilled /></el-icon>
          历史补采
        </el-button>
        <el-button type="success" plain @click="openImportDialog">
          <el-icon style="margin-right: 6px;"><UploadFilled /></el-icon>
          上传导入
        </el-button>
        <el-button type="warning" plain @click="openCleanupDialog">
          <el-icon style="margin-right: 6px;"><DeleteIcon /></el-icon>
          数据清理
        </el-button>
        <el-button class="black-button" @click="openRebuildDialog">
          <el-icon style="margin-right: 6px;"><RefreshRight /></el-icon>
          聚合重算
        </el-button>
        <el-button type="info" plain @click="openSemanticDialog">
          <el-icon style="margin-right: 6px;"><RefreshRight /></el-icon>
          口径回填
        </el-button>
        <el-button @click="loadTasks" :loading="loading">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </div>
    </div>

    <div class="search-bar">
      <div class="search-inputs">
        <el-select v-model="filters.sourceId" placeholder="数据源" clearable filterable class="search-input">
          <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
        </el-select>
        <el-select v-model="filters.status" placeholder="状态" clearable class="search-input-xs">
          <el-option label="运行中" value="running" />
          <el-option label="成功" value="success" />
          <el-option label="告警" value="warning" />
          <el-option label="失败" value="failed" />
        </el-select>
        <el-select v-model="filters.triggerType" placeholder="任务类型" clearable class="search-input">
          <el-option label="自动采集" value="auto_collect" />
          <el-option label="手动采集" value="manual_collect" />
          <el-option label="历史补采" value="backfill" />
          <el-option label="上传导入" value="import_file" />
          <el-option label="解析重跑" value="parse_replay" />
          <el-option label="聚合重算" value="rebuild_aggregation" />
          <el-option label="口径回填" value="semantic_backfill" />
          <el-option label="数据清理" value="cleanup_retention" />
        </el-select>
      </div>
      <div class="search-actions">
        <el-button class="black-button" @click="handleSearch">查询</el-button>
        <el-button @click="handleReset">重置</el-button>
      </div>
    </div>

    <div class="table-wrapper">
      <el-table :data="tasks" v-loading="loading" class="modern-table">
        <el-table-column label="任务ID" prop="id" width="96" />
        <el-table-column label="数据源" prop="sourceName" min-width="150" show-overflow-tooltip />
        <el-table-column label="类型" prop="triggerType" width="120">
          <template #default="{ row }">{{ triggerTypeText(row.triggerType) }}</template>
        </el-table-column>
        <el-table-column label="状态" prop="status" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="statusType(row.status)" effect="dark">{{ statusText(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="进度" width="150">
          <template #default="{ row }">
            <el-progress :percentage="Math.round(row.progress || 0)" :stroke-width="8" />
          </template>
        </el-table-column>
        <el-table-column label="总数/处理/失败" width="150">
          <template #default="{ row }">
            {{ row.lineTotal }}/{{ row.lineInserted }}/{{ row.lineFailed }}
          </template>
        </el-table-column>
        <el-table-column label="重复" prop="lineDuplicate" width="90" align="right" />
        <el-table-column label="Offset" min-width="180">
          <template #default="{ row }">{{ row.offsetStart }} -> {{ row.offsetEnd }}</template>
        </el-table-column>
        <el-table-column label="开始时间" width="180">
          <template #default="{ row }">{{ formatTime(row.startedAt) }}</template>
        </el-table-column>
        <el-table-column label="耗时" width="90" align="right">
          <template #default="{ row }">{{ row.durationSeconds }}s</template>
        </el-table-column>
        <el-table-column label="操作" width="120" fixed="right" align="center">
          <template #default="{ row }">
            <el-tooltip content="详情" placement="top">
              <el-button link type="primary" @click="openDetail(row)">
                <el-icon><View /></el-icon>
              </el-button>
            </el-tooltip>
            <el-tooltip content="重试" placement="top">
              <el-button link type="warning" @click="retryTask(row)" :disabled="row.status === 'running'">
                <el-icon><RefreshRight /></el-icon>
              </el-button>
            </el-tooltip>
          </template>
        </el-table-column>
      </el-table>

      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="pagination.total"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="loadTasks"
          @current-change="loadTasks"
        />
      </div>
    </div>

    <el-drawer v-model="detailVisible" title="采集任务详情" size="520px">
      <template v-if="currentTask">
        <el-alert
          v-if="currentTask.errorMessage"
          :title="currentTask.errorMessage"
          type="warning"
          show-icon
          :closable="false"
          class="detail-alert"
        />
        <el-descriptions :column="1" border>
          <el-descriptions-item label="任务ID">{{ currentTask.id }}</el-descriptions-item>
          <el-descriptions-item label="数据源">{{ currentTask.sourceName || '-' }}</el-descriptions-item>
          <el-descriptions-item label="状态">{{ statusText(currentTask.status) }}</el-descriptions-item>
          <el-descriptions-item label="任务对象">{{ currentTask.filePath || '-' }}</el-descriptions-item>
          <el-descriptions-item label="文件大小">{{ formatBytes(currentTask.fileSize) }}</el-descriptions-item>
          <el-descriptions-item label="inode">{{ currentTask.fileInode }}</el-descriptions-item>
          <el-descriptions-item label="offset">{{ currentTask.offsetStart }} -> {{ currentTask.offsetEnd }}</el-descriptions-item>
          <el-descriptions-item label="读取字节">{{ formatBytes(currentTask.bytesRead) }}</el-descriptions-item>
          <el-descriptions-item label="总行数">{{ currentTask.lineTotal }}</el-descriptions-item>
          <el-descriptions-item label="解析/检查成功">{{ currentTask.lineParsed }}</el-descriptions-item>
          <el-descriptions-item :label="processedLabel(currentTask)">{{ currentTask.lineInserted }}</el-descriptions-item>
          <el-descriptions-item label="重复跳过">{{ currentTask.lineDuplicate }}</el-descriptions-item>
          <el-descriptions-item label="解析失败">{{ currentTask.lineFailed }}</el-descriptions-item>
          <el-descriptions-item label="开始时间">{{ formatTime(currentTask.startedAt) }}</el-descriptions-item>
          <el-descriptions-item label="结束时间">{{ formatTime(currentTask.finishedAt) }}</el-descriptions-item>
        </el-descriptions>
      </template>
    </el-drawer>

    <el-dialog v-model="rebuildVisible" title="聚合重算" width="520px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="数据源">
          <el-select v-model="rebuildForm.sourceId" placeholder="请选择数据源" filterable style="width: 100%">
            <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="日期范围">
          <el-date-picker
            v-model="rebuildRange"
            type="daterange"
            value-format="YYYY-MM-DD"
            start-placeholder="开始日期"
            end-placeholder="结束日期"
            style="width: 100%"
          />
        </el-form-item>
      </el-form>

      <el-alert
        class="rebuild-note"
        type="info"
        :closable="false"
        show-icon
        title="执行时会删除所选范围内的小时/日聚合，再从访问明细重新生成。"
      />

      <el-descriptions v-if="dryRunResult" :column="1" border class="rebuild-result">
        <el-descriptions-item label="访问明细">{{ dryRunResult.sourceRows }}</el-descriptions-item>
        <el-descriptions-item label="影响小时桶">{{ dryRunResult.affectedHourBuckets }}</el-descriptions-item>
        <el-descriptions-item label="影响日期桶">{{ dryRunResult.affectedDateBuckets }}</el-descriptions-item>
        <el-descriptions-item label="已有小时聚合">{{ dryRunResult.existingHourlyRows }}</el-descriptions-item>
        <el-descriptions-item label="已有日聚合">{{ dryRunResult.existingDailyRows }}</el-descriptions-item>
      </el-descriptions>

      <template #footer>
        <el-button @click="rebuildVisible = false">取消</el-button>
        <el-button @click="dryRunRebuild" :loading="dryRunLoading">Dry-run</el-button>
        <el-button class="black-button" @click="executeRebuild" :loading="rebuildLoading">执行重算</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="semanticVisible" title="事实日志口径回填" width="560px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="数据源">
          <el-select v-model="semanticForm.sourceId" placeholder="请选择数据源" filterable style="width: 100%">
            <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="日期范围">
          <el-date-picker
            v-model="semanticRange"
            type="daterange"
            value-format="YYYY-MM-DD"
            start-placeholder="开始日期"
            end-placeholder="结束日期"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item>
          <el-checkbox v-model="semanticForm.rebuildSessions">回填完成后重算会话</el-checkbox>
          <el-checkbox v-model="semanticForm.rebuildAggregation">回填完成后重算受影响聚合</el-checkbox>
        </el-form-item>
      </el-form>

      <el-alert
        class="rebuild-note"
        type="info"
        :closable="false"
        show-icon
        title="会重新计算 fact 表 include_in_pv / include_in_session / include_in_security_stats 等口径字段。若会话口径变化，建议随后执行会话重算。"
      />

      <el-descriptions v-if="semanticResult" :column="1" border class="rebuild-result">
        <el-descriptions-item label="事实日志">{{ semanticResult.factRows }}</el-descriptions-item>
        <el-descriptions-item label="需更新行">{{ semanticResult.changedRows }}</el-descriptions-item>
        <el-descriptions-item label="计入 PV">{{ semanticResult.includePvRows }}</el-descriptions-item>
        <el-descriptions-item label="计入 Session">{{ semanticResult.includeSessionRows }}</el-descriptions-item>
        <el-descriptions-item label="计入安全统计">{{ semanticResult.includeSecurityRows }}</el-descriptions-item>
        <el-descriptions-item label="计入错误统计">{{ semanticResult.includeErrorRows }}</el-descriptions-item>
        <el-descriptions-item label="安全事件">{{ semanticResult.securityEventRows }}</el-descriptions-item>
        <el-descriptions-item label="建议会话重算">
          {{ semanticResult.sessionRebuildRecommended ? '是' : '否' }}
        </el-descriptions-item>
        <el-descriptions-item label="会话重算">
          {{ semanticResult.sessionRebuildRun ? `已执行 #${semanticResult.sessionRebuildJobId || '-'}` : (semanticResult.sessionRebuildError || '未执行') }}
        </el-descriptions-item>
        <el-descriptions-item label="聚合重算">
          {{ semanticResult.aggregationRun ? '已执行' : (semanticResult.aggregationError || '未执行') }}
        </el-descriptions-item>
      </el-descriptions>

      <template #footer>
        <el-button @click="semanticVisible = false">取消</el-button>
        <el-button @click="dryRunSemantic" :loading="semanticDryRunLoading">Dry-run</el-button>
        <el-button class="black-button" @click="executeSemantic" :loading="semanticLoading">执行回填</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="cleanupVisible" title="数据保留清理" width="560px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="数据源">
          <el-select
            v-model="cleanupForm.sourceId"
            placeholder="请选择数据源"
            filterable
            style="width: 100%"
            @change="syncCleanupRetentionDays"
          >
            <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="明细保留天数">
          <el-input-number
            v-model="cleanupForm.retentionDays"
            :min="1"
            :max="3650"
            :step="1"
            controls-position="right"
            style="width: 180px"
          />
        </el-form-item>
      </el-form>

      <el-alert
        class="cleanup-note"
        type="warning"
        :closable="false"
        show-icon
        title="执行时会删除超过保留天数的访问明细、事实日志、旧会话，并清理更早的小时聚合和任务记录。日聚合和访客 hash 会保留。"
      />

      <el-descriptions v-if="cleanupResult" :column="1" border class="cleanup-result">
        <el-descriptions-item label="明细截止时间">{{ formatTime(cleanupResult.detailCutoff) }}</el-descriptions-item>
        <el-descriptions-item label="小时聚合截止">{{ formatTime(cleanupResult.hourlyCutoff) }}</el-descriptions-item>
        <el-descriptions-item label="任务记录截止">{{ formatTime(cleanupResult.taskCutoff) }}</el-descriptions-item>
        <el-descriptions-item label="旧访问日志">{{ cleanupResult.legacyAccessLogRows }}</el-descriptions-item>
        <el-descriptions-item label="事实访问日志">{{ cleanupResult.factAccessLogRows }}</el-descriptions-item>
        <el-descriptions-item label="旧小时统计">{{ cleanupResult.legacyHourlyRows }}</el-descriptions-item>
        <el-descriptions-item label="小时聚合">{{ cleanupResult.aggHourlyRows }}</el-descriptions-item>
        <el-descriptions-item label="旧会话">{{ cleanupResult.sessionRows }}</el-descriptions-item>
        <el-descriptions-item label="会话重算任务">{{ cleanupResult.sessionRebuildJobRows }}</el-descriptions-item>
        <el-descriptions-item label="采集任务">{{ cleanupResult.collectBatchRows }}</el-descriptions-item>
        <el-descriptions-item label="解析失败样例">{{ cleanupResult.parseFailureRows || 0 }}</el-descriptions-item>
        <el-descriptions-item label="导出审计">{{ cleanupResult.exportAuditRows || 0 }}</el-descriptions-item>
        <el-descriptions-item label="报表任务">{{ cleanupResult.reportTaskRows || 0 }}</el-descriptions-item>
        <el-descriptions-item label="清理审计">{{ cleanupResult.retentionAuditRows || 0 }}</el-descriptions-item>
        <el-descriptions-item label="预计/实际处理">{{ cleanupResult.deletedRows || cleanupResult.totalRows }}</el-descriptions-item>
      </el-descriptions>

      <template #footer>
        <el-button @click="cleanupVisible = false">取消</el-button>
        <el-button @click="dryRunCleanup" :loading="cleanupDryRunLoading">Dry-run</el-button>
        <el-button type="danger" @click="executeCleanup" :loading="cleanupLoading">执行清理</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="backfillVisible" title="历史补采" width="620px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="数据源">
          <el-select v-model="backfillForm.sourceId" placeholder="请选择数据源" filterable style="width: 100%">
            <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="日志文件路径">
          <el-input v-model="backfillForm.filePath" placeholder="为空时使用数据源日志路径，支持 access.log.1.gz" />
        </el-form-item>
        <div class="form-grid">
          <el-form-item label="开始 Offset">
            <el-input-number v-model="backfillForm.startOffset" :min="0" :step="1024" controls-position="right" style="width: 100%" />
          </el-form-item>
          <el-form-item label="结束 Offset">
            <el-input-number v-model="backfillForm.endOffset" :min="0" :step="1024" controls-position="right" style="width: 100%" />
          </el-form-item>
        </div>
        <el-form-item label="日志时间范围">
          <el-date-picker
            v-model="backfillRange"
            type="datetimerange"
            value-format="YYYY-MM-DD HH:mm:ss"
            start-placeholder="开始时间"
            end-placeholder="结束时间"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item>
          <el-checkbox v-model="backfillForm.rebuildAggregation">补采完成后重算受影响聚合</el-checkbox>
        </el-form-item>
      </el-form>

      <el-alert
        class="rebuild-note"
        type="warning"
        :closable="false"
        show-icon
        title="补采不会推进实时采集 checkpoint，会使用文件 inode/offset 去重。建议先 Dry-run 预估解析和匹配行数。"
      />

      <el-descriptions v-if="backfillResult" :column="1" border class="rebuild-result">
        <el-descriptions-item label="文件">{{ backfillResult.filePath }}</el-descriptions-item>
        <el-descriptions-item label="读取字节">{{ formatBytes(backfillResult.bytesRead) }}</el-descriptions-item>
        <el-descriptions-item label="总行数">{{ backfillResult.lineTotal }}</el-descriptions-item>
        <el-descriptions-item label="解析成功">{{ backfillResult.lineParsed }}</el-descriptions-item>
        <el-descriptions-item label="时间匹配">{{ backfillResult.lineMatched }}</el-descriptions-item>
        <el-descriptions-item label="入库成功">{{ backfillResult.lineInserted }}</el-descriptions-item>
        <el-descriptions-item label="重复跳过">{{ backfillResult.lineDuplicate }}</el-descriptions-item>
        <el-descriptions-item label="解析失败">{{ backfillResult.lineFailed }}</el-descriptions-item>
      </el-descriptions>

      <template #footer>
        <el-button @click="backfillVisible = false">取消</el-button>
        <el-button @click="dryRunBackfill" :loading="backfillDryRunLoading">Dry-run</el-button>
        <el-button class="black-button" @click="executeBackfill" :loading="backfillLoading">执行补采</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="importVisible" title="上传日志文件导入" width="560px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="数据源">
          <el-select v-model="importForm.sourceId" placeholder="请选择数据源" filterable style="width: 100%">
            <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="日志文件">
          <el-upload drag :auto-upload="false" :limit="1" :on-change="handleImportFileChange" :on-remove="handleImportFileRemove">
            <el-icon class="el-icon--upload"><UploadFilled /></el-icon>
            <div class="el-upload__text">拖拽 access.log / access.log.gz 到这里，或点击选择</div>
          </el-upload>
        </el-form-item>
        <el-form-item label="日志时间范围">
          <el-date-picker
            v-model="importRange"
            type="datetimerange"
            value-format="YYYY-MM-DD HH:mm:ss"
            start-placeholder="开始时间"
            end-placeholder="结束时间"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item>
          <el-checkbox v-model="importForm.rebuildAggregation">导入完成后重算受影响聚合</el-checkbox>
        </el-form-item>
      </el-form>
      <el-alert
        type="info"
        :closable="false"
        show-icon
        title="上传导入不会推进实时 checkpoint，重复导入会按 raw hash 去重；建议先 Dry-run。"
      />
      <el-descriptions v-if="importResult" :column="1" border class="rebuild-result">
        <el-descriptions-item label="文件">{{ importResult.filePath }}</el-descriptions-item>
        <el-descriptions-item label="读取字节">{{ formatBytes(importResult.bytesRead) }}</el-descriptions-item>
        <el-descriptions-item label="总行数">{{ importResult.lineTotal }}</el-descriptions-item>
        <el-descriptions-item label="解析成功">{{ importResult.lineParsed }}</el-descriptions-item>
        <el-descriptions-item label="入库成功">{{ importResult.lineInserted }}</el-descriptions-item>
        <el-descriptions-item label="重复跳过">{{ importResult.lineDuplicate }}</el-descriptions-item>
        <el-descriptions-item label="解析失败">{{ importResult.lineFailed }}</el-descriptions-item>
      </el-descriptions>
      <template #footer>
        <el-button @click="importVisible = false">取消</el-button>
        <el-button @click="dryRunImport" :loading="importDryRunLoading">Dry-run</el-button>
        <el-button class="black-button" @click="executeImport" :loading="importLoading">执行导入</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete as DeleteIcon, Refresh, RefreshRight, Tickets, UploadFilled, View } from '@element-plus/icons-vue'
import {
  backfillNginxSource,
  backfillNginxSemantics,
  cleanupNginxRetention,
  importNginxAccessLogFile,
  getNginxSources,
  getNginxCollectTasks,
  getNginxCollectTask,
  retryNginxCollectTask,
  rebuildNginxAggregation,
  type AggregationRebuildResult,
  type BackfillResult,
  type NginxCollectTask,
  type NginxSource,
  type RetentionCleanupResult,
  type SemanticBackfillResult,
} from '@/api/nginx'

const loading = ref(false)
const detailVisible = ref(false)
const rebuildVisible = ref(false)
const cleanupVisible = ref(false)
const backfillVisible = ref(false)
const semanticVisible = ref(false)
const importVisible = ref(false)
const dryRunLoading = ref(false)
const rebuildLoading = ref(false)
const semanticDryRunLoading = ref(false)
const semanticLoading = ref(false)
const cleanupDryRunLoading = ref(false)
const cleanupLoading = ref(false)
const backfillDryRunLoading = ref(false)
const backfillLoading = ref(false)
const importDryRunLoading = ref(false)
const importLoading = ref(false)
const sources = ref<NginxSource[]>([])
const tasks = ref<NginxCollectTask[]>([])
const currentTask = ref<NginxCollectTask | null>(null)
const dryRunResult = ref<AggregationRebuildResult | null>(null)
const cleanupResult = ref<RetentionCleanupResult | null>(null)
const backfillResult = ref<BackfillResult | null>(null)
const semanticResult = ref<SemanticBackfillResult | null>(null)
const importResult = ref<BackfillResult | null>(null)
const rebuildRange = ref<[string, string] | null>(null)
const semanticRange = ref<[string, string] | null>(null)
const backfillRange = ref<[string, string] | null>(null)
const importRange = ref<[string, string] | null>(null)
const importFile = ref<File | null>(null)

const rebuildForm = ref({
  sourceId: undefined as number | undefined,
})

const cleanupForm = ref({
  sourceId: undefined as number | undefined,
  retentionDays: 30,
})

const semanticForm = ref({
  sourceId: undefined as number | undefined,
  rebuildSessions: true,
  rebuildAggregation: true,
})

const backfillForm = ref({
  sourceId: undefined as number | undefined,
  filePath: '',
  startOffset: undefined as number | undefined,
  endOffset: undefined as number | undefined,
  rebuildAggregation: true,
})

const importForm = ref({
  sourceId: undefined as number | undefined,
  rebuildAggregation: true,
})

const filters = ref({
  sourceId: undefined as number | undefined,
  status: '',
  triggerType: '',
})

const pagination = ref({
  page: 1,
  pageSize: 20,
  total: 0,
})

const loadSources = async () => {
  const res = await getNginxSources({ page: 1, pageSize: 1000 })
  sources.value = res?.list || []
}

const loadTasks = async () => {
  loading.value = true
  try {
    const res = await getNginxCollectTasks({
      page: pagination.value.page,
      pageSize: pagination.value.pageSize,
      sourceId: filters.value.sourceId,
      status: filters.value.status || undefined,
      triggerType: filters.value.triggerType || undefined,
    })
    tasks.value = res?.list || []
    pagination.value.total = res?.total || 0
  } catch (error) {
    console.error('获取采集任务失败:', error)
    ElMessage.error('获取采集任务失败')
  } finally {
    loading.value = false
  }
}

const handleSearch = () => {
  pagination.value.page = 1
  loadTasks()
}

const handleReset = () => {
  filters.value = { sourceId: undefined, status: '', triggerType: '' }
  pagination.value.page = 1
  loadTasks()
}

const openDetail = async (row: NginxCollectTask) => {
  try {
    currentTask.value = await getNginxCollectTask(row.id)
    detailVisible.value = true
  } catch (error) {
    console.error('获取任务详情失败:', error)
    ElMessage.error('获取任务详情失败')
  }
}

const retryTask = async (row: NginxCollectTask) => {
  try {
    await retryNginxCollectTask(row.id)
    ElMessage.success('已触发重试')
    loadTasks()
  } catch (error) {
    console.error('重试任务失败:', error)
    ElMessage.error('重试任务失败')
  }
}

const openRebuildDialog = () => {
  rebuildForm.value.sourceId = filters.value.sourceId || sources.value[0]?.id
  rebuildRange.value = [formatDate(addDays(new Date(), -1)), formatDate(new Date())]
  dryRunResult.value = null
  rebuildVisible.value = true
}

const dryRunRebuild = async () => {
  if (!validateRebuildForm()) return
  dryRunLoading.value = true
  try {
    const res = await rebuildNginxAggregation(buildRebuildPayload(true))
    dryRunResult.value = res.result
    ElMessage.success('Dry-run 完成')
  } catch (error) {
    console.error('聚合重算 dry-run 失败:', error)
    ElMessage.error('聚合重算 dry-run 失败')
  } finally {
    dryRunLoading.value = false
  }
}

const executeRebuild = async () => {
  if (!validateRebuildForm()) return
  try {
    await ElMessageBox.confirm('确定要重建所选范围内的小时/日聚合吗？', '聚合重算确认', {
      confirmButtonText: '执行',
      cancelButtonText: '取消',
      type: 'warning',
    })
    rebuildLoading.value = true
    const res = await rebuildNginxAggregation(buildRebuildPayload(false))
    dryRunResult.value = res.result
    ElMessage.success('聚合重算完成')
    rebuildVisible.value = false
    filters.value.triggerType = 'rebuild_aggregation'
    loadTasks()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('聚合重算失败:', error)
      ElMessage.error('聚合重算失败')
    }
  } finally {
    rebuildLoading.value = false
  }
}

const validateRebuildForm = () => {
  if (!rebuildForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return false
  }
  if (!rebuildRange.value || rebuildRange.value.length !== 2) {
    ElMessage.warning('请选择日期范围')
    return false
  }
  return true
}

const buildRebuildPayload = (dryRun: boolean) => ({
  sourceId: rebuildForm.value.sourceId!,
  startDate: rebuildRange.value![0],
  endDate: rebuildRange.value![1],
  dryRun,
})

const openSemanticDialog = () => {
  semanticForm.value = {
    sourceId: filters.value.sourceId || sources.value[0]?.id,
    rebuildSessions: true,
    rebuildAggregation: true,
  }
  semanticRange.value = [formatDate(addDays(new Date(), -1)), formatDate(new Date())]
  semanticResult.value = null
  semanticVisible.value = true
}

const validateSemanticForm = () => {
  if (!semanticForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return false
  }
  if (!semanticRange.value || semanticRange.value.length !== 2) {
    ElMessage.warning('请选择日期范围')
    return false
  }
  return true
}

const buildSemanticPayload = (dryRun: boolean) => ({
  sourceId: semanticForm.value.sourceId!,
  startDate: semanticRange.value![0],
  endDate: semanticRange.value![1],
  rebuildSessions: semanticForm.value.rebuildSessions,
  rebuildAggregation: semanticForm.value.rebuildAggregation,
  dryRun,
})

const dryRunSemantic = async () => {
  if (!validateSemanticForm()) return
  semanticDryRunLoading.value = true
  try {
    const res = await backfillNginxSemantics(buildSemanticPayload(true))
    semanticResult.value = res.result
    ElMessage.success('Dry-run 完成')
  } catch (error) {
    console.error('口径回填 dry-run 失败:', error)
    ElMessage.error('口径回填 dry-run 失败')
  } finally {
    semanticDryRunLoading.value = false
  }
}

const executeSemantic = async () => {
  if (!validateSemanticForm()) return
  try {
    await ElMessageBox.confirm('确定执行事实日志口径回填吗？这会更新历史 fact 口径字段，并可能影响 PV、会话、安全统计。建议先执行 Dry-run。', '口径回填确认', {
      confirmButtonText: '执行回填',
      cancelButtonText: '取消',
      type: 'warning',
    })
    semanticLoading.value = true
    const res = await backfillNginxSemantics(buildSemanticPayload(false))
    semanticResult.value = res.result
    ElMessage.success('口径回填完成')
    semanticVisible.value = false
    filters.value.triggerType = 'semantic_backfill'
    loadTasks()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('口径回填失败:', error)
      ElMessage.error('口径回填失败')
    }
  } finally {
    semanticLoading.value = false
  }
}

const openCleanupDialog = () => {
  cleanupForm.value.sourceId = filters.value.sourceId || sources.value[0]?.id
  syncCleanupRetentionDays()
  cleanupResult.value = null
  cleanupVisible.value = true
}

const syncCleanupRetentionDays = () => {
  const source = sources.value.find(item => item.id === cleanupForm.value.sourceId)
  cleanupForm.value.retentionDays = source?.retentionDays || 30
}

const dryRunCleanup = async () => {
  if (!validateCleanupForm()) return
  cleanupDryRunLoading.value = true
  try {
    const res = await cleanupNginxRetention(buildCleanupPayload(true))
    cleanupResult.value = res.result
    ElMessage.success('Dry-run 完成')
  } catch (error) {
    console.error('数据清理 dry-run 失败:', error)
    ElMessage.error('数据清理 dry-run 失败')
  } finally {
    cleanupDryRunLoading.value = false
  }
}

const executeCleanup = async () => {
  if (!validateCleanupForm()) return
  try {
    const sourceName = sources.value.find(item => item.id === cleanupForm.value.sourceId)?.name || '-'
    await ElMessageBox.confirm(
      `确定清理数据源「${sourceName}」中超过 ${cleanupForm.value.retentionDays} 天的访问明细、事实日志和旧会话吗？建议先执行 Dry-run。`,
      '数据清理确认',
      {
        confirmButtonText: '执行清理',
        cancelButtonText: '取消',
        type: 'warning',
      },
    )
    cleanupLoading.value = true
    const res = await cleanupNginxRetention(buildCleanupPayload(false))
    cleanupResult.value = res.result
    ElMessage.success('数据清理完成')
    cleanupVisible.value = false
    filters.value.triggerType = 'cleanup_retention'
    loadTasks()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('数据清理失败:', error)
      ElMessage.error('数据清理失败')
    }
  } finally {
    cleanupLoading.value = false
  }
}

const validateCleanupForm = () => {
  if (!cleanupForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return false
  }
  if (!cleanupForm.value.retentionDays || cleanupForm.value.retentionDays < 1) {
    ElMessage.warning('请填写有效的保留天数')
    return false
  }
  return true
}

const buildCleanupPayload = (dryRun: boolean) => ({
  sourceId: cleanupForm.value.sourceId!,
  retentionDays: cleanupForm.value.retentionDays,
  dryRun,
})

const openBackfillDialog = () => {
  backfillForm.value = {
    sourceId: filters.value.sourceId || sources.value[0]?.id,
    filePath: '',
    startOffset: undefined,
    endOffset: undefined,
    rebuildAggregation: true,
  }
  backfillRange.value = null
  backfillResult.value = null
  backfillVisible.value = true
}

const validateBackfillForm = () => {
  if (!backfillForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return false
  }
  return true
}

const buildBackfillPayload = (dryRun: boolean) => ({
  filePath: backfillForm.value.filePath || undefined,
  startOffset: backfillForm.value.startOffset,
  endOffset: backfillForm.value.endOffset,
  startTime: backfillRange.value?.[0],
  endTime: backfillRange.value?.[1],
  rebuildAggregation: backfillForm.value.rebuildAggregation,
  dryRun,
})

const dryRunBackfill = async () => {
  if (!validateBackfillForm()) return
  backfillDryRunLoading.value = true
  try {
    const res = await backfillNginxSource(backfillForm.value.sourceId!, buildBackfillPayload(true))
    backfillResult.value = res.result
    if (res.warning) {
      ElMessage.warning(res.warning)
    } else {
      ElMessage.success('Dry-run 完成')
    }
  } catch (error) {
    console.error('历史补采 dry-run 失败:', error)
    ElMessage.error('历史补采 dry-run 失败')
  } finally {
    backfillDryRunLoading.value = false
  }
}

const executeBackfill = async () => {
  if (!validateBackfillForm()) return
  try {
    await ElMessageBox.confirm('确定执行历史补采吗？补采会写入访问明细，并可重算受影响聚合。建议先执行 Dry-run。', '历史补采确认', {
      confirmButtonText: '执行补采',
      cancelButtonText: '取消',
      type: 'warning',
    })
    backfillLoading.value = true
    const res = await backfillNginxSource(backfillForm.value.sourceId!, buildBackfillPayload(false))
    backfillResult.value = res.result
    ElMessage.success('历史补采完成')
    backfillVisible.value = false
    filters.value.triggerType = 'backfill'
    loadTasks()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('历史补采失败:', error)
      ElMessage.error('历史补采失败')
    }
  } finally {
    backfillLoading.value = false
  }
}

const openImportDialog = () => {
  importForm.value = {
    sourceId: filters.value.sourceId || sources.value[0]?.id,
    rebuildAggregation: true,
  }
  importRange.value = null
  importFile.value = null
  importResult.value = null
  importVisible.value = true
}

const handleImportFileChange = (file: any) => {
  importFile.value = file.raw || null
}

const handleImportFileRemove = () => {
  importFile.value = null
}

const validateImportForm = () => {
  if (!importForm.value.sourceId) {
    ElMessage.warning('请选择数据源')
    return false
  }
  if (!importFile.value) {
    ElMessage.warning('请选择日志文件')
    return false
  }
  return true
}

const buildImportFormData = (dryRun: boolean) => {
  const formData = new FormData()
  formData.append('file', importFile.value!)
  formData.append('dryRun', String(dryRun))
  formData.append('rebuildAggregation', String(importForm.value.rebuildAggregation))
  if (importRange.value?.[0]) formData.append('startTime', importRange.value[0])
  if (importRange.value?.[1]) formData.append('endTime', importRange.value[1])
  return formData
}

const dryRunImport = async () => {
  if (!validateImportForm()) return
  importDryRunLoading.value = true
  try {
    const res = await importNginxAccessLogFile(importForm.value.sourceId!, buildImportFormData(true))
    importResult.value = res.result
    if (res.warning) ElMessage.warning(res.warning)
    else ElMessage.success('Dry-run 完成')
  } catch (error) {
    console.error('上传导入 dry-run 失败:', error)
    ElMessage.error('上传导入 dry-run 失败')
  } finally {
    importDryRunLoading.value = false
  }
}

const executeImport = async () => {
  if (!validateImportForm()) return
  try {
    await ElMessageBox.confirm('确定导入上传的访问日志吗？重复导入会去重，建议先执行 Dry-run。', '上传导入确认', {
      confirmButtonText: '执行导入',
      cancelButtonText: '取消',
      type: 'warning',
    })
    importLoading.value = true
    const res = await importNginxAccessLogFile(importForm.value.sourceId!, buildImportFormData(false))
    importResult.value = res.result
    ElMessage.success('上传导入完成')
    importVisible.value = false
    filters.value.triggerType = 'import_file'
    loadTasks()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('上传导入失败:', error)
      ElMessage.error('上传导入失败')
    }
  } finally {
    importLoading.value = false
  }
}

const statusText = (status: string) => {
  const map: Record<string, string> = {
    running: '运行中',
    success: '成功',
    warning: '告警',
    failed: '失败',
    canceled: '已取消',
  }
  return map[status] || status
}

const statusType = (status: string) => {
  if (status === 'success') return 'success'
  if (status === 'warning') return 'warning'
  if (status === 'failed') return 'danger'
  if (status === 'running') return 'primary'
  return 'info'
}

const triggerTypeText = (type: string) => {
  const map: Record<string, string> = {
    auto_collect: '自动采集',
    manual_collect: '手动采集',
    backfill: '历史补采',
    import_file: '上传导入',
    parse_replay: '解析重跑',
    rebuild_aggregation: '聚合重算',
    semantic_backfill: '口径回填',
    cleanup_retention: '数据清理',
  }
  return map[type] || type
}

const processedLabel = (task: NginxCollectTask) => {
  if (task.triggerType === 'cleanup_retention') return '清理成功'
  if (task.triggerType === 'rebuild_aggregation') return '重建成功'
  if (task.triggerType === 'semantic_backfill') return '更新成功'
  return '入库成功'
}

const formatTime = (value?: string) => {
  if (!value) return '-'
  return new Date(value).toLocaleString('zh-CN')
}

const formatBytes = (bytes?: number) => {
  if (!bytes) return '0 B'
  if (bytes >= 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`
  if (bytes >= 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(2)} MB`
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(2)} KB`
  return `${bytes} B`
}

const addDays = (date: Date, days: number) => {
  const next = new Date(date)
  next.setDate(next.getDate() + days)
  return next
}

const formatDate = (date: Date) => {
  const pad = (n: number) => n.toString().padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

onMounted(async () => {
  await loadSources()
  loadTasks()
})
</script>

<style scoped>
.nginx-task-container {
  padding: 0;
}

.page-header,
.search-bar,
.table-wrapper {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 12px;
  padding: 16px 20px;
}

.page-title-group {
  display: flex;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  border-radius: 8px;
  background: #111;
  color: #d4af37;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 22px;
}

.page-title {
  margin: 0;
  font-size: 20px;
  color: #303133;
}

.page-subtitle {
  margin: 4px 0 0;
  color: #909399;
  font-size: 13px;
}

.header-actions {
  display: flex;
  gap: 10px;
  align-items: center;
}

.search-bar {
  margin-bottom: 12px;
  padding: 12px 16px;
  display: flex;
  justify-content: space-between;
  gap: 16px;
}

.search-inputs {
  display: flex;
  gap: 12px;
  flex: 1;
}

.search-input {
  width: 180px;
}

.search-input-xs {
  width: 130px;
}

.search-actions {
  display: flex;
  gap: 10px;
}

.black-button {
  background: #111;
  color: #fff;
  border-color: #111;
}

.table-wrapper {
  padding: 20px;
}

.pagination-wrapper {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.detail-alert {
  margin-bottom: 16px;
}

.rebuild-note,
.rebuild-result,
.cleanup-note,
.cleanup-result {
  margin-top: 12px;
}
</style>
