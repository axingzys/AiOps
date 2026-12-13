import type { TraceSpan } from '@/api/kubernetesTracing'

export interface ExternalSpanPeer {
  canonical: string
  middlewareType: string
  middlewareLabel: string
  displayName: string
  host: string
  port: number
  rawEndpoint: string
}

export interface TraceServiceNode {
  name: string
  displayName?: string
  external?: boolean
  middlewareType?: string
  endpoint?: string
  spanIds: string[]
  errorCount: number
  internalCalls: number
  missingParents: number
}

export interface TraceServiceEdge {
  source: string
  target: string
  externalTarget?: boolean
  count: number
  errorCount: number
}

const MIDDLEWARE_LABELS: Record<string, string> = {
  postgresql: 'PostgreSQL',
  mysql: 'MySQL',
  mariadb: 'MariaDB',
  redis: 'Redis',
  elasticsearch: 'Elasticsearch',
  opensearch: 'OpenSearch',
  mongodb: 'MongoDB',
  clickhouse: 'ClickHouse',
  oracle: 'Oracle',
  sqlserver: 'SQL Server',
  rabbitmq: 'RabbitMQ',
  kafka: 'Kafka',
  rocketmq: 'RocketMQ',
  activemq: 'ActiveMQ',
  minio: 'MinIO / S3',
  http: '外部 HTTP'
}

export function normalizeMiddlewareType(raw: string, port: number): string {
  const t = raw.trim().toLowerCase()
  if (t === 'postgres' || t === 'pgsql' || t === 'postgresql') return 'postgresql'
  if (t === 'mongo' || t === 'mongodb') return 'mongodb'
  if (t === 'mssql' || t === 'sqlserver') return 'sqlserver'
  if (t === 'es' || t === 'elasticsearch') return 'elasticsearch'
  if (t === 'amqp' || t === 'rabbitmq') return 'rabbitmq'
  if (t === 's3' || t === 'aws-s3' || t === 'minio') return 'minio'
  if (t && MIDDLEWARE_LABELS[t]) return t
  if (port === 5432 || port === 54321) return 'postgresql'
  if (port === 6379 || (port >= 7000 && port <= 7009)) return 'redis'
  if (port === 5672 || port === 15672) return 'rabbitmq'
  if (port === 9200) return 'elasticsearch'
  if (port === 9000) return 'minio'
  return t || 'http'
}

export function middlewareLabel(type: string): string {
  return MIDDLEWARE_LABELS[type] || (type ? type.toUpperCase() : '外部依赖')
}

function isInternalClusterHost(host: string, port: number, mType: string): boolean {
  const h = host.trim().toLowerCase()
  if (!h || h === 'unknown' || h === 'localhost' || h === 'ids-dev.ks.telewave.tech') return true
  if (h.startsWith('172.20.') || h.startsWith('127.')) return true
  if (
    mType === 'http' &&
    (port === 443 || port === 6443) &&
    (h === '10.68.0.1' || h === '10.96.0.1' || h === 'kubernetes' || h === 'kubernetes.default' || h.startsWith('kubernetes.default.svc'))
  ) {
    return true
  }
  return false
}

function attrStr(attrs: Record<string, unknown> | undefined, ...keys: string[]): string {
  if (!attrs) return ''
  for (const k of keys) {
    const v = attrs[k]
    if (typeof v === 'string' && v.trim()) return v.trim()
    if (typeof v === 'number' && Number.isFinite(v)) return String(v)
  }
  return ''
}

function attrPort(attrs: Record<string, unknown> | undefined, ...keys: string[]): number {
  const raw = attrStr(attrs, ...keys)
  if (!raw) return 0
  const n = Number(raw)
  return Number.isInteger(n) && n > 0 && n <= 65535 ? n : 0
}

export function parseCanonicalExternalPeer(raw: string): ExternalSpanPeer | null {
  const trimmed = raw.trim()
  const at = trimmed.indexOf('@')
  if (at <= 0 || at >= trimmed.length - 1) return null
  const rawType = trimmed.slice(0, at)
  const addr = trimmed.slice(at + 1)
  let host = addr
  let port = 0
  const lastColon = addr.lastIndexOf(':')
  if (lastColon > 0 && !addr.slice(lastColon + 1).includes(']')) {
    const p = Number(addr.slice(lastColon + 1))
    if (Number.isInteger(p) && p > 0 && p <= 65535) {
      host = addr.slice(0, lastColon)
      port = p
    }
  }
  host = host.replace(/^\[|\]$/g, '').trim()
  if (!host) return null
  const mType = normalizeMiddlewareType(rawType, port)
  if (isInternalClusterHost(host, port, mType)) return null
  const canonicalPort = mType === 'redis' ? 0 : port
  const endpoint = canonicalPort > 0 ? `${host}:${canonicalPort}` : host
  const rawEndpoint = port > 0 ? `${host}:${port}` : host
  const canonical = canonicalPort > 0 ? `${mType}@${host}:${canonicalPort}` : `${mType}@${host}`
  const label = middlewareLabel(mType)
  return {
    canonical,
    middlewareType: mType,
    middlewareLabel: label,
    displayName: `${label} · ${endpoint}`,
    host,
    port: canonicalPort,
    rawEndpoint
  }
}

