import { describe, expect, it } from 'vitest'
import { inspectLogFields, normalizeLogLevel } from './loggingPresentation'

describe('log detail presentation', () => {
  it('reads logfmt fields with spaces, quoted escapes and empty values', () => {
    const result = inspectLogFields(
      String.raw`level=info msg="request \"ready\" now" empty="" path=/api?x=1`,
    )
    expect(result).toEqual({
      format: 'logfmt',
      fields: [
        ['level', 'info'],
        ['msg', 'request "ready" now'],
        ['empty', ''],
        ['path', '/api?x=1'],
      ],
    })
  })

  it('keeps nested JSON values and plain text intact', () => {
    expect(
      inspectLogFields(
        '{"level":"warn","meta":{"retry":2},"ok":false,"value":null}',
      ),
    ).toEqual({
      format: 'JSON',
      fields: [
        ['level', 'warn'],
        ['meta', '{\n  "retry": 2\n}'],
        ['ok', 'false'],
        ['value', 'null'],
      ],
    })
    expect(inspectLogFields('ordinary log without fields')).toEqual({
      format: '文本',
      fields: [],
    })
    expect(inspectLogFields('msg="unfinished')).toEqual({
      format: '文本',
      fields: [],
    })
  })

  it('bounds the number of fields without changing the original message', () => {
    const original = Array.from(
      { length: 120 },
      (_, i) => `field${i}=value${i}`,
    ).join(' ')
    const fields = inspectLogFields(original).fields
    expect(fields).toHaveLength(100)
    expect(fields[fields.length - 1]).toEqual(['field99', 'value99'])
    expect(original).toContain('field119=value119')
  })

  it('shows common level aliases consistently', () => {
    expect(
      ['WARNING', 'WARN', 'FATAL', 'critical', 'Trace', undefined].map(
        normalizeLogLevel,
      ),
    ).toEqual(['warn', 'warn', 'error', 'error', 'debug', 'log'])
  })
})
