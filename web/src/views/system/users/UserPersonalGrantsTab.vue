<template>
  <div v-loading="loading" class="upg-wrap">
    <div v-if="isPlatformAdmin" class="upg-admin-banner" role="note">
      <div class="upg-admin-title">该账号拥有启用的「超级管理员」角色</div>
      <div class="upg-admin-desc">
        超级管理员默认具备全平台所有主机资产、数据库、集群与功能权限，无需单独配置个人专属授权。
      </div>
    </div>

    <template v-else>
      <!-- 第一部分：个人主机与资产分组授权 -->
      <section class="upg-card" aria-label="个人主机与资产授权">
        <div class="upg-card-head">
          <div>
            <div class="upg-card-title-row">
              <h4 class="upg-card-title">个人主机与资产范围</h4>
              <span class="upg-count-pill">{{ activeHostGrantCount }} 条生效</span>
            </div>
            <p class="upg-card-desc">
              独立为该用户开放指定主机（支持跨分组搜索）或整个资产分组的操作权限，与所属角色权限自动合并。
            </p>
          </div>
          <el-button
            v-if="canManage"
            type="primary"
            plain
            size="small"
            :icon="Plus"
            @click="openHostDialog()"
          >
            添加主机授权
          </el-button>
        </div>

        <el-table
          :data="hostGrants"
          size="small"
          border
          class="upg-table"
          empty-text="尚未配置个人专属主机授权（当前仅继承所属角色的主机范围）"
        >
          <el-table-column label="授权范围" min-width="220">
            <template #default="{ row }">
              <div class="upg-scope-cell" :class="{ 'is-expired-row': row.isExpired }">
                <template v-if="row.scopeType === 'hosts'">
                  <div class="upg-scope-top">
                    <span class="upg-kind-tag is-hosts">指定主机</span>
                    <strong class="upg-scope-title">{{ formatDirectHostsTitle(row) }}</strong>
                  </div>
                  <div v-if="row.hosts?.length" class="upg-scope-sub" :title="formatDirectHostsDetail(row)">
                    {{ formatDirectHostsDetail(row) }}
                  </div>
                </template>
                <template v-else>
                  <div class="upg-scope-top">
                    <span class="upg-kind-tag is-group">资产分组</span>
                    <strong class="upg-scope-title">{{ row.assetGroupName || `分组 #${row.assetGroupId}` }}</strong>
                    <span v-if="row.includeChildren" class="upg-sub-tag">含子分组</span>
                  </div>
                  <div class="upg-scope-sub">
                    <template v-if="row.isAllHosts">覆盖组内全部主机（新增机器自动继承）</template>
                    <template v-else :title="formatDirectHostsDetail(row)">
                      限定组内 {{ row.hostIds?.length || 0 }} 台：{{ formatDirectHostsDetail(row) }}
                    </template>
                  </div>
                </template>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="操作权限" min-width="190">
            <template #default="{ row }">
              <div class="upg-perm-tags" :class="{ 'is-expired-row': row.isExpired }">
                <span
                  v-for="opt in hostPermOptions.filter(o => (row.permissions & o.value) > 0)"
                  :key="opt.value"
                  class="upg-perm-chip"
                  :class="`is-${opt.tone}`"
                >
                  {{ opt.label }}
                </span>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="有效期与说明" min-width="165">
            <template #default="{ row }">
              <div class="upg-meta-cell">
                <span v-if="row.isExpired" class="upg-exp-badge is-expired">
                  已过期 · {{ formatDateTime(row.expiresAt) }}
                </span>
                <span v-else-if="row.expiresAt" class="upg-exp-badge is-temp">
                  至 {{ formatDateTime(row.expiresAt) }}
                </span>
                <span v-else class="upg-exp-badge is-forever">永久有效</span>
                <div v-if="row.remark" class="upg-remark-text" :title="row.remark">
                  {{ row.remark }}
                </div>
              </div>
            </template>
          </el-table-column>

          <el-table-column v-if="canManage" label="操作" width="108" align="center">
            <template #default="{ row }">
              <button type="button" class="upg-link-btn" @click="openHostDialog(row)">编辑</button>
              <button type="button" class="upg-link-btn is-danger" @click="handleDeleteHostGrant(row)">删除</button>
            </template>
          </el-table-column>
        </el-table>
      </section>

      <!-- 第二部分：个人附加菜单与功能权限 -->
      <section class="upg-card" aria-label="个人附加功能权限">
        <div class="upg-card-head">
          <div>
            <div class="upg-card-title-row">
              <h4 class="upg-card-title">个人附加功能与按钮权限</h4>
              <span class="upg-count-pill">
                {{ selectedMenuIds.size }} 项附加
                <template v-if="menuExpired && selectedMenuIds.size > 0">（已过期）</template>
              </span>
            </div>
            <p class="upg-card-desc">
              灰色已勾选项由当前绑定角色自动提供；仅需勾选该用户相比同角色同事额外需要的功能页面或操作按钮。
            </p>
          </div>
          <div v-if="canManage" class="upg-head-actions">
            <el-button
              v-if="menuDirty"
              size="small"
              @click="resetMenuSelection"
            >
              还原
            </el-button>
            <el-button
              type="primary"
              size="small"
              :loading="savingMenus"
              :disabled="!menuDirty"
              @click="submitMenuGrants"
            >
              保存附加功能权限
            </el-button>
          </div>
        </div>

        <!-- 搜索 + 有效期设置栏 -->
        <div class="upg-menu-controls">
          <el-input
            v-model="menuKeyword"
            placeholder="搜索菜单、页面或按钮权限名称..."
            aria-label="搜索附加功能权限"
            clearable
            size="small"
            class="upg-menu-search"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>

          <div v-if="canManage" class="upg-menu-expiry">
            <span class="upg-ctrl-label">有效期：</span>
            <el-select
              v-model="menuExpiryPreset"
              size="small"
              style="width: 132px"
              @change="handleMenuExpiryPresetChange"
            >
              <el-option label="永久有效" value="forever" />
              <el-option label="24 小时" value="24h" />
              <el-option label="3 天" value="3d" />
              <el-option label="7 天" value="7d" />
              <el-option label="30 天" value="30d" />
              <el-option label="自定义到期" value="custom" />
            </el-select>
            <el-date-picker
              v-if="menuExpiryPreset === 'custom'"
              v-model="menuCustomExpiresAt"
              type="datetime"
              size="small"
              value-format="YYYY-MM-DDTHH:mm:ssZ"
              placeholder="选择到期时间"
              style="width: 182px"
              @change="markMenuMetaDirty"
            />
            <el-input
              v-model="menuRemark"
              size="small"
              placeholder="备注说明（选填）"
              style="width: 168px"
              @input="markMenuMetaDirty"
            />
          </div>
        </div>

        <!-- 左右模块化功能矩阵 -->
        <div v-if="visibleMenuModules.length" class="upg-menu-matrix">
          <nav class="upg-mod-rail" aria-label="功能模块切换">
            <button
              v-for="mod in visibleMenuModules"
              :key="mod.id"
              type="button"
              class="upg-mod-item"
              :class="{ 'is-active': activeModuleId === mod.id }"
              @click="activeModuleId = mod.id"
            >
              <span class="upg-mod-name">{{ mod.name }}</span>
              <span class="upg-mod-badges">
                <span v-if="moduleStats(mod).personal > 0" class="upg-mod-extra">
                  +{{ moduleStats(mod).personal }}
                </span>
                <span class="upg-mod-total">
                  {{ moduleStats(mod).effective }}/{{ moduleStats(mod).total }}
                </span>
              </span>
            </button>
          </nav>

          <div class="upg-mod-body">
            <template v-if="activeModule">
              <div class="upg-mod-top">
                <el-checkbox
                  :model-value="isMenuChecked(activeModule.id)"
                  :disabled="!canManage || isInheritedFromRole(activeModule.id)"
                  @change="(v: any) => toggleMenuNode(activeModule!, Boolean(v))"
                >
                  <span class="upg-node-title">{{ activeModule.name }}</span>
                </el-checkbox>
                <span v-if="isInheritedFromRole(activeModule.id)" class="upg-origin-tag is-role">
                  角色已含：{{ roleNamesForMenu(activeModule.id) }}
                </span>
                <span v-else-if="selectedMenuIds.has(activeModule.id)" class="upg-origin-tag is-personal">
                  个人附加
                </span>
              </div>

              <div v-if="activeModule.children.length === 0" class="upg-leaf-hint">
                该模块为独立一级页面，勾选上方复选框即可为该用户单独开放访问入口。
              </div>

              <div v-else class="upg-page-list">
                <div
                  v-for="page in filteredModulePages(activeModule)"
                  :key="page.id"
                  class="upg-page-box"
                >
                  <div class="upg-page-head">
                    <el-checkbox
                      :model-value="isMenuChecked(page.id)"
                      :disabled="!canManage || isInheritedFromRole(page.id)"
                      @change="(v: any) => toggleMenuNode(page, Boolean(v), [activeModule!.id])"
                    >
                      <span class="upg-page-title">{{ page.name }}</span>
                    </el-checkbox>
                    <div class="upg-page-tags">
                      <span v-if="isInheritedFromRole(page.id)" class="upg-origin-tag is-role">
                        角色已含：{{ roleNamesForMenu(page.id) }}
                      </span>
                      <span v-else-if="selectedMenuIds.has(page.id)" class="upg-origin-tag is-personal">
                        个人附加
                      </span>
                      <code v-if="page.code" class="upg-code">{{ page.code }}</code>
                    </div>
                  </div>

                  <div v-if="collectLeafActions(page).length" class="upg-action-grid">
                    <label
                      v-for="act in collectLeafActions(page)"
                      :key="act.id"
                      class="upg-action-item"
                      :class="{
                        'is-role-locked': isInheritedFromRole(act.id),
                        'is-personal-on': !isInheritedFromRole(act.id) && selectedMenuIds.has(act.id),
                      }"
                    >
                      <el-checkbox
                        :model-value="isMenuChecked(act.id)"
                        :disabled="!canManage || isInheritedFromRole(act.id)"
                        @change="(v: any) => toggleMenuNode(act, Boolean(v), [activeModule!.id, page.id])"
                      >
                        <span class="upg-action-name">{{ act.name }}</span>
                      </el-checkbox>
                      <span
                        v-if="isInheritedFromRole(act.id)"
                        class="upg-mini-role"
                        :title="`已由角色「${roleNamesForMenu(act.id)}」授予`"
                      >
                        角色已含
                      </span>
                      <span v-else-if="selectedMenuIds.has(act.id)" class="upg-mini-personal">
                        附加
                      </span>
                    </label>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </div>

        <el-empty
          v-else
          :image-size="64"
          :description="menuKeyword ? '未找到匹配的功能或按钮' : '暂无可配置的菜单权限'"
        />
      </section>
    </template>

    <!-- 添加 / 编辑个人主机授权弹窗 -->
    <el-dialog
      v-model="hostDialogVisible"
      :title="hostForm.id ? '编辑个人主机授权' : `添加个人主机授权 · ${username}`"
      width="min(720px, 95vw)"
      append-to-body
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form label-position="top" class="upg-dialog-form" @submit.prevent="submitHostGrant">
        <el-form-item label="授权方式">
          <el-radio-group v-model="hostForm.scopeType" @change="handleScopeTypeChange">
            <el-radio-button value="hosts">按具体主机（支持跨分组直接搜索）</el-radio-button>
            <el-radio-button value="group">按资产分组（组内新机自动继承）</el-radio-button>
          </el-radio-group>
        </el-form-item>

        <!-- 方式 1：跨分组直接搜索勾选主机 -->
        <template v-if="hostForm.scopeType === 'hosts'">
          <el-form-item label="搜索并勾选目标主机（可跨不同资产分组或未分组）" required>
            <el-select
              v-model="hostForm.hostIds"
              multiple
              filterable
              remote
              reserve-keyword
              :remote-method="searchHostCandidates"
              :loading="loadingCandidates"
              placeholder="输入 IP 地址、主机名称或分组名搜索..."
              style="width: 100%"
            >
              <el-option
                v-for="h in mergedHostCandidates"
                :key="h.id"
                :label="`${h.name} (${h.ip})`"
                :value="h.id"
              >
                <div class="upg-host-opt">
                  <span class="upg-host-opt-main">
                    <strong>{{ h.name }}</strong>
                    <code>{{ h.ip }}</code>
                  </span>
                  <span class="upg-host-opt-group">{{ h.groupName || '未分组' }}</span>
                </div>
              </el-option>
            </el-select>
          </el-form-item>
        </template>

        <!-- 方式 2：按资产分组授权 -->
        <template v-else>
          <el-row :gutter="14">
            <el-col :xs="24" :sm="15">
              <el-form-item label="选择资产分组" required>
                <el-tree-select
                  v-model="hostForm.assetGroupId"
                  :data="assetGroupTreeOptions"
                  check-strictly
                  filterable
                  :render-after-expand="false"
                  placeholder="请选择目标资产分组"
                  style="width: 100%"
                  @change="handleAssetGroupChange"
                />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :sm="9">
              <el-form-item label="子分组继承">
                <el-checkbox v-model="hostForm.includeChildren">
                  包含下级子分组内主机
                </el-checkbox>
              </el-form-item>
            </el-col>
          </el-row>

          <el-form-item label="组内覆盖范围">
            <el-radio-group v-model="groupHostMode" @change="handleGroupHostModeChange">
              <el-radio value="all">该分组下全部主机（推荐）</el-radio>
              <el-radio value="subset">仅限该分组内指定主机</el-radio>
            </el-radio-group>
          </el-form-item>

          <el-form-item v-if="groupHostMode === 'subset'" label="选择组内主机" required>
            <el-select
              v-model="hostForm.hostIds"
              multiple
              filterable
              :loading="loadingCandidates"
              placeholder="请选择组内主机"
              style="width: 100%"
            >
              <el-option
                v-for="h in groupHostCandidates"
                :key="h.id"
                :label="`${h.name} (${h.ip})`"
                :value="h.id"
              />
            </el-select>
          </el-form-item>
        </template>

        <!-- 操作权限位掩码 -->
        <el-form-item label="授予的主机操作权限" required>
          <div class="upg-preset-bar">
            <span class="upg-preset-label">快捷预设：</span>
            <el-button size="small" @click="applyHostPermPreset([1])">只读查看</el-button>
            <el-button size="small" @click="applyHostPermPreset([1, 8, 16, 32])">
              开发排障（查看+终端+文件+采集）
            </el-button>
            <el-button size="small" @click="applyHostPermPreset([1, 2, 4, 8, 16, 32, 64])">
              完全运维
            </el-button>
          </div>
          <el-checkbox-group v-model="hostForm.permList" class="upg-perm-grid">
            <el-checkbox
              v-for="opt in hostPermOptions"
              :key="opt.value"
              :value="opt.value"
              :disabled="opt.value === 1"
            >
              <span class="upg-perm-opt-name">{{ opt.label }}</span>
              <span class="upg-perm-opt-desc">{{ opt.desc }}</span>
            </el-checkbox>
          </el-checkbox-group>
        </el-form-item>

        <!-- 有效期与备注 -->
        <el-row :gutter="14">
          <el-col :xs="24" :sm="12">
            <el-form-item label="授权有效期">
              <el-select v-model="hostForm.expiryPreset" style="width: 100%" @change="handleHostExpiryPresetChange">
                <el-option label="永久有效" value="forever" />
                <el-option label="24 小时（临时排障）" value="24h" />
                <el-option label="3 天" value="3d" />
                <el-option label="7 天" value="7d" />
                <el-option label="30 天" value="30d" />
                <el-option label="自定义到期时间" value="custom" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col v-if="hostForm.expiryPreset === 'custom'" :xs="24" :sm="12">
            <el-form-item label="到期时间" required>
              <el-date-picker
                v-model="hostForm.customExpiresAt"
                type="datetime"
                value-format="YYYY-MM-DDTHH:mm:ssZ"
                placeholder="选择授权自动失效时间"
                style="width: 100%"
              />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="hostForm.expiryPreset === 'custom' ? 24 : 12">
            <el-form-item label="授权原因 / 备注">
              <el-input
                v-model="hostForm.remark"
                placeholder="选填，如：负责订单模块排障、借调珠海项目联调"
                maxlength="200"
              />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <template #footer>
        <el-button :disabled="savingHost" @click="hostDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="savingHost" @click="submitHostGrant">
          {{ hostForm.id ? '保存修改' : '确认添加' }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Search } from '@element-plus/icons-vue'
