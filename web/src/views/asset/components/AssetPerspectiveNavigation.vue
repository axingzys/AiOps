<template>
  <div class="asset-perspective-nav">
    <div class="perspective-tabs" role="tablist" aria-label="资产导航视角切换">
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        role="tab"
        class="perspective-tab"
        :class="{ 'is-active': activeTab === tab.key }"
        :aria-selected="activeTab === tab.key"
        @click="switchTab(tab.key)"
      >
        <span>{{ tab.label }}</span>
        <span v-if="tab.badge > 0" class="perspective-tab-badge">{{ tab.badge }}</span>
      </button>
    </div>

    <!-- 视角 1：主分组树（管位置/归属与权限） -->
    <div v-show="activeTab === 'groups'" class="perspective-pane">
      <AssetGroupNavigation
        ref="groupNavRef"
        :navigation="navigation"
        :selection="groupSelection"
        :loading="groupLoading"
        :editable="editable"
        @select="emit('select-group', $event)"
        @create-root="emit('create-root')"
        @create-child="emit('create-child', $event)"
        @edit="emit('edit-group', $event)"
        @delete="emit('delete-group', $event)"
        @assign-hosts="emit('assign-hosts', $event)"
        @convert-hypervisor="emit('convert-hypervisor', $event)"
        @reorder="emit('reorder-group', $event)"
      />
    </div>

    <!-- 视角 2：虚拟化与物理承载拓扑（机柜/宿主机 -> VM） -->
    <div v-show="activeTab === 'topology'" class="perspective-pane" v-loading="perspectivesLoading">
      <div class="perspective-search">
        <el-input
          v-model="topologyKeyword"
          placeholder="搜索宿主机 / IP / 机柜..."
          aria-label="搜索虚拟化拓扑"
          clearable
          size="small"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>

      <div class="perspective-list" role="listbox" aria-label="虚拟化承载拓扑">
        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'topology:all' }"
          @click="emit('select-topology', { kind: 'all' })"
        >
          <el-icon class="item-icon"><Menu /></el-icon>
          <span class="item-name">全部主机</span>
          <span class="item-count">{{ perspectives.topology.totalHosts }}</span>
        </button>

        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'topology:hypervisors' }"
          @click="emit('select-topology', { kind: 'hypervisors' })"
        >
          <el-icon class="item-icon is-rack"><DataBoard /></el-icon>
          <span class="item-name">全部宿主机 (ESXi/PVE)</span>
          <span class="item-count">{{ perspectives.topology.hypervisorCount }}</span>
        </button>

        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'topology:standalone_physical' }"
          @click="emit('select-topology', { kind: 'standalone_physical' })"
        >
          <el-icon class="item-icon"><Monitor /></el-icon>
          <span class="item-name">独立物理机</span>
          <span class="item-count">{{ perspectives.topology.standalonePhysicalCount }}</span>
        </button>

        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'topology:unbound_vm' }"
          @click="emit('select-topology', { kind: 'unbound_vm' })"
        >
          <el-icon class="item-icon is-warn"><CopyDocument /></el-icon>
          <span class="item-name">未绑母机虚拟机</span>
          <span class="item-count" :class="{ 'is-warn-pill': perspectives.topology.unboundVmCount > 0 }">
            {{ perspectives.topology.unboundVmCount }}
          </span>
        </button>
      </div>

      <div class="perspective-section-head">
        <span>宿主机承载明细</span>
        <button
          v-if="canCreateHost"
          type="button"
          class="section-inline-link"
          @click="emit('create-hypervisor')"
        >
          + 登记宿主机
        </button>
      </div>

      <div v-if="filteredHypervisors.length" class="perspective-list">
        <button
          v-for="hv in filteredHypervisors"
          :key="hv.id"
          type="button"
          class="perspective-card-item"
          :class="{ 'is-active': activeLensKey === `topology:hv:${hv.id}` }"
          @click="emit('select-topology', { kind: 'hypervisor', hypervisor: hv })"
        >
          <div class="card-item-main">
            <span class="hv-type-badge">{{ hv.hypervisorTypeText || '宿主机' }}</span>
            <span class="card-item-title" :title="`${hv.name} (${hv.ip})`">{{ hv.name }}</span>
            <span class="item-count">{{ hv.vmCount }} VM</span>
          </div>
          <div class="card-item-sub">
            <span>{{ hv.ip }}</span>
            <span v-if="hv.groupName" class="sub-dot">·</span>
            <span v-if="hv.groupName">{{ hv.groupName }}</span>
            <span v-if="hv.vmCount > 0" class="sub-dot">·</span>
            <span v-if="hv.vmCount > 0">在线 {{ hv.onlineVmCount }}/{{ hv.vmCount }}</span>
          </div>
        </button>
      </div>
      <div v-else class="perspective-empty">
        <div class="empty-title">
          {{ topologyKeyword.trim() ? '无匹配宿主机' : '尚未登记虚拟化宿主机' }}
        </div>
        <div v-if="!topologyKeyword.trim()" class="empty-desc">
          登记 ESXi / PVE 母机后可集中查看每台宿主机承载的虚拟机；也可在「分组」页签点击旧 IP 子分组的「⋯ → 转为宿主机拓扑」一键迁移。
        </div>
        <el-button
          v-if="canCreateHost && !topologyKeyword.trim()"
          size="small"
          type="primary"
          plain
          @click="emit('create-hypervisor')"
        >
          立即登记宿主机
        </el-button>
      </div>
    </div>

    <!-- 视角 3：站点网关与接入域 -->
    <div v-show="activeTab === 'sites'" class="perspective-pane" v-loading="perspectivesLoading">
      <div class="perspective-search">
        <el-input
          v-model="siteKeyword"
          placeholder="搜索站点网关或地址..."
          aria-label="搜索站点网关"
          clearable
          size="small"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>

      <div class="perspective-list">
        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'sites:all' }"
          @click="emit('select-site', { kind: 'all' })"
        >
          <el-icon class="item-icon"><Menu /></el-icon>
          <span class="item-name">全部主机</span>
          <span class="item-count">{{ perspectives.topology.totalHosts }}</span>
        </button>

        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'sites:direct' }"
          @click="emit('select-site', { kind: 'direct' })"
        >
          <el-icon class="item-icon"><Monitor /></el-icon>
          <span class="item-name">中心直连主机</span>
          <span class="item-count">{{ perspectives.sites.directHostCount }}</span>
        </button>
      </div>

      <div class="perspective-section-head">
        <span>异地站点网关 ({{ perspectives.sites.gateways.length }})</span>
        <button type="button" class="section-inline-link" @click="emit('open-site-gateways')">
          网关控制台
        </button>
      </div>

      <div v-if="filteredGateways.length" class="perspective-list">
        <button
          v-for="gw in filteredGateways"
          :key="gw.id"
          type="button"
          class="perspective-card-item"
          :class="{ 'is-active': activeLensKey === `sites:gw:${gw.id}` }"
          @click="emit('select-site', { kind: 'gateway', gateway: gw })"
        >
          <div class="card-item-main">
            <span
              class="site-status-dot"
              :class="!gw.enabled ? 'is-disabled' : gw.online ? 'is-online' : 'is-offline'"
              :title="!gw.enabled ? '已停用' : gw.online ? '网关在线' : '网关离线'"
            />
            <span class="card-item-title" :title="gw.name">{{ gw.name }}</span>
            <span class="item-count">{{ gw.totalHostCount }}</span>
          </div>
          <div class="card-item-sub">
            <span>{{ gw.selfHostId ? `含本机 + ${gw.memberCount} 台接入` : `接入 ${gw.memberCount} 台` }}</span>
            <span class="sub-dot">·</span>
            <span :class="{ 'is-linked-group': !!gw.defaultGroupName }">
              {{ gw.defaultGroupName ? `分组:${gw.defaultGroupName}` : '未绑默认分组' }}
            </span>
          </div>
        </button>
      </div>
      <div v-else class="perspective-empty">
        <div class="empty-title">{{ siteKeyword.trim() ? '无匹配站点网关' : '暂无异地站点网关' }}</div>
        <div v-if="!siteKeyword.trim()" class="empty-desc">
          跨防火墙或专网环境可通过站点网关集中收敛 Agent 接入与自动归组。
        </div>
      </div>
    </div>

    <!-- 视角 4：横向业务/环境标签 -->
    <div v-show="activeTab === 'tags'" class="perspective-pane" v-loading="perspectivesLoading">
      <div class="perspective-search">
        <el-input
          v-model="tagKeyword"
          placeholder="搜索业务 / 环境标签..."
          aria-label="搜索主机标签"
          clearable
          size="small"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>

      <div class="perspective-list">
        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'tags:all' }"
          @click="emit('select-tag', '')"
        >
          <el-icon class="item-icon"><Menu /></el-icon>
          <span class="item-name">全部主机</span>
          <span class="item-count">{{ perspectives.topology.totalHosts }}</span>
        </button>

        <button
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === 'tags:__untagged__' }"
          @click="emit('select-tag', '__untagged__')"
        >
          <el-icon class="item-icon"><Files /></el-icon>
          <span class="item-name">未打标签主机</span>
          <span class="item-count">{{ perspectives.tags.untaggedHostCount }}</span>
        </button>
      </div>

      <div class="perspective-section-head">
        <span>业务与环境标签 ({{ perspectives.tags.items.length }})</span>
      </div>

      <div v-if="filteredTags.length" class="perspective-list">
        <button
          v-for="item in filteredTags"
          :key="item.tag"
          type="button"
          class="perspective-item"
          :class="{ 'is-active': activeLensKey === `tags:${item.tag}` }"
          @click="emit('select-tag', item.tag)"
        >
          <span class="tag-hash">#</span>
          <span class="item-name" :title="item.tag">{{ item.tag }}</span>
          <span class="item-count">{{ item.count }}</span>
        </button>
      </div>
      <div v-else class="perspective-empty">
        <div class="empty-title">{{ tagKeyword.trim() ? '无匹配标签' : '暂无主机标签' }}</div>
        <div v-if="!tagKeyword.trim()" class="empty-desc">
          建议用标签标记横向角色与环境（如 #中间件、#devops、#考试环境），勾选右侧主机即可批量打标签。
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  CopyDocument,
  DataBoard,
  Files,
  Menu,
  Monitor,
  Search
} from '@element-plus/icons-vue'
import AssetGroupNavigation from './AssetGroupNavigation.vue'
import type { AssetGroupNavigation as AssetGroupNavigationData, AssetGroupNode, AssetGroupReorderPayload } from '@/api/assetGroup'
import type { HostPerspectiveHypervisor, HostPerspectiveSiteItem, HostPerspectives } from '@/api/host'
import type { AssetGroupSelection } from '../useAssetGroupNavigation'

