<template>
  <section class="database-inventory" aria-label="PostgreSQL 数据库清单" v-loading="loading">
    <div class="inventory-toolbar">
      <el-input v-model="keyword" clearable :prefix-icon="Search" placeholder="搜索库名或所有者" aria-label="搜索库名或所有者" class="inventory-search" />
      <div v-if="inventory" class="inventory-summary">
        <span>{{ databases.length }} 个数据库</span>
        <span v-if="sized.length">已统计 {{ sized.length }} 库 · {{ bytesText(sized.reduce((total, row) => total + (row.sizeBytes ?? 0), 0)) }}</span>
        <span>读取于 {{ observedAt }}</span>
      </div>
      <el-button :icon="Refresh" :loading="loading" @click="load">刷新清单</el-button>
    </div>
    <el-alert v-if="failed" type="error" title="数据库清单读取失败" :closable="false" show-icon />
    <el-table v-else :data="filtered" row-key="databaseName" :empty-text="keyword.trim() ? '没有匹配的数据库' : '暂无可查看的数据库'">
      <el-table-column prop="databaseName" label="数据库" min-width="210" sortable show-overflow-tooltip>
        <template #default="{ row }">
          <div class="inventory-name">
            <strong>{{ row.databaseName }}</strong>
            <el-tag v-if="row.isInitial" type="info" size="small" effect="plain">默认库</el-tag>
            <el-tag v-if="row.isTemplate" type="info" size="small" effect="plain">模板</el-tag>
            <el-tag v-else-if="row.databaseName === 'postgres'" type="info" size="small" effect="plain">维护库</el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="owner" label="所有者" min-width="130" sortable show-overflow-tooltip />
      <el-table-column label="连接权限" min-width="135">
        <template #default="{ row }">
          <span v-if="!row.allowsConnections" class="inventory-muted">数据库禁用连接</span>
          <span v-else-if="!row.hasConnectPrivilege" class="inventory-muted">凭据无 CONNECT 权限</span>
          <span v-else>允许连接</span>
        </template>
      </el-table-column>
      <el-table-column prop="sizeBytes" label="全库大小" min-width="122" align="right" sortable :sort-method="sortBySize">
        <template #default="{ row }">{{ bytesText(row.sizeBytes) }}</template>
      </el-table-column>
      <el-table-column prop="connections" label="后端连接" min-width="122" align="right" sortable :sort-method="sortByConnections">
        <template #default="{ row }">{{ row.connections == null ? '—' : numberFormatter.format(row.connections) }}</template>
      </el-table-column>
    </el-table>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Refresh, Search } from '@element-plus/icons-vue'
import { getPostgreSQLDatabaseInventory, type PostgreSQLInventoryResult, type PostgreSQLInventoryRow } from '@/api/database'

const props = defineProps<{ instanceId: number }>()
const inventory = ref<PostgreSQLInventoryResult>()
const keyword = ref('')
const loading = ref(false)
const failed = ref(false)
let requestVersion = 0

const numberFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })
const clockFormatter = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' })
const databases = computed(() => inventory.value?.databases ?? [])
const sized = computed(() => databases.value.filter(row => row.sizeBytes != null))
const observedAt = computed(() => inventory.value ? clockFormatter.format(new Date(inventory.value.observedAt)) : '')
const filtered = computed(() => {
  const search = keyword.value.trim().toLowerCase()
  return databases.value.filter(row => row.databaseName.toLowerCase().includes(search) || row.owner.toLowerCase().includes(search))
})

const sortBySize = (a: PostgreSQLInventoryRow, b: PostgreSQLInventoryRow) => (a.sizeBytes ?? -1) - (b.sizeBytes ?? -1)
const sortByConnections = (a: PostgreSQLInventoryRow, b: PostgreSQLInventoryRow) => (a.connections ?? -1) - (b.connections ?? -1)

function bytesText(bytes?: number) {
  if (bytes == null) return '—'
  if (bytes >= 1024 ** 3) return `${numberFormatter.format(bytes / 1024 ** 3)} GiB`
  if (bytes >= 1024 ** 2) return `${numberFormatter.format(bytes / 1024 ** 2)} MiB`
  if (bytes >= 1024) return `${numberFormatter.format(bytes / 1024)} KiB`
  return `${numberFormatter.format(bytes)} B`
}

async function load() {
  const version = ++requestVersion
  loading.value = true
  failed.value = false
  try {
    const result = await getPostgreSQLDatabaseInventory(props.instanceId)
    if (requestVersion === version) inventory.value = result
  } catch {
    if (requestVersion === version) failed.value = true
  } finally {
    if (requestVersion === version) loading.value = false
  }
}

watch(() => props.instanceId, () => {
  inventory.value = undefined
  keyword.value = ''
  void load()
}, { immediate: true })
onBeforeUnmount(() => { requestVersion++ })
</script>

<style scoped>
.database-inventory { min-height: 180px; }
.inventory-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; margin-bottom: 12px; }
.inventory-search { width: min(260px, 100%); }
.inventory-summary { flex: 1; display: flex; flex-wrap: wrap; column-gap: 14px; row-gap: 4px; font-size: 12px; color: var(--el-text-color-secondary); }
.inventory-name { display: flex; align-items: center; gap: 8px; }
.inventory-muted { color: var(--el-text-color-secondary); }
</style>
