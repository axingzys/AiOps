<template>
  <section
    v-if="visibleCards.length"
    ref="matrixEl"
    class="holo-matrix"
    aria-label="全域基础设施与云原生家底"
    @mousemove="handleMatrixMove"
    @mouseleave="handleMatrixLeave"
  >
    <article
      v-for="card in visibleCards"
      :key="card.key"
      class="holo-asset-card"
      :style="cardStyle(card)"
      tabindex="0"
      role="button"
      @mousemove="e => handleCardTilt(e, card.key)"
      @mouseleave="resetCardTilt(card.key)"
      @click="emit('navigate', card.path)"
      @keydown.enter.prevent="emit('navigate', card.path)"
    >
      <div class="card-spotlight-border" aria-hidden="true" />
      <div class="card-sheen" aria-hidden="true" />

      <div class="card-inner">
        <header class="card-top">
          <div class="card-emblem" :style="{ '--accent': card.accent }">
            <el-icon><component :is="card.icon" /></el-icon>
          </div>
          <div class="card-heading">
            <span class="card-domain" :title="card.title">{{ card.title }}</span>
            <span class="card-badge" :class="`is-${card.badgeTone}`" :title="card.badge">
              {{ card.badge }}
            </span>
          </div>
        </header>

        <div class="card-primary-row">
          <div class="card-primary-metric">
            <strong class="metric-figure">
              <RollingNumber
                v-if="!card.isCurrency"
                :value="card.primaryValue"
              />
              <span v-else>{{ card.currencyText }}</span>
            </strong>
            <span class="metric-unit">{{ card.primaryUnit }}</span>
          </div>
          <span v-if="card.sideTag" class="card-side-tag">{{ card.sideTag }}</span>
        </div>

        <div v-if="card.key === 'compute'" class="card-uplink-viz" aria-hidden="true">
          <div class="uplink-track-row">
            <span class="uplink-tag">专网站点</span>
            <svg viewBox="0 0 180 14" class="uplink-svg" preserveAspectRatio="none">
              <line x1="6" y1="7" x2="174" y2="7" class="uplink-rail" />
              <line x1="6" y1="7" x2="174" y2="7" class="uplink-stream" />
              <circle cx="6" cy="7" r="3.2" class="uplink-node is-site" />
              <circle cx="90" cy="7" r="2.8" class="uplink-node is-relay" />
              <circle cx="174" cy="7" r="3.5" class="uplink-node is-core" />
            </svg>
            <span class="uplink-tag">中心平台</span>
          </div>
        </div>
        <div v-else class="card-meter-track" aria-hidden="true">
          <span
            class="card-meter-fill"
            :style="{ width: `${card.meterPercent}%`, background: card.accent }"
          />
        </div>

        <dl class="card-submetrics">
          <div v-for="sub in card.subs" :key="sub.label">
            <dt>{{ sub.label }}</dt>
            <dd :class="{ 'is-alert': sub.alert }" :title="sub.value">{{ sub.value }}</dd>
          </div>
        </dl>
      </div>
    </article>
  </section>
</template>

<script setup lang="ts">
import { computed, markRaw, reactive, ref, type Component } from 'vue'
import {
  Cloudy,
  Coin,
  Connection,
  DocumentChecked,
  OfficeBuilding,
  Share
} from '@element-plus/icons-vue'
import type { DashboardDomains } from '@/api/dashboard'
import RollingNumber from './RollingNumber.vue'
import { formatCompactCurrency } from './dashboardModel'

const props = defineProps<{
  domains?: DashboardDomains | null
}>()

const emit = defineEmits<{
  navigate: [path: string]
}>()

interface AssetCardVM {
  key: string
  title: string
  path: string
  accent: string
  icon: Component
  badge: string
  badgeTone: 'ok' | 'warn' | 'crit' | 'calm'
  primaryValue: number
  primaryUnit: string
  sideTag?: string
  isCurrency?: boolean
  currencyText?: string
  meterPercent: number
  subs: Array<{ label: string; value: string; alert?: boolean }>
}

const ENGINE_SHORT_NAMES: Record<string, string> = {
  postgresql: 'PG',
  postgres: 'PG',
  elasticsearch: 'ES',
  mysql: 'MySQL',
  redis: 'Redis',
  mongodb: 'Mongo',
  clickhouse: 'CK',
  oracle: 'Oracle',
  sqlserver: 'MSSQL'
}

