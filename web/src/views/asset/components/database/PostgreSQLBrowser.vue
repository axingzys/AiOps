<template>
  <div class="pg-browser">
    <div class="pg-browser-toolbar">
      <el-select v-model="schemaName" placeholder="全部 Schema" filterable remote clearable :remote-method="searchSchemas" :loading="schemasLoading" @change="resetObjects">
        <el-option v-for="schema in schemas" :key="schema.oid" :label="schema.name" :value="schema.name" />
        <el-option v-if="schemasMore" label="输入名称搜索更多 Schema" value="__more" disabled />
      </el-select>
      <el-select v-model="kind" aria-label="对象类型" @change="resetObjects">
        <el-option v-for="option in kinds" :key="option.value" :label="option.label" :value="option.value" />
      </el-select>
      <el-input v-model="search" placeholder="搜索当前类型的对象名称" clearable @input="scheduleSearch" @keyup.enter="resetObjects" />
      <el-checkbox v-model="showSystem" @change="resetSchemas">显示系统 Schema</el-checkbox>
      <el-button :loading="loading" @click="resetObjects">刷新目录</el-button>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <el-table :data="objects" v-loading="loading" stripe height="420" @row-click="openDetail">
      <el-table-column prop="schemaName" label="Schema" min-width="140" />
      <el-table-column label="对象名称" min-width="220"><template #default="{ row }">{{ row.name }}<span v-if="row.kind === 'function' || row.kind === 'procedure'">({{ row.signature }})</span></template></el-table-column>
      <el-table-column prop="kind" label="类型" width="140" />
      <el-table-column prop="owner" label="所有者" min-width="120" />
      <el-table-column prop="description" label="注释" min-width="200" show-overflow-tooltip />
      <el-table-column label="操作" width="130"><template #default="{ row }"><el-button link type="primary" @click.stop="openDetail(row)">详情</el-button><el-button v-if="canQuery && ['table','view','materialized_view'].includes(row.kind)" link @click.stop="preview(row)">查询</el-button></template></el-table-column>
    </el-table>
    <div class="pg-browser-pagination">
      <span>数据库：{{ databaseName }} · 实时按需读取</span>
      <el-button :disabled="offset === 0 || loading" @click="page(-1)">上一页</el-button>
      <span>第 {{ offset / pageSize + 1 }} 页</span>
      <el-button :disabled="!hasMore || loading" @click="page(1)">下一页</el-button>
    </div>
    <el-drawer v-model="detailVisible" :title="detail ? `${detail.databaseName} / ${detail.object.schemaName} / ${detail.object.name}` : '对象详情'" size="65%">
      <div v-loading="detailLoading">
        <el-alert v-if="detailError" :title="detailError" type="error" :closable="false" />
        <template v-if="detail">
          <p>{{ detail.object.kind }} · {{ detail.object.owner }} <span v-if="detail.object.signature">· {{ detail.object.signature }}</span></p>
          <p v-if="detail.object.description">{{ detail.object.description }}</p>
          <template v-for="section in detailSections" :key="section.title">
            <p v-if="section.rows.length">{{ section.title }}</p>
            <el-table v-if="section.rows.length" :data="section.rows" size="small" max-height="350"><el-table-column v-for="column in Object.keys(section.rows[0])" :key="column" :prop="column" :label="column" min-width="140" show-overflow-tooltip /></el-table>
          </template>
          <pre v-if="detail.definition" class="pg-definition">{{ detail.definition }}</pre>
        </template>
      </div>
    </el-drawer>
  </div>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { browsePostgreSQL, getPostgreSQLObject, type PGObject, type PGObjectKind, type PGObjectDetail } from '@/api/databaseWorkbench'
