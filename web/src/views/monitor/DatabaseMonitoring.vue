<template>
  <div class="middleware-monitor-root">
    <!-- 模式二：单实例专属深度监控与诊断工作台（保留完整路由 query 兼容） -->
    <MiddlewareDiagnosisWorkbench
      v-if="instanceId"
      :instance-id="instanceId"
      :instances="rows"
      :ui-permissions="uiPermissions"
      @back="clearSelectedInstance"
      @select-instance="openInstanceDiagnosis($event)"
      @open-host="openHostDetailDrawer"
      @refresh-list="load(true)"
    />

    <!-- 模式一：全局多类中间件监控态势台 -->
    <main v-else class="mw-fleet-console">
      <!-- 1. 顶部操作头 -->
      <header class="mw-console-header">
        <div class="header-identity">
          <div class="header-icon-box" aria-hidden="true">
            <el-icon><DataLine /></el-icon>
          </div>
          <div class="header-titles">
            <h1>中间件监控</h1>
            <p>统一观测关系型数据库、Redis 缓存、搜索引擎与消息队列的实时吞吐、水位、复制拓扑与宿主机负载</p>
          </div>
        </div>

        <div class="header-actions">
          <button
            type="button"
            class="sync-status-pill"
            :class="{ 'is-paused': !autoRefresh }"
            :title="autoRefresh ? '每 30 秒自动同步一次，点击可暂停自动刷新' : '自动同步已暂停，点击恢复 30 秒轮询'"
            @click="toggleAutoRefresh"
          >
            <span class="sync-dot" />
            <span>{{ autoRefresh ? '30s 自动同步' : '已暂停同步' }}</span>
            <span v-if="lastSyncedText" class="sync-clock">{{ lastSyncedText }}</span>
          </button>

          <el-button
            v-if="uiPermissions.tabInstances !== false"
            size="default"
            plain
            @click="router.push('/asset/databases')"
          >
            中间件资产配置
          </el-button>

          <el-button
            type="primary"
            :icon="Refresh"
            :loading="loading"
            @click="load(false)"
          >
            刷新态势
          </el-button>
        </div>
      </header>

      <!-- 2. 5 宫格中间件全景遥测账本（点击即可快速聚焦过滤） -->
      <section class="mw-ledger-grid" aria-label="中间件监控全局遥测汇总">
        <button
          type="button"
          class="ledger-cell"
          :class="{ 'is-selected': categoryFilter === 'all' && healthFilter === 'all' }"
          @click="resetFilters"
        >
          <div class="ledger-head">
            <span class="ledger-label">纳管中间件总量</span>
            <span class="ledger-pill is-neutral">全栈纳管</span>
          </div>
          <div class="ledger-main">
            <strong class="ledger-value">{{ fleetSummary.totalManaged }}</strong>
            <span class="ledger-unit">个对象</span>
          </div>
          <div class="ledger-foot">
            正常 <b class="txt-ok">{{ fleetSummary.healthyCount }}</b> · 实例 {{ activeInstanceCount }} / 拨测探针 {{ middlewareProbes.length }}
          </div>
        </button>

        <button
          type="button"
          class="ledger-cell"
          :class="{
            'is-alert': fleetSummary.attentionCount > 0,
            'is-selected': healthFilter === 'attention',
          }"
          @click="toggleHealthFilter('attention')"
        >
          <div class="ledger-head">
            <span class="ledger-label">异常与亚健康预警</span>
            <span
              class="ledger-pill"
              :class="fleetSummary.criticalCount > 0 ? 'is-crit' : fleetSummary.warningCount > 0 ? 'is-warn' : 'is-ok'"
            >
              {{ fleetSummary.attentionCount > 0 ? '需优先处置' : '全部平稳' }}
            </span>
          </div>
          <div class="ledger-main">
            <strong
              class="ledger-value"
              :class="{ 'txt-crit': fleetSummary.criticalCount > 0, 'txt-warn': !fleetSummary.criticalCount && fleetSummary.warningCount > 0 }"
            >
              {{ fleetSummary.attentionCount }}
            </strong>
            <span class="ledger-unit">项关注</span>
          </div>
          <div class="ledger-foot">
            严重异常 <b :class="{ 'txt-crit': fleetSummary.criticalCount > 0 }">{{ fleetSummary.criticalCount }}</b> · 亚健康预警 <b :class="{ 'txt-warn': fleetSummary.warningCount > 0 }">{{ fleetSummary.warningCount }}</b>
          </div>
        </button>

        <button
          type="button"
          class="ledger-cell"
          :class="{ 'is-selected': healthFilter === 'unconfigured' }"
          @click="fleetSummary.unconfiguredCount > 0 ? toggleHealthFilter('unconfigured') : resetFilters()"
        >
          <div class="ledger-head">
            <span class="ledger-label">实时总吞吐速率</span>
            <span class="ledger-pill" :class="fleetSummary.unconfiguredCount > 0 ? 'is-warn' : 'is-ok'">
              {{ fleetSummary.unconfiguredCount > 0 ? `${fleetSummary.unconfiguredCount} 台待启用` : '采样运行中' }}
            </span>
          </div>
          <div class="ledger-main">
            <strong class="ledger-value">{{ formatRate(fleetSummary.totalThroughputPS) }}</strong>
            <span class="ledger-unit">ops/s</span>
          </div>
          <div class="ledger-foot">
            汇总 QPS / TPS / OPS · 活跃采样 {{ sampledThroughputCount }} 台
          </div>
        </button>

        <button
          type="button"
          class="ledger-cell"
          :class="{ 'is-alert': fleetSummary.topologyIssue > 0 }"
          @click="fleetSummary.topologyIssue > 0 ? toggleHealthFilter('attention') : resetFilters()"
        >
          <div class="ledger-head">
            <span class="ledger-label">复制与集群分片</span>
            <span class="ledger-pill" :class="fleetSummary.topologyIssue > 0 ? 'is-warn' : 'is-ok'">
              {{ fleetSummary.topologyIssue > 0 ? `${fleetSummary.topologyIssue} 个集群告警` : '拓扑一致' }}
            </span>
          </div>
          <div class="ledger-main">
            <strong class="ledger-value">
              {{ fleetSummary.topologyHealthy }}<small>/{{ fleetSummary.topologyTotal }}</small>
            </strong>
            <span class="ledger-unit">健康</span>
          </div>
          <div class="ledger-foot">
            覆盖主从复制延迟与 Elasticsearch 分片就绪度
          </div>
        </button>

        <button
          type="button"
          class="ledger-cell"
          :class="{
            'is-alert': fleetSummary.probeAbnormal > 0,
            'is-selected': categoryFilter === 'probes',
          }"
          @click="toggleCategoryFilter('probes')"
        >
          <div class="ledger-head">
            <span class="ledger-label">消息队列与服务探针</span>
            <span class="ledger-pill" :class="fleetSummary.probeAbnormal > 0 ? 'is-crit' : 'is-ok'">
              {{ fleetSummary.probeAbnormal > 0 ? `${fleetSummary.probeAbnormal} 个中断` : '拨测正常' }}
            </span>
          </div>
          <div class="ledger-main">
            <strong class="ledger-value">
              {{ fleetSummary.probeNormal }}<small>/{{ fleetSummary.probeEnabled }}</small>
            </strong>
            <span class="ledger-unit">在线</span>
          </div>
          <div class="ledger-foot">
            RabbitMQ / 队列积压 / Kafka / MQTT 服务探针
          </div>
        </button>
      </section>

      <!-- 3. 分类导航条 + 多维过滤栏 + 双视图切换器 -->
      <section class="mw-toolbar-card" aria-label="中间件分类与筛选工具栏">
        <div class="toolbar-top">
          <div class="category-rail" role="tablist" aria-label="中间件分类">
            <button
              v-for="cat in categoryTabs"
              :key="cat.key"
              type="button"
              role="tab"
              class="cat-tab"
              :class="{ 'is-active': categoryFilter === cat.key }"
              :aria-selected="categoryFilter === cat.key"
              @click="categoryFilter = cat.key"
            >
              <span>{{ cat.label }}</span>
              <span class="cat-badge">{{ cat.count }}</span>
            </button>
          </div>

          <div class="toolbar-right-switches">
            <div class="health-seg" role="group" aria-label="健康状态过滤">
              <button
                v-for="hf in healthFilterTabs"
                :key="hf.key"
                type="button"
                class="seg-pill"
                :class="{ 'is-active': healthFilter === hf.key, 'has-issue': hf.key === 'attention' && fleetSummary.attentionCount > 0 }"
                @click="healthFilter = hf.key"
              >
                {{ hf.label }}
              </button>
            </div>

            <div v-if="categoryFilter !== 'probes'" class="view-mode-seg" role="group" aria-label="展示视图模式">
              <button
                type="button"
                class="seg-pill"
                :class="{ 'is-active': viewMode === 'grid' }"
                @click="setViewMode('grid')"
              >
                <el-icon><Grid /></el-icon>
                <span>指标卡片</span>
              </button>
              <button
                type="button"
                class="seg-pill"
                :class="{ 'is-active': viewMode === 'table' }"
                @click="setViewMode('table')"
              >
                <el-icon><Operation /></el-icon>
                <span>对比表格</span>
              </button>
            </div>
          </div>
        </div>

        <div class="toolbar-filters">
          <el-input
            v-model="keyword"
            class="filter-search"
            clearable
            :prefix-icon="Search"
            placeholder="搜索实例名称、IP:端口、业务系统、关联宿主机或消息队列探针..."
          />

          <el-select
            v-if="categoryFilter !== 'probes' && engineOptions.length > 1"
            v-model="engineFilter"
            class="filter-select"
            clearable
            placeholder="全部引擎类型"
          >
            <el-option
              v-for="[val, label] in engineOptions"
              :key="val"
              :value="val"
              :label="label"
            />
          </el-select>

          <el-select
            v-if="categoryFilter !== 'probes' && environmentOptions.length > 0"
            v-model="environmentFilter"
            class="filter-select"
            clearable
            placeholder="全部所属环境"
          >
            <el-option
              v-for="env in environmentOptions"
              :key="env"
              :value="env"
              :label="environmentName(env)"
            />
          </el-select>

          <el-button
            v-if="hasActiveFilter"
            text
            type="primary"
            @click="resetFilters"
          >
            清空筛选
          </el-button>
        </div>
      </section>

      <el-alert
        v-if="error"
        :title="error"
        type="error"
        :closable="false"
        show-icon
      />

      <!-- 4A. 数据、缓存与搜索中间件区域 -->
      <section
        v-if="categoryFilter !== 'probes'"
        v-loading="loading && rows.length === 0"
        class="mw-fleet-section"
        aria-labelledby="mw-instances-heading"
      >
        <div class="section-bar">
          <div class="section-title-group">
            <h2 id="mw-instances-heading">数据、缓存与搜索实例</h2>
            <span class="section-count">{{ visibleRows.length }} / {{ rows.length }}</span>
          </div>
          <span class="section-hint">点击任意实例进入专属深度监控工作台（会话 / 慢日志 / 容量 / 分片 / 拓扑）</span>
        </div>

        <el-empty
          v-if="!loading && visibleRows.length === 0"
          :description="rows.length ? '当前筛选条件下没有匹配的中间件实例' : '暂未纳管数据库、缓存或搜索引擎实例'"
          :image-size="76"
        />

        <!-- 视图一：黄金指标卡片矩阵 -->
        <div v-else-if="viewMode === 'grid'" class="mw-card-grid">
          <article
            v-for="row in visibleRows"
            :key="row.id"
            class="mw-instance-card"
            :class="`is-${resolveInstanceHealthLevel(row)}`"
          >
            <div class="card-top">
              <div class="card-identity">
                <span class="engine-badge" :class="`is-${row.engine}`">
                  {{ shortEngineLabel(row) }}
                </span>
                <button
                  type="button"
                  class="card-name-btn"
                  :title="`${row.name} (${row.endpoint})`"
                  @click="openInstanceDiagnosis(row.id)"
                >
                  {{ row.name }}
                </button>
                <span v-if="row.version" class="meta-tag">v{{ row.version }}</span>
                <span v-if="row.roleText" class="role-tag" :class="roleToneClass(row)">
                  {{ row.roleText }}
                </span>
              </div>

              <span class="health-pill" :class="`is-${resolveInstanceHealthLevel(row)}`">
                {{ row.healthText || databaseCollectionStatusText[row.status] || row.status }}
              </span>
            </div>

            <div class="card-submeta">
              <span class="mono-endpoint">{{ row.endpoint }}</span>
              <span v-if="row.environment" class="env-chip">{{ environmentName(row.environment) }}</span>
              <span v-if="row.businessSystem" class="biz-chip">{{ row.businessSystem }}</span>
              <span v-if="collectorBadgeText(row)" class="collector-chip">{{ collectorBadgeText(row) }}</span>
            </div>

            <!-- 亚健康 / 告警原因显式提示条 -->
            <div
              v-if="row.riskReasons?.length"
              class="card-risk-strip"
              :class="`is-${resolveInstanceHealthLevel(row)}`"
            >
              <span
                v-for="(reason, rIdx) in row.riskReasons.slice(0, 2)"
                :key="rIdx"
                class="risk-item"
              >
                {{ reason }}
              </span>
            </div>

            <!-- 引擎自适应饱和度进度条 -->
            <div class="saturation-box">
              <template v-if="saturationMeta(row).configured">
                <div class="sat-header">
                  <span class="sat-label">{{ saturationMeta(row).label }}</span>
                  <span class="sat-reading mono-num">{{ saturationMeta(row).reading }}</span>
                </div>
                <div class="sat-track">
                  <div
                    class="sat-fill"
                    :class="saturationMeta(row).tone"
                    :style="{ width: `${saturationMeta(row).percent}%` }"
                  />
                </div>
              </template>
              <template v-else>
                <div class="sat-unconfigured">
                  <span>{{ saturationMeta(row).placeholder }}</span>
                  <button
                    v-if="canOneClickEnable(row)"
                    type="button"
                    class="inline-enable-link"
                    :disabled="enablingIds.has(row.id)"
                    @click="enableInstanceCollection(row)"
                  >
                    {{ enablingIds.has(row.id) ? '正在启用...' : '一键开启 30s 趋势采集' }}
                  </button>
                </div>
              </template>
            </div>

            <!-- 4 格引擎专属黄金指标 -->
            <div class="vitals-grid">
              <div
                v-for="vital in buildCardVitals(row)"
                :key="vital.label"
                class="vital-cell"
              >
                <span class="vital-label">{{ vital.label }}</span>
                <strong class="vital-val" :class="vital.tone">{{ vital.value }}</strong>
                <span v-if="vital.sub" class="vital-sub">{{ vital.sub }}</span>
              </div>
            </div>

            <!-- 卡片底栏：关联宿主机穿透芯片 + 快捷动作 -->
            <div class="card-footer">
              <div class="footer-left">
                <button
                  v-if="row.host"
                  type="button"
                  class="host-link-chip"
                  :class="`is-${row.host.healthStatus}`"
                  :title="`点击查看宿主机 ${row.host.name} (${row.host.ip}) 实时 CPU/内存/磁盘 IO 曲线`"
                  @click="openHostDetailDrawer(row.host.hostId)"
                >
                  <span class="host-dot" />
                  <span class="host-name">{{ row.host.name }}</span>
                  <span class="host-load mono-num">
                    CPU {{ formatNum(row.host.cpuUsage, 0) }}% · 存 {{ formatNum(row.host.memoryUsage, 0) }}%
                  </span>
                </button>
                <span v-else class="sample-stamp">
                  {{ row.lastSuccessAt ? `采样 ${sampleTime(row.lastSuccessAt)}` : '尚无近期采样' }}
                </span>
              </div>

              <div class="footer-actions">
                <el-button
                  v-if="canOneClickEnable(row)"
                  size="small"
                  type="primary"
                  :loading="enablingIds.has(row.id)"
                  @click="enableInstanceCollection(row)"
                >
                  启用采集
                </el-button>

                <el-button
                  size="small"
                  type="primary"
                  plain
                  @click="openInstanceDiagnosis(row.id)"
                >
                  深度诊断
                </el-button>

                <el-button
                  v-if="isSearchEngine(row)"
                  size="small"
                  plain
                  @click="openInstanceDiagnosis(row.id, 'shards')"
                >
                  分片
                </el-button>
                <el-button
                  v-else-if="canQuickOpenTopology(row)"
                  size="small"
                  plain
                  @click="openInstanceDiagnosis(row.id, 'topology')"
                >
                  拓扑
                </el-button>

                <el-button
                  size="small"
                  plain
                  title="唤醒 AI 联合研判抽屉分析该中间件与关联宿主机"
                  @click="openInstanceAIOps(row)"
                >
                  AI
                </el-button>
              </div>
            </div>
          </article>
        </div>

        <!-- 视图二：高密度横向对比表 -->
        <div v-else class="mw-table-card">
          <el-table
            :data="visibleRows"
            row-key="id"
            size="default"
            stripe
            class="mw-compare-table"
          >
            <el-table-column label="中间件实例" min-width="235" fixed="left">
              <template #default="{ row }">
                <div class="tbl-inst-cell">
                  <div class="tbl-inst-top">
                    <span class="engine-badge is-compact" :class="`is-${row.engine}`">
                      {{ shortEngineLabel(row) }}
                    </span>
                    <button
                      type="button"
                      class="card-name-btn"
                      @click="openInstanceDiagnosis(row.id)"
                    >
                      {{ row.name }}
                    </button>
                    <span v-if="row.roleText" class="role-tag" :class="roleToneClass(row)">
                      {{ row.roleText }}
                    </span>
                  </div>
                  <div class="tbl-inst-sub">
                    <span class="mono-endpoint">{{ row.endpoint }}</span>
                    <span v-if="row.environment" class="env-chip">{{ environmentName(row.environment) }}</span>
                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="健康态势与风险" min-width="205">
              <template #default="{ row }">
                <div class="tbl-health-cell">
                  <span class="health-pill" :class="`is-${resolveInstanceHealthLevel(row)}`">
                    {{ row.healthText || databaseCollectionStatusText[row.status] || row.status }}
                  </span>
                  <span v-if="row.riskReasons?.length" class="tbl-risk-text" :title="row.riskReasons.join('；')">
                    {{ row.riskReasons[0] }}
                  </span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="连接 / 内存 / 分片水位" min-width="195">
              <template #default="{ row }">
                <template v-if="saturationMeta(row).configured">
                  <div class="tbl-sat-cell">
                    <div class="sat-header">
                      <span class="sat-label">{{ saturationMeta(row).shortLabel }}</span>
                      <span class="sat-reading mono-num">{{ saturationMeta(row).reading }}</span>
                    </div>
                    <div class="sat-track">
                      <div
                        class="sat-fill"
                        :class="saturationMeta(row).tone"
                        :style="{ width: `${saturationMeta(row).percent}%` }"
                      />
                    </div>
                  </div>
                </template>
                <span v-else class="muted-cell">{{ saturationMeta(row).placeholder }}</span>
              </template>
            </el-table-column>

            <el-table-column label="实时吞吐" width="135" align="right">
              <template #default="{ row }">
                <strong v-if="row.metrics?.throughputPerSecond !== undefined" class="mono-num">
                  {{ formatRate(row.metrics.throughputPerSecond) }}
                  <small class="unit-muted">{{ row.metrics.throughputUnit || 'ops/s' }}</small>
                </strong>
                <span v-else class="muted-cell">—</span>
              </template>
            </el-table-column>

            <el-table-column label="命中率 / 核心负载" min-width="165">
              <template #default="{ row }">
                <span class="mono-num">{{ primaryWorkloadSummary(row) }}</span>
              </template>
            </el-table-column>

            <el-table-column label="探活延迟 / 容量" width="150" align="right">
              <template #default="{ row }">
                <div class="tbl-cap-cell mono-num">
                  <span>{{ row.metrics?.latencyMs !== undefined ? `${formatNum(row.metrics.latencyMs, 1)} ms` : '—' }}</span>
                  <small class="muted-cell">{{ row.capacitySizeText || (row.metrics?.usedMemoryBytes ? formatBytesCompact(row.metrics.usedMemoryBytes) : '—') }}</small>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="关联宿主机" min-width="185">
              <template #default="{ row }">
                <button
                  v-if="row.host"
                  type="button"
                  class="host-link-chip"
                  :class="`is-${row.host.healthStatus}`"
                  @click="openHostDetailDrawer(row.host.hostId)"
                >
                  <span class="host-dot" />
                  <span class="host-name">{{ row.host.name }}</span>
                  <span class="host-load mono-num">{{ formatNum(row.host.cpuUsage, 0) }}% / {{ formatNum(row.host.memoryUsage, 0) }}%</span>
                </button>
                <span v-else class="muted-cell">—</span>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="215" fixed="right" align="right">
              <template #default="{ row }">
                <el-button
                  v-if="canOneClickEnable(row)"
                  size="small"
                  type="primary"
                  link
                  :loading="enablingIds.has(row.id)"
                  @click="enableInstanceCollection(row)"
                >
                  启用采集
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  link
                  @click="openInstanceDiagnosis(row.id)"
                >
                  深度诊断
                </el-button>
                <el-button
                  v-if="isSearchEngine(row)"
                  size="small"
                  type="primary"
                  link
                  @click="openInstanceDiagnosis(row.id, 'shards')"
                >
                  分片
                </el-button>
                <el-button
                  v-else-if="canQuickOpenTopology(row)"
                  size="small"
                  type="primary"
                  link
                  @click="openInstanceDiagnosis(row.id, 'topology')"
                >
                  拓扑
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  link
                  @click="openInstanceAIOps(row)"
                >
                  AI 研判
                </el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </section>

      <!-- 4B. 消息队列与中间件服务拨测区域（聚合 RabbitMQ / 队列积压 / Kafka / MQTT / MongoDB / gRPC 等） -->
      <section
        v-if="showProbesSection"
        class="mw-fleet-section"
        aria-labelledby="mw-probes-heading"
      >
        <div class="section-bar">
          <div class="section-title-group">
            <h2 id="mw-probes-heading">消息队列与中间件服务拨测</h2>
            <span class="section-count">{{ visibleProbes.length }}</span>
          </div>
          <div class="section-actions">
            <span class="section-hint">实时汇聚 RabbitMQ 节点与队列积压、Kafka、MQTT、MongoDB 等主动探针</span>
            <el-button
              v-if="availabilityAuthorized"
              size="small"
              plain
              @click="router.push('/monitor/domain')"
            >
              管理拨测任务
            </el-button>
          </div>
        </div>

        <el-empty
          v-if="visibleProbes.length === 0"
          :description="middlewareProbes.length ? '当前筛选条件下没有匹配的消息/中间件探针' : '暂未配置 RabbitMQ、Kafka、MQTT 等消息中间件拨测探针'"
          :image-size="68"
        >
          <el-button
            v-if="availabilityAuthorized && middlewareProbes.length === 0"
            size="small"
            type="primary"
            plain
            @click="router.push('/monitor/domain')"
          >
            前往配置中间件拨测
          </el-button>
        </el-empty>

        <div v-else class="mw-probe-grid">
          <article
            v-for="probe in visibleProbes"
            :key="probe.id"
            class="mw-probe-card"
            :class="`is-${probeTone(probe)}`"
          >
            <div class="probe-top">
              <div class="probe-title-wrap">
                <span class="probe-type-pill">
                  {{ middlewareProbeTypeLabel[probe.type] || probe.type }}
                </span>
                <strong class="probe-name" :title="probe.name">{{ probe.name }}</strong>
              </div>
              <span class="health-pill" :class="`is-${probeTone(probe)}`">
                {{ probeStatusLabel(probe) }}
              </span>
            </div>

            <div class="probe-target-row">
              <span class="mono-endpoint">{{ probe.target }}</span>
              <span v-if="probe.options?.queue" class="meta-tag">队列 {{ probe.options.queue }}</span>
              <span v-else-if="probe.options?.topic" class="meta-tag">Topic {{ probe.options.topic }}</span>
              <span v-if="probe.location" class="collector-chip">{{ probe.location }}</span>
            </div>

            <div class="probe-metrics-strip">
              <div class="p-metric">
                <span class="vital-label">响应耗时</span>
                <strong class="vital-val mono-num">
                  {{ probe.responseTime !== null && probe.responseTime !== undefined ? `${formatNum(probe.responseTime, 0)} ms` : '—' }}
                </strong>
              </div>
              <div class="p-metric">
                <span class="vital-label">24h 可用率</span>
                <strong
                  class="vital-val mono-num"
                  :class="probe.stats?.uptime !== null && probe.stats?.uptime < 99 ? 'txt-warn' : 'txt-ok'"
                >
                  {{ probe.stats?.uptime !== null && probe.stats?.uptime !== undefined ? `${formatNum(probe.stats.uptime, 2)}%` : '—' }}
                </strong>
              </div>
              <div class="p-metric is-wide">
                <span class="vital-label">最近观测状态</span>
                <strong class="vital-val is-ellipsis" :title="probe.observed || probe.message || '拨测通过'">
                  {{ probe.observed || probe.message || '拨测正常' }}
                </strong>
              </div>
            </div>

            <!-- 24 桶可用性迷你心电条 -->
            <div v-if="probe.bars?.length" class="probe-spark-bars" aria-label="近期拨测可用性序列">
              <span
                v-for="(bar, bIdx) in probe.bars.slice(-28)"
                :key="bIdx"
                class="spark-bucket"
                :class="bucketClass(bar.status)"
                :title="`${bar.start} ~ ${bar.end} · ${bar.status}${bar.responseTime != null ? ` (${Math.round(bar.responseTime)}ms)` : ''}`"
              />
            </div>

            <div class="probe-footer">
              <span class="sample-stamp">
                {{ probe.lastCheck ? `检测于 ${sampleTime(probe.lastCheck)}` : `间隔 ${probe.interval}s` }}
              </span>
              <div class="footer-actions">
                <el-button
                  size="small"
                  plain
                  :loading="checkingProbeIds.has(probe.id)"
                  @click="triggerProbeCheck(probe)"
                >
                  立即检测
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  plain
                  @click="router.push({ path: '/monitor/domain', query: { monitorId: String(probe.id) } })"
                >
                  拨测详情
                </el-button>
              </div>
            </div>
          </article>
        </div>
      </section>
    </main>

    <!-- 就地底层宿主机监控详情抽屉（支持从列表页与深度诊断工作台无缝唤起） -->
    <el-drawer
      v-model="hostDrawerVisible"
      title="底层关联宿主机实时监控与历史曲线"
      size="72%"
      destroy-on-close
      append-to-body
    >
      <div v-loading="hostDetailLoading" class="mw-host-drawer-body">
        <template v-if="currentHostOverview?.host">
          <div class="drawer-host-bar">
            <div class="drawer-host-meta">
              <div class="drawer-host-title">
                <strong>{{ currentHostOverview.host.name }}</strong>
                <el-tag size="small" :type="hostHealthTagType(currentHostOverview.host.healthStatus)">
                  {{ currentHostOverview.host.healthStatusText || currentHostOverview.host.healthStatus }}
                </el-tag>
              </div>
              <div class="drawer-host-sub">
                <span>IP：{{ currentHostOverview.host.primaryPrivateIp || currentHostOverview.host.ip || '—' }}</span>
                <span>系统：{{ currentHostOverview.host.os || currentHostOverview.host.osType || '—' }}</span>
                <span>最近上报：{{ currentHostOverview.host.lastReportAt || '—' }}</span>
              </div>
            </div>
            <div class="drawer-host-actions">
              <el-button
                size="small"
                type="primary"
                @click="openHostAIOps(currentHostOverview.host.id)"
              >
                AI 主机研判
              </el-button>
              <el-button
                size="small"
                @click="jumpToHostMonitor(currentHostOverview.host)"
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
            <div class="drawer-block-title">当前未恢复主机告警</div>
            <el-table :data="currentHostOverview.activeAlertIncidents" size="small">
              <el-table-column label="指标" prop="metric" width="155" />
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
              :loading="hostHistoryLoading"
              :range="drawerHistoryRange"
              @change-range="handleDrawerRangeChange"
            />
          </div>

          <div class="drawer-block">
            <div class="drawer-block-title">Agent 采集详情（进程 / 端口 / 磁盘 / 网卡）</div>
            <AgentInventoryPanel :inventory="currentHostOverview.inventory" :loading="hostDetailLoading" />
          </div>
        </template>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { DataLine, Grid, Operation, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import request from '@/utils/request'
import { checkAvailability, type AvailabilityMonitor } from '@/api/availability'
import { getDatabaseUIPermissions } from '@/api/database'
import { saveInstancePerformance, supportsInstancePerformance } from '@/api/instancePerformance'
import { getMonitorHostHistory, getMonitorHostOverview } from '@/api/monitor-host'
import {
  databaseCollectionStatusText,
  formatBytesCompact,
  isMiddlewareAvailabilityMonitor,
  listDatabaseMonitoringInstances,
  middlewareProbeTypeLabel,
  resolveInstanceCategory,
  resolveInstanceHealthLevel,
  summarizeMiddlewareFleet,
  type DatabaseMonitoringInstance,
} from '@/api/databaseMonitoring'
import {
  databaseRouteInstanceID,
  normalizeDatabaseRouteQuery,
} from '@/views/asset/components/database/useDatabaseRouteQuery'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import AgentInventoryPanel from '@/views/asset/components/AgentInventoryPanel.vue'
import HostMetricOverviewCards from '@/views/asset/components/HostMetricOverviewCards.vue'
import HostMetricTrendPanel from '@/views/asset/components/HostMetricTrendPanel.vue'
import MiddlewareDiagnosisWorkbench, {
  type WorkbenchPanelKey,
} from './components/MiddlewareDiagnosisWorkbench.vue'

type CategoryFilterKey = 'all' | 'relational' | 'cache' | 'search' | 'probes'
type HealthFilterKey = 'all' | 'attention' | 'unconfigured' | 'healthy'
type ViewModeKey = 'grid' | 'table'
type HostHistoryRange = '1h' | '24h' | '7d' | '15d' | '30d'

const VIEW_MODE_STORAGE_KEY = 'opshub_middleware_monitor_view_v1'

const route = useRoute()
const router = useRouter()
const aiopsDrawerStore = useAIOpsDrawerStore()

const instanceId = computed(() => databaseRouteInstanceID(route.query.instanceId))

const rows = ref<DatabaseMonitoringInstance[]>([])
const middlewareProbes = ref<AvailabilityMonitor[]>([])
const availabilityAuthorized = ref(false)
const uiPermissions = ref<Record<string, boolean>>({})

const loading = ref(false)
const error = ref('')
const autoRefresh = ref(true)
const lastSyncedText = ref('')

const categoryFilter = ref<CategoryFilterKey>('all')
const healthFilter = ref<HealthFilterKey>('all')
const viewMode = ref<ViewModeKey>(readStoredViewMode())
const keyword = ref('')
const engineFilter = ref('')
const environmentFilter = ref('')

const enablingIds = reactive(new Set<number>())
const checkingProbeIds = reactive(new Set<number>())

// 底层关联宿主机详情抽屉状态
const hostDrawerVisible = ref(false)
const activeDrawerHostId = ref(0)
const hostDetailLoading = ref(false)
const hostHistoryLoading = ref(false)
const drawerHistoryRange = ref<HostHistoryRange>('1h')
const currentHostOverview = ref<any>(null)
const currentHostHistory = ref<any>(null)

let pollTimer: number | undefined
let loadSeq = 0
let permissionsLoaded = false

function readStoredViewMode(): ViewModeKey {
  try {
    const raw = localStorage.getItem(VIEW_MODE_STORAGE_KEY)
    if (raw === 'table' || raw === 'grid') return raw
  } catch {
    /* ignore storage issues */
  }
  return 'grid'
}

function setViewMode(next: ViewModeKey) {
  viewMode.value = next
  try {
    localStorage.setItem(VIEW_MODE_STORAGE_KEY, next)
  } catch {
    /* ignore storage issues */
  }
}

const environmentLabels: Record<string, string> = {
  prod: '生产',
  staging: '预发',
  test: '测试',
  dev: '开发',
}
const environmentName = (val: string) => environmentLabels[val] || val

const fleetSummary = computed(() => summarizeMiddlewareFleet(rows.value, middlewareProbes.value))

const activeInstanceCount = computed(
  () => rows.value.filter(r => resolveInstanceHealthLevel(r) !== 'disabled').length
)

const sampledThroughputCount = computed(
  () => rows.value.filter(r => typeof r.metrics?.throughputPerSecond === 'number').length
)

const categoryTabs = computed<Array<{ key: CategoryFilterKey; label: string; count: number }>>(() => {
  let relational = 0
  let cache = 0
  let search = 0
  for (const r of rows.value) {
    const cat = resolveInstanceCategory(r)
    if (cat === 'cache') cache++
    else if (cat === 'search') search++
    else relational++
  }
  return [
    { key: 'all', label: '全部中间件', count: rows.value.length + middlewareProbes.value.length },
    { key: 'relational', label: '关系型数据库', count: relational },
    { key: 'cache', label: '缓存与 KV', count: cache },
    { key: 'search', label: '搜索引擎', count: search },
    { key: 'probes', label: '消息与服务拨测', count: middlewareProbes.value.length },
  ]
})

const healthFilterTabs = computed<Array<{ key: HealthFilterKey; label: string }>>(() => [
  { key: 'all', label: '全部状态' },
  { key: 'attention', label: `需关注 (${fleetSummary.value.attentionCount})` },
  { key: 'unconfigured', label: `待启用 (${fleetSummary.value.unconfiguredCount})` },
  { key: 'healthy', label: '运行正常' },
])

const engineOptions = computed(() =>
  Array.from(new Map(rows.value.map(r => [r.engine, r.engineName || r.engine])))
)

const environmentOptions = computed(() =>
  [...new Set(rows.value.map(r => r.environment).filter(Boolean))].sort()
)

const hasActiveFilter = computed(() =>
  Boolean(
    categoryFilter.value !== 'all' ||
      healthFilter.value !== 'all' ||
      keyword.value.trim() ||
      engineFilter.value ||
      environmentFilter.value
  )
)

function resetFilters() {
  categoryFilter.value = 'all'
  healthFilter.value = 'all'
  keyword.value = ''
  engineFilter.value = ''
  environmentFilter.value = ''
}

function toggleHealthFilter(target: HealthFilterKey) {
  healthFilter.value = healthFilter.value === target ? 'all' : target
}

function toggleCategoryFilter(target: CategoryFilterKey) {
  categoryFilter.value = categoryFilter.value === target ? 'all' : target
}

function instancePriority(row: DatabaseMonitoringInstance): number {
  const level = resolveInstanceHealthLevel(row)
  if (level === 'critical') return 0
  if (level === 'warning') return 1
  if (level === 'unconfigured') return 2
  if (level === 'healthy') return 3
  return 4
}

function matchesHealthFilter(level: ReturnType<typeof resolveInstanceHealthLevel>): boolean {
  if (healthFilter.value === 'all') return true
  if (healthFilter.value === 'attention') return level === 'critical' || level === 'warning'
  if (healthFilter.value === 'unconfigured') return level === 'unconfigured'
  if (healthFilter.value === 'healthy') return level === 'healthy'
  return true
}

const visibleRows = computed(() => {
  if (categoryFilter.value === 'probes') return []
  const kw = keyword.value.trim().toLowerCase()
  return rows.value
    .filter(row => {
      if (categoryFilter.value !== 'all') {
        const cat = resolveInstanceCategory(row)
        if (categoryFilter.value === 'relational') {
          if (cat !== 'relational' && cat !== 'document') return false
        } else if (cat !== categoryFilter.value) {
          return false
        }
      }
      if (engineFilter.value && row.engine !== engineFilter.value) return false
      if (environmentFilter.value && row.environment !== environmentFilter.value) return false
      if (!matchesHealthFilter(resolveInstanceHealthLevel(row))) return false
      if (kw) {
        const hay = [
          row.name,
          row.endpoint,
          row.engineName,
          row.businessSystem,
          row.owner,
          row.host?.name,
          row.host?.ip,
          ...(row.riskReasons || []),
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
    .sort((a, b) => instancePriority(a) - instancePriority(b) || a.name.localeCompare(b.name))
})

const probeTone = (probe: AvailabilityMonitor): 'healthy' | 'warning' | 'critical' | 'disabled' => {
  if (!probe.enabled) return 'disabled'
  if (probe.status === 'abnormal' || probe.status === 'down') return 'critical'
  if (probe.status === 'maintenance' || probe.status === 'pending') return 'warning'
  return 'healthy'
}

const probeStatusLabel = (probe: AvailabilityMonitor): string => {
  if (!probe.enabled) return '已停用'
  if (probe.status === 'abnormal' || probe.status === 'down') return '探测异常'
  if (probe.status === 'maintenance') return '维护窗口'
  if (probe.status === 'pending') return '待检测'
  return '拨测正常'
}

const visibleProbes = computed(() => {
  if (categoryFilter.value !== 'all' && categoryFilter.value !== 'probes') return []
  const kw = keyword.value.trim().toLowerCase()
  return middlewareProbes.value
    .filter(p => {
      const tone = probeTone(p)
      if (healthFilter.value === 'attention' && tone !== 'critical' && tone !== 'warning') return false
      if (healthFilter.value === 'unconfigured' && tone !== 'disabled') return false
      if (healthFilter.value === 'healthy' && tone !== 'healthy') return false
      if (kw) {
        const hay = [
          p.name,
          p.target,
          p.type,
          middlewareProbeTypeLabel[p.type],
          p.observed,
          p.message,
          p.options?.queue,
          p.options?.topic,
        ]
          .filter(Boolean)
          .join(' ')
          .toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
    .sort((a, b) => {
      const rank = (x: AvailabilityMonitor) => (probeTone(x) === 'critical' ? 0 : probeTone(x) === 'warning' ? 1 : 2)
      return rank(a) - rank(b) || a.name.localeCompare(b.name)
    })
})

const showProbesSection = computed(() => {
  if (categoryFilter.value === 'probes') return true
  if (categoryFilter.value !== 'all') return false
  return middlewareProbes.value.length > 0
})

// 卡片与表格展示辅助计算
const isSearchEngine = (row: DatabaseMonitoringInstance) =>
  row.engine === 'elasticsearch' || row.engine === 'opensearch'

const shortEngineLabel = (row: DatabaseMonitoringInstance): string => {
  const map: Record<string, string> = {
    postgresql: 'PostgreSQL',
    mysql: 'MySQL',
    mariadb: 'MariaDB',
    redis: 'Redis',
    elasticsearch: 'Elasticsearch',
    opensearch: 'OpenSearch',
    mongodb: 'MongoDB',
    clickhouse: 'ClickHouse',
    tidb: 'TiDB',
  }
  return map[row.engine] || row.engineName || row.engine
}

const roleToneClass = (row: DatabaseMonitoringInstance): string => {
  if (row.role === 'red') return 'is-crit'
  if (row.role === 'yellow') return 'is-warn'
  if (row.role === 'green') return 'is-ok'
  return ''
}

const collectorBadgeText = (row: DatabaseMonitoringInstance): string => {
  if (row.collector === 'agent') return `Agent ${row.intervalSeconds || 10}s`
  if (row.collector === 'server') return `服务端 ${row.intervalSeconds || 10}s`
  if (row.collector === 'search_http') return '集群 HTTP 巡检'
  return ''
}

interface SaturationDisplay {
  configured: boolean
  label: string
  shortLabel: string
  reading: string
  percent: number
  tone: 'is-ok' | 'is-warn' | 'is-crit'
  placeholder: string
}

function saturationMeta(row: DatabaseMonitoringInstance): SaturationDisplay {
  const m = row.metrics
  if (isSearchEngine(row)) {
    if (m && m.activeShards !== undefined) {
      const active = m.activeShards || 0
      const unass = m.unassignedShards || 0
      const total = active + unass
      const pct = total > 0 ? Math.round((active / total) * 100) : 100
      const tone = m.clusterStatus === 'red' ? 'is-crit' : m.clusterStatus === 'yellow' || unass > 0 ? 'is-warn' : 'is-ok'
      return {
        configured: true,
        label: '分片就绪水位',
        shortLabel: '分片就绪',
        reading: unass > 0 ? `${active}/${total} (未分配 ${unass})` : `${active} 分片全部就绪`,
        percent: Math.max(4, Math.min(100, pct)),
        tone,
        placeholder: '',
      }
    }
    return {
      configured: false,
      label: '分片就绪水位',
      shortLabel: '分片',
      reading: '—',
      percent: 0,
      tone: 'is-warn',
      placeholder: row.status === 'unreachable' ? '搜索引擎连接不可达' : '等待集群状态响应',
    }
  }

  if (row.engine === 'redis') {
    if (m && (m.usedMemoryBytes !== undefined || m.connections !== undefined)) {
      if (m.memoryUsagePercent !== undefined && !m.memoryUnlimited) {
        const pct = m.memoryUsagePercent
        return {
          configured: true,
          label: 'Redis 内存水位',
          shortLabel: '内存水位',
          reading: `${formatBytesCompact(m.usedMemoryBytes)} / ${formatBytesCompact(m.maxMemoryBytes)} (${pct.toFixed(1)}%)`,
          percent: Math.max(3, Math.min(100, pct)),
          tone: pct >= 92 ? 'is-crit' : pct >= 82 ? 'is-warn' : 'is-ok',
          placeholder: '',
        }
      }
      const connPct = m.connectionUsagePercent ?? 12
      return {
        configured: true,
        label: '内存占用（未设上限）',
        shortLabel: '已用内存',
        reading: `${formatBytesCompact(m.usedMemoryBytes)} · 连接 ${m.connections ?? 0}${m.maxConnections ? `/${m.maxConnections}` : ''}`,
        percent: Math.max(6, Math.min(100, connPct)),
        tone: 'is-ok',
        placeholder: '',
      }
    }
  } else if (m && m.connections !== undefined) {
    const pct = m.connectionUsagePercent ?? 0
    return {
      configured: true,
      label: '连接池水位',
      shortLabel: '连接水位',
      reading: m.maxConnections
        ? `${Math.round(m.connections)} / ${m.maxConnections} (${pct.toFixed(1)}%)`
        : `${Math.round(m.connections)} 连接`,
      percent: Math.max(3, Math.min(100, pct || 8)),
      tone: pct >= 90 ? 'is-crit' : pct >= 78 ? 'is-warn' : 'is-ok',
      placeholder: '',
    }
  }

  return {
    configured: false,
    label: '连接水位',
    shortLabel: '未启用',
    reading: '—',
    percent: 0,
    tone: 'is-ok',
    placeholder:
      row.status === 'disabled'
        ? '尚未启用持续性能采集'
        : databaseCollectionStatusText[row.status] || '等待采集数据',
  }
}

interface CardVitalItem {
  label: string
  value: string
  sub?: string
  tone?: string
}

function buildCardVitals(row: DatabaseMonitoringInstance): CardVitalItem[] {
  const m = row.metrics
  if (isSearchEngine(row)) {
    const st = (m?.clusterStatus || '').toUpperCase() || '—'
    return [
      {
        label: '集群状态',
        value: st,
        sub: m?.unassignedShards ? `未分配 ${m.unassignedShards}` : '主副分片正常',
        tone: st === 'RED' ? 'txt-crit' : st === 'YELLOW' ? 'txt-warn' : st === 'GREEN' ? 'txt-ok' : '',
      },
      {
        label: '在线节点',
        value: m?.nodeCount !== undefined ? `${m.nodeCount} 节点` : '—',
        sub: 'Data / Master',
      },
      {
        label: '活跃分片',
        value: m?.activeShards !== undefined ? `${m.activeShards}` : '—',
        sub: 'Active Shards',
      },
      {
        label: '探活延迟',
        value: m?.latencyMs !== undefined ? `${formatNum(m.latencyMs, 1)} ms` : '—',
        sub: 'HTTP /_cluster/health',
        tone: (m?.latencyMs || 0) >= 300 ? 'txt-warn' : '',
      },
    ]
  }

  if (row.engine === 'redis') {
    return [
      {
        label: '实时吞吐',
        value: m?.throughputPerSecond !== undefined ? `${formatRate(m.throughputPerSecond)} OPS` : '—',
        sub: m?.latencyMs !== undefined ? `PING ${formatNum(m.latencyMs, 1)} ms` : '每秒命令数',
      },
      {
        label: '键命中率',
        value: m?.hitRatePercent !== undefined ? `${formatNum(m.hitRatePercent, 1)}%` : '—',
        sub: 'Keyspace Hit',
        tone: m?.hitRatePercent !== undefined && m.hitRatePercent < 75 ? 'txt-warn' : '',
      },
      {
        label: '客户端 / 阻塞',
        value: m?.connections !== undefined ? `${Math.round(m.connections)}` : '—',
        sub: `阻塞 ${m?.blockedClients ? Math.round(m.blockedClients) : 0}`,
        tone: (m?.blockedClients || 0) >= 5 ? 'txt-warn' : '',
      },
      {
        label: 'Key 规模 / 驱逐',
        value: m?.keysCount !== undefined ? formatCompactCount(m.keysCount) : '—',
        sub: `驱逐 ${m?.evictedDelta ? Math.round(m.evictedDelta) : 0}`,
        tone: (m?.evictedDelta || 0) > 0 ? 'txt-warn' : '',
      },
    ]
  }

  // Relational & other databases
  const slowOrDeadlock = (m?.deadlocksDelta || 0) > 0
    ? `死锁 +${Math.round(m!.deadlocksDelta!)}`
    : `慢查 +${Math.round(m?.slowQueriesDelta || 0)}`
  return [
    {
      label: `实时吞吐 (${m?.throughputUnit || 'QPS/TPS'})`,
      value: m?.throughputPerSecond !== undefined ? `${formatRate(m.throughputPerSecond)}` : '—',
      sub: m?.throughputUnit || '每秒事务/查询',
    },
    {
      label: '缓存命中率',
      value: m?.hitRatePercent !== undefined ? `${formatNum(m.hitRatePercent, 1)}%` : '—',
      sub: 'Buffer Hit',
      tone: m?.hitRatePercent !== undefined && m.hitRatePercent < 80 ? 'txt-warn' : '',
    },
    {
      label: '活跃会话',
      value: m?.activeSessions !== undefined ? `${Math.round(m.activeSessions)}` : '—',
      sub: m ? slowOrDeadlock : '运行中线程',
      tone: (m?.deadlocksDelta || 0) > 0 ? 'txt-crit' : (m?.slowQueriesDelta || 0) >= 20 ? 'txt-warn' : '',
    },
    {
      label: row.replicationHealth ? '复制与容量' : '数据容量 / 延迟',
      value: row.replicationHealth
        ? replicationShortText(row)
        : row.capacitySizeText || (m?.latencyMs !== undefined ? `${formatNum(m.latencyMs, 1)} ms` : '—'),
      sub: row.replicationHealth
        ? row.capacitySizeText || (m?.latencyMs !== undefined ? `探活 ${formatNum(m.latencyMs, 1)} ms` : '主从链路')
        : m?.latencyMs !== undefined && row.capacitySizeText
          ? `探活 ${formatNum(m.latencyMs, 1)} ms`
          : '实例总容量',
      tone:
        row.replicationHealth === 'critical'
          ? 'txt-crit'
          : row.replicationHealth === 'warning'
            ? 'txt-warn'
            : '',
    },
  ]
}

function replicationShortText(row: DatabaseMonitoringInstance): string {
  if (row.replicationHealth === 'critical') return '复制异常'
  if (row.replicationHealth === 'warning') {
    return row.replicationLagSeconds ? `延迟 ${row.replicationLagSeconds}s` : '复制告警'
  }
  if (row.replicationHealth === 'healthy') {
    return row.replicationLagSeconds ? `正常 (${row.replicationLagSeconds}s)` : '复制正常'
  }
  return '状态未知'
}

function primaryWorkloadSummary(row: DatabaseMonitoringInstance): string {
  const m = row.metrics
  if (isSearchEngine(row)) {
    if (!m) return '—'
    return `${(m.clusterStatus || '').toUpperCase()} · ${m.nodeCount ?? 0} 节点`
  }
  if (row.engine === 'redis') {
    if (!m) return '—'
    const hit = m.hitRatePercent !== undefined ? `命中 ${m.hitRatePercent.toFixed(1)}%` : '命中 —'
    return `${hit} · Key ${formatCompactCount(m.keysCount)}`
  }
  if (!m) return row.replicationHealth ? replicationShortText(row) : '—'
  const hit = m.hitRatePercent !== undefined ? `命中 ${m.hitRatePercent.toFixed(1)}%` : ''
  const act = m.activeSessions !== undefined ? `活跃 ${Math.round(m.activeSessions)}` : ''
  return [hit, act].filter(Boolean).join(' · ') || '—'
}

const canOneClickEnable = (row: DatabaseMonitoringInstance): boolean =>
  row.status === 'disabled' && supportsInstancePerformance(row.engine) && Boolean(row.canConfigure)

const canQuickOpenTopology = (row: DatabaseMonitoringInstance): boolean =>
  Boolean(row.topologySupported && (row.canViewTopology || uiPermissions.value.tabTopology || uiPermissions.value.replicaView))

async function enableInstanceCollection(row: DatabaseMonitoringInstance) {
  if (!supportsInstancePerformance(row.engine) || enablingIds.has(row.id)) return
  enablingIds.add(row.id)
  try {
    await saveInstancePerformance(row.id, {
      enabled: true,
      intervalSeconds: 30,
      collector: 'server',
    })
    ElMessage.success(`已为 ${row.name} 启用 30s 性能趋势采集`)
    await load(true)
  } catch (err: any) {
    ElMessage.error(err?.message || '启用性能采集失败')
  } finally {
    enablingIds.delete(row.id)
  }
}

async function triggerProbeCheck(probe: AvailabilityMonitor) {
  if (checkingProbeIds.has(probe.id)) return
  checkingProbeIds.add(probe.id)
  try {
    await checkAvailability(probe.id)
    ElMessage.success(`已触发「${probe.name}」即时拨测`)
    await load(true)
  } catch (err: any) {
    ElMessage.error(err?.message || '触发即时拨测失败')
  } finally {
    checkingProbeIds.delete(probe.id)
  }
}

function openInstanceDiagnosis(id: number, panel?: WorkbenchPanelKey) {
  const row = rows.value.find(r => r.id === id)
  const effectivePanel = panel || (row?.status === 'database_scope' ? 'sessions' : undefined)
  router.push({
    path: '/monitor/databases',
    query: normalizeDatabaseRouteQuery(route.query, 'diagnosis', {
      instanceId: id,
      panel: effectivePanel,
    }),
  })
}

function clearSelectedInstance() {
  router.push({ path: '/monitor/databases' })
}

function openInstanceAIOps(row: DatabaseMonitoringInstance) {
  aiopsDrawerStore.open({
    scenario: 'database_diagnosis',
    databaseId: row.id,
    hostId: row.host?.hostId,
  })
}

// 宿主机下钻抽屉逻辑
async function openHostDetailDrawer(hostId: number) {
  if (!hostId) return
  activeDrawerHostId.value = hostId
  drawerHistoryRange.value = '1h'
  hostDrawerVisible.value = true
  hostDetailLoading.value = true
  hostHistoryLoading.value = true
  currentHostOverview.value = null
  currentHostHistory.value = null
  try {
    const [ov, hist] = await Promise.all([
      getMonitorHostOverview(hostId),
      getMonitorHostHistory(hostId, { range: drawerHistoryRange.value }).catch(() => null),
    ])
    if (activeDrawerHostId.value === hostId) {
      currentHostOverview.value = ov
      currentHostHistory.value = hist
    }
  } catch (err: any) {
    ElMessage.error(err?.message || '读取关联宿主机监控详情失败')
  } finally {
    if (activeDrawerHostId.value === hostId) {
      hostDetailLoading.value = false
      hostHistoryLoading.value = false
    }
  }
}

async function handleDrawerRangeChange(nextRange: HostHistoryRange) {
  drawerHistoryRange.value = nextRange
  const hostId = activeDrawerHostId.value
  if (!hostId) return
  hostHistoryLoading.value = true
  try {
    const hist = await getMonitorHostHistory(hostId, { range: nextRange })
    if (activeDrawerHostId.value === hostId) {
      currentHostHistory.value = hist
    }
  } finally {
    if (activeDrawerHostId.value === hostId) {
      hostHistoryLoading.value = false
    }
  }
}

function openHostAIOps(hostId: number) {
  if (!hostId) return
  aiopsDrawerStore.open({
    scenario: 'host_incident',
    hostId,
  })
}

function jumpToHostMonitor(host: any) {
  hostDrawerVisible.value = false
  router.push({
    path: '/monitor/hosts',
    query: {
      keyword: host?.primaryPrivateIp || host?.ip || host?.name || undefined,
    },
  })
}

const hostHealthTagType = (status?: string): 'success' | 'warning' | 'danger' | 'info' => {
  if (status === 'critical' || status === 'offline') return 'danger'
  if (status === 'warning') return 'warning'
  if (status === 'healthy') return 'success'
  return 'info'
}

const bucketClass = (status: string) => {
  if (status === 'normal' || status === 'up') return 'is-up'
  if (status === 'abnormal' || status === 'down') return 'is-down'
  if (status === 'maintenance' || status === 'pending') return 'is-warn'
  return 'is-empty'
}

// 数据加载与轮询
async function load(background = false) {
  if (loading.value && !background) return
  const seq = ++loadSeq
  if (!background) loading.value = true

  if (!permissionsLoaded) {
    permissionsLoaded = true
    getDatabaseUIPermissions()
      .then((res: any) => {
        if (res && typeof res === 'object') {
          uiPermissions.value = res
        }
      })
      .catch(() => {
        uiPermissions.value = {}
      })
  }

  const probePromise = request
    .get<{ list: AvailabilityMonitor[]; total: number }>('/api/v1/plugins/monitor/availability', {
      skipErrorMessage: true,
    })
    .then(res => {
      if (seq !== loadSeq) return
      availabilityAuthorized.value = true
      const all = Array.isArray(res?.list) ? res.list : []
      middlewareProbes.value = all.filter(isMiddlewareAvailabilityMonitor)
    })
    .catch(() => {
      if (seq !== loadSeq) return
      // 未授权拨测监控时静默忽略，不弹 403 提示
    })

  try {
    const [instList] = await Promise.all([listDatabaseMonitoringInstances(), probePromise])
    if (seq !== loadSeq) return
    rows.value = Array.isArray(instList) ? instList : []
    error.value = ''
    const now = new Date()
    lastSyncedText.value = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}:${String(now.getSeconds()).padStart(2, '0')}`
  } catch (cause: any) {
    if (seq !== loadSeq) return
    error.value = cause?.message || '中间件监控态势读取失败'
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function restartTimer() {
  window.clearInterval(pollTimer)
  pollTimer = undefined
  if (autoRefresh.value) {
    pollTimer = window.setInterval(() => {
      if (!document.hidden) void load(true)
    }, 30_000)
  }
}

function toggleAutoRefresh() {
  autoRefresh.value = !autoRefresh.value
  restartTimer()
}

// 格式化工具
const dateFormatter = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})

const sampleTime = (val?: string | null) => {
  if (!val) return '—'
  const d = new Date(val)
  return Number.isNaN(d.getTime()) ? val : dateFormatter.format(d)
}

const formatNum = (val?: number | null, digits = 1): string => {
  if (val === undefined || val === null || Number.isNaN(Number(val))) return '—'
  return Number(val).toFixed(digits)
}

const formatRate = (val?: number | null): string => {
  if (val === undefined || val === null || !Number.isFinite(val)) return '0'
  if (val >= 10000) return `${(val / 1000).toFixed(1)}k`
  if (val >= 100) return Math.round(val).toString()
  return val.toFixed(1).replace(/\.0$/, '')
}

const formatCompactCount = (val?: number | null): string => {
  if (val === undefined || val === null || !Number.isFinite(val)) return '—'
  if (val >= 1_000_000) return `${(val / 1_000_000).toFixed(2)}M`
  if (val >= 10_000) return `${(val / 1_000).toFixed(1)}k`
  return new Intl.NumberFormat('zh-CN').format(Math.round(val))
}

onMounted(() => {
  void load(false)
  restartTimer()
})

onBeforeUnmount(() => {
  window.clearInterval(pollTimer)
  loadSeq++
})
</script>

<style scoped>
.middleware-monitor-root {
  min-width: 0;
  font-variant-numeric: tabular-nums;
}

.mw-fleet-console {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

/* 1. 顶部操作栏 */
.mw-console-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
  padding: 16px 20px;
  background: linear-gradient(135deg, #ffffff 0%, #f8fafc 100%);
  border: 1px solid #e2e8f0;
  border-radius: 14px;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.04);
}

.header-identity {
  display: flex;
  align-items: center;
  gap: 14px;
  min-width: 0;
}

.header-icon-box {
  width: 42px;
  height: 42px;
  border-radius: 11px;
  background: linear-gradient(135deg, #0f172a 0%, #1e3a8a 100%);
  color: #f8fafc;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  flex-shrink: 0;
  box-shadow: 0 4px 10px rgba(30, 58, 138, 0.18);
}

.header-titles h1 {
  margin: 0;
  font-size: 19px;
  font-weight: 700;
  color: #0f172a;
  letter-spacing: -0.01em;
}

.header-titles p {
  margin: 3px 0 0;
  font-size: 12.5px;
  color: #64748b;
}

.header-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.sync-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 32px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid #cbd5e1;
  background: #f8fafc;
  color: #334155;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.16s ease;
}

.sync-status-pill:hover {
  border-color: #94a3b8;
  background: #f1f5f9;
}

.sync-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #10b981;
  box-shadow: 0 0 0 3px rgba(16, 185, 129, 0.18);
}

.sync-status-pill.is-paused .sync-dot {
  background: #94a3b8;
  box-shadow: none;
}

.sync-clock {
  color: #64748b;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

/* 2. 5 宫格遥测账本 */
.mw-ledger-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 12px;
}

@media (max-width: 1280px) {
  .mw-ledger-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 780px) {
  .mw-ledger-grid {
    grid-template-columns: repeat(1, minmax(0, 1fr));
  }
}

.ledger-cell {
  text-align: left;
  padding: 14px 16px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 6px;
  transition: transform 0.15s ease, border-color 0.15s ease, box-shadow 0.15s ease;
}

.ledger-cell:hover {
  transform: translateY(-1px);
  border-color: #93c5fd;
  box-shadow: 0 6px 14px rgba(15, 23, 42, 0.05);
}

.ledger-cell.is-selected {
  border-color: #2563eb;
  box-shadow: 0 0 0 2px rgba(37, 99, 235, 0.12);
}

.ledger-cell.is-alert {
  background: linear-gradient(180deg, #fffbeb 0%, #ffffff 65%);
  border-color: #fcd34d;
}

.ledger-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}

.ledger-label {
  font-size: 12.5px;
  font-weight: 600;
  color: #475569;
}

.ledger-pill {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 7px;
  border-radius: 999px;
  white-space: nowrap;
}

.ledger-pill.is-neutral {
  background: #f1f5f9;
  color: #475569;
}
.ledger-pill.is-ok {
  background: #ecfdf5;
  color: #047857;
}
.ledger-pill.is-warn {
  background: #fef3c7;
  color: #b45309;
}
.ledger-pill.is-crit {
  background: #fee2e2;
  color: #b91c1c;
}

.ledger-main {
  display: flex;
  align-items: baseline;
  gap: 6px;
}

.ledger-value {
  font-size: 25px;
  font-weight: 700;
  color: #0f172a;
  line-height: 1.15;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.ledger-value small {
  font-size: 15px;
  font-weight: 600;
  color: #64748b;
}

.ledger-unit {
  font-size: 12px;
  color: #64748b;
}

.ledger-foot {
  font-size: 12px;
  color: #64748b;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 3. 分类与筛选工具栏 */
.mw-toolbar-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px 16px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
}

.toolbar-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.category-rail {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.cat-tab {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid transparent;
  background: #f8fafc;
  color: #475569;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.15s ease;
}

.cat-tab:hover {
  background: #f1f5f9;
  color: #0f172a;
}

.cat-tab.is-active {
  background: #0f172a;
  color: #ffffff;
}

.cat-badge {
  padding: 1px 6px;
  border-radius: 999px;
  font-size: 11.5px;
  background: rgba(100, 116, 139, 0.14);
  color: inherit;
}

.cat-tab.is-active .cat-badge {
  background: rgba(255, 255, 255, 0.2);
}

.toolbar-right-switches {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.health-seg,
.view-mode-seg {
  display: inline-flex;
  padding: 3px;
  border-radius: 8px;
  background: #f1f5f9;
  gap: 2px;
}

.seg-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 10px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.14s ease;
}

.seg-pill.has-issue {
  color: #b45309;
}

.seg-pill.is-active {
  background: #ffffff;
  color: #0f172a;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.toolbar-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.filter-search {
  flex: 1 1 280px;
  max-width: 440px;
}

.filter-select {
  width: 155px;
}

/* 4. 分区标题与卡片矩阵 */
.mw-fleet-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.section-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 0 2px;
}

.section-title-group {
  display: flex;
  align-items: center;
  gap: 8px;
}

.section-title-group h2 {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  color: #0f172a;
}

.section-count {
  padding: 2px 8px;
  border-radius: 999px;
  background: #e2e8f0;
  color: #334155;
  font-size: 12px;
  font-weight: 600;
}

.section-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.section-hint {
  font-size: 12px;
  color: #64748b;
}

.mw-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(370px, 1fr));
  gap: 14px;
}

.mw-instance-card {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding: 15px 16px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-top: 3px solid #10b981;
  border-radius: 12px;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
  transition: border-color 0.16s ease, box-shadow 0.16s ease;
}

.mw-instance-card:hover {
  box-shadow: 0 8px 20px rgba(15, 23, 42, 0.06);
}

.mw-instance-card.is-warning {
  border-top-color: #f59e0b;
  border-color: #fde68a;
}

.mw-instance-card.is-critical {
  border-top-color: #ef4444;
  border-color: #fecaca;
}

.mw-instance-card.is-unconfigured,
.mw-instance-card.is-disabled {
  border-top-color: #94a3b8;
}

.card-top {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 8px;
}

.card-identity {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.engine-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 6px;
  font-size: 11.5px;
  font-weight: 700;
  background: #eff6ff;
  color: #1d4ed8;
}

.engine-badge.is-compact {
  padding: 1px 6px;
  font-size: 11px;
}

.engine-badge.is-postgresql {
  background: #eef2ff;
  color: #3730a3;
}
.engine-badge.is-mysql,
.engine-badge.is-mariadb {
  background: #ecfeff;
  color: #0e7490;
}
.engine-badge.is-redis {
  background: #fef2f2;
  color: #b91c1c;
}
.engine-badge.is-elasticsearch,
.engine-badge.is-opensearch {
  background: #fefce8;
  color: #a16207;
}

.card-name-btn {
  border: none;
  background: none;
  padding: 0;
  font-size: 15px;
  font-weight: 700;
  color: #0f172a;
  cursor: pointer;
  text-align: left;
  word-break: break-all;
}

.card-name-btn:hover {
  color: #2563eb;
  text-decoration: underline;
}

.meta-tag,
.role-tag,
.env-chip,
.biz-chip,
.collector-chip {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 5px;
  font-size: 11px;
  font-weight: 600;
  background: #f1f5f9;
  color: #475569;
}

.role-tag {
  background: #eff6ff;
  color: #1e40af;
}
.role-tag.is-ok {
  background: #ecfdf5;
  color: #047857;
}
.role-tag.is-warn {
  background: #fef3c7;
  color: #b45309;
}
.role-tag.is-crit {
  background: #fee2e2;
  color: #b91c1c;
}

.health-pill {
  display: inline-flex;
  align-items: center;
  padding: 3px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 700;
  white-space: nowrap;
  flex-shrink: 0;
}

.health-pill.is-healthy {
  background: #ecfdf5;
  color: #047857;
}
.health-pill.is-warning {
  background: #fef3c7;
  color: #b45309;
}
.health-pill.is-critical {
  background: #fee2e2;
  color: #b91c1c;
}
.health-pill.is-unconfigured,
.health-pill.is-disabled {
  background: #f1f5f9;
  color: #475569;
}

.card-submeta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.mono-endpoint,
.mono-num {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.mono-endpoint {
  font-size: 12px;
  color: #475569;
}

.card-risk-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 7px 10px;
  border-radius: 8px;
  background: #fffbeb;
  border: 1px solid #fde68a;
  color: #92400e;
  font-size: 12px;
  font-weight: 600;
}

.card-risk-strip.is-critical {
  background: #fef2f2;
  border-color: #fecaca;
  color: #991b1b;
}

.risk-item + .risk-item::before {
  content: '· ';
  margin-right: 4px;
}

/* 饱和度条 */
.saturation-box {
  padding: 9px 11px;
  border-radius: 9px;
  background: #f8fafc;
  border: 1px solid #eef2f7;
}

.sat-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
  font-size: 12px;
}

.sat-label {
  color: #64748b;
  font-weight: 600;
}

.sat-reading {
  color: #1e293b;
  font-weight: 600;
}

.sat-track {
  height: 6px;
  border-radius: 999px;
  background: #e2e8f0;
  overflow: hidden;
}

.sat-fill {
  height: 100%;
  border-radius: 999px;
  transition: width 0.3s ease;
}

.sat-fill.is-ok {
  background: linear-gradient(90deg, #10b981, #059669);
}
.sat-fill.is-warn {
  background: linear-gradient(90deg, #f59e0b, #d97706);
}
.sat-fill.is-crit {
  background: linear-gradient(90deg, #ef4444, #dc2626);
}

.sat-unconfigured {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: #64748b;
}

.inline-enable-link {
  border: none;
  background: none;
  padding: 0;
  color: #2563eb;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.inline-enable-link:hover {
  text-decoration: underline;
}

/* 4 宫格黄金指标 */
.vitals-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
}

.vital-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px 9px;
  border-radius: 8px;
  background: #f8fafc;
  min-width: 0;
}

.vital-label {
  font-size: 11px;
  color: #64748b;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vital-val {
  font-size: 14px;
  font-weight: 700;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vital-sub {
  font-size: 11px;
  color: #94a3b8;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.card-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px dashed #e2e8f0;
  margin-top: auto;
}

.footer-left {
  min-width: 0;
}

.footer-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

/* 底层宿主机芯片 */
.host-link-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid #cbd5e1;
  background: #f8fafc;
  color: #334155;
  font-size: 11.5px;
  cursor: pointer;
  transition: all 0.14s ease;
}

.host-link-chip:hover {
  border-color: #3b82f6;
  background: #eff6ff;
  color: #1d4ed8;
}

.host-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #10b981;
  flex-shrink: 0;
}

.host-link-chip.is-warning .host-dot {
  background: #f59e0b;
}
.host-link-chip.is-critical .host-dot,
.host-link-chip.is-offline .host-dot {
  background: #ef4444;
}

.host-name {
  font-weight: 600;
  max-width: 110px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-load {
  color: #64748b;
  white-space: nowrap;
}

.sample-stamp {
  font-size: 11.5px;
  color: #94a3b8;
}

/* 高密度表格视图 */
.mw-table-card {
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  overflow: hidden;
}

.tbl-inst-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.tbl-inst-top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.tbl-inst-sub {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tbl-health-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}

.tbl-risk-text {
  font-size: 11.5px;
  color: #b45309;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tbl-sat-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.tbl-cap-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  line-height: 1.3;
}

.unit-muted,
.muted-cell {
  color: #94a3b8;
  font-size: 12px;
}

/* 消息与服务拨测卡片 */
.mw-probe-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(340px, 1fr));
  gap: 12px;
}

.mw-probe-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px 16px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-left: 3px solid #10b981;
  border-radius: 12px;
}

.mw-probe-card.is-critical {
  border-left-color: #ef4444;
  border-color: #fecaca;
}
.mw-probe-card.is-warning {
  border-left-color: #f59e0b;
}
.mw-probe-card.is-disabled {
  border-left-color: #94a3b8;
}

.probe-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}

.probe-title-wrap {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.probe-type-pill {
  padding: 2px 7px;
  border-radius: 6px;
  background: #f0f9ff;
  color: #0369a1;
  font-size: 11.5px;
  font-weight: 700;
  white-space: nowrap;
}

.probe-name {
  font-size: 14.5px;
  color: #0f172a;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.probe-target-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.probe-metrics-strip {
  display: grid;
  grid-template-columns: 92px 92px minmax(0, 1fr);
  gap: 8px;
}

.p-metric {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 7px 9px;
  border-radius: 8px;
  background: #f8fafc;
  min-width: 0;
}

.is-ellipsis {
  font-family: inherit;
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.probe-spark-bars {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: 1fr;
  gap: 3px;
  height: 14px;
  align-items: stretch;
}

.spark-bucket {
  border-radius: 2px;
  background: #e2e8f0;
}
.spark-bucket.is-up {
  background: #10b981;
}
.spark-bucket.is-down {
  background: #ef4444;
}
.spark-bucket.is-warn {
  background: #f59e0b;
}

.probe-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  padding-top: 6px;
  border-top: 1px dashed #e2e8f0;
}

/* 宿主机监控抽屉 */
.mw-host-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.drawer-host-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px 16px;
  border-radius: 10px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
}

.drawer-host-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 16px;
  color: #0f172a;
}

.drawer-host-sub {
  display: flex;
  flex-wrap: wrap;
  gap: 14px;
  margin-top: 4px;
  font-size: 12.5px;
  color: #64748b;
}

.drawer-host-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.drawer-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.drawer-block-title {
  font-size: 14px;
  font-weight: 700;
  color: #0f172a;
}

/* 语义色工具类 */
.txt-ok {
  color: #059669 !important;
}
.txt-warn {
  color: #d97706 !important;
}
.txt-crit {
  color: #dc2626 !important;
}
</style>
