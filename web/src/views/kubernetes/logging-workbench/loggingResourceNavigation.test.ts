import { describe, expect, it } from 'vitest'
import {
  buildResourceLoggingLocation,
  buildWorkloadReturnLocation,
  resourceEntryQuery,
  type ResourceLoggingTarget,
} from './loggingResourceNavigation'

describe('resource shortcuts to the shared log workbench', () => {
  it.each<ResourceLoggingTarget>([
    { scope: 'workload', namespace: 'prod', workloadKind: 'Deployment', workloadName: 'api' },
    { scope: 'pod', namespace: 'prod', pod: 'api-1' },
    { scope: 'container', namespace: 'prod', pod: 'api-1', container: 'app' },
  ])('opens the latest 15 minutes for $scope with an independent return filter', (target) => {
    const location = buildResourceLoggingLocation(4, target, {
      namespace: '', tab: 'pods', name: 'api-',
    })
    expect(location.name).toBe('K8sLoggingWorkbench')
    expect(location.query).toMatchObject({ clusterId: '4', view: 'query', range: '15m', resourceEntry: '1', ...target })
    expect(buildWorkloadReturnLocation(location.query)).toEqual({
      path: '/kubernetes/workloads', query: { clusterId: '4', tab: 'pods', name: 'api-' },
    })
  })

  it('retains the original cluster, namespace, type and search after auto-query is consumed', () => {
    const location = buildResourceLoggingLocation(4, {
      scope: 'workload', namespace: 'prod', workloadKind: 'Deployment', workloadName: 'api',
    }, { namespace: 'prod', tab: 'deployments', name: 'api' })
    const query: Record<string, unknown> = { ...location.query, clusterId: '8' }
    delete query.resourceEntry
    expect(buildWorkloadReturnLocation(resourceEntryQuery(query))).toEqual({
      path: '/kubernetes/workloads',
      query: { clusterId: '4', namespace: 'prod', tab: 'deployments', name: 'api' },
    })
  })

  it('never preserves arbitrary redirect paths, actions or secrets', () => {
    const query = {
      returnClusterId: '4', returnTab: 'pods', returnNamespace: 'prod', returnName: 'api',
      returnTo: 'https://external.example', path: '//external.example', open: 'detail',
      terminal: 'pod', apiToken: 'secret',
    }
    expect(resourceEntryQuery(query)).toEqual({
      returnClusterId: '4', returnTab: 'pods', returnNamespace: 'prod', returnName: 'api',
    })
    expect(buildWorkloadReturnLocation(query)?.path).toBe('/kubernetes/workloads')
  })

  it.each([
    { returnClusterId: '0', returnTab: 'pods' },
    { returnClusterId: '4.5', returnTab: 'pods' },
    { returnClusterId: ['4', '5'], returnTab: 'pods' },
    { returnClusterId: '4', returnTab: '//external.example' },
    { returnClusterId: '4', returnTab: 'pods', returnNamespace: '../admin' },
    { returnClusterId: '4', returnTab: 'pods', returnName: ['api', 'other'] },
  ])('rejects malformed return context %j', (query) => {
    expect(buildWorkloadReturnLocation(query)).toBeUndefined()
    expect(resourceEntryQuery(query)).toEqual({})
  })
})
