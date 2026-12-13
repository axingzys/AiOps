<template>
 <el-alert title="删除执行已暂停：本页只提供留存设置和清理预览，不会删除历史数据。" type="info" :closable="false" />
 <DatabaseHistoryRetentionPanel />
 <section class="retention-section" aria-labelledby="audit-preview-title">
  <header class="retention-heading"><h3 id="audit-preview-title">操作审计清理预览</h3><el-button @click="loadAuditPreview" :loading="auditPreviewLoading">预览审计清理</el-button></header>
  <p v-if="auditPreviewError" class="retention-error" role="status">{{ auditPreviewError }}</p>
  <template v-if="auditPreview"><p>按已保存策略计算，共 {{ number.format(auditPreview.totalRows) }} 行；尚未执行删除。</p>
   <el-table :data="auditPreview.buckets"><el-table-column label="审计类型"><template #default="{row}">{{ auditClassLabels[row.class] || row.class }}</template></el-table-column>
    <el-table-column label="访问明细保留天数" prop="days" /><el-table-column label="截止时间" min-width="170"><template #default="{row}">{{ formatDate(row.cutoff) }}</template></el-table-column>
    <el-table-column label="待清理行数" align="right"><template #default="{row}">{{ number.format(row.rows) }}</template></el-table-column></el-table>
  </template>
 </section>
  <section class="retention-section" aria-labelledby="nginx-retention-title">
    <header class="retention-heading">
      <h3 id="nginx-retention-title">Nginx 日志</h3>
      <div class="retention-actions">
        <el-button @click="refreshPolicies" :loading="loadingPolicies">刷新</el-button>
        <el-button :disabled="selection.length === 0" @click="editPolicies(selection)">批量设置</el-button>
        <router-link class="retention-link" to="/nginx/collect-tasks">清理任务</router-link>
      </div>
    </header>

    <p class="retention-meta">正常机器上报、心跳和录屏分片不落明细；失败请求继续记录。状态轮询可额外过滤。</p>
    <p v-if="policyError" class="retention-error" role="status">{{ policyError }}</p>
    <el-table v-else v-loading="loadingPolicies" :data="policies" row-key="id" empty-text="暂无 Nginx 数据源"
      @selection-change="selection = $event">
      <el-table-column type="selection" width="42" />
      <el-table-column label="数据源" min-width="145" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.name }}</div>
          <div v-if="row.excludeAgentLogSuccess" class="retention-meta">额外过滤成功状态轮询</div>
        </template>
      </el-table-column>
      <el-table-column label="访问明细" width="92">
        <template #default="{ row }">{{ row.retentionDays }} 天</template>
      </el-table-column>
      <el-table-column label="独立保留期" min-width="210"><template #default="{row}"><div>安全 {{ row.securityRetentionDays || 30 }} / 高危 {{ row.securityHighRetentionDays || 90 }} 天</div><div class="retention-meta">会话 {{ row.sessionRetentionDays || 14 }} · 小时 {{ row.hourlyRetentionDays || 90 }} · 日报 {{ row.dailyRetentionDays || 180 }} · 任务 {{ row.taskRetentionDays || 90 }} 天</div></template></el-table-column>
      <el-table-column label="失败样本保留期" min-width="125">
        <template #default="{ row }">
          {{ row.parseFailureRetentionDays ? `${row.parseFailureRetentionDays} 天` : '跟随采集任务' }}
        </template>
      </el-table-column>
      <el-table-column label="自动清理" min-width="130">
        <template #default="{ row }">
          <span>{{ autoCleanupLabel(row) }}</span>
          <div v-if="row.status === 1 && row.retentionAutoCleanupEnabled && row.nextRetentionCleanupAt" class="retention-meta">
            {{ formatDate(row.nextRetentionCleanupAt) }}
          </div>
        </template>
      </el-table-column>
      <el-table-column label="最近清理" min-width="155">
        <template #default="{ row }">
          <template v-if="row.cleanupStatus">
            <span :class="{ 'retention-error': row.cleanupStatus === 'failed' }">
              {{ cleanupLabels[row.cleanupStatus] || row.cleanupStatus }}
            </span>
            <span v-if="row.cleanupStatus !== 'running'"> · {{ number.format(row.cleanupRowsDeleted) }} 行</span>
            <div class="retention-meta">{{ formatDate(row.cleanupStartedAt) }}</div>
          </template>
          <span v-else class="retention-meta">尚未清理</span>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="130">
        <template #default="{ row }">
          <el-button link type="primary" @click="editPolicies([row])">设置</el-button>
          <el-button link type="primary" @click="openPreview(row)">预览清理</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-pagination v-if="total > pageSize" class="retention-pagination" :current-page="page" :page-size="pageSize"
      :total="total" layout="prev, pager, next" @current-change="loadPolicies" />
  </section>

  <section class="retention-section" aria-labelledby="mysql-storage-title">
    <header class="retention-heading">
      <h3 id="mysql-storage-title">MySQL 存储</h3>
      <el-button @click="loadStorage" :loading="loadingStorage">刷新占用</el-button>
    </header>
    <p v-if="storageError" class="retention-error" role="status">{{ storageError }}</p>
    <p v-else-if="storage?.supported === false" class="retention-meta">当前数据库不提供 MySQL 占用统计</p>
    <template v-else-if="storage?.supported">
      <dl class="binlog-stats">
        <div><dt>Binlog 占用</dt><dd>{{ binlogSize }}</dd></div>
        <div><dt>配置保留期</dt><dd>{{ binlogRetention }}</dd></div>
        <div><dt>采集时间</dt><dd>{{ formatDate(storage.collectedAt) }}</dd></div>
      </dl>
      <el-table :data="storage.tables || []" row-key="table" empty-text="暂无相关表">
        <el-table-column label="表" min-width="190">
          <template #default="{ row }">{{ tableLabels[row.table] || row.table }}</template>
        </el-table-column>
        <el-table-column label="数据与索引" min-width="110" align="right">
          <template #default="{ row }">{{ formatSize(row.dataIndexBytes) }}</template>
        </el-table-column>
        <el-table-column label="表空间占用" min-width="115" align="right">
          <template #default="{ row }">{{ formatSize(row.allocatedBytes) }}</template>
        </el-table-column>
        <el-table-column label="内部可复用" min-width="115" align="right"><template #default="{row}">{{ formatSize(row.reusableBytes) }}</template></el-table-column>
      </el-table>
      <p class="retention-meta">数据与索引为估算；表空间是磁盘分配；内部空闲可供后续写入复用。未执行空间整理或 Binlog 修改。</p>
    </template>
  </section>

  <el-dialog v-model="editVisible" title="Nginx 保留设置" width="min(480px, 94vw)" :close-on-click-modal="false">
    <p class="selection-summary">{{ edited.length === 1 ? edited[0].name : `已选 ${edited.length} 个数据源` }}</p>
    <el-form label-position="top" @submit.prevent>
      <el-form-item label="访问明细保留天数">
        <el-input-number v-model="editDays" :min="1" :max="3650" :precision="0" />
      </el-form-item>
      <el-form-item v-for="field in independentFields" :key="field.key" :label="`${field.label}保留天数`"><el-input-number v-model="editIndependent[field.key]" :min="1" :max="3650" :precision="0" placeholder="保持现有设置" /></el-form-item>
      <el-form-item label="解析失败样本保留天数（0 跟随采集任务）">
        <el-input-number v-model="editSampleDays" :min="0" :max="3650" :precision="0" placeholder="保持现有设置" />
      </el-form-item>
      <el-form-item label="自动清理">
        <el-switch v-model="editAutoCleanup" aria-label="自动清理" />
      </el-form-item>
      <el-form-item v-if="edited.length === 1" label="额外过滤成功状态轮询">
        <el-switch v-model="editExclude" aria-label="额外过滤成功状态轮询" />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="editVisible = false">取消</el-button>
      <el-button type="primary" :disabled="!editDays" :loading="saving" @click="applyPolicies">保存设置</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="previewVisible" :title="previewSource ? `预览清理 · ${previewSource.name}` : '预览清理'"
    width="min(640px, 94vw)">
    <el-form inline label-position="top" @submit.prevent>
      <el-form-item label="访问明细保留天数">
        <el-input-number v-model="previewDays" :min="1" :max="3650" :precision="0" :disabled="previewLoading"
          @change="previewResult = null" />
      </el-form-item>
      <el-form-item label="&nbsp;">
        <el-button type="primary" :disabled="!previewDays" :loading="previewLoading" @click="runPreview">计算待清理行数</el-button>
      </el-form-item>
    </el-form>
    <p v-if="previewError" class="retention-error" role="status">{{ previewError }}</p>
    <template v-if="previewResult">
      <div class="retention-heading preview-summary">
        <strong>{{ number.format(previewResult.totalRows) }} 行</strong>
        <span>明细截止 {{ formatDate(previewResult.detailCutoff) }}</span>
        <span v-if="previewResult.parseFailureCutoff">失败样本截止 {{ formatDate(previewResult.parseFailureCutoff) }}</span>
      </div>
      <p class="retention-meta">旧访问表已停止新增，现有 {{ number.format(previewResult.legacyStoredRows || 0) }} 行历史仍可查询；本预览不执行清理。</p>
      <el-table :data="previewRows" max-height="340" empty-text="暂无待清理记录">
        <el-table-column label="数据" prop="label" min-width="140" />
        <el-table-column label="截止时间" min-width="170"><template #default="{row}">{{ formatDate(row.cutoff) }}</template></el-table-column>
        <el-table-column label="待清理行数" width="120" align="right">
          <template #default="{ row }">{{ number.format(row.count) }}</template>
        </el-table-column>
      </el-table>
    </template>
    <template #footer>
      <el-button @click="previewVisible = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, reactive } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import DatabaseHistoryRetentionPanel from './DatabaseHistoryRetentionPanel.vue'
