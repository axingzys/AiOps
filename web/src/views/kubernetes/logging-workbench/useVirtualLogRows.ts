import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import type { LoggingLogLine } from '@/api/kubernetes'

const ESTIMATED_ROW_HEIGHT = 52

/** Variable-height rows retain the first visible line while measurements change. */
export function useVirtualLogRows(
  lines: () => LoggingLogLine[],
  viewport: Ref<HTMLElement | undefined>,
  layout: () => string,
) {
  const scrollTop = ref(0)
  const viewportHeight = ref(600)
  const heights = shallowRef(new Map<number, number>())
  const virtual = computed(() => lines().length > 200)
  function offsetsFor(count: number, measured = heights.value) {
    const values = [0]
    for (let index = 0; index < count; index++) {
      values.push(values[index]! + (measured.get(index) || ESTIMATED_ROW_HEIGHT))
    }
    return values
  }
  const offsets = computed(() => offsetsFor(lines().length))
  function indexAt(offset: number, values = offsets.value) {
    let low = 0, high = values.length - 1
    while (low < high) {
      const mid = (low + high + 1) >>> 1
      if (values[mid]! <= offset) low = mid
      else high = mid - 1
    }
    return low
  }
  const start = computed(() => virtual.value ? Math.max(0, indexAt(scrollTop.value) - 12) : 0)
  const end = computed(() => virtual.value
    ? Math.min(lines().length, indexAt(scrollTop.value + viewportHeight.value) + 13)
    : lines().length)
  const rows = computed(() => lines().slice(start.value, end.value).map((line, offset) => ({ line, index: start.value + offset })))
  const paddingTop = computed(() => offsets.value[start.value] || 0)
  const paddingBottom = computed(() => (offsets.value[lines().length] || 0) - (offsets.value[end.value] || 0))
  let rowObserver: ResizeObserver | undefined
  let viewportObserver: ResizeObserver | undefined
  let rowGeneration = 0
  let viewportGeneration = 0
  let scrollGeneration = 0
  let stopped = false
  let pendingScroll: { element: HTMLElement; top: number } | undefined
  let writtenScroll: { element: HTMLElement; top: number } | undefined
  let navigationGeneration = 0
  let pinnedBottom = false
  let restoreScrollAnchoring: (() => void) | undefined

  function cancelPendingScroll() {
    scrollGeneration++
    pendingScroll = undefined
  }

  function onScroll() {
    const element = viewport.value
    const programmatic = Boolean(element && writtenScroll?.element === element && Math.abs(writtenScroll.top - element.scrollTop) < 1)
    writtenScroll = undefined
    if (!programmatic) {
      cancelPendingScroll()
      navigationGeneration++
      pinnedBottom = false
    }
    scrollTop.value = pendingScroll?.element === element && pendingScroll ? pendingScroll.top : element?.scrollTop || 0
    viewportHeight.value = viewport.value?.clientHeight || 600
    return programmatic
  }

  function onUserScrollIntent() {
    writtenScroll = undefined
    pinnedBottom = false
    cancelPendingScroll()
    navigationGeneration++
    scrollTop.value = viewport.value?.scrollTop || 0
  }

  function currentScrollTop() {
    return pendingScroll && pendingScroll.element === viewport.value
      ? pendingScroll.top : viewport.value?.scrollTop ?? scrollTop.value
  }

  function queueScroll(target: number) {
    const element = viewport.value
    scrollTop.value = target
    if (!element) return
    pendingScroll = { element, top: target }
    const generation = ++scrollGeneration
    // Wait for spacers to resize before writing scrollTop; otherwise the browser
    // can clamp a growing list against its previous scrollHeight.
    void nextTick(() => {
      if (stopped || generation !== scrollGeneration || viewport.value !== element) return
      element.scrollTop = target
      writtenScroll = { element, top: element.scrollTop }
      scrollTop.value = element.scrollTop
      pendingScroll = undefined
    })
  }

  function captureScrollPosition() {
    const element = viewport.value
    const previousLines = lines()
    if (!element || !previousLines.length) return
    const top = currentScrollTop()
    const { scrollLeft, clientWidth } = element
    const previousLayout = layout()
    const previousHeights = heights.value
    const previousIndex = Math.min(indexAt(top), previousLines.length - 1)
    const withinRow = top - offsets.value[previousIndex]!

    return () => {
      if (stopped || viewport.value !== element || !element.isConnected) return false
      const current = lines()
      const index = current === previousLines ? previousIndex : current.indexOf(previousLines[previousIndex]!)
      if (index < 0) return false
      if (current === previousLines && layout() === previousLayout && element.clientWidth === clientWidth) {
        heights.value = previousHeights
      }
      navigationGeneration++
      pinnedBottom = false
      viewportHeight.value = element.clientHeight || 600
      const rowHeight = heights.value.get(index) || ESTIMATED_ROW_HEIGHT
      const target = virtual.value ? offsets.value[index]! + Math.min(withinRow, rowHeight - 1) : top
      // Resize the rendered window before restoring a position in a cached tab.
      queueScroll(target)
      element.scrollLeft = scrollLeft
      return true
    }
  }

  async function scrollToIndex(index: number) {
    if (!Number.isInteger(index) || index < 0 || index >= lines().length || !viewport.value) return
    pinnedBottom = false
    const generation = ++navigationGeneration
    const height = heights.value.get(index) || ESTIMATED_ROW_HEIGHT
    queueScroll(Math.max(0, offsets.value[index]! - Math.max(0, (viewport.value.clientHeight - height) / 2)))
    await nextTick()
    await nextTick()
    if (stopped || generation !== navigationGeneration || !viewport.value) return
    // Measure the rendered window before refining the target. Otherwise DOM
    // positions include tall rows which offsets still estimate at 52px: moving
    // to that DOM position can unmount the target before RO records those rows.
    const measured = new Map(heights.value)
    viewport.value.querySelectorAll<HTMLElement>('[data-log-index]').forEach(row => {
      const height = row.getBoundingClientRect().height
      if (Number.isFinite(height) && height > 0) measured.set(Number(row.dataset.logIndex), height)
    })
    heights.value = measured
    const measuredHeight = measured.get(index) || ESTIMATED_ROW_HEIGHT
    queueScroll(Math.max(0, offsets.value[index]! - Math.max(0, (viewport.value.clientHeight - measuredHeight) / 2)))
    await nextTick()
    await nextTick()
    if (stopped || generation !== navigationGeneration || !viewport.value) return
    const element = viewport.value
    const row = element.querySelector<HTMLElement>(`[data-log-index="${index}"]`)
    if (!row) return
    const rowRect = row.getBoundingClientRect()
    const viewportRect = element.getBoundingClientRect()
    if (Number.isFinite(rowRect.top) && Number.isFinite(viewportRect.top)) {
      queueScroll(Math.max(0, element.scrollTop + rowRect.top - viewportRect.top - Math.max(0, (element.clientHeight - rowRect.height) / 2)))
    }
  }

  async function scrollToBottom() {
    if (!viewport.value) return
    pinnedBottom = true
    const generation = ++navigationGeneration
    queueScroll(Math.max(0, (virtual.value ? offsets.value[lines().length]! : viewport.value.scrollHeight) - viewport.value.clientHeight))
    await nextTick()
    if (stopped || generation !== navigationGeneration || !viewport.value) return
    queueScroll(Math.max(0, viewport.value.scrollHeight - viewport.value.clientHeight))
  }

  function updateHeights(next: Map<number, number>) {
    // Small context lists use their actual DOM position (including the viewer’s
    // highlighted-line centering), so estimates must never move their scroll.
    if (!virtual.value) {
      heights.value = next
      if (pinnedBottom && viewport.value) queueScroll(Math.max(0, viewport.value.scrollHeight - viewport.value.clientHeight))
      return
    }
    const previousTop = currentScrollTop()
    const anchor = Math.min(indexAt(previousTop), Math.max(0, lines().length - 1))
    const withinRow = Math.max(0, previousTop - (offsets.value[anchor] || 0))
    heights.value = next
    if (!viewport.value || !lines().length) return
    const newHeight = next.get(anchor) || ESTIMATED_ROW_HEIGHT
    const target = pinnedBottom
      ? Math.max(0, offsets.value[lines().length]! - viewport.value.clientHeight)
      : (offsets.value[anchor] || 0) + Math.min(withinRow, Math.max(0, newHeight - 1))
    queueScroll(target)
  }

  function resetMeasurements() {
    if (!virtual.value) {
      heights.value = new Map()
      return
    }
    const top = currentScrollTop()
    const anchor = Math.min(indexAt(top), Math.max(0, lines().length - 1))
    // Retain the anchor's previous height until it is measured again. Replacing
    // a long current row with the estimate would discard its within-row offset.
    const anchorHeight = heights.value.get(anchor)
    updateHeights(anchorHeight ? new Map([[anchor, anchorHeight]]) : new Map())
  }

  watch([viewport, virtual], ([element, isVirtual]) => {
    const generation = ++viewportGeneration
    viewportObserver?.disconnect()
    restoreScrollAnchoring?.()
    restoreScrollAnchoring = undefined
    // Mount/virtualization changes are layout updates, not user scroll intent.
    // Preserve a find/follow navigation already queued in this render cycle.
    if (pendingScroll && pendingScroll.element !== element) cancelPendingScroll()
    scrollTop.value = currentScrollTop()
    viewportHeight.value = element?.clientHeight || 600
    if (!element) return
    // The composable owns anchoring. Native anchoring would compensate twice.
    const previousAnchor = element.style.overflowAnchor
    if (isVirtual) element.style.overflowAnchor = 'none'
    restoreScrollAnchoring = () => { element.style.overflowAnchor = previousAnchor }
    if (typeof ResizeObserver === 'undefined') return
    let observedWidth = element.clientWidth
    viewportObserver = new ResizeObserver(() => {
      if (stopped || generation !== viewportGeneration || viewport.value !== element) return
      viewportHeight.value = element.clientHeight || 600
      if (element.clientWidth !== observedWidth) {
        observedWidth = element.clientWidth
        resetMeasurements()
      }
      if (pinnedBottom) void scrollToBottom()
    })
    viewportObserver.observe(element)
  }, { flush: 'post' })

  watch(lines, (current, previous) => {
    // Appending older entries preserves the visible position and measured rows.
    if (current[0] !== previous?.[0] || current.length < (previous?.length || 0)) {
      const previousTop = currentScrollTop()
      const previousOffsets = offsetsFor(previous?.length || 0)
      const previousAnchor = Math.min(indexAt(previousTop, previousOffsets), Math.max(0, (previous?.length || 0) - 1))
      const currentIndexes = new Map(current.map((line, index) => [line, index]))
      let retainedIndex = previous?.length ? currentIndexes.get(previous[previousAnchor]!) : undefined
      let withinRow = previousTop - (previousOffsets[previousAnchor] || 0)
      if (retainedIndex === undefined && previous?.length) {
        // A rolling tail can evict the currently read line. Select the closest
        // surviving entry instead of treating the buffer as unrelated results.
        for (let distance = 1; distance < previous.length; distance++) {
          retainedIndex = currentIndexes.get(previous[previousAnchor + distance]!)
            ?? currentIndexes.get(previous[previousAnchor - distance]!)
          if (retainedIndex !== undefined) { withinRow = 0; break }
        }
      }
      cancelPendingScroll()
      navigationGeneration++
      rowGeneration++
      rowObserver?.disconnect()
      if (retainedIndex !== undefined && previous) {
        const previousHeights = new Map(previous.map((line, index) => [line, heights.value.get(index)]))
        const remapped = new Map<number, number>()
        current.forEach((line, index) => {
          const height = previousHeights.get(line)
          if (height !== undefined) remapped.set(index, height)
        })
        heights.value = remapped
        queueScroll(offsets.value[retainedIndex]! + Math.max(0, withinRow))
        return
      }
      heights.value = new Map()
      scrollTop.value = 0
      if (viewport.value) {
        viewport.value.scrollTop = 0
        writtenScroll = { element: viewport.value, top: 0 }
      }
    }
  })
  watch(layout, resetMeasurements)
  watch([rows, layout, viewport], async () => {
    const generation = ++rowGeneration
    rowObserver?.disconnect()
    await nextTick()
    const element = viewport.value
    if (stopped || generation !== rowGeneration || !element || typeof ResizeObserver === 'undefined') return
    const observedLines = lines()
    rowObserver = new ResizeObserver(entries => {
      if (stopped || generation !== rowGeneration || viewport.value !== element || lines() !== observedLines) return
      const next = new Map(heights.value)
      let changed = false
      for (const entry of entries) {
        const row = entry.target as HTMLElement
        const index = Number(row.dataset.logIndex)
        if (!element.contains(row) || !Number.isInteger(index) || index < 0 || index >= lines().length) continue
        const height = row.getBoundingClientRect().height
        if (Number.isFinite(height) && height > 0 && Math.abs((next.get(index) || ESTIMATED_ROW_HEIGHT) - height) > 0.5) {
          next.set(index, height)
          changed = true
        }
      }
      if (changed) updateHeights(next)
    })
    element.querySelectorAll<HTMLElement>('[data-log-index]').forEach(row => rowObserver!.observe(row))
  }, { immediate: true, flush: 'post' })

  onBeforeUnmount(() => {
    stopped = true
    cancelPendingScroll()
    rowGeneration++
    viewportGeneration++
    rowObserver?.disconnect()
    viewportObserver?.disconnect()
    restoreScrollAnchoring?.()
  })
  return { rows, paddingTop, paddingBottom, onScroll, onUserScrollIntent, scrollToIndex, scrollToBottom, captureScrollPosition }
}