import { getGroupTree } from '@/api/assetGroup'
import { getMenuTree } from '@/api/menu'
import {
  createUserPersonalHostGrant,
  deleteUserPersonalHostGrant,
  getPersonalGrantHostCandidates,
  getUserPersonalPermissions,
  saveUserPersonalMenuGrants,
  updateUserPersonalHostGrant,
  type PersonalGrantHostSummary,
  type PersonalHostGrantItem,
} from '@/api/user'

interface MenuNode {
  id: number
  parentId: number
  name: string
  code: string
  path: string
  type: number
  status: number
  children: MenuNode[]
}

type ExpiryPreset = 'forever' | '24h' | '3d' | '7d' | '30d' | 'custom'

const hostPermOptions = [
  { value: 1, label: '查看', desc: '可见主机详情', tone: 'emerald' },
  { value: 8, label: '终端', desc: 'SSH 连接', tone: 'sky' },
  { value: 16, label: '文件', desc: '上传与下载', tone: 'indigo' },
  { value: 32, label: '采集', desc: '刷新指标', tone: 'cyan' },
  { value: 64, label: '桌面', desc: 'RDP 远程桌面', tone: 'violet' },
  { value: 2, label: '编辑', desc: '修改主机配置', tone: 'slate' },
  { value: 4, label: '删除', desc: '移除主机资产', tone: 'rose' },
] as const

