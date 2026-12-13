<template>
  <el-drawer
    :model-value="modelValue"
    :size="drawerSize"
    :title="title"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <el-skeleton v-if="loading" :rows="8" animated />
    <el-empty v-else-if="!detail" description="暂无 PV 详情" />
    <template v-else>
      <section class="detail-identity">
        <div>
          <span class="detail-eyebrow">PersistentVolume</span>
          <h3>{{ detail.name }}</h3>
        </div>
        <el-tag :type="storagePhaseTagType(detail.phase)" effect="dark">{{ detail.phase }}</el-tag>
      </section>

      <div class="detail-summary-grid">
        <div><span>StorageClass</span><strong>{{ detail.storageClassName || '-' }}</strong></div>
        <div><span>容量</span><strong>{{ formatStorageBytes(detail.capacityBytes) }}</strong></div>
        <div><span>回收策略</span><strong>{{ detail.reclaimPolicy || '-' }}</strong></div>
        <div><span>Backend</span><strong>{{ detail.backend?.type || '-' }}</strong></div>
      </div>

      <el-tabs v-model="activeTab">
        <el-tab-pane label="概览" name="overview">
          <el-descriptions :column="1" border>
            <el-descriptions-item label="Claim">{{ claimText }}</el-descriptions-item>
            <el-descriptions-item label="关系">{{ storageRelationText(detail.relationStatus) }}</el-descriptions-item>
            <el-descriptions-item label="VolumeMode">{{ detail.volumeMode || '-' }}</el-descriptions-item>
            <el-descriptions-item label="AccessModes">{{ (detail.accessModes || []).join(', ') || '-' }}</el-descriptions-item>
            <el-descriptions-item label="Backend">{{ detail.backend?.summary || detail.backend?.type || '-' }}</el-descriptions-item>
          </el-descriptions>
        </el-tab-pane>

        <el-tab-pane label="生命周期" name="lifecycle">
          <el-alert type="warning" :closable="false" show-icon :title="storageLifecycleSuggestion(detail)" />
          <div v-if="detail.backend?.fields" class="field-list">
            <span v-for="(value, key) in detail.backend.fields" :key="key">{{ key }}={{ value }}</span>
          </div>
        </el-tab-pane>

        <el-tab-pane label="诊断" name="findings">
          <StorageFindingTags :findings="findings" empty-text="无诊断项" success-when-empty />
          <div v-for="finding in findings" :key="finding.code || finding.type" class="finding-item">
            <strong>{{ finding.message }}</strong>
            <p v-if="finding.suggestion">{{ finding.suggestion }}</p>
            <StorageEvidenceView :value="finding.evidence" />
          </div>
        </el-tab-pane>

        <el-tab-pane label="YAML" name="yaml">
          <el-skeleton v-if="yamlLoading" :rows="8" animated />
          <pre v-else-if="yamlContent" class="yaml-view">{{ yamlContent }}</pre>
          <el-empty v-else description="YAML 不可用" />
        </el-tab-pane>

        <el-tab-pane label="kubectl" name="kubectl">
          <StorageKubectlActions :commands="kubectlCommands" />
        </el-tab-pane>
      </el-tabs>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { dump } from 'js-yaml'
import {
  getPersistentVolumeYAML,
  getStoragePVDetail,
  type StoragePVListItem
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings,
  storageLifecycleSuggestion,
  storagePhaseTagType,
  storageRelationText
} from './storageDisplay'
import StorageEvidenceView from './StorageEvidenceView.vue'
import StorageFindingTags from './StorageFindingTags.vue'
import StorageKubectlActions from './StorageKubectlActions.vue'

const props = defineProps<{
  modelValue: boolean
  clusterId?: number
  pv?: StoragePVListItem | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const loading = ref(false)
const yamlLoading = ref(false)
const detail = ref<StoragePVListItem | null>(null)
const yamlContent = ref('')
const activeTab = ref('overview')
const drawerSize = computed(() => window.innerWidth < 1024 ? '100vw' : '760px')
const title = computed(() => detail.value ? detail.value.name : 'PV 详情')
const findings = computed(() => detail.value ? normalizeStorageFindings(detail.value.findings, detail.value.riskReasons) : [])
const claimText = computed(() => detail.value?.claimRef ? `${detail.value.claimRef.namespace || '-'}/${detail.value.claimRef.name || '-'}` : '-')
const kubectlCommands = computed(() => detail.value ? [
  `kubectl describe pv ${detail.value.name}`,
  `kubectl get pv ${detail.value.name} -o yaml`
] : [])

const loadDetail = async () => {
  if (!props.clusterId || !props.pv) return
  loading.value = true
  yamlContent.value = ''
  activeTab.value = 'overview'
  try {
    detail.value = await getStoragePVDetail(props.clusterId, props.pv.name)
    loadYAML()
  } catch (error: any) {
    ElMessage.error(error?.message || '加载 PV 详情失败')
  } finally {
    loading.value = false
  }
}

const loadYAML = async () => {
  if (!props.clusterId || !props.pv) return
  yamlLoading.value = true
  try {
    yamlContent.value = dump(await getPersistentVolumeYAML(props.clusterId, props.pv.name), { indent: 2, lineWidth: -1 })
  } catch {
    yamlContent.value = ''
  } finally {
    yamlLoading.value = false
  }
}

watch(() => props.modelValue, (visible) => {
  if (visible) loadDetail()
})
</script>

<style scoped>
.detail-identity {
  align-items: center;
  display: flex;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.detail-eyebrow {
  color: #909399;
  font-size: 12px;
}

.detail-identity h3 {
  font-size: 18px;
  margin: 2px 0 0;
}

.detail-summary-grid {
  display: grid;
  gap: 10px;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  margin-bottom: 12px;
}

.detail-summary-grid > div {
  background: #f8fafc;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  padding: 10px;
}

.detail-summary-grid span,
.field-list {
  color: #909399;
  font-size: 12px;
}

.detail-summary-grid strong {
  color: #303133;
  display: block;
  font-size: 13px;
  margin-top: 4px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.field-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}

.finding-item {
  border: 1px solid #ebeef5;
  border-radius: 8px;
  margin-top: 10px;
  padding: 10px;
}

.finding-item p {
  color: #606266;
  margin: 6px 0;
}

.yaml-view {
  background: #0f172a;
  border-radius: 6px;
  color: #e5e7eb;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  line-height: 1.55;
  margin: 0;
  max-height: 620px;
  overflow: auto;
  padding: 12px;
}

@media (max-width: 1023px) {
  .detail-summary-grid {
    grid-template-columns: 1fr;
  }
}
</style>
