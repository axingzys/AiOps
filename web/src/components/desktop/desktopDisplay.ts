export type DesktopConnectionMode = 'high_quality' | 'low_bandwidth'

// Resolution is independent of visual effects / recording upload profiles.
export const desktopDisplayBounds = { maxWidth: 2560, maxHeight: 1440 } as const
export const desktopFixedSize = { width: 1280, height: 720 } as const

export const desktopDisplayProfiles = {
  // MS-RDPBCGR performanceFlags: font smoothing + desktop composition.
  high_quality: { label: '高清', description: '保留 Windows 壁纸和视觉效果，适合局域网或带宽充足的网络。', performanceFlags: 0x180, frameRate: 8, videoBitsPerSecond: 2_000_000 },
  // Disable wallpaper, full-window drag, menu animations, themes and cursor
  // shadows; retain font smoothing. Match the backend's approved profiles.
  low_bandwidth: { label: '省带宽', description: '减少桌面视觉效果和录像流量，可选固定分辨率。', performanceFlags: 0x0af, frameRate: 4, videoBitsPerSecond: 800_000 },
} as const

export function isDesktopConnectionMode(value: unknown): value is DesktopConnectionMode {
  return value === 'high_quality' || value === 'low_bandwidth'
}

// Match the server's negotiated bounds, including every subsequent resize.
// Keep a usable minimum desktop on narrow screens; the SDK fits it with bars.
export function desktopDimensions(width: number, height: number) {
  const w = Math.max(640, Number.isFinite(width) && width > 0 ? width : 1280)
  const h = Math.max(480, Number.isFinite(height) && height > 0 ? height : 720)
  const scale = Math.min(1, desktopDisplayBounds.maxWidth / w, desktopDisplayBounds.maxHeight / h)
  return { width: Math.max(640, Math.floor(w * scale / 2) * 2), height: Math.max(480, Math.floor(h * scale / 2) * 2) }
}

export function readDesktopConnectionMode(userID: number): DesktopConnectionMode {
  try {
    const mode = localStorage.getItem(`desktop.connection-mode.${userID}`)
    if (isDesktopConnectionMode(mode)) return mode
  } catch { /* Storage can be disabled in private browsing. */ }
  return 'high_quality'
}

export function rememberDesktopConnectionMode(userID: number, mode: DesktopConnectionMode) {
  try { localStorage.setItem(`desktop.connection-mode.${userID}`, mode) }
  catch { /* Connecting does not depend on preference storage. */ }
}

export function readDesktopFixedResolution(userID: number) {
  try { return localStorage.getItem(`desktop.fixed-resolution.${userID}`) === 'true' }
  catch { return false }
}

export function rememberDesktopFixedResolution(userID: number, enabled: boolean) {
  try { localStorage.setItem(`desktop.fixed-resolution.${userID}`, String(enabled)) }
  catch { /* Connecting does not depend on preference storage. */ }
}