const props = defineProps<{
  userId: number
  username: string
  isPlatformAdmin?: boolean
  canManage: boolean
}>()

const emit = defineEmits<{
  changed: []
}>()

const loading = ref(false)
const hostGrants = ref<PersonalHostGrantItem[]>([])
const roleMenuMap = ref<Record<number, string[]>>({})
const originalMenuIds = ref<number[]>([])
const selectedMenuIds = ref<Set<number>>(new Set())
const menuKeyword = ref('')
const menuExpiryPreset = ref<ExpiryPreset>('forever')
const menuCustomExpiresAt = ref<string | null>(null)
const menuRemark = ref('')
const menuExpired = ref(false)
const menuMetaDirty = ref(false)
const savingMenus = ref(false)

const menuModules = ref<MenuNode[]>([])
const activeModuleId = ref<number>(0)

// Host grant dialog state
const hostDialogVisible = ref(false)
const savingHost = ref(false)
const loadingCandidates = ref(false)
const assetGroupTreeOptions = ref<Array<{ value: number; label: string; children?: any[] }>>([])
const searchedCandidates = ref<PersonalGrantHostSummary[]>([])
const pinnedSelectedHosts = ref<PersonalGrantHostSummary[]>([])
const groupHostCandidates = ref<PersonalGrantHostSummary[]>([])
const groupHostMode = ref<'all' | 'subset'>('all')

