import { ref, watch } from 'vue'
import type { LoggingFieldFilter, LoggingLogLine } from '@/api/kubernetes'
import { createLoggingFieldFilter } from './loggingFieldFilters'
import { inspectLogFields, normalizeLogLevel } from './loggingPresentation'

// ============================================================================
// 1. Viewer Display Preferences (strict boolean allowlist, separate key so
//    useLogReadingPreferences schema remains untouched)
// ============================================================================

export const LOG_VIEWER_DISPLAY_KEY = 'opshub:logging:viewer-display:v1'

export interface LogViewerDisplayPreferences {
  showMillis: boolean
  smartSummary: boolean
  foldStacks: boolean
}

const DEFAULT_DISPLAY_PREFS: LogViewerDisplayPreferences = {
  showMillis: false,
  smartSummary: true,
  foldStacks: true,
}

export function readLogViewerDisplayPreferences(): LogViewerDisplayPreferences {
  try {
    const raw = JSON.parse(localStorage.getItem(LOG_VIEWER_DISPLAY_KEY) || '{}')
    return {
      showMillis: typeof raw?.showMillis === 'boolean' ? raw.showMillis : DEFAULT_DISPLAY_PREFS.showMillis,
      smartSummary: typeof raw?.smartSummary === 'boolean' ? raw.smartSummary : DEFAULT_DISPLAY_PREFS.smartSummary,
      foldStacks: typeof raw?.foldStacks === 'boolean' ? raw.foldStacks : DEFAULT_DISPLAY_PREFS.foldStacks,
    }
  } catch {
    return { ...DEFAULT_DISPLAY_PREFS }
  }
}

export function writeLogViewerDisplayPreferences(prefs: LogViewerDisplayPreferences) {
  try {
    localStorage.setItem(
      LOG_VIEWER_DISPLAY_KEY,
      JSON.stringify({
        showMillis: Boolean(prefs.showMillis),
        smartSummary: Boolean(prefs.smartSummary),
        foldStacks: Boolean(prefs.foldStacks),
      }),
    )
  } catch {
    // Storage disabled or full.
  }
}

export function useLogViewerDisplayPreferences() {
  const initial = readLogViewerDisplayPreferences()
  const showMillis = ref(initial.showMillis)
  const smartSummary = ref(initial.smartSummary)
  const foldStacks = ref(initial.foldStacks)

  watch(showMillis, v => writeLogViewerDisplayPreferences({ ...readLogViewerDisplayPreferences(), showMillis: v }))
  watch(smartSummary, v => writeLogViewerDisplayPreferences({ ...readLogViewerDisplayPreferences(), smartSummary: v }))
  watch(foldStacks, v => writeLogViewerDisplayPreferences({ ...readLogViewerDisplayPreferences(), foldStacks: v }))

  return { showMillis, smartSummary, foldStacks }
}

// ============================================================================
// 2. Regex Validation & Local Search / Filter Matcher
// ============================================================================

export type LocalFindMode = 'highlight' | 'include' | 'exclude'

export function validateRegexPattern(pattern: string, caseSensitive = false): string | undefined {
  if (!pattern) return undefined
  try {
    void new RegExp(pattern, caseSensitive ? 'u' : 'iu')
    return undefined
  } catch (err: unknown) {
    try {
      void new RegExp(pattern, caseSensitive ? '' : 'i')
      return undefined
    } catch (fallbackErr: unknown) {
      const msg = fallbackErr instanceof Error ? fallbackErr.message : '语法无效'
      return msg.replace(/^Invalid regular expression:\s*/i, '')
    }
  }
}

export function validateQueryRegexTerms(terms: string[], draft: string, ignoreCase = true): string | undefined {
  const candidates = [...terms, draft.trim()].filter(Boolean)
  for (const term of candidates) {
    const err = validateRegexPattern(term, !ignoreCase)
    if (err) return `「${term.slice(0, 40)}」不是合法正则表达式（${err}）`
  }
  return undefined
}

