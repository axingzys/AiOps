import { describe, expect, it } from 'vitest'
import {
  appendLoggingFieldFilter,
  createLoggingFieldFilter,
  loggingMessageFieldFilters,
  normalizeLoggingFieldFilters,
} from './loggingFieldFilters'

describe('controlled field filters', () => {
  it('preserves exact scalar values and bounds UTF-8 input', () => {
    expect(createLoggingFieldFilter('json', 'request_id', ' a"b\\c ')).toEqual({ source: 'json', field: 'request_id', operator: 'eq', value: ' a"b\\c ' })
    expect(createLoggingFieldFilter('label', 'empty', '')?.value).toBe('')
    expect(createLoggingFieldFilter('json', 'message', '中'.repeat(170))).toBeDefined()
    expect(createLoggingFieldFilter('json', 'message', '中'.repeat(171))).toBeUndefined()
    for (const field of ['nested.key', 'a-b', '9key', 'x'.repeat(129)]) {
      expect(createLoggingFieldFilter('json', field, 'value')).toBeUndefined()
    }
    for (const value of ['a\nb', 'a\rb', '\u0000', {}, [], 7, null]) {
      expect(createLoggingFieldFilter('json', 'key', value)).toBeUndefined()
    }
  })

  it('offers JSON actions only for addressable top-level scalars', () => {
    expect(loggingMessageFieldFilters('{"status":500,"ok":false,"empty":"","nested":{"x":1},"items":[1],"nullish":null,"a.b":"no"}')).toEqual([
      { source: 'json', field: 'status', operator: 'eq', value: '500' },
      { source: 'json', field: 'ok', operator: 'eq', value: 'false' },
      { source: 'json', field: 'empty', operator: 'eq', value: '' },
    ])
    expect(loggingMessageFieldFilters('["value"]')).toEqual([])
    expect(loggingMessageFieldFilters('plain message')).toEqual([])
    expect(loggingMessageFieldFilters('{broken')).toEqual([])
  })

  it('handles escaped logfmt values while excluding ambiguous repeated keys', () => {
    expect(loggingMessageFieldFilters('msg="hello world" ok=true empty="" a.b=no repeated=first repeated=second')).toEqual([
      { source: 'logfmt', field: 'msg', operator: 'eq', value: 'hello world' },
      { source: 'logfmt', field: 'ok', operator: 'eq', value: 'true' },
      { source: 'logfmt', field: 'empty', operator: 'eq', value: '' },
    ])
  })

  it('limits shared contexts, removes unsupported properties, and appends without mutation', () => {
    const valid = createLoggingFieldFilter('label', 'pod', 'api-1')!
    expect(normalizeLoggingFieldFilters([{ ...valid, raw: 'drop' }, valid, { ...valid, source: 'raw' }, { ...valid, operator: 'regex' }, { ...valid, operator: undefined }])).toEqual([valid])
    expect(normalizeLoggingFieldFilters('['.repeat(40_001))).toEqual([])
    expect(normalizeLoggingFieldFilters(JSON.stringify({ filters: [valid] }))).toEqual([])
    const original = [valid]
    expect(appendLoggingFieldFilter(original, valid)).toEqual(original)
    const updated = appendLoggingFieldFilter(original, { ...valid, operator: 'neq' })
    expect(updated).toHaveLength(2)
    expect(original).toHaveLength(1)
    updated[0].value = 'changed'
    expect(original[0].value).toBe('api-1')
    const full = Array.from({ length: 8 }, (_, index) => ({ ...valid, value: String(index) }))
    expect(appendLoggingFieldFilter(full, valid)).toHaveLength(8)
    expect(normalizeLoggingFieldFilters([...full, valid])).toHaveLength(8)
  })
})
