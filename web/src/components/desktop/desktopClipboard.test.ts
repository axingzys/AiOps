import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  MAX_CLIPBOARD_FILE_BYTES,
  MAX_CLIPBOARD_IMAGE_BYTES,
  MAX_CLIPBOARD_TEXT_LENGTH,
  MAX_CLIPBOARD_UPLOAD_FILE_BYTES,
  classifyPasteClipboardData,
  formatClipboardBytes,
  friendlyClipboardFileError,
  normalizeRemoteClipboardFiles,
  saveDownloadedClipboardBlob,
  writeLocalClipboardText,
} from './desktopClipboard'

describe('desktopClipboard helpers', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('writes via navigator.clipboard.writeText in secure contexts', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('isSecureContext', true)
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: true })
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })

    await expect(writeLocalClipboardText('dffsfsdf')).resolves.toBe(true)
    expect(writeText).toHaveBeenCalledWith('dffsfsdf')
  })

  it('falls back to execCommand("copy") on plain HTTP and restores previous focus', async () => {
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: false })
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
    const hostButton = document.createElement('button')
    document.body.appendChild(hostButton)
    hostButton.focus()

    let copiedValue = ''
    ;(document as Document & { execCommand: (cmd: string) => boolean }).execCommand = vi.fn((cmd: string) => {
      expect(cmd).toBe('copy')
      const active = document.activeElement as HTMLTextAreaElement | null
      copiedValue = active?.value || ''
      return true
    })

    try {
      await expect(writeLocalClipboardText('http-copied-text', { restoreFocus: () => hostButton })).resolves.toBe(true)
      expect(copiedValue).toBe('http-copied-text')
      expect(document.activeElement).toBe(hostButton)
      expect(document.querySelectorAll('textarea')).toHaveLength(0)
    } finally {
      hostButton.remove()
    }
  })

  it('preserves original FileGroupDescriptorW indices while filtering directories and flagging oversized files', () => {
    const { items, skippedDirectories } = normalizeRemoteClipboardFiles([
      { name: 'logs', size: 0, lastModified: 0, isDirectory: true },
      { name: 'clash配置.yaml', path: 'logs', size: 1536, lastModified: 100, isDirectory: false },
      { name: 'huge.iso', size: MAX_CLIPBOARD_FILE_BYTES + 1, lastModified: 200, isDirectory: false },
    ])

    expect(skippedDirectories).toBe(1)
    expect(items).toHaveLength(2)
    expect(items[0]).toMatchObject({
      fileIndex: 1,
      name: 'clash配置.yaml',
      displayPath: 'logs\\clash配置.yaml',
      size: 1536,
      oversized: false,
    })
    expect(items[1]).toMatchObject({
      fileIndex: 2,
      name: 'huge.iso',
      oversized: true,
    })
  })

  it('formats byte sizes and translates lock/limit errors', () => {
    expect(formatClipboardBytes(0)).toBe('0 B')
    expect(formatClipboardBytes(512)).toBe('512 B')
    expect(formatClipboardBytes(2048)).toBe('2.0 KiB')
    expect(formatClipboardBytes(5 * 1024 * 1024)).toBe('5.0 MiB')
    expect(friendlyClipboardFileError(new Error('File size exceeds maximum download limit'), 'a.zip')).toContain('256 MiB')
    expect(friendlyClipboardFileError(new Error('Clipboard lock expired'), 'b.txt')).toContain('重新按 Ctrl+C')
  })

  it('triggers anchor download and schedules object URL cleanup', () => {
    vi.useFakeTimers()
    const createUrl = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:opshub-test')
    const revokeUrl = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    saveDownloadedClipboardBlob(new Blob(['hello']), 'dir\\1.ovpn')
    expect(createUrl).toHaveBeenCalledOnce()
    expect(clickSpy).toHaveBeenCalledOnce()
    expect(revokeUrl).not.toHaveBeenCalled()
    vi.advanceTimersByTime(10_000)
    expect(revokeUrl).toHaveBeenCalledWith('blob:opshub-test')
    vi.useRealTimers()
  })

  it('classifies local paste data across text, rich office text, screenshot bitmap, oversized image downgrade, files, and directories', () => {
    const makeDataTransfer = (opts: {
      text?: string
      files?: File[]
      items?: Array<{ kind: string; file?: File | null; isDirectory?: boolean; entryName?: string }>
    }) => ({
      getData: (type: string) => (type === 'text/plain' ? (opts.text ?? '') : ''),
      files: opts.files ?? [],
      items: (opts.items ?? (opts.files ?? []).map(file => ({ kind: 'file', file }))).map(item => ({
        kind: item.kind,
        getAsFile: () => item.file ?? null,
        webkitGetAsEntry: item.isDirectory !== undefined
          ? () => ({ isDirectory: item.isDirectory, name: item.entryName || item.file?.name })
          : undefined,
      })),
    } as unknown as DataTransfer)

    expect(classifyPasteClipboardData(makeDataTransfer({ text: 'echo hello' }))).toEqual({
      kind: 'text',
      text: 'echo hello',
    })

    expect(classifyPasteClipboardData(makeDataTransfer({ text: 'a'.repeat(MAX_CLIPBOARD_TEXT_LENGTH + 1) }))).toMatchObject({
      kind: 'oversized-text',
    })

    const screenshot = new File([new Uint8Array([137, 80, 78, 71])], 'image.png', { type: 'image/png' })
    expect(classifyPasteClipboardData(makeDataTransfer({ files: [screenshot] }))).toEqual({
      kind: 'image',
      blob: screenshot,
    })

    // Rich spreadsheet/office copy includes both text/plain and synthesized image.png preview; text wins.
    expect(classifyPasteClipboardData(makeDataTransfer({ text: 'A1\tB1', files: [screenshot] }))).toEqual({
      kind: 'text',
      text: 'A1\tB1',
    })

    // Oversized image (> 32 MiB, <= 2 GiB) auto-downgrades to streaming file paste.
    const hugePng = new File(['x'], 'image.png', { type: 'image/png' })
    Object.defineProperty(hugePng, 'size', { value: MAX_CLIPBOARD_IMAGE_BYTES + 1024 })
    expect(classifyPasteClipboardData(makeDataTransfer({ files: [hugePng] }))).toEqual({
      kind: 'files',
      files: [hugePng],
      downgradedFromOversizedImage: true,
    })

    // Named local files (including named .png <= 32 MiB and multi-files) paste as files.
    const namedPng = new File([new Uint8Array([1, 2, 3])], 'architecture.png', { type: 'image/png' })
    const yamlFile = new File(['port: 7890'], 'clash配置.yaml', { type: 'application/x-yaml' })
    expect(classifyPasteClipboardData(makeDataTransfer({ files: [namedPng, yamlFile] }))).toEqual({
      kind: 'files',
      files: [namedPng, yamlFile],
    })

    // > 2 GiB file is rejected before transfer.
    const over2GiB = new File(['x'], 'vm-disk.vhdx')
    Object.defineProperty(over2GiB, 'size', { value: MAX_CLIPBOARD_UPLOAD_FILE_BYTES + 1 })
    expect(classifyPasteClipboardData(makeDataTransfer({ files: [over2GiB] }))).toMatchObject({
      kind: 'oversized-file',
      fileName: 'vm-disk.vhdx',
    })

    // Copied directory is rejected with zip guidance.
    expect(classifyPasteClipboardData(makeDataTransfer({
      items: [{ kind: 'file', file: null, isDirectory: true, entryName: 'win7导出' }],
    }))).toEqual({
      kind: 'directory',
      name: 'win7导出',
    })
  })
})
