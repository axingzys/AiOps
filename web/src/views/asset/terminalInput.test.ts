import { afterEach, describe, expect, it, vi } from 'vitest'
import { bindTerminalInput } from './terminalInput'

function setupInput() {
  const container = document.createElement('div')
  const textarea = document.createElement('textarea')
  container.append(textarea)
  let emitKey: (event: { key: string; domEvent: KeyboardEvent }) => void = () => {}
  let emitData: (data: string) => void = () => {}
  const terminal = {
    textarea,
    onKey(listener: typeof emitKey) {
      emitKey = listener
      return { dispose: () => { emitKey = () => {} } }
    },
    onData(listener: typeof emitData) {
      emitData = listener
      return { dispose: () => { emitData = () => {} } }
    },
    paste: vi.fn((text: string) => emitData(`\x1b[200~${text}\x1b[201~`)),
    hasSelection: () => false,
    attachCustomKeyEventHandler() {},
  } satisfies Parameters<typeof bindTerminalInput>[0]
  const onInput = vi.fn()
  const onPaste = vi.fn()
  const binding = bindTerminalInput(terminal, container, onInput, onPaste)
  return {
    textarea, onInput, onPaste, binding,
    key: (key: string) => emitKey({ key, domEvent: new KeyboardEvent('keydown') }),
    data: (data: string) => emitData(data),
  }
}

afterEach(() => vi.useRealTimers())

describe('terminal input origins', () => {
  it('broadcasts keyboard control sequences once while keeping device and focus reports local', () => {
    const input = setupInput()
    for (const key of ['a', '\r', '\x7f', '\x03', '\x1b[A']) {
      input.key(key)
      input.data(key)
      expect(input.onInput).toHaveBeenLastCalledWith(key, true)
    }
    for (const report of ['\x1b[1;1R', '\x1b[?1;2c', '\x1b[I', '\x1b[<0;1;1M']) {
      input.data(report)
      expect(input.onInput).toHaveBeenLastCalledWith(report, false)
    }
    expect(input.onInput).toHaveBeenCalledTimes(9)
    input.binding.dispose()
  })

  it('only treats text matched to a browser input event as user input', () => {
    const input = setupInput()
    input.textarea.dispatchEvent(new InputEvent('input', { data: '中文🙂', inputType: 'insertText', bubbles: true }))
    input.data('\x1b[0n')
    input.data('中文🙂')
    input.data('中文🙂')
    expect(input.onInput.mock.calls).toEqual([
      ['\x1b[0n', false], ['中文🙂', true], ['中文🙂', false],
    ])
    input.binding.dispose()
  })

  it('recognizes delayed IME commits even when compositionend data differs from the textarea', async () => {
    vi.useFakeTimers()
    const input = setupInput()
    input.textarea.value = 'prefix'
    input.textarea.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true }))
    input.textarea.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true, data: '候选' }))
    input.textarea.value = 'prefix中文'
    setTimeout(() => input.data('中文'), 0)
    await vi.runAllTimersAsync()
    expect(input.onInput).toHaveBeenCalledExactlyOnceWith('中文', true)
    input.data('候选')
    expect(input.onInput).toHaveBeenLastCalledWith('候选', false)
    input.binding.dispose()
  })

  it('recognizes IME deletion without a composition event', () => {
    const input = setupInput()
    input.textarea.value = 'text'
    input.textarea.dispatchEvent(new KeyboardEvent('keydown', { keyCode: 229, bubbles: true }))
    input.textarea.value = 'tex'
    input.textarea.dispatchEvent(new InputEvent('input', { inputType: 'deleteContentBackward', bubbles: true }))
    input.data('\x7f')
    expect(input.onInput).toHaveBeenCalledExactlyOnceWith('\x7f', true)
    input.binding.dispose()
  })

  it('handles paste separately and never rebroadcasts a target terminal paste', () => {
    const input = setupInput()
    const clipboardData = new DataTransfer()
    clipboardData.setData('text/plain', 'echo hello\n')
    const nativePaste = vi.fn()
    input.textarea.addEventListener('paste', nativePaste)
    input.textarea.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
    expect(input.onPaste).toHaveBeenCalledExactlyOnceWith('echo hello\n')
    expect(nativePaste).not.toHaveBeenCalled()
    input.binding.paste('echo hello\n')
    expect(input.onInput).toHaveBeenCalledExactlyOnceWith('\x1b[200~echo hello\n\x1b[201~', false)
    input.binding.dispose()
  })

  it('cleans up pending input, listeners and subscriptions on disposal', async () => {
    vi.useFakeTimers()
    const input = setupInput()
    input.textarea.dispatchEvent(new InputEvent('input', { data: 'a', bubbles: true }))
    input.binding.dispose()
    await vi.runAllTimersAsync()
    input.key('a')
    input.data('a')
    const clipboardData = new DataTransfer()
    clipboardData.setData('text/plain', 'a')
    input.textarea.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true }))
    expect(input.onInput).not.toHaveBeenCalled()
    expect(input.onPaste).not.toHaveBeenCalled()
  })
})
