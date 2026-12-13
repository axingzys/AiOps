<template>
  <div class="credential-center">
    <AssetPageHeader title="凭据中心" description="管理主机、数据库、中间件与平台凭据，查看引用、校验和轮换状态">
      <template #icon><el-icon><Key /></el-icon></template>
      <template #actions>
        <el-button :loading="loading" @click="loadCatalog"><el-icon><Refresh /></el-icon>刷新</el-button>
        <el-button class="asset-primary-action" @click="openCreate"><el-icon><Plus /></el-icon>新建凭据</el-button>
      </template>
    </AssetPageHeader>

    <section v-if="riskSummary.total" class="risk-strip">
      <span class="risk-icon"><el-icon><WarningFilled /></el-icon></span>
      <div class="risk-copy">
        <strong>{{ riskSummary.total }} 项凭据需要处理</strong>
        <p>优先修复完整性异常、过期或秘密缺失的凭据，避免资源连接中断。</p>
      </div>
      <div class="risk-chips">
        <button v-if="riskSummary.critical" type="button" @click="applyHealthFilter('critical')">高风险 {{ riskSummary.critical }}</button>
        <button v-if="riskSummary.expiring" type="button" @click="applyHealthFilter('expiring')">30 天内到期 {{ riskSummary.expiring }}</button>
        <button v-if="riskSummary.legacy" type="button" @click="switchCategory('legacy')">待分类 {{ riskSummary.legacy }}</button>
      </div>
      <el-button link type="primary" @click="applyHealthFilter('attention')">查看待处理</el-button>
    </section>
    <section v-else-if="!loading && credentials.length" class="risk-strip is-healthy">
      <span class="risk-icon"><el-icon><CircleCheckFilled /></el-icon></span>
      <div class="risk-copy"><strong>当前凭据状态良好</strong><p>未发现到期、完整性异常或秘密缺失问题。</p></div>
    </section>

    <section class="summary-grid" aria-label="凭据概览">
      <button
        v-for="card in summaryCards"
        :key="card.key"
        type="button"
        class="summary-card"
        :class="[`is-${card.tone}`, { active: card.active }]"
        @click="applySummaryFilter(card.key)"
      >
        <span class="summary-icon">
          <el-icon v-if="card.key === 'total'"><Files /></el-icon>
          <el-icon v-else-if="card.key === 'inUse'"><Link /></el-icon>
          <el-icon v-else-if="card.key === 'attention'"><Warning /></el-icon>
          <el-icon v-else><Box /></el-icon>
        </span>
        <span class="summary-copy"><strong>{{ card.value }}</strong><small>{{ card.label }}</small></span>
        <span class="summary-hint">{{ card.hint }}</span>
      </button>
    </section>

    <section class="catalog-card">
      <header class="category-nav">
        <div class="category-scroll" role="tablist" aria-label="凭据分类">
          <button
            v-for="category in categoryTabs"
            :key="category.key"
            type="button"
            :class="{ active: activeCategory === category.key }"
            @click="switchCategory(category.key)"
          >
            <span>{{ category.label }}</span><em>{{ category.count }}</em>
          </button>
        </div>
        <span class="catalog-total">当前结果 {{ filteredCredentials.length }} 项</span>
      </header>

      <div class="asset-filter-bar asset-filter-bar--inline">
        <div class="asset-filter-fields">
          <el-input v-model="filters.keyword" clearable placeholder="搜索名称、账号、负责人或标签" class="asset-filter-search">
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-select class="asset-filter-select" v-model="filters.targetType" clearable placeholder="目标系统">
            <el-option v-for="option in targetOptions" :key="option.value" :label="option.label" :value="option.value" />
          </el-select>
          <el-select class="asset-filter-select" v-model="filters.authMethod" clearable placeholder="认证方式">
            <el-option v-for="option in authOptions" :key="option.value" :label="option.label" :value="option.value" />
          </el-select>
          <el-select class="asset-filter-select" v-model="filters.health" clearable placeholder="凭据状态">
            <el-option label="需要处理" value="attention" />
            <el-option label="高风险" value="critical" />
            <el-option label="完整性正常" value="healthy" />
            <el-option label="完整性异常" value="failed" />
            <el-option label="即将到期" value="expiring" />
            <el-option label="已过期" value="expired" />
            <el-option label="待校验" value="pending" />
            <el-option label="已停用" value="disabled" />
          </el-select>
          <el-select class="asset-filter-select" v-model="filters.usage" clearable placeholder="使用状态">
            <el-option label="使用中" value="in-use" />
            <el-option label="未使用" value="unused" />
          </el-select>
        </div>
        <div class="asset-filter-actions">
          <el-button :disabled="!hasActiveFilters" @click="resetFilters"><el-icon><RefreshLeft /></el-icon>重置</el-button>
        </div>
      </div>

      <div class="table-shell">
        <el-table
          v-loading="loading"
          :data="tableRows"
          row-key="id"
          class="credential-table asset-list-table"
          :scrollbar-tabindex="0"
          :row-class-name="() => 'clickable-row'"
          @row-click="handleRowClick"
        >
          <el-table-column label="凭据 / 适用目标" min-width="265">
            <template #default="{ row }">
              <div class="credential-name-cell">
                <span class="credential-avatar" :class="`is-${row.category}`">
                  <el-icon v-if="row.category === 'host'"><Monitor /></el-icon>
                  <el-icon v-else-if="row.category === 'database'"><Coin /></el-icon>
                  <el-icon v-else-if="row.category === 'middleware'"><Connection /></el-icon>
                  <el-icon v-else-if="row.category === 'platform'"><DataBoard /></el-icon>
                  <el-icon v-else><Key /></el-icon>
                </span>
                <div class="name-copy">
                  <button type="button" @click.stop="openDetail(row)">{{ row.name }}</button>
                  <div>
                    <el-tag size="small" :type="targetInfo(row.targetType).tone" effect="plain">
                      {{ targetInfo(row.targetType).shortLabel || targetInfo(row.targetType).label }}
                    </el-tag>
                    <el-tag v-if="row.environment" size="small" :type="environmentInfo(row.environment).tone" effect="light">
                      {{ environmentInfo(row.environment).label }}
                    </el-tag>
                    <span v-if="row.category === 'legacy'" class="legacy-note">需确认分类</span>
                  </div>
                </div>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="账号标识" min-width="155">
            <template #default="{ row }">
              <div class="principal-cell"><strong>{{ credentialPrincipal(row) }}</strong><span>{{ row.owner || '未设置负责人' }}</span></div>
            </template>
          </el-table-column>

          <el-table-column label="认证方式" min-width="180">
            <template #default="{ row }">
              <div class="auth-cell">
                <span class="auth-label">{{ authMethodInfo(row.authMethod).label }}</span>
                <template v-if="row.presentation.authProtocol">
                  <span class="auth-separator" aria-hidden="true">·</span>
                  <span class="auth-protocol">{{ row.presentation.authProtocol }}</span>
                </template>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="真实使用" min-width="155">
            <template #default="{ row }">
              <div class="usage-cell" :class="{ empty: !row.totalUsage }">
                <button type="button" @click.stop="openDetail(row, 'bindings')">{{ row.totalUsage ? `${row.totalUsage} 个资源` : '未使用' }}</button>
                <span>{{ usageBreakdown(row).join(' · ') || '可安全删除' }}</span>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="凭据状态" min-width="145">
            <template #default="{ row }">
              <div class="health-cell">
                <el-tooltip :content="row.presentation.healthTooltip" placement="top" :show-after="250" :trigger="['hover', 'focus']" :trigger-keys="[]">
                  <button
                    type="button"
                    class="health-indicator"
                    :class="`is-${row.presentation.health.tone}`"
                    :aria-label="`${row.name}：${row.presentation.health.label}，查看凭据状态详情`"
                    @click.stop="openDetail(row, ['healthy', 'pending', 'failed'].includes(row.presentation.health.key) ? 'validations' : 'overview')"
                  >
                    <el-icon v-if="['danger', 'warning'].includes(row.presentation.health.tone)" class="health-symbol" aria-hidden="true"><WarningFilled /></el-icon>
                    <span v-else class="health-dot" aria-hidden="true" />
                    <span class="health-label">{{ row.presentation.health.label }}</span>
                  </button>
                </el-tooltip>
                <span v-if="row.presentation.healthHint" class="health-hint">{{ row.presentation.healthHint }}</span>
              </div>
            </template>
          </el-table-column>

          <el-table-column v-if="showExpiry" label="到期时间" min-width="155">
            <template #default="{ row }">
              <div class="date-cell" :class="`is-${row.presentation.expiry.tone}`">
                <el-tooltip v-if="row.expiresAt" :content="row.presentation.expiry.tooltip" placement="top" :show-after="250" :trigger="['hover', 'focus']" :trigger-keys="[]">
                  <button
                    type="button"
                    class="expiry-value"
                    :aria-label="`${row.name}，到期时间：${row.presentation.expiry.tooltip}，查看详情`"
                    @click.stop="openDetail(row)"
                  >
                    <time v-if="row.presentation.expiry.datetime" :datetime="row.presentation.expiry.datetime">{{ row.presentation.expiry.label }}</time>
                    <span v-else>{{ row.presentation.expiry.label }}</span>
                  </button>
                </el-tooltip>
                <span v-else class="expiry-unset">{{ row.presentation.expiry.label }}</span>
                <span v-if="row.presentation.expiry.hint" class="expiry-hint">{{ row.presentation.expiry.hint }}</span>
              </div>
            </template>
          </el-table-column>

          <el-table-column v-if="showUpdated" label="最近更新" min-width="145">
            <template #default="{ row }"><span class="updated-time">{{ compactDateTime(row.updateTime) }}</span></template>
          </el-table-column>

          <el-table-column label="操作" width="126" fixed="right" align="right">
            <template #default="{ row }">
              <div class="row-actions" @click.stop>
                <el-button link type="primary" @click.stop="openDetail(row)">详情</el-button>
                <el-dropdown trigger="click" @command="handleRowCommand($event, row)">
                  <el-button link aria-label="更多操作"><el-icon><MoreFilled /></el-icon></el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="edit"><el-icon><Edit /></el-icon>编辑信息</el-dropdown-item>
                      <el-dropdown-item command="rotate"><el-icon><Refresh /></el-icon>轮换秘密</el-dropdown-item>
                      <el-dropdown-item command="test"><el-icon><CircleCheck /></el-icon>完整性校验</el-dropdown-item>
                      <el-dropdown-item command="delete" divided :disabled="row.totalUsage > 0"><el-icon><Delete /></el-icon>删除凭据</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>

          <template #empty>
            <el-empty :image-size="72" :description="credentials.length ? '没有符合筛选条件的凭据' : '尚未创建任何凭据'">
              <el-button v-if="!credentials.length" type="primary" @click="openCreate">创建第一条凭据</el-button>
              <el-button v-else @click="resetFilters">清除筛选</el-button>
            </el-empty>
          </template>
        </el-table>
      </div>

      <footer class="catalog-footer asset-table-footer">
        <span class="asset-table-total">共 {{ filteredCredentials.length }} 项 · 秘密内容不在列表与详情中返回</span>
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="filteredCredentials.length"
          :page-sizes="[10, 20, 50]"
          layout="sizes, prev, pager, next"
          small
        />
      </footer>
    </section>

    <CredentialDetailDrawer
      v-model="detailVisible"
      :credential="selectedCredential"
      :loading="detailLoading"
      :testing="testing"
      :initial-tab="detailInitialTab"
      @edit="openEdit"
      @rotate="openRotate"
      @test="testCredential"
      @delete="deleteCredential"
      @open-binding="openBinding"
    />

    <CredentialEditorDrawer
      v-model="editorVisible"
      :credential="editingCredential"
      :submitting="submitting"
      :preset-target-type="createPreset.targetType"
      :preset-protocol="createPreset.protocol"
      :preset-purpose="createPreset.purpose"
      @submit="saveCredential"
    />

    <RotateCredentialDialog
      v-model="rotateVisible"
      :credential="rotatingCredential"
      :submitting="rotating"
      @submit="submitRotation"
    />
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from './components/AssetPageHeader.vue'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Box, CircleCheck, CircleCheckFilled, Coin, Connection, DataBoard, Delete, Edit, Files,
  Key, Link, Monitor, MoreFilled, Plus, Refresh, RefreshLeft, Search, Warning, WarningFilled
} from '@element-plus/icons-vue'
import {
  createCredentialRecord,
  deleteCredentialRecord,
  getCredentialCenterDetail,
  getCredentialCenterList,
  rotateCredentialSecret,
  verifyCredentialIntegrity,
  updateCredentialRecord,
  type CredentialBinding,
  type CredentialPayload,
  type CredentialRecord,
  type RotateCredentialPayload
} from '@/api/credential'
import CredentialDetailDrawer from './credentials/CredentialDetailDrawer.vue'
import CredentialEditorDrawer from './credentials/CredentialEditorDrawer.vue'
import RotateCredentialDialog from './credentials/RotateCredentialDialog.vue'
import {
  authMethodInfo, categoryInfo, categoryOrder, credentialHealth, credentialPrincipal, environmentInfo,
  credentialSecretLabel, normalizeCredential, targetInfo, usageBreakdown
} from './credentials/credentialModel'
import { credentialAuthProtocol, credentialExpiryPresentation } from './credentials/credentialPresentation'

