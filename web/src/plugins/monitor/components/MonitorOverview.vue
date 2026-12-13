<template>
  <div
    ref="cockpitRoot"
    class="monitor-cockpit"
    :class="{
      'is-wallboard': isWallboard,
      'is-reloading': loading && Boolean(overviewData),
    }"
    @mouseenter="carouselHoverPaused = true"
    @mouseleave="carouselHoverPaused = false"
  >
    <!-- 顶部全局操控栏 -->
    <header class="cockpit-topbar" :class="{ 'is-alert-flash': alertFlashActive }">
      <div class="topbar-identity">
        <div class="identity-beacon" :class="`is-${effectivePulse.posture || 'healthy'}`">
          <span class="beacon-dot" />
        </div>
        <div class="identity-text">
          <div class="identity-title-row">
            <h1 class="cockpit-title">{{ isWallboard ? '实时运行监控指挥大屏' : '监控大盘' }}</h1>
            <span class="scope-chip" :class="{ 'is-filtered': scopeSelection !== 'all:0' }">
              {{ appliedScopeLabel }}
            </span>
            <button
              v-if="scopeSelection !== 'all:0'"
              type="button"
              class="scope-reset-link"
              @click="resetScope"
            >
              回到全网
            </button>
            <span v-if="isWallboard && autoCarouselEnabled" class="carousel-status-pill">
              {{ isCarouselPaused ? '巡航已悬停暂停' : `多站点巡航中 (${carouselIndexLabel})` }}
            </span>
          </div>
          <p class="cockpit-subtitle">
            串联 Agent 实时遥测、Prometheus 时序、多站点网关、容器集群与跨域业务态势
          </p>
        </div>
      </div>

      <div class="topbar-controls">
        <div v-if="isWallboard" class="wallboard-clock" aria-label="当前时间">
          {{ liveClockText }}
        </div>

        <template v-if="isWallboard">
          <button
            type="button"
            class="cockpit-duty-toggle"
            :class="{ 'is-on': autoCarouselEnabled }"
            title="开启后每 45 秒在全网与各站点/重点分组之间自动轮播，鼠标移入或展开抽屉时自动暂停"
            @click="toggleAutoCarousel"
          >
            <span class="duty-dot" />
            <span>{{ autoCarouselEnabled ? '站点轮播开' : '站点轮播' }}</span>
          </button>

          <button
            type="button"
            class="cockpit-duty-toggle"
            :class="{ 'is-on': soundAlertEnabled }"
            title="开启后当轮询发现新增紧急告警时发出值班提示音并闪烁顶栏"
            @click="toggleSoundAlert"
          >
            <el-icon><Bell /></el-icon>
            <span>{{ soundAlertEnabled ? '告警音开' : '静音值守' }}</span>
          </button>
        </template>

        <el-select
          v-model="scopeSelection"
          class="cockpit-scope-select"
          :popper-class="isWallboard ? 'cockpit-dark-popper' : undefined"
          size="default"
          filterable
          placeholder="选择监控范围"
          @change="handleScopeChange"
        >
          <el-option-group label="全局视角">
            <el-option
              value="all:0"
              :label="`全网总览 (${scopes.totalHosts} 台监控主机)`"
            />
            <el-option
              v-if="scopes.directHostCount > 0 || scopes.siteGateways.length > 0"
              value="direct:0"
              :label="`仅中心直连区 (${scopes.directHostCount} 台)`"
            />
          </el-option-group>

          <el-option-group v-if="scopes.siteGateways.length > 0" label="按站点网关透视">
            <el-option
              v-for="gw in scopes.siteGateways"
              :key="`site:${gw.id}`"
              :value="`site:${gw.id}`"
              :label="`站点网关：${gw.name} (${gw.hostCount} 台)`"
            >
              <div class="scope-option-row">
                <span class="scope-opt-dot" :class="gw.online ? 'is-online' : 'is-offline'" />
                <span class="scope-opt-name">{{ gw.name }}</span>
                <span class="scope-opt-count">{{ gw.hostCount }} 台</span>
              </div>
            </el-option>
          </el-option-group>

          <el-option-group v-if="scopes.assetGroups.length > 0" label="按资产分组透视（含子分组）">
            <el-option
              v-for="grp in scopes.assetGroups"
              :key="`group:${grp.id}`"
              :value="`group:${grp.id}`"
              :label="`分组：${grp.pathName} (${grp.hostCount} 台)`"
            >
              <div class="scope-option-row" :style="{ paddingLeft: `${Math.min(grp.depth, 4) * 12}px` }">
                <span class="scope-opt-name">{{ grp.name }}</span>
                <span class="scope-opt-count">{{ grp.hostCount }} 台</span>
              </div>
            </el-option>
          </el-option-group>
        </el-select>

        <div class="segmented-switch" role="group" aria-label="趋势时间窗">
          <button
            v-for="opt in rangeOptions"
            :key="opt.value"
            type="button"
            class="seg-btn"
            :class="{ 'is-active': selectedRange === opt.value }"
            @click="handleRangeSwitch(opt.value)"
          >
            {{ opt.label }}
          </button>
        </div>

        <el-select
          v-model="refreshIntervalSec"
          class="cockpit-refresh-select"
          :popper-class="isWallboard ? 'cockpit-dark-popper' : undefined"
          size="default"
          aria-label="自动刷新间隔"
          @change="restartPolling"
        >
          <el-option :value="30" label="30s 刷新" />
          <el-option :value="60" label="60s 刷新" />
          <el-option :value="0" label="暂停轮询" />
        </el-select>

        <el-tooltip :content="lastSyncTooltip" placement="bottom">
          <el-button
            class="cockpit-action-btn"
            :loading="loading"
            @click="loadOverview(true)"
          >
            <el-icon><Refresh /></el-icon>
            <span>刷新</span>
          </el-button>
        </el-tooltip>

        <el-button
          type="primary"
          class="cockpit-wallboard-btn"
          :plain="!isWallboard"
          @click="toggleWallboard"
        >
          <el-icon><FullScreen /></el-icon>
          <span>{{ isWallboard ? '退出大屏' : '值班大屏' }}</span>
        </el-button>
      </div>

      <!-- 轮询倒计时进度细线 -->
      <div
        v-if="refreshIntervalSec > 0 || loading"
        class="topbar-progress-track"
        aria-hidden="true"
      >
        <div
          class="topbar-progress-bar"
          :class="{ 'is-loading': loading }"
          :style="{ width: loading ? '100%' : `${refreshProgressPct}%` }"
        />
      </div>
    </header>

    <!-- 时序引擎降级提示条（仅在 Prometheus 不可达时出现，不阻塞页面使用） -->
    <div v-if="prometheusStatus.degraded" class="cockpit-degraded-banner" role="status">
      <el-icon><WarningFilled /></el-icon>
      <span>{{ prometheusStatus.message || 'Prometheus 时序查询暂不可达，已自动回退为 Agent 最新上报快照' }}</span>
      <button type="button" class="banner-retry-btn" @click="loadOverview(true)">重新检测</button>
    </div>

    <!-- 第一层：5 格一体式全局运行脉冲台账 -->
    <section class="posture-ledger" aria-label="全局运行脉冲">
      <!-- 1. 综合健康评分 -->
      <el-popover
        placement="bottom-start"
        :width="320"
        trigger="hover"
        :popper-class="isWallboard ? 'cockpit-dark-popper' : undefined"
      >
        <template #reference>
          <div class="ledger-cell ledger-score-cell" tabindex="0">
            <svg class="score-ring" viewBox="0 0 64 64" aria-hidden="true">
              <circle class="ring-track" cx="32" cy="32" r="26" />
              <circle
                class="ring-fill"
                :class="`is-${effectivePulse.posture || 'healthy'}`"
                cx="32"
                cy="32"
                r="26"
                :stroke-dasharray="scoreCircumference"
                :stroke-dashoffset="scoreDashOffset"
              />
            </svg>
            <div class="score-body">
              <div class="cell-caption">综合运行健康度</div>
              <div class="score-readout">
                <span class="score-num">{{ effectivePulse.healthScore }}</span>
                <span class="score-tag" :class="`is-${effectivePulse.posture || 'healthy'}`">
                  {{ effectivePulse.postureText || '运行平稳' }}
                </span>
              </div>
              <div class="cell-subtext">悬停查看评分依据 · 同步于 {{ shortGeneratedAt }}</div>
            </div>
          </div>
        </template>
        <div class="deduction-popover">
          <div class="deduction-title">综合运行健康度评估明细</div>
          <ul class="deduction-list">
            <li v-for="(line, idx) in effectivePulse.deductions" :key="idx">{{ line }}</li>
          </ul>
        </div>
      </el-popover>

      <!-- 2. 当前未恢复告警 -->
      <div class="ledger-cell is-clickable" tabindex="0" @click="scrollToIncidents">
        <div class="cell-header">
          <span class="cell-caption">当前未恢复告警</span>
          <span v-if="effectivePulse.unackedAlerts > 0" class="cell-pill is-danger">
            {{ effectivePulse.unackedAlerts }} 待确认
          </span>
          <span v-else class="cell-pill is-calm">实时汇总</span>
        </div>
        <div
          class="cell-main-num"
          :class="{
            'is-danger-num': effectivePulse.criticalAlerts > 0,
            'is-warn-num': effectivePulse.criticalAlerts === 0 && effectivePulse.warningAlerts > 0,
          }"
        >
          {{ effectivePulse.activeAlertTotal }}
          <small class="num-unit">条</small>
        </div>
        <div class="cell-breakdown">
          <span class="bd-item is-crit">紧急 {{ effectivePulse.criticalAlerts }}</span>
          <span class="bd-sep">/</span>
          <span class="bd-item is-warn">警告 {{ effectivePulse.warningAlerts }}</span>
        </div>
      </div>

      <!-- 3. Agent 监控主机态势（支持按健康状态穿透筛选） -->
      <div class="ledger-cell is-clickable" tabindex="0" @click="navigateTo('/monitor/hosts')">
        <div class="cell-header">
          <span class="cell-caption">Agent 监控主机</span>
          <span class="cell-pill" :class="pulse.offlineHosts > 0 ? 'is-warn' : 'is-ok'">
            在线率 {{ formatNum(pulse.agentOnlineRate, 1) }}%
          </span>
        </div>
        <div class="cell-main-num">
          {{ pulse.monitoredHosts - pulse.offlineHosts }}
          <small class="num-unit">/ {{ pulse.monitoredHosts }} 在线</small>
        </div>
        <div class="cell-breakdown">
          <button
            type="button"
            class="bd-link is-ok"
            title="点击筛选健康主机"
            @click.stop="navigateTo('/monitor/hosts', { health: 'healthy' })"
          >
            健康 {{ pulse.healthyHosts }}
          </button>
          <button
            type="button"
            class="bd-link is-warn"
            title="点击筛选高负载主机"
            @click.stop="navigateTo('/monitor/hosts', { health: pulse.criticalHosts > 0 ? 'critical' : 'warning' })"
          >
            高负载 {{ pulse.warningHosts + pulse.criticalHosts }}
          </button>
          <button
            type="button"
            class="bd-link"
            :class="{ 'is-crit': pulse.offlineHosts > 0 }"
            title="点击在热点榜查看离线主机清单"
            @click.stop="focusOfflineHostsView"
          >
            离线 {{ pulse.offlineHosts }}
          </button>
        </div>
      </div>

      <!-- 4. 站点网关通道 -->
      <div class="ledger-cell is-clickable" tabindex="0" @click="scrollToSites">
        <div class="cell-header">
          <span class="cell-caption">专网站点网关</span>
          <span
            v-if="pulse.enabledSiteGateways > 0"
            class="cell-pill"
            :class="pulse.offlineSiteGateways > 0 ? 'is-danger' : 'is-ok'"
          >
            {{ pulse.offlineSiteGateways > 0 ? `${pulse.offlineSiteGateways} 离线` : '全部连通' }}
          </span>
          <span v-else class="cell-pill is-calm">直连模式</span>
        </div>
        <div class="cell-main-num">
          <template v-if="pulse.enabledSiteGateways > 0">
            {{ pulse.onlineSiteGateways }}
            <small class="num-unit">/ {{ pulse.enabledSiteGateways }} 在线</small>
          </template>
          <template v-else>
            {{ scopes.directHostCount }}
            <small class="num-unit">台中心直连</small>
          </template>
        </div>
        <div class="cell-breakdown">
          <span>Linux {{ pulse.linuxHosts }}</span>
          <span class="bd-sep">/</span>
          <span>Windows {{ pulse.windowsHosts }}</span>
          <template v-if="pulse.totalAssetHosts > pulse.monitoredHosts">
            <span class="bd-sep">/</span>
            <span>资产 {{ pulse.totalAssetHosts }}</span>
          </template>
        </div>
      </div>

      <!-- 5. 业务拨测与证书 -->
      <div
        class="ledger-cell"
        :class="{ 'is-clickable': capabilities.availability }"
        tabindex="0"
        @click="capabilities.availability && navigateTo('/monitor/domain')"
      >
        <div class="cell-header">
          <span class="cell-caption">服务拨测与证书</span>
          <span
            v-if="pulse.expiringCertCount > 0"
            class="cell-pill is-warn"
          >
            证书预警 {{ pulse.expiringCertCount }}
          </span>
          <span v-else-if="capabilities.availability" class="cell-pill is-calm">
            探针 {{ pulse.availabilityEnabled }}
          </span>
        </div>
        <div class="cell-main-num">
          <template v-if="capabilities.availability && pulse.availabilityRate !== null && pulse.availabilityRate !== undefined">
            {{ formatNum(pulse.availabilityRate, 1) }}<small class="num-unit">% 可用</small>
          </template>
          <template v-else-if="capabilities.availability">
            {{ pulse.availabilityEnabled }}<small class="num-unit">个启用探针</small>
          </template>
          <template v-else>
            --
          </template>
        </div>
        <div class="cell-breakdown">
          <template v-if="capabilities.availability">
            <span class="bd-item is-ok">正常 {{ pulse.availabilityUp }}</span>
            <span class="bd-item" :class="{ 'is-crit': pulse.availabilityDown > 0 }">异常 {{ pulse.availabilityDown }}</span>
            <span v-if="pulse.availabilityAvgMs !== null && pulse.availabilityAvgMs !== undefined">
              均值 {{ formatNum(pulse.availabilityAvgMs, 0) }}ms
            </span>
          </template>
          <span v-else>当前账号未启用拨测视图</span>
        </div>
      </div>
    </section>

    <!-- 第二层：主作战双栏（左 7：活跃故障作战台 + 多维负载与离线热点榜；右 5：站点网关矩阵 + 集群自适应趋势） -->
    <div class="cockpit-main-grid">
      <div class="cockpit-primary-col">
        <!-- 面板 A：实时活跃故障作战台 -->
        <section ref="incidentsSectionRef" class="cockpit-panel">
          <div class="panel-head">
            <div class="panel-title-wrap">
              <h2 class="panel-title">活跃故障作战台</h2>
              <span
                class="panel-count-badge"
                :class="{
                  'has-crit': effectiveIncidentCounts.critical > 0,
                  'has-warn': effectiveIncidentCounts.critical === 0 && effectiveIncidentCounts.total > 0,
                }"
              >
                {{ effectiveIncidentCounts.total }}
              </span>
              <div class="segmented-switch is-compact" role="tablist" aria-label="故障视图切换">
                <button
                  type="button"
                  class="seg-btn"
                  :class="{ 'is-active': incidentViewMode === 'list' }"
                  @click="incidentViewMode = 'list'"
                >
                  告警明细
                </button>
                <button
                  type="button"
                  class="seg-btn"
                  :class="{ 'is-active': incidentViewMode === 'clusters' }"
                  @click="incidentViewMode = 'clusters'"
                >
                  拓扑聚合{{ (topologyClusters.length + recoveryCompleteness.length) > 0 ? ` (${topologyClusters.length + recoveryCompleteness.length})` : '' }}
                </button>
              </div>
            </div>

            <div v-if="incidentViewMode === 'list'" class="incident-toolbar-right">
              <div class="incident-filter-pills" role="tablist" aria-label="告警来源过滤">
                <button
                  v-for="tab in incidentSourceTabs"
                  :key="tab.key"
                  type="button"
                  class="filter-pill"
                  :class="{ 'is-active': activeIncidentSource === tab.key }"
                  @click="activeIncidentSource = tab.key"
                >
                  <span>{{ tab.label }}</span>
                  <em v-if="tab.count > 0">{{ tab.count }}</em>
                </button>
              </div>

              <div v-if="mergedIncidents.length > 0" class="incident-batch-controls">
                <button
                  type="button"
                  class="filter-pill"
                  :class="{ 'is-active': onlyUnackedIncidents }"
                  @click="onlyUnackedIncidents = !onlyUnackedIncidents"
                >
                  仅未确认
                </button>
                <button
                  v-if="ackableFilteredIncidents.length > 1"
                  type="button"
                  class="batch-ack-btn"
                  :disabled="batchAcking"
                  @click="handleBatchAckIncidents"
                >
                  {{ batchAcking ? '确认中…' : `批量确认 (${ackableFilteredIncidents.length})` }}
                </button>
              </div>
            </div>

            <div v-else class="incident-filter-pills">
              <el-button size="small" text type="primary" @click="router.push('/monitor/aiops')">
                进入智能研判台 →
              </el-button>
            </div>
          </div>

          <div v-if="incidentViewMode === 'clusters'" class="cluster-board-host">
            <IncidentClusterBoard
              :clusters="topologyClusters"
              :recovery-list="recoveryCompleteness"
              compact
            />
          </div>

          <div v-else-if="filteredIncidents.length > 0" class="incident-list">
            <article
              v-for="item in filteredIncidents"
              :key="item.key"
              class="incident-row"
              :class="[`is-${item.severity}`, { 'is-acked': item.acknowledged }]"
            >
              <div class="incident-severity-bar" />
              <div class="incident-main">
                <div class="incident-top">
                  <span class="sev-badge" :class="`is-${item.severity}`">{{ item.severityText }}</span>
                  <span class="src-badge">{{ item.sourceLabel }}</span>
                  <span class="incident-title" :title="item.title">{{ item.title }}</span>
                  <span v-if="item.acknowledged" class="ack-badge">
                    已确认{{ item.acknowledgedBy ? ` · ${item.acknowledgedBy}` : '' }}
                  </span>
                </div>
                <div class="incident-meta">
                  <span v-if="item.target" class="meta-mono">{{ item.target }}</span>
                  <span v-if="item.currentText && item.currentText !== '-'" class="meta-reading">
                    当前 <strong>{{ item.currentText }}</strong>
                    <template v-if="item.thresholdText && item.thresholdText !== '-'">
                      / 阈值 {{ item.thresholdText }}
                    </template>
                  </span>
                  <span class="meta-summary" :title="item.summary">{{ item.summary }}</span>
                </div>
              </div>

              <div class="incident-side">
                <div class="incident-duration" :title="`触发于 ${item.startedAt}`">
                  {{ item.durationSeconds > 0 ? `持续 ${item.durationText}` : item.durationText }}
                </div>
                <div class="incident-actions">
                  <button
                    v-if="item.source === 'host_alert' && item.canAck && !item.acknowledged && item.incidentId"
                    type="button"
                    class="inc-act-btn is-warn"
                    :disabled="ackingIncidentId === item.incidentId"
                    @click="handleAckIncident(item)"
                  >
                    {{ ackingIncidentId === item.incidentId ? '...' : '确认' }}
                  </button>
                  <button
                    v-if="canDiagnoseIncident(item)"
                    type="button"
                    class="inc-act-btn is-ai"
                    @click="openIncidentDiagnosis(item)"
                  >
                    AI 研判
                  </button>
                  <button
                    v-if="item.hostId && capabilities.hosts && item.source !== 'site_gateway'"
                    type="button"
                    class="inc-act-btn"
                    @click="openHostDetailDrawer(item.hostId)"
                  >
                    曲线
                  </button>
                  <button
                    type="button"
                    class="inc-act-btn is-primary"
                    @click="handleIncidentLocate(item)"
                  >
                    排障
                  </button>
                </div>
              </div>
            </article>
          </div>

          <div v-else class="nominal-empty-state">
            <div class="nominal-icon">
              <el-icon><CircleCheckFilled /></el-icon>
            </div>
            <div class="nominal-copy">
              <div class="nominal-headline">
                {{ onlyUnackedIncidents && mergedIncidents.length > 0 ? '当前筛选范围内所有告警均已确认' : '当前筛选范围内无活跃未恢复告警' }}
              </div>
              <div class="nominal-desc">
                主机阈值、站点网关、容器集群、数据库与各已启用监控子域均处于正常区间
              </div>
            </div>
          </div>
        </section>

        <!-- 面板 B：Prometheus + Agent 多维负载与离线热点榜 -->
        <section ref="hotspotsSectionRef" class="cockpit-panel">
          <div class="panel-head">
            <div class="panel-title-wrap">
              <h2 class="panel-title">主机实时负载与离线热点榜</h2>
              <span class="panel-hint">
                <template v-if="activeHotspotTab === 'offline'">
                  离线 {{ offlineHotspotRows.length }} 台 · 按最近失联优先排序
                </template>
                <template v-else>
                  Top {{ currentHotspotRows.length }} · 点击主机就地展开历史曲线
                </template>
              </span>
            </div>
            <div class="segmented-switch is-compact hotspot-tabs-switch" role="tablist" aria-label="负载维度切换">
              <button
                v-for="tab in hotspotTabs"
                :key="tab.key"
                type="button"
                class="seg-btn"
                :class="{
                  'is-active': activeHotspotTab === tab.key,
                  'has-offline-alert': tab.key === 'offline' && offlineHotspotRows.length > 0,
                }"
                @click="activeHotspotTab = tab.key"
              >
                <span>{{ tab.label }}</span>
                <em v-if="tab.key === 'offline' && offlineHotspotRows.length > 0" class="tab-alert-count">
                  {{ offlineHotspotRows.length }}
                </em>
              </button>
            </div>
          </div>

          <!-- 离线主机专属排查视图 -->
          <template v-if="activeHotspotTab === 'offline'">
            <div v-if="offlineHotspotRows.length > 0" class="hotspot-table">
              <div
                v-for="(row, idx) in offlineHotspotRows"
                :key="`offline:${row.hostId}`"
                class="hotspot-row is-offline-row"
                @click="openHostDetailDrawer(row.hostId)"
              >
                <div class="hotspot-rank is-offline-rank">{{ idx + 1 }}</div>

                <div class="hotspot-host">
                  <div class="host-name-line">
                    <span class="host-name" :title="row.name">{{ row.name }}</span>
                    <span class="os-pill">{{ row.osType === 'windows' ? 'Win' : 'Linux' }}</span>
                    <span
                      v-if="row.roleTag"
                      class="role-pill"
                      :title="row.parentHostName ? `所属宿主机：${row.parentHostName}` : row.roleTag"
                    >
                      {{ row.roleTag }}
                    </span>
                    <span class="zone-pill">{{ row.zoneLabel }}</span>
                  </div>
                  <div class="host-sub-line">
                    <span class="meta-mono">{{ row.ip }}</span>
                    <span v-if="row.parentHostName" class="host-parent-hint">宿主机 {{ row.parentHostName }}</span>
                    <span v-else-if="row.groupName" class="host-group-text">{{ row.groupName }}</span>
                  </div>
                </div>

                <div class="offline-status-col">
                  <span class="offline-age-badge">{{ row.offlineText }}</span>
                  <span v-if="row.lastError" class="offline-err-text" :title="row.lastError">
                    {{ row.lastError }}
                  </span>
                  <span v-else class="offline-err-text">Agent 心跳或采集上报中断</span>
                </div>

                <div class="hotspot-ops" @click.stop>
                  <button
                    type="button"
                    class="inc-act-btn is-ai"
                    @click="openOfflineHostDiagnosis(row.hostId)"
                  >
                    AI 研判
                  </button>
                  <el-tooltip content="查看失联前监控曲线" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      @click="openHostDetailDrawer(row.hostId)"
                    >
                      <el-icon><DataLine /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip v-if="row.canOpenTerminal" content="尝试打开 WebSSH 终端" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      @click="openHostTerminal(row)"
                    >
                      SSH
                    </el-button>
                  </el-tooltip>
                  <el-tooltip content="在主机监控中过滤定位" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      @click="navigateTo('/monitor/hosts', { health: 'offline', keyword: row.ip || row.name })"
                    >
                      定位
                    </el-button>
                  </el-tooltip>
                </div>
              </div>
            </div>
            <div v-else class="nominal-empty-state">
              <div class="nominal-icon">
                <el-icon><CircleCheckFilled /></el-icon>
              </div>
              <div class="nominal-copy">
                <div class="nominal-headline">当前范围内所有监控主机全部在线</div>
                <div class="nominal-desc">无 Agent 心跳超时或离线失联节点</div>
              </div>
            </div>
          </template>

          <!-- 常规性能负载 Top-N 视图 -->
          <template v-else>
            <div v-if="currentHotspotRows.length > 0" class="hotspot-table">
              <div
                v-for="(row, idx) in currentHotspotRows"
                :key="`${activeHotspotTab}:${row.hostId}`"
                class="hotspot-row"
                @click="openHostDetailDrawer(row.hostId)"
              >
                <div class="hotspot-rank" :class="{ 'is-top': idx < 3 }">{{ idx + 1 }}</div>

                <div class="hotspot-host">
                  <div class="host-name-line">
                    <span class="host-name" :title="row.name">{{ row.name }}</span>
                    <span class="os-pill">{{ row.osType === 'windows' ? 'Win' : 'Linux' }}</span>
                    <span
                      v-if="row.roleTag"
                      class="role-pill"
                      :title="row.parentHostName ? `所属宿主机：${row.parentHostName}` : row.roleTag"
                    >
                      {{ row.roleTag }}
                    </span>
                    <span class="zone-pill">{{ row.zoneLabel }}</span>
                    <span v-if="row.activeAlerts > 0" class="host-alert-pill">
                      {{ row.activeAlerts }} 告警
                    </span>
                  </div>
                  <div class="host-sub-line">
                    <span class="meta-mono">{{ row.ip }}</span>
                    <span v-if="row.parentHostName" class="host-parent-hint">宿主机 {{ row.parentHostName }}</span>
                    <span v-else-if="row.groupName" class="host-group-text">{{ row.groupName }}</span>
                  </div>
                </div>

                <!-- 磁盘容量维度展示最满挂载点与只读预警；其余时序维度展示防抖归一化火花线 -->
                <div v-if="activeHotspotTab === 'disk'" class="hotspot-mount-cell">
                  <template v-if="row.topMountPoint">
                    <div class="mount-top-line">
                      <span class="mount-path meta-mono" :title="row.topMountPoint">{{ row.topMountPoint }}</span>
                      <span v-if="row.readOnlyMount" class="mount-ro-badge">只读</span>
                    </div>
                    <span class="mount-sub-usage">
                      最满分区 {{ formatNum(row.topMountUsage, 1) }}%
                    </span>
                  </template>
                  <span v-else class="mount-fallback-label">全盘综合容量</span>
                </div>

                <div v-else class="hotspot-spark" aria-hidden="true">
                  <svg viewBox="0 0 108 28" preserveAspectRatio="none">
                    <path
                      v-if="row.sparkline && row.sparkline.length > 1"
                      class="spark-area"
                      :class="`is-${row.severity}`"
                      :d="buildSparkAreaPath(row.sparkline, 108, 28)"
                    />
                    <polyline
                      v-if="row.sparkline && row.sparkline.length > 1"
                      class="spark-line"
                      :class="`is-${row.severity}`"
                      :points="buildSparkPoints(row.sparkline, 108, 28)"
                    />
                  </svg>
                </div>

                <div class="hotspot-meter">
                  <div class="meter-label-row">
                    <span class="meter-val" :class="`is-${row.severity}`">{{ row.displayValue }}</span>
                    <span v-if="row.secondaryValue" class="meter-sec">
                      {{ row.secondaryLabel }} {{ row.secondaryValue }}
                    </span>
                  </div>
                  <div class="meter-bar-track">
                    <div
                      class="meter-bar-fill"
                      :class="`is-${row.severity}`"
                      :style="{ width: `${Math.max(3, Math.min(100, row.percent || 0))}%` }"
                    />
                  </div>
                </div>

                <div class="hotspot-ops" @click.stop>
                  <el-tooltip content="查看监控历史曲线" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      @click="openHostDetailDrawer(row.hostId)"
                    >
                      <el-icon><DataLine /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip v-if="row.canOpenTerminal" content="打开 WebSSH 终端" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      @click="openHostTerminal(row)"
                    >
                      SSH
                    </el-button>
                  </el-tooltip>
                  <el-tooltip v-if="row.canOpenDesktop" content="打开 Windows 远程桌面" placement="top">
                    <el-button
                      size="small"
                      text
                      class="op-icon-btn"
                      :loading="launchingDesktopHostId === row.hostId"
                      @click="openHostDesktop(row)"
                    >
                      桌面
                    </el-button>
                  </el-tooltip>
                </div>
              </div>
            </div>

            <div v-else class="panel-empty-hint">
              <template v-if="(activeHotspotTab === 'diskIo' || activeHotspotTab === 'network') && !prometheusStatus.available">
                该维度依赖 Prometheus 时序速率计算，待时序指标就绪后自动呈现
              </template>
              <template v-else>
                当前所选范围内暂无已上报指标的在线 Agent 主机
              </template>
            </div>
          </template>
        </section>
      </div>

      <div class="cockpit-context-col">
        <!-- 面板 C：多站点网关与采集区域健康矩阵 -->
        <section ref="sitesSectionRef" class="cockpit-panel">
          <div class="panel-head">
            <div class="panel-title-wrap">
              <h2 class="panel-title">站点网关与采集拓扑</h2>
              <span class="panel-hint">{{ siteMatrix.length }} 个采集区域</span>
            </div>
            <el-button
              v-if="capabilities.hostInspection"
              size="small"
              text
              type="primary"
              @click="navigateTo('/asset/host-inspections')"
            >
              巡检中心
            </el-button>
          </div>

          <div v-if="siteMatrix.length > 0" class="site-matrix-grid">
            <article
              v-for="site in siteMatrix"
              :key="`${site.kind}:${site.id}`"
              class="site-card"
              :class="{
                'is-offline': site.kind === 'gateway' && site.enabled && !site.online,
                'is-focused': isSiteCardFocused(site),
              }"
            >
              <div class="site-card-top">
                <div class="site-name-group">
                  <span
                    class="site-lamp"
                    :class="site.online ? 'is-online' : (site.enabled ? 'is-offline' : 'is-muted')"
                  />
                  <span class="site-name" :title="site.name">{{ site.name }}</span>
                  <span v-if="site.version" class="site-ver">v{{ site.version }}</span>
                </div>
                <div class="site-badges">
                  <span v-if="site.firingAlerts > 0" class="site-alert-tag">
                    {{ site.firingAlerts }} 告警
                  </span>
                  <span
                    class="site-pipeline-tag"
                    :class="`is-${site.metricsStatus}`"
                  >
                    {{ formatSiteMetricsStatus(site) }}
                  </span>
                </div>
              </div>

              <div class="site-meta-row">
                <span>{{ site.statusText }} · {{ site.heartbeatText }}</span>
                <button
                  v-if="site.selfHostId && capabilities.hosts"
                  type="button"
                  class="self-host-btn"
                  @click="openHostDetailDrawer(site.selfHostId)"
                >
                  网关本机 {{ site.selfHostIp || site.selfHostName }}
                  <template v-if="site.selfCpuUsage !== undefined">
                    (CPU {{ formatNum(site.selfCpuUsage, 0) }}%)
                  </template>
                </button>
              </div>

              <div class="site-agent-bar">
                <div class="agent-bar-labels">
                  <span>Agent 在线 {{ site.onlineHosts }} / {{ site.totalHosts }}</span>
                  <span v-if="site.offlineHosts > 0" class="offline-text">
                    离线 {{ site.offlineHosts }}
                  </span>
                  <span v-else-if="site.totalHosts > 0" class="healthy-text">全员在线</span>
                </div>
                <div class="meter-bar-track">
                  <div
                    class="meter-bar-fill is-online-bar"
                    :style="{ width: `${site.totalHosts > 0 ? Math.round((site.onlineHosts / site.totalHosts) * 100) : 0}%` }"
                  />
                </div>
              </div>

              <div class="site-card-footer">
                <button
                  type="button"
                  class="site-link-btn"
                  @click="toggleFocusSiteCard(site)"
                >
                  {{ isSiteCardFocused(site) ? '取消聚焦' : '聚焦此区域' }}
                </button>
                <button
                  v-if="site.kind === 'gateway'"
                  type="button"
                  class="site-link-btn is-ai-link"
                  @click="openSiteDiagnosis(site.id)"
                >
                  AI 核查
                </button>
                <button
                  v-if="site.kind === 'gateway' && capabilities.hostInspection"
                  type="button"
                  class="site-link-btn"
                  @click="navigateTo('/asset/host-inspections', { keyword: site.name })"
                >
                  站点巡检
                </button>
                <button
                  v-if="site.kind === 'gateway' && capabilities.hostManage"
                  type="button"
                  class="site-link-btn"
                  @click="navigateTo('/asset/hosts', { navTab: 'sites' })"
                >
                  网关详情
                </button>
              </div>
            </article>
          </div>
          <div v-else class="panel-empty-hint">暂无可见的站点网关或监控区域</div>
        </section>

        <!-- 面板 D：范围内集群整体 CPU & 内存水位趋势（ECharts 自适应量程） -->
        <section class="cockpit-panel">
          <div class="panel-head">
            <div class="panel-title-wrap">
              <h2 class="panel-title">集群整体资源趋势</h2>
              <span class="panel-hint">均值与单机峰值包络 ({{ selectedRangeLabel }})</span>
            </div>
            <div v-if="clusterTrend.points.length > 0" class="segmented-switch is-compact" role="group" aria-label="纵轴量程模式">
              <button
                type="button"
                class="seg-btn"
                :class="{ 'is-active': adaptiveTrendScale }"
                @click="setTrendScaleMode(true)"
              >
                自适应
              </button>
              <button
                type="button"
                class="seg-btn"
                :class="{ 'is-active': !adaptiveTrendScale }"
                @click="setTrendScaleMode(false)"
              >
                100%
              </button>
            </div>
          </div>

          <div v-if="clusterTrend.points.length > 0" ref="trendChartEl" class="cluster-trend-chart" />
          <div v-else class="panel-empty-hint trend-empty">
            {{ prometheusStatus.available ? '所选时间窗内暂无足够的时序采样点' : '当前处于快照模式，恢复 Prometheus 连接后自动绘制集群历史趋势' }}
          </div>
        </section>
      </div>
    </div>

    <!-- 第三层：跨域基础设施健康拼图（5 宫格全项目监控大闭环，每一行均可上下文穿透） -->
    <section class="domain-vitals-grid" aria-label="跨域基础设施健康拼图">
      <!-- 1. 可用性拨测与 SSL 证书预警 -->
      <article class="cockpit-panel domain-card">
        <div class="panel-head">
          <h3 class="panel-title">可用性拨测与 SSL 证书</h3>
          <button
            v-if="domains.availability.authorized"
            type="button"
            class="domain-jump-btn"
            @click="navigateTo('/monitor/domain')"
          >
            进入模块
          </button>
        </div>

        <template v-if="!domains.availability.authorized">
          <div class="domain-muted-box">当前账号未授权可用性监控视图</div>
        </template>
        <template v-else-if="!domains.availability.configured">
          <div class="domain-muted-box">尚未创建 HTTP / TCP / 证书拨测任务</div>
        </template>
        <template v-else>
          <div class="domain-stat-strip">
            <div class="d-stat">
              <span class="d-label">正常探针</span>
              <strong class="d-val is-ok">{{ domains.availability.up }}</strong>
            </div>
            <div class="d-stat">
              <span class="d-label">异常中断</span>
              <strong class="d-val" :class="{ 'is-crit': domains.availability.down > 0 }">
                {{ domains.availability.down }}
              </strong>
            </div>
            <div class="d-stat">
              <span class="d-label">证书预警</span>
              <strong
                class="d-val"
                :class="{ 'is-warn': (domains.availability.expiringCertTotal ?? domains.availability.expiringCerts.length) > 0 }"
              >
                {{ domains.availability.expiringCertTotal ?? domains.availability.expiringCerts.length }}
              </strong>
            </div>
          </div>

          <div class="domain-mini-list">
            <div
              v-for="probe in domains.availability.abnormalProbes.slice(0, 2)"
              :key="`abn:${probe.id}`"
              class="mini-row is-clickable-row is-crit-row"
              @click="navigateTo('/monitor/domain', { monitorId: String(probe.id) })"
            >
              <span class="mini-tag is-crit">中断</span>
              <span class="mini-name" :title="probe.target">{{ probe.name }}</span>
              <span class="mini-right">{{ probe.type }}</span>
            </div>

            <div
              v-for="cert in domains.availability.expiringCerts.slice(0, 3)"
              :key="`cert:${cert.monitorId}`"
              class="mini-row is-clickable-row"
              @click="navigateTo('/monitor/domain', { monitorId: String(cert.monitorId) })"
            >
              <span class="mini-tag" :class="cert.daysLeft <= 7 ? 'is-crit' : 'is-warn'">
                {{ cert.daysLeft < 0 ? '已过期' : `剩 ${cert.daysLeft} 天` }}
              </span>
              <span class="mini-name" :title="cert.target">{{ cert.name }}</span>
              <span class="mini-right meta-mono">{{ cert.expiresAt }}</span>
            </div>

            <template v-if="domains.availability.abnormalProbes.length === 0 && domains.availability.expiringCerts.length === 0">
              <div
                v-for="slow in domains.availability.slowestProbes"
                :key="`slow:${slow.id}`"
                class="mini-row is-clickable-row"
                @click="navigateTo('/monitor/domain', { monitorId: String(slow.id) })"
              >
                <span class="mini-tag is-ok">{{ slow.type }}</span>
                <span class="mini-name" :title="slow.target">{{ slow.name }}</span>
                <span class="mini-right meta-mono">{{ formatNum(slow.responseTime, 0) }} ms</span>
              </div>
            </template>
          </div>
        </template>
      </article>

      <!-- 2. 网络设备与关键接口 -->
      <article class="cockpit-panel domain-card">
        <div class="panel-head">
          <h3 class="panel-title">网络设备与关键链路</h3>
          <button
            v-if="domains.networkDevices.authorized"
            type="button"
            class="domain-jump-btn"
            @click="navigateTo('/monitor/network-devices')"
          >
            进入模块
          </button>
        </div>

        <template v-if="!domains.networkDevices.authorized">
          <div class="domain-muted-box">当前账号未授权网络设备监控视图</div>
        </template>
        <template v-else-if="scopeSelection !== 'all:0'">
          <div class="domain-muted-box">
            网络设备按全局拓扑纳管，切回「全网总览」可查看交换机与防火墙链路负载
          </div>
        </template>
        <template v-else-if="!domains.networkDevices.configured">
          <div class="domain-muted-box">尚未配置启用 SNMP 监控的交换机或防火墙</div>
        </template>
        <template v-else>
          <div class="domain-stat-strip">
            <div class="d-stat">
              <span class="d-label">采集正常</span>
              <strong class="d-val is-ok">{{ domains.networkDevices.healthyDevices }}</strong>
            </div>
            <div class="d-stat">
              <span class="d-label">采集异常</span>
              <strong class="d-val" :class="{ 'is-crit': domains.networkDevices.abnormalDevices > 0 }">
                {{ domains.networkDevices.abnormalDevices }}
              </strong>
            </div>
            <div class="d-stat">
              <span class="d-label">活跃告警</span>
              <strong class="d-val" :class="{ 'is-warn': domains.networkDevices.activeAlerts > 0 }">
                {{ domains.networkDevices.activeAlerts }}
              </strong>
            </div>
          </div>

          <div v-if="domains.networkDevices.topInterfaces.length > 0" class="domain-mini-list">
            <div
              v-for="port in domains.networkDevices.topInterfaces"
              :key="`${port.deviceId}:${port.interfaceIndex}`"
              class="mini-row is-clickable-row"
              @click="navigateTo('/monitor/network-devices', { deviceId: String(port.deviceId), interface: String(port.interfaceIndex) })"
            >
              <span class="mini-tag" :class="port.status === 'down' ? 'is-crit' : 'is-ok'">
                {{ port.status === 'down' ? 'DOWN' : 'UP' }}
              </span>
              <span class="mini-name" :title="`${port.deviceName} / ${port.interfaceName} (${port.trafficText})`">
                {{ port.deviceName }} · {{ port.interfaceName }}
              </span>
              <span class="mini-right meta-mono">
                {{ port.utilizationPercent !== undefined ? `${formatNum(port.utilizationPercent, 1)}%` : port.trafficText }}
              </span>
            </div>
          </div>
          <div v-else class="domain-muted-box">SNMP 运行正常，可在网络设备监控中标记关键上联口</div>
        </template>
      </article>

      <!-- 3. 容器集群与 K8s 告警（联动应用与故障证据） -->
      <article class="cockpit-panel domain-card">
        <div class="panel-head">
          <h3 class="panel-title">容器集群与 K8s</h3>
          <div v-if="k8sDomain.authorized" class="dual-jump-btns">
            <button
              type="button"
              class="domain-jump-btn"
              @click="navigateTo('/kubernetes/clusters')"
            >
              集群
            </button>
            <button
              type="button"
              class="domain-jump-btn"
              @click="navigateTo('/kubernetes/applications')"
            >
              应用证据
            </button>
          </div>
        </div>

        <template v-if="!k8sDomain.authorized">
          <div class="domain-muted-box">当前账号未授权容器集群管理视图</div>
        </template>
        <template v-else-if="scopeSelection !== 'all:0'">
          <div class="domain-muted-box">
            容器集群按全局多集群纳管，切回「全网总览」可查看 K8s 集群与工作负载告警
          </div>
        </template>
        <template v-else-if="!k8sDomain.configured">
          <div class="domain-muted-box">尚未接入 Kubernetes 容器集群</div>
        </template>
        <template v-else>
          <div class="domain-stat-strip">
            <div class="d-stat">
              <span class="d-label">健康集群</span>
              <strong class="d-val is-ok">
                {{ k8sDomain.healthyClusters }}/{{ k8sDomain.totalClusters }}
              </strong>
            </div>
            <div class="d-stat">
              <span class="d-label">节点 / Pod</span>
              <strong class="d-val">{{ k8sDomain.totalNodes }}/{{ k8sDomain.totalPods }}</strong>
            </div>
            <div class="d-stat">
              <span class="d-label">容器告警</span>
              <strong class="d-val" :class="{ 'is-crit': k8sDomain.firingAlerts > 0 || k8sDomain.abnormalClusters > 0 }">
                {{ k8sDomain.firingAlerts + k8sDomain.abnormalClusters }}
              </strong>
            </div>
          </div>

          <div class="domain-mini-list">
            <div
              v-for="cl in k8sDomain.clusters"
              :key="`k8s:${cl.id}`"
              class="mini-row is-clickable-row"
              @click="navigateTo(cl.alertCount > 0 ? '/kubernetes/applications' : '/kubernetes/clusters', { clusterId: String(cl.id) })"
            >
              <span
                class="mini-tag"
                :class="cl.status === 'abnormal' || cl.alertCount > 0 ? 'is-crit' : (cl.status === 'healthy' ? 'is-ok' : 'is-calm')"
              >
                {{ cl.alertCount > 0 ? `${cl.alertCount} 告警` : cl.statusText }}
              </span>
              <span class="mini-name" :title="`${cl.name} (${cl.version || 'K8s'})`">{{ cl.name }}</span>
              <span class="mini-right meta-mono">{{ cl.nodeCount }}N / {{ cl.podCount }}P</span>
            </div>
          </div>
        </template>
      </article>

      <!-- 4. 中间件与数据库监控 -->
      <article class="cockpit-panel domain-card">
        <div class="panel-head">
          <h3 class="panel-title">中间件与数据库</h3>
          <button
            v-if="domains.databases.authorized"
            type="button"
            class="domain-jump-btn"
            @click="navigateTo('/monitor/databases')"
          >
            进入模块
          </button>
        </div>

        <template v-if="!domains.databases.authorized">
          <div class="domain-muted-box">当前账号未授权中间件与数据库监控视图</div>
        </template>
        <template v-else-if="dbSummary.total === 0">
          <div class="domain-muted-box">暂无已接入性能监控的数据库或中间件实例</div>
        </template>
        <template v-else>
          <div class="domain-stat-strip">
            <div class="d-stat">
              <span class="d-label">采集正常</span>
              <strong class="d-val is-ok">{{ dbSummary.healthy }}</strong>
            </div>
            <div class="d-stat">
              <span class="d-label">采集异常</span>
              <strong class="d-val" :class="{ 'is-crit': dbSummary.abnormal > 0 }">
                {{ dbSummary.abnormal }}
              </strong>
            </div>
            <div class="d-stat">
              <span class="d-label">纳管总数</span>
              <strong class="d-val">{{ dbSummary.total }}</strong>
            </div>
          </div>

          <div class="domain-mini-list">
            <div
              v-for="inst in dbSummary.featured"
              :key="inst.id"
              class="mini-row is-clickable-row"
              @click="navigateTo('/monitor/databases', { tab: inst.isAbnormal ? 'diagnosis' : 'overview', instanceId: String(inst.id) })"
            >
              <span class="mini-tag" :class="inst.status === 'ok' && !inst.isAbnormal ? 'is-ok' : (inst.isAbnormal ? 'is-crit' : 'is-calm')">
                {{ inst.engineName || inst.engine }}
              </span>
              <span class="mini-name" :title="inst.endpoint">{{ inst.name }}</span>
              <span class="mini-right">{{ inst.statusLabel }}</span>
            </div>
          </div>
        </template>
      </article>

      <!-- 5. 应用日志与文件备份监控 -->
      <article class="cockpit-panel domain-card">
        <div class="panel-head">
          <h3 class="panel-title">应用日志与文件备份</h3>
          <div class="dual-jump-btns">
            <button
              v-if="domains.logsAndBackups.logsAuthorized"
              type="button"
              class="domain-jump-btn"
              @click="navigateTo('/monitor/application-logs')"
            >
              日志
            </button>
            <button
              v-if="domains.logsAndBackups.backupAuthorized"
              type="button"
              class="domain-jump-btn"
              @click="navigateTo('/monitor/file-backups')"
            >
              备份
            </button>
          </div>
        </div>

        <template v-if="!domains.logsAndBackups.logsAuthorized && !domains.logsAndBackups.backupAuthorized">
          <div class="domain-muted-box">当前账号未授权日志与文件备份监控视图</div>
        </template>
        <template v-else>
          <div class="domain-stat-strip">
            <div v-if="domains.logsAndBackups.logsAuthorized" class="d-stat">
              <span class="d-label">健康日志源</span>
              <strong class="d-val is-ok">
                {{ domains.logsAndBackups.logSourcesHealthy }}/{{ domains.logsAndBackups.logSourcesTotal }}
              </strong>
            </div>
            <div v-if="domains.logsAndBackups.logsAuthorized" class="d-stat">
              <span class="d-label">日志告警</span>
              <strong class="d-val" :class="{ 'is-crit': domains.logsAndBackups.logFiringAlerts > 0 }">
                {{ domains.logsAndBackups.logFiringAlerts }}
              </strong>
            </div>
            <div v-if="domains.logsAndBackups.backupAuthorized" class="d-stat">
              <span class="d-label">24h备份成功</span>
              <strong class="d-val is-ok">{{ domains.logsAndBackups.backupSuccess24h }}</strong>
            </div>
          </div>

          <div class="domain-mini-list">
            <div
              v-if="domains.logsAndBackups.logsAuthorized"
              class="mini-row is-clickable-row"
              @click="navigateTo('/monitor/application-logs')"
            >
              <span class="mini-tag" :class="domains.logsAndBackups.logFiringAlerts > 0 ? 'is-warn' : 'is-ok'">
                Loki
              </span>
              <span class="mini-name">已启用日志告警规则</span>
              <span class="mini-right meta-mono">{{ domains.logsAndBackups.logRulesEnabled }} 条</span>
            </div>
            <div
              v-if="domains.logsAndBackups.backupAuthorized"
              class="mini-row is-clickable-row"
              @click="navigateTo('/monitor/file-backups')"
            >
              <span class="mini-tag" :class="domains.logsAndBackups.backupFailed24h > 0 || domains.logsAndBackups.backupFiring > 0 ? 'is-crit' : 'is-ok'">
                备份
              </span>
              <span class="mini-name">策略 {{ domains.logsAndBackups.backupEnabled }} 个启用</span>
              <span class="mini-right">
                24h 失败 {{ domains.logsAndBackups.backupFailed24h }} · 告警 {{ domains.logsAndBackups.backupFiring }}
              </span>
            </div>
          </div>
        </template>
      </article>
    </section>

    <!-- 就地主机监控历史与详情抽屉（大屏模式下自动继承深色主题） -->
    <el-drawer
      v-model="detailVisible"
      title="主机实时监控与历史曲线"
      size="72%"
      :class="{ 'cockpit-dark-drawer': isWallboard }"
      destroy-on-close
      append-to-body
    >
      <div v-loading="detailLoading" class="cockpit-drawer-body">
        <template v-if="currentHostOverview?.host">
          <div class="drawer-host-bar">
            <div class="drawer-host-meta">
              <div class="drawer-host-title">
                <span>{{ currentHostOverview.host.name }}</span>
                <el-tag size="small" :type="getHostHealthTagType(currentHostOverview.host.healthStatus)">
                  {{ currentHostOverview.host.healthStatusText || currentHostOverview.host.healthStatus }}
                </el-tag>
              </div>
              <div class="drawer-host-sub">
                <span>IP：{{ currentHostOverview.host.primaryPrivateIp || currentHostOverview.host.ip || '-' }}</span>
                <span>系统：{{ currentHostOverview.host.os || currentHostOverview.host.osType || '-' }}</span>
                <span>最近上报：{{ currentHostOverview.host.lastReportAt || '-' }}</span>
              </div>
            </div>
            <div class="drawer-host-actions">
              <el-button
                size="small"
                type="primary"
                @click="openOfflineHostDiagnosis(currentHostOverview.host.id)"
              >
                AI 深度研判
              </el-button>
              <el-button
                v-if="capabilities.hostManage && currentHostOverview.host.osType !== 'windows'"
                size="small"
                type="primary"
                plain
                @click="openHostTerminal({
                  hostId: currentHostOverview.host.id,
                  name: currentHostOverview.host.name,
                  ip: currentHostOverview.host.primaryPrivateIp || currentHostOverview.host.ip,
                })"
              >
                WebSSH 终端
              </el-button>
              <el-button
                v-if="capabilities.hostManage && currentHostOverview.host.osType === 'windows'"
                size="small"
                type="primary"
                plain
                :loading="launchingDesktopHostId === currentHostOverview.host.id"
                @click="openHostDesktop({
                  hostId: currentHostOverview.host.id,
                  name: currentHostOverview.host.name,
                })"
              >
                Windows 远程桌面
              </el-button>
              <el-button
                size="small"
                @click="navigateTo('/monitor/hosts', { keyword: currentHostOverview.host.primaryPrivateIp || currentHostOverview.host.ip || currentHostOverview.host.name })"
              >
                进入主机监控页
              </el-button>
            </div>
          </div>

          <div class="drawer-block">
            <div class="drawer-block-title">实时资源摘要</div>
            <HostMetricOverviewCards
              :summary="currentHostOverview.host"
              :trend="currentHostHistory"
            />
          </div>

          <div v-if="currentHostOverview.activeAlertIncidents?.length" class="drawer-block">
            <div class="drawer-block-title">当前未恢复告警</div>
            <el-table :data="currentHostOverview.activeAlertIncidents" size="small">
              <el-table-column label="指标" prop="metric" width="150" />
              <el-table-column label="级别" width="88" align="center">
                <template #default="{ row }">
                  <el-tag size="small" :type="row.severity === 'critical' ? 'danger' : 'warning'">
                    {{ row.severity === 'critical' ? '紧急' : '警告' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="开始时间" prop="startsAt" width="175" />
              <el-table-column label="告警说明" prop="summary" min-width="220" show-overflow-tooltip />
            </el-table>
          </div>

          <div class="drawer-block">
            <HostMetricTrendPanel
              :trend="currentHostHistory"
              :loading="historyLoading"
              :range="drawerHistoryRange"
              @change-range="handleDrawerRangeChange"
            />
          </div>

          <div class="drawer-block">
            <div class="drawer-block-title">Agent 采集详情（进程 / 端口 / 磁盘 / 网卡）</div>
            <AgentInventoryPanel :inventory="currentHostOverview.inventory" :loading="detailLoading" />
          </div>
        </template>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  Bell,
  CircleCheckFilled,
  DataLine,
  FullScreen,
  Refresh,
  WarningFilled,
} from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import {
  buildNormalizedSparkCoords,
  computeTrendYAxisMax,
  getMonitorOverview,
  synthesizeDatabaseIncidents,
  type MonitorOverviewRange,
  type MonitorOverviewResult,
  type MonitorOverviewScopeType,
  type OverviewHotspotHost,
  type OverviewIncidentItem,
  type OverviewKubernetesDomain,
  type OverviewOfflineHost,
  type OverviewPulseCards,
  type OverviewSiteCard,
} from '@/api/monitorOverview'
import {
  acknowledgeHostAlertIncident,
  getMonitorHostHistory,
  getMonitorHostOverview,
} from '@/api/monitor-host'
import {
  databaseCollectionStatusText,
  listDatabaseMonitoringInstances,
  type DatabaseMonitoringInstance,
} from '@/api/databaseMonitoring'
import { createDesktopSession } from '@/api/host'
import AgentInventoryPanel from '@/views/asset/components/AgentInventoryPanel.vue'
import HostMetricOverviewCards from '@/views/asset/components/HostMetricOverviewCards.vue'
import HostMetricTrendPanel from '@/views/asset/components/HostMetricTrendPanel.vue'
import IncidentClusterBoard from './IncidentClusterBoard.vue'
import {
  getAIOpsTopologyClusters,
  type RecoveryCompletenessCard,
  type TopologyIncidentCluster,
} from '@/api/aiops'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'

const route = useRoute()
const router = useRouter()

const cockpitRoot = ref<HTMLElement | null>(null)
const incidentsSectionRef = ref<HTMLElement | null>(null)
const hotspotsSectionRef = ref<HTMLElement | null>(null)
const sitesSectionRef = ref<HTMLElement | null>(null)
const trendChartEl = ref<HTMLElement | null>(null)

let trendChart: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null
let pollTimer: number | undefined
let clockTimer: number | undefined
let carouselTimer: number | undefined
let flashTimer: number | undefined
let activeLoadSeq = 0
let lastPollStartedAt = Date.now()
let previousCriticalCount: number | null = null

const loading = ref(false)
const ackingIncidentId = ref<number | null>(null)
const batchAcking = ref(false)
const launchingDesktopHostId = ref<number | null>(null)

const isWallboard = computed(() => route.query.wallboard === '1')
const liveClockText = ref('')
const refreshProgressPct = ref(0)

// NOC duty state
const autoCarouselEnabled = ref(false)
const carouselHoverPaused = ref(false)
const soundAlertEnabled = ref(false)
const alertFlashActive = ref(false)

// Chart & War-Room controls
const adaptiveTrendScale = ref(true)
const onlyUnackedIncidents = ref(false)

const rangeOptions: Array<{ label: string; value: MonitorOverviewRange }> = [
  { label: '近 1h', value: '1h' },
  { label: '近 6h', value: '6h' },
  { label: '近 24h', value: '24h' },
]

const initialScopeType = (): MonitorOverviewScopeType => {
  const raw = String(route.query.scopeType || 'all')
  if (raw === 'direct' || raw === 'site' || raw === 'group') return raw
  return 'all'
}
const initialScopeId = (): number => {
  const n = Number(route.query.scopeId || 0)
  return Number.isFinite(n) && n > 0 ? n : 0
}

const scopeSelection = ref(`${initialScopeType()}:${initialScopeId()}`)
const selectedRange = ref<MonitorOverviewRange>(
  route.query.range === '6h' || route.query.range === '24h' ? route.query.range : '1h'
)
const refreshIntervalSec = ref<number>(30)

const activeIncidentSource = ref<string>('all')
const incidentViewMode = ref<'list' | 'clusters'>('list')
const topologyClusters = ref<TopologyIncidentCluster[]>([])
const recoveryCompleteness = ref<RecoveryCompletenessCard[]>([])
const aiopsDrawerStore = useAIOpsDrawerStore()
const activeHotspotTab = ref<'cpu' | 'memory' | 'disk' | 'diskIo' | 'network' | 'offline'>('cpu')

const overviewData = ref<MonitorOverviewResult | null>(null)
const dbInstances = ref<DatabaseMonitoringInstance[]>([])

// Host Detail Drawer state
const detailVisible = ref(false)
const detailLoading = ref(false)
const historyLoading = ref(false)
const currentHostOverview = ref<any>(null)
const currentHostHistory = ref<any>(null)
const drawerHistoryRange = ref<'1h' | '24h' | '7d' | '15d' | '30d'>('1h')

const emptyPulse: OverviewPulseCards = {
  healthScore: 100,
  posture: 'healthy',
  postureText: '正在同步态势',
  deductions: ['正在读取实时监控数据...'],
  activeAlertTotal: 0,
  criticalAlerts: 0,
  warningAlerts: 0,
  unackedAlerts: 0,
  totalAssetHosts: 0,
  monitoredHosts: 0,
  healthyHosts: 0,
  warningHosts: 0,
  criticalHosts: 0,
  offlineHosts: 0,
  linuxHosts: 0,
  windowsHosts: 0,
  agentOnlineRate: 0,
  enabledSiteGateways: 0,
  onlineSiteGateways: 0,
  offlineSiteGateways: 0,
  availabilityEnabled: 0,
  availabilityUp: 0,
  availabilityDown: 0,
  availabilityRate: null as number | null,
  availabilityAvgMs: null as number | null,
  expiringCertCount: 0,
}

const pulse = computed(() => overviewData.value?.pulse ?? emptyPulse)
const scopes = computed(() => overviewData.value?.scopes ?? {
  totalHosts: 0,
  directHostCount: 0,
  siteGateways: [],
  assetGroups: [],
})
const capabilities = computed(() => overviewData.value?.capabilities ?? {
  hosts: true,
  hostAlerts: false,
  availability: false,
  networkDevices: false,
  databases: false,
  appLogs: false,
  fileBackups: false,
  hostInspection: false,
  siteGateways: false,
  hostManage: false,
  kubernetes: false,
})
const prometheusStatus = computed(() => overviewData.value?.prometheusStatus ?? {
  configured: true,
  available: true,
  degraded: false,
})
const baseIncidentCounts = computed(() => overviewData.value?.incidentCounts ?? {
  total: 0,
  critical: 0,
  warning: 0,
  hostAlert: 0,
  siteGateway: 0,
  availability: 0,
  networkDevice: 0,
  applicationLog: 0,
  fileBackup: 0,
  kubernetes: 0,
})
const siteMatrix = computed(() => overviewData.value?.siteMatrix ?? [])
const clusterTrend = computed(() => overviewData.value?.clusterTrend ?? {
  range: '1h',
  stepSeconds: 120,
  source: 'prometheus',
  points: [],
})
const domains = computed(() => overviewData.value?.domains ?? {
  availability: {
    authorized: false,
    configured: false,
    total: 0,
    enabled: 0,
    up: 0,
    down: 0,
    maintenance: 0,
    unknown: 0,
    abnormalProbes: [],
    slowestProbes: [],
    expiringCerts: [],
  },
  networkDevices: {
    authorized: false,
    configured: false,
    totalDevices: 0,
    enabledMonitors: 0,
    healthyDevices: 0,
    abnormalDevices: 0,
    activeAlerts: 0,
    topInterfaces: [],
  },
  databases: { authorized: false },
  logsAndBackups: {
    logsAuthorized: false,
    logsConfigured: false,
    logSourcesTotal: 0,
    logSourcesHealthy: 0,
    logRulesEnabled: 0,
    logFiringAlerts: 0,
    backupAuthorized: false,
    backupConfigured: false,
    backupPolicies: 0,
    backupEnabled: 0,
    backupSuccess24h: 0,
    backupFailed24h: 0,
    backupFiring: 0,
  },
})

const k8sDomain = computed<OverviewKubernetesDomain>(() => overviewData.value?.domains?.kubernetes ?? {
  authorized: false,
  configured: false,
  totalClusters: 0,
  healthyClusters: 0,
  abnormalClusters: 0,
  totalNodes: 0,
  totalPods: 0,
  firingAlerts: 0,
  clusters: [],
})

const abnormalDbStates = new Set([
  'stale',
  'unreachable',
  'permission_denied',
  'credential_missing',
  'identity_mismatch',
  'sample_failed',
  'incomplete',
])

const dbSummary = computed(() => {
  const rows = dbInstances.value
  let healthy = 0
  let abnormal = 0
  const allRows: Array<DatabaseMonitoringInstance & { isAbnormal: boolean; statusLabel: string }> = []

  for (const r of rows) {
    const isAbn =
      r.healthLevel === 'critical' ||
      r.healthLevel === 'warning' ||
      abnormalDbStates.has(r.status) ||
      (Boolean(r.replicationHealth) && r.replicationHealth !== 'healthy' && r.replicationHealth !== 'ok')
    if ((r.healthLevel === 'healthy' || r.status === 'ok') && !isAbn) {
      healthy++
    } else if (isAbn) {
      abnormal++
    }
    let statusLabel = r.healthText || databaseCollectionStatusText[r.status] || r.status
    if (!isAbn && r.metrics) {
      if (r.metrics.clusterStatus) {
        statusLabel = `${r.metrics.clusterStatus.toUpperCase()}${r.metrics.nodeCount ? ` · ${r.metrics.nodeCount}节点` : ''}`
      } else if (r.metrics.throughputPerSecond !== undefined && r.metrics.throughputUnit) {
        statusLabel = `${r.metrics.throughputPerSecond.toFixed(1)} ${r.metrics.throughputUnit}`
      }
    }
    allRows.push({
      ...r,
      isAbnormal: isAbn,
      statusLabel,
    })
  }
  allRows.sort((a, b) => Number(b.isAbnormal) - Number(a.isAbnormal))
  return {
    total: rows.length,
    healthy,
    abnormal,
    allRows,
    featured: allRows.slice(0, 3),
  }
})

// Synthesize database / replication abnormalities into the unified War-Room when in global view.
const synthesizedDbIncidents = computed<OverviewIncidentItem[]>(() => {
  if (scopeSelection.value !== 'all:0' || !domains.value.databases.authorized) return []
  return synthesizeDatabaseIncidents(dbSummary.value.allRows)
})

const mergedIncidents = computed<OverviewIncidentItem[]>(() => {
  const base = overviewData.value?.activeIncidents ?? []
  const dbIncs = synthesizedDbIncidents.value
  if (dbIncs.length === 0) return base
  const seen = new Set(base.map(i => i.key))
  const combined = [...base]
  for (const inc of dbIncs) {
    if (!seen.has(inc.key)) {
      combined.push(inc)
    }
  }
  combined.sort((a, b) => {
    if ((a.severity === 'critical') !== (b.severity === 'critical')) {
      return a.severity === 'critical' ? -1 : 1
    }
    if (a.acknowledged !== b.acknowledged) {
      return a.acknowledged ? 1 : -1
    }
    return b.durationSeconds - a.durationSeconds
  })
  return combined
})

const effectiveIncidentCounts = computed(() => {
  const base = baseIncidentCounts.value
  const dbIncs = synthesizedDbIncidents.value
  let dbCrit = 0
  let dbWarn = 0
  for (const it of dbIncs) {
    if (it.severity === 'critical') dbCrit++
    else dbWarn++
  }
  return {
    ...base,
    kubernetes: base.kubernetes ?? 0,
    database: dbIncs.length,
    total: base.total + dbIncs.length,
    critical: base.critical + dbCrit,
    warning: base.warning + dbWarn,
  }
})

const effectivePulse = computed(() => {
  const p = pulse.value
  const dbIncs = synthesizedDbIncidents.value
  if (dbIncs.length === 0 || p.dataIncomplete) return p
  let dbCrit = 0
  let dbWarn = 0
  for (const it of dbIncs) {
    if (it.severity === 'critical') dbCrit++
    else dbWarn++
  }
  const penalty = Math.min(24, dbCrit * 10 + dbWarn * 4)
  const nextScore = Math.max(15, p.healthScore - penalty)
  const nextCrit = p.criticalAlerts + dbCrit
  const nextWarn = p.warningAlerts + dbWarn
  let nextPosture = p.posture
  let nextPostureText = p.postureText
  if (nextCrit > 0 || nextScore < 70) {
    nextPosture = 'critical'
    nextPostureText = '存在紧急故障需处置'
  } else if (nextPosture === 'healthy' && (nextWarn > 0 || nextScore < 90)) {
    nextPosture = 'warning'
    nextPostureText = '存在风险与告警待关注'
  }
  const extraDeduction = `${dbIncs.length} 个数据库/中间件实例异常 (-${penalty})`
  const nextDeductions = p.deductions.filter(d => !d.includes('均正常'))
  nextDeductions.push(extraDeduction)
  return {
    ...p,
    healthScore: nextScore,
    posture: nextPosture,
    postureText: nextPostureText,
    deductions: nextDeductions,
    activeAlertTotal: p.activeAlertTotal + dbIncs.length,
    criticalAlerts: nextCrit,
    warningAlerts: nextWarn,
    unackedAlerts: p.unackedAlerts + dbIncs.length,
  }
})

const appliedScopeLabel = computed(() => overviewData.value?.scope?.label || '全网总览')
const shortGeneratedAt = computed(() => {
  const raw = overviewData.value?.generatedAt || ''
  return raw.length >= 19 ? raw.slice(11, 19) : '--:--:--'
})
const lastSyncTooltip = computed(() =>
  overviewData.value?.generatedAt ? `最近同步：${overviewData.value.generatedAt}（点击强制刷新）` : '点击立即同步'
)
const selectedRangeLabel = computed(() => {
  const hit = rangeOptions.find(o => o.value === selectedRange.value)
  return hit ? hit.label : '近 1h'
})

const scoreCircumference = 2 * Math.PI * 26
const scoreDashOffset = computed(() => {
  const pct = Math.max(0, Math.min(100, effectivePulse.value.healthScore || 0)) / 100
  return scoreCircumference * (1 - pct)
})

const incidentSourceTabs = computed(() => {
  const c = effectiveIncidentCounts.value
  const list = [
    { key: 'all', label: '全部', count: c.total },
    { key: 'host_alert', label: '主机', count: c.hostAlert },
    { key: 'site_gateway', label: '站点网关', count: c.siteGateway },
  ]
  if (capabilities.value.kubernetes || c.kubernetes > 0) {
    list.push({ key: 'kubernetes', label: '容器', count: c.kubernetes })
  }
  if (capabilities.value.databases || c.database > 0) {
    list.push({ key: 'database', label: '数据库', count: c.database })
  }
  if (capabilities.value.availability || c.availability > 0) {
    list.push({ key: 'availability', label: '拨测', count: c.availability })
  }
  if (capabilities.value.networkDevices || c.networkDevice > 0) {
    list.push({ key: 'network_device', label: '网络', count: c.networkDevice })
  }
  if (capabilities.value.appLogs || c.applicationLog > 0) {
    list.push({ key: 'application_log', label: '日志', count: c.applicationLog })
  }
  if (capabilities.value.fileBackups || c.fileBackup > 0) {
    list.push({ key: 'file_backup', label: '备份', count: c.fileBackup })
  }
  return list
})

const filteredIncidents = computed(() => {
  let list = mergedIncidents.value
  if (activeIncidentSource.value !== 'all') {
    list = list.filter(item => item.source === activeIncidentSource.value)
  }
  if (onlyUnackedIncidents.value) {
    list = list.filter(item => !item.acknowledged)
  }
  return list
})

const ackableFilteredIncidents = computed(() =>
  filteredIncidents.value.filter(
    item => item.source === 'host_alert' && item.canAck && !item.acknowledged && Boolean(item.incidentId)
  )
)

const hotspotTabs = [
  { key: 'cpu' as const, label: 'CPU 负载' },
  { key: 'memory' as const, label: '内存水位' },
  { key: 'disk' as const, label: '磁盘容量' },
  { key: 'diskIo' as const, label: '磁盘 IO' },
  { key: 'network' as const, label: '网络吞吐' },
  { key: 'offline' as const, label: '离线主机' },
]

const offlineHotspotRows = computed<OverviewOfflineHost[]>(() => overviewData.value?.hotspots?.offline ?? [])

const currentHotspotRows = computed<OverviewHotspotHost[]>(() => {
  const h = overviewData.value?.hotspots
  if (!h || activeHotspotTab.value === 'offline') return []
  return h[activeHotspotTab.value] ?? []
})

// Diagnosis bridges across Host / Site Gateway / Database
const canDiagnoseIncident = (item: OverviewIncidentItem) => {
  return Boolean(item.hostId || item.siteGatewayId || item.databaseId)
}

const openIncidentDiagnosis = (item: OverviewIncidentItem) => {
  if (item.source === 'site_gateway' && item.siteGatewayId) {
    aiopsDrawerStore.open({
      scenario: 'site_topology',
      siteGatewayId: item.siteGatewayId,
    })
    return
  }
  if (item.source === 'database' && item.databaseId) {
    aiopsDrawerStore.open({
      scenario: 'database_diagnosis',
      databaseId: item.databaseId,
      databaseName: item.databaseName,
    })
    return
  }
  if (item.hostId) {
    aiopsDrawerStore.open({
      scenario: 'host_incident',
      hostId: item.hostId,
      incidentId: item.source === 'host_alert' && item.incidentId ? item.incidentId : undefined,
    })
  }
}

const openSiteDiagnosis = (siteGatewayId: number) => {
  if (!siteGatewayId) return
  aiopsDrawerStore.open({
    scenario: 'site_topology',
    siteGatewayId,
  })
}

const openOfflineHostDiagnosis = (hostId: number) => {
  if (!hostId) return
  aiopsDrawerStore.open({
    scenario: 'host_incident',
    hostId,
  })
}

const focusOfflineHostsView = () => {
  if (offlineHotspotRows.value.length > 0) {
    activeHotspotTab.value = 'offline'
    hotspotsSectionRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    return
  }
  navigateTo('/monitor/hosts', { health: 'offline' })
}

// NOC Audio Chime (Web Audio API — zero external audio file needed)
const playAlertChime = () => {
  try {
    const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext
    if (!AudioCtx) return
    const ctx = new AudioCtx()
    const now = ctx.currentTime
    const notes = [880, 1174.66]
    notes.forEach((freq, idx) => {
      const osc = ctx.createOscillator()
      const gain = ctx.createGain()
      osc.type = 'sine'
      osc.frequency.setValueAtTime(freq, now + idx * 0.14)
      gain.gain.setValueAtTime(0.001, now + idx * 0.14)
      gain.gain.exponentialRampToValueAtTime(0.14, now + idx * 0.14 + 0.02)
      gain.gain.exponentialRampToValueAtTime(0.001, now + idx * 0.14 + 0.22)
      osc.connect(gain)
      gain.connect(ctx.destination)
      osc.start(now + idx * 0.14)
      osc.stop(now + idx * 0.14 + 0.24)
    })
    window.setTimeout(() => {
      void ctx.close().catch(() => {})
    }, 800)
  } catch {
    // Ignore browser autoplay restrictions when user has not interacted.
  }
}

const triggerNewCriticalAlertFeedback = () => {
  alertFlashActive.value = true
  if (flashTimer) window.clearTimeout(flashTimer)
  flashTimer = window.setTimeout(() => {
    alertFlashActive.value = false
  }, 3600)
  if (soundAlertEnabled.value) {
    playAlertChime()
  }
}

watch(
  () => effectivePulse.value.criticalAlerts,
  nextCrit => {
    if (!overviewData.value) return
    if (previousCriticalCount !== null && nextCrit > previousCriticalCount) {
      triggerNewCriticalAlertFeedback()
    }
    previousCriticalCount = nextCrit
  }
)

const toggleSoundAlert = () => {
  soundAlertEnabled.value = !soundAlertEnabled.value
  if (soundAlertEnabled.value) {
    playAlertChime()
    ElMessage.success('已开启新增紧急告警提示音')
  }
}

// NOC Multi-Site Auto-Carousel
const carouselScopes = computed<string[]>(() => {
  const list: string[] = ['all:0']
  for (const gw of scopes.value.siteGateways) {
    if (gw.enabled || gw.hostCount > 0) {
      list.push(`site:${gw.id}`)
    }
  }
  if (scopes.value.directHostCount > 0 && scopes.value.siteGateways.length > 0) {
    list.push('direct:0')
  }
  const topGroups = scopes.value.assetGroups.filter(g => g.depth === 0 && g.hostCount > 0).slice(0, 4)
  for (const grp of topGroups) {
    list.push(`group:${grp.id}`)
  }
  return list
})

const isCarouselPaused = computed(
  () => carouselHoverPaused.value || detailVisible.value || Boolean(aiopsDrawerStore.visible)
)

const carouselIndexLabel = computed(() => {
  const list = carouselScopes.value
  const idx = list.indexOf(scopeSelection.value)
  return `${idx >= 0 ? idx + 1 : 1}/${list.length}`
})

const stopAutoCarousel = () => {
  if (carouselTimer) {
    window.clearInterval(carouselTimer)
    carouselTimer = undefined
  }
}

const startAutoCarousel = () => {
  stopAutoCarousel()
  if (!autoCarouselEnabled.value) return
  carouselTimer = window.setInterval(() => {
    if (document.hidden || loading.value || isCarouselPaused.value) return
    const list = carouselScopes.value
    if (list.length <= 1) return
    const currentIdx = list.indexOf(scopeSelection.value)
    const nextIdx = (currentIdx + 1) % list.length
    scopeSelection.value = list[nextIdx]
    handleScopeChange()
  }, 45000)
}

const toggleAutoCarousel = () => {
  autoCarouselEnabled.value = !autoCarouselEnabled.value
  if (autoCarouselEnabled.value) {
    startAutoCarousel()
    ElMessage.success(`已开启多站点自动巡航轮播（共 ${carouselScopes.value.length} 个视角，45s/轮）`)
  } else {
    stopAutoCarousel()
  }
}

const parseScopeSelection = (val: string): { scopeType: MonitorOverviewScopeType; scopeId: number } => {
  const [rawType, rawId] = (val || 'all:0').split(':')
  const scopeType: MonitorOverviewScopeType =
    rawType === 'direct' || rawType === 'site' || rawType === 'group' ? rawType : 'all'
  const scopeId = Number(rawId || 0)
  return { scopeType, scopeId: Number.isFinite(scopeId) ? scopeId : 0 }
}

const syncQueryParams = () => {
  const { scopeType, scopeId } = parseScopeSelection(scopeSelection.value)
  const nextQuery: Record<string, string> = {}
  if (isWallboard.value) nextQuery.wallboard = '1'
  if (scopeType !== 'all') {
    nextQuery.scopeType = scopeType
    if (scopeId > 0) nextQuery.scopeId = String(scopeId)
  }
  if (selectedRange.value !== '1h') {
    nextQuery.range = selectedRange.value
  }
  router.replace({ query: nextQuery })
}

const loadOverview = async (forceRefresh = false) => {
  const seq = ++activeLoadSeq
  loading.value = true
  lastPollStartedAt = Date.now()
  refreshProgressPct.value = 0
  const { scopeType, scopeId } = parseScopeSelection(scopeSelection.value)
  try {
    const res = await getMonitorOverview({
      scopeType,
      scopeId,
      range: selectedRange.value,
      refresh: forceRefresh,
    })
    if (seq !== activeLoadSeq) return
    overviewData.value = res
    if (res?.scope) {
      const normalized = `${res.scope.type}:${res.scope.id || 0}`
      if (normalized !== scopeSelection.value) {
        scopeSelection.value = normalized
      }
    }

    if (res?.domains?.databases?.authorized) {
      listDatabaseMonitoringInstances()
        .then(list => {
          if (seq === activeLoadSeq && Array.isArray(list)) {
            dbInstances.value = list
          }
        })
        .catch(() => {
          if (seq === activeLoadSeq) dbInstances.value = []
        })
    } else {
      dbInstances.value = []
    }

    getAIOpsTopologyClusters({ scopeType, scopeId })
      .then(clusterRes => {
        if (seq === activeLoadSeq && clusterRes) {
          topologyClusters.value = Array.isArray(clusterRes.clusters) ? clusterRes.clusters : []
          recoveryCompleteness.value = Array.isArray(clusterRes.recoveryCheckList) ? clusterRes.recoveryCheckList : []
        }
      })
      .catch(() => {
        if (seq === activeLoadSeq) {
          topologyClusters.value = []
          recoveryCompleteness.value = []
        }
      })

    await nextTick()
    renderClusterTrendChart()
  } catch {
    // Request interceptor handles standard error notifications.
  } finally {
    if (seq === activeLoadSeq) {
      loading.value = false
      lastPollStartedAt = Date.now()
    }
  }
}

const handleScopeChange = () => {
  previousCriticalCount = null
  syncQueryParams()
  loadOverview(false)
}

const resetScope = () => {
  scopeSelection.value = 'all:0'
  handleScopeChange()
}

const handleRangeSwitch = (val: MonitorOverviewRange) => {
  if (selectedRange.value === val) return
  selectedRange.value = val
  syncQueryParams()
  loadOverview(false)
}

const isSiteCardFocused = (site: OverviewSiteCard) => {
  if (site.kind === 'direct') return scopeSelection.value === 'direct:0'
  return scopeSelection.value === `site:${site.id}`
}

const toggleFocusSiteCard = (site: OverviewSiteCard) => {
  if (isSiteCardFocused(site)) {
    resetScope()
    return
  }
  scopeSelection.value = site.kind === 'direct' ? 'direct:0' : `site:${site.id}`
  handleScopeChange()
}

const toggleWallboard = async () => {
  const entering = !isWallboard.value
  const nextQuery = { ...route.query }
  if (entering) {
    nextQuery.wallboard = '1'
    await router.replace({ query: nextQuery })
    try {
      if (!document.fullscreenElement && document.documentElement.requestFullscreen) {
        await document.documentElement.requestFullscreen()
      }
    } catch {
      // Maximized window projection still works cleanly without browser fullscreen permission.
    }
  } else {
    autoCarouselEnabled.value = false
    stopAutoCarousel()
    delete nextQuery.wallboard
    await router.replace({ query: nextQuery })
    try {
      if (document.fullscreenElement && document.exitFullscreen) {
        await document.exitFullscreen()
      }
    } catch {
      // Ignore fullscreen exit errors.
    }
  }
  await nextTick()
  renderClusterTrendChart()
}

const handleFullscreenChange = () => {
  if (!document.fullscreenElement && isWallboard.value) {
    autoCarouselEnabled.value = false
    stopAutoCarousel()
    const nextQuery = { ...route.query }
    delete nextQuery.wallboard
    router.replace({ query: nextQuery })
  }
}

const updateClock = () => {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  liveClockText.value = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  if (refreshIntervalSec.value > 0 && !loading.value) {
    const elapsed = (Date.now() - lastPollStartedAt) / 1000
    refreshProgressPct.value = Math.min(100, Math.max(0, (elapsed / refreshIntervalSec.value) * 100))
  } else {
    refreshProgressPct.value = 0
  }
}

const restartPolling = () => {
  if (pollTimer) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
  lastPollStartedAt = Date.now()
  refreshProgressPct.value = 0
  if (refreshIntervalSec.value > 0) {
    pollTimer = window.setInterval(() => {
      if (!document.hidden && !loading.value) {
        loadOverview(false)
      }
    }, refreshIntervalSec.value * 1000)
  }
}

const handleVisibilityChange = () => {
  if (!document.hidden && refreshIntervalSec.value > 0) {
    loadOverview(false)
  }
}

// Sparkline SVG geometry builders with idle jitter suppression (15% minimum span floor for % metrics).
const currentSparkSpanFloor = computed(() =>
  activeHotspotTab.value === 'cpu' || activeHotspotTab.value === 'memory' || activeHotspotTab.value === 'diskIo'
    ? 15
    : 0
)

const buildSparkPoints = (values: number[], width: number, height: number) => {
  return buildNormalizedSparkCoords(values, width, height, currentSparkSpanFloor.value)
    .map(p => `${p.x},${p.y}`)
    .join(' ')
}

const buildSparkAreaPath = (values: number[], width: number, height: number) => {
  const pts = buildNormalizedSparkCoords(values, width, height, currentSparkSpanFloor.value)
  if (pts.length < 2) return ''
  const first = pts[0]
  const last = pts[pts.length - 1]
  const line = pts.map(p => `L ${p.x} ${p.y}`).join(' ')
  return `M ${first.x} ${height} ${line} L ${last.x} ${height} Z`
}

const setTrendScaleMode = (adaptive: boolean) => {
  if (adaptiveTrendScale.value === adaptive) return
  adaptiveTrendScale.value = adaptive
  renderClusterTrendChart()
}

const renderClusterTrendChart = () => {
  const el = trendChartEl.value
  const pts = clusterTrend.value.points
  if (!el || pts.length === 0) {
    if (trendChart) {
      trendChart.dispose()
      trendChart = null
    }
    return
  }
  if (!trendChart) {
    trendChart = echarts.init(el)
  }

  const dark = isWallboard.value
  const axisColor = dark ? '#64748b' : '#94a3b8'
  const textColor = dark ? '#cbd5e1' : '#475569'
  const splitColor = dark ? 'rgba(51, 65, 85, 0.45)' : 'rgba(226, 232, 240, 0.85)'
  const yAxisMax = computeTrendYAxisMax(pts, adaptiveTrendScale.value)

  const times = pts.map(p => p.time)
  const cpuAvg = pts.map(p => p.cpuAvg ?? null)
  const cpuMax = pts.map(p => p.cpuMax ?? null)
  const memAvg = pts.map(p => p.memoryAvg ?? null)
  const memMax = pts.map(p => p.memoryMax ?? null)

  const warningMarkLine =
    yAxisMax >= 80
      ? {
          silent: true,
          symbol: 'none',
          lineStyle: {
            color: dark ? 'rgba(244, 63, 94, 0.45)' : 'rgba(220, 38, 38, 0.35)',
            type: 'dashed' as const,
            width: 1,
          },
          label: {
            formatter: '80% 警戒线',
            position: 'insideEndTop' as const,
            color: dark ? '#fb7185' : '#dc2626',
            fontSize: 10,
          },
          data: [{ yAxis: 80 }],
        }
      : undefined

  trendChart.setOption(
    {
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'axis',
        backgroundColor: dark ? 'rgba(15, 23, 42, 0.96)' : 'rgba(255, 255, 255, 0.97)',
        borderColor: dark ? '#1e3a5f' : '#e2e8f0',
        textStyle: { color: dark ? '#f1f5f9' : '#0f172a', fontSize: 12 },
        valueFormatter: (v: unknown) => (typeof v === 'number' ? `${v.toFixed(1)}%` : '-'),
      },
      legend: {
        top: 0,
        right: 4,
        itemWidth: 12,
        itemHeight: 6,
        textStyle: { color: textColor, fontSize: 11.5 },
        data: ['CPU 均值', 'CPU 峰值', '内存均值', '内存峰值'],
      },
      grid: {
        top: 32,
        left: 42,
        right: 14,
        bottom: 22,
      },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: times,
        axisLine: { lineStyle: { color: axisColor } },
        axisLabel: { color: textColor, fontSize: 11 },
      },
      yAxis: {
        type: 'value',
        min: 0,
        max: yAxisMax,
        axisLabel: { color: textColor, fontSize: 11, formatter: '{value}%' },
        splitLine: { lineStyle: { color: splitColor, type: 'dashed' } },
      },
      series: [
        {
          name: 'CPU 均值',
          type: 'line',
          smooth: 0.25,
          showSymbol: false,
          lineStyle: { width: 2.2, color: dark ? '#38bdf8' : '#2563eb' },
          itemStyle: { color: dark ? '#38bdf8' : '#2563eb' },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: dark ? 'rgba(56, 189, 248, 0.24)' : 'rgba(37, 99, 235, 0.18)' },
              { offset: 1, color: 'rgba(37, 99, 235, 0.01)' },
            ]),
          },
          markLine: warningMarkLine,
          data: cpuAvg,
        },
        {
          name: 'CPU 峰值',
          type: 'line',
          smooth: 0.25,
          showSymbol: false,
          lineStyle: { width: 1.4, type: 'dashed', color: '#60a5fa' },
          itemStyle: { color: '#60a5fa' },
          data: cpuMax,
        },
        {
          name: '内存均值',
          type: 'line',
          smooth: 0.25,
          showSymbol: false,
          lineStyle: { width: 2.2, color: dark ? '#10b981' : '#0f9f6e' },
          itemStyle: { color: dark ? '#10b981' : '#0f9f6e' },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: 'rgba(16, 185, 129, 0.16)' },
              { offset: 1, color: 'rgba(16, 185, 129, 0.01)' },
            ]),
          },
          data: memAvg,
        },
        {
          name: '内存峰值',
          type: 'line',
          smooth: 0.25,
          showSymbol: false,
          lineStyle: { width: 1.4, type: 'dashed', color: '#f59e0b' },
          itemStyle: { color: '#f59e0b' },
          data: memMax,
        },
      ],
    },
    true
  )
}

