<template>
  <section
    ref="heroEl"
    class="holo-hero"
    :class="`is-posture-${postureKey}`"
    @mousemove="handleMouseMove"
    @mouseleave="handleMouseLeave"
  >
    <canvas ref="canvasEl" class="holo-neural-canvas" aria-hidden="true" />
    <div class="holo-hero-vignette" aria-hidden="true" />

    <div class="holo-hero-grid">
      <div class="holo-identity-col">
        <div class="holo-headline-row">
          <span class="holo-status-beacon">
            <i class="beacon-core" />
            <i class="beacon-sonar" />
            <span>{{ postureLabel }}</span>
          </span>

          <h1 class="holo-greeting">
            <span>{{ greeting }}，{{ displayUser }}</span>
            <small v-if="roleLabel" class="holo-role-tag">{{ roleLabel }}</small>
          </h1>

          <div class="holo-security-badges">
            <button
              v-if="accountSecurity && !accountSecurity.mfaEnabled"
              type="button"
              class="holo-security-pill is-warn"
              @click="emit('navigate', '/mfa-settings')"
            >
              <el-icon><Lock /></el-icon>
              <span>未开启 MFA 两步验证 · 去绑定</span>
            </button>
            <span v-else-if="accountSecurity?.mfaEnabled" class="holo-security-pill is-safe">
              <el-icon><CircleCheck /></el-icon>
              <span>MFA 保护中</span>
            </span>

            <button
              v-if="(accountSecurity?.expiringPersonalGrants ?? 0) > 0"
              type="button"
              class="holo-security-pill is-warn"
              @click="emit('navigate', '/profile')"
            >
              <span>{{ accountSecurity?.expiringPersonalGrants }} 项临时授权临期</span>
            </button>
          </div>
        </div>

        <div class="holo-ai-aura-shell" :class="{ 'is-focused': aiFocused }">
          <div class="holo-ai-rotating-beam" aria-hidden="true" />
          <form class="holo-ai-bar" @submit.prevent="submitAiPrompt">
            <span class="ai-spark-icon" aria-hidden="true">
              <el-icon><MagicStick /></el-icon>
            </span>
            <input
              v-model.trim="aiInput"
              type="text"
              class="ai-prompt-input"
              :placeholder="typedPlaceholder || '输入排障目标或自然语言问题，回车拉起 AI 全链路调查…'"
              aria-label="向 AI 智能调查提问"
              @focus="aiFocused = true"
              @blur="aiFocused = false"
            />
            <button
              type="button"
              class="ai-cmdk-trigger"
              title="打开全息快捷指令面板 (Ctrl+K / ⌘K)"
              @click="emit('open-palette')"
            >
              <kbd>{{ isMac ? '⌘K' : 'Ctrl K' }}</kbd>
            </button>
            <button type="submit" class="ai-launch-btn">
              <span>AI 研判</span>
            </button>
          </form>
        </div>

        <div class="holo-prompt-chips" role="list" aria-label="AI 排障快捷灵感">
          <span class="chip-prefix">快捷研判：</span>
          <button
            v-for="chip in AIOPS_QUICK_CHIPS"
            :key="chip.label"
            type="button"
            role="listitem"
            class="holo-prompt-chip"
            :title="chip.prompt"
            @click="emit('ask-ai', chip.prompt)"
          >
            {{ chip.label }}
          </button>
        </div>
      </div>

      <div class="holo-reactor-col">
        <div
          class="holo-reactor-card"
          :class="{ 'is-interactive': canEnterMonitorOverview }"
        >
          <div
            class="reactor-ring-stage"
            :tabindex="canEnterMonitorOverview ? 0 : -1"
            :role="canEnterMonitorOverview ? 'button' : undefined"
            aria-label="进入监控大盘"
            @click="canEnterMonitorOverview && emit('navigate', '/monitor/overview')"
            @keydown.enter.prevent="canEnterMonitorOverview && emit('navigate', '/monitor/overview')"
          >
            <span class="reactor-sonar-wave" />
            <span class="reactor-sonar-wave is-delayed" />
            <svg class="reactor-svg" viewBox="0 0 128 128" aria-hidden="true">
              <defs>
                <linearGradient id="holoScoreGrad" x1="0%" y1="0%" x2="100%" y2="100%">
                  <stop offset="0%" :stop-color="reactorColors[0]" />
                  <stop offset="100%" :stop-color="reactorColors[1]" />
                </linearGradient>
              </defs>
              <circle class="orbit-outer" cx="64" cy="64" r="58" />
              <circle class="orbit-inner" cx="64" cy="64" r="46" />
              <circle class="score-track" cx="64" cy="64" r="52" />
              <circle
                class="score-arc"
                cx="64"
                cy="64"
                r="52"
                stroke="url(#holoScoreGrad)"
                :stroke-dasharray="arcCircumference"
                :stroke-dashoffset="arcOffset"
              />
            </svg>
            <div class="reactor-center">
              <strong class="reactor-score">
                <RollingNumber v-if="!pulse?.dataIncomplete" :value="healthScore" />
                <span v-else>—</span>
              </strong>
              <span class="reactor-unit">健康指数</span>
            </div>
          </div>

          <div class="reactor-telemetry">
            <div class="reactor-head">
              <div class="reactor-head-left">
                <span class="reactor-title">实时运行脉冲</span>
                <button
                  v-if="canEnterMonitorOverview"
                  type="button"
                  class="reactor-enter-btn"
                  @click="emit('navigate', '/monitor/overview')"
                >
                  监控大盘 →
                </button>
              </div>

              <div class="holo-toolbar-strip">
                <button
                  type="button"
                  class="holo-tool-btn"
                  :title="theme === 'dark' ? '切换为晶透亮舱' : '切换为全息暗舱'"
                  aria-label="切换仪表盘明暗舱主题"
                  @click.stop="emit('toggle-theme', $event)"
                >
                  <el-icon><Sunny v-if="theme === 'dark'" /><Moon v-else /></el-icon>
                  <span>{{ theme === 'dark' ? '晶透亮舱' : '全息暗舱' }}</span>
                </button>
                <button
                  type="button"
                  class="holo-tool-btn is-icon-only"
                  :disabled="refreshing"
                  title="立即刷新指挥舱态势"
                  aria-label="刷新工作台数据"
                  @click.stop="emit('refresh')"
                >
                  <el-icon :class="{ 'is-spinning': refreshing }"><Refresh /></el-icon>
                </button>
              </div>
            </div>

            <div class="reactor-kpis">
              <div
                class="rkpi"
                @click="canEnterMonitorOverview && emit('navigate', '/monitor/overview')"
              >
                <span class="rkpi-label">未恢复告警</span>
                <strong
                  class="rkpi-val"
                  :class="{
                    'is-crit': (pulse?.criticalAlertCount ?? 0) > 0,
                    'is-warn': (pulse?.criticalAlertCount ?? 0) === 0 && (pulse?.activeAlertTotal ?? 0) > 0
                  }"
                >
                  <RollingNumber :value="pulse?.activeAlertTotal ?? 0" />
                  <small v-if="(pulse?.criticalAlertCount ?? 0) > 0">
                    ({{ pulse?.criticalAlertCount }}紧急)
                  </small>
                </strong>
              </div>

              <div class="rkpi" @click="emit('navigate', '/asset/agents')">
                <span class="rkpi-label">监控在线</span>
                <strong class="rkpi-val">
                  {{ pulse?.onlineMonitoredHosts ?? 0 }}
                  <small>/ {{ pulse?.monitoredHosts ?? 0 }}</small>
                </strong>
              </div>

              <div class="rkpi" @click="emit('navigate', '/asset/agents')">
                <span class="rkpi-label">专网网关</span>
                <strong
                  class="rkpi-val"
                  :class="{ 'is-crit': (pulse?.offlineSiteGateways ?? 0) > 0 }"
                >
                  {{ pulse?.onlineSiteGateways ?? 0 }}
                  <small>/ {{ pulse?.totalSiteGateways ?? 0 }}</small>
                </strong>
              </div>

              <div class="rkpi">
                <span class="rkpi-label">待办治理</span>
                <strong
                  class="rkpi-val"
                  :class="{ 'is-warn': (governanceCount ?? 0) > 0 }"
                >
                  <RollingNumber :value="governanceCount ?? 0" />
                  <small>项</small>
                </strong>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  CircleCheck,
  Lock,
  MagicStick,
  Moon,
  Refresh,
  Sunny
} from '@element-plus/icons-vue'
import type { DashboardAccountSecurity } from '@/api/dashboard'
import type { MonitorOverviewPulseResult } from '@/api/monitorOverview'
import RollingNumber from './RollingNumber.vue'
import {
  AIOPS_INSPIRATION_PROMPTS,
  AIOPS_QUICK_CHIPS,
  resolveTimeGreeting,
  type DashboardThemeMode
} from './dashboardModel'

