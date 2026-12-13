<template>
  <section
    class="apm-panel topology"
    :class="{ 'is-fullscreen-shell': fullscreen }"
    aria-label="服务拓扑"
    data-testid="apm-topology"
  >
    <header class="topology-head">
      <div class="topology-title-block">
        <div class="topology-title-row">
          <h2>服务拓扑</h2>
          <div v-if="result" class="topology-kpi-pills" aria-label="拓扑态势指标">
            <span class="topo-kpi-pill">
              活跃服务 <strong>{{ graphStats.serviceCount }}</strong>
            </span>
            <span
              v-if="totalExternalCount > 0"
              class="topo-kpi-pill is-external-pill"
              :title="`已自动关联平台纳管资产 ${graphStats.managedExternalCount} 个`"
            >
              外部依赖 <strong>{{ showExternal ? graphStats.externalCount : 0 }}/{{ totalExternalCount }}</strong>
            </span>
            <span class="topo-kpi-pill">
              调用关系 <strong>{{ edges.length }}</strong>
            </span>
            <span class="topo-kpi-pill" :class="{ 'is-danger': graphStats.errorEdgeCount > 0 }">
              <i class="kpi-dot is-danger" aria-hidden="true" />
              异常边 <strong>{{ graphStats.errorEdgeCount }}</strong>
            </span>
            <span class="topo-kpi-pill" :class="{ 'is-warning': graphStats.slowEdgeCount > 0 }">
              <i class="kpi-dot is-warning" aria-hidden="true" />
              慢调用 <strong>{{ graphStats.slowEdgeCount }}</strong>
            </span>
            <span v-if="graphStats.maxLatencyMs != null" class="topo-kpi-pill">
              峰值延迟 <strong>{{ Math.round(graphStats.maxLatencyMs) }} ms</strong>
            </span>
          </div>
        </div>
        <p class="apm-note">
          {{ query.namespace }} · {{ observedTime(query.start) }} 至 {{ observedTime(query.end) }}（北京时间）
          <template v-if="focusKey && focus.name"> · 当前聚焦：<strong>{{ focus.name }}</strong>（{{ depth }} 跳邻域）</template>
        </p>
      </div>

      <div class="topology-controls">
        <el-select :model-value="focusKey || 'all'" filterable aria-label="聚焦服务" class="focus-select" @change="selectFocus">
          <el-option value="all" label="全部服务（全局视图）" />
          <el-option v-for="item in serviceOptions" :key="id(item)" :value="id(item)" :label="label(item)" />
        </el-select>
        <el-select :model-value="depth" :disabled="!focusKey" aria-label="拓扑层数" class="depth-select" @change="emit('depth', $event)">
          <el-option :value="1" label="1 跳" />
          <el-option :value="2" label="2 跳" />
        </el-select>
        <el-input
          v-model.trim="filter"
          :disabled="!result?.edges.length"
          aria-label="筛选关系"
          class="filter-input"
          placeholder="搜索调用方或被调方"
          clearable
        />
      </div>
    </header>

    <!-- Cockpit Command Bar: Spotlight Filters, Layout Mode, Motion, Theme & Fullscreen -->
    <div v-if="result?.edges.length" class="cockpit-toolbar" aria-label="拓扑视图与滤镜控制">
      <div class="toolbar-group">
        <div class="segmented-bar" role="group" aria-label="拓扑排障滤镜">
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="!spotlightAnomaly && !hideLowTraffic"
            @click="resetSpotlightFilters"
          >全部链路</button>
          <button
            type="button"
            class="seg-btn"
            :class="{ 'has-alert': graphStats.errorEdgeCount + graphStats.slowEdgeCount > 0 }"
            :aria-pressed="spotlightAnomaly"
            @click="spotlightAnomaly = !spotlightAnomaly"
          >
            异常与慢路径
            <em v-if="graphStats.errorEdgeCount + graphStats.slowEdgeCount > 0" class="seg-count">
              {{ graphStats.errorEdgeCount + graphStats.slowEdgeCount }}
            </em>
          </button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="hideLowTraffic"
            title="隐藏低于 1 RPM 且无报错的低频心跳边"
            @click="hideLowTraffic = !hideLowTraffic"
          >过滤低频心跳</button>
          <button
            v-if="totalExternalCount > 0"
            type="button"
            class="seg-btn"
            :aria-pressed="simplifyInfraEdges"
            title="弱化高扇入健康公共中间件连线，保留慢调用与异常边高亮"
            @click="simplifyInfraEdges = !simplifyInfraEdges"
          >精简基础设施连线</button>
        </div>

        <div class="segmented-bar" role="group" aria-label="拓扑布局模式">
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="layoutMode === 'layered'"
            @click="layoutMode = 'layered'"
          >分层架构流向</button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="layoutMode === 'radial'"
            @click="layoutMode = 'radial'"
          >星型聚焦辐射</button>
        </div>

        <div
          v-if="totalExternalCount > 0"
          class="segmented-bar"
          role="group"
          aria-label="外部依赖类别过滤"
          data-testid="external-category-filter"
        >
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="externalFilter === 'all'"
            @click="externalFilter = 'all'"
          >全部外部</button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="externalFilter === 'data'"
            @click="externalFilter = 'data'"
          >库与缓存</button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="externalFilter === 'messaging'"
            @click="externalFilter = 'messaging'"
          >消息与存储</button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="externalFilter === 'http'"
            @click="externalFilter = 'http'"
          >外部 HTTP</button>
          <button
            type="button"
            class="seg-btn"
            :aria-pressed="externalFilter === 'hidden'"
            @click="externalFilter = 'hidden'"
          >隐藏外部</button>
        </div>
      </div>

      <div class="toolbar-group is-right">
        <button
          v-if="focusKey"
          type="button"
          class="cockpit-toggle-btn is-gold"
          @click="selectFocus('all')"
        >退出单服务聚焦</button>
        <button
          v-if="totalExternalCount > 0"
          type="button"
          class="cockpit-toggle-btn"
          :class="{ 'is-external-on': showExternal }"
          :aria-pressed="showExternal"
          @click="toggleExternalQuick"
        >{{ showExternal ? `🔗 外部依赖 (${totalExternalCount})` : `外部依赖已隐藏 (${totalExternalCount})` }}</button>
        <button
          type="button"
          class="cockpit-toggle-btn"
          :aria-pressed="particles"
          @click="particles = !particles"
        >{{ particles ? '✨ 流光开' : '流光关' }}</button>
        <button
          type="button"
          class="cockpit-toggle-btn"
          :aria-pressed="theme === 'dark'"
          @click="toggleTheme"
        >{{ theme === 'dark' ? '🌙 暗夜指挥舱' : '☀️ 浅色工作台' }}</button>
        <button
          type="button"
          class="cockpit-toggle-btn"
          :aria-pressed="fullscreen"
          @click="fullscreen = !fullscreen"
        >{{ fullscreen ? '退出全屏' : '⛶ 全屏视图' }}</button>
      </div>
    </div>

    <el-alert v-if="failure" type="error" :title="failure" :closable="false" show-icon>
      <el-button link @click="refresh">重试</el-button>
    </el-alert>
    <p v-for="warning in result?.warnings" :key="warning" class="apm-note" role="status">{{ warning }}</p>

    <div v-loading="loading" class="topology-content">
      <template v-if="edges.length">
        <!-- Host Failure Blast Radius Simulation Banner -->
        <div
          v-if="activeBlastRadius"
          class="blast-radius-banner"
          role="status"
          data-testid="blast-radius-banner"
        >
          <div class="blast-banner-main">
            <span class="blast-badge">⚡ 单机故障爆炸半径推演</span>
            <p>
              若宿主机 <strong>{{ activeBlastRadius.hostLabel }}</strong> 发生故障：将中断其承载的
              <strong>{{ activeBlastRadius.middlewareNodeIds.size }}</strong> 项外部依赖，直接阻塞
              <strong>{{ activeBlastRadius.directCallerIds.size }}</strong> 个调用服务
              <template v-if="activeBlastRadius.upstreamCallerIds.size > 0">
                ，并向上游级联波及 <strong>{{ activeBlastRadius.upstreamCallerIds.size }}</strong> 个入口/聚合服务
              </template>
              （涉及流量 <strong>{{ metric(activeBlastRadius.totalRpmAtRisk) }} RPM</strong>）。
            </p>
          </div>
          <button type="button" class="blast-exit-btn" @click="blastRadiusHost = ''">退出推演</button>
        </div>

        <div class="cockpit-stage-shell" :class="[`is-${theme}`, { 'has-inspector': Boolean(inspectedNode || inspectedEdge) }]">
          <div class="topology-diagram">
            <ApmTopologyCanvas
              ref="canvasRef"
              :edges="canvasEdges"
              :all-edges="edges"
              :nodes="result?.nodes"
              :namespace="query.namespace"
              :focus="focusKey"
              :theme="theme"
              :layout-mode="layoutMode"
              :particles="particles"
              :spotlight-anomaly="spotlightAnomaly"
              :simplify-infra-edges="simplifyInfraEdges"
              :blast-radius-host="blastRadiusHost"
              :selected-node-id="inspectedNode?.id || ''"
              :selected-edge-id="inspectedEdge?.id || ''"
              :highlight-table-edge-id="hoveredTableEdgeId"
              :fullscreen="fullscreen"
              @focus="selectFocus"
              @select-node="handleSelectNode"
              @select-edge="handleSelectEdge"
              @select-host-group="toggleBlastRadius"
              @clear-selection="clearInspector"
            />
          </div>

          <!-- Real-Time Telemetry Side Inspector (Node or Edge) -->
          <aside
            v-if="inspectedNode || inspectedEdge"
            class="cockpit-inspector"
            :class="`is-${theme}`"
            aria-label="拓扑实时检视面板"
          >
            <!-- Node Inspector -->
            <template v-if="inspectedNode">
              <div class="inspector-head">
                <div class="inspector-title-wrap">
                  <span class="inspector-eyebrow">
                    {{ inspectedNode.external ? `集群外中间件 · ${inspectedNode.roleLabel}` : `${inspectedNode.roleLabel} · 服务节点` }}
                  </span>
                  <h3 :title="inspectedNode.displayName">{{ inspectedNode.displayName }}</h3>
                </div>
                <div class="inspector-head-right">
                  <span class="health-pill" :class="`is-${inspectedNode.health}`">
                    {{ healthLabel(inspectedNode.health) }}
                  </span>
                  <button type="button" class="inspector-close" aria-label="关闭检视面板" @click="clearInspector">×</button>
                </div>
              </div>

              <div v-if="inspectedNode.external && (inspectedNode.endpoint || inspectedNode.kubernetesService)" class="external-endpoint-banner">
                <div v-if="inspectedNode.endpoint" class="ext-ep-row">
                  <span>观测接入端点</span>
                  <code>{{ inspectedNode.endpoint }}</code>
                </div>
                <div v-if="inspectedNode.kubernetesService" class="ext-ep-row">
                  <span>K8s Service 反代</span>
                  <code>{{ inspectedNode.kubernetesService }} → {{ inspectedNode.resolvedIp || inspectedNode.endpoint }}</code>
                </div>
              </div>

              <!-- Team-Shared Business Alias & Remark Editor (External Node) -->
              <div v-if="inspectedNode.external" class="inspector-alias-box" data-testid="external-alias-panel">
                <div class="alias-box-head">
                  <span class="alias-box-title">业务别名与团队备注</span>
                  <button
                    v-if="!aliasEditing"
                    type="button"
                    class="alias-edit-link"
                    @click="startEditAlias"
                  >{{ inspectedNode.alias || inspectedNode.remark ? '编辑标注' : '+ 设置业务别名' }}</button>
                </div>
                <template v-if="aliasEditing">
                  <input
                    v-model.trim="aliasDraft"
                    type="text"
                    maxlength="80"
                    class="alias-input"
                    aria-label="外部依赖业务别名"
                    placeholder="业务别名，如：CTI 语音回调网关 / 告警核心库"
                    @keydown.enter.prevent="submitAlias"
                  />
                  <input
                    v-model.trim="remarkDraft"
                    type="text"
                    maxlength="300"
                    class="alias-input"
                    aria-label="外部依赖团队备注"
                    placeholder="选填备注：负责人、外部厂商或超时排障说明"
                    @keydown.enter.prevent="submitAlias"
                  />
                  <p v-if="aliasError" class="alias-err-text">{{ aliasError }}</p>
                  <div class="alias-btn-row">
                    <button type="button" class="asset-jump-btn is-accent" :disabled="aliasSaving" @click="submitAlias">
                      {{ aliasSaving ? '保存中…' : '保存标注' }}
                    </button>
                    <button
                      v-if="inspectedNode.alias || inspectedNode.remark"
                      type="button"
                      class="asset-jump-btn"
                      :disabled="aliasSaving"
                      @click="clearAlias"
                    >清除</button>
                    <button type="button" class="asset-jump-btn" :disabled="aliasSaving" @click="aliasEditing = false">取消</button>
                  </div>
                </template>
                <template v-else-if="inspectedNode.alias || inspectedNode.remark">
                  <div v-if="inspectedNode.alias" class="alias-display-name">{{ inspectedNode.alias }}</div>
                  <p v-if="inspectedNode.remark" class="alias-display-remark">{{ inspectedNode.remark }}</p>
                </template>
                <p v-else class="alias-placeholder">
                  为 IP/端口标注业务含义（如第三方接口或专属数据库），保存后全团队拓扑卡片共享生效。
                </p>
              </div>

              <div class="inspector-metric-grid">
                <div class="ins-metric-card">
                  <span>{{ inspectedNode.external ? '客户端调用流量' : '调用流量' }}</span>
                  <strong>{{ metric(inspectedNode.rpm) }} <small>RPM</small></strong>
                </div>
                <div class="ins-metric-card" :class="{ 'is-danger': inspectedNode.errorRate > 0 }">
                  <span>错误率</span>
                  <strong>{{ metric(inspectedNode.errorRate) }} <small>%</small></strong>
                </div>
                <div class="ins-metric-card" :class="{ 'is-warning': (inspectedNode.p95Ms ?? 0) >= 500 }">
                  <span>{{ inspectedNode.p95Ms != null ? 'P95 耗时' : '平均耗时' }}</span>
                  <strong>{{ metric(inspectedNode.p95Ms ?? inspectedNode.avgMs) }} <small>ms</small></strong>
                </div>
                <div class="ins-metric-card">
                  <span>{{ inspectedNode.external ? '调用方服务数' : inspectedNode.apdex != null ? 'Apdex 指数' : '拓扑连接度' }}</span>
                  <strong v-if="inspectedNode.external">{{ inspectedNode.inDegree }} <small>个服务</small></strong>
                  <strong v-else-if="inspectedNode.apdex != null">{{ metric(inspectedNode.apdex) }}</strong>
                  <strong v-else>入 {{ inspectedNode.inDegree }} · 出 {{ inspectedNode.outDegree }}</strong>
                </div>
              </div>

              <!-- External Middleware Actions -->
              <div v-if="inspectedNode.external" class="inspector-actions">
                <button
                  type="button"
                  class="ins-btn is-aiops"
                  data-testid="topology-ext-ai-diagnose"
                  @click="diagnoseInspectedNode"
                >✦ AI 穿透研判</button>
                <button
                  type="button"
                  class="ins-btn"
                  data-testid="topology-ext-ai-chat"
                  @click="chatInspectedNode"
                >AI 深潜对话</button>
                <button
                  v-if="focusKey !== inspectedNode.id"
                  type="button"
                  class="ins-btn is-primary"
                  @click="selectFocus(inspectedNode.id)"
                >聚焦调用该中间件的服务</button>
                <button
                  v-else
                  type="button"
                  class="ins-btn"
                  @click="selectFocus('all')"
                >恢复全局拓扑</button>

                <button
                  v-if="traceReady && nodeCallers.length"
                  type="button"
                  class="ins-btn"
                  @click="emit('search', nodeCallers[0]!.raw, false)"
                >检索中间件调用链路</button>
                <button
                  v-if="traceReady && inspectedNode.failedRequests > 0 && nodeCallers.length"
                  type="button"
                  class="ins-btn is-danger"
                  @click="emit('search', nodeCallers[0]!.raw, true)"
                >追踪中间件异常链路</button>
                <button
                  v-if="inspectedNode.hostKey"
                  type="button"
                  class="ins-btn"
                  :class="{ 'is-blast-btn': blastRadiusHost === inspectedNode.hostKey }"
                  data-testid="toggle-blast-radius-btn"
                  @click="toggleBlastRadius(inspectedNode.hostKey)"
                >{{ blastRadiusHost === inspectedNode.hostKey ? '退出单机故障推演' : '⚡ 单机故障爆炸半径' }}</button>
              </div>

              <!-- In-Cluster Service Actions -->
              <div v-else class="inspector-actions">
                <button
                  type="button"
                  class="ins-btn is-aiops"
                  data-testid="topology-svc-ai-diagnose"
                  @click="diagnoseInspectedNode"
                >✦ AI 全链路研判</button>
                <button
                  type="button"
                  class="ins-btn"
                  data-testid="topology-svc-ai-chat"
                  @click="chatInspectedNode"
                >AI 深潜对话</button>
                <button
                  v-if="focusKey !== inspectedNode.id"
                  type="button"
                  class="ins-btn is-primary"
                  @click="selectFocus(inspectedNode.id)"
                >以此服务聚焦邻域</button>
                <button
                  v-else
                  type="button"
                  class="ins-btn"
                  @click="selectFocus('all')"
                >恢复全局拓扑</button>

                <button
                  type="button"
                  class="ins-btn"
                  @click="emit('openServiceView', inspectedNode.name, inspectedNode.serviceNamespace, 'service')"
                >服务概览</button>
                <button
                  type="button"
                  class="ins-btn"
                  @click="emit('openServiceView', inspectedNode.name, inspectedNode.serviceNamespace, 'endpoints')"
                >慢端点</button>
                <button
                  type="button"
                  class="ins-btn"
                  @click="emit('openServiceView', inspectedNode.name, inspectedNode.serviceNamespace, 'instances')"
                >Pod 实例</button>
                <button
                  v-if="traceReady"
                  type="button"
                  class="ins-btn"
                  @click="emit('searchServiceTraces', inspectedNode.name, inspectedNode.serviceNamespace, false, inspectedNode.browserEntry && inspectedNode.inDegree === 0)"
                >检索服务链路</button>
                <button
                  v-if="traceReady && inspectedNode.failedRequests > 0"
                  type="button"
                  class="ins-btn is-danger"
                  @click="emit('searchServiceTraces', inspectedNode.name, inspectedNode.serviceNamespace, true, inspectedNode.browserEntry && inspectedNode.inDegree === 0)"
                >追踪异常链路</button>
              </div>

              <!-- OpsHub Correlated Assets & Drill-Down Panel (External Middleware Only) -->
              <div v-if="inspectedNode.external" class="inspector-asset-panel" data-testid="external-asset-panel">
                <div class="asset-panel-head">
                  <h4>平台纳管资产联动</h4>
                  <span
                    class="asset-match-badge"
                    :class="{ 'is-matched': Boolean(inspectedNode.linkedHost || inspectedNode.linkedDatabases.length || inspectedNode.linkedMonitors.length) }"
                  >
                    {{ inspectedNode.linkedHost || inspectedNode.linkedDatabases.length || inspectedNode.linkedMonitors.length ? '已自动撞库关联' : '待纳管' }}
                  </span>
                </div>

                <!-- Matched Host Card -->
                <div v-if="inspectedNode.linkedHost" class="linked-asset-card">
                  <div class="linked-asset-top">
                    <div>
                      <span class="asset-kind-tag">宿主机</span>
                      <strong>{{ inspectedNode.linkedHost.name }}</strong>
                      <small class="asset-ip-sub">{{ inspectedNode.linkedHost.ip }}</small>
                    </div>
                    <span class="asset-online-dot" :class="inspectedNode.linkedHost.online ? 'is-online' : 'is-offline'">
                      {{ inspectedNode.linkedHost.online ? '在线' : '离线' }}
                    </span>
                  </div>
                  <div class="host-usage-bars">
                    <div class="usage-item">
                      <span>CPU {{ inspectedNode.linkedHost.cpuUsage.toFixed(1) }}%</span>
                      <i class="usage-track"><b :style="{ width: `${Math.min(100, inspectedNode.linkedHost.cpuUsage)}%` }" /></i>
                    </div>
                    <div class="usage-item">
                      <span>内存 {{ inspectedNode.linkedHost.memoryUsage.toFixed(1) }}%</span>
                      <i class="usage-track"><b :class="{ 'is-warn': inspectedNode.linkedHost.memoryUsage >= 80 }" :style="{ width: `${Math.min(100, inspectedNode.linkedHost.memoryUsage)}%` }" /></i>
                    </div>
                    <div class="usage-item">
                      <span>磁盘 {{ inspectedNode.linkedHost.diskUsage.toFixed(1) }}%</span>
                      <i class="usage-track"><b :class="{ 'is-warn': inspectedNode.linkedHost.diskUsage >= 80 }" :style="{ width: `${Math.min(100, inspectedNode.linkedHost.diskUsage)}%` }" /></i>
                    </div>
                  </div>
                  <div class="linked-asset-btns">
                    <button
                      v-if="inspectedNode.linkedHost.canView"
                      type="button"
                      class="asset-jump-btn"
                      @click="openHostDetail(inspectedNode.linkedHost.id)"
                    >查看宿主机详情</button>
                    <button
                      v-if="inspectedNode.linkedHost.canTerminal && inspectedNode.linkedHost.osType !== 'windows'"
                      type="button"
                      class="asset-jump-btn is-accent"
                      @click="openHostTerminal(inspectedNode.linkedHost)"
                    >WebSSH 终端</button>
                  </div>
                </div>

                <!-- Matched Database Instances -->
                <div v-for="db in inspectedNode.linkedDatabases" :key="db.id" class="linked-asset-card">
                  <div class="linked-asset-top">
                    <div>
                      <span class="asset-kind-tag is-db">{{ db.dbType.toUpperCase() }}</span>
                      <strong>{{ db.name }}</strong>
                      <small class="asset-ip-sub">
                        :{{ db.port }}{{ db.defaultDatabase ? ` / ${db.defaultDatabase}` : '' }}{{ db.version ? ` · ${db.version}` : '' }}
                      </small>
                    </div>
                    <span class="asset-online-dot" :class="db.status === 'enabled' ? 'is-online' : 'is-offline'">
                      {{ db.status === 'enabled' ? '已启用' : '已停用' }}
                    </span>
                  </div>
                  <div v-if="db.canView" class="linked-asset-btns">
                    <button type="button" class="asset-jump-btn is-accent" @click="openDatabaseWorkbench(db.id)">数据库工作台</button>
                    <button type="button" class="asset-jump-btn" @click="openDatabaseMonitor(db.id)">性能与会话诊断</button>
                  </div>
                </div>

                <!-- Matched Availability Monitors -->
                <div v-for="mon in inspectedNode.linkedMonitors" :key="mon.id" class="linked-asset-card">
                  <div class="linked-asset-top">
                    <div>
                      <span class="asset-kind-tag is-probe">探针</span>
                      <strong>{{ mon.name }}</strong>
                      <small v-if="mon.responseTime" class="asset-ip-sub">{{ mon.responseTime }} ms</small>
                    </div>
                    <span class="asset-online-dot" :class="mon.status === 'normal' || mon.status === 'up' ? 'is-online' : 'is-offline'">
                      {{ mon.status === 'normal' || mon.status === 'up' ? '探测正常' : mon.status }}
                    </span>
                  </div>
                </div>

                <!-- Unmanaged / Partially Managed External Node 1-Click Pre-filled Onboarding -->
                <div
                  v-if="!inspectedNode.linkedHost || (canOnboardAsDatabase(inspectedNode.middlewareType) && !inspectedNode.linkedDatabases.length) || !inspectedNode.linkedMonitors.length"
                  class="linked-asset-empty"
                  data-testid="external-onboard-actions"
                >
                  <p v-if="!inspectedNode.linkedHost && !inspectedNode.linkedDatabases.length && !inspectedNode.linkedMonitors.length">
                    该集群外节点暂未匹配到平台资产。点击下方按钮将自动携带 IP、端口与协议类型打开新增弹窗完成一键纳管：
                  </p>
                  <div class="linked-asset-btns">
                    <button
                      v-if="!inspectedNode.linkedHost"
                      type="button"
                      class="asset-jump-btn"
                      data-testid="onboard-host-btn"
                      @click="onboardExternalHost(inspectedNode)"
                    >+ 一键纳管主机</button>
                    <button
                      v-if="!inspectedNode.linkedDatabases.length && canOnboardAsDatabase(inspectedNode.middlewareType)"
                      type="button"
                      class="asset-jump-btn is-accent"
                      data-testid="onboard-db-btn"
                      @click="onboardExternalDatabase(inspectedNode)"
                    >+ 一键纳管数据库</button>
                    <button
                      v-if="!inspectedNode.linkedMonitors.length"
                      type="button"
                      class="asset-jump-btn"
                      data-testid="onboard-probe-btn"
                      @click="onboardExternalMonitor(inspectedNode)"
                    >+ 一键建拨测探针</button>
                  </div>
                </div>
              </div>

              <!-- Recent Trace Observed db.name / Queues / Slow Operations Panel (External Middleware Only) -->
              <div
                v-if="inspectedNode.external && traceReady"
                class="inspector-asset-panel inspector-insights-panel"
                data-testid="external-insights-panel"
              >
                <div class="asset-panel-head">
                  <h4>链路观测库名与慢操作样本</h4>
                  <span class="asset-match-badge">
                    {{ insightsLoading ? '采样中…' : externalInsights ? `${externalInsights.matchedSpans} 个片段` : '实时采样' }}
                  </span>
                </div>

                <p v-if="insightsLoading && !externalInsights" class="alias-placeholder">
                  正在抽样最近调用链中的库名、队列及慢操作…
                </p>
                <template v-else-if="externalInsights && (externalInsights.targets.length || externalInsights.operations.length)">
                  <div v-if="externalInsights.targets.length" class="insights-targets-wrap">
                    <span class="insights-sub-label">{{ observedTargetKindTitle(inspectedNode.middlewareType) }}</span>
                    <div class="insights-target-chips">
                      <span
                        v-for="t in externalInsights.targets"
                        :key="t.name"
                        class="insight-target-chip"
                        :class="{ 'is-err': t.errorCount > 0 }"
                        :title="`调用服务：${t.services.join(', ')} · 最高耗时 ${t.maxMs}ms`"
                      >
                        <code>{{ t.name }}</code>
                        <small>{{ t.services.length }} 服务</small>
                      </span>
                    </div>
                  </div>

                  <div v-if="externalInsights.operations.length" class="insights-ops-wrap">
                    <span class="insights-sub-label">慢操作与异常调用样本（一键直达瀑布图）</span>
                    <ul class="insights-op-list">
                      <li v-for="op in externalInsights.operations.slice(0, 5)" :key="`${op.serviceName}-${op.operation}-${op.targetName}`" class="insight-op-item">
                        <div class="insight-op-top">
                          <strong class="insight-op-name" :title="op.operation">{{ op.operation }}</strong>
                          <span class="insight-op-ms" :class="{ 'is-err': op.errorCount > 0, 'is-slow': op.maxMs >= 500 }">
                            {{ op.errorCount > 0 ? '报错 · ' : '' }}{{ Math.round(op.maxMs) }} ms
                          </span>
                        </div>
                        <div class="insight-op-bottom">
                          <span class="insight-op-caller">{{ op.serviceName }}<template v-if="op.targetName"> · {{ op.targetName }}</template></span>
                          <button
                            v-if="op.sampleTraceId"
                            type="button"
                            class="insight-trace-btn"
                            data-testid="insight-open-trace-btn"
                            @click="emit('openTrace', op.sampleTraceId, op.sampleSpanId)"
                          >定位瀑布图 →</button>
                        </div>
                      </li>
                    </ul>
                  </div>
                </template>
                <p v-else class="alias-placeholder">
                  当前抽样窗口内暂未提取到库名或慢操作详情（可直接点击上方「检索中间件调用链路」查看全量轨迹）。
                </p>
              </div>

              <div class="inspector-relations">
                <div class="relation-block">
                  <h4>上游调用方 <span>{{ nodeCallers.length }}</span></h4>
                  <ul v-if="nodeCallers.length" class="relation-list">
                    <li v-for="item in nodeCallers" :key="item.id">
                      <button type="button" class="relation-row-btn" @click="handleSelectEdge(item)">
                        <span class="rel-name">{{ item.sourceName }}</span>
                        <span class="rel-metrics">
                          {{ metric(item.rpm) }} RPM
                          <em v-if="item.failedRequests > 0" class="rel-err">· {{ metric(item.errorRate) }}% 错</em>
                          <em v-else-if="item.p95Ms != null || item.avgMs != null">· {{ Math.round(item.p95Ms ?? item.avgMs ?? 0) }}ms</em>
                        </span>
                      </button>
                    </li>
                  </ul>
                  <p v-else class="relation-empty">当前范围无入向调用方（入口节点）</p>
                </div>

                <div class="relation-block">
                  <h4>下游依赖方 <span>{{ nodeCallees.length }}</span></h4>
                  <ul v-if="nodeCallees.length" class="relation-list">
                    <li v-for="item in nodeCallees" :key="item.id">
                      <button type="button" class="relation-row-btn" @click="handleSelectEdge(item)">
                        <span class="rel-name">{{ item.targetName }}</span>
                        <span class="rel-metrics">
                          {{ metric(item.rpm) }} RPM
                          <em v-if="item.failedRequests > 0" class="rel-err">· {{ metric(item.errorRate) }}% 错</em>
                          <em v-else-if="item.p95Ms != null || item.avgMs != null">· {{ Math.round(item.p95Ms ?? item.avgMs ?? 0) }}ms</em>
                        </span>
                      </button>
                    </li>
                  </ul>
                  <p v-else class="relation-empty">当前范围无下游服务调用（终端节点）</p>
                </div>
              </div>
            </template>

            <!-- Edge Inspector -->
            <template v-else-if="inspectedEdge">
              <div class="inspector-head">
                <div class="inspector-title-wrap">
                  <span class="inspector-eyebrow">服务间调用关系</span>
                  <h3>调用边实时指标</h3>
                </div>
                <div class="inspector-head-right">
                  <span class="health-pill" :class="`is-${inspectedEdge.health}`">
                    {{ healthLabel(inspectedEdge.health) }}
                  </span>
                  <button type="button" class="inspector-close" aria-label="关闭检视面板" @click="clearInspector">×</button>
                </div>
              </div>

              <div class="edge-route-banner">
                <button type="button" class="route-endpoint" @click="inspectNodeById(inspectedEdge.sourceId)">
                  <small>调用方 (Client)</small>
                  <strong>{{ inspectedEdge.sourceName }}</strong>
                </button>
                <span class="route-arrow" aria-hidden="true">→</span>
                <button type="button" class="route-endpoint" @click="inspectNodeById(inspectedEdge.targetId)">
                  <small>被调方 (Server)</small>
                  <strong>{{ inspectedEdge.targetName }}</strong>
                </button>
              </div>

              <div class="inspector-metric-grid">
                <div class="ins-metric-card">
                  <span>调用流量</span>
                  <strong>{{ metric(inspectedEdge.rpm) }} <small>RPM</small></strong>
                </div>
                <div class="ins-metric-card" :class="{ 'is-danger': inspectedEdge.failedRequests > 0 }">
                  <span>错误率</span>
                  <strong>{{ metric(inspectedEdge.errorRate) }} <small>%</small></strong>
                </div>
                <div class="ins-metric-card">
                  <span>平均响应</span>
                  <strong>{{ metric(inspectedEdge.avgMs) }} <small>ms</small></strong>
                </div>
                <div class="ins-metric-card" :class="{ 'is-warning': (inspectedEdge.p95Ms ?? 0) >= 500 }">
                  <span>P95 延迟</span>
                  <strong>{{ metric(inspectedEdge.p95Ms) }} <small>ms</small></strong>
                </div>
              </div>

              <p class="edge-volume-note">
                统计时段累计 <strong>{{ requestCount(inspectedEdge.requests) }}</strong> 次调用，其中失败
                <strong :class="{ 'apm-error': inspectedEdge.failedRequests > 0 }">{{ requestCount(inspectedEdge.failedRequests) }}</strong> 次。
              </p>

              <div class="inspector-actions is-stacked">
                <button
                  type="button"
                  class="ins-btn is-aiops"
                  data-testid="topology-edge-ai-diagnose"
                  @click="diagnoseInspectedEdge"
                >✦ AI 研判此调用边</button>
                <template v-if="traceReady">
                  <button
                    v-if="inspectedEdge.failedRequests > 0"
                    type="button"
                    class="ins-btn is-danger"
                    @click="emit('search', inspectedEdge.raw, true)"
                  >追踪此调用失败瀑布图</button>
                  <button
                    type="button"
                    class="ins-btn is-primary"
                    @click="emit('search', inspectedEdge.raw, false)"
                  >追踪此调用全部链路</button>
                </template>
                <p v-else class="apm-note">链路查询服务尚未就绪</p>
              </div>
            </template>
          </aside>
        </div>

        <p class="apm-note topology-note">
          流向从左至右代表上游调用方指向下游被调服务；绯红脉冲表示存在失败请求，琥珀流光表示慢调用（P95 ≥ 500ms）。
          <template v-if="filteredCanvasDropped > 0">已隐藏 {{ filteredCanvasDropped }} 条低频健康心跳关系。</template>
          <template v-if="edges.length > diagramLimit">画布展示流量与风险优先的前 {{ diagramLimit }} 条关系。</template>
          <template v-if="result && result.total > result.edges.length">当前返回 {{ result.edges.length }} / {{ result.total }} 条，聚焦服务可展开完整邻域。</template>
        </p>

        <!-- Bi-directionally Linked & Sortable Golden Signals Table -->
        <div class="apm-scroll topology-table-wrap">
          <table class="apm-table topology-table" aria-label="调用关系列表">
            <thead>
              <tr>
                <th scope="col">调用方 → 被调方</th>
                <th scope="col">
                  <button type="button" class="apm-column" @click="toggleTableSort('rpm')">
                    流量（RPM） <span>{{ sortIndicator('rpm') }}</span>
                  </button>
                </th>
                <th scope="col">
                  <button type="button" class="apm-column" @click="toggleTableSort('errorRate')">
                    失败 / 错误率 <span>{{ sortIndicator('errorRate') }}</span>
                  </button>
                </th>
                <th scope="col">
                  <button type="button" class="apm-column" @click="toggleTableSort('avgMs')">
                    平均耗时（ms） <span>{{ sortIndicator('avgMs') }}</span>
                  </button>
                </th>
                <th scope="col">
                  <button type="button" class="apm-column" @click="toggleTableSort('p95Ms')">
                    P95（ms） <span>{{ sortIndicator('p95Ms') }}</span>
                  </button>
                </th>
                <th scope="col">链路</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="edge in sortedTableEdges"
                :key="edgeId(edge)"
                :class="{
                  'is-active-edge-row': inspectedEdge?.id === edgeId(edge),
                  'is-error-edge-row': edge.failedRequests > 0
                }"
                @mouseenter="hoveredTableEdgeId = edgeId(edge)"
                @mouseleave="hoveredTableEdgeId = ''"
                @click="selectEdgeFromTable(edge)"
              >
                <td>
                  <div class="table-call-pair">
                    <span class="edge-status-dot" :class="`is-${evaluateEdgeHealth(edge)}`" aria-hidden="true" />
                    <button type="button" class="apm-link" @click.stop="selectFocus(id(edge.source))">{{ label(edge.source) }}</button>
                    <span aria-hidden="true" class="topology-arrow">→</span>
                    <button type="button" class="apm-link" @click.stop="selectFocus(id(edge.target))">{{ label(edge.target) }}</button>
                    <span v-if="isExternalService(edge.target)" class="table-external-tag">集群外</span>
                  </div>
                </td>
                <td>
                  <div class="rpm-bar-cell">
                    <span>{{ metric(edge.rpm) }}</span>
                    <span class="rpm-micro-track" aria-hidden="true">
                      <i :style="{ width: `${rpmBarPercent(edge.rpm)}%` }" />
                    </span>
                  </div>
                </td>
                <td :class="{ 'apm-error': edge.failedRequests > 0 }">
                  {{ requestCount(edge.failedRequests) }} · {{ metric(edge.errorRate) }}%
                </td>
                <td :class="{ 'slow-cell': (edge.avgMs ?? 0) >= 250 }">{{ metric(edge.avgMs) }}</td>
                <td :class="{ 'slow-cell': (edge.p95Ms ?? 0) >= 500 }">{{ metric(edge.p95Ms) }}</td>
                <td @click.stop>
                  <div v-if="traceReady" class="topology-trace-actions">
                    <button type="button" class="apm-link" @click="emit('search', edge, false)">查链路</button>
                    <button v-if="edge.failedRequests > 0" type="button" class="apm-link is-danger-link" @click="emit('search', edge, true)">查失败链路</button>
                  </div>
                  <span v-else class="apm-note">尚未就绪</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <p v-else-if="!loading && !failure" class="apm-empty" role="status">
        {{ filter ? '没有匹配的调用关系。' : result?.coverage === 'empty' ? '当前范围暂无拓扑采集样本。' : '本时段没有可确认归属的服务调用，可扩大时段或清除服务筛选。' }}
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  getApmExternalInsights,
  getApmTopology,
  saveApmExternalAlias,
  type ApmExternalInsights,
  type ApmLinkedHost,
  type ApmServiceIdentity,
  type ApmServiceQuery,
  type ApmTopologyEdge
} from '@/api/kubernetesApm'
import { metric, observedTime, requestCount, useApmResult } from './apmPresentation'
import {
  buildTopologyGraphModel,
  classifyExternalCategory,
  computeHostBlastRadius,
  evaluateEdgeHealth,
  formatTopologyServiceLabel,
  isExternalTopologyIdentity,
  topologyServiceId,
  type ExternalCategoryFilter,
  type PositionedTopologyEdge,
  type PositionedTopologyNode,
  type TopologyHealth,
  type TopologyLayoutMode
} from './apmTopologyGraph'
import { parseCanonicalExternalPeer } from './traceServiceGraph'
import { openAIOpsDiagnosis, openAIOpsInvestigationChat } from '@/stores/aiopsDrawer'

