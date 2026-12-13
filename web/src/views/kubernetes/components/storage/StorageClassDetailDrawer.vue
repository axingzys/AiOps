<template>
  <el-drawer
    :model-value="modelValue"
    :size="drawerSize"
    :title="title"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <el-empty v-if="!storageClass" description="暂无 StorageClass 详情" />
    <template v-else>
      <section class="detail-identity">
        <div>
          <span class="detail-eyebrow">StorageClass</span>
          <h3>{{ storageClass.displayName || storageClass.storageClassName || '未指定 StorageClass' }}</h3>
        </div>
        <el-tag v-if="storageClass.defaultClass || storageClass.isDefault" type="success">默认</el-tag>
      </section>

      <div class="detail-summary-grid">
        <div><span>Provisioner</span><strong>{{ storageClass.provisioner || '-' }}</strong></div>
        <div><span>Binding</span><strong>{{ storageClass.volumeBindingMode || '-' }}</strong></div>
        <div><span>Reclaim</span><strong>{{ storageClass.reclaimPolicy || '-' }}</strong></div>
        <div><span>Expansion</span><strong>{{ storageClass.allowExpansion ? '已启用' : '未启用' }}</strong></div>
      </div>

      <el-tabs v-model="activeTab">
        <el-tab-pane label="概览" name="overview">
          <el-descriptions :column="1" border>
            <el-descriptions-item label="PVC / PV">{{ storageClass.pvcCount || 0 }} / {{ storageClass.pvCount || 0 }}</el-descriptions-item>
            <el-descriptions-item label="申请容量">{{ formatStorageBytes(storageClass.requestedBytes) }}</el-descriptions-item>
            <el-descriptions-item label="风险">
              <StorageFindingTags :findings="findings" empty-text="无诊断项" success-when-empty />
            </el-descriptions-item>
            <el-descriptions-item v-if="storageClass.redaction?.redactedKeys" label="脱敏">
              已隐藏 {{ storageClass.redaction.redactedKeys }} 个敏感参数
            </el-descriptions-item>
          </el-descriptions>
        </el-tab-pane>

        <el-tab-pane label="参数" name="params">
          <div v-if="parameterEntries.length" class="tag-list">
            <el-tag v-for="item in parameterEntries" :key="item.key" type="info">{{ item.key }}={{ item.value }}</el-tag>
          </div>
          <el-empty v-else description="无可展示参数或已按策略脱敏" />
        </el-tab-pane>

        <el-tab-pane label="拓扑" name="topology">
          <div class="tag-list">
            <el-tag v-for="item in storageClass.mountOptions || []" :key="`mount-${item}`" type="info">mount {{ item }}</el-tag>
            <el-tag v-for="item in storageClass.allowedTopologies || []" :key="`topology-${item}`" type="info">{{ item }}</el-tag>
          </div>
          <el-empty v-if="!storageClass.mountOptions?.length && !storageClass.allowedTopologies?.length" description="未配置 mountOptions / allowedTopologies" />
        </el-tab-pane>

        <el-tab-pane label="关联资源" name="related">
          <div class="related-actions">
            <el-button @click="emit('showPVCs', storageClass.storageClassName)">查看 PVC</el-button>
            <el-button @click="emit('showPVs', storageClass.storageClassName)">查看 PV</el-button>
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
          <el-alert v-else type="info" :closable="false" title="未指定 StorageClass 没有 YAML。" />
        </el-tab-pane>

        <el-tab-pane label="模板" name="template">
          <el-alert type="info" :closable="false" show-icon title="模板默认只生成 YAML 和 dry-run，不直接修改集群。" />
          <el-button class="template-button" @click="emit('openTemplate')">打开模板生成</el-button>
        </el-tab-pane>
      </el-tabs>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { dump } from 'js-yaml'
import {
  getStorageClassYAML,
  type StorageClassGroup
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings
} from './storageDisplay'
import StorageEvidenceView from './StorageEvidenceView.vue'
import StorageFindingTags from './StorageFindingTags.vue'

const props = defineProps<{
  modelValue: boolean
  clusterId?: number
  storageClass?: StorageClassGroup | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'openTemplate'): void
  (e: 'showPVCs', storageClass?: string): void
  (e: 'showPVs', storageClass?: string): void
}>()

const activeTab = ref('overview')
const yamlLoading = ref(false)
const yamlContent = ref('')
const drawerSize = computed(() => window.innerWidth < 1024 ? '100vw' : '760px')
const title = computed(() => props.storageClass?.displayName || props.storageClass?.storageClassName || 'StorageClass 详情')
const findings = computed(() => normalizeStorageFindings(props.storageClass?.findings, props.storageClass?.riskReasons))
const parameterEntries = computed(() => Object.entries(props.storageClass?.parametersSummary || {}).map(([key, value]) => ({ key, value })))

const loadYAML = async () => {
  if (!props.clusterId || !props.storageClass?.storageClassName) {
    yamlContent.value = ''
    return
  }
  yamlLoading.value = true
  try {
    yamlContent.value = dump(await getStorageClassYAML(props.clusterId, props.storageClass.storageClassName), { indent: 2, lineWidth: -1 })
  } catch {
    yamlContent.value = ''
  } finally {
    yamlLoading.value = false
  }
}

watch(() => props.modelValue, (visible) => {
  if (visible) {
    activeTab.value = 'overview'
    loadYAML()
  }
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

.detail-summary-grid span {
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

.tag-list,
.related-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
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

.template-button {
  margin-top: 12px;
}

@media (max-width: 1023px) {
  .detail-summary-grid {
    grid-template-columns: 1fr;
  }
}
</style>