watch(isWallboard, async () => {
  await nextTick()
  renderClusterTrendChart()
  trendChart?.resize()
})

const handleAckIncident = async (item: OverviewIncidentItem) => {
  if (!item.incidentId) return
  ackingIncidentId.value = item.incidentId
  try {
    await acknowledgeHostAlertIncident(item.incidentId, { note: '监控大盘值班确认' })
    ElMessage.success('告警已确认')
    await loadOverview(true)
  } catch {
    // Handled by request interceptor.
  } finally {
    ackingIncidentId.value = null
  }
}

const handleBatchAckIncidents = async () => {
  const targets = ackableFilteredIncidents.value
  if (targets.length === 0 || batchAcking.value) return
  batchAcking.value = true
  try {
    const results = await Promise.allSettled(
      targets.map(it => acknowledgeHostAlertIncident(it.incidentId!, { note: '监控大盘值班批量确认' }))
    )
    const okCount = results.filter(r => r.status === 'fulfilled').length
    if (okCount > 0) {
      ElMessage.success(`已批量确认 ${okCount} 条主机告警`)
      await loadOverview(true)
    }
  } finally {
    batchAcking.value = false
  }
}

const handleIncidentLocate = (item: OverviewIncidentItem) => {
  if (item.source === 'host_alert' && item.hostId && capabilities.value.hosts) {
    openHostDetailDrawer(item.hostId)
    return
  }
  navigateTo(item.jumpPath, item.jumpQuery)
}

