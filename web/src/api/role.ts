import request from '@/utils/request'

export interface RoleSummary {
  ID?: number
  id?: number
  name: string
  code: string
  description?: string
  sort?: number
  status: number
  CreatedAt?: string
  createTime?: string
  userCount?: number
  menuCount?: number
  assetGrantCount?: number
  databaseGrantCount?: number
  k8sGrantCount?: number
}

export interface RoleMemberItem {
  ID?: number
  id?: number
  username: string
  realName?: string
  email?: string
  phone?: string
  status: number
  source?: string
  department?: {
    ID?: number
    id?: number
    name?: string
    deptName?: string
  }
}

export const getRoleList = (params: any) => {
  return request.get('/api/v1/roles', { params })
}

export const getAllRoles = () => {
  return request.get('/api/v1/roles/all')
}

export const getRole = (id: number) => {
  return request.get(`/api/v1/roles/${id}`)
}

export const createRole = (data: any) => {
  return request.post('/api/v1/roles', data)
}

export const updateRole = (id: number, data: any) => {
  return request.put(`/api/v1/roles/${id}`, data)
}

export const deleteRole = (id: number) => {
  return request.delete(`/api/v1/roles/${id}`)
}

export const getRoleMenus = (id: number) => {
  return request.get(`/api/v1/roles/${id}`)
}

export const assignRoleMenus = (id: number, menuIds: number[]) => {
  return request.post(`/api/v1/roles/${id}/menus`, { menuIds })
}

export const getRoleUsers = (id: number, params?: { page?: number; pageSize?: number; keyword?: string }) => {
  return request.get<{ list: RoleMemberItem[]; total: number; page: number; pageSize: number }>(`/api/v1/roles/${id}/users`, { params })
}

export const assignRoleUsers = (id: number, userIds: number[]) => {
  return request.post(`/api/v1/roles/${id}/users`, { userIds })
}

export const removeRoleUser = (id: number, userId: number) => {
  return request.delete(`/api/v1/roles/${id}/users/${userId}`)
}
