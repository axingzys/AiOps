import type { IngressBackend, IngressInfo, IngressPath } from '@/api/kubernetes'

export function describeIngressBackend(backend: IngressBackend) {
  const name = backend.resource ? `${backend.resource.kind}/${backend.resource.name}` : backend.service || '—'
  const port = backend.portName || (backend.port > 0 ? String(backend.port) : '')
  return { name, port, target: port ? `${name}:${port}` : name }
}

const dnsHost = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$/i
const literalPath = /^\/[a-z0-9._~/-]*$/i

export function ingressRouteURL(ingress: IngressInfo, route: IngressPath): string | undefined {
  if (ingress.regexPaths || (route.pathType !== 'Exact' && route.pathType !== 'Prefix')) return
  if (!dnsHost.test(route.host) || !literalPath.test(route.path)) return
  if (route.path.split('/').some(segment => segment === '.' || segment === '..')) return

  const host = route.host.toLowerCase()
  const firstDot = host.indexOf('.')
  const wildcard = firstDot >= 0 ? `*${host.slice(firstDot)}` : ''
  const tlsConfigured = ingress.tls.some(entry =>
    entry.hosts?.some(tlsHost => {
      const name = tlsHost.toLowerCase()
      return name === host || (wildcard !== '' && name === wildcard)
    })
  )
  if (tlsConfigured) return `https://${route.host}${route.path}`
}

export function ingressRuleText(route: IngressPath): string {
  const port = route.portName ? { name: route.portName } : route.port > 0 ? { number: route.port } : undefined
  const backend = route.resource
    ? { resource: route.resource }
    : { service: { name: route.service, port } }
  return JSON.stringify({ host: route.host, path: route.path, pathType: route.pathType, backend }, null, 2)
}
