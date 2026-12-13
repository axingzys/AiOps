import type { LoggingLogLine } from '@/api/kubernetes'
import type { LogIdentifierRange } from './loggingTraceNavigation'

export function literalLogPattern(value: string, caseSensitive = false, global = false): RegExp | undefined {
  if (!value) return
  return new RegExp(value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), `${global ? 'g' : ''}${caseSensitive ? '' : 'i'}`)
}

export function findLogRowIndexes(
  lines: LoggingLogLine[],
  value: string,
  caseSensitive: boolean,
  customPattern?: RegExp,
): number[] {
  const rawPattern = customPattern ?? literalLogPattern(value, caseSensitive)
  if (!rawPattern) return []
  const pattern = rawPattern.flags.includes('g')
    ? new RegExp(rawPattern.source, rawPattern.flags.replace(/g/g, ''))
    : rawPattern
  return lines.flatMap((line, index) => (pattern.test(line.message) ? [index] : []))
}

/** Count arriving occurrences even when a ring buffer keeps the same length. */
export function countAddedLogRows(previous: LoggingLogLine[], current: LoggingLogLine[]): number {
  const available = new Map<LoggingLogLine, number>()
  previous.forEach(line => available.set(line, (available.get(line) || 0) + 1))
  let added = 0
  current.forEach(line => {
    const count = available.get(line) || 0
    if (count) available.set(line, count - 1)
    else added++
  })
  return added
}

export interface LogHighlightPart { text: string; match: boolean; localMatch: boolean }

/** Build text fragments, never HTML; overlapping local and query hits both survive. */
export function highlightLogText(message: string, queryPattern?: RegExp, localPattern?: RegExp): LogHighlightPart[] {
  const events = new Map<number, [number, number]>([[0, [0, 0]], [message.length, [0, 0]]])
  for (const [kind, pattern] of [queryPattern, localPattern].entries()) {
    if (!pattern) continue
    const expression = new RegExp(pattern.source, pattern.flags.includes('g') ? pattern.flags : `${pattern.flags}g`)
    for (const hit of message.matchAll(expression)) {
      if (!hit[0].length) continue
      const start = hit.index!, end = start + hit[0].length
      const opening = events.get(start) || [0, 0]
      const closing = events.get(end) || [0, 0]
      opening[kind]++
      closing[kind]--
      events.set(start, opening as [number, number])
      events.set(end, closing as [number, number])
    }
  }
  const boundaries = [...events.keys()].sort((a, b) => a - b)
  const parts: LogHighlightPart[] = []
  let query = 0, local = 0
  for (let index = 0; index < boundaries.length - 1; index++) {
    const start = boundaries[index]!, end = boundaries[index + 1]!
    const changes = events.get(start)!
    query += changes[0]
    local += changes[1]
    const part = { text: message.slice(start, end), match: query > 0, localMatch: local > 0 }
    const last = parts[parts.length - 1]
    if (last && last.match === part.match && last.localMatch === part.localMatch) last.text += part.text
    else parts.push(part)
  }
  return parts.length ? parts : [{ text: message, match: false, localMatch: false }]
}

interface LogHighlightGroup {
  parts: LogHighlightPart[]
  identifier?: LogIdentifierRange
}

/** Keep an ID in one selectable element, even when search highlighting splits its text. */
export function groupLogHighlights(
  message: string,
  identifiers: LogIdentifierRange[],
  queryPattern?: RegExp,
  localPattern?: RegExp,
): LogHighlightGroup[] {
  const highlights = highlightLogText(message, queryPattern, localPattern)
  if (!identifiers.length) return [{ parts: highlights }]

  const groups: LogHighlightGroup[] = []
  let offset = 0
  let partIndex = 0
  let partStart = 0
  function append(end: number, identifier?: LogIdentifierRange) {
    if (end <= offset) return
    const parts: LogHighlightPart[] = []
    while (offset < end) {
      const part = highlights[partIndex]!
      const partEnd = partStart + part.text.length
      const sliceEnd = Math.min(end, partEnd)
      parts.push({ ...part, text: part.text.slice(offset - partStart, sliceEnd - partStart) })
      offset = sliceEnd
      if (offset === partEnd) {
        partIndex++
        partStart = partEnd
      }
    }
    groups.push({ parts, identifier })
  }
  for (const identifier of identifiers) {
    append(identifier.start)
    append(identifier.end, identifier)
  }
  append(message.length)
  return groups
}
