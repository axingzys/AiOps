<template>
  <div class="asset-group-scope-bar">
    <div class="asset-group-scope-main">
      <el-icon class="scope-folder-icon"><FolderOpened /></el-icon>
      <span class="asset-group-path">{{ label }}</span>
      <span class="asset-group-results">{{ total }} 台主机</span>
      <el-checkbox
        v-if="canSelectDirect"
        :model-value="onlyGroup"
        @change="emit('update:onlyGroup', $event === true)"
      >仅本组</el-checkbox>
    </div>

    <div v-if="showGroupActions" class="asset-group-scope-actions">
      <el-button
        v-if="canAssignHosts"
        size="small"
        type="primary"
        plain
        @click="emit('assign-hosts')"
      >
        <el-icon style="margin-right: 4px;"><FolderAdd /></el-icon>
        移入主机
      </el-button>
      <el-button
        v-if="canManageGroup"
        size="small"
        text
        @click="emit('create-child')"
      >
        <el-icon style="margin-right: 3px;"><Plus /></el-icon>
        新建子分组
      </el-button>
      <el-button
        v-if="canManageGroup"
        size="small"
        text
        @click="emit('edit-group')"
      >
        <el-icon style="margin-right: 3px;"><Edit /></el-icon>
        编辑分组
      </el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Edit, FolderAdd, FolderOpened, Plus } from '@element-plus/icons-vue'

const props = withDefaults(
  defineProps<{
    label: string
    total: number
    canSelectDirect: boolean
    onlyGroup: boolean
    canManageGroup?: boolean
    canAssignHosts?: boolean
  }>(),
  {
    canManageGroup: false,
    canAssignHosts: false
  }
)

const emit = defineEmits<{
  'update:onlyGroup': [value: boolean]
  'assign-hosts': []
  'create-child': []
  'edit-group': []
}>()

const showGroupActions = computed(() => props.canManageGroup || props.canAssignHosts)
</script>

<style scoped>
.asset-group-scope-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  min-height: 40px;
  padding: 4px 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  background: var(--el-fill-color-extra-light, #fafbfc);
  color: var(--el-text-color-regular);
  font-size: 13px;
}

.asset-group-scope-main {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.scope-folder-icon {
  color: #b78628;
}

.asset-group-path {
  font-weight: 600;
  color: var(--el-text-color-primary);
  overflow-wrap: anywhere;
}

.asset-group-results {
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
}

.asset-group-scope-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
