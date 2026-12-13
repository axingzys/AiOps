export interface DesktopSize { width: number; height: number }
export type DesktopResizeState = 'idle' | 'pending' | 'fallback'
const equal = (a: DesktopSize, b: DesktopSize) => a.width === b.width && a.height === b.height
const valid = (size: DesktopSize) => Number.isFinite(size.width) && Number.isFinite(size.height) && size.width > 0 && size.height > 0

// Display Control has no request IDs. Serialize requests, coalesce viewport
// changes, and treat server acknowledgements as authoritative (including clamps).
export function createDesktopResize(initial: DesktopSize, callbacks: {
  request(size: DesktopSize): void
  confirmed(size: DesktopSize): void
  state(state: DesktopResizeState): void
}) {
  let confirmed = { ...initial }, desired = { ...initial }
  let pending: DesktopSize | undefined, lastRequested: DesktopSize | undefined
  let debounce: ReturnType<typeof setTimeout> | undefined
  let deadline: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  const send = () => {
    if (disposed || debounce || pending || equal(desired, confirmed) || (lastRequested && equal(desired, lastRequested))) return
    pending = { ...desired }
    lastRequested = pending
    callbacks.state('pending')
    // Keep the outstanding request on timeout. Sending more without an ACK
    // makes a late response indistinguishable from a response to the next one.
    deadline = setTimeout(() => { if (!disposed) callbacks.state('fallback') }, 8_000)
    try { callbacks.request(pending) }
    catch { clearTimeout(deadline); callbacks.state('fallback') }
  }
  return {
    viewport(size: DesktopSize) {
      if (disposed || !valid(size) || equal(size, desired)) return
      desired = { ...size }
      clearTimeout(debounce)
      debounce = setTimeout(() => { debounce = undefined; send() }, 300)
    },
    acknowledge(size: DesktopSize) {
      if (disposed || !valid(size)) return
      confirmed = { ...size }
      pending = undefined
      clearTimeout(deadline)
      callbacks.confirmed(confirmed)
      callbacks.state('idle')
      send()
    },
    dispose() { disposed = true; clearTimeout(debounce); clearTimeout(deadline) },
  }
}
