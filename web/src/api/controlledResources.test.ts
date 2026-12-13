import { beforeEach, describe, expect, it, vi } from 'vitest'
const request = vi.hoisted(() => vi.fn())
vi.mock('@/utils/request', () => ({ default: request }))
import { debugTerminalConnection, type DebugSession } from './debugSessions'
import { serviceHTTPPorts, validateServiceAccessBootstrap, validateServiceAccessOrigin } from './serviceAccess'
import { createCICredential, getDeploymentCITarget } from './ciCredentials'
import { previewCustomResource, updateCustomResource } from './customResources'
const target = { clusterId: 4, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: 'apps', name: 'checkout', uid: 'original-uid', resourceVersion: '12' }
describe('controlled resource identities and credential transport', () => {
  beforeEach(() => request.mockReset())
  it('authenticates debug websockets through a subprotocol and binds both Pod UID and session ID', () => {
    const session = { id: 'debug-id', clusterId: 4, namespace: 'apps', podName: 'checkout', podUid: 'original-uid', containerName: 'debugger', status: 'Running' } as DebugSession
    const connection = debugTerminalConnection(session, 'private-jwt', 'https://console.example')
    expect(connection.url).not.toContain('private-jwt')
    expect(new URL(connection.url).searchParams.get('token')).toBeNull()
    expect(new URL(connection.url).searchParams.get('podUid')).toBe('original-uid')
    expect(new URL(connection.url).searchParams.get('debugSessionId')).toBe('debug-id')
    expect(connection.protocols).toEqual(['opshub-terminal-v1', 'opshub-bearer.private-jwt'])
    expect(() => debugTerminalConnection({ ...session, status: 'Waiting' }, 'jwt', 'https://console.example')).toThrow()
  })
  it('rejects same-host, insecure, redirected or credential-bearing service bootstrap addresses', () => {
    const platform = 'https://console.example'
    for (const origin of ['http://access.example', 'https://console.example:9443', 'https://user:pass@access.example', 'https://access.example/path']) expect(() => validateServiceAccessOrigin(origin, platform)).toThrow()
    const bootstrap = { url: 'https://access.example/bootstrap', method: 'POST' as const, fields: { ticket: 'one-use-ticket' } }
    expect(validateServiceAccessBootstrap('https://access.example', bootstrap, platform)).toBe(bootstrap.url)
    for (const url of ['https://console.example/bootstrap', 'https://evil.example/bootstrap', 'https://access.example/bootstrap?ticket=secret', 'https://access.example/bootstrap#ticket']) expect(() => validateServiceAccessBootstrap('https://access.example', { ...bootstrap, url }, platform)).toThrow()
  })
  it('rejects a recreated Deployment and issues CI credentials against freshly read resourceVersion', async () => {
    request.mockResolvedValueOnce({ items: [{ metadata: { uid: 'new-uid' } }] })
    await expect(getDeploymentCITarget(target)).rejects.toThrow('已删除或重建')
    request.mockResolvedValueOnce({ items: [{ metadata: { uid: target.uid, resourceVersion: '15' }, spec: { template: { spec: { containers: [{ name: 'api' }] } } } }] })
    const live = await getDeploymentCITarget(target)
    await createCICredential({ name: 'ci', target: live.target, container: live.containers[0], ttlSeconds: 3600 })
    expect(request.mock.calls[2][0].data).toMatchObject({ target: { uid: target.uid, resourceVersion: '15' }, container: 'api', ttlSeconds: 3600 })
  })
  it('only accepts explicitly declared HTTP(S) TCP ports and prefers appProtocol over names', () => {
    expect(serviceHTTPPorts([{ port: 80, name: 'http-api', protocol: 'TCP' }, { port: 443, name: 'https', protocol: 'TCP' }, { port: 8080, name: 'https-override', appProtocol: 'http' }, { port: 81, name: 'http', appProtocol: 'kubernetes.io/h2c' }, { port: 53, name: 'http', protocol: 'UDP' }, { port: 9090, name: 'metrics' }])).toEqual([{ port: 80, name: 'http-api', scheme: 'http' }, { port: 443, name: 'https', scheme: 'https' }, { port: 8080, name: 'https-override', scheme: 'http' }])
  })
  it('binds CR edits and dry runs to GVR, target UID/RV and reviewed digest', async () => {
    const resource = { ...target, apiGroup: 'gateway.networking.k8s.io', resource: 'httproutes', kind: 'HTTPRoute' }
    await previewCustomResource(resource, 'kind: HTTPRoute')
    await updateCustomResource(resource, 'kind: HTTPRoute', 'reviewed-digest')
    expect(request.mock.calls[0][0]).toMatchObject({ method: 'post', params: { apiGroup: resource.apiGroup, resource: 'httproutes', uid: target.uid }, data: { target: resource } })
    expect(request.mock.calls[1][0]).toMatchObject({ method: 'put', data: { target: resource, digest: 'reviewed-digest' } })
  })
})
