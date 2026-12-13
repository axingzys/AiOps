<template>
  <div
    class="holo-deck"
    :class="`theme-${theme}`"
    data-testid="holo-dashboard-deck"
  >
    <div class="holo-ambient-mesh" aria-hidden="true" />

    <div class="holo-deck-inner">
      <!-- 第一层：全宽紧凑神经元指挥舱顶栏 + AI 极光排障指令框 + 四格脉冲反应堆 -->
      <HolographicHeroCanvas
        :theme="theme"
        :display-user="displayUser"
        :role-label="roleLabel"
        :account-security="summary?.accountSecurity"
        :pulse="pulse"
        :governance-count="mergedGovernance.length"
        :can-enter-monitor-overview="canEnterMonitorOverview"
        :refreshing="refreshing"
        @ask-ai="handleAskAi"
        @open-palette="paletteVisible = true"
        @toggle-theme="handleToggleTheme"
        @refresh="loadDashboard(true)"
        @navigate="handleNavigate"
      />

      <!-- 第二层：100% 全宽 5 域基础设施与云原生聚光灯微倾角全景矩阵 -->
      <PanoramicAssetMatrix
        :domains="summary?.domains"
        @navigate="handleNavigate"
      />

      <!-- 第三层：全宽零截断磁吸快捷启动横坞 -->
      <MagneticLaunchpadAndFootprints
        :items="quickLaunchItems"
        @navigate="handleNavigate"
        @toggle-pin="handleTogglePin"
        @open-palette="paletteVisible = true"
      />

      <!-- 第四层：等高锁定三栏核心作战舱（待办风险治理 | 近7日双轴霓虹脉搏 | 工作续接与人工变更流） -->
      <div
        class="holo-bento-grid"
        :class="{ 'is-two-col': !summary?.activityPulse?.authorized }"
      >
        <GovernanceRadarInbox
          :items="mergedGovernance"
          @jump="handleGovernanceJump"
          @diagnose="handleGovernanceDiagnose"
        />

        <ActivityPulseAndTimeline
          :pulse="summary?.activityPulse"
          :footprints="summary?.recentFootprints ?? []"
          :theme="theme"
          @navigate="handleNavigate"
          @reconnect-ssh="handleReconnectSsh"
        />
      </div>
    </div>

    <!-- Ctrl+K / ⌘K 全息毛玻璃快捷指令面板 -->
    <HolographicCommandPalette
      :visible="paletteVisible"
      :items="quickLaunchItems"
      :theme="theme"
      @close="paletteVisible = false"
      @navigate="handleNavigate"
      @ask-ai="handleAskAi"
      @toggle-theme="handleToggleTheme"
      @refresh="loadDashboard(true)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  getDashboardSummary,
  type DashboardFootprintItem,
  type DashboardGovernanceItem,
  type DashboardSummaryResponse
} from '@/api/dashboard'
import {
  getMonitorOverviewPulse,
  type MonitorOverviewPulseResult
} from '@/api/monitorOverview'
import { useUserStore } from '@/stores/user'
import { usePermissionStore } from '@/stores/permission'
import {
  launchHostWebSSH,
  openAIOpsDiagnosis,
  openAIOpsInvestigationChat
} from '@/stores/aiopsDrawer'
import HolographicHeroCanvas from './dashboard/HolographicHeroCanvas.vue'
import PanoramicAssetMatrix from './dashboard/PanoramicAssetMatrix.vue'
import GovernanceRadarInbox from './dashboard/GovernanceRadarInbox.vue'
import MagneticLaunchpadAndFootprints from './dashboard/MagneticLaunchpadAndFootprints.vue'
import ActivityPulseAndTimeline from './dashboard/ActivityPulseAndTimeline.vue'
import HolographicCommandPalette from './dashboard/HolographicCommandPalette.vue'
import {
  mergeGovernanceInbox,
  resolveQuickLaunchItems,
  type DashboardThemeMode
} from './dashboard/dashboardModel'

defineOptions({ name: 'Dashboard' })

const THEME_STORAGE_KEY = 'opshub:dashboard:theme'
const PINNED_STORAGE_KEY = 'opshub:dashboard:pinned-launch'
const DEFAULT_PINNED_KEYS = ['connections', 'monitor-overview', 'aiops', 'hosts']
const POLL_INTERVAL_MS = 45_000

