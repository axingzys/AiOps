import { describe, expect, it } from 'vitest'
import { buildPodTerminalConnection } from './podTerminalTransport'
describe('shared Pod terminal transport', () => {
  it('keeps credentials out of the URL for normal and debug Pod terminals', () => {
    const scope = { clusterId: '4', namespace: 'apps', podName: 'checkout', container: 'api', shell: 'sh', cols: '120', rows: '30' }
    for (const parameters of [scope, { ...scope, podUid: 'original-uid', debugSessionId: 'debug-id', token: 'accidental-query-token' }]) {
      const connection = buildPodTerminalConnection('wss://console.example/api/v1/plugins/kubernetes/shell/pods?token=old-token', parameters, 'platform-jwt')
      const url = new URL(connection.url)
      expect(url.searchParams.get('token')).toBeNull()
      expect(connection.url).not.toMatch(/platform-jwt|old-token|accidental-query-token/)
      expect(url.searchParams.get('podName')).toBe('checkout')
      expect(connection.protocols).toEqual(['opshub-terminal-v1', 'opshub-bearer.platform-jwt'])
    }
  })
  it('rejects missing credentials and non-Pod endpoints before connecting', () => {
    expect(() => buildPodTerminalConnection('wss://console.example/api/v1/plugins/kubernetes/shell/pods', {}, '')).toThrow('登录凭证无效')
    expect(() => buildPodTerminalConnection('wss://console.example/api/v1/plugins/kubernetes/shell/nodes', {}, 'jwt')).toThrow('Pod 终端连接地址无效')
  })
})
