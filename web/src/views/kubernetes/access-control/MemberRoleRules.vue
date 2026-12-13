<template>
  <div class="role-rules">
    <p v-if="role">{{ role.description }}</p>
    <el-tag v-if="role?.sensitive" type="warning" class="sensitive">敏感能力 · 需单独授权</el-tag>
    <el-table :data="role?.rules || []" size="small" max-height="300" empty-text="暂无权限规则">
      <el-table-column label="资源" min-width="170"><template #default="{ row }">{{ (row.resources || row.nonResourceURLs || []).join(', ') }}<div v-if="row.resourceNames?.length" class="muted">限定名称：{{ row.resourceNames.join(', ') }}</div></template></el-table-column>
      <el-table-column label="操作" min-width="150"><template #default="{ row }">{{ row.verbs.join(', ') }}</template></el-table-column>
      <el-table-column label="API 组" min-width="110"><template #default="{ row }">{{ row.apiGroups?.filter(Boolean).join(', ') || '核心资源' }}</template></el-table-column>
    </el-table>
  </div>
</template>
<script setup lang="ts">
import type { MemberRole } from '@/api/memberAccess'
defineProps<{ role?: MemberRole }>()
</script>
<style scoped>
.role-rules { min-width: 0; } .role-rules p { color: #606266; line-height: 1.7; margin: 8px 0; } .sensitive { margin: 0 0 10px; } .muted { color: #909399; font-size: 12px; }
</style>
