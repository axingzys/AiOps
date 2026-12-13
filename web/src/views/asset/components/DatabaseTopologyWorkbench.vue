<template>
  <div class="topology-panel">
    <el-alert
      title="拓扑支持 Redis、MongoDB、Elasticsearch / OpenSearch 以及 MySQL / PostgreSQL 主从关系的只读采集，所有查询写入统一审计。"
      type="info"
      show-icon
      :closable="false"
    />

    <div class="metadata-toolbar">
      <div class="metadata-selector">
        <span class="toolbar-label">数据库实例</span>
        <el-select
          :model-value="modelValue"
          placeholder="请选择拓扑实例"
          filterable
          class="metadata-instance-select"
          @update:model-value="emit('update:modelValue', $event)"
          @change="emit('instance-change')"
        >
          <el-option
            v-for="item in instances"
            :key="item.id"
            :label="`${item.name}（${item.dbTypeText || item.dbType} / ${item.endpoint || `${item.host}:${item.port}`}）`"
            :value="item.id"
          />
        </el-select>
        <el-tag v-if="currentInstance?.dbTypeText" type="success">
          {{ currentInstance.dbTypeText }}
        </el-tag>
      </div>
      <div class="topology-toolbar-actions">
        <el-button
          v-if="canCheck && currentInstance && relationalDatabaseTypes.has(currentInstance.dbType)"
          plain
          @click="openRelationMarkDialog"
        >
          标记复制关系
        </el-button>
        <el-button
          v-if="canCheck"
          :disabled="!modelValue"
          :loading="collectingId === modelValue"
          @click="emit('check-current')"
        >
          采集当前实例
        </el-button>
        <el-button
          v-if="canCheck"
          type="warning"
          plain
          :disabled="!result?.nodes?.length"
          :loading="collectingAll"
          @click="emit('check-related')"
        >
          立即采集相关实例
        </el-button>
        <el-button type="primary" :disabled="!modelValue" :loading="loading || autoRefreshing" @click="emit('refresh')">
          刷新拓扑
        </el-button>
      </div>
    </div>

    <div v-if="!modelValue" class="metadata-empty">
      <el-empty description="请选择已开通拓扑权限和拓扑能力的数据库实例" :image-size="82" />
    </div>
    <div v-else class="topology-content" v-loading="loading || autoRefreshing">
      <el-empty v-if="!result" description="点击刷新拓扑后查看结果" :image-size="82" />
      <template v-else>
        <div class="table-overview-cards diagnosis-cards">
          <div v-for="card in summaryCards" :key="card.key" class="table-overview-card">
            <span class="summary-label">{{ card.label }}</span>
            <strong>{{ card.value || '-' }}</strong>
            <div class="diagnosis-card-desc">{{ card.description }}</div>
          </div>
        </div>

        <el-alert
          v-if="result.message"
          :title="result.message"
          type="success"
          show-icon
          :closable="false"
          class="topology-message"
        />

        <div v-if="result.findings?.length" class="topology-section topology-findings-section">
          <div class="panel-title">
            <span>拓扑风险</span>
            <el-tag size="small" type="warning">{{ result.findings.length }}</el-tag>
          </div>
          <div class="topology-findings">
            <div
              v-for="item in result.findings"
              :key="`${item.level}-${item.category}-${item.title}-${item.nodeId || item.linkId || ''}`"
              class="topology-finding-item"
            >
              <el-tag size="small" :type="topologyFindingTag(item.level)">{{ topologyFindingLevelText(item.level) }}</el-tag>
              <div class="topology-finding-body">
                <strong>{{ item.title }}</strong>
                <span>{{ item.description || '-' }}</span>
                <span class="muted-text">{{ item.suggestion || '-' }}</span>
              </div>
              <el-button link type="primary" @click="emit('finding-action', item)">处理</el-button>
            </div>
          </div>
        </div>

        <div v-if="result.nodes?.length" class="topology-section topology-graph-section">
          <div class="panel-title topology-graph-header">
            <div class="topology-graph-heading">
              <span>关系图</span>
              <span class="topology-graph-summary">
                {{ result.nodes?.length || 0 }} 个节点 · {{ result.links?.length || 0 }} 条链路，点击查看详情
              </span>
            </div>
            <div class="topology-graph-meta">
              <div v-if="isRelationalTopologyResult(result)" class="topology-graph-legend" aria-label="节点角色图例">
                <span><i class="topology-legend-dot is-primary"></i>主节点</span>
                <span><i class="topology-legend-dot is-replica"></i>副本</span>
                <span><i class="topology-legend-dot is-delayed"></i>延迟副本</span>
              </div>
              <el-tag size="small" type="info">{{ result.topologyTypeText || result.topologyType || '-' }}</el-tag>
            </div>
          </div>
          <div ref="chartRef" class="topology-chart" :style="{ height: `${chartHeight}px` }"></div>
        </div>

        <div class="topology-grid">
          <div class="topology-section">
            <div class="panel-title">
              <span>拓扑节点</span>
              <el-tag size="small" type="info">{{ result.nodes?.length || 0 }}</el-tag>
            </div>
            <el-table :data="result.nodes || []" stripe height="360" class="modern-table">
              <el-table-column label="节点" min-width="150" show-overflow-tooltip>
                <template #default="{ row }">{{ row.name || row.id || '-' }}</template>
              </el-table-column>
              <el-table-column label="角色" width="130">
                <template #default="{ row }">
                  <el-tag size="small" :type="topologyRoleTag(row.role)">{{ row.roleText || row.role || '-' }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="地址" min-width="170" show-overflow-tooltip>
                <template #default="{ row }"><span class="mono">{{ row.address || '-' }}</span></template>
              </el-table-column>
              <el-table-column label="状态" width="110">
                <template #default="{ row }">
                  <el-tag size="small" :type="topologyStateTag(row.state)">{{ row.state || '-' }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="Slots / 延迟" min-width="180" show-overflow-tooltip>
                <template #default="{ row }">{{ row.slots || row.lagText || '-' }}</template>
              </el-table-column>
              <el-table-column label="版本" width="130">
                <template #default="{ row }">{{ row.version || '-' }}</template>
              </el-table-column>
              <el-table-column label="备注" min-width="180" show-overflow-tooltip>
                <template #default="{ row }">{{ row.message || '-' }}</template>
              </el-table-column>
              <el-table-column label="操作" width="100" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" @click="emit('select-node', row)">详情</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>

          <div class="topology-section">
            <div class="panel-title">
              <span>复制关系</span>
              <el-tag size="small" type="info">{{ result.links?.length || 0 }}</el-tag>
            </div>
            <el-table :data="result.links || []" stripe height="360" class="modern-table">
              <el-table-column label="源节点" min-width="160" show-overflow-tooltip>
                <template #default="{ row }">{{ row.sourceName || topologyNodeName(row.source) || row.source || '-' }}</template>
              </el-table-column>
              <el-table-column label="目标节点" min-width="160" show-overflow-tooltip>
                <template #default="{ row }">{{ row.targetName || topologyNodeName(row.target) || row.target || '-' }}</template>
              </el-table-column>
              <el-table-column label="关系" min-width="150" show-overflow-tooltip>
                <template #default="{ row }">{{ row.label || '-' }}</template>
              </el-table-column>
              <el-table-column label="延迟" width="110" align="right">
                <template #default="{ row }">{{ row.lagText || '-' }}</template>
              </el-table-column>
              <el-table-column label="状态" width="120">
                <template #default="{ row }">
                  <el-tag size="small" :type="topologyStateTag(row.state)">{{ row.state || '-' }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="备注" min-width="160" show-overflow-tooltip>
                <template #default="{ row }">{{ row.message || '-' }}</template>
              </el-table-column>
              <el-table-column label="操作" width="100" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" @click="emit('select-link', row)">详情</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>
        </div>

        <div v-if="result.shards?.length" class="topology-section">
          <div class="panel-title">
            <span>索引分片</span>
            <el-tag size="small" type="warning">{{ result.shards.length }}</el-tag>
          </div>
          <el-table :data="result.shards" stripe height="420" class="modern-table">
            <el-table-column label="索引" prop="index" min-width="220" show-overflow-tooltip />
            <el-table-column label="分片" prop="shard" width="90" align="center" />
            <el-table-column label="主副" width="90" align="center">
              <template #default="{ row }">
                <el-tag size="small" :type="row.primary ? 'success' : 'info'">{{ row.primary ? '主' : '副' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="120">
              <template #default="{ row }">
                <el-tag size="small" :type="topologyStateTag(row.state)">{{ row.state || '-' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="节点" prop="node" min-width="160" show-overflow-tooltip />
            <el-table-column label="地址" prop="address" min-width="140" show-overflow-tooltip />
            <el-table-column label="文档数" width="120" align="right">
              <template #default="{ row }">{{ formatNumber(row.docs) }}</template>
            </el-table-column>
            <el-table-column label="容量" width="120" align="right">
              <template #default="{ row }">{{ formatBytes(row.storeBytes) }}</template>
            </el-table-column>
          </el-table>
        </div>
      </template>
    </div>
  </div>

  <el-drawer
    :model-value="detailVisible"
    :title="detailTitle"
    size="520px"
    @update:model-value="emit('update:detailVisible', $event)"
  >
    <template v-if="selectedNode">
      <el-descriptions :column="1" border class="topology-detail-descriptions">
        <el-descriptions-item label="节点">{{ selectedNode.name || selectedNode.id || '-' }}</el-descriptions-item>
        <el-descriptions-item label="实例 ID">{{ detailInstanceId || '-' }}</el-descriptions-item>
        <el-descriptions-item label="地址"><span class="mono">{{ selectedNode.address || '-' }}</span></el-descriptions-item>
        <el-descriptions-item label="角色">
          <el-tag size="small" :type="topologyRoleTag(selectedNode.role)">{{ selectedNode.roleText || selectedNode.role || '-' }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="状态">
          <el-tag size="small" :type="topologyStateTag(selectedNode.state)">{{ selectedNode.state || '-' }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="延迟">{{ selectedNode.lagText || selectedNode.slots || '-' }}</el-descriptions-item>
        <el-descriptions-item label="最近采集">{{ selectedNode.metrics?.last_checked_at || selectedNode.updatedAt || '-' }}</el-descriptions-item>
        <el-descriptions-item label="说明">{{ selectedNode.message || '-' }}</el-descriptions-item>
      </el-descriptions>
    </template>
    <template v-else-if="selectedLink">
      <el-descriptions :column="1" border class="topology-detail-descriptions">
        <el-descriptions-item label="源节点">{{ selectedLink.sourceName || topologyNodeName(selectedLink.source) || selectedLink.source || '-' }}</el-descriptions-item>
        <el-descriptions-item label="目标节点">{{ selectedLink.targetName || topologyNodeName(selectedLink.target) || selectedLink.target || '-' }}</el-descriptions-item>
        <el-descriptions-item label="关系">{{ selectedLink.label || '-' }}</el-descriptions-item>
        <el-descriptions-item label="状态">
          <el-tag size="small" :type="topologyStateTag(selectedLink.state)">{{ selectedLink.state || '-' }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="延迟">{{ selectedLink.lagText || '-' }}</el-descriptions-item>
        <el-descriptions-item label="最近采集">{{ selectedLink.metrics?.last_checked_at || '-' }}</el-descriptions-item>
        <el-descriptions-item label="说明">{{ selectedLink.message || '-' }}</el-descriptions-item>
      </el-descriptions>
    </template>

    <div class="topology-detail-actions">
      <el-button
        v-if="canCheck"
        type="primary"
        :disabled="!detailInstanceId"
        :loading="collectingId === detailInstanceId"
        @click="emit('detail-check', detailInstanceId)"
      >
        采集该实例
      </el-button>
      <el-button v-if="canViewRaw" :disabled="!detailInstanceId" @click="emit('detail-raw', detailInstanceId)">原始采集</el-button>
      <el-button
        v-if="selectedLink && canDeleteRelation && detailReplicaRelationId"
        type="danger"
        plain
        @click="emit('delete-relation', detailReplicaRelationId)"
      >
        解除关系
      </el-button>
    </div>

    <div class="topology-detail-metrics">
      <div class="panel-title">
        <span>关键指标</span>
        <el-tag size="small" type="info">{{ detailMetricEntries.length }}</el-tag>
      </div>
      <el-table :data="detailMetricEntries" stripe max-height="420" class="modern-table">
        <el-table-column label="指标" min-width="180" show-overflow-tooltip>
          <template #default="{ row }">{{ topologyMetricLabel(row.key) }}</template>
        </el-table-column>
        <el-table-column label="值" min-width="220" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.value || '-' }}</span></template>
        </el-table-column>
      </el-table>
    </div>
  </el-drawer>

  <el-dialog
    :model-value="rawVisible"
    :title="rawTitle"
    width="860px"
    @update:model-value="emit('update:rawVisible', $event)"
  >
    <el-input :model-value="rawContent" type="textarea" :rows="22" readonly class="mono-textarea" />
    <template #footer>
      <el-button @click="emit('update:rawVisible', false)">关闭</el-button>
    </template>
  </el-dialog>

  <el-dialog
    :model-value="markVisible"
    title="标记复制关系"
    width="560px"
    destroy-on-close
    @update:model-value="emit('update:markVisible', $event)"
  >
    <el-form ref="markFormRef" :model="markForm" :rules="markRules" label-width="120px">
      <el-form-item label="副本实例" prop="replicaInstanceId">
        <el-select v-model="markForm.replicaInstanceId" placeholder="请选择副本实例" filterable class="full-width">
          <el-option
            v-for="item in replicationInstances"
            :key="item.id"
            :label="databaseInstanceOptionLabel(item)"
            :value="item.id"
          />
        </el-select>
      </el-form-item>
      <el-form-item label="来源主库" prop="primaryInstanceId">
        <el-select v-model="markForm.primaryInstanceId" placeholder="请选择来源主库" filterable class="full-width">
          <el-option
            v-for="item in markPrimaryOptions"
            :key="item.id"
            :label="databaseInstanceOptionLabel(item)"
            :value="item.id"
          />
        </el-select>
      </el-form-item>
      <el-form-item label="复制角色" prop="replicaRole">
        <el-select v-model="markForm.replicaRole" class="full-width">
          <el-option label="实时副本" value="realtime_replica" />
          <el-option label="延迟副本" value="delayed_replica" />
          <el-option label="Standby" value="standby" />
        </el-select>
      </el-form-item>
      <el-form-item v-if="markForm.replicaRole === 'delayed_replica'" label="计划延迟秒数">
        <el-input-number v-model="markForm.configuredDelaySeconds" :min="1" :max="2592000" class="full-width" />
      </el-form-item>
      <el-form-item label="备注">
        <el-input v-model="markForm.reason" type="textarea" :rows="3" maxlength="1000" show-word-limit />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:markVisible', false)">取消</el-button>
      <el-button type="primary" :loading="markSubmitting" @click="submitRelationMark">保存关系</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import * as echarts from 'echarts'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import type {
  DatabaseInstanceResult,
  DatabaseInstanceReplicaMarkPayload,
  DatabaseTopologyFinding,
  DatabaseTopologyLink,
  DatabaseTopologyNode,
  DatabaseTopologyResult
} from '@/api/database'

const props = withDefaults(defineProps<{
  modelValue?: number
  instances: DatabaseInstanceResult[]
  replicationInstances?: DatabaseInstanceResult[]
  result?: DatabaseTopologyResult
  loading?: boolean
  autoRefreshing?: boolean
  collectingId?: number
  collectingAll?: boolean
  active?: boolean
  canCheck?: boolean
  canViewRaw?: boolean
  canDeleteRelation?: boolean
  detailVisible?: boolean
  selectedNode?: DatabaseTopologyNode
  selectedLink?: DatabaseTopologyLink
  rawVisible?: boolean
  rawTitle?: string
  rawContent?: string
  markVisible?: boolean
  markSubmitting?: boolean
}>(), {
  modelValue: undefined,
  result: undefined,
  loading: false,
  autoRefreshing: false,
  collectingId: 0,
  collectingAll: false,
  active: true,
  canCheck: false,
  canViewRaw: false,
  canDeleteRelation: false,
  detailVisible: false,
  selectedNode: undefined,
  selectedLink: undefined,
  rawVisible: false,
  rawTitle: '',
  rawContent: '',
  replicationInstances: () => [],
  markVisible: false,
  markSubmitting: false
})

const emit = defineEmits<{
  'update:modelValue': [value: number | undefined]
  'update:detailVisible': [value: boolean]
  'update:rawVisible': [value: boolean]
  'update:markVisible': [value: boolean]
  'instance-change': []
  'check-current': []
  'check-related': []
  'refresh': []
  'finding-action': [item: DatabaseTopologyFinding]
  'select-node': [node: DatabaseTopologyNode]
  'select-link': [link: DatabaseTopologyLink]
  'detail-check': [instanceId: number]
  'detail-raw': [instanceId: number]
  'delete-relation': [relationId: number]
  'save-relation': [payload: DatabaseInstanceReplicaMarkPayload]
}>()

const relationalDatabaseTypes = new Set(['mysql', 'mariadb', 'postgresql'])
const retiredCardKeys = new Set([
  'min_protection_window',
  'protection_status',
  'preferred_protection_replica',
  'protection_window'
])

const chartRef = ref<HTMLElement>()
const markFormRef = ref<FormInstance>()
let chart: echarts.ECharts | null = null

const markForm = reactive<DatabaseInstanceReplicaMarkPayload>({
  primaryInstanceId: 0,
  replicaInstanceId: 0,
  replicaRole: 'realtime_replica',
  configuredDelaySeconds: 3600,
  reason: ''
})

const markRules: FormRules = {
  primaryInstanceId: [{ required: true, message: '请选择来源主库', trigger: 'change' }],
  replicaInstanceId: [{ required: true, message: '请选择从库实例', trigger: 'change' }],
  replicaRole: [{ required: true, message: '请选择副本角色', trigger: 'change' }]
}

const currentInstance = computed(() => props.instances.find(item => item.id === props.modelValue))

const markReplicaInstance = computed(() =>
  props.replicationInstances.find(item => item.id === markForm.replicaInstanceId)
)

const markPrimaryOptions = computed(() =>
  props.replicationInstances.filter(item =>
    item.id !== markForm.replicaInstanceId &&
    (!markReplicaInstance.value || item.dbType === markReplicaInstance.value.dbType)
  )
)

const summaryCards = computed(() =>
  (props.result?.cards || []).filter(item => !retiredCardKeys.has(item.key))
)

const chartHeight = computed(() => {
  const nodes = props.result?.nodes || []
  if (!nodes.length) return 360
  if (!isRelationalTopologyResult(props.result)) {
    return Math.min(680, Math.max(360, Math.ceil(nodes.length / 4) * 96 + 120))
  }

  const primaryCount = nodes.filter(node => ['primary', 'master'].includes(String(node.role || '').toLowerCase())).length
  const downstreamCount = Math.max(nodes.length - primaryCount, 1)
  return Math.min(680, Math.max(360, Math.max(primaryCount, downstreamCount) * 112 + 96))
})

const topologyInstanceIdFromNodeId = (nodeId?: string) => {
  const match = String(nodeId || '').match(/^instance:(\d+)$/)
  return match ? Number(match[1]) : 0
}

const nodeInstanceId = (node?: DatabaseTopologyNode) => {
  const metricId = Number(node?.metrics?.instance_id || 0)
  return metricId > 0 ? metricId : topologyInstanceIdFromNodeId(node?.id)
}

const linkInstanceId = (link?: DatabaseTopologyLink) => {
  const replicaId = Number(link?.metrics?.replica_instance_id || 0)
  return replicaId > 0
    ? replicaId
    : topologyInstanceIdFromNodeId(link?.target) || topologyInstanceIdFromNodeId(link?.source)
}

const detailTitle = computed(() =>
  props.selectedNode
    ? `拓扑节点 - ${props.selectedNode.name || props.selectedNode.id || '-'}`
    : `复制关系 - ${props.selectedLink?.sourceName || topologyNodeName(props.selectedLink?.source) || '-'} -> ${props.selectedLink?.targetName || topologyNodeName(props.selectedLink?.target) || '-'}`
)

const detailInstanceId = computed(() =>
  props.selectedNode ? nodeInstanceId(props.selectedNode) : linkInstanceId(props.selectedLink)
)

const detailReplicaRelationId = computed(() => Number(props.selectedLink?.metrics?.replica_id || 0))

const detailMetricEntries = computed(() => {
  const metrics = props.selectedNode?.metrics || props.selectedLink?.metrics || {}
  return Object.entries(metrics)
    .filter(([, value]) => String(value || '').trim() !== '')
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, value]) => ({ key, value }))
})

const topologyNodeName = (nodeId?: string) =>
  props.result?.nodes?.find(item => item.id === nodeId)?.name || ''

const topologyMetricLabel = (key: string) => {
  const labels: Record<string, string> = {
    instance_id: '实例 ID',
    replica_id: '副本关系 ID',
    check_id: '采集 ID',
    last_check_id: '最近采集 ID',
    role_detected: '检测角色',
    health_status: '健康状态',
    primary_instance_id: '主库实例 ID',
    replica_instance_id: '从库实例 ID',
    replica_role: '副本角色',
    discovery_source: '发现来源',
    source_host: '来源主机',
    source_port: '来源端口',
    source_server_uuid: '来源 Server UUID',
    seconds_behind_source: '复制延迟秒',
    configured_delay_seconds: '配置延迟秒',
    remaining_delay_seconds: '剩余延迟秒',
    replica_io_running: 'IO 线程',
    replica_sql_running: 'SQL 线程',
    io: 'IO 线程',
    sql: 'SQL 线程',
    server_id: 'server_id',
    server_uuid: 'server_uuid',
    version: '版本',
    read_only: 'read_only',
    super_read_only: 'super_read_only',
    log_bin: 'log_bin',
    gtid_mode: 'GTID 模式',
    binlog_format: 'binlog_format',
    binlog_row_image: 'binlog_row_image',
    last_checked_at: '最近采集时间',
    check_age_seconds: '采集年龄秒',
    check_freshness: '采集新鲜度',
    pg_write_lag_ms: 'PG write lag ms',
    pg_flush_lag_ms: 'PG flush lag ms',
    pg_replay_lag_ms: 'PG replay lag ms',
    pg_last_wal_replay_lsn: 'PG replay LSN',
    wal_receiver_status: 'WAL receiver',
    pg_is_wal_replay_paused: 'WAL replay paused',
    recovery_min_apply_delay: 'PG apply delay',
    report_host: '主库报告 Host',
    report_port: '主库报告 Port'
  }
  return labels[key] || key
}

const topologyFindingTag = (level?: string) => {
  switch (String(level || '').toLowerCase()) {
    case 'critical': return 'danger'
    case 'warning': return 'warning'
    case 'healthy': return 'success'
    default: return 'info'
  }
}

const topologyFindingLevelText = (level?: string) => {
  switch (String(level || '').toLowerCase()) {
    case 'critical': return '异常'
    case 'warning': return '警告'
    case 'healthy': return '健康'
    default: return '提示'
  }
}

const topologyRoleTag = (role?: string) => {
  const normalized = String(role || '').toLowerCase()
  if (['master', 'primary'].includes(normalized)) return 'success'
  if (['replica', 'slave', 'secondary', 'standby'].includes(normalized)) return 'primary'
  if (['delayed_replica', 'delayed_standby', 'arbiter'].includes(normalized)) return 'warning'
  return 'info'
}

const topologyStateTag = (state?: string) => {
  const normalized = String(state || '').toLowerCase()
  if (['ok', 'online', 'connected', 'healthy', 'started', 'green'].includes(normalized)) return 'success'
  if (['warning', 'yellow', 'recovering', 'initializing', 'relocating'].includes(normalized)) return 'warning'
  if (['critical', 'unhealthy', 'fail', 'failed', 'red', 'disconnected', 'down'].includes(normalized)) return 'danger'
  return 'info'
}

const topologyGraphStateColor = (state?: string) => {
  switch (String(state || '').toLowerCase()) {
    case 'healthy':
    case 'ok':
    case 'online':
    case 'connected':
    case 'green':
      return '#16a34a'
    case 'warning':
    case 'yellow':
    case 'recovering':
    case 'initializing':
    case 'relocating':
      return '#d97706'
    case 'critical':
    case 'unhealthy':
    case 'fail':
    case 'failed':
    case 'red':
    case 'disconnected':
    case 'down':
      return '#dc2626'
    default:
      return '#94a3b8'
  }
}

const topologyGraphRoleColor = (node: DatabaseTopologyNode) => {
  const role = String(node.role || '').toLowerCase()
  if (['primary', 'master'].includes(role)) return '#15803d'
  if (['delayed_replica', 'delayed_standby'].includes(role)) return '#ea580c'
  if (['replica', 'slave', 'secondary', 'standby'].includes(role)) return '#2563eb'
  if (['sentinel', 'arbiter'].includes(role)) return '#ca8a04'
  return '#64748b'
}

const topologyGraphRoleSurface = (node: DatabaseTopologyNode) => {
  const role = String(node.role || '').toLowerCase()
  if (['primary', 'master'].includes(role)) return '#f0fdf4'
  if (['delayed_replica', 'delayed_standby'].includes(role)) return '#fff7ed'
  if (['replica', 'slave', 'secondary', 'standby'].includes(role)) return '#eff6ff'
  if (['sentinel', 'arbiter'].includes(role)) return '#fefce8'
  return '#f8fafc'
}

const topologyGraphRoleStyle = (node: DatabaseTopologyNode) => {
  const role = String(node.role || '').toLowerCase()
  if (['primary', 'master'].includes(role)) return 'rolePrimary'
  if (['delayed_replica', 'delayed_standby'].includes(role)) return 'roleDelayed'
  if (['replica', 'slave', 'secondary', 'standby'].includes(role)) return 'roleReplica'
  return 'roleOther'
}

const topologyGraphRoleOrder = (node: DatabaseTopologyNode) => {
  const role = String(node.role || '').toLowerCase()
  if (['primary', 'master'].includes(role)) return 0
  if (['replica', 'slave', 'secondary', 'standby'].includes(role)) return 1
  if (['delayed_replica', 'delayed_standby'].includes(role)) return 2
  if (['sentinel', 'arbiter'].includes(role)) return 3
  return 4
}

const topologyGraphSymbol = (node: DatabaseTopologyNode) => {
  const role = String(node.role || '').toLowerCase()
  if (['primary', 'master'].includes(role)) return 'roundRect'
  if (['delayed_replica', 'delayed_standby'].includes(role)) return 'diamond'
  if (['sentinel', 'arbiter'].includes(role)) return 'triangle'
  return 'circle'
}

const isRelationalTopologyResult = (value?: DatabaseTopologyResult) =>
  relationalDatabaseTypes.has(String(value?.dbType || '').toLowerCase())

const topologyGraphPositions = (
  nodes: DatabaseTopologyNode[],
  links: DatabaseTopologyLink[],
  width: number,
  height: number
) => {
  const nodeIds = new Set(nodes.map(node => node.id))
  const incoming = new Map<string, number>()
  const outgoing = new Map<string, string[]>()
  nodes.forEach((node) => {
    incoming.set(node.id, 0)
    outgoing.set(node.id, [])
  })
  links.forEach((link) => {
    if (!nodeIds.has(link.source) || !nodeIds.has(link.target)) return
    incoming.set(link.target, (incoming.get(link.target) || 0) + 1)
    outgoing.get(link.source)?.push(link.target)
  })

  const primaryIds = nodes
    .filter(node => ['primary', 'master'].includes(String(node.role || '').toLowerCase()))
    .map(node => node.id)
  const rootIds = primaryIds.length
    ? primaryIds
    : nodes.filter(node => (incoming.get(node.id) || 0) === 0).map(node => node.id)
  if (!rootIds.length && nodes[0]) rootIds.push(nodes[0].id)

  const levels = new Map<string, number>()
  const queue = rootIds.map(id => ({ id, level: 0 }))
  queue.forEach(item => levels.set(item.id, 0))
  while (queue.length) {
    const current = queue.shift()!
    for (const target of outgoing.get(current.id) || []) {
      if (levels.has(target)) continue
      const level = current.level + 1
      levels.set(target, level)
      queue.push({ id: target, level })
    }
  }

  const knownMaxLevel = Math.max(0, ...levels.values())
  nodes.forEach((node) => {
    if (!levels.has(node.id)) levels.set(node.id, knownMaxLevel + (primaryIds.includes(node.id) ? 0 : 1))
  })

  const grouped = new Map<number, DatabaseTopologyNode[]>()
  nodes.forEach((node) => {
    const level = levels.get(node.id) || 0
    if (!grouped.has(level)) grouped.set(level, [])
    grouped.get(level)!.push(node)
  })
  grouped.forEach(group => group.sort((left, right) =>
    topologyGraphRoleOrder(left) - topologyGraphRoleOrder(right) ||
    String(left.name || left.id).localeCompare(String(right.name || right.id))
  ))

  const sortedLevels = [...grouped.keys()].sort((left, right) => left - right)
  const horizontal = width >= 720
  const mainStart = horizontal ? 150 : 74
  const mainEnd = Math.max(mainStart, (horizontal ? width : height) - (horizontal ? 150 : 74))
  const crossStart = horizontal ? 64 : 118
  const crossEnd = Math.max(crossStart, (horizontal ? height : width) - (horizontal ? 64 : 118))
  const positions = new Map<string, { x: number; y: number }>()

  sortedLevels.forEach((level, levelIndex) => {
    const group = grouped.get(level) || []
    const mainPosition = sortedLevels.length <= 1
      ? (mainStart + mainEnd) / 2
      : mainStart + ((mainEnd - mainStart) * levelIndex) / (sortedLevels.length - 1)
    group.forEach((node, index) => {
      const crossPosition = group.length <= 1
        ? (crossStart + crossEnd) / 2
        : crossStart + ((crossEnd - crossStart) * index) / (group.length - 1)
      positions.set(node.id, horizontal
        ? { x: mainPosition, y: crossPosition }
        : { x: crossPosition, y: mainPosition })
    })
  })
  return positions
}

const formatSecondsText = (seconds: number) => {
  if (!Number.isFinite(seconds) || seconds < 0) return '-'
  if (seconds < 60) return `${seconds}s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`
  return `${Math.floor(seconds / 86400)}d ${Math.floor((seconds % 86400) / 3600)}h`
}

const topologyGraphEdgeLabel = (link: DatabaseTopologyLink) => {
  const label = String(link.label || '').toLowerCase()
  let relationText = link.label || '复制关系'
  if (label.includes('delayed')) relationText = '延迟复制'
  else if (label.includes('streaming')) relationText = '流复制'
  else if (label.includes('async')) relationText = '异步复制'

  const details: string[] = []
  if (link.lagText) details.push(label.includes('delayed') ? `目标 ${link.lagText}` : `延迟 ${link.lagText}`)
  else if (link.metrics?.seconds_behind_source) details.push(`延迟 ${link.metrics.seconds_behind_source}s`)
  if (link.metrics?.remaining_delay_seconds) {
    details.push(`剩余 ${formatSecondsText(Number(link.metrics.remaining_delay_seconds))}`)
  }
  return [relationText, details.slice(0, 2).join(' · ')].filter(Boolean).join('\n')
}

const topologyGraphLinkColor = (link: DatabaseTopologyLink, nodes: DatabaseTopologyNode[]) => {
  const stateTag = topologyStateTag(link.state)
  if (stateTag === 'danger') return '#dc2626'
  if (stateTag === 'warning') return '#d97706'
  const target = nodes.find(node => node.id === link.target)
  const delayed = String(link.label || '').toLowerCase().includes('delayed') ||
    ['delayed_replica', 'delayed_standby'].includes(String(target?.role || '').toLowerCase())
  return delayed ? '#ea580c' : '#3b82f6'
}

const topologyGraphTooltip = (params: any) => {
  const data = params?.data || {}
  if (params?.dataType === 'edge') {
    const io = data.metrics?.io || data.metrics?.replica_io_running
    const sql = data.metrics?.sql || data.metrics?.replica_sql_running
    return [
      `<strong>${data.sourceName || topologyNodeName(data.source) || data.source}</strong> -> <strong>${data.targetName || topologyNodeName(data.target) || data.target}</strong>`,
      data.relationLabel ? `关系：${data.relationLabel}` : '',
      data.state ? `状态：${data.state}` : '',
      data.lagText ? `延迟：${data.lagText}` : '',
      io || sql ? `复制线程：IO ${io || '-'} / SQL ${sql || '-'}` : '',
      data.message ? `说明：${data.message}` : ''
    ].filter(Boolean).join('<br/>')
  }
  return [
    `<strong>${data.displayName || data.name}</strong>`,
    data.roleText ? `角色：${data.roleText}` : '',
    data.address ? `地址：${data.address}` : '',
    data.state ? `状态：${data.state}` : '',
    data.lagText ? `延迟：${data.lagText}` : '',
    data.message ? `说明：${data.message}` : ''
  ].filter(Boolean).join('<br/>')
}

const renderChart = async () => {
  await nextTick()
  if (!props.active || !chartRef.value) {
    chart?.dispose()
    chart = null
    return
  }
  const nodes = props.result?.nodes || []
  if (!nodes.length) {
    chart?.clear()
    return
  }
  if (chart && chart.getDom() !== chartRef.value) {
    chart.dispose()
    chart = null
  }
  if (!chart) chart = echarts.init(chartRef.value)

  const result = props.result!
  const chartWidth = chartRef.value.clientWidth || 900
  const chartContentHeight = chartRef.value.clientHeight || chartHeight.value
  const useRelationalLayout = isRelationalTopologyResult(result)
  const relationalPositions = useRelationalLayout
    ? topologyGraphPositions(nodes, result.links || [], chartWidth, chartContentHeight)
    : undefined
  const cardWidth = Math.max(176, Math.min(220, chartWidth * 0.23))
  const cardHeight = chartWidth < 720 ? 80 : 88
  const graphNodes = nodes.map((node) => {
    const stateColor = topologyGraphStateColor(node.state)
    const roleColor = topologyGraphRoleColor(node)
    const position = relationalPositions?.get(node.id)
    const displayName = node.name || node.id
    const roleText = node.roleText || node.role || '未知角色'
    const address = node.address || '地址未上报'
    const roleStyle = topologyGraphRoleStyle(node)
    return {
      name: node.id,
      displayName,
      id: node.id,
      roleText,
      address: node.address,
      state: node.state,
      lagText: node.lagText,
      message: node.message,
      metrics: node.metrics || {},
      x: position?.x,
      y: position?.y,
      fixed: useRelationalLayout,
      symbol: useRelationalLayout ? 'roundRect' : topologyGraphSymbol(node),
      symbolSize: useRelationalLayout
        ? [cardWidth, cardHeight]
        : (['primary', 'master'].includes(String(node.role || '').toLowerCase()) ? 72 : 58),
      itemStyle: {
        color: useRelationalLayout ? topologyGraphRoleSurface(node) : roleColor,
        borderColor: ['warning', 'critical'].includes(String(node.state || '').toLowerCase()) ? stateColor : roleColor,
        borderWidth: ['warning', 'critical'].includes(String(node.state || '').toLowerCase()) ? 2.5 : 1.5,
        shadowBlur: useRelationalLayout ? 16 : 0,
        shadowColor: useRelationalLayout ? 'rgba(15, 23, 42, 0.10)' : 'transparent',
        shadowOffsetY: useRelationalLayout ? 5 : 0
      },
      label: {
        show: true,
        formatter: useRelationalLayout
          ? () => `{state|●} {name|${displayName}}\n{${roleStyle}|${roleText}}  {address|${address}}`
          : () => `${displayName}\n${roleText}`,
        color: '#0f172a',
        fontSize: 12,
        lineHeight: useRelationalLayout ? 30 : 16,
        rich: useRelationalLayout ? {
          state: { color: stateColor, fontSize: 13, padding: [0, 1, 0, 0] },
          name: {
            width: Math.max(cardWidth - 48, 120), overflow: 'truncate', ellipsis: '…',
            color: '#0f172a', fontSize: 14, fontWeight: 700
          },
          address: {
            width: Math.max(cardWidth - 104, 76), overflow: 'truncate', ellipsis: '…',
            color: '#64748b', fontSize: 11, fontFamily: 'monospace'
          },
          rolePrimary: { color: '#166534', backgroundColor: '#dcfce7', borderRadius: 10, padding: [3, 8], fontSize: 11, fontWeight: 600 },
          roleReplica: { color: '#1d4ed8', backgroundColor: '#dbeafe', borderRadius: 10, padding: [3, 8], fontSize: 11, fontWeight: 600 },
          roleDelayed: { color: '#c2410c', backgroundColor: '#ffedd5', borderRadius: 10, padding: [3, 8], fontSize: 11, fontWeight: 600 },
          roleOther: { color: '#475569', backgroundColor: '#e2e8f0', borderRadius: 10, padding: [3, 8], fontSize: 11, fontWeight: 600 }
        } : undefined
      }
    }
  })
  const graphLinks = (result.links || []).map((link) => {
    const linkColor = useRelationalLayout ? topologyGraphLinkColor(link, nodes) : topologyGraphStateColor(link.state)
    const delayed = String(link.label || '').toLowerCase().includes('delayed')
    return {
      source: link.source,
      target: link.target,
      sourceName: link.sourceName,
      targetName: link.targetName,
      relationLabel: link.label,
      state: link.state,
      lagText: link.lagText,
      message: link.message,
      metrics: link.metrics || {},
      displayLabel: topologyGraphEdgeLabel(link),
      lineStyle: {
        color: linkColor,
        width: String(link.state || '').toLowerCase() === 'critical' ? 3 : 2,
        type: delayed ? 'dashed' : 'solid',
        curveness: useRelationalLayout ? 0 : 0.12,
        opacity: 0.82
      },
      label: useRelationalLayout ? {
        show: true,
        color: linkColor,
        backgroundColor: 'rgba(255, 255, 255, 0.96)',
        borderColor: '#e2e8f0',
        borderWidth: 1,
        borderRadius: 6,
        padding: [5, 8],
        lineHeight: 16,
        fontSize: 11
      } : undefined,
      labelLayout: { hideOverlap: true }
    }
  })

  chart.setOption({
    animationDuration: 420,
    animationEasing: 'cubicOut',
    aria: { enabled: true, decal: { show: false } },
    tooltip: {
      trigger: 'item',
      backgroundColor: 'rgba(15, 23, 42, 0.92)',
      borderColor: 'rgba(255, 255, 255, 0.12)',
      borderWidth: 1,
      padding: [11, 13],
      extraCssText: 'border-radius: 8px; box-shadow: 0 12px 28px rgba(15, 23, 42, 0.22);',
      textStyle: { color: '#f8fafc' },
      formatter: topologyGraphTooltip
    },
    series: [{
      type: 'graph',
      layout: useRelationalLayout ? 'none' : 'force',
      roam: true,
      draggable: true,
      edgeSymbol: ['none', 'arrow'],
      edgeSymbolSize: [0, useRelationalLayout ? 10 : 9],
      scaleLimit: { min: 0.55, max: 2 },
      data: graphNodes,
      links: graphLinks,
      force: useRelationalLayout ? undefined : { repulsion: 460, edgeLength: [120, 220], gravity: 0.08 },
      lineStyle: { opacity: 0.86 },
      edgeLabel: {
        show: true,
        color: '#475569',
        fontSize: 11,
        rotate: 0,
        formatter: (params: any) => params.data?.displayLabel || params.data?.lagText || params.data?.label || ''
      },
      emphasis: { focus: 'adjacency', scale: true, lineStyle: { width: 4 } }
    }]
  }, { notMerge: true })

  chart.off('click')
  chart.on('click', (params: any) => {
    if (params?.dataType === 'edge') {
      const link = (result.links || []).find(item =>
        item.source === params.data?.source && item.target === params.data?.target
      )
      if (link) emit('select-link', link)
      return
    }
    const node = nodes.find(item => item.id === params?.data?.name || item.id === params?.data?.id)
    if (node) emit('select-node', node)
  })
  requestAnimationFrame(() => requestAnimationFrame(() => chart?.resize()))
}

const formatNumber = (value?: number) => Number(value || 0).toLocaleString()

const formatBytes = (value?: number) => {
  const bytes = Number(value || 0)
  if (bytes <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let normalized = bytes
  let index = 0
  while (normalized >= 1024 && index < units.length - 1) {
    normalized /= 1024
    index += 1
  }
  return `${normalized.toFixed(normalized >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const databaseInstanceOptionLabel = (item?: DatabaseInstanceResult) => {
  if (!item) return '-'
  const endpoint = item.endpoint || `${item.host || '-'}:${item.port || '-'}`
  return `${item.name}（${item.dbTypeText || item.dbType || '-'} / ${endpoint}）`
}

const openRelationMarkDialog = () => {
  markForm.replicaInstanceId = 0
  markForm.primaryInstanceId = props.replicationInstances.some(item => item.id === props.modelValue)
    ? Number(props.modelValue)
    : 0
  markForm.replicaRole = currentInstance.value?.dbType === 'postgresql' ? 'standby' : 'realtime_replica'
  markForm.configuredDelaySeconds = 3600
  markForm.reason = '人工确认复制关系'
  emit('update:markVisible', true)
  nextTick(() => markFormRef.value?.clearValidate())
}

const submitRelationMark = async () => {
  await markFormRef.value?.validate()
  if (!markForm.primaryInstanceId || !markForm.replicaInstanceId) return
  emit('save-relation', {
    primaryInstanceId: markForm.primaryInstanceId,
    replicaInstanceId: markForm.replicaInstanceId,
    replicaRole: markForm.replicaRole,
    configuredDelaySeconds: markForm.replicaRole === 'delayed_replica'
      ? Number(markForm.configuredDelaySeconds || 0)
      : 0,
    reason: markForm.reason
  })
}

watch(
  () => [
    props.modelValue,
    props.result?.collectedAt || '',
    props.result?.nodes?.length || 0,
    props.result?.links?.length || 0,
    props.loading,
    props.active
  ],
  () => {
    if (!props.loading) renderChart()
  },
  { flush: 'post' }
)

const resizeChart = () => chart?.resize()

onMounted(() => {
  window.addEventListener('resize', resizeChart)
  renderChart()
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeChart)
  chart?.dispose()
  chart = null
})
</script>

<style scoped>
.topology-panel,
.topology-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.metadata-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.metadata-selector,
.topology-toolbar-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.topology-toolbar-actions {
  justify-content: flex-end;
  gap: 8px;
}

.toolbar-label {
  color: #4b5563;
  font-size: 13px;
  font-weight: 600;
}

.metadata-instance-select {
  width: 360px;
}

.metadata-empty {
  padding: 52px 0;
  background: #ffffff;
  border: 1px dashed #d1d5db;
  border-radius: 8px;
}

.table-overview-cards {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.table-overview-card {
  padding: 12px 14px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.table-overview-card strong {
  color: #111827;
  font-size: 16px;
}

.summary-label {
  display: block;
  margin-bottom: 4px;
  color: #6b7280;
  font-size: 12px;
}

.diagnosis-card-desc {
  margin-top: 6px;
  color: #6b7280;
  font-size: 12px;
  line-height: 1.5;
}

.panel-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 14px;
  color: #111827;
  font-size: 15px;
  font-weight: 700;
}

.topology-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 0.8fr);
  gap: 16px;
}

.topology-section {
  padding: 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.topology-graph-section {
  min-height: 410px;
  overflow: hidden;
}

.topology-graph-header {
  align-items: flex-start;
  gap: 16px;
}

.topology-graph-heading {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.topology-graph-summary {
  color: #94a3b8;
  font-size: 12px;
  font-weight: 400;
}

.topology-graph-meta,
.topology-graph-legend {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.topology-graph-legend {
  color: #64748b;
  font-size: 12px;
  font-weight: 500;
}

.topology-graph-legend > span {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.topology-legend-dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 3px;
  box-shadow: 0 0 0 3px rgba(100, 116, 139, 0.08);
}

.topology-legend-dot.is-primary { background: #15803d; }
.topology-legend-dot.is-replica { background: #2563eb; }
.topology-legend-dot.is-delayed { background: #ea580c; }

.topology-chart {
  width: 100%;
  min-height: 360px;
  margin-top: 10px;
  background-color: #fbfdff;
  background-image: radial-gradient(circle, rgba(148, 163, 184, 0.24) 1px, transparent 1px);
  background-size: 18px 18px;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.9);
}

.topology-findings-section {
  border-color: #fed7aa;
  background: #fffaf3;
}

.topology-findings {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-top: 12px;
}

.topology-finding-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  background: #ffffff;
  border: 1px solid #fde7c7;
  border-radius: 8px;
}

.topology-finding-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  color: #4b5563;
  font-size: 13px;
  line-height: 1.5;
}

.topology-finding-body strong {
  color: #111827;
  font-size: 13px;
}

.topology-message { margin-bottom: 0; }

.topology-detail-descriptions { margin-bottom: 16px; }

.topology-detail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 18px;
}

.topology-detail-metrics {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.modern-table { width: 100%; }

.mono {
  color: #374151;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}

.mono-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}

.muted-text { color: #6b7280; }

.full-width { width: 100%; }

@media (max-width: 900px) {
  .metadata-toolbar {
    align-items: stretch;
    flex-direction: column;
  }

  .metadata-instance-select { width: 100%; }

  .topology-grid,
  .table-overview-cards { grid-template-columns: 1fr; }

  .topology-graph-header {
    align-items: stretch;
    flex-direction: column;
  }

  .topology-graph-meta { justify-content: space-between; }
}
</style>
