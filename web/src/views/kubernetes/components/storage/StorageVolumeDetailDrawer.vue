<template>
  <el-drawer
    :model-value="modelValue"
    :size="drawerSize"
    :title="title"
    class="storage-detail-drawer"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <el-skeleton v-if="loading" :rows="8" animated />
    <el-empty v-else-if="!detail" description="暂无 PVC 详情" />
    <template v-else>
      <section class="detail-identity">
        <div>
          <span class="detail-eyebrow">PersistentVolumeClaim</span>
          <h3>{{ detail.pvc.namespace }}/{{ detail.pvc.name }}</h3>
        </div>
        <el-tag :type="storagePhaseTagType(detail.pvc.phase)" effect="dark">{{ detail.pvc.phase }}</el-tag>
      </section>

      <div class="detail-summary-grid">
        <div>
          <span>StorageClass</span>
          <strong>{{ detail.storageClass?.name || detail.pvc.storageClass?.name || detail.pvc.storageClassName || '-' }}</strong>
        </div>
        <div>
          <span>PV</span>
          <strong>{{ detail.pvc.pvName || detail.pv?.name || '-' }}</strong>
        </div>
        <div>
          <span>申请容量</span>
          <strong>{{ formatStorageBytes(detail.pvc.requestedBytes) }}</strong>
        </div>
        <div>
          <span>Pod</span>
          <strong>{{ podUseCount }}</strong>
        </div>
      </div>

      <el-tabs v-model="activeTab">
        <el-tab-pane label="概览" name="overview">
          <el-descriptions :column="1" border>
            <el-descriptions-item label="来源">{{ sourceText }}</el-descriptions-item>
            <el-descriptions-item label="绑定方式">{{ bindingText }}</el-descriptions-item>
            <el-descriptions-item label="VolumeMode">{{ detail.pvc.volumeMode || 'Filesystem' }}</el-descriptions-item>
            <el-descriptions-item label="VolumeAttributesClass">{{ detail.pvc.volumeAttributesClassName || '-' }}</el-descriptions-item>
            <el-descriptions-item label="AccessModes">{{ detail.pvc.accessModes.join(', ') || '-' }}</el-descriptions-item>
            <el-descriptions-item label="PV Capacity">{{ formatStorageBytes(detail.pv?.capacityBytes || detail.pvc.capacityBytes) }}</el-descriptions-item>
            <el-descriptions-item label="用量">
              <StorageUsageCell :row="usageRow" />
            </el-descriptions-item>
          </el-descriptions>
        </el-tab-pane>

        <el-tab-pane label="趋势" name="history">
          <StorageUsageHistoryPanel
            :cluster-id="clusterId"
            :namespace="detail.pvc.namespace"
            :pvc-name="detail.pvc.name"
            :active="activeTab === 'history'"
          />
        </el-tab-pane>

        <el-tab-pane label="关系" name="relation">
          <div class="relation-path">
            <div class="relation-node">
              <span>StorageClass</span>
              <strong>{{ detail.storageClass?.name || detail.pvc.storageClassName || '-' }}</strong>
            </div>
            <span>→</span>
            <div class="relation-node">
              <span>PVC</span>
              <strong>{{ detail.pvc.namespace }}/{{ detail.pvc.name }}</strong>
            </div>
            <span>→</span>
            <div class="relation-node">
              <span>PV</span>
              <strong>{{ detail.pvc.pvName || detail.pv?.name || '-' }}</strong>
            </div>
          </div>
          <el-alert
            v-if="detail.pvc.relationStatus && detail.pvc.relationStatus !== 'bound'"
            type="warning"
            :closable="false"
            show-icon
            :title="storageRelationText(detail.pvc.relationStatus)"
          />
        </el-tab-pane>

        <el-tab-pane label="Pod" name="pods">
          <el-alert
            v-if="detail.permissions?.pods === 'denied'"
            type="warning"
            :closable="false"
            title="当前用户无 Pod 读取权限。"
          />
          <el-table v-else :data="podRows" size="small" empty-text="当前没有 Pod 使用该 PVC">
            <el-table-column label="Pod" min-width="180">
              <template #default="{ row }">{{ row.podNamespace }}/{{ row.podName }}</template>
            </el-table-column>
            <el-table-column label="Workload" min-width="150">
              <template #default="{ row }">{{ workloadText(row) }}</template>
            </el-table-column>
            <el-table-column prop="containerName" label="Container" min-width="130" />
            <el-table-column label="Mount" min-width="180">
              <template #default="{ row }">{{ row.mountPath || row.devicePath || '-' }}</template>
            </el-table-column>
            <el-table-column prop="nodeName" label="Node" min-width="130" />
            <el-table-column label="状态" width="120">
              <template #default="{ row }">
                <el-tag size="small" :type="row.terminating ? 'warning' : 'info'">{{ row.terminating ? '终止中' : row.phase || '-' }}</el-tag>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <el-tab-pane label="Events" name="events">
          <el-alert v-if="detail.permissions?.events === 'denied'" type="warning" :closable="false" title="当前用户无 Events 读取权限。" />
          <el-table v-else :data="detail.events" size="small" empty-text="暂无事件">
            <el-table-column prop="type" label="类型" width="90" />
            <el-table-column prop="reason" label="原因" width="140" />
            <el-table-column prop="message" label="消息" min-width="240" show-overflow-tooltip />
            <el-table-column prop="lastTimestamp" label="时间" min-width="160" />
          </el-table>
        </el-tab-pane>

        <el-tab-pane label="诊断" name="findings">
          <div v-for="group in findingGroups" :key="group.key" class="finding-group">
            <h4>{{ group.title }}</h4>
            <div v-for="finding in group.items" :key="finding.code || finding.type" class="finding-item">
              <StorageFindingTags :findings="[finding]" />
              <strong>{{ finding.message }}</strong>
              <p v-if="finding.suggestion">{{ finding.suggestion }}</p>
              <StorageKubectlActions :commands="kubectlCommands" />
              <StorageEvidenceView :value="finding.evidence" />
            </div>
          </div>
          <el-empty v-if="!detailFindings.length" description="暂无诊断项" />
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
import {
  getStorageVolumeDetail,
  type StorageFinding,
  type StoragePodVolumeUse,
  type StorageVolumeCardItem,
  type StorageVolumeDetail
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  normalizeStorageFindings,
  storagePhaseTagType,
  storageRelationText
} from './storageDisplay'
import StorageEvidenceView from './StorageEvidenceView.vue'
import StorageFindingTags from './StorageFindingTags.vue'
import StorageKubectlActions from './StorageKubectlActions.vue'
import StorageUsageCell from './StorageUsageCell.vue'
import StorageUsageHistoryPanel from './StorageUsageHistoryPanel.vue'

