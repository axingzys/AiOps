<template>
  <div class="mw-workbench">
    <!-- 顶部实例遥测工作台操控栏 -->
    <header class="wb-topbar">
      <div class="wb-top-left">
        <button type="button" class="wb-back-btn" @click="emit('back')">
          <el-icon><ArrowLeft /></el-icon>
          <span>返回中间件总览</span>
        </button>

        <button
          type="button"
          class="wb-rail-toggle"
          :title="railCollapsed ? '展开实例切换栏' : '收起实例切换栏'"
          @click="railCollapsed = !railCollapsed"
        >
          {{ railCollapsed ? '展开实例栏' : '收起侧栏' }}
        </button>

        <template v-if="currentInstance">
          <div class="wb-identity">
            <span class="wb-engine-pill" :class="`is-${currentInstance.engine}`">
              {{ currentInstance.engineName || currentInstance.engine }}
            </span>
            <h2 class="wb-instance-name">{{ currentInstance.name }}</h2>
            <span v-if="currentInstance.version" class="wb-meta-chip">v{{ currentInstance.version }}</span>
            <span class="wb-endpoint-mono">{{ currentInstance.endpoint }}</span>
            <span v-if="currentInstance.roleText" class="wb-role-chip">{{ currentInstance.roleText }}</span>
            <span class="wb-health-chip" :class="`is-${currentHealthLevel}`">
              {{ currentInstance.healthText || databaseCollectionStatusText[currentInstance.status] || currentInstance.status }}
            </span>
          </div>
        </template>
      </div>

      <div v-if="currentInstance" class="wb-top-actions">
        <!-- 底层宿主机关联芯片 -->
        <button
          v-if="currentInstance.host"
          type="button"
          class="wb-host-chip"
          :class="`is-${currentInstance.host.healthStatus}`"
          title="点击展开关联宿主机的 CPU / 内存 / 磁盘历史监控曲线"
          @click="emit('open-host', currentInstance.host.hostId)"
        >
          <span class="host-dot" />
          <span>宿主机 {{ currentInstance.host.name }}</span>
          <span class="host-metrics-mono">
            CPU {{ formatNum(currentInstance.host.cpuUsage, 0) }}% · 内存 {{ formatNum(currentInstance.host.memoryUsage, 0) }}%
          </span>
        </button>

        <button
          type="button"
          class="wb-ai-btn"
          @click="openAIOpsDiagnosis"
        >
          <el-icon><MagicStick /></el-icon>
          <span>AI 联合研判</span>
        </button>

        <el-button
          v-if="canOpenSqlConsole"
          size="small"
          plain
          @click="jumpToAssetWorkspace('query')"
        >
          SQL 控制台
        </el-button>

        <el-button
          size="small"
          plain
          @click="jumpToAssetWorkspace('instances')"
        >
          资产配置
        </el-button>

        <el-button
          size="small"
          :icon="Refresh"
          :loading="panelLoading"
          @click="reloadCurrentPanel"
        >
          刷新
        </el-button>
      </div>
    </header>

    <!-- 亚健康 / 异常风险提醒条 -->
    <div
      v-if="currentInstance?.riskReasons?.length"
      class="wb-risk-banner"
      :class="`is-${currentHealthLevel}`"
    >
      <strong>当前风险提示：</strong>
      <span
        v-for="(reason, idx) in currentInstance.riskReasons"
        :key="idx"
        class="wb-risk-tag"
      >
        {{ reason }}
      </span>
    </div>

    <div class="wb-body" :class="{ 'is-rail-collapsed': railCollapsed }">
      <!-- 左侧实例快速秒切导航栏 -->
      <aside v-if="!railCollapsed" class="wb-instance-rail" aria-label="中间件实例切换">
        <div class="rail-search-box">
          <el-input
            v-model="railKeyword"
            size="small"
            clearable
            :prefix-icon="Search"
            placeholder="快速切换实例..."
          />
        </div>
        <div class="rail-list">
          <button
            v-for="inst in filteredRailInstances"
            :key="inst.id"
            type="button"
            class="rail-item"
            :class="{ 'is-active': inst.id === instanceId }"
            @click="emit('select-instance', inst.id)"
          >
            <div class="rail-item-top">
              <span class="rail-dot" :class="`is-${resolveInstanceHealthLevel(inst)}`" />
              <span class="rail-name" :title="inst.name">{{ inst.name }}</span>
              <span class="rail-engine">{{ shortEngineLabel(inst) }}</span>
            </div>
            <div class="rail-item-sub">
              <span class="rail-endpoint">{{ inst.endpoint }}</span>
              <span class="rail-reading">{{ formatBriefReading(inst) }}</span>
            </div>
          </button>
        </div>
      </aside>

      <!-- 右侧深度诊断主画布 -->
      <section class="wb-main-stage">
        <el-empty
          v-if="!currentInstance"
          description="未找到该中间件实例或当前账号暂无诊断权限"
          :image-size="84"
        >
          <el-button type="primary" @click="emit('back')">返回中间件总览</el-button>
        </el-empty>

        <template v-else>
          <!-- 子面板分段切换栏 + PostgreSQL 数据库作用域选择器 -->
          <div class="wb-panel-bar">
            <div class="wb-panel-tabs" role="tablist" aria-label="诊断维度">
              <button
                v-for="tab in availablePanels"
                :key="tab.key"
                type="button"
                class="wb-tab-btn"
                :class="{ 'is-active': activePanel === tab.key }"
                @click="switchPanel(tab.key)"
              >
                {{ tab.label }}
              </button>
            </div>

            <div
              v-if="currentInstance.engine === 'postgresql' && needsPgDatabaseScope && pgDatabases.length > 0"
              class="wb-pg-db-picker"
            >
              <span class="picker-label">目标库</span>
              <el-select
                v-model="selectedDatabaseName"
                size="small"
                filterable
                placeholder="选择授权诊断库"
                class="pg-select"
                @change="handlePgDatabaseChange"
              >
                <el-option
                  v-for="db in pgDatabases"
                  :key="db.databaseName"
                  :label="db.databaseName"
                  :value="db.databaseName"
                  :disabled="!isPgDbDiagnosable(db)"
                />
              </el-select>
            </div>
          </div>

          <!-- 1A. MySQL / PostgreSQL / Redis 持续性能趋势视图 -->
          <div v-if="activePanel === 'overview' && isPerfEngine" class="wb-stage-card">
            <div v-if="currentInstance.status === 'database_scope'" class="wb-scope-notice">
              当前账号在该 PostgreSQL 实例上拥有库级诊断授权，已为您开放下方「数据库清单 / 当前会话 / 慢 SQL / 容量」视图。
            </div>
            <InstancePerformanceOverview
              v-else
              :key="`${currentInstance.id}-${currentInstance.engine}`"
              v-model:range="perfRange"
              :instance-id="currentInstance.id"
              :instance-name="currentInstance.name"
              :engine="perfEngine!"
              :endpoint="currentInstance.endpoint"
              :version="currentInstance.version"
              :can-configure="Boolean(currentInstance.canConfigure)"
              @open="handlePerfMetricJump"
            />
          </div>

          <!-- 1B. Elasticsearch / OpenSearch 集群与节点水位视图 -->
          <div v-else-if="activePanel === 'overview' && isSearchEngine" class="wb-stage-stack" v-loading="panelLoading">
            <div v-if="metricCards.length > 0" class="wb-kpi-grid">
              <div v-for="card in metricCards" :key="card.key" class="wb-kpi-card">
                <span class="kpi-label">{{ card.label }}</span>
                <strong
                  class="kpi-val"
                  :class="{
                    'is-ok': card.value === 'GREEN',
                    'is-warn': card.value === 'YELLOW',
                    'is-crit': card.value === 'RED',
                  }"
                >
                  {{ card.value }}
                </strong>
                <span class="kpi-desc">{{ card.description }}</span>
              </div>
            </div>

            <div class="wb-stage-card">
              <div class="card-section-head">
                <div>
                  <h3>搜索集群节点资源水位</h3>
                  <span class="sec-sub">实时采集各节点 JVM 堆内存、物理内存、CPU 与角色分布</span>
                </div>
                <span v-if="topologyData?.collectedAt" class="sec-time">采集于 {{ topologyData.collectedAt }}</span>
              </div>

              <el-table
                v-if="topologyNodes.length > 0"
                :data="topologyNodes"
                size="small"
                stripe
                row-key="id"
              >
                <el-table-column label="节点名称" min-width="160">
                  <template #default="{ row }">
                    <div class="node-name-cell">
                      <strong>{{ row.name }}</strong>
                      <span v-if="row.metrics?.master === '*'" class="master-badge">Master</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="角色" prop="roleText" min-width="130" />
                <el-table-column label="节点 IP" min-width="135">
                  <template #default="{ row }">
                    <span class="mono-text">{{ row.address || '-' }}</span>
                  </template>
                </el-table-column>
                <el-table-column label="JVM 堆内存" min-width="165">
                  <template #default="{ row }">
                    <div class="inline-meter">
                      <div class="inline-meter-bar">
                        <div
                          class="inline-meter-fill"
                          :class="usageClass(Number(row.metrics?.heap_percent || 0), 75, 88)"
                          :style="{ width: `${clampPct(row.metrics?.heap_percent)}%` }"
                        />
                      </div>
                      <span class="mono-text">{{ row.metrics?.heap_percent ? `${row.metrics.heap_percent}%` : '-' }}</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="物理内存" min-width="165">
                  <template #default="{ row }">
                    <div class="inline-meter">
                      <div class="inline-meter-bar">
                        <div
                          class="inline-meter-fill"
                          :class="usageClass(Number(row.metrics?.ram_percent || 0), 80, 92)"
                          :style="{ width: `${clampPct(row.metrics?.ram_percent)}%` }"
                        />
                      </div>
                      <span class="mono-text">{{ row.metrics?.ram_percent ? `${row.metrics.ram_percent}%` : '-' }}</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="CPU / Load1m" width="140" align="right">
                  <template #default="{ row }">
                    <span class="mono-text">
                      {{ row.metrics?.cpu ? `${row.metrics.cpu}%` : '-' }}
                      <template v-if="row.metrics?.load_1m"> / {{ row.metrics.load_1m }}</template>
                    </span>
                  </template>
                </el-table-column>
                <el-table-column label="版本" prop="version" width="110" />
              </el-table>
              <el-empty v-else description="暂无节点资源明细" :image-size="64" />
            </div>
          </div>

          <!-- 1C. 其他数据库引擎实时指标概览 -->
          <div v-else-if="activePanel === 'overview'" class="wb-stage-card" v-loading="panelLoading">
            <div class="card-section-head">
              <h3>实时指标快照</h3>
              <span v-if="metricsCollectedAt" class="sec-time">读取于 {{ metricsCollectedAt }}</span>
            </div>
            <div v-if="metricCards.length > 0" class="wb-kpi-grid">
              <div v-for="card in metricCards" :key="card.key" class="wb-kpi-card">
                <span class="kpi-label">{{ card.label }}</span>
                <strong class="kpi-val">{{ card.value }}</strong>
                <span class="kpi-desc">{{ card.description }}</span>
              </div>
            </div>
            <el-empty v-else :description="panelError || '当前引擎支持按需拓扑巡检与资产连通测试'" :image-size="72" />
          </div>

          <!-- 2. PostgreSQL 数据库清单 -->
          <div v-else-if="activePanel === 'inventory'" class="wb-stage-card">
            <PostgreSQLDatabaseInventory :instance-id="currentInstance.id" />
          </div>

          <!-- 3. Elasticsearch 索引容量 Top 榜与分片分布 -->
          <div v-else-if="activePanel === 'shards' && isSearchEngine" class="wb-stage-stack" v-loading="panelLoading">
            <div class="wb-stage-card">
              <div class="card-section-head">
                <div>
                  <h3>索引容量与健康 Top 榜（{{ searchIndices.length }}）</h3>
                  <span class="sec-sub">按异常状态与分片磁盘占用降序排列，快速识别未分配副本或超大索引</span>
                </div>
                <el-input
                  v-model="shardKeyword"
                  size="small"
                  clearable
                  :prefix-icon="Search"
                  placeholder="过滤索引名..."
                  style="width: 220px"
                />
              </div>

              <el-table :data="filteredSearchIndices" size="small" stripe max-height="320" row-key="index">
                <el-table-column label="索引名称" prop="index" min-width="220" show-overflow-tooltip>
                  <template #default="{ row }">
                    <strong class="mono-text">{{ row.index }}</strong>
                  </template>
                </el-table-column>
                <el-table-column label="分片健康" width="110" align="center">
                  <template #default="{ row }">
                    <span class="wb-health-chip" :class="row.health === 'red' ? 'is-critical' : row.health === 'yellow' ? 'is-warning' : 'is-healthy'">
                      {{ row.health.toUpperCase() }}
                    </span>
                  </template>
                </el-table-column>
                <el-table-column label="主 / 副分片" width="120" align="center">
                  <template #default="{ row }">
                    <span class="mono-text">{{ row.primaryShards }}P / {{ row.replicaShards }}R</span>
                  </template>
                </el-table-column>
                <el-table-column label="未分配分片" width="115" align="right">
                  <template #default="{ row }">
                    <span :class="{ 'crit-num': row.unassignedShards > 0 }">{{ row.unassignedShards }}</span>
                  </template>
                </el-table-column>
                <el-table-column label="文档数" width="140" align="right">
                  <template #default="{ row }">
                    <span class="mono-text">{{ formatInt(row.docs) }}</span>
                  </template>
                </el-table-column>
                <el-table-column label="存储占用" prop="storeSizeText" width="130" align="right" />
              </el-table>
            </div>

            <div class="wb-stage-card">
              <div class="card-section-head">
                <div>
                  <h3>分片分配明细（{{ filteredShards.length }}）</h3>
                </div>
                <el-checkbox v-model="onlyUnassignedShards">仅看未分配 / 非 STARTED 分片</el-checkbox>
              </div>

              <el-table :data="filteredShards" size="small" stripe max-height="300">
                <el-table-column label="索引" prop="index" min-width="200" show-overflow-tooltip />
                <el-table-column label="分片" prop="shard" width="75" align="center" />
                <el-table-column label="类型" width="85" align="center">
                  <template #default="{ row }">
                    <el-tag size="small" :type="row.primary ? 'primary' : 'info'" effect="plain">
                      {{ row.primary ? '主分片' : '副本' }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="状态" prop="state" width="125">
                  <template #default="{ row }">
                    <span :class="{ 'crit-num': row.state !== 'STARTED' }">{{ row.state }}</span>
                  </template>
                </el-table-column>
                <el-table-column label="所在节点" prop="node" min-width="140" />
                <el-table-column label="节点 IP" prop="address" width="140" />
                <el-table-column label="大小" width="120" align="right">
                  <template #default="{ row }">{{ formatBytesCompact(row.storeBytes) }}</template>
                </el-table-column>
              </el-table>
            </div>
          </div>

          <!-- 4. 当前活跃会话 / Redis 客户端 / ES 运行中任务 -->
          <div v-else-if="activePanel === 'sessions'" class="wb-stage-card" v-loading="panelLoading">
            <div class="card-section-head">
              <div>
                <h3>
                  {{ isRedis ? '当前连接客户端' : isSearchEngine ? '运行中检索与写入任务' : '当前数据库会话' }}
                  <span class="count-pill">{{ filteredSessions.length }}</span>
                </h3>
                <span v-if="sessionsCollectedAt" class="sec-sub">实时采样于 {{ sessionsCollectedAt }}</span>
              </div>
              <div class="head-controls">
                <el-checkbox v-if="!isSearchEngine" v-model="onlyActiveSessions">
                  {{ isRedis ? '仅看非空闲 / 阻塞' : '仅看活跃 / 等待事件' }}
                </el-checkbox>
                <el-input
                  v-model="sessionKeyword"
                  size="small"
                  clearable
                  :prefix-icon="Search"
                  placeholder="过滤用户、来源 IP、库名或 SQL..."
                  style="width: 240px"
                />
                <el-select v-model="sessionLimit" size="small" style="width: 105px" @change="loadSessions">
                  <el-option :value="20" label="前 20 条" />
                  <el-option :value="50" label="前 50 条" />
                </el-select>
              </div>
            </div>

            <el-alert v-if="panelError" :title="panelError" type="error" :closable="false" show-icon style="margin-bottom: 10px" />

            <el-table v-if="filteredSessions.length > 0" :data="filteredSessions" size="small" stripe max-height="460">
              <el-table-column label="ID" prop="sessionId" width="115" show-overflow-tooltip />
              <el-table-column v-if="!isSearchEngine" label="用户" prop="user" width="120" show-overflow-tooltip />
              <el-table-column :label="isRedis ? '逻辑 DB' : isSearchEngine ? '执行节点' : '数据库'" min-width="125" show-overflow-tooltip>
                <template #default="{ row }">{{ row.databaseName || '-' }}</template>
              </el-table-column>
              <el-table-column label="状态 / 命令" width="145" show-overflow-tooltip>
                <template #default="{ row }">
                  <span class="session-state-tag" :class="{ 'is-busy': isSessionBusy(row) }">
                    {{ row.state || row.command || '-' }}
                  </span>
                </template>
              </el-table-column>
              <el-table-column v-if="!isSearchEngine" :label="isRedis ? '标记' : '等待事件'" min-width="130" show-overflow-tooltip>
                <template #default="{ row }">{{ row.waitEvent || '-' }}</template>
              </el-table-column>
              <el-table-column label="持续时长" width="95" align="right" sortable prop="durationSeconds">
                <template #default="{ row }">
                  <span class="mono-text" :class="{ 'crit-num': (row.durationSeconds || 0) >= 10 }">
                    {{ row.durationSeconds || 0 }}s
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="来源客户端" min-width="145" show-overflow-tooltip>
                <template #default="{ row }">
                  <span class="mono-text">{{ row.clientAddr || row.nodeAddress || '-' }}</span>
                </template>
              </el-table-column>
              <el-table-column :label="isRedis ? '详情' : isSearchEngine ? '任务描述' : '当前执行 SQL'" min-width="280" show-overflow-tooltip>
                <template #default="{ row }">
                  <span class="mono-text">{{ row.sqlText || row.command || '-' }}</span>
                </template>
              </el-table-column>
            </el-table>
            <el-empty v-else :description="onlyActiveSessions || sessionKeyword ? '没有符合筛选条件的活跃会话' : '当前无活跃阻塞或运行中会话'" :image-size="68" />
          </div>

          <!-- 5. 慢 SQL / Redis 慢日志排行 -->
          <div v-else-if="activePanel === 'slow'" class="wb-stage-card" v-loading="panelLoading">
            <div class="card-section-head">
              <div>
                <h3>
                  {{ isRedis ? 'Redis 慢命令日志' : '慢 SQL 耗时排行' }}
                  <span class="count-pill">{{ slowQueries.length }}</span>
                </h3>
                <span v-if="slowCollectedAt" class="sec-sub">采样于 {{ slowCollectedAt }}</span>
              </div>
              <el-select v-model="slowLimit" size="small" style="width: 105px" @change="loadSlowQueries">
                <el-option :value="15" label="Top 15" />
                <el-option :value="30" label="Top 30" />
                <el-option :value="50" label="Top 50" />
              </el-select>
            </div>

            <el-alert v-if="panelError" :title="panelError" type="error" :closable="false" show-icon style="margin-bottom: 10px" />
            <el-alert v-else-if="slowNotice" :title="slowNotice" type="info" :closable="false" show-icon style="margin-bottom: 10px" />

            <el-table v-if="slowQueries.length > 0" :data="slowQueries" size="small" stripe max-height="460">
              <el-table-column :label="isRedis ? '逻辑 DB' : '库 / Schema'" width="130" show-overflow-tooltip>
                <template #default="{ row }">{{ row.schemaName || '-' }}</template>
              </el-table-column>
              <el-table-column v-if="isRedis" label="节点" width="145" show-overflow-tooltip>
                <template #default="{ row }">{{ row.nodeAddress || '-' }}</template>
              </el-table-column>
              <el-table-column :label="isRedis ? '命令摘要' : 'SQL 指纹 / 摘要'" min-width="300" show-overflow-tooltip>
                <template #default="{ row }">
                  <span class="mono-text">{{ row.sqlSummary || row.sqlText || '-' }}</span>
                </template>
              </el-table-column>
              <el-table-column :label="isRedis ? '日志序号' : '执行次数'" width="105" align="right">
                <template #default="{ row }">
                  <span class="mono-text">{{ formatInt(row.execCount) }}</span>
                </template>
              </el-table-column>
              <el-table-column :label="isRedis ? '执行耗时' : '平均耗时'" width="115" align="right">
                <template #default="{ row }">
                  <span class="mono-text" :class="{ 'crit-num': Number(row.avgDurationMs || 0) >= 500 }">
                    {{ formatNum(row.avgDurationMs, 2) }} ms
                  </span>
                </template>
              </el-table-column>
              <el-table-column v-if="!isRedis" label="最大耗时" width="115" align="right">
                <template #default="{ row }">
                  <span class="mono-text">{{ formatNum(row.maxDurationMs, 2) }} ms</span>
                </template>
              </el-table-column>
              <el-table-column :label="isRedis ? '参数数' : '扫描/返回行'" width="115" align="right">
                <template #default="{ row }">{{ formatInt(row.rowsMetric) }}</template>
              </el-table-column>
              <el-table-column label="最近观测" width="165">
                <template #default="{ row }">{{ row.lastSeen || '-' }}</template>
              </el-table-column>
            </el-table>
            <el-empty v-else-if="!slowNotice && !panelError" :description="isRedis ? '暂无慢命令记录' : '近期无超过阈值的慢 SQL'" :image-size="68" />
          </div>

          <!-- 6. 容量增长趋势与 Top 表 / Top Key -->
          <div v-else-if="activePanel === 'capacity'" class="wb-stage-stack" v-loading="panelLoading">
            <div class="wb-stage-card">
              <div class="card-section-head">
                <div>
                  <h3>{{ isRedis ? '内存容量变化趋势' : '存储容量增长趋势' }}</h3>
                  <span class="sec-sub">
                    {{ capacityData?.databaseName ? `统计范围：${capacityData.databaseName} · ` : '' }}
                    当前总量 <strong>{{ capacityData?.latestSizeText || currentInstance.capacitySizeText || '—' }}</strong>
                    <template v-if="capacityData?.growthText"> · 区间变化 {{ capacityData.growthText }} ({{ formatNum(capacityData.growthPercent, 2) }}%)</template>
                  </span>
                </div>
                <div class="head-controls">
                  <el-radio-group v-model="capacityRange" size="small" @change="loadCapacity">
                    <el-radio-button value="24h">近 24h</el-radio-button>
                    <el-radio-button value="7d">近 7d</el-radio-button>
                    <el-radio-button value="30d">近 30d</el-radio-button>
                  </el-radio-group>
                  <el-button
                    v-if="canCollectCapacity"
                    size="small"
                    type="primary"
                    plain
                    :loading="collectingCapacity"
                    @click="handleTriggerCapacityCollect"
                  >
                    立即采集快照
                  </el-button>
                </div>
              </div>

              <el-alert v-if="capacityData?.message && !capacityPoints.length" :title="capacityData.message" type="info" :closable="false" show-icon />
              <div v-if="capacityPoints.length > 0" ref="capacityChartEl" class="wb-capacity-chart" />
              <el-empty v-else-if="!capacityData?.message" description="暂无历史容量采样点，可点击右上角「立即采集快照」" :image-size="64" />
            </div>

            <div v-if="capacityData?.topTables?.length" class="wb-stage-card">
              <div class="card-section-head">
                <h3>{{ isRedis ? '大 Key 采样列表' : '空间占用 Top 表排行' }}（{{ capacityData.topTables.length }}）</h3>
              </div>
              <el-table :data="capacityData.topTables" size="small" stripe max-height="320">
                <template v-if="isRedis">
                  <el-table-column label="逻辑 DB" prop="schemaName" width="120" />
                  <el-table-column label="Key 名称" prop="tableName" min-width="240" show-overflow-tooltip />
                  <el-table-column label="元素/长度" width="120" align="right">
                    <template #default="{ row }">{{ formatInt(row.rowCount) }}</template>
                  </el-table-column>
                  <el-table-column label="估算占用" width="140" align="right">
                    <template #default="{ row }">{{ row.totalSizeText || formatBytesCompact(row.totalSizeBytes) }}</template>
                  </el-table-column>
                </template>
                <template v-else>
                  <el-table-column label="数据库" prop="databaseName" min-width="120" show-overflow-tooltip />
                  <el-table-column label="Schema" prop="schemaName" min-width="120" show-overflow-tooltip />
                  <el-table-column label="表名" prop="tableName" min-width="200" show-overflow-tooltip>
                    <template #default="{ row }"><strong class="mono-text">{{ row.tableName }}</strong></template>
                  </el-table-column>
                  <el-table-column label="估算行数" width="125" align="right">
                    <template #default="{ row }">{{ formatInt(row.rowCount) }}</template>
                  </el-table-column>
                  <el-table-column label="数据大小" width="125" align="right">
                    <template #default="{ row }">{{ formatBytesCompact(row.dataSizeBytes) }}</template>
                  </el-table-column>
                  <el-table-column label="索引大小" width="125" align="right">
                    <template #default="{ row }">{{ formatBytesCompact(row.indexSizeBytes) }}</template>
                  </el-table-column>
                  <el-table-column label="总占用" width="130" align="right">
                    <template #default="{ row }"><strong>{{ row.totalSizeText || formatBytesCompact(row.totalSizeBytes) }}</strong></template>
                  </el-table-column>
                </template>
              </el-table>
            </div>
          </div>

          <!-- 7. 主从复制与集群节点拓扑 -->
          <div v-else-if="activePanel === 'topology'" class="wb-stage-stack" v-loading="panelLoading">
            <div v-if="isRelationalReplicationEngine" class="wb-stage-card">
              <div class="card-section-head">
                <h3>主从复制健康巡检</h3>
                <el-button
                  v-if="canTriggerReplicaCheck"
                  size="small"
                  type="primary"
                  plain
                  :loading="checkingReplication"
                  @click="handleTriggerReplicationCheck"
                >
                  立即复检复制状态
                </el-button>
              </div>
              <DatabaseReplicationBrief :key="`${currentInstance.id}-${replicationReloadNonce}`" :instance-id="currentInstance.id" />
            </div>

            <div class="wb-stage-card">
              <div class="card-section-head">
                <div>
                  <h3>{{ topologyData?.topologyTypeText || '集群节点与拓扑关系' }}</h3>
                  <span v-if="topologyData?.message" class="sec-sub">{{ topologyData.message }}</span>
                </div>
                <span v-if="topologyData?.collectedAt" class="sec-time">探测于 {{ topologyData.collectedAt }}</span>
              </div>

              <div v-if="topologyData?.cards?.length" class="wb-kpi-grid" style="margin-bottom: 12px">
                <div v-for="c in topologyData.cards" :key="c.key" class="wb-kpi-card">
                  <span class="kpi-label">{{ c.label }}</span>
                  <strong class="kpi-val">{{ c.value }}</strong>
                  <span class="kpi-desc">{{ c.description }}</span>
                </div>
              </div>

              <div v-if="topologyData?.findings?.length" class="topo-findings">
                <div
                  v-for="(f, i) in topologyData.findings"
                  :key="i"
                  class="topo-finding-row"
                  :class="`is-${f.severity || 'warning'}`"
                >
                  <strong>{{ f.title || '拓扑风险提示' }}：</strong>
                  <span>{{ f.description || f.message }}</span>
                </div>
              </div>

              <el-table v-if="topologyNodes.length > 0" :data="topologyNodes" size="small" stripe>
                <el-table-column label="节点" prop="name" min-width="170" show-overflow-tooltip>
                  <template #default="{ row }"><strong>{{ row.name }}</strong></template>
                </el-table-column>
                <el-table-column label="角色" width="130">
                  <template #default="{ row }">
                    <span class="wb-role-chip">{{ row.roleText || row.role || '-' }}</span>
                  </template>
                </el-table-column>
                <el-table-column label="地址" min-width="160">
                  <template #default="{ row }"><span class="mono-text">{{ row.address || row.endpoint || '-' }}</span></template>
                </el-table-column>
                <el-table-column label="状态" width="120">
                  <template #default="{ row }">
                    <span class="wb-health-chip" :class="row.state === 'online' || row.healthStatus === 'healthy' ? 'is-healthy' : 'is-warning'">
                      {{ row.stateText || row.healthStatusText || row.state || '正常' }}
                    </span>
                  </template>
                </el-table-column>
                <el-table-column label="版本 / 关键指标" min-width="200" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span class="mono-text">{{ formatNodeMetrics(row) }}</span>
                  </template>
                </el-table-column>
              </el-table>
              <el-empty v-else description="当前实例暂未发现多节点或副本拓扑记录" :image-size="64" />
            </div>
          </div>
        </template>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, MagicStick, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import * as echarts from 'echarts'
import {
  DATABASE_PERMISSION,
  checkDatabaseReplication,
  collectDatabaseCapacitySnapshot,
  getDatabaseCapacityTrend,
  getDatabaseDiagnosisMetrics,
  getDatabaseTopology,
  listDatabaseDiagnosisSessions,
  listDatabaseSlowQueries,
  listInstanceDatabases,
  type DatabaseCatalogResult,
} from '@/api/database'
import {
  aggregateSearchIndicesFromShards,
  databaseCollectionStatusText,
  formatBytesCompact,
  resolveInstanceHealthLevel,
  type DatabaseMonitoringInstance,
} from '@/api/databaseMonitoring'
import {
  supportsInstancePerformance,
  type InstancePerformanceEngine,
  type InstancePerformanceRange,
} from '@/api/instancePerformance'
import InstancePerformanceOverview from '@/views/asset/components/database/InstancePerformanceOverview.vue'
import PostgreSQLDatabaseInventory from '@/views/asset/components/database/PostgreSQLDatabaseInventory.vue'
import DatabaseReplicationBrief from '@/views/asset/components/database/DatabaseReplicationBrief.vue'
import type { Destination } from '@/views/asset/components/database/instancePerformancePresentation'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'

export type WorkbenchPanelKey = 'overview' | 'inventory' | 'shards' | 'sessions' | 'slow' | 'capacity' | 'topology'

const props = defineProps<{
  instanceId: number
  instances: DatabaseMonitoringInstance[]
  uiPermissions: Record<string, boolean>
}>()

const emit = defineEmits<{
  (e: 'back'): void
  (e: 'select-instance', id: number): void
  (e: 'open-host', hostId: number): void
  (e: 'refresh-list'): void
}>()

const route = useRoute()
const router = useRouter()
const aiopsDrawerStore = useAIOpsDrawerStore()

const railCollapsed = ref(false)
const railKeyword = ref('')

const currentInstance = computed(() => props.instances.find(i => i.id === props.instanceId))
const currentHealthLevel = computed(() =>
  currentInstance.value ? resolveInstanceHealthLevel(currentInstance.value) : 'healthy'
)

const isPerfEngine = computed(() => supportsInstancePerformance(currentInstance.value?.engine))
const perfEngine = computed<InstancePerformanceEngine | undefined>(() =>
  supportsInstancePerformance(currentInstance.value?.engine) ? currentInstance.value!.engine : undefined
)
const isRedis = computed(() => currentInstance.value?.engine === 'redis')
const isSearchEngine = computed(
  () => currentInstance.value?.engine === 'elasticsearch' || currentInstance.value?.engine === 'opensearch'
)
const isRelationalReplicationEngine = computed(
  () => currentInstance.value?.engine === 'mysql' || currentInstance.value?.engine === 'mariadb' || currentInstance.value?.engine === 'postgresql'
)

const canOpenSqlConsole = computed(() => Boolean(props.uiPermissions.tabQuery))
const canCollectCapacity = computed(() => Boolean(props.uiPermissions.capacityCollect))
const canTriggerReplicaCheck = computed(() => Boolean(props.uiPermissions.replicaCheck))

const availablePanels = computed<Array<{ key: WorkbenchPanelKey; label: string }>>(() => {
  const inst = currentInstance.value
  if (!inst) return [{ key: 'overview', label: '实例概况' }]

  if (isSearchEngine.value) {
    return [
      { key: 'overview', label: '集群与节点水位' },
      { key: 'shards', label: '索引容量与分片' },
      { key: 'sessions', label: '运行中任务' },
    ]
  }

  if (isPerfEngine.value) {
    const tabs: Array<{ key: WorkbenchPanelKey; label: string }> = [
      { key: 'overview', label: '性能趋势' },
    ]
    if (inst.engine === 'postgresql' && inst.status !== 'database_scope') {
      tabs.push({ key: 'inventory', label: '数据库清单' })
    }
    tabs.push({ key: 'sessions', label: isRedis.value ? '连接客户端' : '当前会话' })
    tabs.push({ key: 'slow', label: isRedis.value ? '慢命令日志' : '慢 SQL 排行' })
    if (props.uiPermissions.capacityView !== false && inst.canViewCapacity !== false) {
      tabs.push({ key: 'capacity', label: isRedis.value ? '内存与大 Key' : '容量与 Top 表' })
    }
    if (inst.topologySupported && (props.uiPermissions.tabTopology || props.uiPermissions.replicaView || inst.canViewTopology)) {
      tabs.push({ key: 'topology', label: isRedis.value ? '集群节点拓扑' : '主从复制与拓扑' })
    }
    return tabs
  }

  const tabs: Array<{ key: WorkbenchPanelKey; label: string }> = [{ key: 'overview', label: '实时指标快照' }]
  if (['tidb', 'oceanbase', 'opengauss', 'kingbase', 'mariadb'].includes(inst.engine)) {
    tabs.push({ key: 'sessions', label: '当前会话' })
    tabs.push({ key: 'slow', label: '慢 SQL 排行' })
  }
  if (inst.topologySupported && (props.uiPermissions.tabTopology || inst.canViewTopology)) {
    tabs.push({ key: 'topology', label: '集群拓扑' })
  }
  return tabs
})

const normalizePanelFromQuery = (raw: unknown): WorkbenchPanelKey => {
  const val = String(raw || '').toLowerCase()
  if (val === 'replication' || val === 'topology') return 'topology'
  if (val === 'inventory' || val === 'shards' || val === 'sessions' || val === 'slow' || val === 'capacity') {
    return val
  }
  return 'overview'
}

const activePanel = ref<WorkbenchPanelKey>(normalizePanelFromQuery(route.query.panel))
const perfRange = ref<InstancePerformanceRange>(
  (['15m', '1h', '24h', '7d', '15d'] as const).includes(route.query.range as InstancePerformanceRange)
    ? (route.query.range as InstancePerformanceRange)
    : '1h'
)

const pgDatabases = ref<DatabaseCatalogResult[]>([])
const selectedDatabaseName = ref<string>(typeof route.query.databaseName === 'string' ? route.query.databaseName : '')
const needsPgDatabaseScope = computed(
  () => activePanel.value === 'sessions' || activePanel.value === 'slow' || activePanel.value === 'capacity'
)

const isPgDbDiagnosable = (db: DatabaseCatalogResult) =>
  db.allowsConnections && db.hasConnectPrivilege && Boolean(db.permissions & DATABASE_PERMISSION.DIAGNOSIS)

// Sub-panel data states
const panelLoading = ref(false)
const panelError = ref('')
const metricCards = ref<Array<{ key: string; label: string; value: string; description: string }>>([])
const metricsCollectedAt = ref('')

const sessions = ref<any[]>([])
const sessionsCollectedAt = ref('')
const sessionLimit = ref(20)
const sessionKeyword = ref('')
const onlyActiveSessions = ref(false)

const slowQueries = ref<any[]>([])
const slowCollectedAt = ref('')
const slowNotice = ref('')
const slowLimit = ref(15)

const capacityRange = ref<'24h' | '7d' | '30d'>('7d')
const capacityData = ref<any>(null)
const collectingCapacity = ref(false)
const capacityChartEl = ref<HTMLElement | null>(null)
let capacityChart: echarts.ECharts | null = null

const topologyData = ref<any>(null)
const checkingReplication = ref(false)
const replicationReloadNonce = ref(0)
const shardKeyword = ref('')
const onlyUnassignedShards = ref(false)

let loadSeq = 0

const filteredRailInstances = computed(() => {
  const kw = railKeyword.value.trim().toLowerCase()
  if (!kw) return props.instances
  return props.instances.filter(i => `${i.name} ${i.endpoint} ${i.engineName}`.toLowerCase().includes(kw))
})

const topologyNodes = computed<any[]>(() => topologyData.value?.nodes ?? [])
const topologyShards = computed<any[]>(() => topologyData.value?.shards ?? [])

const searchIndices = computed(() => aggregateSearchIndicesFromShards(topologyShards.value))
const filteredSearchIndices = computed(() => {
  const kw = shardKeyword.value.trim().toLowerCase()
  if (!kw) return searchIndices.value
  return searchIndices.value.filter(r => r.index.toLowerCase().includes(kw))
})
const filteredShards = computed(() => {
  const kw = shardKeyword.value.trim().toLowerCase()
  return topologyShards.value.filter(s => {
    if (onlyUnassignedShards.value && String(s.state || '').toUpperCase() === 'STARTED') return false
    if (kw && !String(s.index || '').toLowerCase().includes(kw)) return false
    return true
  })
})

const isSessionBusy = (row: any) => {
  const st = String(row.state || row.command || '').toLowerCase()
  if (isRedis.value) {
    return (Number(row.idleSeconds || 0) === 0 && st !== 'ping') || String(row.waitEvent || '').includes('b')
  }
  return Boolean(row.waitEvent) || (st !== '' && st !== 'idle' && st !== 'sleep')
}

const filteredSessions = computed(() => {
  const kw = sessionKeyword.value.trim().toLowerCase()
  return sessions.value.filter(s => {
    if (onlyActiveSessions.value && !isSessionBusy(s)) return false
    if (!kw) return true
    return `${s.sessionId || ''} ${s.user || ''} ${s.databaseName || ''} ${s.clientAddr || ''} ${s.state || ''} ${s.sqlText || ''}`
      .toLowerCase()
      .includes(kw)
  })
})

const capacityPoints = computed<any[]>(() => capacityData.value?.points ?? [])

const syncUrlPanel = (panel: WorkbenchPanelKey) => {
  const nextQuery: Record<string, string> = {
    tab: 'diagnosis',
    instanceId: String(props.instanceId),
  }
  if (panel !== 'overview') nextQuery.panel = panel
  if (selectedDatabaseName.value && currentInstance.value?.engine === 'postgresql') {
    nextQuery.databaseName = selectedDatabaseName.value
  }
  router.replace({ query: nextQuery })
}

const switchPanel = (panel: WorkbenchPanelKey) => {
  activePanel.value = panel
  syncUrlPanel(panel)
  void loadActivePanelData()
}

const handlePerfMetricJump = (dest: Destination, dbName?: string) => {
  if (dbName) selectedDatabaseName.value = dbName
  if (dest === 'sessions' || dest === 'slow' || dest === 'capacity') {
    switchPanel(dest)
  }
}

const ensurePgDatabasesLoaded = async (instId: number) => {
  if (currentInstance.value?.engine !== 'postgresql') {
    pgDatabases.value = []
    return
  }
  try {
    const dbs = await listInstanceDatabases(instId)
    pgDatabases.value = Array.isArray(dbs) ? dbs : []
    const validCurrent = pgDatabases.value.find(
      d => d.databaseName === selectedDatabaseName.value && isPgDbDiagnosable(d)
    )
    if (!validCurrent) {
      const preferred =
        pgDatabases.value.find(d => d.isInitial && isPgDbDiagnosable(d)) ||
        pgDatabases.value.find(d => isPgDbDiagnosable(d))
      selectedDatabaseName.value = preferred?.databaseName || ''
    }
  } catch {
    pgDatabases.value = []
  }
}

const handlePgDatabaseChange = () => {
  syncUrlPanel(activePanel.value)
  void loadActivePanelData()
}

const loadSessions = async () => {
  const inst = currentInstance.value
  if (!inst) return
  const seq = ++loadSeq
  panelLoading.value = true
  panelError.value = ''
  try {
    const res: any = await listDatabaseDiagnosisSessions(inst.id, {
      limit: sessionLimit.value,
      databaseName: inst.engine === 'postgresql' ? selectedDatabaseName.value || undefined : undefined,
    })
    if (seq !== loadSeq) return
    sessions.value = Array.isArray(res?.items) ? res.items : []
    sessionsCollectedAt.value = res?.collectedAt || ''
  } catch (err: any) {
    if (seq !== loadSeq) return
    sessions.value = []
    panelError.value = err?.message || '读取会话列表失败'
  } finally {
    if (seq === loadSeq) panelLoading.value = false
  }
}

const loadSlowQueries = async () => {
  const inst = currentInstance.value
  if (!inst) return
  const seq = ++loadSeq
  panelLoading.value = true
  panelError.value = ''
  slowNotice.value = ''
  try {
    const res: any = await listDatabaseSlowQueries(inst.id, {
      limit: slowLimit.value,
      databaseName: inst.engine === 'postgresql' ? selectedDatabaseName.value || undefined : undefined,
    })
    if (seq !== loadSeq) return
    slowQueries.value = Array.isArray(res?.items) ? res.items : []
    slowCollectedAt.value = res?.collectedAt || ''
    slowNotice.value = res?.message || ''
  } catch (err: any) {
    if (seq !== loadSeq) return
    slowQueries.value = []
    panelError.value = err?.message || '读取慢查询失败'
  } finally {
    if (seq === loadSeq) panelLoading.value = false
  }
}

const renderCapacityChart = () => {
  const el = capacityChartEl.value
  const pts = capacityPoints.value
  if (!el || pts.length === 0) {
    capacityChart?.dispose()
    capacityChart = null
    return
  }
  if (!capacityChart) {
    capacityChart = echarts.init(el)
  }
  capacityChart.setOption(
    {
      tooltip: {
        trigger: 'axis',
        formatter: (params: any) => {
          const p = Array.isArray(params) ? params[0] : params
          const pt = pts[p?.dataIndex ?? 0]
          if (!pt) return ''
          return `${pt.collectedAt}<br/>容量：<b>${pt.totalSizeText || formatBytesCompact(pt.totalSizeBytes)}</b>`
        },
      },
      grid: { top: 20, left: 64, right: 18, bottom: 26 },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: pts.map((p: any) => String(p.collectedAt || '').slice(5, 16)),
        axisLabel: { color: '#64748b', fontSize: 11 },
      },
      yAxis: {
        type: 'value',
        axisLabel: {
          color: '#64748b',
          fontSize: 11,
          formatter: (v: number) => formatBytesCompact(v),
        },
        splitLine: { lineStyle: { type: 'dashed', color: '#e2e8f0' } },
      },
      series: [
        {
          name: '容量',
          type: 'line',
          smooth: 0.25,
          showSymbol: pts.length <= 12,
          lineStyle: { width: 2.2, color: '#1d4ed8' },
          itemStyle: { color: '#1d4ed8' },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: 'rgba(29, 78, 216, 0.18)' },
              { offset: 1, color: 'rgba(29, 78, 216, 0.01)' },
            ]),
          },
          data: pts.map((p: any) => Number(p.totalSizeBytes || 0)),
        },
      ],
    },
    true
  )
}

