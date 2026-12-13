<template>
  <section class="my-permissions" v-loading="loading">
    <p class="description">这里显示当前账号在此集群的有效权限。修改授权后可刷新查看，多个来源的权限会叠加。</p>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" class="notice" />
    <template v-if="access">
      <div class="scope-summary"><div><span>账号类型</span><strong>{{ access.platformAdmin ? '平台管理员' : '平台成员' }}</strong></div><div><span>访问凭据</span><strong>{{ access.credentialReady ? '已就绪' : '未就绪' }}</strong></div><div><span>命名空间范围</span><strong>{{ access.allNamespaces ? '所有命名空间' : `${access.namespaces.length} 个已授权命名空间` }}</strong></div></div>
      <el-alert v-if="!access.credentialReady" title="访问凭据尚未就绪，请联系管理员完成成员授权。" type="warning" show-icon :closable="false" class="notice" />
      <el-alert v-for="warning in access.warnings" :key="warning" :title="warning" type="warning" show-icon :closable="false" class="notice" />
      <h3>集群资源</h3><div class="action-tags"><el-tag v-for="action in access.clusterActions" :key="action" type="info">{{ actionLabel(action) }}</el-tag><span v-if="!access.clusterActions.length" class="muted">没有集群级操作权限</span></div>
      <h3>命名空间内的资源</h3><el-empty v-if="!Object.keys(access.namespaceActions).length" description="没有命名空间操作权限" :image-size="70" />
      <div v-for="(actions, namespace) in access.namespaceActions" :key="namespace" class="namespace-permissions"><strong>{{ namespace === '*' ? '所有命名空间' : namespace }}</strong><div class="action-tags"><el-tag v-for="action in actions" :key="action" type="info">{{ actionLabel(action) }}</el-tag><span v-if="!actions.length" class="muted">没有可用操作</span></div></div>
      <h3>平台授权记录</h3><el-table :data="access.grants" empty-text="没有平台管理的授权记录"><el-table-column label="角色" prop="roleName" min-width="220" /><el-table-column label="范围" min-width="155"><template #default="{ row }">{{ row.scope === 'cluster' ? '整个集群' : row.roleNamespace }}</template></el-table-column><el-table-column label="来源" width="130"><template #default="{ row }"><el-tag :type="row.legacy ? 'warning' : 'info'">{{ row.legacy ? '旧版授权' : '成员授权' }}</el-tag></template></el-table-column></el-table>
      <p class="muted">上方有效权限还可能包含集群中其他角色绑定或身份组授予的权限。</p>
    </template>
  </section>
</template>
<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { getCurrentClusterAccess, memberAccessError, type CurrentClusterAccess } from '@/api/memberAccess'
const props = defineProps<{ clusterId: number }>()
const loading = ref(false), error = ref(''), access = ref<CurrentClusterAccess>()
const resourceLabels: Record<string, string> = { nodes: '节点', namespaces: '命名空间', workloads: '工作负载', pods: 'Pod', services: '服务', configmaps: 'ConfigMap', secrets: 'Secret', storage: '存储', rbac: '访问控制', logs: '日志', metrics: '监控指标' }
const verbLabels: Record<string, string> = { view: '查看', update: '修改', drain: '排空', delete: '删除', shell: 'Shell', create: '创建', restart: '重启', scale: '扩缩容', logs: '实时日志', exec: '终端', files: '文件管理', manage: '管理', query: '查询' }
const actionLabel = (action: string) => { const [resource, verb] = action.split('.'); return resourceLabels[resource!] && verbLabels[verb!] ? `${resourceLabels[resource!]} · ${verbLabels[verb!]}` : action }
let disposed = false, epoch = 0
async function loadData() {
  const current = ++epoch, cluster = props.clusterId; loading.value = true; error.value = ''; access.value = undefined
  try { const result = await getCurrentClusterAccess(cluster); if (!disposed && current === epoch) access.value = result }
  catch (failure) { if (!disposed && current === epoch) error.value = memberAccessError(failure) }
  finally { if (!disposed && current === epoch) loading.value = false }
}
watch(() => props.clusterId, loadData, { immediate: true }); onBeforeUnmount(() => { disposed = true; epoch++ }); defineExpose({ loadData })
</script>
<style scoped>
.description { margin: 0 0 16px; color: #606266; line-height: 1.7; } .notice { margin-bottom: 12px; } .scope-summary { display: grid; grid-template-columns: repeat(3, 1fr); gap: 14px; margin: 16px 0; } .scope-summary > div { border: 1px solid #e4e7ed; border-radius: 8px; padding: 16px; } .scope-summary span { display: block; color: #909399; font-size: 12px; margin-bottom: 8px; } h3 { font-size: 15px; margin: 24px 0 14px; } .action-tags { display: flex; flex-wrap: wrap; gap: 8px; } .namespace-permissions { border-top: 1px solid #ebeef5; padding: 14px 0; } .namespace-permissions strong { display: block; margin-bottom: 12px; } .muted { font-size: 12px; line-height: 1.7; color: #909399; } @media (max-width: 640px) { .scope-summary { grid-template-columns: 1fr; } }
</style>
