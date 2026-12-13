<template>
  <main class="application-logs-page">
    <AssetPageHeader title="日志监控" :description="selected ? selected.hostIp + ' / ' + selected.source.application : undefined">
      <template #icon><el-icon><Document /></el-icon></template>
      <template #actions>
        <el-button v-if="selectedId" @click="back">返回应用列表</el-button>
        <el-button :icon="Refresh" :loading="loading" @click="refresh">刷新</el-button>
        <template v-if="!selectedId">
          <el-button @click="templateManager?.open()">规则模板</el-button>
          <el-button @click="bulkImport?.open(hostFilter)">批量接入</el-button>
          <el-button class="asset-primary-action" :icon="Plus" @click="editSource()">新增日志源</el-button>
        </template>
        <el-button v-else-if="selected?.canEdit" @click="editSource(selected.source)">日志源设置</el-button>
      </template>
    </AssetPageHeader>
    <el-alert v-if="pageError" :title="pageError" type="error" :closable="false" show-icon />
    <section v-if="!selectedId" class="asset-table-panel">
      <div class="asset-filter-bar asset-filter-bar--inline">
        <div class="asset-filter-fields">
          <el-input v-model="search" class="asset-filter-search" :prefix-icon="Search" clearable placeholder="搜索应用、主机或名称" aria-label="搜索日志源" />
          <el-select v-model="hostFilter" class="asset-filter-select" clearable placeholder="全部主机" aria-label="筛选主机">
            <el-option v-for="host in options.hosts" :key="host.id" :label="host.name + ' (' + host.ip + ')'" :value="host.id" />
          </el-select>
          <el-select v-model="healthFilter" class="asset-filter-select" clearable placeholder="全部采集状态" aria-label="筛选采集状态">
            <el-option label="采集正常" value="healthy" />
            <el-option label="等待接入" value="waiting" />
            <el-option label="积压补传中" value="backfilling" />
            <el-option label="采集异常" value="error" />
            <el-option label="心跳超时" value="stale" />
            <el-option label="已暂停" value="disabled" />
          </el-select>
        </div>
      </div>
      <div v-if="checkedSources.length" class="bulk-source-toolbar"><strong>已选择 {{ checkedSources.length }} 项</strong><div><el-button :disabled="controlBusy" @click="runBulk('start')">批量启动</el-button><el-button :disabled="controlBusy" @click="runBulk('pause')">批量暂停</el-button><el-button type="danger" plain :disabled="controlBusy" @click="askDelete(checkedSources)">批量删除</el-button><el-button link :disabled="controlBusy" @click="sourceTable?.clearSelection()">取消选择</el-button></div></div>
      <el-table ref="sourceTable" class="asset-list-table log-source-table" :data="filteredSources" row-key="source.id" v-loading="loading" empty-text="暂无应用日志源" @selection-change="rows => checkedSources = rows">
        <el-table-column type="selection" width="44" :selectable="row => row.canEdit && !controlBusy" reserve-selection />
        <el-table-column label="应用 / 日志源" min-width="206"><template #default="{ row }"><button type="button" class="text-link source-name" @click="open(row.source.id)">{{ row.source.application }}</button><div class="secondary">{{ row.source.name }}</div></template></el-table-column>
        <el-table-column label="作用主机" min-width="145"><template #default="{ row }"><span>{{ row.hostIp }}</span><div v-if="row.hostName !== row.hostIp" class="secondary">{{ row.hostName }}</div></template></el-table-column>
        <el-table-column label="采集方式" width="100"><template #default="{ row }">{{ row.source.collectorMode === 'agent' ? 'Agent' : '独立采集器' }}</template></el-table-column>
        <el-table-column label="启用状态" width="96"><template #default="{ row }"><el-tag :type="row.source.enabled ? 'success' : 'info'">{{ row.source.enabled ? '已启动' : '已暂停' }}</el-tag></template></el-table-column>
        <el-table-column label="采集状态" min-width="115"><template #default="{ row }"><el-tag :type="collectionTone(row)" :title="row.source.controlError || row.source.collectorError || row.source.lastPushError">{{ collectionName(row) }}</el-tag></template></el-table-column>
        <el-table-column prop="ruleCount" label="启用规则" width="88" />
        <el-table-column label="当前告警" width="88"><template #default="{ row }"><span :class="{ danger: row.firingCount > 0 }">{{ row.firingCount }}</span></template></el-table-column>
        <el-table-column label="最近日志" min-width="172"><template #default="{ row }"><span class="log-time">{{ time(row.source.lastIngestedAt) }}</span></template></el-table-column>
        <el-table-column label="操作" width="154" fixed="right" align="right">
          <template #default="{ row }">
            <div class="asset-row-actions">
              <el-button link type="primary" @click="open(row.source.id)">查看</el-button>
              <template v-if="row.canEdit">
                <el-button link type="primary" :disabled="controlBusy" @click="editSource(row.source)">编辑</el-button>
                <el-dropdown trigger="click" :disabled="controlBusy">
                  <el-button
                    link
                    type="primary"
                    :disabled="controlBusy"
                    :loading="controlSourceId === row.source.id"
                    :aria-label="'更多日志源操作 ' + row.source.application"
                  >
                    更多<el-icon><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item @click="toggleSource(row)">{{ row.source.enabled ? '暂停' : '启动' }}</el-dropdown-item>
                      <el-dropdown-item class="source-delete-action" divided @click="askDelete([row])">删除</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </template>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </section>
    <template v-else-if="detailSource">
      <section class="source-overview asset-table-panel"><div><h2>{{ detailSource.application }}</h2><el-tag v-if="selected" :type="collectionTone(selected)">{{ collectionName(selected) }}</el-tag><span>{{ selected?.hostIp }}</span><span v-if="detailSource.enabledAt">本次启动 {{ time(detailSource.enabledAt) }}</span></div><div class="detail-source-actions"><span v-if="detailSource.collectorMode === 'agent'">Agent · {{ detailSource.activeFiles || 0 }} 个文件</span><template v-if="selected?.canEdit"><el-button :disabled="controlBusy" :loading="controlSourceId === detailSource.id" @click="toggleSource(selected)">{{ detailSource.enabled ? '暂停采集' : '启动采集' }}</el-button><el-button type="danger" plain :disabled="controlBusy" @click="askDelete([selected])">删除日志源</el-button></template></div><el-button v-if="detailSource.collectorMode !== 'agent' && selected?.canEdit" :disabled="!detailSource.enabled" @click="downloadCollector(detailSource.id)">下载采集配置</el-button><p v-if="detailSource.enabled && (detailSource.controlError || !['healthy', 'disabled', 'backfilling'].includes(detailHealth))" class="health-message">{{ detailSource.controlError || detailSource.collectorError || detailSource.lastPushError || (detailHealth === 'waiting' ? '等待 Agent 同步配置' : '采集心跳超时') }}</p><div v-if="detailSource.enabled && detailHealth === 'backfilling'" class="backfill-progress" role="status"><span>待传 {{ detailSource.pendingBatches || 0 }} 批（{{ formatBytes(detailSource.pendingBytes) }}）</span><span>待读 {{ formatBytes(detailSource.unreadBytes) }}</span><span v-if="detailSource.oldestPendingAt">最早待传 {{ time(detailSource.oldestPendingAt) }}</span></div><p v-if="detailSource.collectorWarning" class="health-message">{{ detailSource.collectorWarning }}</p></section>
      <section class="asset-tab-panel">
        <el-tabs v-model="activeTab" class="asset-tabs" @tab-change="tabChanged">
          <el-tab-pane label="日志查询" name="logs">
            <div class="query-toolbar"><el-date-picker v-model="range" type="datetimerange" range-separator="至" start-placeholder="开始时间" end-placeholder="结束时间" :disabled="live" /><el-select v-model="query.level" clearable placeholder="全部级别" aria-label="日志级别"><el-option v-for="level in levels" :key="level" :label="level" :value="level" /></el-select><el-input v-model="query.pattern" clearable placeholder="搜索日志内容" @keyup.enter="runQuery" /><el-checkbox v-model="query.regex">正则</el-checkbox><el-button type="primary" :loading="queryLoading" @click="runQuery">查询</el-button><el-switch v-model="live" active-text="实时" /></div>
            <el-alert v-if="queryError" :title="queryError" type="error" :closable="false" /><el-alert v-if="truncated" title="匹配记录超过 500 条，请缩小时间范围或增加筛选条件" type="warning" :closable="false" />
            <ApplicationLogReader :lines="lines" :loading="queryLoading" :queried="queried" @context="showContext" />
          </el-tab-pane>
          <el-tab-pane label="历史补采" name="history" lazy>
            <ApplicationLogHistory v-if="activeTab === 'history'" :key="detailSource.id" :source="detailSource"
              :can-edit="!!selected?.canEdit" :agent-version="options.hosts.find(host => host.id === detailSource?.hostId)?.agentVersion" />
          </el-tab-pane>
          <el-tab-pane label="告警规则" name="rules"><div class="section-toolbar"><span>{{ rules.length }} 条规则</span><el-button v-if="selected?.canEdit" type="primary" :icon="Plus" @click="editRule()">新增规则</el-button></div><el-table :data="rules" empty-text="暂无日志告警规则">
            <el-table-column prop="name" label="规则" min-width="180" />
            <el-table-column label="告警条件" min-width="320"><template #default="{ row }">{{ applicationLogCondition(row) }}</template></el-table-column>
            <el-table-column label="最近检测" min-width="125"><template #default="{ row }">{{ row.currentCount == null ? '—' : `${row.currentCount} 次` }}<div class="secondary">{{ time(row.lastEvaluatedAt) }}</div></template></el-table-column>
            <el-table-column label="状态" width="115"><template #default="{ row }"><el-tag :type="ruleTone(row.status)" :title="row.lastError">{{ ruleName(row.status) }}</el-tag></template></el-table-column>
            <el-table-column label="启用" width="85"><template #default="{ row }"><el-switch :model-value="row.enabled" :disabled="!selected?.canEdit" @change="value => toggleRule(row, !!value)" /></template></el-table-column>
            <el-table-column label="操作" width="180"><template #default="{ row }"><div class="row-actions"><el-button link type="primary" @click="inspectRule(row)">预览</el-button><el-button v-if="selected?.canEdit" link type="primary" @click="editRule(row)">编辑</el-button><el-button v-if="selected?.canEdit" link type="danger" @click="removeRule(row)">删除</el-button></div></template></el-table-column>
          </el-table></el-tab-pane>
          <el-tab-pane label="告警记录" name="incidents"><div class="section-toolbar"><span>共 {{ incidentTotal }} 次</span><el-button :loading="incidentLoading" @click="loadIncidents">刷新记录</el-button></div><el-table :data="incidents" v-loading="incidentLoading" empty-text="暂无告警记录">
            <el-table-column type="expand" width="40"><template #default="{ row }"><div class="incident-details"><dl><dt>告警条件</dt><dd>{{ row.condition }}</dd><dt>触发次数</dt><dd>{{ row.triggerCount }} 次</dd><dt>最近命中</dt><dd>{{ time(row.lastMatchedAt) }}</dd><template v-if="row.closeReason"><dt>关闭原因</dt><dd>{{ row.closeReason }}</dd></template></dl><ApplicationLogReader :lines="row.samples || []" title="触发证据" queried @context="showContext" /></div></template></el-table-column>
            <el-table-column prop="ruleName" label="规则" min-width="210" /><el-table-column label="状态" width="110"><template #default="{ row }"><el-tag :type="row.status === 'firing' ? 'danger' : row.status === 'recovered' ? 'success' : 'info'">{{ incidentName(row.status) }}</el-tag></template></el-table-column>
            <el-table-column label="发生时间" min-width="180"><template #default="{ row }">{{ time(row.startedAt) }}</template></el-table-column><el-table-column label="恢复 / 关闭时间" min-width="180"><template #default="{ row }">{{ time(row.recoveredAt || row.closedAt) }}</template></el-table-column><el-table-column label="持续时间" min-width="125"><template #default="{ row }">{{ duration(row.startedAt, row.endedAt) }}</template></el-table-column><el-table-column label="操作" width="95"><template #default="{ row }"><el-button v-if="row.status === 'firing' && selected?.canEdit" link type="primary" @click="closeIncident(row)">关闭</el-button><span v-else>—</span></template></el-table-column>
          </el-table><el-pagination v-if="incidentTotal > 20" v-model:current-page="incidentPage" :page-size="20" :total="incidentTotal" layout="total, prev, pager, next" @current-change="loadIncidents" /></el-tab-pane>
        </el-tabs>
      </section>
    </template>
    <el-skeleton v-else-if="loading" :rows="8" animated />
    <ApplicationLogSourceEditor ref="sourceEditor" :hosts="options.hosts" @saved="refresh" />
    <el-drawer v-model="ruleVisible" :title="ruleForm.id ? '编辑日志规则' : '新增日志规则'" size="min(650px, 100vw)" append-to-body class="application-log-rule-drawer">
      <div v-if="!ruleForm.id" class="presets"><el-button v-for="preset in presets" :key="preset.key" @click="applyPreset(preset.key)">{{ preset.name }}</el-button></div>
      <el-form label-position="top"><el-form-item label="规则名称" required><el-input v-model="ruleForm.name" maxlength="120" /></el-form-item><div class="form-grid"><el-form-item label="日志级别"><el-select v-model="ruleForm.level" clearable placeholder="全部级别"><el-option v-for="level in levels" :key="level" :value="level" /></el-select></el-form-item><el-form-item label="告警级别"><el-select v-model="ruleForm.severity"><el-option label="警告" value="warning" /><el-option label="严重" value="critical" /></el-select></el-form-item></div><el-form-item label="匹配内容"><el-input v-model="ruleForm.pattern" maxlength="500" placeholder="关键词或正则表达式" /></el-form-item><el-form-item><el-checkbox v-model="ruleForm.regex">使用正则表达式</el-checkbox></el-form-item><el-form-item label="排除内容"><el-input v-model="ruleForm.exclude" maxlength="500" placeholder="忽略包含此内容的日志" /></el-form-item><div class="form-grid"><el-form-item label="统计窗口"><el-select v-model="ruleForm.windowSeconds"><el-option v-for="minutes in [1, 5, 10, 15, 30, 60]" :key="minutes" :label="`${minutes} 分钟`" :value="minutes * 60" /></el-select></el-form-item><el-form-item label="触发次数 ≥"><el-input-number v-model="ruleForm.threshold" :min="1" :max="1000000" /></el-form-item><el-form-item label="连续触发轮数"><el-input-number v-model="ruleForm.triggerCount" :min="1" :max="20" /></el-form-item><el-form-item label="恢复方式"><el-select v-model="ruleForm.manualRecovery"><el-option label="自动恢复" :value="false" /><el-option label="人工确认关闭" :value="true" /></el-select></el-form-item><el-form-item v-if="!ruleForm.manualRecovery" label="恢复次数 ≤"><el-input-number v-model="ruleForm.recoverThreshold" :min="0" :max="Math.max(0, ruleForm.threshold - 1)" /></el-form-item><el-form-item v-if="!ruleForm.manualRecovery" label="连续恢复轮数"><el-input-number v-model="ruleForm.recoverCount" :min="1" :max="20" /></el-form-item></div><el-form-item label="通知通道"><el-select v-model="ruleForm.channelIds" multiple clearable placeholder="选择已有告警通道"><el-option v-for="channel in options.channels" :key="channel.id" :label="channel.name" :value="channel.id" /></el-select></el-form-item><div class="form-grid"><el-form-item label="重复通知间隔"><el-select v-model="ruleForm.repeatSeconds"><el-option v-for="minutes in [1, 5, 10, 30, 60, 120, 1440]" :key="minutes" :label="`${minutes} 分钟`" :value="minutes * 60" /></el-select></el-form-item><el-form-item label="启用规则"><el-switch v-model="ruleForm.enabled" /></el-form-item></div></el-form>
      <section v-if="preview" class="rule-preview"><div class="preview-heading"><strong>{{ preview.count }} 次匹配</strong><el-tag :type="healthTone(preview.collectorHealth)">{{ healthName(preview.collectorHealth) }}</el-tag></div><pre v-for="(line, i) in preview.lines" :key="i">{{ line.message }}</pre><p v-if="!preview.lines.length">此统计窗口内没有匹配记录</p></section>
      <template #footer><el-button @click="ruleVisible = false">取消</el-button><el-button :loading="previewLoading" @click="runPreview">预览匹配</el-button><el-button type="primary" :loading="savingRule" @click="saveRule">保存规则</el-button></template>
    </el-drawer>
    <el-dialog v-model="previewVisible" title="规则匹配预览" width="min(850px, 95vw)"><template v-if="preview"><div class="preview-heading"><strong>{{ preview.count }} 次匹配</strong><el-tag :type="healthTone(preview.collectorHealth)">{{ healthName(preview.collectorHealth) }}</el-tag></div><p>{{ preview.condition }}</p><ApplicationLogReader :lines="preview.lines" queried :context-enabled="false" /></template></el-dialog>
    <el-drawer v-model="contextVisible" title="日志上下文" size="min(950px, 100vw)" append-to-body><el-alert v-if="contextError" :title="contextError" type="error" :closable="false" /><ApplicationLogReader :lines="contextLines" :loading="contextLoading" queried :context-enabled="false" /></el-drawer>
    <el-dialog v-model="deleteVisible" :title="deleteTargets.length > 1 ? '批量删除日志源' : '删除日志源'" width="min(720px, 96vw)" :close-on-click-modal="!controlBusy" :show-close="!controlBusy" :close-on-press-escape="!controlBusy">
      <p class="delete-message">确认删除以下 {{ deleteTargets.length }} 个日志源？采集和日志告警将停止，业务日志文件保留。</p>
      <el-table :data="deleteTargets" max-height="320"><el-table-column prop="source.application" label="应用" min-width="260" /><el-table-column prop="hostIp" label="作用主机" min-width="150" /></el-table>
      <template #footer><el-button :disabled="controlBusy" @click="deleteVisible = false">取消</el-button><el-button type="danger" :loading="controlBusy" @click="performControl('delete', deleteTargets)">确认删除</el-button></template>
    </el-dialog>
    <el-dialog v-model="controlResultsVisible" title="批量操作结果" width="min(800px, 96vw)" :close-on-click-modal="!controlBusy" :show-close="!controlBusy" :close-on-press-escape="!controlBusy">
      <div class="control-counts"><span>已处理 {{ controlResults.filter(r => ['updated', 'deleted'].includes(r.status)).length }}</span><span>已跳过 {{ controlResults.filter(r => r.status === 'skipped').length }}</span><span>失败 {{ controlResults.filter(r => r.status === 'failed').length }}</span></div>
      <el-table :data="controlResults" max-height="400"><el-table-column prop="application" label="应用" min-width="240" /><el-table-column label="结果" width="100"><template #default="{ row }"><el-tag :type="row.status === 'failed' ? 'danger' : row.status === 'skipped' ? 'info' : 'success'">{{ controlResultName(row.status) }}</el-tag></template></el-table-column><el-table-column prop="message" label="详情" min-width="220" /></el-table>
      <template #footer><el-button :disabled="controlBusy" @click="controlResultsVisible = false">关闭</el-button><el-button v-if="controlResults.some(r => r.status === 'failed')" type="primary" :loading="controlBusy" @click="retryControl">重试失败项</el-button></template>
    </el-dialog>
    <ApplicationLogBulkImport ref="bulkImport" :hosts="options.hosts" :channels="options.channels" @completed="refresh" />
    <ApplicationLogTemplates ref="templateManager" :sources="sources" :channels="options.channels" @completed="refresh" />
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ArrowDown, Document, Plus, Refresh, Search } from '@element-plus/icons-vue'
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import { applicationLogCondition, bulkControlApplicationLogs, setApplicationLogSourceState, closeApplicationLogIncident, deleteApplicationLogRule, getApplicationLogCollector, getApplicationLogIncidents, getApplicationLogOptions, getApplicationLogSource, listApplicationLogSources, previewApplicationLogRule, queryApplicationLogs, saveApplicationLogRule } from '@/api/applicationLogs'
import type { ApplicationLogIncident, ApplicationLogItem, ApplicationLogLine, ApplicationLogRule, ApplicationLogSource, ApplicationLogControlAction, ApplicationLogControlResult } from '@/api/applicationLogs'
import ApplicationLogReader from './ApplicationLogReader.vue'
import ApplicationLogSourceEditor from './ApplicationLogSourceEditor.vue'
import ApplicationLogHistory from './ApplicationLogHistory.vue'
import ApplicationLogBulkImport from './ApplicationLogBulkImport.vue'
import ApplicationLogTemplates from './ApplicationLogTemplates.vue'
const bulkImport = ref<InstanceType<typeof ApplicationLogBulkImport>>()
const templateManager = ref<InstanceType<typeof ApplicationLogTemplates>>()
const route = useRoute(), router = useRouter()
const sources = ref<ApplicationLogItem[]>([]), selectedId = ref(Number(route.query.sourceId) || 0)
const selected = computed(() => sources.value.find(row => row.source.id === selectedId.value))
const options = reactive<{ hosts: { id: number; name: string; ip: string; agentVersion?: string }[]; channels: { id: number; name: string; channelType: string }[] }>({ hosts: [], channels: [] })
const sourceTable = ref(), checkedSources = ref<ApplicationLogItem[]>([]), controlBusy = ref(false), controlSourceId = ref<number>()
const deleteVisible = ref(false), deleteTargets = ref<ApplicationLogItem[]>([]), controlResultsVisible = ref(false), controlResults = ref<ApplicationLogControlResult[]>([]), lastControlAction = ref<ApplicationLogControlAction>('pause')
const search = ref(''), hostFilter = ref<number | undefined>(Number(route.query.hostId) || undefined), healthFilter = ref(''), loading = ref(false), pageError = ref('')
const filteredSources = computed(() => sources.value.filter(item => (!hostFilter.value || item.source.hostId === hostFilter.value) && (!healthFilter.value || item.health === healthFilter.value) && `${item.source.name} ${item.source.application} ${item.hostName} ${item.hostIp}`.toLowerCase().includes(search.value.toLowerCase())))
const detailSource = ref<ApplicationLogSource>(), detailHealth = ref('waiting'), rules = ref<ApplicationLogRule[]>([]), activeTab = ref('logs')
const levels = ['ERROR', 'WARN', 'INFO', 'DEBUG']
const range = ref<[Date, Date]>([new Date(Date.now() - 15 * 60000), new Date()]), query = reactive({ level: '', pattern: '', regex: false })
const lines = ref<ApplicationLogLine[]>([]), queryLoading = ref(false), queried = ref(false), truncated = ref(false), queryError = ref(''), live = ref(false)
const incidents = ref<ApplicationLogIncident[]>([]), incidentTotal = ref(0), incidentPage = ref(1), incidentLoading = ref(false)
const sourceEditor = ref<InstanceType<typeof ApplicationLogSourceEditor>>()
const ruleVisible = ref(false), savingRule = ref(false), ruleForm = reactive<ApplicationLogRule>(emptyRule())
const preview = ref<{ count: number; lines: ApplicationLogLine[]; collectorHealth: string; condition: string }>(), previewLoading = ref(false), previewVisible = ref(false)
const contextVisible = ref(false), contextLoading = ref(false), contextLines = ref<ApplicationLogLine[]>([]), contextError = ref('')
let disposed = false, detailGeneration = 0, queryGeneration = 0
const presets = [{ key: 'error', name: 'ERROR 增多' }, { key: 'timeout', name: '请求超时' }, { key: 'connection', name: '连接失败' }, { key: 'oom', name: '内存溢出' }]
const healthName = (v: string) => (({ healthy: '采集正常', waiting: '等待接入', backfilling: '积压补传中', error: '采集异常', stale: '心跳超时', disabled: '已暂停' } as Record<string, string>)[v] || '待核实')
const healthTone = (v: string): 'success' | 'warning' | 'danger' | 'info' => v === 'healthy' ? 'success' : v === 'error' ? 'danger' : ['stale', 'backfilling'].includes(v) ? 'warning' : 'info'
const formatBytes = (value?: number) => { const bytes = Math.max(0, value || 0); return bytes >= 1048576 ? `${(bytes / 1048576).toFixed(1)} MiB` : bytes >= 1024 ? `${(bytes / 1024).toFixed(1)} KiB` : `${bytes} B` }
const collectionName = (row: ApplicationLogItem) => row.controlStatus === 'error' ? '同步失败' : row.controlStatus === 'pending' ? (row.source.enabled ? '启动待同步' : '暂停待同步') : healthName(row.health)
const collectionTone = (row: ApplicationLogItem): 'success' | 'warning' | 'danger' | 'info' => row.controlStatus === 'error' ? 'danger' : row.controlStatus === 'pending' ? 'warning' : healthTone(row.health)
const controlResultName = (s: string) => (({ updated: '已提交', deleted: '已删除', skipped: '已跳过', failed: '失败' } as Record<string, string>)[s] || s)
watch([search, hostFilter, healthFilter], () => { sourceTable.value?.clearSelection(); checkedSources.value = [] })
watch(filteredSources, rows => { const visibleIds = new Set(rows.map(r => r.source.id)); for (const row of checkedSources.value) if (!visibleIds.has(row.source.id)) sourceTable.value?.toggleRowSelection(row, false) })
const ruleName = (v: string) => (({ normal: '正常', firing: '告警中', pending: '待触发', no_data: '采集待核实', waiting: '等待检查', paused: '已停用' } as Record<string, string>)[v] || '等待检查')
const ruleTone = (v: string): 'success' | 'danger' | 'warning' | 'info' => v === 'normal' ? 'success' : v === 'firing' ? 'danger' : v === 'pending' ? 'warning' : 'info'
const incidentName = (v: string) => (({ firing: '告警中', recovered: '已恢复', closed: '已关闭' } as Record<string, string>)[v] || v)
const time = (v?: string) => v ? new Date(v).toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' }) : '—'
function duration(start: string, end?: string) { const seconds = Math.max(0, Math.floor(((end ? new Date(end).getTime() : Date.now()) - new Date(start).getTime()) / 1000)); return seconds < 60 ? `${seconds} 秒` : seconds < 3600 ? `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒` : `${Math.floor(seconds / 3600)} 小时 ${Math.floor(seconds % 3600 / 60)} 分` }
const errorText = (e: any) => e?.response?.data?.message || e?.message || '操作失败，请重试'
function emptyRule(): ApplicationLogRule { return { name: '', level: 'ERROR', pattern: '', regex: false, exclude: '', windowSeconds: 300, threshold: 20, triggerCount: 1, recoverThreshold: 0, recoverCount: 2, severity: 'warning', channelIds: [], repeatSeconds: 600, manualRecovery: false, enabled: true, revision: 0 } }
async function refresh() { loading.value = true; pageError.value = ''; try { const [a, b] = await Promise.all([listApplicationLogSources(), getApplicationLogOptions()]); if (disposed) return; sources.value = a.list; options.hosts = b.hosts; options.channels = b.channels; if (selectedId.value) await loadDetail() } catch (e) { if (!disposed) pageError.value = errorText(e) } finally { if (!disposed) loading.value = false } }
async function loadDetail() { const id = selectedId.value, version = ++detailGeneration; if (!id) return; try { const result = await getApplicationLogSource(id); if (disposed || version !== detailGeneration || id !== selectedId.value) return; detailSource.value = result.source; detailHealth.value = result.health; rules.value = result.rules; if (activeTab.value === 'incidents') await loadIncidents() } catch (e) { if (!disposed && version === detailGeneration) pageError.value = errorText(e) } }
async function open(id: number) { live.value = false; ++queryGeneration; selectedId.value = id; detailSource.value = undefined; rules.value = []; lines.value = []; incidents.value = []; incidentPage.value = 1; activeTab.value = 'logs'; queried.value = false; pageError.value = ''; await router.replace({ query: { ...route.query, sourceId: id } }); loading.value = true; await loadDetail(); loading.value = false; if (detailSource.value) await runQuery() }
function back() { ++detailGeneration; ++queryGeneration; live.value = false; selectedId.value = 0; detailSource.value = undefined; const q = { ...route.query }; delete q.sourceId; void router.replace({ query: q }); void refresh() }
async function tabChanged() { live.value = false; if (activeTab.value === 'incidents') await loadIncidents(); if (activeTab.value === 'rules') await loadDetail() }
async function runQuery() { const id = selectedId.value, version = ++queryGeneration; if (!id || !range.value?.[0] || !range.value?.[1]) return; queryLoading.value = true; queryError.value = ''; if (live.value) { const span = Math.max(60000, range.value[1].getTime() - range.value[0].getTime()); range.value = [new Date(Date.now() - span), new Date()] } try { const result = await queryApplicationLogs(id, { start: range.value[0].toISOString(), end: range.value[1].toISOString(), ...query, limit: 500 }); if (disposed || id !== selectedId.value || version !== queryGeneration) return; lines.value = result.lines; truncated.value = result.truncated; detailHealth.value = result.health; queried.value = true } catch (e) { if (!disposed && version === queryGeneration) { lines.value = []; queryError.value = errorText(e) } } finally { if (!disposed && version === queryGeneration) queryLoading.value = false } }
async function loadIncidents() { const id = selectedId.value; if (!id) return; incidentLoading.value = true; try { const response = await getApplicationLogIncidents(id, incidentPage.value); if (disposed || id !== selectedId.value) return; incidents.value = response.list; incidentTotal.value = response.total } catch (e) { pageError.value = errorText(e) } finally { incidentLoading.value = false } }
function editSource(source?: ApplicationLogSource) { void sourceEditor.value?.open(source) }
function askDelete(rows: ApplicationLogItem[]) { if (!rows.length || controlBusy.value) return; if (rows.length > 128) { ElMessage.warning('每次最多处理 128 项'); return }; deleteTargets.value = [...rows]; deleteVisible.value = true }
async function toggleSource(row: ApplicationLogItem) {
 if (controlBusy.value) return
 controlBusy.value = true; controlSourceId.value = row.source.id
 try { const result = await setApplicationLogSourceState(row.source.id, !row.source.enabled); sourceTable.value?.clearSelection(); ElMessage.success(result.changed ? (result.source.enabled ? '启动已提交，等待 Agent 同步' : '暂停已提交，等待 Agent 同步') : '已处于目标状态'); await refresh() } catch(e) { ElMessage.error(errorText(e)) } finally { controlBusy.value = false; controlSourceId.value = undefined }
}
async function runBulk(action: ApplicationLogControlAction) { if (!checkedSources.value.length || controlBusy.value) return; await performControl(action, [...checkedSources.value]) }
async function performControl(action: ApplicationLogControlAction, rows: ApplicationLogItem[], retryIds?: number[]) {
 const ids = retryIds || rows.map(r => r.source.id)
 if (!ids.length || controlBusy.value) return
 if (ids.length > 128) { ElMessage.warning('每次最多处理 128 项'); return }
 controlBusy.value = true; lastControlAction.value = action
 try {
 const response = await bulkControlApplicationLogs(ids, action); controlResults.value = response.list; deleteVisible.value = false; sourceTable.value?.clearSelection(); checkedSources.value = []
 if (response.list.length > 1 || response.list.some(r => r.status === 'failed')) controlResultsVisible.value = true
 else ElMessage.success(response.list[0]?.message || '操作已提交')
 if (response.list.some(r => r.status === 'deleted' && r.sourceId === selectedId.value)) back(); else await refresh()
 } catch(e) { ElMessage.error(errorText(e)) } finally { controlBusy.value = false }
}
async function retryControl() { const ids = controlResults.value.filter(r => r.status === 'failed').map(r => r.sourceId); await performControl(lastControlAction.value, [], ids) }
async function downloadCollector(id: number) { try { await ElMessageBox.confirm('配置包包含专用采集凭据。重新生成后，旧采集配置将失效。', '生成采集配置', { confirmButtonText: '生成并下载', cancelButtonText: '取消', type: 'warning' }); const blob = await getApplicationLogCollector(id); const url = URL.createObjectURL(blob); const a = document.createElement('a'); a.href = url; a.download = `opshub-log-collector-${id}.zip`; a.click(); URL.revokeObjectURL(url); await refresh() } catch (e) { if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e)) } }
function editRule(rule?: ApplicationLogRule) { Object.assign(ruleForm, emptyRule(), rule ? { ...rule, channelIds: [...(rule.channelIds || [])] } : { id: undefined, sourceId: selectedId.value }); preview.value = undefined; ruleVisible.value = true }
function applyPreset(key: string) { const values = { error: { name: '错误日志持续增多', level: 'ERROR', pattern: '', regex: false, threshold: 20, manualRecovery: false, severity: 'warning' }, timeout: { name: '网关请求超时频繁', level: '', pattern: 'SocketTimeoutException|Read timed out|ConnectTimeoutException', regex: true, threshold: 10, manualRecovery: false, severity: 'warning' }, connection: { name: '下游连接失败', level: '', pattern: 'ConnectException|Connection refused', regex: true, threshold: 5, manualRecovery: false, severity: 'warning' }, oom: { name: 'JVM 内存溢出', level: '', pattern: 'OutOfMemoryError', regex: false, threshold: 1, manualRecovery: true, severity: 'critical' } }[key]; if (values) Object.assign(ruleForm, values) }
async function saveRule() { savingRule.value = true; try { await saveApplicationLogRule(selectedId.value, ruleForm); ruleVisible.value = false; ElMessage.success('规则已保存'); await refresh() } finally { savingRule.value = false } }
async function toggleRule(rule: ApplicationLogRule, enabled: boolean) { try { await saveApplicationLogRule(selectedId.value, { ...rule, enabled }); await refresh() } catch { await loadDetail() } }
async function removeRule(rule: ApplicationLogRule) { try { await ElMessageBox.confirm(`删除规则“${rule.name}”？`, '删除日志规则', { type: 'warning' }); await deleteApplicationLogRule(selectedId.value, rule.id!); await refresh() } catch (e) { if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e)) } }
async function runPreview() { previewLoading.value = true; try { preview.value = await previewApplicationLogRule(selectedId.value, ruleForm) } finally { previewLoading.value = false } }
async function inspectRule(rule: ApplicationLogRule) { previewLoading.value = true; try { preview.value = await previewApplicationLogRule(selectedId.value, rule); previewVisible.value = true } finally { previewLoading.value = false } }
async function closeIncident(row: ApplicationLogIncident) { try { await ElMessageBox.confirm('确认关闭该告警？后续再次满足规则条件时仍会触发新告警。', '关闭告警', { type: 'warning' }); await closeApplicationLogIncident(selectedId.value, row.id); await loadIncidents(); await refresh() } catch (e) { if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e)) } }
async function showContext(line: ApplicationLogLine) { const id = selectedId.value; contextVisible.value = true; contextLoading.value = true; contextLines.value = []; contextError.value = ''; try { const response = await queryApplicationLogs(id, { start: range.value[0].toISOString(), end: range.value[1].toISOString(), contextAt: line.timestamp, limit: 500 }); if (!disposed && id === selectedId.value) contextLines.value = response.lines.slice().reverse() } catch (e) { contextError.value = errorText(e) } finally { contextLoading.value = false } }
let liveTimer: ReturnType<typeof setInterval>, controlTimer: ReturnType<typeof setInterval>
onMounted(async () => { await refresh(); if (disposed) return; if (selectedId.value && detailSource.value) await runQuery(); if (disposed) return; controlTimer = setInterval(() => { if (!disposed && !controlBusy.value && !loading.value && sources.value.some(row => ['pending', 'error'].includes(row.controlStatus || '') || ['waiting', 'error', 'stale', 'backfilling'].includes(row.health))) void refresh() }, 5000); liveTimer = setInterval(() => { if (live.value && activeTab.value === 'logs' && !queryLoading.value) void runQuery() }, 10000) })
onBeforeUnmount(() => { disposed = true; ++detailGeneration; ++queryGeneration; clearInterval(liveTimer); clearInterval(controlTimer) })
</script>

