<template>
  <el-dialog
    :model-value="modelValue"
    title="核实并绑定资源"
    width="min(820px, 95vw)"
    :close-on-click-modal="false"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <p class="dialog-lead">
      仅绑定经过服务端实时核实身份（UID / 创建指纹）的资源。绑定不会修改或删除底层资源。
    </p>

    <form class="binding-form" @submit.prevent="previewTargets">
      <div class="mode-row">
        <label class="field-label">
          <span>绑定类型</span>
          <select v-model="bindingKind" aria-label="绑定类型" class="native-control">
            <option value="kubernetes">Kubernetes 资源（工作负载 / 服务 / Pod / 存储）</option>
            <option value="external">外部资产（主机 / 数据库实例）</option>
          </select>
        </label>
      </div>

      <!-- 模式 1：Kubernetes 资源可视化检索与多选 -->
      <template v-if="bindingKind === 'kubernetes'">
        <section class="picker-panel" aria-label="Kubernetes 资源可视化选择器">
          <div class="picker-toolbar">
            <label class="field-label compact">
              <span>集群</span>
              <select
                v-model.number="k8sFilter.clusterId"
                aria-label="检索集群"
                class="native-control"
                @focus="ensureClustersLoaded"
                @change="handleClusterChange"
              >
                <option :value="0">{{ clustersLoading ? '加载集群中...' : '选择或加载集群' }}</option>
                <option v-for="c in clusters" :key="c.id" :value="c.id">{{ c.alias || c.name }} (#{{ c.id }})</option>
              </select>
            </label>
            <label class="field-label compact">
              <span>命名空间</span>
              <input
                v-model="k8sFilter.namespace"
                list="k8s-binding-ns-list"
                placeholder="全部授权命名空间"
                aria-label="检索命名空间"
                class="native-control"
              />
              <datalist id="k8s-binding-ns-list">
                <option v-for="ns in namespaces" :key="ns" :value="ns" />
              </datalist>
            </label>
            <label class="field-label grow">
              <span>资源名称关键字</span>
              <input
                v-model="k8sFilter.q"
                placeholder="输入 Deployment / Service / Pod 名称..."
                aria-label="检索资源关键字"
                class="native-control"
                @keydown.enter.prevent="searchK8sCandidates"
              />
            </label>
            <el-button :loading="k8sSearching" @click="searchK8sCandidates">检索集群资源</el-button>
          </div>

          <div class="kind-pills" role="group" aria-label="资源类别快捷筛选">
            <button
              v-for="preset in kindPresets"
              :key="preset.key"
              type="button"
              class="kind-pill"
              :class="{ active: k8sFilter.preset === preset.key }"
              @click="selectKindPreset(preset.key)"
            >
              {{ preset.label }}
            </button>
          </div>

          <p v-if="k8sSearchError" class="inline-warn" role="alert">{{ k8sSearchError }}</p>

          <div v-if="k8sCandidates.length" class="candidate-box">
            <div class="candidate-box-head">
              <span>候选资源（已勾选 {{ selectedK8sMap.size }} 项，支持批量核实绑定）</span>
              <div class="candidate-head-actions">
                <el-button
                  v-if="primarySelectedWorkload"
                  link
                  size="small"
                  :loading="graphLoading"
                  @click="discoverRelatedResources"
                >
                  发现同应用关联 Service / Ingress / PVC
                </el-button>
                <el-button v-if="selectedK8sMap.size > 0" link size="small" @click="clearSelectedK8s">清空勾选</el-button>
              </div>
            </div>
            <ul class="candidate-list" role="listbox" aria-label="Kubernetes 候选资源">
              <li
                v-for="item in k8sCandidates"
                :key="resourceKey(item.ref)"
                class="candidate-row"
                :class="{ checked: selectedK8sMap.has(resourceKey(item.ref)) }"
                @click="toggleK8sCandidate(item.ref)"
              >
                <input
                  type="checkbox"
                  :checked="selectedK8sMap.has(resourceKey(item.ref))"
                  :aria-label="`选择 ${item.ref.kind} ${item.ref.name}`"
                  @click.stop="toggleK8sCandidate(item.ref)"
                />
                <span class="kind-badge">{{ item.ref.kind }}</span>
                <div class="candidate-main">
                  <strong>{{ item.ref.name }}</strong>
                  <span class="candidate-sub">
                    集群 #{{ item.ref.clusterId }} · {{ item.ref.namespace || '集群级' }} · UID {{ item.ref.uid.slice(0, 12) }}
                  </span>
                </div>
                <span class="health-tag" :data-health="item.health || 'neutral'">{{ item.status || '已观测' }}</span>
              </li>
            </ul>
          </div>
        </section>

        <details class="manual-identity-details" :open="manualFieldsOpen">
          <summary @click.prevent="manualFieldsOpen = !manualFieldsOpen">
            精确资源身份字段（资源探索带入或单条手动核对）
          </summary>
          <div class="resource-form">
            <label class="field-label">
              <span>集群 ID</span>
              <input v-model.number="resourceDraft.clusterId" type="number" min="1" aria-label="绑定集群 ID" class="native-control" />
            </label>
            <label v-for="field in resourceInputFields" :key="field.key" class="field-label">
              <span>{{ field.label }}</span>
              <el-input v-model="resourceDraft[field.key]" :aria-label="`绑定${field.label}`" maxlength="253" />
            </label>
          </div>
        </details>
      </template>

      <!-- 模式 2：外部资产（主机 / 数据库）可视化检索 + ID 核对 -->
      <template v-else>
        <div class="external-grid">
          <label class="field-label">
            <span>资产类型</span>
            <select v-model="assetKind" aria-label="资产类型" class="native-control" @change="handleAssetKindChange">
              <option v-for="(label, kind) in assetLabels" :key="kind" :value="kind">{{ label }}</option>
            </select>
          </label>
          <label class="field-label">
            <span>资产 ID</span>
            <input
              v-model="assetId"
              type="number"
              min="1"
              step="1"
              placeholder="可从下方检索点击自动带入，或直接输入 ID"
              aria-label="资产 ID"
              class="native-control"
            />
          </label>
        </div>

        <section class="picker-panel" aria-label="外部资产检索选择器">
          <div class="picker-toolbar">
            <label class="field-label grow">
              <span>按名称或地址检索已授权{{ assetLabels[assetKind] }}</span>
              <input
                v-model="assetKeyword"
                :placeholder="assetKind === 'host' ? '输入主机名称或 IP 回车检索...' : '输入数据库实例名或地址回车检索...'"
                aria-label="检索外部资产关键字"
                class="native-control"
                @keydown.enter.prevent="searchExternalCandidates"
              />
            </label>
            <el-button :loading="assetSearching" @click="searchExternalCandidates">
              检索可选{{ assetLabels[assetKind] }}
            </el-button>
          </div>

          <p v-if="assetSearchError" class="inline-warn" role="alert">{{ assetSearchError }}</p>

          <ul v-if="assetCandidates.length" class="candidate-list" role="listbox" aria-label="外部资产候选列表">
            <li
              v-for="cand in assetCandidates"
              :key="cand.id"
              class="candidate-row"
              :class="{ checked: Number(assetId) === cand.id }"
              @click="selectExternalCandidate(cand.id)"
            >
              <span class="kind-badge">{{ cand.badge }}</span>
              <div class="candidate-main">
                <strong>{{ cand.name }}</strong>
                <span class="candidate-sub">ID #{{ cand.id }} · {{ cand.subtitle }}</span>
              </div>
              <span class="pick-hint">{{ Number(assetId) === cand.id ? '已选定' : '点击带入' }}</span>
            </li>
          </ul>
          <p v-else-if="assetSearched && !assetSearching" class="muted-note">未找到匹配的已授权{{ assetLabels[assetKind] }}。</p>
        </section>
      </template>

      <div class="verify-action-row">
        <el-button native-type="submit" :disabled="!pendingInputs.length" :loading="previewLoading">
          核实目标身份{{ pendingInputs.length > 1 ? `（${pendingInputs.length} 项）` : '' }}
        </el-button>
        <span class="muted-note">服务端将实时校验当前账号权限与资源唯一身份。</span>
      </div>
    </form>

    <el-alert v-if="bindingError" :title="bindingError" type="error" :closable="false" class="mt-alert" />

    <section v-if="previews.length" class="binding-preview" aria-label="绑定身份预览">
      <div class="preview-header">
        <strong>身份核实结果（就绪 {{ readyPreviews.length }} / {{ previews.length }}）</strong>
      </div>
      <ul class="preview-list">
        <li v-for="(item, idx) in previews" :key="idx" class="preview-item" :data-status="item.status">
          <div class="preview-item-head">
            <span class="status-pill" :data-status="item.status">{{ bindingStatusLabels[item.status] || item.status }}</span>
            <strong v-if="item.status === 'ready'">{{ item.displayName }}</strong>
          </div>
          <template v-if="item.status === 'ready'">
            <p v-if="item.resourceRef" class="preview-meta">
              {{ item.resourceRef.kind }} / {{ item.resourceRef.namespace || '集群级' }} / {{ item.resourceRef.name }} · UID {{ item.resourceRef.uid }}
            </p>
            <p v-if="item.externalRef" class="preview-meta">
              {{ assetLabels[item.externalRef.kind] }} · ID {{ item.externalRef.id }} · 身份 {{ item.externalRef.identity }}
            </p>
            <p class="preview-time">核实于 {{ evidenceTime(item.verifiedAt) }}</p>
          </template>
        </li>
      </ul>
      <el-checkbox v-if="readyPreviews.length" v-model="acknowledged">
        确认此身份属于当前应用，创建显式绑定。
      </el-checkbox>
    </section>

    <template #footer>
      <el-button @click="emit('update:modelValue', false)">关闭</el-button>
      <el-button
        type="primary"
        :disabled="!confirmedInputs.length || !acknowledged"
        :loading="saving"
        @click="confirmBindings"
      >
        确认绑定{{ confirmedInputs.length > 1 ? `（${confirmedInputs.length} 项）` : '' }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  createApplicationBinding,
  previewApplicationBinding,
  type ApplicationBinding,
  type BindingInput,
  type ExternalAssetRef,
} from '@/api/applications'
import { getResourceGraph, searchResources, type ResourceRef, type ResourceSearchItem } from '@/api/resourceExplorer'
import { getClusterList, getNamespaces } from '@/api/kubernetes'
import { getHostList } from '@/api/host'
import { listDatabaseInstances } from '@/api/database'
import { bindingStatusLabels, confirmedBindingInput, evidenceTime, visibleBinding } from '../applicationModel'
import { requestError } from '../resourceExplorerModel'

const props = defineProps<{
  modelValue: boolean
  applicationId: string
  prefill: ResourceRef | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  bound: []
}>()

const assetLabels: Record<ExternalAssetRef['kind'], string> = { host: '主机', database: '数据库' }
const resourceInputFields: Array<{ key: keyof Omit<ResourceRef, 'clusterId'>; label: string }> = [
  { key: 'apiGroup', label: 'API 组' },
  { key: 'version', label: 'API 版本' },
  { key: 'resource', label: '资源复数名' },
  { key: 'kind', label: '类型' },
  { key: 'namespace', label: '命名空间' },
  { key: 'name', label: '名称' },
  { key: 'uid', label: 'UID' },
  { key: 'resourceVersion', label: '资源版本' },
]

const kindPresets = [
  { key: 'workloads', label: '工作负载 (Deployment/StatefulSet/DaemonSet/Job)', kinds: ['Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob'] },
  { key: 'network', label: '服务与入口 (Service/Ingress)', kinds: ['Service', 'Ingress'] },
  { key: 'pods', label: 'Pod 实例', kinds: ['Pod'] },
  { key: 'storage', label: '存储卷 (PVC)', kinds: ['PersistentVolumeClaim'] },
  { key: 'all', label: '全部常用资源', kinds: [] as string[] },
] as const

const emptyResource = (): ResourceRef => ({
  clusterId: 0,
  apiGroup: '',
  version: 'v1',
  resource: '',
  kind: '',
  namespace: '',
  name: '',
  uid: '',
  resourceVersion: '',
})

const bindingKind = ref<'kubernetes' | 'external'>('kubernetes')
const assetKind = ref<ExternalAssetRef['kind']>('host')
const assetId = ref('')
const resourceDraft = reactive<ResourceRef>(emptyResource())
const manualFieldsOpen = ref(true)

const clusters = ref<Array<{ id: number; name: string; alias?: string }>>([])
const clustersLoading = ref(false)
const namespaces = ref<string[]>([])
const k8sFilter = reactive({ clusterId: 0, namespace: '', q: '', preset: 'workloads' as (typeof kindPresets)[number]['key'] })
const k8sCandidates = ref<ResourceSearchItem[]>([])
const k8sSearching = ref(false)
const k8sSearchError = ref('')
const graphLoading = ref(false)
const selectedK8sMap = reactive(new Map<string, ResourceRef>())

interface ExternalCandidateItem { id: number; name: string; badge: string; subtitle: string }
const assetKeyword = ref('')
const assetCandidates = ref<ExternalCandidateItem[]>([])
const assetSearching = ref(false)
const assetSearched = ref(false)
const assetSearchError = ref('')

const previews = ref<ApplicationBinding[]>([])
const acknowledged = ref(false)
const bindingError = ref('')
const previewLoading = ref(false)
const saving = ref(false)
let previewEpoch = 0

function resourceKey(ref: ResourceRef): string {
  return `${ref.clusterId}/${ref.apiGroup}/${ref.kind}/${ref.namespace}/${ref.name}/${ref.uid}`
}

function isCompleteResourceRef(ref: ResourceRef): boolean {
  return (
    Number.isSafeInteger(ref.clusterId) &&
    ref.clusterId > 0 &&
    !['version', 'resource', 'kind', 'name', 'uid', 'resourceVersion'].some(k => !ref[k as keyof ResourceRef])
  )
}

const pendingInputs = computed<BindingInput[]>(() => {
  if (bindingKind.value === 'external') {
    const id = Number(assetId.value)
    return Number.isSafeInteger(id) && id > 0
      ? [{ kind: 'external', externalRef: { kind: assetKind.value, id, identity: '' } }]
      : []
  }
  if (selectedK8sMap.size > 0) {
    return Array.from(selectedK8sMap.values()).map(r => ({ kind: 'kubernetes', resourceRef: { ...r } }))
  }
  if (isCompleteResourceRef(resourceDraft)) {
    return [{ kind: 'kubernetes', resourceRef: { ...resourceDraft } }]
  }
  return []
})

const readyPreviews = computed(() => previews.value.filter(p => p.status === 'ready'))
const confirmedInputs = computed<BindingInput[]>(() =>
  readyPreviews.value.map(p => confirmedBindingInput(p)).filter((v): v is BindingInput => Boolean(v)),
)

const primarySelectedWorkload = computed<ResourceRef | null>(() => {
  for (const r of selectedK8sMap.values()) {
    if (['Deployment', 'StatefulSet', 'DaemonSet'].includes(r.kind)) return r
  }
  return null
})

function invalidatePreview() {
  previewEpoch++
  previews.value = []
  acknowledged.value = false
  previewLoading.value = false
  bindingError.value = ''
}

watch([bindingKind, assetKind, assetId, resourceDraft], invalidatePreview, { deep: true, flush: 'sync' })

watch(
  () => props.modelValue,
  visible => {
    invalidatePreview()
    if (!visible) return
    selectedK8sMap.clear()
    k8sCandidates.value = []
    k8sSearchError.value = ''
    assetCandidates.value = []
    assetSearched.value = false
    assetSearchError.value = ''
    assetKeyword.value = ''
    assetId.value = ''
    if (props.prefill) {
      bindingKind.value = 'kubernetes'
      Object.assign(resourceDraft, props.prefill)
      manualFieldsOpen.value = true
    } else {
      Object.assign(resourceDraft, emptyResource())
      bindingKind.value = 'external'
      manualFieldsOpen.value = true
    }
  },
)

async function ensureClustersLoaded() {
  if (clusters.value.length || clustersLoading.value) return
  clustersLoading.value = true
  try {
    const res: any = await getClusterList({ skipErrorMessage: true })
    const list = Array.isArray(res) ? res : Array.isArray(res?.list) ? res.list : Array.isArray(res?.items) ? res.items : []
    clusters.value = list
    if (!k8sFilter.clusterId && clusters.value.length) {
      k8sFilter.clusterId = clusters.value[0]!.id
      void loadClusterNamespaces(k8sFilter.clusterId)
    }
  } catch {
    // Allow manual fallback when cluster list cannot be fetched.
  } finally {
    clustersLoading.value = false
  }
}

async function loadClusterNamespaces(clusterId: number) {
  namespaces.value = []
  if (!clusterId) return
  try {
    const res: any = await getNamespaces(clusterId, { skipErrorMessage: true })
    const items = Array.isArray(res) ? res : Array.isArray(res?.items) ? res.items : []
    namespaces.value = items.map((item: any) => (typeof item === 'string' ? item : item?.name)).filter(Boolean)
  } catch {
    namespaces.value = []
  }
}

function handleClusterChange() {
  void loadClusterNamespaces(k8sFilter.clusterId)
}

function selectKindPreset(key: (typeof kindPresets)[number]['key']) {
  k8sFilter.preset = key
  if (k8sCandidates.value.length || k8sFilter.clusterId) {
    void searchK8sCandidates()
  }
}

async function searchK8sCandidates() {
  k8sSearchError.value = ''
  if (!clusters.value.length && !k8sFilter.clusterId) {
    await ensureClustersLoaded()
  }
  const preset = kindPresets.find(p => p.key === k8sFilter.preset)
  k8sSearching.value = true
  try {
    const res = await searchResources({
      clusterIds: k8sFilter.clusterId ? [k8sFilter.clusterId] : clusters.value.map(c => c.id),
      namespace: k8sFilter.namespace.trim() || undefined,
      kinds: preset ? [...preset.kinds] : [],
      q: k8sFilter.q.trim() || undefined,
      limit: 40,
    })
    k8sCandidates.value = (res.items || []).filter(item => isCompleteResourceRef(item.ref))
  } catch (error) {
    k8sSearchError.value = requestError(error)
  } finally {
    k8sSearching.value = false
  }
}

function toggleK8sCandidate(ref: ResourceRef) {
  const key = resourceKey(ref)
  if (selectedK8sMap.has(key)) {
    selectedK8sMap.delete(key)
  } else {
    selectedK8sMap.set(key, { ...ref })
    Object.assign(resourceDraft, ref)
  }
  invalidatePreview()
}

function clearSelectedK8s() {
  selectedK8sMap.clear()
  invalidatePreview()
}

async function discoverRelatedResources() {
  const anchor = primarySelectedWorkload.value
  if (!anchor || graphLoading.value) return
  graphLoading.value = true
  k8sSearchError.value = ''
  try {
    const graph = await getResourceGraph(anchor)
    const related = (graph.nodes || [])
      .map(n => n.ref)
      .filter(r => isCompleteResourceRef(r) && ['Service', 'Ingress', 'PersistentVolumeClaim', 'Deployment', 'StatefulSet'].includes(r.kind))
    let added = 0
    for (const ref of related) {
      const key = resourceKey(ref)
      if (!selectedK8sMap.has(key)) {
        selectedK8sMap.set(key, { ...ref })
        added++
      }
      if (!k8sCandidates.value.some(c => resourceKey(c.ref) === key)) {
        k8sCandidates.value.unshift({ ref, status: '关联发现', observedAt: graph.observedAt })
      }
    }
    invalidatePreview()
    if (added > 0) {
      ElMessage.success(`已勾选 ${added} 个关联资源，请核实目标身份后确认绑定`)
    } else {
      ElMessage.info('未发现更多可直绑的同应用关联资源')
    }
  } catch (error) {
    k8sSearchError.value = requestError(error)
  } finally {
    graphLoading.value = false
  }
}

function handleAssetKindChange() {
  assetId.value = ''
  assetCandidates.value = []
  assetSearched.value = false
  assetSearchError.value = ''
}

async function searchExternalCandidates() {
  assetSearching.value = true
  assetSearched.value = true
  assetSearchError.value = ''
  try {
    if (assetKind.value === 'host') {
      const res: any = await getHostList({ page: 1, pageSize: 30, keyword: assetKeyword.value.trim() || undefined })
      const list = Array.isArray(res?.list) ? res.list : Array.isArray(res) ? res : []
      assetCandidates.value = list.map((h: any) => ({
        id: Number(h.id),
        name: h.name || h.ip || `主机 #${h.id}`,
        badge: h.osType === 'windows' ? 'Windows' : 'Linux',
        subtitle: [h.ip, h.groupName].filter(Boolean).join(' · ') || '主机资产',
      })).filter((item: ExternalCandidateItem) => item.id > 0)
    } else {
      const res: any = await listDatabaseInstances({ page: 1, pageSize: 30, keyword: assetKeyword.value.trim() || undefined })
      const list = Array.isArray(res?.list) ? res.list : Array.isArray(res?.items) ? res.items : Array.isArray(res) ? res : []
      assetCandidates.value = list.map((db: any) => ({
        id: Number(db.id),
        name: db.name || `数据库 #${db.id}`,
        badge: String(db.dbType || db.type || 'DB').toUpperCase(),
        subtitle: [db.host ? `${db.host}:${db.port || ''}` : '', db.environment].filter(Boolean).join(' · ') || '数据库实例',
      })).filter((item: ExternalCandidateItem) => item.id > 0)
    }
  } catch (error) {
    assetSearchError.value = requestError(error)
  } finally {
    assetSearching.value = false
  }
}

function selectExternalCandidate(id: number) {
  assetId.value = String(id)
}

async function previewTargets() {
  const inputs = pendingInputs.value
  if (!inputs.length || !props.applicationId) return
  invalidatePreview()
  const epoch = previewEpoch
  const appId = props.applicationId
  previewLoading.value = true
  try {
    const results = await Promise.all(inputs.map(input => previewApplicationBinding(appId, input)))
    if (epoch === previewEpoch && appId === props.applicationId && props.modelValue) {
      previews.value = results.map(visibleBinding)
    }
  } catch (error) {
    if (epoch === previewEpoch) {
      bindingError.value = requestError(error)
    }
  } finally {
    if (epoch === previewEpoch) {
      previewLoading.value = false
    }
  }
}

async function confirmBindings() {
  const inputs = confirmedInputs.value
  if (!inputs.length || !acknowledged.value || saving.value || !props.applicationId) return
  const appId = props.applicationId
  saving.value = true
  bindingError.value = ''
  try {
    for (const input of inputs) {
      await createApplicationBinding(appId, input)
    }
    emit('update:modelValue', false)
    ElMessage.success(inputs.length > 1 ? `已核实并创建 ${inputs.length} 项资源绑定；未修改底层资源` : '绑定已创建；未修改底层资源')
    emit('bound')
  } catch (error) {
    invalidatePreview()
    bindingError.value = `${requestError(error)}；请重新核实身份后再绑定。`
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.dialog-lead {
  margin: 0 0 14px;
  color: #526075;
  font-size: 13px;
  line-height: 1.55;
}
.binding-form {
  display: grid;
  gap: 14px;
}
.mode-row,
.external-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 12px;
}
.field-label {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
  color: #142033;
  min-width: 0;
}
.field-label.compact {
  min-width: 150px;
}
.field-label.grow {
  flex: 1;
  min-width: 200px;
}
.native-control {
  box-sizing: border-box;
  width: 100%;
  height: 34px;
  padding: 5px 10px;
  border: 1px solid #cdd5e0;
  border-radius: 6px;
  background: #fff;
  color: #142033;
  font: inherit;
  font-size: 13px;
}
.picker-panel {
  padding: 12px 14px;
  border: 1px solid #dfe5ee;
  border-radius: 8px;
  background: #f7f9fc;
  display: grid;
  gap: 10px;
}
.picker-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 10px;
}
.kind-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.kind-pill {
  padding: 4px 10px;
  border: 1px solid #d5dde8;
  border-radius: 999px;
  background: #fff;
  color: #475569;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.kind-pill.active {
  border-color: #142033;
  background: #142033;
  color: #fff;
}
.candidate-box {
  border: 1px solid #dfe5ee;
  border-radius: 6px;
  background: #fff;
  overflow: hidden;
}
.candidate-box-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  padding: 8px 12px;
  background: #f1f5f9;
  border-bottom: 1px solid #e2e8f0;
  font-size: 12px;
  color: #334155;
}
.candidate-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.candidate-list {
  list-style: none;
  margin: 0;
  padding: 0;
  max-height: 220px;
  overflow-y: auto;
  background: #fff;
}
.candidate-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-bottom: 1px solid #eef2f6;
  cursor: pointer;
}
.candidate-row:last-child {
  border-bottom: 0;
}
.candidate-row:hover {
  background: #f8fafc;
}
.candidate-row.checked {
  background: #eff6ff;
}
.kind-badge {
  flex-shrink: 0;
  padding: 2px 7px;
  border-radius: 4px;
  background: #e2e8f0;
  color: #1e293b;
  font-size: 11px;
  font-weight: 600;
}
.candidate-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.candidate-main strong {
  font-size: 13px;
  color: #0f172a;
}
.candidate-sub {
  font-size: 12px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}