export function compileLocalFindPattern(
  value: string,
  options: { caseSensitive?: boolean; regex?: boolean; global?: boolean } = {},
): { pattern?: RegExp; error?: string } {
  if (!value) return {}
  const flags = `${options.global ? 'g' : ''}${options.caseSensitive ? '' : 'i'}`
  if (!options.regex) {
    return { pattern: new RegExp(value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), flags) }
  }
  try {
    const compiled = new RegExp(value, flags)
    // Guard against zero-length infinite match loops (e.g. `^`, `.*`, `a*`) during highlight
    if (compiled.test('')) {
      return { pattern: compiled }
    }
    return { pattern: compiled }
  } catch (err: unknown) {
    const msg = err instanceof Error ? err.message.replace(/^Invalid regular expression:\s*/i, '') : '语法无效'
    return { error: msg }
  }
}

// ============================================================================
// 3. Millisecond Timestamp Formatting
// ============================================================================

export function formatLogTimestamp(
  isoValue: string,
  options: { timeZone?: string; showMillis?: boolean; unixNano?: string } = {},
): string {
  const date = new Date(isoValue)
  if (Number.isNaN(date.getTime())) return isoValue
  const base = date.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    ...(options.timeZone ? { timeZone: options.timeZone } : {}),
  })
  if (!options.showMillis) return base

  let ms = ''
  if (options.unixNano && /^\d{13,}$/.test(options.unixNano)) {
    // unixNano has nanoseconds in last 9 digits -> milliseconds are digits [-9, -6)
    ms = options.unixNano.slice(-9, -6).padStart(3, '0')
  } else {
    const fracMatch = isoValue.match(/\.(\d{1,9})/)
    if (fracMatch?.[1]) {
      ms = fracMatch[1].slice(0, 3).padEnd(3, '0')
    } else {
      ms = String(date.getMilliseconds()).padStart(3, '0')
    }
  }
  return `${base}.${ms}`
}

// ============================================================================
// 4. Embedded JSON Detection & Smart Summary Extraction
// ============================================================================

export interface ExtractedJsonBlock {
  prefix: string
  parsed: Record<string, unknown> | unknown[]
  pretty: string
}

export interface SmartJsonSummary {
  badges: Array<{ label: string; tone: 'method' | 'ok' | 'warn' | 'err' | 'latency' | 'slow' | 'meta' }>
  headline: string
}

export function extractEmbeddedJson(message: string): ExtractedJsonBlock | undefined {
  const trimmed = message.trim()
  if (!trimmed) return undefined

  // 1. Fast path: pure JSON object or array
  if (
    (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
    (trimmed.startsWith('[') && trimmed.endsWith(']'))
  ) {
    try {
      const parsed = JSON.parse(trimmed)
      if (parsed && typeof parsed === 'object') {
        return { prefix: '', parsed, pretty: JSON.stringify(parsed, null, 2) }
      }
    } catch {
      // Fall through to embedded check.
    }
  }

  // 2. Prefixed container log line ending with `{...}` (e.g. `2026-12-10 INFO [main] {"code":500,...}`)
  if (trimmed.endsWith('}')) {
    let idx = trimmed.indexOf('{')
    // Try up to 4 `{` positions to skip non-JSON braces in prefix like `{main}`
    let attempts = 0
    while (idx > 0 && idx < trimmed.length - 1 && attempts < 4) {
      attempts++
      const candidate = trimmed.slice(idx)
      try {
        const parsed = JSON.parse(candidate)
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed) && Object.keys(parsed).length > 0) {
          return {
            prefix: trimmed.slice(0, idx).trim(),
            parsed,
            pretty: JSON.stringify(parsed, null, 2),
          }
        }
      } catch {
        // Try next `{`
      }
      idx = trimmed.indexOf('{', idx + 1)
    }
  }
  return undefined
}

const MESSAGE_KEYS = ['msg', 'message', 'error', 'err', 'errMsg', 'error_message', 'reason', 'detail']
const METHOD_KEYS = ['method', 'http_method', 'httpMethod']
const PATH_KEYS = ['path', 'uri', 'url', 'route', 'endpoint', 'target']
const STATUS_KEYS = ['status', 'statusCode', 'status_code', 'code', 'http_status']
const LATENCY_KEYS = ['latency', 'cost', 'costMs', 'cost_ms', 'duration', 'durationMs', 'duration_ms', 'elapsed', 'took']
const SERVICE_KEYS = ['service', 'app', 'logger', 'caller', 'component', 'module']