import {
  cleanupNginxRetention, getNginxRetentionPolicies, saveNginxRetentionPolicies,
  type NginxRetentionPolicy, type RetentionCleanupResult
} from '@/api/nginx'
import { getAuditRetentionPreview, type AuditRetentionPreview, getMySQLStorageUsage, type MySQLStorageUsage } from '@/api/system'

const number = new Intl.NumberFormat('zh-CN')
const date = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'medium', hour12: false })
const formatDate = (value?: string) => {
  if (!value) return '—'
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? '—' : date.format(parsed)
}
const formatSize = (bytes?: number | null) => {
  if (bytes == null) return '不可用'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let scale = 0
  while (scale < units.length - 1 && bytes >= 1024) {
    bytes /= 1024
    scale++
  }
  return `${bytes.toFixed(scale ? 2 : 0)} ${units[scale]}`
}
const errorMessage = (error: unknown, fallback: string) =>
  typeof error === 'object' && error && 'message' in error && typeof error.message === 'string'
    ? error.message : fallback

const auditPreview=ref<AuditRetentionPreview>()
const auditPreviewLoading=ref(false),auditPreviewError=ref('')
const auditClassLabels:Record<string,string>={transport:'历史机器传输',standard:'普通审计',critical:'关键操作与异常'}
const loadAuditPreview=async()=>{auditPreviewLoading.value=true;auditPreviewError.value='';auditPreview.value=undefined;try{auditPreview.value=await getAuditRetentionPreview()}catch(error){auditPreviewError.value=errorMessage(error,'无法预览审计清理')}finally{auditPreviewLoading.value=false}}
const independentFields=[{'key': 'securityRetentionDays', 'label': '普通安全事件', 'days': 30}, {'key': 'securityHighRetentionDays', 'label': '高危安全事件', 'days': 90}, {'key': 'sessionRetentionDays', 'label': '会话', 'days': 14}, {'key': 'hourlyRetentionDays', 'label': '小时汇总', 'days': 90}, {'key': 'dailyRetentionDays', 'label': '日报', 'days': 180}, {'key': 'taskRetentionDays', 'label': '任务记录', 'days': 90}] as const
const editIndependent=reactive<Partial<Record<typeof independentFields[number]['key'],number>>>({})
const policies = ref<NginxRetentionPolicy[]>([])
const selection = ref<NginxRetentionPolicy[]>([])
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const loadingPolicies = ref(false)
const policyError = ref('')
const cleanupLabels: Record<string, string> = { running: '进行中', success: '完成', failed: '失败', warning: '有异常' }
const autoCleanupLabel = (row: NginxRetentionPolicy) => {
  if (!row.retentionAutoCleanupEnabled) return '关闭'
  return row.status === 1 ? '开启' : '数据源已停用'
}

