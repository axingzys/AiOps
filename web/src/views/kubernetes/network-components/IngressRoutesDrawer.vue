<template>
  <el-drawer v-model="visible" title="Ingress 路由" size="min(900px, 96vw)" destroy-on-close>
    <div ref="drawerContent" class="route-drawer">
      <div class="route-heading">
        <strong>{{ ingress.name }}</strong>
        <span>{{ ingress.namespace }} · {{ ingress.ingressClass || '未指定 Ingress Class' }}</span>
      </div>
      <div class="route-toolbar">
        <el-input
          v-model="search"
          :prefix-icon="Search"
          aria-label="搜索 Ingress 路由"
          placeholder="搜索域名、路径或后端"
          clearable
        />
        <span class="route-count" role="status">
          {{ keyword ? `匹配 ${filteredRoutes.length} / ` : '' }}共 {{ routes.length }} 条路径
        </span>
      </div>
      <el-table
        :data="filteredRoutes"
        :empty-text="keyword ? '没有匹配的路由' : '暂无路径'"
        :scrollbar-tabindex="0"
        max-height="max(180px, calc(100dvh - 235px))"
        row-key="index"
        size="small"
        class="route-table"
      >
        <el-table-column label="Host" prop="host" min-width="150" show-overflow-tooltip />
        <el-table-column label="Path" min-width="190" show-overflow-tooltip>
          <template #default="{ row }"><code>{{ row.route.path || '—' }}</code></template>
        </el-table-column>
        <el-table-column label="PathType" width="150" show-overflow-tooltip>
          <template #default="{ row }">{{ row.route.pathType || '—' }}</template>
        </el-table-column>
        <el-table-column label="后端" min-width="138" show-overflow-tooltip>
          <template #default="{ row }">{{ row.backend.name }}</template>
        </el-table-column>
        <el-table-column label="端口" width="80" show-overflow-tooltip>
          <template #default="{ row }">{{ row.backend.port || '—' }}</template>
        </el-table-column>
        <el-table-column label="操作" width="116" align="center">
          <template #default="{ row }">
            <el-button link class="copy-route" :title="row.url" @click="copyRoute(row.route, row.url)">
              {{ row.url ? '复制访问 URL' : '复制原始规则' }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="ingress.defaultBackend" class="default-backend">
        <strong>默认后端</strong>
        <span>{{ describeIngressBackend(ingress.defaultBackend).target }}</span>
      </div>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import type { IngressInfo, IngressPath } from '@/api/kubernetes'
import { copyLogText } from '../logging-workbench/loggingPresentation'
import { describeIngressBackend, ingressRouteURL, ingressRuleText } from './ingressRoutes'

const visible = defineModel<boolean>({ required: true })
const props = defineProps<{ ingress: IngressInfo }>()
const drawerContent = ref<HTMLElement | null>(null)
const search = ref('')
const keyword = computed(() => search.value.trim().toLowerCase())
const routes = computed(() => props.ingress.paths.map((route, index) => ({
  index,
  route,
  host: route.host || '任意域名',
  backend: describeIngressBackend(route),
  url: ingressRouteURL(props.ingress, route),
})))
const filteredRoutes = computed(() => {
  if (!keyword.value) return routes.value
  return routes.value.filter(({ host, route, backend }) =>
    [host, route.path, backend.name, backend.port].some(value => value.toLowerCase().includes(keyword.value))
  )
})

watch(visible, open => { if (open) search.value = '' })

async function copyRoute(route: IngressPath, url?: string) {
  if (await copyLogText(url || ingressRuleText(route), drawerContent.value ?? undefined)) {
    ElMessage.success(url ? '访问 URL 已复制' : '原始规则已复制')
  } else {
    ElMessage.error('复制失败')
  }
}
</script>

<style scoped>
.route-drawer {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 14px;
  min-width: 0;
  color: #0f172a;
}

.route-heading {
  display: grid;
  gap: 5px;
  overflow-wrap: anywhere;
}

.route-heading strong {
  font-size: 16px;
}

.route-heading span,
.route-count {
  color: #475569;
  font-size: 13px;
}

.route-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
}

.route-toolbar :deep(.el-input) {
  width: min(100%, 340px);
}

.route-table {
  width: 100%;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
}

.route-table :deep(.el-table__header th) {
  background-color: #f1f5f9;
  color: #334155;
}

.route-table code {
  font-size: 12px;
}

.copy-route {
  color: #1d4ed8;
}

.copy-route:hover {
  color: #1e40af;
  text-decoration: underline;
}

.default-backend {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background-color: #f8fafc;
  font-size: 13px;
  overflow-wrap: anywhere;
}
</style>