function pickFirstString(obj: Record<string, unknown>, keys: string[]): { key: string; value: string } | undefined {
  for (const key of keys) {
    const val = obj[key]
    if (val === undefined || val === null || val === '') continue
    if (typeof val === 'string' || typeof val === 'number' || typeof val === 'boolean') {
      const str = String(val).trim()
      if (str) return { key, value: str }
    }
  }
  return undefined
}

export function buildSmartJsonSummary(message: string): SmartJsonSummary | undefined {
  const block = extractEmbeddedJson(message)
  if (!block || Array.isArray(block.parsed)) return undefined
  const obj = block.parsed as Record<string, unknown>

  const badges: SmartJsonSummary['badges'] = []
  const method = pickFirstString(obj, METHOD_KEYS)
  const path = pickFirstString(obj, PATH_KEYS)
  if (method && path) {
    badges.push({ label: `${method.value.toUpperCase()} ${path.value}`.slice(0, 72), tone: 'method' })
  } else if (path) {
    badges.push({ label: path.value.slice(0, 64), tone: 'method' })
  }

  const status = pickFirstString(obj, STATUS_KEYS)
  if (status) {
    const num = Number(status.value)
    const tone = num >= 500 || (status.key === 'code' && num !== 0 && num !== 200)
      ? 'err'
      : num >= 400
        ? 'warn'
        : 'ok'
    badges.push({ label: `${status.key}=${status.value}`, tone })
  }

  const latency = pickFirstString(obj, LATENCY_KEYS)
  if (latency) {
    const raw = latency.value
    const numericMs = /^\d+(\.\d+)?$/.test(raw)
      ? Number(raw)
      : raw.endsWith('ms')
        ? parseFloat(raw)
        : raw.endsWith('s') && !raw.endsWith('µs') && !raw.endsWith('us')
          ? parseFloat(raw) * 1000
          : NaN
    const label = /^\d+(\.\d+)?$/.test(raw) ? `${raw}ms` : raw
    badges.push({ label, tone: Number.isFinite(numericMs) && numericMs >= 500 ? 'slow' : 'latency' })
  }

  const service = pickFirstString(obj, SERVICE_KEYS)
  if (service) {
    const shortVal = service.value.length > 36 ? `…${service.value.slice(-34)}` : service.value
    badges.push({ label: shortVal, tone: 'meta' })
  }

  const headlineField = pickFirstString(obj, MESSAGE_KEYS)
  const headline = headlineField ? headlineField.value.replace(/\s+/g, ' ').slice(0, 220) : ''

  if (!badges.length && !headline) return undefined
  return { badges, headline }
}

// ============================================================================
// 5. Multiline Stack Trace Folding & XSS-Safe Diagnostic Semantic Tokenizer
// ============================================================================

export interface FoldedStackResult {
  foldable: boolean
  previewText: string
  hiddenLineCount: number
}

const STACK_FRAME_PATTERN = /^(\s+at\s+\S+|\s+\.{3}\s*\d+\s+more|\t+\S+\.go:\d+|File\s+"[^"]+",\s+line\s+\d+|goroutine\s+\d+\s+\[)/

