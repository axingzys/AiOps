import request from '@/utils/request'
import type { PrometheusBindParams, PrometheusBindingStatus } from './kubernetes'

const path = (clusterId: number) => `/api/v1/plugins/kubernetes/clusters/${clusterId}/datasources/prometheus`

export function getClusterPrometheus(clusterId: number, signal?: AbortSignal) {
  return request<PrometheusBindingStatus>({ url: path(clusterId), method: 'get', signal, skipErrorMessage: true })
}

export function testClusterPrometheus(clusterId: number, data: PrometheusBindParams, signal?: AbortSignal) {
  return request<PrometheusBindingStatus>({ url: `${path(clusterId)}/test`, method: 'post', data, signal, timeout: 30000, skipErrorMessage: true })
}

export function saveClusterPrometheus(clusterId: number, data: PrometheusBindParams, signal?: AbortSignal) {
  return request<PrometheusBindingStatus>({ url: path(clusterId), method: 'put', data, signal, timeout: 30000, skipErrorMessage: true })
}

export function unbindClusterPrometheus(clusterId: number, signal?: AbortSignal) {
  return request<PrometheusBindingStatus>({ url: path(clusterId), method: 'delete', signal, skipErrorMessage: true })
}
