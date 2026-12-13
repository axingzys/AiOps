export const MAX_CLIPBOARD_TEXT_LENGTH = 1024 * 1024
export const MAX_CLIPBOARD_FILE_BYTES = 256 * 1024 * 1024
export const MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES = 2 * 1024 * 1024 * 1024
export const MAX_CLIPBOARD_IMAGE_BYTES = 32 * 1024 * 1024
export const MAX_CLIPBOARD_UPLOAD_FILE_BYTES = 2 * 1024 * 1024 * 1024

export interface DiskDownloadWritable {
  write(chunk: Uint8Array): Promise<void>
  close(): Promise<void>
  abort?(reason?: unknown): Promise<void>
}

export function canStreamDownloadToDisk(): boolean {
  return typeof window !== 'undefined' && typeof (window as Window & { showSaveFilePicker?: unknown }).showSaveFilePicker === 'function'
}

export async function promptDiskDownloadWritable(suggestedName: string): Promise<DiskDownloadWritable | 'cancelled' | null> {
  if (!canStreamDownloadToDisk()) return null
  const picker = (window as Window & {
    showSaveFilePicker?: (opts: { suggestedName: string }) => Promise<{ createWritable: () => Promise<DiskDownloadWritable> }>
  }).showSaveFilePicker
  if (!picker) return null
  try {
    const handle = await picker({ suggestedName: (suggestedName || '').replace(/[/\\]/g, '_').trim() || 'download' })
    return await handle.createWritable()
  } catch (error: any) {
    if (error?.name === 'AbortError') return 'cancelled'
    return null
  }
}

export type ClassifiedPasteData =
  | { kind: 'empty' }
  | { kind: 'text'; text: string }
  | { kind: 'oversized-text'; byteLength: number }
  | { kind: 'image'; blob: File | Blob }
  | { kind: 'files'; files: File[]; downgradedFromOversizedImage?: boolean }
  | { kind: 'oversized-file'; fileName: string; size: number }
  | { kind: 'directory'; name?: string }

export interface RdpClipboardFileDescriptor {
  name: string
  path?: string
  size: number
  lastModified: number
  isDirectory?: boolean
}

export interface RdpClipboardFileItem {
  fileIndex: number
  name: string
  path?: string
  displayPath: string
  size: number
  lastModified: number
  oversized: boolean
  requiresDiskStream?: boolean
  raw: RdpClipboardFileDescriptor
}

export interface RdpClipboardTransferProgress {
  transferId: number
  fileIndex: number
  fileName: string
  bytesTransferred: number
  totalBytes: number
  percentage: number
}

export function normalizeRemoteClipboardFiles(
  files: RdpClipboardFileDescriptor[],
  maxBytes?: number,
): { items: RdpClipboardFileItem[]; skippedDirectories: number } {
  const diskStreamingSupported = canStreamDownloadToDisk()
  const effectiveMaxBytes = maxBytes ?? (diskStreamingSupported ? MAX_CLIPBOARD_STREAM_DOWNLOAD_BYTES : MAX_CLIPBOARD_FILE_BYTES)
  const items: RdpClipboardFileItem[] = []
  let skippedDirectories = 0
  files.forEach((file, fileIndex) => {
    if (file.isDirectory) {
      skippedDirectories++
      return
    }
    const cleanName = (file.name || '').trim() || `file_${fileIndex + 1}`
    const cleanPath = file.path?.trim() || undefined
    const size = Number.isFinite(file.size) && file.size > 0 ? file.size : 0
    items.push({
      fileIndex,
      name: cleanName,
      path: cleanPath,
      displayPath: cleanPath ? `${cleanPath}\\${cleanName}` : cleanName,
      size,
      lastModified: file.lastModified || 0,
      oversized: size > effectiveMaxBytes,
      requiresDiskStream: diskStreamingSupported && size > MAX_CLIPBOARD_FILE_BYTES && size <= effectiveMaxBytes,
      raw: file,
    })
  })
  return { items, skippedDirectories }
}