const route = useRoute()
const router = useRouter()
const loading = ref(false)
const detailLoading = ref(false)
const submitting = ref(false)
const rotating = ref(false)
const testing = ref(false)
const credentials = ref<CredentialRecord[]>([])
const activeCategory = ref('all')
const viewportWidth = ref(typeof window === 'undefined' ? 1440 : window.innerWidth)
const detailVisible = ref(false)
const editorVisible = ref(false)
const rotateVisible = ref(false)
const selectedCredential = ref<CredentialRecord | null>(null)
const editingCredential = ref<CredentialRecord | null>(null)
const rotatingCredential = ref<CredentialRecord | null>(null)
const detailInitialTab = ref('overview')
const createPreset = reactive({ targetType: '', protocol: '', purpose: '' })
const filters = reactive({ keyword: '', targetType: '', authMethod: '', health: '', usage: '' })
const pagination = reactive({ page: 1, pageSize: 20 })

const normalizeListResponse = (response: unknown) => {
  if (Array.isArray(response)) return { list: response, total: response.length }
  const record = (response || {}) as Record<string, any>
  const list = Array.isArray(record.list) ? record.list : Array.isArray(record.items) ? record.items : []
  return { list, total: Number(record.total) || list.length }
}

const loadCatalog = async () => {
  loading.value = true
  try {
    const pageSize = 100
    const firstResponse = await getCredentialCenterList({ page: 1, pageSize })
    const first = normalizeListResponse(firstResponse)
    let rows = [...first.list]
    const pageCount = Math.ceil(first.total / pageSize)
    if (pageCount > 1) {
      const remaining = await Promise.all(
        Array.from({ length: pageCount - 1 }, (_, index) => getCredentialCenterList({ page: index + 2, pageSize }))
      )
      rows = rows.concat(...remaining.map(item => normalizeListResponse(item).list))
    }
    const unique = new Map<number, CredentialRecord>()
    rows.map(item => normalizeCredential(item)).forEach(item => unique.set(item.id, item))
    credentials.value = Array.from(unique.values())
    if (selectedCredential.value) {
      const fresh = unique.get(selectedCredential.value.id)
      if (fresh) selectedCredential.value = { ...selectedCredential.value, ...fresh }
    }
  } finally {
    loading.value = false
  }
}

