<template>
  <el-drawer
    :model-value="modelValue"
    title="资源速览"
    size="min(760px, 95vw)"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template v-if="target">
      <header class="inspect-hero">
        <div class="hero-top">
          <span class="kind-chip">{{ target.kind }}</span>
          <span class="status-pill" :class="`status-pill--${effectiveHealth}`">{{ effectiveStatus }}</span>
          <span v-if="effectiveAge !== '—'" class="age-chip" :title="displayTimestamp(effectiveCreatedAt)">存活 {{ effectiveAge }}</span>
        </div>
        <h3 class="resource-title">{{ target.name }}</h3>
        <p class="resource-scope">
          <span>{{ clusterName }}</span>
          <span class="sep">/</span>
          <span>{{ target.namespace || '集群级' }}</span>
        </p>
        <p v-if="effectiveSummary" class="resource-summary-line">{{ effectiveSummary }}</p>

        <div class="quick-actions">
          <el-button v-if="hasLocation" class="black-button" size="small" @click="emit('navigate', target)">
            {{ resourceLocationLabel(target.kind) }}
          </el-button>
          <el-button v-if="canViewLogs" size="small" @click="emit('logs', target)">查看日志</el-button>
          <el-button v-if="canViewGraph" size="small" @click="emit('graph', target)">资源关系</el-button>
          <el-button v-if="target.kind === 'Pod'" size="small" @click="emit('debug', target)">临时调试容器</el-button>
          <el-button v-if="target.kind === 'Service'" size="small" @click="emit('service-access', target)">Service 临时访问</el-button>
          <el-button v-if="target.kind === 'Deployment'" size="small" @click="emit('ci-credentials', target)">签发 CI 凭证</el-button>
          <el-button size="small" @click="emit('bind-application', target)">绑定到应用</el-button>
          <el-button size="small" :loading="loading" @click="loadInspect(activeTab === 'yaml')">刷新</el-button>
        </div>
      </header>

      <el-alert
        v-if="detail?.uidMismatch"
        title="同名资源已发生重建，当前线上对象 UID 与检索快照不一致，关联操作请先刷新列表。"
        type="warning"
        :closable="false"
        show-icon
      />
      <el-alert v-if="inspectError" :title="inspectError" type="warning" :closable="false" show-icon />

      <el-tabs v-model="activeTab" class="inspect-tabs" @tab-change="handleTabChange">
        <el-tab-pane label="概览" name="overview">
          <section class="panel-block">
            <h4>核心属性</h4>
            <div class="facts-grid">
              <div class="fact-item">
                <span class="fact-label">集群</span>
                <span class="fact-value">{{ clusterName }}</span>
              </div>
              <div class="fact-item">
                <span class="fact-label">命名空间</span>
                <span class="fact-value">{{ target.namespace || '集群级' }}</span>
              </div>
              <div v-for="field in detail?.highlights || []" :key="field.label" class="fact-item">
                <span class="fact-label">{{ field.label }}</span>
                <span class="fact-value">{{ field.value }}</span>
              </div>
              <div class="fact-item">
                <span class="fact-label">UID</span>
                <code class="fact-code">{{ detail?.ref.uid || target.uid || '—' }}</code>
              </div>
              <div class="fact-item">
                <span class="fact-label">资源版本</span>
                <code class="fact-code">{{ detail?.ref.resourceVersion || target.resourceVersion || '未提供' }}</code>
              </div>
              <div v-if="effectiveCreatedAt" class="fact-item">
                <span class="fact-label">创建时间</span>
                <span class="fact-value">{{ displayTimestamp(effectiveCreatedAt) }}</span>
              </div>
            </div>
          </section>

          <section v-if="detail?.containers?.length" class="panel-block">
            <h4>容器状态 ({{ detail.containers.length }})</h4>
            <el-table :data="detail.containers" size="small" border>
              <el-table-column prop="name" label="容器" min-width="130" />
              <el-table-column label="状态" min-width="135">
                <template #default="{ row }">
                  <span class="container-state" :class="containerStateClass(row)">
                    {{ row.reason ? `${row.state} (${row.reason})` : row.state }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="重启" width="70">
                <template #default="{ row }">{{ row.role === 'template' ? '—' : row.restartCount }}</template>
              </el-table-column>
              <el-table-column prop="image" label="镜像" min-width="210" show-overflow-tooltip />
            </el-table>
            <p v-for="c in containersWithMessages" :key="c.name" class="container-msg">
              <strong>{{ c.name }}：</strong>{{ c.message }}
            </p>
          </section>

          <section v-if="detail?.conditions?.length" class="panel-block">
            <h4>状态条件 (Conditions)</h4>
            <el-table :data="detail.conditions" size="small" border>
              <el-table-column prop="type" label="条件" min-width="135" />
              <el-table-column prop="status" label="状态" width="85" />
              <el-table-column prop="reason" label="原因" min-width="140" show-overflow-tooltip />
              <el-table-column prop="message" label="说明" min-width="200" show-overflow-tooltip />
            </el-table>
          </section>

          <section v-if="detail?.owners?.length" class="panel-block">
            <h4>控制归属 (OwnerReferences)</h4>
            <div class="chip-list">
              <span v-for="owner in detail.owners" :key="owner.uid || owner.name" class="meta-chip">
                <strong>{{ owner.kind }}</strong> / {{ owner.name }}
              </span>
            </div>
          </section>

          <section v-if="labelEntries.length" class="panel-block">
            <h4>标签 (Labels · 点击可按该标签检索)</h4>
            <div class="chip-list">
              <button
                v-for="[key, val] in labelEntries"
                :key="key"
                type="button"
                class="label-chip"
                :title="`按标签 ${key}=${val} 过滤检索`"
                @click="emit('filter-label', `${key}=${val}`)"
              >
                <span class="label-key">{{ key }}</span>=<span class="label-val">{{ val }}</span>
              </button>
            </div>
          </section>

          <p class="security-hint">详情按当前权限实时读取；同名资源重建后，旧 UID 的关联不能继续沿用。</p>
        </el-tab-pane>

        <el-tab-pane name="events">
          <template #label>
            <span>事件</span>
            <span v-if="warningEventCount > 0" class="tab-badge is-danger">{{ warningEventCount }}</span>
            <span v-else-if="detail?.events?.length" class="tab-badge">{{ detail.events.length }}</span>
          </template>
          <el-alert v-if="detail?.eventsWarning" :title="detail.eventsWarning" type="info" :closable="false" show-icon />
          <el-skeleton v-if="loading && !detail" :rows="4" animated />
          <div v-else-if="detail?.events?.length" class="event-list">
            <article
              v-for="(ev, idx) in detail.events"
              :key="`${ev.reason}-${ev.lastSeen}-${idx}`"
              class="event-card"
              :class="{ 'is-warning': ev.type === 'Warning' }"
            >
              <div class="event-head">
                <span class="event-type" :class="ev.type === 'Warning' ? 'is-warning' : 'is-normal'">
                  {{ ev.type === 'Warning' ? '告警' : '正常' }}
                </span>
                <strong>{{ ev.reason }}</strong>
                <span v-if="ev.count > 1" class="event-count">×{{ ev.count }}</span>
                <span class="event-time">{{ ev.lastSeen ? formatRelativeAge(ev.lastSeen) + '前' : '' }}</span>
              </div>
              <p class="event-message">{{ ev.message }}</p>
            </article>
          </div>
          <el-empty v-else description="最近没有关联的 Kubernetes 事件" :image-size="68" />
        </el-tab-pane>

        <el-tab-pane label="YAML" name="yaml">
          <el-alert
            v-if="detail?.yamlRedacted"
            title="Secret 敏感数据与注解已自动脱敏为 <redacted>，如需编辑请前往配置管理。"
            type="info"
            :closable="false"
            show-icon
          />
          <div class="yaml-toolbar">
            <span class="muted">只读视图（已隐藏 managedFields 噪音字段）</span>
            <div class="yaml-actions">
              <el-button size="small" :loading="yamlLoading" @click="loadInspect(true)">重新读取</el-button>
              <el-button size="small" :disabled="!yamlText" @click="copyYaml">复制 YAML</el-button>
            </div>
          </div>
          <el-skeleton v-if="yamlLoading && !yamlText" :rows="10" animated />
          <pre v-else-if="yamlText" class="yaml-viewer" aria-label="只读资源 YAML"><code>{{ yamlText }}</code></pre>
          <el-empty v-else description="点击“重新读取”按当前账号权限加载资源 YAML" :image-size="68" />
        </el-tab-pane>
      </el-tabs>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  inspectResourceDetail,
  type ResourceInspectContainer,
  type ResourceInspectDetail,
  type ResourceRef,
  type ResourceSearchItem,
} from '@/api/resourceExplorer'
import {
  displayTimestamp,
  formatRelativeAge,
  graphKinds,
  inferResourceHealth,
  requestError,
  resourceIdentity,
  resourceLocation,
  resourceLocationLabel,
  resourceLoggingLocation,
} from '../resourceExplorerModel'

