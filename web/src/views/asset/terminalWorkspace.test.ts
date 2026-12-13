import { describe, expect, it } from 'vitest'
import { Terminal } from '@xterm/xterm'
import { readSavedTerminalTabs, terminalBufferText, uniqueTerminalLabel } from './terminalWorkspace'

describe('terminal workspace metadata', () => {
  it('does not reuse a closed window number or collide with a renamed session', () => {
    const counters = new Map<string, number>()
    const first = uniqueTerminalLabel('node', [], counters)
    const second = uniqueTerminalLabel('node', [first], counters)
    expect(uniqueTerminalLabel('node', [second], counters)).toBe('node (3)')
    expect(uniqueTerminalLabel('node', ['node (4)'], counters)).toBe('node (5)')
  })

  it('restores only bounded host references and labels, never command or credential data', () => {
    expect(readSavedTerminalTabs('{bad')).toEqual([])
    expect(readSavedTerminalTabs('{}')).toEqual([])
    expect(readSavedTerminalTabs(JSON.stringify([
      { hostId: 12, label: 'node', token: 'discard', command: 'discard' },
      null, { hostId: -1, label: 'invalid' }, { hostId: 2, label: '' },
    ]))).toEqual([{ hostId: 12, label: 'node' }])
    expect(readSavedTerminalTabs(JSON.stringify(Array(100).fill({ hostId: 1, label: 'node' })))).toHaveLength(32)
  })

  it('exports soft-wrapped output, Chinese text and indentation without escape codes', async () => {
    const terminal = new Terminal({ cols: 10, rows: 3, allowProposedApi: true })
    try {
      await new Promise<void>(resolve => terminal.write('  abcdefghijk\r\n\x1b[32m中文输出\x1b[0m\r\n', resolve))
      expect(terminalBufferText(terminal.buffer.active)).toBe('  abcdefghijk\n中文输出')
    } finally { terminal.dispose() }
  })
})
