<template>
  <el-dialog
    :model-value="modelValue"
    title="从 Kubernetes 工作负载快速创建应用"
    width="min(760px, 95vw)"
    :close-on-click-modal="false"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <p class="lead-copy">
      选定一个核心工作负载即可自动初始化应用台账，并经服务端核实 UID 后绑定该工作负载及同命名空间关联资源。
    </p>

    <div class="wizard-stack">
      <div class="filter-bar">
        <label class="field-item">
          <span>集群</span>
          <select v-model.number="clusterId" aria-label="导入集群" class="native-control" @change="handleClusterChange">
            <option :value="0">{{ clustersLoading ? '加载中...' : '全部已授权集群' }}</option>
            <option v-for="c in clusters" :key="c.id" :value="c.id">{{ c.alias || c.name }} (#{{ c.id }})</option>
          </select>
        </label>
        <label class="field-item">
          <span>命名空间</span>
          <input
            v-model="namespace"
            list="quick-create-ns-list"
            placeholder="全部命名空间"
            aria-label="导入命名空间"
            class="native-control"
          />
          <datalist id="quick-create-ns-list">
            <option v-for="ns in namespaces" :key="ns" :value="ns" />
          </datalist>
        </label>
        <label class="field-item grow">
          <span>工作负载关键字</span>
          <input
            v-model="keyword"
            placeholder="搜索 Deployment / StatefulSet / DaemonSet..."
            aria-label="搜索导入工作负载"
            class="native-control"
            @keydown.enter.prevent="searchWorkloads"
          />
        </label>
        <el-button :loading="searching" @click="searchWorkloads">检索工作负载</el-button>
      </div>

      <p v-if="searchError" class="err-copy" role="alert">{{ searchError }}</p>

      <ul v-if="candidates.length" class="workload-list" role="listbox" aria-label="可导入工作负载">
        <li
          v-for="item in candidates"
          :key="`${item.ref.clusterId}/${item.ref.uid}`"
          class="workload-item"
          :class="{ active: selectedWorkload?.uid === item.ref.uid }"
          @click="pickWorkload(item.ref)"
        >
          <span class="kind-pill">{{ item.ref.kind }}</span>
          <div class="workload-meta">
            <strong>{{ item.ref.name }}</strong>
            <span>集群 #{{ item.ref.clusterId }} · {{ item.ref.namespace }} · {{ item.status }}</span>
          </div>
          <span class="select-tag">{{ selectedWorkload?.uid === item.ref.uid ? '已选中' : '选择' }}</span>
        </li>
      </ul>

      <form v-if="selectedWorkload" class="app-meta-form" @submit.prevent="createAndBind">
        <div class="meta-grid">
          <label class="field-item">
            <span>应用名称</span>
            <el-input v-model="draft.name" maxlength="120" aria-label="快速创建应用名称" />
          </label>
          <label class="field-item">
            <span>可见范围</span>
            <select v-model="draft.visibility" aria-label="快速创建可见范围" class="native-control">
              <option value="shared">团队共享（推荐，资源权限按查看者实时校验）</option>
              <option value="private">仅自己可见</option>
            </select>
          </label>
          <label class="field-item">
            <span>环境</span>
            <el-input v-model="draft.environment" maxlength="120" placeholder="如 prod / staging / test" aria-label="快速创建应用环境" />
          </label>
          <label class="field-item">
            <span>业务系统</span>
            <el-input v-model="draft.businessSystem" maxlength="120" aria-label="快速创建业务系统" />
          </label>
          <label class="field-item">
            <span>负责人</span>
            <el-input v-model="draft.owner" maxlength="120" aria-label="快速创建负责人" />
          </label>
          <label class="field-item">
            <span>关联绑定选项</span>
            <el-checkbox v-model="includeRelatedNetwork">
              同时核实并绑定关联的 Service / Ingress / PVC
            </el-checkbox>
          </label>
        </div>
      </form>

      <el-alert v-if="submitError" :title="submitError" type="error" :closable="false" />
    </div>

    <template #footer>
      <el-button @click="emit('update:modelValue', false)">取消</el-button>
      <el-button
        type="primary"
        :disabled="!selectedWorkload || !draft.name.trim()"
        :loading="submitting"
        @click="createAndBind"
      >
        创建应用并核实绑定
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  createApplication,
  createApplicationBinding,
  previewApplicationBinding,
  type Application,
  type ApplicationInput,
} from '@/api/applications'
import { getClusterList, getNamespaces } from '@/api/kubernetes'
import { getResourceGraph, searchResources, type ResourceRef, type ResourceSearchItem } from '@/api/resourceExplorer'
import { confirmedBindingInput, inferEnvironmentFromNamespace } from '../applicationModel'
import { requestError } from '../resourceExplorerModel'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  created: [app: Application]
}>()

const clusters = ref<Array<{ id: number; name: string; alias?: string }>>([])
const clustersLoading = ref(false)
const namespaces = ref<string[]>([])
const clusterId = ref(0)
const namespace = ref('')
const keyword = ref('')
const searching = ref(false)
const searchError = ref('')
const candidates = ref<ResourceSearchItem[]>([])
const selectedWorkload = ref<ResourceRef | null>(null)
const includeRelatedNetwork = ref(true)
const submitting = ref(false)
const submitError = ref('')

const draft = reactive<ApplicationInput>({
  name: '',
  description: '',
  owner: '',
  environment: '',
  businessSystem: '',
  visibility: 'shared',
})

watch(
  () => props.modelValue,
  async visible => {
    if (!visible) return
    selectedWorkload.value = null
    candidates.value = []
    searchError.value = ''
    submitError.value = ''
    Object.assign(draft, { name: '', description: '', owner: '', environment: '', businessSystem: '', visibility: 'shared' })
    await loadClustersAndInitialSearch()
  },
)