const hostForm = reactive({
  id: 0,
  scopeType: 'hosts' as 'hosts' | 'group',
  assetGroupId: undefined as number | undefined,
  includeChildren: true,
  hostIds: [] as number[],
  permList: [1, 8, 16, 32] as number[],
  expiryPreset: 'forever' as ExpiryPreset,
  customExpiresAt: null as string | null,
  remark: '',
})

const activeHostGrantCount = computed(() => hostGrants.value.filter(g => !g.isExpired).length)

const mergedHostCandidates = computed(() => {
  const map = new Map<number, PersonalGrantHostSummary>()
  for (const h of pinnedSelectedHosts.value) map.set(h.id, h)
  for (const h of searchedCandidates.value) map.set(h.id, h)
  return Array.from(map.values())
})

const menuDirty = computed(() => {
  if (menuMetaDirty.value) return true
  if (selectedMenuIds.value.size !== originalMenuIds.value.length) return true
  return originalMenuIds.value.some(id => !selectedMenuIds.value.has(id))
})

function normalizeMenuTree(raw: any[]): MenuNode[] {
  if (!Array.isArray(raw)) return []
  const result: MenuNode[] = []
  for (const item of raw) {
    const id = Number(item.ID || item.id || 0)
    const code = String(item.code || '').trim()
    const path = String(item.path || '').trim()
    if (!id || item.status === 0) continue
    if (
      code.startsWith('platform:') ||
      code === 'asset_message_queues' ||
      code.startsWith('messagequeue:') ||
      path === '/asset/message-queues' ||
      path.startsWith('/asset/message-queues/')
    ) {
      continue
    }
    result.push({
      id,
      parentId: Number(item.parentId || 0),
      name: String(item.name || code || `#${id}`),
      code,
      path,
      type: Number(item.type || 2),
      status: Number(item.status ?? 1),
      children: normalizeMenuTree(item.children || []),
    })
  }
  return result
}