const props = defineProps<{ instanceId: number; databaseName: string; canQuery: boolean }>()
const emit = defineEmits<{ query: [value: { databaseName: string; schemaName: string; sql: string }] }>()
const kinds: { label: string; value: PGObjectKind }[] = [{ label: '表', value: 'tables' }, { label: '视图', value: 'views' }, { label: '函数 / 存储过程', value: 'functions' }, { label: '序列', value: 'sequences' }, { label: '扩展', value: 'extensions' }]
const kind = ref<PGObjectKind>('tables'), schemaName = ref(''), search = ref(''), showSystem = ref(false)
const schemas = ref<PGObject[]>([]), objects = ref<PGObject[]>([]), schemasMore = ref(false), hasMore = ref(false)
const loading = ref(false), schemasLoading = ref(false), error = ref(''), offset = ref(0), pageSize = 100
const detail = ref<PGObjectDetail>(), detailVisible = ref(false), detailLoading = ref(false), detailError = ref('')
const detailSections = computed(() => [{ title: '字段', rows: detail.value?.columns || [] }, { title: '索引', rows: detail.value?.indexes || [] }, { title: '属性', rows: detail.value?.properties || [] }])
let generation = 0, schemaGeneration = 0, detailGeneration = 0, searchTimer: ReturnType<typeof setTimeout> | undefined
function params() { return { databaseName: props.databaseName, kind: kind.value, schemaName: schemaName.value, search: search.value, showSystem: showSystem.value, offset: offset.value, limit: pageSize } }
async function searchSchemas(text = '') {
  const version = ++schemaGeneration, id = props.instanceId, database = props.databaseName
  if (!database) return
  schemasLoading.value = true
  try { const result = await browsePostgreSQL(id, { databaseName: database, kind: 'schemas', search: text, showSystem: showSystem.value }); if (version === schemaGeneration) { schemas.value = result.items; schemasMore.value = result.hasMore } }
  catch (e: any) { if (version === schemaGeneration) error.value = e?.message || 'Schema 加载失败' }
  finally { if (version === schemaGeneration) schemasLoading.value = false }
}
async function loadObjects() {
  const version = ++generation
  if (!props.databaseName) { objects.value = []; loading.value = false; return }
  loading.value = true; error.value = ''
  try { const result = await browsePostgreSQL(props.instanceId, params()); if (version === generation) { objects.value = result.items; hasMore.value = result.hasMore } }
  catch (e: any) { if (version === generation) { objects.value = []; hasMore.value = false; error.value = e?.message || '对象加载失败' } }
  finally { if (version === generation) loading.value = false }
}
function resetObjects() { clearTimeout(searchTimer); offset.value = 0; objects.value = []; void loadObjects() }
function scheduleSearch() { generation++; objects.value = []; clearTimeout(searchTimer); searchTimer = setTimeout(resetObjects, 300) }
function resetSchemas() { schemaName.value = ''; schemas.value = []; detailGeneration++; detailVisible.value = false; void searchSchemas(); resetObjects() }
function page(direction: number) { offset.value += direction * pageSize; void loadObjects() }
async function openDetail(object: PGObject) {
  const version = ++detailGeneration; detail.value = undefined; detailVisible.value = true; detailLoading.value = true; detailError.value = ''
  try { const result = await getPostgreSQLObject(props.instanceId, { ...params(), schemaName: object.schemaName, oid: object.oid }); if (version === detailGeneration) detail.value = result }
  catch (e: any) { if (version === detailGeneration) detailError.value = e?.message || '对象详情加载失败' }
  finally { if (version === detailGeneration) detailLoading.value = false }
}
function preview(object: PGObject) { const quote = (value: string) => `"${value.replace(/"/g, '""')}"`; emit('query', { databaseName: props.databaseName, schemaName: object.schemaName, sql: `SELECT * FROM ${quote(object.schemaName)}.${quote(object.name)} LIMIT 100;` }) }
watch(() => [props.instanceId, props.databaseName], () => { generation++; schemaGeneration++; detailGeneration++; detail.value = undefined; detailVisible.value = false; search.value = ''; resetSchemas() }, { immediate: true })
onBeforeUnmount(() => { generation++; schemaGeneration++; detailGeneration++; clearTimeout(searchTimer) })
</script>
<style scoped>
.pg-browser { padding: 16px; }
.pg-browser-toolbar { display: flex; gap: 12px; flex-wrap: wrap; align-items: center; margin-bottom: 12px; }
.pg-browser-toolbar .el-select { width: 200px; }
.pg-browser-toolbar .el-input { width: 260px; }
.pg-browser-pagination { display: flex; align-items: center; gap: 12px; justify-content: flex-end; margin-top: 12px; font-size: 13px; }
.pg-browser-pagination > span:first-child { margin-right: auto; }
.pg-definition { white-space: pre-wrap; overflow-wrap: anywhere; background: var(--el-fill-color-light); padding: 16px; }
</style>
