<template>
  <section class="object-details" :aria-busy="loading" aria-label="对象详情">
    <div class="object-heading">
      <h3>{{ object.name }}<span v-if="object.group === 'functions'" class="signature">({{ object.signature }})</span></h3>
      <el-tag size="small" type="info">{{ objectKindLabel(object.kind) }}</el-tag>
      <div class="object-actions">
        <el-button v-if="canQuery && relational" link type="primary" :disabled="loading" @click="emit('query')"><el-icon><VideoPlay /></el-icon>查询</el-button>
        <el-button v-if="mode === 'snapshot' && dbType !== 'redis'" link :disabled="!canExport || loading" :loading="exporting" @click="emit('export')"><el-icon><Download /></el-icon>导出字典</el-button>
      </div>
    </div>
    <div class="object-summary">
      <template v-if="mode === 'snapshot'">
        <span>{{ dbType === 'redis' ? '长度' : '行数估算' }} {{ object.raw.rowCount == null ? '—' : Number(object.raw.rowCount).toLocaleString() }}</span>
        <span>{{ dbType === 'redis' ? '内存' : '数据' }} {{ formatStructureBytes(object.raw.dataSizeBytes) }}</span>
        <span v-if="dbType !== 'redis'">索引 {{ formatStructureBytes(object.raw.indexSizeBytes) }}</span>
        <span v-else>TTL {{ object.raw.ttlText || '—' }}</span>
      </template>
      <span v-else-if="object.owner">所有者 {{ object.owner }}</span>
      <el-tooltip :content="syncTime || '当前库尚无成功同步记录'" :disabled="mode === 'live'">
        <span class="source-caption">{{ mode === 'live' ? '实时目录' : '结构快照 · ' + formatStructureTime(syncTime) }}</span>
      </el-tooltip>
    </div>
    <p v-if="object.description" class="object-comment">{{ object.description }}</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="emit('retry')">重新加载</el-button>
    </el-alert>
    <el-tabs class="object-detail-tabs" :model-value="panel" @tab-change="emit('panel', String($event) as DetailPanel)">
      <el-tab-pane v-if="panels.includes('columns')" :label="dbType === 'redis' ? '属性' : '字段' + (loading ? '' : '（' + columns.length + '）')" name="columns">
        <el-table :scrollbar-tabindex="0" :data="columns" v-loading="loading" class="structure-data-table" height="100%" row-key="name">
          <el-table-column :label="dbType === 'redis' ? '属性' : '字段'" min-width="165">
            <template #default="{ row }"><span class="identifier">{{ row.name }}</span><el-tag v-if="row.key" size="small" class="column-key">{{ row.key }}</el-tag><el-tag v-if="row.sensitive" size="small" type="danger">敏感</el-tag></template>
          </el-table-column>
          <template v-if="dbType !== 'redis'">
            <el-table-column prop="type" label="类型" min-width="150" show-overflow-tooltip />
            <el-table-column prop="nullable" label="可空" width="70" />
          </template>
          <el-table-column :label="dbType === 'redis' ? '值' : '默认值'" min-width="150" show-overflow-tooltip><template #default="{ row }">{{ row.defaultValue || '—' }}</template></el-table-column>
          <el-table-column label="注释" min-width="150" show-overflow-tooltip><template #default="{ row }">{{ row.comment || '—' }}</template></el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane v-if="panels.includes('indexes')" label="索引" name="indexes">
        <el-table :scrollbar-tabindex="0" :data="indexes" v-loading="loading" class="structure-data-table" height="100%" row-key="name">
          <el-table-column prop="name" label="索引名" min-width="200" show-overflow-tooltip />
          <el-table-column v-if="mode === 'snapshot'" prop="columns" label="字段" min-width="160" show-overflow-tooltip />
          <el-table-column prop="type" label="类型" width="95" />
          <el-table-column prop="unique" label="唯一" width="65" />
          <el-table-column v-if="mode === 'live'" prop="definition" label="定义" min-width="320" show-overflow-tooltip />
          <el-table-column v-else prop="comment" label="注释" min-width="160" show-overflow-tooltip />
        </el-table>
      </el-tab-pane>
      <el-tab-pane v-if="panels.includes('definition')" :label="mode === 'live' && object.group !== 'tables' ? '定义' : 'DDL'" name="definition">
        <div v-loading="loading || definitionLoading" class="definition-pane">
          <el-alert v-if="mode === 'snapshot'" title="依据结构快照生成，仅供参考；执行变更前请核对数据库实际结构。" type="info" :closable="false" show-icon />
          <template v-if="definition"><el-button class="copy-definition" size="small" @click="copyDefinition">复制</el-button><pre><code>{{ definition }}</code></pre></template>
          <el-empty v-else-if="!loading && !definitionLoading && !error" :description="mode === 'live' ? '此对象的实时目录未提供定义' : '当前快照未提供 DDL'" :image-size="64">
            <el-button v-if="mode === 'live' && object.group === 'tables'" @click="emit('snapshot')">查看结构快照</el-button>
          </el-empty>
        </div>
      </el-tab-pane>
      <el-tab-pane v-if="panels.includes('properties')" label="属性" name="properties">
        <el-table :scrollbar-tabindex="0" :data="properties" v-loading="loading" class="structure-data-table" height="100%"><el-table-column prop="name" label="属性" width="180" /><el-table-column prop="value" label="值" min-width="200" /></el-table>
      </el-tab-pane>
      <el-tab-pane v-if="panels.includes('relations')" label="表关系" name="relations" lazy>
        <div class="relations-content"><slot name="relations" /></div>
      </el-tab-pane>
    </el-tabs>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { Download, VideoPlay } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { objectKindLabel, formatStructureBytes, formatStructureTime, type DetailPanel, type StructureColumn, type StructureIndex, type StructureObject } from './structureBrowserModel'
