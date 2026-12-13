<template>
  <section class="holo-panel gov-panel" aria-label="待办风险与治理中心">
    <header class="panel-header">
      <div class="panel-title-wrap">
        <span class="panel-indicator" :class="{ 'is-alert': criticalCount > 0 }" />
        <h2>待办风险与治理中心</h2>
        <span class="panel-count-pill">
          {{ items.length ? `${items.length} 项待关注` : '全绿巡航' }}
        </span>
      </div>

      <div class="gov-filter-pills" role="tablist" aria-label="治理事项分类">
        <button
          v-for="tab in categories"
          :key="tab.key"
          type="button"
          role="tab"
          :aria-selected="activeCategory === tab.key"
          class="gov-pill"
          :class="{ 'is-active': activeCategory === tab.key }"
          @click="activeCategory = tab.key"
        >
          <span>{{ tab.label }}</span>
          <em v-if="tab.count > 0">{{ tab.count }}</em>
        </button>
      </div>
    </header>

    <div v-if="filteredItems.length" class="gov-list-wrap">
      <TransitionGroup name="gov-flip" tag="ul" class="gov-list">
        <li
          v-for="item in filteredItems"
          :key="item.key"
          class="gov-row"
          :class="`sev-${item.severity}`"
        >
          <span class="gov-breathing-edge" aria-hidden="true" />

          <div class="gov-body" @click="emit('jump', item)">
            <div class="gov-top-line">
              <span class="gov-sev-tag" :class="`is-${item.severity}`">
                {{ severityText(item.severity) }}
              </span>
              <span class="gov-cat-tag">{{ item.categoryLabel }}</span>
              <strong class="gov-title">{{ item.title }}</strong>
              <span v-if="item.occurredAt" class="gov-time">
                {{ formatRelativeTime(item.occurredAt) }}
              </span>
            </div>

            <div class="gov-detail-line">
              <code v-if="item.target" class="gov-target">{{ item.target }}</code>
              <span class="gov-detail">{{ item.detail }}</span>
            </div>
          </div>

          <div class="gov-actions">
            <button
              type="button"
              class="gov-ai-btn"
              title="使用 AI 智能研判分析此风险项"
              @click.stop="emit('diagnose', item)"
            >
              <el-icon><MagicStick /></el-icon>
              <span>AI 研判</span>
            </button>
            <button
              type="button"
              class="gov-go-btn"
              @click.stop="emit('jump', item)"
            >
              <span>处置</span>
            </button>
          </div>
        </li>
      </TransitionGroup>
    </div>

    <!-- Effect 7: 360° SVG Laser Radar Sweep when all governance items are clear -->
    <div v-else class="gov-radar-clear">
      <div class="radar-stage" aria-hidden="true">
        <div class="radar-sweep-cone" />
        <svg viewBox="0 0 140 140" class="radar-grid-svg">
          <circle cx="70" cy="70" r="62" class="r-ring" />
          <circle cx="70" cy="70" r="42" class="r-ring" />
          <circle cx="70" cy="70" r="22" class="r-ring" />
          <line x1="8" y1="70" x2="132" y2="70" class="r-axis" />
          <line x1="70" y1="8" x2="70" y2="132" class="r-axis" />
          <circle cx="96" cy="46" r="3" class="r-blip" />
          <circle cx="44" cy="88" r="2.5" class="r-blip is-delayed" />
        </svg>
      </div>
      <div class="radar-copy">
        <strong>{{ activeCategory === 'all' ? '全栈治理项健康，持续巡航扫描中' : '当前分类下暂无待处理风险项' }}</strong>
        <p>实时告警、SSL 证书、托管凭据、主机巡检与防火墙配置均未发现待办异常。</p>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { MagicStick } from '@element-plus/icons-vue'
import type { DashboardGovernanceItem } from '@/api/dashboard'
import { formatRelativeTime } from './dashboardModel'

const props = defineProps<{
  items: DashboardGovernanceItem[]
}>()

const emit = defineEmits<{
  jump: [item: DashboardGovernanceItem]
  diagnose: [item: DashboardGovernanceItem]
}>()