const props = defineProps<{
  theme: DashboardThemeMode
  displayUser: string
  roleLabel: string
  accountSecurity?: DashboardAccountSecurity | null
  pulse?: MonitorOverviewPulseResult | null
  governanceCount?: number
  canEnterMonitorOverview: boolean
  refreshing: boolean
}>()

const emit = defineEmits<{
  'ask-ai': [prompt: string]
  'open-palette': []
  'toggle-theme': [event: MouseEvent]
  refresh: []
  navigate: [path: string]
}>()

const greeting = resolveTimeGreeting()
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform || '')
const aiInput = ref('')
const aiFocused = ref(false)

function submitAiPrompt() {
  const prompt = aiInput.value.trim() || AIOPS_INSPIRATION_PROMPTS[promptIdx] || ''
  emit('ask-ai', prompt)
  aiInput.value = ''
}

const postureKey = computed(() => {
  const p = props.pulse?.posture
  if (p === 'critical') return 'critical'
  if (p === 'warning' || p === 'degraded') return 'warning'
  return 'healthy'
})

const postureLabel = computed(() => {
  if (props.pulse?.postureText) return props.pulse.postureText
  if (postureKey.value === 'critical') return '存在紧急告警'
  if (postureKey.value === 'warning') return '需关注预警'
  return '运行平稳'
})