.health-tag,
.pick-hint {
  flex-shrink: 0;
  font-size: 12px;
  color: #475569;
}
.health-tag[data-health='abnormal'],
.health-tag[data-health='warning'] {
  color: #b45309;
  font-weight: 600;
}
.health-tag[data-health='healthy'] {
  color: #047857;
}
.manual-identity-details {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 10px 12px;
  background: #fff;
}
.manual-identity-details summary {
  cursor: pointer;
  font-size: 12px;
  font-weight: 600;
  color: #475569;
}
.resource-form {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 10px;
}
.verify-action-row {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.muted-note {
  margin: 0;
  font-size: 12px;
  color: #64748b;
}
.inline-warn {
  margin: 0;
  font-size: 12px;
  color: #b91c1c;
}
.mt-alert {
  margin-top: 12px;
}
.binding-preview {
  margin-top: 14px;
  padding: 14px 16px;
  border: 1px solid #cbd5e1;
  border-radius: 8px;
  background: #f8fafc;
  display: grid;
  gap: 10px;
}
.binding-preview :deep(.el-checkbox) {
  white-space: normal;
  height: auto;
}
.binding-preview :deep(.el-checkbox__label) {
  white-space: normal;
}
.preview-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 8px;
}
.preview-item {
  padding: 8px 10px;
  border-radius: 6px;
  background: #fff;
  border: 1px solid #e2e8f0;
}
.preview-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.status-pill {
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  background: #fef3c7;
  color: #92400e;
}
.status-pill[data-status='ready'] {
  background: #ecfdf5;
  color: #047857;
}
.preview-meta,
.preview-time {
  margin: 4px 0 0;
  font-size: 12px;
  color: #475569;
  font-variant-numeric: tabular-nums;
}
@media (max-width: 640px) {
  .resource-form {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
