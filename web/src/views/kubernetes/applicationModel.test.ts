import { describe, expect, it } from 'vitest'
import { applicationBindingLocation, buildIncidentMarkdownReport, classifyBindingLayer, confirmedBindingInput, inferEnvironmentFromNamespace, readEvidenceContext, resourceBindingFromQuery, safeEvidenceLink, validEvidenceWindow, visibleBinding } from './applicationModel'
const target = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'original-uid', resourceVersion: '12' }
const window = { from: '2026-10-03T00:00:00Z', to: '2026-10-03T01:00:00Z' }
describe('application evidence boundaries', () => {
  it('accepts explicit Kubernetes identities and rejects incomplete or injected binding queries', () => {
    const location = applicationBindingLocation(target)
    expect(resourceBindingFromQuery(location.query)).toEqual(target)
    expect(resourceBindingFromQuery({ ...location.query, bindUid: '' })).toBeNull()
    expect(resourceBindingFromQuery({ ...location.query, bindName: '../other' })).toBeNull()
    expect(resourceBindingFromQuery({ ...location.query, bindClusterId: ['4'] })).toBeNull()
  })
  it('enforces a fixed valid evidence window of at most 24 hours and scalar context identifiers', () => {
    expect(validEvidenceWindow(window)).toBe(true)
    expect(validEvidenceWindow({ ...window, to: '2026-10-04T00:00:00Z' })).toBe(true)
    expect(validEvidenceWindow({ ...window, to: '2026-10-04T00:00:01Z' })).toBe(false)
    expect(validEvidenceWindow({ ...window, to: window.from })).toBe(false)
    expect(readEvidenceContext({ contextId: 'context-id', evidenceApplicationId: 'application-id', evidenceFrom: window.from, evidenceTo: window.to })).toEqual({ contextId: 'context-id', applicationId: 'application-id', window })
    expect(readEvidenceContext({ contextId: ['context-id'], evidenceApplicationId: '//evil', evidenceFrom: window.from, evidenceTo: window.to })).toBeNull()
  })
  it('removes old identity and display fields whenever a bound target becomes unreadable or stale', () => {
    for (const status of ['forbidden', 'missing', 'stale', 'unavailable'] as const) {
      const binding = { bindingId: 'binding-id', kind: 'kubernetes', status, resourceRef: target, displayName: 'formerly-visible-secret-name' }
      expect(visibleBinding(binding)).toEqual({ bindingId: 'binding-id', kind: 'kubernetes', status })
      expect(confirmedBindingInput(binding)).toBeNull()
    }
  })
  it('requires a server-resolved external identity before confirming a binding', () => {
    expect(confirmedBindingInput({ bindingId: '', kind: 'external', status: 'ready', externalRef: { kind: 'database', id: 7, identity: '' } })).toBeNull()
    expect(confirmedBindingInput({ bindingId: '', kind: 'external', status: 'ready', externalRef: { kind: 'database', id: 7, identity: 'db-created-identity' } })).toEqual({ kind: 'external', externalRef: { kind: 'database', id: 7, identity: 'db-created-identity' } })
  })
  it('keeps trusted context/window on fixed internal paths, drops credential queries and rejects external navigation', () => {
    const timeline = { contextId: 'context-id', window }
    const result = safeEvidenceLink({ path: '/asset/databases', query: { tab: 'audit', instanceId: '7', token: 'never-propagate', redirect: 'https://evil.test', evidenceFrom: 'spoof', from: 'spoof' } }, timeline, 'application-id')
    expect(result).toEqual({ path: '/asset/databases', query: { tab: 'audit', instanceId: '7', contextId: 'context-id', evidenceApplicationId: 'application-id', evidenceFrom: window.from, evidenceTo: window.to, from: window.from, to: window.to } })
    for (const path of ['//evil.test', 'https://evil.test', '/asset/hosts/../databases', '/api/v1/public/kubernetes/ci/releases', '/asset/databases?token=secret']) expect(safeEvidenceLink({ path, query: {} }, timeline, 'app')).toBeNull()
    const tracingLink = safeEvidenceLink({ path: '/kubernetes/tracing', query: { clusterId: '4', namespace: 'apps', mode: 'services', serviceName: 'checkout' } }, timeline, 'application-id')
    expect(tracingLink).toMatchObject({ path: '/kubernetes/tracing', query: expect.objectContaining({ serviceName: 'checkout', evidenceApplicationId: 'application-id' }) })
  })

  it('classifies bound resources into architecture layers and generates honest Markdown incident briefs', () => {
    expect(classifyBindingLayer({ bindingId: '1', kind: 'kubernetes', status: 'ready', resourceRef: { ...target, kind: 'Ingress' } })).toBe('network')
    expect(classifyBindingLayer({ bindingId: '2', kind: 'kubernetes', status: 'ready', resourceRef: target })).toBe('workload')
    expect(classifyBindingLayer({ bindingId: '3', kind: 'external', status: 'ready', externalRef: { kind: 'database', id: 7, identity: 'id' } })).toBe('infra')
    expect(inferEnvironmentFromNamespace('shop-prod-01')).toBe('prod')

    const md = buildIncidentMarkdownReport(
      { id: 'app-1', name: 'checkout', owner: 'sre', environment: 'prod', businessSystem: 'shop', description: '', visibility: 'shared', createdAt: window.to, updatedAt: window.to },
      {
        contextId: 'ctx-1',
        window,
        bindings: [{ bindingId: 'b1', kind: 'kubernetes', status: 'ready', displayName: 'Deployment checkout', resourceRef: target }],
        sources: [],
        items: [{ id: 'ev1', source: 'kubernetes.events', bindingId: 'b1', kind: 'KubernetesEvent', title: 'Kubernetes 事件：BackOff（Pod checkout-0）', status: 'reported', severity: 'warning', eventTime: window.from, receivedAt: window.from, collectedAt: window.to, timeBasis: 'event_time' }],
        notes: [{ id: 'n1', category: 'action', text: '扩容副本并排查下游超时', authorName: 'admin', createdAt: window.to }],
        notesAreUserStatements: true,
        notesTruncated: false,
        collectedAt: window.to,
      },
      [{ id: 'n1', category: 'action', text: '扩容副本并排查下游超时', authorName: 'admin', createdAt: window.to }],
    )
    expect(md).toContain('# 故障取证简报：checkout')
    expect(md).toContain('团队共享')
    expect(md).toContain('[告警] **Kubernetes 事件：BackOff（Pod checkout-0）**')
    expect(md).toContain('**[措施]**')
  })
})
