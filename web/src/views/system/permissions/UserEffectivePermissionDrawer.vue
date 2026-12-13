<template>
  <el-drawer
    v-model="visible"
    title="生效权限及来源"
    :size="'min(100%, 960px)'"
    destroy-on-close
  >
    <div class="user-context">
      <strong>{{ snapshot?.username || username }}</strong>
      <el-tag v-if="snapshot" size="small" :type="snapshot.enabled ? 'success' : 'info'">
        {{ snapshot.enabled ? '启用' : '停用' }}
      </el-tag>
      <el-tag v-if="snapshot?.platformAdmin" size="small" effect="plain">平台管理员</el-tag>
    </div>

    <section v-loading="loading" class="permission-content">
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <el-button v-if="error" class="retry" @click="load">重新加载</el-button>
      <template v-if="snapshot && !loading">
        <el-alert
          v-if="!snapshot.enabled"
          title="账号已停用，当前无生效权限"
          type="info"
          show-icon
          :closable="false"
        />
        <el-tabs v-else v-model="activeTab">
          <el-tab-pane v-for="tab in tabs" :key="tab.key" :label="tab.title" :name="tab.key" lazy>
            <div class="table-tools">
              <el-input v-model="filter" clearable placeholder="搜索资源、动作或来源" aria-label="搜索权限">
                <template #prefix><el-icon><Search /></el-icon></template>
              </el-input>
              <span v-if="tab.key === 'databases' && snapshot.databaseMode" class="policy-mode">
                {{ databaseModes[snapshot.databaseMode] || snapshot.databaseMode }}
              </span>
            </div>
            <el-alert
              v-if="tab.key === 'kubernetes' && snapshot.kubernetesEnabled === false"
              title="Kubernetes 插件已停用"
              type="info"
              show-icon
              :closable="false"
            />
            <el-table v-else :data="pageRows" size="small" :empty-text="filter ? '未找到匹配的权限' : '暂无生效权限'">
              <el-table-column label="资源" min-width="160">
                <template #default="{ row }">
                  <strong class="resource-label">{{ row.resource }}</strong>
                  <div v-if="row.scope" class="record-scope">{{ row.scope }}</div>
                </template>
              </el-table-column>
              <el-table-column label="生效权限" min-width="195">
                <template #default="{ row }">
                  <div class="action-tags">
                    <el-tag v-for="action in row.actions" :key="action" size="small" effect="plain">{{ action }}</el-tag>
                  </div>
                </template>
              </el-table-column>
              <el-table-column label="授权来源" min-width="160">
                <template #default="{ row }">
                  <ul class="source-list">
                    <li v-for="source in row.sources" :key="source">{{ source }}</li>
                  </ul>
                </template>
              </el-table-column>
            </el-table>
            <el-pagination
              v-if="filteredRows.length > pageSize"
              v-model:current-page="page"
              :page-size="pageSize"
              :total="filteredRows.length"
              layout="total, prev, pager, next"
              class="permission-pagination"
              size="small"
            />
          </el-tab-pane>
        </el-tabs>
      </template>
    </section>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { getUserEffectivePermissions, type UserEffectivePermissions } from '@/api/user'

const visible = defineModel<boolean>({ required: true })
const props = defineProps<{ userId: number; username: string }>()
const tabs = [
  { key: 'menus', title: '菜单与动作' },
  { key: 'hosts', title: '主机' },
  { key: 'databases', title: '数据库' },
  { key: 'kubernetes', title: 'Kubernetes' },
] as const
const databaseModes: Record<string, string> = {
  auto_compat: '自动兼容',
  open_compat: '开放兼容',
  whitelist: '严格白名单',
}
const snapshot = ref<UserEffectivePermissions>()
const activeTab = ref<(typeof tabs)[number]['key']>('menus')
const filter = ref('')
const error = ref('')
const loading = ref(false)
const page = ref(1)
const pageSize = 20
let controller: AbortController | undefined

const filteredRows = computed(() => {
  const rows = snapshot.value?.[activeTab.value] ?? []
  const keyword = filter.value.trim().toLocaleLowerCase()
  if (!keyword) return rows
  return rows.filter(row => [
    row.resource,
    row.scope ?? '',
    ...row.actions,
    ...row.sources,
  ].some(text => text.toLocaleLowerCase().includes(keyword)))
})
const pageRows = computed(() => filteredRows.value.slice((page.value - 1) * pageSize, page.value * pageSize))

async function load() {
  controller?.abort()
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  error.value = ''
  snapshot.value = undefined
  try {
    const data = await getUserEffectivePermissions(props.userId, signal)
    if (!signal.aborted) snapshot.value = data
  } catch (failure) {
    if (!signal.aborted) error.value = failure instanceof Error ? failure.message : '加载生效权限失败'
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch(activeTab, () => { filter.value = '' })
watch([activeTab, filter], () => { page.value = 1 })
watch([visible, () => props.userId], ([open], _, onCleanup) => {
  if (!open) return
  activeTab.value = 'menus'
  filter.value = ''
  page.value = 1
  void load()
  onCleanup(() => controller?.abort())
}, { immediate: true })
</script>

<style scoped>
.user-context {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px 16px;
  margin-bottom: 12px;
  background: var(--el-fill-color-light);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  overflow-wrap: anywhere;
}

.permission-content {
  min-height: 180px;
}

.table-tools {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  padding-bottom: 12px;
}

.table-tools .el-input {
  width: min(100%, 300px);
}

.policy-mode, .record-scope {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.resource-label, .record-scope, .source-list {
  overflow-wrap: anywhere;
}

.action-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.action-tags .el-tag {
  height: auto;
  padding-block: 2px;
  white-space: normal;
  line-height: 1.25;
  overflow-wrap: anywhere;
}

.source-list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.source-list li + li {
  margin-top: 4px;
}

.permission-pagination, .retry {
  margin-top: 12px;
}
</style>
