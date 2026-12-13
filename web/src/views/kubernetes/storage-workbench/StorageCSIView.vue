<template>
  <section class="storage-view">
    <div class="storage-status-strip">
      <div class="storage-segmented" role="group" aria-label="CSI 资源类型">
        <button
          v-for="item in resources"
          :key="item.value"
          type="button"
          class="storage-segmented-btn"
          :aria-pressed="resource === item.value"
          @click="selectResource(item.value)"
        >
          {{ item.label }}
        </button>
      </div>
      <div class="storage-toolbar-actions">
        <el-input
          v-if="resource === 'capacities'"
          v-model="namespace"
          clearable
          size="small"
          placeholder="命名空间（留空查全部）"
          aria-label="容量声明命名空间"
          class="csi-ns-input"
          @change="changeNamespace"
        />
        <el-button size="small" :loading="loading" :icon="Refresh" @click="reload">刷新</el-button>
      </div>
    </div>
    <div class="storage-note">
      <el-icon aria-hidden="true"><InfoFilled /></el-icon><span>{{ resourceHint }}</span>
    </div>
    <el-alert
      v-if="error"
      class="storage-alert"
      :title="error"
      :type="stale ? 'warning' : 'error'"
      :closable="false"
      show-icon
    />
    <el-alert
      v-if="data?.totalComplete === false"
      class="storage-alert"
      title="来源已达读取上限，当前清单不完整"
      type="warning"
      :closable="false"
      show-icon
    />
    <el-table
      :data="data?.items || []"
      v-loading="loading"
      row-key="ref.uid"
      class="storage-table"
      empty-text="此来源当前没有可见资源"
    >
      <el-table-column label="资源" min-width="230" fixed
        ><template #default="{ row }"
          ><el-button link type="primary" :disabled="stale" @click="open(row.ref)"
            >{{ row.ref.namespace ? `${row.ref.namespace}/` : '' }}{{ row.ref.name }}</el-button
          ><small class="storage-secondary resource-kind">{{ row.ref.kind }}</small></template
        ></el-table-column
      >
      <template v-if="resource === 'drivers'">
        <el-table-column label="卷附加声明" min-width="160"
          ><template #default="{ row }"
            ><el-tag type="info" size="small">{{
              row.overview.attachRequired == null ? '未声明' : row.overview.attachRequired ? '需要附加' : '无需附加'
            }}</el-tag></template
          ></el-table-column
        >
        <el-table-column label="生命周期" min-width="180"
          ><template #default="{ row }">{{ listText(row.overview.volumeLifecycleModes) }}</template></el-table-column
        >
        <el-table-column label="Pod 信息" min-width="160"
          ><template #default="{ row }">{{
            row.overview.podInfoOnMount == null ? '未声明' : row.overview.podInfoOnMount ? '挂载时传递' : '不传递'
          }}</template></el-table-column
        >
      </template>
      <template v-else-if="resource === 'nodes'">
        <el-table-column label="已注册驱动" min-width="260"
          ><template #default="{ row }">{{
            driverNames(row.overview.drivers) || '未报告驱动'
          }}</template></el-table-column
        >
        <el-table-column label="当前来源" min-width="180"
          ><template #default>节点驱动注册声明</template></el-table-column
        >
      </template>
      <template v-else-if="resource === 'attachments'">
        <el-table-column label="驱动 / PV" min-width="210"
          ><template #default="{ row }"
            ><div class="storage-cell">
              <span>{{ row.overview.attacher || '-' }}</span
              ><small>PV {{ row.overview.pvName || '-' }}</small>
            </div></template
          ></el-table-column
        >
        <el-table-column label="目标节点" min-width="160"
          ><template #default="{ row }">{{ row.overview.nodeName || '-' }}</template></el-table-column
        >
        <el-table-column label="附加状态" width="150"
          ><template #default="{ row }"
            ><el-tag :type="row.overview.attached ? 'success' : 'info'" size="small">{{
              row.overview.attached ? '已附加' : '未确认附加'
            }}</el-tag></template
          ></el-table-column
        >
        <el-table-column label="异常摘要" min-width="220"
          ><template #default="{ row }"
            ><span
              :class="{
                'attachment-error': errorText(row.overview.attachError) || errorText(row.overview.detachError)
              }"
              >{{
                errorText(row.overview.attachError) || errorText(row.overview.detachError) || '当前来源未报告错误'
              }}</span
            ></template
          ></el-table-column
        >
      </template>
      <template v-else>
        <el-table-column label="存储类" min-width="170"
          ><template #default="{ row }">{{ row.overview.storageClass || '-' }}</template></el-table-column
        >
        <el-table-column label="供卷容量声明" min-width="180"
          ><template #default="{ row }">{{
            formatStorageWorkbenchBytes(row.overview.capacityBytes as string)
          }}</template></el-table-column
        >
        <el-table-column label="最大卷大小" min-width="180"
          ><template #default="{ row }">{{
            formatStorageWorkbenchBytes(row.overview.maximumVolumeSizeBytes as string)
          }}</template></el-table-column
        >
      </template>
    </el-table>
    <div v-if="data" class="storage-footer">
      <span>{{ data.totalComplete ? '共' : '已采集' }} {{ data.total }} 个资源</span
      ><el-pagination
        :current-page="page"
        :page-size="20"
        :pager-count="5"
        :total="data.total"
        layout="prev, pager, next"
        @current-change="changePage"
      />
    </div>
    <StorageSourceCoverage v-if="data" class="inventory-sources" :sources="data.sources || []" />
  </section>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import { preferenceField, useKubernetesPreferences } from '../composables/useKubernetesPreferences'
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { InfoFilled, Refresh } from '@element-plus/icons-vue'
import { getStorageCSI } from '@/api/storageCSI'
import type { ResourceRef } from '@/api/resourceExplorer'
import StorageSourceCoverage from './StorageSourceCoverage.vue'
import { useStorageInventory, type StorageInventoryMeta } from './useStorageInventory'
import { formatStorageWorkbenchBytes } from './storageWorkbenchModel'