const loadCapacity = async () => {
  const inst = currentInstance.value
  if (!inst) return
  const seq = ++loadSeq
  panelLoading.value = true
  panelError.value = ''
  try {
    const res: any = await getDatabaseCapacityTrend(inst.id, {
      range: capacityRange.value,
      topLimit: 20,
      databaseName: inst.engine === 'postgresql' ? selectedDatabaseName.value || undefined : undefined,
    })
    if (seq !== loadSeq) return
    capacityData.value = res
    await nextTick()
    renderCapacityChart()
  } catch (err: any) {
    if (seq !== loadSeq) return
    capacityData.value = null
    panelError.value = err?.message || '读取容量趋势失败'
  } finally {
    if (seq === loadSeq) panelLoading.value = false
  }
}

const handleTriggerCapacityCollect = async () => {
  const inst = currentInstance.value
  if (!inst || collectingCapacity.value) return
  collectingCapacity.value = true
  try {
    await collectDatabaseCapacitySnapshot(
      inst.id,
      inst.engine === 'postgresql' ? selectedDatabaseName.value || undefined : undefined
    )
    ElMessage.success('容量快照已采集更新')
    await loadCapacity()
    emit('refresh-list')
  } finally {
    collectingCapacity.value = false
  }
}

const loadSearchOverviewOrTopology = async () => {
  const inst = currentInstance.value
  if (!inst) return
  const seq = ++loadSeq
  panelLoading.value = true
  panelError.value = ''
  try {
    if (isSearchEngine.value) {
      const [metricsRes, topoRes]: [any, any] = await Promise.all([
        getDatabaseDiagnosisMetrics(inst.id).catch(() => null),
        getDatabaseTopology(inst.id).catch(() => null),
      ])
      if (seq !== loadSeq) return
      metricCards.value = Array.isArray(metricsRes?.cards) ? metricsRes.cards : []
      metricsCollectedAt.value = metricsRes?.collectedAt || ''
      topologyData.value = topoRes
    } else if (activePanel.value === 'topology') {
      const topoRes: any = await getDatabaseTopology(inst.id)
      if (seq !== loadSeq) return
      topologyData.value = topoRes
    } else {
      const metricsRes: any = await getDatabaseDiagnosisMetrics(inst.id)
      if (seq !== loadSeq) return
      metricCards.value = Array.isArray(metricsRes?.cards) ? metricsRes.cards : []
      metricsCollectedAt.value = metricsRes?.collectedAt || ''
    }
  } catch (err: any) {
    if (seq !== loadSeq) return
    panelError.value = err?.message || '读取诊断信息失败'
  } finally {
    if (seq === loadSeq) panelLoading.value = false
  }
}

