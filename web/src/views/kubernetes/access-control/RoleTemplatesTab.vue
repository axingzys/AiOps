<template>
  <section v-loading="loading">
    <p class="description">角色决定可以进行的操作，授权范围决定在哪个集群或命名空间生效。多个角色的权限会叠加。</p>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
    <div class="role-filters"><el-radio-group v-model="scope"><el-radio-button value="all">全部模板</el-radio-button><el-radio-button value="cluster">集群</el-radio-button><el-radio-button value="namespace">命名空间</el-radio-button><el-radio-button value="sensitive">敏感能力</el-radio-button></el-radio-group></div>
    <div class="template-grid">
      <article v-for="role in visibleRoles" :key="role.name" class="template-card">
        <div class="template-title"><strong>{{ role.displayName }}</strong><el-tag :type="role.sensitive ? 'warning' : 'info'" size="small">{{ role.sensitive ? '单独授权' : (role.scopes || [role.scope]).map(s => s === 'cluster' ? '集群' : '命名空间').join(' / ') }}</el-tag></div>
        <p>{{ role.description }}</p><code>{{ role.name }}</code>
        <el-button link type="primary" @click="selected = role">查看权限规则</el-button>
      </article>
    </div>
    <el-empty v-if="!loading && !error && !visibleRoles.length" description="暂无角色模板" />
    <el-dialog :model-value="!!selected" :title="selected?.displayName || '权限规则'" width="min(760px, calc(100vw - 32px))" @close="selected = undefined"><MemberRoleRules :role="selected" /></el-dialog>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { listMemberRoles, memberAccessError, type MemberRole } from '@/api/memberAccess'
import MemberRoleRules from './MemberRoleRules.vue'
const loading = ref(false), error = ref(''), roles = ref<MemberRole[]>([]), scope = ref('all'), selected = ref<MemberRole>()
const visibleRoles = computed(() => roles.value.filter(role => scope.value === 'all' || (scope.value === 'sensitive' ? role.sensitive : (role.scopes || [role.scope]).includes(scope.value as any))))
let disposed = false, epoch = 0
async function loadData() {
  const current = ++epoch; loading.value = true; error.value = ''; roles.value = []
  try { const result = await listMemberRoles(); if (!disposed && current === epoch) roles.value = result || [] }
  catch (failure) { if (!disposed && current === epoch) error.value = memberAccessError(failure) }
  finally { if (!disposed && current === epoch) loading.value = false }
}
onMounted(loadData); onBeforeUnmount(() => { disposed = true; epoch++ }); defineExpose({ loadData })
</script>
<style scoped>
.description { margin: 0 0 16px; color: #606266; line-height: 1.7; } .role-filters { margin: 16px 0; overflow-x: auto; } .role-filters :deep(.el-radio-group) { flex-wrap: nowrap; } .template-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 290px), 1fr)); gap: 16px; } .template-card { border: 1px solid #e4e7ed; border-radius: 8px; padding: 18px; min-width: 0; } .template-title { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 8px; } .template-card p { color: #606266; font-size: 13px; line-height: 1.7; min-height: 44px; } .template-card code { display: block; color: #909399; font-size: 12px; overflow-wrap: anywhere; margin-bottom: 12px; }
</style>