const props = defineProps<{
  modelValue: boolean
  clusterId?: number
  volume?: StorageVolumeCardItem | null
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const loading = ref(false)
const detail = ref<StorageVolumeDetail | null>(null)
const activeTab = ref('overview')
const drawerSize = computed(() => window.innerWidth < 1024 ? '100vw' : '820px')
const title = computed(() => detail.value ? `${detail.value.pvc.namespace}/${detail.value.pvc.name}` : 'PVC 详情')

const loadDetail = async () => {
  if (!props.clusterId || !props.volume) return
  loading.value = true
  detail.value = null
  activeTab.value = 'overview'
  try {
    detail.value = await getStorageVolumeDetail(props.clusterId, props.volume.namespace, props.volume.pvcName || props.volume.name || '')
  } catch (error: any) {
    ElMessage.error(error?.message || '加载 PVC 详情失败')
  } finally {
    loading.value = false
  }
}

const detailFindings = computed(() => detail.value ? normalizeStorageFindings(detail.value.findings, detail.value.riskReasons) : [])
const findingGroups = computed(() => {
  const groups: Array<{ key: string; title: string; items: StorageFinding[] }> = [
    { key: 'error', title: '异常', items: [] },
    { key: 'warning', title: '风险', items: [] },
    { key: 'info', title: '提示', items: [] }
  ]
  detailFindings.value.forEach((finding) => {
    const group = groups.find(item => item.key === finding.severity) || groups[2]
    group.items.push(finding)
  })
  return groups.filter(group => group.items.length)
})

const podRows = computed<StoragePodVolumeUse[]>(() => {
  if (!detail.value) return []
  if (detail.value.volumeUses?.length) return detail.value.volumeUses
  return (detail.value.pods || []).map(pod => ({
    podNamespace: pod.namespace,
    podName: pod.name,
    workloadName: pod.workload,
    volumeName: '',
    nodeName: pod.nodeName,
    phase: pod.phase,
    terminating: pod.terminating
  }))
})
const podUseCount = computed(() => podRows.value.length)
const usageRow = computed<any>(() => ({
  usage: {
    ...(detail.value?.usage || {}),
    status: detail.value?.usage.status || 'not_collected'
  },
  usageSource: detail.value?.usage.usageSource || 'none',
  usageUnavailableReason: detail.value?.usage.usageUnavailableReason,
  backendType: detail.value?.backend.type,
  backendSummary: detail.value?.backend.summary,
  usedBytes: detail.value?.usage.usedBytes,
  usagePercent: detail.value?.usage.usagePercent
}))
const sourceText = computed(() => {
  const source = detail.value?.source
  if (!source) return '-'
  if (source.dataSource) return `${source.dataSource.kind}/${source.dataSource.name}`
  if (source.dataSourceRef) return `${source.dataSourceRef.kind}/${source.dataSourceRef.name}`
  return source.volumeName || '-'
})
const bindingText = computed(() => {
  const mode = detail.value?.source?.bindingMode
  const map: Record<string, string> = {
    dynamic: '动态供应',
    'static-volume-name': '指定 volumeName',
    'static-selector': 'selector 绑定',
    unknown: '未知'
  }
  return map[mode || 'unknown'] || mode || '未知'
})
const kubectlCommands = computed(() => {
  if (!detail.value) return []
  const pvc = detail.value.pvc
  const commands = [
    `kubectl describe pvc -n ${pvc.namespace} ${pvc.name}`,
    `kubectl get pvc -n ${pvc.namespace} ${pvc.name} -o yaml`
  ]
  if (pvc.pvName) {
    commands.push(`kubectl describe pv ${pvc.pvName}`)
    commands.push(`kubectl get pv ${pvc.pvName} -o yaml`)
  }
  commands.push(`kubectl get events -n ${pvc.namespace} --field-selector involvedObject.kind=PersistentVolumeClaim,involvedObject.name=${pvc.name} --sort-by=.lastTimestamp`)
  return commands
})

const workloadText = (row: StoragePodVolumeUse) =>
  row.workloadKind && row.workloadName ? `${row.workloadKind}/${row.workloadName}` : row.workloadName || '-'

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

.detail-summary-grid span {
  color: #909399;
  display: block;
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

.relation-path {
  align-items: center;
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.relation-node {
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 10px;
}

.relation-node span {
  color: #909399;
  display: block;
  font-size: 12px;
}

.finding-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 14px;
}

.finding-group h4 {
  margin: 0;
}

.finding-item {
  border: 1px solid #ebeef5;
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
}

.finding-item p {
  color: #606266;
  margin: 0;
}

@media (max-width: 1023px) {
  .detail-identity {
    align-items: stretch;
    flex-direction: column;
  }

  .detail-summary-grid {
    grid-template-columns: 1fr;
  }
}
</style>