const handleTriggerReplicationCheck = async () => {
  const inst = currentInstance.value
  if (!inst || checkingReplication.value) return
  checkingReplication.value = true
  try {
    await checkDatabaseReplication(inst.id)
    ElMessage.success('已完成主从复制状态复检')
    replicationReloadNonce.value++
    await loadSearchOverviewOrTopology()
    emit('refresh-list')
  } finally {
    checkingReplication.value = false
  }
}

const loadActivePanelData = async () => {
  const inst = currentInstance.value
  if (!inst) return
  panelError.value = ''
  if (inst.engine === 'postgresql' && needsPgDatabaseScope.value && pgDatabases.value.length === 0) {
    await ensurePgDatabasesLoaded(inst.id)
  }
  const p = activePanel.value
  if (p === 'overview') {
    if (!isPerfEngine.value) {
      await loadSearchOverviewOrTopology()
    }
    return
  }
  if (p === 'inventory') return
  if (p === 'shards' || p === 'topology') {
    await loadSearchOverviewOrTopology()
    return
  }
  if (p === 'sessions') {
    await loadSessions()
    return
  }
  if (p === 'slow') {
    await loadSlowQueries()
    return
  }
  if (p === 'capacity') {
    await loadCapacity()
  }
}

const reloadCurrentPanel = () => {
  emit('refresh-list')
  if (activePanel.value === 'topology' && isRelationalReplicationEngine.value) {
    replicationReloadNonce.value++
  }
  void loadActivePanelData()
}

