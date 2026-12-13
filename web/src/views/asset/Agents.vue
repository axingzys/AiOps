<template>
  <div class="agents-page-container">
    <AssetPageHeader title="Agent管理" description="面向 Linux / Windows 主机的 Agent 生命周期与监控接入管理">
      <template #icon><el-icon><Connection /></el-icon></template>
      <template v-if="!showSiteGateways" #actions>
        <el-tooltip :content="safeUpgradeDisabledReason" :disabled="!safeUpgradeDisabledReason" placement="bottom">
          <span
            class="safe-upgrade-action"
            :tabindex="safeUpgradeDisabledReason ? 0 : undefined"
            :aria-label="safeUpgradeDisabledReason ? `安全升级：${safeUpgradeDisabledReason}` : undefined"
          >
            <el-button
              type="primary"
              :disabled="!!safeUpgradeDisabledReason"
              :loading="safeUpgradeSubmitting"
              @click="handleSafeUpgrade()"
            >
              <el-icon style="margin-right: 6px;"><UploadFilled /></el-icon>
              安全升级{{ governance.safeUpgradeable ? `(${governance.safeUpgradeable})` : '' }}
            </el-button>
          </span>
        </el-tooltip>
        <el-button class="asset-primary-action" @click="openDeployDialog">
          <el-icon style="margin-right: 6px;"><Plus /></el-icon>
          部署Agent
        </el-button>
        <el-button
          type="warning"
          plain
          :disabled="!selectedAgentHostIds.length"
          :loading="reinstallSubmitting"
          @click="handleBatchReinstall"
        >
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          批量重部署{{ selectedAgentHostIds.length ? `(${selectedAgentHostIds.length})` : '' }}
        </el-button>
        <el-button
          type="danger"
          plain
          :disabled="!selectedAgentHostIds.length"
          :loading="uninstallSubmitting"
          @click="handleBatchUninstall"
        >
          <el-icon style="margin-right: 6px;"><Delete /></el-icon>
          批量卸载{{ selectedAgentHostIds.length ? `(${selectedAgentHostIds.length})` : '' }}
        </el-button>
      </template>
    </AssetPageHeader>

    <nav v-if="isAdmin" class="agent-workspace-nav" aria-label="Agent 管理页签">
      <RouterLink
        v-for="tab in workspaceTabs"
        :key="tab.label"
        v-slot="{ href, navigate }"
        :to="tab.to"
        custom
      >
        <a :href="href" :aria-current="tab.active ? 'page' : undefined" @click="navigate">{{ tab.label }}</a>
      </RouterLink>
    </nav>

    <section v-show="!showSiteGateways" class="governance-panel" v-loading="governanceLoading">
      <div class="governance-heading">
        <div>
          <div class="governance-title">Agent 治理概览</div>
          <div class="governance-subtitle">目标版本 {{ governance.currentVersion || '-' }}，安全升级会先完成连通性预检</div>
        </div>
        <el-button link type="primary" @click="openRemediationGuide()">
          <el-icon style="margin-right: 4px;"><Guide /></el-icon>
          异常修复指引
        </el-button>
      </div>

      <div class="governance-cards">
        <button type="button" class="governance-card" @click="showAllAgents">
          <span class="governance-card-icon card-icon-total"><Connection /></span>
          <span class="governance-card-content">
            <span class="governance-card-label">Agent 记录</span>
            <span class="governance-card-value">{{ governance.totalAgents }}</span>
            <span class="governance-card-meta">已达目标版本 {{ governance.currentVersionCount }} 台</span>
          </span>
        </button>
        <button type="button" class="governance-card" @click="filterHealthyAgents">
          <span class="governance-card-icon card-icon-healthy"><CircleCheck /></span>
          <span class="governance-card-content">
            <span class="governance-card-label">心跳正常</span>
            <span class="governance-card-value">{{ governance.healthy }}</span>
            <span class="governance-card-meta">心跳在 3 分钟内</span>
          </span>
        </button>
        <button type="button" class="governance-card" @click="filterOutdatedAgents">
          <span class="governance-card-icon card-icon-upgrade"><UploadFilled /></span>
          <span class="governance-card-content">
            <span class="governance-card-label">版本待升级</span>
            <span class="governance-card-value">{{ governance.outdated }}</span>
            <span class="governance-card-meta">可安全升级 {{ governance.safeUpgradeable }}，暂阻断 {{ governance.blockedUpgrade }}</span>
          </span>
        </button>
        <button type="button" class="governance-card" @click="filterAgentsNeedingAttention">
          <span class="governance-card-icon card-icon-warning"><WarningFilled /></span>
          <span class="governance-card-content">
            <span class="governance-card-label">需要处理</span>
            <span class="governance-card-value">{{ governance.needsAttention }}</span>
            <span class="governance-card-meta">{{ governance.needsAttention ? '查看全部待处理记录' : '暂无待处理记录' }}</span>
          </span>
        </button>
      </div>

      <div class="safe-upgrade-banner" :class="{ ready: governance.safeUpgradeable > 0 }">
        <div class="safe-upgrade-message">
          <el-icon><InfoFilled /></el-icon>
          <span v-if="governance.safeUpgradeable > 0">
            有 {{ governance.safeUpgradeable }} 台 Agent 可升级。提交后会在后台检查心跳、管理通道和回连，再执行升级。
          </span>
          <span v-else-if="governance.outdated > 0">
            {{ governance.outdated }} 台旧版本 Agent 当前均被安全策略阻断，请先恢复心跳或管理通道。
          </span>
          <span v-else>所有已正常上报的 Agent 都已达到目标版本。</span>
        </div>
        <el-button
          v-if="governance.outdated > 0"
          link
          type="primary"
          @click="filterOutdatedAgents"
        >
          查看待升级主机
        </el-button>
      </div>
    </section>

    <AgentUpgradeTasks
      v-if="!showSiteGateways"
      ref="upgradeTasksRef"
      :batches="upgradeBatches"
      :summary="summaryUpgradeBatch"
      :batch="upgradeBatch"
      :selected-id="upgradeBatchId"
      :loading="upgradeTaskLoading"
      :detail-loading="upgradeDetailLoading"
      :load-error="upgradeLoadError"
      :detail-error="upgradeDetailError"
      :updated-at="upgradeUpdatedAt"
      :detail-updated-at="upgradeDetailUpdatedAt"
      @select="selectUpgradeBatch"
      @refresh="refreshUpgradeTasks"
    />

    <div v-show="!showSiteGateways" class="asset-filter-bar">
      <div class="asset-filter-fields">
        <el-input
          v-model="searchForm.keyword"
          placeholder="搜索主机名 / IP / Agent ID"
          clearable
          class="asset-filter-search"
          @input="handleSearch"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>

        <el-select
          v-model="searchForm.status"
          placeholder="Agent状态"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="运行中" value="running" />
          <el-option label="等待注册" value="waiting_register" />
          <el-option label="部署中" value="deploying" />
          <el-option label="离线" value="offline" />
          <el-option label="异常" value="error" />
        </el-select>

        <el-select
          v-model="searchForm.versionStatus"
          placeholder="版本状态"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="当前版本" value="current" />
          <el-option label="待升级" value="outdated" />
          <el-option label="版本未知" value="unknown" />
        </el-select>

        <el-select
          v-model="searchForm.heartbeatStatus"
          placeholder="心跳状态"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="心跳正常" value="fresh" />
          <el-option label="心跳超时" value="stale" />
          <el-option label="从未上报" value="missing" />
        </el-select>

        <el-checkbox v-model="searchForm.needsAttention" @change="handleSearch">仅看待处理</el-checkbox>
      </div>

      <div class="asset-filter-actions">
        <el-button @click="handleReset">
          <el-icon style="margin-right: 4px;"><RefreshLeft /></el-icon>
          重置
        </el-button>
        <el-button @click="refreshAgentData">
          <el-icon style="margin-right: 4px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </div>
    </div>

    <div v-show="!showSiteGateways" class="asset-table-panel">
      <el-table
        ref="agentTableRef"
        :data="agentList"
        v-loading="loading"
        class="asset-list-table"
        :scrollbar-tabindex="0"
        @selection-change="handleAgentSelectionChange"
      >
        <el-table-column type="selection" width="55" fixed="left" />
        <el-table-column label="主机" min-width="220" fixed="left">
          <template #default="{ row }">
            <div class="host-cell">
              <div class="host-avatar" :class="`status-${row.status}`">
                <el-icon><Monitor /></el-icon>
              </div>
              <div class="host-meta">
                <div class="host-name">{{ row.hostName }}</div>
                <div class="host-ip">{{ agentDisplayIP(row) }}</div>
                <div class="host-extra">
                  <span v-if="row.primaryPrivateIp">内网 {{ row.primaryPrivateIp }}</span>
                  <span v-if="row.primaryPublicIp">公网 {{ row.primaryPublicIp }}</span>
                </div>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="版本" width="158" align="center">
          <template #default="{ row }">
            <div class="version-cell">
              <span>{{ row.version || '-' }}</span>
              <el-tag class="agent-state-tag" size="small" effect="plain" :type="versionTagType(row.versionStatus)">
                {{ row.versionStatusText || '版本未知' }}
              </el-tag>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="110" align="center">
          <template #default="{ row }">
            <el-tag class="agent-state-tag" size="small" :type="statusTagType(row.status)" effect="light">
              {{ row.statusText }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column v-if="agentList.some(row => row.siteGatewayId)" label="站点接入" min-width="160">
          <template #default="{ row }">
            <span v-if="!row.siteGatewayId">直连</span>
            <template v-else>
              <RouterLink v-if="isAdmin" class="agent-site-link" :to="siteGatewayLocation(row.siteGatewayId)">
                {{ row.siteGatewayName || '站点网关' }}
              </RouterLink>
              <div v-else>{{ row.siteGatewayName || '站点网关' }}</div>
              <el-tag size="small" effect="plain" :type="row.siteGatewayStatus === 'online' ? 'success' : 'warning'">
                {{ row.siteGatewayStatus === 'online' ? '网关在线' : '链路中断' }}
              </el-tag>
              <div class="text-muted">{{ siteMetricLabel[row.siteMetricsStatus] || '指标待接入' }}</div>
            </template>
          </template>
        </el-table-column>

        <el-table-column label="监听端口" width="100" align="center" prop="listenPort" />

        <el-table-column label="安装进度" min-width="180">
          <template #default="{ row }">
            <div class="progress-cell">
              <el-progress
                :percentage="row.installProgress || 0"
                :stroke-width="8"
                :show-text="true"
                :color="progressColor(row)"
              />
              <div v-if="getAgentProgressStageDisplayText(row)" class="progress-stage">
                {{ getAgentProgressStageDisplayText(row) }}
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="健康状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag class="agent-state-tag" size="small" :type="healthTagType(row.healthStatus)" effect="plain">
              {{ healthStatusText(row.healthStatus) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="最后心跳" width="180">
          <template #default="{ row }">
            <div class="heartbeat-cell">
              <el-tag class="agent-state-tag" size="small" effect="plain" :type="heartbeatTagType(row.heartbeatStatus)">
                {{ row.heartbeatStatusText || '从未上报' }}
              </el-tag>
              <span>{{ row.lastHeartbeatAt || '-' }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="最后上报" width="170" prop="lastReportAt" />
        <el-table-column label="更新时间" width="170" prop="updateTime" />

        <el-table-column label="最近错误" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">
            <span v-if="row.lastError" class="error-text">{{ row.lastError }}</span>
            <span v-else-if="row.monitorMessage" class="monitor-message">{{ row.monitorMessage }}</span>
            <span v-else class="text-muted">-</span>
          </template>
        </el-table-column>

        <el-table-column label="治理建议" min-width="250">
          <template #default="{ row }">
            <div class="remediation-cell">
              <el-tag size="small" effect="light" :type="remediationTagType(row.remediationCode)">
                {{ remediationLabel(row.remediationCode) }}
              </el-tag>
              <span class="remediation-text">{{ row.remediationText || '运行正常' }}</span>
              <el-button
                v-if="row.upgradeEligible"
                link
                type="primary"
                size="small"
                :disabled="safeUpgradeSubmitting || hasActiveUpgrade"
                @click="handleSafeUpgrade([row.hostId])"
              >
                立即升级
              </el-button>
              <el-button
                v-else-if="row.needsAttention || row.remediationCode === 'inspect_error'"
                link
                type="primary"
                size="small"
                @click="openRemediationGuide(row)"
              >
                查看指引
              </el-button>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="230" fixed="right" align="center">
          <template #default="{ row }">
            <div class="action-buttons">
              <el-tooltip content="查看库存" placement="top">
                <el-button link class="action-btn action-view" @click="openInventory(row)">
                  <el-icon><View /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip v-if="!row.siteGatewayId" content="重新部署Agent" placement="top">
                <el-button link class="action-btn action-reinstall" @click="handleSingleReinstall(row)">
                  <el-icon><Refresh /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="处理指引" placement="top">
                <el-button link class="action-btn action-guide" @click="openRemediationGuide(row)">
                  <el-icon><Guide /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip v-if="!row.siteGatewayId" content="卸载Agent" placement="top">
                <el-button link class="action-btn action-delete" @click="handleSingleUninstall(row)">
                  <el-icon><Delete /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <div class="asset-table-footer">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="pagination.total"
          :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="loadAgentList"
          @current-change="loadAgentList"
        />
      </div>
    </div>

    <el-dialog
      v-if="!showSiteGateways"
      v-model="deployDialogVisible"
      title="部署 Agent"
      width="72%"
      class="responsive-dialog"
      @open="handleDeployDialogOpen"
    >
      <el-alert
        type="info"
        :closable="false"
        show-icon
        style="margin-bottom: 16px;"
        title="Linux 主机通过 SSH 自动部署，Windows 主机通过 WinRM 自动部署。未配置对应管理凭据的主机仍需手工安装。"
      />

      <div class="deploy-filter-bar">
        <el-input
          v-model="deploySearchKeyword"
          placeholder="搜索待部署主机..."
          clearable
          class="filter-input"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
      </div>

      <el-table
        ref="deployTableRef"
        :data="filteredDeployHosts"
        v-loading="deployLoading"
        @selection-change="handleDeploySelectionChange"
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        max-height="460"
      >
        <el-table-column type="selection" width="55" />
        <el-table-column label="主机" min-width="220">
          <template #default="{ row }">
              <div class="deploy-host-meta">
              <div class="deploy-host-name">{{ row.name }}</div>
              <div class="deploy-host-ip">{{ row.ip }}:{{ deployAccessPort(row) }}</div>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="系统" width="100" align="center">
          <template #default="{ row }">
            <el-tag type="success">{{ (row.osType || 'linux').toUpperCase() }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="采集方式" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="row.managementMode === 'agent' ? 'success' : 'info'">
              {{ row.managementModeText || row.managementMode || '-' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="业务分组" min-width="120" show-overflow-tooltip>
          <template #default="{ row }">
            <span>{{ row.groupName || '未分组' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="连接账号" width="130">
          <template #default="{ row }">
            <span>{{ row.osType === 'linux' ? (row.sshUser || '-') : 'WinRM凭据' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="当前采集状态" width="120" align="center">
          <template #default="{ row }">
            <el-tag :type="row.collectStatus === 'online' ? 'success' : row.collectStatus === 'offline' ? 'danger' : 'info'">
              {{ row.collectStatusText || row.collectStatus || '未知' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="现有Agent" width="140" align="center">
          <template #default="{ row }">
            <el-tag v-if="isRevokedAgentId(row.agentId)" type="warning">已吊销/可重装</el-tag>
            <el-tag v-else-if="hasActiveAgentIdentity(row)" type="success">已注册</el-tag>
            <span v-else class="text-muted">未部署</span>
          </template>
        </el-table-column>
      </el-table>

      <template #footer>
        <div class="dialog-footer">
          <span class="selection-count">已选择 {{ selectedDeployHostIds.length }} 台主机</span>
          <div>
            <el-button @click="deployDialogVisible = false">取消</el-button>
            <el-button class="black-button" :loading="deploySubmitting" @click="submitDeploy">
              开始部署
            </el-button>
          </div>
        </div>
      </template>
    </el-dialog>

    <el-drawer
      v-if="!showSiteGateways"
      v-model="inventoryDrawerVisible"
      size="56%"
      :title="inventoryTitle"
      destroy-on-close
    >
      <AgentInventoryPanel :inventory="inventory" :loading="inventoryLoading" />
    </el-drawer>

    <el-drawer
      v-if="!showSiteGateways"
      v-model="remediationDrawerVisible"
      :title="remediationDrawerTitle"
      size="480px"
      destroy-on-close
    >
      <div class="remediation-drawer">
        <div v-if="selectedRemediationAgent" class="remediation-host-summary">
          <div>
            <div class="remediation-host-name">{{ selectedRemediationAgent.hostName }}</div>
            <div class="remediation-host-ip">{{ agentDisplayIP(selectedRemediationAgent) }}</div>
          </div>
          <div class="remediation-host-tags">
            <el-tag size="small" :type="statusTagType(selectedRemediationAgent.status)">
              {{ selectedRemediationAgent.statusText }}
            </el-tag>
            <el-tag size="small" :type="heartbeatTagType(selectedRemediationAgent.heartbeatStatus)">
              {{ selectedRemediationAgent.heartbeatStatusText }}
            </el-tag>
          </div>
        </div>

        <el-alert
          v-if="selectedRemediationAgent?.lastError"
          type="error"
          :closable="false"
          show-icon
          title="最近错误"
          :description="selectedRemediationAgent.lastError"
        />

        <div class="remediation-step-title">建议处理顺序</div>
        <el-steps direction="vertical" :active="-1" class="remediation-steps">
          <el-step
            v-for="(step, index) in remediationSteps"
            :key="`${index}-${step.title}`"
            :title="step.title"
            :description="step.description"
          />
        </el-steps>

        <div class="remediation-tip">
          <el-icon><InfoFilled /></el-icon>
          <span>心跳恢复后再使用“安全升级”，系统会先做 SSH/WinRM 与 OpsHub 回连预检，不会直接卸载不满足条件的节点。</span>
        </div>

        <div v-if="selectedRemediationAgent?.upgradeEligible" class="remediation-drawer-actions">
          <el-button
            type="primary"
            :loading="safeUpgradeSubmitting"
            :disabled="hasActiveUpgrade"
            @click="handleSafeUpgrade([selectedRemediationAgent.hostId])"
          >
            安全升级此节点
          </el-button>
        </div>
      </div>
    </el-drawer>
    <AgentSiteGateways
      v-if="isAdmin"
      v-show="showSiteGateways"
      :active="showSiteGateways"
      :gateway-id="selectedGatewayId"
      @select="selectSiteGateway"
      @changed="loadAgentList"
    />
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from './components/AssetPageHeader.vue'
import { computed, h, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Connection,
  Plus,
  Search,
  Refresh,
  RefreshLeft,
  Monitor,
  View,
  Delete,
  UploadFilled,
  CircleCheck,
  WarningFilled,
  Guide,
  InfoFilled
} from '@element-plus/icons-vue'
import {
  deployAgents,
  getAgentGovernance,
  getAgentInventory,
  getAgentList,
  getAgentUpgrade,
  listAgentUpgrades,
  reinstallAgents,
  safeUpgradeAgents,
  uninstallAgents
} from '@/api/agent'
import type { AgentGovernanceSummary, AgentUpgradeBatch } from '@/api/agent'
import { getHostList } from '@/api/host'
import { usePermissionStore } from '@/stores/permission'
import AgentInventoryPanel from './components/AgentInventoryPanel.vue'
import AgentSiteGateways from './components/AgentSiteGateways.vue'
import AgentUpgradeTasks from './components/AgentUpgradeTasks.vue'
import AgentUpgradeConfirm from './components/AgentUpgradeConfirm.vue'
import { isUpgradeActive } from './agentUpgradePresentation'
import { getAgentProgressStageDisplayText } from './assetStatusPresentation'

interface AgentListItem {
  hostId: number
  siteGatewayId?: number
  siteGatewayName?: string
  siteGatewayStatus?: string
  siteMetricsStatus?: string
  hostName: string
  osType?: string
  ip: string
  hostIp?: string
  primaryPrivateIp?: string
  primaryPublicIp?: string
  version?: string
  status: string
  statusText: string
  listenPort: number
  installProgress: number
  installStage?: string
  installStageText?: string
  healthStatus?: string
  monitorMessage?: string
  lastHeartbeatAt?: string
  lastReportAt?: string
  updateTime?: string
  lastError?: string
  agentId?: string
  serviceName?: string
  currentVersion?: string
  versionStatus?: 'current' | 'outdated' | 'unknown'
  versionStatusText?: string
  heartbeatStatus?: 'fresh' | 'stale' | 'missing'
  heartbeatStatusText?: string
  upgradeEligible?: boolean
  upgradeBlockedReason?: string
  remediationCode?: string
  remediationText?: string
  needsAttention?: boolean
}

interface RemediationStep {
  title: string
  description: string
}

interface HostItem {
  id: number
  name: string
  groupName?: string
  ip: string
  port?: number
  managementPort?: number
  winrmPort?: number
  osType: string
  sshUser?: string
  credentialId?: number
  managementCredentialId?: number
  winrmCredentialId?: number
  managementMode?: string
  managementModeText?: string
  collectStatus?: string
  collectStatusText?: string
  agentId?: string
}

interface InventoryState {
  hostId: number
  privateIps: string[]
  publicIps: string[]
  publicIpHistory: any[]
  disks: any[]
  topProcesses: any[]
  topIoProcesses: any[]
  listeningPorts: any[]
  watchResults: any[]
  configSummary: {
    osRelease?: string
    kernel?: string
    arch?: string
    timezone?: string
    serviceManager?: string
    containerRuntime?: string
    agentVersion?: string
  }
  collectedAt?: string
}

const loading = ref(false)
const deployLoading = ref(false)
const deploySubmitting = ref(false)
const reinstallSubmitting = ref(false)
const uninstallSubmitting = ref(false)
const inventoryLoading = ref(false)
const governanceLoading = ref(false)
const safeUpgradeSubmitting = ref(false)
const upgradeBatches = ref<AgentUpgradeBatch[]>([])
const upgradeBatch = ref<AgentUpgradeBatch | null>(null)
const upgradeBatchId = ref<number>()
const upgradeTaskLoading = ref(false)
const upgradeDetailLoading = ref(false)
const upgradeLoadError = ref('')
const upgradeDetailError = ref('')
const upgradeUpdatedAt = ref('')
const upgradeDetailUpdatedAt = ref('')
const upgradeTasksRef = ref<InstanceType<typeof AgentUpgradeTasks>>()
const hasActiveUpgrade = computed(() => upgradeBatches.value.some(isUpgradeActive))
// The summary follows active work independently of the historical task open in the drawer.
const summaryUpgradeBatch = computed(() => upgradeBatches.value.find(isUpgradeActive) || upgradeBatches.value[0] || upgradeBatch.value)
let upgradePollTimer: ReturnType<typeof setTimeout> | undefined
let upgradePageDisposed = false
let upgradeTasksGeneration = 0
let upgradeDetailGeneration = 0
let pendingUpgradeRequest: { key: string; id: string } | undefined

const scheduleUpgradePoll = (retry = false) => {
  clearTimeout(upgradePollTimer)
  if (!upgradePageDisposed && (retry || hasActiveUpgrade.value)) {
    upgradePollTimer = setTimeout(() => { void refreshUpgradeTasks() }, retry ? 5000 : 2500)
  }
}

const selectUpgradeBatch = async (id: number) => {
  const request = ++upgradeDetailGeneration
  if (upgradeBatchId.value !== id) {
    upgradeBatch.value = null
    upgradeDetailError.value = ''
    upgradeDetailUpdatedAt.value = ''
  }
  upgradeBatchId.value = id
  upgradeDetailLoading.value = true
  try {
    const batch = await getAgentUpgrade(id)
    if (!upgradePageDisposed && request === upgradeDetailGeneration) {
      upgradeBatch.value = batch
      upgradeDetailError.value = ''
      upgradeDetailUpdatedAt.value = new Date().toISOString()
    }
  } catch {
    if (!upgradePageDisposed && request === upgradeDetailGeneration) {
      upgradeDetailError.value = '暂时无法更新任务详情，后台任务仍会继续，正在自动重试。'
      scheduleUpgradePoll(true)
    }
  } finally {
    if (!upgradePageDisposed && request === upgradeDetailGeneration) upgradeDetailLoading.value = false
  }
}

const refreshUpgradeTasks = async () => {
  if (upgradeTaskLoading.value || upgradePageDisposed) return
  upgradeTaskLoading.value = true
  const generation = upgradeTasksGeneration
  const previouslyActive = hasActiveUpgrade.value
  try {
    const batches = await listAgentUpgrades()
    if (upgradePageDisposed) return
    if (generation !== upgradeTasksGeneration) {
      scheduleUpgradePoll()
      return
    }
    upgradeBatches.value = [...(batches || [])].sort((a, b) => b.id - a.id)
    const id = upgradeBatchId.value && upgradeBatches.value.some(batch => batch.id === upgradeBatchId.value)
      ? upgradeBatchId.value : (upgradeBatches.value.find(isUpgradeActive) || upgradeBatches.value[0])?.id
    upgradeLoadError.value = ''
    upgradeUpdatedAt.value = new Date().toISOString()
    if (id) await selectUpgradeBatch(id)
    else {
      upgradeDetailGeneration++
      upgradeBatch.value = null
      upgradeBatchId.value = undefined
      upgradeDetailError.value = ''
      upgradeDetailUpdatedAt.value = ''
      upgradeDetailLoading.value = false
    }
    if (previouslyActive && !hasActiveUpgrade.value) await refreshAgentData()
    scheduleUpgradePoll(!!upgradeLoadError.value || !!upgradeDetailError.value)
  } catch {
    if (upgradePageDisposed) return
    if (generation !== upgradeTasksGeneration) {
      scheduleUpgradePoll()
      return
    }
    upgradeLoadError.value = '暂时无法更新升级任务，后台任务仍会继续，正在自动重试。'
    scheduleUpgradePoll(true)
  } finally {
    upgradeTaskLoading.value = false
  }
}

const deployDialogVisible = ref(false)
const permissions = usePermissionStore()
const isAdmin = computed(() => permissions.has('asset:site-gateway:manage'))
const route = useRoute()
const router = useRouter()
const showSiteGateways = computed(() => isAdmin.value && route.query.tab === 'site-gateways')
const selectedGatewayId = computed(() => {
  const value = route.query.gatewayId
  if (typeof value !== 'string' || !/^\d+$/.test(value)) return undefined
  const id = Number(value)
  return Number.isSafeInteger(id) && id > 0 ? id : undefined
})
const agentListLocation = computed(() => {
  const query = { ...route.query }
  delete query.tab
  delete query.gatewayId
  return { name: 'AssetAgents', query }
})
const siteGatewayLocation = (gatewayId?: number) => ({
  name: 'AssetAgents',
  query: {
    ...agentListLocation.value.query,
    tab: 'site-gateways',
    gatewayId: gatewayId?.toString()
  }
})
const workspaceTabs = computed(() => [
  { label: 'Agent 列表', to: agentListLocation.value, active: !showSiteGateways.value },
  { label: '站点网关', to: siteGatewayLocation(selectedGatewayId.value), active: showSiteGateways.value }
])
const selectSiteGateway = (id: number) => router.push(siteGatewayLocation(id))
const siteMetricLabel: Record<string, string> = {
  up: '指标正常', down: '指标抓取失败', missing: '暂无指标样本', unknown: '指标状态未知'
}
const inventoryDrawerVisible = ref(false)
const remediationDrawerVisible = ref(false)
const inventoryTitle = ref('主机库存')
const deploySearchKeyword = ref('')
const selectedRemediationAgent = ref<AgentListItem | null>(null)

const agentList = ref<AgentListItem[]>([])
const deployHosts = ref<HostItem[]>([])
const selectedDeployHostIds = ref<number[]>([])
const selectedAgentHostIds = ref<number[]>([])
const agentTableRef = ref()
const deployTableRef = ref()

const searchForm = reactive({
  keyword: '',
  status: '',
  versionStatus: '',
  heartbeatStatus: '',
  needsAttention: false
})

const governance = reactive<AgentGovernanceSummary>({
  currentVersion: '',
  totalHosts: 0,
  totalAgents: 0,
  healthy: 0,
  heartbeatStale: 0,
  heartbeatMissing: 0,
  error: 0,
  inProgress: 0,
  currentVersionCount: 0,
  outdated: 0,
  unknownVersion: 0,
  notInstalled: 0,
  safeUpgradeable: 0,
  blockedUpgrade: 0,
  needsAttention: 0,
  safeUpgradeableHostIds: []
})

const safeUpgradeDisabledReason = computed(() => {
  if (hasActiveUpgrade.value) return '已有升级任务执行中'
  if (governanceLoading.value) return '正在检查升级条件'
  if (governance.safeUpgradeable === 0) return governance.blockedUpgrade > 0
    ? '暂无可升级节点，请先处理阻断原因' : '暂无可升级节点'
  return ''
})

const pagination = reactive({
  page: 1,
  pageSize: 10,
  total: 0
})

const inventory = reactive<InventoryState>({
  hostId: 0,
  privateIps: [],
  publicIps: [],
  publicIpHistory: [],
  disks: [],
  topProcesses: [],
  topIoProcesses: [],
  listeningPorts: [],
  watchResults: [],
  configSummary: {},
  collectedAt: ''
})

const remediationDrawerTitle = computed(() => {
  return selectedRemediationAgent.value
    ? `${selectedRemediationAgent.value.hostName} · Agent 处理指引`
    : 'Agent 异常修复指引'
})

const remediationSteps = computed<RemediationStep[]>(() => {
  const row = selectedRemediationAgent.value
  if (!row) {
    return [
      { title: '定位异常节点', description: '使用版本状态和心跳状态筛选，优先处理心跳超时、异常及版本未知节点。' },
      { title: '检查双向连通', description: `确认管理端可通过 SSH/WinRM 连接主机，并确认主机可访问 ${window.location.origin}/health。` },
      { title: '恢复 Agent 服务', description: '检查 Agent 服务、配置文件中的 reportUrl 以及服务日志，先恢复稳定心跳。' },
      { title: '执行安全升级', description: '心跳恢复后使用安全升级；预检失败的节点会被跳过，不会卸载旧 Agent。' }
    ]
  }

  if (row.installStage === 'preflight' && row.status === 'error') {
    return [
      { title: '修复预检失败项', description: '根据上方的主机与地址检查回连，或核对 SSH/WinRM 的连接配置。' },
      { title: '重试部署', description: '连通性恢复后，在部署 Agent 中重新选择该主机。' }
    ]
  }

  switch (row.remediationCode) {
    case 'restore_heartbeat':
      return [
        { title: '检查主机连通性', description: `确认主机在线，并可访问 ${window.location.origin}/health。` },
        { title: '检查 Agent 服务', description: row.osType === 'windows' ? '在服务管理器中确认 OpsHubAgent 服务正在运行。' : '通过 systemctl 检查对应 opshub-agent 服务是否运行。' },
        { title: '核对回连配置', description: row.osType === 'windows' ? '检查 C:\\ProgramData\\OpsHubAgent\\config.json 中的 reportUrl。' : '检查 /opt/opshub-agent/config.json 中的 reportUrl。' },
        { title: '确认心跳恢复', description: '刷新列表，看到“心跳正常”后再执行安全升级。' }
      ]
    case 'inspect_error':
      return [
        { title: '查看最近错误', description: row.lastError || '在列表中确认最近一次生命周期或监控错误。' },
        { title: '验证管理凭据', description: row.osType === 'windows' ? '确认 WinRM 地址、端口和凭据有效。' : '确认 SSH 地址、端口、用户和凭据有效。' },
        { title: '检查服务与日志', description: '修复网络、权限或服务启动问题，避免直接反复重装。' },
        { title: '重新部署并验收', description: '问题修复后重新部署，确认版本、心跳和库存上报均恢复。' }
      ]
    case 'configure_management':
      return [
        { title: '补齐远程维护配置', description: row.osType === 'windows' ? '为主机配置可用的 WinRM 端口和凭据。' : '为主机配置 SSH 用户和 SSH 凭据。' },
        { title: '测试管理连接', description: '先在主机管理中测试连接，确保平台可以登录目标主机。' },
        { title: '验证 OpsHub 回连', description: `从目标主机访问 ${window.location.origin}/health。` },
        { title: '重新执行安全升级', description: '刷新治理概览，节点进入可升级状态后再提交。' }
      ]
    case 'upgrade':
      return [
        { title: '确认业务窗口', description: '升级会短暂重启 Agent，不会重启主机或业务服务。' },
        { title: '执行安全预检', description: '系统检查心跳、管理凭据、SSH/WinRM 和 OpsHub 回连地址。' },
        { title: '自动升级', description: `预检通过后更新到 ${row.currentVersion || governance.currentVersion}。` },
        { title: '核对结果', description: '刷新列表确认新版本、正常心跳及 100% 安装进度。' }
      ]
    case 'wait':
      return [
        { title: '等待当前任务', description: '当前部署、注册、重启或卸载任务尚未完成。' },
        { title: '刷新任务状态', description: '稍后刷新列表，避免并发提交第二个生命周期操作。' },
        { title: '处理超时', description: '若长时间无进展，再查看最近错误并检查管理连接。' }
      ]
    default:
      return [
        { title: '检查当前状态', description: row.remediationText || '当前 Agent 运行正常。' },
        { title: '保持版本一致', description: `目标版本为 ${row.currentVersion || governance.currentVersion || '-'}。` },
        { title: '持续观察心跳', description: '心跳超过 3 分钟未更新时会进入需要处理状态。' }
      ]
  }
})

const filteredDeployHosts = computed(() => {
  const keyword = deploySearchKeyword.value.trim().toLowerCase()
  return deployHosts.value.filter(item => {
    if (!keyword) {
      return true
    }
    return [item.name, item.ip, item.sshUser, item.osType]
      .filter(Boolean)
      .some(value => String(value).toLowerCase().includes(keyword))
  })
})

const isRevokedAgentId = (agentId?: string) => {
  return String(agentId || '').trim().startsWith('revoked:')
}

const hasActiveAgentIdentity = (item: HostItem) => {
  return !!item.agentId && !isRevokedAgentId(item.agentId)
}

const agentDisplayIP = (row: AgentListItem) => {
  return row.ip || row.hostIp || row.primaryPrivateIp || row.primaryPublicIp || '-'
}

const loadGovernance = async () => {
  governanceLoading.value = true
  try {
    const data = await getAgentGovernance()
    Object.assign(governance, data || {})
    governance.safeUpgradeableHostIds = data?.safeUpgradeableHostIds || []
  } finally {
    governanceLoading.value = false
  }
}

const loadAgentList = async () => {
  loading.value = true
  try {
    const res = await getAgentList({
      page: pagination.page,
      pageSize: pagination.pageSize,
      keyword: searchForm.keyword,
      status: searchForm.status,
      versionStatus: searchForm.versionStatus,
      heartbeatStatus: searchForm.heartbeatStatus,
      needsAttention: searchForm.needsAttention || undefined
    })
    agentList.value = res.list || []
    pagination.total = res.total || 0
    selectedAgentHostIds.value = []
    await nextTick()
    agentTableRef.value?.clearSelection?.()
  } finally {
    loading.value = false
  }
}

const refreshAgentData = async () => {
  await loadAgentList()
  await loadGovernance()
}

const loadDeployHosts = async () => {
  deployLoading.value = true
  try {
    const res = await getHostList({
      page: 1,
      pageSize: 500
    })
    const list = (res.list || []) as HostItem[]
    deployHosts.value = list.filter(item => {
      if (hasActiveAgentIdentity(item)) {
        return false
      }

      if (item.osType === 'linux') {
        return !!item.sshUser && !!(item.credentialId || item.managementCredentialId)
      }

      if (item.osType === 'windows') {
        return !!(item.winrmCredentialId ?? (item.managementMode === 'agent' ? item.managementCredentialId : 0))
      }

      return false
    })
  } finally {
    deployLoading.value = false
  }
}

const deployAccessPort = (row: HostItem) => {
  if (row.osType === 'windows') {
    return row.winrmPort || row.managementPort || 5985
  }
  return row.port || 22
}

const openDeployDialog = async () => {
  deployDialogVisible.value = true
}

const handleDeployDialogOpen = async () => {
  selectedDeployHostIds.value = []
  deploySearchKeyword.value = ''
  await nextTick()
  deployTableRef.value?.clearSelection?.()
  await loadDeployHosts()
}

const handleDeploySelectionChange = (rows: HostItem[]) => {
  selectedDeployHostIds.value = rows.map(item => item.id)
}

const handleAgentSelectionChange = (rows: AgentListItem[]) => {
  selectedAgentHostIds.value = rows.map(item => item.hostId)
}

const submitDeploy = async () => {
  if (!selectedDeployHostIds.value.length) {
    ElMessage.warning('请选择要部署的主机')
    return
  }

  deploySubmitting.value = true
  try {
    const jobs = await deployAgents({ hostIds: selectedDeployHostIds.value })
    const submittedCount = Array.isArray(jobs) ? jobs.length : selectedDeployHostIds.value.length

    ElMessage.success(`部署任务已提交 ${submittedCount} 台，后台执行中`)
    deployDialogVisible.value = false
    await refreshAgentData()
  } finally {
    deploySubmitting.value = false
  }
}

const runUninstall = async (hostIds: number[], successMessage: string) => {
  uninstallSubmitting.value = true
  try {
    const jobs = await uninstallAgents({ hostIds })
    const successCount = Array.isArray(jobs)
      ? jobs.filter((item: any) => item.status !== 'failed').length
      : 0
    const failedCount = Array.isArray(jobs)
      ? jobs.filter((item: any) => item.status === 'failed').length
      : 0

    ElMessage.success(`${successMessage}，成功 ${successCount} 台，失败 ${failedCount} 台`)
    await refreshAgentData()
  } finally {
    uninstallSubmitting.value = false
  }
}

const runReinstall = async (hostIds: number[], successMessage: string) => {
  reinstallSubmitting.value = true
  try {
    const jobs = await reinstallAgents({ hostIds })
    const submittedCount = Array.isArray(jobs) ? jobs.length : hostIds.length

    ElMessage.success(`${successMessage}，已提交 ${submittedCount} 台，后台执行中`)
    await refreshAgentData()
  } finally {
    reinstallSubmitting.value = false
  }
}

const handleSafeUpgrade = async (hostIds?: number[]) => {
  if (safeUpgradeSubmitting.value || hasActiveUpgrade.value) return
  const targets = hostIds?.length ? hostIds : governance.safeUpgradeableHostIds
  if (!targets.length) {
    ElMessage.info('当前没有满足安全升级条件的 Agent')
    return
  }

  safeUpgradeSubmitting.value = true
  try {
    await ElMessageBox.confirm(
      h(AgentUpgradeConfirm, {
        version: governance.currentVersion,
        scope: hostIds?.length ? '指定主机' : '当前全部可安全升级主机',
        targets: targets.map(id => ({ id, name: agentList.value.find(agent => agent.hostId === id)?.hostName || `主机 #${id}` })),
      }),
      '安全升级确认',
      {
        confirmButtonText: '开始预检并升级',
        cancelButtonText: '取消',
        customClass: 'agent-upgrade-confirm-dialog',
      }
    )
    const key = [...targets].sort((a, b) => a - b).join(',')
    if (pendingUpgradeRequest?.key !== key) {
      pendingUpgradeRequest = { key, id: globalThis.crypto?.randomUUID?.() || `${Date.now()}-${Math.random().toString(36).slice(2)}` }
    }
    const result = await safeUpgradeAgents({ hostIds: targets, requestId: pendingUpgradeRequest.id })
    pendingUpgradeRequest = undefined
    upgradeTasksGeneration++
    upgradeDetailGeneration++
    upgradeBatch.value = result
    upgradeBatchId.value = result.id
    upgradeBatches.value = [result, ...upgradeBatches.value.filter(batch => batch.id !== result.id)]
    upgradeDetailLoading.value = false
    upgradeLoadError.value = ''
    upgradeDetailError.value = ''
    upgradeUpdatedAt.value = new Date().toISOString()
    upgradeDetailUpdatedAt.value = upgradeUpdatedAt.value
    remediationDrawerVisible.value = false
    ElMessage.success(`升级任务 #${result.id} 已保存，共 ${result.total} 台，后台预检并执行`)
    scheduleUpgradePoll()
    await nextTick()
    upgradeTasksRef.value?.openDetails(result.id)
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') {
      // A lost response can follow a committed submission. Reload saved tasks;
      // an explicit retry with the same hosts reuses the same request ID.
      await refreshUpgradeTasks()
    }
  } finally {
    safeUpgradeSubmitting.value = false
  }
}

const handleBatchReinstall = async () => {
  if (!selectedAgentHostIds.value.length) {
    ElMessage.warning('请选择要重新部署的 Agent')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要重新部署这 ${selectedAgentHostIds.value.length} 台主机上的 Agent 吗？系统会先卸载旧 Agent 再部署新版本。`,
      '重部署确认',
      {
        type: 'warning',
        confirmButtonText: '确认重部署',
        cancelButtonText: '取消'
      }
    )

    await runReinstall(selectedAgentHostIds.value, '批量重部署')
  } catch {
    return
  }
}

const handleBatchUninstall = async () => {
  if (!selectedAgentHostIds.value.length) {
    ElMessage.warning('请选择要卸载的 Agent')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要批量卸载这 ${selectedAgentHostIds.value.length} 台主机上的 Agent 吗？`,
      '批量卸载确认',
      {
        type: 'warning',
        confirmButtonText: '确认卸载',
        cancelButtonText: '取消'
      }
    )

    await runUninstall(selectedAgentHostIds.value, '批量卸载任务已提交')
  } catch {
    return
  }
}

const handleSingleReinstall = async (row: AgentListItem) => {
  try {
    await ElMessageBox.confirm(
      `确定要重新部署主机 "${row.hostName}" 上的 Agent 吗？系统会先卸载旧 Agent 再部署新版本。`,
      '重部署确认',
      {
        type: 'warning',
        confirmButtonText: '确认重部署',
        cancelButtonText: '取消'
      }
    )

    await runReinstall([row.hostId], `主机 ${row.hostName} 重部署`)
  } catch {
    return
  }
}

const handleSingleUninstall = async (row: AgentListItem) => {
  try {
    await ElMessageBox.confirm(
      `确定要卸载主机 "${row.hostName}" 上的 Agent 吗？`,
      '卸载确认',
      {
        type: 'warning',
        confirmButtonText: '确认卸载',
        cancelButtonText: '取消'
      }
    )

    await runUninstall([row.hostId], `主机 ${row.hostName} 卸载任务已提交`)
  } catch {
    return
  }
}

const openInventory = async (row: AgentListItem) => {
  inventoryDrawerVisible.value = true
  inventoryTitle.value = `${row.hostName} 库存详情`
  inventoryLoading.value = true
  try {
    const data = await getAgentInventory(row.hostId)
    inventory.hostId = data.hostId || row.hostId
    inventory.privateIps = data.privateIps || []
    inventory.publicIps = data.publicIps || []
    inventory.publicIpHistory = data.publicIpHistory || []
    inventory.disks = data.disks || []
    inventory.topProcesses = data.topProcesses || []
    inventory.topIoProcesses = data.topIoProcesses || []
    inventory.listeningPorts = data.listeningPorts || []
    inventory.watchResults = data.watchResults || []
    inventory.configSummary = data.configSummary || {}
    inventory.collectedAt = data.collectedAt || ''
  } finally {
    inventoryLoading.value = false
  }
}

const handleSearch = () => {
  pagination.page = 1
  loadAgentList()
}

const showAllAgents = () => {
  searchForm.status = ''
  searchForm.versionStatus = ''
  searchForm.heartbeatStatus = ''
  searchForm.needsAttention = false
  handleSearch()
}

const filterHealthyAgents = () => {
  searchForm.status = 'running'
  searchForm.versionStatus = ''
  searchForm.heartbeatStatus = 'fresh'
  searchForm.needsAttention = false
  handleSearch()
}

const filterOutdatedAgents = () => {
  searchForm.status = ''
  searchForm.versionStatus = 'outdated'
  searchForm.heartbeatStatus = ''
  searchForm.needsAttention = false
  handleSearch()
}

const filterAgentsNeedingAttention = () => {
  searchForm.keyword = ''
  searchForm.status = ''
  searchForm.versionStatus = ''
  searchForm.heartbeatStatus = ''
  searchForm.needsAttention = true
  handleSearch()
}

const openRemediationGuide = (row?: AgentListItem) => {
  selectedRemediationAgent.value = row || null
  remediationDrawerVisible.value = true
}

const handleReset = () => {
  searchForm.keyword = ''
  searchForm.status = ''
  searchForm.versionStatus = ''
  searchForm.heartbeatStatus = ''
  searchForm.needsAttention = false
  handleSearch()
}

const statusTagType = (status: string) => {
  switch (status) {
    case 'running':
      return 'success'
    case 'waiting_register':
    case 'deploying':
      return 'warning'
    case 'offline':
    case 'error':
      return 'danger'
    default:
      return 'info'
  }
}

const healthTagType = (status?: string) => {
  switch (status) {
    case 'healthy':
      return 'success'
    case 'collecting':
      return 'primary'
    case 'degraded':
      return 'warning'
    default:
      return 'info'
  }
}

const healthStatusText = (status?: string) => {
  switch (status) {
    case 'healthy':
      return '健康'
    case 'collecting':
      return '采集中'
    case 'degraded':
      return '告警'
    default:
      return '未知'
  }
}

const versionTagType = (status?: string) => {
  switch (status) {
    case 'current':
      return 'success'
    case 'outdated':
      return 'warning'
    default:
      return 'info'
  }
}

const heartbeatTagType = (status?: string) => {
  switch (status) {
    case 'fresh':
      return 'success'
    case 'stale':
      return 'danger'
    default:
      return 'info'
  }
}

const remediationTagType = (code?: string) => {
  switch (code) {
    case 'none':
      return 'success'
    case 'upgrade':
      return 'primary'
    case 'wait':
      return 'warning'
    case 'restore_heartbeat':
    case 'inspect_error':
      return 'danger'
    default:
      return 'warning'
  }
}

const remediationLabel = (code?: string) => {
  switch (code) {
    case 'none':
      return '正常'
    case 'upgrade':
      return '可升级'
    case 'restore_heartbeat':
      return '恢复心跳'
    case 'inspect_error':
      return '排查异常'
    case 'wait':
      return '等待任务'
    case 'configure_management':
      return '补齐配置'
    case 'redeploy':
      return '重新部署'
    default:
      return '待处理'
  }
}

const progressColor = (row: AgentListItem) => {
  if (row.healthStatus === 'collecting') {
    return '#409eff'
  }
  switch (row.status) {
    case 'running':
      return '#67c23a'
    case 'error':
    case 'offline':
      return '#f56c6c'
    default:
      return '#409eff'
  }
}

onMounted(() => {
  refreshAgentData()
  void refreshUpgradeTasks()
})

onUnmounted(() => {
  upgradePageDisposed = true
  upgradeDetailGeneration++
  clearTimeout(upgradePollTimer)
})
</script>

<style scoped>
.safe-upgrade-action { display: inline-flex; align-items: center; }
.safe-upgrade-action :deep(.el-button--primary:not(.is-disabled)), :global(.agent-upgrade-confirm-dialog .el-button--primary) {
  --upgrade-action-color: color-mix(in srgb, var(--el-color-primary) 55%, var(--el-text-color-primary));
  --el-button-bg-color: var(--upgrade-action-color);
  --el-button-border-color: var(--upgrade-action-color);
  --el-button-text-color: var(--el-bg-color);
  --el-button-hover-bg-color: var(--upgrade-action-color);
  --el-button-hover-border-color: var(--upgrade-action-color);
  --el-button-hover-text-color: var(--el-bg-color);
  --el-button-active-bg-color: var(--upgrade-action-color);
  --el-button-active-border-color: var(--upgrade-action-color);
  --el-button-active-text-color: var(--el-bg-color);
}
:global(.agent-upgrade-confirm-dialog) { --upgrade-action-color: color-mix(in srgb, var(--el-color-primary) 55%, var(--el-text-color-primary)); width: min(520px, calc(100vw - 32px)); max-width: none; }
:global(.agent-upgrade-confirm-dialog .el-button:not(.el-button--primary)) { --el-button-hover-text-color: var(--upgrade-action-color); --el-button-active-text-color: var(--upgrade-action-color); }
.agents-page-container {
  padding: 0;
}

.agent-workspace-nav {
  display: flex;
  gap: 24px;
  margin-bottom: 12px;
  padding: 0 16px;
  border-radius: 8px;
  background: var(--el-bg-color);
  box-shadow: 0 2px 12px rgb(0 0 0 / 4%);
}

.agent-workspace-nav a {
  display: inline-flex;
  align-items: center;
  min-height: 42px;
  padding: 0 4px;
  border-bottom: 2px solid transparent;
  color: var(--el-text-color-regular);
  font-size: 14px;
  text-decoration: none;
}

.agent-workspace-nav a[aria-current] {
  border-color: #d4af37;
  color: var(--el-text-color-primary);
  font-weight: 600;
}

.agent-workspace-nav a:focus-visible,
.agent-site-link:focus-visible {
  outline: 2px solid var(--el-color-primary);
  outline-offset: 2px;
}

.agent-site-link {
  display: block;
  width: fit-content;
  color: var(--el-color-primary);
}

.agent-site-link:hover {
  text-decoration: underline;
}

.governance-panel {
  margin-bottom: 16px;
  padding: 16px;
  border: 1px solid #e5e7eb;
  border-radius: 12px;
  background: #fff;
}

.governance-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 16px;
}

.governance-title {
  color: #111827;
  font-size: 16px;
  font-weight: 700;
}

.governance-subtitle {
  margin-top: 4px;
  color: #6b7280;
  font-size: 12px;
}

.governance-cards {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.governance-card {
  display: flex;
  min-width: 0;
  padding: 14px;
  gap: 12px;
  text-align: left;
  border: 1px solid #edf0f5;
  border-radius: 14px;
  background: #fafbfc;
  cursor: pointer;
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.governance-card:hover {
  border-color: #c7d2fe;
  box-shadow: 0 8px 22px rgb(15 23 42 / 8%);
  transform: translateY(-1px);
}

.governance-card-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  flex: 0 0 38px;
  border-radius: 11px;
  font-size: 19px;
}

.card-icon-total {
  color: #2563eb;
  background: #eff6ff;
}

.card-icon-healthy {
  color: #15803d;
  background: #ecfdf3;
}

.card-icon-upgrade {
  color: #b45309;
  background: #fffbeb;
}

.card-icon-warning {
  color: #dc2626;
  background: #fef2f2;
}

.governance-card-content {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.governance-card-label {
  color: #6b7280;
  font-size: 12px;
}

.governance-card-value {
  margin: 2px 0;
  color: #111827;
  font-size: 24px;
  font-weight: 700;
  line-height: 1.15;
}

.governance-card-meta {
  overflow: hidden;
  color: #9ca3af;
  font-size: 11px;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.safe-upgrade-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-top: 14px;
  padding: 10px 12px;
  color: #64748b;
  border: 1px solid #e2e8f0;
  border-radius: 11px;
  background: #f8fafc;
  font-size: 12px;
}

.safe-upgrade-banner.ready {
  color: #1d4ed8;
  border-color: #bfdbfe;
  background: #eff6ff;
}

.safe-upgrade-message {
  display: flex;
  align-items: center;
  gap: 7px;
}

.action-buttons {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
}

.action-btn {
  width: 28px;
  height: 28px;
  border-radius: 8px;
  transition: all 0.2s ease;
}

.action-btn:hover {
  transform: translateY(-1px);
}

.action-view:hover {
  background: #eff6ff;
  color: #2563eb;
}

.action-reinstall:hover {
  background: #fffbeb;
  color: #d97706;
}

.action-guide:hover {
  color: #7c3aed;
  background: #f5f3ff;
}

.action-delete:hover {
  background: #fef2f2;
  color: #dc2626;
}

.host-cell {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 12px;
}

.host-avatar {
  width: 38px;
  height: 38px;
  min-width: 38px;
  min-height: 38px;
  flex: 0 0 38px;
  box-sizing: border-box;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  background: linear-gradient(135deg, #64748b, #334155);
}

.host-avatar.status-running {
  background: linear-gradient(135deg, #16a34a, #15803d);
}

.host-avatar.status-offline,
.host-avatar.status-error {
  background: linear-gradient(135deg, #ef4444, #dc2626);
}

.host-avatar.status-deploying,
.host-avatar.status-waiting_register {
  background: linear-gradient(135deg, #f59e0b, #d97706);
}

.host-meta {
  display: flex;
  min-width: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 2px;
}

.host-name {
  max-width: 100%;
  overflow: hidden;
  font-weight: 600;
  color: #111827;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host-ip {
  color: #4b5563;
  font-size: 13px;
}

.host-extra {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  color: #6b7280;
  font-size: 12px;
}

.progress-cell {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.progress-stage {
  color: #6b7280;
  font-size: 12px;
}

.version-cell,
.heartbeat-cell,
.remediation-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
}

.version-cell,
.heartbeat-cell {
  color: #4b5563;
  font-size: 12px;
}

.agent-state-tag {
  width: 68px;
  min-width: 68px;
  height: 24px;
  box-sizing: border-box;
  justify-content: center;
  padding: 0 8px;
}

.remediation-cell {
  align-items: flex-start;
}

.remediation-text {
  color: #4b5563;
  font-size: 12px;
  line-height: 1.45;
}

.error-text {
  color: #dc2626;
}

.monitor-message {
  color: #2563eb;
}

.deploy-filter-bar {
  margin-bottom: 16px;
}

.deploy-host-meta {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.deploy-host-name {
  font-weight: 600;
  color: #111827;
}

.deploy-host-ip {
  color: #6b7280;
  font-size: 13px;
}

.dialog-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.selection-count {
  color: #6b7280;
  font-size: 13px;
}

.inventory-container {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.inventory-section {
  padding: 18px;
  border-radius: 16px;
  background: #fff;
  border: 1px solid #ebeef5;
}

.inventory-section-title {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 14px;
  font-size: 15px;
  font-weight: 600;
  color: #111827;
}

.remediation-drawer {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.remediation-drawer :deep(.el-alert__description) {
  overflow-wrap: anywhere;
}

.remediation-host-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px;
  border: 1px solid #e5e7eb;
  border-radius: 12px;
  background: #f8fafc;
}

.remediation-host-name {
  color: #111827;
  font-weight: 700;
}

.remediation-host-ip {
  margin-top: 3px;
  color: #6b7280;
  font-size: 12px;
}

.remediation-host-tags {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
  flex-wrap: wrap;
}

.remediation-step-title {
  color: #111827;
  font-size: 14px;
  font-weight: 700;
}

.remediation-steps {
  padding: 0 8px;
}

.remediation-tip {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 12px;
  color: #1e40af;
  border-radius: 10px;
  background: #eff6ff;
  font-size: 12px;
  line-height: 1.6;
}

.remediation-drawer-actions {
  display: flex;
  justify-content: flex-end;
}

.inventory-ip-group {
  display: flex;
  gap: 12px;
  margin-bottom: 12px;
}

.inventory-ip-label {
  width: 56px;
  color: #6b7280;
  font-size: 13px;
}

.inventory-ip-tags {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.inventory-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 20px;
}

.black-button {
  background: #111827;
  border-color: #111827;
  color: #fff;
}

.black-button:hover {
  background: #1f2937;
  border-color: #1f2937;
}

.reset-btn {
  border-color: #d0d5dd;
}

.text-muted {
  color: #9ca3af;
}

@media (max-width: 1200px) {
  .inventory-grid {
    grid-template-columns: 1fr;
  }

  .governance-cards {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .dialog-footer {
    flex-direction: column;
    align-items: stretch;
  }

  .governance-heading,
  .safe-upgrade-banner,
  .remediation-host-summary {
    align-items: stretch;
    flex-direction: column;
  }

  .governance-cards {
    grid-template-columns: 1fr;
  }

  .remediation-host-tags {
    justify-content: flex-start;
  }
}
</style>