const isAttention = (credential: CredentialRecord) => {
  const key = credentialHealth(credential).key
  return ['failed', 'expired', 'expiring', 'missing'].includes(key) || credential.category === 'legacy'
}

const stats = computed(() => ({
  total: credentials.value.length,
  inUse: credentials.value.filter(item => item.totalUsage > 0).length,
  attention: credentials.value.filter(isAttention).length,
  unused: credentials.value.filter(item => item.totalUsage === 0).length
}))

const summaryCards = computed(() => [
  { key: 'total', label: '凭据总数', value: stats.value.total, hint: '全部目录', tone: 'primary', active: !filters.health && !filters.usage },
  { key: 'inUse', label: '使用中', value: stats.value.inUse, hint: '存在真实引用', tone: 'success', active: filters.usage === 'in-use' },
  { key: 'attention', label: '需要处理', value: stats.value.attention, hint: '风险与待分类', tone: 'warning', active: filters.health === 'attention' },
  { key: 'unused', label: '未使用', value: stats.value.unused, hint: '可复核清理', tone: 'neutral', active: filters.usage === 'unused' }
])

const riskSummary = computed(() => {
  const critical = credentials.value.filter(item => ['failed', 'expired', 'missing'].includes(credentialHealth(item).key)).length
  const expiring = credentials.value.filter(item => credentialHealth(item).key === 'expiring').length
  const legacy = credentials.value.filter(item => item.category === 'legacy').length
  return { critical, expiring, legacy, total: stats.value.attention }
})