const navigateTo = (path: string, query?: Record<string, string>) => {
  if (!path) return
  router.push({ path, query })
}

const scrollToIncidents = () => {
  incidentsSectionRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

const scrollToSites = () => {
  sitesSectionRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

// Host Detail Drawer actions
const loadDrawerHistory = async (hostId: number) => {
  historyLoading.value = true
  try {
    currentHostHistory.value = await getMonitorHostHistory(hostId, { range: drawerHistoryRange.value })
  } finally {
    historyLoading.value = false
  }
}

const openHostDetailDrawer = async (hostId: number) => {
  if (!hostId) return
  detailVisible.value = true
  detailLoading.value = true
  drawerHistoryRange.value = '1h'
  currentHostOverview.value = null
  currentHostHistory.value = null
  try {
    currentHostOverview.value = await getMonitorHostOverview(hostId)
    await loadDrawerHistory(hostId)
  } finally {
    detailLoading.value = false
  }
}

const handleDrawerRangeChange = async (range: '1h' | '24h' | '7d' | '15d' | '30d') => {
  drawerHistoryRange.value = range
  if (currentHostOverview.value?.host?.id) {
    await loadDrawerHistory(currentHostOverview.value.host.id)
  }
}

const openHostTerminal = (host: { hostId: number; name: string; ip: string }) => {
  const win = window.open('', '_blank')
  if (!win) {
    ElMessage.warning('浏览器拦截了新标签页，请允许弹出窗口后重试')
    return
  }
  win.sessionStorage.setItem(
    'dblClickHosts',
    JSON.stringify([
      {
        ID: host.hostId,
        id: host.hostId,
        name: host.name,
        label: `${host.name} (${host.ip})`,
        ip: host.ip,
        type: 'host',
      },
    ])
  )
  win.location.replace(`${window.location.origin}/terminal`)
}

const openHostDesktop = async (host: { hostId: number; name: string }) => {
  if (launchingDesktopHostId.value) return
  launchingDesktopHostId.value = host.hostId
  const win = window.open('', '_blank')
  try {
    const width = Math.max(window.innerWidth - 80, 1280)
    const height = Math.max(window.innerHeight - 160, 720)
    const res = await createDesktopSession(host.hostId, {
      width,
      height,
      dpi: window.devicePixelRatio ? Math.round(window.devicePixelRatio * 96) : 96,
    })
    const url = `${window.location.origin}/desktop?sessionId=${res.sessionId}&hostName=${encodeURIComponent(host.name)}`
    if (win) {
      win.location.replace(url)
    } else {
      window.open(url, '_blank')
    }
  } catch (err: any) {
    win?.close()
    ElMessage.error(err?.message || '远程桌面会话创建失败')
  } finally {
    launchingDesktopHostId.value = null
  }
}

const formatNum = (val?: number | null, digits = 1) => {
  if (val === undefined || val === null || Number.isNaN(Number(val))) return '-'
  return Number(val).toFixed(digits)
}

const formatSiteMetricsStatus = (site: OverviewSiteCard) => {
  if (site.kind === 'direct') return '内网直连'
  switch (site.metricsStatus) {
    case 'up':
      return '指标正常'
    case 'down':
      return '指标中断'
    case 'unknown':
      return '指标待检'
    default:
      return '无指标流'
  }
}

const getHostHealthTagType = (health?: string) => {
  switch (health) {
    case 'healthy':
      return 'success'
    case 'warning':
      return 'warning'
    case 'critical':
      return 'danger'
    default:
      return 'info'
  }
}

onMounted(() => {
  updateClock()
  clockTimer = window.setInterval(updateClock, 1000)
  loadOverview(false)
  restartPolling()
  document.addEventListener('visibilitychange', handleVisibilityChange)
  document.addEventListener('fullscreenchange', handleFullscreenChange)

  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => {
      trendChart?.resize()
    })
    if (cockpitRoot.value) {
      resizeObserver.observe(cockpitRoot.value)
    }
  }
})