function formatEngineMix(breakdown?: Record<string, number>): string {
  if (!breakdown) return '—'
  const entries = Object.entries(breakdown)
    .filter(([, count]) => count > 0)
    .sort((a, b) => b[1] - a[1])
  if (!entries.length) return '—'
  return entries
    .slice(0, 3)
    .map(([k, v]) => `${ENGINE_SHORT_NAMES[k.toLowerCase()] || k.toUpperCase()} ${v}`)
    .join(' · ')
}

const visibleCards = computed<AssetCardVM[]>(() => {
  const d = props.domains
  if (!d) return []
  const list: AssetCardVM[] = []

  if (d.compute.authorized) {
    const c = d.compute
    const onlinePct = c.totalHosts > 0 ? Math.round((c.onlineHosts / c.totalHosts) * 100) : 100
    list.push({
      key: 'compute',
      title: '主机与专网接入',
      path: '/asset/hosts',
      accent: '#22d3ee',
      icon: markRaw(OfficeBuilding),
      badge: c.offlineHosts > 0 ? `${c.offlineHosts} 离线` : `在线 ${onlinePct}%`,
      badgeTone: c.offlineHosts > 0 ? 'warn' : 'ok',
      primaryValue: c.totalHosts,
      primaryUnit: '台主机资产',
      sideTag: `Linux ${c.linuxHosts} · Win ${c.windowsHosts}`,
      meterPercent: onlinePct,
      subs: [
        { label: '在线 / 离线', value: `${c.onlineHosts} / ${c.offlineHosts}`, alert: c.offlineHosts > 0 },
        { label: '专网网关', value: c.totalGateways > 0 ? `${c.onlineGateways}/${c.totalGateways} 在线` : '中心直连', alert: c.onlineGateways < c.totalGateways },
        { label: 'Agent 心跳', value: `${c.healthyAgents}/${c.totalAgents}` }
      ]
    })
  }

  if (d.kubernetes.authorized) {
    const k = d.kubernetes
    const k8sPct = k.totalClusters > 0 ? Math.round((k.healthyClusters / k.totalClusters) * 100) : 100
    list.push({
      key: 'kubernetes',
      title: '容器与云原生',
      path: '/kubernetes/clusters',
      accent: '#a78bfa',
      icon: markRaw(Connection),
      badge: k.abnormalClusters > 0 ? `${k.abnormalClusters} 集群异常` : '集群正常',
      badgeTone: k.abnormalClusters > 0 ? 'crit' : 'ok',
      primaryValue: k.totalClusters,
      primaryUnit: '个 K8s 集群',
      meterPercent: k8sPct,
      subs: [
        { label: '健康 / 异常', value: `${k.healthyClusters} / ${k.abnormalClusters}`, alert: k.abnormalClusters > 0 },
        { label: '工作节点', value: `${k.totalNodes} Nodes` },
        { label: '运行负载', value: `${k.totalPods.toLocaleString('zh-CN')} Pods` }
      ]
    })
  }

  if (d.dataAndVirt.authorized) {
    const dv = d.dataAndVirt
    const pct = dv.totalDatabases > 0 ? Math.round((dv.enabledDatabases / dv.totalDatabases) * 100) : 100
    const engineSummary = formatEngineMix(dv.engineBreakdown)
    list.push({
      key: 'dataAndVirt',
      title: '数据库与虚拟化',
      path: dv.databasesAuthorized ? '/asset/databases' : '/asset/virtualization',
      accent: '#2dd4bf',
      icon: markRaw(Coin),
      badge: dv.databasesAuthorized
        ? (dv.totalDatabases > 0 ? `${dv.enabledDatabases}/${dv.totalDatabases} 启用` : '待纳管')
        : `${dv.totalVirtPlatforms} 平台`,
      badgeTone: dv.enabledDatabases > 0 ? 'ok' : 'calm',
      primaryValue: dv.databasesAuthorized ? dv.totalDatabases : dv.totalVirtPlatforms,
      primaryUnit: dv.databasesAuthorized ? '个数据库实例' : '套虚拟化平台',
      meterPercent: pct,
      subs: [
        { label: '引擎构成', value: dv.databasesAuthorized ? engineSummary : '—' },
        { label: '虚拟化平台', value: dv.virtAuthorized ? `${dv.totalVirtPlatforms} 套` : '按权限受限' },
        { label: '纳管虚机', value: dv.virtAuthorized ? `${dv.totalVirtGuests} VM` : '—' }
      ]
    })
  }

  if (d.networkAndCerts.authorized) {
    const nc = d.networkAndCerts
    const riskTotal = nc.expiringCertificates + nc.riskCredentials
    list.push({
      key: 'networkAndCerts',
      title: '网络与证书凭据',
      path: nc.networkAuthorized ? '/asset/network-devices' : (nc.sslAuthorized ? '/ssl-cert/certificates' : '/asset/credentials'),
      accent: '#f59e0b',
      icon: markRaw(Share),
      badge: riskTotal > 0 ? `${riskTotal} 项预警` : '边界合规',
      badgeTone: riskTotal > 0 ? 'warn' : 'ok',
      primaryValue: nc.networkAuthorized ? nc.totalNetworkDevices : (nc.sslAuthorized ? nc.totalCertificates : nc.totalCredentials),
      primaryUnit: nc.networkAuthorized ? '台网络设备' : (nc.sslAuthorized ? '张 SSL 证书' : '条托管凭据'),
      meterPercent: riskTotal > 0 ? 72 : 100,
      subs: [
        { label: '防火墙/交换', value: nc.networkAuthorized ? `${nc.firewallCount} / ${nc.switchRouterCount}` : '—' },
        { label: 'SSL 证书', value: nc.sslAuthorized ? `${nc.totalCertificates} (${nc.expiringCertificates} 临期)` : '—', alert: nc.expiringCertificates > 0 },
        { label: '托管凭据', value: nc.credentialsAuthorized ? `${nc.totalCredentials} 条` : '—', alert: nc.riskCredentials > 0 }
      ]
    })
  }

  const hasActiveCloud =
    d.cloudAndBilling.authorized &&
    (d.cloudAndBilling.totalCloudAccounts > 0 || d.cloudAndBilling.monthlyAmount > 0)

  if (hasActiveCloud) {
    const cb = d.cloudAndBilling
    list.push({
      key: 'cloudAndBilling',
      title: '多云与费用治理',
      path: cb.billingAuthorized ? '/asset/cloud-billing' : '/asset/cloud-accounts',
      accent: '#60a5fa',
      icon: markRaw(Cloudy),
      badge: cb.billingMonth,
      badgeTone: 'calm',
      primaryValue: cb.totalCloudAccounts,
      primaryUnit: cb.billingAuthorized ? '当月账单累计' : '个多云账号',
      isCurrency: cb.billingAuthorized,
      currencyText: formatCompactCurrency(cb.monthlyAmount, cb.currency),
      meterPercent: cb.totalCloudAccounts > 0 ? Math.round((cb.enabledCloudAccounts / cb.totalCloudAccounts) * 100) : 85,
      subs: [
        { label: '纳管云账号', value: cb.cloudAuthorized ? `${cb.enabledCloudAccounts} / ${cb.totalCloudAccounts} 启用` : '—' },
        { label: '账期月份', value: cb.billingMonth },
        { label: '结算币种', value: cb.currency || 'CNY' }
      ]
    })
  } else if (d.operations?.authorized) {
    const ops = d.operations
    const healthyPct =
      ops.inspectedHosts7d > 0
        ? Math.max(15, Math.round(((ops.inspectedHosts7d - ops.riskHosts7d) / ops.inspectedHosts7d) * 100))
        : 100
    list.push({
      key: 'operations',
      title: '巡检与自动化作业',
      path: ops.inspectionsAuthorized ? '/asset/host-inspections' : '/task/execution-history',
      accent: '#34d399',
      icon: markRaw(DocumentChecked),
      badge: ops.riskHosts7d > 0 ? `${ops.riskHosts7d} 台存风险` : '巡检正常',
      badgeTone: ops.riskHosts7d > 0 ? 'warn' : 'ok',
      primaryValue: ops.inspectionsAuthorized ? ops.inspectedHosts7d : ops.totalTasks7d,
      primaryUnit: ops.inspectionsAuthorized ? '台近7日巡检主机' : '次近7日作业',
      meterPercent: healthyPct,
      subs: [
        { label: '7日巡检报告', value: ops.inspectionsAuthorized ? `${ops.totalReports7d} 份` : '—' },
        { label: '风险主机数', value: ops.inspectionsAuthorized ? `${ops.riskHosts7d} 台` : '—', alert: ops.riskHosts7d > 0 },
        {
          label: '自动化作业',
          value: ops.tasksAuthorized
            ? (ops.totalTasks7d > 0 ? `${ops.successTasks7d}/${ops.totalTasks7d} 成功` : '就绪待命')
            : '—',
          alert: ops.failedTasks7d > 0
        }
      ]
    })
  } else if (d.cloudAndBilling.authorized) {
    const cb = d.cloudAndBilling
    list.push({
      key: 'cloudAndBilling',
      title: '多云与费用治理',
      path: cb.billingAuthorized ? '/asset/cloud-billing' : '/asset/cloud-accounts',
      accent: '#60a5fa',
      icon: markRaw(Cloudy),
      badge: cb.billingMonth,
      badgeTone: 'calm',
      primaryValue: cb.totalCloudAccounts,
      primaryUnit: cb.billingAuthorized ? '当月账单累计' : '个多云账号',
      isCurrency: cb.billingAuthorized,
      currencyText: formatCompactCurrency(cb.monthlyAmount, cb.currency),
      meterPercent: 85,
      subs: [
        { label: '纳管云账号', value: cb.cloudAuthorized ? `${cb.enabledCloudAccounts} / ${cb.totalCloudAccounts} 启用` : '—' },
        { label: '账期月份', value: cb.billingMonth },
        { label: '结算币种', value: cb.currency || 'CNY' }
      ]
    })
  }

  return list
})