const healthScore = computed(() => {
  const raw = props.pulse?.healthScore
  if (typeof raw !== 'number' || !Number.isFinite(raw)) return 100
  return Math.max(0, Math.min(100, Math.round(raw)))
})

const arcRadius = 52
const arcCircumference = Number((2 * Math.PI * arcRadius).toFixed(2))
const arcOffset = computed(() => {
  const ratio = props.pulse?.dataIncomplete ? 0.75 : healthScore.value / 100
  return Number((arcCircumference * (1 - ratio)).toFixed(2))
})

const reactorColors = computed<[string, string]>(() => {
  if (postureKey.value === 'critical') return ['#f87171', '#ef4444']
  if (postureKey.value === 'warning') return ['#fbbf24', '#f59e0b']
  return ['#22d3ee', '#10b981']
})

// --- Typewriter Rotating AI Prompts ---
const typedPlaceholder = ref('')
let promptIdx = 0
let charIdx = 0
let deleting = false
let typeTimer: number | undefined

function tickTypewriter() {
  const current = AIOPS_INSPIRATION_PROMPTS[promptIdx] || ''
  if (!deleting) {
    charIdx++
    typedPlaceholder.value = current.slice(0, charIdx)
    if (charIdx >= current.length) {
      deleting = true
      typeTimer = window.setTimeout(tickTypewriter, 2600)
      return
    }
    typeTimer = window.setTimeout(tickTypewriter, 52)
  } else {
    charIdx--
    typedPlaceholder.value = current.slice(0, charIdx)
    if (charIdx <= 0) {
      deleting = false
      promptIdx = (promptIdx + 1) % AIOPS_INSPIRATION_PROMPTS.length
      typeTimer = window.setTimeout(tickTypewriter, 320)
      return
    }
    typeTimer = window.setTimeout(tickTypewriter, 24)
  }
}

