import { describe, expect, it } from 'vitest'
import type { IngressInfo, IngressPath } from '@/api/kubernetes'
import { describeIngressBackend, ingressRouteURL, ingressRuleText } from './ingressRoutes'

const rule: IngressPath = { host: 'api.example.test', path: '/v1/orders', pathType: 'Prefix', service: 'orders', port: 0, portName: 'http' }
const ingress: IngressInfo = {
  name: 'orders', namespace: 'apps', hosts: [rule.host], paths: [rule],
  ingressClass: 'nginx', age: '1d', addresses: [], labels: {},
  tls: [{ hosts: ['*.example.test'], secretName: 'example-tls' }],
}

describe('Ingress route presentation', () => {
  it('shows a named port and includes it when copying the rule', () => {
    expect(describeIngressBackend(rule)).toEqual({ name: 'orders', port: 'http', target: 'orders:http' })
    expect(JSON.parse(ingressRuleText(rule))).toMatchObject({
      host: rule.host, path: rule.path, pathType: rule.pathType,
      backend: { service: { name: 'orders', port: { name: 'http' } } },
    })
  })

  it('describes a resource backend and legacy numeric service ports', () => {
    expect(describeIngressBackend({ service: '', port: 0, resource: { kind: 'StorageBucket', name: 'static' } }).target).toBe('StorageBucket/static')
    expect(describeIngressBackend({ service: 'api', port: 8080 }).target).toBe('api:8080')
  })

  it('copies the configured HTTPS address without using a backend port', () => {
    expect(ingressRouteURL(ingress, rule)).toBe('https://api.example.test/v1/orders')
    expect(ingressRouteURL({ ...ingress, tls: [{ hosts: [rule.host], secretName: 'api-tls' }] }, { ...rule, pathType: 'Exact', path: '/', port: 9443 }))
      .toBe('https://api.example.test/')
  })

  it.each([
    { host: '' },
    { host: '*.example.test' },
    { host: 'a.b.example.test' },
    { path: '/api(/|$)(.*)' },
    { path: '/traces$' },
    { path: '/api/../hidden' },
    { pathType: 'ImplementationSpecific' },
  ])('copies the original rule when a literal HTTPS URL is ambiguous %o', patch => {
    expect(ingressRouteURL(ingress, { ...rule, ...patch })).toBeUndefined()
  })

  it('requires TLS for the specific host and checks regex routing flags', () => {
    expect(ingressRouteURL({ ...ingress, tls: [] }, rule)).toBeUndefined()
    expect(ingressRouteURL({ ...ingress, regexPaths: true }, rule)).toBeUndefined()
  })
})