const router = useRouter()
const userStore = useUserStore()
const permissionStore = usePermissionStore()

function readStoredTheme(): DashboardThemeMode {
  try {
    const raw = localStorage.getItem(THEME_STORAGE_KEY)
    if (raw === 'light' || raw === 'dark') return raw
  } catch {
    /* ignore storage failures */
  }
  return 'dark'
}

function readStoredPinnedKeys(): string[] {
  try {
    const raw = localStorage.getItem(PINNED_STORAGE_KEY)
    if (raw) {
      const parsed = JSON.parse(raw)
      if (Array.isArray(parsed) && parsed.every(k => typeof k === 'string')) {
        return parsed
      }
    }
  } catch {
    /* ignore storage failures */
  }
  return [...DEFAULT_PINNED_KEYS]
}

const theme = ref<DashboardThemeMode>(readStoredTheme())
const pinnedKeys = ref<string[]>(readStoredPinnedKeys())
const summary = ref<DashboardSummaryResponse | null>(null)
const pulse = ref<MonitorOverviewPulseResult | null>(null)
const refreshing = ref(false)
const paletteVisible = ref(false)

let pollTimer: ReturnType<typeof setInterval> | undefined
let lastFetchAt = 0

const displayUser = computed(() => {
  const u = userStore.userInfo
  return (u?.realName || u?.nickname || u?.username || '运维指挥官').trim()
})

const roleLabel = computed(() => {
  const roles = userStore.userInfo?.roles
  if (Array.isArray(roles) && roles.length > 0) {
    const names = roles
      .map((r: any) => (typeof r === 'string' ? r : r?.name || r?.code || ''))
      .filter(Boolean)
    if (names.length > 0) return names.slice(0, 2).join(' · ')
  }
  if (summary.value?.accountSecurity?.isPlatformAdmin) return '平台管理员'
  return ''
})

const canEnterMonitorOverview = computed(() => {
  return (
    Boolean(pulse.value?.canViewOverview) ||
    permissionStore.has('platform:administer') ||
    permissionStore.allowsNavigation('/monitor/overview') ||
    permissionStore.has('_monitor_monitor_overview')
  )
})

const quickLaunchItems = computed(() => {
  void permissionStore.navigationKey
  return resolveQuickLaunchItems(
    permissionStore,
    pinnedKeys.value,
    canEnterMonitorOverview.value
  )
})

const mergedGovernance = computed(() =>
  mergeGovernanceInbox(summary.value?.governance ?? [], pulse.value)
)

async function loadDashboard(isManual = false) {
  if (refreshing.value && !isManual) return
  refreshing.value = true
  try {
    if (!permissionStore.ready) {
      await permissionStore.load().catch(() => false)
    }
    const [sumRes, pulseRes] = await Promise.allSettled([
      getDashboardSummary(),
      getMonitorOverviewPulse()
    ])
    if (sumRes.status === 'fulfilled' && sumRes.value) {
      summary.value = sumRes.value
    }
    if (pulseRes.status === 'fulfilled' && pulseRes.value) {
      pulse.value = pulseRes.value
    }
    lastFetchAt = Date.now()
  } finally {
    refreshing.value = false
  }
}

function applyTheme(next: DashboardThemeMode) {
  theme.value = next
  try {
    localStorage.setItem(THEME_STORAGE_KEY, next)
  } catch {
    /* ignore storage failures */
  }
}

function handleToggleTheme(event?: MouseEvent) {
  const next: DashboardThemeMode = theme.value === 'dark' ? 'light' : 'dark'
  const doc = document as Document & {
    startViewTransition?: (cb: () => void) => {
      ready: Promise<void>
      finished: Promise<void>
    }
  }
  const reduceMotion =
    typeof window !== 'undefined' &&
    window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

  if (!doc.startViewTransition || reduceMotion || typeof window === 'undefined') {
    applyTheme(next)
    return
  }

  const x = event?.clientX ?? window.innerWidth - 64
  const y = event?.clientY ?? 64
  const endRadius = Math.hypot(
    Math.max(x, window.innerWidth - x),
    Math.max(y, window.innerHeight - y)
  )

  document.documentElement.classList.add('holo-theme-switching')
  const transition = doc.startViewTransition(() => {
    applyTheme(next)
  })

  transition.ready
    .then(() => {
      document.documentElement.animate(
        {
          clipPath: [
            `circle(0px at ${x}px ${y}px)`,
            `circle(${endRadius}px at ${x}px ${y}px)`
          ]
        },
        {
          duration: 500,
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
          pseudoElement: '::view-transition-new(root)'
        }
      )
    })
    .catch(() => {
      /* fallback already applied */
    })

  transition.finished.finally(() => {
    document.documentElement.classList.remove('holo-theme-switching')
  })
}

