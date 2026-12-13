<template>
  <section
    v-if="canConfigure"
    class="connection-panel"
    aria-label="接入已有 Loki"
  >
    <div class="connection-heading">
      <h2>{{ status?.bound ? 'Loki 连接设置' : '接入已有 Loki' }}</h2>
      <p>连接集群中已有的 Loki，查询已采集的业务日志。</p>
    </div>
    <div v-if="prerequisitesBlocked" class="connection-error" role="alert">
      <strong>{{ clusterName || '当前集群' }}（ID {{ clusterId }}）的日志访问尚未就绪</strong>
      <p>{{ readOnlyAccess?.message || '请刷新页面，确认当前集群的只读访问配置。' }}</p>
      <details>
        <summary>配置步骤（平台管理员）</summary>
        <ol>
          <li>使用当前集群的管理员 kubeconfig，运行部署目录中的 configure-logging-readonly.py，指定 --cluster-id {{ clusterId }} 和实际 Loki 的命名空间、Service、端口。</li>
          <li>将生成的只读凭据目录挂载到 OpsHub 后端，运行部署检查，确认包含集群 ID {{ clusterId }}。</li>
          <li>重启后端加载配置，刷新此页，再测试并保存连接。</li>
        </ol>
      </details>
    </div>
    <form @submit.prevent="testConnection">
      <fieldset :disabled="Boolean(busy) || prerequisitesBlocked">
        <label v-if="authorizedServices.length" class="data-scope-choice">
          已授权的 Loki Service
          <select aria-label="已授权的 Loki Service" :value="selectedService" @change="selectAuthorizedService">
            <option value="">请选择当前集群的 Loki Service</option>
            <option v-for="(target, index) in authorizedServices" :key="index" :value="String(index)">
              {{ target.namespace }} / {{ target.name }} : {{ target.port }}
            </option>
          </select>
        </label>
        <label class="data-scope-choice"
          >数据范围<select v-model="scopeMode" aria-label="数据范围" required>
            <option value="" disabled>请选择数据范围</option>
            <option value="dedicated">独立数据源：仅采集当前集群</option>
            <option value="shared">共享数据源：包含多个集群</option>
          </select>
        </label>
        <template v-if="scopeMode === 'shared'">
          <label>集群标签<input v-model.trim="clusterLabel" placeholder="cluster" required /></label>
          <label>当前集群的标签值<input v-model.trim="clusterValue" placeholder="填写日志中的准确标签值" required /></label>
        </template>
        <label
          >命名空间<input v-model.trim="namespace" required placeholder="填写 Loki 所在命名空间"
        /></label>
        <label
          >Service 名称<input
            v-model.trim="service"
            required
            placeholder="填写实际 Service 名称"
        /></label>
        <label
          >Service 端口<input
            v-model.number="port"
            type="number"
            min="1"
            max="65535"
            required
        /></label>
      </fieldset>
      <p class="connection-help">
        请确认该 Loki 实际采集的数据范围。共享数据源的查询将始终限定到填写的集群标签值；旧连接确认后才能向命名空间成员开放日志查询。
      </p>
      <p class="connection-help">
        填写 Loki
        所在的命名空间；下方查询条件中选择业务应用的命名空间。连接需要预先配置专用只读访问，当前支持无需额外认证头的
        HTTP Service。
      </p>
      <p v-if="error" role="alert" class="connection-error">{{ error }}</p>
      <p v-if="tested" role="status" class="connection-success">
        连接测试通过，可以保存。{{
          tested.capabilities?.hasNamespaceLabel
            ? '支持按命名空间查询。'
            : '缺少 namespace 标签，受控日志查询可能不可用。'
        }}
      </p>
      <p v-if="saved" role="status" class="connection-success">
        已保存 Loki 连接，可以在下方查询日志。
      </p>
      <div class="connection-actions">
        <button type="submit" :disabled="Boolean(busy) || !valid">
          {{ busy === 'test' ? '正在测试…' : '测试连接' }}</button
        ><button
          type="button"
          :disabled="Boolean(busy) || !tested || !valid"
          @click="saveConnection"
        >
          {{ busy === 'save' ? '正在保存…' : '保存连接' }}
        </button>
      </div>
    </form>
  </section>
  <section v-else-if="!status?.bound" class="connection-panel">
    <h2>尚未接入 Loki</h2>
    <p>请联系平台管理员配置已有 Loki 连接。</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { usePermissionStore } from '@/stores/permission'
import {
  testExistingLokiConnection,
  saveExistingLokiConnection,
  type LoggingStatus,
  type LoggingBindParams,
  type LoggingDataScope,
} from '@/api/kubernetes'
const permissions = usePermissionStore()
const canConfigure = computed(() => permissions.has('kubernetes:logging:manage'))
const props = defineProps<{
  clusterId: number
  clusterName?: string
  status: LoggingStatus | null
}>()
const emit = defineEmits<{ saved: [LoggingStatus] }>()
const readOnlyAccess = computed(() => props.status?.readOnlyAccess?.clusterId === props.clusterId ? props.status.readOnlyAccess : undefined)
const prerequisitesBlocked = computed(() => Boolean(props.status?.readOnlyAccess) && readOnlyAccess.value?.configured !== true)
const authorizedServices = computed(() => readOnlyAccess.value?.services || [])
const namespace = ref(''),
  service = ref(''),
  port = ref(3100)