const ApmTopologyCanvas = defineAsyncComponent(() => import('./ApmTopologyCanvas.vue'))

const props = defineProps<{
  clusterId: number
  query: ApmServiceQuery
  depth: 1 | 2
  traceReady: boolean
  revision: number
}>()

const emit = defineEmits<{
  select: [name: string, group: string]
  depth: [value: 1 | 2]
  search: [edge: ApmTopologyEdge, errorsOnly: boolean]
  openServiceView: [name: string, group: string, targetView: 'service' | 'endpoints' | 'instances']
  searchServiceTraces: [name: string, group: string, errorsOnly: boolean, browserEntry?: boolean]
  openTrace: [traceId: string, spanId: string]
}>()

const router = useRouter()
const diagramLimit = 120
const filter = ref('')
// Default directly to Dark War-Room theme as requested by user, with 1-click toggle to light!
const theme = ref<'dark' | 'light'>('dark')
const layoutMode = ref<TopologyLayoutMode>('layered')
const particles = ref(true)
const externalFilter = ref<ExternalCategoryFilter>('all')
const showExternal = computed(() => externalFilter.value !== 'hidden')
const spotlightAnomaly = ref(false)
const hideLowTraffic = ref(false)
const simplifyInfraEdges = ref(false)
const blastRadiusHost = ref('')
const fullscreen = ref(false)