// --- Effect 2: 60fps Neural Topology Canvas ---
const heroEl = ref<HTMLElement>()
const canvasEl = ref<HTMLCanvasElement>()

interface ParticleNode {
  x: number
  y: number
  vx: number
  vy: number
  r: number
  phase: number
}

let nodes: ParticleNode[] = []
let canvasW = 0
let canvasH = 0
let rafId = 0
let resizeObs: ResizeObserver | undefined
const pointer = { x: -9999, y: -9999, active: false }

function handleMouseMove(e: MouseEvent) {
  const el = heroEl.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  pointer.x = e.clientX - rect.left
  pointer.y = e.clientY - rect.top
  pointer.active = true
}

function handleMouseLeave() {
  pointer.active = false
}

function syncCanvasSize() {
  const el = heroEl.value
  const cvs = canvasEl.value
  if (!el || !cvs) return
  const rect = el.getBoundingClientRect()
  const w = Math.max(320, Math.floor(rect.width))
  const h = Math.max(120, Math.floor(rect.height))
  if (w === canvasW && h === canvasH) return
  canvasW = w
  canvasH = h
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  cvs.width = w * dpr
  cvs.height = h * dpr
  const ctx = cvs.getContext('2d')
  ctx?.setTransform(dpr, 0, 0, dpr, 0, 0)

  const targetCount = Math.min(44, Math.max(22, Math.floor((w * h) / 7200)))
  nodes = Array.from({ length: targetCount }, (_, idx) => ({
    x: ((idx * 97) % w) + Math.random() * 18,
    y: ((idx * 53) % h) + Math.random() * 14,
    vx: (Math.random() - 0.5) * 0.36,
    vy: (Math.random() - 0.5) * 0.28,
    r: 1.3 + (idx % 3) * 0.55,
    phase: idx * 0.7
  }))
}

function paletteRgb(): [string, string] {
  if (postureKey.value === 'critical') return ['248, 113, 113', '245, 158, 11']
  if (postureKey.value === 'warning') return ['251, 191, 36', '34, 211, 238']
  return ['34, 211, 238', '212, 175, 55']
}

function renderCanvas(ts: number) {
  if (typeof document !== 'undefined' && document.hidden) {
    rafId = requestAnimationFrame(renderCanvas)
    return
  }
  const cvs = canvasEl.value
  const ctx = cvs?.getContext('2d')
  if (!ctx || !canvasW || !canvasH) return

  ctx.clearRect(0, 0, canvasW, canvasH)
  const [primaryRgb, goldRgb] = paletteRgb()
  const maxDist = 118

  for (const n of nodes) {
    n.x += n.vx
    n.y += n.vy
    if (n.x < 0 || n.x > canvasW) n.vx *= -1
    if (n.y < 0 || n.y > canvasH) n.vy *= -1

    if (pointer.active) {
      const dx = pointer.x - n.x
      const dy = pointer.y - n.y
      const d = Math.hypot(dx, dy)
      if (d > 8 && d < 150) {
        n.x += (dx / d) * 0.42
        n.y += (dy / d) * 0.42
      }
    }
  }

  for (let i = 0; i < nodes.length; i++) {
    const a = nodes[i]!
    for (let j = i + 1; j < nodes.length; j++) {
      const b = nodes[j]!
      const dist = Math.hypot(a.x - b.x, a.y - b.y)
      if (dist < maxDist) {
        const alpha = (1 - dist / maxDist) * (props.theme === 'dark' ? 0.22 : 0.15)
        ctx.strokeStyle = (i + j) % 5 === 0
          ? `rgba(${goldRgb}, ${alpha})`
          : `rgba(${primaryRgb}, ${alpha})`
        ctx.lineWidth = 1
        ctx.beginPath()
        ctx.moveTo(a.x, a.y)
        ctx.lineTo(b.x, b.y)
        ctx.stroke()
      }
    }
  }

  const t = ts * 0.0025
  for (let i = 0; i < nodes.length; i++) {
    const n = nodes[i]!
    const pulse = 0.55 + 0.45 * Math.sin(t + n.phase)
    const rgb = i % 4 === 0 ? goldRgb : primaryRgb
    ctx.fillStyle = `rgba(${rgb}, ${0.4 + pulse * 0.45})`
    ctx.beginPath()
    ctx.arc(n.x, n.y, n.r + pulse * 0.45, 0, Math.PI * 2)
    ctx.fill()
  }

  rafId = requestAnimationFrame(renderCanvas)
}