export type PerspectiveTabKey = 'groups' | 'topology' | 'sites' | 'tags'

export type TopologySelectionPayload =
  | { kind: 'all' | 'hypervisors' | 'standalone_physical' | 'unbound_vm' }
  | { kind: 'hypervisor'; hypervisor: HostPerspectiveHypervisor }

export type SiteSelectionPayload =
  | { kind: 'all' | 'direct' }
  | { kind: 'gateway'; gateway: HostPerspectiveSiteItem }

const props = withDefaults(
  defineProps<{
    activeTab: PerspectiveTabKey
    activeLensKey: string
    navigation: AssetGroupNavigationData
    groupSelection: AssetGroupSelection
    groupLoading: boolean
    editable?: boolean
    canCreateHost?: boolean
    perspectives: HostPerspectives
    perspectivesLoading?: boolean
  }>(),
  {
    editable: false,
    canCreateHost: false,
    perspectivesLoading: false
  }
)

const emit = defineEmits<{
  'update:activeTab': [tab: PerspectiveTabKey]
  'select-group': [selection: AssetGroupSelection]
  'select-topology': [payload: TopologySelectionPayload]
  'select-site': [payload: SiteSelectionPayload]
  'select-tag': [tag: string]
  'create-root': []
  'create-child': [parent: AssetGroupNode]
  'edit-group': [group: AssetGroupNode]
  'delete-group': [group: AssetGroupNode]
  'assign-hosts': [group: AssetGroupNode]
  'convert-hypervisor': [group: AssetGroupNode]
  'reorder-group': [payload: AssetGroupReorderPayload]
  'create-hypervisor': []
  'open-site-gateways': []
}>()