const inspectedNodeId = ref('')
const inspectedEdgeId = ref('')
const hoveredTableEdgeId = ref('')

// Business alias inline editor state
const aliasEditing = ref(false)
const aliasDraft = ref('')
const remarkDraft = ref('')
const aliasSaving = ref(false)
const aliasError = ref('')

// Lazy external trace insights state
const externalInsights = ref<ApmExternalInsights | null>(null)
const insightsLoading = ref(false)
let insightsController: AbortController | undefined

type TableSortKey = 'rpm' | 'errorRate' | 'avgMs' | 'p95Ms'
const tableSort = ref<TableSortKey>('rpm')
const tableOrder = ref<'asc' | 'desc'>('desc')

const canvasRef = ref<{ fitToViewport?: () => void; centerOnNode?: (id: string) => void } | null>(null)

const { result, loading, failure, refresh } = useApmResult(
  () => JSON.stringify([props.clusterId, props.query, props.depth, props.revision]),
  signal => getApmTopology(props.clusterId, { ...props.query, depth: props.depth }, signal)
)

const id = (service: ApmServiceIdentity) => topologyServiceId(service)
const rawNodeMap = computed(() => new Map((result.value?.nodes ?? []).map(n => [id(n), n])))
const label = (service: ApmServiceIdentity) =>
  formatTopologyServiceLabel(service, props.query.namespace, rawNodeMap.value.get(id(service)))
