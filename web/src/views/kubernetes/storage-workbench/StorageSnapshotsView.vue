<template>
  <section class="storage-view">
    <div class="storage-status-strip">
      <div class="storage-segmented" role="group" aria-label="快照资源范围">
        <button
          type="button"
          class="storage-segmented-btn"
          :aria-pressed="view === 'snapshots'"
          @click="selectView('snapshots')"
        >
          卷快照
        </button>
        <button
          type="button"
          class="storage-segmented-btn"
          :aria-pressed="view === 'classes'"
          @click="selectView('classes')"
        >
          快照类
        </button>
      </div>
      <div class="storage-toolbar-actions">
        <el-input
          v-if="view === 'snapshots'"
          v-model="namespace"
          clearable
          size="small"
          placeholder="命名空间（留空查全部）"
          aria-label="快照命名空间"
          class="snapshot-ns-input"
          @change="changeNamespace"
        />
        <el-button size="small" :loading="loading" :icon="Refresh" @click="reload">刷新</el-button>
      </div>
    </div>
    <div class="storage-note">
      <el-icon aria-hidden="true"><InfoFilled /></el-icon
      ><span>{{
        view === 'snapshots'
          ? '在 PVC 详情中创建快照；恢复创建新的 PVC，应用挂载切换需另行操作。'
          : '快照类定义驱动与删除策略，实际可用性以快照预检查为准。'
      }}</span>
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
      title="来源已达读取上限，当前快照清单不完整"
      type="warning"
      :closable="false"
      show-icon
    />
    <el-table
      :data="data?.items || []"
      v-loading="loading"
      row-key="ref.uid"
      class="storage-table"
      empty-text="当前范围没有可见资源"
    >
      <el-table-column :label="view === 'classes' ? '快照类' : '快照'" min-width="230" fixed
        ><template #default="{ row }"
          ><el-button link type="primary" :disabled="stale" @click="open(row.ref)"
            >{{ row.ref.namespace ? `${row.ref.namespace}/` : '' }}{{ row.ref.name }}</el-button
          ></template
        ></el-table-column
      >
      <el-table-column :label="view === 'classes' ? '驱动' : '历史来源 / 快照类'" min-width="230"
        ><template #default="{ row }"
          ><div class="storage-cell">
            <span>{{ row.overview.sourcePVC || row.overview.driver || '-' }}</span
            ><small>{{
              row.overview.snapshotClass || (view === 'snapshots' ? '源 PVC 身份需在详情中核对' : '')
            }}</small>
          </div></template
        ></el-table-column
      >
      <el-table-column v-if="view === 'classes'" label="删除策略" min-width="150"
        ><template #default="{ row }"
          ><el-tag type="info" size="small">{{ row.overview.deletionPolicy || '-' }}</el-tag></template
        ></el-table-column
      >
      <template v-else>
        <el-table-column label="状态" min-width="155"
          ><template #default="{ row }"
            ><el-tag :type="snapshotState(row.overview).tone" size="small">{{
              snapshotState(row.overview).label
            }}</el-tag></template
          ></el-table-column
        >
        <el-table-column label="恢复大小" min-width="150"
          ><template #default="{ row }">{{
            formatStorageWorkbenchBytes(row.overview.restoreSizeBytes as string)
          }}</template></el-table-column
        >
        <el-table-column label="检查结果" min-width="220"
          ><template #default="{ row }"
            ><span :class="row.overview.error ? 'snapshot-error' : 'storage-secondary'">{{
              row.overview.error || (row.overview.readyToUse ? '存储级快照就绪' : '当前尚未就绪')
            }}</span></template
          ></el-table-column
        >
      </template>
      <el-table-column label="操作" width="130"
        ><template #default="{ row }"
          ><el-button link type="primary" :disabled="stale" @click="open(row.ref)">核对与操作</el-button></template
        ></el-table-column
      >
    </el-table>
    <div v-if="data" class="storage-footer">
      <span
        >{{ data.totalComplete ? '共' : '已采集' }} {{ data.total }} 个{{
          view === 'classes' ? '快照类' : '快照'
        }}</span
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
import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { InfoFilled, Refresh } from '@element-plus/icons-vue'
import type { ResourceRef } from '@/api/resourceExplorer'
import { getStorageSnapshots } from '@/api/storageSnapshots'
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
const view = ref('snapshots'),
  namespace = ref(''),
  page = ref(1)
const pagePreferences = useKubernetesPreferences({ page: 'storage-snapshots', cluster: toRef(props, 'clusterId'), publishContext: false, fields: { view: preferenceField(view, { query: 'snapshotView', values: ['snapshots', 'classes'] }) } })
const { data, loading, error, stale, reload, reset } = useStorageInventory(
  (signal) => getStorageSnapshots(props.clusterId, view.value === 'classes', namespace.value, page.value, signal),
  '目标集群未提供 Snapshot API；请由集群管理员配置 CRD 和控制器',
  (meta) => emit('meta-update', meta)
)
function snapshotState(overview: Record<string, unknown>): { label: string; tone: 'info' | 'danger' | 'success' } {
  if (overview.deleting) return { label: '删除中', tone: 'info' }
  if (overview.error) return { label: '控制器报错', tone: 'danger' }
  return overview.readyToUse ? { label: '就绪', tone: 'success' } : { label: '准备中', tone: 'info' }
}
function open(target: ResourceRef) {
  emit('open-detail', { ref: target, tab: 'overview' })
}
function selectView(next: 'snapshots' | 'classes') {
  if (view.value === next) return
  view.value = next
  page.value = 1
  changeView()
}
function changeView() {
  void router.replace({ query: { ...route.query, snapshotView: view.value, namespace: namespace.value || undefined, page: undefined } })
}
function changeNamespace() {
  void router.replace({ query: { ...route.query, snapshotView: view.value, namespace: namespace.value || undefined, page: undefined } })
}
function changePage(value: number) {
  void router.replace({ query: { ...route.query, snapshotView: view.value, namespace: namespace.value || undefined, page: value === 1 ? undefined : String(value) } })
}
watch(
  () => [props.clusterId, route.query.snapshotView, route.query.namespace, route.query.page],
  (_next, previous) => {
    if (previous) {
      view.value = route.query.snapshotView === 'classes' ? 'classes' : 'snapshots'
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
.snapshot-ns-input {
  width: 180px;
}
.snapshot-error {
  color: var(--el-color-danger);
}
.inventory-sources {
  margin: 0 16px 16px;
}
</style>