const props = defineProps<{
  modelValue: boolean
  target: ResourceRef | null
  snapshotItem?: ResourceSearchItem | null
  clusterName: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  navigate: [target: ResourceRef]
  graph: [target: ResourceRef]
  logs: [target: ResourceRef]
  debug: [target: ResourceRef]
  'service-access': [target: ResourceRef]
  'ci-credentials': [target: ResourceRef]
  'bind-application': [target: ResourceRef]
  'filter-label': [selector: string]
}>()

const activeTab = ref<'overview' | 'events' | 'yaml'>('overview')
const detail = ref<ResourceInspectDetail | null>(null)
const yamlText = ref('')
const loading = ref(false)
const yamlLoading = ref(false)
const inspectError = ref('')
let epoch = 0

const hasLocation = computed(() => Boolean(props.target && resourceLocation(props.target)))
const canViewGraph = computed(() => Boolean(props.target && graphKinds.includes(props.target.kind) && props.target.uid))
const canViewLogs = computed(() => Boolean(props.target && resourceLoggingLocation(props.target)))

const effectiveStatus = computed(() => detail.value?.status || props.snapshotItem?.status || '已记录')
const effectiveHealth = computed(() => {
  if (detail.value?.health) return detail.value.health
  if (props.snapshotItem) return inferResourceHealth(props.snapshotItem)
  return 'neutral'
})
const effectiveSummary = computed(() => detail.value?.summary || props.snapshotItem?.summary || '')
const effectiveCreatedAt = computed(() => detail.value?.createdAt || props.snapshotItem?.createdAt || '')
const effectiveAge = computed(() => formatRelativeAge(effectiveCreatedAt.value))