export function formatClipboardBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${Math.round(bytes)} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GiB`
}

export async function writeLocalClipboardText(
  text: string,
  options?: { restoreFocus?: () => HTMLElement | null },
): Promise<boolean> {
  if (!text) return false

  if (typeof window !== 'undefined' && window.isSecureContext && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // Fall through to execCommand('copy') when user activation is still active.
    }
  }

  return copyViaExecCommand(text, options?.restoreFocus)
}

function copyViaExecCommand(text: string, restoreFocus?: () => HTMLElement | null): boolean {
  if (typeof document === 'undefined' || !document.body || typeof document.execCommand !== 'function') {
    return false
  }
  const previousFocus = restoreFocus !== undefined
    ? restoreFocus()
    : (document.activeElement instanceof HTMLElement ? document.activeElement : null)

  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.setAttribute('aria-hidden', 'true')
  textarea.tabIndex = -1
  textarea.style.cssText = 'position:fixed;top:-9999px;left:-9999px;width:1px;height:1px;opacity:0;pointer-events:none;'
  document.body.appendChild(textarea)
  try {
    textarea.focus({ preventScroll: true })
    textarea.select()
    textarea.setSelectionRange(0, text.length)
    return Boolean(document.execCommand('copy'))
  } catch {
    return false
  } finally {
    textarea.remove()
    if (previousFocus && previousFocus.isConnected) {
      try {
        previousFocus.focus({ preventScroll: true })
      } catch {
        // Ignore focus restoration errors on detached or non-focusable nodes.
      }
    }
  }
}

export function saveDownloadedClipboardBlob(blob: Blob, filename: string): void {
  const safeName = (filename || '').replace(/[/\\]/g, '_').trim() || 'download'
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = safeName
  anchor.rel = 'noopener'
  anchor.style.display = 'none'
  document.body.appendChild(anchor)
  try {
    anchor.click()
  } finally {
    anchor.remove()
    setTimeout(() => URL.revokeObjectURL(url), 10_000)
  }
}

export function getUtf8ByteLength(text: string): number {
  if (!text) return 0
  // Fast bounds avoid allocating a Uint8Array for typical clipboard snippets or clearly huge strings.
  if (text.length * 3 <= MAX_CLIPBOARD_TEXT_LENGTH) return text.length
  if (text.length > MAX_CLIPBOARD_TEXT_LENGTH) return text.length
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(text).byteLength
  }
  return text.length
}

const SYNTHESIZED_SCREENSHOT_NAME_RE = /^(image\.png|clipboard\.png)?$/i

export function classifyPasteClipboardData(clipboardData: DataTransfer | null | undefined): ClassifiedPasteData {
  if (!clipboardData) return { kind: 'empty' }

  const rawItems = Array.from(clipboardData.items || [])
  let sawFileKindItem = false
  const itemFiles: File[] = []
  for (const item of rawItems) {
    if (item.kind !== 'file') continue
    sawFileKindItem = true
    const entry = (item as DataTransferItem & {
      webkitGetAsEntry?: () => { isDirectory?: boolean; name?: string } | null
    }).webkitGetAsEntry?.()
    if (entry?.isDirectory) {
      return { kind: 'directory', name: entry.name || item.getAsFile()?.name || undefined }
    }
    const file = item.getAsFile()
    if (file) itemFiles.push(file)
  }

  const directFiles = Array.from(clipboardData.files || [])
  const files = directFiles.length > 0 ? directFiles : itemFiles
  const text = typeof clipboardData.getData === 'function' ? (clipboardData.getData('text/plain') || '') : ''

  if (sawFileKindItem && files.length === 0 && !text) {
    return { kind: 'directory' }
  }

  const singleFile = files.length === 1 ? files[0]! : undefined
  const isSynthesizedPng = Boolean(
    singleFile &&
    singleFile.type === 'image/png' &&
    SYNTHESIZED_SCREENSHOT_NAME_RE.test(singleFile.name || ''),
  )

  // Rich office apps (Excel / WPS / Word) place both text/plain and a preview image.png on the clipboard.
  // Prefer text/plain when present so spreadsheet cells and rich text paste cleanly into remote editors/shells.
  if (isSynthesizedPng && !text && singleFile) {
    if (singleFile.size > MAX_CLIPBOARD_UPLOAD_FILE_BYTES) {
      return { kind: 'oversized-file', fileName: singleFile.name || 'image.png', size: singleFile.size }
    }
    if (singleFile.size > MAX_CLIPBOARD_IMAGE_BYTES) {
      return { kind: 'files', files: [singleFile], downgradedFromOversizedImage: true }
    }
    return { kind: 'image', blob: singleFile }
  }

  if (files.length > 0 && !(isSynthesizedPng && text)) {
    const oversized = files.find(file => file.size > MAX_CLIPBOARD_UPLOAD_FILE_BYTES)
    if (oversized) {
      return { kind: 'oversized-file', fileName: oversized.name || '未命名文件', size: oversized.size }
    }
    if (singleFile && singleFile.type === 'image/png' && singleFile.size > MAX_CLIPBOARD_IMAGE_BYTES) {
      return { kind: 'files', files: [singleFile], downgradedFromOversizedImage: true }
    }
    return { kind: 'files', files }
  }

  if (text) {
    const byteLength = getUtf8ByteLength(text)
    if (byteLength > MAX_CLIPBOARD_TEXT_LENGTH || text.length > MAX_CLIPBOARD_TEXT_LENGTH) {
      return { kind: 'oversized-text', byteLength: Math.max(byteLength, text.length) }
    }
    return { kind: 'text', text }
  }

  return { kind: 'empty' }
}

export async function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  if (typeof blob.arrayBuffer === 'function') {
    return new Uint8Array(await blob.arrayBuffer())
  }
  return new Promise<Uint8Array>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer))
    reader.onerror = () => reject(reader.error || new Error('Failed to read clipboard blob'))
    reader.readAsArrayBuffer(blob)
  })
}

export function friendlyClipboardFileError(error: unknown, fileName?: string): string {
  const raw = error instanceof Error ? error.message : String(error ?? '')
  const label = fileName ? `「${fileName}」` : ''
  if (/exceeds maximum download limit|超过.*上限/i.test(raw)) {
    return `文件${label}超过 256 MiB 剪贴板下载上限，大文件请使用「文件管理」传输`
  }
  if (/lock expired|failed to provide file contents|not available/i.test(raw)) {
    return `剪贴板文件${label}已失效或无法读取，请在 Windows 中重新按 Ctrl+C 复制后再下载`
  }
  return `下载剪贴板文件${label}失败，请在 Windows 中重新复制后重试`
}
