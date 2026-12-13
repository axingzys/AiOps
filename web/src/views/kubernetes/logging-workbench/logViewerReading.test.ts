import { describe, expect, it } from 'vitest'
import type { LoggingLogLine } from '@/api/kubernetes'
import { countAddedLogRows, findLogRowIndexes, highlightLogText, literalLogPattern } from './logViewerReading'

const line = (message: string): LoggingLogLine => ({ timestamp: '2026-10-13T00:00:00Z', unixNano: '1', message })

describe('loaded log reading helpers', () => {
  it('finds literal text once per matching row, with an independent case option', () => {
    const rows = [line('needle NEEDLE'), line('NEEDLE'), line('.* [foo]'), line('not a match')]
    expect(findLogRowIndexes(rows, 'needle', false)).toEqual([0, 1])
    expect(findLogRowIndexes(rows, 'needle', true)).toEqual([0])
    expect(findLogRowIndexes(rows, '.* [foo]', false)).toEqual([2])
    expect(findLogRowIndexes(rows, '', false)).toEqual([])
  })

  it('preserves both overlapping highlights and literal HTML as text fragments', () => {
    const value = '<img src=x> checkout failed'
    const pieces = highlightLogText(value, /checkout/g, literalLogPattern('out failed', true, true))
    expect(pieces).toEqual([
      { text: '<img src=x> ', match: false, localMatch: false },
      { text: 'check', match: true, localMatch: false },
      { text: 'out', match: true, localMatch: true },
      { text: ' failed', match: false, localMatch: true },
    ])
    expect(pieces.map(part => part.text).join('')).toBe(value)
    expect(highlightLogText('')).toEqual([{ text: '', match: false, localMatch: false }])
  })

  it('counts new occurrences through fixed-size live buffer replacement without dropping duplicate logs', () => {
    const a = line('same'), b = line('same'), c = line('same'), d = line('last')
    expect(countAddedLogRows([a, b, c], [b, c, d])).toBe(1)
    expect(countAddedLogRows([a, b], [a, b])).toBe(0)
    expect(countAddedLogRows([a, b], [a, b, b])).toBe(1)
    expect(countAddedLogRows([a, b], [])).toBe(0)
    expect(countAddedLogRows([a, b], [line('same'), line('same')])).toBe(2)
  })
})
