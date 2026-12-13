export interface ResourceStreamEvent { event: string; data: any }
export class ResourceStreamError extends Error {
  status: number
  constructor(message: string, status: number) { super(message); this.status = status }
}

export function parseResourceStreamBlock(block: string): ResourceStreamEvent | null {
  let event = 'message'
  const data: string[] = []
  for (const line of block.split(/\r?\n/)) {
    if (line.startsWith('event:')) event = line.slice(6).trim()
    if (line.startsWith('data:')) data.push(line.slice(5).trimStart())
  }
  if (!data.length) return null
  try { return { event, data: JSON.parse(data.join('\n')) } }
  catch { throw new Error('实时事件格式无效，请重新连接') }
}

export async function watchResourceEvents(scope: { clusterId: number; namespace: string; kinds: string[] }, signal: AbortSignal, onEvent: (event: ResourceStreamEvent) => void) {
  const params = new URLSearchParams({ namespace: scope.namespace, kinds: scope.kinds.join(',') })
  const token = localStorage.getItem('token')
  const response = await fetch(`/api/v1/plugins/kubernetes/clusters/${scope.clusterId}/resource-events?${params}`, {
    method: 'GET', credentials: 'same-origin', signal,
    headers: { Accept: 'text/event-stream', ...(token ? { Authorization: `Bearer ${token}` } : {}) }
  })
  if (!response.ok || !response.body) {
    let message = `实时连接失败（${response.status}）`
    try { const body = await response.json(); message = body.message || message } catch { /* Response may not contain JSON. */ }
    throw new ResourceStreamError(message, response.status)
  }
  if (!response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('实时连接未返回事件流')
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    while (!signal.aborted) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      if (buffer.length > 1024 * 1024) throw new Error('实时事件超过读取上限，请重新连接')
      let boundary: RegExpExecArray | null
      while ((boundary = /\r?\n\r?\n/.exec(buffer))) {
        const block = buffer.slice(0, boundary.index)
        buffer = buffer.slice(boundary.index + boundary[0].length)
        const event = parseResourceStreamBlock(block)
        if (event) onEvent(event)
        if (signal.aborted) return
      }
    }
  } finally { await reader.cancel().catch(() => undefined); reader.releaseLock() }
}
