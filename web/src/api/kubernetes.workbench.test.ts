import { beforeEach, describe, expect, it, vi } from 'vitest'

const requestMock = vi.hoisted(() => vi.fn())

vi.mock('@/utils/request', () => ({ default: requestMock }))

import {
  createTrafficGovernanceSnapshot,
  createLoggingTailSession,
  deleteLoggingTailSession,
  getLoggingShare,
  getLoggingStatus,
  getTrafficGovernanceDiagnostics,
  getTrafficGatewayOverview,
  getTrafficGatewayTopology,
  listLoggingHistory,
  queryLoggingContext,
  shareLoggingQuery
} from './kubernetes'

describe('canonical Kubernetes workbench API paths', () => {
  beforeEach(() => {
    requestMock.mockReset()
    requestMock.mockResolvedValue({})
  })

  it('keeps all logging workbench traffic outside the legacy addons namespace', async () => {
    await getLoggingStatus(20)
    await queryLoggingContext(20, {
      scope: 'namespace', namespace: 'apps',
      start: '2026-09-05T00:00:00Z', end: '2026-09-05T00:05:00Z'
    })
    await createLoggingTailSession(20, { scope: 'namespace', namespace: 'apps' })
    await deleteLoggingTailSession(20, 'session-1')
    await shareLoggingQuery(20, 'query-1')
    await getLoggingShare(20, 'share-1')
    await listLoggingHistory(20, 50)

    expect(requestMock.mock.calls.map(call => call[0].url)).toEqual([
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/status',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/context-query',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/tail/sessions',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/tail/sessions/session-1',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/share',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/shares/share-1',
      '/api/v1/plugins/kubernetes/clusters/20/logging-workbench/history'
    ])
    expect(requestMock.mock.calls.every(call => !call[0].url.includes('/addons/'))).toBe(true)
  })

  it('uses the canonical network traffic governance namespace', async () => {
    await getTrafficGatewayOverview(20, 'tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J')
    await getTrafficGovernanceDiagnostics(20, { page: 2, pageSize: 25, severity: 'high' })
    await getTrafficGatewayTopology(20, {
      scanId: 'tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J', kind: 'Ingress', namespace: 'apps', name: 'api'
    })
    await createTrafficGovernanceSnapshot(20, 'traffic-scan-test-0001')

    expect(requestMock.mock.calls.map(call => call[0].url)).toEqual([
      '/api/v1/plugins/kubernetes/clusters/20/network/traffic-governance/overview',
      '/api/v1/plugins/kubernetes/clusters/20/network/traffic-governance/diagnostics',
      '/api/v1/plugins/kubernetes/clusters/20/network/traffic-governance/topology',
      '/api/v1/plugins/kubernetes/clusters/20/network/traffic-governance/scans'
    ])
    expect(requestMock.mock.calls[0][0].params).toEqual({ scanId: 'tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J' })
    expect(requestMock.mock.calls[1][0].params).toEqual({ page: 2, pageSize: 25, severity: 'high' })
    expect(requestMock.mock.calls[2][0].params).toEqual({
      scanId: 'tg-06F8Z7YQ1ST2A3BC4DE5FG6H7J', kind: 'Ingress', namespace: 'apps', name: 'api'
    })
    expect(requestMock.mock.calls[3][0].headers).toEqual({ 'Idempotency-Key': 'traffic-scan-test-0001' })
    expect(requestMock.mock.calls.slice(0, 3).every(call => call[0].method === 'get')).toBe(true)
    expect(requestMock.mock.calls[3][0].method).toBe('post')
    expect(requestMock.mock.calls.every(call => !call[0].url.includes('/addons/'))).toBe(true)
  })
})
