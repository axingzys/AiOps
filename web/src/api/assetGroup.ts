import request from '@/utils/request'

export type AssetGroupCategory = 'general' | 'rack' | 'site' | 'cloud' | 'business'

export interface AssetGroupNode {
  id: number
  parentId: number
  name: string
  code?: string
  category?: AssetGroupCategory
  description?: string
  sort?: number
  status?: number
  hostCount: number
  directHostCount: number
  createTime?: string
  children?: AssetGroupNode[]
}

export interface AssetGroupNavigation {
  groups: AssetGroupNode[]
  hostCount: number
  ungroupedHostCount: number
  canManageGroups: boolean
}

export interface AssetGroupReorderPayload {
  id: number
  parentId: number
  orderedSiblingIds: number[]
}

export interface AssetGroupDeleteParams {
  relocateHosts?: boolean
  targetGroupId?: number
}

// 获取分组树
export const getGroupTree = () => {
  return request.get('/api/v1/asset-groups/tree')
}

export const getGroupNavigation = () => {
  return request.get<AssetGroupNavigation>('/api/v1/asset-groups/navigation')
}

// 获取分组详情
export const getGroup = (id: number) => {
  return request.get(`/api/v1/asset-groups/${id}`)
}

export interface ConvertGroupToHypervisorPayload {
  hypervisorHostId?: number
  hypervisorName?: string
  hypervisorIp?: string
  hypervisorType?: string
  targetGroupId?: number
  moveHostsToParentGroup?: boolean
  deleteSourceGroup?: boolean
}

export interface ConvertGroupToHypervisorResult {
  hypervisorId: number
  hypervisorName: string
  boundVmCount: number
  deletedGroup: boolean
}

// 创建分组
export const createGroup = (data: {
  parentId?: number
  name: string
  code?: string
  category?: AssetGroupCategory
  description?: string
  sort?: number
}) => {
  return request.post('/api/v1/asset-groups', data)
}

// 更新分组
export const updateGroup = (
  id: number,
  data: {
    parentId?: number
    name: string
    code?: string
    category?: AssetGroupCategory
    description?: string
    sort?: number
  }
) => {
  return request.put(`/api/v1/asset-groups/${id}`, data)
}

// 调整分组层级与同级排序
export const reorderGroup = (data: AssetGroupReorderPayload) => {
  return request.post('/api/v1/asset-groups/reorder', data)
}

// 删除分组（支持可选迁移组内直属主机）
export const deleteGroup = (id: number, params?: AssetGroupDeleteParams) => {
  return request.delete(`/api/v1/asset-groups/${id}`, { params })
}

// 获取父级分组选项（用于级联选择器）
export const getParentOptions = () => {
  return request.get('/api/v1/asset-groups/parent-options')
}

// 将旧宿主机子分组一键转换为宿主机承载拓扑
export const convertGroupToHypervisor = (id: number, data: ConvertGroupToHypervisorPayload) => {
  return request.post<ConvertGroupToHypervisorResult>(`/api/v1/asset-groups/${id}/convert-hypervisor`, data)
}
