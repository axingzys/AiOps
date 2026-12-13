<template>
  <section class="site-gateway-workspace" aria-label="站点网关">
    <header class="asset-table-panel gateway-toolbar">
      <div class="gateway-toolbar-counts" aria-label="网关概况">
        <span class="gateway-stat-pill">
          <i class="gateway-dot is-success" aria-hidden="true" />
          网关在线 <strong>{{ gatewayCounts.online }}</strong><em class="gateway-stat-total">/{{ gateways.length }}</em>
        </span>
        <template v-if="onlineUpgradeAvailable">
          <span class="gateway-stat-pill">
            <i class="gateway-dot" :class="gatewayCounts.updaterReady > 0 ? 'is-success' : 'is-muted'" aria-hidden="true" />
            更新器就绪 <strong>{{ gatewayCounts.updaterReady }}</strong>
          </span>
          <span class="gateway-stat-pill" :class="{ 'is-highlight': gatewayCounts.upgradeable > 0 }">
            <i class="gateway-dot" :class="gatewayCounts.upgradeable > 0 ? 'is-warning' : 'is-muted'" aria-hidden="true" />
            可升级 <strong>{{ gatewayCounts.upgradeable }}</strong>
          </span>
        </template>
      </div>
      <div class="asset-row-actions gateway-actions">
        <el-button :icon="Download" @click="openInstallers()">下载网关包</el-button>
        <el-button class="asset-primary-action" :icon="Plus" @click="openCreate">新建网关</el-button>
      </div>
    </header>

    <aside class="asset-table-panel gateway-list" aria-label="网关列表">
      <div class="gateway-list-heading">
        <h3>网关 <span>{{ gateways.length }}</span></h3>
        <div class="asset-row-actions">
          <el-button :icon="Refresh" size="small" aria-label="刷新网关" title="刷新网关" :loading="loading" @click="refresh" />
        </div>
      </div>

      <div v-if="gateways.length > 1" class="gateway-list-filters">
        <el-input v-model="keyword" :prefix-icon="Search" size="small" aria-label="搜索网关" placeholder="搜索网关名或地址" clearable />
        <el-select v-model="statusFilter" size="small" aria-label="网关状态" placeholder="全部状态" clearable>
          <el-option v-for="state in gatewayStates" :key="state.label" :label="state.label" :value="state.label" />
        </el-select>
      </div>
      <el-alert v-if="gatewayError" class="gateway-list-error" :title="gatewayError" type="error" :closable="false" show-icon />
      <div v-if="filteredGateways.length" class="gateway-list-items">
        <button
          v-for="gateway in filteredGateways"
          :key="gateway.id"
          type="button"
          class="gateway-list-item"
          :class="{ 'is-disabled-gateway': !gateway.enabled }"
          :aria-pressed="selected?.id === gateway.id"
          @click="emit('select', gateway.id)"
        >
          <span class="gateway-list-item-title">
            <strong :title="gateway.name">{{ gateway.name }}</strong>
            <el-tag size="small" :type="gatewayState(gateway).tone">{{ gatewayState(gateway).label }}</el-tag>
          </span>
          <span class="gateway-list-item-url" :title="gateway.url">{{ gateway.url }}</span>
          <span class="gateway-list-item-meta">
            <span class="gateway-member-count">接入 {{ gateway.hostCount }} 台主机</span>
            <span v-if="gateway.version" class="gateway-version-chip" :class="{ 'is-upgradeable': gateway.upgradeReady }">
              {{ gateway.version }}
            </span>
          </span>
        </button>
      </div>
      <p v-else class="gateway-list-empty">
        {{ loading ? '正在加载网关' : gateways.length ? '没有符合条件的网关' : gatewayError ? '点击刷新重试' : '暂无网关' }}
      </p>
    </aside>

    <div v-if="selected" class="gateway-detail">
      <section class="asset-table-panel gateway-overview" :aria-label="'网关详情 ' + selected.name">
        <div class="gateway-overview-heading">
          <div class="gateway-title">
            <span class="gateway-icon" :class="{ 'is-offline': !selected.online || !selected.enabled }" aria-hidden="true">
              <el-icon><Connection /></el-icon>
            </span>
            <div class="gateway-title-body">
              <div class="gateway-title-line">
                <h3 :title="selected.name">{{ selected.name }}</h3>
                <el-tag size="small" :type="gatewayState(selected).tone">{{ gatewayState(selected).label }}</el-tag>
                <el-tag v-if="selected.supportsRdp" size="small" effect="plain" class="gateway-cap-tag">支持 RDP</el-tag>
              </div>
              <div class="gateway-meta-strip">
                <span class="gateway-url-inline">
                  <span class="gateway-identifier">{{ selected.url }}</span>
                  <el-button link type="primary" size="small" :icon="CopyDocument" aria-label="复制网关地址" @click="copyValue(selected.url, '网关地址')">复制</el-button>
                </span>
                <span class="gateway-meta-sep" aria-hidden="true" />
                <span class="gateway-muted" :title="formatTime(selected.lastSeenAt)">
                  最近联系 {{ selected.lastSeenAt ? formatRelativeTime(selected.lastSeenAt) : '—' }}
                </span>
                <span class="gateway-meta-sep" aria-hidden="true" />
                <span class="gateway-group-inline">
                  <span class="gateway-muted">
                    默认分组：<strong>{{ selected.defaultGroupName || '未绑定' }}</strong>
                  </span>
                  <el-button link type="primary" size="small" :disabled="busy" @click="openGroupConfig(selected)">
                    {{ selected.defaultGroupId ? '设置/同步' : '绑定分组' }}
                  </el-button>
                </span>
              </div>
            </div>
          </div>

          <div class="asset-row-actions gateway-actions">
            <div class="gateway-split-action">
              <el-button
                :icon="DocumentChecked"
                :disabled="busy || selectedInspectionHostCount === 0"
                @click="openSiteInspection"
              >巡检本站点</el-button>
              <el-dropdown trigger="click" @command="handleInspectionAction">
                <el-button :icon="ArrowDown" aria-label="更多巡检操作" :disabled="busy" class="gateway-split-caret" />
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="schedule" :icon="Timer">定时巡检本站点</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
            <el-button class="asset-primary-action" :icon="Plus" :disabled="!selected.enabled || busy" @click="openBinding('member')">绑定主机</el-button>
            <el-dropdown trigger="click" @command="handleGatewayAction">
              <el-button :icon="MoreFilled" aria-label="更多网关操作" :disabled="busy" />
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="group">关联分组与同步主机</el-dropdown-item>
                  <el-dropdown-item command="install">安装与登记</el-dropdown-item>
                  <el-dropdown-item command="toggle" divided>{{ selected.enabled ? '停用网关' : '启用网关' }}</el-dropdown-item>
                  <el-dropdown-item
                    command="delete"
                    divided
                    :disabled="!!deleteBlockReason"
                    :style="deleteBlockReason ? undefined : { color: 'var(--el-color-danger)' }"
                  >
                    {{ deleteBlockReason ? '删除网关（' + deleteBlockReason + '）' : '删除网关' }}
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>
        </div>

        <div class="gateway-cards-grid">
          <div class="gateway-subcard gateway-self-card">
            <div class="gateway-subcard-head">
              <h4>网关本机</h4>
              <div class="asset-row-actions gateway-subcard-actions">
                <el-button v-if="selfDesktopHost" link type="primary" size="small" @click="openPreflight(selfDesktopHost)">本机桌面预检</el-button>
                <el-button link type="primary" size="small" :disabled="!selected.enabled || busy" @click="openBinding('self')">
                  {{ selected.selfHostId ? '更换本机资产' : '关联本机资产' }}
                </el-button>
                <el-button v-if="selected.selfHostId" link size="small" :disabled="busy" @click="unlinkSelfHost">解除关联</el-button>
              </div>
            </div>
            <div v-if="selected.selfHostId" class="gateway-subcard-body">
              <div class="gateway-self-row">
                <RouterLink class="gateway-host-link" :to="hostLocation(selected.selfHostId)">
                  {{ selected.selfHostName || ('资产 #' + selected.selfHostId) }}
                </RouterLink>
                <el-tag v-if="selected.selfReportAt" size="small" type="success" effect="light">采集正常</el-tag>
              </div>
              <p class="gateway-muted" :title="formatTime(selected.selfReportAt)">
                {{ selected.selfReportAt ? '最近采集 ' + formatRelativeTime(selected.selfReportAt) + '（' + formatTime(selected.selfReportAt) + '）' : '等待本机采集上报' }}
              </p>
            </div>
            <div v-else class="gateway-subcard-body is-empty">
              <p class="gateway-muted">待关联本机资产，关联后将通过网关自动采集本机指标、端口与进程。</p>
            </div>
          </div>

          <div class="gateway-subcard gateway-upgrade-card" :class="{ 'is-upgrade-ready': selected.upgradeReady }">
            <div class="gateway-subcard-head">
              <h4>{{ selected.upgradeMode === 'online' ? 'Windows x64 在线升级' : 'Windows x64 手动升级' }}</h4>
              <div class="asset-row-actions gateway-subcard-actions">
                <el-button
                  v-if="selected.upgradeMode === 'online' && selected.version && ['unseen', 'stale'].includes(selected.updaterStatus || '')"
                  link
                  type="primary"
                  size="small"
                  @click="openInstallers('repair')"
                >修复更新器</el-button>
                <el-button size="small" @click="openUpgradeHistory(selected)">任务历史</el-button>
                <el-tooltip v-if="selected.upgradeMode === 'online'" :content="upgradeBlockReason" :disabled="!upgradeBlockReason" placement="top">
                  <span :tabindex="upgradeBlockReason ? 0 : undefined" :aria-label="upgradeBlockReason || undefined">
                    <el-button
                      size="small"
                      :class="selected.upgradeReady ? 'asset-primary-action' : 'gateway-muted-action'"
                      :disabled="!selected.upgradeReady || busy"
                      @click="queueUpgrade(selected)"
                    >安全升级</el-button>
                  </span>
                </el-tooltip>
                <el-button v-else size="small" class="asset-primary-action" @click="openInstallers('manual')">手动升级</el-button>
              </div>
            </div>
            <div class="gateway-subcard-body">
              <div class="gateway-version-bar">
                <span class="gateway-kv">
                  <span class="gateway-kv-label">当前版本</span>
                  <strong class="gateway-kv-val">{{ selected.version || '未上报版本' }}</strong>
                </span>
                <span class="gateway-kv">
                  <span class="gateway-kv-label">目标版本</span>
                  <strong class="gateway-kv-val">{{ selected.upgradeVersion || '暂无发布版本' }}</strong>
                </span>
                <span v-if="selected.upgradeMode === 'online'" class="gateway-kv">
                  <span class="gateway-kv-label">更新器</span>
                  <el-tag size="small" :type="updaterState(selected).tone">{{ updaterState(selected).label }}</el-tag>
                  <span v-if="selected.updaterContactAt" class="gateway-muted" :title="formatTime(selected.updaterContactAt)">
                    {{ formatRelativeTime(selected.updaterContactAt) }}
                  </span>
                </span>
              </div>
              <div v-if="selected.upgradeMode === 'online' && selected.upgrade" class="gateway-upgrade-status">
                <el-tag :type="upgradeStates[selected.upgrade.status]?.tone" size="small">
                  {{ upgradeStates[selected.upgrade.status]?.label || selected.upgrade.status }}
                </el-tag>
                <span class="gateway-muted">{{ selected.upgrade.fromVersion }} → {{ selected.upgrade.targetVersion }}</span>
                <span v-if="selected.upgrade.message" class="gateway-muted">{{ selected.upgrade.message }}</span>
              </div>
              <p v-if="upgradeBlockReason || (selected.upgradeMode === 'online' && memberRecovery)" class="gateway-muted gateway-upgrade-note">
                <span v-if="upgradeBlockReason">{{ upgradeBlockReason }}</span>
                <span v-if="upgradeBlockReason && selected.upgradeMode === 'online' && memberRecovery"> · </span>
                <span v-if="selected.upgradeMode === 'online' && memberRecovery">
                  切换后已有 {{ memberRecovery.reported }} / {{ memberRecovery.total }} 台接入主机上报
                </span>
              </p>
            </div>
          </div>
        </div>
      </section>

      <section class="asset-table-panel gateway-members" aria-label="接入主机">
        <div class="gateway-members-heading">
          <div class="gateway-members-bar">
            <div class="gateway-members-title-group">
              <h3>接入主机 <span>{{ selected.hostCount }}</span></h3>
              <div v-if="members.length" class="gateway-member-pills" role="group" aria-label="接入主机状态筛选">
                <button
                  v-for="pill in memberFilterPills"
                  :key="pill.key"
                  type="button"
                  class="gateway-filter-pill"
                  :class="{ 'is-active': memberFilter === pill.key }"
                  @click="memberFilter = pill.key"
                >
                  {{ pill.label }} <span>{{ pill.count }}</span>
                </button>
              </div>
            </div>
            <div class="asset-row-actions gateway-members-tools">
              <el-input
                v-if="members.length"
                v-model="memberKeyword"
                size="small"
                :prefix-icon="Search"
                aria-label="搜索接入主机"
                placeholder="搜索主机名或 IP"
                clearable
                class="gateway-member-search"
              />
              <el-button
                v-if="members.length"
                size="small"
                :icon="CircleCheck"
                :loading="batchPreflightRunning"
                :disabled="!selected.enabled || !selected.online || busy || batchPreflightRunning || !filteredMembers.length"
                @click="runBatchMaintenancePreflight"
              >
                {{ batchPreflightRunning ? `预检中 (${batchPreflightDone}/${batchPreflightTotal})` : '批量维护预检' }}
              </el-button>
            </div>
          </div>
          <el-alert v-if="memberError" :title="memberError" type="error" :closable="false" show-icon />
        </div>

        <el-table
          v-if="filteredMembers.length || membersLoading || memberKeyword.trim() || memberFilter !== 'all'"
          v-loading="membersLoading && !members.length"
          :data="filteredMembers"
          class="asset-list-table gateway-members-table"
          row-key="id"
          :scrollbar-tabindex="0"
          :empty-text="memberError ? '请刷新后重试' : '没有符合条件的接入主机'"
        >
          <el-table-column label="主机" min-width="200">
            <template #default="{ row }">
              <div class="gateway-host-cell">
                <RouterLink class="gateway-host-link" :to="hostLocation(row.id)">{{ row.name || row.ip }}</RouterLink>
                <span class="gateway-os-pill" :class="row.osType === 'windows' ? 'is-win' : 'is-linux'">{{ osLabel(row) }}</span>
              </div>
              <div v-if="row.name && row.name !== row.ip" class="gateway-muted gateway-host-ip">{{ row.ip }}</div>
            </template>
          </el-table-column>
          <el-table-column label="最近 Agent 上报" min-width="180">
            <template #default="{ row }">
              <div v-if="row.lastReportAt" class="gateway-report-cell">
                <span class="gateway-report-fresh">
                  <i class="gateway-dot" :class="reportFreshClass(row.lastReportAt)" aria-hidden="true" />
                  {{ formatRelativeTime(row.lastReportAt) }}
                </span>
                <span class="gateway-muted gateway-report-exact">{{ formatTime(row.lastReportAt) }}</span>
              </div>
              <span v-else class="gateway-muted">等待上报</span>
            </template>
          </el-table-column>
          <el-table-column v-for="check in preflightChecks" :key="check.kind" :label="check.label" min-width="124">
            <template #default="{ row }">
              <div v-if="checkAvailable(row, check.kind)" class="gateway-check-cell">
                <button
                  type="button"
                  class="gateway-check-pill-btn"
                  :title="checkTooltip(row, check.kind, check.label)"
                  @click="openPreflight(row)"
                >
                  <el-tag size="small" :type="checkState(row, check.kind).tone">
                    {{ checkState(row, check.kind).label }}
                  </el-tag>
                </button>
                <span
                  v-if="checkResult(row, check.kind)?.checkedAt"
                  class="gateway-muted gateway-check-time"
                  :class="{ 'is-stale': isPreflightStale(checkResult(row, check.kind)?.checkedAt) }"
                  :title="formatTime(checkResult(row, check.kind)?.checkedAt)"
                >
                  {{ formatRelativeTime(checkResult(row, check.kind)?.checkedAt) }}
                </span>
              </div>
              <span v-else class="gateway-muted">{{ row.osType === 'windows' ? 'RDP 未启用' : '仅 Windows' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="138" align="right" fixed="right">
            <template #default="{ row }">
              <div class="asset-row-actions gateway-row-actions">
                <el-button link type="primary" @click="openPreflight(row)">连接检查</el-button>
                <el-dropdown trigger="click" @command="unbind(row)">
                  <el-button link :icon="MoreFilled" :aria-label="'主机操作 ' + row.name" :disabled="busy" />
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="direct">改为直连</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
        </el-table>

        <div v-else class="gateway-members-empty">
          <p class="gateway-members-empty-title">{{ memberError ? '请刷新后重试' : '暂无接入主机' }}</p>
          <p class="gateway-muted">
            {{ selected.enabled ? '绑定内网主机后，其 Agent 指标、巡检与终端会话将经该网关安全转发。' : '当前网关已停用，启用网关后即可绑定内网主机。' }}
          </p>
          <el-button
            v-if="selected.enabled"
            size="small"
            class="asset-primary-action"
            :icon="Plus"
            :disabled="busy"
            @click="openBinding('member')"
          >绑定接入主机</el-button>
        </div>
      </section>
    </div>
    <div v-else class="asset-table-panel">
      <el-empty
        :description="loading ? '正在加载站点网关' : gatewayError ? '网关列表暂时不可用' : '新建网关后，将内网主机接入 OpsCenter'"
        :image-size="80"
      />
    </div>

    <el-dialog v-model="preflightVisible" title="连接检查" width="min(620px, 94vw)" append-to-body>
      <template v-if="selected && preflightHost">
        <div class="gateway-preflight-toolbar">
          <div class="gateway-preflight-target">
            <strong>{{ preflightHost.name || preflightHost.ip }}</strong>
            <span v-if="preflightHost.name !== preflightHost.ip" class="gateway-muted">{{ preflightHost.ip }}</span>
            <span>经 {{ selected.name }}</span>
          </div>
          <el-button
            v-if="visiblePreflightChecks.length > 1"
            size="small"
            class="asset-primary-action"
            :loading="preflightRunning"
            :disabled="preflightRunning"
            @click="runAllPreflight"
          >全部检查</el-button>
        </div>
        <section v-for="check in visiblePreflightChecks" :key="check.kind" class="gateway-check" :aria-label="check.label">
          <div class="gateway-check-heading">
            <h4>{{ check.label }}</h4>
            <el-button
              size="small"
              :loading="checkResult(preflightHost, check.kind)?.status === 'checking'"
              :disabled="!checkAvailable(preflightHost, check.kind)"
              @click="runPreflight(preflightHost, check.kind)"
            >运行{{ check.label }}</el-button>
          </div>
          <p class="gateway-muted">{{ check.description }}</p>
          <div v-if="checkAvailable(preflightHost, check.kind)" class="gateway-check-result" aria-live="polite">
            <el-tag size="small" :type="checkState(preflightHost, check.kind).tone">{{ checkState(preflightHost, check.kind).label }}</el-tag>
            <span v-if="checkResult(preflightHost, check.kind)?.checkedAt" class="gateway-muted">
              {{ formatTime(checkResult(preflightHost, check.kind)?.checkedAt) }}
              <template v-if="isPreflightStale(checkResult(preflightHost, check.kind)?.checkedAt)"> · 已超 7 天，建议复检</template>
            </span>
            <p v-if="checkResult(preflightHost, check.kind)?.message" class="gateway-check-message">{{ checkResult(preflightHost, check.kind)?.message }}</p>
          </div>
          <p v-else class="gateway-muted">适用于已启用 RDP 的 Windows 主机。</p>
        </section>
      </template>
      <template #footer><el-button @click="preflightVisible = false">关闭</el-button></template>
    </el-dialog>

    <el-dialog v-model="bindingVisible" :title="bindingKind === 'member' ? '绑定接入主机' : '关联网关本机'" width="min(500px, 94vw)" append-to-body>
      <p v-if="bindingKind === 'member'" class="gateway-form-note">已安装 Agent 的主机需要将上报地址切换到 {{ selected?.name }}。接入结果可通过主机后续上报查看。</p>
      <p v-else class="gateway-form-note">选择运行 {{ selected?.name }} 的主机资产，由网关采集本机数据。</p>
      <el-select
        v-model="hostToBind"
        filterable remote clearable reserve-keyword
        aria-label="选择主机资产"
        placeholder="搜索主机名或 IP"
        :remote-method="searchHosts"
        :loading="searching"
        class="gateway-full-width"
      >
        <el-option v-for="host in hostOptions" :key="host.id" :value="host.id" :label="hostLabel(host)" />
      </el-select>
      <template #footer>
        <el-button @click="bindingVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :disabled="!hostToBind || !selected?.enabled" :loading="busy" @click="submitBinding">
          {{ bindingKind === 'member' ? '确认绑定' : '保存关联' }}
        </el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="createVisible" title="新建站点网关" width="min(500px, 94vw)" append-to-body>
      <el-form label-position="top" @submit.prevent="create">
        <el-form-item label="网关名称" required><el-input v-model="form.name" maxlength="100" placeholder="例如：珠海消防-zhxf" /></el-form-item>
        <el-form-item label="站点主机可访问的 HTTPS 地址" required>
          <el-input v-model="form.url" placeholder="https://10.101.167.154" />
        </el-form-item>
        <el-form-item label="默认归属资产分组">
          <el-radio-group v-model="form.groupMode">
            <el-radio value="auto">自动创建/关联同名站点分组</el-radio>
            <el-radio value="existing" :disabled="groupOptions.length === 0">选择已有分组</el-radio>
            <el-radio value="none">暂不绑定</el-radio>
          </el-radio-group>
          <el-tree-select
            v-if="form.groupMode === 'existing'"
            v-model="form.defaultGroupId"
            :data="groupOptions"
            :props="{ value: 'id', label: 'name', children: 'children' }"
            check-strictly
            clearable
            filterable
            default-expand-all
            placeholder="选择站点主机默认归入的资产分组"
            class="gateway-full-width"
            style="margin-top: 8px;"
          />
          <el-tree-select
            v-else-if="form.groupMode === 'auto' && groupOptions.length > 0"
            v-model="form.parentGroupId"
            :data="groupOptions"
            :props="{ value: 'id', label: 'name', children: 'children' }"
            check-strictly
            clearable
            filterable
            default-expand-all
            placeholder="选填：选择上级分组（不选则创建为顶级站点分组）"
            class="gateway-full-width"
            style="margin-top: 8px;"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="busy" :disabled="!form.name.trim() || !form.url.trim()" @click="create">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="groupConfigVisible" title="站点默认资产分组与主机同步" width="min(500px, 94vw)" append-to-body>
      <el-form label-position="top" @submit.prevent="saveGroupConfig">
        <el-form-item label="网关名称" required>
          <el-input v-model="groupConfigForm.name" maxlength="100" />
        </el-form-item>
        <el-form-item label="默认归属资产分组">
          <el-radio-group v-model="groupConfigForm.groupMode">
            <el-radio value="existing" :disabled="groupOptions.length === 0">绑定已有分组</el-radio>
            <el-radio value="auto">自动创建同名站点分组</el-radio>
            <el-radio value="none">解除默认分组</el-radio>
          </el-radio-group>
          <el-tree-select
            v-if="groupConfigForm.groupMode === 'existing'"
            v-model="groupConfigForm.defaultGroupId"
            :data="groupOptions"
            :props="{ value: 'id', label: 'name', children: 'children' }"
            check-strictly
            clearable
            filterable
            default-expand-all
            placeholder="选择该站点网关对应的资产分组（如 珠海消防）"
            class="gateway-full-width"
            style="margin-top: 8px;"
          />
          <el-tree-select
            v-else-if="groupConfigForm.groupMode === 'auto' && groupOptions.length > 0"
            v-model="groupConfigForm.parentGroupId"
            :data="groupOptions"
            :props="{ value: 'id', label: 'name', children: 'children' }"
            check-strictly
            clearable
            filterable
            default-expand-all
            placeholder="选填：上级分组（不选则建为顶级站点分组）"
            class="gateway-full-width"
            style="margin-top: 8px;"
          />
        </el-form-item>

        <template v-if="groupConfigForm.groupMode !== 'none'">
          <el-checkbox v-model="groupConfigForm.syncHosts">
            保存后立即将本站点主机（含网关本机与接入主机）同步至该分组
          </el-checkbox>
          <div v-if="groupConfigForm.syncHosts" style="margin-top: 6px; padding-left: 22px;">
            <el-radio-group v-model="groupConfigForm.onlyUngrouped" size="small">
              <el-radio :value="false">对齐本站点全部主机</el-radio>
              <el-radio :value="true">仅同步当前未分组主机</el-radio>
            </el-radio-group>
          </div>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="groupConfigVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="busy" :disabled="!groupConfigForm.name.trim()" @click="saveGroupConfig">
          保存并应用
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="installVisible"
      :title="installGateway ? installGateway.name + ' · 安装与登记' : '安装与登记'"
      width="min(560px, 94vw)"
      append-to-body
      @close="clearEnrollment"
    >
      <div v-if="installGateway">
        <el-button link type="primary" :icon="Download" @click="openInstallers()">下载网关包</el-button>
        <div class="gateway-enrollment">
          <div class="gateway-check-heading">
            <h4>登记令牌</h4>
            <el-button v-if="!enrollment" size="small" :disabled="!installGateway.enabled" :loading="busy" @click="rotate(installGateway)">生成登记令牌</el-button>
          </div>
          <p class="gateway-muted">令牌在 15 分钟内可使用一次。重新登记成功后，网关会使用新身份连接平台。</p>
          <template v-if="enrollment">
            <el-input
              :model-value="enrollment.enrollmentToken"
              :type="enrollmentRevealed ? 'text' : 'password'"
              readonly
              aria-label="一次性网关登记令牌"
            >
              <template #suffix>
                <el-button
                  link
                  :icon="enrollmentRevealed ? Hide : View"
                  :aria-label="enrollmentRevealed ? '隐藏登记令牌' : '显示登记令牌'"
                  @click="enrollmentRevealed = !enrollmentRevealed"
                />
              </template>
              <template #append><el-button aria-label="复制登记令牌" @click="copyValue(enrollment.enrollmentToken, '登记令牌')">复制</el-button></template>
            </el-input>
            <p class="gateway-muted">有效期至 {{ formatTime(enrollment.expiresAt) }}</p>
            <p>将令牌保存到网关主机上仅服务账号可读的临时文件。首次启动用 <code>--enroll-token-file</code> 读取，登记成功后删除该文件。</p>
          </template>
        </div>
      </div>
      <template #footer><el-button @click="installVisible = false">关闭</el-button></template>
    </el-dialog>

    <el-dialog v-model="installersVisible" :title="installerMode === 'download' ? '下载网关包' : installerInstructions.title" width="min(590px, 94vw)" append-to-body>
      <el-alert v-if="installersError" :title="installersError" type="error" :closable="false" show-icon />
      <ul v-loading="installersLoading" class="gateway-installer-list">
        <li v-for="pkg in visibleInstallers" :key="pkg.arch" class="gateway-installer">
          <div class="gateway-installer-heading">
            <div>
              <strong>{{ installerLabels[pkg.arch] }}</strong>
              <span v-if="pkg.version" class="gateway-muted">{{ pkg.version }}</span>
              <p v-if="!pkg.available" class="gateway-muted">{{ pkg.arch === 'windows-amd64' ? '暂无通过校验的签名安装包' : '暂无该架构的制品' }}</p>
            </div>
            <el-link v-if="pkg.available" type="primary" :href="installerURL(pkg)" download>下载</el-link>
          </div>
          <div v-if="pkg.sha256" class="gateway-checksum">
            <span class="gateway-muted">SHA-256</span>
            <code>{{ pkg.sha256 }}</code>
            <el-button link type="primary" aria-label="复制 SHA-256" @click="copyValue(pkg.sha256 || '', '校验值')">复制</el-button>
          </div>
        </li>
      </ul>
      <div v-if="installerMode !== 'download' && visibleInstallers.some(pkg => pkg.available)" class="gateway-install-instructions">
        <p>{{ installerInstructions.description }}</p>
        <code>{{ installerInstructions.command }}</code>
        <el-button link type="primary" @click="copyValue(installerInstructions.command, '安装命令')">复制命令</el-button>
      </div>
      <template #footer><el-button @click="installersVisible = false">关闭</el-button></template>
    </el-dialog>

    <el-drawer v-model="historyVisible" :title="'升级任务 · ' + (historyGateway?.name || '')" size="min(760px, 94vw)" append-to-body>
      <div v-if="historyGateway" class="gateway-history">
        <div class="gateway-history-heading">
          <span class="gateway-muted">最近 30 条任务</span>
          <el-button size="small" :icon="Refresh" :loading="historyLoading" @click="loadUpgradeHistory(historyGateway.id)">刷新</el-button>
        </div>
        <el-alert v-if="historyError" :title="historyError" type="error" :closable="false" show-icon />
        <el-table v-loading="historyLoading && !historyRows.length" :data="historyRows" row-key="id" empty-text="暂无升级任务">
          <el-table-column label="版本" min-width="175">
            <template #default="{ row }">
              <div>{{ row.targetVersion }}</div>
              <div class="gateway-muted">原版本 {{ row.fromVersion }}</div>
            </template>
          </el-table-column>
          <el-table-column label="进度与结果" min-width="210">
            <template #default="{ row }">
              <el-tag size="small" :type="upgradeStates[row.status as SiteGatewayUpgrade['status']]?.tone">
                {{ upgradeStates[row.status as SiteGatewayUpgrade['status']]?.label || row.status }}
              </el-tag>
              <div v-if="row.message" class="gateway-muted">{{ row.message }}</div>
            </template>
          </el-table-column>
          <el-table-column label="提交 / 更新" min-width="180">
            <template #default="{ row }">
              <div>{{ formatTime(row.requestedAt) }}</div>
              <div class="gateway-muted">{{ formatTime(row.updatedAt) }}</div>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </el-drawer>

    <BatchInspectionDialog
      v-if="siteInspectionVisible"
      v-model="siteInspectionVisible"
      :site-gateway="selectedGatewayOption"
      @created="handleSiteInspectionCreated"
    />

    <ScheduleDialog
      v-if="siteScheduleVisible"
      v-model="siteScheduleVisible"
      :initial-site-gateway="selectedGatewayOption"
      @saved="handleSiteScheduleSaved"
    />

    <BatchProgressDrawer
      v-if="inspectionBatchVisible || inspectionBatchId > 0"
      v-model="inspectionBatchVisible"
      :batch-id="inspectionBatchId"
      @open-report="openInspectionReport"
      @open-batch="inspectionBatchId = $event"
    />

    <ReportDetailDrawer
      v-if="inspectionReportVisible || inspectionReportId > 0"
      v-model="inspectionReportVisible"
      :report-id="inspectionReportId"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, shallowReactive, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ArrowDown, CircleCheck, Connection, CopyDocument, DocumentChecked, Download, Hide, MoreFilled, Plus, Refresh, Search, Timer, View } from '@element-plus/icons-vue'
import {
  bindSiteGatewayHost, createSiteGateway, deleteSiteGateway, enableSiteGateway, listSiteGatewayHosts, listSiteGatewayInstallers,
  listSiteGatewayUpgradeHistory, listSiteGateways, preflightSiteGatewayDesktop, preflightSiteGatewayHost, rotateSiteGateway,
  setSiteGatewaySelfHost, updateSiteGateway, upgradeSiteGateway
} from '@/api/agent'
import type { SiteGateway, SiteGatewayEnrollment, SiteGatewayHost, SiteGatewayInstaller, SiteGatewayOption, SiteGatewayPreflightResult, SiteGatewayUpgrade } from '@/api/agent'
import { getGroupNavigation, type AssetGroupNode } from '@/api/assetGroup'
import { getHostList } from '@/api/host'
import BatchInspectionDialog from '../host-inspection/BatchInspectionDialog.vue'
import ScheduleDialog from '../host-inspection/ScheduleDialog.vue'
import BatchProgressDrawer from '../host-inspection/BatchProgressDrawer.vue'
import ReportDetailDrawer from '../host-inspection/ReportDetailDrawer.vue'

const props = defineProps<{ active: boolean; gatewayId?: number }>()
const emit = defineEmits<{ changed: []; select: [gatewayId: number] }>()

const gatewayStates = {
  online: { label: '在线', tone: 'success' },
  offline: { label: '联系超时', tone: 'warning' },
  pending: { label: '等待联系', tone: 'info' },
  disabled: { label: '已停用', tone: 'info' }
} as const

const upgradeStates = {
  pending: { label: '等待网关领取', tone: 'info' },
  downloading: { label: '下载与校验', tone: 'primary' },
  switching: { label: '切换并等待回连', tone: 'warning' },
  succeeded: { label: '升级成功', tone: 'success' },
  failed: { label: '升级失败', tone: 'danger' },
  rolled_back: { label: '已自动回退', tone: 'warning' },
  rollback_failed: { label: '回退待恢复', tone: 'danger' }
} as const

const updaterStates = {
  unseen: { label: '从未联系', tone: 'info' },
  stale: { label: '联系超时', tone: 'warning' },
  key_mismatch: { label: '公钥不一致', tone: 'danger' },
  ready: { label: '就绪', tone: 'success' }
} as const
const updaterState = (gateway: SiteGateway) => updaterStates[gateway.updaterStatus || 'unseen']

function gatewayState(gateway: SiteGateway) {
  if (!gateway.enabled) return gatewayStates.disabled
  if (gateway.online) return gatewayStates.online
  return gateway.lastSeenAt ? gatewayStates.offline : gatewayStates.pending
}

const gateways = ref<SiteGateway[]>([])
const onlineUpgradeAvailable = computed(() => gateways.value.some(gateway => gateway.upgradeMode === 'online'))
const gatewayCounts = computed(() => ({
  online: gateways.value.filter(gateway => gateway.online).length,
  updaterReady: gateways.value.filter(gateway => gateway.enabled && gateway.updaterStatus === 'ready').length,
  upgradeable: gateways.value.filter(gateway => gateway.upgradeReady).length
}))
const keyword = ref('')
const statusFilter = ref('')
const selected = computed(() => gateways.value.find(gateway => gateway.id === props.gatewayId) || gateways.value[0])
const filteredGateways = computed(() => {
  if (gateways.value.length <= 1) return gateways.value
  const search = keyword.value.trim().toLowerCase()
  return gateways.value.filter(gateway => (
    (!statusFilter.value || gatewayState(gateway).label === statusFilter.value) &&
    (!search || [gateway.name, gateway.url].some(text => text.toLowerCase().includes(search)))
  ))
})
const members = ref<SiteGatewayHost[]>([])
const memberKeyword = ref('')
type MemberFilterKey = 'all' | 'reported' | 'unreported' | 'failed'
const memberFilter = ref<MemberFilterKey>('all')
const upgradeBlockReason = computed(() =>
  selected.value?.upgradeMode !== 'online' || selected.value.upgradeReady ? '' : selected.value.upgradeBlockReason || '等待网关就绪'
)
const deleteBlockReason = computed(() => {
  const gateway = selected.value
  if (!gateway) return ''
  if (gateway.enabled) return '需先停用'
  if (gateway.hostCount > 0) return '需先解绑主机'
  if (gateway.selfHostId) return '需先解除本机关联'
  if (gateway.upgrade && ['pending', 'downloading', 'switching', 'rollback_failed'].includes(gateway.upgrade.status)) {
    return '升级处理中'
  }
  return ''
})
const memberRecovery = computed(() => {
  const gateway = selected.value
  const task = gateway?.upgrade
  if (!gateway?.hostCount || !task?.switchAt || !['succeeded', 'rolled_back'].includes(task.status)) return null
  const recoveredAt = Date.parse(task.updatedAt)
  if (!Number.isFinite(recoveredAt)) return null
  return {
    reported: members.value.filter(member => member.lastReportAt && Date.parse(member.lastReportAt) > recoveredAt).length,
    total: gateway.hostCount
  }
})
const loading = ref(false)
const membersLoading = ref(false)
const gatewayError = ref('')
const memberError = ref('')
const busy = ref(false)
let gatewaySequence = 0
let memberSequence = 0

const nowMs = ref(Date.now())
const formatTime = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—'
function formatRelativeTime(value?: string) {
  if (!value) return '—'
  const ts = Date.parse(value)
  if (!Number.isFinite(ts)) return '—'
  const diffSec = Math.max(0, Math.floor((nowMs.value - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}
function reportFreshClass(value?: string) {
  if (!value) return 'is-muted'
  const ts = Date.parse(value)
  if (!Number.isFinite(ts)) return 'is-muted'
  const diffSec = Math.max(0, (nowMs.value - ts) / 1000)
  if (diffSec <= 180) return 'is-success'
  if (diffSec <= 900) return 'is-warning'
  return 'is-danger'
}
const osLabel = (host: SiteGatewayHost) => host.osType === 'windows' ? 'Windows' : host.osType === 'linux' ? 'Linux' : '系统未知'
const hostLabel = (host: SiteGatewayHost) => host.name && host.name !== host.ip ? host.name + ' · ' + host.ip : host.ip
const hostLocation = (id: number) => ({ name: 'AssetHostDetail', params: { id } })

function requestError(error: unknown, fallback: string) {
  const request = error as { response?: { data?: { message?: unknown } }; message?: unknown } | null
  const detail = request?.response?.data?.message
  if (typeof detail === 'string' && detail.trim()) return detail
  return typeof request?.message === 'string' && request.message.trim() ? request.message : fallback
}

const PREFLIGHT_STALE_MS = 7 * 24 * 3600 * 1000
function isPreflightStale(value?: string) {
  if (!value) return false
  const ts = Date.parse(value)
  return Number.isFinite(ts) && nowMs.value - ts > PREFLIGHT_STALE_MS
}

function hydratePreflight(gatewayId: number, hostId: number, kind: CheckKind, persisted?: SiteGatewayPreflightResult) {
  if (!persisted || (persisted.status !== 'passed' && persisted.status !== 'failed')) return
  const key = checkKey(gatewayId, hostId, kind)
  const existing = results.get(key)
  if (existing?.status === 'checking') return
  const incomingTs = Date.parse(persisted.checkedAt || '')
  const existingTs = Date.parse(existing?.checkedAt || '')
  if (existing && Number.isFinite(existingTs) && Number.isFinite(incomingTs) && existingTs > incomingTs) return
  results.set(key, {
    status: persisted.status,
    message: persisted.message,
    checkedAt: persisted.checkedAt
  })
}

async function refresh() {
  const sequence = ++gatewaySequence
  const previousId = selected.value?.id
  nowMs.value = Date.now()
  loading.value = true
  try {
    const list = await listSiteGateways({ skipErrorMessage: true })
    if (sequence !== gatewaySequence) return
    gateways.value = list
    for (const gw of list) {
      if (gw.selfHostId && gw.selfDesktopPreflight) {
        hydratePreflight(gw.id, gw.selfHostId, 'desktop', gw.selfDesktopPreflight)
      }
    }
    gatewayError.value = ''
    if (historyVisible.value && historyGateway.value && !historyLoading.value) {
      void loadUpgradeHistory(historyGateway.value.id)
    }
    if (props.active && previousId && previousId === selected.value?.id) await loadMembers(previousId)
  } catch (error) {
    if (sequence === gatewaySequence) gatewayError.value = requestError(error, '读取站点网关失败')
  } finally {
    if (sequence === gatewaySequence) loading.value = false
  }
}

async function loadMembers(id: number) {
  const sequence = ++memberSequence
  membersLoading.value = true
  try {
    const list = await listSiteGatewayHosts(id)
    if (sequence !== memberSequence || selected.value?.id !== id) return
    members.value = list
    for (const host of list) {
      hydratePreflight(id, host.id, 'maintenance', host.maintenancePreflight)
      hydratePreflight(id, host.id, 'desktop', host.desktopPreflight)
    }
    memberError.value = ''
  } catch (error) {
    if (sequence === memberSequence) memberError.value = requestError(error, '读取接入主机失败')
  } finally {
    if (sequence === memberSequence) membersLoading.value = false
  }
}

const preflightChecks = [
  { kind: 'maintenance', label: '维护预检', description: '检查 SSH 或 WinRM 维护连接，以及主机访问站点 HTTPS 地址的回连。' },
  { kind: 'desktop', label: '远程桌面预检', description: '检查桌面配置、凭据和网关到主机 RDP 端口的连通性。' }
] as const

type CheckKind = typeof preflightChecks[number]['kind']
interface CheckResult {
  status: 'checking' | 'passed' | 'failed'
  checkedAt?: string
  message?: string
}
const checkStates = {
  unchecked: { label: '待检查', tone: 'info' },
  checking: { label: '检查中', tone: 'primary' },
  passed: { label: '通过', tone: 'success' },
  failed: { label: '失败', tone: 'danger' }
} as const
const results = shallowReactive(new Map<string, CheckResult>())
const preflightVisible = ref(false)
const preflightHostId = ref<number>()
const selfDesktopHost = computed<SiteGatewayHost | undefined>(() => {
  const gateway = selected.value
  if (!gateway?.selfHostId || !gateway.selfHostIp || !gateway.selfHostRdpEnabled) return
  return {
    id: gateway.selfHostId,
    name: gateway.selfHostName || gateway.selfHostIp,
    ip: gateway.selfHostIp,
    osType: 'windows',
    desktopEnabled: true
  }
})
const preflightHost = computed(() => selfDesktopHost.value?.id === preflightHostId.value
  ? selfDesktopHost.value
  : members.value.find(host => host.id === preflightHostId.value))
const visiblePreflightChecks = computed(() => preflightHost.value?.id === selected.value?.selfHostId
  ? preflightChecks.filter(check => check.kind === 'desktop')
  : preflightChecks)

const checkAvailable = (host: SiteGatewayHost, kind: CheckKind) => kind === 'maintenance' || (host.osType === 'windows' && !!host.desktopEnabled)
const checkKey = (gatewayId: number, hostId: number, kind: CheckKind) => [gatewayId, hostId, kind].join('/')
const checkResult = (host: SiteGatewayHost, kind: CheckKind) => results.get(checkKey(selected.value?.id ?? 0, host.id, kind))
const checkState = (host: SiteGatewayHost, kind: CheckKind) => checkStates[checkResult(host, kind)?.status ?? 'unchecked']
function checkTooltip(host: SiteGatewayHost, kind: CheckKind, label: string) {
  const target = host.name || host.ip
  const res = checkResult(host, kind)
  if (!res?.checkedAt) return `查看或运行「${target}」${label}`
  const staleHint = isPreflightStale(res.checkedAt) ? '（已超 7 天，建议复检）' : ''
  const errHint = res.status === 'failed' && res.message ? `：${res.message}` : ''
  return `${label}${checkStates[res.status].label} · ${formatTime(res.checkedAt)}${staleHint}${errHint}`
}

const memberHasFailedCheck = (host: SiteGatewayHost) => preflightChecks.some(check => checkAvailable(host, check.kind) && checkResult(host, check.kind)?.status === 'failed')
const memberFilterPills = computed(() => {
  const list = members.value
  const reportedCount = list.filter(h => !!h.lastReportAt).length
  const pills: Array<{ key: MemberFilterKey; label: string; count: number }> = [
    { key: 'all', label: '全部', count: list.length },
    { key: 'reported', label: '已上报', count: reportedCount },
    { key: 'unreported', label: '未上报', count: list.length - reportedCount }
  ]
  const failedCount = list.filter(memberHasFailedCheck).length
  if (failedCount > 0 || memberFilter.value === 'failed') {
    pills.push({ key: 'failed', label: '预检异常', count: failedCount })
  }
  return pills
})
const filteredMembers = computed(() => {
  const search = memberKeyword.value.trim().toLowerCase()
  return members.value.filter(host => {
    if (memberFilter.value === 'reported' && !host.lastReportAt) return false
    if (memberFilter.value === 'unreported' && !!host.lastReportAt) return false
    if (memberFilter.value === 'failed' && !memberHasFailedCheck(host)) return false
    if (!search) return true
    return [host.name, host.ip, osLabel(host)].some(text => (text || '').toLowerCase().includes(search))
  })
})

function openPreflight(host: SiteGatewayHost) {
  preflightHostId.value = host.id
  preflightVisible.value = true
}

async function runPreflight(host: SiteGatewayHost, kind: CheckKind) {
  const gateway = selected.value
  if (!gateway || !checkAvailable(host, kind)) return
  const key = checkKey(gateway.id, host.id, kind)
  if (results.get(key)?.status === 'checking') return
  const running: CheckResult = { status: 'checking' }
  results.set(key, running)
  let result: CheckResult
  try {
    if (kind === 'desktop') {
      const response = await preflightSiteGatewayDesktop(host.id)
      result = { status: 'passed', message: '经 ' + response.siteGatewayName + ' 访问 RDP 端口成功，桌面配置和凭据检查通过。' }
    } else {
      await preflightSiteGatewayHost(host.id)
      result = { status: 'passed', message: '维护连接和站点 HTTPS 回连检查通过。' }
    }
  } catch (error) {
    result = { status: 'failed', message: requestError(error, '连接检查失败，请重试。') }
  }
  if (results.get(key) === running) results.set(key, { ...result, checkedAt: new Date().toISOString() })
}

const preflightRunning = computed(() => {
  const host = preflightHost.value
  return Boolean(host && visiblePreflightChecks.value.some(check => checkResult(host, check.kind)?.status === 'checking'))
})

const batchPreflightRunning = ref(false)
const batchPreflightDone = ref(0)
const batchPreflightTotal = ref(0)
let batchPreflightSequence = 0

async function runBatchMaintenancePreflight() {
  const gateway = selected.value
  const targets = filteredMembers.value.filter(host => checkAvailable(host, 'maintenance'))
  if (!gateway?.enabled || !gateway.online || batchPreflightRunning.value || !targets.length) return
  const sequence = ++batchPreflightSequence
  batchPreflightRunning.value = true
  batchPreflightDone.value = 0
  batchPreflightTotal.value = targets.length
  const gatewayId = gateway.id
  let cursor = 0
  const concurrency = Math.min(3, targets.length)
  try {
    await Promise.all(Array.from({ length: concurrency }, async () => {
      while (cursor < targets.length) {
        if (sequence !== batchPreflightSequence || !props.active || selected.value?.id !== gatewayId) return
        const host = targets[cursor++]
        await runPreflight(host, 'maintenance')
        if (sequence === batchPreflightSequence) batchPreflightDone.value++
      }
    }))
    if (sequence === batchPreflightSequence && props.active && selected.value?.id === gatewayId) {
      const failed = targets.filter(host => checkResult(host, 'maintenance')?.status === 'failed').length
      if (failed === 0) {
        ElMessage.success(`批量维护预检完成：${targets.length} 台全部通过`)
      } else {
        ElMessage.warning(`批量维护预检完成：${targets.length - failed} 台通过，${failed} 台失败`)
      }
    }
  } finally {
    if (sequence === batchPreflightSequence) batchPreflightRunning.value = false
  }
}

async function runAllPreflight() {
  const host = preflightHost.value
  if (!host || preflightRunning.value) return
  await Promise.all(visiblePreflightChecks.value.map(check => runPreflight(host, check.kind)))
}

const bindingVisible = ref(false)
const bindingKind = ref<'member' | 'self'>('member')
const hostOptions = ref<SiteGatewayHost[]>([])
const hostToBind = ref<number>()
const searching = ref(false)
let searchSequence = 0

function openBinding(kind: 'member' | 'self') {
  bindingKind.value = kind
  hostToBind.value = undefined
  hostOptions.value = []
  searching.value = false
  searchSequence++
  bindingVisible.value = true
}

async function searchHosts(keyword: string) {
  const sequence = ++searchSequence
  if (!keyword.trim()) {
    searching.value = false
    hostOptions.value = []
    return
  }
  searching.value = true
  try {
    const response = await getHostList({ keyword: keyword.trim(), page: 1, pageSize: 30 })
    if (sequence !== searchSequence) return
    hostOptions.value = (response.list || []).filter((host: SiteGatewayHost) => {
      if (bindingKind.value === 'self') return !host.agentSiteGatewayId && (!host.selfGateway || host.selfGateway.id === selected.value?.id)
      return !host.selfGateway && host.agentSiteGatewayId !== selected.value?.id
    })
  } catch {
    if (sequence === searchSequence) hostOptions.value = []
  } finally {
    if (sequence === searchSequence) searching.value = false
  }
}

async function submitBinding() {
  const gateway = selected.value
  const hostId = hostToBind.value
  if (!gateway?.enabled || !hostId || busy.value) return
  if (bindingKind.value === 'self') {
    await updateSelfHost(hostId)
  } else {
    await changeBinding(hostId, gateway.id)
  }
}

async function unbind(host: SiteGatewayHost) {
  if (busy.value) return
  try {
    await ElMessageBox.confirm(
      '「' + host.name + '」改为直连后，需要将 Agent 上报地址切换到 OpsCenter。',
      '切换为直连', { type: 'warning' }
    )
  } catch {
    return
  }
  await changeBinding(host.id, 0)
}

async function changeBinding(hostId: number, gatewayId: number) {
  if (busy.value) return
  busy.value = true
  try {
    await bindSiteGatewayHost(hostId, gatewayId)
    for (const key of results.keys()) {
      if (key.split('/')[1] === String(hostId)) results.delete(key)
    }
    bindingVisible.value = false
    ElMessage.success(gatewayId ? '绑定已保存，请核对主机后续上报' : '已切换为直连，请核对主机上报地址')
    await refresh()
    emit('changed')
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

async function updateSelfHost(hostId: number) {
  if (!selected.value || busy.value) return
  busy.value = true
  try {
    await setSiteGatewaySelfHost(selected.value.id, hostId)
    bindingVisible.value = false
    await refresh()
    emit('changed')
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

async function unlinkSelfHost() {
  const gateway = selected.value
  if (!gateway?.selfHostId || busy.value) return
  try {
    await ElMessageBox.confirm(
      '解除关联后，网关将停止为「' + (gateway.selfHostName || ('资产 #' + gateway.selfHostId)) + '」采集本机数据。',
      '解除网关本机关联', { type: 'warning', confirmButtonText: '解除关联', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  if (props.active && selected.value?.id === gateway.id && selected.value.selfHostId === gateway.selfHostId) {
    await updateSelfHost(0)
  }
}

const siteInspectionVisible = ref(false)
const siteScheduleVisible = ref(false)
const inspectionBatchVisible = ref(false)
const inspectionBatchId = ref(0)
const inspectionReportVisible = ref(false)
const inspectionReportId = ref(0)

const selectedInspectionHostCount = computed(() => {
  const gw = selected.value
  if (!gw) return 0
  return Math.max(0, Number(gw.hostCount || 0)) + (gw.selfHostId ? 1 : 0)
})

const selectedGatewayOption = computed<SiteGatewayOption | null>(() => {
  const gw = selected.value
  if (!gw) return null
  return {
    id: gw.id,
    name: gw.name,
    enabled: gw.enabled,
    online: gw.online,
    hostCount: gw.hostCount,
    selfHostId: gw.selfHostId,
    selfHostName: gw.selfHostName,
    selfHostIp: gw.selfHostIp
  }
})

function openSiteInspection() {
  if (!selected.value || selectedInspectionHostCount.value === 0) return
  siteInspectionVisible.value = true
}

function openSiteSchedule() {
  if (!selected.value) return
  siteScheduleVisible.value = true
}

function handleSiteInspectionCreated(batch: any) {
  const batchId = Number(batch?.batchId || batch?.id || 0)
  if (batchId > 0) {
    inspectionBatchId.value = batchId
    inspectionBatchVisible.value = true
  }
}

function handleSiteScheduleSaved() {
  siteScheduleVisible.value = false
}

function openInspectionReport(reportId: number) {
  if (!reportId) return
  inspectionReportId.value = reportId
  inspectionReportVisible.value = true
}

const createVisible = ref(false)
const installVisible = ref(false)
type InstallGateway = Pick<SiteGateway, 'id' | 'name' | 'enabled'>
const installGateway = ref<InstallGateway | null>(null)
const enrollment = ref<SiteGatewayEnrollment | null>(null)
const enrollmentRevealed = ref(false)
const form = reactive({
  name: '',
  url: '',
  groupMode: 'auto' as 'auto' | 'existing' | 'none',
  defaultGroupId: null as number | null,
  parentGroupId: null as number | null
})
const groupOptions = ref<AssetGroupNode[]>([])
const groupConfigVisible = ref(false)
const groupConfigForm = reactive({
  gatewayId: 0,
  name: '',
  groupMode: 'existing' as 'auto' | 'existing' | 'none',
  defaultGroupId: null as number | null,
  parentGroupId: null as number | null,
  syncHosts: true,
  onlyUngrouped: false
})

async function ensureGroupOptions() {
  try {
    const nav = await getGroupNavigation()
    groupOptions.value = Array.isArray(nav?.groups) ? nav.groups : []
  } catch {
    groupOptions.value = []
  }
}
const installersVisible = ref(false)
const installersLoading = ref(false)
const installersError = ref('')
const installers = ref<SiteGatewayInstaller[]>([])
type InstallerMode = 'download' | 'manual' | 'repair'
const installerMode = ref<InstallerMode>('download')
const installerInstructions = computed(() => installerMode.value === 'repair' ? {
  title: '修复 Windows 更新器',
  description: '解压安装包，在该目录使用管理员 64 位 PowerShell 执行。运行中的网关会继续转发。',
  command: String.raw`powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\install-windows.ps1 -RepairUpdater`
} : {
  title: 'Windows x64 手动升级',
  description: '核对 ZIP 的 SHA-256 后解压，在该目录使用管理员 64 位 PowerShell 执行。切换时网关会短暂重启，沿用原来的配置、证书和登记身份。',
  command: String.raw`powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\install-windows.ps1 -ManualUpgrade`
})
const installerLabels: Record<SiteGatewayInstaller['arch'], string> = {
  'windows-amd64': 'Windows x64',
  amd64: 'Linux amd64',
  arm64: 'Linux arm64'
}
const visibleInstallers = computed(() => installers.value.filter(pkg => installerMode.value === 'download' || pkg.arch === 'windows-amd64'))
const installerURL = (pkg: SiteGatewayInstaller) => '/api/v1/public/site-gateways/binary/' + pkg.arch +
  (pkg.version ? '?version=' + encodeURIComponent(pkg.version) : '')

const historyVisible = ref(false)
const historyGateway = ref<Pick<SiteGateway, 'id' | 'name'> | null>(null)
const historyRows = ref<SiteGatewayUpgrade[]>([])
const historyLoading = ref(false)
const historyError = ref('')
let historySequence = 0

async function openInstallers(mode: InstallerMode = 'download') {
  installerMode.value = mode
  installersVisible.value = true
  if (installersLoading.value) return
  installers.value = []
  installersError.value = ''
  installersLoading.value = true
  try {
    installers.value = await listSiteGatewayInstallers()
  } catch (error) {
    installersError.value = requestError(error, '读取网关安装包失败')
  } finally {
    installersLoading.value = false
  }
}

function openUpgradeHistory(gateway: SiteGateway) {
  historyGateway.value = { id: gateway.id, name: gateway.name }
  historyRows.value = []
  historyVisible.value = true
  void loadUpgradeHistory(gateway.id)
}

async function loadUpgradeHistory(id: number) {
  const sequence = ++historySequence
  historyLoading.value = true
  historyError.value = ''
  try {
    const rows = await listSiteGatewayUpgradeHistory(id)
    if (sequence === historySequence) historyRows.value = rows
  } catch (error) {
    if (sequence === historySequence) historyError.value = requestError(error, '读取升级任务失败')
  } finally {
    if (sequence === historySequence) historyLoading.value = false
  }
}

async function queueUpgrade(gateway: SiteGateway) {
  if (busy.value || gateway.upgradeMode !== 'online' || !gateway.upgradeReady || !gateway.upgradeVersion) return
  const version = gateway.upgradeVersion
  try {
    await ElMessageBox.confirm(
      '将「' + gateway.name + '」升级到 ' + version + '。该网关接入 ' + gateway.hostCount +
        ' 台主机，切换时上报短暂停顿，当前会话会断开。',
      '安全升级站点网关', { type: 'warning', confirmButtonText: '开始升级' }
    )
  } catch {
    return
  }
  busy.value = true
  try {
    await upgradeSiteGateway(gateway.id, version)
    ElMessage.success('已提交网关升级')
    await refresh()
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

function openCreate() {
  Object.assign(form, {
    name: '',
    url: '',
    groupMode: 'auto',
    defaultGroupId: null,
    parentGroupId: null
  })
  void ensureGroupOptions()
  createVisible.value = true
}

function openGroupConfig(gateway: SiteGateway) {
  void ensureGroupOptions().then(() => {
    const hasExisting = !!gateway.defaultGroupId
    Object.assign(groupConfigForm, {
      gatewayId: gateway.id,
      name: gateway.name,
      groupMode: hasExisting ? 'existing' : (groupOptions.value.length > 0 ? 'existing' : 'auto'),
      defaultGroupId: gateway.defaultGroupId || null,
      parentGroupId: null,
      syncHosts: true,
      onlyUngrouped: false
    })
    groupConfigVisible.value = true
  })
}

async function saveGroupConfig() {
  if (busy.value || !groupConfigForm.gatewayId || !groupConfigForm.name.trim()) return
  if (groupConfigForm.groupMode === 'existing' && !groupConfigForm.defaultGroupId) {
    ElMessage.warning('请选择要绑定的资产分组，或切换为自动创建同名分组')
    return
  }
  busy.value = true
  try {
    const res = await updateSiteGateway(groupConfigForm.gatewayId, {
      name: groupConfigForm.name.trim(),
      defaultGroupId: groupConfigForm.groupMode === 'existing' ? Number(groupConfigForm.defaultGroupId || 0) : 0,
      autoCreateGroup: groupConfigForm.groupMode === 'auto',
      parentGroupId: groupConfigForm.groupMode === 'auto' ? Number(groupConfigForm.parentGroupId || 0) : 0,
      syncHosts: groupConfigForm.groupMode !== 'none' && groupConfigForm.syncHosts,
      onlyUngrouped: groupConfigForm.onlyUngrouped
    })
    groupConfigVisible.value = false
    if (groupConfigForm.groupMode !== 'none' && groupConfigForm.syncHosts) {
      ElMessage.success(`已保存默认分组，同步对齐 ${res.movedCount}/${res.totalCount} 台站点主机`)
    } else {
      ElMessage.success('站点网关分组设置已更新')
    }
    await refresh()
    emit('changed')
  } catch {
  } finally {
    busy.value = false
  }
}

function openInstall(gateway: InstallGateway, issued: SiteGatewayEnrollment | null = null) {
  installGateway.value = gateway
  enrollment.value = issued
  enrollmentRevealed.value = false
  installVisible.value = true
}

function clearEnrollment() {
  enrollment.value = null
  enrollmentRevealed.value = false
}

async function create() {
  if (busy.value || !form.name.trim() || !form.url.trim()) return
  busy.value = true
  try {
    const issued = await createSiteGateway({
      name: form.name.trim(),
      url: form.url.trim(),
      defaultGroupId: form.groupMode === 'existing' ? Number(form.defaultGroupId || 0) : 0,
      autoCreateGroup: form.groupMode === 'auto',
      parentGroupId: form.groupMode === 'auto' ? Number(form.parentGroupId || 0) : 0
    })
    createVisible.value = false
    await refresh()
    emit('select', issued.gateway.id)
    if (props.active) openInstall(issued.gateway, issued)
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

async function rotate(gateway: InstallGateway) {
  if (busy.value || !gateway.enabled) return
  busy.value = true
  try {
    const issued = await rotateSiteGateway(gateway.id)
    if (installVisible.value && installGateway.value?.id === gateway.id) {
      enrollment.value = issued
      enrollmentRevealed.value = false
    }
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

function handleInspectionAction(action: 'schedule') {
  if (action === 'schedule') {
    openSiteSchedule()
  }
}

function handleGatewayAction(action: 'group' | 'install' | 'toggle' | 'delete') {
  if (!selected.value) return
  if (action === 'group') {
    openGroupConfig(selected.value)
    return
  }
  if (action === 'install') {
    openInstall(selected.value)
    return
  }
  if (action === 'toggle') {
    void setEnabled(selected.value)
    return
  }
  if (action === 'delete') {
    void removeGateway(selected.value)
  }
}

async function setEnabled(gateway: SiteGateway) {
  if (busy.value) return
  if (gateway.enabled) {
    try {
      await ElMessageBox.confirm(
        '停用「' + gateway.name + '」会暂停站点上报和任务领取，并断开经该网关的会话。当前接入 ' + gateway.hostCount + ' 台主机。',
        '停用站点网关', { type: 'warning' }
      )
    } catch {
      return
    }
  }
  busy.value = true
  try {
    await enableSiteGateway(gateway.id, !gateway.enabled)
    for (const key of results.keys()) {
      if (key.startsWith(gateway.id + '/')) results.delete(key)
    }
    await refresh()
    emit('changed')
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

async function removeGateway(gateway: SiteGateway) {
  if (busy.value || deleteBlockReason.value) return
  try {
    await ElMessageBox.confirm(
      '删除「' + gateway.name + '」（' + gateway.url + '）将移除该站点网关记录及其历史任务和升级记录，删除后无法恢复。',
      '删除站点网关',
      { type: 'warning', confirmButtonText: '确认删除', cancelButtonText: '取消', confirmButtonClass: 'el-button--danger' }
    )
  } catch {
    return
  }
  busy.value = true
  try {
    await deleteSiteGateway(gateway.id)
    for (const key of results.keys()) {
      if (key.startsWith(gateway.id + '/')) results.delete(key)
    }
    if (installGateway.value?.id === gateway.id) {
      installVisible.value = false
      clearEnrollment()
    }
    if (historyGateway.value?.id === gateway.id) {
      historyVisible.value = false
      historyGateway.value = null
      historyRows.value = []
    }
    ElMessage.success('站点网关已删除')
    await refresh()
    if (props.gatewayId === gateway.id && selected.value) emit('select', selected.value.id)
    emit('changed')
  } catch {
    // The shared client displays mutation errors.
  } finally {
    busy.value = false
  }
}

async function copyValue(value: string, label: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(value)
    } else {
      const focused = document.activeElement as HTMLElement | null
      const input = document.createElement('textarea')
      input.value = value
      input.style.position = 'fixed'
      input.style.opacity = '0'
      document.body.appendChild(input)
      try {
        input.select()
        if (!document.execCommand('copy')) throw new Error('Copy unavailable')
      } finally {
        input.remove()
        focused?.focus()
      }
    }
    ElMessage.success(label + '已复制')
  } catch {
    ElMessage.error('复制' + label + '失败')
  }
}

watch(() => selected.value?.id, id => {
  members.value = []
  memberKeyword.value = ''
  memberFilter.value = 'all'
  memberError.value = ''
  memberSequence++
  batchPreflightSequence++
  batchPreflightRunning.value = false
  membersLoading.value = false
  preflightVisible.value = false
  bindingVisible.value = false
  if (id && props.active) void loadMembers(id)
})

watch(() => props.active, (active, _, onCleanup) => {
  if (!active) {
    batchPreflightSequence++
    batchPreflightRunning.value = false
    preflightVisible.value = false
    bindingVisible.value = false
    createVisible.value = false
    installVisible.value = false
    installersVisible.value = false
    historyVisible.value = false
    siteInspectionVisible.value = false
    siteScheduleVisible.value = false
    inspectionBatchVisible.value = false
    inspectionReportVisible.value = false
    clearEnrollment()
    return
  }
  void refresh()
  const timer = window.setInterval(() => {
    nowMs.value = Date.now()
    if (!document.hidden && !busy.value && !loading.value && !membersLoading.value) void refresh()
  }, 15_000)
  onCleanup(() => window.clearInterval(timer))
}, { immediate: true })
</script>

<style scoped>
.site-gateway-workspace {
  --gw-ink: #18181b;
  --gw-gold: #d4af37;
  --gw-gold-soft: #fdf9ec;
  --gw-gold-border: #ead592;
  --gw-surface-subtle: #f7f8fa;
  --gw-border-subtle: #e9ecf2;
  display: grid;
  grid-template-columns: minmax(256px, 284px) minmax(0, 1fr);
  align-items: start;
  gap: 12px;
}

.gateway-toolbar {
  grid-column: 1 / -1;
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 8px 14px;
}

.gateway-toolbar-counts {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.gateway-stat-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px;
  border-radius: 999px;
  background: var(--gw-surface-subtle);
  color: var(--el-text-color-regular);
  font-size: 13px;
  line-height: 1.4;
}

.gateway-stat-pill.is-highlight {
  background: var(--gw-gold-soft);
  box-shadow: inset 0 0 0 1px var(--gw-gold-border);
  color: #7c580a;
}

.gateway-stat-pill strong {
  color: var(--el-text-color-primary);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.gateway-stat-total {
  margin-left: -4px;
  color: var(--el-text-color-secondary);
  font-style: normal;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.gateway-dot {
  display: inline-block;
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #94a3b8;
}

.gateway-dot.is-success { background: #22c55e; }
.gateway-dot.is-warning { background: #f59e0b; }
.gateway-dot.is-danger { background: #ef4444; }
.gateway-dot.is-muted { background: #cbd5e1; }

.gateway-list-heading,
.gateway-overview-heading,
.gateway-subcard-head,
.gateway-check-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.gateway-list-heading {
  padding: 12px 14px;
  border-bottom: 1px solid var(--gw-border-subtle);
}

.gateway-members-heading {
  padding: 12px 16px;
  border-bottom: 1px solid var(--gw-border-subtle);
}

.gateway-members-bar,
.gateway-preflight-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px 14px;
}

.gateway-members-title-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
  min-width: 0;
}

.gateway-members-tools {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  flex: none;
  gap: 8px;
}

.gateway-member-pills {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  padding: 2px;
  border-radius: 7px;
  background: var(--gw-surface-subtle);
}

.gateway-filter-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 9px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--el-text-color-regular);
  font: inherit;
  font-size: 12px;
  line-height: 1.4;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.gateway-filter-pill:hover {
  color: var(--el-text-color-primary);
}

.gateway-filter-pill span {
  font-variant-numeric: tabular-nums;
  opacity: 0.78;
}

.gateway-filter-pill.is-active {
  background: var(--gw-ink);
  color: #fff;
}

.gateway-filter-pill.is-active span {
  color: var(--gw-gold);
  opacity: 1;
}

.gateway-member-search {
  width: 190px;
  max-width: 100%;
  flex: 0 1 190px;
}

.gateway-list-heading h3,
.gateway-members-heading h3,
.gateway-subcard-head h4,
.gateway-check h4,
.gateway-enrollment h4 {
  margin: 0;
  color: var(--el-text-color-primary);
  font-size: 14px;
  font-weight: 600;
}

.gateway-list-heading h3 span,
.gateway-members-heading h3 span {
  margin-left: 5px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.gateway-list-filters {
  display: grid;
  gap: 8px;
  padding: 10px 10px 2px;
}

.gateway-list-error,
.gateway-members-heading .el-alert {
  margin-top: 10px;
}

.gateway-list-error {
  width: auto;
  margin-inline: 10px;
}

.gateway-list-items {
  display: grid;
  gap: 6px;
  padding: 8px 10px 10px;
}

.gateway-list-item {
  position: relative;
  display: grid;
  gap: 5px;
  width: 100%;
  min-width: 0;
  padding: 10px 10px 10px 12px;
  border: 1px solid var(--gw-border-subtle);
  border-left: 3px solid transparent;
  border-radius: 8px;
  background: #fff;
  color: var(--el-text-color-primary);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.gateway-list-item:hover {
  border-color: #d7dce6;
  background: var(--gw-surface-subtle);
}

.gateway-list-item[aria-pressed='true'] {
  border-color: var(--gw-gold-border);
  border-left-color: var(--gw-gold);
  background: var(--gw-gold-soft);
}

.gateway-list-item.is-disabled-gateway:not([aria-pressed='true']) {
  background: #fafbfc;
}

.gateway-list-item:focus-visible,
.gateway-host-link:focus-visible,
.gateway-check-pill-btn:focus-visible,
.gateway-filter-pill:focus-visible {
  outline: 2px solid var(--el-color-primary);
  outline-offset: 2px;
}

.gateway-list-item-title {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.gateway-list-item-title strong {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 14px;
  font-weight: 600;
}

.gateway-list-item-url {
  display: block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.gateway-list-item-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
  padding-top: 2px;
}

.gateway-version-chip {
  flex: none;
  padding: 1px 6px;
  border-radius: 4px;
  background: rgba(24, 24, 27, 0.06);
  color: var(--el-text-color-regular);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.gateway-version-chip.is-upgradeable {
  background: #fef3c7;
  color: #92400e;
  font-weight: 600;
}

.gateway-title-line,
.gateway-self-row,
.gateway-preflight-target {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
}

.gateway-member-count,
.gateway-list-empty,
.gateway-muted {
  color: var(--el-text-color-regular);
  font-size: 12.5px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.gateway-list-empty { margin: 12px 14px 16px; }
.gateway-muted { margin: 0; }

.el-tag--success { --el-tag-text-color: #166534; }
.el-tag--warning { --el-tag-text-color: #92400e; }
.el-tag--danger { --el-tag-text-color: #b91c1c; }
.el-tag--info { --el-tag-text-color: var(--el-text-color-regular); }

.gateway-detail {
  display: grid;
  gap: 12px;
  min-width: 0;
}

.gateway-overview {
  display: grid;
  gap: 14px;
  padding: 16px;
}

.gateway-title {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  flex: 1 1 280px;
}

.gateway-title-body {
  min-width: 0;
  flex: 1;
}

.gateway-title h3 {
  margin: 0;
  color: var(--el-text-color-primary);
  font-size: 18px;
  font-weight: 600;
  line-height: 1.3;
  overflow-wrap: anywhere;
}

.gateway-cap-tag {
  --el-tag-border-color: #cbd5e1;
  --el-tag-text-color: #334155;
}

.gateway-meta-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin-top: 5px;
}

.gateway-url-inline {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.gateway-identifier {
  color: var(--el-text-color-regular);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}

.gateway-meta-sep {
  width: 3px;
  height: 3px;
  border-radius: 50%;
  background: #cbd5e1;
}

.gateway-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border: 1px solid var(--gw-gold);
  border-radius: 10px;
  background: var(--gw-ink);
  color: var(--gw-gold);
  font-size: 20px;
}

.gateway-icon.is-offline {
  border-color: #d4d8e1;
  background: #f1f5f9;
  color: #64748b;
}

.gateway-actions,
.gateway-row-actions { flex-wrap: wrap; }

.gateway-split-action {
  display: inline-flex;
  align-items: stretch;
}

.gateway-split-action > .el-button {
  border-top-right-radius: 0;
  border-bottom-right-radius: 0;
}

.gateway-split-caret {
  margin-left: -1px;
  padding-inline: 8px;
  border-top-left-radius: 0;
  border-bottom-left-radius: 0;
}

.gateway-cards-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.gateway-subcard {
  display: grid;
  align-content: start;
  gap: 10px;
  min-width: 0;
  padding: 12px 14px;
  border: 1px solid var(--gw-border-subtle);
  border-radius: 8px;
  background: var(--gw-surface-subtle);
}

.gateway-upgrade-card.is-upgrade-ready {
  border-color: var(--gw-gold-border);
  background: var(--gw-gold-soft);
}

.gateway-subcard-actions {
  gap: 4px 8px;
}

.gateway-subcard-body {
  display: grid;
  gap: 6px;
  min-width: 0;
}

.gateway-subcard-body.is-empty {
  padding-top: 2px;
}

.gateway-version-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 18px;
}

.gateway-kv {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}

.gateway-kv-label {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.gateway-kv-val {
  color: var(--el-text-color-primary);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.gateway-muted-action,
.gateway-muted-action.is-disabled {
  border-color: var(--el-border-color);
  background: #fff;
  color: var(--el-text-color-placeholder);
}

.gateway-upgrade-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  overflow-wrap: anywhere;
}

.gateway-upgrade-note {
  font-size: 12px;
}

.gateway-host-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.gateway-os-pill {
  padding: 0 6px;
  border-radius: 4px;
  font-size: 11px;
  line-height: 18px;
  font-weight: 500;
}

.gateway-os-pill.is-linux {
  background: #eef2ff;
  color: #3730a3;
}

.gateway-os-pill.is-win {
  background: #e0f2fe;
  color: #075985;
}

.gateway-host-ip {
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.gateway-report-cell {
  display: grid;
  gap: 2px;
}

.gateway-report-fresh {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--el-text-color-primary);
  font-size: 13px;
  font-weight: 500;
}

.gateway-report-exact {
  padding-left: 13px;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.gateway-check-cell {
  display: inline-flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
}

.gateway-check-pill-btn {
  display: inline-flex;
  align-items: center;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  cursor: pointer;
}

.gateway-check-pill-btn:hover {
  opacity: 0.82;
}

.gateway-check-time {
  font-size: 11px;
  line-height: 1.3;
  color: var(--el-text-color-secondary);
}

.gateway-check-time.is-stale {
  color: #b45309;
}

.gateway-members-empty {
  display: grid;
  justify-items: center;
  gap: 8px;
  padding: 36px 16px;
  text-align: center;
}

.gateway-members-empty-title {
  margin: 0;
  color: var(--el-text-color-primary);
  font-size: 14px;
  font-weight: 600;
}

.gateway-installer-list { padding: 0; margin: 0; list-style: none; }
.gateway-installer-list:not(:empty) {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  overflow: hidden;
}
.gateway-installer { display: grid; gap: 8px; padding: 12px 14px; }
.gateway-installer + .gateway-installer { border-top: 1px solid var(--el-border-color-lighter); }
.gateway-installer-heading,
.gateway-history-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
}
.gateway-installer-heading span { margin-left: 9px; }
.gateway-checksum {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px 8px;
}
.gateway-checksum code,
.gateway-install-instructions code { overflow-wrap: anywhere; font-size: 12px; }
.gateway-install-instructions { margin-top: 12px; }
.gateway-install-instructions p { margin: 0 0 8px; }
.gateway-history { display: grid; gap: 12px; }

.gateway-self-row a,
.gateway-host-link {
  color: var(--el-color-primary);
  font-weight: 600;
  text-decoration: none;
}
.gateway-self-row a:hover,
.gateway-host-link:hover { text-decoration: underline; }

.gateway-preflight-target {
  margin: -4px 0 14px;
  color: var(--el-text-color-primary);
  font-size: 14px;
}

.gateway-check,
.gateway-enrollment {
  display: grid;
  gap: 8px;
  padding: 12px 14px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 8px;
}

.gateway-check + .gateway-check,
.gateway-enrollment { margin-top: 12px; }

.gateway-check-result {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
  min-width: 0;
}

.gateway-check-message {
  flex-basis: 100%;
  margin: 0;
  color: var(--el-text-color-primary);
  line-height: 1.5;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.gateway-full-width { width: 100%; }
.gateway-form-note { margin: 0 0 12px; }
.gateway-enrollment > p { margin: 0; }

@media (max-width: 1100px) {
  .site-gateway-workspace { grid-template-columns: minmax(0, 1fr); }
  .gateway-list-items { grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr)); }
}

@media (max-width: 900px) {
  .gateway-cards-grid { grid-template-columns: minmax(0, 1fr); }
}

@media (max-width: 600px) {
  .gateway-overview { padding: 12px; }
  .gateway-actions { justify-content: flex-start; }
  .gateway-members-heading { padding: 12px; }
  .gateway-members-tools {
    flex-wrap: wrap;
    width: 100%;
  }
  .gateway-member-search {
    width: 100%;
    flex: 1 1 160px;
  }
}
</style>