onBeforeUnmount(() => {
  if (pollTimer) window.clearInterval(pollTimer)
  if (clockTimer) window.clearInterval(clockTimer)
  if (flashTimer) window.clearTimeout(flashTimer)
  stopAutoCarousel()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  document.removeEventListener('fullscreenchange', handleFullscreenChange)
  resizeObserver?.disconnect()
  if (trendChart) {
    trendChart.dispose()
    trendChart = null
  }
})
</script>

<style scoped>
.monitor-cockpit {
  --ck-bg: #f3f5f9;
  --ck-panel: #ffffff;
  --ck-panel-subtle: #f8fafc;
  --ck-border: #dfe5ef;
  --ck-border-strong: #cbd5e1;
  --ck-ink: #0f172a;
  --ck-ink-sec: #475569;
  --ck-ink-muted: #64748b;
  --ck-accent: #1d4ed8;
  --ck-accent-soft: #eff6ff;
  --ck-ok: #0f9f6e;
  --ck-ok-soft: #ecfdf5;
  --ck-warn: #d97706;
  --ck-warn-soft: #fffbeb;
  --ck-crit: #dc2626;
  --ck-crit-soft: #fef2f2;

  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 100%;
  color: var(--ck-ink);
  font-variant-numeric: tabular-nums;
}