// --- Effect 5: Cursor-Tracking Spotlight & 3D Micro-Tilt ---
const matrixEl = ref<HTMLElement>()
const tilts = reactive<Record<string, { rx: number; ry: number; gx: number; gy: number; active: boolean }>>({})

function handleMatrixMove(e: MouseEvent) {
  const el = matrixEl.value
  if (!el) return
  const cards = el.querySelectorAll<HTMLElement>('.holo-asset-card')
  cards.forEach(cardEl => {
    const r = cardEl.getBoundingClientRect()
    cardEl.style.setProperty('--spot-x', `${e.clientX - r.left}px`)
    cardEl.style.setProperty('--spot-y', `${e.clientY - r.top}px`)
  })
}

function handleMatrixLeave() {
  const el = matrixEl.value
  if (!el) return
  el.querySelectorAll<HTMLElement>('.holo-asset-card').forEach(cardEl => {
    cardEl.style.setProperty('--spot-x', '-999px')
    cardEl.style.setProperty('--spot-y', '-999px')
  })
}

function handleCardTilt(e: MouseEvent, key: string) {
  const target = e.currentTarget as HTMLElement | null
  if (!target) return
  const rect = target.getBoundingClientRect()
  const nx = (e.clientX - rect.left) / Math.max(1, rect.width) - 0.5
  const ny = (e.clientY - rect.top) / Math.max(1, rect.height) - 0.5
  tilts[key] = {
    rx: Number((-ny * 6.5).toFixed(2)),
    ry: Number((nx * 6.5).toFixed(2)),
    gx: Math.round((nx + 0.5) * 100),
    gy: Math.round((ny + 0.5) * 100),
    active: true
  }
}

