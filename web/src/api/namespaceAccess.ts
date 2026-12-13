import request from '@/utils/request'

export type NamespaceAccessRoleName = 'view' | 'edit' | 'admin'
export interface NamespaceAccessGrant {
  id: string
  clusterId: number
  username: string
  namespace: string
  roleName: NamespaceAccessRoleName
  validityDays: number
  remark: string
  state: string
  operationId: string
  createdBy: number
  creatorName: string
  createdAt: string
  expiresAt?: string
  revokedAt?: string
  errorMessage?: string
  canDownload: boolean
  canRetry: boolean
  canManage: boolean
  canDelete: boolean
}
export interface NamespaceAccessRule {
  apiGroups?: string[]
  resources?: string[]
  resourceNames?: string[]
  verbs: string[]
  nonResourceURLs?: string[]
}
export interface NamespaceAccessRole { name: NamespaceAccessRoleName; available: boolean; rules: NamespaceAccessRule[] }
export interface NamespaceAccessRequest {
  username: string
  namespace: string
  roleName: NamespaceAccessRoleName
  validityDays: number
  remark: string
  idempotencyKey: string
}
export interface NamespaceAccessAudit { id: number; actorId: number; action: string; roleName: NamespaceAccessRoleName; createdAt: string }
const base = (cluster: number) => `/api/v1/plugins/kubernetes/clusters/${cluster}/namespace-access`
export const listNamespaceAccess = (cluster: number, params: { namespace?: string; search?: string; page: number; pageSize: number }) =>
  request<{ items: NamespaceAccessGrant[]; total: number }>({ url: base(cluster), params, skipErrorMessage: true })
export const getNamespaceAccessOptions = (cluster: number) => request<{ roles: NamespaceAccessRole[]; notices?: string[] }>({ url: `${base(cluster)}/options`, skipErrorMessage: true })
export const getNamespaceAccess = (cluster: number, id: string) => request<NamespaceAccessGrant>({ url: `${base(cluster)}/${id}`, skipErrorMessage: true })
export const deleteNamespaceAccess = (cluster: number, id: string) => request<void>({ url: `${base(cluster)}/${id}`, method: 'delete', skipErrorMessage: true })
export const createNamespaceAccess = (cluster: number, data: NamespaceAccessRequest) => request<NamespaceAccessGrant>({ url: base(cluster), method: 'post', data, skipErrorMessage: true })
export const changeNamespaceAccess = (cluster: number, id: string, action: 'update' | 'revoke' | 'retry', data: { idempotencyKey: string; roleName?: NamespaceAccessRoleName }) =>
  request<NamespaceAccessGrant>({ url: `${base(cluster)}/${id}/${action}`, method: 'post', data, skipErrorMessage: true })
export const downloadNamespaceAccess = (cluster: number, id: string) => request<Blob>({ url: `${base(cluster)}/${id}/download`, responseType: 'blob', skipErrorMessage: true })
export const getNamespaceAccessAudits = (cluster: number, id: string) => request<{ items: NamespaceAccessAudit[] }>({ url: `${base(cluster)}/${id}/audits`, skipErrorMessage: true })

export const namespaceAccessRoleLabels: Record<NamespaceAccessRoleName, string> = { view: '只读', edit: '编辑', admin: '命名空间管理员' }
export function namespaceAccessStateLabel(state: string) {
  return ({ pending: '等待执行', issuing: '签发证书中', authorizing: '授权与验权中', active: '已生效', updating: '修改权限中', revoking: '撤销中', revoked: '已撤销', expired: '已过期', failed: '失败', needs_attention: '需核查' } as Record<string, string>)[state] || state
}
export const isNamespaceAccessPending = (state: string) => ['pending', 'issuing', 'authorizing', 'updating', 'revoking'].includes(state)
