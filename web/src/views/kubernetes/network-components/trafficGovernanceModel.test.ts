import { describe, expect, it } from 'vitest'
import type {
  TrafficGatewayAPIResource,
  TrafficGatewayController,
  TrafficGatewayDiagnostic,
  TrafficGatewayIngress,
  TrafficGatewayOverview
} from '@/api/kubernetes'
import {
  filterTrafficControllersForRoute,
  filterTrafficDiagnosticsForRoute,
  filterTrafficGatewayResourcesForRoute,
  filterTrafficIngressesForRoute,
  isCanonicalTrafficSection,
  parseTrafficGovernanceSection,
  sanitizeTrafficGovernanceQuery,
  topologySummary,
  trafficRiskLabel,
  trafficRiskTone,
  trafficSummary,
  trafficTopologyFocus,
  visibleTrafficDiagnostics
} from './trafficGovernanceModel'

describe('traffic governance read-only model', () => {
  it.each([
    ['overview', 'overview'],
    ['gateway-api', 'gateway-api'],
    [['topology', 'overview'], 'topology'],
    ['tls', 'diagnostics'],
    ['gateways', 'gateway-api'],
    ['unknown', 'overview'],
    [undefined, 'overview']
  ])('normalizes section %j to %s', (value, expected) => {
    expect(parseTrafficGovernanceSection(value)).toBe(expected)
  })

  it('accepts only the canonical URL representation', () => {
    expect(isCanonicalTrafficSection('diagnostics', 'diagnostics')).toBe(true)
    expect(isCanonicalTrafficSection(['diagnostics'], 'diagnostics')).toBe(false)
    expect(isCanonicalTrafficSection('tls', 'diagnostics')).toBe(false)
  })

  it('retains only supported non-secret URL context', () => {
    expect(sanitizeTrafficGovernanceQuery({
      clusterId: '7', section: 'tls', namespace: 'apps', scanId: 'tg-snapshot',
      host: ['app.example.test'], apiToken: 'secret', page: 2
    }, 'diagnostics')).toEqual({
      clusterId: '7', section: 'diagnostics', namespace: 'apps',
      host: ['app.example.test'], scanId: 'tg-snapshot'
    })
    expect(sanitizeTrafficGovernanceQuery({
      clusterId: null,
      host: ['app.example.test', 7, null, false],
    })).toEqual({ clusterId: null, host: ['app.example.test', null] })
  })

  it('projects a closed summary from the existing snapshot', () => {
    const overview = {
      metrics: {
        controllerCount: 2, ingressCount: 3, gatewayCount: 4, httpRouteCount: 5,
        publicEntryCount: 6, diagnosticCount: 7
      }
    } as TrafficGatewayOverview
    expect(trafficSummary(overview).map(item => item.value)).toEqual([2, 3, 4, 5, 6, 7])
    expect(trafficSummary({ metrics: null } as never).map(item => item.value)).toEqual([0, 0, 0, 0, 0, 0])
  })

  it.each([
    ['critical', 'danger', '严重'],
    ['medium', 'warning', '中风险'],
    ['healthy', 'success', '正常'],
    ['future', 'neutral', 'future'],
    [undefined, 'neutral', '待确认']
  ])('maps risk %j without relying on color', (value, tone, label) => {
    expect(trafficRiskTone(value)).toBe(tone)
    expect(trafficRiskLabel(value)).toBe(label)
  })

  it('orders diagnostics by severity without mutating the snapshot', () => {
    const diagnostics = [
      { id: 'low', title: '低', severity: 'low' },
      { id: 'high', title: '高', severity: 'high' },
      { id: 'medium', title: '中', severity: 'medium' }
    ] as TrafficGatewayDiagnostic[]
    expect(visibleTrafficDiagnostics(diagnostics, 2).map(item => item.id)).toEqual(['high', 'medium'])
    expect(diagnostics.map(item => item.id)).toEqual(['low', 'high', 'medium'])
    expect(visibleTrafficDiagnostics(diagnostics, -1)).toEqual([])
    expect(visibleTrafficDiagnostics([
      { id: 'z', title: '乙', severity: 'future' },
      { id: 'a', title: '甲' },
    ] as TrafficGatewayDiagnostic[]).map(item => item.id)).toEqual(['a', 'z'])
  })

  it('applies preserved controller, ingress, Gateway API and diagnostic deep-link filters', () => {
    const controllers = [
      { name: 'edge', namespace: 'apps', controllerType: 'nginx', health: 'healthy', riskLevel: 'low' },
      { name: 'internal', namespace: 'infra', controllerType: 'traefik', health: 'degraded', riskLevel: 'high' }
    ] as TrafficGatewayController[]
    expect(filterTrafficControllersForRoute(controllers, {
      keyword: 'edge', controllerType: 'nginx', health: 'healthy', riskLevel: 'low'
    }).map(item => item.name)).toEqual(['edge'])

    const ingresses = [
      { name: 'api', namespace: 'apps', hosts: ['api.example.test'], health: 'healthy', riskLevel: 'low' },
      { name: 'admin', namespace: 'infra', hosts: ['admin.example.test'], health: 'degraded', riskLevel: 'high' }
    ] as TrafficGatewayIngress[]
    expect(filterTrafficIngressesForRoute(ingresses, {
      namespace: 'apps', name: 'api', keyword: 'example'
    }).map(item => item.name)).toEqual(['api'])

    const resources = [
      { kind: 'Gateway', name: 'public', namespace: 'apps', hosts: ['www.example.test'], riskLevel: 'low' },
      { kind: 'HTTPRoute', name: 'private', namespace: 'infra', hosts: [], riskLevel: 'high' }
    ] as TrafficGatewayAPIResource[]
    expect(filterTrafficGatewayResourcesForRoute(resources, {
      kind: 'gateway', namespace: 'apps', name: 'public'
    }).map(item => item.name)).toEqual(['public'])

    const diagnostics = [
      { id: 'tls', title: 'TLS', namespace: 'apps', severity: 'high', category: 'security', ruleId: 'TG001' },
      { id: 'route', title: 'Route', namespace: 'infra', severity: 'low', category: 'routing', ruleId: 'TG002' }
    ] as TrafficGatewayDiagnostic[]
    expect(filterTrafficDiagnosticsForRoute(diagnostics, {
      namespace: 'apps', severity: 'high', category: 'security', ruleId: 'tg001'
    }).map(item => item.id)).toEqual(['tls'])

    expect(filterTrafficControllersForRoute([
      { name: 'fallback', namespace: 'apps', type: 'nginx' },
      { name: 'missing' },
    ] as TrafficGatewayController[], {
      controllerType: 'nginx', exposure: 'public', keyword: 'fallback'
    })).toEqual([])
    expect(filterTrafficIngressesForRoute([
      { name: 'missing-optionals', namespace: 'apps' },
    ] as TrafficGatewayIngress[], {
      exposure: 'public', compatibility: 'compatible'
    })).toEqual([])
    expect(filterTrafficGatewayResourcesForRoute([
      { kind: 'Gateway', name: 'missing-optionals', namespace: 'apps' },
    ] as TrafficGatewayAPIResource[], {
      exposure: 'public', keyword: 'missing-optionals'
    })).toEqual([])
  })

  it('turns legacy resource and host links into a bounded topology focus', () => {
    expect(trafficTopologyFocus({ kind: 'ingress', namespace: 'apps', name: 'api' })).toEqual({
      kind: 'Ingress', namespace: 'apps', name: 'api'
    })
    expect(trafficTopologyFocus({ host: 'api.example.test', kind: 'gateway', name: 'ignored' })).toEqual({
      host: 'api.example.test'
    })
    expect(trafficTopologyFocus({ kind: 'Secret', namespace: 'apps', name: 'token' })).toEqual({})
    expect(trafficTopologyFocus({ kind: 'gateway' })).toEqual({})
    expect(trafficTopologyFocus({ name: 'public' })).toEqual({})
    expect(trafficTopologyFocus({ kind: 'cluster', name: 'kind-e2e' })).toEqual({
      kind: 'Cluster', namespace: undefined, name: 'kind-e2e'
    })
  })

  it('summarizes an optional topology safely', () => {
    expect(topologySummary()).toEqual({ nodes: 0, edges: 0, diagnostics: 0, degradedPermissions: 0 })
    expect(topologySummary({
      nodes: [{ id: 'a' }, { id: 'b' }], edges: [{ source: 'a', target: 'b' }],
      diagnostics: [{}], degradedPermissions: [{ resource: 'pods', message: 'forbidden' }]
    } as never)).toEqual({ nodes: 2, edges: 1, diagnostics: 1, degradedPermissions: 1 })
  })
})
