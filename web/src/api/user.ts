import request from '@/utils/request'

export interface UserDepartmentSummary {
  ID?: number
  id?: number
  name?: string
  deptName?: string
  code?: string
  parentId?: number
}

export interface UserRoleSummary {
  ID: number
  id?: number
  name: string
  code: string
  description?: string
  status: number
  userCount?: number
}

export interface UserPositionSummary {
  ID?: number
  id?: number
  postName: string
  postCode?: string
  postStatus?: number
}

export interface UserGovernanceItem {
  ID: number
  id?: number
  username: string
  realName?: string
  email?: string
  phone?: string
  avatar?: string
  status: number
  source?: 'local' | 'ldap' | string
  departmentId?: number
  department?: UserDepartmentSummary
  roles?: UserRoleSummary[]
  positions?: UserPositionSummary[]
  bio?: string
  lastLoginAt?: string | null
  CreatedAt?: string
  createdAt?: string
  isLocked?: boolean
  lockedUntil?: string
  remainingSeconds?: number
  mfaEnabled?: boolean
  isPlatformAdmin?: boolean
  personalHostGrantCount?: number
  personalMenuGrantCount?: number
}

export interface UserGovernanceFacets {
  total: number
  active: number
  disabled: number
  locked: number
  unassignedDept: number
  withoutRole: number
  mfaEnabled: number
  mfaUnenrolled: number
  inactive30d: number
  ldap: number
  mfaPolicyEnabled: boolean
  mfaPolicyEnforced: boolean
  passwordMinLength: number
}

export interface UserListQuery {
  page?: number
  pageSize?: number
  keyword?: string
  departmentId?: number | null
  deptScope?: '' | 'subtree' | 'direct' | 'unassigned'
  roleId?: number | null
  withoutRole?: boolean
  status?: '' | 'active' | 'disabled' | 'locked'
  source?: '' | 'local' | 'ldap'
  mfa?: '' | 'enabled' | 'disabled'
  inactive?: '' | '30d'
}

export interface UserListResponse {
  list: UserGovernanceItem[]
  total: number
  page: number
  pageSize: number
  facets?: UserGovernanceFacets
}

export function resolveUserId(user?: Partial<UserGovernanceItem> | null): number {
  if (!user) return 0
  return Number(user.ID || user.id || 0)
}

// 用户列表
export const getUserList = (params: UserListQuery) => {
  const cleaned: Record<string, unknown> = {}
  for (const [key, val] of Object.entries(params || {})) {
    if (val !== undefined && val !== null && val !== '' && val !== false) {
      cleaned[key] = val
    }
  }
  return request.get<UserListResponse>('/api/v1/users', { params: cleaned })
}

// 获取用户详情
export const getUser = (id: number) => {
  return request.get<UserGovernanceItem>(`/api/v1/users/${id}`)
}

// 创建用户
export const createUser = (data: Record<string, unknown>) => {
  return request.post<UserGovernanceItem>('/api/v1/users', data)
}

// 更新用户
export const updateUser = (id: number, data: Record<string, unknown>) => {
  return request.put<UserGovernanceItem>(`/api/v1/users/${id}`, data)
}

export const updateProfile = (data: { realName?: string; email?: string; phone?: string; bio?: string }) =>
  request.put('/api/v1/profile', data)

// 删除用户
export const deleteUser = (id: number) => {
  return request.delete(`/api/v1/users/${id}`)
}

// 分配用户角色
export const assignUserRoles = (id: number, roleIds: number[]) => {
  return request.post(`/api/v1/users/${id}/roles`, { roleIds })
}

// 分配用户岗位
export const assignUserPositions = (id: number, positionIds: number[]) => {
  return request.post(`/api/v1/users/${id}/positions`, { positionIds })
}

// 批量划归部门（departmentId = 0 表示设为未分配部门）
export const batchAssignUserDepartment = (userIds: number[], departmentId: number) => {
  return request.post('/api/v1/users/batch/department', { userIds, departmentId })
}