type FilterKey = 'all' | 'alert' | 'cert_cred' | 'inspection_task' | 'network_agent' | 'security'
const activeCategory = ref<FilterKey>('all')

const criticalCount = computed(() =>
  props.items.filter(item => item.severity === 'critical').length
)

const categories = computed(() => {
  const countOf = (cat: string) => props.items.filter(item => item.category === cat).length
  const defs: Array<{ key: FilterKey; label: string; count: number }> = [
    { key: 'all', label: '全部', count: props.items.length },
    { key: 'alert', label: '实时告警', count: countOf('alert') },
    { key: 'cert_cred', label: '证书与凭据', count: countOf('cert_cred') },
    { key: 'inspection_task', label: '巡检与作业', count: countOf('inspection_task') },
    { key: 'network_agent', label: '网络与集群', count: countOf('network_agent') },
    { key: 'security', label: '账号合规', count: countOf('security') }
  ]
  return defs.filter(d => d.key === 'all' || d.count > 0 || activeCategory.value === d.key)
})

const filteredItems = computed(() => {
  if (activeCategory.value === 'all') return props.items
  return props.items.filter(item => item.category === activeCategory.value)
})

function severityText(sev: string): string {
  if (sev === 'critical') return '紧急'
  if (sev === 'warning') return '预警'
  return '提示'
}
</script>

<style scoped>
.holo-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  border-radius: 13px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface);
  box-shadow: var(--deck-shadow);
  overflow: hidden;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 11px 15px;
  border-bottom: 1px solid var(--deck-border);
  flex: none;
}

.panel-title-wrap {
  display: flex;
  align-items: center;
  gap: 9px;
}

.panel-indicator {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #10b981;
  box-shadow: 0 0 8px rgb(16 185 129 / 60%);
}

.panel-indicator.is-alert {
  background: #ef4444;
  box-shadow: 0 0 10px rgb(239 68 68 / 75%);
}

.panel-title-wrap h2 {
  margin: 0;
  color: var(--deck-text-1);
  font-size: 15px;
  font-weight: 700;
}

.panel-count-pill {
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
  font-size: 11.5px;
  font-weight: 600;
}

.gov-filter-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}

.gov-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 1px solid var(--deck-border);
  border-radius: 999px;
  background: transparent;
  color: var(--deck-text-2);
  font-size: 12px;
  cursor: pointer;
  transition: all 0.15s ease;
}

.gov-pill:hover {
  border-color: var(--deck-cyan);
  color: var(--deck-text-1);
}

.gov-pill.is-active {
  border-color: var(--deck-gold);
  background: rgb(212 175 55 / 15%);
  color: var(--deck-gold);
  font-weight: 600;
}

.gov-pill em {
  font-style: normal;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.gov-list-wrap {
  flex: 1;
  min-height: 0;
  padding: 9px 12px 12px;
  overflow-y: auto;
}

.gov-list-wrap::-webkit-scrollbar {
  width: 5px;
}

.gov-list-wrap::-webkit-scrollbar-thumb {
  background: rgb(148 163 184 / 24%);
  border-radius: 3px;
}

.gov-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.gov-row {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 13px 11px 16px;
  border-radius: 10px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface-elevated);
  overflow: hidden;
  transition: border-color 0.18s ease, transform 0.18s ease;
}

.gov-row:hover {
  border-color: var(--deck-cyan);
  transform: translateX(2px);
}

.gov-breathing-edge {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 3.5px;
  background: #38bdf8;
}

.gov-row.sev-critical .gov-breathing-edge {
  background: #ef4444;
  box-shadow: 0 0 10px #ef4444;
  animation: edgePulse 1.8s ease-in-out infinite;
}

.gov-row.sev-warning .gov-breathing-edge {
  background: #f59e0b;
}

@keyframes edgePulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}

.gov-body {
  flex: 1;
  min-width: 0;
  cursor: pointer;
}

.gov-top-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
}

.gov-sev-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 700;
}