const props = defineProps<{ clusterId: number }>()
const emit = defineEmits<{
  'meta-update': [StorageInventoryMeta]
  'open-detail': [{ ref: ResourceRef; tab?: 'overview' | 'yaml' }]
}>()
const route = useRoute(),
  router = useRouter()
const resources = [
  { value: 'drivers', label: 'CSI 驱动声明' },
  { value: 'nodes', label: '节点驱动注册' },
  { value: 'attachments', label: '卷附加记录' },
  { value: 'capacities', label: '拓扑供卷容量' }
]
const resource = ref('drivers'),
  namespace = ref(''),
  page = ref(1)
const pagePreferences = useKubernetesPreferences({ page: 'storage-csi', cluster: toRef(props, 'clusterId'), publishContext: false, fields: { resource: preferenceField(resource, { query: 'csiResource', values: ['drivers', 'nodes', 'attachments', 'capacities'] }) } })
const { data, loading, error, stale, reload, reset } = useStorageInventory(
  (signal) =>
    getStorageCSI(
      props.clusterId,
      resource.value,
      resource.value === 'capacities' ? namespace.value : '',
      page.value,
      signal
    ),
  '目标集群未提供此 CSI API',
  (meta) => emit('meta-update', meta)
)
const resourceHint = computed(
  () =>
    ({
      drivers: '驱动声明描述可用能力，实际附加与挂载结果请结合资源详情核对。',
      nodes: '查看各节点登记的 CSI 驱动，进一步排查节点与驱动的对应关系。',
      attachments: '已附加不代表容器内挂载成功，请结合 Pod 事件与挂载配置排查。',
      capacities: '拓扑供卷容量是驱动声明，不代表 PVC 文件系统容量。留空命名空间需全命名空间读取权限。'
    })[resource.value]
)
const driverNames = (value: unknown) => (Array.isArray(value) ? value.map((v) => v.name).join('、') : '')
const listText = (value: unknown) => (Array.isArray(value) ? value.join('、') || '未声明' : String(value || '未声明'))
const errorText = (value: unknown) =>
  typeof value === 'object' && value !== null && 'message' in value ? String(value.message) : ''
function open(target: ResourceRef) {
  emit('open-detail', { ref: target, tab: 'overview' })
}
function selectResource(value: string) {
  if (resource.value === value) return
  resource.value = value
  page.value = 1
  changeResource()
}
function changeResource() {
  void router.replace({ query: { ...route.query, csiResource: resource.value, namespace: namespace.value || undefined, page: undefined } })
}
function changeNamespace() {
  void router.replace({ query: { ...route.query, csiResource: resource.value, namespace: namespace.value || undefined, page: undefined } })
}
function changePage(value: number) {
  void router.replace({ query: { ...route.query, csiResource: resource.value, namespace: namespace.value || undefined, page: value === 1 ? undefined : String(value) } })
}
watch(
  () => [props.clusterId, route.query.csiResource, route.query.namespace, route.query.page],
  (_next, previous) => {
    if (previous) {
      resource.value = resources.some((r) => r.value === route.query.csiResource)
        ? String(route.query.csiResource)
        : 'drivers'
      namespace.value = String(route.query.namespace || '')
    }
    page.value = Math.max(1, Math.min(1000, Number(route.query.page) || 1))
    reset()
    void reload()
  },
  { immediate: true }
)
defineExpose({ reload })
</script>
<style scoped>
.csi-ns-input {
  width: 180px;
}
.resource-kind {
  display: block;
}
.attachment-error {
  color: var(--el-color-danger);
}
.inventory-sources {
  margin: 0 16px 16px;
}
</style>