export function analyzeStackFolding(message: string, minLines = 6): FoldedStackResult {
  if (!message.includes('\n')) {
    return { foldable: false, previewText: message, hiddenLineCount: 0 }
  }
  const rawLines = message.split('\n')
  if (rawLines.length < minLines) {
    return { foldable: false, previewText: message, hiddenLineCount: 0 }
  }
  const stackLineCount = rawLines.filter(line => STACK_FRAME_PATTERN.test(line)).length
  if (stackLineCount < 3) {
    return { foldable: false, previewText: message, hiddenLineCount: 0 }
  }

  // Keep the first 2 lines + any `Caused by:` / `panic:` root-cause lines (up to 3)
  const kept: string[] = rawLines.slice(0, 2)
  for (let i = 2; i < rawLines.length; i++) {
    const trimmed = rawLines[i]!.trimStart()
    if (/^(Caused by:|Suppressed:|panic:)/i.test(trimmed) && kept.length < 5) {
      kept.push(rawLines[i]!)
    }
  }
  const hiddenLineCount = Math.max(0, rawLines.length - kept.length)
  if (hiddenLineCount < 2) {
    return { foldable: false, previewText: message, hiddenLineCount: 0 }
  }
  return {
    foldable: true,
    previewText: kept.join('\n'),
    hiddenLineCount,
  }
}

export type SemanticTokenKind = 'plain' | 'exception' | 'httpErr' | 'latencySlow' | 'latency'

export interface SemanticTextSegment {
  text: string
  kind: SemanticTokenKind
}

const DIAGNOSTIC_TOKEN_REGEX =
  /(\b(?:Caused by:|panic:|[A-Za-z0-9_$.]*(?:Exception|Error|Panic))\b|\bHTTP\/\d(?:\.\d)?\s+[45]\d\d\b|\b(?:status|statusCode|code)[=:]\s*[45]\d\d\b|\b\d+(?:\.\d+)?\s*(?:ms|µs|us|s)\b)/g

export function tokenizeDiagnosticText(text: string): SemanticTextSegment[] {
  if (!text || text.length > 4000) return [{ text, kind: 'plain' }]
  const segments: SemanticTextSegment[] = []
  let lastIndex = 0

  for (const match of text.matchAll(DIAGNOSTIC_TOKEN_REGEX)) {
    const hit = match[0]
    const start = match.index ?? 0
    if (!hit) continue
    if (start > lastIndex) {
      segments.push({ text: text.slice(lastIndex, start), kind: 'plain' })
    }
    let kind: SemanticTokenKind = 'plain'
    if (/Exception|Error|Panic|Caused by:|panic:/i.test(hit)) {
      kind = 'exception'
    } else if (/^HTTP\/|status|code/i.test(hit)) {
      kind = 'httpErr'
    } else {
      const lower = hit.toLowerCase().trim()
      let ms = 0
      if (lower.endsWith('ms')) ms = parseFloat(lower)
      else if (lower.endsWith('µs') || lower.endsWith('us')) ms = parseFloat(lower) / 1000
      else if (lower.endsWith('s')) ms = parseFloat(lower) * 1000
      kind = ms >= 500 ? 'latencySlow' : 'latency'
    }
    segments.push({ text: hit, kind })
    lastIndex = start + hit.length
  }

  if (lastIndex < text.length) {
    segments.push({ text: text.slice(lastIndex), kind: 'plain' })
  }
  return segments.length ? segments : [{ text, kind: 'plain' }]
}

// ============================================================================
// 6. Quick Facets (Top Pods, Containers, Levels, and Extracted Fields)
// ============================================================================

export interface FacetBucket {
  value: string
  count: number
  percentage: number
  filter?: LoggingFieldFilter
}

export interface FacetGroup {
  key: string
  label: string
  source: 'label' | 'json' | 'logfmt' | 'level'
  buckets: FacetBucket[]
}

const FACET_CANDIDATE_FIELDS = new Set([
  'status',
  'status_code',
  'statusCode',
  'code',
  'method',
  'service',
  'app',
  'component',
  'module',
  'logger',
  'error_code',
  'errCode',
  'env',
])