const groupNavRef = ref<InstanceType<typeof AssetGroupNavigation>>()
const topologyKeyword = ref('')
const siteKeyword = ref('')
const tagKeyword = ref('')

const tabs = computed(() => [
  { key: 'groups' as const, label: '分组', badge: 0 },
  { key: 'topology' as const, label: '拓扑', badge: props.perspectives.topology.hypervisorCount },
  { key: 'sites' as const, label: '站点', badge: props.perspectives.sites.gateways.length },
  { key: 'tags' as const, label: '标签', badge: props.perspectives.tags.items.length }
])

function switchTab(tab: PerspectiveTabKey) {
  if (props.activeTab !== tab) {
    emit('update:activeTab', tab)
  }
}

const filteredHypervisors = computed(() => {
  const kw = topologyKeyword.value.trim().toLowerCase()
  if (!kw) return props.perspectives.topology.hypervisors
  return props.perspectives.topology.hypervisors.filter(hv =>
    [hv.name, hv.ip, hv.groupName, hv.hypervisorTypeText].some(v => (v || '').toLowerCase().includes(kw))
  )
})

const filteredGateways = computed(() => {
  const kw = siteKeyword.value.trim().toLowerCase()
  if (!kw) return props.perspectives.sites.gateways
  return props.perspectives.sites.gateways.filter(gw =>
    [gw.name, gw.url, gw.defaultGroupName, gw.selfHostName].some(v => (v || '').toLowerCase().includes(kw))
  )
})