const categoryTabs = computed(() => categoryOrder.map(key => ({
  key,
  label: categoryInfo(key).shortLabel || categoryInfo(key).label,
  count: key === 'all' ? credentials.value.length : credentials.value.filter(item => item.category === key).length
})))

const targetOptions = computed(() => {
  const keys = Array.from(new Set(credentials.value.map(item => item.targetType).filter(Boolean)))
  return keys.map(value => ({ value, label: targetInfo(value).label })).sort((a, b) => a.label.localeCompare(b.label, 'zh-CN'))
})

const authOptions = computed(() => {
  const keys = Array.from(new Set(credentials.value.map(item => item.authMethod).filter(Boolean)))
  return keys.map(value => ({ value, label: authMethodInfo(value).label })).sort((a, b) => a.label.localeCompare(b.label, 'zh-CN'))
})

const filteredCredentials = computed(() => {
  const keyword = filters.keyword.trim().toLowerCase()
  return credentials.value.filter(item => {
    if (activeCategory.value !== 'all' && item.category !== activeCategory.value) return false
    if (filters.targetType && item.targetType !== filters.targetType) return false
    if (filters.authMethod && item.authMethod !== filters.authMethod) return false
    if (filters.usage === 'in-use' && item.totalUsage === 0) return false
    if (filters.usage === 'unused' && item.totalUsage > 0) return false
    const healthKey = credentialHealth(item).key
    if (filters.health === 'attention' && !isAttention(item)) return false
    if (filters.health === 'critical' && !['failed', 'expired', 'missing'].includes(healthKey)) return false
    if (filters.health && !['attention', 'critical'].includes(filters.health) && healthKey !== filters.health) return false
    if (keyword) {
      const haystack = [item.name, item.username, item.domain, item.owner, item.tags, item.description, item.targetType].join(' ').toLowerCase()
      if (!haystack.includes(keyword)) return false
    }
    return true
  })
})

