import request from '@/utils/request'

export type NetworkDeviceType = 'firewall' | 'switch' | 'router'

export interface NetworkDeviceInput {
  name: string
  deviceType: NetworkDeviceType
  address: string
  credentialId: number
  remark: string
}

export interface NetworkDevice extends NetworkDeviceInput {
  id: number
  credentialName: string
}

export interface NetworkDeviceList {
  list: NetworkDevice[]
  total: number
  canManage: boolean
  canBind: boolean
  canMonitor: boolean
}

export interface NetworkDeviceDetailResponse {
  device: NetworkDevice
  canManage: boolean
  canBind: boolean
  canMonitor: boolean
}

const networkDevicesPath = '/api/v1/network-devices'

export const getNetworkDevices = (params: {
  page: number
  pageSize: number
  keyword?: string
  deviceType?: NetworkDeviceType
}) => request.get<NetworkDeviceList>(networkDevicesPath, { params, skipErrorMessage: true })

export const getNetworkDevice = (id: number) =>
  request.get<NetworkDeviceDetailResponse>(`${networkDevicesPath}/${id}`, { skipErrorMessage: true })

export const createNetworkDevice = (input: NetworkDeviceInput) =>
  request.post<NetworkDevice>(networkDevicesPath, input)

export const updateNetworkDevice = (id: number, input: NetworkDeviceInput) =>
  request.put<NetworkDevice>(`${networkDevicesPath}/${id}`, input)

export const deleteNetworkDevice = (id: number) =>
  request.delete<void>(`${networkDevicesPath}/${id}`)

export interface FirewallPortMapping {
  name: string
  protocol: string
  zone?: string
  interface?: string
  address?: string
  lastAddress?: string
  port: number
  lastPort?: number
  insideAddress?: string
  insidePort?: number
}

export interface FirewallConfiguration {
  name: string
  address: string
  model?: string
  version?: string
  lastReadAt?: string
  vpnGateways: string[]
  mappings: FirewallPortMapping[] | null
  readError?: string
}

export interface FirewallPortMappingIntent {
  name: string
  protocol: 'tcp' | 'udp'
  interface?: string
  address?: string
  port: number
  insideAddress: string
  insidePort: number
  sources: string[]
}

export interface FirewallPortPreview {
  conflict: string
  checkedAt: string
  mapping: FirewallPortMappingIntent
}

export const getFirewallConfiguration = (id: number) =>
  request.get<FirewallConfiguration>(`${networkDevicesPath}/${id}/configuration`, { skipErrorMessage: true })

export const previewFirewallPortMapping = (id: number, intent: FirewallPortMappingIntent) =>
  request.post<FirewallPortPreview>(`${networkDevicesPath}/${id}/configuration/port-preview`, intent, { skipErrorMessage: true })