const loadPolicies = async (targetPage: number) => {
  loadingPolicies.value = true
  policyError.value = ''
  try {
    const result = await getNginxRetentionPolicies(targetPage)
    selection.value = []
    policies.value = result.list
    page.value = result.page
    pageSize.value = result.pageSize
    total.value = result.total
  } catch (error) {
    policyError.value = errorMessage(error, '无法读取 Nginx 留存策略')
  } finally {
    loadingPolicies.value = false
  }
}
const refreshPolicies = () => loadPolicies(page.value)

const storage = ref<MySQLStorageUsage>()
const storageError = ref('')
const loadingStorage = ref(false)
const binlogSize = computed(() => {
  const binlog = storage.value?.binlog
  if (!binlog) return '不可用'
  if (!binlog.enabled) return '已关闭'
  const size = formatSize(binlog.sizeBytes)
  return binlog.fileCount == null ? size : `${size} / ${binlog.fileCount} 个文件`
})
const binlogRetention = computed(() => {
  const binlog = storage.value?.binlog
  if (!binlog?.enabled) return '—'
  if (binlog.retentionSeconds === 0) return '未设置到期时间'
  return `${number.format(binlog.retentionSeconds / 86400)} 天`
})
const tableLabels: Record<string, string> = {
  sys_operation_log: '操作审计',
  nginx_access_logs: 'Nginx 兼容访问日志',
  nginx_fact_access_logs: 'Nginx 访问明细',
  nginx_security_events: 'Nginx 安全事件',
  nginx_parse_failure_samples: 'Nginx 解析失败样本',
  nginx_collect_batches: 'Nginx 采集批次',
  database_capacity_snapshots: '数据库容量快照',
  database_replication_checks: '数据库复制检查',
  application_log_checks: '应用日志检查与异常证据',
  database_query_audits: '数据库查询审计',
  database_log_archive_events: '数据库归档事件',
  database_mysql_performance_samples: '数据库性能样本',
  availability_checks: '可用性检查'
}
const loadStorage = async () => {
  loadingStorage.value = true
  storageError.value = ''
  try {
    storage.value = await getMySQLStorageUsage()
  } catch (error) {
    storageError.value = errorMessage(error, '无法读取 MySQL 占用')
  } finally {
    loadingStorage.value = false
  }
}