export function computeLoadedLogFacets(lines: LoggingLogLine[], maxBuckets = 5): FacetGroup[] {
  const total = lines.length
  if (!total) return []

  const podCounts = new Map<string, number>()
  const containerCounts = new Map<string, number>()
  const levelCounts = new Map<string, number>()
  const structuredFieldCounts = new Map<string, { source: 'json' | 'logfmt'; values: Map<string, number> }>()

  // Sample at most first 1000 lines for structured body parsing so facet compute stays < 4ms
  const structuredLimit = Math.min(total, 1000)

  for (let i = 0; i < total; i++) {
    const line = lines[i]!
    if (line.pod) podCounts.set(line.pod, (podCounts.get(line.pod) || 0) + 1)
    if (line.container) containerCounts.set(line.container, (containerCounts.get(line.container) || 0) + 1)
    const lvl = normalizeLogLevel(line.level).toUpperCase()
    levelCounts.set(lvl, (levelCounts.get(lvl) || 0) + 1)

    if (i < structuredLimit && line.message) {
      // Check pure JSON (filterable by Loki `| json`) or logfmt
      const embedded = extractEmbeddedJson(line.message)
      if (embedded && !embedded.prefix && !Array.isArray(embedded.parsed)) {
        for (const [k, rawVal] of Object.entries(embedded.parsed as Record<string, unknown>)) {
          if (!FACET_CANDIDATE_FIELDS.has(k)) continue
          if (typeof rawVal !== 'string' && typeof rawVal !== 'number' && typeof rawVal !== 'boolean') continue
          const v = String(rawVal).trim()
          if (!v || v.length > 64) continue
          let entry = structuredFieldCounts.get(`json:${k}`)
          if (!entry) {
            entry = { source: 'json', values: new Map() }
            structuredFieldCounts.set(`json:${k}`, entry)
          }
          entry.values.set(v, (entry.values.get(v) || 0) + 1)
        }
      } else {
        const parsed = inspectLogFields(line.message)
        if (parsed.format === 'logfmt') {
          for (const [k, v] of parsed.fields) {
            if (!FACET_CANDIDATE_FIELDS.has(k) || !v || v.length > 64) continue
            let entry = structuredFieldCounts.get(`logfmt:${k}`)
            if (!entry) {
              entry = { source: 'logfmt', values: new Map() }
              structuredFieldCounts.set(`logfmt:${k}`, entry)
            }
            entry.values.set(v, (entry.values.get(v) || 0) + 1)
          }
        }
      }
    }
  }

  const toBuckets = (
    counts: Map<string, number>,
    denom: number,
    makeFilter?: (val: string) => LoggingFieldFilter | undefined,
  ): FacetBucket[] =>
    [...counts.entries()]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .slice(0, maxBuckets)
      .map(([value, count]) => ({
        value,
        count,
        percentage: Math.max(1, Math.round((count / Math.max(1, denom)) * 100)),
        filter: makeFilter?.(value),
      }))

  const groups: FacetGroup[] = []

  if (podCounts.size > 0) {
    groups.push({
      key: 'pod',
      label: 'Pod',
      source: 'label',
      buckets: toBuckets(podCounts, total, val => createLoggingFieldFilter('label', 'pod', val)),
    })
  }

  if (containerCounts.size > 1) {
    groups.push({
      key: 'container',
      label: '容器',
      source: 'label',
      buckets: toBuckets(containerCounts, total, val => createLoggingFieldFilter('label', 'container', val)),
    })
  }

  if (levelCounts.size > 1) {
    groups.push({
      key: 'level',
      label: '级别',
      source: 'level',
      buckets: toBuckets(levelCounts, total),
    })
  }

  // Top 2 highest-coverage structured fields
  const minStructuredHits = total <= 10 ? 1 : 2
  const rankedFields = [...structuredFieldCounts.entries()]
    .map(([compoundKey, info]) => {
      const fieldName = compoundKey.slice(compoundKey.indexOf(':') + 1)
      let totalHits = 0
      info.values.forEach(c => { totalHits += c })
      return { fieldName, source: info.source, values: info.values, totalHits }
    })
    .filter(item => item.totalHits >= minStructuredHits && item.values.size >= 1)
    .sort((a, b) => b.totalHits - a.totalHits)
    .slice(0, 2)

  for (const field of rankedFields) {
    groups.push({
      key: `${field.source}:${field.fieldName}`,
      label: field.fieldName,
      source: field.source,
      buckets: toBuckets(field.values, structuredLimit, val =>
        createLoggingFieldFilter(field.source, field.fieldName, val),
      ),
    })
  }

  return groups
}