const pagedCredentials = computed(() => {
  const start = (pagination.page - 1) * pagination.pageSize
  return filteredCredentials.value.slice(start, start + pagination.pageSize)
})

const tableRows = computed(() => pagedCredentials.value.map(credential => ({
  ...credential,
  presentation: {
    authProtocol: credentialAuthProtocol(credential),
    health: credentialHealth(credential),
    healthHint: healthSubtext(credential),
    healthTooltip: healthTooltip(credential),
    expiry: credentialExpiryPresentation(credential)
  }
})))

const hasActiveFilters = computed(() => activeCategory.value !== 'all' || Object.values(filters).some(Boolean))
const showExpiry = computed(() => viewportWidth.value >= 1400)
const showUpdated = computed(() => viewportWidth.value >= 1640)

const switchCategory = (category: string) => { activeCategory.value = category; pagination.page = 1 }
const applyHealthFilter = (health: string) => { filters.health = health; pagination.page = 1 }
const applySummaryFilter = (key: string) => {
  filters.health = ''
  filters.usage = ''
  if (key === 'inUse') filters.usage = 'in-use'
  if (key === 'attention') filters.health = 'attention'
  if (key === 'unused') filters.usage = 'unused'
  pagination.page = 1
}

const resetFilters = () => {
  activeCategory.value = 'all'
  Object.assign(filters, { keyword: '', targetType: '', authMethod: '', health: '', usage: '' })
  pagination.page = 1
}

const openCreate = () => {
  editingCredential.value = null
  createPreset.targetType = ''
  createPreset.protocol = ''
  createPreset.purpose = ''
  editorVisible.value = true
}

const openEdit = (credential: CredentialRecord) => { editingCredential.value = credential; editorVisible.value = true }

const openDetail = async (credential: CredentialRecord, tab = 'overview') => {
  selectedCredential.value = credential
  detailInitialTab.value = tab
  detailVisible.value = true
  detailLoading.value = true
  try {
    const detail = await getCredentialCenterDetail(credential.id)
    selectedCredential.value = normalizeCredential({ ...credential, ...(detail as unknown as Record<string, any>) })
  } catch {
    // 兼容旧后端：列表数据仍可提供安全的基础详情。
  } finally {
    detailLoading.value = false
  }
}

const handleRowClick = (row: CredentialRecord) => openDetail(row)

const saveCredential = async (payload: CredentialPayload) => {
  submitting.value = true
  const editingId = editingCredential.value?.id
  try {
    if (editingId) {
      await updateCredentialRecord(editingId, payload)
      ElMessage.success('凭据已更新，原秘密未被读取')
    } else {
      await createCredentialRecord(payload)
      ElMessage.success('凭据已创建')
    }
    editorVisible.value = false
    await loadCatalog()
    if (editingId && detailVisible.value) {
      const row = credentials.value.find(item => item.id === editingId)
      if (row) await openDetail(row, detailInitialTab.value)
    }
  } finally {
    submitting.value = false
  }
}

const openRotate = (credential: CredentialRecord) => { rotatingCredential.value = credential; rotateVisible.value = true }

const submitRotation = async (payload: RotateCredentialPayload) => {
  if (!rotatingCredential.value) return
  rotating.value = true
  try {
    const credentialId = rotatingCredential.value.id
    await rotateCredentialSecret(credentialId, payload)
    rotateVisible.value = false
    ElMessage.success('秘密已轮换，建议执行完整性校验并在资源侧确认连通性')
    await loadCatalog()
    const row = credentials.value.find(item => item.id === credentialId)
    if (row && detailVisible.value) await openDetail(row, 'versions')
  } finally {
    rotating.value = false
  }
}

const testCredential = async (credential: CredentialRecord) => {
  testing.value = true
  try {
    await verifyCredentialIntegrity(credential.id)
    ElMessage.success('完整性校验完成；该操作不探测目标网络或账号可用性')
    await loadCatalog()
    const row = credentials.value.find(item => item.id === credential.id)
    if (row && detailVisible.value) await openDetail(row, 'validations')
  } finally {
    testing.value = false
  }
}

