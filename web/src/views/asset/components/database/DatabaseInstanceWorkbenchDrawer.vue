<template>
  <el-drawer
    :model-value="modelValue"
    :title="drawerTitle"
    class="database-instance-workbench-drawer"
    size="min(760px, 94vw)"
    destroy-on-close
    @update:model-value="handleDrawerVisible"
  >
    <div class="workbench-shell">
      <el-skeleton v-if="loading" :rows="8" animated data-testid="workbench-loading" />

      <el-alert
        v-else-if="errorMessage"
        class="workbench-error"
        type="error"
        title="实例工作台加载失败"
        :description="errorMessage"
        :closable="false"
        show-icon
      >
        <template #default>
          <el-button data-testid="workbench-retry" type="primary" plain @click="loadWorkbench">
            重新加载
          </el-button>
        </template>
      </el-alert>

      <el-empty
        v-else-if="!instanceId"
        description="未指定数据库实例"
        :image-size="72"
        data-testid="workbench-no-instance"
      />

      <template v-else-if="workbench">
        <header class="instance-hero">
          <div class="instance-identity">
            <span class="instance-type">{{ workbench.instance.dbTypeText || workbench.instance.dbType || 'DATABASE' }}</span>
            <h2>{{ workbench.instance.name || `实例 #${workbench.instance.id}` }}</h2>
            <p class="mono">{{ safeEndpoint }}</p>
          </div>
          <div class="instance-state">
            <el-tag :type="workbench.instance.status === 'enabled' ? 'success' : 'info'" effect="dark">
              {{ workbench.instance.statusText || workbench.instance.status || '未知状态' }}
            </el-tag>
            <small v-if="workbench.generatedAt">汇总于 {{ workbench.generatedAt }}</small>
          </div>
        </header>

        <section class="workbench-section" aria-labelledby="workbench-basic-title">
          <div class="section-heading">
            <div>
              <span>INSTANCE PROFILE</span>
              <h3 id="workbench-basic-title">实例概况</h3>
            </div>
          </div>
          <dl class="profile-grid">
            <div><dt>环境</dt><dd>{{ workbench.instance.environment || '-' }}</dd></div>
            <div><dt>业务系统</dt><dd>{{ workbench.instance.businessSystem || '-' }}</dd></div>
            <div><dt>负责人</dt><dd>{{ workbench.instance.owner || '-' }}</dd></div>
            <div><dt>引擎 / 版本</dt><dd>{{ engineVersionText }}</dd></div>
            <div><dt>默认数据库</dt><dd>{{ workbench.instance.defaultDatabase || '-' }}</dd></div>
            <div><dt>TLS</dt><dd>{{ workbench.instance.tlsEnabled ? '已启用' : '未启用' }}</dd></div>
          </dl>
        </section>

        <section class="workbench-section" aria-labelledby="workbench-freshness-title">
          <div class="section-heading">
            <div>
              <span>DATA FRESHNESS</span>
              <h3 id="workbench-freshness-title">数据时效</h3>
            </div>
          </div>
          <div class="freshness-grid">
            <article
              v-for="item in freshnessItems"
              :key="item.key"
              class="freshness-card"
              :class="`is-${item.value?.status || 'never'}`"
            >
              <span>{{ item.label }}</span>
              <strong>{{ item.value?.statusText || '暂无数据' }}</strong>
              <small>{{ freshnessTime(item.value) }}</small>
            </article>
          </div>
        </section>

        <section class="workbench-section" aria-labelledby="workbench-actions-title">
          <div class="section-heading">
            <div>
              <span>NEXT ACTION</span>
              <h3 id="workbench-actions-title">快捷入口</h3>
            </div>
          </div>
          <div class="action-grid">
            <article v-for="action in actions" :key="action.sourceKey" class="action-card" :class="{ 'is-disabled': !action.enabled }">
              <div>
                <strong>{{ action.title }}</strong>
                <small>{{ action.enabled ? action.description : action.reason }}</small>
              </div>
              <el-button
                :data-testid="`workbench-action-${action.sourceKey}`"
                :disabled="!action.enabled"
                :type="action.enabled ? 'primary' : 'info'"
                link
                @click="navigate(action)"
              >
                {{ action.enabled ? '进入' : action.reasonKind === 'permission' ? '无权限' : '不支持' }}
              </el-button>
            </article>
          </div>
        </section>

        <section class="workbench-section" aria-labelledby="workbench-capabilities-title">
          <div class="section-heading">
            <div>
              <span>ENGINE CAPABILITY</span>
              <h3 id="workbench-capabilities-title">类型能力</h3>
            </div>
          </div>
          <div class="capability-grid">
            <article v-for="item in capabilityItems" :key="item.key" class="capability-item">
              <span class="capability-dot" :class="item.value?.supported ? 'is-supported' : 'is-unsupported'"></span>
              <div>
                <strong>{{ item.label }}</strong>
                <small>{{ item.value?.supported ? '支持' : item.value?.reason || '当前数据库类型不支持' }}</small>
              </div>
            </article>
          </div>
        </section>

        <section class="workbench-section" aria-labelledby="workbench-permissions-title">
          <div class="section-heading">
            <div>
              <span>EFFECTIVE ACCESS</span>
              <h3 id="workbench-permissions-title">有效对象权限</h3>
            </div>
          </div>
          <div v-if="grantedPermissions.length" class="permission-list">
            <el-tag v-for="item in grantedPermissions" :key="item.key" size="small" effect="plain">
              {{ item.label }}
            </el-tag>
          </div>
          <el-empty v-else description="当前实例没有可用对象权限" :image-size="48" />
        </section>

        <section
          v-if="workbench.sectionAccess.capacity"
          class="workbench-section summary-section"
          aria-labelledby="workbench-capacity-title"
          data-testid="workbench-summary-capacity"
        >
          <summary-heading id="workbench-capacity-title" kicker="CAPACITY" title="容量摘要" />
          <unavailable-state v-if="unavailableReason('capacity')" :reason="unavailableReason('capacity')" />
          <div v-else-if="capacitySummary" class="summary-grid">
            <metric-cell label="总容量" :value="capacitySummary.totalSizeText || '-'" />
            <metric-cell label="Schema" :value="numberText(capacitySummary.schemaCount)" />
            <metric-cell label="数据表" :value="numberText(capacitySummary.tableCount)" />
            <metric-cell label="估算行数" :value="numberText(capacitySummary.rowCount)" />
            <metric-cell label="采集时间" :value="capacitySummary.collectedAt || '-'" />
          </div>
          <el-empty v-else description="暂无容量快照" :image-size="48" />
        </section>

        <section
          v-if="workbench.sectionAccess.topology"
          class="workbench-section summary-section"
          aria-labelledby="workbench-topology-title"
          data-testid="workbench-summary-topology"
        >
          <summary-heading id="workbench-topology-title" kicker="TOPOLOGY" title="复制与拓扑摘要" />
          <unavailable-state v-if="unavailableReason('topology')" :reason="unavailableReason('topology')" />
          <div v-else-if="topologySummary" class="summary-grid">
            <metric-cell label="复制角色" :value="topologySummary.roleText || topologySummary.role || '-'" />
            <metric-cell label="健康状态" :value="topologySummary.healthStatusText || topologySummary.healthStatus || '-'" />
            <metric-cell label="关系数量" :value="numberText(topologySummary.relationshipCount)" />
            <metric-cell label="复制延迟" :value="lagText(topologySummary.secondsBehindSource)" />
            <metric-cell label="最近检查" :value="topologySummary.checkedAt || '-'" />
            <p v-if="topologySummary.message" class="summary-note">{{ topologySummary.message }}</p>
          </div>
          <el-empty v-else description="暂无拓扑摘要" :image-size="48" />
        </section>

        <section
          v-if="workbench.sectionAccess.audit"
          class="workbench-section summary-section"
          aria-labelledby="workbench-audit-title"
          data-testid="workbench-summary-audit"
        >
          <summary-heading id="workbench-audit-title" kicker="RECENT ACTIVITY" title="最近操作" />
          <unavailable-state v-if="unavailableReason('audit')" :reason="unavailableReason('audit')" />
          <div v-else-if="workbench.recentOperations?.length" class="operation-list">
            <article v-for="item in workbench.recentOperations" :key="item.id" class="operation-item">
              <span class="operation-status" :class="`is-${item.status}`"></span>
              <div>
                <strong>{{ item.actionText || item.action || '数据库操作' }}</strong>
                <small>{{ operationMeta(item) }}</small>
              </div>
              <el-tag size="small" :type="riskTag(item.riskLevel)" effect="plain">
                {{ operationRiskText(item) }}
              </el-tag>
            </article>
          </div>
          <el-empty v-else description="暂无最近操作" :image-size="48" />
        </section>
      </template>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, ref, watch, type PropType } from 'vue'