function nodeMatchesKeyword(node: MenuNode, kw: string): boolean {
  if (!kw) return true
  if (node.name.toLowerCase().includes(kw) || node.code.toLowerCase().includes(kw)) return true
  return node.children.some(c => nodeMatchesKeyword(c, kw))
}

const visibleMenuModules = computed(() => {
  const kw = menuKeyword.value.trim().toLowerCase()
  return menuModules.value.filter(m => nodeMatchesKeyword(m, kw))
})

const activeModule = computed(() => {
  const list = visibleMenuModules.value
  return list.find(m => m.id === activeModuleId.value) || list[0] || null
})

function filteredModulePages(mod: MenuNode): MenuNode[] {
  const kw = menuKeyword.value.trim().toLowerCase()
  if (!kw) return mod.children
  if (mod.name.toLowerCase().includes(kw)) return mod.children
  return mod.children.filter(c => nodeMatchesKeyword(c, kw))
}

function collectLeafActions(page: MenuNode): MenuNode[] {
  const out: MenuNode[] = []
  const walk = (nodes: MenuNode[]) => {
    for (const n of nodes) {
      out.push(n)
      if (n.children.length) walk(n.children)
    }
  }
  walk(page.children)
  return out
}

function collectSubtreeIds(node: MenuNode): number[] {
  const ids = [node.id]
  for (const c of node.children) ids.push(...collectSubtreeIds(c))
  return ids
}

function isInheritedFromRole(menuId: number): boolean {
  return Boolean(roleMenuMap.value[menuId]?.length)
}

function roleNamesForMenu(menuId: number): string {
  return (roleMenuMap.value[menuId] || []).join('、')
}

function isMenuChecked(menuId: number): boolean {
  return isInheritedFromRole(menuId) || selectedMenuIds.value.has(menuId)
}

function moduleStats(mod: MenuNode): { total: number; effective: number; personal: number } {
  const ids = collectSubtreeIds(mod)
  let effective = 0
  let personal = 0
  for (const id of ids) {
    const fromRole = isInheritedFromRole(id)
    const fromPersonal = selectedMenuIds.value.has(id)
    if (fromRole || fromPersonal) effective++
    if (!fromRole && fromPersonal) personal++
  }
  return { total: ids.length, effective, personal }
}

function toggleMenuNode(node: MenuNode, checked: boolean, ancestorIds: number[] = []) {
  const next = new Set(selectedMenuIds.value)
  if (checked) {
    if (!isInheritedFromRole(node.id)) next.add(node.id)
    // 自动补齐未被角色覆盖的上级页面/目录，确保勾选按钮后对应页面可正常打开
    for (const aid of ancestorIds) {
      if (!isInheritedFromRole(aid)) next.add(aid)
    }
  } else {
    for (const sid of collectSubtreeIds(node)) {
      next.delete(sid)
    }
  }
  selectedMenuIds.value = next
}

function handleMenuExpiryPresetChange() {
  menuMetaDirty.value = true
}

function markMenuMetaDirty() {
  menuMetaDirty.value = true
}

function computeExpiresAt(preset: ExpiryPreset, customIso: string | null): string | null {
  if (preset === 'forever') return null
  if (preset === 'custom') return customIso || null
  const hoursMap: Record<Exclude<ExpiryPreset, 'forever' | 'custom'>, number> = {
    '24h': 24,
    '3d': 72,
    '7d': 24 * 7,
    '30d': 24 * 30,
  }
  const d = new Date(Date.now() + hoursMap[preset] * 3600 * 1000)
  return d.toISOString()
}

async function loadAll() {
  if (!props.userId || props.isPlatformAdmin) return
  loading.value = true
  try {
    const [overview, rawMenus] = await Promise.all([
      getUserPersonalPermissions(props.userId),
      menuModules.value.length ? Promise.resolve(null) : getMenuTree(),
    ])
    if (rawMenus) {
      menuModules.value = normalizeMenuTree(Array.isArray(rawMenus) ? rawMenus : [])
      if (menuModules.value.length && !activeModuleId.value) {
        activeModuleId.value = menuModules.value[0].id
      }
    }
    hostGrants.value = overview?.hostGrants || []
    const mg = overview?.menuGrants
    const rMap: Record<number, string[]> = {}
    if (mg?.roleMenuMap) {
      for (const [k, v] of Object.entries(mg.roleMenuMap)) {
        rMap[Number(k)] = v
      }
    }
    roleMenuMap.value = rMap
    const cleanPersonalIds = (mg?.menuIds || []).filter(id => !rMap[id]?.length)
    originalMenuIds.value = [...cleanPersonalIds]
    selectedMenuIds.value = new Set(cleanPersonalIds)
    menuRemark.value = mg?.remark || ''
    menuExpired.value = Boolean(mg?.isExpired)
    if (mg?.expiresAt) {
      menuExpiryPreset.value = 'custom'
      menuCustomExpiresAt.value = mg.expiresAt
    } else {
      menuExpiryPreset.value = 'forever'
      menuCustomExpiresAt.value = null
    }
    menuMetaDirty.value = false
  } finally {
    loading.value = false
  }
}

