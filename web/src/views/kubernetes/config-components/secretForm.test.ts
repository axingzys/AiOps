import { describe, expect, it } from 'vitest'
import { secretFormData, SECRET_REDACTED } from './secretForm'

describe('Secret edit form', () => {
  it('preserves hidden values and explicitly deletes removed keys', () => {
    expect(secretFormData([{ key: 'config', value: SECRET_REDACTED }], ['config', 'old'])).toEqual({ config: SECRET_REDACTED, old: null })
  })
  it('rejects renamed placeholders', () => {
    expect(() => secretFormData([{ key: 'renamed', value: SECRET_REDACTED }], ['old'])).toThrow()
  })
  it('encodes Unicode and preserves an intentional empty value', () => {
    expect(secretFormData([{ key: 'text', value: '中文' }, { key: 'empty', value: '' }])).toEqual({ text: '5Lit5paH', empty: '' })
  })
})