async function loadClustersAndInitialSearch() {
  clustersLoading.value = true
  try {
    const res: any = await getClusterList({ skipErrorMessage: true })
    clusters.value = Array.isArray(res) ? res : Array.isArray(res?.list) ? res.list : Array.isArray(res?.items) ? res.items : []
    if (!clusterId.value && clusters.value.length) {
      clusterId.value = clusters.value[0]!.id
      await handleClusterChange()
    }
    if (clusters.value.length) {
      await searchWorkloads()
    }
  } catch {
    // User can retry search manually.
  } finally {
    clustersLoading.value = false
  }
}

async function handleClusterChange() {
  namespaces.value = []
  if (!clusterId.value) return
  try {
    const res: any = await getNamespaces(clusterId.value, { skipErrorMessage: true })
    const items = Array.isArray(res) ? res : Array.isArray(res?.items) ? res.items : []
    namespaces.value = items.map((item: any) => (typeof item === 'string' ? item : item?.name)).filter(Boolean)
  } catch {
    namespaces.value = []
  }
}

async function searchWorkloads() {
  searching.value = true
  searchError.value = ''
  try {
    const res = await searchResources({
      clusterIds: clusterId.value ? [clusterId.value] : clusters.value.map(c => c.id),
      namespace: namespace.value.trim() || undefined,
      kinds: ['Deployment', 'StatefulSet', 'DaemonSet'],
      q: keyword.value.trim() || undefined,
      limit: 30,
    })
    candidates.value = (res.items || []).filter(item => Boolean(item.ref.uid && item.ref.resourceVersion))
  } catch (error) {
    searchError.value = requestError(error)
  } finally {
    searching.value = false
  }
}

function pickWorkload(ref: ResourceRef) {
  selectedWorkload.value = { ...ref }
  if (!draft.name.trim()) draft.name = ref.name
  if (!draft.environment.trim()) draft.environment = inferEnvironmentFromNamespace(ref.namespace) || ref.namespace
  if (!draft.businessSystem.trim()) draft.businessSystem = ref.namespace
}

async function createAndBind() {
  if (!selectedWorkload.value || !draft.name.trim() || submitting.value) return
  submitting.value = true
  submitError.value = ''
  try {
    const app = await createApplication({
      name: draft.name.trim(),
      description: draft.description.trim() || `由 ${selectedWorkload.value.kind} ${selectedWorkload.value.namespace}/${selectedWorkload.value.name} 快速初始化`,
      owner: draft.owner.trim(),
      environment: draft.environment.trim(),
      businessSystem: draft.businessSystem.trim(),
      visibility: draft.visibility || 'shared',
    })

    const targets: ResourceRef[] = [{ ...selectedWorkload.value }]
    if (includeRelatedNetwork.value) {
      try {
        const graph = await getResourceGraph(selectedWorkload.value)
        for (const node of graph.nodes || []) {
          if (
            node.ref?.uid &&
            node.ref?.resourceVersion &&
            node.ref.uid !== selectedWorkload.value.uid &&
            ['Service', 'Ingress', 'PersistentVolumeClaim'].includes(node.ref.kind)
          ) {
            targets.push(node.ref)
          }
        }
      } catch {
        // Primary workload binding still proceeds if graph lookup is unavailable.
      }
    }

    let boundCount = 0
    for (const ref of targets.slice(0, 10)) {
      try {
        const preview = await previewApplicationBinding(app.id, { kind: 'kubernetes', resourceRef: ref })
        const confirmed = confirmedBindingInput(preview)
        if (confirmed) {
          await createApplicationBinding(app.id, confirmed)
          boundCount++
        }
      } catch {
        // Individual secondary target failure must not roll back created application.
      }
    }

    ElMessage.success(`应用「${app.name}」已创建，并完成 ${boundCount} 项资源身份核实绑定`)
    emit('update:modelValue', false)
    emit('created', app)
  } catch (error) {
    submitError.value = requestError(error)
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.lead-copy {
  margin: 0 0 14px;
  color: #526075;
  font-size: 13px;
  line-height: 1.55;
}
.wizard-stack {
  display: grid;
  gap: 14px;
}
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 10px;
  padding: 12px;
  border: 1px solid #dfe5ee;
  border-radius: 8px;
  background: #f7f9fc;
}
.field-item {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
  color: #142033;
  min-width: 140px;
}
.field-item.grow {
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
.workload-list {
  list-style: none;
  margin: 0;
  padding: 0;
  max-height: 210px;
  overflow-y: auto;
  border: 1px solid #dfe5ee;
  border-radius: 8px;
}
.workload-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border-bottom: 1px solid #eef2f6;
  cursor: pointer;
}
.workload-item:last-child {
  border-bottom: 0;
}
.workload-item:hover {
  background: #f8fafc;
}
.workload-item.active {
  background: #eff6ff;
}
.kind-pill {
  padding: 2px 8px;
  border-radius: 4px;
  background: #e2e8f0;
  color: #1e293b;
  font-size: 11px;
  font-weight: 600;
}
.workload-meta {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.workload-meta strong {
  font-size: 13px;
}
.workload-meta span {
  font-size: 12px;
  color: #64748b;
}
.select-tag {
  font-size: 12px;
  font-weight: 600;
  color: #1d4ed8;
}
.app-meta-form {
  padding: 14px;
  border: 1px solid #cbd5e1;
  border-radius: 8px;
  background: #f8fafc;
}
.meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.err-copy {
  margin: 0;
  font-size: 12px;
  color: #b91c1c;
}
@media (max-width: 640px) {
  .meta-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
