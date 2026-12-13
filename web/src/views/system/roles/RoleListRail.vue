<template>
  <aside class="rw-rail" aria-label="角色列表">
    <div class="rw-rail-header">
      <span>角色列表</span>
      <el-tag size="small" type="info" effect="plain" class="rw-nums">{{ roles.length }}</el-tag>
    </div>

    <div class="rw-rail-controls">
      <el-input
        v-model="keyword"
        placeholder="搜索角色名称或编码..."
        clearable
        aria-label="搜索角色"
      >
        <template #prefix>
          <el-icon><Search /></el-icon>
        </template>
      </el-input>

      <el-select v-model="statusFilter" placeholder="角色状态" style="width: 100%">
        <el-option :label="`全部角色 (${roles.length})`" value="all" />
        <el-option :label="`启用 (${enabledCount})`" value="enabled" />
        <el-option :label="`禁用 (${disabledCount})`" value="disabled" />
      </el-select>
    </div>

    <!-- Mobile compact selector -->
    <div class="rw-rail-mobile-select">
      <el-select
        :model-value="selectedId"
        filterable
        placeholder="选择要配置的角色"
        style="width: 100%"
        @change="value => emit('select', Number(value))"
      >
        <el-option
          v-for="role in filteredRoles"
          :key="roleIdOf(role)"
          :label="`${role.name} (${role.code})`"
          :value="roleIdOf(role)"
        />
      </el-select>
    </div>

    <div v-loading="loading" class="rw-rail-list" role="listbox" aria-label="平台角色">
      <button
        v-for="role in filteredRoles"
        :key="roleIdOf(role)"
        type="button"
        role="option"
        :aria-selected="roleIdOf(role) === selectedId"
        class="rw-role-item"
        :class="{
          'is-selected': roleIdOf(role) === selectedId,
          'is-disabled': role.status !== 1,
        }"
        @click="emit('select', roleIdOf(role))"
      >
        <div class="rw-role-item-head">
          <span class="rw-role-item-name">
            <el-icon class="rw-role-item-icon"><UserFilled /></el-icon>
            <span class="rw-role-name-text">{{ role.name }}</span>
          </span>
          <el-tag
            size="small"
            :type="role.status === 1 ? 'success' : 'danger'"
            effect="light"
          >
            {{ role.status === 1 ? '启用' : '禁用' }}
          </el-tag>
        </div>

        <div class="rw-role-item-code">{{ role.code }}</div>

        <div class="rw-role-item-stats rw-nums">
          <span>{{ role.userCount ?? 0 }} 成员</span>
          <span>·</span>
          <span>{{ role.menuCount ?? 0 }} 菜单</span>
          <span>·</span>
          <span>{{ resourceCount(role) }} 资源规则</span>
        </div>
      </button>

      <div v-if="!loading && filteredRoles.length === 0" class="rw-rail-empty">
        <p>{{ roles.length ? '未找到匹配的角色' : '暂无角色' }}</p>
        <el-button v-if="roles.length && (keyword || statusFilter !== 'all')" link type="primary" @click="resetFilters">
          重置筛选
        </el-button>
      </div>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { Search, UserFilled } from '@element-plus/icons-vue'
import type { RoleSummary } from '@/api/role'

const props = defineProps<{
  roles: RoleSummary[]
  selectedId?: number
  loading?: boolean
}>()

const emit = defineEmits<{
  select: [roleId: number]
}>()

const keyword = ref('')
const statusFilter = ref<'all' | 'enabled' | 'disabled'>('all')

const roleIdOf = (role: RoleSummary) => Number(role.ID ?? role.id ?? 0)
const resourceCount = (role: RoleSummary) =>
  (role.assetGrantCount ?? 0) + (role.databaseGrantCount ?? 0) + (role.k8sGrantCount ?? 0)

const enabledCount = computed(() => props.roles.filter(r => r.status === 1).length)
const disabledCount = computed(() => props.roles.filter(r => r.status !== 1).length)

const filteredRoles = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return props.roles.filter(role => {
    if (statusFilter.value === 'enabled' && role.status !== 1) return false
    if (statusFilter.value === 'disabled' && role.status === 1) return false
    if (!kw) return true
    return (role.name || '').toLowerCase().includes(kw) || (role.code || '').toLowerCase().includes(kw)
  })
})

function resetFilters() {
  keyword.value = ''
  statusFilter.value = 'all'
}
</script>

<style scoped>
/* Classic SystemConfig.vue left navigation card */
.rw-rail {
  width: 280px;
  min-width: 280px;
  display: flex;
  flex-direction: column;
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.rw-rail-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 15px 18px;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  background: linear-gradient(135deg, #fafafa 0%, #f5f5f5 100%);
  border-bottom: 1px solid #ebeef5;
}

.rw-rail-controls {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border-bottom: 1px solid #f0f0f0;
}

.rw-rail-mobile-select {
  display: none;
  padding: 12px 14px;
}

.rw-rail-list {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.rw-role-item {
  display: flex;
  flex-direction: column;
  gap: 5px;
  width: 100%;
  padding: 12px 14px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: #606266;
  font-family: inherit;
  font-size: 14px;
  text-align: left;
  cursor: pointer;
  transition: all 0.2s ease;
}

.rw-role-item:hover {
  background: #f5f7fa;
  color: #303133;
}

/* Warm light-gold active card matching Site Gateways left rail */
.rw-role-item.is-selected {
  background: #fff9e8;
  border-color: #ebdba5;
  color: #303133;
  box-shadow: inset 3px 0 0 #d4af37, 0 2px 8px rgba(212, 175, 55, 0.12);
}

.rw-role-item.is-selected:hover {
  background: #fff6dc;
  border-color: #e5cf86;
}

.rw-role-item.is-disabled:not(.is-selected) {
  opacity: 0.72;
}

.rw-role-item-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rw-role-item-name {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.rw-role-item.is-selected .rw-role-item-name {
  color: #303133;
}

.rw-role-item-icon {
  font-size: 16px;
  color: #409eff;
  flex: none;
}

.rw-role-item.is-selected .rw-role-item-icon {
  color: #c99a1a;
}

.rw-role-name-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rw-role-item-code {
  font-size: 13px;
  color: #909399;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rw-role-item.is-selected .rw-role-item-code {
  color: #606266;
}

.rw-role-item-stats {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 12px;
  color: #909399;
}

.rw-role-item.is-selected .rw-role-item-stats {
  color: #8f6f1f;
}

.rw-rail-empty {
  padding: 28px 12px;
  text-align: center;
  color: #909399;
  font-size: 13px;
}

.rw-rail-empty p {
  margin: 0 0 8px;
}

@media (max-width: 1024px) {
  .rw-rail {
    width: 100%;
    min-width: 0;
  }

  .rw-rail-controls,
  .rw-rail-list {
    display: none;
  }

  .rw-rail-mobile-select {
    display: block;
  }
}
</style>