const edgeId = (edge: ApmTopologyEdge) => `${id(edge.source)}->${id(edge.target)}`

const focus = computed(() => ({ name: props.query.serviceName, serviceNamespace: props.query.serviceNamespace }))
const focusKey = computed(() => (focus.value.name ? id(focus.value) : ''))

const serviceOptions = computed(() => {
  const options = result.value?.services ?? []
  return !focusKey.value || options.some(item => id(item) === focusKey.value) ? options : [focus.value, ...options]
})

const isExternalService = (service: ApmServiceIdentity) =>
  isExternalTopologyIdentity(service, rawNodeMap.value.get(id(service)))

const externalServiceCategory = (service: ApmServiceIdentity) => {
  const meta = rawNodeMap.value.get(id(service))
  const parsed = !service.serviceNamespace ? parseCanonicalExternalPeer(service.name) : null
  return classifyExternalCategory(meta?.category, meta?.middlewareType || parsed?.middlewareType)
}

const totalExternalCount = computed(() => {
  const extIds = new Set<string>()
  for (const e of result.value?.edges ?? []) {
    if (isExternalService(e.target)) extIds.add(id(e.target))
  }
  return extIds.size
})

const edges = computed(() => {
  const pattern = filter.value.toLowerCase()
  return (result.value?.edges ?? []).filter(edge => {
    const extTarget = isExternalService(edge.target)
    const extSource = isExternalService(edge.source)
    if (extTarget || extSource) {
      if (externalFilter.value === 'hidden') return false
      if (externalFilter.value !== 'all') {
        const cat = extTarget ? externalServiceCategory(edge.target) : externalServiceCategory(edge.source)
        if (cat !== externalFilter.value) return false
      }
    }
    return [edge.source, edge.target].some(service => label(service).toLowerCase().includes(pattern))
  })
})