import { supportsInstancePerformance } from '@/api/instancePerformance'
import {
  getDatabaseInstanceWorkbench,
  type DatabaseInstanceWorkbenchResult,
  type DatabaseWorkbenchFreshnessItem,
  type DatabaseWorkbenchRecentOperation
} from '@/api/database'

const props = defineProps<{
  modelValue: boolean
  instanceId?: number
}>()

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'navigate', payload: { tab: string; instanceId: number; sourceKey: string }): void
}>()

type WorkbenchSection = keyof DatabaseInstanceWorkbenchResult['sectionAccess']
type PermissionKey = keyof DatabaseInstanceWorkbenchResult['permissionCapabilities']
type CapabilityKey = keyof DatabaseInstanceWorkbenchResult['capabilities']

interface CapacitySummary {
  totalSizeText?: string
  schemaCount?: number
  tableCount?: number
  rowCount?: number
  collectedAt?: string
}

interface TopologySummary {
  relationshipCount?: number
  role?: string
  roleText?: string
  healthStatus?: string
  healthStatusText?: string
  secondsBehindSource?: number
  checkedAt?: string
  message?: string
}

interface ActionDefinition {
  tab: string
  sourceKey: string
  title: string
  description: string
  permission: PermissionKey
  capability?: CapabilityKey
  section?: WorkbenchSection
}

