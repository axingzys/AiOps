const terminalScopeKeys = new Set(['clusterId', 'namespace', 'podName', 'container', 'podUid', 'debugSessionId', 'shell', 'cols', 'rows'])

export function buildPodTerminalConnection(endpoint: string, parameters: Record<string, string>, token: string) {
  if (!token || !/^[A-Za-z0-9._-]+$/.test(token)) throw new Error('登录凭证无效，请重新登录后连接终端')
  const url = new URL(endpoint)
  if (!['ws:', 'wss:'].includes(url.protocol) || url.pathname !== '/api/v1/plugins/kubernetes/shell/pods' || url.username || url.password || url.hash) throw new Error('Pod 终端连接地址无效')
  url.search = new URLSearchParams(Object.fromEntries(Object.entries(parameters).filter(([key]) => terminalScopeKeys.has(key)))).toString()
  return { url: url.toString(), protocols: ['opshub-terminal-v1', `opshub-bearer.${token}`] }
}
