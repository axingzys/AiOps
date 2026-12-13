import type { LoggingFieldFilter } from '@/api/kubernetes'
import { inspectLogFields } from './loggingPresentation'

export const MAX_LOGGING_FIELD_FILTERS = 8
const FIELD_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/
const FILTER_SOURCES = new Set(['label', 'json', 'logfmt'])
const encoder = new TextEncoder()

export function createLoggingFieldFilter(
  source: LoggingFieldFilter['source'],
  field: string,
  value: unknown,
  operator: LoggingFieldFilter['operator'] = 'eq',
): LoggingFieldFilter | undefined {
  if (!FILTER_SOURCES.has(source) || !['eq', 'neq'].includes(operator)) return
  if (typeof field !== 'string' || field.length > 128 || !FIELD_NAME.test(field)) return
  if (typeof value !== 'string') return
  if (/[\r\n\u0000]/.test(value) || encoder.encode(value).length > 512) return
  return { source, field, operator, value }
}

/** Accept a bounded URL JSON value or an API context without retaining extra keys. */
export function normalizeLoggingFieldFilters(value: unknown): LoggingFieldFilter[] {
  let candidates = value
  if (typeof candidates === 'string') {
    if (candidates.length > 40_000) return []
    try { candidates = JSON.parse(candidates) } catch { return [] }
  }
  if (!Array.isArray(candidates)) return []
  const filters: LoggingFieldFilter[] = []
  const seen = new Set<string>()
  for (const candidate of candidates.slice(0, MAX_LOGGING_FIELD_FILTERS)) {
    if (!candidate || typeof candidate !== 'object') continue
    if (candidate.operator !== 'eq' && candidate.operator !== 'neq') continue
    const filter = createLoggingFieldFilter(candidate.source, candidate.field, candidate.value, candidate.operator)
    if (!filter) continue
    const key = JSON.stringify(filter)
    if (seen.has(key)) continue
    seen.add(key)
    filters.push(filter)
  }
  return filters
}

export function appendLoggingFieldFilter(
  current: unknown,
  filter: LoggingFieldFilter,
): LoggingFieldFilter[] {
  const filters = normalizeLoggingFieldFilters(current)
  const candidate = normalizeLoggingFieldFilters([filter])[0]
  if (!candidate || filters.length >= MAX_LOGGING_FIELD_FILTERS) return filters
  if (filters.some(item => JSON.stringify(item) === JSON.stringify(candidate))) return filters
  return [...filters, candidate]
}

export function loggingFieldFilterLabel(filter: LoggingFieldFilter): string {
  const source = filter.source === 'label' ? '标签' : filter.source === 'json' ? 'JSON' : 'logfmt'
  return `${source} · ${filter.field} ${filter.operator === 'eq' ? '=' : '≠'} ${JSON.stringify(filter.value)}`
}

/** Only scalar, directly addressable fields receive query actions. */
export function loggingMessageFieldFilters(message: string): LoggingFieldFilter[] {
  const parsed = inspectLogFields(message)
  let entries: [string, unknown][] = parsed.fields
  if (parsed.format === 'JSON') {
    try {
      const value: unknown = JSON.parse(message)
      if (!value || typeof value !== 'object' || Array.isArray(value)) return []
      entries = Object.entries(value).slice(0, 100).filter(([, value]) =>
        typeof value === 'string' || typeof value === 'boolean' ||
        (typeof value === 'number' && Number.isFinite(value)),
      ).map(([key, value]) => [key, String(value)])
    } catch { return [] }
  }
  if (parsed.format === '文本') return []
  const source = parsed.format === 'JSON' ? 'json' : 'logfmt'
  const duplicates = new Set(entries.filter(([key], index) => entries.findIndex(([other]) => other === key) !== index).map(([key]) => key))
  return entries.flatMap(([field, value]) => {
    const filter = createLoggingFieldFilter(source, field, value)
    return filter && !duplicates.has(field) ? [filter] : []
  })
}