const deleteCredential = async (credential: CredentialRecord) => {
  if (credential.totalUsage > 0) {
    ElMessage.warning(`该凭据仍被 ${credential.totalUsage} 个资源引用，请先替换绑定`)
    return
  }
  try {
    await ElMessageBox.confirm(`删除“${credential.name}”后无法恢复，确认继续？`, '删除未使用凭据', {
      type: 'warning', confirmButtonText: '确认删除', cancelButtonText: '取消'
    })
    await deleteCredentialRecord(credential.id)
    detailVisible.value = false
    ElMessage.success('凭据已删除')
    await loadCatalog()
  } catch (error: any) {
    if (error === 'cancel' || error === 'close') return
    throw error
  }
}

const handleRowCommand = (command: string, credential: CredentialRecord) => {
  if (command === 'edit') openEdit(credential)
  else if (command === 'rotate') openRotate(credential)
  else if (command === 'test') testCredential(credential)
  else if (command === 'delete') deleteCredential(credential)
}

const openBinding = (binding: CredentialBinding) => {
  const resourceType = binding.resourceType.toLowerCase()
  if (resourceType === 'host') router.push({ name: 'AssetHostDetail', params: { id: binding.resourceId } })
  else if (resourceType.includes('database')) router.push({ name: 'AssetDatabases', query: { instanceId: String(binding.resourceId) } })
  else if (resourceType.includes('virtual')) router.push({ name: 'AssetVirtualization', query: { platformId: String(binding.resourceId) } })
  else ElMessage.info('该资源暂不支持从凭据中心直接跳转')
}

const healthSubtext = (credential: CredentialRecord) => {
  const key = credentialHealth(credential).key
  if (key === 'missing') return `请补充${credentialSecretLabel(credential.authMethod)}`
  if (key === 'failed') return '请校验或更新凭据'
  return ''
}

const healthTooltip = (credential: CredentialRecord) => {
  const verifiedAt = new Date(credential.lastVerifiedAt)
  const lastCheck = credential.lastVerifiedAt && Number.isFinite(verifiedAt.getTime())
    ? `最近校验：${verifiedAt.toLocaleString('zh-CN', { hour12: false })}`
    : '尚无校验时间记录'
  return `${credentialHealth(credential).label}；${lastCheck}。完整性校验不代表目标资源连接成功。`
}

const compactDateTime = (value: string) => value ? value.replace(/^(\d{4})-/, '').slice(0, 11) : '-'

const applyRouteIntent = () => {
  const create = String(route.query.create || '').toLowerCase()
  if (!['1', 'true', 'yes'].includes(create)) return
  editingCredential.value = null
  createPreset.targetType = String(route.query.targetType || '')
  createPreset.protocol = String(route.query.protocol || '')
  createPreset.purpose = String(route.query.purpose || '')
  editorVisible.value = true
}

const handleResize = () => { viewportWidth.value = window.innerWidth }

watch(
  () => [activeCategory.value, filters.keyword, filters.targetType, filters.authMethod, filters.health, filters.usage],
  () => { pagination.page = 1 }
)
watch(
  () => [pagination.pageSize, filteredCredentials.value.length],
  () => {
    const lastPage = Math.max(1, Math.ceil(filteredCredentials.value.length / pagination.pageSize))
    if (pagination.page > lastPage) pagination.page = lastPage
  }
)
watch(
  () => [route.query.create, route.query.targetType, route.query.protocol, route.query.purpose],
  applyRouteIntent
)

onMounted(async () => {
  window.addEventListener('resize', handleResize)
  await loadCatalog()
  applyRouteIntent()
})
onBeforeUnmount(() => window.removeEventListener('resize', handleResize))
</script>