.monitor-cockpit.is-reloading .cockpit-main-grid,
.monitor-cockpit.is-reloading .domain-vitals-grid {
  opacity: 0.78;
  transition: opacity 0.18s ease;
}

/* 值班大屏深色海事雷达主题（完整覆盖 Element Plus 变量与子组件色彩） */
.monitor-cockpit.is-wallboard {
  --ck-bg: #070e1b;
  --ck-panel: #0d1729;
  --ck-panel-subtle: #111f36;
  --ck-border: #1d2f4d;
  --ck-border-strong: #2b4772;
  --ck-ink: #f1f5f9;
  --ck-ink-sec: #94a3b8;
  --ck-ink-muted: #64748b;
  --ck-accent: #38bdf8;
  --ck-accent-soft: rgba(56, 189, 248, 0.14);
  --ck-ok: #10b981;
  --ck-ok-soft: rgba(16, 185, 129, 0.14);
  --ck-warn: #f59e0b;
  --ck-warn-soft: rgba(245, 158, 11, 0.16);
  --ck-crit: #f43f5e;
  --ck-crit-soft: rgba(244, 63, 94, 0.16);

  /* Element Plus local dark overrides — zero white bleed */
  --el-bg-color: #0d1729;
  --el-bg-color-overlay: #111f36;
  --el-fill-color-blank: #111f36;
  --el-fill-color-light: #162844;
  --el-fill-color-lighter: #13223a;
  --el-text-color-primary: #f1f5f9;
  --el-text-color-regular: #cbd5e1;
  --el-text-color-secondary: #94a3b8;
  --el-text-color-placeholder: #64748b;
  --el-border-color: #1d2f4d;
  --el-border-color-light: #1d2f4d;
  --el-border-color-lighter: #182842;
  --el-border-color-hover: #38bdf8;

  min-height: 100vh;
  gap: 10px;
  padding: 12px 16px 16px;
  background:
    radial-gradient(circle at 12% 0%, rgba(29, 78, 216, 0.18), transparent 36%),
    radial-gradient(circle at 88% 0%, rgba(16, 185, 129, 0.1), transparent 32%),
    var(--ck-bg);
}