// 批量分配角色（mode: append 追加 | replace 覆盖）
export const batchAssignUserRoles = (userIds: number[], roleIds: number[], mode: 'append' | 'replace' = 'append') => {
  return request.post('/api/v1/users/batch/roles', { userIds, roleIds, mode })
}

// 批量更新启用/停用状态
export const batchUpdateUserStatus = (userIds: number[], status: 0 | 1) => {
  return request.post('/api/v1/users/batch/status', { userIds, status })
}

// 重置用户密码
export const resetUserPassword = (id: number, password: string) => {
  return request.put(`/api/v1/users/${id}/reset-password`, { password })
}

// 解锁用户
export const unlockUser = (id: number) => {
  return request.post(`/api/v1/users/${id}/unlock`)
}

// 修改自己的密码
export const changePassword = (oldPassword: string, newPassword: string) => {
  return request.put('/api/v1/profile/password', { oldPassword, newPassword })
}

export const revokeUserSessions = (id: number) => request.post(`/api/v1/users/${id}/revoke-sessions`)
export const resetUserMFA = (id: number) => request.post(`/api/v1/users/${id}/reset-mfa`)

export interface EffectivePermissionRow {
  resource: string
  scope?: string
  actions: string[]
  sources: string[]
}

export interface UserEffectivePermissions {
  userId: number
  username: string
  enabled: boolean
  platformAdmin: boolean
  databaseMode?: string
  kubernetesEnabled?: boolean
  menus: EffectivePermissionRow[]
  hosts: EffectivePermissionRow[]
  databases: EffectivePermissionRow[]
  kubernetes: EffectivePermissionRow[]
}

export const getUserEffectivePermissions = (id: number, signal?: AbortSignal) =>
  request.get<UserEffectivePermissions>(`/api/v1/users/${id}/effective-permissions`, { signal, skipErrorMessage: true })

export interface PersonalGrantHostSummary {
  id: number
  name: string
  ip: string
  groupId: number
  groupName?: string
}

export interface PersonalHostGrantItem {
  id: number
  userId: number
  scopeType: 'group' | 'hosts'
  assetGroupId: number
  assetGroupName?: string
  includeChildren: boolean
  hostIds: number[]
  hosts?: PersonalGrantHostSummary[]
  isAllHosts: boolean
  permissions: number
  expiresAt?: string | null
  isExpired: boolean
  remark: string
  createdAt?: string
}

export interface PersonalMenuGrantsInfo {
  menuIds: number[]
  roleMenuMap: Record<number, string[]>
  expiresAt?: string | null
  isExpired: boolean
  remark: string
}

export interface PersonalPermissionsOverview {
  hostGrants: PersonalHostGrantItem[]
  menuGrants: PersonalMenuGrantsInfo
}

export interface PersonalHostGrantUpsertPayload {
  scopeType: 'group' | 'hosts'
  assetGroupId: number
  includeChildren: boolean
  hostIds: number[]
  permissions: number
  expiresAt: string | null
  remark: string
}

export interface PersonalMenuGrantSavePayload {
  menuIds: number[]
  expiresAt: string | null
  remark: string
}

export const getUserPersonalPermissions = (userId: number) =>
  request.get<PersonalPermissionsOverview>(`/api/v1/users/${userId}/personal-permissions`)

export const createUserPersonalHostGrant = (userId: number, data: PersonalHostGrantUpsertPayload) =>
  request.post<PersonalHostGrantItem>(`/api/v1/users/${userId}/personal-permissions/hosts`, data)

export const updateUserPersonalHostGrant = (
  userId: number,
  grantId: number,
  data: PersonalHostGrantUpsertPayload
) => request.put<PersonalHostGrantItem>(`/api/v1/users/${userId}/personal-permissions/hosts/${grantId}`, data)

export const deleteUserPersonalHostGrant = (userId: number, grantId: number) =>
  request.delete(`/api/v1/users/${userId}/personal-permissions/hosts/${grantId}`)