interface ResolvedAction extends ActionDefinition {
  enabled: boolean
  reason: string
  reasonKind: 'permission' | 'capability' | ''
}

const SummaryHeading = defineComponent({
  props: {
    id: { type: String, required: true },
    kicker: { type: String, required: true },
    title: { type: String, required: true },
  },
  setup(componentProps) {
    return () => h('div', { class: 'section-heading' }, [
      h('div', [
        h('span', componentProps.kicker),
        h('h3', { id: componentProps.id }, componentProps.title),
      ]),
    ])
  },
})

const MetricCell = defineComponent({
  props: {
    label: { type: String, required: true },
    value: { type: String, required: true },
  },
  setup(componentProps) {
    return () => h('div', { class: 'metric-cell' }, [
      h('span', componentProps.label),
      h('strong', componentProps.value),
    ])
  },
})

const UnavailableState = defineComponent({
  props: {
    reason: { type: String as PropType<string>, required: true },
  },
  setup(componentProps) {
    return () => h('div', { class: 'unavailable-state' }, [
      h('strong', '当前摘要不可用'),
      h('span', componentProps.reason),
    ])
  },
})

const workbench = ref<DatabaseInstanceWorkbenchResult>()
const loading = ref(false)
const errorMessage = ref('')
let requestSequence = 0

const actionDefinitions: ActionDefinition[] = [
  { tab: 'schemas', sourceKey: 'schemas', title: '结构浏览', description: '查看 Schema、表与字段', permission: 'view', capability: 'metadata' },
  { tab: 'query', sourceKey: 'query', title: 'SQL 查询', description: '进入受控 SQL 工作区', permission: 'query', capability: 'query' },
  { tab: 'diagnosis', sourceKey: 'diagnosis', title: '查看监控', description: '查看性能、容量和当前会话', permission: 'diagnosis', capability: 'diagnosis' },
  { tab: 'topology', sourceKey: 'topology', title: '复制拓扑', description: '查看节点关系和复制健康', permission: 'topology', capability: 'topology', section: 'topology' },
  { tab: 'audit', sourceKey: 'audit', title: '操作审计', description: '追踪当前实例最近操作', permission: 'view', section: 'audit' },
]