const canvasEdges = computed(() => {
  let list = edges.value
  if (hideLowTraffic.value && list.length > 4) {
    const filtered = list.filter(e => evaluateEdgeHealth(e) !== 'healthy' || (e.rpm || 0) >= 1)
    if (filtered.length > 0) list = filtered
  }
  // Prioritize anomalous edges first so diagramLimit never drops a failing call!
  const prioritized = [...list].sort((a, b) => {
    const ha = evaluateEdgeHealth(a) === 'error' ? 2 : evaluateEdgeHealth(a) === 'slow' ? 1 : 0
    const hb = evaluateEdgeHealth(b) === 'error' ? 2 : evaluateEdgeHealth(b) === 'slow' ? 1 : 0
    return hb - ha || (b.rpm || 0) - (a.rpm || 0)
  })
  return prioritized.slice(0, diagramLimit)
})

const filteredCanvasDropped = computed(() => Math.max(0, edges.value.length - canvasEdges.value.length))

const model = computed(() =>
  buildTopologyGraphModel({
    edges: canvasEdges.value,
    allEdges: edges.value,
    rawNodes: result.value?.nodes,
    currentNamespace: props.query.namespace,
    focusId: focusKey.value,
    layoutMode: layoutMode.value
  })
)

const graphStats = computed(() => model.value.stats)
const activeBlastRadius = computed(() =>
  blastRadiusHost.value ? computeHostBlastRadius(model.value, blastRadiusHost.value) : null
)

const inspectedNode = computed<PositionedTopologyNode | null>(
  () => model.value.nodes.find(n => n.id === inspectedNodeId.value) || null
)
const inspectedEdge = computed<PositionedTopologyEdge | null>(
  () => model.value.edges.find(e => e.id === inspectedEdgeId.value) || null
)

const nodeCallers = computed(() =>
  inspectedNode.value
    ? model.value.edges
        .filter(e => e.targetId === inspectedNode.value!.id)
        .sort((a, b) => b.failedRequests - a.failedRequests || b.rpm - a.rpm)
    : []
)
const nodeCallees = computed(() =>
  inspectedNode.value
    ? model.value.edges
        .filter(e => e.sourceId === inspectedNode.value!.id)
        .sort((a, b) => b.failedRequests - a.failedRequests || b.rpm - a.rpm)
    : []
)

const maxTableRpm = computed(() => Math.max(1, ...edges.value.map(e => e.rpm || 0)))
const rpmBarPercent = (rpm: number) => Math.min(100, Math.max(4, Math.round(((rpm || 0) / maxTableRpm.value) * 100)))

const sortedTableEdges = computed(() => {
  const key = tableSort.value
  const dir = tableOrder.value === 'asc' ? 1 : -1
  return [...edges.value].sort((a, b) => {
    const av = key === 'errorRate' ? a.errorRate : key === 'avgMs' ? (a.avgMs ?? -1) : key === 'p95Ms' ? (a.p95Ms ?? -1) : a.rpm
    const bv = key === 'errorRate' ? b.errorRate : key === 'avgMs' ? (b.avgMs ?? -1) : key === 'p95Ms' ? (b.p95Ms ?? -1) : b.rpm
    if (av !== bv) return (av - bv) * dir
    return b.failedRequests - a.failedRequests || b.rpm - a.rpm
  })
})

function toggleTableSort(key: TableSortKey) {
  if (tableSort.value === key) {
    tableOrder.value = tableOrder.value === 'desc' ? 'asc' : 'desc'
  } else {
    tableSort.value = key
    tableOrder.value = 'desc'
  }
}

const sortIndicator = (key: TableSortKey) =>
  tableSort.value === key ? (tableOrder.value === 'asc' ? '↑' : '↓') : '↕'

const healthLabel = (h: TopologyHealth) =>
  h === 'error' ? '存在错误' : h === 'slow' ? '响应偏慢' : '运行正常'

function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
}

function resetSpotlightFilters() {
  spotlightAnomaly.value = false
  hideLowTraffic.value = false
  simplifyInfraEdges.value = false
  blastRadiusHost.value = ''
}

function toggleExternalQuick() {
  externalFilter.value = externalFilter.value === 'hidden' ? 'all' : 'hidden'
}

function toggleBlastRadius(hostKey: string) {
  const clean = hostKey.trim().toLowerCase()
  if (!clean) return
  blastRadiusHost.value = blastRadiusHost.value === clean ? '' : clean
}

function startEditAlias() {
  if (!inspectedNode.value) return
  aliasDraft.value = inspectedNode.value.alias || ''
  remarkDraft.value = inspectedNode.value.remark || ''
  aliasError.value = ''
  aliasEditing.value = true
}

function applyLocalAlias(canonical: string, alias: string, remark: string) {
  if (!result.value) return
  const list = result.value.nodes ? [...result.value.nodes] : []
  const idx = list.findIndex(n => n.name === canonical && !n.serviceNamespace)
  if (idx >= 0) {
    list[idx] = { ...list[idx]!, alias, remark }
  } else {
    list.push({ name: canonical, serviceNamespace: '', external: true, alias, remark })
  }
  result.value = { ...result.value, nodes: list }
}

async function submitAlias() {
  const node = inspectedNode.value
  if (!node || !node.external || aliasSaving.value) return
  aliasSaving.value = true
  aliasError.value = ''
  try {
    const saved = await saveApmExternalAlias(props.clusterId, {
      namespace: props.query.namespace,
      canonical: node.name,
      alias: aliasDraft.value,
      remark: remarkDraft.value
    })
    applyLocalAlias(node.name, saved?.alias ?? aliasDraft.value, saved?.remark ?? remarkDraft.value)
    aliasEditing.value = false
  } catch (err: any) {
    aliasError.value = err?.response?.data?.message || err?.message || '保存业务别名失败'
  } finally {
    aliasSaving.value = false
  }
}

async function clearAlias() {
  aliasDraft.value = ''
  remarkDraft.value = ''
  await submitAlias()
}

const SUPPORTED_DB_MIDDLEWARES = new Set([
  'postgresql',
  'mysql',
  'mariadb',
  'redis',
  'elasticsearch',
  'opensearch',
  'mongodb',
  'clickhouse',
  'oracle',
  'sqlserver'
])

const DEFAULT_DB_PORTS: Record<string, number> = {
  postgresql: 5432,
  mysql: 3306,
  mariadb: 3306,
  redis: 6379,
  elasticsearch: 9200,
  opensearch: 9200,
  mongodb: 27017,
  clickhouse: 8123,
  oracle: 1521,
  sqlserver: 1433
}

const canOnboardAsDatabase = (mType: string) => SUPPORTED_DB_MIDDLEWARES.has((mType || '').toLowerCase())

function onboardExternalHost(node: PositionedTopologyNode) {
  const ip = node.resolvedIp || node.host
  const suggestedName = node.alias || (ip ? `${props.query.namespace}-${ip}` : node.name)
  navigateToAsset('/asset/hosts', {
    prefillCreate: '1',
    prefillIp: ip,
    prefillName: suggestedName
  })
}

