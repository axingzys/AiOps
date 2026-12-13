<template>
  <div class="hosts-page-container">
    <!-- 页面标题和操作按钮 -->
    <AssetPageHeader title="主机管理" description="管理所有服务器和主机资源，支持多种方式导入">
      <template #icon><el-icon><Monitor /></el-icon></template>
      <template #actions>
        <el-button @click="handleOpenAgentGovernance" class="terminal-button">
          <el-icon style="margin-right: 6px;"><Tools /></el-icon>
          Agent治理
        </el-button>
        <el-button @click="handleOpenConnectionWorkspace" class="terminal-button">
          <el-icon style="margin-right: 6px;"><Connection /></el-icon>
          连接工作台
        </el-button>
        <el-button @click="handleOpenTerminal" class="terminal-button">
          <el-icon style="margin-right: 6px;"><Monitor /></el-icon>
          SSH终端
        </el-button>
        <el-dropdown
          v-if="userHasEditPermission"
          @command="handleImportCommand"
          class="import-dropdown"
        >
          <el-button class="asset-primary-action">
            <el-icon style="margin-right: 6px;"><Plus /></el-icon>
            新增主机
            <el-icon style="margin-left: 6px;"><ArrowDown /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="direct">
                <el-icon><DocumentAdd /></el-icon>
                直接导入
              </el-dropdown-item>
              <el-dropdown-item command="hypervisor">
                <el-icon><DataBoard /></el-icon>
                登记宿主机 (ESXi/PVE)
              </el-dropdown-item>
              <el-dropdown-item command="excel">
                <el-icon><Upload /></el-icon>
                Excel导入
              </el-dropdown-item>
              <el-dropdown-item command="cloud">
                <el-icon><Cloudy /></el-icon>
                云主机导入
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>
    </AssetPageHeader>

    <!-- 主内容区域：左侧分组树 + 右侧主机列表 -->
    <div class="main-content">
      <!-- 左侧分组树 - 终端视图时隐藏 -->
      <div
        v-show="activeView === 'hosts'"
        class="left-panel"
        :class="{ 'is-collapsed': groupPanelCollapsed, 'is-resizing': isResizingLeftPanel }"
        :style="leftPanelStyle"
      >
        <button
          v-if="groupPanelCollapsed"
          type="button"
          class="group-panel-expand"
          aria-label="展开资产分组"
          :aria-expanded="false"
          @click="toggleGroupPanel"
        >
          <el-icon><ArrowRight /></el-icon>
          <span>资产<br />分组</span>
        </button>
        <template v-else>
        <div class="panel-header">
          <div class="panel-title">
            <el-icon class="panel-icon"><Collection /></el-icon>
            <span>资产导航</span>
          </div>
          <div class="panel-actions">
            <el-tooltip
              v-if="perspectiveTab === 'groups' && navigation.canManageGroups"
              :content="selectedGroup ? `在「${selectedGroup.name}」下新建分组` : '新建资产分组'"
              placement="top"
            >
              <el-button circle size="small" aria-label="新建资产分组" @click="groupManageDialogs?.openCreate(selectedGroup || null)">
                <el-icon><Plus /></el-icon>
              </el-button>
            </el-tooltip>
            <el-tooltip
              v-else-if="perspectiveTab === 'topology' && userHasEditPermission"
              content="登记虚拟化宿主机 (ESXi/PVE)"
              placement="top"
            >
              <el-button circle size="small" aria-label="登记虚拟化宿主机" @click="handleCreateHypervisorHost">
                <el-icon><Plus /></el-icon>
              </el-button>
            </el-tooltip>
            <el-tooltip v-if="perspectiveTab === 'groups'" :content="isExpandAll ? '折叠全部' : '展开全部'" placement="top">
              <el-button circle size="small" @click="toggleExpandAll">
                <el-icon><Sort /></el-icon>
              </el-button>
            </el-tooltip>
            <el-tooltip content="收起分组面板" placement="top">
              <el-button circle size="small" aria-label="收起资产分组" @click="toggleGroupPanel">
                <el-icon><ArrowLeft /></el-icon>
              </el-button>
            </el-tooltip>
          </div>
        </div>
        <div class="panel-body">
          <AssetPerspectiveNavigation
            ref="assetGroupNavigation"
            v-model:active-tab="perspectiveTab"
            :active-lens-key="activeLensKey"
            :navigation="navigation"
            :group-selection="selection"
            :group-loading="groupLoading"
            :editable="navigation.canManageGroups"
            :can-create-host="userHasEditPermission"
            :perspectives="hostPerspectives"
            :perspectives-loading="perspectivesLoading"
            @select-group="handlePerspectiveGroupSelect"
            @select-topology="handleSelectTopologyLens"
            @select-site="handleSelectSiteLens"
            @select-tag="handleSelectTagLens"
            @create-root="groupManageDialogs?.openCreate(null)"
            @create-child="groupManageDialogs?.openCreate($event)"
            @edit-group="groupManageDialogs?.openEdit($event)"
            @delete-group="groupManageDialogs?.openDelete($event)"
            @assign-hosts="groupManageDialogs?.openAssignHosts($event)"
            @convert-hypervisor="groupManageDialogs?.openConvertHypervisor($event)"
            @reorder-group="handleGroupReorder"
            @create-hypervisor="handleCreateHypervisorHost"
            @open-site-gateways="handleOpenAgentGovernance"
          />
        </div>
        <div
          class="left-panel-resizer"
          role="separator"
          aria-orientation="vertical"
          aria-label="拖拽调整资产导航宽度"
          title="拖拽调整宽度，双击恢复默认宽度"
          @mousedown.prevent="startLeftPanelResize"
          @dblclick="resetLeftPanelWidth"
        />
        </template>
      </div>

      <!-- 右侧主机列表/终端 -->
      <div
        ref="rightPanelRef"
        class="right-panel"
        :class="{
          'is-compact': isCompactTable,
          'is-toolbar-stacked': isToolbarStacked
        }"
      >
        <!-- 主机列表视图 -->
        <div v-show="activeView === 'hosts'" class="view-container">
          <!-- 搜索和筛选栏 -->
          <div class="filter-bar">
          <div class="filter-inputs">
            <el-input
              v-model="searchForm.keyword"
              placeholder="搜索主机名/IP/标签..."
              clearable
              class="filter-input"
              @input="handleSearch"
            >
              <template #prefix>
                <el-icon class="search-icon"><Search /></el-icon>
              </template>
            </el-input>

            <el-select
              v-model="searchForm.status"
              placeholder="主机状态"
              clearable
              class="filter-input"
              @change="handleSearch"
            >
              <el-option label="在线" :value="1" />
              <el-option label="离线" :value="0" />
              <el-option label="未知" :value="-1" />
            </el-select>

            <el-select
              v-model="searchForm.sourceType"
              placeholder="资源来源"
              clearable
              class="filter-input filter-select"
              @change="handleSearch"
            >
              <el-option label="自建" value="self" />
              <el-option label="云平台" value="cloud" />
            </el-select>

            <el-select
              v-if="siteGatewayOptions.length > 0"
              v-model="searchForm.siteGatewayId"
              placeholder="站点网关"
              clearable
              filterable
              class="filter-input filter-select"
              @change="handleSearch"
            >
              <el-option
                v-for="gw in siteGatewayOptions"
                :key="gw.id"
                :label="gw.name"
                :value="gw.id"
              >
                <div class="site-gateway-filter-option">
                  <span>{{ gw.name }}</span>
                  <span class="site-gateway-filter-count">{{ gw.hostCount + (gw.selfHostId ? 1 : 0) }} 台</span>
                </div>
              </el-option>
            </el-select>
          </div>

          <div class="filter-actions">
            <el-button
              v-if="selectedHosts.length > 0"
              type="warning"
              plain
              :loading="machineIdentityDetecting"
              @click="handleBatchDetectMachineIdentity"
            >
              <el-icon style="margin-right: 4px;"><DataBoard /></el-icon>
              自动识别 ({{ selectedHosts.length }})
            </el-button>
            <el-button
              v-if="selectedHosts.length > 0"
              type="primary"
              plain
              @click="openBatchInspectionDialog"
            >
              <el-icon style="margin-right: 4px;"><DocumentChecked /></el-icon>
              批量巡检 ({{ selectedHosts.length }})
            </el-button>
            <el-button
              v-if="selectedHosts.length > 0 && userHasEditPermission"
              plain
              @click="groupManageDialogs?.openBatchMove(selectedHosts)"
            >
              <el-icon style="margin-right: 4px;"><Folder /></el-icon>
              移动分组 ({{ selectedHosts.length }})
            </el-button>
            <el-button
              v-if="selectedHosts.length > 0 && userHasEditPermission"
              plain
              @click="groupManageDialogs?.openBatchParent(selectedHosts, searchForm.parentHostId)"
            >
              <el-icon style="margin-right: 4px;"><DataBoard /></el-icon>
              绑定母机
            </el-button>
            <el-button
              v-if="selectedHosts.length > 0 && userHasEditPermission"
              plain
              @click="groupManageDialogs?.openBatchTags(selectedHosts)"
            >
              <el-icon style="margin-right: 4px;"><Collection /></el-icon>
              批量标签
            </el-button>
            <el-button
              v-if="selectedHosts.length > 0"
              type="danger"
              plain
              @click="handleBatchDelete"
            >
              <el-icon style="margin-right: 4px;"><Delete /></el-icon>
              批量删除 ({{ selectedHosts.length }})
            </el-button>
            <el-button class="reset-btn" @click="handleReset">
              <el-icon style="margin-right: 4px;"><RefreshLeft /></el-icon>
              重置
            </el-button>
            <el-tooltip content="读取平台已保存的最新快照，不会连接主机采集" placement="top">
              <el-button @click="refreshHostsAndGroups">
                <el-icon style="margin-right: 4px;"><Refresh /></el-icon>
                刷新列表
              </el-button>
            </el-tooltip>
          </div>
        </div>

        <div class="machine-type-filter" role="tablist" aria-label="按资源形态或操作系统筛选">
          <button
            v-for="option in hostFilterOptions"
            :key="option.value || 'all'"
            type="button"
            role="tab"
            class="machine-type-filter-item"
            :class="{ active: activeHostFilter === option.value }"
            :aria-selected="activeHostFilter === option.value"
            @click="handleHostFilter(option.value)"
          >
            <el-icon v-if="option.value === 'physical'"><DataBoard /></el-icon>
            <el-icon v-else-if="option.value === 'virtual'"><CopyDocument /></el-icon>
            <el-icon v-else-if="option.value === 'linux' || option.value === 'windows'"><Monitor /></el-icon>
            <el-icon v-else-if="option.value === 'unknown'"><QuestionFilled /></el-icon>
            <el-icon v-else><Menu /></el-icon>
            <span>{{ option.label }}</span>
            <span class="machine-type-filter-count">{{ option.count }}</span>
          </button>
        </div>

        <AssetGroupScopeBar
          v-if="perspectiveTab === 'groups' && selection !== 'all'"
          v-model:only-group="onlyGroup"
          :label="scopeLabel"
          :total="hostPagination.total"
          :can-select-direct="!!selectedGroup?.children?.length"
          :can-manage-group="navigation.canManageGroups && !!selectedGroup"
          :can-assign-hosts="userHasEditPermission && !!selectedGroup"
          @assign-hosts="selectedGroup && groupManageDialogs?.openAssignHosts(selectedGroup)"
          @create-child="selectedGroup && groupManageDialogs?.openCreate(selectedGroup)"
          @edit-group="selectedGroup && groupManageDialogs?.openEdit(selectedGroup)"
        />

        <div v-else-if="perspectiveBanner" class="perspective-scope-banner" role="status">
          <div class="perspective-banner-main">
            <span class="perspective-banner-badge">{{ perspectiveBanner.badge }}</span>
            <strong class="perspective-banner-title">{{ perspectiveBanner.title }}</strong>
            <span v-if="perspectiveBanner.meta" class="perspective-banner-meta">{{ perspectiveBanner.meta }}</span>
            <span class="perspective-banner-count">{{ hostPagination.total }} 台主机</span>
          </div>
          <div class="perspective-banner-actions">
            <el-button
              v-if="activeHypervisorInfo"
              link
              type="primary"
              size="small"
              @click="openHypervisorDetailById(activeHypervisorInfo.id)"
            >
              查看宿主机详情
            </el-button>
            <el-button
              v-if="perspectiveTab === 'sites' && searchForm.siteGatewayId"
              link
              type="primary"
              size="small"
              @click="handleOpenAgentGovernance"
            >
              进入网关控制台
            </el-button>
            <el-button link size="small" @click="clearPerspectiveFilters">
              清除视角筛选
            </el-button>
          </div>
        </div>

        <!-- 主机列表 -->
        <div class="table-wrapper">
          <el-table
            :data="hostList"
            v-loading="hostLoading"
            class="modern-table"
            :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
            @selection-change="handleHostSelectionChange"
          >
            <el-table-column type="selection" width="48" :fixed="isNarrowTable ? false : 'left'" />
            <el-table-column
              label="主机"
              prop="name"
              :min-width="isNarrowTable ? 240 : 270"
              :fixed="isNarrowTable ? false : 'left'"
            >
              <template #default="{ row }">
                <div class="hostname-cell" @click="handleShowHostDetail(row)">
                  <div class="host-avatar" :class="`host-machine-${getHostMachineType(row)}`">
                    <el-icon v-if="getHostMachineType(row) === 'physical'"><DataBoard /></el-icon>
                    <el-icon v-else-if="getHostMachineType(row) === 'virtual'"><CopyDocument /></el-icon>
                    <el-icon v-else><QuestionFilled /></el-icon>
                  </div>
                  <div class="host-info">
                    <div class="hostname hostname-clickable">{{ row.name }}</div>
                    <HostNetworkAddresses :host="row" />
                    <div v-if="isCompactTable" class="compact-host-facts">
                      <span class="compact-host-status">
                        <span class="status-dot" :class="`status-dot-${row.status}`"></span>
                        <span class="status-text" :class="`status-text-${row.status}`">{{ row.statusText }}</span>
                      </span>
                      <span class="compact-fact-divider">·</span>
                      <span :title="getMachineIdentityTooltip(row)">{{ getHostMachineTypeText(row) }}</span>
                      <span class="compact-fact-divider">·</span>
                      <span>{{ getHostSourceText(row) }}</span>
                      <template v-if="row.hostRole === 'hypervisor'">
                        <span class="compact-fact-divider">·</span>
                        <button type="button" class="topology-inline-chip is-hv" @click.stop="focusHypervisorChildren(row)">
                          {{ row.hypervisorTypeText || '宿主机' }} · {{ row.childGuestCount || 0 }} VM
                        </button>
                      </template>
                      <template v-else-if="row.parentHostId">
                        <span class="compact-fact-divider">·</span>
                        <button
                          type="button"
                          class="topology-inline-chip is-vm"
                          :title="formatParentHostTooltip(row)"
                          @click.stop="focusHypervisorById(row.parentHostId)"
                        >
                          母机 {{ row.parentHostIp || row.parentHostName }}
                        </button>
                      </template>
                      <el-icon v-if="row.machineTypeConflict" class="compact-conflict-icon" title="机器形态识别存在冲突"><InfoFilled /></el-icon>
                    </div>

                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="状态" width="70" align="center">
              <template #default="{ row }">
                <div class="status-cell">
                  <span class="status-dot" :class="`status-dot-${row.status}`"></span>
                  <span class="status-text" :class="`status-text-${row.status}`">{{ row.statusText }}</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="资源属性" width="145" align="center">
              <template #default="{ row }">
                <el-tooltip :content="getMachineIdentityTooltip(row)" placement="top">
                  <div class="resource-identity-cell">
                    <el-tag
                      size="small"
                      effect="plain"
                      class="machine-type-tag"
                      :class="`machine-type-${getHostMachineType(row)}`"
                    >
                      <el-icon v-if="getHostMachineType(row) === 'physical'"><DataBoard /></el-icon>
                      <el-icon v-else-if="getHostMachineType(row) === 'virtual'"><CopyDocument /></el-icon>
                      <el-icon v-else><QuestionFilled /></el-icon>
                      {{ getHostMachineTypeText(row) }}
                    </el-tag>
                    <span class="resource-source">
                      <el-icon v-if="row.type === 'cloud'"><Cloudy /></el-icon>
                      <el-icon v-else><Monitor /></el-icon>
                      {{ getHostSourceText(row) }}
                    </span>
                    <span class="identity-state" :class="{ conflict: row.machineTypeConflict }">
                      <el-icon v-if="row.machineTypeLocked"><Lock /></el-icon>
                      <span v-if="row.machineTypeConflict">有冲突</span>
                      <span v-else-if="row.machineTypeConfidence">可信度 {{ row.machineTypeConfidence }}%</span>
                      <span v-else>暂无证据</span>
                    </span>
                    <button
                      v-if="row.hostRole === 'hypervisor'"
                      type="button"
                      class="topology-inline-chip is-hv"
                      title="点击查看该宿主机承载的全部虚拟机"
                      @click.stop="focusHypervisorChildren(row)"
                    >
                      {{ row.hypervisorTypeText || '宿主机' }} · {{ row.childGuestCount || 0 }} VM
                    </button>
                    <button
                      v-else-if="row.parentHostId"
                      type="button"
                      class="topology-inline-chip is-vm"
                      :title="formatParentHostTooltip(row)"
                      @click.stop="focusHypervisorById(row.parentHostId)"
                    >
                      母机 {{ row.parentHostIp || row.parentHostName }}
                    </button>
                  </div>
                </el-tooltip>
              </template>
            </el-table-column>

            <el-table-column label="连接能力" :min-width="isCompactTable ? 142 : 158">
              <template #default="{ row }">
                <div class="capability-cell">
                  <el-tag size="small" :type="row.hostRole === 'hypervisor' ? 'primary' : getOSTypeTagType(row.osType)">
                    {{ row.hostRole === 'hypervisor' ? (row.hypervisorTypeText || '宿主机') : getOSTypeText(row.osType) }}
                  </el-tag>
                  <el-tag v-if="isSSHCapableHost(row)" size="small" type="info">
                    SSH终端
                  </el-tag>
                  <el-tag
                    v-if="row.osType === 'windows' && row.desktopEnabled"
                    size="small"
                    type="success"
                  >
                    RDP桌面
                  </el-tag>
                  <el-tag
                    v-if="row.osType === 'windows' || row.selfGateway"
                    size="small"
                    :type="getManagementModeTagType(row.managementMode)"
                  >
                    {{ row.managementModeText || getManagementModeText(row.managementMode) }}
                  </el-tag>
                  <el-tag
                    size="small"
                    :type="getCollectStatusTagType(row.collectStatus)"
                    :title="getAgentCollectStatusTitle(row)"
                  >
                    {{ row.selfGateway ? row.collectStatusText : getCollectStatusDisplayText(row.collectStatus) }}
                  </el-tag>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="isCompactTable" label="资源使用" min-width="300">
              <template #default="{ row }">
                <div class="resource-summary-cell">
                  <div class="resource-summary-item">
                    <span class="resource-summary-name">CPU</span>
                    <span class="resource-summary-value">{{ row.cpuCores ? `${row.cpuCores}核` : '-' }}</span>
                    <el-progress
                      v-if="row.cpuCores"
                      :percentage="normalizeUsage(row.cpuUsage)"
                      :color="getUsageColor(normalizeUsage(row.cpuUsage))"
                      :stroke-width="5"
                      :show-text="false"
                    />
                    <span v-else class="resource-summary-placeholder"></span>
                    <span class="resource-summary-percent">{{ row.cpuCores ? formatUsagePercent(row.cpuUsage) : '-' }}</span>
                  </div>
                  <div class="resource-summary-item">
                    <span class="resource-summary-name">内存</span>
                    <span class="resource-summary-value resource-summary-capacity">
                      {{ row.memoryTotal ? `${formatBytesCompact(row.memoryUsed)} / ${formatBytesCompact(row.memoryTotal)}` : '-' }}
                    </span>
                    <el-progress
                      v-if="row.memoryTotal"
                      :percentage="normalizeUsage(row.memoryUsage)"
                      :color="getUsageColor(normalizeUsage(row.memoryUsage))"
                      :stroke-width="5"
                      :show-text="false"
                    />
                    <span v-else class="resource-summary-placeholder"></span>
                    <span class="resource-summary-percent">{{ row.memoryTotal ? formatUsagePercent(row.memoryUsage) : '-' }}</span>
                  </div>
                  <div class="resource-summary-item">
                    <span class="resource-summary-name">磁盘</span>
                    <span class="resource-summary-value resource-summary-capacity">
                      {{ row.diskTotal ? `${formatBytesCompact(row.diskUsed)} / ${formatBytesCompact(row.diskTotal)}` : '-' }}
                    </span>
                    <el-progress
                      v-if="row.diskTotal"
                      :percentage="normalizeUsage(row.diskUsage)"
                      :color="getUsageColor(normalizeUsage(row.diskUsage))"
                      :stroke-width="5"
                      :show-text="false"
                    />
                    <span v-else class="resource-summary-placeholder"></span>
                    <span class="resource-summary-percent">{{ row.diskTotal ? formatUsagePercent(row.diskUsage) : '-' }}</span>
                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="CPU" min-width="100" align="center">
              <template #default="{ row }">
                <div class="resource-cell">
                  <div v-if="row.cpuCores" class="resource-info">
                    <span class="resource-label">{{ row.cpuCores }}核</span>
                    <el-progress
                      :percentage="row.cpuUsage ? parseFloat(row.cpuUsage.toFixed(1)) : 0"
                      :color="getUsageColor(row.cpuUsage)"
                      :stroke-width="5"
                      :show-text="true"
                    />
                  </div>
                  <span v-else class="text-muted">-</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="内存" min-width="120" align="center">
              <template #default="{ row }">
                <div class="resource-cell">
                  <div v-if="row.memoryTotal" class="resource-info">
                    <span class="resource-label resource-compact">{{ formatBytesCompact(row.memoryUsed) }} / {{ formatBytesCompact(row.memoryTotal) }}</span>
                    <el-progress
                      :percentage="row.memoryUsage ? parseFloat(row.memoryUsage.toFixed(1)) : 0"
                      :color="getUsageColor(row.memoryUsage)"
                      :stroke-width="5"
                      :show-text="true"
                    />
                  </div>
                  <span v-else class="text-muted">-</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="磁盘" min-width="120" align="center">
              <template #default="{ row }">
                <div class="resource-cell">
                  <div v-if="row.diskTotal" class="resource-info">
                    <span class="resource-label resource-compact">{{ formatBytesCompact(row.diskUsed) }} / {{ formatBytesCompact(row.diskTotal) }}</span>
                    <el-progress
                      :percentage="row.diskUsage ? parseFloat(row.diskUsage.toFixed(1)) : 0"
                      :color="getUsageColor(row.diskUsage)"
                      :stroke-width="5"
                      :show-text="true"
                    />
                  </div>
                  <span v-else class="text-muted">-</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="标签" min-width="160">
              <template #default="{ row }">
                <div v-if="getRowHostTags(row).length > 0" class="tags-cell">
                  <el-tag
                    v-for="tag in getRowHostTags(row).slice(0, 3)"
                    :key="tag"
                    size="small"
                    class="tag-item host-row-tag"
                    :title="tag"
                    @click.stop="handleHostTagClick(tag)"
                  >
                    {{ tag }}
                  </el-tag>
                  <el-popover
                    v-if="getRowHostTags(row).length > 3"
                    placement="top"
                    trigger="hover"
                    :width="260"
                  >
                    <template #reference>
                      <el-tag size="small" type="info" class="tag-more host-row-tag host-row-tag-more">
                        +{{ getRowHostTags(row).length - 3 }}
                      </el-tag>
                    </template>
                    <div class="tags-popover-list">
                      <el-tag
                        v-for="tag in getRowHostTags(row)"
                        :key="tag"
                        size="small"
                        class="tag-item host-row-tag"
                        @click.stop="handleHostTagClick(tag)"
                      >
                        {{ tag }}
                      </el-tag>
                    </div>
                  </el-popover>
                </div>
                <span v-else class="text-muted">-</span>
              </template>
            </el-table-column>

            <el-table-column v-if="!isCompactTable" label="系统信息" min-width="120" show-overflow-tooltip>
              <template #default="{ row }">
                <div v-if="row.os || row.arch" class="config-cell">
                  <div v-if="row.os" class="config-item">
                    <el-icon><Platform /></el-icon>
                    <span class="config-text">{{ row.os }}</span>
                  </div>
                  <div v-if="row.arch" class="config-item">
                    <el-icon><Cpu /></el-icon>
                    <span class="config-text">{{ row.arch }}</span>
                  </div>
                </div>
                <span v-else class="text-muted">-</span>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="144" :fixed="isNarrowTable ? false : 'right'" align="center">
              <template #default="{ row }">
                <div class="action-buttons action-buttons-compact">
                  <el-tooltip content="采集信息" placement="top">
                    <el-button
                      v-if="hasHostPermission(row.id, PERMISSION.COLLECT)"
                      link
                      class="action-btn action-refresh"
                      aria-label="采集信息"
                      @click.stop="handleCollectHost(row)"
                    >
                      <el-icon><Refresh /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip content="采集详情" placement="top">
                    <el-button
                      v-if="hasHostPermission(row.id, PERMISSION.VIEW)"
                      link
                      class="action-btn action-agent"
                      aria-label="查看采集详情"
                      @click.stop="handleShowHostCollection(row)"
                    >
                      <el-icon><Connection /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip
                    v-if="row.osType === 'windows' && row.desktopEnabled && hasHostPermission(row.id, PERMISSION.DESKTOP)"
                    content="桌面连接"
                    placement="top"
                  >
                    <el-button link class="action-btn action-connect" aria-label="桌面连接" @click.stop="handleOpenDesktop(row)">
                      <el-icon aria-hidden="true"><Monitor /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip
                    v-else-if="row.osType !== 'windows' && isSSHCapableHost(row) && hasHostPermission(row.id, PERMISSION.TERMINAL)"
                    content="SSH 连接"
                    placement="top"
                  >
                    <el-button link class="action-btn action-connect" aria-label="SSH 连接" @click.stop="handleOpenHostSSH(row)">
                      <span class="ssh-terminal-icon" aria-hidden="true">&gt;_</span>
                    </el-button>
                  </el-tooltip>
                  <el-dropdown
                    v-if="hasSecondaryHostActions(row)"
                    trigger="click"
                    @command="(command: string) => handleHostRowAction(command, row)"
                  >
                    <el-button
                      link
                      class="action-btn action-more"
                      aria-label="更多操作"
                      @click.stop
                    >
                      <el-icon><MoreFilled /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item
                          v-if="hasHostPermission(row.id, PERMISSION.COLLECT)"
                          command="inspect"
                          :disabled="isHostInspectionRunning(row.id)"
                        >
                          <el-icon><DocumentChecked /></el-icon>
                          {{ isHostInspectionRunning(row.id) ? '巡检中…' : '主机巡检' }}
                        </el-dropdown-item>
                        <el-dropdown-item v-if="hasHostPermission(row.id, PERMISSION.VIEW)" command="report">
                          <el-icon><Tickets /></el-icon>
                          巡检报告
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="hasHostPermission(row.id, PERMISSION.FILE) && canUseFileManager(row)"
                          command="files"
                        >
                          <el-icon><Folder /></el-icon>
                          文件管理
                        </el-dropdown-item>
                        <el-dropdown-item v-if="hasHostPermission(row.id, PERMISSION.EDIT)" command="edit">
                          <el-icon><Edit /></el-icon>
                          编辑主机
                        </el-dropdown-item>
                        <el-dropdown-item v-if="hasHostPermission(row.id, PERMISSION.DELETE)" command="delete" divided>
                          <el-icon><Delete /></el-icon>
                          删除主机
                        </el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </template>
            </el-table-column>
          </el-table>

          <!-- 分页 -->
          <div class="pagination-wrapper">
            <el-pagination
              v-model:current-page="hostPagination.page"
              v-model:page-size="hostPagination.pageSize"
              :total="hostPagination.total"
              :page-sizes="[10, 20, 50, 100]"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadHostList"
              @current-change="loadHostList"
            />
          </div>
        </div>
        </div>

        <!-- 终端视图 -->
        <div v-show="activeView === 'terminal'" class="view-container terminal-view">
          <div class="terminal-view-header">
            <div class="terminal-view-title">
              <el-icon><Monitor /></el-icon>
              <span>Web终端</span>
              <span v-if="activeTerminalHost" class="terminal-current-group">
                / {{ activeTerminalHost.name }}
              </span>
            </div>
            <el-button size="small" @click="switchToHostsView">
              <el-icon style="margin-right: 4px;"><ArrowLeft /></el-icon>
              返回主机列表
            </el-button>
          </div>
          <div class="terminal-content">
            <!-- 资产分组树（左） -->
            <div class="terminal-sidebar">
              <div class="panel-header">
                <div class="panel-title">
                  <el-icon class="panel-icon"><Collection /></el-icon>
                  <span>资产分组</span>
                </div>
                <div class="panel-actions">
                  <el-tooltip :content="isExpandAll ? '折叠全部' : '展开全部'" placement="top">
                    <el-button circle size="small" @click="toggleExpandAll">
                      <el-icon><Sort /></el-icon>
                    </el-button>
                  </el-tooltip>
                </div>
              </div>
              <div class="panel-body">
                <el-input
                  v-model="groupSearchKeyword"
                  placeholder="搜索分组..."
                  clearable
                  size="small"
                  class="group-search"
                  @input="filterGroupTree"
                >
                  <template #prefix>
                    <el-icon><Search /></el-icon>
                  </template>
                </el-input>
                <div class="tree-container" v-loading="groupLoading">
                  <el-tree
                    ref="groupTreeRef"
                    :data="terminalGroupTree"
                    :props="treeProps"
                    :default-expand-all="false"
                    :expand-on-click-node="false"
                    :highlight-current="true"
                    node-key="id"
                    class="group-tree"
                  >
                    <template #default="{ node, data }">
                      <div class="tree-node" @dblclick="handleHostDblClick(data)" :style="{ cursor: data.type === 'host' ? 'pointer' : 'default' }">
                        <span class="node-icon">
                          <el-icon v-if="data.type === 'group' || !data.parentId || data.parentId === 0" color="#67c23a">
                            <Collection />
                          </el-icon>
                          <el-icon v-else-if="data.type === 'host'" :color="getStatusColor(data.status)">
                            <Monitor />
                          </el-icon>
                          <el-icon v-else color="#409eff">
                            <Folder />
                          </el-icon>
                        </span>
                        <span class="node-label">{{ node.label }}</span>
                        <span v-if="data.type === 'group' || !data.type" class="node-count">({{ data.hostCount || 0 }})</span>
                        <span v-if="data.type === 'host'" class="node-ip">{{ data.ip }}</span>
                      </div>
                    </template>
                  </el-tree>
                  <el-empty v-if="!terminalGroupTree || terminalGroupTree.length === 0" description="暂无数据" :image-size="60" />
                </div>
              </div>
            </div>

            <!-- 终端区域（右） -->
            <div class="terminal-main">
              <div v-if="activeTerminalHost" class="terminal-header">
                <div class="terminal-info">
                  <el-icon class="terminal-icon"><Monitor /></el-icon>
                  <div class="terminal-details">
                    <div class="terminal-title">{{ activeTerminalHost.name }}</div>
                    <div class="terminal-meta">
                      <span class="terminal-ip">{{ activeTerminalHost.ip }}:{{ activeTerminalHost.port }}</span>
                      <span class="terminal-user">{{ activeTerminalHost.sshUser }}</span>
                    </div>
                  </div>
                </div>
                <div class="terminal-actions">
                  <el-button size="small" @click="closeTerminal" :icon="Close">关闭</el-button>
                </div>
              </div>
              <div v-else class="terminal-placeholder">
                <el-icon class="placeholder-icon"><Monitor /></el-icon>
                <div class="placeholder-text">请双击左侧主机连接终端</div>
                <div class="placeholder-hint">展开分组查看主机，双击主机即可连接</div>
              </div>
              <div v-if="activeTerminalHost" class="terminal-body">
                <div class="terminal-wrapper">
                  <div ref="terminalRef" class="xterm-container"></div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 直接导入对话框 -->
    <el-dialog
      v-model="directImportVisible"
      :title="hostForm.id && hostForm.id > 0 ? '编辑主机' : '新增主机'"
      width="min(1040px, calc(100vw - 32px))"
      class="host-import-dialog"
      align-center
      @close="handleDirectImportClose"
    >
      <el-form :model="hostForm" :rules="hostRules" ref="hostFormRef" label-width="120px">
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12" :md="8">
            <el-form-item label="主机名称" prop="name">
              <el-input v-model="hostForm.name" placeholder="请输入主机名称" />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12" :md="8">
            <el-form-item label="资源来源" prop="type">
              <el-select v-model="hostForm.type" placeholder="请选择资源来源" style="width: 100%">
                <el-option label="自建主机" value="self">
                  <div style="display: flex; align-items: center; gap: 8px;">
                    <el-icon><Monitor /></el-icon>
                    <span>自建主机</span>
                  </div>
                </el-option>
                <el-option label="云主机" value="cloud">
                  <div style="display: flex; align-items: center; gap: 8px;">
                    <el-icon><Cloudy /></el-icon>
                    <span>云主机</span>
                  </div>
                </el-option>
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12" :md="8">
            <el-form-item label="资源形态" prop="machineType">
              <el-select v-model="hostForm.machineType" placeholder="请选择资源形态" style="width: 100%">
                <el-option label="待识别" value="unknown" />
                <el-option label="物理机" value="physical" />
                <el-option label="虚拟机" value="virtual" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :xs="24" :sm="12" :md="8">
            <el-form-item label="主机角色">
              <el-select v-model="hostForm.hostRole" style="width: 100%" @change="handleHostRoleChange">
                <el-option label="普通主机 / 虚拟机" value="standard" />
                <el-option label="虚拟化宿主机 (ESXi / PVE)" value="hypervisor" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col v-if="hostForm.hostRole === 'hypervisor'" :xs="24" :sm="12" :md="8">
            <el-form-item label="虚拟化类型">
              <el-select v-model="hostForm.hypervisorType" style="width: 100%">
                <el-option label="VMware ESXi" value="esxi" />
                <el-option label="Proxmox VE (PVE)" value="pve" />
                <el-option label="KVM / QEMU" value="kvm" />
                <el-option label="Hyper-V" value="hyperv" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col v-else-if="hostForm.machineType !== 'physical'" :xs="24" :sm="12" :md="16">
            <el-form-item label="所属宿主机">
              <el-select
                v-model="hostForm.parentHostId"
                clearable
                filterable
                placeholder="选填：关联承载该虚机的 ESXi / PVE 宿主机"
                style="width: 100%"
                @change="handleParentHostChange"
              >
                <el-option
                  v-for="hv in availableFormHypervisors"
                  :key="hv.id"
                  :value="hv.id"
                  :label="`${hv.name} (${hv.ip})${hv.groupName ? ' · ' + hv.groupName : ''}`"
                />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="所属分组" prop="groupId">
              <el-tree-select
                v-model="hostForm.groupId"
                :data="groupTreeOptions"
                :props="{ value: 'id', label: 'name', children: 'children' }"
                clearable
                check-strictly
                placeholder="请选择分组"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="操作系统" prop="osType">
              <el-select v-model="hostForm.osType" placeholder="请选择操作系统" style="width: 100%" @change="handleHostOSTypeChange">
                <el-option label="Linux" value="linux" />
                <el-option label="Windows" value="windows" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="IP地址" prop="ip">
              <el-input v-model="hostForm.ip" placeholder="请输入IP地址" />
            </el-form-item>
          </el-col>
        </el-row>

        <section class="host-connection-section" aria-labelledby="host-collection-heading">
          <h3 id="host-collection-heading">采集</h3>
          <el-row :gutter="20">
            <el-col :xs="24" :sm="12">
              <el-form-item label="采集方式" prop="collectionMode">
                <el-select v-model="hostForm.collectionMode" style="width: 100%">
                  <el-option label="Agent" value="agent" />
                  <el-option label="SSH" value="ssh" />
                  <el-option v-if="hostForm.osType === 'windows'" label="WinRM" value="winrm" />
                  <el-option label="不采集" value="none" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :xs="24" :sm="12">
              <el-form-item label="Agent 状态">
                <el-tag :type="agentHeartbeatLabel.type" size="small">{{ agentHeartbeatLabel.text }}</el-tag>
              </el-form-item>
            </el-col>
          </el-row>

          <el-form-item v-if="canManageSiteGateways && !hostForm.id && selectableSiteGateways.length" label="Agent 接入点">
            <el-select v-model="hostForm.agentSiteGatewayId" @change="selectHostSiteGateway">
              <el-option label="直连 OpsCenter" :value="0" />
              <el-option v-for="gateway in selectableSiteGateways" :key="gateway.id" :label="gateway.name" :value="gateway.id" />
            </el-select>
          </el-form-item>
          <el-form-item v-else-if="hostForm.agentSiteGatewayId" label="Agent 接入点">
            <el-tag size="small" effect="plain">站点网关</el-tag>
          </el-form-item>

          <div v-if="hostForm.agentId" class="agent-status-grid">
            <div class="agent-status-item">
              <span class="agent-status-label">Agent ID</span>
              <span class="agent-status-value">{{ hostForm.agentId }}</span>
            </div>
            <div class="agent-status-item">
              <span class="agent-status-label">Agent 版本</span>
              <span class="agent-status-value">{{ hostForm.agentVersion || '未上报' }}</span>
            </div>
            <div class="agent-status-item">
              <span class="agent-status-label">最后心跳</span>
              <span class="agent-status-value">{{ hostForm.agentLastHeartbeatAt || '未上报' }}</span>
            </div>
          </div>
          <el-alert
            v-if="hostForm.agentLastError"
            :title="hostForm.agentLastError"
            type="warning"
            :closable="false"
            class="agent-error-alert"
          />
          <div class="agent-inline-actions">
            <el-button
              v-if="hostForm.id"
              size="small"
              :loading="agentBootstrapLoading"
              @click="handleGenerateAgentBootstrap"
            >
              {{ hostForm.agentId ? '获取重新安装命令' : '生成安装命令' }}
            </el-button>
            <span v-else-if="hostForm.collectionMode === 'agent'" class="agent-inline-tip">保存主机后可生成 Agent 安装命令</span>
          </div>
        </section>

        <section class="host-connection-section" aria-labelledby="host-maintenance-heading">
          <h3 id="host-maintenance-heading">远程维护</h3>
          <el-row v-if="hostForm.osType === 'windows'" :gutter="20">
            <el-col :xs="24" :sm="12">
              <el-form-item label="WinRM 端口" prop="winrmPort">
                <el-input-number v-model="hostForm.winrmPort" :min="1" :max="65535" :step="1" />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :sm="12">
              <el-form-item label="WinRM 凭据" prop="winrmCredentialId">
                <CredentialPicker
                  v-model="hostForm.winrmCredentialId"
                  target-type="windows"
                  purpose="host.management"
                  protocol="winrm"
                  :fallback-options="credentialList"
                  placeholder="选择 WinRM 凭据"
                />
              </el-form-item>
            </el-col>
          </el-row>
          <el-row v-if="showSSHSettings" :gutter="20">
            <el-col :xs="24" :sm="12" :md="8">
              <el-form-item label="SSH 端口" prop="port">
                <el-input-number v-model="hostForm.port" :min="1" :max="65535" :step="1" />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :sm="12" :md="8">
              <el-form-item label="SSH 用户名" prop="sshUser">
                <el-input v-model="hostForm.sshUser" :placeholder="hostForm.osType === 'windows' ? '如 Administrator' : '如 root'" />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :sm="12" :md="8">
              <el-form-item label="SSH 凭据">
                <CredentialPicker
                  v-model="hostForm.credentialId"
                  :target-type="hostForm.osType"
                  purpose="host.management"
                  protocol="ssh"
                  :fallback-options="credentialList"
                  placeholder="选择 SSH 凭据"
                />
              </el-form-item>
            </el-col>
          </el-row>
          <p class="host-connection-note">
            {{ hostForm.osType === 'windows'
              ? 'WinRM 用于自动部署、升级和卸载 Agent。选择 WinRM 采集时也使用此处的配置。'
              : 'SSH 用于自动部署、升级和卸载 Agent。SSH 采集和 SSH 终端共用此处的配置。' }}
          </p>
        </section>

        <section class="host-connection-section" aria-labelledby="host-access-heading">
          <h3 id="host-access-heading">交互访问</h3>
          <el-row :gutter="20">
            <el-col :xs="24" :sm="12">
              <el-form-item label="SSH 终端">
                <el-switch v-model="hostForm.sshAccessEnabled" aria-label="启用 SSH 终端" />
              </el-form-item>
            </el-col>
            <el-col v-if="hostForm.osType === 'windows'" :xs="24" :sm="12">
              <el-form-item label="RDP 远程桌面">
                <el-switch v-model="hostForm.desktopEnabled" aria-label="启用 RDP 远程桌面" />
              </el-form-item>
            </el-col>
          </el-row>
          <template v-if="hostForm.osType === 'windows' && hostForm.desktopEnabled">
            <el-row :gutter="20">
              <el-col :xs="24" :sm="12">
                <el-form-item label="RDP 端口" prop="desktopPort">
                  <el-input-number v-model="hostForm.desktopPort" :min="1" :max="65535" :step="1" />
                </el-form-item>
              </el-col>
              <el-col :xs="24" :sm="12">
                <el-form-item label="RDP 凭据">
                  <CredentialPicker
                    v-model="hostForm.desktopCredentialId"
                    target-type="windows"
                    purpose="host.desktop"
                    protocol="rdp"
                    :fallback-options="credentialList"
                    placeholder="选择 RDP 凭据"
                  />
                </el-form-item>
              </el-col>
            </el-row>
            <el-row :gutter="20">
              <el-col :xs="24" :sm="12">
                <el-form-item label="安全模式">
                  <el-select v-model="hostForm.desktopSecurity" style="width: 100%">
                    <el-option label="NLA" value="nla" />
                    <el-option label="TLS" value="tls" />
                    <el-option label="Any" value="any" />
                  </el-select>
                </el-form-item>
              </el-col>
              <el-col :xs="24" :sm="12">
                <el-form-item label="证书策略">
                  <el-switch
                    v-model="hostForm.desktopIgnoreCert"
                    inline-prompt
                    active-text="忽略"
                    inactive-text="校验"
                  />
                </el-form-item>
              </el-col>
            </el-row>
          </template>
        </section>

        <el-row :gutter="20">
          <el-col :span="24">
            <el-form-item label="主机标签">
              <el-select
                v-model="hostTagValues"
                multiple
                filterable
                allow-create
                default-first-option
                collapse-tags
                collapse-tags-tooltip
                :reserve-keyword="false"
                class="host-tags-select"
                placeholder="输入后回车生成标签，支持逗号、空格批量拆分"
                @change="handleHostTagsChange"
              >
                <el-option
                  v-for="tag in hostTagOptions"
                  :key="tag"
                  :label="tag"
                  :value="tag"
                />
              </el-select>
              <div class="field-tip">建议使用用途、环境、角色类标签，如 prod、web、linux-agent；IP 和主机类型已有独立字段。</div>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="24">
            <el-form-item label="备注">
              <el-input v-model="hostForm.description" type="textarea" :rows="3" placeholder="请输入备注信息" />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="directImportVisible = false">取消</el-button>
          <el-button class="black-button" @click="handleDirectImportSubmit" :loading="hostSubmitting">
            {{ hostForm.id && hostForm.id > 0 ? '保存' : '确定' }}
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 主机详情对话框 -->
    <el-dialog
      v-model="showHostDetailDialog"
      title=""
      width="65%"
      class="host-detail-dialog"
      @close="handleCloseHostDetail"
    >
      <template #header>
        <div class="detail-dialog-header">
          <div class="detail-header-left">
            <div class="host-avatar-lg" :class="`host-machine-${getHostMachineType(hostDetail)}`">
              <el-icon v-if="getHostMachineType(hostDetail) === 'physical'"><DataBoard /></el-icon>
              <el-icon v-else-if="getHostMachineType(hostDetail) === 'virtual'"><CopyDocument /></el-icon>
              <el-icon v-else><QuestionFilled /></el-icon>
            </div>
            <div class="detail-header-info">
              <div class="detail-hostname">{{ hostDetail?.name }}</div>
              <div class="detail-hostmeta">
                <span class="detail-ip">{{ hostDetail?.ip }}:{{ hostDetail?.port }}</span>
                <el-tag :type="getStatusType(hostDetail?.status)" size="small">{{ hostDetail?.statusText }}</el-tag>
              </div>
            </div>
          </div>
        </div>
      </template>
      <div v-loading="hostDetailLoading" class="host-detail-content">
        <template v-if="hostDetail">
          <!-- 信息网格 -->
          <div class="info-grid">
            <!-- 基本信息 -->
            <div class="info-card">
              <div class="info-card-header">
                <div class="info-icon info-icon-basic">
                  <el-icon><InfoFilled /></el-icon>
                </div>
                <span class="info-card-title">基本信息</span>
              </div>
              <div class="info-card-body">
                <div class="info-row">
                  <span class="info-label">资源形态</span>
                  <span class="info-value">
                    <el-tag
                      size="small"
                      effect="plain"
                      class="machine-type-tag"
                      :class="`machine-type-${getHostMachineType(hostDetail)}`"
                    >
                      {{ getHostMachineTypeText(hostDetail) }}
                    </el-tag>
                  </span>
                </div>
                <div class="info-row">
                  <span class="info-label">资源来源</span>
                  <span class="info-value">
                    <el-tag v-if="hostDetail.type === 'cloud'" :icon="Cloudy" size="small" type="warning">
                      {{ hostDetail.cloudProviderText || '云主机' }}
                    </el-tag>
                    <el-tag v-else :icon="Monitor" size="small" type="info">
                      自建主机
                    </el-tag>
                  </span>
                </div>
                <div class="info-row">
                  <span class="info-label">判定方式</span>
                  <span class="info-value">{{ hostDetail.machineTypeSourceText || '尚未识别' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">识别可信度</span>
                  <span class="info-value identity-confidence-value">
                    {{ hostDetail.machineTypeConfidence ? `${hostDetail.machineTypeConfidence}%` : '-' }}
                    <el-tag v-if="hostDetail.machineTypeLocked" size="small" type="warning" effect="plain">人工锁定</el-tag>
                  </span>
                </div>
                <div class="info-row" v-if="hostDetail.virtualizationVendor">
                  <span class="info-label">虚拟化技术</span>
                  <span class="info-value">{{ hostDetail.virtualizationVendor }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">最近识别</span>
                  <span class="info-value">{{ hostDetail.machineTypeDetectedAt || '-' }}</span>
                </div>
                <div class="identity-card-actions" v-if="hasHostPermission(hostDetail.id, PERMISSION.EDIT) || hasHostPermission(hostDetail.id, PERMISSION.COLLECT)">
                  <el-button v-if="hasHostPermission(hostDetail.id, PERMISSION.COLLECT)" size="small" :loading="machineIdentityDetecting" @click="handleDetectMachineIdentity(hostDetail)">重新识别</el-button>
                  <el-button v-if="hasHostPermission(hostDetail.id, PERMISSION.EDIT)" size="small" type="primary" plain @click="openMachineIdentityDialog(hostDetail)">人工确认</el-button>
                  <el-button v-if="hostDetail.machineTypeLocked && hasHostPermission(hostDetail.id, PERMISSION.EDIT)" size="small" type="warning" plain @click="handleRestoreAutomaticIdentity(hostDetail)">恢复自动</el-button>
                </div>
                <div class="info-row">
                  <span class="info-label">SSH用户</span>
                  <span class="info-value">{{ hostDetail.sshUser }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">采集方式</span>
                  <span class="info-value">{{ hostDetail.managementModeText || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">分组</span>
                  <span class="info-value">{{ hostDetail.groupName || '未分组' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">内网IP</span>
                  <span class="info-value">{{ hostDetail.primaryPrivateIp || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">公网IP</span>
                  <span class="info-value">{{ hostDetail.primaryPublicIp || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">最后连接</span>
                  <span class="info-value">{{ hostDetail.lastSeen || '未连接' }}</span>
                </div>
                <div class="info-row" v-if="hostDetail.createTime">
                  <span class="info-label">创建时间</span>
                  <span class="info-value">{{ hostDetail.createTime }}</span>
                </div>
              </div>
            </div>

            <!-- 系统信息 -->
            <div class="info-card">
              <div class="info-card-header">
                <div class="info-icon info-icon-system">
                  <el-icon><Platform /></el-icon>
                </div>
                <span class="info-card-title">系统信息</span>
              </div>
              <div class="info-card-body">
                <div class="info-row">
                  <span class="info-label">操作系统</span>
                  <span class="info-value">{{ hostDetail.os || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">内核版本</span>
                  <span class="info-value">{{ hostDetail.kernel || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">系统架构</span>
                  <span class="info-value">{{ hostDetail.arch || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">主机名</span>
                  <span class="info-value">{{ hostDetail.hostname || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">Agent版本</span>
                  <span class="info-value">{{ hostDetail.agentVersion || '-' }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">最后上报</span>
                  <span class="info-value">{{ hostDetail.agentLastReportAt || '-' }}</span>
                </div>
              </div>
            </div>

            <!-- 认证信息 -->
            <div class="info-card" v-if="hostDetail.credential">
              <div class="info-card-header">
                <div class="info-icon info-icon-auth">
                  <el-icon><Lock /></el-icon>
                </div>
                <span class="info-card-title">认证信息</span>
              </div>
              <div class="info-card-body">
                <div class="info-row">
                  <span class="info-label">凭证名称</span>
                  <span class="info-value">{{ hostDetail.credential.name }}</span>
                </div>
                <div class="info-row">
                  <span class="info-label">认证方式</span>
                  <el-tag :type="hostDetail.credential.type === 'password' ? 'warning' : 'success'" size="small">
                    {{ hostDetail.credential.typeText }}
                  </el-tag>
                </div>
                <div class="info-row" v-if="hostDetail.credential.username">
                  <span class="info-label">用户名</span>
                  <span class="info-value">{{ hostDetail.credential.username }}</span>
                </div>
              </div>
            </div>

            <!-- 标签 -->
            <div class="info-card" v-if="hostDetail.tags && hostDetail.tags.length > 0">
              <div class="info-card-header">
                <div class="info-icon info-icon-tags">
                  <el-icon><Collection /></el-icon>
                </div>
                <span class="info-card-title">标签</span>
              </div>
              <div class="info-card-body">
                <div class="tags-list">
                  <el-tag v-for="(tag, index) in hostDetail.tags" :key="index" size="large">
                    {{ tag }}
                  </el-tag>
                </div>
              </div>
            </div>
          </div>

          <div class="identity-detail-section">
            <div class="remark-header identity-section-header">
              <div class="identity-section-title">
                <div class="info-icon info-icon-identity">
                  <el-icon><DataBoard /></el-icon>
                </div>
                <div>
                  <span class="section-title">机器形态识别</span>
                  <small>Agent、云平台和虚拟化平台的判定证据</small>
                </div>
              </div>
              <el-tag v-if="hostDetail.machineTypeConflict" type="danger" effect="dark">存在冲突</el-tag>
              <el-tag v-else-if="hostDetail.machineTypeLocked" type="warning" effect="plain">人工锁定</el-tag>
              <el-tag v-else type="success" effect="plain">自动判定</el-tag>
            </div>
            <el-alert
              v-if="hostDetail.machineTypeConflict"
              :title="hostDetail.machineTypeConflictMessage || '最新自动识别证据与当前人工判定冲突'"
              type="error"
              :closable="false"
              show-icon
              class="identity-conflict-alert"
            />
            <div class="identity-current-evidence" v-if="formatCurrentIdentityEvidence(hostDetail)">
              <span>当前证据</span>
              <strong>{{ formatCurrentIdentityEvidence(hostDetail) }}</strong>
            </div>
            <div class="identity-history" v-loading="machineIdentityHistoryLoading">
              <el-empty v-if="machineIdentityEvents.length === 0 && !machineIdentityHistoryLoading" description="暂无识别记录；安装新版 Agent 或同步云/虚拟化平台后会自动生成" :image-size="56" />
              <el-timeline v-else>
                <el-timeline-item
                  v-for="event in machineIdentityEvents"
                  :key="event.id"
                  :timestamp="event.observedAt"
                  :type="event.conflict ? 'danger' : (event.applied ? 'success' : 'info')"
                  placement="top"
                >
                  <div class="identity-event-card">
                    <div class="identity-event-head">
                      <div>
                        <el-tag size="small" :type="event.machineType === 'physical' ? 'primary' : (event.machineType === 'virtual' ? 'warning' : 'info')">
                          {{ event.machineTypeText }}
                        </el-tag>
                        <span>{{ event.sourceText }}</span>
                        <strong>{{ event.confidence }}%</strong>
                      </div>
                      <el-tag v-if="event.conflict" size="small" type="danger">冲突</el-tag>
                      <el-tag v-else-if="event.applied" size="small" type="success">已采用</el-tag>
                      <el-tag v-else size="small" type="info">仅留档</el-tag>
                    </div>
                    <p>{{ event.decisionReason || formatIdentityEvidence(event.evidence) }}</p>
                    <small v-if="formatIdentityEvidence(event.evidence)">{{ formatIdentityEvidence(event.evidence) }}</small>
                  </div>
                </el-timeline-item>
              </el-timeline>
            </div>
          </div>

          <div class="inspection-detail-section">
            <div class="remark-header">
              <div class="info-icon info-icon-inspection">
                <el-icon><DocumentChecked /></el-icon>
              </div>
              <span class="section-title">最近巡检</span>
            </div>
            <div v-if="latestHostInspection" class="inspection-summary-panel">
              <div class="inspection-result">
                <strong>{{ latestHostInspection.findingTotal || 0 }}</strong>
                <span>异常项</span>
              </div>
              <div class="inspection-meta">
                <div>
                  <span class="info-label">风险等级</span>
                  <span class="info-value">{{ getRiskLevelText(latestHostInspection.riskLevel) }}</span>
                </div>
                <div>
                  <span class="info-label">巡检状态</span>
                  <span class="info-value">{{ getInspectionStatusText(latestHostInspection.status) }}</span>
                </div>
                <div>
                  <span class="info-label">巡检模式</span>
                  <span class="info-value">{{ latestHostInspection.collectMode || '-' }}</span>
                </div>
                <div>
                  <span class="info-label">风险项</span>
                  <span class="info-value">{{ latestHostInspection.findingTotal || 0 }}</span>
                </div>
                <div>
                  <span class="info-label">生成时间</span>
                  <span class="info-value">{{ latestHostInspection.generatedAt || latestHostInspection.createdAt || '-' }}</span>
                </div>
              </div>
              <div class="inspection-actions">
                <el-button size="small" type="primary" plain @click="openRunInspectionDialog(hostDetail)">重新巡检</el-button>
                <el-button size="small" @click="openInspectionReportById(latestHostInspection.id)">查看详情</el-button>
                <el-button size="small" @click="openHostInspectionHistory(hostDetail)">历史报告</el-button>
              </div>
            </div>
            <el-empty v-else description="暂无巡检报告" :image-size="72">
              <el-button type="primary" size="small" @click="openRunInspectionDialog(hostDetail)">立即巡检</el-button>
            </el-empty>
          </div>

          <!-- 资源信息 -->
          <div class="resource-section" v-if="hostDetail.cpuCores || hostDetail.memoryTotal">
            <div class="info-card resource-card-wrapper">
              <div class="info-card-header">
                <div class="info-icon info-icon-resource">
                  <el-icon><DataLine /></el-icon>
                </div>
                <span class="info-card-title">资源信息</span>
              </div>
              <div class="info-card-body">
                <HostMetricOverviewCards
                  :summary="hostDetail"
                  :trend="hostMetricTrend"
                  show-legend
                />
              </div>
            </div>
          </div>

          <div class="trend-detail-section">
            <div class="remark-header">
              <div class="info-icon info-icon-trend">
                <el-icon><DataLine /></el-icon>
              </div>
              <span class="section-title">监控趋势</span>
            </div>
            <div class="trend-detail-body">
              <HostMetricTrendPanel
                :trend="hostMetricTrend"
                :loading="hostMetricTrendLoading"
                :range="hostMetricTrendRange"
                @change-range="handleHostMetricTrendRangeChange"
              />
            </div>
          </div>

          <div class="disk-correlation-section">
            <div class="remark-header">
              <div class="info-icon info-icon-trend">
                <el-icon><DataLine /></el-icon>
              </div>
              <span class="section-title">磁盘到业务进程关联</span>
            </div>
            <div class="disk-correlation-body">
              <HostDiskProcessCorrelationPanel
                :trend="hostMetricTrend"
                :loading="hostMetricTrendLoading"
              />
            </div>
          </div>

          <div class="monitoring-capability-section">
            <div class="remark-header">
              <div class="info-icon info-icon-trend">
                <el-icon><Connection /></el-icon>
              </div>
              <span class="section-title">监控与守护</span>
              <el-button
                class="monitoring-wizard-button"
                size="small"
                :loading="hostMonitoringRecommendationsLoading"
                @click="openMonitoringEnablementWizard('recommendations')"
              >
                配置守护
              </el-button>
            </div>
            <div class="monitoring-capability-body">
              <HostMonitoringCapabilityPanel
                :capability="hostMonitoringCapability"
                :loading="hostMonitoringCapabilityLoading"
                :host="hostDetail"
                compact
                @open-wizard="openMonitoringEnablementWizard"
                @refresh="() => hostDetail?.id && loadHostMonitoringCapability(hostDetail.id)"
              />
            </div>
          </div>

          <HostMonitoringEnablementWizard
            v-model:visible="hostMonitoringWizardVisible"
            :host-id="hostDetail.id"
            :host-name="hostDetail.name"
            :host-ip="hostDetail.ip || hostDetail.primaryPrivateIp"
            :initial-tab="hostWizardInitialTab"
            :initial-guard-kind="hostWizardInitialGuardKind"
            :recommendations="hostMonitoringRecommendations"
            :inventory="hostInventory"
            :loading="hostMonitoringRecommendationsLoading"
            @created="handleMonitoringRulesCreated"
          />

          <ProcessAlertRuleQuickCreateDialog
            v-model:visible="processAlertDialogVisible"
            :host="{
              id: hostDetail.id,
              name: hostDetail.name,
              ip: hostDetail.ip,
              primaryPrivateIp: hostDetail.primaryPrivateIp,
              primaryPublicIp: hostDetail.primaryPublicIp
            }"
            :process="selectedProcessAlertRow"
            :loading="hostInventoryLoading"
            @created="handleProcessAlertRulesCreated"
          />

          <PortAlertRuleQuickCreateDialog
            v-model:visible="portAlertDialogVisible"
            :host="{
              id: hostDetail.id,
              name: hostDetail.name,
              ip: hostDetail.ip,
              primaryPrivateIp: hostDetail.primaryPrivateIp,
              primaryPublicIp: hostDetail.primaryPublicIp
            }"
            :port="selectedPortAlertRow"
            :loading="hostInventoryLoading"
            @created="handlePortAlertRulesCreated"
          />

          <div class="inventory-detail-section">
            <div class="remark-header">
              <div class="info-icon info-icon-agent">
                <el-icon><Connection /></el-icon>
              </div>
              <span class="section-title">Agent采集详情</span>
              <el-tag
                class="inventory-status-tag"
                :type="hostDetail.agentLastReportAt ? 'success' : 'info'"
                size="small"
              >
                {{ hostDetail.agentLastReportAt ? `最后上报 ${hostDetail.agentLastReportAt}` : '暂无上报' }}
              </el-tag>
            </div>
            <div class="inventory-detail-body">
              <AgentInventoryPanel
                :inventory="hostInventory"
                :loading="hostInventoryLoading"
                @quick-create-process-alert="openProcessAlertQuickCreate"
                @quick-create-port-alert="openPortAlertQuickCreate"
              />
            </div>
          </div>

          <!-- 备注 -->
          <div class="remark-section" v-if="hostDetail.description">
            <div class="remark-header">
              <div class="info-icon info-icon-remark">
                <el-icon><Document /></el-icon>
              </div>
              <span class="section-title">备注</span>
            </div>
            <div class="remark-content">{{ hostDetail.description }}</div>
          </div>
        </template>
      </div>
      <template #footer>
        <el-button @click="showHostDetailDialog = false">关闭</el-button>
        <el-button type="primary" @click="handleCollectHostFromDetail" :loading="hostDetailLoading">
          <el-icon><Refresh /></el-icon>
          采集信息
        </el-button>
      </template>
    </el-dialog>

    <!-- Excel导入对话框 -->
    <el-dialog
      v-model="excelImportVisible"
      title="Excel批量导入"
      width="50%"
      class="excel-import-dialog responsive-dialog"
      @close="handleExcelImportClose"
    >
      <div class="excel-import-content">
        <el-alert title="导入说明" type="info" :closable="false" style="margin-bottom: 20px;">
          <ul style="margin: 8px 0 0 0; padding-left: 20px;">
            <li>请先下载Excel模板文件</li>
            <li>按照模板格式填写主机信息</li>
            <li>支持批量导入多台主机</li>
            <li>IP地址重复的主机会自动跳过</li>
          </ul>
        </el-alert>

        <el-form :model="excelImportForm" label-width="120px">
          <el-form-item label="资源来源">
            <el-select v-model="excelImportForm.type" placeholder="请选择资源来源" style="width: 100%">
              <el-option label="自建主机" value="self">
                <div style="display: flex; align-items: center; gap: 8px;">
                  <el-icon><Monitor /></el-icon>
                  <span>自建主机</span>
                </div>
              </el-option>
              <el-option label="云主机" value="cloud">
                <div style="display: flex; align-items: center; gap: 8px;">
                  <el-icon><Cloudy /></el-icon>
                  <span>云主机</span>
                </div>
              </el-option>
            </el-select>
          </el-form-item>

          <el-form-item label="资源形态">
            <el-select v-model="excelImportForm.machineType" placeholder="请选择资源形态" style="width: 100%">
              <el-option label="待识别" value="unknown" />
              <el-option label="物理机" value="physical" />
              <el-option label="虚拟机" value="virtual" />
            </el-select>
            <div class="field-tip">本次导入的主机统一使用该形态，后续可单独编辑。</div>
          </el-form-item>

          <el-form-item label="所属分组">
            <el-tree-select
              v-model="excelImportForm.groupId"
              :data="groupTreeOptions"
              :props="{ value: 'id', label: 'name', children: 'children' }"
              clearable
              check-strictly
              placeholder="请选择默认分组"
            />
          </el-form-item>

          <el-form-item label="下载模板">
            <el-button @click="downloadTemplate">
              <el-icon style="margin-right: 6px;"><Download /></el-icon>
              下载Excel模板
            </el-button>
          </el-form-item>

          <el-form-item label="上传文件">
            <el-upload
              ref="uploadRef"
              class="upload-demo"
              drag
              action="#"
              :auto-upload="false"
              :on-change="handleFileChange"
              :limit="1"
              accept=".xlsx,.xls"
            >
              <el-icon class="el-icon--upload"><UploadFilled /></el-icon>
              <div class="el-upload__text">
                将文件拖到此处，或<em>点击上传</em>
              </div>
              <template #tip>
                <div class="el-upload__tip">
                  只支持 .xlsx 或 .xls 格式的Excel文件
                </div>
              </template>
            </el-upload>
          </el-form-item>

          <el-form-item v-if="uploadedFile" label="已选择文件">
            <div class="file-info">
              <el-icon><Document /></el-icon>
              <span>{{ uploadedFile.name }}</span>
              <el-tag size="small" type="success">{{ ((uploadedFile.size || 0) / 1024).toFixed(2) }} KB</el-tag>
            </div>
          </el-form-item>
        </el-form>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="excelImportVisible = false">取消</el-button>
          <el-button class="black-button" @click="handleExcelImportSubmit" :loading="excelImporting">开始导入</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 云主机导入对话框 -->
    <el-dialog
      v-model="cloudImportVisible"
      title="云主机导入"
      width="70%"
      class="cloud-import-dialog responsive-dialog"
      @close="handleCloudImportClose"
    >
      <el-steps :active="cloudImportStep" align-center style="margin-bottom: 30px;">
        <el-step title="选择云平台" />
        <el-step title="选择主机" />
        <el-step title="确认导入" />
      </el-steps>

      <!-- 步骤1: 选择云平台 -->
      <div v-if="cloudImportStep === 0" class="cloud-step-content">
        <el-form :model="cloudImportForm" label-width="120px">
          <el-form-item label="云平台">
            <el-select v-model="cloudImportForm.accountId" placeholder="请选择云平台账号" filterable>
              <el-option
                v-for="account in enabledCloudAccounts"
                :key="account.id"
                :label="`${account.name} (${account.providerText})`"
                :value="account.id"
              >
                <div style="display: flex; justify-content: space-between; align-items: center;">
                  <span>{{ account.name }}</span>
                  <el-tag size="small" :type="account.provider === 'aliyun' ? 'warning' : 'primary'">
                    {{ account.providerText }}
                  </el-tag>
                </div>
              </el-option>
              <template #footer>
                <el-button text @click="showCloudAccountDialog = true" style="width: 100%">
                  <el-icon><Plus /></el-icon> 新增云平台账号
                </el-button>
              </template>
            </el-select>
          </el-form-item>

          <el-form-item label="区域">
            <el-select v-model="cloudImportForm.region" placeholder="请先选择云平台账号" filterable :loading="loadingCloudRegions">
              <el-option v-for="region in cloudRegions" :key="region.value" :label="region.label" :value="region.value" />
            </el-select>
          </el-form-item>

          <el-form-item label="导入到分组">
            <el-tree-select
              v-model="cloudImportForm.groupId"
              :data="groupTreeOptions"
              :props="{ value: 'id', label: 'name', children: 'children' }"
              clearable
              check-strictly
              placeholder="请选择分组"
            />
          </el-form-item>
        </el-form>

        <el-alert title="提示" type="info" :closable="false">
          <ul style="margin: 8px 0 0 0; padding-left: 20px;">
            <li>请先添加云平台账号（Access Key / Secret Key）</li>
            <li>系统将自动获取该账号下指定区域的ECS实例，并标记为虚拟机</li>
            <li>支持阿里云、腾讯云等主流云厂商</li>
          </ul>
        </el-alert>
      </div>

      <!-- 步骤2: 选择主机 -->
      <div v-if="cloudImportStep === 1" class="cloud-step-content">
        <div class="step-header">
          <span>找到 {{ cloudHostList.length }} 台云主机，请选择要导入的主机</span>
          <el-checkbox v-model="selectAllCloudHosts" @change="handleSelectAllCloudHosts">全选</el-checkbox>
        </div>

        <el-table
          :data="cloudHostList"
          v-loading="loadingCloudHosts"
          @selection-change="handleCloudHostSelectionChange"
          max-height="400"
        >
          <el-table-column type="selection" width="55" />
          <el-table-column label="实例名称" prop="name" min-width="150" />
          <el-table-column label="实例ID" prop="instanceId" min-width="180" />
          <el-table-column label="公网IP" prop="publicIp" min-width="140" />
          <el-table-column label="私网IP" prop="privateIp" min-width="140" />
          <el-table-column label="操作系统" prop="os" min-width="150" show-overflow-tooltip />
          <el-table-column label="状态" width="80">
            <template #default="{ row }">
              <el-tag :type="row.status === 'Running' ? 'success' : 'info'" size="small">
                {{ row.status }}
              </el-tag>
            </template>
          </el-table-column>
        </el-table>

        <el-empty v-if="cloudHostList.length === 0 && !loadingCloudHosts" description="暂无云主机数据" />
      </div>

      <!-- 步骤3: 确认导入 -->
      <div v-if="cloudImportStep === 2" class="cloud-step-content">
        <el-result icon="success" title="准备就绪" sub-title="以下主机将被导入到系统中">
          <template #extra>
            <div class="import-summary">
              <el-descriptions :column="1" border>
                <el-descriptions-item label="云平台账号">{{ selectedCloudAccount?.name }}</el-descriptions-item>
                <el-descriptions-item label="目标分组">{{ selectedCloudGroup?.name }}</el-descriptions-item>
                <el-descriptions-item label="待导入主机">{{ selectedCloudHosts.length }} 台</el-descriptions-item>
              </el-descriptions>

              <div class="host-list-preview">
                <h4>主机列表：</h4>
                <el-tag
                  v-for="host in selectedCloudHosts"
                  :key="host.instanceId"
                  style="margin: 4px;"
                >
                  {{ host.name }}
                </el-tag>
              </div>
            </div>
          </template>
        </el-result>
      </div>

      <template #footer>
        <div class="dialog-footer">
          <el-button v-if="cloudImportStep > 0" @click="cloudImportStep--">上一步</el-button>
          <el-button @click="cloudImportVisible = false">取消</el-button>
          <el-button
            v-if="cloudImportStep === 0"
            class="black-button"
            @click="handleGetCloudHosts"
            :loading="loadingCloudHosts"
          >
            下一步
          </el-button>
          <el-button
            v-if="cloudImportStep === 1"
            class="black-button"
            @click="cloudImportStep++"
            :disabled="selectedCloudHosts.length === 0"
          >
            下一步
          </el-button>
          <el-button
            v-if="cloudImportStep === 2"
            class="black-button"
            @click="handleCloudImportSubmit"
            :loading="cloudImporting"
          >
            开始导入
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 新增云平台账号对话框 -->
    <el-dialog
      v-model="showCloudAccountDialog"
      title="新增云平台账号"
      width="50%"
      class="cloud-account-dialog responsive-dialog"
      @close="handleCloudAccountDialogClose"
    >
      <el-form :model="cloudAccountForm" :rules="cloudAccountRules" ref="cloudAccountFormRef" label-width="120px">
        <el-form-item label="账号名称" prop="name">
          <el-input v-model="cloudAccountForm.name" placeholder="请输入账号名称，如：阿里云生产账号" />
        </el-form-item>

        <el-form-item label="云厂商" prop="provider">
          <el-select v-model="cloudAccountForm.provider" placeholder="请选择云厂商">
            <el-option label="阿里云" value="aliyun" />
            <el-option label="腾讯云" value="tencent" />
            <el-option label="AWS" value="aws" />
            <el-option label="华为云" value="huawei" />
          </el-select>
        </el-form-item>

        <el-form-item label="Access Key" prop="accessKey">
          <el-input v-model="cloudAccountForm.accessKey" placeholder="请输入Access Key ID" />
        </el-form-item>

        <el-form-item label="Secret Key" prop="secretKey">
          <el-input v-model="cloudAccountForm.secretKey" type="password" placeholder="请输入Access Key Secret" show-password />
        </el-form-item>

        <el-form-item label="默认区域">
          <el-input v-model="cloudAccountForm.region" placeholder="如：cn-hangzhou（可选）" />
        </el-form-item>

        <el-form-item label="备注">
          <el-input v-model="cloudAccountForm.description" type="textarea" :rows="2" placeholder="请输入备注信息" />
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="showCloudAccountDialog = false">取消</el-button>
          <el-button class="black-button" @click="handleCloudAccountSubmit" :loading="cloudAccountSubmitting">确定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog
      v-model="agentBootstrapVisible"
      title="Agent 安装命令"
      width="min(720px, calc(100vw - 32px))"
      append-to-body
      destroy-on-close
      @closed="clearAgentBootstrap"
    >
      <div class="agent-bootstrap-content">
        <el-alert
          :title="agentBootstrapData.osType === 'windows'
            ? '在目标 Windows 主机上以管理员身份打开 PowerShell，再执行下方命令。脚本会注册 Agent、写入配置，并安装或更新自动启动的 Windows 服务。'
            : '在目标 Linux 主机上以 root 身份执行下方命令。脚本会注册 Agent、写入配置并启动 Agent 服务。'"
          type="info"
          :closable="false"
        />
        <el-alert
          v-if="agentBootstrapData.registered"
          title="这台主机已经注册 Agent。仅在需要手动重装时执行此命令，执行后会重新注册。"
          type="warning"
          :closable="false"
        />
        <dl class="agent-bootstrap-meta">
          <dt>主机</dt>
          <dd>{{ agentBootstrapData.hostName || '—' }}</dd>
          <dt>命令有效期</dt>
          <dd>{{ agentBootstrapData.expiresAt || '—' }}</dd>
        </dl>
        <textarea
          ref="agentBootstrapCommandInput"
          :value="agentBootstrapData.installCommand"
          aria-label="Agent 安装命令"
          rows="6"
          readonly
          class="agent-bootstrap-command"
        />
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="agentBootstrapVisible = false">关闭</el-button>
          <el-button class="black-button" :disabled="!agentBootstrapData.installCommand" @click="copyAgentBootstrapCommand">复制命令</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog
      v-model="machineIdentityDialogVisible"
      title="人工确认机器形态"
      width="460px"
      class="responsive-dialog"
    >
      <el-alert
        title="人工确认后将锁定判定。后续 Agent、云平台或虚拟化平台若给出不同结论，只会提示冲突，不会自动覆盖。"
        type="warning"
        :closable="false"
        show-icon
      />
      <el-form :model="machineIdentityForm" label-width="92px" class="identity-confirm-form">
        <el-form-item label="主机">
          <span>{{ hostDetail?.name || '-' }}</span>
        </el-form-item>
        <el-form-item label="机器形态">
          <el-radio-group v-model="machineIdentityForm.machineType">
            <el-radio-button label="physical">物理机</el-radio-button>
            <el-radio-button label="virtual">虚拟机</el-radio-button>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="machineIdentityDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="machineIdentitySubmitting" @click="submitMachineIdentityLock">确认并锁定</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 文件浏览器对话框 -->
    <HostFileBrowser
      v-model:visible="fileBrowserVisible"
      :hostId="selectedHostId"
      :hostName="selectedHostName"
      :hostOsType="selectedHostOsType"
    />

    <RunInspectionDialog
      v-model="runInspectionVisible"
      :host="inspectionTargetHost"
      @created="handleInspectionCreated"
    />

    <BatchInspectionDialog
      v-model="batchInspectionVisible"
      :hosts="selectedHosts"
      @created="handleBatchInspectionCreated"
    />

    <BatchProgressDrawer
      v-model="batchProgressVisible"
      :batch-id="currentBatchId"
      @open-report="openInspectionReportById"
      @open-batch="currentBatchId = $event"
    />

    <ReportDetailDrawer
      v-model="inspectionDetailVisible"
      :report-id="currentInspectionReportId"
    />

    <AssetGroupManageDialogs
      ref="groupManageDialogs"
      :groups="groupTree"
      :hypervisors="hostPerspectives.topology.hypervisors"
      :known-tags="knownPerspectiveTags"
      @changed="handleGroupsChanged"
    />

  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from './components/AssetPageHeader.vue'
import HostNetworkAddresses from './components/HostNetworkAddresses.vue'
import { ref, reactive, computed, onMounted, watch, nextTick, onBeforeUnmount } from 'vue'
import { Terminal } from 'xterm'
import { FitAddon } from 'xterm-addon-fit'
import { WebLinksAddon } from 'xterm-addon-web-links'
import 'xterm/css/xterm.css'
import 'xterm/lib/xterm.js'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules, UploadFile, UploadProps } from 'element-plus'
import {
  Plus,
  Edit,
  Delete,
  Monitor,
  Connection,
  Search,
  Refresh,
  RefreshLeft,
  Collection,
  Folder,
  Sort,
  Close,
  MoreFilled,
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  DocumentAdd,
  Upload,
  Cloudy,
  Download,
  Document,
  UploadFilled,
  Platform,
  Cpu,
  Lock,
  DataLine,
  InfoFilled,
  DocumentChecked,
  Tickets,
  DataBoard,
  CopyDocument,
  QuestionFilled,
  Menu,
  Tools,
  Setting
} from '@element-plus/icons-vue'
import HostFileBrowser from './components/HostFileBrowser.vue'
import AgentInventoryPanel from './components/AgentInventoryPanel.vue'
import ProcessAlertRuleQuickCreateDialog from './components/ProcessAlertRuleQuickCreateDialog.vue'
import type { ProcessAlertRow } from './components/processAlertRuleQuickCreate'
import PortAlertRuleQuickCreateDialog from './components/PortAlertRuleQuickCreateDialog.vue'
import type { PortAlertRow } from './components/portAlertRuleQuickCreate'
import HostMetricOverviewCards from './components/HostMetricOverviewCards.vue'
import HostMetricTrendPanel from './components/HostMetricTrendPanel.vue'
import HostDiskProcessCorrelationPanel from './components/HostDiskProcessCorrelationPanel.vue'
import HostMonitoringCapabilityPanel from './components/HostMonitoringCapabilityPanel.vue'
import HostMonitoringEnablementWizard, { type WizardTabMode } from './components/HostMonitoringEnablementWizard.vue'
import CredentialPicker from '@/components/credential/CredentialPicker.vue'
import RunInspectionDialog from './host-inspection/RunInspectionDialog.vue'
import BatchInspectionDialog from './host-inspection/BatchInspectionDialog.vue'
import BatchProgressDrawer from './host-inspection/BatchProgressDrawer.vue'
import ReportDetailDrawer from './host-inspection/ReportDetailDrawer.vue'
import AssetGroupNavigation from './components/AssetGroupNavigation.vue'
import AssetPerspectiveNavigation, {
  type PerspectiveTabKey,
  type SiteSelectionPayload,
  type TopologySelectionPayload
} from './components/AssetPerspectiveNavigation.vue'
import AssetGroupScopeBar from './components/AssetGroupScopeBar.vue'
import AssetGroupManageDialogs from './components/AssetGroupManageDialogs.vue'
import { useAssetGroupNavigation, type AssetGroupSelection } from './useAssetGroupNavigation'
import { reorderGroup, type AssetGroupReorderPayload } from '@/api/assetGroup'
import {
  getHostList,
  getHostPerspectives,
  type HostPerspectives,
  getHostResourceSummaries,
  getHost,
  createHost,
  updateHost,
  deleteHost,
  getCredentials,
  getCloudAccounts,
  createCloudAccount,
  importFromCloud,
  getCloudRegions,
  getCloudInstances,
  collectHostInfo,
  getHostAgentBootstrap,
  getHostMonitoringCapabilities,
  getHostMonitoringRecommendations,
  createDesktopSession,
  batchCollectHostInfo,
  downloadExcelTemplate,
  importFromExcel,
  batchDeleteHosts,
  getHostMetricTrend,
  detectHostMachineIdentity,
  batchDetectHostMachineIdentity,
  getHostMachineIdentityEvents,
  setHostMachineIdentity,
  type HostMachineIdentityEvent
} from '@/api/host'
import { createTerminalConnectionTicket, terminalWebSocketProtocols } from '@/api/terminal'
import {
  applyAgentResourceSummariesInPlace,
  createHostResourceRefreshController,
  type HostResourceRefreshController
} from './hostResourceRefresh'
import { getAgentInventory, listSiteGateways, listSiteGatewayOptions } from '@/api/agent'
import type { SiteGateway, SiteGatewayOption } from '@/api/agent'
import { getHostInspectionReports } from '@/api/hostInspection'
import { createSiteGatewayHost } from '@/api/host'
import { PERMISSION, hasPermission } from '@/utils/permission'
import { usePermissionStore } from '@/stores/permission'
import { useRoute, useRouter } from 'vue-router'
import { getCollectStatusDisplayText } from './assetStatusPresentation'

const permissionStore = usePermissionStore()
const route = useRoute()
const router = useRouter()

const canManageSiteGateways = computed(() => permissionStore.has('asset:site-gateway:manage'))

// 加载状态
const hostLoading = ref(false)
const hostSubmitting = ref(false)
const excelImporting = ref(false)
const cloudImporting = ref(false)
const loadingCloudHosts = ref(false)
const cloudAccountSubmitting = ref(false)

// 视图状态
const activeView = ref('hosts') // 'hosts' | 'terminal'
const activeTerminalHost = ref<any>(null)
const terminalHostList = ref<any[]>([])

const GROUP_PANEL_COLLAPSED_KEY = 'opshub.hosts.groupPanelCollapsed'
const GROUP_PANEL_WIDTH_KEY = 'opshub.hosts.groupPanelWidth'
const GROUP_PANEL_DEFAULT_WIDTH = 276
const GROUP_PANEL_MIN_WIDTH = 240
const GROUP_PANEL_MAX_WIDTH = 420
const HOSTS_LAPTOP_BREAKPOINT = 1600
const COMPACT_TABLE_BREAKPOINT = 1480
const STACKED_TOOLBAR_BREAKPOINT = 1000

const getInitialGroupPanelCollapsed = () => {
  if (typeof window === 'undefined') return false
  const saved = window.localStorage.getItem(GROUP_PANEL_COLLAPSED_KEY)
  if (saved !== null) return saved === 'true'
  return window.innerWidth <= HOSTS_LAPTOP_BREAKPOINT
}

const groupPanelCollapsed = ref(getInitialGroupPanelCollapsed())
const hasGroupPanelPreference = ref(
  typeof window !== 'undefined' && window.localStorage.getItem(GROUP_PANEL_COLLAPSED_KEY) !== null
)
const isCompactTable = ref(true)
const isNarrowTable = ref(true)
const isToolbarStacked = ref(false)
const rightPanelRef = ref<HTMLElement | null>(null)
let rightPanelResizeObserver: ResizeObserver | undefined

const updateTableDensity = () => {
  if (!rightPanelRef.value) return
  isCompactTable.value = rightPanelRef.value.clientWidth < COMPACT_TABLE_BREAKPOINT
  isNarrowTable.value = rightPanelRef.value.clientWidth < 600
  isToolbarStacked.value = rightPanelRef.value.clientWidth < STACKED_TOOLBAR_BREAKPOINT
}

const clampGroupPanelWidth = (value: number) =>
  Math.min(GROUP_PANEL_MAX_WIDTH, Math.max(GROUP_PANEL_MIN_WIDTH, Math.round(value)))

const getInitialGroupPanelWidth = () => {
  if (typeof window === 'undefined') return GROUP_PANEL_DEFAULT_WIDTH
  const saved = Number(window.localStorage.getItem(GROUP_PANEL_WIDTH_KEY))
  if (Number.isFinite(saved) && saved >= GROUP_PANEL_MIN_WIDTH && saved <= GROUP_PANEL_MAX_WIDTH) {
    return clampGroupPanelWidth(saved)
  }
  return GROUP_PANEL_DEFAULT_WIDTH
}

const leftPanelWidth = ref<number>(getInitialGroupPanelWidth())
const isResizingLeftPanel = ref(false)
let leftPanelResizeStartX = 0
let leftPanelResizeStartWidth = GROUP_PANEL_DEFAULT_WIDTH

const leftPanelStyle = computed(() =>
  groupPanelCollapsed.value ? undefined : { width: `${leftPanelWidth.value}px` }
)

const handleLeftPanelResizeMove = (event: MouseEvent) => {
  if (!isResizingLeftPanel.value) return
  leftPanelWidth.value = clampGroupPanelWidth(leftPanelResizeStartWidth + (event.clientX - leftPanelResizeStartX))
}

const stopLeftPanelResize = () => {
  if (!isResizingLeftPanel.value) return
  isResizingLeftPanel.value = false
  if (typeof window !== 'undefined') {
    window.removeEventListener('mousemove', handleLeftPanelResizeMove)
    window.removeEventListener('mouseup', stopLeftPanelResize)
    window.localStorage.setItem(GROUP_PANEL_WIDTH_KEY, String(leftPanelWidth.value))
  }
  if (typeof document !== 'undefined') {
    document.body.style.userSelect = ''
    document.body.style.cursor = ''
  }
  updateTableDensity()
}

const startLeftPanelResize = (event: MouseEvent) => {
  if (groupPanelCollapsed.value) return
  isResizingLeftPanel.value = true
  leftPanelResizeStartX = event.clientX
  leftPanelResizeStartWidth = leftPanelWidth.value
  if (typeof window !== 'undefined') {
    window.addEventListener('mousemove', handleLeftPanelResizeMove)
    window.addEventListener('mouseup', stopLeftPanelResize)
  }
  if (typeof document !== 'undefined') {
    document.body.style.userSelect = 'none'
    document.body.style.cursor = 'col-resize'
  }
}

const resetLeftPanelWidth = () => {
  leftPanelWidth.value = GROUP_PANEL_DEFAULT_WIDTH
  if (typeof window !== 'undefined') {
    window.localStorage.setItem(GROUP_PANEL_WIDTH_KEY, String(GROUP_PANEL_DEFAULT_WIDTH))
  }
  updateTableDensity()
}

const toggleGroupPanel = async () => {
  groupPanelCollapsed.value = !groupPanelCollapsed.value
  hasGroupPanelPreference.value = true
  window.localStorage.setItem(GROUP_PANEL_COLLAPSED_KEY, String(groupPanelCollapsed.value))
  await nextTick()
  updateTableDensity()
}

const syncHostsLayoutWithViewport = () => {
  if (!hasGroupPanelPreference.value) {
    groupPanelCollapsed.value = window.innerWidth <= HOSTS_LAPTOP_BREAKPOINT
  }
  if (!rightPanelResizeObserver) updateTableDensity()
}

// 终端相关
const terminalRef = ref<HTMLElement | null>(null)
const terminal = ref<Terminal | null>(null)
const fitAddon = ref<FitAddon | null>(null)
const ws = ref<WebSocket | null>(null)

// 对话框状态
const directImportVisible = ref(false)
const excelImportVisible = ref(false)
const cloudImportVisible = ref(false)
const showCloudAccountDialog = ref(false)
const fileBrowserVisible = ref(false)
const agentBootstrapVisible = ref(false)
const runInspectionVisible = ref(false)
const batchInspectionVisible = ref(false)
const batchProgressVisible = ref(false)
const inspectionDetailVisible = ref(false)
const inspectionTargetHost = ref<any>(null)
const currentBatchId = ref(0)
const currentInspectionReportId = ref(0)
const latestHostInspection = ref<any>(null)
const runningInspectionByHost = ref<Map<number, any>>(new Map())
const selectedHostId = ref(0)
const selectedHostName = ref('')
const selectedHostOsType = ref('linux')

// 主机详情
const showHostDetailDialog = ref(false)
const hostDetail = ref<any>(null)
const hostDetailLoading = ref(false)
const hostInventoryLoading = ref(false)
const hostMetricTrendLoading = ref(false)
const hostMonitoringCapabilityLoading = ref(false)
const hostMonitoringRecommendationsLoading = ref(false)
const hostMonitoringWizardVisible = ref(false)
const machineIdentityDialogVisible = ref(false)
const machineIdentitySubmitting = ref(false)
const machineIdentityDetecting = ref(false)
const machineIdentityHistoryLoading = ref(false)
const machineIdentityEvents = ref<HostMachineIdentityEvent[]>([])
const machineIdentityForm = reactive<{ machineType: 'physical' | 'virtual' }>({ machineType: 'physical' })
const processAlertDialogVisible = ref(false)
const selectedProcessAlertRow = ref<ProcessAlertRow | null>(null)
const portAlertDialogVisible = ref(false)
const selectedPortAlertRow = ref<PortAlertRow | null>(null)
const hostMetricTrendRange = ref<'1h' | '24h' | '7d' | '15d' | '30d'>('1h')
const openingHostDetailFromQuery = ref(false)
const openingHostEditFromQuery = ref(false)

const createEmptyHostInventory = () => ({
  hostId: 0,
  privateIps: [] as string[],
  publicIps: [] as string[],
  publicIpHistory: [] as any[],
  disks: [] as any[],
  topProcesses: [] as any[],
  topIoProcesses: [] as any[],
  listeningPorts: [] as any[],
  watchResults: [] as any[],
  configSummary: {} as Record<string, any>,
  collectedAt: ''
})

const hostInventory = reactive(createEmptyHostInventory())

const createEmptyHostMetricTrend = () => ({
  hostId: 0,
  osType: '',
  range: '1h' as '1h' | '24h' | '7d' | '15d' | '30d',
  stepSeconds: 0,
  start: '',
  end: '',
  points: [] as any[],
  diskPressureDevices: [] as any[],
  windowsDiskDevices: [] as any[],
  diskProcessCorrelations: [] as any[]
})

const hostMetricTrend = ref(createEmptyHostMetricTrend())
const hostMonitoringCapability = ref<any>(null)
const hostMonitoringRecommendations = ref<any[]>([])

// 表单引用
const hostFormRef = ref<FormInstance>()
const cloudAccountFormRef = ref<FormInstance>()
const groupTreeRef = ref()
const groupManageDialogs = ref<InstanceType<typeof AssetGroupManageDialogs> | null>(null)
const uploadRef = ref()

// 分组树数据
const filteredGroupTree = ref<any[]>([])
const groupSearchKeyword = ref('')
const isExpandAll = ref(false)
const assetGroupNavigation = ref<InstanceType<typeof AssetPerspectiveNavigation>>()
const {
  navigation, groupLoading, groupTree, selection, onlyGroup, selectedGroup, scopeLabel,
  groupParams, selectGroup, loadGroupTree
} = useAssetGroupNavigation()

const perspectiveTab = ref<PerspectiveTabKey>('groups')
const perspectivesLoading = ref(false)
const hostPerspectives = ref<HostPerspectives>({
  topology: {
    totalHosts: 0,
    hypervisorCount: 0,
    boundVmCount: 0,
    unboundVmCount: 0,
    standalonePhysicalCount: 0,
    hypervisors: []
  },
  sites: {
    directHostCount: 0,
    gateways: []
  },
  tags: {
    taggedHostCount: 0,
    untaggedHostCount: 0,
    items: []
  }
})

const loadHostPerspectives = async () => {
  perspectivesLoading.value = true
  try {
    const data = await getHostPerspectives()
    if (data && data.topology && data.sites && data.tags) {
      hostPerspectives.value = data
    }
  } catch {
  } finally {
    perspectivesLoading.value = false
  }
}

const knownPerspectiveTags = computed(() =>
  hostPerspectives.value.tags.items.map(item => item.tag)
)

// 主机列表数据
const hostList = ref<any[]>([])
let hostResourceRefreshController: HostResourceRefreshController | undefined
const hostPermissions = computed(() => new Map<number, number>(hostList.value.map(host => [host.id, host.userPermissions ?? 0])))
const userHasEditPermission = computed(() => permissionStore.has('asset:host:manage-all') ||
  hostList.value.some(host => hasPermission(host.userPermissions ?? 0, PERMISSION.EDIT)))
const credentialList = ref<any[]>([])
const cloudAccountList = ref<any[]>([])
const siteGatewayOptions = ref<SiteGatewayOption[]>([])

const loadSiteGatewayOptions = async () => {
  try {
    const res = await listSiteGatewayOptions()
    siteGatewayOptions.value = Array.isArray(res) ? res : []
  } catch {
    siteGatewayOptions.value = []
  }
}

// 搜索表单
const searchForm = reactive({
  keyword: '',
  status: undefined as number | undefined,
  machineType: '',
  osType: '',
  sourceType: '',
  siteGatewayId: undefined as number | undefined,
  siteScope: '',
  hostRole: '',
  parentHostId: undefined as number | undefined,
  parentScope: '',
  tag: ''
})

const activeLensKey = computed(() => {
  if (perspectiveTab.value === 'topology') {
    if (searchForm.parentHostId) return `topology:hv:${searchForm.parentHostId}`
    if (searchForm.hostRole === 'hypervisor') return 'topology:hypervisors'
    if (searchForm.parentScope === 'standalone_physical') return 'topology:standalone_physical'
    if (searchForm.parentScope === 'unbound_vm') return 'topology:unbound_vm'
    return 'topology:all'
  }
  if (perspectiveTab.value === 'sites') {
    if (searchForm.siteGatewayId) return `sites:gw:${searchForm.siteGatewayId}`
    if (searchForm.siteScope === 'direct') return 'sites:direct'
    return 'sites:all'
  }
  if (perspectiveTab.value === 'tags') {
    if (searchForm.tag) return `tags:${searchForm.tag}`
    return 'tags:all'
  }
  return `groups:${selection.value}`
})

const activeHypervisorInfo = computed(() => {
  if (!searchForm.parentHostId) return null
  return hostPerspectives.value.topology.hypervisors.find(hv => hv.id === searchForm.parentHostId) || null
})

const perspectiveBanner = computed(() => {
  if (searchForm.parentHostId) {
    const hv = activeHypervisorInfo.value
    return {
      badge: hv?.hypervisorTypeText || '宿主机',
      title: hv ? `${hv.name} (${hv.ip})` : `宿主机 #${searchForm.parentHostId}`,
      meta: hv?.groupName ? `所在机柜/分组：${hv.groupName} · 在线虚机 ${hv.onlineVmCount}/${hv.vmCount}` : '承载下属虚拟机'
    }
  }
  if (searchForm.hostRole === 'hypervisor') {
    return { badge: '虚拟化拓扑', title: '全部虚拟化宿主机 (ESXi / PVE / KVM)', meta: '物理母机台账' }
  }
  if (searchForm.parentScope === 'standalone_physical') {
    return { badge: '物理拓扑', title: '独立物理机', meta: '非虚拟化宿主机的物理服务器' }
  }
  if (searchForm.parentScope === 'unbound_vm') {
    return { badge: '待梳理虚机', title: '未绑定所属母机的虚拟机', meta: '可勾选后点击「绑定母机」建立承载拓扑' }
  }
  if (searchForm.siteScope === 'direct') {
    return { badge: '接入域', title: '中心直连主机', meta: '直接连通 OpsCenter，不经异地站点网关转发' }
  }
  if (searchForm.siteGatewayId) {
    const gw = hostPerspectives.value.sites.gateways.find(g => g.id === searchForm.siteGatewayId)
    return {
      badge: gw?.online ? '站点在线' : '异地站点',
      title: gw ? gw.name : `站点网关 #${searchForm.siteGatewayId}`,
      meta: gw?.defaultGroupName ? `默认归属分组：${gw.defaultGroupName}` : (gw?.url || '')
    }
  }
  if (searchForm.tag) {
    return {
      badge: '标签视角',
      title: searchForm.tag === '__untagged__' ? '未打标签主机' : `#${searchForm.tag}`,
      meta: searchForm.tag === '__untagged__' ? '建议用标签标记中间件、devops、考试环境等横向用途' : '跨机柜/跨站点横向标签聚合'
    }
  }
  return null
})

function resetLensFieldsOnly() {
  searchForm.siteScope = ''
  searchForm.hostRole = ''
  searchForm.parentHostId = undefined
  searchForm.parentScope = ''
  searchForm.tag = ''
}

function handlePerspectiveGroupSelect(nextSelection: AssetGroupSelection) {
  resetLensFieldsOnly()
  searchForm.siteGatewayId = undefined
  selectGroup(nextSelection)
}

function handleSelectTopologyLens(payload: TopologySelectionPayload) {
  resetLensFieldsOnly()
  searchForm.siteGatewayId = undefined
  if (selection.value !== 'all') {
    selection.value = 'all'
    onlyGroup.value = false
  }
  if (payload.kind === 'hypervisors') {
    searchForm.hostRole = 'hypervisor'
  } else if (payload.kind === 'standalone_physical') {
    searchForm.parentScope = 'standalone_physical'
  } else if (payload.kind === 'unbound_vm') {
    searchForm.parentScope = 'unbound_vm'
  } else if (payload.kind === 'hypervisor') {
    searchForm.parentHostId = payload.hypervisor.id
  }
  handleSearch()
}

function handleSelectSiteLens(payload: SiteSelectionPayload) {
  resetLensFieldsOnly()
  if (selection.value !== 'all') {
    selection.value = 'all'
    onlyGroup.value = false
  }
  if (payload.kind === 'direct') {
    searchForm.siteGatewayId = undefined
    searchForm.siteScope = 'direct'
  } else if (payload.kind === 'gateway') {
    searchForm.siteGatewayId = payload.gateway.id
  } else {
    searchForm.siteGatewayId = undefined
  }
  handleSearch()
}

function handleSelectTagLens(tag: string) {
  resetLensFieldsOnly()
  searchForm.siteGatewayId = undefined
  if (selection.value !== 'all') {
    selection.value = 'all'
    onlyGroup.value = false
  }
  searchForm.tag = tag
  handleSearch()
}

function clearPerspectiveFilters() {
  resetLensFieldsOnly()
  searchForm.siteGatewayId = undefined
  handleSearch()
}

function focusHypervisorById(hypervisorId?: number) {
  if (!hypervisorId) return
  perspectiveTab.value = 'topology'
  resetLensFieldsOnly()
  searchForm.siteGatewayId = undefined
  if (selection.value !== 'all') {
    selection.value = 'all'
    onlyGroup.value = false
  }
  searchForm.parentHostId = hypervisorId
  handleSearch()
}

function focusHypervisorChildren(row: any) {
  if (!row?.id) return
  focusHypervisorById(Number(row.id))
}

function formatParentHostTooltip(row: any): string {
  const parts = [`所属宿主机：${row.parentHostName || row.parentHostIp || '#' + row.parentHostId}`]
  if (row.parentHostIp && row.parentHostName && row.parentHostName !== row.parentHostIp) {
    parts.push(`管理 IP：${row.parentHostIp}`)
  }
  if (row.parentGroupName) {
    parts.push(`所在分组：${row.parentGroupName}`)
  }
  parts.push('点击筛选同母机下的全部虚拟机')
  return parts.join(' · ')
}

async function openHypervisorDetailById(hypervisorId: number) {
  try {
    const detail = await getHost(hypervisorId)
    if (detail) {
      await handleShowHostDetail(detail)
    }
  } catch {
    ElMessage.warning('无法读取该宿主机详情')
  }
}

const hostMachineTypeFacets = reactive({
  all: 0,
  physical: 0,
  virtual: 0,
  linux: 0,
  windows: 0,
  unknown: 0
})

const activeHostFilter = computed(() => searchForm.osType || searchForm.machineType)

const hostFilterOptions = computed(() => [
  { label: '全部', value: '', count: hostMachineTypeFacets.all },
  { label: '物理机', value: 'physical', count: hostMachineTypeFacets.physical },
  { label: '虚拟机', value: 'virtual', count: hostMachineTypeFacets.virtual },
  { label: 'Linux', value: 'linux', count: hostMachineTypeFacets.linux },
  { label: 'Windows', value: 'windows', count: hostMachineTypeFacets.windows },
  { label: '待识别', value: 'unknown', count: hostMachineTypeFacets.unknown }
])

// 主机分页
const hostPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// 树形组件配置
const treeProps = {
  children: 'children',
  label: 'name',
  value: 'id'
}

// 主机表单
const hostForm = reactive({
  id: 0,
  agentSiteGatewayId: 0,
  name: '',
  groupId: null as number | null,
  type: 'self',
  machineType: 'unknown',
  hostRole: 'standard' as 'standard' | 'hypervisor',
  hypervisorType: 'esxi',
  parentHostId: null as number | null,
  cloudProvider: '',
  cloudInstanceId: '',
  cloudAccountId: null as number | null,
  osType: 'linux',
  sshUser: 'root',
  ip: '',
  port: 22,
  credentialId: null as number | null,
  collectionMode: 'ssh',
  winrmPort: 5985,
  winrmCredentialId: null as number | null,
  sshAccessEnabled: true,
  desktopEnabled: false,
  desktopProtocol: 'rdp',
  desktopPort: 3389,
  desktopCredentialId: null as number | null,
  desktopSecurity: 'nla',
  desktopIgnoreCert: true,
  tags: '',
  description: '',
  agentId: '',
  agentVersion: '',
  agentLastHeartbeatAt: '',
  agentHeartbeatStatus: '',
  agentLastError: ''
})

const selectableSiteGateways = ref<SiteGateway[]>([])
function selectHostSiteGateway(siteId: number) {
  if (siteId) {
    hostForm.collectionMode = 'agent'
    const matched = selectableSiteGateways.value.find(g => g.id === siteId)
      || siteGatewayOptions.value.find(g => g.id === siteId)
    if (!hostForm.groupId && matched?.defaultGroupId) {
      hostForm.groupId = matched.defaultGroupId
    }
  }
}

const availableFormHypervisors = computed(() =>
  hostPerspectives.value.topology.hypervisors.filter(hv => hv.id !== hostForm.id)
)

function handleHostRoleChange(role: string) {
  if (role === 'hypervisor') {
    hostForm.machineType = 'physical'
    hostForm.parentHostId = null
    if (!hostForm.hypervisorType) hostForm.hypervisorType = 'esxi'
    if (!hostForm.id && hostForm.osType === 'linux' && !hostForm.credentialId) {
      hostForm.collectionMode = 'none'
    }
  }
}

function handleParentHostChange(parentId: number | null | undefined) {
  if (parentId && hostForm.machineType === 'unknown') {
    hostForm.machineType = 'virtual'
  }
}

const showSSHSettings = computed(() => hostForm.osType !== 'windows' || hostForm.collectionMode === 'ssh'
  || hostForm.sshAccessEnabled || !!hostForm.credentialId)

const agentHeartbeatLabel = computed(() => {
  if (!hostForm.agentId) return { type: 'info' as const, text: '未注册' }
  if (hostForm.agentHeartbeatStatus === 'fresh') return { type: 'success' as const, text: '心跳正常' }
  if (hostForm.agentHeartbeatStatus === 'stale') return { type: 'danger' as const, text: '心跳超时' }
  return { type: 'info' as const, text: '未上报' }
})

const HOST_TAG_MAX_COUNT = 10
const HOST_TAG_MAX_LENGTH = 32
const HOST_TAG_OPTION_LIMIT = 100
const hostTagValues = ref<string[]>([])

const normalizeHostTags = (raw: unknown, maxCount = HOST_TAG_MAX_COUNT): string[] => {
  const values = Array.isArray(raw) ? raw : (typeof raw === 'string' ? [raw] : [])
  const tags: string[] = []
  const seen = new Set<string>()

  for (const item of values) {
    const parts = String(item)
      .split(/[,，;；\s]+/)
      .map(part => part.trim())
      .filter(Boolean)

    for (const part of parts) {
      const tag = Array.from(part).slice(0, HOST_TAG_MAX_LENGTH).join('')
      const key = tag.toLowerCase()
      if (seen.has(key)) continue
      seen.add(key)
      tags.push(tag)
      if (tags.length >= maxCount) {
        return tags
      }
    }
  }

  return tags
}

const serializeHostTags = (raw: unknown): string => normalizeHostTags(raw).join(',')

const setHostTagValues = (raw: unknown) => {
  hostTagValues.value = normalizeHostTags(raw)
  hostForm.tags = serializeHostTags(hostTagValues.value)
}

const handleHostTagsChange = () => {
  setHostTagValues(hostTagValues.value)
}

const getRowHostTags = (row: any): string[] => {
  return normalizeHostTags(row?.tags, HOST_TAG_OPTION_LIMIT)
}

const hostTagOptions = computed(() => {
  const values: string[] = []
  for (const host of hostList.value) {
    values.push(...normalizeHostTags(host.tags, HOST_TAG_OPTION_LIMIT))
  }
  values.push(...hostTagValues.value)
  return normalizeHostTags(values, HOST_TAG_OPTION_LIMIT)
})

const handleHostTagClick = (tag: string) => {
  perspectiveTab.value = 'tags'
  handleSelectTagLens(tag)
}

const buildHostPayload = () => {
  const tags = serializeHostTags(hostTagValues.value)
  hostForm.tags = tags
  const windows = hostForm.osType === 'windows'
  const isHypervisor = hostForm.hostRole === 'hypervisor'
  return {
    ...hostForm,
    hostRole: isHypervisor ? 'hypervisor' : 'standard',
    hypervisorType: isHypervisor ? (hostForm.hypervisorType || 'esxi') : '',
    parentHostId: isHypervisor ? 0 : (hostForm.parentHostId || 0),
    winrmPort: windows ? hostForm.winrmPort : undefined,
    winrmCredentialId: windows ? hostForm.winrmCredentialId || 0 : undefined,
    desktopEnabled: windows && hostForm.desktopEnabled,
    tags
  }
}

const agentBootstrapLoading = ref(false)
const agentBootstrapCommandInput = ref<HTMLTextAreaElement>()
const agentBootstrapData = reactive({
  hostName: '',
  installCommand: '',
  expiresAt: '',
  osType: '',
  registered: false
})

// 云平台账号表单
const cloudAccountForm = reactive({
  name: '',
  provider: 'aliyun',
  accessKey: '',
  secretKey: '',
  region: '',
  description: '',
  status: 1
})

// Excel导入表单
const excelImportForm = reactive({
  type: 'self',
  machineType: 'unknown',
  groupId: null as number | null
})
const uploadedFile = ref<UploadFile | null>(null)

// 云主机导入
const cloudImportStep = ref(0)
const cloudImportForm = reactive({
  accountId: null as number | null,
  region: '',
  groupId: null as number | null
})
const cloudHostList = ref<any[]>([])
const selectedCloudHosts = ref<any[]>([])
const selectAllCloudHosts = ref(false)
const cloudRegions = ref<any[]>([])
const loadingCloudRegions = ref(false)

// 主机批量选择
const selectedHosts = ref<any[]>([])

const selectedCloudAccount = ref<any>(null)
const selectedCloudGroup = ref<any>(null)

// 表单验证规则
const hostRules: FormRules = {
  name: [{ required: true, message: '请输入主机名称', trigger: 'blur' }],
  type: [{ required: true, message: '请选择资源来源', trigger: 'change' }],
  machineType: [{ required: true, message: '请选择资源形态', trigger: 'change' }],
  osType: [{ required: true, message: '请选择操作系统', trigger: 'change' }],
  ip: [{ required: true, message: '请输入IP地址', trigger: 'blur' }]
}

const cloudAccountRules: FormRules = {
  name: [{ required: true, message: '请输入账号名称', trigger: 'blur' }],
  provider: [{ required: true, message: '请选择云厂商', trigger: 'change' }],
  accessKey: [{ required: true, message: '请输入Access Key', trigger: 'blur' }],
  secretKey: [{ required: true, message: '请输入Secret Key', trigger: 'blur' }]
}

// 分组树选项（用于表单中的选择器）
const groupTreeOptions = computed(() => {
  return buildTreeOptions(groupTree.value)
})

const getCollectStatusTagType = (status?: string) => {
  switch (status) {
    case 'online':
      return 'success'
    case 'offline':
      return 'danger'
    case 'not_configured':
      return 'warning'
    default:
      return 'info'
  }
}

const getAgentCollectStatusTitle = (host: any): string | undefined => {
  if (host?.selfGateway) {
    const { name, lastReportAt } = host.selfGateway
    return lastReportAt ? `${name} · 最近本机上报 ${lastReportAt}` : `${name} · 等待本机上报`
  }
  if (host?.managementMode !== 'agent') {
    return undefined
  }

  const statusText = getCollectStatusDisplayText(host.collectStatus)
  if (host.agentLastReportAt) {
    return `Agent 最后上报：${host.agentLastReportAt}；${statusText}`
  }
  if (host.agentLastHeartbeatAt) {
    return `Agent 最后心跳：${host.agentLastHeartbeatAt}；${statusText}`
  }
  return `Agent 未上报；${statusText}`
}

const isHostResourceRefreshVisible = (): boolean =>
  typeof document === 'undefined' || document.visibilityState === 'visible'

const stopHostResourceRefresh = (): void => {
  hostResourceRefreshController?.stop()
  hostResourceRefreshController = undefined
}

const startHostResourceRefresh = (): void => {
  stopHostResourceRefresh()
  if (!isHostResourceRefreshVisible()) {
    return
  }

  const controller = createHostResourceRefreshController({
    getRows: () => hostList.value,
    fetchSummaries: async (ids, signal) => {
      const response = await getHostResourceSummaries(ids, signal)
      return response.list || []
    },
    applySummaries: (summaries) => {
      applyAgentResourceSummariesInPlace(hostList.value, summaries)
    },
    isVisible: isHostResourceRefreshVisible
  })
  hostResourceRefreshController = controller
  controller.start()
}

const handleHostResourceRefreshVisibilityChange = (): void => {
  if (!isHostResourceRefreshVisible()) {
    stopHostResourceRefresh()
    return
  }
  startHostResourceRefresh()
}

const getManagementModeText = (mode?: string) => {
  switch (mode) {
    case 'agent':
      return 'Agent'
    case 'winrm':
      return 'WinRM'
    case 'none':
      return '不采集'
    default:
      return 'SSH'
  }
}

const getManagementModeTagType = (mode?: string) => {
  switch (mode) {
    case 'agent':
      return 'success'
    case 'winrm':
      return 'warning'
    case 'none':
      return 'info'
    default:
      return 'primary'
  }
}

const getOSTypeText = (osType?: string) => {
  return osType === 'windows' ? 'Windows' : 'Linux'
}

const getOSTypeTagType = (osType?: string) => {
  return osType === 'windows' ? 'warning' : 'success'
}

const isSSHCapableHost = (host: any) => {
  return host?.sshAccessEnabled ?? (host?.osType !== 'windows' || host?.managementMode === 'ssh')
}

const canUseFileManager = (host: any) => {
  return host?.osType !== 'windows' || (host?.agentHeartbeatStatus
    ? host.agentHeartbeatStatus === 'fresh'
    : host?.managementMode === 'agent' && host?.collectStatus === 'online')
}

const resetHostInventory = () => {
  Object.assign(hostInventory, createEmptyHostInventory())
}

const resetHostMetricTrend = () => {
  hostMetricTrend.value = createEmptyHostMetricTrend()
}

const resetHostMonitoringCapability = () => {
  hostMonitoringCapability.value = null
}

const resetHostMonitoringRecommendations = () => {
  hostMonitoringRecommendations.value = []
  hostMonitoringWizardVisible.value = false
}

const applyHostInventory = (data: any, hostId: number) => {
  hostInventory.hostId = data.hostId || hostId
  hostInventory.privateIps = data.privateIps || []
  hostInventory.publicIps = data.publicIps || []
  hostInventory.publicIpHistory = data.publicIpHistory || []
  hostInventory.disks = data.disks || []
  hostInventory.topProcesses = data.topProcesses || []
  hostInventory.topIoProcesses = data.topIoProcesses || []
  hostInventory.listeningPorts = data.listeningPorts || []
  hostInventory.watchResults = data.watchResults || []
  hostInventory.configSummary = data.configSummary || {}
  hostInventory.collectedAt = data.collectedAt || ''
}

const isActiveHostDetailRequest = (hostId: number) => {
  return Boolean(showHostDetailDialog.value && Number(hostDetail.value?.id || 0) === Number(hostId || 0))
}

const loadHostInventory = async (hostId: number) => {
  hostInventoryLoading.value = true
  try {
    const data = await getAgentInventory(hostId)
    if (isActiveHostDetailRequest(hostId)) {
      applyHostInventory(data, hostId)
    }
  } catch (error: any) {
    if (isActiveHostDetailRequest(hostId)) {
      resetHostInventory()
      ElMessage.warning(error.message || '获取 Agent 采集详情失败')
    }
  } finally {
    if (isActiveHostDetailRequest(hostId)) {
      hostInventoryLoading.value = false
    }
  }
}

const loadHostMetricTrend = async (hostId: number, range: '1h' | '24h' | '7d' | '15d' | '30d' = hostMetricTrendRange.value) => {
  hostMetricTrendLoading.value = true
  try {
    const data = await getHostMetricTrend(hostId, { range })
    hostMetricTrend.value = {
      hostId: data.hostId || hostId,
      osType: data.osType || '',
      range: data.range || range,
      stepSeconds: data.stepSeconds || 0,
      start: data.start || '',
      end: data.end || '',
      points: data.points || [],
      diskPressureDevices: data.diskPressureDevices || [],
      windowsDiskDevices: data.windowsDiskDevices || [],
      diskProcessCorrelations: data.diskProcessCorrelations || []
    }
  } catch (error: any) {
    resetHostMetricTrend()
    ElMessage.warning(error.message || '获取主机趋势失败')
  } finally {
    hostMetricTrendLoading.value = false
  }
}

const loadHostMonitoringCapability = async (hostId: number) => {
  hostMonitoringCapabilityLoading.value = true
  try {
    const data = await getHostMonitoringCapabilities(hostId)
    if (isActiveHostDetailRequest(hostId)) {
      hostMonitoringCapability.value = data
    }
  } catch (error: any) {
    if (isActiveHostDetailRequest(hostId)) {
      resetHostMonitoringCapability()
      ElMessage.warning(error.message || '获取监控能力自检失败')
    }
  } finally {
    if (isActiveHostDetailRequest(hostId)) {
      hostMonitoringCapabilityLoading.value = false
    }
  }
}

const loadHostMonitoringRecommendations = async (hostId: number) => {
  hostMonitoringRecommendationsLoading.value = true
  try {
    const data = await getHostMonitoringRecommendations(hostId)
    if (isActiveHostDetailRequest(hostId)) {
      hostMonitoringRecommendations.value = data
    }
  } catch (error: any) {
    if (isActiveHostDetailRequest(hostId)) {
      resetHostMonitoringRecommendations()
      ElMessage.warning(error.message || '获取监控启用建议失败')
    }
  } finally {
    if (isActiveHostDetailRequest(hostId)) {
      hostMonitoringRecommendationsLoading.value = false
    }
  }
}

const hostWizardInitialTab = ref<WizardTabMode>('recommendations')
const hostWizardInitialGuardKind = ref<'port' | 'process'>('port')

const openMonitoringEnablementWizard = async (
  tab: WizardTabMode = 'recommendations',
  guardKind: 'port' | 'process' = 'port'
) => {
  if (!hostDetail.value?.id) return
  hostWizardInitialTab.value = tab
  hostWizardInitialGuardKind.value = guardKind
  hostMonitoringWizardVisible.value = true
  if (hostMonitoringRecommendations.value.length === 0) {
    await loadHostMonitoringRecommendations(hostDetail.value.id)
  }
}

const handleMonitoringRulesCreated = async () => {
  if (!hostDetail.value?.id) return
  await Promise.all([
    loadHostMonitoringRecommendations(hostDetail.value.id),
    loadHostMonitoringCapability(hostDetail.value.id)
  ])
}

const openProcessAlertQuickCreate = (row: ProcessAlertRow) => {
  selectedProcessAlertRow.value = row
  processAlertDialogVisible.value = true
}

const handleProcessAlertRulesCreated = async () => {
  const hostId = Number(hostDetail.value?.id || 0)
  if (!hostId) return
  await Promise.all([
    loadHostInventory(hostId),
    loadHostMonitoringCapability(hostId),
    loadHostMonitoringRecommendations(hostId)
  ])
}

const openPortAlertQuickCreate = (row: PortAlertRow) => {
  selectedPortAlertRow.value = row
  portAlertDialogVisible.value = true
}

const handlePortAlertRulesCreated = async () => {
  const hostId = Number(hostDetail.value?.id || 0)
  if (!hostId) return
  await Promise.all([
    loadHostInventory(hostId),
    loadHostMonitoringCapability(hostId),
    loadHostMonitoringRecommendations(hostId)
  ])
}

// 构建树形选项
const buildTreeOptions = (nodes: any[]): any[] => {
  return nodes.map(node => ({
    id: node.id,
    name: node.name,
    children: node.children ? buildTreeOptions(node.children) : undefined
  }))
}

// 过滤分组树
const filterGroupTree = () => {
  if (!groupSearchKeyword.value) {
    filteredGroupTree.value = groupTree.value
    return
  }
  filteredGroupTree.value = searchTreeNodes(groupTree.value, groupSearchKeyword.value)
}

// 递归搜索树节点
const searchTreeNodes = (nodes: any[], keyword: string): any[] => {
  const result: any[] = []
  for (const node of nodes) {
    const matchName = node.name?.toLowerCase().includes(keyword.toLowerCase())
    let filteredChildren: any[] = []
    if (node.children && node.children.length > 0) {
      filteredChildren = searchTreeNodes(node.children, keyword)
    }
    if (matchName || filteredChildren.length > 0) {
      result.push({
        ...node,
        children: filteredChildren.length > 0 ? filteredChildren : node.children
      })
    }
  }
  return result
}

// 展开/折叠全部
const toggleExpandAll = () => {
  isExpandAll.value = !isExpandAll.value
  if (activeView.value === 'hosts') {
    assetGroupNavigation.value?.setExpanded(isExpandAll.value)
    return
  }
  const allNodeKeys = getAllNodeKeys(filteredGroupTree.value)
  if (isExpandAll.value) {
    allNodeKeys.forEach(key => groupTreeRef.value?.store.nodesMap[key]?.expand())
  } else {
    allNodeKeys.forEach(key => groupTreeRef.value?.store.nodesMap[key]?.collapse())
  }
}

// 获取所有节点key
const getAllNodeKeys = (nodes: any[]): any[] => {
  const keys: any[] = []
  const traverse = (nodeList: any[]) => {
    nodeList.forEach(node => {
      keys.push(node.id)
      if (node.children && node.children.length > 0) {
        traverse(node.children)
      }
    })
  }
  traverse(nodes)
  return keys
}

watch([selection, onlyGroup], () => {
  if (activeView.value === 'terminal') {
    loadTerminalHostList()
    return
  }
  hostPagination.page = 1
  loadHostList()
})

const clearGroupSelection = () => {
  if (selection.value === 'all') {
    hostPagination.page = 1
    loadHostList()
  } else {
    selectGroup('all')
  }
}

// 获取状态颜色
const getStatusColor = (status: number) => {
  switch (status) {
    case 1: return '#67c23a'
    case 0: return '#909399'
    default: return '#c0c4cc'
  }
}

// 获取状态类型
const getStatusType = (status: number) => {
  switch (status) {
    case 1: return 'success'
    case 0: return 'info'
    default: return ''
  }
}

type HostMachineType = 'physical' | 'virtual' | 'unknown'

const getHostMachineType = (host: any): HostMachineType => {
  if (host?.machineType === 'physical' || host?.machineType === 'virtual') {
    return host.machineType
  }
  return 'unknown'
}

const getHostMachineTypeText = (host: any) => {
  if (host?.machineTypeText) return host.machineTypeText
  switch (getHostMachineType(host)) {
    case 'physical': return '物理机'
    case 'virtual': return '虚拟机'
    default: return '待识别'
  }
}

const getHostSourceText = (host: any) => {
  if (host?.type === 'cloud') {
    return host.cloudProviderText || '云平台'
  }
  return '自建'
}

const getMachineIdentityTooltip = (host: any) => {
  const parts = [host?.machineTypeSourceText || '尚未识别']
  if (host?.machineTypeConfidence) parts.push(`可信度 ${host.machineTypeConfidence}%`)
  if (host?.machineTypeLocked) parts.push('人工锁定')
  if (host?.machineTypeConflict) parts.push(host.machineTypeConflictMessage || '存在冲突')
  return parts.join(' · ')
}

const formatIdentityEvidence = (evidence: Record<string, any> | undefined) => {
  if (!evidence || typeof evidence !== 'object') return ''
  const details = (evidence.details && typeof evidence.details === 'object') ? evidence.details : evidence
  const parts: string[] = []
  if (details.reason) parts.push(String(details.reason))
  if (details.provider) parts.push(`平台 ${details.provider}`)
  if (details.instanceType) parts.push(`规格 ${details.instanceType}`)
  if (details.role === 'guest') parts.push('虚拟化 Guest')
  if (details.role === 'hypervisor_host') parts.push('虚拟化宿主节点')
  if (details.managementIp) parts.push(`管理 IP ${details.managementIp}`)
  if (Array.isArray(details.signals)) {
    const signals = details.signals
      .slice(0, 3)
      .map((item: any) => `${item.key || 'signal'}=${item.value || '-'}`)
    parts.push(...signals)
  }
  return parts.filter(Boolean).join(' · ')
}

const formatCurrentIdentityEvidence = (host: any) => formatIdentityEvidence(host?.machineTypeEvidence)

const refreshHostsAndGroups = async () => {
  const previousSelection = selection.value
  await Promise.all([loadGroupTree(), loadHostPerspectives(), loadSiteGatewayOptions()])
  if (selection.value === previousSelection) await loadHostList()
}

const handleGroupsChanged = async (payload?: { select?: AssetGroupSelection; selectHypervisorId?: number }) => {
  const previousSelection = selection.value
  await Promise.all([loadGroupTree(), loadHostPerspectives()])
  if (payload?.selectHypervisorId) {
    focusHypervisorById(payload.selectHypervisorId)
    return
  }
  if (payload?.select !== undefined && payload.select !== selection.value) {
    selectGroup(payload.select)
  } else if (selection.value === previousSelection) {
    await loadHostList()
  }
}

const handleGroupReorder = async (payload: AssetGroupReorderPayload) => {
  try {
    await reorderGroup(payload)
    ElMessage.success('分组顺序已更新')
  } catch (error: any) {
    ElMessage.error(error?.message || '调整分组顺序失败')
  } finally {
    await refreshHostsAndGroups()
  }
}

let hostListRequest = 0

// 加载主机列表
const loadHostList = async () => {
  const request = ++hostListRequest
  hostLoading.value = true
  try {
    const params: any = {
      page: hostPagination.page,
      pageSize: hostPagination.pageSize,
      keyword: searchForm.keyword || undefined,
      ...groupParams.value
    }
    if (searchForm.status !== undefined) {
      params.status = searchForm.status
    }
    if (searchForm.machineType) {
      params.machineType = searchForm.machineType
    }
    if (searchForm.osType) {
      params.osType = searchForm.osType
    }
    if (searchForm.sourceType) {
      params.sourceType = searchForm.sourceType
    }
    if (searchForm.siteGatewayId) {
      params.siteGatewayId = searchForm.siteGatewayId
    }
    if (searchForm.siteScope) {
      params.siteScope = searchForm.siteScope
    }
    if (searchForm.hostRole) {
      params.hostRole = searchForm.hostRole
    }
    if (searchForm.parentHostId) {
      params.parentHostId = searchForm.parentHostId
    }
    if (searchForm.parentScope) {
      params.parentScope = searchForm.parentScope
    }
    if (searchForm.tag) {
      params.tag = searchForm.tag
    }
    const res = await getHostList(params)
    if (request !== hostListRequest) return
    hostList.value = res.list || []
    startHostResourceRefresh()
    hostPagination.total = res.total || 0
    Object.assign(hostMachineTypeFacets, {
      all: res.facets?.all || 0,
      physical: res.facets?.physical || 0,
      virtual: res.facets?.virtual || 0,
      linux: res.facets?.linux || 0,
      windows: res.facets?.windows || 0,
      unknown: res.facets?.unknown || 0
    })

    await loadRunningInspectionStates()
  } catch (error) {
    if (request === hostListRequest) {
      hostList.value = []
      hostPagination.total = 0
      Object.assign(hostMachineTypeFacets, { all: 0, physical: 0, virtual: 0, linux: 0, windows: 0, unknown: 0 })
      stopHostResourceRefresh()
      ElMessage.error('获取主机列表失败')
    }
  } finally {
    if (request === hostListRequest) hostLoading.value = false
  }
}

const loadRunningInspectionStates = async () => {
  const currentHosts = hostList.value
  const currentHostIds = new Set(currentHosts.map((item: any) => item.id))
  const state = new Map<number, any>()
  try {
    const [pendingRes, runningRes]: any[] = await Promise.all([
      getHostInspectionReports({ page: 1, pageSize: 200, status: 'pending' }),
      getHostInspectionReports({ page: 1, pageSize: 200, status: 'running' })
    ])
    for (const report of [...(pendingRes.list || []), ...(runningRes.list || [])]) {
      if (currentHostIds.has(report.hostId)) {
        state.set(report.hostId, report)
      }
    }
  } catch (error) {
  }
  if (currentHosts === hostList.value) runningInspectionByHost.value = state
}

const isHostInspectionRunning = (hostId: number) => {
  return runningInspectionByHost.value.has(hostId)
}

// 加载凭证列表
const loadCredentialList = async () => {
  try {
    const data = await getCredentials()
    credentialList.value = data || []
  } catch (error) {
  }
}

// 加载云平台账号列表
const loadCloudAccountList = async () => {
  try {
    const data = await getCloudAccounts()
    cloudAccountList.value = data || []
  } catch (error) {
  }
}

// 获取启用的云平台账号列表
const enabledCloudAccounts = computed(() => {
  return cloudAccountList.value.filter((a: any) => a.status === 1)
})

// 终端相关方法
const handleHostDblClick = async (data: any) => {
  // 如果是主机节点，跳转到终端页面
  if (data.type === 'host' || data.ip) {
    if (!isSSHCapableHost(data)) {
      ElMessage.warning('该主机不支持 SSH 终端，请使用远程桌面或切换为 SSH 兼容模式')
      return
    }
    // 将主机信息存储到 sessionStorage
    const dblClickHosts = JSON.parse(sessionStorage.getItem('dblClickHosts') || '[]')
    dblClickHosts.push(data)
    sessionStorage.setItem('dblClickHosts', JSON.stringify(dblClickHosts))
    // 跳转到终端页面
    window.location.href = '/terminal'
  } else if (activeView.value !== 'terminal') {
    // 如果是分组节点且不在终端视图，切换到终端视图
    await openTerminalView()
  }
}

const openTerminalView = async () => {
  handleOpenTerminal()
}

// 终端视图相关方法
const loadTerminalHostList = async () => {
  try {
    const params: any = {
      page: 1,
      pageSize: 10000,
      ...groupParams.value
    }
    const res = await getHostList(params)
    terminalHostList.value = (res.list || []).filter(isSSHCapableHost)
  } catch (error) {
    terminalHostList.value = []
  }
}

// 构建终端视图的分组+主机树
const terminalGroupTree = computed(() => {
  if (!groupTree.value || groupTree.value.length === 0) {
    return []
  }

  // 深拷贝分组树
  const copyTree = (groups: any[]): any[] => {
    return groups.map((group: any) => ({
      ...group,
      type: 'group',
      label: group.name,
      children: group.children ? copyTree(group.children) : []
    }))
  }

  const tree = copyTree(groupTree.value)

  // 将主机添加到对应的分组
  const addHostsToGroups = (groups: any[], hosts: any[]) => {
    groups.forEach((group: any) => {
      // 查找属于该分组的主机
      const groupHosts = hosts.filter((h: any) => h.groupId === group.id)
      if (groupHosts.length > 0) {
        // 将主机转换为树节点格式
        const hostNodes = groupHosts.map((host: any) => ({
          ...host,
          type: 'host',
          label: host.name
        }))
        // 将主机添加到分组的children中
        group.children = [...(group.children || []), ...hostNodes]
      }

      // 递归处理子分组
      if (group.children && group.children.length > 0) {
        addHostsToGroups(group.children, hosts)
      }
    })
  }

  addHostsToGroups(tree, terminalHostList.value)

  return tree
})

// 初始化终端
const initTerminal = async () => {
  await nextTick()

  if (!terminalRef.value) return

  // 清理旧的终端
  if (terminal.value) {
    terminal.value.dispose()
  }

  // 创建新终端
  terminal.value = new Terminal({
    cursorBlink: true,
    fontSize: 14,
    fontFamily: 'Menlo, Monaco, "Courier New", monospace',
    theme: {
      background: '#1e1e1e',
      foreground: '#cccccc',
      cursor: '#cccccc',
      black: '#000000',
      red: '#cd3131',
      green: '#0dbc79',
      yellow: '#e5e510',
      blue: '#2472c8',
      magenta: '#bc3fbc',
      cyan: '#56b6c2',
      white: '#ffffff',
      brightBlack: '#666666',
      brightRed: '#f14c4c',
      brightGreen: '#23d18b',
      brightYellow: '#f5f543',
      brightBlue: '#3b8eea',
      brightMagenta: '#d3b9d8',
      brightCyan: '#61bfff',
      brightWhite: '#ffffff',
    }
  })

  // 加载插件
  fitAddon.value = new FitAddon()
  terminal.value.loadAddon(fitAddon.value)
  terminal.value.loadAddon(new WebLinksAddon())

  // 打开终端
  terminal.value.open(terminalRef.value)

  // 欢迎信息
  terminal.value.writeln('\x1b[1;32m欢迎使用 SSH Web 终端\x1b[0m')
  terminal.value.writeln('正在连接...')
}

// 兼容旧的内嵌终端视图。正式入口已统一到 /terminal；即使旧视图被
// 历史状态唤起，也只能使用与主工作台相同的短期单次 ticket。
const connectSSH = async (host: any) => {
  try {
    const ticket = await createTerminalConnectionTicket(Number(host.id))
    if (!ticket?.ticket || !ticket?.path || !ticket?.subprotocol) {
      throw new Error('服务端未返回有效的终端连接凭据')
    }

    const wsUrl = new URL(ticket.path, window.location.origin)
    if (wsUrl.origin !== window.location.origin) {
      throw new Error('服务端返回了非同源终端地址')
    }
    wsUrl.protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    wsUrl.searchParams.set('cols', String(terminal.value?.cols || 120))
    wsUrl.searchParams.set('rows', String(terminal.value?.rows || 30))

    const socket = new WebSocket(wsUrl.toString(), terminalWebSocketProtocols(ticket))
    ws.value = socket

    socket.onopen = () => {
    if (terminal.value) {
      terminal.value.writeln('\x1b[1;32m连接成功！\x1b[0m')
      terminal.value.writeln(`已连接到: ${host.name} (${host.ip}:${host.port})`)
      terminal.value.writeln('')
    }
    }

    socket.onmessage = async (event) => {
      if (!terminal.value) return
      if (event.data instanceof Blob) {
        terminal.value.write(new Uint8Array(await event.data.arrayBuffer()))
      } else {
        terminal.value.write(event.data)
      }
    }

    socket.onerror = () => {
      if (terminal.value) {
        terminal.value.writeln('\x1b[1;31m连接错误\x1b[0m')
      }
    }

    socket.onclose = () => {
      if (terminal.value) {
        terminal.value.writeln('\r\n\x1b[1;33m连接已关闭\x1b[0m')
      }
    }
  } catch (error: any) {
    const reason = error?.message || '请检查登录状态或主机权限'
    terminal.value?.writeln(`\x1b[1;31m安全终端连接失败：${reason}\x1b[0m`)
    ElMessage.error(`终端连接失败：${reason}`)
  }
}

const closeTerminal = () => {
  // 关闭WebSocket
  if (ws.value) {
    ws.value.close()
    ws.value = null
  }

  // 清理终端
  if (terminal.value) {
    terminal.value.dispose()
    terminal.value = null
  }

  activeTerminalHost.value = null
}

const switchToHostsView = async () => {
  activeView.value = 'hosts'
  activeTerminalHost.value = null
}

const handleOpenTerminal = () => {
  // 打开新标签页到 SSH 终端页面
  const url = window.location.origin + '/terminal'
  window.open(url, '_blank')
}

const handleOpenHostSSH = (row: any) => {
  const terminalWindow = window.open('', '_blank')
  if (!terminalWindow) {
    ElMessage.warning('浏览器拦截了 SSH 终端，请允许弹出窗口后重试')
    return
  }

  // Only the new terminal tab receives the selected host.
  terminalWindow.sessionStorage.setItem('dblClickHosts', JSON.stringify([row]))
  terminalWindow.location.replace(`${window.location.origin}/terminal`)
}

const handleOpenConnectionWorkspace = () => {
  router.push('/asset/connections')
}

const handleOpenAgentGovernance = () => {
  router.push({ name: 'AssetAgents' })
}

// 搜索
const handleSearch = () => {
  hostPagination.page = 1
  loadHostList()
}

const handleHostFilter = (value: string) => {
  if (activeHostFilter.value === value) return
  const isOSFilter = value === 'linux' || value === 'windows'
  searchForm.machineType = isOSFilter ? '' : value
  searchForm.osType = isOSFilter ? value : ''
  handleSearch()
}

// 重置
const handleReset = () => {
  searchForm.keyword = ''
  searchForm.status = undefined
  searchForm.machineType = ''
  searchForm.osType = ''
  searchForm.sourceType = ''
  searchForm.siteGatewayId = undefined
  resetLensFieldsOnly()
  clearGroupSelection()
  handleSearch()
}

// 导入命令处理
const handleImportCommand = (command: string) => {
  if (command === 'direct') {
    handleDirectImport()
  } else if (command === 'hypervisor') {
    handleCreateHypervisorHost()
  } else if (command === 'excel') {
    handleExcelImport()
  } else if (command === 'cloud') {
    handleCloudImport()
  }
}

const handleHostOSTypeChange = (osType: string) => {
  if (!hostForm.id) {
    const windows = osType === 'windows'
    hostForm.collectionMode = windows ? 'agent' : 'ssh'
    hostForm.desktopEnabled = windows
    hostForm.sshAccessEnabled = !windows
    hostForm.sshUser = windows ? '' : hostForm.sshUser || 'root'
  } else if (osType === 'linux' && hostForm.collectionMode === 'winrm') {
    hostForm.collectionMode = 'ssh'
  }
}

// 直接导入
const handleDirectImport = async () => {
  // 确保凭证列表已加载
  await loadCredentialList()

  Object.assign(hostForm, {
    id: 0,
    agentSiteGatewayId: 0,
    name: '',
    groupId: selectedGroup.value?.id || null,
    type: 'self',
    machineType: searchForm.parentHostId ? 'virtual' : 'unknown',
    hostRole: 'standard',
    hypervisorType: 'esxi',
    parentHostId: searchForm.parentHostId || null,
    osType: 'linux',
    sshUser: 'root',
    ip: '',
    port: 22,
    credentialId: null,
    collectionMode: 'ssh',
    winrmPort: 5985,
    winrmCredentialId: null,
    sshAccessEnabled: true,
    desktopEnabled: false,
    desktopProtocol: 'rdp',
    desktopPort: 3389,
    desktopCredentialId: null,
    desktopSecurity: 'nla',
    desktopIgnoreCert: true,
    tags: '',
    description: '',
    agentId: '',
    agentVersion: '',
    agentLastHeartbeatAt: '',
    agentHeartbeatStatus: '',
    agentLastError: ''
  })
  setHostTagValues([])
  directImportVisible.value = true
  if (canManageSiteGateways.value) {
    try {
      selectableSiteGateways.value = (await listSiteGateways()).filter(gateway => gateway.enabled)
    } catch {
      selectableSiteGateways.value = []
    }
  }
}

const handleCreateHypervisorHost = async () => {
  await handleDirectImport()
  hostForm.hostRole = 'hypervisor'
  hostForm.hypervisorType = 'esxi'
  hostForm.machineType = 'physical'
  hostForm.parentHostId = null
  hostForm.collectionMode = 'none'
}

// 直接导入关闭
const handleDirectImportClose = () => {
  hostFormRef.value?.resetFields()
}

const canAutoCollectCurrentHost = () => {
  if (hostForm.agentSiteGatewayId) return false
  if (hostForm.collectionMode === 'winrm') {
    return !!hostForm.winrmCredentialId
  }
  return hostForm.collectionMode === 'ssh' && !!hostForm.credentialId
}

// 直接导入提交
const handleDirectImportSubmit = async () => {
  if (!hostFormRef.value) return
  await hostFormRef.value.validate(async (valid) => {
    if (!valid) return
    hostSubmitting.value = true
    try {
      let hostId = 0
      const payload = buildHostPayload()
      const collectAfterSave = canAutoCollectCurrentHost()
      const newAgentHost = !hostForm.id && hostForm.collectionMode === 'agent'
      // 判断是创建还是更新
      if (hostForm.id && hostForm.id > 0) {
        // 更新主机
        await updateHost(hostForm.id, payload)
        hostId = hostForm.id
        ElMessage.success('主机更新成功')
      } else {
        // 创建主机
        const result = hostForm.agentSiteGatewayId
          ? await createSiteGatewayHost(hostForm.agentSiteGatewayId, payload)
          : await createHost(payload)
        hostId = result.id
        ElMessage.success('主机导入成功')
      }

      directImportVisible.value = false
      loadHostList()
      loadGroupTree()
      loadHostPerspectives()

      // 如果配置了凭证，自动采集主机信息
      if (hostId > 0 && collectAfterSave) {
        setTimeout(async () => {
          try {
            await collectHostInfo(hostId)
            ElMessage.success('主机信息采集成功')
            loadHostList()
          } catch (error: any) {
            // 采集失败不阻塞主流程，只记录错误
          }
        }, 500)
      } else if (hostId > 0 && newAgentHost) {
        ElMessage.info('主机已保存，可重新编辑后生成 Agent 安装命令')
      }
    } catch (error: any) {
      ElMessage.error(error.message || '操作失败')
    } finally {
      hostSubmitting.value = false
    }
  })
}

// Excel导入
const handleExcelImport = () => {
  Object.assign(excelImportForm, {
    type: 'self',
    machineType: 'unknown',
    groupId: selectedGroup.value?.id || null
  })
  uploadedFile.value = null
  excelImportVisible.value = true
}

// 下载模板
const downloadTemplate = async () => {
  try {
    const blob = await downloadExcelTemplate()
    // 创建下载链接
    const url = window.URL.createObjectURL(new Blob([blob], { type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' }))
    const link = document.createElement('a')
    link.href = url
    link.download = 'host_import_template.xlsx'
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    window.URL.revokeObjectURL(url)
    ElMessage.success('模板下载成功')
  } catch (error) {
    ElMessage.error('模板下载失败')
  }
}

// 文件变化
const handleFileChange: UploadProps['onChange'] = (uploadFile) => {
  uploadedFile.value = uploadFile
}

// Excel导入关闭
const handleExcelImportClose = () => {
  uploadedFile.value = null
  uploadRef.value?.clearFiles()
}

// Excel导入提交
const handleExcelImportSubmit = async () => {
  if (!uploadedFile.value) {
    ElMessage.warning('请先上传Excel文件')
    return
  }
  try {
    excelImporting.value = true
    const file = uploadedFile.value.raw
    if (!file) {
      ElMessage.warning('上传文件无效，请重新选择')
      return
    }
    const result = await importFromExcel(
      file,
      excelImportForm.type,
      excelImportForm.groupId || undefined,
      excelImportForm.machineType
    )

    if (result.successCount > 0) {
      ElMessage.success(`成功导入 ${result.successCount} 台主机`)
      // 刷新列表和分组树
      await loadHostList()
      loadGroupTree()

      // 自动采集新导入的主机（状态为-1的主机）
      await new Promise(resolve => setTimeout(resolve, 500))
      const newHosts = hostList.value.filter((h: any) => h.status === -1 && h.managementMode === 'ssh' && h.credentialId)
      if (newHosts.length > 0) {
        ElMessage.info('正在自动采集主机信息...')
        const hostIds = newHosts.map((h: any) => h.id)
        try {
          await batchCollectHostInfo({ hostIds })
          await loadHostList()
          ElMessage.success(`成功采集 ${newHosts.length} 台主机信息`)
        } catch (error) {
        }
      }
    }
    if (result.failedCount > 0) {
      ElMessage.warning(`${result.failedCount} 台主机导入失败`)
      // 显示错误详情
      if (result.errors && result.errors.length > 0) {
        ElMessageBox.alert(
          result.errors.join('<br>'),
          '导入详情',
          { dangerouslyUseHTMLString: true }
        )
      }
    }

    // 关闭对话框
    excelImportVisible.value = false
    uploadedFile.value = null
    uploadRef.value?.clearFiles()
  } catch (error: any) {
    ElMessage.error(error.message || '导入失败')
  } finally {
    excelImporting.value = false
  }
}

// 云主机导入
const handleCloudImport = () => {
  cloudImportStep.value = 0
  cloudHostList.value = []
  selectedCloudHosts.value = []
  cloudRegions.value = []
  Object.assign(cloudImportForm, {
    accountId: null,
    region: '',
    groupId: selectedGroup.value?.id || null
  })
  cloudImportVisible.value = true
}

// 获取云主机列表
const handleGetCloudHosts = async () => {
  if (!cloudImportForm.accountId) {
    ElMessage.warning('请选择云平台账号')
    return
  }
  if (!cloudImportForm.region) {
    ElMessage.warning('请选择区域')
    return
  }

  loadingCloudHosts.value = true
  try {
    // 调用真实的云平台API获取实例列表
    const res = await getCloudInstances(cloudImportForm.accountId!, cloudImportForm.region)
    cloudHostList.value = Array.isArray(res) ? res : []
    selectedCloudAccount.value = cloudAccountList.value.find(a => a.id === cloudImportForm.accountId)
    selectedCloudGroup.value = groupTree.value.find((g: any) => g.id === cloudImportForm.groupId)
    cloudImportStep.value = 1
  } catch (error: any) {
    ElMessage.error(error.message || '获取云主机列表失败')
  } finally {
    loadingCloudHosts.value = false
  }
}

// 云主机选择变化
const handleCloudHostSelectionChange = (selection: any[]) => {
  selectedCloudHosts.value = selection
}

// 主机选择变化
const handleHostSelectionChange = (selection: any[]) => {
  selectedHosts.value = selection
}

const handleBatchDetectMachineIdentity = async () => {
  if (selectedHosts.value.length === 0) return
  machineIdentityDetecting.value = true
  try {
    const result: any = await batchDetectHostMachineIdentity(selectedHosts.value.map((host: any) => host.id))
    const message = `已处理 ${result.total || 0} 台：识别 ${result.detected || 0}，待识别 ${result.unknown || 0}，冲突 ${result.conflicts || 0}`
    if (result.failed) {
      ElMessage.warning(`${message}，失败 ${result.failed}`)
    } else {
      ElMessage.success(message)
    }
    await loadHostList()
  } catch (error: any) {
    ElMessage.error(error.message || '批量识别失败')
  } finally {
    machineIdentityDetecting.value = false
  }
}

// 批量删除主机
const handleBatchDelete = async () => {
  if (selectedHosts.value.length === 0) {
    ElMessage.warning('请先选择要删除的主机')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要删除选中的 ${selectedHosts.value.length} 台主机吗？`,
      '批量删除确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    const hostIds = selectedHosts.value.map((h: any) => h.id)
    await batchDeleteHosts(hostIds)

    ElMessage.success('批量删除成功')
    selectedHosts.value = []
    loadHostList()
    loadGroupTree()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(error.message || '批量删除失败')
    }
  }
}

// 全选云主机
const handleSelectAllCloudHosts = () => {
  selectedCloudHosts.value = selectAllCloudHosts.value ? [...cloudHostList.value] : []
}

// 云主机导入关闭
const handleCloudImportClose = () => {
  cloudImportStep.value = 0
  cloudHostList.value = []
  selectedCloudHosts.value = []
}

// 云主机导入提交
const handleCloudImportSubmit = async () => {
  cloudImporting.value = true
  try {
    const data = {
      accountId: cloudImportForm.accountId,
      region: cloudImportForm.region,
      groupId: cloudImportForm.groupId,
      instanceIds: selectedCloudHosts.value.map(h => h.instanceId)
    }
    await importFromCloud(data)
    ElMessage.success('云主机导入成功')
    cloudImportVisible.value = false
    loadHostList()
    loadGroupTree()
  } catch (error: any) {
    ElMessage.error(error.message || '导入失败')
  } finally {
    cloudImporting.value = false
  }
}

const handleGenerateAgentBootstrap = async () => {
  if (!hostForm.id) {
    ElMessage.warning('请先保存主机')
    return
  }

  try {
    agentBootstrapLoading.value = true
    const data = await getHostAgentBootstrap(hostForm.id)
    agentBootstrapData.hostName = data.hostName || hostForm.name
    agentBootstrapData.installCommand = data.installCommand || ''
    agentBootstrapData.expiresAt = data.expiresAt || ''
    agentBootstrapData.osType = data.osType || hostForm.osType
    agentBootstrapData.registered = !!hostForm.agentId
    agentBootstrapVisible.value = true
  } catch (error: any) {
    ElMessage.error(error.message || '生成 Agent 安装命令失败')
  } finally {
    agentBootstrapLoading.value = false
  }
}

const copyAgentBootstrapCommand = async () => {
  if (!agentBootstrapData.installCommand) {
    ElMessage.warning('暂无可复制的安装命令')
    return
  }

  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(agentBootstrapData.installCommand)
      ElMessage.success('安装命令已复制')
      return
    } catch {
      // Fall back to the selected text if clipboard permission is denied.
    }
  }

  const input = agentBootstrapCommandInput.value
  if (input) {
    const previousFocus = document.activeElement as HTMLElement | null
    input.focus()
    input.select()
    try {
      if (document.execCommand('copy')) {
        previousFocus?.focus()
        ElMessage.success('安装命令已复制')
        return
      }
    } catch {
      // Leave the command selected for manual copy.
    }
  }
  ElMessage.warning('请手动复制已选中的安装命令')
}

const clearAgentBootstrap = () => {
  Object.assign(agentBootstrapData, { hostName: '', installCommand: '', expiresAt: '', osType: '', registered: false })
}

// 云平台账号对话框关闭
const handleCloudAccountDialogClose = () => {
  cloudAccountFormRef.value?.resetFields()
}

// 提交云平台账号表单
const handleCloudAccountSubmit = async () => {
  if (!cloudAccountFormRef.value) return
  await cloudAccountFormRef.value.validate(async (valid) => {
    if (!valid) return
    cloudAccountSubmitting.value = true
    try {
      await createCloudAccount(cloudAccountForm)
      ElMessage.success('云平台账号添加成功')
      showCloudAccountDialog.value = false
      loadCloudAccountList()
    } catch (error: any) {
      ElMessage.error(error.message || '添加失败')
    } finally {
      cloudAccountSubmitting.value = false
    }
  })
}

// 编辑主机
const handleEditHost = async (row: any) => {
  // 重新加载凭证列表，确保显示最新的凭证
  await loadCredentialList()

  const collectionMode = row.collectionMode || row.managementMode
    || (row.osType === 'windows'
      ? ((row.managementCredentialId || row.credentialId) ? 'ssh' : 'agent')
      : 'ssh')

  Object.assign(hostForm, {
    id: row.id,
    agentSiteGatewayId: row.agentSiteGatewayId || 0,
    name: row.name,
    groupId: row.groupId,
    type: row.type || 'self',
    machineType: row.machineType || 'unknown',
    hostRole: row.hostRole === 'hypervisor' ? 'hypervisor' : 'standard',
    hypervisorType: row.hypervisorType || 'esxi',
    parentHostId: row.parentHostId || null,
    cloudProvider: row.cloudProvider || '',
    cloudInstanceId: row.cloudInstanceId || '',
    cloudAccountId: row.cloudAccountId || null,
    osType: row.osType || 'linux',
    sshUser: row.sshUser || '',
    ip: row.ip,
    port: row.port || 22,
    credentialId: row.credentialId || null,
    collectionMode,
    winrmPort: row.winrmPort || 5985,
    winrmCredentialId: row.winrmCredentialId || null,
    sshAccessEnabled: isSSHCapableHost(row),
    desktopEnabled: !!row.desktopEnabled,
    desktopProtocol: row.desktopProtocol || 'rdp',
    desktopPort: row.desktopPort || 3389,
    desktopCredentialId: row.desktopCredentialId || null,
    desktopSecurity: row.desktopSecurity || 'nla',
    desktopIgnoreCert: row.desktopIgnoreCert !== false,
    tags: Array.isArray(row.tags) ? row.tags.join(',') : row.tags,
    description: row.description,
    agentId: row.agentId || '',
    agentVersion: row.agentVersion || '',
    agentLastHeartbeatAt: row.agentLastHeartbeatAt || '',
    agentHeartbeatStatus: row.agentHeartbeatStatus || '',
    agentLastError: row.agentLastError || ''
  })
  setHostTagValues(row.tags)
  directImportVisible.value = true
}

const handleOpenDesktop = async (row: any) => {
  try {
    const width = Math.max(window.innerWidth - 80, 1280)
    const height = Math.max(window.innerHeight - 160, 720)
    const res = await createDesktopSession(row.id, {
      width,
      height,
      dpi: window.devicePixelRatio ? Math.round(window.devicePixelRatio * 96) : 96
    })

    const desktopUrl = `${window.location.origin}/desktop?sessionId=${res.sessionId}&hostName=${encodeURIComponent(row.name)}`
    window.open(desktopUrl, '_blank')
  } catch (error: any) {
    ElMessage.error(error.message || '桌面连接创建失败')
  }
}

// 文件管理
const handleFileManager = (row: any) => {
  selectedHostId.value = row.id
  selectedHostName.value = row.name
  selectedHostOsType.value = row.osType || 'linux'
  fileBrowserVisible.value = true
}

const handleShowHostCollection = async (row: any) => {
  await handleShowHostDetail(row)
}

// 显示主机详情
const handleShowHostDetail = async (row: any) => {
  if (!row?.id) return
  await router.push({ name: 'AssetHostDetail', params: { id: row.id } })
}

const loadMachineIdentityEvents = async (hostId: number) => {
  machineIdentityHistoryLoading.value = true
  try {
    const result = await getHostMachineIdentityEvents(hostId, 50)
    machineIdentityEvents.value = result.list || []
  } catch (error) {
    machineIdentityEvents.value = []
  } finally {
    machineIdentityHistoryLoading.value = false
  }
}

const refreshHostIdentityDetail = async (hostId: number) => {
  const data = await getHost(hostId)
  hostDetail.value = data
  await Promise.all([loadMachineIdentityEvents(hostId), loadHostList()])
}

const handleDetectMachineIdentity = async (host: any) => {
  if (!host?.id) return
  machineIdentityDetecting.value = true
  try {
    const result: any = await detectHostMachineIdentity(host.id)
    if (result.conflict) {
      ElMessage.warning(result.conflictMessage || '识别完成，但证据与当前判定冲突')
    } else if (result.machineType === 'unknown') {
      ElMessage.info('暂未获得足够证据；请安装 0.2.0 及以上 Agent，或同步云/虚拟化平台')
    } else {
      ElMessage.success(`识别结果：${result.machineTypeText}（${result.confidence}%）`)
    }
    await refreshHostIdentityDetail(host.id)
  } catch (error: any) {
    ElMessage.error(error.message || '机器形态识别失败')
  } finally {
    machineIdentityDetecting.value = false
  }
}

const openMachineIdentityDialog = (host: any) => {
  machineIdentityForm.machineType = host?.machineType === 'virtual' ? 'virtual' : 'physical'
  machineIdentityDialogVisible.value = true
}

const submitMachineIdentityLock = async () => {
  if (!hostDetail.value?.id) return
  machineIdentitySubmitting.value = true
  try {
    await setHostMachineIdentity(hostDetail.value.id, {
      locked: true,
      machineType: machineIdentityForm.machineType
    })
    machineIdentityDialogVisible.value = false
    ElMessage.success('人工判定已确认并锁定')
    await refreshHostIdentityDetail(hostDetail.value.id)
  } catch (error: any) {
    ElMessage.error(error.message || '保存人工判定失败')
  } finally {
    machineIdentitySubmitting.value = false
  }
}

const handleRestoreAutomaticIdentity = async (host: any) => {
  if (!host?.id) return
  try {
    await ElMessageBox.confirm('恢复后会重新采用当前最可信的自动识别证据，是否继续？', '恢复自动识别', {
      type: 'warning',
      confirmButtonText: '恢复并重新识别',
      cancelButtonText: '取消'
    })
    machineIdentityDetecting.value = true
    await setHostMachineIdentity(host.id, { locked: false })
    ElMessage.success('已恢复自动识别')
    await refreshHostIdentityDetail(host.id)
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') {
      ElMessage.error(error.message || '恢复自动识别失败')
    }
  } finally {
    machineIdentityDetecting.value = false
  }
}

const openHostDetailFromRouteQuery = async () => {
  const raw = route.query.hostId
  const hostID = Number(Array.isArray(raw) ? raw[0] : raw)
  if (!Number.isInteger(hostID) || hostID <= 0) {
    return
  }
  if (openingHostDetailFromQuery.value) {
    return
  }

  openingHostDetailFromQuery.value = true
  const nextQuery: Record<string, any> = {}
  if (route.query.tab) nextQuery.tab = route.query.tab
  await router.replace({ name: 'AssetHostDetail', params: { id: hostID }, query: nextQuery })
}

const openHostEditFromRouteQuery = async () => {
  const raw = route.query.editHostId
  const editHostID = Number(Array.isArray(raw) ? raw[0] : raw)
  if (!Number.isInteger(editHostID) || editHostID <= 0 || openingHostEditFromQuery.value) return

  openingHostEditFromQuery.value = true
  try {
    const data = await getHost(editHostID)
    await handleEditHost(data)
  } catch (error: any) {
    ElMessage.error(error.message || '获取主机编辑信息失败')
  } finally {
    const nextQuery: Record<string, any> = { ...route.query }
    delete nextQuery.editHostId
    await router.replace({ path: route.path, query: nextQuery })
    openingHostEditFromQuery.value = false
  }
}

let openingHostPrefillFromQuery = false
const openHostCreateFromRouteQuery = async () => {
  const flag = Array.isArray(route.query.prefillCreate) ? route.query.prefillCreate[0] : route.query.prefillCreate
  if (flag !== '1' || openingHostPrefillFromQuery) return
  openingHostPrefillFromQuery = true
  const rawIp = Array.isArray(route.query.prefillIp) ? route.query.prefillIp[0] : route.query.prefillIp
  const rawName = Array.isArray(route.query.prefillName) ? route.query.prefillName[0] : route.query.prefillName
  try {
    if (userHasEditPermission.value) {
      await handleDirectImport()
      if (typeof rawIp === 'string' && rawIp.trim()) hostForm.ip = rawIp.trim()
      if (typeof rawName === 'string' && rawName.trim()) hostForm.name = rawName.trim()
    }
  } finally {
    const nextQuery: Record<string, any> = { ...route.query }
    delete nextQuery.prefillCreate
    delete nextQuery.prefillIp
    delete nextQuery.prefillName
    await router.replace({ path: route.path, query: nextQuery })
    openingHostPrefillFromQuery = false
  }
}

// 关闭主机详情
const handleCloseHostDetail = () => {
  showHostDetailDialog.value = false
  hostDetail.value = null
  latestHostInspection.value = null
  machineIdentityEvents.value = []
  processAlertDialogVisible.value = false
  selectedProcessAlertRow.value = null
  portAlertDialogVisible.value = false
  selectedPortAlertRow.value = null
  resetHostInventory()
  resetHostMetricTrend()
  resetHostMonitoringCapability()
  resetHostMonitoringRecommendations()
}

const loadLatestInspectionForHost = async (hostId: number) => {
  try {
    const res: any = await getHostInspectionReports({ page: 1, pageSize: 1, hostId })
    latestHostInspection.value = (res.list || [])[0] || null
  } catch (error) {
    latestHostInspection.value = null
  }
}

const openRunInspectionDialog = (host: any) => {
  if (!host?.id) return
  inspectionTargetHost.value = host
  runInspectionVisible.value = true
}

const openBatchInspectionDialog = () => {
  if (selectedHosts.value.length === 0) {
    ElMessage.warning('请先选择要巡检的主机')
    return
  }
  batchInspectionVisible.value = true
}

const handleInspectionCreated = async (report: any) => {
  const hostId = inspectionTargetHost.value?.id
  if (hostId) {
    const next = new Map(runningInspectionByHost.value)
    next.set(hostId, { id: report.reportId, status: report.status, hostId })
    runningInspectionByHost.value = next
    await loadLatestInspectionForHost(hostId)
  }
  if (report?.reportId) {
    currentInspectionReportId.value = report.reportId
    inspectionDetailVisible.value = true
  }
}

const handleBatchInspectionCreated = (batch: any) => {
  currentBatchId.value = batch.batchId
  batchProgressVisible.value = true
  loadRunningInspectionStates()
}

const openInspectionReportById = (reportId: number) => {
  if (!reportId) return
  currentInspectionReportId.value = reportId
  inspectionDetailVisible.value = true
}

const openLatestInspectionReport = async (row: any) => {
  try {
    const res: any = await getHostInspectionReports({ page: 1, pageSize: 1, hostId: row.id })
    const report = (res.list || [])[0]
    if (!report) {
      ElMessage.info('暂无巡检报告')
      openRunInspectionDialog(row)
      return
    }
    openInspectionReportById(report.id)
  } catch (error: any) {
    ElMessage.error(error.message || '获取巡检报告失败')
  }
}

const openHostInspectionHistory = (host: any) => {
  if (!host?.id) return
  router.push({ path: '/asset/host-inspections', query: { hostId: host.id } })
}

const getRiskLevelText = (level: string) => {
  const map: Record<string, string> = {
    low: '低风险',
    medium: '中风险',
    high: '高风险',
    critical: '严重'
  }
  return map[level] || '-'
}

const getInspectionStatusText = (status: string) => {
  const map: Record<string, string> = {
    pending: '等待中',
    running: '巡检中',
    success: '成功',
    partial_failed: '部分失败',
    failed: '失败',
    timeout: '超时'
  }
  return map[status] || status || '-'
}

// 从详情页采集主机信息
const handleCollectHostFromDetail = async () => {
  if (!hostDetail.value) return
  try {
    hostDetailLoading.value = true
    await collectHostInfo(hostDetail.value.id)
    ElMessage.success('采集成功')
    // 重新获取详情
    const data = await getHost(hostDetail.value.id)
    hostDetail.value = data
    await Promise.all([
      loadHostInventory(hostDetail.value.id),
      loadHostMetricTrend(hostDetail.value.id, hostMetricTrendRange.value),
      loadHostMonitoringCapability(hostDetail.value.id),
      loadHostMonitoringRecommendations(hostDetail.value.id)
    ])
    // 刷新列表
    loadHostList()
  } catch (error: any) {
    ElMessage.error(error.message || '采集失败')
  } finally {
    hostDetailLoading.value = false
  }
}

const handleHostMetricTrendRangeChange = async (range: '1h' | '24h' | '7d' | '15d' | '30d') => {
  hostMetricTrendRange.value = range
  if (!hostDetail.value?.id) {
    resetHostMetricTrend()
    return
  }
  await loadHostMetricTrend(hostDetail.value.id, range)
}

// 删除主机
const handleDeleteHost = (row: any) => {
  ElMessageBox.confirm(`确定要删除主机"${row.name}"吗？`, '提示', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning'
  }).then(async () => {
    try {
      await deleteHost(row.id)
      ElMessage.success('删除成功')
      loadHostList()
      loadGroupTree()
    } catch (error: any) {
      ElMessage.error(error.message || '删除失败')
    }
  }).catch(() => {})
}

// 检查用户对主机的权限
const hasHostPermission = (hostId: number, permission: number): boolean => {
  const userPermissions = hostPermissions.value.get(hostId) || 0
  return hasPermission(userPermissions, permission)
}

const hasSecondaryHostActions = (row: any) => {
  return hasHostPermission(row.id, PERMISSION.COLLECT)
    || hasHostPermission(row.id, PERMISSION.VIEW)
    || (hasHostPermission(row.id, PERMISSION.FILE) && canUseFileManager(row))
    || hasHostPermission(row.id, PERMISSION.EDIT)
    || hasHostPermission(row.id, PERMISSION.DELETE)
}

const handleHostRowAction = (command: string, row: any) => {
  switch (command) {
    case 'inspect':
      if (!isHostInspectionRunning(row.id)) openRunInspectionDialog(row)
      break
    case 'report':
      openLatestInspectionReport(row)
      break
    case 'files':
      handleFileManager(row)
      break
    case 'edit':
      handleEditHost(row)
      break
    case 'delete':
      handleDeleteHost(row)
      break
  }
}

// 格式化字节数（紧凑格式，不换行）
const formatBytesCompact = (bytes: number): string => {
  if (bytes === 0) return '0B'
  const k = 1024
  const sizes = ['B', 'K', 'M', 'G', 'T']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  const value = bytes / Math.pow(k, i)
  const unit = sizes[i] || 'B'
  if (value >= 100) {
    return Math.round(value) + unit
  }
  return parseFloat(value.toFixed(1)) + unit
}

// 获取使用率颜色
const getUsageColor = (usage: number): string => {
  if (usage >= 90) return '#f56c6c'
  if (usage >= 70) return '#e6a23c'
  return '#67c23a'
}

const normalizeUsage = (usage: unknown): number => {
  const value = Number(usage)
  if (!Number.isFinite(value)) return 0
  return Math.min(100, Math.max(0, Number(value.toFixed(1))))
}

const formatUsagePercent = (usage: unknown): string => `${normalizeUsage(usage)}%`

// 获取使用率等级
// 采集主机信息
const handleCollectHost = async (row: any) => {
  try {
    await collectHostInfo(row.id)
    ElMessage.success('采集成功')
    loadHostList()
  } catch (error: any) {
    ElMessage.error(error.message || '采集失败')
  }
}

// 监听activeTerminalHost变化，自动连接终端
watch(activeTerminalHost, async (newHost) => {
  if (newHost) {
    await initTerminal()
    await nextTick()
    connectSSH(newHost)
  } else {
    closeTerminal()
  }
})

// 监听云平台账号变化，加载区域列表
watch(() => cloudImportForm.accountId, async (accountId) => {
  if (accountId) {
    cloudRegions.value = []
    cloudImportForm.region = ''
    loadingCloudRegions.value = true
    try {
      const res = await getCloudRegions(accountId)
      cloudRegions.value = Array.isArray(res) ? res : []

      // 如果账号有默认区域且在列表中，自动选中
      const account = cloudAccountList.value.find((a: any) => a.id === accountId)
      if (account?.region && cloudRegions.value.some((r: any) => r.value === account.region)) {
        cloudImportForm.region = account.region
      }
    } catch (error: any) {
      ElMessage.error(error.message || '加载区域列表失败')
    } finally {
      loadingCloudRegions.value = false
    }
  } else {
    cloudRegions.value = []
    cloudImportForm.region = ''
  }
})

watch(
  () => route.query.hostId,
  () => {
    openHostDetailFromRouteQuery()
  },
  { immediate: true }
)

watch(
  () => route.query.editHostId,
  () => {
    openHostEditFromRouteQuery()
  },
  { immediate: true }
)

watch(
  () => route.query.prefillCreate,
  () => {
    void openHostCreateFromRouteQuery()
  }
)

// 组件销毁时清理资源
onBeforeUnmount(() => {
  stopLeftPanelResize()
  if (typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', handleHostResourceRefreshVisibilityChange)
  }
  window.removeEventListener('resize', syncHostsLayoutWithViewport)
  rightPanelResizeObserver?.disconnect()
  rightPanelResizeObserver = undefined
  stopHostResourceRefresh()
  closeTerminal()
})

onMounted(async () => {
  window.addEventListener('resize', syncHostsLayoutWithViewport)
  await nextTick()
  updateTableDensity()
  if (typeof ResizeObserver !== 'undefined' && rightPanelRef.value) {
    rightPanelResizeObserver = new ResizeObserver(updateTableDensity)
    rightPanelResizeObserver.observe(rightPanelRef.value)
  }
  document.addEventListener('visibilitychange', handleHostResourceRefreshVisibilityChange)
  await Promise.all([
    loadGroupTree(),
    loadHostPerspectives(),
    loadHostList(),
    loadCredentialList(),
    loadCloudAccountList(),
    loadSiteGatewayOptions()
  ])
  await openHostDetailFromRouteQuery()
  await openHostCreateFromRouteQuery()
})
</script>

<style scoped>
.hosts-page-container {
  padding: 0;
  background-color: transparent;
  height: 100%;
  display: flex;
  flex-direction: column;
}

.filter-actions :deep(.el-button + .el-button),
.panel-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.import-dropdown {
  display: inline-block;
}

/* 主内容区域 */
.main-content {
  display: flex;
  gap: 12px;
  flex: 1;
  min-height: 0;
}

/* 左侧分组面板 */
.left-panel {
  position: relative;
  width: 276px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  overflow: hidden;
  transition: width 0.2s ease;
}

.left-panel.is-resizing {
  transition: none;
}

.left-panel.is-collapsed {
  width: 44px;
}

.left-panel-resizer {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 6px;
  cursor: col-resize;
  z-index: 4;
}

.left-panel-resizer::after {
  content: '';
  position: absolute;
  top: 16px;
  bottom: 16px;
  right: 1px;
  width: 2px;
  border-radius: 2px;
  background: transparent;
  transition: background-color 0.15s ease;
}

.left-panel-resizer:hover::after,
.left-panel.is-resizing .left-panel-resizer::after {
  background: #cbd5e1;
}

.group-panel-expand {
  appearance: none;
  width: 100%;
  height: 100%;
  border: 0;
  background: #fff;
  color: #606266;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-start;
  gap: 10px;
  padding: 16px 0;
  cursor: pointer;
  font: inherit;
  transition: color 0.2s ease, background-color 0.2s ease;
}

.group-panel-expand span {
  line-height: 1.5;
  letter-spacing: 1px;
  text-align: center;
  font-size: 12px;
}

.group-panel-expand:hover,
.group-panel-expand:focus-visible {
  color: #8a641c;
  background: #fff8e6;
}

.group-panel-expand:focus-visible {
  outline: 2px solid rgba(212, 175, 55, 0.5);
  outline-offset: -2px;
}

.panel-header {
  padding: 16px;
  border-bottom: 1px solid #e4e7ed;
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.panel-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 600;
  font-size: 15px;
  color: #303133;
}

.panel-icon {
  font-size: 18px;
  color: #d4af37;
}

.panel-actions {
  display: flex;
  gap: 8px;
}

.panel-body {
  flex: 1;
  min-height: 0;
  padding: 10px 10px 12px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.group-search {
  margin-bottom: 12px;
}

.group-search :deep(.el-input__wrapper) {
  border-radius: 20px;
}

.tree-container {
  flex: 1;
  overflow-y: auto;
}

.group-tree {
  background: transparent;
}

.group-tree :deep(.el-tree-node__content) {
  border-radius: 6px;
  padding: 6px 8px;
  transition: all 0.2s ease;
}

.group-tree :deep(.el-tree-node__content:hover) {
  background-color: #f5f7fa;
}

.group-tree :deep(.is-current > .el-tree-node__content) {
  background-color: #ecf5ff;
  color: #409eff;
}

.tree-node {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  width: 0;
}

.node-icon {
  flex-shrink: 0;
}

.node-label {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-count {
  font-size: 12px;
  color: #909399;
  flex-shrink: 0;
}

.more-icon {
  font-size: 14px;
  cursor: pointer;
  color: #909399;
}

.more-icon:hover {
  color: #409eff;
}

/* 右侧主机列表面板 */
.right-panel {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.right-panel.is-toolbar-stacked .filter-bar {
  align-items: flex-start;
  flex-direction: column;
  gap: 10px;
}

.right-panel.is-toolbar-stacked .filter-inputs {
  width: 100%;
}

.right-panel.is-toolbar-stacked .filter-actions {
  width: 100%;
  justify-content: flex-end;
}

.filter-bar {
  padding: 12px 16px;
  background: #fff;
  border-radius: 8px 8px 0 0;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  border-bottom: 1px solid #e4e7ed;
}

.filter-inputs {
  display: flex;
  gap: 12px;
  flex: 1;
}

.filter-input {
  width: 220px;
}

.filter-actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}

.filter-bar :deep(.el-input__wrapper) {
  border-radius: 8px;
  border: 1px solid #dcdfe6;
  transition: all 0.3s ease;
}

.filter-bar :deep(.el-input__wrapper:hover) {
  border-color: #d4af37;
}

.filter-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #d4af37;
}

.search-icon {
  color: #d4af37;
}

.reset-btn {
  background: #f5f7fa;
  border-color: #dcdfe6;
  color: #606266;
}

.reset-btn:hover {
  background: #e6e8eb;
  border-color: #c0c4cc;
}

.table-wrapper {
  flex: 1;
  background: #fff;
  border-radius: 0 0 8px 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.modern-table {
  flex: 1;
}

.modern-table :deep(.el-table__body-wrapper) {
  overflow-y: auto;
}

.modern-table :deep(.el-table__row) {
  transition: background-color 0.2s ease;
}

.modern-table :deep(.el-table__row:hover) {
  background-color: #f8fafc !important;
}

.modern-table :deep(.el-table__header th) {
  font-weight: 600;
  font-size: 13px;
}

.modern-table :deep(.el-table__body td) {
  font-size: 13px;
}

.hostname-cell {
  display: flex;
  align-items: center;
  gap: 10px;
}

/* 主机头像/状态图标 */
.host-avatar {
  width: 36px;
  height: 36px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  background: #f0f2f5;
  color: #909399;
}

.host-avatar.host-status-1 {
  background: #e7f8e8;
  color: #67c23a;
}

.host-avatar.host-status-0 {
  background: #fef0f0;
  color: #f56c6c;
}

.host-avatar.host-status--1 {
  background: #f4f4f5;
  color: #909399;
}

.host-avatar .el-icon {
  font-size: 18px;
}

/* 主机信息 */
.host-info {
  flex: 1;
  min-width: 0;
}

.hostname {
  font-weight: 500;
  color: #303133;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-meta {
  font-size: 12px;
  color: #909399;
  display: flex;
  align-items: center;
  gap: 2px;
}

.compact-host-facts {
  min-width: 0;
  margin-top: 3px;
  display: flex;
  align-items: center;
  gap: 5px;
  color: #909399;
  font-size: 11px;
  white-space: nowrap;
  overflow: hidden;
}

.compact-host-status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
}

.compact-host-facts .status-dot {
  width: 6px;
  height: 6px;
}

.compact-host-facts .status-text {
  font-size: 11px;
}

.compact-fact-divider {
  color: #c0c4cc;
}

.compact-conflict-icon {
  flex: 0 0 auto;
  color: #f56c6c;
}

.host-network {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
}

.right-panel.is-compact .host-network {
  flex-wrap: nowrap;
  overflow: hidden;
}

.right-panel.is-compact .network-chip {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.network-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  line-height: 1.4;
}

.network-private {
  background: #ecfdf3;
  color: #047857;
}

.network-public {
  background: #eff6ff;
  color: #1d4ed8;
}

.ip {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.port {
  flex-shrink: 0;
}

/* 分组单元格 */
.group-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px;
  background: #f5f7fa;
  border-radius: 6px;
  width: fit-content;
}

.group-icon {
  font-size: 14px;
  color: #409eff;
  flex-shrink: 0;
}

.group-name {
  font-size: 13px;
  color: #606266;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 70px;
}

/* 凭证单元格新样式 */
.credential-cell-new {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px;
  background: #f5f7fa;
  border-radius: 6px;
  width: fit-content;
  max-width: 100%;
}

.credential-icon {
  font-size: 14px;
  color: #909399;
  flex-shrink: 0;
}

.credential-icon.icon-key {
  color: #e6a23c;
}

.credential-icon.icon-lock {
  color: #67c23a;
}

.credential-cell-new .credential-name {
  font-size: 12px;
  color: #606266;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 70px;
}

/* 空状态文本 */
.empty-text {
  font-size: 13px;
  color: #c0c4cc;
}

.empty-warning {
  color: #e6a23c;
}

/* 状态单元格 */
.status-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}

.status-dot-1 {
  background: #67c23a;
  box-shadow: 0 0 0 2px rgba(103, 194, 58, 0.2);
}

.status-dot-0 {
  background: #f56c6c;
  box-shadow: 0 0 0 2px rgba(245, 108, 108, 0.2);
}

.status-dot--1 {
  background: #909399;
  box-shadow: 0 0 0 2px rgba(144, 148, 153, 0.2);
}

.status-text {
  font-size: 13px;
  font-weight: 500;
}

.status-text-1 {
  color: #67c23a;
}

.status-text-0 {
  color: #f56c6c;
}

.status-text--1 {
  color: #909399;
}

.host-icon {
  font-size: 20px;
  flex-shrink: 0;
}

.config-info {
  font-size: 13px;
  color: #606266;
}

.text-muted {
  color: #c0c4cc;
}

.pagination-wrapper {
  padding: 12px 16px;
  border-top: 1px solid #f0f0f0;
  display: flex;
  justify-content: flex-end;
}

/* 旧的操作按钮样式 - 保留兼容 */
.action-buttons {
  display: flex;
  gap: 6px;
  align-items: center;
  justify-content: center;
  flex-wrap: nowrap;
  white-space: nowrap;
}

.action-buttons-compact {
  gap: 4px;
}

.action-btn {
  width: 26px;
  height: 26px;
  min-width: 26px;
  padding: 0 !important;
  margin: 0;
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  transition: all 0.2s ease;
}

.action-btn :deep(.el-icon) {
  font-size: 13px;
}

.ssh-terminal-icon {
  font: 700 12px/1 monospace;
}

.action-btn:hover {
  transform: scale(1.1);
}

.action-buttons :deep(.el-dropdown) {
  display: inline-flex;
}

.action-more:hover {
  color: #8a641c;
  background-color: #fff8e6;
}

.action-edit:hover {
  background-color: #e8f4ff;
  color: #409eff;
}

.action-delete:hover {
  background-color: #fee;
  color: #f56c6c;
}

.action-refresh:hover {
  background-color: #e8f4ff;
  color: #409eff;
}

.action-agent:hover {
  background-color: #ecfeff;
  color: #0f766e;
}

.action-connect:hover {
  background-color: #e8f4ff;
  color: #409eff;
}

.action-files:hover {
  background-color: #fdf6ec;
  color: #e6a23c;
}

.hostname-cell {
  display: flex;
  align-items: center;
  gap: 10px;
}

/* 主机头像/状态图标 */
.host-avatar {
  width: 36px;
  height: 36px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  background: #f0f2f5;
  color: #909399;
}

.host-avatar.host-status-1 {
  background: #e7f8e8;
  color: #67c23a;
}

.host-avatar.host-status-0 {
  background: #fef0f0;
  color: #f56c6c;
}

.host-avatar.host-status--1 {
  background: #f4f4f5;
  color: #909399;
}

.host-avatar .el-icon {
  font-size: 18px;
}

/* 主机信息 */
.host-info {
  flex: 1;
  min-width: 0;
}

.hostname {
  font-weight: 500;
  color: #303133;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-meta {
  font-size: 12px;
  color: #909399;
  display: flex;
  align-items: center;
  gap: 2px;
}

.ip {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.port {
  flex-shrink: 0;
}

/* 分组单元格 */
.group-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px;
  background: #f5f7fa;
  border-radius: 6px;
  width: fit-content;
}

.group-icon {
  font-size: 14px;
  color: #409eff;
  flex-shrink: 0;
}

.group-name {
  font-size: 13px;
  color: #606266;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 70px;
}

/* 凭证单元格新样式 */
.credential-cell-new {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px;
  background: #f5f7fa;
  border-radius: 6px;
  width: fit-content;
  max-width: 100%;
}

.credential-icon {
  font-size: 14px;
  color: #909399;
  flex-shrink: 0;
}

.credential-icon.icon-key {
  color: #e6a23c;
}

.credential-icon.icon-lock {
  color: #67c23a;
}

.credential-cell-new .credential-name {
  font-size: 12px;
  color: #606266;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 70px;
}

/* 空状态文本 */
.empty-text {
  font-size: 13px;
  color: #c0c4cc;
}

.empty-warning {
  color: #e6a23c;
}

/* 状态单元格 */
.status-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}

.status-dot-1 {
  background: #67c23a;
  box-shadow: 0 0 0 2px rgba(103, 194, 58, 0.2);
}

.status-dot-0 {
  background: #f56c6c;
  box-shadow: 0 0 0 2px rgba(245, 108, 108, 0.2);
}

.status-dot--1 {
  background: #909399;
  box-shadow: 0 0 0 2px rgba(144, 148, 153, 0.2);
}

.status-text {
  font-size: 13px;
  font-weight: 500;
}

.status-text-1 {
  color: #67c23a;
}

.status-text-0 {
  color: #f56c6c;
}

.status-text--1 {
  color: #909399;
}

.host-icon {
  font-size: 20px;
  flex-shrink: 0;
}

.config-info {
  font-size: 13px;
  color: #606266;
}

.text-muted {
  color: #c0c4cc;
}

.black-button {
  background-color: #000000 !important;
  color: #ffffff !important;
  border-color: #000000 !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 500;
}

.black-button:hover {
  background-color: #333333 !important;
  border-color: #333333 !important;
}

/* 对话框样式 */
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

:deep(.host-import-dialog),
:deep(.excel-import-dialog),
:deep(.cloud-import-dialog),
:deep(.credential-dialog),
:deep(.cloud-account-dialog) {
  border-radius: 12px;
}

:deep(.host-import-dialog) {
  display: flex;
  flex-direction: column;
  max-height: calc(100dvh - 40px);
}

:deep(.host-import-dialog .el-dialog__body) {
  min-height: 0;
  overflow-y: auto;
}

:deep(.host-import-dialog .el-dialog__header),
:deep(.excel-import-dialog .el-dialog__header),
:deep(.cloud-import-dialog .el-dialog__header),
:deep(.credential-dialog .el-dialog__header),
:deep(.cloud-account-dialog .el-dialog__header) {
  padding: 20px 24px 16px;
  border-bottom: 1px solid #f0f0f0;
}

:deep(.host-import-dialog .el-dialog__body),
:deep(.excel-import-dialog .el-dialog__body),
:deep(.cloud-import-dialog .el-dialog__body),
:deep(.credential-dialog .el-dialog__body),
:deep(.cloud-account-dialog .el-dialog__body) {
  padding: 24px;
}

:deep(.host-import-dialog .el-dialog__footer),
:deep(.excel-import-dialog .el-dialog__footer),
:deep(.cloud-import-dialog .el-dialog__footer),
:deep(.credential-dialog .el-dialog__footer),
:deep(.cloud-account-dialog .el-dialog__footer) {
  padding: 16px 24px;
  border-top: 1px solid #f0f0f0;
}

:deep(.el-tag) {
  border-radius: 4px;
  padding: 2px 8px;
  font-weight: 500;
  height: auto;
  line-height: 1.5;
}

:deep(.responsive-dialog) {
  max-width: 1200px;
  min-width: 500px;
}

@media (max-width: 768px) {
  :deep(.responsive-dialog .el-dialog) {
    width: 95% !important;
    max-width: none;
    min-width: auto;
  }
}

/* Excel导入样式 */
.excel-import-content {
  padding: 10px 0;
}

.upload-demo {
  width: 100%;
}

.file-info {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px;
  background: #f5f7fa;
  border-radius: 6px;
}

/* 云主机导入样式 */
.cloud-step-content {
  padding: 20px 0;
  min-height: 300px;
}

.step-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;
  padding: 12px;
  background: #f5f7fa;
  border-radius: 6px;
}

.import-summary {
  width: 100%;
  max-width: 600px;
  margin: 0 auto;
}

.host-list-preview {
  margin-top: 20px;
  padding: 16px;
  background: #f5f7fa;
  border-radius: 6px;
}

.host-list-preview h4 {
  margin: 0 0 12px 0;
  font-size: 14px;
  color: #606266;
}

/* 新的表格样式 */
.host-table {
  border-radius: 0 0 8px 8px;
}

.host-table :deep(.el-table__header-wrapper) {
  border-radius: 0;
}

.host-table :deep(.el-table__header th) {
  border-bottom: 2px solid #e2e8f0;
}

.host-table :deep(.el-table__body tr) {
  transition: all 0.2s ease;
}

.host-table :deep(.el-table__body tr:hover > td) {
  background-color: #f8fafc !important;
}

/* 资源显示单元格样式 */
.resource-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 40px;
}

.resource-info {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
  padding: 0 4px;
}

.resource-label {
  font-size: 12px;
  color: #606266;
  font-weight: 500;
  white-space: nowrap;
}

.resource-compact {
  font-size: 11px;
  white-space: nowrap;
}

.resource-info :deep(.el-progress) {
  margin: 0;
}

.resource-info :deep(.el-progress__text) {
  font-size: 10px !important;
  min-width: 28px;
}

.resource-info :deep(.el-progress-bar__outer) {
  height: 5px !important;
}

.resource-summary-cell {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 7px;
  padding: 3px 4px;
}

.resource-summary-item {
  min-width: 0;
  display: grid;
  grid-template-columns: 36px minmax(76px, 98px) minmax(56px, 1fr) 42px;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  line-height: 1.3;
}

.resource-summary-name {
  color: #64748b;
  font-size: 13px;
  font-weight: 600;
}

.resource-summary-value {
  min-width: 0;
  color: #475569;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.resource-summary-capacity {
  font-size: 12px;
}

.resource-summary-item :deep(.el-progress) {
  width: 100%;
  line-height: 1;
}

.resource-summary-item :deep(.el-progress-bar) {
  padding-right: 0;
  margin-right: 0;
}

.resource-summary-item :deep(.el-progress-bar__outer) {
  height: 6px !important;
}

.resource-summary-percent {
  color: #64748b;
  font-size: 12px;
  font-weight: 500;
  text-align: right;
  font-variant-numeric: tabular-nums;
}

.resource-summary-placeholder {
  display: block;
  height: 5px;
}

/* 配置单元格样式 */
.config-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
  padding: 0 8px;
}

.config-item {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  color: #606266;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.config-item .el-icon {
  font-size: 14px;
  color: #909399;
  flex-shrink: 0;
}

.config-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.capability-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 3px;
  min-width: 0;
}

.capability-cell :deep(.el-tag) {
  max-width: 86px;
  height: 21px;
  padding: 0 6px;
  font-size: 11px;
  line-height: 19px;
}

.capability-cell :deep(.el-tag__content) {
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 标签单元格样式 */
.tags-cell {
  display: flex;
  flex-wrap: wrap;
  gap: 3px;
  align-items: center;
  justify-content: flex-start;
}

.tags-cell .tag-item,
.tags-cell .tag-more {
  max-width: 82px;
  font-size: 10px;
  padding: 0 5px;
  height: 18px;
  line-height: 16px;
  border-radius: 999px;
  cursor: pointer;
}

.tags-cell :deep(.el-tag__content) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-row-tag-more {
  max-width: none;
}

.tags-popover-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tags-popover-list .host-row-tag {
  cursor: pointer;
}

.host-tags-select {
  width: 100%;
}

/* 凭证单元格样式 */
.credential-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  width: 100%;
}

.credential-type-tag {
  font-size: 10px;
  padding: 1px 6px;
  height: 18px;
  line-height: 16px;
}

.credential-name {
  font-size: 12px;
  color: #303133;
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
}

.text-danger {
  color: #f56c6c !important;
}

/* 终端按钮样式 */
/* 主机详情对话框样式 */
.host-detail-dialog {
  border-radius: 12px;
}

.host-detail-content {
  padding: 10px 0;
}

/* 信息网格布局 */
.info-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 20px;
  margin-bottom: 24px;
}

.info-card {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 12px;
  overflow: hidden;
}

.info-card-header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px 20px;
  background: linear-gradient(135deg, #f8f9fa 0%, #ffffff 100%);
  border-bottom: 1px solid #e4e7ed;
}

.info-icon {
  width: 40px;
  height: 40px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  color: #fff;
  flex-shrink: 0;
}

.info-icon-basic {
  background: linear-gradient(135deg, #409eff 0%, #66b1ff 100%);
}

.info-icon-system {
  background: linear-gradient(135deg, #67c23a 0%, #85ce61 100%);
}

.info-icon-auth {
  background: linear-gradient(135deg, #e6a23c 0%, #ebb563 100%);
}

.info-icon-tags {
  background: linear-gradient(135deg, #909399 0%, #a6a9ad 100%);
}

.info-icon-resource {
  background: linear-gradient(135deg, #f56c6c 0%, #f78989 100%);
}

.info-icon-trend {
  background: linear-gradient(135deg, #1d4ed8 0%, #38bdf8 100%);
}

.info-icon-agent {
  background: linear-gradient(135deg, #0f766e 0%, #14b8a6 100%);
}

.info-icon-identity {
  background: linear-gradient(135deg, #7c3aed 0%, #2563eb 100%);
}

.info-icon-remark {
  background: linear-gradient(135deg, #606266 0%, #909399 100%);
}

.info-card-title {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
}

.info-card-body {
  padding: 16px 20px;
}

.info-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 0;
  border-bottom: 1px solid #f5f5f5;
}

.info-row:last-child {
  border-bottom: none;
}

.info-label {
  font-size: 14px;
  color: #909399;
  flex-shrink: 0;
}

.info-value {
  font-size: 15px;
  color: #303133;
  font-weight: 500;
  text-align: right;
  word-break: break-all;
}

/* 资源区域 */
.resource-section {
  margin-bottom: 24px;
}

.trend-detail-section,
.disk-correlation-section,
.monitoring-capability-section,
.inventory-detail-section,
.inspection-detail-section,
.identity-detail-section {
  margin-bottom: 24px;
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 12px;
  overflow: hidden;
}

.identity-section-header {
  justify-content: space-between;
}

.identity-section-title {
  display: flex;
  align-items: center;
  gap: 12px;
}

.identity-section-title > div:last-child {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.identity-section-title small {
  color: #909399;
  font-size: 12px;
}

.identity-conflict-alert {
  margin: 16px 20px 0;
  width: auto;
}

.identity-current-evidence {
  display: flex;
  gap: 12px;
  padding: 14px 20px 0;
  color: #909399;
  font-size: 13px;
}

.identity-current-evidence strong {
  color: #606266;
  font-weight: 500;
}

.identity-history {
  padding: 20px 24px 6px;
}

.identity-event-card {
  padding: 10px 12px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
}

.identity-event-head,
.identity-event-head > div {
  display: flex;
  align-items: center;
  gap: 8px;
}

.identity-event-head {
  justify-content: space-between;
}

.identity-event-card p {
  margin: 8px 0 0;
  color: #606266;
  font-size: 13px;
}

.identity-event-card > small {
  display: block;
  margin-top: 5px;
  color: #909399;
}

.identity-confidence-value,
.identity-card-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.identity-card-actions {
  flex-wrap: wrap;
  justify-content: flex-end;
  padding-top: 12px;
}

.identity-confirm-form {
  margin-top: 20px;
}

.trend-detail-body,
.disk-correlation-body,
.monitoring-capability-body,
.inventory-detail-body {
  padding: 20px;
}

.monitoring-wizard-button {
  margin-left: auto;
}

.inspection-summary-panel {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr) auto;
  gap: 16px;
  align-items: center;
  padding: 14px 20px 20px;
}

.inspection-result {
  display: flex;
  min-height: 72px;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  border-radius: 8px;
  background: #f5f7fa;
}

.inspection-result strong {
  font-size: 28px;
  color: #1f2937;
}

.inspection-result span {
  color: #6b7280;
  font-size: 12px;
}

.inspection-meta {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px 16px;
}

.inspection-meta > div {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.inspection-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: flex-end;
}

.inventory-status-tag {
  margin-left: auto;
}

.resource-card-wrapper .info-card-body {
  padding: 20px;
}

.resource-section-header {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}

.section-title {
  font-size: 17px;
  font-weight: 600;
  color: #303133;
}

/* 备注区域 */
.remark-section {
  background: #fff;
  border: 1px solid #e4e7ed;
  border-radius: 12px;
  overflow: hidden;
}

.remark-header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px 20px;
  background: linear-gradient(135deg, #f8f9fa 0%, #ffffff 100%);
  border-bottom: 1px solid #e4e7ed;
}

.remark-content {
  padding: 16px 20px;
  font-size: 15px;
  color: #606266;
  line-height: 1.6;
  white-space: pre-wrap;
}

.tags-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

/* 主机名点击样式 */
.hostname-clickable {
  cursor: pointer;
  transition: color 0.2s ease;
}

.hostname-clickable:hover {
  color: #409eff;
}

.hostname-cell {
  cursor: pointer;
}

.terminal-button {
  background-color: #1a1a1a !important;
  color: #ffffff !important;
  border-color: #1a1a1a !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 500;
  margin-right: 12px;
}

.terminal-button:hover {
  background-color: #333333 !important;
  border-color: #333333 !important;
}

/* 视图容器 */
.view-container {
  display: flex;
  flex-direction: column;
  height: 100%;
}

/* 终端视图 */
.terminal-view {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

.terminal-view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  background: #1a1a1a;
  border-bottom: 1px solid #333;
}

.terminal-view-title {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 16px;
  font-weight: 600;
  color: #fff;
}

.terminal-view-title .el-icon {
  font-size: 20px;
  color: #d4af37;
}

.terminal-current-group {
  margin-left: 8px;
  font-size: 14px;
  color: #858585;
  font-weight: normal;
}

.terminal-content {
  display: flex;
  flex: 1;
  overflow: hidden;
  background: #1e1e1e;
}

/* 终端侧边栏 */
.terminal-sidebar {
  width: 280px;
  min-width: 280px;
  background: #252526;
  border-right: 1px solid #3e3e42;
  display: flex;
  flex-direction: column;
}

/* 主机列表面板（中间） */
.terminal-host-panel {
  width: 320px;
  min-width: 320px;
  background: #2d2d30;
  border-right: 1px solid #3e3e42;
  display: flex;
  flex-direction: column;
}

.terminal-host-panel-header {
  padding: 16px;
  border-bottom: 1px solid #3e3e42;
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.host-panel-title {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #cccccc;
  font-size: 14px;
  font-weight: 600;
}

.host-panel-title .el-icon {
  color: #4ec9b0;
}

.terminal-host-panel-content {
  flex: 1;
  overflow-y: auto;
  padding: 12px;
}

.terminal-host-panel-content::-webkit-scrollbar {
  width: 8px;
}

.terminal-host-panel-content::-webkit-scrollbar-track {
  background: #1e1e1e;
}

.terminal-host-panel-content::-webkit-scrollbar-thumb {
  background: #424242;
  border-radius: 4px;
}

.terminal-host-panel-content::-webkit-scrollbar-thumb:hover {
  background: #4e4e4e;
}

.terminal-host-count {
  margin-left: auto;
}

.terminal-search {
  margin-bottom: 12px;
}

.terminal-search :deep(.el-input__wrapper) {
  background: #3c3c3c;
  border: 1px solid #3e3e42;
  box-shadow: none;
}

.terminal-search :deep(.el-input__inner) {
  color: #cccccc;
}

.terminal-search :deep(.el-input__wrapper:hover) {
  border-color: #555;
}

.terminal-search :deep(.el-input__wrapper.is-focus) {
  border-color: #007acc;
}

/* 终端主机列表 */
.terminal-host-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.terminal-host-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  background: #2d2d30;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.2s ease;
}

.terminal-host-item:hover {
  background: #3e3e42;
}

.terminal-host-item.host-item-active {
  background: #094771;
  border: 1px solid #007acc;
}

.host-status-icon {
  font-size: 18px;
  flex-shrink: 0;
}

.host-item-info {
  flex: 1;
  min-width: 0;
}

.host-item-name {
  font-size: 13px;
  font-weight: 500;
  color: #cccccc;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-item-ip {
  font-size: 11px;
  color: #858585;
  margin-top: 2px;
}

.host-item-group {
  font-size: 11px;
  color: #4ec9b0;
  margin-top: 2px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 终端主区域 */
.terminal-main {
  flex: 1;
  display: flex;
  flex-direction: column;
  background: #1e1e1e;
  overflow: hidden;
}

.terminal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  background: #252526;
  border-bottom: 1px solid #3e3e42;
  flex-shrink: 0;
}

.terminal-info {
  display: flex;
  align-items: center;
  gap: 12px;
}

.terminal-icon {
  font-size: 20px;
  color: #4ec9b0;
}

.terminal-details {
  display: flex;
  flex-direction: column;
}

.terminal-title {
  font-size: 14px;
  font-weight: 600;
  color: #cccccc;
}

.terminal-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: #858585;
  margin-top: 2px;
}

.terminal-ip {
  color: #9cdcfe;
}

.terminal-user {
  color: #dcdcaa;
}

.terminal-actions {
  display: flex;
  gap: 8px;
}

.terminal-actions :deep(.el-button) {
  background: #3c3c3c;
  border: 1px solid #3e3e42;
  color: #cccccc;
}

.terminal-actions :deep(.el-button:hover) {
  background: #4e4e4e;
  border-color: #555;
}

.terminal-placeholder {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  color: #858585;
}

.placeholder-icon {
  font-size: 64px;
  margin-bottom: 16px;
  opacity: 0.5;
}

.placeholder-text {
  font-size: 16px;
  margin-bottom: 8px;
}

.placeholder-hint {
  font-size: 13px;
  color: #858585;
}

.terminal-body {
  flex: 1;
  overflow: hidden;
  background: #1e1e1e;
}

.terminal-wrapper {
  width: 100%;
  height: 100%;
  background: #1e1e1e;
  padding: 10px;
}

.xterm-container {
  width: 100%;
  height: 100%;
}

.xterm-container :deep(.xterm) {
  padding: 10px;
}

.xterm-container :deep(.xterm .xterm-viewport) {
  background-color: #1e1e1e !important;
}

.xterm-container :deep(.xterm .xterm-screen) {
  padding: 0;
}

/* 主机详情弹窗样式 */
.detail-dialog-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0;
}

.detail-header-left {
  display: flex;
  align-items: center;
  gap: 20px;
  flex: 1;
}

.host-avatar-lg {
  width: 72px;
  height: 72px;
  border-radius: 16px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 32px;
  flex-shrink: 0;
  position: relative;
  overflow: hidden;
}

.host-avatar-lg::before {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: 16px;
  padding: 2px;
  background: linear-gradient(135deg, rgba(255, 255, 255, 0.3), transparent);
  -webkit-mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  -webkit-mask-composite: xor;
  mask-composite: exclude;
}

.host-avatar-lg.host-status-1 {
  background: linear-gradient(135deg, #67c23a 0%, #85ce61 100%);
  color: #fff;
}

.host-avatar-lg.host-status-0 {
  background: linear-gradient(135deg, #f56c6c 0%, #f78989 100%);
  color: #fff;
}

.host-avatar-lg.host-status--1 {
  background: linear-gradient(135deg, #909399 0%, #a6a9ad 100%);
  color: #fff;
}

.detail-header-info {
  flex: 1;
}

.detail-hostname {
  font-size: 26px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 8px;
}

.detail-hostmeta {
  display: flex;
  align-items: center;
  gap: 12px;
}

.detail-ip {
  font-size: 16px;
  color: #606266;
  font-family: 'Monaco', 'Menlo', monospace;
}

/* 资源卡片网格 */
.resource-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 16px;
  margin-bottom: 20px;
}

.resource-card {
  background: #fafbfc;
  border: 1px solid #e8e8e8;
  border-radius: 10px;
  padding: 16px;
  transition: all 0.3s ease;
}

.resource-card:hover {
  background: #f5f6f7;
  border-color: #d8d8d8;
}

.resource-card-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: #606266;
  margin-bottom: 10px;
}

.resource-icon {
  font-size: 20px;
}

.cpu-icon {
  color: #409eff;
}

.memory-icon {
  color: #67c23a;
}

.disk-icon {
  color: #e6a23c;
}

.resource-card-body {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.resource-value {
  font-size: 18px;
  font-weight: 600;
  color: #303133;
}

.resource-usage {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
}

.resource-usage :deep(.el-progress) {
  flex: 1;
}

.resource-usage.usage-low :deep(.el-progress-bar__inner) {
  background: linear-gradient(90deg, #67c23a 0%, #85ce61 100%);
}

.resource-usage.usage-high :deep(.el-progress-bar__inner) {
  background: linear-gradient(90deg, #e6a23c 0%, #ebb563 100%);
}

.resource-usage.usage-critical :deep(.el-progress-bar__inner) {
  background: linear-gradient(90deg, #f56c6c 0%, #f78989 100%);
}

.usage-text {
  font-size: 15px;
  font-weight: 600;
  min-width: 50px;
  text-align: right;
}

.usage-text.low {
  color: #67c23a;
}

.usage-text.high {
  color: #e6a23c;
}

.usage-text.critical {
  color: #f56c6c;
}

.usage-legend {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
  padding: 12px;
  background: #f8f9fa;
  border-radius: 8px;
  margin-top: 16px;
}

.legend-item {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  color: #909399;
}

.legend-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
}

.legend-dot.low {
  background: #67c23a;
}

.legend-dot.high {
  background: #e6a23c;
}

.legend-dot.critical {
  background: #f56c6c;
}

.host-connection-section {
  border-top: 1px solid var(--el-border-color-lighter);
  padding: 14px 0;
}

.host-connection-section h3 {
  margin: 0 0 14px;
  font-size: 15px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.host-connection-section :deep(.el-input-number) {
  width: 100%;
  max-width: 180px;
}

.host-connection-note {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  margin: 0;
}

.agent-inline-actions:not(:empty) {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 12px;
}

.agent-inline-tip {
  color: #909399;
  font-size: 13px;
}

.agent-status-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

@media (max-width: 640px) {
  .agent-status-grid {
    grid-template-columns: 1fr;
  }
}

.agent-status-item {
  padding: 12px 14px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #fafafa;
}

.agent-status-label {
  display: block;
  color: #909399;
  font-size: 12px;
  margin-bottom: 4px;
}

.agent-status-value {
  display: block;
  color: #303133;
  font-size: 14px;
  word-break: break-all;
}

.agent-error-alert {
  margin-top: 12px;
}

.agent-bootstrap-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.agent-bootstrap-meta {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 8px 16px;
  margin: 0;
}

.agent-bootstrap-meta dt {
  font-weight: 600;
}

.agent-bootstrap-meta dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.agent-bootstrap-command {
  box-sizing: border-box;
  min-width: 0;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  color: var(--el-text-color-primary);
  background: var(--el-fill-color-lighter);
  overflow-wrap: anywhere;
  resize: vertical;
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  line-height: 1.6;
}

.field-tip {
  margin-top: 6px;
  color: #909399;
  font-size: 12px;
  line-height: 1.6;
}

.filter-inputs {
  flex-wrap: wrap;
}

.filter-select {
  width: 150px;
}

.machine-type-filter {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 16px;
  background: #fff;
  border-bottom: 1px solid #ebeef5;
  overflow-x: auto;
  flex-shrink: 0;
}

.machine-type-filter-item {
  appearance: none;
  border: 1px solid #e4e7ed;
  background: #fff;
  color: #606266;
  border-radius: 8px;
  min-height: 32px;
  padding: 5px 10px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font: inherit;
  font-size: 13px;
  white-space: nowrap;
  cursor: pointer;
  transition: all 0.2s ease;
}

.machine-type-filter-item:hover {
  color: #b88230;
  border-color: #e6c46a;
  background: #fffaf0;
}

.machine-type-filter-item.active {
  color: #8a641c;
  border-color: #d4af37;
  background: #fff8e6;
  box-shadow: 0 0 0 2px rgba(212, 175, 55, 0.1);
}

.machine-type-filter-item:focus-visible {
  outline: 2px solid rgba(212, 175, 55, 0.45);
  outline-offset: 2px;
}

.machine-type-filter-count {
  min-width: 20px;
  padding: 0 6px;
  border-radius: 999px;
  background: #f2f3f5;
  color: #909399;
  font-size: 11px;
  line-height: 20px;
  text-align: center;
}

.machine-type-filter-item.active .machine-type-filter-count {
  color: #8a641c;
  background: rgba(212, 175, 55, 0.16);
}

.resource-identity-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.machine-type-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.machine-type-tag.machine-type-physical {
  color: #2563eb;
  border-color: #bfdbfe;
  background: #eff6ff;
}

.machine-type-tag.machine-type-virtual {
  color: #7c3aed;
  border-color: #ddd6fe;
  background: #f5f3ff;
}

.machine-type-tag.machine-type-unknown {
  color: #6b7280;
  border-color: #e5e7eb;
  background: #f9fafb;
}

.resource-source {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  max-width: 125px;
  color: #909399;
  font-size: 11px;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.identity-state {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: #909399;
  font-size: 10px;
  line-height: 1.2;
}

.identity-state.conflict {
  color: #f56c6c;
  font-weight: 600;
}

.host-avatar.host-machine-physical,
.host-avatar-lg.host-machine-physical {
  color: #2563eb;
  background: #eff6ff;
}

.host-avatar.host-machine-virtual,
.host-avatar-lg.host-machine-virtual {
  color: #7c3aed;
  background: #f5f3ff;
}

.host-avatar.host-machine-unknown,
.host-avatar-lg.host-machine-unknown {
  color: #6b7280;
  background: #f3f4f6;
}

.site-gateway-filter-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.site-gateway-filter-count {
  color: #909399;
  font-size: 12px;
}

.perspective-scope-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-bottom: 10px;
  padding: 8px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 12px;
}

.perspective-banner-main {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

.perspective-banner-badge {
  padding: 2px 7px;
  border-radius: 4px;
  background: #0f172a;
  color: #ffffff;
  font-size: 11px;
  font-weight: 600;
}

.perspective-banner-title {
  color: #0f172a;
  font-size: 13px;
}

.perspective-banner-meta {
  color: #64748b;
}

.perspective-banner-count {
  padding: 1px 8px;
  border-radius: 10px;
  background: #e2e8f0;
  color: #334155;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.perspective-banner-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.topology-inline-chip {
  display: inline-flex;
  align-items: center;
  margin-top: 2px;
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid transparent;
  font-size: 11px;
  line-height: 16px;
  cursor: pointer;
  max-width: 138px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.topology-inline-chip.is-hv {
  background: #e0f2fe;
  border-color: #bae6fd;
  color: #0369a1;
  font-weight: 600;
}

.topology-inline-chip.is-hv:hover {
  background: #bae6fd;
}

.topology-inline-chip.is-vm {
  background: #f1f5f9;
  border-color: #e2e8f0;
  color: #334155;
}

.topology-inline-chip.is-vm:hover {
  background: #e2e8f0;
  color: #0f172a;
}

@media (max-width: 1600px) {
  .main-content {
    gap: 8px;
  }
}

@media (max-width: 900px) {
  .filter-bar {
    align-items: flex-start;
    flex-direction: column;
  }

  .filter-actions {
    width: 100%;
    align-self: flex-end;
    justify-content: flex-end;
  }

  .pagination-wrapper {
    overflow-x: auto;
  }
}
</style>