const capabilityDefinitions: Array<{ key: CapabilityKey; label: string }> = [
  { key: 'connectionTest', label: '连接测试' },
  { key: 'metadata', label: '元数据同步' },
  { key: 'query', label: 'SQL 查询' },
  { key: 'diagnosis', label: '性能诊断' },
  { key: 'topology', label: '拓扑采集' },
  { key: 'capacity', label: '容量采集' },
  { key: 'replicationHealth', label: '复制健康' },
]

const permissionDefinitions: Array<{ key: PermissionKey; label: string }> = [
  { key: 'view', label: '查看' },
  { key: 'query', label: '查询' },
  { key: 'export', label: '导出' },
  { key: 'write', label: '写入' },
  { key: 'diagnosis', label: '诊断' },
  { key: 'topology', label: '拓扑' },
  { key: 'manage', label: '管理' },
  { key: 'queryUnlimited', label: '查询免限流' },
  { key: 'writeExplain', label: '写入 EXPLAIN' },
  { key: 'ddl', label: 'DDL' },
]

const freshnessDefinitions: Array<{
  key: keyof DatabaseInstanceWorkbenchResult['freshness']
  label: string
}> = [
  { key: 'connectionTest', label: '连接测试' },
  { key: 'metadataSync', label: '元数据同步' },
  { key: 'capacity', label: '容量快照' },
  { key: 'replication', label: '复制检查' },
]

const drawerTitle = computed(() => workbench.value?.instance?.name ? `${workbench.value.instance.name} · 实例工作台` : '数据库实例工作台')

const safeEndpoint = computed(() => {
  const instance = workbench.value?.instance
  if (!instance) return '-'
  return instance.endpoint || (instance.host ? `${instance.host}:${instance.port || '-'}` : '-')
})

const engineVersionText = computed(() => {
  const instance = workbench.value?.instance
  if (!instance) return '-'
  return [instance.engine || instance.dbTypeText || instance.dbType, instance.version].filter(Boolean).join(' ') || '-'
})

const freshnessItems = computed(() => freshnessDefinitions.map(item => ({
  ...item,
  value: workbench.value?.freshness?.[item.key],
})))

const capabilityItems = computed(() => capabilityDefinitions.map(item => ({
  ...item,
  value: workbench.value?.capabilities?.[item.key],
})))

const grantedPermissions = computed(() => permissionDefinitions.filter(item => (
  Boolean(workbench.value?.permissionCapabilities?.[item.key])
)))

const actions = computed<ResolvedAction[]>(() => actionDefinitions.map(definition => {
  const data = workbench.value
  if (definition.tab === 'diagnosis' && supportsInstancePerformance(data?.instance.dbType)) {
    definition = { ...definition, title: '实例概况', description: '查看实例运行指标和性能趋势' }
  }
  if (!data) return { ...definition, enabled: false, reason: '数据尚未加载', reasonKind: 'permission' }
  if (!data.permissionCapabilities?.[definition.permission]) {
    return { ...definition, enabled: false, reason: '缺少实例对象权限', reasonKind: 'permission' }
  }
  if (definition.section && !data.sectionAccess?.[definition.section]) {
    return { ...definition, enabled: false, reason: '缺少页面访问权限', reasonKind: 'permission' }
  }
  const capability = definition.capability ? data.capabilities?.[definition.capability] : undefined
  if (capability && !capability.supported) {
    return {
      ...definition,
      enabled: false,
      reason: capability.reason || '当前数据库类型不支持',
      reasonKind: 'capability',
    }
  }
  return { ...definition, enabled: true, reason: '', reasonKind: '' }
}))

const payloadRecord = computed<Record<string, unknown>>(() => (
  (workbench.value || {}) as unknown as Record<string, unknown>
))
const capacitySummary = computed(() => payloadRecord.value.capacitySummary as CapacitySummary | undefined)
const topologySummary = computed(() => payloadRecord.value.topologySummary as TopologySummary | undefined)

