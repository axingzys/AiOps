import request from '@/utils/request'

export type MemberScope = 'cluster' | 'namespace'
export interface MemberPolicyRule { apiGroups?: string[]; resources?: string[]; verbs: string[]; resourceNames?: string[]; nonResourceURLs?: string[] }
export interface MemberRole { name: string; displayName: string; description: string; scope: MemberScope; scopes: MemberScope[]; sensitive: boolean; rules: MemberPolicyRule[] }
export interface PlatformMember { id: number; username: string; realName: string; email?: string }
export interface MemberGrant {
  id: number; clusterId: number; userId: number; username: string; realName: string
  roleName: string; roleNamespace: string; roleType: string; scope: MemberScope
  createdAt: string; legacy: boolean; warning?: string; recommendedRoleName?: string
  userStatus?: number; bindingKind?: string; state?: string
  sourceRoleId?: number; source?: 'user_direct' | 'platform_role'; platformRoleName?: string
}
export interface GrantRequest { clusterId: number; userId: number; roleName: string; scope: MemberScope; namespaces: string[] }
export interface GrantResult { results: Array<{ namespace: string; success: boolean; error?: string; bindingId?: number }>; succeeded: number; failed: number }
export interface MemberMigrationPreview { binding: MemberGrant; recommendedRoleName: string; recommendedRole?: MemberRole; currentRules?: MemberPolicyRule[]; warning: string }
export interface CurrentClusterAccess {
  clusterId: number; userId: number; platformAdmin: boolean; credentialReady: boolean; allNamespaces: boolean
  namespaces: string[]; clusterActions: string[]; namespaceActions: Record<string, string[]>
  namespaceRules?: Record<string, MemberPolicyRule[]>
  grants: Array<{ id: number; roleName: string; roleNamespace: string; roleType: string; scope: MemberScope; legacy: boolean }>
  warnings: string[]
}
export type ResourceAccessSnapshot = CurrentClusterAccess
const base = '/api/v1/plugins/kubernetes'
export const listMemberGrants = (clusterId: number) => request<MemberGrant[]>({ url: `${base}/clusters/${clusterId}/members`, skipErrorMessage: true })
export const searchPlatformMembers = (keyword = '', page = 1, pageSize = 50) => request<{ items: PlatformMember[]; total: number }>({ url: `${base}/members/users`, params: { keyword, page, pageSize }, skipErrorMessage: true })
export const listMemberRoles = () => request<MemberRole[]>({ url: `${base}/members/roles`, skipErrorMessage: true })
export const createMemberGrant = (data: GrantRequest) => request<GrantResult>({ url: `${base}/members/grants`, method: 'post', data, skipErrorMessage: true })
export const revokeMemberGrant = (clusterId: number, bindingId: number) => request<void>({ url: `${base}/members/grants/${bindingId}`, method: 'delete', params: { clusterId }, skipErrorMessage: true })
export const previewMemberMigration = (clusterId: number, bindingId: number) => request<MemberMigrationPreview>({ url: `${base}/members/grants/${bindingId}/migration-preview`, params: { clusterId }, skipErrorMessage: true })
export const getCurrentClusterAccess = (clusterId: number, namespace?: string) => request<CurrentClusterAccess>({ url: `${base}/clusters/${clusterId}/access`, params: namespace ? { namespace } : undefined, skipErrorMessage: true })
export const memberAccessError = (error: any) => error?.response?.data?.message || error?.message || '请求失败，请重试'

export interface PlatformRoleOption { id: number; name: string; code: string }
export interface PlatformRoleTemplate { id: number; sourceRoleId: number; platformRoleName: string; platformRoleStatus: number; roleName: string; roleNamespace: string }
export interface PlatformRoleTemplateRequest { sourceRoleId: number; roleName: string; scope: MemberScope; namespaces: string[] }
const clusterRoleTemplates = (clusterId: number) => `${base}/clusters/${clusterId}/platform-role-templates`
export const listPlatformRoleOptions = () => request<PlatformRoleOption[]>({ url: `${base}/members/platform-roles`, skipErrorMessage: true })
export const listPlatformRoleTemplates = (clusterId: number) => request<PlatformRoleTemplate[]>({ url: clusterRoleTemplates(clusterId), skipErrorMessage: true })
export const createPlatformRoleTemplate = (clusterId: number, data: PlatformRoleTemplateRequest) => request<void>({ url: clusterRoleTemplates(clusterId), method: 'post', data, skipErrorMessage: true })
export const removePlatformRoleTemplate = (clusterId: number, id: number) => request<void>({ url: `${clusterRoleTemplates(clusterId)}/${id}`, method: 'delete', skipErrorMessage: true })
