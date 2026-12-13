import type { Terminal } from '@xterm/xterm'

/**
 * xterm's onData also emits device reports and focus/mouse reports. Only data
 * matched to a keyboard or text-input event may be broadcast. Keep paste
 * separate so each receiving terminal applies its own bracketed-paste mode.
 */
export function bindTerminalInput(
  terminal: Pick<Terminal, 'onKey' | 'onData' | 'textarea' | 'paste' | 'hasSelection' | 'attachCustomKeyEventHandler'>,
  container: HTMLElement,
  onInput: (data: string, userInput: boolean) => void,
  onPaste: (text: string) => void,
) {
  const pendingText = new Set<string>()
  let keyData: string | undefined
  let previousValue = ''
  let compositionStart: number | undefined
  let pasting = false
  let disposed = false
  let clearTimer: ReturnType<typeof setTimeout> | undefined

  const rememberText = (text?: string | null) => {
    if (!text || disposed) return
    pendingText.add(text)
    // IME commits are emitted by xterm in a zero-delay timer. Schedule cleanup
    // after its event handler has queued that timer, without a timing heuristic.
    queueMicrotask(() => {
      if (disposed) return
      clearTimeout(clearTimer)
      clearTimer = setTimeout(() => pendingText.clear(), 0)
    })
  }

  const handleKeydown = () => {
    previousValue = terminal.textarea?.value || ''
    if (compositionStart !== undefined) {
      rememberText(previousValue.substring(compositionStart))
    }
  }
  const handleCompositionStart = () => {
    compositionStart = terminal.textarea?.value.length || 0
  }
  const handleCompositionEnd = (event: CompositionEvent) => {
    rememberText(event.data)
    const start = compositionStart
    compositionStart = undefined
    // Some IMEs update the textarea after compositionend has propagated.
    queueMicrotask(() => {
      if (start !== undefined) rememberText(terminal.textarea?.value.substring(start))
    })
  }
  const handleTextInput = (event: InputEvent) => {
    rememberText(event.data)
    const value = terminal.textarea?.value || ''
    if (compositionStart !== undefined) {
      rememberText(value.substring(compositionStart))
    } else if (value !== previousValue) {
      // xterm also commits punctuation/deletion through textarea changes when
      // an IME sends keyCode 229 without a compositionstart event.
      rememberText(value.length < previousValue.length ? '\x7f' : value.replace(previousValue, ''))
    }
  }
  const handlePaste = (event: ClipboardEvent) => {
    if (!event.clipboardData) return
    event.preventDefault()
    event.stopImmediatePropagation()
    onPaste(event.clipboardData.getData('text/plain'))
  }

  const usesMacShortcuts = navigator.platform.startsWith('Mac')
  terminal.attachCustomKeyEventHandler(event => {
    if (disposed || usesMacShortcuts || !event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.isComposing) {
      return true
    }
    // Keep the browser's native clipboard event so that copy uses xterm's
    // selection and paste goes through handlePaste exactly once, even on HTTP.
    const key = event.key.toLowerCase()
    if (key === 'v') return false
    if (key === 'c') return !terminal.hasSelection()
    return true
  })

  const keySubscription = terminal.onKey(({ key }) => {
    keyData = key
    queueMicrotask(() => { keyData = undefined })
  })
  const dataSubscription = terminal.onData(data => {
    const userInput = !pasting && (keyData === data || pendingText.has(data))
    keyData = undefined
    pendingText.delete(data)
    onInput(data, userInput)
  })

  container.addEventListener('keydown', handleKeydown, true)
  container.addEventListener('compositionstart', handleCompositionStart, true)
  container.addEventListener('compositionend', handleCompositionEnd, true)
  container.addEventListener('input', handleTextInput, true)
  container.addEventListener('paste', handlePaste, true)

  return {
    paste(text: string) {
      pasting = true
      try {
        terminal.paste(text)
      } finally {
        pasting = false
      }
    },
    dispose() {
      disposed = true
      clearTimeout(clearTimer)
      pendingText.clear()
      keySubscription.dispose()
      dataSubscription.dispose()
      container.removeEventListener('keydown', handleKeydown, true)
      container.removeEventListener('compositionstart', handleCompositionStart, true)
      container.removeEventListener('compositionend', handleCompositionEnd, true)
      container.removeEventListener('input', handleTextInput, true)
      container.removeEventListener('paste', handlePaste, true)
    },
  }
}