function onboardExternalDatabase(node: PositionedTopologyNode) {
  const rawType = (node.middlewareType || '').toLowerCase()
  const dbType = rawType === 'opensearch' ? 'elasticsearch' : rawType === 'mariadb' ? 'mysql' : rawType
  const host = node.resolvedIp || node.host
  const port = node.port || DEFAULT_DB_PORTS[rawType] || 5432
  const tail = host.split('.').pop() || 'ext'
  const suggestedName = node.alias || `${props.query.namespace}-${dbType}-${tail}`
  navigateToAsset('/asset/databases', {
    prefillCreate: '1',
    prefillDbType: dbType,
    prefillHost: host,
    prefillPort: String(port),
    prefillName: suggestedName
  })
}

function onboardExternalMonitor(node: PositionedTopologyNode) {
  const mType = (node.middlewareType || '').toLowerCase()
  const host = node.resolvedIp || node.host
  const port = node.port
  let probeType = 'tcp'
  let target = node.endpoint || host
  if (mType === 'http') {
    probeType = 'http'
    const scheme = port === 443 || port === 8443 ? 'https' : 'http'
    const portSuffix = port && port !== 80 && port !== 443 ? `:${port}` : ''
    target = `${scheme}://${host}${portSuffix}`
  } else if (mType === 'postgresql') {
    probeType = 'postgres'
    target = `${host}:${port || 5432}`
  } else if (mType === 'mysql' || mType === 'mariadb') {
    probeType = 'mysql'
    target = `${host}:${port || 3306}`
  } else if (mType === 'redis') {
    probeType = 'redis'
    target = `${host}:${port || 6379}`
  } else if (mType === 'mongodb') {
    probeType = 'mongodb'
    target = `${host}:${port || 27017}`
  } else if (mType === 'oracle') {
    probeType = 'oracle'
    target = `${host}:${port || 1521}`
  } else if (mType === 'sqlserver') {
    probeType = 'sqlserver'
    target = `${host}:${port || 1433}`
  } else if (mType === 'kafka') {
    probeType = 'kafka'
    target = `${host}:${port || 9092}`
  } else if (mType === 'elasticsearch' || mType === 'opensearch' || mType === 'minio') {
    probeType = 'http'
    target = `http://${host}:${port || (mType === 'minio' ? 9000 : 9200)}`
  } else if (mType === 'rabbitmq') {
    probeType = port === 15672 ? 'rabbitmq' : 'tcp'
    target = `${host}:${port || 5672}`
  } else if (port > 0) {
    target = `${host}:${port}`
  }
  const suggestedName = node.alias || `${node.roleLabel} · ${host}${port ? `:${port}` : ''}`
  navigateToAsset('/monitor/domain', {
    prefillCreate: '1',
    prefillType: probeType,
    prefillTarget: target,
    prefillName: suggestedName
  })
}

const observedTargetKindTitle = (mType: string) => {
  const t = (mType || '').toLowerCase()
  if (['rabbitmq', 'kafka', 'rocketmq', 'activemq'].includes(t)) return '观测到的 Exchange / Topic / 队列'
  if (t === 'minio') return '观测到的对象存储 Bucket'
  if (t === 'elasticsearch' || t === 'opensearch') return '观测到的索引与查询路径'
  if (t === 'http') return '观测到的外部 HTTP 接口路径（已自动脱敏）'
  return '观测到的访问数据库（db.name）与调用面'
}

async function fetchExternalNodeInsights(node: PositionedTopologyNode | null) {
  insightsController?.abort()
  externalInsights.value = null
  insightsLoading.value = false
  if (!node || !node.external || !props.traceReady || !props.clusterId || !props.query.namespace) {
    return
  }
  const topCallers = nodeCallers.value
    .slice(0, 3)
    .map(e => e.raw.source.name)
    .filter(Boolean)
  if (!topCallers.length) return
  const ctrl = new AbortController()
  insightsController = ctrl
  insightsLoading.value = true
  try {
    const data = await getApmExternalInsights(
      props.clusterId,
      {
        namespace: props.query.namespace,
        start: props.query.start,
        end: props.query.end,
        target: node.name,
        callers: topCallers.join(',')
      },
      ctrl.signal
    )
    if (!ctrl.signal.aborted && inspectedNode.value?.id === node.id) {
      externalInsights.value = data
    }
  } catch {
    if (!ctrl.signal.aborted) {
      externalInsights.value = null
    }
  } finally {
    if (insightsController === ctrl) {
      insightsLoading.value = false
    }
  }
}

watch(
  () => [inspectedNode.value?.id || '', props.traceReady, props.query.start, props.query.end] as const,
  () => {
    aliasEditing.value = false
    aliasError.value = ''
    void fetchExternalNodeInsights(inspectedNode.value)
  }
)

function handleSelectNode(node: PositionedTopologyNode) {
  inspectedEdgeId.value = ''
  inspectedNodeId.value = inspectedNodeId.value === node.id ? '' : node.id
}

function inspectNodeById(nodeId: string) {
  inspectedEdgeId.value = ''
  inspectedNodeId.value = nodeId
  canvasRef.value?.centerOnNode?.(nodeId)
}

function handleSelectEdge(edge: PositionedTopologyEdge) {
  inspectedNodeId.value = ''
  inspectedEdgeId.value = inspectedEdgeId.value === edge.id ? '' : edge.id
}

function selectEdgeFromTable(edge: ApmTopologyEdge) {
  const targetId = edgeId(edge)
  inspectedNodeId.value = ''
  inspectedEdgeId.value = inspectedEdgeId.value === targetId ? '' : targetId
}

function clearInspector() {
  inspectedNodeId.value = ''
  inspectedEdgeId.value = ''
}

function navigateToAsset(path: string, query?: Record<string, string>) {
  if (router) {
    router.push({ path, ...(query ? { query } : {}) })
  } else if (typeof window !== 'undefined') {
    const qs = query ? `?${new URLSearchParams(query).toString()}` : ''
    window.location.assign(`${path}${qs}`)
  }
}

function openHostDetail(hostId: number) {
  navigateToAsset(`/asset/hosts/${hostId}`)
}

function openHostTerminal(host: ApmLinkedHost) {
  if (typeof window === 'undefined') return
  try {
    const pending = JSON.parse(sessionStorage.getItem('dblClickHosts') || '[]')
    pending.push({
      id: host.id,
      name: host.name,
      ip: host.ip,
      osType: host.osType || 'linux',
      managementMode: host.managementMode || 'ssh',
      status: host.online ? 1 : 0
    })
    sessionStorage.setItem('dblClickHosts', JSON.stringify(pending))
  } catch {
    // Ignore sessionStorage restrictions
  }
  window.open(`${window.location.origin}/terminal`, '_blank')
}

function openDatabaseWorkbench(instanceId: number) {
  navigateToAsset('/asset/databases', { instanceId: String(instanceId) })
}

function openDatabaseMonitor(instanceId: number) {
  navigateToAsset('/monitor/databases', { instanceId: String(instanceId) })
}

function selectFocus(value: string) {
  filter.value = ''
  clearInspector()
  if (value === 'all') {
    emit('select', '', '')
    return
  }
  const option = serviceOptions.value.find(item => id(item) === value)
  emit('select', option?.name || '', option?.serviceNamespace || '')
}

function topologyWindowMinutes(): number {
  const diff = Math.round((Date.parse(props.query.end) - Date.parse(props.query.start)) / 60000)
  return Number.isFinite(diff) && diff >= 15 && diff <= 360 ? diff : 45
}

function diagnoseInspectedNode() {
  const node = inspectedNode.value
  if (!node || !props.clusterId || !props.query.namespace) return
  if (fullscreen.value) fullscreen.value = false
  if (node.external) {
    openAIOpsDiagnosis({
      scenario: 'k8s_trace',
      clusterId: props.clusterId,
      namespace: props.query.namespace,
      externalPeer: node.name,
      windowMinutes: topologyWindowMinutes(),
    })
    return
  }
  openAIOpsDiagnosis({
    scenario: 'k8s_trace',
    clusterId: props.clusterId,
    namespace: props.query.namespace,
    serviceName: node.name,
    serviceNamespace: node.serviceNamespace || undefined,
    windowMinutes: topologyWindowMinutes(),
  })
}

function chatInspectedNode() {
  const node = inspectedNode.value
  if (!node || !props.clusterId || !props.query.namespace) return
  if (fullscreen.value) fullscreen.value = false
  if (node.external) {
    const target = {
      scenario: 'k8s_trace' as const,
      clusterId: props.clusterId,
      namespace: props.query.namespace,
      externalPeer: node.name,
      windowMinutes: topologyWindowMinutes(),
    }
    const hostHint = node.linkedHost ? `（已关联宿主机 ${node.linkedHost.name} ${node.linkedHost.ip}）` : ''
    openAIOpsInvestigationChat(
      `请帮我排查集群 #${props.clusterId} 命名空间 ${props.query.namespace} 访问外部中间件 ${node.displayName} (${node.name})${hostHint} 的调用健康度、上游爆炸半径与慢操作，并联动检查底层关联宿主机或数据库状态`,
      target
    )
    return
  }
  const target = {
    scenario: 'k8s_trace' as const,
    clusterId: props.clusterId,
    namespace: props.query.namespace,
    serviceName: node.name,
    serviceNamespace: node.serviceNamespace || undefined,
    windowMinutes: topologyWindowMinutes(),
  }
  openAIOpsInvestigationChat(
    `请帮我分析集群 #${props.clusterId} 命名空间 ${props.query.namespace} 微服务 ${node.name} 的上下游调用拓扑、P95 延迟与报错链路，并联动核查容器日志和外部依赖状态`,
    target
  )
}

function diagnoseInspectedEdge() {
  const edge = inspectedEdge.value
  if (!edge || !props.clusterId || !props.query.namespace) return
  if (fullscreen.value) fullscreen.value = false
  const raw = edge.raw
  if (isExternalService(raw.target)) {
    openAIOpsDiagnosis({
      scenario: 'k8s_trace',
      clusterId: props.clusterId,
      namespace: props.query.namespace,
      externalPeer: raw.target.name,
      callerService: raw.source.name,
      windowMinutes: topologyWindowMinutes(),
    })
    return
  }
  openAIOpsDiagnosis({
    scenario: 'k8s_trace',
    clusterId: props.clusterId,
    namespace: props.query.namespace,
    serviceName: raw.target.name,
    serviceNamespace: raw.target.serviceNamespace || undefined,
    callerService: raw.source.name,
    windowMinutes: topologyWindowMinutes(),
  })
}