export const saveUserPersonalMenuGrants = (userId: number, data: PersonalMenuGrantSavePayload) =>
  request.put(`/api/v1/users/${userId}/personal-permissions/menus`, data)

export const getPersonalGrantHostCandidates = (params?: {
  keyword?: string
  groupId?: number
  page?: number
  pageSize?: number
}) =>
  request.get<{ list: PersonalGrantHostSummary[]; total: number }>('/api/v1/users/host-candidates', {
    params,
  })

const UPPER = 'ABCDEFGHJKLMNPQRSTUVWXYZ'
const LOWER = 'abcdefghijkmnpqrstuvwxyz'
const DIGITS = '23456789'
const SYMBOLS = '!@#$%&*+-='

export function generateStrongPassword(minLength = 12): string {
  const length = Math.max(12, minLength)
  const all = UPPER + LOWER + DIGITS + SYMBOLS
  const randomInt = (max: number) => {
    if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
      const arr = new Uint32Array(1)
      crypto.getRandomValues(arr)
      return arr[0] % max
    }
    return Math.floor(Math.random() * max)
  }
  const chars = [
    UPPER[randomInt(UPPER.length)],
    LOWER[randomInt(LOWER.length)],
    DIGITS[randomInt(DIGITS.length)],
    SYMBOLS[randomInt(SYMBOLS.length)],
  ]
  while (chars.length < length) {
    chars.push(all[randomInt(all.length)])
  }
  for (let i = chars.length - 1; i > 0; i--) {
    const j = randomInt(i + 1)
    ;[chars[i], chars[j]] = [chars[j], chars[i]]
  }
  return chars.join('')
}

export interface PasswordStrengthInfo {
  score: 0 | 1 | 2 | 3
  label: string
  level: 'empty' | 'weak' | 'medium' | 'strong'
}

export function evaluatePasswordStrength(password: string, minLength = 6): PasswordStrengthInfo {
  if (!password) return { score: 0, label: '未填写', level: 'empty' }
  if (password.length < minLength) {
    return { score: 1, label: `不足 ${minLength} 位`, level: 'weak' }
  }
  let classes = 0
  if (/[a-z]/.test(password)) classes++
  if (/[A-Z]/.test(password)) classes++
  if (/\d/.test(password)) classes++
  if (/[^A-Za-z0-9]/.test(password)) classes++

  if (password.length >= Math.max(10, minLength) && classes >= 3) {
    return { score: 3, label: '高强度', level: 'strong' }
  }
  if (classes >= 2 && password.length >= Math.max(8, minLength)) {
    return { score: 2, label: '中等', level: 'medium' }
  }
  return { score: 1, label: '较弱', level: 'weak' }
}

export function formatRelativeLoginTime(iso?: string | null): { relative: string; exact: string; isStale: boolean } {
  if (!iso) return { relative: '从未登录', exact: '尚未产生登录记录', isStale: true }
  const date = new Date(iso)
  if (Number.isNaN(date.getTime()) || date.getFullYear() <= 1971) {
    return { relative: '从未登录', exact: '尚未产生登录记录', isStale: true }
  }
  const pad = (n: number) => String(n).padStart(2, '0')
  const exact = `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
  const diffMs = Date.now() - date.getTime()
  const diffMin = Math.floor(diffMs / 60000)
  const diffDays = Math.floor(diffMs / 86400000)
  const isStale = diffDays >= 30

  if (diffMin < 1) return { relative: '刚刚', exact, isStale: false }
  if (diffMin < 60) return { relative: `${diffMin} 分钟前`, exact, isStale: false }
  const diffHours = Math.floor(diffMin / 60)
  if (diffHours < 24) return { relative: `${diffHours} 小时前`, exact, isStale: false }
  if (diffDays < 30) return { relative: `${diffDays} 天前`, exact, isStale: false }
  return { relative: `${diffDays} 天前`, exact, isStale }
}