.gov-sev-tag.is-critical {
  color: #f87171;
  background: rgb(239 68 68 / 16%);
}

.gov-sev-tag.is-warning {
  color: #fbbf24;
  background: rgb(245 158 11 / 16%);
}

.gov-sev-tag.is-info {
  color: #38bdf8;
  background: rgb(56 189 248 / 15%);
}

.gov-cat-tag {
  color: var(--deck-text-3);
  font-size: 11.5px;
}

.gov-title {
  color: var(--deck-text-1);
  font-size: 13.5px;
  font-weight: 650;
}

.gov-time {
  margin-left: auto;
  color: var(--deck-text-3);
  font-size: 11.5px;
}

.gov-detail-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 5px;
  color: var(--deck-text-2);
  font-size: 12px;
}

.gov-target {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--deck-chip-bg);
  color: var(--deck-cyan);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
}

.gov-detail {
  overflow: hidden;
  text-overflow: ellipsis;
}

.gov-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.gov-ai-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 5px 10px;
  border: 1px solid rgb(212 175 55 / 45%);
  border-radius: 7px;
  background: rgb(212 175 55 / 12%);
  color: var(--deck-gold);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.16s ease;
}

.gov-ai-btn:hover {
  background: linear-gradient(135deg, #d4af37, #f59e0b);
  color: #090d16;
}

.gov-go-btn {
  padding: 5px 10px;
  border: 1px solid var(--deck-border);
  border-radius: 7px;
  background: var(--deck-surface);
  color: var(--deck-text-1);
  font-size: 12px;
  cursor: pointer;
  transition: border-color 0.15s ease;
}

.gov-go-btn:hover {
  border-color: var(--deck-cyan);
  color: var(--deck-cyan);
}

/* FLIP TransitionGroup Animations */
.gov-flip-move,
.gov-flip-enter-active,
.gov-flip-leave-active {
  transition: all 0.28s cubic-bezier(0.22, 1, 0.36, 1);
}

.gov-flip-enter-from,
.gov-flip-leave-to {
  opacity: 0;
  transform: translateY(8px);
}

/* --- Laser Radar Sweep Empty State --- */
.gov-radar-clear {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 22px;
  padding: 24px 20px;
  min-height: 220px;
}

.radar-stage {
  position: relative;
  width: 118px;
  height: 118px;
  flex: none;
  border-radius: 50%;
  overflow: hidden;
}

.radar-sweep-cone {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  background: conic-gradient(
    from 0deg,
    rgb(16 185 129 / 34%) 0deg,
    rgb(34 211 238 / 8%) 65deg,
    transparent 95deg,
    transparent 360deg
  );
  animation: radarSpin 3.6s linear infinite;
}

@keyframes radarSpin {
  to { transform: rotate(360deg); }
}

.radar-grid-svg {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
}

.r-ring {
  fill: none;
  stroke: rgb(16 185 129 / 28%);
  stroke-width: 1;
}

.r-axis {
  stroke: rgb(16 185 129 / 18%);
  stroke-width: 1;
  stroke-dasharray: 3 3;
}

.r-blip {
  fill: #10b981;
  filter: drop-shadow(0 0 4px #10b981);
  animation: edgePulse 2.4s ease-in-out infinite;
}

.r-blip.is-delayed {
  animation-delay: 1.2s;
}

.radar-copy strong {
  display: block;
  color: var(--deck-text-1);
  font-size: 15px;
}

.radar-copy p {
  margin: 6px 0 0;
  color: var(--deck-text-2);
  font-size: 13px;
  max-width: 340px;
  line-height: 1.55;
}

@media (max-width: 680px) {
  .gov-row {
    flex-direction: column;
    align-items: flex-start;
  }
  .gov-actions {
    width: 100%;
    justify-content: flex-end;
  }
  .gov-radar-clear {
    flex-direction: column;
    text-align: center;
  }
}

@media (prefers-reduced-motion: reduce) {
  .gov-breathing-edge,
  .radar-sweep-cone,
  .r-blip {
    animation: none !important;
  }
}
</style>