watch(
  () => [props.clusterId, props.query.namespace],
  () => {
    filter.value = ''
    clearInspector()
  }
)

const onKeyDown = (e: KeyboardEvent) => {
  if (e.key === 'Escape') {
    if (fullscreen.value) fullscreen.value = false
    else if (blastRadiusHost.value) blastRadiusHost.value = ''
    else if (inspectedNodeId.value || inspectedEdgeId.value) clearInspector()
  }
}

onMounted(() => window.addEventListener('keydown', onKeyDown))
onBeforeUnmount(() => {
  insightsController?.abort()
  window.removeEventListener('keydown', onKeyDown)
})
</script>

<style scoped>
.topology.is-fullscreen-shell {
  position: fixed;
  inset: 12px;
  z-index: 2100;
  overflow: auto;
  box-shadow: 0 24px 64px rgb(2 6 23 / 55%);
}

.topology-head {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: flex-start;
  gap: 10px 16px;
  margin-bottom: 12px;
}

.topology-title-block {
  flex: 1 1 320px;
  min-width: 0;
}

.topology-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-bottom: 4px;
}

.topology-kpi-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.topo-kpi-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #475569;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.topo-kpi-pill strong {
  color: #0f172a;
  font-weight: 600;
}

.topo-kpi-pill.is-danger {
  border-color: #fecaca;
  background: #fef2f2;
  color: #991b1b;
}

.topo-kpi-pill.is-danger strong {
  color: #b42318;
}

.topo-kpi-pill.is-warning {
  border-color: #fde68a;
  background: #fffbeb;
  color: #92400e;
}

.topo-kpi-pill.is-warning strong {
  color: #b45309;
}

.kpi-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.kpi-dot.is-danger {
  background: #ef4444;
}

.kpi-dot.is-warning {
  background: #f59e0b;
}

.topology-controls {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

.topology-controls .focus-select {
  width: min(260px, 100%);
}

.topology-controls .depth-select {
  width: 86px;
}

.topology-controls .filter-input {
  width: min(195px, 100%);
}

/* Cockpit Toolbar */
.cockpit-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 8px 10px;
  margin-bottom: 10px;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  background: #f8fafc;
}

.toolbar-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.segmented-bar {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 3px;
  border-radius: 8px;
  background: #e2e8f0;
}

.seg-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 26px;
  padding: 0 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #475569;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.seg-btn[aria-pressed='true'] {
  background: #0f172a;
  color: #fff;
}

.seg-btn.has-alert:not([aria-pressed='true']) {
  color: #b42318;
}

.seg-count {
  font-style: normal;
  padding: 0 5px;
  border-radius: 999px;
  background: rgb(244 63 94 / 18%);
  color: inherit;
  font-size: 11px;
  font-weight: 700;
}

.seg-btn[aria-pressed='true'] .seg-count {
  background: #f43f5e;
  color: #fff;
}

.cockpit-toggle-btn {
  height: 28px;
  padding: 0 11px;
  border: 1px solid #cbd5e1;
  border-radius: 7px;
  background: #fff;
  color: #1e293b;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.cockpit-toggle-btn:hover {
  border-color: #94a3b8;
  background: #f1f5f9;
}

.cockpit-toggle-btn.is-gold {
  border-color: #eab308;
  background: #fefce8;
  color: #854d0e;
}

/* Stage + Inspector Split Shell */
.cockpit-stage-shell {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  border-radius: 12px;
  border: 1px solid #1e293b;
  overflow: hidden;
  background: #070d19;
}

.cockpit-stage-shell.is-light {
  border-color: #cbd5e1;
  background: #f8fafc;
}

.cockpit-stage-shell.has-inspector {
  grid-template-columns: minmax(0, 1fr) 332px;
}

.topology-diagram {
  min-width: 0;
  overflow: hidden;
}

/* Inspector Panel */
.cockpit-inspector {
  --ins-bg: #0b1324;
  --ins-card: #111c33;
  --ins-border: rgb(148 163 184 / 18%);
  --ins-text: #f8fafc;
  --ins-sub: #94a3b8;

  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 16px;
  border-left: 1px solid var(--ins-border);
  background: var(--ins-bg);
  color: var(--ins-text);
  max-height: 580px;
  overflow-y: auto;
}

.topology.is-fullscreen-shell .cockpit-inspector {
  max-height: calc(100vh - 135px);
}

.cockpit-inspector.is-light {
  --ins-bg: #ffffff;
  --ins-card: #f8fafc;
  --ins-border: #e2e8f0;
  --ins-text: #0f172a;
  --ins-sub: #64748b;
}

.inspector-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.inspector-title-wrap {
  min-width: 0;
}

.inspector-eyebrow {
  display: block;
  color: var(--ins-sub);
  font-size: 11.5px;
  margin-bottom: 2px;
}

.inspector-title-wrap h3 {
  margin: 0;
  color: var(--ins-text);
  font-size: 15px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.inspector-head-right {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.health-pill {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
}

.health-pill.is-healthy {
  background: rgb(16 185 129 / 18%);
  color: #34d399;
}

.cockpit-inspector.is-light .health-pill.is-healthy {
  background: #dcfce7;
  color: #15803d;
}

.health-pill.is-slow {
  background: rgb(245 158 11 / 20%);
  color: #fbbf24;
}

.cockpit-inspector.is-light .health-pill.is-slow {
  background: #fef3c7;
  color: #b45309;
}

.health-pill.is-error {
  background: rgb(244 63 94 / 22%);
  color: #fda4af;
}

.cockpit-inspector.is-light .health-pill.is-error {
  background: #fee2e2;
  color: #b42318;
}

.inspector-close {
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ins-sub);
  font-size: 18px;
  line-height: 1;
  cursor: pointer;
}

.inspector-close:hover {
  background: rgb(148 163 184 / 16%);
  color: var(--ins-text);
}

.inspector-metric-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.ins-metric-card {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 9px 11px;
  border-radius: 8px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
}

.ins-metric-card span {
  color: var(--ins-sub);
  font-size: 11.5px;
}

.ins-metric-card strong {
  color: var(--ins-text);
  font-size: 15px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.ins-metric-card strong small {
  color: var(--ins-sub);
  font-size: 11px;
  font-weight: 400;
}

.ins-metric-card.is-danger {
  border-color: rgb(244 63 94 / 45%);
}

.ins-metric-card.is-danger strong {
  color: #fb7185;
}

.cockpit-inspector.is-light .ins-metric-card.is-danger strong {
  color: #b42318;
}

.ins-metric-card.is-warning {
  border-color: rgb(245 158 11 / 45%);
}

.ins-metric-card.is-warning strong {
  color: #fbbf24;
}

.cockpit-inspector.is-light .ins-metric-card.is-warning strong {
  color: #b45309;
}

.inspector-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.inspector-actions.is-stacked {
  flex-direction: column;
}

.ins-btn {
  flex: 1 1 calc(50% - 4px);
  height: 30px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
  color: var(--ins-text);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.ins-btn:hover {
  border-color: #38bdf8;
}

.ins-btn.is-primary {
  flex-basis: 100%;
  background: #2563eb;
  border-color: #2563eb;
  color: #fff;
}

.ins-btn.is-primary:hover {
  background: #1d4ed8;
}

.ins-btn.is-danger {
  flex-basis: 100%;
  background: #e11d48;
  border-color: #e11d48;
  color: #fff;
}

.ins-btn.is-danger:hover {
  background: #be123c;
}

.inspector-relations {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.relation-block h4 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 0 0 6px;
  color: var(--ins-sub);
  font-size: 12px;
  font-weight: 600;
}

.relation-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.relation-row-btn {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 7px 9px;
  border-radius: 7px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
  color: var(--ins-text);
  font: inherit;
  font-size: 12px;
  text-align: left;
  cursor: pointer;
}

.relation-row-btn:hover {
  border-color: #38bdf8;
}

.rel-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 500;
}

.rel-metrics {
  flex-shrink: 0;
  color: var(--ins-sub);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.rel-err {
  font-style: normal;
  color: #fb7185;
  font-weight: 600;
}

.relation-empty {
  margin: 0;
  color: var(--ins-sub);
  font-size: 12px;
}

.edge-route-banner {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 10px;
  border-radius: 9px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
}

.route-endpoint {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--ins-text);
  text-align: left;
  cursor: pointer;
}

.route-endpoint small {
  color: var(--ins-sub);
  font-size: 10.5px;
}

.route-endpoint strong {
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.route-endpoint:hover strong {
  color: #38bdf8;
}

.route-arrow {
  color: #38bdf8;
  font-weight: 700;
}

.edge-volume-note {
  margin: 0;
  color: var(--ins-sub);
  font-size: 12px;
  line-height: 1.5;
}

/* Linked Table */
.topology-note {
  margin: 10px 0;
}

.topology-table td:first-child {
  white-space: normal;
  min-width: 240px;
}

.table-call-pair {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.edge-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
  margin-right: 4px;
  background: #10b981;
}

.edge-status-dot.is-slow {
  background: #f59e0b;
}

.edge-status-dot.is-error {
  background: #ef4444;
  box-shadow: 0 0 6px rgb(239 68 68 / 60%);
}

.topology-table tbody tr {
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.topology-table tbody tr:hover {
  background: #f8fafc;
}

.topology-table tbody tr.is-active-edge-row {
  background: #eff6ff;
}

.topology-table tbody tr.is-error-edge-row {
  background: #fffafa;
}

.rpm-bar-cell {
  display: inline-flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 3px;
  min-width: 72px;
}

.rpm-micro-track {
  width: 64px;
  height: 3px;
  border-radius: 999px;
  background: #e2e8f0;
  overflow: hidden;
}

.rpm-micro-track i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #2563eb;
}

.slow-cell {
  color: #b45309;
  font-weight: 600;
}

.is-danger-link {
  color: #b42318 !important;
  font-weight: 600;
}

.topology-arrow {
  color: var(--k8s-text-secondary);
  margin: 0 3px;
}

.topology-trace-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}

.topo-kpi-pill.is-external-pill {
  border-color: #bae6fd;
  background: #f0f9ff;
  color: #0369a1;
}

.topo-kpi-pill.is-external-pill strong {
  color: #0284c7;
}

.cockpit-toggle-btn.is-external-on {
  border-color: #38bdf8;
  background: #f0f9ff;
  color: #0369a1;
}

.external-endpoint-banner {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 9px 10px;
  border-radius: 8px;
  border: 1px dashed rgb(56 189 248 / 38%);
  background: rgb(8 47 73 / 32%);
}

.cockpit-inspector.is-light .external-endpoint-banner {
  background: #f0f9ff;
  border-color: #7dd3fc;
}

.ext-ep-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 11.5px;
}

.ext-ep-row span {
  color: var(--ins-sub);
  flex-shrink: 0;
}

.ext-ep-row code {
  color: #7dd3fc;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cockpit-inspector.is-light .ext-ep-row code {
  color: #0369a1;
}

.inspector-asset-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 11px;
  border-radius: 10px;
  border: 1px solid var(--ins-border);
  background: rgb(15 23 42 / 55%);
}