const openAIOpsDiagnosis = () => {
  if (!currentInstance.value) return
  aiopsDrawerStore.open({
    scenario: 'database_diagnosis',
    databaseId: currentInstance.value.id,
    databaseName: selectedDatabaseName.value || undefined,
  })
}

const jumpToAssetWorkspace = (tab: 'query' | 'instances') => {
  if (!currentInstance.value) return
  router.push({
    path: '/asset/databases',
    query: {
      tab,
      instanceId: String(currentInstance.value.id),
    },
  })
}

let initializedForKey = ''

watch(
  [() => props.instanceId, () => currentInstance.value?.engine, () => currentInstance.value?.status],
  async ([nextId, nextEngine]) => {
    if (!nextId) {
      initializedForKey = ''
      return
    }
    const nextKey = `${nextId}:${nextEngine || 'pending'}`
    if (nextKey === initializedForKey) return
    const isIdSwitch = !initializedForKey.startsWith(`${nextId}:`)
    initializedForKey = nextKey

    loadSeq++
    if (isIdSwitch) {
      metricCards.value = []
      sessions.value = []
      slowQueries.value = []
      capacityData.value = null
      topologyData.value = null
      pgDatabases.value = []
    }
    if (!nextEngine) return

    const inst = currentInstance.value
    if (inst?.engine === 'postgresql') {
      await ensurePgDatabasesLoaded(nextId)
    }
    const validPanels = availablePanels.value.map(t => t.key)
    const queryPanel = normalizePanelFromQuery(route.query.panel)
    if (inst?.status === 'database_scope' && queryPanel === 'overview') {
      activePanel.value = 'sessions'
    } else if (validPanels.includes(queryPanel)) {
      activePanel.value = queryPanel
    } else if (!validPanels.includes(activePanel.value)) {
      activePanel.value = validPanels[0] || 'overview'
    }
    void loadActivePanelData()
  },
  { immediate: true }
)

