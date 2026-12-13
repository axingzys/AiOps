<template>
  <div class="filter-panel search-bar">
    <div class="filter-row">
      <el-input
        v-model="keyword"
        class="keyword-input"
        placeholder="搜索 PVC、PV、StorageClass"
        clearable
        @keyup.enter="emitSearch"
        @clear="emitSearch"
      >
        <template #prefix>
          <el-icon><Search /></el-icon>
        </template>
      </el-input>

      <el-select v-model="namespace" placeholder="Namespace" clearable filterable @change="emitSearch">
        <el-option label="全部 Namespace" value="*" />
        <el-option v-for="item in namespaceOptions" :key="item" :label="item" :value="item" />
      </el-select>

      <el-select v-model="storageClass" placeholder="StorageClass" clearable filterable @change="emitSearch">
        <el-option v-for="item in storageClassOptions" :key="item" :label="item || '未指定'" :value="item" />
      </el-select>

      <el-select v-model="phase" placeholder="状态" clearable @change="emitSearch">
        <el-option label="Bound" value="Bound" />
        <el-option label="Pending" value="Pending" />
        <el-option label="Lost" value="Lost" />
      </el-select>

      <el-select v-model="usageStatus" placeholder="用量采集" clearable @change="emitSearch">
        <el-option label="未采集" value="not_collected" />
        <el-option label="部分采集" value="partial" />
        <el-option label="已采集" value="collected" />
        <el-option label="采集异常" value="error" />
        <el-option label="不支持" value="not_supported" />
      </el-select>

      <el-select v-model="riskLevel" placeholder="风险范围" clearable @change="emitSearch">
        <el-option label="只看风险" value="problem" />
        <el-option label="只看提示" value="notice" />
      </el-select>

      <el-select v-model="riskSeverity" placeholder="诊断级别" clearable @change="emitSearch">
        <el-option label="Error" value="error" />
        <el-option label="Warning" value="warning" />
        <el-option label="Info" value="info" />
      </el-select>

      <el-select v-model="riskCode" placeholder="诊断项" clearable filterable @change="emitSearch">
        <el-option v-for="item in findingCodeOptions" :key="item" :label="storageFindingLabel(item)" :value="item" />
      </el-select>

      <el-button class="filter-refresh" :loading="loading" @click="emitSearch">
        <el-icon><Refresh /></el-icon>
        刷新资源
      </el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { Refresh, Search } from '@element-plus/icons-vue'
import { storageFindingLabel } from './storageDisplay'

defineProps<{
  namespaceOptions: string[]
  storageClassOptions: string[]
  findingCodeOptions: string[]
  loading?: boolean
}>()

const emit = defineEmits<{
  (e: 'search'): void
}>()

const keyword = defineModel<string | undefined>('keyword')
const namespace = defineModel<string | undefined>('namespace')
const storageClass = defineModel<string | undefined>('storageClass')
const phase = defineModel<string | undefined>('phase')
const usageStatus = defineModel<string | undefined>('usageStatus')
const riskLevel = defineModel<string | undefined>('riskLevel')
const riskSeverity = defineModel<string | undefined>('riskSeverity')
const riskCode = defineModel<string | undefined>('riskCode')

const emitSearch = () => {
  emit('search')
}
</script>

<style scoped>
.filter-panel {
  padding: 12px 16px;
  border: 0;
  border-radius: 8px;
  background: #fff;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.filter-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
}

.filter-row .el-select {
  width: 156px;
}

.keyword-input {
  width: 280px;
}

.filter-refresh {
  border-radius: 8px;
}

.search-bar :deep(.el-input__wrapper) {
  min-height: 36px;
  border-radius: 8px;
  border: 1px solid #dcdfe6;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.06);
  transition: all 0.2s ease;
}

.search-bar :deep(.el-input__wrapper:hover) {
  border-color: #111827;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.08);
}

.search-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #111827;
  box-shadow: 0 2px 12px rgba(17, 24, 39, 0.14);
}

@media (max-width: 768px) {
  .filter-row {
    flex-direction: column;
    align-items: stretch;
  }

  .filter-row .el-select,
  .keyword-input,
  .filter-refresh {
    width: 100%;
  }
}
</style>