<style scoped>
.credential-center {
  --credential-cell-text: var(--el-text-color-primary, #303133);
  --credential-cell-muted: var(--el-text-color-regular, #606266);
  --credential-cell-success: #15803d;
  --credential-cell-warning: #b45309;
  --credential-cell-danger: #b91c1c;
  display: flex;
  min-height: 100%;
  flex-direction: column;
  gap: 12px;
  color: #0f172a;
}

.credential-center > .asset-page-header { margin-bottom: 0; }

.catalog-card,
.risk-strip,
.summary-card {
  border: 1px solid #e5eaf1;
  background: #fff;
  box-shadow: 0 3px 14px rgba(15, 23, 42, 0.035);
}

.risk-strip,
.risk-chips,
.category-nav,
.category-scroll,
.credential-name-cell,
.name-copy > div,
.row-actions,
.catalog-footer {
  display: flex;
  align-items: center;
}

.risk-strip {
  min-height: 50px;
  gap: 10px;
  padding: 8px 14px;
  border-color: #fde7b0;
  border-radius: 9px;
  background: #fffaf0;
}

.risk-strip.is-healthy { border-color: #ccebd8; background: #f4fbf7; }

.risk-icon {
  display: flex;
  width: 30px;
  height: 30px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 8px;
  color: #b45309;
  background: #fef3c7;
}

.is-healthy .risk-icon { color: #15803d; background: #dcfce7; }
.risk-copy { min-width: 210px; flex: 1; }
.risk-copy strong, .risk-copy p { margin: 0; }
.risk-copy strong { color: #7c2d12; font-size: 13px; }
.risk-copy p { margin-top: 2px; color: #9a6a32; font-size: 11px; }
.is-healthy .risk-copy strong { color: #166534; }
.is-healthy .risk-copy p { color: #5c8069; }
.risk-chips { gap: 6px; }

.risk-chips button {
  padding: 4px 8px;
  border: 1px solid #fed7aa;
  border-radius: 999px;
  color: #9a3412;
  background: #fff;
  font-size: 12px;
  cursor: pointer;
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.summary-card {
  display: grid;
  grid-template-columns: 34px minmax(78px, auto) 1fr;
  min-height: 61px;
  align-items: center;
  gap: 9px;
  padding: 8px 12px;
  border-radius: 9px;
  color: inherit;
  text-align: left;
  cursor: pointer;
}

.summary-card:hover,
.summary-card.active { border-color: #93c5fd; background: #f8fbff; }
.summary-card.active { box-shadow: inset 0 0 0 1px rgba(37, 99, 235, 0.08); }

.summary-icon {
  display: flex;
  width: 34px;
  height: 34px;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  color: #2563eb;
  background: #dbeafe;
  font-size: 16px;
}

.summary-card.is-success .summary-icon { color: #15803d; background: #dcfce7; }
.summary-card.is-warning .summary-icon { color: #b45309; background: #fef3c7; }
.summary-card.is-neutral .summary-icon { color: #64748b; background: #f1f5f9; }
.summary-copy strong, .summary-copy small { display: block; }
.summary-copy strong { font-size: 20px; line-height: 1; }
.summary-copy small { margin-top: 5px; color: #64748b; font-size: 12px; }
.summary-hint { justify-self: end; color: #94a3b8; font-size: 11px; }

.catalog-card {
  min-height: 0;
  flex: 1;
  overflow: hidden;
  border-radius: 10px;
}

.category-nav {
  min-height: 47px;
  justify-content: space-between;
  gap: 12px;
  padding: 0 14px;
  border-bottom: 1px solid #edf1f5;
}

.category-scroll { align-self: stretch; gap: 2px; overflow-x: auto; }

.category-scroll button {
  position: relative;
  display: flex;
  height: 100%;
  flex: 0 0 auto;
  align-items: center;
  gap: 6px;
  padding: 0 13px;
  border: 0;
  color: #64748b;
  background: transparent;
  font-size: 12px;
  cursor: pointer;
}

.category-scroll button::after {
  position: absolute;
  right: 12px;
  bottom: 0;
  left: 12px;
  height: 2px;
  border-radius: 2px 2px 0 0;
  background: transparent;
  content: '';
}

.category-scroll button.active { color: var(--el-text-color-primary); font-weight: 700; }
.category-scroll button.active::after { background: #d4af37; }

.category-scroll em {
  min-width: 20px;
  padding: 2px 5px;
  border-radius: 999px;
  background: #f1f5f9;
  font-size: 11px;
  font-style: normal;
  text-align: center;
}

.category-scroll button.active em { color: #1d4ed8; background: #dbeafe; }
.catalog-total { flex: 0 0 auto; color: #94a3b8; font-size: 11px; }

.credential-table :deep(.clickable-row) { cursor: pointer; }
.credential-name-cell { min-width: 0; gap: 10px; }

.credential-avatar {
  display: flex;
  width: 34px;
  height: 34px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  color: #2563eb;
  background: #dbeafe;
  font-size: 15px;
}

.credential-avatar.is-database { color: #059669; background: #d1fae5; }
.credential-avatar.is-middleware { color: #d97706; background: #fef3c7; }
.credential-avatar.is-platform { color: #7c3aed; background: #ede9fe; }
.credential-avatar.is-legacy { color: #64748b; background: #f1f5f9; }
.name-copy { min-width: 0; }

.name-copy > button {
  display: block;
  max-width: 205px;
  padding: 0;
  overflow: hidden;
  border: 0;
  color: #172033;
  background: transparent;
  font-size: 13px;
  font-weight: 700;
  text-align: left;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}

.name-copy > button:hover { color: #2563eb; }
.name-copy > div { gap: 5px; margin-top: 5px; }

.name-copy :deep(.el-tag) { height: 24px; padding: 0 7px; font-size: 12px; }
.legacy-note { color: #b45309; font-size: 12px; }

.principal-cell strong,
.principal-cell span,
.usage-cell button,
.usage-cell span { display: block; }

.principal-cell strong {
  max-width: 145px;
  overflow: hidden;
  color: #334155;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.principal-cell span,
.usage-cell span {
  margin-top: 4px;
  overflow: hidden;
  color: #94a3b8;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.auth-cell {
  display: flex;
  align-items: baseline;
  gap: 6px;
  color: var(--credential-cell-text);
  font-size: 13px;
  line-height: 22px;
  white-space: nowrap;
}

.auth-separator, .auth-protocol { color: var(--credential-cell-muted); }
.auth-protocol { font-size: 12px; }

.usage-cell button {
  padding: 0;
  border: 0;
  color: #2563eb;
  background: transparent;
  font-size: 13px;
  font-weight: 700;
  cursor: pointer;
}

.usage-cell.empty button { color: #64748b; }
.usage-cell span { max-width: 145px; }
.health-cell { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; }

.health-indicator, .expiry-value {
  display: inline-flex;
  align-items: center;
  min-height: 24px;
  gap: 6px;
  padding: 0;
  border: 0;
  border-radius: 3px;
  color: var(--credential-cell-text);
  background: transparent;
  font: inherit;
  font-size: 13px;
  font-weight: 400;
  line-height: 22px;
  white-space: nowrap;
  cursor: pointer;
}

.health-dot {
  width: 7px;
  height: 7px;
  margin: 0 3px;
  flex: 0 0 auto;
  border-radius: 50%;
  background: var(--credential-cell-muted);
}

.health-indicator.is-success .health-dot { background: var(--credential-cell-success); }
.health-indicator.is-warning { color: var(--credential-cell-warning); }
.health-indicator.is-danger { color: var(--credential-cell-danger); }
.health-symbol { flex: 0 0 auto; font-size: 13px; }
.health-hint { padding-left: 19px; color: var(--credential-cell-muted); font-size: 12px; line-height: 18px; }
.health-indicator:hover .health-label, .expiry-value:hover { text-decoration: underline; text-underline-offset: 3px; }
.health-indicator:focus-visible, .expiry-value:focus-visible {
  outline: 2px solid var(--el-color-primary);
  outline-offset: 3px;
}

.date-cell { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; font-variant-numeric: tabular-nums; }
.expiry-unset { color: var(--credential-cell-muted); font-size: 13px; line-height: 24px; }
.expiry-hint {
  font-size: 12px;
  line-height: 18px;
  white-space: nowrap;
}
.date-cell.is-warning .expiry-value, .date-cell.is-warning .expiry-hint { color: var(--credential-cell-warning); }
.date-cell.is-danger .expiry-value, .date-cell.is-danger .expiry-hint { color: var(--credential-cell-danger); }
.updated-time { color: #64748b; font-size: 12px; }
.row-actions { justify-content: flex-end; gap: 2px; padding-right: 10px; }
.row-actions :deep(.el-button) { min-height: 28px; padding: 4px 6px; font-size: 12px; }

.catalog-footer {
  min-height: 49px;
  justify-content: space-between;
  gap: 12px;
  padding: 7px 14px;
  border-top: 1px solid #edf1f5;
}

.catalog-footer > span { color: #94a3b8; font-size: 11px; }

@media (max-width: 1450px) {
  .summary-card { grid-template-columns: 32px minmax(68px, auto) 1fr; padding-right: 9px; }
  .summary-hint { font-size: 11px; }
}

@media (max-width: 1180px) {
  .keyword-input { grid-column: span 2; }
  .summary-hint, .risk-chips { display: none; }
}

@media (max-width: 900px) {
  .summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .keyword-input { grid-column: 1 / -1; }
  .risk-copy p, .catalog-total { display: none; }
}

@media (max-width: 620px) {
  .credential-center { gap: 8px; }
  .summary-grid { gap: 7px; }
  .summary-card { min-height: 56px; padding: 7px 9px; }
  .summary-copy strong { font-size: 17px; }
  .keyword-input { grid-column: auto; }
  .catalog-footer { justify-content: center; }
  .catalog-footer > span, .risk-strip > .el-button { display: none; }
}
</style>