onMounted(() => {
  const reducedMotion =
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches

  if (!reducedMotion) {
    tickTypewriter()
  } else {
    typedPlaceholder.value = AIOPS_INSPIRATION_PROMPTS[0] || ''
  }

  if (typeof HTMLCanvasElement !== 'undefined' && !reducedMotion && typeof requestAnimationFrame === 'function') {
    syncCanvasSize()
    if (typeof ResizeObserver !== 'undefined' && heroEl.value) {
      resizeObs = new ResizeObserver(() => syncCanvasSize())
      resizeObs.observe(heroEl.value)
    }
    try {
      const ctx = canvasEl.value?.getContext('2d')
      if (ctx) {
        rafId = requestAnimationFrame(renderCanvas)
      }
    } catch {
      // Headless DOM test environments skip canvas animation cleanly.
    }
  }
})

onBeforeUnmount(() => {
  if (typeTimer) window.clearTimeout(typeTimer)
  if (rafId && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId)
  resizeObs?.disconnect()
})
</script>

<style scoped>
.holo-hero {
  position: relative;
  padding: 14px 18px;
  border-radius: 14px;
  border: 1px solid var(--deck-border);
  background: var(--deck-hero-bg);
  box-shadow: var(--deck-shadow);
  overflow: hidden;
}

.holo-neural-canvas {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}

.holo-hero-vignette {
  position: absolute;
  inset: 0;
  background: radial-gradient(circle at 82% 20%, rgb(212 175 55 / 10%), transparent 52%),
    radial-gradient(circle at 12% 85%, rgb(34 211 238 / 10%), transparent 48%);
  pointer-events: none;
}

.holo-hero-grid {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: minmax(0, 1.35fr) minmax(430px, 1fr);
  gap: 18px;
  align-items: center;
}

.holo-identity-col {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.holo-headline-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.holo-status-beacon {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 3px 10px;
  border-radius: 999px;
  border: 1px solid rgb(16 185 129 / 35%);
  background: rgb(16 185 129 / 12%);
  color: #10b981;
  font-size: 12px;
  font-weight: 600;
  flex: none;
}

.holo-hero.is-posture-warning .holo-status-beacon {
  border-color: rgb(245 158 11 / 40%);
  background: rgb(245 158 11 / 14%);
  color: #f59e0b;
}

.holo-hero.is-posture-critical .holo-status-beacon {
  border-color: rgb(239 68 68 / 45%);
  background: rgb(239 68 68 / 15%);
  color: #f87171;
}

.beacon-core {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
}

.beacon-sonar {
  position: absolute;
  left: 10px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
  animation: holoSonar 2.2s cubic-bezier(0, 0, 0.2, 1) infinite;
}

@keyframes holoSonar {
  0% { transform: scale(1); opacity: 0.75; }
  100% { transform: scale(2.9); opacity: 0; }
}

.holo-greeting {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  color: var(--deck-text-1);
  font-size: 19px;
  font-weight: 750;
  letter-spacing: -0.01em;
}

.holo-role-tag {
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid rgb(212 175 55 / 38%);
  background: rgb(212 175 55 / 12%);
  color: var(--deck-gold);
  font-size: 11.5px;
  font-weight: 600;
}

.holo-security-badges {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-left: auto;
}

.holo-security-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 500;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
}

button.holo-security-pill {
  cursor: pointer;
  transition: transform 0.16s ease, border-color 0.16s ease;
}

button.holo-security-pill:hover {
  transform: translateY(-1px);
  border-color: var(--deck-gold);
}

.holo-security-pill.is-warn {
  border-color: rgb(212 175 55 / 45%);
  color: var(--deck-gold);
}

.holo-security-pill.is-safe {
  color: #10b981;
}

