export function normalizeLogLevel(value?: string): string {
  const level = value?.toLowerCase() || ''
  if (['error', 'err', 'fatal', 'critical', 'panic'].includes(level))
    return 'error'
  if (['warn', 'warning'].includes(level)) return 'warn'
  if (['debug', 'trace'].includes(level)) return 'debug'
  return level === 'info' ? 'info' : 'log'
}

export type LogFields = {
  format: 'JSON' | 'logfmt' | '文本'
  fields: [string, string][]
}

export function inspectLogFields(message: string): LogFields {
  const trimmed = message.trim()
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      const value = JSON.parse(trimmed)
      return {
        format: 'JSON',
        fields: Object.entries(value)
          .slice(0, 100)
          .map(([key, entry]) => [
            key,
            typeof entry === 'string' ? entry : JSON.stringify(entry, null, 2),
          ]),
      }
    } catch {
      /* An incomplete JSON line remains available as its original text. */
    }
  } else if (trimmed.endsWith('}')) {
    let idx = trimmed.indexOf('{')
    let attempts = 0
    while (idx > 0 && idx < trimmed.length - 1 && attempts < 4) {
      attempts++
      try {
        const value = JSON.parse(trimmed.slice(idx))
        if (value && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).length > 0) {
          return {
            format: 'JSON',
            fields: Object.entries(value)
              .slice(0, 100)
              .map(([key, entry]) => [
                key,
                typeof entry === 'string' ? entry : JSON.stringify(entry, null, 2),
              ]),
          }
        }
      } catch {
        /* Try next brace in prefixed log line. */
      }
      idx = trimmed.indexOf('{', idx + 1)
    }
  }
  const fields: [string, string][] = []
  const pattern =
    /(?:^|\s)([A-Za-z_][\w.-]*)=(?:"((?:\\.|[^"\\])*)"|([^\s"]+))(?=\s|$)/g
  for (const match of message.matchAll(pattern)) {
    let value = match[3] ?? match[2] ?? ''
    if (match[2] !== undefined) {
      try {
        value = JSON.parse(`"${match[2]}"`)
      } catch {
        /* Preserve unsupported escapes. */
      }
    }
    fields.push([match[1], value])
    if (fields.length === 100) break
  }
  return { format: fields.length ? 'logfmt' : '文本', fields }
}

export async function copyLogText(value: string, container: HTMLElement = document.body): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(value)
    return true
  } catch {
    // OpsHub is also served over HTTP, where the modern clipboard API is unavailable.
    const focus = document.activeElement as HTMLElement | null
    const input = document.createElement('textarea')
    input.value = value
    input.setAttribute('readonly', '')
    input.style.cssText = 'position:fixed;left:-9999px;top:0;opacity:0'
    container.appendChild(input)
    try {
      input.select()
      return document.execCommand('copy')
    } catch {
      return false
    } finally {
      input.remove()
      focus?.focus({ preventScroll: true })
    }
  }
}
