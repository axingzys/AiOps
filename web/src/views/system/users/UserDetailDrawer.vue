<template>
  <el-drawer
    v-model="visible"
    :title="drawerTitle"
    :size="'min(100%, 880px)'"
    destroy-on-close
    class="udd-drawer"
  >
    <div v-if="currentUser" v-loading="loadingDetail" class="udd-wrap">
      <!-- 顶部身份摘要头 -->
      <section class="udd-identity-card">
        <div class="udd-identity-left">
          <div
            class="udd-avatar"
            :class="currentUser.isPlatformAdmin ? 'is-admin' : avatarToneClass(currentUser)"
          >
            <img v-if="currentUser.avatar" :src="currentUser.avatar" :alt="currentUser.username" />
            <span v-else>{{ avatarInitial(currentUser) }}</span>
          </div>
          <div class="udd-identity-meta">
            <div class="udd-name-row">
              <h3 class="udd-display-name">{{ currentUser.realName || currentUser.username }}</h3>
              <span class="udd-username">@{{ currentUser.username }}</span>
              <span v-if="currentUser.isPlatformAdmin" class="udd-pill is-admin">超级管理员</span>
              <span v-if="currentUser.source === 'ldap'" class="udd-pill is-ldap">LDAP 目录</span>
              <span v-if="isSelf" class="udd-pill is-self">当前登录</span>
            </div>
            <div class="udd-status-row">
              <span v-if="currentUser.isLocked" class="udd-status-badge is-locked">
                登录锁定中{{ currentUser.remainingSeconds ? ` · 剩 ${Math.ceil(currentUser.remainingSeconds / 60)} 分钟` : '' }}
              </span>
              <span v-else class="udd-status-badge" :class="currentUser.status === 1 ? 'is-active' : 'is-disabled'">
                {{ currentUser.status === 1 ? '账号启用中' : '账号已停用' }}
              </span>
              <span class="udd-status-badge" :class="currentUser.mfaEnabled ? 'is-mfa-on' : 'is-mfa-off'">
                {{ currentUser.mfaEnabled ? 'MFA 已绑定' : 'MFA 未绑定' }}
              </span>
              <span class="udd-meta-dot">·</span>
              <span class="udd-last-login">最近登录：{{ loginTimeInfo.relative }}</span>
            </div>
          </div>
        </div>

        <div class="udd-identity-actions">
          <el-button v-if="canManageUsers" size="small" :icon="Edit" @click="emit('edit', currentUser)">
            编辑资料
          </el-button>
          <el-button
            v-if="canAdministerUsers && currentUser.isLocked"
            size="small"
            type="warning"
            :icon="Unlock"
            @click="emit('unlock', currentUser)"
          >
            立即解锁
          </el-button>
          <el-button
            v-if="canAdministerUsers && currentUser.source !== 'ldap'"
            size="small"
            :icon="Key"
            @click="emit('reset-password', currentUser)"
          >
            重置密码
          </el-button>
          <el-button
            v-if="canManageUsers && !isSelf"
            size="small"
            :type="currentUser.status === 1 ? 'danger' : 'success'"
            plain
            @click="emit('toggle-status', currentUser)"
          >
            {{ currentUser.status === 1 ? '停用账号' : '启用账号' }}
          </el-button>
        </div>
      </section>

      <!-- 四域工作台页签 -->
      <el-tabs v-model="activeTab" class="udd-tabs">
        <!-- Tab 1: 概览与组织 -->
        <el-tab-pane label="概览与组织" name="overview">
          <div class="udd-grid">
            <div class="udd-panel">
              <div class="udd-panel-title">账号基础信息</div>
              <dl class="udd-kv-list">
                <div class="udd-kv">
                  <dt>登录用户名</dt>
                  <dd class="udd-mono">{{ currentUser.username }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>真实姓名</dt>
                  <dd>{{ currentUser.realName || '未填写' }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>电子邮箱</dt>
                  <dd class="udd-mono">{{ currentUser.email || '未填写' }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>手机号码</dt>
                  <dd class="udd-mono">{{ currentUser.phone || '未填写' }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>账号来源</dt>
                  <dd>{{ currentUser.source === 'ldap' ? 'LDAP 外部目录同步' : '平台本地创建' }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>创建时间</dt>
                  <dd class="udd-mono">{{ formatDateTime(currentUser.CreatedAt || currentUser.createdAt) }}</dd>
                </div>
                <div class="udd-kv">
                  <dt>最后登录</dt>
                  <dd class="udd-mono">{{ loginTimeInfo.exact }}</dd>
                </div>
                <div class="udd-kv is-full">
                  <dt>备注简介</dt>
                  <dd>{{ currentUser.bio || '暂无备注说明' }}</dd>
                </div>
              </dl>
            </div>

            <div class="udd-panel">
              <div class="udd-panel-title">组织归属与角色授权</div>
              <div class="udd-org-block">
                <div class="udd-org-label">所属部门</div>
                <div class="udd-org-val">
                  <span v-if="departmentLabel" class="udd-dept-tag">{{ departmentLabel }}</span>
                  <span v-else class="udd-empty-inline">未分配部门</span>
                </div>
              </div>

              <div class="udd-org-block">
                <div class="udd-org-label">所属岗位</div>
                <div v-if="currentUser.positions?.length" class="udd-tag-wrap">
                  <span v-for="pos in currentUser.positions" :key="pos.ID || pos.id" class="udd-pos-tag">
                    {{ pos.postName }}
                  </span>
                </div>
                <div v-else class="udd-empty-inline">未分配岗位</div>
              </div>

              <div class="udd-org-block">
                <div class="udd-org-head">
                  <span class="udd-org-label">拥有角色 ({{ currentUser.roles?.length || 0 }})</span>
                  <div class="udd-org-links">
                    <button
                      v-if="!currentUser.isPlatformAdmin && canManageUsers"
                      type="button"
                      class="udd-gold-link"
                      @click="activeTab = 'personal'"
                    >
                      个人专属授权
                    </button>
                    <button
                      v-if="canViewPermissions"
                      type="button"
                      class="udd-gold-link"
                      @click="activeTab = 'permissions'"
                    >
                      查看合并生效权限
                    </button>
                  </div>
                </div>
                <div v-if="currentUser.roles?.length" class="udd-role-cards">
                  <div
                    v-for="role in currentUser.roles"
                    :key="role.ID || role.id"
                    class="udd-role-item"
                    :class="{
                      'is-clickable': canOpenRolesPage,
                      'is-admin-role': role.code === 'admin',
                    }"
                    @click="canOpenRolesPage && emit('jump-role', Number(role.ID || role.id))"
                  >
                    <div class="udd-role-main">
                      <strong>{{ role.name }}</strong>
                      <code class="udd-role-code">{{ role.code }}</code>
                      <span v-if="role.status === 0" class="udd-status-badge is-disabled">已停用</span>
                    </div>
                    <span v-if="canOpenRolesPage" class="udd-role-jump">角色配置</span>
                  </div>
                </div>
                <div v-else class="udd-warn-box">
                  该账号尚未分配任何角色，登录后将无法访问受控业务菜单与资产。
                </div>
              </div>
            </div>
          </div>
        </el-tab-pane>

        <!-- Tab 2: 个人专属授权（主机范围 + 附加功能权限） -->
        <el-tab-pane label="个人专属授权" name="personal" lazy>
          <UserPersonalGrantsTab
            :user-id="resolveUserId(currentUser)"
            :username="currentUser.username"
            :is-platform-admin="currentUser.isPlatformAdmin"
            :can-manage="canManageUsers"
            @changed="handlePersonalGrantsChanged"
          />
        </el-tab-pane>

        <!-- Tab 3: 安全与会话管控 -->
        <el-tab-pane label="安全与会话管控" name="security">
          <div class="udd-security-list">
            <div class="udd-sec-card">
              <div class="udd-sec-info">
                <div class="udd-sec-title">活跃登录会话与远程连接</div>
                <div class="udd-sec-desc">
                  递增账号会话令牌版本，使该用户所有已签发的浏览器登录态立即失效，并主动断开正在进行的终端或远程桌面会话。
                </div>
              </div>
              <el-button
                v-if="canAdministerUsers"
                type="warning"
                plain
                @click="emit('revoke-sessions', currentUser)"
              >
                结束登录会话
              </el-button>
            </div>

            <div class="udd-sec-card">
              <div class="udd-sec-info">
                <div class="udd-sec-title">
                  两步验证 (TOTP MFA)
                  <span class="udd-status-badge" :class="currentUser.mfaEnabled ? 'is-mfa-on' : 'is-mfa-off'" style="margin-left: 8px">
                    {{ currentUser.mfaEnabled ? '已启用' : '未绑定' }}
                  </span>
                </div>
                <div class="udd-sec-desc">
                  <template v-if="mfaPolicyEnforced">
                    平台当前开启了<strong>全局强制两步验证</strong>，未绑定用户在下次密码校验通过后必须完成验证器绑定。
                  </template>
                  <template v-else-if="mfaPolicyEnabled">
                    平台已启用两步验证支持。若用户更换手机或遗失验证器，可在此重置两步验证并清除信任设备。
                  </template>
                  <template v-else>
                    平台当前未开启全局强制两步验证；重置操作将清空该账号已绑定的密钥与信任设备记录。
                  </template>
                </div>
              </div>
              <el-button
                v-if="canAdministerUsers"
                plain
                @click="emit('reset-mfa', currentUser)"
              >
                重置两步验证
              </el-button>
            </div>

            <div class="udd-sec-card">
              <div class="udd-sec-info">
                <div class="udd-sec-title">
                  登录防爆破锁定状态
                  <span class="udd-status-badge" :class="currentUser.isLocked ? 'is-locked' : 'is-active'" style="margin-left: 8px">
                    {{ currentUser.isLocked ? '当前已锁定' : '正常' }}
                  </span>
                </div>
                <div class="udd-sec-desc">
                  {{
                    currentUser.isLocked
                      ? `连续登录失败触发保护策略，预计剩余 ${Math.max(1, Math.ceil((currentUser.remainingSeconds || 60) / 60))} 分钟自动解锁，也可手动立即解除。`
                      : '该账号当前无登录失败锁定记录。'
                  }}
                </div>
              </div>
              <el-button
                v-if="canAdministerUsers"
                :disabled="!currentUser.isLocked"
                type="warning"
                @click="emit('unlock', currentUser)"
              >
                解除锁定
              </el-button>
            </div>

            <div class="udd-sec-card">
              <div class="udd-sec-info">
                <div class="udd-sec-title">参照此账号快速开户</div>
                <div class="udd-sec-desc">
                  入职同组新同事时，一键复用当前用户的所属部门、岗位和角色配置打开新建窗口。
                </div>
              </div>
              <el-button
                v-if="canManageUsers"
                plain
                @click="emit('clone-user', currentUser)"
              >
                参照此用户新建
              </el-button>
            </div>
          </div>
        </el-tab-pane>

        <!-- Tab 3: 生效权限及来源 -->
        <el-tab-pane v-if="canViewPermissions" label="生效权限透视" name="permissions" lazy>
          <div v-loading="permLoading" class="udd-perm-pane">
            <el-alert v-if="permError" :title="permError" type="error" :closable="false" show-icon />
            <template v-else-if="permSnapshot">
              <el-alert
                v-if="!permSnapshot.enabled"
                title="该账号当前处于停用状态，所有菜单与资源授权均不生效。"
                type="info"
                show-icon
                :closable="false"
                style="margin-bottom: 12px"
              />
              <template v-else>
                <div class="udd-perm-toolbar">
                  <div class="udd-perm-domains" role="tablist" aria-label="权限域切换">
                    <button
                      v-for="d in permDomains"
                      :key="d.key"
                      type="button"
                      class="udd-perm-domain-btn"
                      :class="{ 'is-active': activePermDomain === d.key }"
                      @click="activePermDomain = d.key"
                    >
                      <span>{{ d.title }}</span>
                      <span class="udd-perm-count">{{ (permSnapshot[d.key] || []).length }}</span>
                    </button>
                  </div>
                  <el-input
                    v-model="permFilter"
                    clearable
                    size="small"
                    placeholder="过滤资源、动作或授权角色来源..."
                    style="width: 250px"
                  >
                    <template #prefix><el-icon><Search /></el-icon></template>
                  </el-input>
                </div>

                <el-table
                  :data="pagedPermRows"
                  size="small"
                  border
                  :empty-text="permFilter ? '没有匹配的权限条目' : '该域下暂无生效权限'"
                >
                  <el-table-column label="受控资源" min-width="180">
                    <template #default="{ row }">
                      <strong class="udd-res-name">{{ row.resource }}</strong>
                      <div v-if="row.scope" class="udd-res-scope">{{ row.scope }}</div>
                    </template>
                  </el-table-column>
                  <el-table-column label="允许动作" min-width="220">
                    <template #default="{ row }">
                      <div class="udd-tag-wrap">
                        <span v-for="act in row.actions" :key="act" class="udd-source-chip">
                          {{ act }}
                        </span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="授权来源" min-width="160">
                    <template #default="{ row }">
                      <div class="udd-sources">
                        <span v-for="src in row.sources" :key="src" class="udd-source-chip">{{ src }}</span>
                      </div>
                    </template>
                  </el-table-column>
                </el-table>

                <el-pagination
                  v-if="filteredPermRows.length > permPageSize"
                  v-model:current-page="permPage"
                  :page-size="permPageSize"
                  :total="filteredPermRows.length"
                  layout="total, prev, pager, next"
                  size="small"
                  style="margin-top: 12px; justify-content: flex-end"
                />
              </template>
            </template>
          </div>
        </el-tab-pane>

        <!-- Tab 4: 近期登录与操作审计轨迹 -->
        <el-tab-pane label="登录与操作轨迹" name="audit" lazy>
          <div v-loading="auditLoading" class="udd-audit-pane">
            <div class="udd-audit-block">
              <div class="udd-audit-head">
                <span class="udd-panel-title" style="margin: 0">近期登录记录</span>
                <button type="button" class="udd-gold-link" @click="loadAuditLogs">刷新记录</button>
              </div>
              <el-alert
                v-if="loginLogsForbidden"
                title="当前账号未开启「登录日志」菜单权限，无法读取该用户的历史登录明细。"
                type="info"
                :closable="false"
                show-icon
              />
              <el-table v-else :data="loginLogs" size="small" border empty-text="暂无登录审计记录">
                <el-table-column prop="loginTime" label="登录时间" width="165" />
                <el-table-column label="结果" width="84" align="center">
                  <template #default="{ row }">
                    <span class="udd-status-badge" :class="row.loginStatus === 'success' ? 'is-active' : 'is-disabled'">
                      {{ row.loginStatus === 'success' ? '成功' : '失败' }}
                    </span>
                  </template>
                </el-table-column>
                <el-table-column prop="loginType" label="方式" width="85" />
                <el-table-column prop="ip" label="来源 IP" width="135" />
                <el-table-column label="地点 / 失败原因" min-width="160" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span v-if="row.loginStatus !== 'success' && row.failReason" class="udd-fail-reason">
                      {{ row.failReason }}
                    </span>
                    <span v-else>{{ row.location || '-' }}</span>
                  </template>
                </el-table-column>
              </el-table>
            </div>

            <div class="udd-audit-block">
              <div class="udd-audit-head">
                <span class="udd-panel-title" style="margin: 0">近期平台操作审计</span>
              </div>
              <el-alert
                v-if="opLogsForbidden"
                title="当前账号未开启「操作日志」菜单权限，无法读取该用户的历史操作明细。"
                type="info"
                :closable="false"
                show-icon
              />
              <el-table v-else :data="operationLogs" size="small" border empty-text="暂无平台操作记录">
                <el-table-column prop="createdAt" label="操作时间" width="165" />
                <el-table-column prop="module" label="模块" width="110" show-overflow-tooltip />
                <el-table-column prop="action" label="动作" width="90" />
                <el-table-column label="请求路径 / 描述" min-width="200" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span>{{ row.description || `${row.method || ''} ${row.path || ''}` }}</span>
                  </template>
                </el-table-column>
                <el-table-column prop="ip" label="来源 IP" width="130" />
              </el-table>
            </div>
          </div>
        </el-tab-pane>
      </el-tabs>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Edit, Key, Search, Unlock } from '@element-plus/icons-vue'
import request from '@/utils/request'
import {
  formatRelativeLoginTime,
  getUser,
  getUserEffectivePermissions,
  resolveUserId,
  type UserEffectivePermissions,
  type UserGovernanceItem,
} from '@/api/user'

import UserPersonalGrantsTab from './UserPersonalGrantsTab.vue'

export type UserDrawerTab = 'overview' | 'personal' | 'security' | 'permissions' | 'audit'

const visible = defineModel<boolean>({ required: true })

const props = defineProps<{
  user: UserGovernanceItem | null
  initialTab?: UserDrawerTab
  currentUserId: number
  canManageUsers: boolean
  canAdministerUsers: boolean
  canViewPermissions: boolean
  canOpenRolesPage: boolean
  canReadLoginLogs: boolean
  canReadOperationLogs: boolean
  mfaPolicyEnabled?: boolean
  mfaPolicyEnforced?: boolean
}>()

const emit = defineEmits<{
  edit: [user: UserGovernanceItem]
  unlock: [user: UserGovernanceItem]
  'reset-password': [user: UserGovernanceItem]
  'toggle-status': [user: UserGovernanceItem]
  'revoke-sessions': [user: UserGovernanceItem]
  'reset-mfa': [user: UserGovernanceItem]
  'clone-user': [user: UserGovernanceItem]
  'jump-role': [roleId: number]
  'personal-grants-changed': []
}>()

const detailUser = ref<UserGovernanceItem | null>(null)
const loadingDetail = ref(false)
const activeTab = ref<UserDrawerTab>('overview')

const currentUser = computed(() => detailUser.value || props.user)
const isSelf = computed(() => resolveUserId(currentUser.value) === props.currentUserId)
const drawerTitle = computed(() =>
  currentUser.value ? `用户详情工作台 · ${currentUser.value.realName || currentUser.value.username}` : '用户详情'
)
const loginTimeInfo = computed(() => formatRelativeLoginTime(currentUser.value?.lastLoginAt))
const departmentLabel = computed(
  () => currentUser.value?.department?.deptName || currentUser.value?.department?.name || ''
)

function avatarInitial(u: UserGovernanceItem): string {
  const src = (u.realName || u.username || '?').trim()
  return src.slice(0, 1).toUpperCase()
}

function avatarToneClass(u: UserGovernanceItem): string {
  const seed = u.username || String(resolveUserId(u))
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) | 0
  }
  const idx = Math.abs(hash) % 5
  return `is-tone-${idx}`
}

function formatDateTime(raw?: string): string {
  if (!raw) return '-'
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return raw
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function refreshDetail() {
  const uid = resolveUserId(props.user)
  if (!uid) return
  loadingDetail.value = true
  try {
    const fresh = await getUser(uid)
    if (fresh) detailUser.value = fresh
  } catch {
    // fallback to passed row snapshot
  } finally {
    loadingDetail.value = false
  }
}

// Permissions Inspector state
const permDomains = [
  { key: 'menus', title: '菜单与动作' },
  { key: 'hosts', title: '主机资产' },
  { key: 'databases', title: '数据库' },
  { key: 'kubernetes', title: 'Kubernetes' },
] as const
const activePermDomain = ref<(typeof permDomains)[number]['key']>('menus')
const permSnapshot = ref<UserEffectivePermissions>()
const permLoading = ref(false)
const permError = ref('')
const permFilter = ref('')
const permPage = ref(1)
const permPageSize = 15
let permAbort: AbortController | undefined

const filteredPermRows = computed(() => {
  const rows = permSnapshot.value?.[activePermDomain.value] ?? []
  const kw = permFilter.value.trim().toLowerCase()
  if (!kw) return rows
  return rows.filter(r =>
    [r.resource, r.scope ?? '', ...r.actions, ...r.sources].some(t => t.toLowerCase().includes(kw))
  )
})

const pagedPermRows = computed(() =>
  filteredPermRows.value.slice((permPage.value - 1) * permPageSize, permPage.value * permPageSize)
)

watch([activePermDomain, permFilter], () => {
  permPage.value = 1
})

async function loadPermissions() {
  const uid = resolveUserId(currentUser.value)
  if (!uid || !props.canViewPermissions) return
  permAbort?.abort()
  permAbort = new AbortController()
  const sig = permAbort.signal
  permLoading.value = true
  permError.value = ''
  try {
    const data = await getUserEffectivePermissions(uid, sig)
    if (!sig.aborted) permSnapshot.value = data
  } catch (err: any) {
    if (!sig.aborted) permError.value = err?.message || '读取生效权限失败'
  } finally {
    if (!sig.aborted) permLoading.value = false
  }
}

// Audit Logs state
const auditLoading = ref(false)
const loginLogs = ref<any[]>([])
const operationLogs = ref<any[]>([])
const loginLogsForbidden = ref(false)
const opLogsForbidden = ref(false)

async function loadAuditLogs() {
  const username = currentUser.value?.username
  if (!username) return
  auditLoading.value = true
  loginLogs.value = []
  operationLogs.value = []

  const tasks: Promise<void>[] = []
  if (props.canReadLoginLogs) {
    loginLogsForbidden.value = false
    tasks.push(
      request
        .get<any>('/api/v1/audit/login-logs', {
          params: { page: 1, pageSize: 8, username },
          skipErrorMessage: true,
        })
        .then(res => {
          loginLogs.value = (res?.list || []).filter((item: any) => item.username === username)
        })
        .catch(() => {
          loginLogsForbidden.value = true
        })
    )
  } else {
    loginLogsForbidden.value = true
  }

  if (props.canReadOperationLogs) {
    opLogsForbidden.value = false
    tasks.push(
      request
        .get<any>('/api/v1/audit/operation-logs', {
          params: { page: 1, pageSize: 8, username },
          skipErrorMessage: true,
        })
        .then(res => {
          operationLogs.value = (res?.list || []).filter((item: any) => item.username === username)
        })
        .catch(() => {
          opLogsForbidden.value = true
        })
    )
  } else {
    opLogsForbidden.value = true
  }

  await Promise.all(tasks)
  auditLoading.value = false
}

function handlePersonalGrantsChanged() {
  permSnapshot.value = undefined
  void refreshDetail()
  emit('personal-grants-changed')
}

watch(
  [visible, () => resolveUserId(props.user)],
  ([open]) => {
    if (!open || !props.user) {
      permAbort?.abort()
      return
    }
    detailUser.value = props.user
    activeTab.value = props.initialTab || 'overview'
    permSnapshot.value = undefined
    permFilter.value = ''
    activePermDomain.value = 'menus'
    void refreshDetail()
    if (activeTab.value === 'permissions') void loadPermissions()
    if (activeTab.value === 'audit') void loadAuditLogs()
  },
  { immediate: true }
)

watch(activeTab, tab => {
  if (!visible.value) return
  if (tab === 'permissions' && !permSnapshot.value && !permLoading.value) {
    void loadPermissions()
  } else if (tab === 'audit') {
    void loadAuditLogs()
  }
})

defineExpose({
  refreshDetail,
})
</script>

<style scoped>
.udd-wrap {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.udd-identity-card {
  padding: 16px 18px;
  border-radius: 10px;
  background: linear-gradient(180deg, #f8fafc 0%, #ffffff 100%);
  border: 1px solid #e2e8f0;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 14px;
}

.udd-identity-left {
  display: flex;
  align-items: center;
  gap: 14px;
  min-width: 0;
}

.udd-avatar {
  width: 48px;
  height: 48px;
  border-radius: 12px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
  font-size: 19px;
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  overflow: hidden;
}

.udd-avatar.is-tone-0 {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #1d4ed8;
}

.udd-avatar.is-tone-1 {
  background: #ecfeff;
  border-color: #a5f3fc;
  color: #0e7490;
}

.udd-avatar.is-tone-2 {
  background: #ecfdf5;
  border-color: #a7f3d0;
  color: #047857;
}

.udd-avatar.is-tone-3 {
  background: #f1f5f9;
  border-color: #cbd5e1;
  color: #334155;
}

.udd-avatar.is-tone-4 {
  background: #f5f3ff;
  border-color: #ddd6fe;
  color: #6d28d9;
}

.udd-avatar.is-admin {
  background: linear-gradient(145deg, #eef2ff 0%, #e0e7ff 100%);
  border: 1px solid #c7d2fe;
  color: #3730a3;
  font-weight: 700;
}

.udd-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.udd-name-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.udd-display-name {
  margin: 0;
  font-size: 17px;
  font-weight: 600;
  color: #0f172a;
}

.udd-username {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  color: #64748b;
}

.udd-pill {
  padding: 1px 7px;
  border-radius: 5px;
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
}

.udd-pill.is-admin {
  background: #eef2ff;
  color: #4338ca;
  border: 1px solid #c7d2fe;
}

.udd-pill.is-ldap {
  background: #f1f5f9;
  border: 1px solid #cbd5e1;
  color: #475569;
}

.udd-pill.is-self {
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1d4ed8;
}

.udd-status-row {
  margin-top: 6px;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 12.5px;
}

.udd-status-badge {
  padding: 1px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 500;
}

.udd-status-badge.is-active {
  background: #ecfdf5;
  color: #047857;
}

.udd-status-badge.is-disabled {
  background: #fef2f2;
  color: #b91c1c;
}

.udd-status-badge.is-locked {
  background: #fffbeb;
  color: #b45309;
}

.udd-status-badge.is-mfa-on {
  background: #f0fdf4;
  color: #15803d;
}

.udd-status-badge.is-mfa-off {
  background: #f1f5f9;
  color: #64748b;
}

.udd-meta-dot {
  color: #cbd5e1;
}

.udd-last-login {
  color: #64748b;
  font-variant-numeric: tabular-nums;
}

.udd-identity-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.udd-identity-actions .el-button + .el-button {
  margin-left: 0;
}

.udd-tabs :deep(.el-tabs__item.is-active) {
  color: #2563eb;
  font-weight: 600;
}

.udd-tabs :deep(.el-tabs__item:hover) {
  color: #2563eb;
}

.udd-tabs :deep(.el-tabs__active-bar) {
  background-color: #2563eb;
}

.udd-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
  gap: 14px;
}

.udd-panel {
  padding: 16px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #fff;
}

.udd-panel-title {
  margin-bottom: 12px;
  font-size: 14px;
  font-weight: 600;
  color: #0f172a;
}

.udd-kv-list {
  margin: 0;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.udd-kv {
  margin: 0;
}

.udd-kv.is-full {
  grid-column: 1 / -1;
}

.udd-kv dt {
  font-size: 12px;
  color: #64748b;
  margin-bottom: 3px;
}

.udd-kv dd {
  margin: 0;
  font-size: 13px;
  color: #0f172a;
  word-break: break-all;
}

.udd-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-variant-numeric: tabular-nums;
}

.udd-org-block + .udd-org-block {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px solid #f1f5f9;
}

.udd-org-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}

.udd-org-links {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.udd-org-label {
  font-size: 12px;
  color: #64748b;
  margin-bottom: 6px;
}

.udd-org-head .udd-org-label {
  margin-bottom: 0;
}

.udd-dept-tag {
  display: inline-block;
  padding: 3px 10px;
  border-radius: 6px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  color: #334155;
  font-size: 13px;
  font-weight: 500;
}

.udd-pos-tag {
  padding: 2px 8px;
  border-radius: 5px;
  background: #f1f5f9;
  color: #334155;
  font-size: 12px;
}

.udd-empty-inline {
  font-size: 12.5px;
  color: #94a3b8;
}

.udd-role-cards {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.udd-role-item {
  padding: 9px 12px;
  border-radius: 8px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.udd-role-item.is-clickable {
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.udd-role-item.is-clickable:hover {
  border-color: #93c5fd;
  background: #eff6ff;
}

.udd-role-item.is-admin-role {
  background: #eef2ff;
  border-color: #c7d2fe;
}

.udd-role-item.is-admin-role .udd-role-main {
  color: #3730a3;
}

.udd-role-item.is-admin-role .udd-role-code {
  color: #4f46e5;
}

.udd-role-item.is-admin-role .udd-role-jump {
  color: #4338ca;
}

.udd-role-item.is-admin-role.is-clickable:hover {
  background: #e0e7ff;
  border-color: #a5b4fc;
}

.udd-gold-link {
  appearance: none;
  border: 0;
  padding: 2px 6px;
  border-radius: 5px;
  background: transparent;
  color: #2563eb;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s ease;
}

.udd-gold-link:hover {
  background: #eff6ff;
  color: #1d4ed8;
}

.udd-role-main {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13px;
  color: #0f172a;
}

.udd-role-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #64748b;
}

.udd-role-jump {
  font-size: 12px;
  color: #2563eb;
  white-space: nowrap;
}

.udd-warn-box {
  padding: 10px 12px;
  border-radius: 8px;
  background: #fffbeb;
  border: 1px solid #fde68a;
  color: #92400e;
  font-size: 12.5px;
  line-height: 1.5;
}

.udd-security-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.udd-sec-card {
  padding: 14px 16px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #fff;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.udd-sec-title {
  font-size: 14px;
  font-weight: 600;
  color: #0f172a;
  display: flex;
  align-items: center;
}

.udd-sec-desc {
  margin-top: 4px;
  font-size: 12.5px;
  color: #64748b;
  line-height: 1.5;
}

.udd-perm-toolbar {
  margin-bottom: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.udd-perm-domains {
  display: inline-flex;
  padding: 3px;
  border-radius: 8px;
  background: #f1f5f9;
  gap: 3px;
}

.udd-perm-domain-btn {
  appearance: none;
  border: 0;
  border-radius: 6px;
  background: transparent;
  padding: 5px 10px;
  font-size: 12.5px;
  color: #475569;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.udd-perm-domain-btn.is-active {
  background: #fff;
  color: #0f172a;
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.udd-perm-count {
  padding: 0 5px;
  border-radius: 8px;
  background: rgba(15, 23, 42, 0.06);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.udd-res-name {
  font-size: 13px;
  color: #0f172a;
}

.udd-res-scope {
  margin-top: 2px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #64748b;
}

.udd-tag-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.udd-sources {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.udd-source-chip {
  padding: 1px 7px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #475569;
  font-size: 11.5px;
}

.udd-audit-pane {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.udd-audit-head {
  margin-bottom: 10px;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.udd-fail-reason {
  color: #dc2626;
}
</style>