function resetMenuSelection() {
  selectedMenuIds.value = new Set(originalMenuIds.value)
  menuMetaDirty.value = false
}

async function submitMenuGrants() {
  if (menuExpiryPreset.value === 'custom' && !menuCustomExpiresAt.value) {
    ElMessage.warning('请选择自定义到期时间')
    return
  }
  savingMenus.value = true
  try {
    await saveUserPersonalMenuGrants(props.userId, {
      menuIds: Array.from(selectedMenuIds.value),
      expiresAt: computeExpiresAt(menuExpiryPreset.value, menuCustomExpiresAt.value),
      remark: menuRemark.value.trim(),
    })
    ElMessage.success('个人附加功能权限已保存')
    await loadAll()
    emit('changed')
  } finally {
    savingMenus.value = false
  }
}

// Asset group & host candidate loading
async function ensureAssetGroupsLoaded() {
  if (assetGroupTreeOptions.value.length) return
  try {
    const tree = await getGroupTree()
    const convert = (nodes: any[]): Array<{ value: number; label: string; children?: any[] }> =>
      (nodes || []).map(n => ({
        value: Number(n.ID || n.id),
        label: n.name || `分组 #${n.ID || n.id}`,
        children: n.children?.length ? convert(n.children) : [],
      }))
    assetGroupTreeOptions.value = convert(Array.isArray(tree) ? tree : [])
  } catch {
    assetGroupTreeOptions.value = []
  }
}

async function searchHostCandidates(kw = '') {
  loadingCandidates.value = true
  try {
    const res = await getPersonalGrantHostCandidates({
      keyword: kw.trim() || undefined,
      page: 1,
      pageSize: 150,
    })
    searchedCandidates.value = res?.list || []
  } catch {
    searchedCandidates.value = []
  } finally {
    loadingCandidates.value = false
  }
}

async function loadGroupHostCandidates(groupId?: number) {
  if (!groupId) {
    groupHostCandidates.value = []
    return
  }
  loadingCandidates.value = true
  try {
    const res = await getPersonalGrantHostCandidates({
      groupId,
      page: 1,
      pageSize: 300,
    })
    groupHostCandidates.value = res?.list || []
  } catch {
    groupHostCandidates.value = []
  } finally {
    loadingCandidates.value = false
  }
}

function maskToList(mask: number): number[] {
  const list = hostPermOptions.filter(o => (mask & o.value) > 0).map(o => o.value)
  if (!list.includes(1)) list.unshift(1)
  return list
}

function listToMask(list: number[]): number {
  let mask = 1
  for (const v of list) mask |= v
  return mask
}

async function openHostDialog(row?: PersonalHostGrantItem) {
  await Promise.all([ensureAssetGroupsLoaded(), searchHostCandidates('')])
  if (row) {
    hostForm.id = row.id
    hostForm.scopeType = row.scopeType === 'group' ? 'group' : 'hosts'
    hostForm.assetGroupId = row.assetGroupId || undefined
    hostForm.includeChildren = Boolean(row.includeChildren)
    hostForm.hostIds = [...(row.hostIds || [])]
    hostForm.permList = maskToList(row.permissions)
    hostForm.remark = row.remark || ''
    pinnedSelectedHosts.value = row.hosts ? [...row.hosts] : []
    if (row.expiresAt) {
      hostForm.expiryPreset = 'custom'
      hostForm.customExpiresAt = row.expiresAt
    } else {
      hostForm.expiryPreset = 'forever'
      hostForm.customExpiresAt = null
    }
    if (hostForm.scopeType === 'group') {
      groupHostMode.value = row.hostIds?.length ? 'subset' : 'all'
      if (hostForm.assetGroupId) await loadGroupHostCandidates(hostForm.assetGroupId)
    }
  } else {
    hostForm.id = 0
    hostForm.scopeType = 'hosts'
    hostForm.assetGroupId = undefined
    hostForm.includeChildren = true
    hostForm.hostIds = []
    hostForm.permList = [1, 8, 16, 32]
    hostForm.expiryPreset = 'forever'
    hostForm.customExpiresAt = null
    hostForm.remark = ''
    groupHostMode.value = 'all'
    pinnedSelectedHosts.value = []
  }
  hostDialogVisible.value = true
}

function handleScopeTypeChange() {
  hostForm.hostIds = []
  groupHostMode.value = 'all'
}

function handleAssetGroupChange(gid?: number) {
  hostForm.hostIds = []
  if (groupHostMode.value === 'subset' && gid) {
    void loadGroupHostCandidates(gid)
  }
}

function handleGroupHostModeChange() {
  hostForm.hostIds = []
  if (groupHostMode.value === 'subset' && hostForm.assetGroupId) {
    void loadGroupHostCandidates(hostForm.assetGroupId)
  }
}