const shortEngineLabel = (inst: DatabaseMonitoringInstance) => {
  const map: Record<string, string> = {
    postgresql: 'PG',
    mysql: 'MySQL',
    mariadb: 'MariaDB',
    redis: 'Redis',
    elasticsearch: 'ES',
    opensearch: 'OS',
    mongodb: 'Mongo',
    clickhouse: 'CK',
    tidb: 'TiDB',
  }
  return map[inst.engine] || inst.engineName || inst.engine
}

const formatBriefReading = (inst: DatabaseMonitoringInstance) => {
  const m = inst.metrics
  if (m?.clusterStatus) return m.clusterStatus.toUpperCase()
  if (m?.throughputPerSecond !== undefined && m?.throughputUnit) {
    return `${formatNum(m.throughputPerSecond, 1)} ${m.throughputUnit}`
  }
  return databaseCollectionStatusText[inst.status] || inst.status
}

const formatNodeMetrics = (row: any) => {
  const parts: string[] = []
  if (row.version) parts.push(`v${row.version}`)
  const m = row.metrics || {}
  if (m.heap_percent) parts.push(`Heap ${m.heap_percent}%`)
  if (m.used_memory_human) parts.push(`Mem ${m.used_memory_human}`)
  if (m.slots) parts.push(`Slots ${m.slots}`)
  if (row.secondsBehindSource !== undefined && row.secondsBehindSource >= 0) {
    parts.push(`延迟 ${row.secondsBehindSource}s`)
  }
  return parts.join(' · ') || '—'
}

