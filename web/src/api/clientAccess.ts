import request from '@/utils/request'
import type { ResourceOperation } from './resourceOperations'
import type { NamespaceAccessRule } from './namespaceAccess'

export interface ClientSubject { kind: 'User' | 'ServiceAccount' | 'Group'; name: string; namespace?: string; uid?: string }
export interface ClientRole { kind: 'Role' | 'ClusterRole'; name: string; namespace?: string; hash: string; rules: NamespaceAccessRule[] }
export interface ClientBinding {
  id: string; kind: 'RoleBinding' | 'ClusterRoleBinding'; name: string; namespace?: string; uid: string; resourceVersion: string; hash: string
  roleKind: 'Role' | 'ClusterRole'; roleName: string; roleHash: string; rules: NamespaceAccessRule[]; source: string; subject: ClientSubject
  subjectCount: number; canManage: boolean; createdAt: string
}
export interface ClientCredential {
  id: string; kind: string; source: string; state: string; createdAt: string; expiresAt?: string; fingerprint?: string
  operationId?: string; canDownload: boolean; error?: string
}
export interface ClientIdentity {
  id: string; subject: ClientSubject; system: boolean; exists: boolean; sources: string[]; namespaces: string[]; clusterBindingCount: number
  bindings: ClientBinding[]; inheritedBindings: ClientBinding[]; credentials: ClientCredential[]; canManage: boolean; canIssue: boolean
  pending: boolean; blocked: boolean; operationId?: string; operationStatus?: string
}
export interface ClientGrantRequest { namespace: string; roleKind: 'Role' | 'ClusterRole'; roleName: string; roleHash: string }
export interface ClientAccessRequest {
  subject: ClientSubject; action: 'grant' | 'binding-update' | 'binding-revoke' | 'issue'; idempotencyKey: string
  grants?: ClientGrantRequest[]; binding?: Pick<ClientBinding, 'kind' | 'name' | 'namespace' | 'uid' | 'resourceVersion' | 'hash'>
  role?: ClientGrantRequest; validityDays?: number; tokenSeconds?: number; defaultNamespace?: string
}
export interface ClientAudit { id: number; identityId: string; actorId: number; action: string; namespace?: string; bindingName?: string; operationId?: string; createdAt: string }
const base = (cluster: number) => `/api/v1/plugins/kubernetes/clusters/${cluster}/client-access`
export const listClientAccess = (cluster: number, params: { page: number; pageSize: number; search?: string; namespace?: string; kind?: string; source?: string; showSystem: boolean }) =>
  request<{ items: ClientIdentity[]; total: number }>({ url: base(cluster), params, skipErrorMessage: true, timeout: 60000 })
export const getClientAccess = (cluster: number, id: string) => request<ClientIdentity>({ url: `${base(cluster)}/${id}`, skipErrorMessage: true, timeout: 60000 })
export const getClientRoles = (cluster: number) => request<{ roles: ClientRole[] }>({ url: `${base(cluster)}/options`, skipErrorMessage: true, timeout: 60000 })
export const submitClientAccess = (cluster: number, data: ClientAccessRequest) => request<ResourceOperation>({ url: `${base(cluster)}/requests`, method: 'post', data, skipErrorMessage: true, timeout: 60000 })
export const downloadClientCredential = (cluster: number, identity: string, credential: ClientCredential) =>
  request<Blob>({ url: `${base(cluster)}/${identity}/credentials/${credential.id}/download`, params: { source: credential.source }, responseType: 'blob', skipErrorMessage: true, timeout: 60000 })
export const getClientAudits = (cluster: number, id: string) => request<{ items: ClientAudit[] }>({ url: `${base(cluster)}/${id}/audits`, skipErrorMessage: true, timeout: 60000 })

export const clientKindLabels: Record<string, string> = { User: '用户', ServiceAccount: '服务账号', Group: '用户组' }
export const clientSourceLabels: Record<string, string> = { external: '集群已有', opshub: 'OpsCenter', legacy: '历史授权', platform: '平台成员' }
export const clientCredentialStateLabels: Record<string, string> = { unmanaged: '未托管', pending: '签发中', active: '有效', expired: '已过期', failed: '签发失败', needs_attention: '需核查', invalid: '身份已变化', revoked: '已撤销', authorizing: '处理中' }