const edited = ref<NginxRetentionPolicy[]>([])
const editVisible = ref(false)
const editDays = ref<number>()
const editSampleDays = ref<number>()
const editAutoCleanup = ref(false)
const editExclude = ref(false)
const saving = ref(false)
const editPolicies = (rows: NginxRetentionPolicy[]) => {
  edited.value = [...rows]
  for(const field of independentFields){ editIndependent[field.key]=rows.every(row=>row[field.key]===rows[0][field.key]) ? (rows[0][field.key] || field.days) : undefined }
  editDays.value = rows.every(row => row.retentionDays === rows[0].retentionDays) ? rows[0].retentionDays : undefined
  editSampleDays.value = rows.every(row => row.parseFailureRetentionDays === rows[0].parseFailureRetentionDays)
    ? rows[0].parseFailureRetentionDays : undefined
  editAutoCleanup.value = rows.every(row => row.retentionAutoCleanupEnabled)
  editExclude.value = rows[0].excludeAgentLogSuccess
  editVisible.value = true
}
const applyPolicies = async () => {
  const days = editDays.value
  const sampleDays = editSampleDays.value
  if (!days || saving.value) return
  saving.value = true
  try {
    if (editAutoCleanup.value && edited.value.some(row => !row.retentionAutoCleanupEnabled || row.retentionDays > days ||
      (sampleDays !== undefined && sampleDays !== row.parseFailureRetentionDays))) {
      const confirmed = await ElMessageBox.confirm(
        `保存所选数据源的独立留存策略和自动计划。当前删除执行已暂停，仅可预览；保存不会删除记录。`,
        '确认留存设置', { type: 'warning', confirmButtonText: '保存并启用', cancelButtonText: '返回' }
      ).then(() => true, () => false)
      if (!confirmed) return
    }
    const row = edited.value.length === 1 ? edited.value[0] : undefined
    const sameRetention = row && days === row.retentionDays && editAutoCleanup.value === row.retentionAutoCleanupEnabled
    await saveNginxRetentionPolicies({
      sourceIds: edited.value.map(item => item.id),
      retentionDays: sameRetention ? undefined : days,
      ...editIndependent,
      parseFailureRetentionDays: sampleDays,
      autoCleanupEnabled: sameRetention ? undefined : editAutoCleanup.value,
      excludeAgentLogSuccess: row ? editExclude.value : undefined
    })
    editVisible.value = false
    ElMessage.success('保留设置已保存')
    await refreshPolicies()
  } catch {
    // The request interceptor displays the server error.
  } finally {
    saving.value = false
  }
}

