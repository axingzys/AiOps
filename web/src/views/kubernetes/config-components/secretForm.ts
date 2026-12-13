export const SECRET_REDACTED = '<redacted>'

export function secretFormData(rows: { key: string; value: string }[], originalKeys: string[] = []) {
  const result: Record<string, string | null> = {}
  for (const row of rows) {
    if (!row.key) continue
    if (Object.prototype.hasOwnProperty.call(result, row.key)) throw new Error('Secret 数据键不能重复')
    if (row.value === SECRET_REDACTED) {
      if (!originalKeys.includes(row.key)) throw new Error('新增或重命名字段需要填写新值')
      result[row.key] = SECRET_REDACTED
      continue
    }
    let encoded = false
    try { encoded = btoa(atob(row.value)) === row.value } catch { /* plain text */ }
    result[row.key] = encoded ? row.value : btoa(Array.from(new TextEncoder().encode(row.value), b => String.fromCharCode(b)).join(''))
  }
  for (const key of originalKeys) {
    if (!Object.prototype.hasOwnProperty.call(result, key)) result[key] = null
  }
  return result
}
