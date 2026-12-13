<template>
  <span class="rolling-number">{{ formatted }}</span>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'

const props = withDefaults(defineProps<{
  value: number
  decimals?: number
  prefix?: string
  suffix?: string
  duration?: number
}>(), {
  decimals: 0,
  prefix: '',
  suffix: '',
  duration: 720
})

const display = ref(0)
let rafId = 0

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function animateTo(target: number) {
  if (rafId && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(rafId)
    rafId = 0
  }
  const safeTarget = Number.isFinite(target) ? target : 0
  if (prefersReducedMotion() || props.duration <= 0 || typeof requestAnimationFrame !== 'function') {
    display.value = safeTarget
    return
  }

  const from = display.value
  const delta = safeTarget - from
  if (Math.abs(delta) < 0.001) {
    display.value = safeTarget
    return
  }

  const start = performance.now()
  const step = (now: number) => {
    const elapsed = now - start
    const progress = Math.min(1, elapsed / props.duration)
    // Quintic ease-out for crisp odometer deceleration
    const eased = 1 - Math.pow(1 - progress, 5)
    display.value = from + delta * eased
    if (progress < 1) {
      rafId = requestAnimationFrame(step)
    } else {
      display.value = safeTarget
      rafId = 0
    }
  }
  rafId = requestAnimationFrame(step)
}

watch(() => props.value, next => {
  animateTo(next)
}, { immediate: true })

const formatted = computed(() => {
  const num = props.decimals > 0
    ? display.value.toLocaleString('zh-CN', {
        minimumFractionDigits: props.decimals,
        maximumFractionDigits: props.decimals
      })
    : Math.round(display.value).toLocaleString('zh-CN')
  return `${props.prefix}${num}${props.suffix}`
})

onBeforeUnmount(() => {
  if (rafId && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(rafId)
  }
})
</script>

<style scoped>
.rolling-number {
  font-variant-numeric: tabular-nums;
}
</style>