function handleHostExpiryPresetChange() {
  if (hostForm.expiryPreset !== 'custom') {
    hostForm.customExpiresAt = null
  }
}

function applyHostPermPreset(values: number[]) {
  hostForm.permList = maskToList(listToMask(values))
}

async function submitHostGrant() {
  if (hostForm.scopeType === 'hosts' && hostForm.hostIds.length === 0) {
    ElMessage.warning('请至少选择一台目标主机')
    return
  }
  if (hostForm.scopeType === 'group') {
    if (!hostForm.assetGroupId) {
      ElMessage.warning('请选择目标资产分组')
      return
    }
    if (groupHostMode.value === 'subset' && hostForm.hostIds.length === 0) {
      ElMessage.warning('请选择组内主机，或切换为「该分组下全部主机」')
      return
    }
  }
  if (hostForm.expiryPreset === 'custom' && !hostForm.customExpiresAt) {
    ElMessage.warning('请选择自定义到期时间')
    return
  }

  const payload = {
    scopeType: hostForm.scopeType,
    assetGroupId: hostForm.scopeType === 'group' ? Number(hostForm.assetGroupId) : 0,
    includeChildren: hostForm.scopeType === 'group' ? hostForm.includeChildren : false,
    hostIds:
      hostForm.scopeType === 'hosts' || groupHostMode.value === 'subset'
        ? hostForm.hostIds
        : [],
    permissions: listToMask(hostForm.permList),
    expiresAt: computeExpiresAt(hostForm.expiryPreset, hostForm.customExpiresAt),
    remark: hostForm.remark.trim(),
  }

  savingHost.value = true
  try {
    if (hostForm.id) {
      await updateUserPersonalHostGrant(props.userId, hostForm.id, payload)
      ElMessage.success('个人主机授权已更新')
    } else {
      await createUserPersonalHostGrant(props.userId, payload)
      ElMessage.success('已添加个人主机授权')
    }
    hostDialogVisible.value = false
    await loadAll()
    emit('changed')
  } finally {
    savingHost.value = false
  }
}

async function handleDeleteHostGrant(row: PersonalHostGrantItem) {
  const label =
    row.scopeType === 'hosts'
      ? formatDirectHostsTitle(row)
      : row.assetGroupName || `分组 #${row.assetGroupId}`
  try {
    await ElMessageBox.confirm(`确认移除对「${label}」的个人专属主机授权？`, '移除个人授权', {
      type: 'warning',
    })
  } catch {
    return
  }
  await deleteUserPersonalHostGrant(props.userId, row.id)
  ElMessage.success('个人主机授权已移除')
  await loadAll()
  emit('changed')
}

function formatDirectHostsTitle(row: PersonalHostGrantItem): string {
  const hosts = row.hosts || []
  const count = row.hostIds?.length || hosts.length
  if (hosts.length === 0) return `已选 ${count} 台主机`
  const first = `${hosts[0].name} (${hosts[0].ip})`
  return count > 1 ? `${first} 等 ${count} 台` : first
}

function formatDirectHostsDetail(row: PersonalHostGrantItem): string {
  const hosts = row.hosts || []
  if (!hosts.length) return (row.hostIds || []).map(id => `#${id}`).join('、')
  return hosts.map(h => `${h.name} (${h.ip})`).join('、')
}