const filteredTags = computed(() => {
  const kw = tagKeyword.value.trim().toLowerCase()
  if (!kw) return props.perspectives.tags.items
  return props.perspectives.tags.items.filter(item => item.tag.toLowerCase().includes(kw))
})

function setExpanded(expanded: boolean) {
  groupNavRef.value?.setExpanded(expanded)
}

defineExpose({ setExpanded })
</script>

<style scoped>
.asset-perspective-nav {
  display: flex;
  flex-direction: column;
  gap: 8px;
  height: 100%;
  min-height: 0;
}

.perspective-pane {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding-right: 2px;
}

.perspective-tabs {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 2px;
  padding: 3px;
  border-radius: 8px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  flex-shrink: 0;
}

.perspective-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 2px;
  height: 28px;
  padding: 0 3px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}

.perspective-tab:hover {
  color: #0f172a;
}

.perspective-tab.is-active {
  background: #ffffff;
  color: #0f172a;
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.perspective-tab-badge {
  flex-shrink: 0;
  font-size: 10px;
  line-height: 14px;
  padding: 0 4px;
  border-radius: 8px;
  background: rgba(15, 23, 42, 0.07);
  color: #475569;
  font-variant-numeric: tabular-nums;
}

.perspective-tab.is-active .perspective-tab-badge {
  background: #0f172a;
  color: #ffffff;
}

.perspective-search {
  margin-bottom: 6px;
}

.perspective-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 10px 2px 6px;
  padding-top: 8px;
  border-top: 1px solid #f1f5f9;
  font-size: 11px;
  font-weight: 600;
  color: #64748b;
}

.section-inline-link {
  border: none;
  background: transparent;
  padding: 0;
  font-size: 11px;
  font-weight: 500;
  color: #0369a1;
  cursor: pointer;
}

.section-inline-link:hover {
  text-decoration: underline;
}

.perspective-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.perspective-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 7px;
  height: 33px;
  padding: 0 8px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #334155;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.perspective-item:hover {
  background: #f8fafc;
}

.perspective-item.is-active {
  background: #eff6ff;
  color: #0f172a;
  font-weight: 600;
}

.item-icon {
  flex-shrink: 0;
  color: #64748b;
}

.item-icon.is-rack {
  color: #0369a1;
}

.item-icon.is-warn {
  color: #b45309;
}

.tag-hash {
  flex-shrink: 0;
  width: 14px;
  text-align: center;
  font-weight: 600;
  color: #64748b;
}

.item-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.item-count {
  flex-shrink: 0;
  min-width: 20px;
  padding: 1px 6px;
  border-radius: 10px;
  background: #f1f5f9;
  color: #64748b;
  font-size: 12px;
  line-height: 16px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.item-count.is-warn-pill {
  background: #fef3c7;
  color: #92400e;
}

.perspective-card-item {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 7px 8px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.perspective-card-item:hover {
  background: #f8fafc;
  border-color: #e2e8f0;
}

.perspective-card-item.is-active {
  background: #eff6ff;
  border-color: #bfdbfe;
}

.card-item-main {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
}

.hv-type-badge {
  flex-shrink: 0;
  padding: 1px 5px;
  border-radius: 4px;
  background: #e0f2fe;
  color: #0369a1;
  font-size: 10px;
  font-weight: 600;
  line-height: 15px;
}

.site-status-dot {
  flex-shrink: 0;
  width: 8px;
  height: 8px;
  border-radius: 50%;
}

.site-status-dot.is-online {
  background: #10b981;
}

.site-status-dot.is-offline {
  background: #f59e0b;
}

.site-status-dot.is-disabled {
  background: #94a3b8;
}

.card-item-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 500;
  color: #0f172a;
}

.card-item-sub {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  font-size: 11px;
  color: #64748b;
  padding-left: 2px;
}

.sub-dot {
  color: #cbd5e1;
}

.is-linked-group {
  color: #047857;
}

.perspective-empty {
  margin-top: 8px;
  padding: 12px 10px;
  border-radius: 8px;
  border: 1px dashed #cbd5e1;
  background: #f8fafc;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
}

.empty-title {
  font-size: 12px;
  font-weight: 600;
  color: #334155;
}

.empty-desc {
  font-size: 11px;
  line-height: 1.5;
  color: #64748b;
}
</style>