function resetCardTilt(key: string) {
  tilts[key] = { rx: 0, ry: 0, gx: 50, gy: 50, active: false }
}

function cardStyle(card: AssetCardVM) {
  const t = tilts[card.key]
  return {
    '--card-accent': card.accent,
    '--glare-x': `${t?.gx ?? 50}%`,
    '--glare-y': `${t?.gy ?? 50}%`,
    transform: t?.active
      ? `perspective(880px) rotateX(${t.rx}deg) rotateY(${t.ry}deg) translateY(-2px)`
      : 'perspective(880px) rotateX(0deg) rotateY(0deg) translateY(0)'
  }
}
</script>

<style scoped>
.holo-matrix {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(236px, 1fr));
  gap: 12px;
}

.holo-asset-card {
  --spot-x: -999px;
  --spot-y: -999px;
  position: relative;
  border-radius: 13px;
  background: var(--deck-surface);
  border: 1px solid var(--deck-border);
  box-shadow: var(--deck-shadow);
  cursor: pointer;
  overflow: hidden;
  will-change: transform;
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), border-color 0.2s ease;
}

.holo-asset-card:focus-visible {
  outline: 2px solid var(--deck-cyan);
  outline-offset: 2px;
}

.card-spotlight-border {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  padding: 1.4px;
  background: radial-gradient(
    240px circle at var(--spot-x) var(--spot-y),
    var(--card-accent, #22d3ee),
    rgb(212 175 55 / 45%) 42%,
    transparent 74%
  );
  -webkit-mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
  pointer-events: none;
}

.card-sheen {
  position: absolute;
  inset: 0;
  background: radial-gradient(
    200px circle at var(--glare-x, 50%) var(--glare-y, 50%),
    rgb(255 255 255 / 7%),
    transparent 65%
  );
  opacity: 0;
  transition: opacity 0.2s ease;
  pointer-events: none;
}

.holo-asset-card:hover .card-sheen {
  opacity: 1;
}

.card-inner {
  position: relative;
  z-index: 1;
  padding: 13px 15px 12px;
}

.card-top {
  display: flex;
  align-items: center;
  gap: 9px;
}

.card-emblem {
  width: 32px;
  height: 32px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 9px;
  background: color-mix(in srgb, var(--accent) 15%, transparent);
  border: 1px solid color-mix(in srgb, var(--accent) 36%, transparent);
  color: var(--accent);
  font-size: 16px;
}

.card-heading {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.card-domain {
  flex: 1 1 auto;
  min-width: 0;
  color: var(--deck-text-1);
  font-size: 13.5px;
  font-weight: 700;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.card-badge {
  flex: 0 1 auto;
  max-width: 46%;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.card-badge.is-ok {
  color: #10b981;
  background: rgb(16 185 129 / 14%);
}

.card-badge.is-warn {
  color: #f59e0b;
  background: rgb(245 158 11 / 16%);
}

.card-badge.is-crit {
  color: #f87171;
  background: rgb(239 68 68 / 16%);
}

.card-badge.is-calm {
  color: var(--deck-text-2);
  background: var(--deck-surface-elevated);
}

.card-primary-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  margin: 10px 0 7px;
}

.card-primary-metric {
  display: flex;
  align-items: baseline;
  gap: 6px;
  min-width: 0;
}

.metric-figure {
  color: var(--deck-text-1);
  font-size: 25px;
  font-weight: 800;
  line-height: 1;
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
}

.metric-unit {
  color: var(--deck-text-3);
  font-size: 11.5px;
  white-space: nowrap;
}

.card-side-tag {
  flex: none;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--deck-surface-elevated);
  border: 1px solid var(--deck-border);
  color: var(--deck-text-2);
  font-size: 10.5px;
  font-variant-numeric: tabular-nums;
}

/* --- Effect 6: SVG Flowing Uplink Current Animation --- */
.card-uplink-viz {
  margin: 4px 0 9px;
}

.uplink-track-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.uplink-tag {
  flex: none;
  color: var(--deck-text-3);
  font-size: 10px;
}

.uplink-svg {
  flex: 1;
  height: 14px;
}

.uplink-rail {
  stroke: var(--deck-border);
  stroke-width: 2;
}

.uplink-stream {
  stroke: #22d3ee;
  stroke-width: 2.2;
  stroke-linecap: round;
  stroke-dasharray: 22 46;
  filter: drop-shadow(0 0 4px #22d3ee);
  animation: uplinkFlow 2.1s linear infinite;
}

@keyframes uplinkFlow {
  from { stroke-dashoffset: 68; }
  to { stroke-dashoffset: 0; }
}

.uplink-node.is-site { fill: #22d3ee; }
.uplink-node.is-relay { fill: #d4af37; }
.uplink-node.is-core { fill: #10b981; }

.card-meter-track {
  height: 4px;
  margin: 8px 0 13px;
  border-radius: 999px;
  background: var(--deck-surface-elevated);
  overflow: hidden;
}

.card-meter-fill {
  display: block;
  height: 100%;
  border-radius: inherit;
  transition: width 0.7s cubic-bezier(0.22, 1, 0.36, 1);
}

.card-submetrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 6px;
  margin: 0;
  padding-top: 9px;
  border-top: 1px solid var(--deck-border);
}

.card-submetrics dt {
  color: var(--deck-text-3);
  font-size: 10.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.card-submetrics dd {
  margin: 2px 0 0;
  color: var(--deck-text-2);
  font-size: 11.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.card-submetrics dd.is-alert {
  color: #f59e0b;
}

@media (prefers-reduced-motion: reduce) {
  .uplink-stream {
    animation: none !important;
  }
}
</style>