const props = defineProps<{
  object: StructureObject; mode: string; dbType: string; panel: DetailPanel; panels: DetailPanel[]
  columns: StructureColumn[]; indexes: StructureIndex[]; properties: { name: string; value: string }[]
  definition: string; loading: boolean; definitionLoading: boolean; error: string; syncTime?: string
  canQuery: boolean; canExport: boolean; exporting?: boolean
}>()
const emit = defineEmits<{ panel: [panel: DetailPanel]; query: []; export: []; retry: []; snapshot: [] }>()
const relational = computed(() => ['tables', 'views'].includes(props.object.group) && props.dbType !== 'redis')
async function copyDefinition() {
  try { await navigator.clipboard.writeText(props.definition); ElMessage.success('已复制') }
  catch { ElMessage.warning('复制失败，请选中定义内容后手动复制') }
}
</script>
<style scoped>
.object-details { min-height: 0; min-width: 0; flex: 1; display: flex; flex-direction: column; }
.object-heading { display: flex; align-items: center; gap: 9px; flex-wrap: wrap; margin: 4px 0 7px; }
.object-heading h3 { font-size: 18px; line-height: 1.5; margin: 0; overflow-wrap: anywhere; min-width: 0; font-weight: 600; }
.signature { font-size: 13px; font-weight: 400; }
.object-actions { margin-left: auto; display: flex; align-items: center; gap: 10px; }
.object-actions .el-icon { margin-right: 4px; }
.object-summary { display: flex; flex-wrap: wrap; gap: 6px 18px; color: var(--el-text-color-regular); font-size: 12px; padding-bottom: 12px; }
.source-caption { color: var(--el-color-primary); }
.object-comment { margin: 0 0 10px; color: var(--el-text-color-regular); font-size: 13px; overflow-wrap: anywhere; }
.object-detail-tabs { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.object-detail-tabs :deep(.el-tabs__header) { margin-bottom: 10px; }
.object-detail-tabs :deep(.el-tabs__content) { min-height: 0; flex: 1; }
.object-detail-tabs :deep(.el-tab-pane) { height: 100%; min-height: 0; }
.identifier { font-family: ui-monospace, SFMono-Regular, Consolas, monospace; }
.column-key { margin-left: 8px; }
.definition-pane, .relations-content { height: 100%; overflow: auto; min-width: 0; }
.definition-pane pre { padding: 14px; margin: 8px 0 0; white-space: pre-wrap; overflow-wrap: anywhere; background: var(--el-fill-color-light); line-height: 1.7; font: 13px/1.7 ui-monospace, SFMono-Regular, Consolas, monospace; }
.copy-definition { margin-top: 10px; }
@media (max-width: 700px) { .object-heading h3 { font-size: 16px; } .object-actions { margin-left: 0; } }
</style>