const clampPct = (v: unknown) => Math.max(2, Math.min(100, Number(v || 0)))
const usageClass = (val: number, warnAt: number, critAt: number) =>
  val >= critAt ? 'is-crit' : val >= warnAt ? 'is-warn' : 'is-ok'

const formatNum = (val?: number | null, digits = 1) => {
  if (val === undefined || val === null || Number.isNaN(Number(val))) return '—'
  return Number(val).toFixed(digits)
}
const formatInt = (val?: number | null) => {
  if (val === undefined || val === null || Number.isNaN(Number(val))) return '—'
  return new Intl.NumberFormat('zh-CN').format(Number(val))
}

onBeforeUnmount(() => {
  capacityChart?.dispose()
  capacityChart = null
})
</script>

<style scoped>
.mw-workbench {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
  font-variant-numeric: tabular-nums;
}

.wb-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
  padding: 12px 16px;
  background: #ffffff;
  border: 1px solid #dfe5ef;
  border-radius: 10px;
}

.wb-top-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  min-width: 0;
}

.wb-back-btn,
.wb-rail-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 10px;
  border-radius: 6px;
  border: 1px solid #dfe5ef;
  background: #f8fafc;
  color: #334155;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.15s;
}
.wb-back-btn:hover,
.wb-rail-toggle:hover {
  border-color: #1d4ed8;
  color: #1d4ed8;
}