.monitor-cockpit.is-wallboard :deep(.el-select__wrapper) {
  background-color: #111f36 !important;
  box-shadow: 0 0 0 1px #1d2f4d inset !important;
  color: #e2e8f0 !important;
}
.monitor-cockpit.is-wallboard :deep(.el-select__wrapper:hover),
.monitor-cockpit.is-wallboard :deep(.el-select__wrapper.is-focused) {
  box-shadow: 0 0 0 1px #38bdf8 inset !important;
}
.monitor-cockpit.is-wallboard :deep(.el-select__placeholder),
.monitor-cockpit.is-wallboard :deep(.el-select__selected-item) {
  color: #e2e8f0 !important;
}
.monitor-cockpit.is-wallboard :deep(.cockpit-action-btn) {
  background-color: #111f36 !important;
  border-color: #1d2f4d !important;
  color: #e2e8f0 !important;
}
.monitor-cockpit.is-wallboard :deep(.cockpit-action-btn:hover) {
  border-color: #38bdf8 !important;
  color: #38bdf8 !important;
}

/* 值班大屏下对 IncidentClusterBoard（拓扑聚合）做无侵入深色主题适配 */
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .cluster-card),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .subhealth-card) {
  background: #111f36;
  border-color: #1d2f4d;
  color: #f1f5f9;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .recovery-card) {
  background: rgba(245, 158, 11, 0.12);
  border-color: rgba(245, 158, 11, 0.38);
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .rec-title) {
  color: #fcd34d;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .residual-chip) {
  background: #0d1729;
  border-color: rgba(245, 158, 11, 0.35);
  color: #e2e8f0;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .res-reason) {
  color: #94a3b8;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .empty-cluster-box),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .calm-alert-strip) {
  background: #111f36;
  border-color: #1d2f4d;
  color: #cbd5e1;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .empty-title),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .cluster-title),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-title),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .subhealth-title),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .member-host) {
  color: #f1f5f9;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .empty-sub),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .cluster-summary),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-detail),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .member-title) {
  color: #94a3b8;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .pattern-tag),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .stat-pill),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-cat-tag),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .rel-badge) {
  background: #182b49;
  color: #cbd5e1;
  border-color: #264069;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .stat-pill.is-indep),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sev-tag.is-critical),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-metric-badge.is-critical),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .rel-badge.concurrent_independent) {
  background: rgba(244, 63, 94, 0.18);
  color: #fda4af;
  border-color: rgba(244, 63, 94, 0.35);
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sev-tag.is-warning),
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-metric-badge.is-warning) {
  background: rgba(245, 158, 11, 0.18);
  color: #fcd34d;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .member-list) {
  border-top-color: #1d2f4d;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .member-row) {
  background: #0d1729;
  border-color: #1d2f4d;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .sh-btn) {
  background: #182b49;
  border-color: #29436b;
  color: #e2e8f0;
}
.monitor-cockpit.is-wallboard :deep(.incident-cluster-board .cluster-diagnose-btn) {
  background: #0284c7 !important;
  border-color: #38bdf8 !important;
  color: #ffffff !important;
}