const loadWorkbench = async () => {
  const id = props.instanceId
  if (!props.modelValue || !id) return
  const sequence = ++requestSequence
  loading.value = true
  errorMessage.value = ''
  workbench.value = undefined
  try {
    const result = await getDatabaseInstanceWorkbench(id)
    if (sequence !== requestSequence || !props.modelValue || props.instanceId !== id) return
    workbench.value = result
  } catch (error: any) {
    if (sequence !== requestSequence || !props.modelValue || props.instanceId !== id) return
    errorMessage.value = error?.message || '无法获取实例摘要，请稍后重试'
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

const resetWorkbench = () => {
  requestSequence++
  loading.value = false
  errorMessage.value = ''
  workbench.value = undefined
}

watch(
  () => [props.modelValue, props.instanceId] as const,
  ([visible, id]) => {
    if (!visible || !id) {
      resetWorkbench()
      return
    }
    void loadWorkbench()
  },
  { immediate: true },
)

const handleDrawerVisible = (visible: boolean) => {
  if (!visible) resetWorkbench()
  emit('update:modelValue', visible)
}

const navigate = (action: ResolvedAction) => {
  if (!action.enabled || !props.instanceId) return
  emit('navigate', {
    tab: action.tab,
    instanceId: props.instanceId,
    sourceKey: action.sourceKey,
  })
}

const unavailableReason = (section: WorkbenchSection) => workbench.value?.unavailableReasons?.[section] || ''

const freshnessTime = (item?: DatabaseWorkbenchFreshnessItem) => {
  if (!item?.observedAt) return '尚未采集'
  return `观测于 ${item.observedAt}`
}

const numberText = (value: unknown) => {
  const number = Number(value)
  return Number.isFinite(number) ? number.toLocaleString('zh-CN') : '-'
}

const lagText = (value?: number) => typeof value === 'number' && value >= 0 ? `${value} 秒` : '-'

const operationRiskText = (item: DatabaseWorkbenchRecentOperation) => {
  const withBackendName = item as unknown as { riskLevelText?: string; riskText?: string }
  return withBackendName.riskLevelText || withBackendName.riskText || item.riskLevel || '未知风险'
}

const operationMeta = (item: DatabaseWorkbenchRecentOperation) => {
  const operator = item.operatorName || '系统'
  const duration = item.durationMs >= 0 ? `${item.durationMs} ms` : '-'
  return [item.createdAt, operator, item.statusText || item.status, duration].filter(Boolean).join(' · ')
}

const riskTag = (riskLevel: string) => {
  const level = String(riskLevel || '').toLowerCase()
  if (level === 'critical' || level === 'high') return 'danger'
  if (level === 'medium') return 'warning'
  if (level === 'low') return 'success'
  return 'info'
}

defineExpose({ reload: loadWorkbench })
</script>

<style scoped>
.workbench-shell {
  display: grid;
  gap: 14px;
  padding: 0 2px 24px;
  color: #273842;
}

.instance-hero {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 18px;
  padding: 20px;
  overflow: hidden;
  border: 1px solid #cfe1e7;
  border-radius: 14px;
  background:
    radial-gradient(circle at 92% 0%, rgba(13, 148, 136, 0.2), transparent 36%),
    linear-gradient(145deg, #edf8f7, #fbfdfd 58%);
}

.instance-identity { min-width: 0; }
.instance-type { color: #087e76; font-size: 10px; font-weight: 800; letter-spacing: 0.16em; }
.instance-identity h2 { margin: 5px 0 4px; color: #122a34; font-size: 22px; line-height: 1.25; }
.instance-identity p { overflow: hidden; margin: 0; color: #607680; font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.instance-state { display: grid; flex: 0 0 auto; justify-items: end; gap: 8px; }
.instance-state small { color: #7a8c94; font-size: 11px; }

.workbench-section {
  min-width: 0;
  padding: 17px;
  border: 1px solid #e1e9ed;
  border-radius: 11px;
  background: #fff;
}

.section-heading { display: flex; align-items: center; justify-content: space-between; margin-bottom: 13px; }
.section-heading span { color: #0f766e; font-size: 9px; font-weight: 800; letter-spacing: 0.15em; }
.section-heading h3 { margin: 3px 0 0; color: #20343e; font-size: 15px; }

.profile-grid,
.summary-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
}

.profile-grid > div,
.metric-cell {
  min-width: 0;
  padding: 10px;
  border-radius: 7px;
  background: #f6f9fa;
}

.profile-grid dt,
.metric-cell span { color: #84939a; font-size: 11px; }
.profile-grid dd,
.metric-cell strong { display: block; overflow-wrap: anywhere; margin: 4px 0 0; color: #2f424c; font-size: 13px; font-weight: 650; }

.freshness-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 9px; }
.freshness-card { padding: 11px; border-left: 3px solid #c7d2d7; border-radius: 7px; background: #f7f9fa; }
.freshness-card.is-fresh { border-left-color: #20a47a; background: #f0faf7; }
.freshness-card.is-stale { border-left-color: #e39a31; background: #fff8ec; }
.freshness-card span, .freshness-card strong, .freshness-card small { display: block; }
.freshness-card span { color: #72848d; font-size: 11px; }
.freshness-card strong { margin-top: 5px; color: #2d414b; font-size: 13px; }
.freshness-card small { overflow: hidden; margin-top: 3px; color: #95a1a7; font-size: 9px; text-overflow: ellipsis; white-space: nowrap; }

.action-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.action-card { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 11px; border: 1px solid #e4ebee; border-radius: 8px; background: #fbfcfc; }
.action-card > div { min-width: 0; }
.action-card strong, .action-card small { display: block; }
.action-card strong { color: #30444e; font-size: 12px; }
.action-card small { overflow: hidden; margin-top: 3px; color: #829098; font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.action-card.is-disabled { background: #f6f7f8; }
.action-card.is-disabled strong { color: #829097; }

.capability-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.capability-item { display: flex; align-items: flex-start; gap: 8px; min-width: 0; padding: 9px; border-radius: 7px; background: #f7f9fa; }
.capability-dot { flex: 0 0 auto; width: 8px; height: 8px; margin-top: 4px; border-radius: 50%; background: #a7b1b6; }
.capability-dot.is-supported { background: #18a172; box-shadow: 0 0 0 3px rgba(24, 161, 114, 0.1); }
.capability-dot.is-unsupported { background: #d28a31; }
.capability-item div { min-width: 0; }
.capability-item strong, .capability-item small { display: block; }
.capability-item strong { color: #354851; font-size: 11px; }
.capability-item small { margin-top: 2px; color: #87959c; font-size: 9px; line-height: 1.35; }

.permission-list { display: flex; flex-wrap: wrap; gap: 7px; }
.summary-note { grid-column: 1 / -1; margin: 0; padding: 10px; border-left: 3px solid #75aaa4; border-radius: 5px; background: #f0f7f6; color: #5e727b; font-size: 12px; line-height: 1.6; }

.unavailable-state { display: grid; gap: 4px; padding: 12px; border: 1px dashed #d4dce0; border-radius: 7px; background: #f5f7f8; }
.unavailable-state strong { color: #62737c; font-size: 12px; }
.unavailable-state span { color: #8a989e; font-size: 11px; }

.operation-list { display: grid; }
.operation-item { display: grid; grid-template-columns: 8px minmax(0, 1fr) auto; align-items: center; gap: 10px; padding: 10px 3px; border-bottom: 1px solid #edf1f3; }
.operation-item:last-child { border-bottom: 0; }
.operation-status { width: 7px; height: 7px; border-radius: 50%; background: #9ba7ac; }
.operation-status.is-success { background: #1aa477; }
.operation-status.is-failed, .operation-status.is-error { background: #d95454; }
.operation-item div { min-width: 0; }
.operation-item strong, .operation-item small { display: block; }
.operation-item strong { color: #30434c; font-size: 12px; }
.operation-item small { overflow: hidden; margin-top: 3px; color: #87949a; font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.workbench-error { margin-top: 4px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }

@media (max-width: 720px) {
  .instance-hero { padding: 16px; }
  .instance-state small { display: none; }
  .profile-grid, .summary-grid, .capability-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .freshness-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 480px) {
  .instance-hero { display: grid; }
  .instance-state { justify-items: start; }
  .profile-grid, .summary-grid, .capability-grid, .action-grid { grid-template-columns: 1fr; }
}
</style>