/* --- Effect 3: Conic-Gradient Rotating Aura AI Command Bar --- */
.holo-ai-aura-shell {
  position: relative;
  padding: 1.5px;
  border-radius: 11px;
  overflow: hidden;
  background: var(--deck-border);
  transition: box-shadow 0.22s ease;
}

.holo-ai-aura-shell.is-focused,
.holo-ai-aura-shell:hover {
  box-shadow: 0 0 24px rgb(34 211 238 / 18%), 0 0 12px rgb(212 175 55 / 15%);
}

.holo-ai-rotating-beam {
  position: absolute;
  inset: -160%;
  background: conic-gradient(
    from 0deg,
    transparent 0deg,
    #22d3ee 70deg,
    #d4af37 150deg,
    transparent 220deg,
    #38bdf8 310deg,
    transparent 360deg
  );
  animation: holoBeamSpin 6s linear infinite;
}

@keyframes holoBeamSpin {
  to { transform: rotate(360deg); }
}

.holo-ai-bar {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 6px 5px 11px;
  border-radius: 9.5px;
  background: var(--deck-ai-bg);
  backdrop-filter: blur(16px);
}

.ai-spark-icon {
  display: inline-flex;
  color: var(--deck-gold);
  font-size: 17px;
}

.ai-prompt-input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--deck-text-1);
  font-size: 13px;
}

.ai-prompt-input::placeholder {
  color: var(--deck-text-3);
}

.ai-cmdk-trigger {
  flex: none;
  padding: 3px 8px;
  border: 1px solid var(--deck-border);
  border-radius: 6px;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
  font-size: 11px;
  cursor: pointer;
}

.ai-cmdk-trigger:hover {
  border-color: var(--deck-cyan);
  color: var(--deck-text-1);
}

.ai-cmdk-trigger kbd {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}

