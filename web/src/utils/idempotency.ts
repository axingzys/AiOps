export const createIdempotencyKey = (prefix = 'opshub') => {
  const cryptoObj = globalThis.crypto as Crypto | undefined

  if (typeof cryptoObj?.randomUUID === 'function') {
    return `${prefix}-${cryptoObj.randomUUID()}`
  }

  if (typeof cryptoObj?.getRandomValues === 'function') {
    const bytes = new Uint8Array(16)
    cryptoObj.getRandomValues(bytes)
    bytes[6] = (bytes[6] & 0x0f) | 0x40
    bytes[8] = (bytes[8] & 0x3f) | 0x80

    const hex = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('')
    return `${prefix}-${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
  }

  return `${prefix}-${Date.now()}-${Math.random().toString(16).slice(2)}`
}