function handleTogglePin(key: string) {
  const idx = pinnedKeys.value.indexOf(key)
  if (idx >= 0) {
    pinnedKeys.value = pinnedKeys.value.filter(k => k !== key)
  } else {
    pinnedKeys.value = [key, ...pinnedKeys.value]
  }
  try {
    localStorage.setItem(PINNED_STORAGE_KEY, JSON.stringify(pinnedKeys.value))
  } catch {
    /* ignore storage failures */
  }
}

function handleNavigate(path: string) {
  if (!path) return
  void router.push(path)
}

function handleGovernanceJump(item: DashboardGovernanceItem) {
  if (!item.jumpPath) return
  if (item.jumpQuery && Object.keys(item.jumpQuery).length > 0) {
    void router.push({ path: item.jumpPath, query: item.jumpQuery })
    return
  }
  void router.push(item.jumpPath)
}

function handleGovernanceDiagnose(item: DashboardGovernanceItem) {
  if (item.hostId && item.hostId > 0) {
    openAIOpsDiagnosis({ scenario: 'host_incident', hostId: item.hostId })
    return
  }
  if (item.databaseId && item.databaseId > 0) {
    openAIOpsDiagnosis({
      scenario: 'database_diagnosis',
      databaseId: item.databaseId,
      databaseName: item.target || undefined
    })
    return
  }
  if (item.clusterId && item.clusterId > 0) {
    openAIOpsDiagnosis({ scenario: 'k8s_node', clusterId: item.clusterId })
    return
  }
  const prompt = `请协助分析并给出处置步骤：${item.title}（对象：${item.target || '全局'}；详情：${item.detail}）`
  openAIOpsInvestigationChat(prompt)
}

function handleAskAi(prompt: string) {
  openAIOpsInvestigationChat(prompt)
}

function handleReconnectSsh(fp: DashboardFootprintItem) {
  if (!fp.hostId) return
  launchHostWebSSH({
    hostId: fp.hostId,
    hostName: fp.title
  })
}

function handleGlobalKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    paletteVisible.value = !paletteVisible.value
  }
}

function handleVisibilityChange() {
  if (!document.hidden && Date.now() - lastFetchAt > 30_000) {
    void loadDashboard(false)
  }
}

onMounted(() => {
  if (!userStore.userInfo && userStore.token) {
    void userStore.getProfile().catch(() => {})
  }
  void loadDashboard(false)
  window.addEventListener('keydown', handleGlobalKeydown)
  document.addEventListener('visibilitychange', handleVisibilityChange)
  pollTimer = setInterval(() => {
    if (!document.hidden) {
      void loadDashboard(false)
    }
  }, POLL_INTERVAL_MS)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleGlobalKeydown)
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = undefined
  }
})
</script>

<style>
html.holo-theme-switching::view-transition-old(root),
html.holo-theme-switching::view-transition-new(root) {
  animation: none;
  mix-blend-mode: normal;
}

html.holo-theme-switching::view-transition-new(root) {
  z-index: 9999;
}
</style>

<style scoped>
.holo-deck.theme-dark {
  --deck-bg: #080d17;
  --deck-hero-bg: linear-gradient(135deg, rgb(12 20 36 / 94%) 0%, rgb(15 23 42 / 88%) 55%, rgb(18 24 38 / 92%) 100%);
  --deck-surface: rgb(14 22 38 / 82%);
  --deck-surface-elevated: rgb(22 33 54 / 78%);
  --deck-reactor-bg: rgb(9 15 28 / 76%);
  --deck-ai-bg: rgb(8 14 26 / 92%);
  --deck-chip-bg: rgb(18 28 48 / 76%);
  --deck-border: rgb(148 163 184 / 15%);
  --deck-shadow: 0 12px 32px rgb(2 6 23 / 34%);
  --deck-text-1: #f1f5f9;
  --deck-text-2: #94a3b8;
  --deck-text-3: #64748b;
  --deck-gold: #d4af37;
  --deck-cyan: #22d3ee;
  box-shadow: inset 0 1px 0 rgb(34 211 238 / 18%);
}

