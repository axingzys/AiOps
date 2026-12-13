import request from '@/utils/request'
export interface ServiceAccessConfig { enabled: boolean; origin: string; maxSessionSeconds: number; allowedMethods: string[]; warnings: string[]; reason?: string }
export interface ServiceAccessSession { id: string; clusterId: number; namespace: string; serviceName: string; serviceUid: string; port: number; protocol: 'http' | 'https'; status: string; expiresAt: string; reason?: string }
export interface ServiceAccessBootstrap { url: string; method: 'POST'; fields: { ticket: string } }
const base = '/api/v1/plugins/kubernetes'
export const getServiceAccessConfig = (clusterId: number) => request<ServiceAccessConfig>({ url: `${base}/clusters/${clusterId}/service-access/config`, method: 'get', skipErrorMessage: true })
export const createServiceAccessSession = (clusterId: number, data: { namespace: string; serviceName: string; serviceUid: string; port: number; protocol: 'http' | 'https'; idempotencyKey: string }) => request<{ session: ServiceAccessSession; bootstrap: ServiceAccessBootstrap }>({ url: `${base}/clusters/${clusterId}/service-access/sessions`, method: 'post', data, skipErrorMessage: true })
export const getServiceAccessSession = (clusterId: number, id: string) => request<ServiceAccessSession>({ url: `${base}/clusters/${clusterId}/service-access/sessions/${encodeURIComponent(id)}`, method: 'get', skipErrorMessage: true })
export const closeServiceAccessSession = (clusterId: number, id: string) => request<ServiceAccessSession>({ url: `${base}/clusters/${clusterId}/service-access/sessions/${encodeURIComponent(id)}/close`, method: 'post', skipErrorMessage: true })
export const createServiceAccessBootstrap = (clusterId: number, id: string) => request<{ bootstrap: ServiceAccessBootstrap }>({ url: `${base}/clusters/${clusterId}/service-access/sessions/${encodeURIComponent(id)}/bootstrap`, method: 'post', skipErrorMessage: true })
export function validateServiceAccessOrigin(origin: string, platformOrigin = window.location.origin) {
  const isolated = new URL(origin), platform = new URL(platformOrigin)
  if (isolated.protocol !== 'https:' || isolated.hostname === platform.hostname || isolated.username || isolated.password || isolated.pathname !== '/' || isolated.search || isolated.hash) throw new Error('临时访问必须使用配置的独立 HTTPS 域名')
  return isolated.origin
}
export function validateServiceAccessBootstrap(origin: string, bootstrap: ServiceAccessBootstrap, platformOrigin = window.location.origin) {
  const expected = validateServiceAccessOrigin(origin, platformOrigin), action = new URL(bootstrap.url)
  if (bootstrap.method !== 'POST' || action.origin !== expected || action.pathname !== '/bootstrap' || action.username || action.password || action.search || action.hash || !bootstrap.fields?.ticket || Object.keys(bootstrap.fields).some(key => key !== 'ticket')) throw new Error('临时访问票据的提交地址或内容无效')
  return action.toString()
}
export function serviceHTTPPorts(ports: Array<{ port: number; name?: string; protocol?: string; appProtocol?: string }>) {
  return ports.flatMap(port => {
    if (port.protocol && port.protocol !== 'TCP') return []
    const declared = port.appProtocol || (/^https(?:-|$)/.test(port.name || '') ? 'https' : /^http(?:-|$)/.test(port.name || '') ? 'http' : '')
    if (declared !== 'http' && declared !== 'https') return []
    return [{ port: port.port, name: port.name, scheme: declared as 'http' | 'https' }]
  })
}