/* 1080p 值班大屏紧凑排版优化 */
.monitor-cockpit.is-wallboard .cockpit-topbar {
  padding: 10px 16px;
}
.monitor-cockpit.is-wallboard .cockpit-subtitle {
  display: none;
}
.monitor-cockpit.is-wallboard .ledger-cell {
  padding: 10px 15px;
}
.monitor-cockpit.is-wallboard .cockpit-panel {
  padding: 11px 14px;
}
.monitor-cockpit.is-wallboard .incident-list {
  max-height: 256px;
}
.monitor-cockpit.is-wallboard .site-matrix-grid {
  max-height: 256px;
}
.monitor-cockpit.is-wallboard .cluster-trend-chart {
  height: 204px;
}

/* 顶部全局操控栏 */
.cockpit-topbar {
  position: relative;
  overflow: hidden;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  padding: 13px 18px;
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
  border-radius: 10px;
  transition: border-color 0.25s, box-shadow 0.25s;
}

.cockpit-topbar.is-alert-flash {
  border-color: var(--ck-crit);
  animation: topbarAlertFlash 0.9s ease-in-out 4;
}

@keyframes topbarAlertFlash {
  0%, 100% { box-shadow: 0 0 0 0 rgba(244, 63, 94, 0); }
  50% { box-shadow: 0 0 0 4px rgba(244, 63, 94, 0.28); }
}

.topbar-progress-track {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  background: transparent;
}
.topbar-progress-bar {
  height: 100%;
  background: var(--ck-accent);
  opacity: 0.55;
  transition: width 1s linear;
}
.topbar-progress-bar.is-loading {
  opacity: 0.95;
  transition: width 0.2s ease;
}

.topbar-identity {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.identity-beacon {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  background: var(--ck-ok-soft);
  flex: none;
}
.identity-beacon.is-warning { background: var(--ck-warn-soft); }
.identity-beacon.is-critical { background: var(--ck-crit-soft); }

.beacon-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--ck-ok);
  box-shadow: 0 0 0 4px rgba(16, 185, 129, 0.2);
}
.identity-beacon.is-warning .beacon-dot {
  background: var(--ck-warn);
  box-shadow: 0 0 0 4px rgba(245, 158, 11, 0.22);
}
.identity-beacon.is-critical .beacon-dot {
  background: var(--ck-crit);
  animation: beaconPulse 1.8s infinite;
}

@keyframes beaconPulse {
  0%, 100% { box-shadow: 0 0 0 3px rgba(220, 38, 38, 0.28); }
  50% { box-shadow: 0 0 0 8px rgba(220, 38, 38, 0.06); }
}

.identity-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.cockpit-title {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--ck-ink);
}

.scope-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 9px;
  border-radius: 5px;
  font-size: 12px;
  font-weight: 600;
  color: var(--ck-ink-sec);
  background: var(--ck-panel-subtle);
  border: 1px solid var(--ck-border);
}
.scope-chip.is-filtered {
  color: var(--ck-accent);
  background: var(--ck-accent-soft);
  border-color: transparent;
}

.scope-reset-link {
  padding: 2px 6px;
  border: none;
  background: none;
  color: var(--ck-accent);
  font-size: 12px;
  cursor: pointer;
}
.scope-reset-link:hover {
  text-decoration: underline;
}

.carousel-status-pill {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ck-ok);
  background: var(--ck-ok-soft);
  border: 1px solid rgba(16, 185, 129, 0.3);
}

.cockpit-subtitle {
  margin: 3px 0 0;
  font-size: 12.5px;
  color: var(--ck-ink-muted);
}

.topbar-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.wallboard-clock {
  padding: 5px 11px;
  border-radius: 6px;
  background: var(--ck-panel-subtle);
  border: 1px solid var(--ck-border);
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
  font-weight: 600;
  color: var(--ck-accent);
}

.cockpit-duty-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 10px;
  border-radius: 6px;
  border: 1px solid var(--ck-border);
  background: var(--ck-panel-subtle);
  color: var(--ck-ink-sec);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}
.cockpit-duty-toggle:hover {
  border-color: var(--ck-accent);
  color: var(--ck-ink);
}
.cockpit-duty-toggle.is-on {
  border-color: var(--ck-accent);
  background: var(--ck-accent-soft);
  color: var(--ck-accent);
  font-weight: 600;
}
.duty-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}

.cockpit-scope-select {
  width: 228px;
}

.cockpit-refresh-select {
  width: 108px;
}

.scope-option-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
}
.scope-opt-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
}
.scope-opt-dot.is-online { background: #10b981; }
.scope-opt-dot.is-offline { background: #ef4444; }
.scope-opt-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.scope-opt-count {
  color: #94a3b8;
  font-size: 12px;
}

.segmented-switch {
  display: inline-flex;
  padding: 3px;
  border-radius: 7px;
  background: var(--ck-panel-subtle);
  border: 1px solid var(--ck-border);
}
.segmented-switch.is-compact {
  padding: 2px;
}

.seg-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: none;
  border-radius: 5px;
  background: transparent;
  color: var(--ck-ink-sec);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s, color 0.15s;
}
.segmented-switch.is-compact .seg-btn {
  padding: 3px 8px;
  font-size: 12px;
}
.seg-btn:hover {
  color: var(--ck-ink);
}
.seg-btn.is-active {
  background: var(--ck-panel);
  color: var(--ck-accent);
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}
.monitor-cockpit.is-wallboard .seg-btn.is-active {
  background: #1a2d4c;
  color: #38bdf8;
}
.seg-btn.has-offline-alert:not(.is-active) {
  color: var(--ck-crit);
}
.tab-alert-count {
  font-style: normal;
  padding: 0 5px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
  line-height: 16px;
  color: #ffffff;
  background: var(--ck-crit);
}

/* 降级横幅 */
.cockpit-degraded-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 14px;
  border-radius: 8px;
  background: var(--ck-warn-soft);
  border: 1px solid rgba(217, 119, 6, 0.35);
  color: var(--ck-warn);
  font-size: 12.5px;
}
.banner-retry-btn {
  margin-left: auto;
  padding: 2px 10px;
  border-radius: 5px;
  border: 1px solid currentColor;
  background: transparent;
  color: inherit;
  font-size: 12px;
  cursor: pointer;
}

/* 第一层：5 格一体式脉冲台账（在 1200px+ 下始终保持完整单行 5 格，消除 3+2 残缺边框） */
.posture-ledger {
  display: grid;
  grid-template-columns: 1.24fr repeat(4, minmax(0, 1fr));
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
  border-radius: 10px;
  overflow: hidden;
}

.ledger-cell {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  padding: 13px 16px;
  border-right: 1px solid var(--ck-border);
  min-width: 0;
}
.ledger-cell:last-child {
  border-right: none;
}
.ledger-cell.is-clickable {
  cursor: pointer;
  transition: background-color 0.15s;
}
.ledger-cell.is-clickable:hover {
  background: var(--ck-panel-subtle);
}

.ledger-score-cell {
  flex-direction: row;
  align-items: center;
  justify-content: flex-start;
  gap: 12px;
  cursor: help;
}

.score-ring {
  width: 54px;
  height: 54px;
  flex: none;
  transform: rotate(-90deg);
}
.ring-track {
  fill: none;
  stroke: var(--ck-border);
  stroke-width: 5.5;
}
.ring-fill {
  fill: none;
  stroke: var(--ck-ok);
  stroke-width: 5.5;
  stroke-linecap: round;
  transition: stroke-dashoffset 0.4s ease;
}
.ring-fill.is-warning { stroke: var(--ck-warn); }
.ring-fill.is-critical { stroke: var(--ck-crit); }

.score-body {
  min-width: 0;
}

.score-readout {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 7px;
  margin: 2px 0;
}
.score-num {
  font-size: 26px;
  font-weight: 700;
  line-height: 1.1;
  color: var(--ck-ink);
}
.score-tag {
  padding: 2px 7px;
  border-radius: 4px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ck-ok);
  background: var(--ck-ok-soft);
  white-space: nowrap;
}
.score-tag.is-warning { color: var(--ck-warn); background: var(--ck-warn-soft); }
.score-tag.is-critical { color: var(--ck-crit); background: var(--ck-crit-soft); }

.cell-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}
.cell-caption {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ck-ink-sec);
  white-space: nowrap;
}
.cell-subtext {
  font-size: 11px;
  color: var(--ck-ink-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.cell-pill {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}
.cell-pill.is-ok { color: var(--ck-ok); background: var(--ck-ok-soft); }
.cell-pill.is-warn { color: var(--ck-warn); background: var(--ck-warn-soft); }
.cell-pill.is-danger { color: var(--ck-crit); background: var(--ck-crit-soft); }
.cell-pill.is-calm { color: var(--ck-ink-muted); background: var(--ck-panel-subtle); }

.cell-main-num {
  margin: 5px 0 4px;
  font-size: 24px;
  font-weight: 700;
  line-height: 1.15;
  color: var(--ck-ink);
}
.cell-main-num.is-danger-num { color: var(--ck-crit); }
.cell-main-num.is-warn-num { color: var(--ck-warn); }

.num-unit {
  margin-left: 3px;
  font-size: 12px;
  font-weight: 500;
  color: var(--ck-ink-muted);
}

.cell-breakdown {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 11.5px;
  color: var(--ck-ink-muted);
}
.bd-sep { opacity: 0.45; }
.bd-item.is-ok { color: var(--ck-ok); }
.bd-item.is-warn { color: var(--ck-warn); }
.bd-item.is-crit { color: var(--ck-crit); font-weight: 600; }

.bd-link {
  padding: 0 3px;
  margin: 0 -2px;
  border: none;
  border-radius: 4px;
  background: transparent;
  font-size: 11.5px;
  color: var(--ck-ink-muted);
  cursor: pointer;
  transition: background-color 0.15s;
}
.bd-link:hover {
  background: var(--ck-accent-soft);
  text-decoration: underline;
}
.bd-link.is-ok { color: var(--ck-ok); }
.bd-link.is-warn { color: var(--ck-warn); }
.bd-link.is-crit { color: var(--ck-crit); font-weight: 600; }

.deduction-popover .deduction-title {
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 6px;
}
.deduction-popover .deduction-list {
  margin: 0;
  padding-left: 16px;
  font-size: 12.5px;
  line-height: 1.6;
}

/* 第二层：主作战双栏 */
.cockpit-main-grid {
  display: grid;
  grid-template-columns: minmax(0, 7fr) minmax(0, 5fr);
  gap: 12px;
  align-items: start;
}

.cockpit-primary-col,
.cockpit-context-col {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.cockpit-panel {
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
  border-radius: 10px;
  padding: 13px 15px;
  min-width: 0;
}

.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 10px;
  margin-bottom: 10px;
}

.panel-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.panel-title {
  margin: 0;
  font-size: 14.5px;
  font-weight: 600;
  color: var(--ck-ink);
}

.panel-hint {
  font-size: 12px;
  color: var(--ck-ink-muted);
}

.panel-count-badge {
  display: inline-grid;
  place-items: center;
  min-width: 22px;
  height: 20px;
  padding: 0 6px;
  border-radius: 10px;
  font-size: 12px;
  font-weight: 700;
  color: var(--ck-ok);
  background: var(--ck-ok-soft);
}
.panel-count-badge.has-warn { color: var(--ck-warn); background: var(--ck-warn-soft); }
.panel-count-badge.has-crit { color: var(--ck-crit); background: var(--ck-crit-soft); }

/* 活跃故障作战台 */
.incident-toolbar-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.incident-filter-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.incident-batch-controls {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.filter-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 5px;
  border: 1px solid var(--ck-border);
  background: transparent;
  color: var(--ck-ink-sec);
  font-size: 11.5px;
  cursor: pointer;
}
.filter-pill em {
  font-style: normal;
  font-weight: 600;
  color: var(--ck-ink-muted);
}
.filter-pill.is-active {
  border-color: var(--ck-accent);
  background: var(--ck-accent-soft);
  color: var(--ck-accent);
  font-weight: 600;
}
.filter-pill.is-active em {
  color: var(--ck-accent);
}

.batch-ack-btn {
  padding: 3px 9px;
  border-radius: 5px;
  border: 1px solid rgba(217, 119, 6, 0.4);
  background: var(--ck-warn-soft);
  color: var(--ck-warn);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
}
.batch-ack-btn:hover:not(:disabled) {
  border-color: var(--ck-warn);
}
.batch-ack-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.cluster-board-host {
  padding-top: 2px;
}

.incident-list {
  display: flex;
  flex-direction: column;
  gap: 7px;
  max-height: 320px;
  overflow-y: auto;
  padding-right: 2px;
}

.incident-row {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 11px 9px 14px;
  border-radius: 8px;
  background: var(--ck-panel-subtle);
  border: 1px solid var(--ck-border);
  overflow: hidden;
}
.incident-row.is-acked {
  opacity: 0.74;
}

.incident-severity-bar {
  position: absolute;
  inset: 0 auto 0 0;
  width: 3.5px;
  background: var(--ck-warn);
}
.incident-row.is-critical .incident-severity-bar {
  background: var(--ck-crit);
}

.incident-main {
  flex: 1;
  min-width: 0;
}

.incident-top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.sev-badge {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 700;
  color: var(--ck-warn);
  background: var(--ck-warn-soft);
  flex: none;
}
.sev-badge.is-critical {
  color: var(--ck-crit);
  background: var(--ck-crit-soft);
}

.src-badge {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  color: var(--ck-ink-sec);
  border: 1px solid var(--ck-border);
  flex: none;
}

.incident-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--ck-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ack-badge {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  color: var(--ck-ink-muted);
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
}

.incident-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 3px;
  font-size: 12px;
  color: var(--ck-ink-muted);
}

.meta-mono {
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11.5px;
}

.meta-reading strong {
  color: var(--ck-ink);
  font-weight: 600;
}

.meta-summary {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 420px;
}

.incident-side {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 5px;
  flex: none;
}

.incident-duration {
  font-size: 11px;
  font-weight: 600;
  color: var(--ck-ink-sec);
}

.incident-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

.inc-act-btn {
  padding: 2px 7px;
  border-radius: 4px;
  border: 1px solid var(--ck-border);
  background: var(--ck-panel);
  color: var(--ck-ink-sec);
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: all 0.15s;
}
.inc-act-btn:hover {
  border-color: var(--ck-accent);
  color: var(--ck-accent);
}
.inc-act-btn.is-primary {
  color: var(--ck-accent);
  border-color: rgba(29, 78, 216, 0.28);
  background: var(--ck-accent-soft);
}
.inc-act-btn.is-ai {
  color: #7c3aed;
  border-color: rgba(124, 58, 237, 0.28);
  background: rgba(124, 58, 237, 0.08);
  font-weight: 600;
}
.monitor-cockpit.is-wallboard .inc-act-btn.is-ai {
  color: #c4b5fd;
  border-color: rgba(167, 139, 250, 0.35);
  background: rgba(139, 92, 246, 0.16);
}
.inc-act-btn.is-warn {
  color: var(--ck-warn);
  border-color: rgba(217, 119, 6, 0.35);
  background: var(--ck-warn-soft);
}

.nominal-empty-state {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 15px;
  border-radius: 8px;
  background: var(--ck-ok-soft);
  border: 1px solid rgba(16, 185, 129, 0.24);
}
.nominal-icon {
  font-size: 23px;
  color: var(--ck-ok);
  display: grid;
  place-items: center;
}
.nominal-headline {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ck-ink);
}
.nominal-desc {
  margin-top: 2px;
  font-size: 12px;
  color: var(--ck-ink-sec);
}