.holo-deck.theme-light {
  --deck-bg: #f2f6fc;
  --deck-hero-bg: linear-gradient(135deg, rgb(255 255 255 / 96%) 0%, rgb(246 250 255 / 95%) 58%, rgb(254 251 241 / 93%) 100%);
  --deck-surface: rgb(255 255 255 / 94%);
  --deck-surface-elevated: rgb(246 249 254 / 96%);
  --deck-reactor-bg: rgb(248 251 255 / 94%);
  --deck-ai-bg: rgb(255 255 255 / 98%);
  --deck-chip-bg: rgb(241 245 249 / 92%);
  --deck-border: rgb(15 23 42 / 10%);
  --deck-shadow: 0 8px 24px rgb(15 23 42 / 6%);
  --deck-text-1: #0f172a;
  --deck-text-2: #475569;
  --deck-text-3: #64748b;
  --deck-gold: #b48512;
  --deck-cyan: #0891b2;
}

.holo-deck {
  position: relative;
  display: flex;
  flex-direction: column;
  margin: calc(-1 * var(--layout-content-padding, 20px));
  min-height: calc(100vh - 60px);
  padding: 13px 16px;
  background: var(--deck-bg);
  color: var(--deck-text-1);
  overflow-x: clip;
  box-sizing: border-box;
  transition: background-color 0.25s ease, color 0.25s ease;
}

@media (min-width: 1361px) and (min-height: 880px) {
  .holo-deck {
    height: calc(100vh - 60px);
  }
}

.holo-ambient-mesh {
  position: absolute;
  inset: 0;
  pointer-events: none;
  background-image:
    radial-gradient(760px circle at 8% 4%, rgb(34 211 238 / 8%), transparent 65%),
    radial-gradient(680px circle at 92% 8%, rgb(212 175 55 / 9%), transparent 62%),
    linear-gradient(rgb(148 163 184 / 4%) 1px, transparent 1px),
    linear-gradient(90deg, rgb(148 163 184 / 4%) 1px, transparent 1px);
  background-size: auto, auto, 36px 36px, 36px 36px;
  mask-image: linear-gradient(180deg, #000 0%, rgb(0 0 0 / 58%) 60%, transparent 100%);
}

.holo-deck.theme-light .holo-ambient-mesh {
  background-image:
    radial-gradient(760px circle at 8% 4%, rgb(8 145 178 / 7%), transparent 65%),
    radial-gradient(680px circle at 92% 8%, rgb(212 175 55 / 10%), transparent 62%),
    linear-gradient(rgb(15 23 42 / 3.5%) 1px, transparent 1px),
    linear-gradient(90deg, rgb(15 23 42 / 3.5%) 1px, transparent 1px);
}

/* 100% 全宽流体容器，左右与顶栏面包屑及右上角按钮严丝合缝对齐 */
.holo-deck-inner {
  position: relative;
  z-index: 1;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 12px;
  width: 100%;
  max-width: 100%;
}

/* 第四层：等高锁定三栏核心作战舱，自适应吃满首屏剩余高度，消灭底部与左右留白 */
.holo-bento-grid {
  flex: 1 1 0;
  display: grid;
  grid-template-columns: minmax(0, 1.28fr) minmax(0, 1.05fr) minmax(320px, 0.92fr);
  gap: 12px;
  min-height: 350px;
  align-items: stretch;
}

.holo-bento-grid.is-two-col {
  grid-template-columns: minmax(0, 1.45fr) minmax(320px, 1fr);
}

@media (max-width: 1360px) {
  .holo-bento-grid {
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    max-height: none;
  }
  .holo-bento-grid > :first-child {
    grid-column: 1 / -1;
    max-height: 360px;
  }
}

@media (max-width: 960px) {
  .holo-bento-grid,
  .holo-bento-grid.is-two-col {
    grid-template-columns: 1fr;
    max-height: none;
  }
}
</style>