.wb-identity {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.wb-instance-name {
  margin: 0;
  font-size: 16.5px;
  font-weight: 700;
  color: #0f172a;
}

.wb-engine-pill {
  padding: 2px 8px;
  border-radius: 5px;
  font-size: 11.5px;
  font-weight: 700;
  background: #eff6ff;
  color: #1d4ed8;
}
.wb-engine-pill.is-postgresql { background: #eef2ff; color: #3730a3; }
.wb-engine-pill.is-mysql,
.wb-engine-pill.is-mariadb { background: #ecfeff; color: #0e7490; }
.wb-engine-pill.is-redis { background: #fef2f2; color: #b91c1c; }
.wb-engine-pill.is-elasticsearch,
.wb-engine-pill.is-opensearch { background: #f0fdfa; color: #0f766e; }

.wb-meta-chip,
.wb-role-chip {
  padding: 2px 7px;
  border-radius: 4px;
  font-size: 11.5px;
  font-weight: 600;
  background: #f1f5f9;
  color: #475569;
}

.wb-endpoint-mono,
.mono-text {
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  color: #475569;
}

.wb-health-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 700;
}
.wb-health-chip.is-healthy { background: #ecfdf5; color: #0f9f6e; }
.wb-health-chip.is-warning { background: #fffbeb; color: #b45309; }
.wb-health-chip.is-critical { background: #fef2f2; color: #dc2626; }
.wb-health-chip.is-unconfigured,
.wb-health-chip.is-disabled { background: #f1f5f9; color: #64748b; }

.wb-top-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.wb-host-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 10px;
  border-radius: 6px;
  border: 1px solid #dfe5ef;
  background: #f8fafc;
  color: #334155;
  font-size: 12px;
  cursor: pointer;
}
.wb-host-chip:hover {
  border-color: #1d4ed8;
  color: #1d4ed8;
}
.wb-host-chip .host-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #10b981;
}
.wb-host-chip.is-warning .host-dot { background: #f59e0b; }
.wb-host-chip.is-critical .host-dot,
.wb-host-chip.is-offline .host-dot { background: #ef4444; }
.host-metrics-mono {
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11.5px;
  color: #64748b;
}

.wb-ai-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 11px;
  border-radius: 6px;
  border: 1px solid #111827;
  background: #111827;
  color: #fde68a;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}
.wb-ai-btn:hover {
  background: #1f2937;
}

.wb-risk-banner {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 9px 14px;
  border-radius: 8px;
  font-size: 12.5px;
  background: #fffbeb;
  border: 1px solid #fcd34d;
  color: #92400e;
}
.wb-risk-banner.is-critical {
  background: #fef2f2;
  border-color: #fca5a5;
  color: #991b1b;
}
.wb-risk-tag {
  padding: 1px 8px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.8);
  font-weight: 600;
}

.wb-body {
  display: grid;
  grid-template-columns: 248px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
.wb-body.is-rail-collapsed {
  grid-template-columns: minmax(0, 1fr);
}

.wb-instance-rail {
  background: #ffffff;
  border: 1px solid #dfe5ef;
  border-radius: 10px;
  padding: 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: calc(100vh - 200px);
}
.rail-list {
  display: flex;
  flex-direction: column;
  gap: 5px;
  overflow-y: auto;
}
.rail-item {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 8px 10px;
  border-radius: 7px;
  border: 1px solid transparent;
  background: #f8fafc;
  text-align: left;
  cursor: pointer;
  transition: all 0.15s;
}
.rail-item:hover {
  border-color: #cbd5e1;
}
.rail-item.is-active {
  background: #eff6ff;
  border-color: #2563eb;
}
.rail-item-top {
  display: flex;
  align-items: center;
  gap: 6px;
}
.rail-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
  background: #10b981;
}
.rail-dot.is-warning { background: #f59e0b; }
.rail-dot.is-critical { background: #ef4444; }
.rail-dot.is-unconfigured,
.rail-dot.is-disabled { background: #94a3b8; }

.rail-name {
  flex: 1;
  font-size: 12.5px;
  font-weight: 600;
  color: #0f172a;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rail-engine {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 600;
  color: #475569;
  background: #ffffff;
  border: 1px solid #e2e8f0;
}
.rail-item-sub {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 11px;
  color: #64748b;
}
.rail-endpoint {
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rail-reading {
  font-weight: 600;
  color: #334155;
  flex: none;
}

.wb-main-stage {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
}

.wb-panel-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 8px 12px;
  background: #ffffff;
  border: 1px solid #dfe5ef;
  border-radius: 10px;
}

.wb-panel-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.wb-tab-btn {
  padding: 5px 12px;
  border-radius: 6px;
  border: none;
  background: transparent;
  color: #475569;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}
.wb-tab-btn:hover {
  color: #0f172a;
  background: #f1f5f9;
}
.wb-tab-btn.is-active {
  background: #1d4ed8;
  color: #ffffff;
  font-weight: 600;
}

.wb-pg-db-picker {
  display: flex;
  align-items: center;
  gap: 6px;
}
.picker-label {
  font-size: 12px;
  color: #64748b;
}
.pg-select {
  width: 190px;
}

.wb-stage-stack {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.wb-stage-card {
  background: #ffffff;
  border: 1px solid #dfe5ef;
  border-radius: 10px;
  padding: 14px 16px;
  min-width: 0;
}

.wb-scope-notice {
  padding: 16px;
  border-radius: 8px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  color: #1e40af;
  font-size: 13px;
}

.wb-kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(185px, 1fr));
  gap: 10px;
}

.wb-kpi-card {
  background: #ffffff;
  border: 1px solid #dfe5ef;
  border-radius: 9px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.kpi-label {
  font-size: 12px;
  color: #64748b;
}
.kpi-val {
  font-size: 20px;
  font-weight: 700;
  color: #0f172a;
}
.kpi-val.is-ok { color: #0f9f6e; }
.kpi-val.is-warn { color: #d97706; }
.kpi-val.is-crit { color: #dc2626; }
.kpi-desc {
  font-size: 11.5px;
  color: #64748b;
}

.card-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}
.card-section-head h3 {
  margin: 0;
  font-size: 14.5px;
  font-weight: 700;
  color: #0f172a;
  display: flex;
  align-items: center;
  gap: 6px;
}
.sec-sub {
  display: block;
  margin-top: 2px;
  font-size: 12px;
  color: #64748b;
}
.sec-time {
  font-size: 12px;
  color: #64748b;
}

.head-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.count-pill {
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11.5px;
  background: #f1f5f9;
  color: #475569;
}

.node-name-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}
.master-badge {
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 700;
  background: #fef3c7;
  color: #b45309;
}

.inline-meter {
  display: flex;
  align-items: center;
  gap: 8px;
}
.inline-meter-bar {
  flex: 1;
  height: 6px;
  border-radius: 3px;
  background: #e2e8f0;
  overflow: hidden;
}
.inline-meter-fill {
  height: 100%;
  border-radius: 3px;
  background: #0f9f6e;
}
.inline-meter-fill.is-warn { background: #d97706; }
.inline-meter-fill.is-crit { background: #dc2626; }

.session-state-tag {
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 11.5px;
  background: #f1f5f9;
  color: #475569;
}
.session-state-tag.is-busy {
  background: #eff6ff;
  color: #1d4ed8;
  font-weight: 600;
}

.crit-num {
  color: #dc2626;
  font-weight: 700;
}

.wb-capacity-chart {
  width: 100%;
  height: 240px;
}

.topo-findings {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-bottom: 12px;
}
.topo-finding-row {
  padding: 8px 12px;
  border-radius: 6px;
  font-size: 12.5px;
  background: #fffbeb;
  border: 1px solid #fde68a;
  color: #92400e;
}
.topo-finding-row.is-critical {
  background: #fef2f2;
  border-color: #fecaca;
  color: #991b1b;
}

@media (max-width: 1024px) {
  .wb-body {
    grid-template-columns: 1fr;
  }
  .wb-instance-rail {
    max-height: 220px;
  }
}
</style>
