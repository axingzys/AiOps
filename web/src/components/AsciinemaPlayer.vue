<template>
  <div
    class="asciinema-player-container"
    :style="{ height, minHeight }"
  >
    <div class="asciinema-player-wrapper" ref="playerRef"></div>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { create } from 'asciinema-player'
import 'asciinema-player/dist/bundle/asciinema-player.css'

interface Props {
  src: string
  cols?: number
  rows?: number
  autoplay?: boolean
  preload?: boolean
  startTime?: number
  speed?: number
  loop?: boolean
  height?: string
  minHeight?: string
  fit?: 'width' | 'height' | 'both' | 'none' | boolean
  fitStrategy?: 'normal' | 'shrink'
  terminalFontSize?: string
}

const props = withDefaults(defineProps<Props>(), {
  autoplay: false,
  preload: true,
  startTime: 0,
  speed: 1,
  loop: false,
  height: '100%',
  minHeight: '320px',
  fit: 'none',
  fitStrategy: 'normal',
  terminalFontSize: undefined
})

const emit = defineEmits(['ready', 'play', 'pause', 'finish', 'error'])

const playerRef = ref<HTMLDivElement>()
let player: any = null
let resizeObserver: ResizeObserver | null = null
let resizeTimer: ReturnType<typeof setTimeout> | undefined
let naturalPlayerSize: { width: number; height: number } | null = null
let activeFit: Props['fit'] = 'none'
let createVersion = 0

const nextFrame = () => new Promise<void>(resolve => requestAnimationFrame(() => resolve()))

const buildPlayerOptions = (fit: Props['fit']) => {
  const playerOptions: Record<string, unknown> = {
    autoplay: props.autoplay,
    preload: props.preload ? 'auto' : 'none',
    startTime: props.startTime,
    speed: props.speed,
    loop: props.loop,
    fit,
    theme: 'tango',
    poster: 'npt:0:01',
    controls: true,
  }

  if (Number.isFinite(props.cols) && Number(props.cols) > 0) {
    playerOptions.cols = props.cols
  }
  if (Number.isFinite(props.rows) && Number(props.rows) > 0) {
    playerOptions.rows = props.rows
  }
  if (props.terminalFontSize) {
    playerOptions.terminalFontSize = props.terminalFontSize
  }

  return playerOptions
}

const destroyPlayer = () => {
  if (player?.dispose) {
    player.dispose()
  }
  if (playerRef.value) {
    playerRef.value.innerHTML = ''
  }
  player = null
}

const measurePlayer = () => {
  const wrapper = playerRef.value
  const playerElement = wrapper?.querySelector<HTMLElement>('.ap-player')
  if (!wrapper || !playerElement) {
    return null
  }

  return {
    containerWidth: wrapper.clientWidth,
    containerHeight: wrapper.clientHeight,
    playerWidth: playerElement.offsetWidth,
    playerHeight: playerElement.offsetHeight,
  }
}

const shouldShrink = () => {
  const metrics = measurePlayer()
  if (!metrics || metrics.containerWidth <= 0 || metrics.containerHeight <= 0) {
    return false
  }

  const baseWidth = naturalPlayerSize?.width ?? metrics.playerWidth
  const baseHeight = naturalPlayerSize?.height ?? metrics.playerHeight

  return baseWidth > metrics.containerWidth || baseHeight > metrics.containerHeight
}

const createPlayer = async (fitOverride?: Props['fit']) => {
  if (!playerRef.value || !props.src) {
    return
  }

  const version = ++createVersion
  try {
    await nextTick()
    if (version !== createVersion) {
      return
    }
    destroyPlayer()
    activeFit = fitOverride ?? props.fit

    player = create(props.src, playerRef.value, buildPlayerOptions(activeFit))

    if (player?.addEventListener) {
      player.addEventListener('ready', () => emit('ready'))
      player.addEventListener('play', () => emit('play'))
      player.addEventListener('pause', () => emit('pause'))
      player.addEventListener('ended', () => emit('finish'))
    }

    await nextFrame()
    await nextFrame()

    if (version !== createVersion || props.fitStrategy !== 'shrink') {
      return
    }

    if (activeFit === 'none' || activeFit === false) {
      const metrics = measurePlayer()
      if (metrics) {
        naturalPlayerSize = {
          width: metrics.playerWidth,
          height: metrics.playerHeight,
        }
      }
    }

    if ((activeFit === 'none' || activeFit === false) && shouldShrink()) {
      await createPlayer('both')
    }
  } catch (error: any) {
    destroyPlayer()
    emit('error', error?.message || '终端播放器初始化失败')
  }
}

const handleResize = () => {
  if (props.fitStrategy !== 'shrink' || !props.src) {
    return
  }

  clearTimeout(resizeTimer)
  resizeTimer = setTimeout(() => {
    if (shouldShrink()) {
      if (activeFit !== 'both') {
        createPlayer('both')
      }
      return
    }

    if (activeFit !== 'none') {
      createPlayer('none')
    }
  }, 120)
}

watch(
  () => [
    props.src,
    props.cols,
    props.rows,
    props.fit,
    props.fitStrategy,
    props.terminalFontSize,
    props.autoplay,
    props.preload,
    props.startTime,
    props.speed,
    props.loop,
  ],
  () => {
    naturalPlayerSize = null
    createPlayer()
  }
)

onMounted(() => {
  createPlayer()
  if (playerRef.value) {
    resizeObserver = new ResizeObserver(handleResize)
    resizeObserver.observe(playerRef.value)
  }
})

onBeforeUnmount(() => {
  createVersion++
  resizeObserver?.disconnect()
  resizeObserver = null
  clearTimeout(resizeTimer)
  destroyPlayer()
})

defineExpose({
  play: () => player?.play(),
  pause: () => player?.pause(),
  seek: (time: number) => player?.seek(time),
  getDuration: () => player?.getDuration?.(),
  getCurrentTime: () => player?.getCurrentTime?.(),
})
</script>

<style scoped>
.asciinema-player-container {
  width: 100%;
  display: flex;
  align-items: stretch;
  justify-content: stretch;
  background-color: #000;
}

.asciinema-player-wrapper {
  width: 100%;
  height: 100%;
  overflow: auto;
}

.asciinema-player-wrapper :deep(.ap-wrapper) {
  background-color: #000 !important;
}

.asciinema-player-wrapper :deep(.ap-wrapper .ap-player) {
  background-color: #000 !important;
  max-width: none !important;
  border-radius: 0 !important;
}

.asciinema-player-wrapper :deep(.ap-term) {
  background-color: #000 !important;
}

.asciinema-player-wrapper :deep(.ap-player .ap-control-bar) {
  background: rgba(0, 0, 0, 0.9) !important;
  opacity: 1 !important;
  height: 32px !important;
}

.asciinema-player-wrapper :deep(.ap-control-bar .ap-progressbar .ap-gutter-empty) {
  background-color: rgba(212, 175, 55, 0.2) !important;
}

.asciinema-player-wrapper :deep(.ap-control-bar .ap-progressbar .ap-gutter-full) {
  background-color: #d4af37 !important;
}

.asciinema-player-wrapper :deep(.ap-control-bar) {
  color: #d4af37 !important;
}

.asciinema-player-wrapper :deep(.ap-control-bar span.ap-button) {
  color: #d4af37 !important;
}

.asciinema-player-wrapper :deep(.ap-control-bar span.ap-button:hover) {
  color: #bfa13f !important;
}
</style>