export function extractSpanExternalPeer(span: TraceSpan): ExternalSpanPeer | null {
  const kind = (span.kind || '').toLowerCase()
  if (kind !== 'client' && kind !== 'producer' && kind !== 'span_kind_client' && kind !== 'span_kind_producer') {
    return null
  }
  if (span.resourceAttributes?.['ids.telemetry.role'] === 'browser') return null
  const attrs = span.attributes || {}
  const explicit = attrStr(attrs, 'opshub.peer.target')
  if (explicit) return parseCanonicalExternalPeer(explicit)

  let host = attrStr(attrs, 'server.address', 'net.peer.name', 'network.peer.address', 'net.sock.peer.addr', 'net.peer.ip')
  let port = attrPort(attrs, 'server.port', 'net.peer.port', 'network.peer.port', 'net.sock.peer.port')
  if (!host || !port) {
    for (const k of ['db.connection_string', 'url.full', 'http.url']) {
      const u = attrStr(attrs, k)
      if (!u || !u.includes('://')) continue
      try {
        const parsed = new URL(u)
        if (!host && parsed.hostname) host = parsed.hostname.replace(/^\[|\]$/g, '')
        if (!port && parsed.port) {
          const p = Number(parsed.port)
          if (Number.isInteger(p) && p > 0 && p <= 65535) port = p
        }
        if (host) break
      } catch {
        // Ignore malformed non-standard JDBC/DSN prefixes and try regex fallback
        const m = /^[a-zA-Z0-9+.-]+:\/\/([^/:?#]+)(?::(\d+))?/.exec(u)
        if (m) {
          if (!host && m[1]) host = m[1]
          if (!port && m[2]) port = Number(m[2])
          if (host) break
        }
      }
    }
  }
  if (!host) return null
  let rawType = attrStr(attrs, 'db.system', 'messaging.system')
  if (!rawType) {
    if (attrStr(attrs, 'rpc.system') === 'aws-api' || attrStr(attrs, 'aws.service').toLowerCase() === 's3') {
      rawType = 'minio'
    }
  }
  const mType = normalizeMiddlewareType(rawType, port)
  if (isInternalClusterHost(host, port, mType)) return null
  const peer = parseCanonicalExternalPeer(port > 0 ? `${mType}@${host}:${port}` : `${mType}@${host}`)
  if (peer && port > 0) peer.rawEndpoint = `${host}:${port}`
  return peer
}

export function traceServiceGraph(spans: TraceSpan[]) {
  const byId = new Map(spans.map(span => [span.spanId, span]))
  const nodes = new Map<string, TraceServiceNode>()
  const edges = new Map<string, TraceServiceEdge>()
  const service = (span: TraceSpan) => span.serviceName?.trim() || '未标记服务'

  // Track which client/producer spans already have a recorded cross-service child span
  const pairedClientSpanIds = new Set<string>()
  for (const span of spans) {
    const name = service(span)
    const node = nodes.get(name) || { name, spanIds: [], errorCount: 0, internalCalls: 0, missingParents: 0 }
    node.spanIds.push(span.spanId)
    if (span.status === 'error') node.errorCount++
    if (span.parentSpanId && !byId.has(span.parentSpanId)) node.missingParents++
    nodes.set(name, node)
  }

  for (const span of spans) {
    const parent = span.parentSpanId ? byId.get(span.parentSpanId) : undefined
    if (!parent || parent.spanId === span.spanId) continue
    const source = service(parent)
    const target = service(span)
    if (source === target) {
      nodes.get(target)!.internalCalls++
      continue
    }
    pairedClientSpanIds.add(parent.spanId)
    const key = JSON.stringify([source, target])
    const edge = edges.get(key) || { source, target, count: 0, errorCount: 0 }
    edge.count++
    if (span.status === 'error') edge.errorCount++
    edges.set(key, edge)
  }

  // Synthesize virtual external middleware nodes & edges for unpaired client/producer spans
  for (const span of spans) {
    if (pairedClientSpanIds.has(span.spanId)) continue
    const peer = extractSpanExternalPeer(span)
    if (!peer) continue
    const source = service(span)
    const target = peer.canonical
    if (source === target) continue
    const extNode = nodes.get(target) || {
      name: target,
      displayName: peer.displayName,
      external: true,
      middlewareType: peer.middlewareType,
      endpoint: peer.rawEndpoint,
      spanIds: [],
      errorCount: 0,
      internalCalls: 0,
      missingParents: 0
    }
    extNode.spanIds.push(span.spanId)
    if (span.status === 'error') extNode.errorCount++
    nodes.set(target, extNode)

    const key = JSON.stringify([source, target])
    const edge = edges.get(key) || { source, target, externalTarget: true, count: 0, errorCount: 0 }
    edge.count++
    if (span.status === 'error') edge.errorCount++
    edges.set(key, edge)
  }

  return {
    nodes: [...nodes.values()],
    edges: [...edges.values()],
    missingParents: [...nodes.values()].reduce((count, node) => count + node.missingParents, 0)
  }
}