.cockpit-inspector.is-light .inspector-asset-panel {
  background: #f8fafc;
}

.asset-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.asset-panel-head h4 {
  margin: 0;
  color: var(--ins-text);
  font-size: 12.5px;
  font-weight: 600;
}

.asset-match-badge {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  background: rgb(148 163 184 / 18%);
  color: var(--ins-sub);
  font-size: 10.5px;
  font-weight: 600;
}

.asset-match-badge.is-matched {
  background: rgb(16 185 129 / 20%);
  color: #34d399;
}

.cockpit-inspector.is-light .asset-match-badge.is-matched {
  background: #dcfce7;
  color: #15803d;
}

.linked-asset-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 9px 10px;
  border-radius: 8px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
}

.linked-asset-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.linked-asset-top > div {
  min-width: 0;
}

.asset-kind-tag {
  display: inline-block;
  margin-right: 6px;
  padding: 1px 5px;
  border-radius: 4px;
  background: rgb(56 189 248 / 18%);
  color: #7dd3fc;
  font-size: 10px;
  font-weight: 600;
  vertical-align: middle;
}

.asset-kind-tag.is-db {
  background: rgb(168 85 247 / 20%);
  color: #d8b4fe;
}

.asset-kind-tag.is-probe {
  background: rgb(20 184 166 / 20%);
  color: #5eead4;
}

.cockpit-inspector.is-light .asset-kind-tag {
  background: #e0f2fe;
  color: #0369a1;
}

.cockpit-inspector.is-light .asset-kind-tag.is-db {
  background: #f3e8ff;
  color: #7e22ce;
}

.linked-asset-top strong {
  font-size: 12.5px;
  color: var(--ins-text);
  vertical-align: middle;
}

.asset-ip-sub {
  display: block;
  margin-top: 2px;
  color: var(--ins-sub);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.asset-online-dot {
  flex-shrink: 0;
  font-size: 11px;
  font-weight: 600;
  color: #34d399;
}

.asset-online-dot.is-offline {
  color: #fb7185;
}

.cockpit-inspector.is-light .asset-online-dot {
  color: #15803d;
}

.cockpit-inspector.is-light .asset-online-dot.is-offline {
  color: #b42318;
}

.host-usage-bars {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 6px;
}

.usage-item {
  display: flex;
  flex-direction: column;
  gap: 3px;
  font-size: 10.5px;
  color: var(--ins-sub);
  font-variant-numeric: tabular-nums;
}

.usage-track {
  display: block;
  height: 4px;
  border-radius: 999px;
  background: rgb(148 163 184 / 20%);
  overflow: hidden;
}

.usage-track b {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #38bdf8;
}

.usage-track b.is-warn {
  background: #f59e0b;
}

.linked-asset-btns {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.asset-jump-btn {
  flex: 1 1 auto;
  height: 26px;
  padding: 0 9px;
  border-radius: 6px;
  border: 1px solid var(--ins-border);
  background: transparent;
  color: var(--ins-text);
  font: inherit;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.asset-jump-btn:hover {
  border-color: #38bdf8;
}

.asset-jump-btn.is-accent {
  border-color: rgb(56 189 248 / 55%);
  background: rgb(14 165 233 / 16%);
  color: #7dd3fc;
}

.cockpit-inspector.is-light .asset-jump-btn.is-accent {
  border-color: #38bdf8;
  background: #e0f2fe;
  color: #0369a1;
}

.linked-asset-empty {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.linked-asset-empty p {
  margin: 0;
  color: var(--ins-sub);
  font-size: 11.5px;
  line-height: 1.5;
}

.table-external-tag {
  display: inline-flex;
  align-items: center;
  height: 18px;
  padding: 0 6px;
  border-radius: 999px;
  border: 1px solid #bae6fd;
  background: #f0f9ff;
  color: #0369a1;
  font-size: 10.5px;
  font-weight: 600;
}

.blast-radius-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 14px;
  margin-bottom: 10px;
  padding: 9px 14px;
  border-radius: 10px;
  border: 1px solid rgb(245 158 11 / 55%);
  background: linear-gradient(90deg, rgb(120 53 15 / 16%), rgb(245 158 11 / 8%));
  color: var(--k8s-text-primary);
  font-size: 12.5px;
}

.blast-banner-main {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
}

.blast-banner-main p {
  margin: 0;
  line-height: 1.5;
}

.blast-badge {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: 6px;
  background: #f59e0b;
  color: #1e293b;
  font-size: 11.5px;
  font-weight: 700;
}

.blast-exit-btn {
  height: 26px;
  padding: 0 10px;
  border-radius: 6px;
  border: 1px solid rgb(245 158 11 / 65%);
  background: transparent;
  color: #b45309;
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.blast-exit-btn:hover {
  background: rgb(245 158 11 / 15%);
}

.ins-btn.is-blast-btn {
  border-color: #f59e0b;
  background: rgb(245 158 11 / 18%);
  color: #fbbf24;
}

.cockpit-inspector.is-light .ins-btn.is-blast-btn {
  background: #fef3c7;
  color: #b45309;
}

.inspector-alias-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 9px 11px;
  border-radius: 9px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
}

.alias-box-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.alias-box-title {
  color: var(--ins-sub);
  font-size: 11.5px;
  font-weight: 600;
}

.alias-edit-link {
  border: 0;
  padding: 0;
  background: transparent;
  color: #38bdf8;
  font: inherit;
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
}

.cockpit-inspector.is-light .alias-edit-link {
  color: #0284c7;
}

.alias-input {
  width: 100%;
  height: 28px;
  padding: 0 8px;
  border-radius: 6px;
  border: 1px solid var(--ins-border);
  background: rgb(15 23 42 / 55%);
  color: var(--ins-text);
  font: inherit;
  font-size: 12px;
}

.cockpit-inspector.is-light .alias-input {
  background: #ffffff;
}

.alias-btn-row {
  display: flex;
  gap: 6px;
}

.alias-display-name {
  color: var(--ins-text);
  font-size: 13px;
  font-weight: 600;
}

.alias-display-remark,
.alias-placeholder {
  margin: 0;
  color: var(--ins-sub);
  font-size: 11.5px;
  line-height: 1.45;
}

.alias-err-text {
  margin: 0;
  color: #fb7185;
  font-size: 11.5px;
}

.inspector-insights-panel {
  gap: 9px;
}

.insights-sub-label {
  display: block;
  margin-bottom: 5px;
  color: var(--ins-sub);
  font-size: 11px;
  font-weight: 600;
}

.insights-target-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.insight-target-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 7px;
  border-radius: 6px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
  font-size: 11px;
}

.insight-target-chip.is-err {
  border-color: rgb(244 63 94 / 55%);
  background: rgb(127 29 29 / 28%);
}

.insight-target-chip code {
  color: #7dd3fc;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
}

.cockpit-inspector.is-light .insight-target-chip code {
  color: #0369a1;
}

.insight-target-chip small {
  color: var(--ins-sub);
  font-size: 10px;
}

.insights-op-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.insight-op-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 7px 8px;
  border-radius: 7px;
  border: 1px solid var(--ins-border);
  background: var(--ins-card);
}

.insight-op-top,
.insight-op-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.insight-op-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ins-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
}

.insight-op-ms {
  flex-shrink: 0;
  color: var(--ins-sub);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  font-weight: 600;
}

.insight-op-ms.is-slow {
  color: #fbbf24;
}

.insight-op-ms.is-err {
  color: #fb7185;
}

.insight-op-caller {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ins-sub);
  font-size: 10.5px;
}

.insight-trace-btn {
  flex-shrink: 0;
  border: 0;
  padding: 2px 6px;
  border-radius: 4px;
  background: rgb(14 165 233 / 18%);
  color: #7dd3fc;
  font: inherit;
  font-size: 10.5px;
  font-weight: 600;
  cursor: pointer;
}

.cockpit-inspector.is-light .insight-trace-btn {
  background: #e0f2fe;
  color: #0369a1;
}

.ins-btn.is-aiops {
  background: linear-gradient(135deg, #0f172a 0%, #1e293b 100%);
  border-color: rgb(212 175 55 / 55%);
  color: #fde68a;
  font-weight: 600;
}

.ins-btn.is-aiops:hover {
  border-color: #fbbf24;
  color: #fef3c7;
}

.cockpit-inspector.is-light .ins-btn.is-aiops {
  background: #0f172a;
  border-color: #0f172a;
  color: #fde68a;
}

@media (max-width: 980px) {
  .cockpit-stage-shell.has-inspector {
    grid-template-columns: minmax(0, 1fr);
  }

  .cockpit-inspector {
    border-left: 0;
    border-top: 1px solid var(--ins-border);
    max-height: none;
  }
}
</style>