const previewVisible = ref(false)
const previewSource = ref<NginxRetentionPolicy>()
const previewDays = ref<number>()
const previewLoading = ref(false)
const previewResult = ref<RetentionCleanupResult | null>(null)
const previewError = ref('')
const previewFields: Array<[keyof RetentionCleanupResult, string]> = [
  ['legacyAccessLogRows', '兼容访问日志'], ['factAccessLogRows', '访问明细'], ['securityEventRows', '安全事件'],
  ['securityHighRows', '高危安全事件'], ['sessionRows', '会话'], ['legacyHourlyRows', '旧小时统计'], ['aggHourlyRows', '小时聚合'],
  ['dailyRows', '日报'], ['aggDomainDailyRows', '域名日聚合'], ['collectBatchRows', '采集批次'], ['parseFailureRows', '解析失败样本'],
  ['sessionRebuildJobRows', '会话重算任务'], ['securityActionRows', '安全处置'], ['securityActionExecutionRows', '处置执行'],
  ['importAuditRows', '导入审计'], ['exportAuditRows', '导出审计'], ['reportTaskRows', '报表任务'],
  ['reportSubscriptionAuditRows', '订阅审计'], ['retentionAuditRows', '清理审计'], ['policyAuditRows', '策略审计']
]
const previewRows = computed(() => {
  const result = previewResult.value
  if (!result) return []
  return previewFields.map(([key,label])=>({label,count:key==='securityEventRows'?Number(result.securityEventRows||0)-Number(result.securityHighRows||0):Number(result[key]||0),cutoff:key==='legacyAccessLogRows'||key==='factAccessLogRows'?result.detailCutoff:key==='sessionRows'?result.sessionCutoff:key==='securityEventRows'?result.securityCutoff:key==='securityHighRows'?result.securityHighCutoff:key==='legacyHourlyRows'||key==='aggHourlyRows'?result.hourlyCutoff:key==='dailyRows'||key==='aggDomainDailyRows'?result.dailyCutoff:key==='parseFailureRows'?result.parseFailureCutoff:result.taskCutoff})).filter(row=>row.count>0)

})
const openPreview = (row: NginxRetentionPolicy) => {
  previewSource.value = row
  previewDays.value = row.retentionDays
  previewResult.value = null
  previewError.value = ''
  previewVisible.value = true
}
const runPreview = async () => {
  const source = previewSource.value
  const days = previewDays.value
  if (!source || !days || previewLoading.value) return
  previewResult.value = null
  previewError.value = ''
  previewLoading.value = true
  try {
    const data = await cleanupNginxRetention({ sourceId: source.id, retentionDays: days, dryRun: true })
    if (previewSource.value === source && previewDays.value === days) previewResult.value = data.result
  } catch (error) {
    if (previewSource.value === source) previewError.value = errorMessage(error, '无法预览待清理记录')
  } finally {
    previewLoading.value = false
  }
}

onMounted(() => {
  void refreshPolicies()
  void loadStorage()
})
</script>

<style scoped>
.retention-section {
  padding-top: 20px;
  margin-top: 24px;
  border-top: 1px solid var(--el-border-color-light);
}
.retention-heading, .retention-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.retention-heading {
  justify-content: space-between;
  margin-bottom: 12px;
}
.retention-heading h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
}
.retention-actions :deep(.el-button + .el-button) { margin-left: 0; }
.retention-link { color: var(--el-color-primary); font-size: 14px; }
.retention-meta { color: var(--el-text-color-secondary); font-size: 12px; }
.retention-error { color: var(--el-color-danger); }
.retention-pagination { margin-top: 12px; justify-content: flex-end; }
.binlog-stats {
  display: flex;
  flex-wrap: wrap;
  column-gap: 40px;
  row-gap: 12px;
  margin: 0 0 14px;
  padding: 14px 16px;
  background: var(--el-fill-color-light);
}
.binlog-stats dt { font-size: 12px; color: var(--el-text-color-secondary); }
.binlog-stats dd { margin: 6px 0 0; font-weight: 600; font-variant-numeric: tabular-nums; }
.selection-summary { margin: 0 0 16px; }
.preview-summary { justify-content: flex-start; }
</style>