.ai-launch-btn {
  flex: none;
  padding: 6px 14px;
  border: 0;
  border-radius: 7px;
  background: linear-gradient(135deg, #d4af37, #f59e0b);
  color: #090d16;
  font-size: 12.5px;
  font-weight: 700;
  cursor: pointer;
  transition: transform 0.15s ease, filter 0.15s ease;
}

.ai-launch-btn:hover {
  filter: brightness(1.08);
  transform: translateY(-1px);
}

.holo-prompt-chips {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.chip-prefix {
  color: var(--deck-text-3);
  font-size: 11.5px;
}

.holo-prompt-chip {
  padding: 2px 9px;
  border: 1px solid var(--deck-border);
  border-radius: 999px;
  background: var(--deck-chip-bg);
  color: var(--deck-text-2);
  font-size: 11.5px;
  cursor: pointer;
  transition: border-color 0.16s ease, color 0.16s ease, transform 0.16s ease;
}

.holo-prompt-chip:hover {
  border-color: var(--deck-cyan);
  color: var(--deck-text-1);
  transform: translateY(-1px);
}

/* --- Effect 4: Integrated Dual-Orbit SVG Health Reactor & Controls --- */
.holo-reactor-col {
  min-width: 0;
}

.holo-reactor-card {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 11px 14px;
  border-radius: 12px;
  border: 1px solid var(--deck-border);
  background: var(--deck-reactor-bg);
  backdrop-filter: blur(14px);
  transition: border-color 0.2s ease;
}

.holo-reactor-card.is-interactive:hover {
  border-color: rgb(34 211 238 / 35%);
}

.reactor-ring-stage {
  position: relative;
  width: 92px;
  height: 92px;
  flex: none;
  display: grid;
  place-items: center;
  cursor: pointer;
}

.reactor-sonar-wave {
  position: absolute;
  width: 70px;
  height: 70px;
  border-radius: 50%;
  border: 1px solid rgb(34 211 238 / 30%);
  animation: reactorWave 3.2s ease-out infinite;
  pointer-events: none;
}

.reactor-sonar-wave.is-delayed {
  animation-delay: 1.6s;
}

@keyframes reactorWave {
  0% { transform: scale(0.75); opacity: 0.7; }
  100% { transform: scale(1.36); opacity: 0; }
}

.reactor-svg {
  width: 92px;
  height: 92px;
}

.orbit-outer {
  fill: none;
  stroke: rgb(212 175 55 / 32%);
  stroke-width: 1;
  stroke-dasharray: 4 7;
  transform-origin: 64px 64px;
  animation: holoBeamSpin 22s linear infinite;
}

.orbit-inner {
  fill: none;
  stroke: rgb(34 211 238 / 30%);
  stroke-width: 1;
  stroke-dasharray: 2 6;
  transform-origin: 64px 64px;
  animation: holoBeamSpin 16s linear infinite reverse;
}

.score-track {
  fill: none;
  stroke: var(--deck-border);
  stroke-width: 6.5;
}

.score-arc {
  fill: none;
  stroke-width: 6.5;
  stroke-linecap: round;
  transform: rotate(-90deg);
  transform-origin: 64px 64px;
  filter: drop-shadow(0 0 5px rgb(34 211 238 / 45%));
  transition: stroke-dashoffset 0.85s cubic-bezier(0.22, 1, 0.36, 1);
}

.reactor-center {
  position: absolute;
  display: flex;
  flex-direction: column;
  align-items: center;
  line-height: 1.05;
}

.reactor-score {
  color: var(--deck-text-1);
  font-size: 21px;
  font-weight: 800;
}

.reactor-unit {
  margin-top: 2px;
  color: var(--deck-text-3);
  font-size: 10px;
}

.reactor-telemetry {
  flex: 1;
  min-width: 0;
}

.reactor-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}

.reactor-head-left {
  display: flex;
  align-items: center;
  gap: 8px;
}

.reactor-title {
  color: var(--deck-text-1);
  font-size: 13px;
  font-weight: 700;
}

.reactor-enter-btn {
  padding: 1px 7px;
  border: 1px solid rgb(34 211 238 / 32%);
  border-radius: 999px;
  background: rgb(34 211 238 / 10%);
  color: var(--deck-cyan);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.reactor-enter-btn:hover {
  background: var(--deck-cyan);
  color: #090d16;
}

.holo-toolbar-strip {
  display: flex;
  align-items: center;
  gap: 6px;
}

.holo-tool-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 26px;
  padding: 0 9px;
  border: 1px solid var(--deck-border);
  border-radius: 7px;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
  font-size: 11.5px;
  cursor: pointer;
  transition: border-color 0.16s ease, color 0.16s ease;
}

.holo-tool-btn.is-icon-only {
  padding: 0 7px;
}

.holo-tool-btn:hover:not(:disabled) {
  border-color: var(--deck-gold);
  color: var(--deck-text-1);
}

.is-spinning {
  animation: holoBeamSpin 1s linear infinite;
}

.reactor-kpis {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 7px;
}

.rkpi {
  padding: 6px 8px;
  border-radius: 8px;
  background: var(--deck-surface-elevated);
  border: 1px solid var(--deck-border);
  cursor: pointer;
  transition: border-color 0.15s ease;
}

.rkpi:hover {
  border-color: rgb(34 211 238 / 35%);
}

.rkpi-label {
  display: block;
  color: var(--deck-text-3);
  font-size: 10.5px;
  white-space: nowrap;
}

.rkpi-val {
  display: block;
  margin-top: 2px;
  color: var(--deck-text-1);
  font-size: 14px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.rkpi-val small {
  font-size: 10.5px;
  font-weight: 500;
  color: var(--deck-text-3);
}

.rkpi-val.is-crit {
  color: #f87171;
}

.rkpi-val.is-warn {
  color: #fbbf24;
}

@media (max-width: 1180px) {
  .holo-hero-grid {
    grid-template-columns: 1fr;
  }
  .holo-security-badges {
    margin-left: 0;
  }
}

@media (max-width: 640px) {
  .reactor-kpis {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (prefers-reduced-motion: reduce) {
  .beacon-sonar,
  .holo-ai-rotating-beam,
  .reactor-sonar-wave,
  .orbit-outer,
  .orbit-inner {
    animation: none !important;
  }
}
</style>
