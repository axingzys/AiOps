<template>
  <div class="overview-fields">
    <section v-for="group in groups" :key="group.label" class="overview-group">
      <h4>{{ group.label }}</h4>
      <dl class="storage-facts">
        <div v-for="key in group.keys" :key="key">
          <dt>{{ labels[key] || key }}</dt>
          <dd>{{ displayValue(key, overview[key]) }}</dd>
        </div>
      </dl>
    </section>
    <details v-if="advancedKeys.length" class="storage-evidence">
      <summary>高级属性与控制器信息（{{ advancedKeys.length }}）</summary>
      <div class="storage-evidence-content">
        <section v-for="key in advancedKeys" :key="key">
          <strong>{{ labels[key] || key }}</strong>
          <pre v-if="typeof overview[key] === 'object' && overview[key] !== null" class="storage-code">{{
            displayValue(key, overview[key])
          }}</pre>
          <p v-else>{{ displayValue(key, overview[key]) }}</p>
        </section>
      </div>
    </details>
    <el-empty v-if="!Object.keys(overview).length" description="当前来源未提供概览属性" :image-size="60" />
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { formatStorageWorkbenchBytes, formatStorageWorkbenchTime } from './storageWorkbenchModel'
const props = defineProps<{ overview: Record<string, unknown> }>()
const labels: Record<string, string> = {
  phase: '状态',
  requestedBytes: '申请容量',
  capacityBytes: '容量',
  accessModes: '访问模式',
  volumeMode: '卷模式',
  storageClass: '存储类',
  createdAt: '创建时间',
  conditions: '控制器条件',
  storageClassDetails: '存储类配置',
  bindingState: '绑定状态',
  reclaimPolicy: '回收策略',
  nodeAffinity: '节点亲和性',
  backend: '存储后端',
  readyToUse: '快照就绪',
  sourcePVC: '历史源 PVC 名称（身份未核实）',
  snapshotClass: '快照类',
  contentName: '绑定 Content',
  snapshotCreationTime: '快照时间',
  restoreSizeBytes: '最小恢复大小',
  driver: '驱动',
  deletionPolicy: '删除策略',
  sourceVolumeMode: '来源卷模式',
  error: '控制器错误',
  scopeNote: '容量范围说明',
  provisioner: '供应器',
  volumeBindingMode: '绑定模式',
  allowVolumeExpansion: '允许扩容',
  parameters: '参数',
  name: '名称',
  isDefault: '默认存储类',
  mountOptions: '挂载选项',
  allowedTopologies: '拓扑约束',
  attached: '已附加',
  attachRequired: '需要附加',
  podInfoOnMount: '传递 Pod 信息',
  fsGroupPolicy: '文件系统用户组策略',
  volumeLifecycleModes: '卷生命周期',
  requiresRepublish: '要求重新发布',
  seLinuxMount: '支持 SELinux 挂载',
  storageCapacity: '发布供卷容量',
  drivers: '已注册驱动',
  namespace: '命名空间',
  nodeTopology: '节点拓扑',
  maximumVolumeSizeBytes: '最大卷大小',
  attacher: '附加驱动',
  pvName: '关联 PV',
  nodeName: '目标节点',
  attachError: '附加错误',
  detachError: '分离错误',
  deleting: '正在删除',
  finalizers: '删除保护项'
}
const definitions = [
  {
    label: '状态与容量',
    keys: [
      'phase',
      'bindingState',
      'readyToUse',
      'attached',
      'deleting',
      'requestedBytes',
      'capacityBytes',
      'restoreSizeBytes',
      'maximumVolumeSizeBytes',
      'scopeNote',
      'error'
    ]
  },
  {
    label: '存储配置',
    keys: [
      'name',
      'namespace',
      'storageClass',
      'isDefault',
      'provisioner',
      'driver',
      'attacher',
      'accessModes',
      'volumeMode',
      'sourceVolumeMode',
      'allowVolumeExpansion',
      'volumeBindingMode',
      'attachRequired',
      'podInfoOnMount',
      'fsGroupPolicy',
      'volumeLifecycleModes',
      'storageCapacity'
    ]
  },
  {
    label: '关联与生命周期',
    keys: [
      'sourcePVC',
      'snapshotClass',
      'contentName',
      'pvName',
      'nodeName',
      'reclaimPolicy',
      'deletionPolicy',
      'createdAt',
      'snapshotCreationTime'
    ]
  }
]
const groups = computed(() =>
  definitions
    .map((group) => ({ ...group, keys: group.keys.filter((key) => key in props.overview) }))
    .filter((group) => group.keys.length)
)
const advancedKeys = computed(() =>
  Object.keys(props.overview).filter((key) => !definitions.some((group) => group.keys.includes(key)))
)
function displayValue(key: string, value: unknown) {
  if (value === null || value === undefined || value === '') return '-'
  if (key.endsWith('Bytes')) return formatStorageWorkbenchBytes(value as string | number)
  if (key === 'createdAt' || key === 'snapshotCreationTime') return formatStorageWorkbenchTime(String(value))
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (Array.isArray(value) && value.every((item) => typeof item === 'string')) return value.join('、') || '-'
  return typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value)
}
</script>
<style scoped>
.overview-fields {
  display: grid;
  gap: 20px;
}
.overview-group {
  border: 1px solid var(--storage-border);
  border-radius: var(--storage-radius);
  padding: 18px;
}
.overview-group h4 {
  margin: 0 0 16px;
  font-size: 14px;
}
.overview-group dd {
  white-space: pre-wrap;
}
@media (max-width: 640px) {
  .overview-group {
    padding: 14px;
  }
  .storage-facts {
    grid-template-columns: 1fr;
    gap: 12px;
  }
}
</style>