const labelEntries = computed(() => Object.entries(detail.value?.labels || {}).sort(([a], [b]) => a.localeCompare(b)))
const warningEventCount = computed(() => (detail.value?.events || []).filter(item => item.type === 'Warning').length)
const containersWithMessages = computed(() => (detail.value?.containers || []).filter(item => Boolean(item.message)))

function containerStateClass(row: ResourceInspectContainer) {
  if (row.role === 'template') return 'is-neutral'
  if (row.state === 'Running' && row.ready) return 'is-healthy'
  if (row.state === 'Waiting' || !row.ready) return 'is-warning'
  return 'is-abnormal'
}

async function loadInspect(withYaml = false) {
  const currentTarget = props.target
  if (!currentTarget || !props.modelValue) return
  const currentEpoch = ++epoch
  if (withYaml) yamlLoading.value = true
  else loading.value = true
  inspectError.value = ''
  try {
    const res = await inspectResourceDetail(currentTarget, withYaml)
    if (currentEpoch !== epoch) return
    detail.value = res
    if (withYaml && res.yaml !== undefined) {
      yamlText.value = res.yaml
    }
  } catch (err: any) {
    if (currentEpoch !== epoch) return
    inspectError.value = requestError(err)
  } finally {
    if (currentEpoch === epoch) {
      loading.value = false
      yamlLoading.value = false
    }
  }
}

function handleTabChange(name: string | number) {
  if (name === 'yaml' && !yamlText.value && !yamlLoading.value) {
    void loadInspect(true)
  }
}

async function copyYaml() {
  if (!yamlText.value) return
  try {
    await navigator.clipboard.writeText(yamlText.value)
    ElMessage.success('YAML 已复制')
  } catch {
    ElMessage.error('无法自动复制，请手动选择文本复制')
  }
}