function formatDateTime(raw?: string | null): string {
  if (!raw) return ''
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

watch(
  () => [props.userId, props.isPlatformAdmin],
  () => {
    void loadAll()
  },
  { immediate: true }
)

defineExpose({
  reload: loadAll,
})
</script>

<style scoped>
.upg-wrap {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.upg-admin-banner {
  padding: 14px 16px;
  border-radius: 10px;
  background: #eef2ff;
  border: 1px solid #c7d2fe;
  color: #3730a3;
}

.upg-admin-title {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 4px;
}

.upg-admin-desc {
  font-size: 12.5px;
  color: #4338ca;
  line-height: 1.5;
}

.upg-card {
  padding: 16px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.upg-card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 14px;
}

.upg-card-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.upg-card-title {
  margin: 0;
  font-size: 14.5px;
  font-weight: 600;
  color: #0f172a;
}

.upg-count-pill {
  padding: 1px 8px;
  border-radius: 999px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
  font-size: 11.5px;
  font-weight: 600;
}

.upg-card-desc {
  margin: 4px 0 0;
  font-size: 12.5px;
  color: #64748b;
  line-height: 1.45;
}

.upg-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.upg-scope-cell.is-expired-row,
.upg-perm-tags.is-expired-row {
  opacity: 0.55;
}

.upg-scope-top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.upg-kind-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
}

.upg-kind-tag.is-hosts {
  background: #ecfeff;
  border: 1px solid #a5f3fc;
  color: #0e7490;
}

.upg-kind-tag.is-group {
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
}

.upg-sub-tag {
  padding: 0 5px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11px;
}

.upg-scope-title {
  font-size: 13px;
  color: #0f172a;
}

.upg-scope-sub {
  margin-top: 3px;
  font-size: 11.5px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.upg-perm-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.upg-perm-chip {
  padding: 1px 7px;
  border-radius: 5px;
  font-size: 11.5px;
  font-weight: 500;
  background: #f1f5f9;
  color: #334155;
}

.upg-perm-chip.is-emerald {
  background: #ecfdf5;
  color: #047857;
}

.upg-perm-chip.is-sky {
  background: #eff6ff;
  color: #1d4ed8;
}

.upg-perm-chip.is-indigo {
  background: #eef2ff;
  color: #4338ca;
}

.upg-perm-chip.is-cyan {
  background: #ecfeff;
  color: #0e7490;
}

.upg-perm-chip.is-violet {
  background: #f5f3ff;
  color: #6d28d9;
}

.upg-perm-chip.is-rose {
  background: #fef2f2;
  color: #b91c1c;
}

.upg-meta-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.upg-exp-badge {
  display: inline-block;
  align-self: flex-start;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
}

.upg-exp-badge.is-forever {
  background: #f1f5f9;
  color: #475569;
}

.upg-exp-badge.is-temp {
  background: #eff6ff;
  color: #1d4ed8;
}

.upg-exp-badge.is-expired {
  background: #fef2f2;
  color: #b91c1c;
}

.upg-remark-text {
  font-size: 11.5px;
  color: #64748b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.upg-link-btn {
  appearance: none;
  border: 0;
  background: transparent;
  color: #2563eb;
  font-size: 12.5px;
  font-weight: 500;
  padding: 2px 6px;
  border-radius: 4px;
  cursor: pointer;
}

.upg-link-btn:hover {
  background: #eff6ff;
}

.upg-link-btn.is-danger {
  color: #dc2626;
}

.upg-link-btn.is-danger:hover {
  background: #fef2f2;
}

/* 附加功能矩阵 */
.upg-menu-controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.upg-menu-search {
  width: 240px;
}

.upg-menu-expiry {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.upg-ctrl-label {
  font-size: 12px;
  color: #64748b;
}

.upg-menu-matrix {
  display: flex;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  min-height: 300px;
  max-height: 440px;
  overflow: hidden;
}

.upg-mod-rail {
  width: 176px;
  flex-shrink: 0;
  border-right: 1px solid #e2e8f0;
  background: #f8fafc;
  overflow-y: auto;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.upg-mod-item {
  appearance: none;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #334155;
  padding: 7px 9px;
  font-size: 12.5px;
  text-align: left;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.upg-mod-item:hover {
  background: #f1f5f9;
}

.upg-mod-item.is-active {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.upg-mod-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.upg-mod-badges {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.upg-mod-extra {
  padding: 0 5px;
  border-radius: 999px;
  background: #ecfeff;
  border: 1px solid #a5f3fc;
  color: #0e7490;
  font-size: 10.5px;
  font-weight: 600;
}

.upg-mod-total {
  font-size: 11px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.upg-mod-body {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: 12px 14px;
  background: #ffffff;
}

.upg-mod-top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid #f1f5f9;
}

.upg-node-title {
  font-size: 13.5px;
  font-weight: 600;
  color: #0f172a;
}

.upg-origin-tag {
  padding: 1px 7px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 500;
}

.upg-origin-tag.is-role {
  background: #f1f5f9;
  color: #64748b;
}

.upg-origin-tag.is-personal {
  background: #ecfeff;
  border: 1px solid #a5f3fc;
  color: #0e7490;
}

.upg-leaf-hint {
  font-size: 12.5px;
  color: #64748b;
}

.upg-page-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.upg-page-box {
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid #f1f5f9;
  background: #fafbfc;
}

.upg-page-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px;
}

.upg-page-title {
  font-size: 13px;
  font-weight: 600;
  color: #1e293b;
}

.upg-page-tags {
  display: flex;
  align-items: center;
  gap: 6px;
}

.upg-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
  color: #94a3b8;
}

.upg-action-grid {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px dashed #e2e8f0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(185px, 1fr));
  gap: 6px;
}

.upg-action-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 4px 8px;
  border-radius: 6px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
}

.upg-action-item.is-role-locked {
  background: #f8fafc;
  border-color: #f1f5f9;
}

.upg-action-item.is-personal-on {
  background: #ecfeff;
  border-color: #a5f3fc;
}

.upg-action-name {
  font-size: 12px;
  color: #334155;
}

.upg-mini-role {
  font-size: 10.5px;
  color: #94a3b8;
  flex-shrink: 0;
}

.upg-mini-personal {
  font-size: 10.5px;
  font-weight: 600;
  color: #0e7490;
  flex-shrink: 0;
}

/* 弹窗内部 */
.upg-host-opt {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.upg-host-opt-main {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.upg-host-opt-main code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: #64748b;
}

.upg-host-opt-group {
  font-size: 11.5px;
  color: #64748b;
  background: #f1f5f9;
  padding: 1px 6px;
  border-radius: 4px;
}

.upg-preset-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 10px;
}

.upg-preset-label {
  font-size: 12px;
  color: #64748b;
}

.upg-perm-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 8px;
  width: 100%;
}

.upg-perm-opt-name {
  font-weight: 600;
  color: #0f172a;
  margin-right: 6px;
}

.upg-perm-opt-desc {
  font-size: 11.5px;
  color: #64748b;
}
</style>
