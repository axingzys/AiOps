import type { IBuffer } from '@xterm/xterm'

/** Export the retained buffer, joining soft-wrapped rows without losing indentation. */
export function terminalBufferText(buffer: IBuffer) {
  const lines: string[] = []
  for (let row = 0; row < buffer.length; row++) {
    const line = buffer.getLine(row)
    if (!line) continue
    // Preserve trailing cells on wrapped rows; they can be part of a command.
    const text = line.translateToString(!buffer.getLine(row + 1)?.isWrapped)
    if (line.isWrapped && lines.length) lines[lines.length - 1] += text
    else lines.push(text)
  }
  return lines.join('\n').replace(/\n+$/, '')
}

export interface SavedTerminalTab { hostId: number; label: string }

export function readSavedTerminalTabs(raw: string | null): SavedTerminalTab[] {
  try {
    const value: unknown = JSON.parse(raw || '[]')
    if (!Array.isArray(value)) return []
    return value.filter(item => Number.isSafeInteger(item?.hostId) && item.hostId > 0
      && typeof item.label === 'string' && item.label.length > 0 && item.label.length <= 80)
      .slice(0, 32).map(({ hostId, label }) => ({ hostId, label }))
  } catch { return [] }
}

export function uniqueTerminalLabel(base: string, labels: string[], counters: Map<string, number>) {
  let number = (counters.get(base) || 0) + 1
  let label = number === 1 ? base : `${base} (${number})`
  while (labels.includes(label)) label = `${base} (${++number})`
  counters.set(base, number)
  return label
}