<style scoped>
.application-logs-page { min-width: 0; }

.bulk-source-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 10px 16px;
  background: var(--el-fill-color-light);
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.bulk-source-toolbar > div,
.detail-source-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.bulk-source-toolbar :deep(.el-button + .el-button),
.detail-source-actions :deep(.el-button + .el-button) { margin-left: 0; }
.log-source-table :deep(.asset-row-actions) { flex-wrap: nowrap; }
.log-time { font-variant-numeric: tabular-nums; white-space: nowrap; }
.source-delete-action, .danger { color: var(--el-color-danger); }
.delete-message { line-height: 1.7; margin: 0 0 18px; }
.control-counts { display: flex; flex-wrap: wrap; gap: 12px 28px; margin-bottom: 20px; }

.text-link {
  background: none;
  border: 0;
  color: var(--el-color-primary);
  cursor: pointer;
  padding: 0;
  text-align: left;
  font: inherit;
}

.text-link:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 3px; }
.source-name { font-weight: 500; }
.source-name, .secondary { overflow-wrap: anywhere; }
.secondary { color: var(--el-text-color-secondary); font-size: 13px; margin-top: 4px; }

.source-overview {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 14px 16px;
  margin-bottom: 12px;
}

.source-overview > div { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; min-width: 0; }
.source-overview h2 { font-size: 20px; margin: 0; overflow-wrap: anywhere; }
.source-overview > div > span:not(.el-tag) { color: var(--el-text-color-regular); }
.backfill-progress { flex-basis: 100%; padding-top: 12px; border-top: 1px solid var(--el-border-color-lighter); font-size: 14px; }
.source-overview .backfill-progress > span, .health-message { color: var(--el-color-warning-dark-2); }
.health-message { flex-basis: 100%; margin: 0; overflow-wrap: anywhere; }
.query-toolbar { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; margin: 8px 0 16px; }
.query-toolbar .el-date-editor { max-width: 430px; flex: none; }
.query-toolbar .el-select { width: 125px; }
.query-toolbar .el-input { width: 260px; flex: 1; min-width: 150px; }
.section-toolbar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; margin: 6px 0 16px; }
.section-toolbar > span { color: var(--el-text-color-regular); }
.incident-details { padding: 16px 24px; }
.incident-details dl { display: grid; grid-template-columns: 90px minmax(0, 1fr); gap: 12px; margin: 0 0 10px; }
.incident-details dt { color: var(--el-text-color-regular); }
.incident-details dd { margin: 0; overflow-wrap: anywhere; }
.el-pagination { margin-top: 16px; justify-content: flex-end; flex-wrap: wrap; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 0 18px; }
.form-grid .el-select, .form-grid .el-input-number { width: 100%; }
.presets { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 22px; }
.presets .el-button { margin-left: 0; }
.rule-preview { background: var(--el-fill-color-light); border: 1px solid var(--el-border-color-lighter); border-radius: 8px; padding: 16px; }
.preview-heading { display: flex; gap: 16px; align-items: center; }
.rule-preview pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 13px; line-height: 1.7; }

@media (max-width: 650px) {
  .query-toolbar .el-date-editor { width: 100%; max-width: none; }
  .form-grid { grid-template-columns: 1fr; }
  .incident-details { padding: 12px; }
}
</style>

<style>
.application-log-source-drawer .el-select { width: 100%; }
</style>