/* 热点榜与离线主机榜 */
.hotspot-tabs-switch {
  max-width: 100%;
  overflow-x: auto;
}

.hotspot-table {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.hotspot-row {
  display: grid;
  grid-template-columns: 24px minmax(150px, 1.45fr) 124px minmax(136px, 1.05fr) auto;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  border-radius: 7px;
  background: var(--ck-panel-subtle);
  border: 1px solid transparent;
  cursor: pointer;
  transition: border-color 0.15s, background-color 0.15s;
}
.hotspot-row:hover {
  border-color: var(--ck-border-strong);
}

.hotspot-row.is-offline-row {
  grid-template-columns: 24px minmax(160px, 1.3fr) minmax(150px, 1.3fr) auto;
  border-color: rgba(220, 38, 38, 0.22);
}

.hotspot-rank {
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border-radius: 5px;
  font-size: 12px;
  font-weight: 700;
  color: var(--ck-ink-muted);
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
}
.hotspot-rank.is-top {
  color: var(--ck-accent);
  border-color: var(--ck-accent);
}
.hotspot-rank.is-offline-rank {
  color: var(--ck-crit);
  border-color: rgba(220, 38, 38, 0.45);
  background: var(--ck-crit-soft);
}

.hotspot-host {
  min-width: 0;
}

.host-name-line {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.host-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ck-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.os-pill,
.zone-pill,
.role-pill {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10.5px;
  line-height: 18px;
  color: var(--ck-ink-sec);
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
  flex: none;
}

.role-pill {
  color: var(--ck-accent);
  background: var(--ck-accent-soft);
  border-color: transparent;
  font-weight: 600;
}

.host-alert-pill {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 11px;
  line-height: 18px;
  font-weight: 600;
  color: var(--ck-crit);
  background: var(--ck-crit-soft);
  flex: none;
}

.host-sub-line {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ck-ink-muted);
}

.host-group-text,
.host-parent-hint {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 磁盘最满挂载点读数格 */
.hotspot-mount-cell {
  display: flex;
  flex-direction: column;
  justify-content: center;
  min-width: 0;
  padding: 3px 7px;
  border-radius: 5px;
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
}
.mount-top-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
}
.mount-path {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ck-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.mount-ro-badge {
  padding: 0 4px;
  border-radius: 3px;
  font-size: 10px;
  font-weight: 700;
  color: var(--ck-crit);
  background: var(--ck-crit-soft);
  flex: none;
}
.mount-sub-usage {
  font-size: 10.5px;
  color: var(--ck-ink-muted);
}
.mount-fallback-label {
  font-size: 11px;
  color: var(--ck-ink-muted);
  text-align: center;
}

/* 离线主机状态格 */
.offline-status-col {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.offline-age-badge {
  align-self: flex-start;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11.5px;
  font-weight: 700;
  color: var(--ck-crit);
  background: var(--ck-crit-soft);
}
.offline-err-text {
  font-size: 11px;
  color: var(--ck-ink-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hotspot-spark {
  width: 108px;
  height: 28px;
}
.hotspot-spark svg {
  width: 100%;
  height: 100%;
  overflow: visible;
}
.spark-line {
  fill: none;
  stroke: var(--ck-accent);
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.spark-line.is-warning { stroke: var(--ck-warn); }
.spark-line.is-critical { stroke: var(--ck-crit); }

.spark-area {
  fill: rgba(37, 99, 235, 0.12);
}
.spark-area.is-warning { fill: rgba(217, 119, 6, 0.14); }
.spark-area.is-critical { fill: rgba(220, 38, 38, 0.16); }

.hotspot-meter {
  min-width: 0;
}

.meter-label-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 4px;
}
.meter-val {
  font-size: 13.5px;
  font-weight: 700;
  color: var(--ck-ink);
}
.meter-val.is-warning { color: var(--ck-warn); }
.meter-val.is-critical { color: var(--ck-crit); }

.meter-sec {
  font-size: 11px;
  color: var(--ck-ink-muted);
  white-space: nowrap;
}

.meter-bar-track {
  height: 5px;
  border-radius: 3px;
  background: var(--ck-border);
  overflow: hidden;
}

.meter-bar-fill {
  height: 100%;
  border-radius: 3px;
  background: var(--ck-accent);
  transition: width 0.3s ease;
}
.meter-bar-fill.is-warning { background: var(--ck-warn); }
.meter-bar-fill.is-critical { background: var(--ck-crit); }
.meter-bar-fill.is-online-bar { background: var(--ck-ok); }

.hotspot-ops {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 3px;
}
.op-icon-btn {
  padding: 4px 6px;
  font-size: 12px;
}

/* 站点网关健康矩阵 */
.site-matrix-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(226px, 1fr));
  gap: 10px;
  max-height: 344px;
  overflow-y: auto;
  padding-right: 2px;
}

.site-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--ck-panel-subtle);
  border: 1px solid var(--ck-border);
  transition: border-color 0.15s;
}
.site-card.is-offline {
  border-color: rgba(220, 38, 38, 0.45);
  background: var(--ck-crit-soft);
}
.site-card.is-focused {
  border-color: var(--ck-accent);
  box-shadow: 0 0 0 1px var(--ck-accent);
}

.site-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.site-name-group {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.site-lamp {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
}
.site-lamp.is-online { background: var(--ck-ok); }
.site-lamp.is-offline { background: var(--ck-crit); }
.site-lamp.is-muted { background: var(--ck-ink-muted); }

.site-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ck-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.site-ver {
  font-size: 11px;
  color: var(--ck-ink-muted);
}

.site-badges {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: none;
}

.site-alert-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 700;
  color: var(--ck-crit);
  background: var(--ck-crit-soft);
}

.site-pipeline-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11px;
  color: var(--ck-ink-muted);
  background: var(--ck-panel);
  border: 1px solid var(--ck-border);
}
.site-pipeline-tag.is-up,
.site-pipeline-tag.is-direct {
  color: var(--ck-ok);
  border-color: rgba(16, 185, 129, 0.3);
}
.site-pipeline-tag.is-down {
  color: var(--ck-crit);
  border-color: rgba(220, 38, 38, 0.35);
}

.site-meta-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px;
  font-size: 11.5px;
  color: var(--ck-ink-muted);
}

.self-host-btn {
  padding: 0;
  border: none;
  background: none;
  color: var(--ck-accent);
  font-size: 11.5px;
  cursor: pointer;
}
.self-host-btn:hover {
  text-decoration: underline;
}

.agent-bar-labels {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 4px;
  font-size: 12px;
  color: var(--ck-ink-sec);
}
.offline-text { color: var(--ck-crit); font-weight: 600; }
.healthy-text { color: var(--ck-ok); }

.site-card-footer {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 10px;
  padding-top: 6px;
  border-top: 1px dashed var(--ck-border);
}

.site-link-btn {
  padding: 0;
  border: none;
  background: none;
  color: var(--ck-accent);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.site-link-btn.is-ai-link {
  color: #7c3aed;
  font-weight: 600;
}
.monitor-cockpit.is-wallboard .site-link-btn.is-ai-link {
  color: #c4b5fd;
}
.site-link-btn:hover {
  text-decoration: underline;
}

/* 集群趋势图 */
.cluster-trend-chart {
  width: 100%;
  height: 228px;
}

.panel-empty-hint {
  padding: 24px 12px;
  text-align: center;
  font-size: 12.5px;
  color: var(--ck-ink-muted);
  background: var(--ck-panel-subtle);
  border-radius: 8px;
}
.trend-empty {
  height: 176px;
  display: grid;
  place-items: center;
}

/* 第三层：跨域基础设施 5 宫格（与顶部 5 格脉冲台账视觉对称） */
.domain-vitals-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 12px;
}

.domain-card {
  display: flex;
  flex-direction: column;
}

.dual-jump-btns {
  display: flex;
  gap: 6px;
}

.domain-jump-btn {
  padding: 2px 7px;
  border-radius: 5px;
  border: 1px solid var(--ck-border);
  background: var(--ck-panel-subtle);
  color: var(--ck-ink-sec);
  font-size: 11.5px;
  cursor: pointer;
  white-space: nowrap;
}
.domain-jump-btn:hover {
  color: var(--ck-accent);
  border-color: var(--ck-accent);
}

.domain-stat-strip {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 6px;
  padding: 8px 9px;
  border-radius: 7px;
  background: var(--ck-panel-subtle);
  margin-bottom: 9px;
}

.d-stat {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.d-label {
  font-size: 11px;
  color: var(--ck-ink-muted);
  white-space: nowrap;
}
.d-val {
  font-size: 15.5px;
  font-weight: 700;
  color: var(--ck-ink);
  white-space: nowrap;
}
.d-val.is-ok { color: var(--ck-ok); }
.d-val.is-warn { color: var(--ck-warn); }
.d-val.is-crit { color: var(--ck-crit); }

.domain-mini-list {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.mini-row {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 3px 5px;
  margin: 0 -5px;
  border-radius: 5px;
  font-size: 12px;
  min-width: 0;
}
.mini-row.is-clickable-row {
  cursor: pointer;
  transition: background-color 0.15s;
}
.mini-row.is-clickable-row:hover {
  background: var(--ck-panel-subtle);
}
.mini-row.is-clickable-row:hover .mini-name {
  color: var(--ck-accent);
}

.mini-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 600;
  flex: none;
  color: var(--ck-ink-sec);
  background: var(--ck-panel-subtle);
}
.mini-tag.is-ok { color: var(--ck-ok); background: var(--ck-ok-soft); }
.mini-tag.is-warn { color: var(--ck-warn); background: var(--ck-warn-soft); }
.mini-tag.is-crit { color: var(--ck-crit); background: var(--ck-crit-soft); }
.mini-tag.is-calm { color: var(--ck-ink-muted); }

.mini-name {
  flex: 1;
  color: var(--ck-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: color 0.15s;
}

.mini-right {
  flex: none;
  color: var(--ck-ink-muted);
  font-size: 11px;
}

.domain-muted-box {
  flex: 1;
  display: grid;
  place-items: center;
  padding: 16px 10px;
  border-radius: 7px;
  background: var(--ck-panel-subtle);
  color: var(--ck-ink-muted);
  font-size: 12px;
  text-align: center;
}

/* 抽屉详情样式（兼容日间与值班深色模式） */
.cockpit-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.drawer-host-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px 16px;
  border-radius: 8px;
  background: var(--el-fill-color-lighter, #f8fafc);
  border: 1px solid var(--el-border-color-light, #e2e8f0);
}

.drawer-host-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 16px;
  font-weight: 600;
  color: var(--el-text-color-primary, #0f172a);
}

.drawer-host-sub {
  display: flex;
  flex-wrap: wrap;
  gap: 14px;
  margin-top: 4px;
  font-size: 12.5px;
  color: var(--el-text-color-secondary, #64748b);
}

.drawer-host-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.drawer-block {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.drawer-block-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--el-text-color-primary, #0f172a);
}

/* 响应式适配：1200px–1540px 保持 5 格紧凑单行，彻底消除 3+2 残缺空洞 */
@media (max-width: 1540px) {
  .ledger-cell {
    padding: 11px 12px;
  }
  .score-ring {
    width: 46px;
    height: 46px;
  }
  .score-num,
  .cell-main-num {
    font-size: 21px;
  }
  .domain-vitals-grid {
    grid-template-columns: repeat(auto-fit, minmax(255px, 1fr));
  }
}

@media (max-width: 1200px) {
  .posture-ledger {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .ledger-score-cell {
    grid-column: 1 / -1;
    border-right: none;
  }
  .ledger-cell {
    border-bottom: 1px solid var(--ck-border);
  }
  .cockpit-main-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 768px) {
  .posture-ledger {
    grid-template-columns: 1fr;
  }
  .ledger-cell {
    border-right: none;
  }
  .hotspot-row,
  .hotspot-row.is-offline-row {
    grid-template-columns: 22px 1fr auto;
  }
  .hotspot-spark,
  .hotspot-mount-cell {
    display: none;
  }
  .hotspot-meter,
  .offline-status-col {
    grid-column: 2 / -1;
  }
  .domain-vitals-grid {
    grid-template-columns: 1fr;
  }
  .cockpit-scope-select {
    width: 100%;
  }
}
</style>

<style>
/* 仅针对监控大盘值班大屏模式 append-to-body 浮层与抽屉的深色适配 */
.cockpit-dark-popper.el-popper {
  --el-bg-color-overlay: #0f1b31;
  --el-fill-color-light: #182b49;
  --el-text-color-regular: #cbd5e1;
  --el-text-color-primary: #f1f5f9;
  --el-border-color-light: #1e3354;
  background: #0f1b31 !important;
  border-color: #1e3354 !important;
  color: #e2e8f0 !important;
}
.cockpit-dark-popper.el-popper .el-popper__arrow::before {
  background: #0f1b31 !important;
  border-color: #1e3354 !important;
}
.cockpit-dark-popper .el-select-dropdown__item {
  color: #cbd5e1 !important;
}
.cockpit-dark-popper .el-select-dropdown__item.is-hovering,
.cockpit-dark-popper .el-select-dropdown__item:hover {
  background-color: #182b49 !important;
}
.cockpit-dark-popper .el-select-dropdown__item.is-selected {
  color: #38bdf8 !important;
  font-weight: 600;
}
.cockpit-dark-popper .el-select-group__title {
  color: #64748b !important;
}

.cockpit-dark-drawer.el-drawer {
  --el-bg-color: #0d1729;
  --el-bg-color-overlay: #111f36;
  --el-fill-color-blank: #111f36;
  --el-fill-color-light: #162844;
  --el-fill-color-lighter: #111f36;
  --el-text-color-primary: #f1f5f9;
  --el-text-color-regular: #cbd5e1;
  --el-text-color-secondary: #94a3b8;
  --el-border-color: #1d2f4d;
  --el-border-color-light: #1d2f4d;
  --el-border-color-lighter: #182842;
  background-color: #0d1729 !important;
  color: #f1f5f9 !important;
}
.cockpit-dark-drawer .el-drawer__header {
  color: #f1f5f9 !important;
  border-bottom: 1px solid #1d2f4d;
  margin-bottom: 0;
  padding-bottom: 14px;
}
.cockpit-dark-drawer .el-drawer__title {
  color: #f1f5f9 !important;
  font-weight: 600;
}
</style>