const scopeMode = ref<LoggingDataScope['mode']>('')
const clusterLabel = ref('')
const clusterValue = ref('')
const busy = ref<'' | 'test' | 'save'>(''),
  error = ref(''),
  saved = ref(false),
  tested = ref<LoggingStatus | null>(null)
let generation = 0
const valid = computed(
  () =>
    !prerequisitesBlocked.value &&
    /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(namespace.value) &&
    /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(service.value) &&
    Number.isInteger(port.value) &&
    port.value > 0 &&
    port.value <= 65535 &&
    (scopeMode.value === 'dedicated' || (scopeMode.value === 'shared' &&
      /^[A-Za-z_][A-Za-z0-9_]*$/.test(clusterLabel.value) &&
      clusterValue.value.length > 0 && clusterValue.value.length <= 256)),
)
watch(
  [() => props.clusterId, () => props.status],
  () => {
    generation++
    busy.value = ''
    error.value = ''
    tested.value = null
    const ep = props.status?.config.endpoint
    namespace.value = ep?.namespace || ''
    service.value = ep?.serviceName || ''
    port.value = ep?.servicePort || 3100
    scopeMode.value = props.status?.config.dataScope?.mode || ''
    clusterLabel.value = props.status?.config.dataScope?.clusterLabel || ''
    clusterValue.value = props.status?.config.dataScope?.clusterValue || ''
    saved.value = false
  },
  { immediate: true },
)
const selectedService = computed(() => {
  const index = authorizedServices.value.findIndex(target => target.namespace === namespace.value && target.name === service.value && Number(target.port) === port.value)
  return index < 0 ? '' : String(index)
})
function selectAuthorizedService(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (value === '') return
  const target = authorizedServices.value[Number(value)]
  if (!target) return
  namespace.value = target.namespace
  service.value = target.name
  port.value = Number(target.port)
}
watch([namespace, service, port, scopeMode, clusterLabel, clusterValue], () => {
  generation++
  tested.value = null
  saved.value = false
  error.value = ''
})
const payload = (): LoggingBindParams => ({
  dataScope: scopeMode.value === 'shared'
    ? { mode: 'shared', clusterLabel: clusterLabel.value, clusterValue: clusterValue.value }
    : { mode: scopeMode.value },
  endpoint: {
    type: 'cluster_service',
    namespace: namespace.value,
    serviceName: service.value,
    servicePort: port.value,
    scheme: 'http',
  },
})
function message(e: unknown) {
  const v = e as {
    response?: { data?: { message?: string } }
    message?: string
  }
  return v.response?.data?.message || v.message || '请求失败，请重试'
}
async function testConnection() {
  if (!valid.value || busy.value) return
  const id = props.clusterId,
    seq = ++generation
  busy.value = 'test'
  tested.value = null
  error.value = ''
  saved.value = false
  try {
    const r = await testExistingLokiConnection(id, payload())
    if (seq === generation && id === props.clusterId) tested.value = r
  } catch (e) {
    if (seq === generation) error.value = message(e)
  } finally {
    if (seq === generation) busy.value = ''
  }
}
async function saveConnection() {
  if (!tested.value || busy.value) return
  const id = props.clusterId,
    seq = ++generation
  busy.value = 'save'
  error.value = ''
  try {
    const r = await saveExistingLokiConnection(
      id,
      payload(),
      props.status?.config.connectionGeneration || 0,
    )
    if (seq === generation && id === props.clusterId) {
      emit('saved', r)
      saved.value = true
      tested.value = null
    }
  } catch (e) {
    if (seq === generation) {
      error.value = message(e)
      tested.value = null
    }
  } finally {
    if (seq === generation) busy.value = ''
  }
}
</script>

<style scoped>
.connection-panel {
  padding: 20px;
  border: 1px solid #dce2ea;
  border-radius: 12px;
  background: #fff;
  margin: 16px 0;
}
.connection-heading h2 {
  font-size: 18px;
  margin: 0 0 8px;
}
.connection-heading p,
.connection-help {
  color: #606266;
  line-height: 1.6;
  font-size: 13px;
}
fieldset {
  border: 0;
  padding: 0;
  display: grid;
  grid-template-columns: 1fr 1fr 140px;
  gap: 16px;
  min-width: 0;
}
label {
  display: flex;
  flex-direction: column;
  gap: 8px;
  font-size: 14px;
  min-width: 0;
}
input,
select {
  border: 1px solid #cbd5e1;
  padding: 10px;
  border-radius: 6px;
  min-width: 0;
  width: 100%;
  box-sizing: border-box;
}
.data-scope-choice {
  grid-column: 1 / -1;
}
.connection-actions {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
}
button {
  padding: 10px 18px;
  border-radius: 6px;
  background: #111827;
  color: #fff;
  border: 0;
  cursor: pointer;
}
button:disabled {
  opacity: 0.5;
  cursor: default;
}
.connection-error {
  color: #b42318;
}
.connection-success {
  color: #166534;
}
:focus-visible {
  outline: 2px solid #b8860b;
  outline-offset: 3px;
}
@media (max-width: 600px) {
  fieldset {
    grid-template-columns: 1fr;
  }
}
</style>
