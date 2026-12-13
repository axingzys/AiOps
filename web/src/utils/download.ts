import type { AxiosResponse } from 'axios'

type BlobResponse = Blob | AxiosResponse<Blob>

export const downloadBlob = async (input: BlobResponse, fallbackFilename: string) => {
  const response = isAxiosBlobResponse(input) ? input : undefined
  const blob = response ? response.data : input as Blob
  const errorMessage = await readBlobErrorMessage(blob)
  if (errorMessage) {
    throw new Error(errorMessage)
  }

  const filename = parseDispositionFilename(response?.headers?.['content-disposition']) || fallbackFilename
  const url = window.URL.createObjectURL(blob)
  const link = document.createElement('a')
  try {
    link.href = url
    link.download = filename
    document.body.appendChild(link)
    link.click()
  } finally {
    document.body.removeChild(link)
    window.setTimeout(() => window.URL.revokeObjectURL(url), 0)
  }
}

export const parseDispositionFilename = (disposition?: string) => {
  if (!disposition) return ''
  const utf8Match = disposition.match(/filename\*=UTF-8''([^;]+)/i)
  if (utf8Match?.[1]) {
    try {
      return decodeURIComponent(utf8Match[1].trim())
    } catch {
      return utf8Match[1].trim()
    }
  }
  const filenameMatch = disposition.match(/filename="?([^";]+)"?/i)
  return filenameMatch?.[1]?.trim() || ''
}

const readBlobErrorMessage = async (blob: Blob) => {
  if (!(blob instanceof Blob)) return '下载失败'
  const type = blob.type || ''
  if (!type.includes('application/json') && !type.startsWith('text/')) {
    return ''
  }
  const text = await blob.text()
  if (!text) return '下载失败'
  try {
    const data = JSON.parse(text)
    return data.message || data.msg || data.error || text.slice(0, 500)
  } catch {
    return text.slice(0, 500)
  }
}

const isAxiosBlobResponse = (value: BlobResponse): value is AxiosResponse<Blob> => {
  return !!value && typeof value === 'object' && 'data' in value && (value as AxiosResponse<Blob>).data instanceof Blob
}