watch(
  () => [props.modelValue, props.target ? resourceIdentity(props.target) : ''] as const,
  ([visible, id]) => {
    epoch++
    detail.value = null
    yamlText.value = ''
    inspectError.value = ''
    loading.value = false
    yamlLoading.value = false
    if (visible && id) {
      activeTab.value = 'overview'
      void loadInspect(false)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  epoch++
})
</script>

<style scoped>
.inspect-hero {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  padding: 16px 18px;
  margin-bottom: 14px;
}
.hero-top {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.kind-chip {
  font-size: 12px;
  font-weight: 600;
  color: #1e293b;
  background: #e2e8f0;
  padding: 2px 8px;
  border-radius: 5px;
}
.age-chip {
  font-size: 12px;
  color: #64748b;
  margin-left: auto;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 600;
}
.status-pill--healthy { background: #dcfce7; color: #15803d; }
.status-pill--warning { background: #fef3c7; color: #b45309; }
.status-pill--abnormal { background: #fee2e2; color: #b91c1c; }
.status-pill--neutral { background: #f1f5f9; color: #475569; }

.resource-title {
  margin: 10px 0 4px;
  font-size: 18px;
  font-weight: 700;
  color: #0f172a;
  overflow-wrap: anywhere;
}
.resource-scope {
  margin: 0;
  font-size: 13px;
  color: #64748b;
}
.resource-scope .sep {
  margin: 0 6px;
  color: #cbd5e1;
}
.resource-summary-line {
  margin: 8px 0 0;
  font-size: 13px;
  color: #334155;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.quick-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid #e2e8f0;
}
.black-button {
  background: #111827;
  border-color: #111827;
  color: #fff;
}
.black-button:hover {
  background: #334155;
  border-color: #334155;
  color: #fff;
}
.panel-block {
  margin-bottom: 20px;
}
.panel-block h4 {
  margin: 0 0 10px;
  font-size: 13px;
  font-weight: 600;
  color: #334155;
}
.facts-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.fact-item {
  background: #f8fafc;
  border: 1px solid #eef2f6;
  border-radius: 7px;
  padding: 9px 12px;
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.fact-label {
  font-size: 12px;
  color: #64748b;
}
.fact-value,
.fact-code {
  font-size: 13px;
  color: #0f172a;
  overflow-wrap: anywhere;
}
.fact-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}
.container-state {
  font-size: 12px;
  font-weight: 600;
}
.container-state.is-healthy { color: #15803d; }
.container-state.is-warning { color: #b45309; }
.container-state.is-abnormal { color: #b91c1c; }
.container-state.is-neutral { color: #475569; }
.container-msg {
  margin: 8px 0 0;
  padding: 8px 10px;
  background: #fffbeb;
  border: 1px solid #fde68a;
  border-radius: 6px;
  font-size: 12px;
  color: #92400e;
  overflow-wrap: anywhere;
}
.chip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.meta-chip {
  font-size: 12px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  padding: 3px 9px;
  border-radius: 6px;
  color: #334155;
}
.label-chip {
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  border-radius: 6px;
  padding: 3px 8px;
  font-size: 12px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: #334155;
  cursor: pointer;
  transition: border-color 0.15s, background 0.15s;
}
.label-chip:hover {
  border-color: #94a3b8;
  background: #f1f5f9;
}
.label-key { color: #0f172a; font-weight: 600; }
.label-val { color: #475569; }
.security-hint, .muted {
  font-size: 12px;
  color: #64748b;
}
.tab-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  margin-left: 5px;
  border-radius: 999px;
  font-size: 11px;
  background: #e2e8f0;
  color: #334155;
}
.tab-badge.is-danger {
  background: #fee2e2;
  color: #b91c1c;
}
.event-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.event-card {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 10px 12px;
  background: #fff;
}
.event-card.is-warning {
  border-color: #fecaca;
  background: #fffafa;
}
.event-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}
.event-type {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 7px;
  border-radius: 4px;
}
.event-type.is-warning { background: #fee2e2; color: #b91c1c; }
.event-type.is-normal { background: #f1f5f9; color: #475569; }
.event-count {
  font-size: 12px;
  color: #64748b;
  font-weight: 600;
}
.event-time {
  margin-left: auto;
  font-size: 12px;
  color: #64748b;
}
.event-message {
  margin: 6px 0 0;
  font-size: 12.5px;
  color: #334155;
  line-height: 1.55;
  overflow-wrap: anywhere;
}
.yaml-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
  flex-wrap: wrap;
}
.yaml-actions {
  display: flex;
  gap: 8px;
}
.yaml-viewer {
  margin: 0;
  padding: 14px;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 8px;
  font-size: 12px;
  line-height: 1.55;
  max-height: 62vh;
  overflow: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
@media (max-width: 640px) {
  .facts-grid { grid-template-columns: 1fr; }
}
</style>
