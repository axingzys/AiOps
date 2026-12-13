<template>
  <div class="alert-logs-container">
    <AssetPageHeader title="告警日志" description="查看域名、主机、数据库备份恢复和 Kubernetes 告警的发送历史与状态">
      <template #icon><el-icon><Document /></el-icon></template>
      <template #actions>
        <el-button :icon="Refresh" :loading="loading" @click="loadData">刷新</el-button>
      </template>
    </AssetPageHeader>

    <!-- 统计卡片 -->
    <div class="monitor-summary">
      <div class="stat-card">
        <div class="stat-icon stat-icon-primary" aria-hidden="true">
          <el-icon><List /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">总告警数</div>
          <div class="stat-value">{{ stats.totalAlerts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-success" aria-hidden="true">
          <el-icon><CircleCheck /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">发送成功</div>
          <div class="stat-value">{{ stats.successSent }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-danger" aria-hidden="true">
          <el-icon><CircleClose /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">发送失败</div>
          <div class="stat-value">{{ stats.failedSent }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-warning" aria-hidden="true">
          <el-icon><Warning /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">今日告警</div>
          <div class="stat-value">{{ stats.todayAlerts }}</div>
        </div>
      </div>
    </div>

    <!-- 搜索栏 -->
    <div class="asset-filter-bar">
      <div class="asset-filter-fields">
        <el-input
          v-model="searchForm.keyword"
          placeholder="搜索资源名称/IP/消息..."
          clearable
          class="asset-filter-search"
          @change="handleSearch"
        >
          <template #prefix>
            <el-icon class="search-icon"><Search /></el-icon>
          </template>
        </el-input>

        <el-select
          v-model="searchForm.resourceType"
          placeholder="资源类型"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="域名监控" value="domain" />
          <el-option label="可用性监控" value="availability" />
          <el-option label="网络设备" value="network_device" />
          <el-option label="主机监控" value="host" />
          <el-option label="应用日志监控" value="application_logs" />
          <el-option label="数据库备份" value="database_backup" />
          <el-option label="Kubernetes 集群" value="kubernetes_cluster" />
          <el-option label="Kubernetes 节点" value="kubernetes_node" />
          <el-option label="Kubernetes 命名空间" value="kubernetes_namespace" />
          <el-option label="Kubernetes 工作负载" value="kubernetes_workload" />
          <el-option label="Kubernetes Pod" value="kubernetes_pod" />
        </el-select>

        <el-select
          v-model="searchForm.alertType"
          placeholder="告警类型"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="域名无法访问" value="domain_down" />
          <el-option label="服务不可用" value="availability_down" />
          <el-option label="服务持续不可用" value="availability_repeat" />
          <el-option label="服务已恢复" value="availability_recovered" />
          <el-option label="关键接口掉线" value="network_link_down" />
          <el-option label="关键接口恢复" value="network_link_recovered" />
          <el-option label="网络设备 CPU 过高" value="network_device_cpu_high" />
          <el-option label="网络设备内存过高" value="network_device_memory_high" />
          <el-option label="网络设备温度过高" value="network_device_temp_high" />
          <el-option label="网络设备重启" value="network_device_reboot" />
          <el-option label="网络设备硬件异常" value="network_device_hardware_abnormal" />
          <el-option label="关键接口利用率过高" value="network_port_utilization_high" />
          <el-option label="关键接口错包丢包" value="network_port_errors_high" />
          <el-option label="VPN 地址池占用过高" value="network_vpn_pool_high" />
          <el-option label="网络设备证书临期" value="network_cert_expiring" />
          <el-option label="防火墙配置未保存" value="network_config_unsaved" />
          <el-option label="PPPoE 拨号中断" value="network_pppoe_down" />
          <el-option label="外网 IP 变更" value="network_public_ip_changed" />
          <el-option label="IPsec 隧道中断" value="network_ipsec_down" />
          <el-option label="服务证书即将到期" value="availability_certificate" />
          <el-option label="响应时间过高" value="high_response_time" />
          <el-option label="SSL证书即将过期" value="ssl_expiring" />
          <el-option label="SSL证书已过期" value="ssl_expired" />
          <el-option label="SSL证书无效" value="ssl_invalid" />
          <el-option label="CPU使用率过高" value="high_cpu_usage" />
          <el-option label="内存使用率过高" value="high_memory_usage" />
          <el-option label="磁盘使用率过高" value="high_disk_usage" />
          <el-option label="Agent离线" value="agent_offline" />
          <el-option label="数据库备份失败" value="database_backup_failed" />
          <el-option label="无近期成功备份" value="database_backup_no_recent_success" />
          <el-option label="RPO 超时" value="database_backup_rpo_breached" />
          <el-option label="备份链异常" value="database_backup_chain_broken" />
          <el-option label="恢复演练过期" value="database_restore_drill_stale" />
          <el-option label="Runner 不可用" value="database_backup_runner_unavailable" />
          <el-option label="节点 NotReady" value="kubernetes_node_not_ready" />
          <el-option label="节点 CPU 过高" value="kubernetes_node_cpu_high" />
          <el-option label="节点内存过高" value="kubernetes_node_memory_high" />
          <el-option label="Pod 重启增长" value="kubernetes_pod_restarts_high" />
          <el-option label="工作负载不可用副本" value="kubernetes_workload_unavailable_replicas" />
          <el-option label="Prometheus Target Down" value="kubernetes_target_down" />
        </el-select>

        <el-select
          v-model="searchForm.status"
          placeholder="发送状态"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="成功" value="success" />
          <el-option label="失败" value="failed" />
        </el-select>
      </div>

      <div class="asset-filter-actions">
        <el-button
          :icon="Filter"
          :aria-expanded="advancedFiltersOpen"
          aria-controls="alert-log-advanced-filters"
          @click="advancedFiltersOpen = !advancedFiltersOpen"
        >
          高级筛选<span v-if="advancedFilterCount">（{{ advancedFilterCount }}）</span>
        </el-button>
        <el-button :icon="RefreshLeft" @click="handleReset">重置</el-button>
      </div>
      <div
        v-show="advancedFiltersOpen"
        id="alert-log-advanced-filters"
        class="asset-filter-fields alert-log-advanced-filters"
        role="group"
        aria-label="Kubernetes 告警筛选"
      >
        <el-select
          v-model="searchForm.clusterId"
          placeholder="K8s 集群"
          aria-label="K8s 集群"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option
            v-for="cluster in clusters"
            :key="cluster.id"
            :label="cluster.alias || cluster.name || `#${cluster.id}`"
            :value="String(cluster.id)"
          />
        </el-select>

        <el-input
          v-model="searchForm.namespace"
          placeholder="命名空间"
          aria-label="命名空间"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        />

        <el-select
          v-model="searchForm.kind"
          placeholder="工作负载类型"
          aria-label="工作负载类型"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        >
          <el-option label="Deployment" value="Deployment" />
          <el-option label="StatefulSet" value="StatefulSet" />
          <el-option label="DaemonSet" value="DaemonSet" />
        </el-select>

        <el-input
          v-model="searchForm.kubernetesResourceName"
          placeholder="K8s 资源名"
          aria-label="K8s 资源名"
          clearable
          class="asset-filter-select"
          @change="handleSearch"
        />
      </div>
    </div>

    <!-- 表格容器 -->
    <div class="asset-table-panel">
      <el-table
        :data="tableData"
        v-loading="loading"
        class="asset-list-table"
      >

        <el-table-column label="资源" min-width="220">
          <template #default="{ row }">
            <div class="resource-cell">
              <div class="resource-name">{{ getResourceName(row) }}</div>
              <div class="resource-meta">
                <span>{{ getResourceTypeName(row.resourceType) }}</span>
                <span v-if="getKubernetesTargetSummary(row)">· {{ getKubernetesTargetSummary(row) }}</span>
                <span v-else-if="getResourceTarget(row)">· {{ getResourceTarget(row) }}</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="告警类型" width="140" align="center">
          <template #default="{ row }">
            <el-tag :type="getAlertTypeColor(row.alertType)" effect="dark">
              {{ getAlertTypeName(row.alertType) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="指标" width="140" align="center">
          <template #default="{ row }">
            <span>{{ getMetricName(row.metric) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="告警消息" prop="message" min-width="250" show-overflow-tooltip />

        <el-table-column label="发送通道" width="120" align="center">
          <template #default="{ row }">
            <span v-if="row.channelType">{{ getChannelTypeName(row.channelType) }}</span>
            <span v-else style="color: #ccc;">-</span>
          </template>
        </el-table-column>

        <el-table-column label="发送状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag v-if="row.status === 'success'" type="success" effect="dark">成功</el-tag>
            <el-tag v-else-if="row.status === 'failed'" type="danger" effect="dark">失败</el-tag>
            <el-tag v-else type="warning" effect="dark">待发送</el-tag>
          </template>
        </el-table-column>

        <el-table-column label="发送时间" prop="sentAt" width="180">
          <template #default="{ row }">
            <span>{{ formatDateTime(row.sentAt) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="120" fixed="right" align="center">
          <template #default="{ row }">
            <div class="asset-row-actions">
              <el-tooltip content="查看详情" placement="top">
                <el-button link class="monitor-icon-action" aria-label="查看详情" @click="handleView(row)">
                  <el-icon><View /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="asset-table-footer">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="pagination.total"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="handleSizeChange"
          @current-change="handlePageChange"
        />
      </div>
    </div>

    <!-- 详情对话框 -->
    <el-dialog
      v-model="detailDialogVisible"
      title="告警日志详情"
      width="900px"
      class="detail-dialog"
    >
      <div v-if="currentLog" class="detail-content">
        <div class="detail-toolbar">

        </div>

        <div class="detail-info">
          <div class="info-item">
            <span class="info-label">{{ getResourceTypeName(currentLog.resourceType) }}:</span>
            <span class="info-value">{{ getResourceName(currentLog) }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">目标:</span>
            <span class="info-value">{{ getResourceTarget(currentLog) || '-' }}</span>
          </div>
          <div v-if="isKubernetesResource(currentLog.resourceType)" class="info-item">
            <span class="info-label">K8s定位:</span>
            <span class="info-value">{{ getKubernetesTargetSummary(currentLog) || getResourceTarget(currentLog) || '-' }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">告警类型:</span>
            <el-tag :type="getAlertTypeColor(currentLog.alertType)" effect="dark">
              {{ getAlertTypeName(currentLog.alertType) }}
            </el-tag>
          </div>
          <div class="info-item">
            <span class="info-label">发送状态:</span>
            <el-tag v-if="currentLog.status === 'success'" type="success" effect="dark">成功</el-tag>
            <el-tag v-else-if="currentLog.status === 'failed'" type="danger" effect="dark">失败</el-tag>
            <el-tag v-else type="warning" effect="dark">待发送</el-tag>
          </div>
          <div class="info-item">
            <span class="info-label">发送通道:</span>
            <span class="info-value">{{ currentLog.channelType || '-' }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">指标:</span>
            <span class="info-value">{{ getMetricName(currentLog.metric) }}</span>
          </div>
          <div class="info-item" v-if="currentLog.currentValue !== undefined && currentLog.currentValue !== null">
            <span class="info-label">当前值:</span>
            <span class="info-value">{{ formatMetricValue(currentLog.metric, currentLog.currentValue) }}</span>
          </div>
          <div class="info-item" v-if="currentLog.thresholdValue !== undefined && currentLog.thresholdValue !== null">
            <span class="info-label">阈值:</span>
            <span class="info-value">{{ formatMetricValue(currentLog.metric, currentLog.thresholdValue) }}</span>
          </div>
        </div>

        <div class="detail-section">
          <h4 class="section-title">告警消息</h4>
          <div class="message-content">{{ currentLog.message }}</div>
        </div>

        <div v-if="currentLog.status === 'failed' && currentLog.errorMsg" class="detail-section">
          <h4 class="section-title">错误信息</h4>
          <div class="error-content">{{ currentLog.errorMsg }}</div>
        </div>
        <router-link v-if="currentLog.resourceType === 'network_device' && currentLog.detailPath?.startsWith('/monitor/network-devices?')"
          :to="currentLog.detailPath">查看接口趋势</router-link>

        <div class="detail-info">
          <div class="info-item">
            <span class="info-label">发送时间:</span>
            <span class="info-value">{{ formatDateTime(currentLog.sentAt) }}</span>
          </div>
          <div class="info-item">
            <span class="info-label">创建时间:</span>
            <span class="info-value">{{ formatDateTime(currentLog.createdAt) }}</span>
          </div>
        </div>

      </div>
    </el-dialog>

  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import { computed, ref, reactive, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Refresh,
  Search,
  Filter,
  RefreshLeft,
  View,
  Document,
  List,
  CircleCheck,
  CircleClose,
  Warning
} from '@element-plus/icons-vue'
import {
  getAlertLogs,
  getAlertStats,
  type AlertLog
} from '@/api/alert-config'
import { getClusterList, type Cluster } from '@/api/kubernetes'

const loading = ref(false)
const detailDialogVisible = ref(false)
const clusters = ref<Cluster[]>([])

// 搜索表单
const searchForm = reactive({
  keyword: '',
  resourceType: '',
  alertType: '',
  status: '',
  clusterId: '',
  namespace: '',
  kind: '',
  kubernetesResourceName: ''
})

const advancedFiltersOpen = ref(false)
const advancedFilterCount = computed(() => [
  searchForm.clusterId, searchForm.namespace, searchForm.kind, searchForm.kubernetesResourceName
].filter(Boolean).length)

// 统计数据
const stats = ref({
  totalAlerts: 0,
  successSent: 0,
  failedSent: 0,
  todayAlerts: 0
})

// 表格数据
const tableData = ref<AlertLog[]>([])

// 分页
const pagination = reactive({
  page: 1,
  pageSize: 10,
  total: 0
})

// 当前查看的日志
const currentLog = ref<AlertLog | null>(null)

// 获取告警类型颜色
const getAlertTypeColor = (type: string) => {
  const colorMap: Record<string, string> = {
    domain_down: 'danger',
    high_response_time: 'warning',
    ssl_expiring: 'warning',
    ssl_expired: 'danger',
    ssl_invalid: 'danger',
    high_cpu_usage: 'warning',
    high_memory_usage: 'warning',
    high_disk_usage: 'danger',
    agent_offline: 'danger',
    database_backup_schedule_failed: 'danger',
    database_backup_cleanup_failed: 'warning',
    database_backup_failed: 'danger',
    database_backup_no_recent_success: 'danger',
    database_backup_missing_full: 'danger',
    database_backup_chain_broken: 'danger',
    database_backup_rpo_breached: 'danger',
    database_backup_log_gap: 'danger',
    database_restore_drill_stale: 'warning',
    database_restore_drill_failed: 'danger',
    database_backup_runner_unavailable: 'danger',
    database_backup_runner_tool_failed: 'warning',
    database_backup_storage_failed: 'warning',
    database_backup_alert_test: 'success',
    network_link_down: 'danger',
    network_link_recovered: 'success',
    network_device_cpu_high: 'warning',
    network_device_memory_high: 'warning',
    network_device_temp_high: 'warning',
    network_device_reboot: 'danger',
    network_device_hardware_abnormal: 'danger',
    network_port_utilization_high: 'warning',
    network_port_errors_high: 'warning',
    network_vpn_pool_high: 'warning',
    network_cert_expiring: 'warning',
    network_config_unsaved: 'warning',
    network_pppoe_down: 'danger',
    network_public_ip_changed: 'info',
    network_ipsec_down: 'danger',
    kubernetes_node_not_ready: 'danger',
    kubernetes_node_cpu_high: 'warning',
    kubernetes_node_memory_high: 'warning',
    kubernetes_pod_restarts_high: 'warning',
    kubernetes_workload_unavailable_replicas: 'danger',
    kubernetes_target_down: 'danger'
  }
  return colorMap[type] || ''
}

// 获取告警类型名称
const getAlertTypeName = (type: string) => {
  const nameMap: Record<string, string> = {
    domain_down: '域名无法访问',
    application_log_firing: '日志规则告警',
    application_log_repeat: '日志规则持续告警',
    application_log_recovered: '日志规则已恢复',
    availability_down: '服务不可用',
    availability_repeat: '服务持续不可用',
    availability_recovered: '服务已恢复',
    network_link_down: '关键接口掉线',
    network_link_recovered: '关键接口恢复',
    network_device_cpu_high: '网络设备 CPU 过高',
    network_device_memory_high: '网络设备内存过高',
    network_device_temp_high: '网络设备温度过高',
    network_device_reboot: '网络设备重启',
    network_device_hardware_abnormal: '网络设备硬件异常',
    network_port_utilization_high: '关键接口利用率过高',
    network_port_errors_high: '关键接口错包丢包',
    network_vpn_pool_high: 'VPN 地址池占用过高',
    network_cert_expiring: '网络设备证书临期',
    network_config_unsaved: '防火墙配置未保存',
    network_pppoe_down: 'PPPoE 拨号中断',
    network_public_ip_changed: '外网 IP 变更',
    network_ipsec_down: 'IPsec 隧道中断',
    availability_certificate: '服务证书即将到期',
    high_response_time: '响应时间过高',
    ssl_expiring: 'SSL即将过期',
    ssl_expired: 'SSL已过期',
    ssl_invalid: 'SSL无效',
    high_cpu_usage: 'CPU使用率过高',
    high_memory_usage: '内存使用率过高',
    high_disk_usage: '磁盘使用率过高',
    agent_offline: 'Agent离线',
    database_backup_schedule_failed: '备份调度失败',
    database_backup_cleanup_failed: '备份清理失败',
    database_backup_failed: '数据库备份失败',
    database_backup_no_recent_success: '无近期成功备份',
    database_backup_missing_full: '缺少全量基线',
    database_backup_chain_broken: '备份链异常',
    database_backup_rpo_breached: 'RPO 超时',
    database_backup_log_gap: '日志链缺口',
    database_restore_drill_stale: '恢复演练过期',
    database_restore_drill_failed: '恢复演练失败',
    database_backup_runner_unavailable: 'Runner 不可用',
    database_backup_runner_tool_failed: 'Runner 工具异常',
    database_backup_storage_failed: '存储姿态异常',
    database_backup_alert_test: '告警通道测试',
    kubernetes_node_not_ready: '节点 NotReady',
    kubernetes_node_cpu_high: '节点 CPU 过高',
    kubernetes_node_memory_high: '节点内存过高',
    kubernetes_pod_restarts_high: 'Pod 重启增长',
    kubernetes_workload_unavailable_replicas: '工作负载不可用副本',
    kubernetes_target_down: 'Prometheus Target Down'
  }
  return nameMap[type] || type
}

const getMetricName = (metric?: string) => {
  const nameMap: Record<string, string> = {
    availability: '可用性',
    interface_link: '接口链路',
    network_device_health: '网络设备健康与容量',
    application_logs: '应用日志',
    response_time: '响应时间',
    ssl: 'SSL',
    cpu_usage: 'CPU使用率',
    memory_usage: '内存使用率',
    disk_usage: '磁盘使用率',
    agent_offline: 'Agent离线',
    backup_failed: '备份失败',
    backup_success_gap: '成功备份间隔',
    rpo_lag: 'RPO 延迟',
    restore_drill_stale: '恢复演练',
    runner_status: 'Runner 状态',
    barman_status: 'Barman 状态',
    storage_posture: '存储姿态',
    log_archive_status: '日志归档状态',
    backup_alert_test: '告警通道测试',
    backup_risk: '备份链路风险',
    node_ready: '节点 Ready',
    restart_count: '重启次数',
    unavailable_replicas: '不可用副本',
    target_up: 'Target Down 数量'
  }
  if (!metric) return '-'
  return nameMap[metric] || metric
}

// 获取通道类型名称
const getChannelTypeName = (type: string) => {
  const nameMap: Record<string, string> = {
    email: '邮件',
    webhook: 'Webhook',
    wechat: '企业微信',
    dingtalk: '钉钉',
    feishu: '飞书'
  }
  return nameMap[type] || type
}

const getResourceTypeName = (type?: string) => {
  const nameMap: Record<string, string> = {
    domain: '域名',
    availability: '可用性监控',
    network_device: '网络设备',
    application_logs: '应用日志监控',
    host: '主机',
    database_backup: '数据库备份',
    kubernetes_cluster: 'Kubernetes 集群',
    kubernetes_node: 'Kubernetes 节点',
    kubernetes_namespace: 'Kubernetes 命名空间',
    kubernetes_workload: 'Kubernetes 工作负载',
    kubernetes_pod: 'Kubernetes Pod'
  }
  return nameMap[type || ''] || type || '-'
}

const isKubernetesResource = (type?: string) => {
  return Boolean(type && type.startsWith('kubernetes_'))
}

// 格式化时间
const formatDateTime = (dateTime: string | null | undefined) => {
  if (!dateTime) return '-'
  return String(dateTime).replace('T', ' ').split('+')[0].split('.')[0]
}

const getResourceName = (row: AlertLog) => {
  return row.resourceName || row.domain || '-'
}

const getResourceTarget = (row: AlertLog) => {
  return row.resourceTarget || row.domain || ''
}

const getClusterName = (clusterId: string) => {
  const id = Number(clusterId)
  const cluster = clusters.value.find(item => item.id === id)
  return cluster?.alias || cluster?.name || `#${clusterId}`
}

const getKubernetesTargetSummary = (row: AlertLog) => {
  if (!isKubernetesResource(row.resourceType)) return ''
  const target = row.resourceTarget || row.domain || ''
  const parts = target.split('/').filter(Boolean)
  if (parts[0] !== 'cluster' || !parts[1]) return target
  const clusterLabel = `集群 ${getClusterName(parts[1])}`

  if (parts[2] === 'namespace') {
    const namespace = parts[3]
    const resourceKind = parts[4]
    if (resourceKind === 'workload') {
      return `${clusterLabel} / ${namespace} / ${parts[5] || 'Workload'} ${parts[6] || row.resourceName || ''}`.trim()
    }
    if (resourceKind === 'pod') {
      return `${clusterLabel} / ${namespace} / Pod ${parts[5] || row.resourceName || ''}`.trim()
    }
    return `${clusterLabel} / ${namespace} / ${row.resourceName || '-'}`
  }

  if (parts[2] === 'node') {
    return `${clusterLabel} / Node ${parts[3] || row.resourceName || ''}`.trim()
  }
  if (parts[2] === 'prometheus') {
    return `${clusterLabel} / Prometheus Targets`
  }
  return target
}

const formatMetricValue = (metric: string | undefined, value: number | undefined) => {
  if (value === undefined || value === null) return '-'
  if (metric === 'agent_offline') {
    return `${Number(value).toFixed(0)} 秒`
  }
  if (metric === 'node_ready') {
    return Number(value) >= 1 ? 'Ready' : 'NotReady'
  }
  if (metric === 'target_up') {
    return `${Number(value).toFixed(0)} 个 Down`
  }
  if (metric === 'restart_count') {
    return `${Number(value).toFixed(0)} 次`
  }
  if (metric === 'unavailable_replicas') {
    return `${Number(value).toFixed(0)} 个`
  }
  return `${Number(value).toFixed(2)}%`
}

const loadClusters = async () => {
  try {
    clusters.value = await getClusterList()
  } catch (error: any) {
    clusters.value = []
  }
}

// 加载数据
const loadData = async () => {
  loading.value = true
  try {
    const params: any = {
      page: pagination.page,
      pageSize: pagination.pageSize
    }
    if (searchForm.keyword) params.keyword = searchForm.keyword
    if (searchForm.resourceType) params.resourceType = searchForm.resourceType
    if (!searchForm.resourceType && (searchForm.clusterId || searchForm.namespace || searchForm.kind || searchForm.kubernetesResourceName)) {
      params.resourceCategory = 'kubernetes'
    }
    if (searchForm.alertType) params.alertType = searchForm.alertType
    if (searchForm.status) params.status = searchForm.status
    if (searchForm.clusterId) params.clusterId = searchForm.clusterId
    if (searchForm.namespace) params.namespace = searchForm.namespace
    if (searchForm.kind) params.kind = searchForm.kind
    if (searchForm.kubernetesResourceName) params.kubernetesResourceName = searchForm.kubernetesResourceName

    const result = await getAlertLogs(params)
    tableData.value = result?.list || []
    pagination.total = result?.total || 0
  } catch (error: any) {
    ElMessage.error('加载数据失败')
  } finally {
    loading.value = false
  }
}

// 加载统计数据
const loadStats = async () => {
  try {
    const data = await getAlertStats()
    stats.value = data || { totalAlerts: 0, successSent: 0, failedSent: 0, todayAlerts: 0 }
  } catch (error: any) {
    // Error handling without console output
  }
}

// 搜索
const handleSearch = () => {
  pagination.page = 1
  loadData()
}

// 重置搜索
const handleReset = () => {
  searchForm.keyword = ''
  searchForm.resourceType = ''
  searchForm.alertType = ''
  searchForm.status = ''
  searchForm.clusterId = ''
  searchForm.namespace = ''
  searchForm.kind = ''
  searchForm.kubernetesResourceName = ''
  pagination.page = 1
  loadData()
}

// 分页大小变化
const handleSizeChange = (size: number) => {
  pagination.pageSize = size
  pagination.page = 1
  loadData()
}

// 页码变化
const handlePageChange = (page: number) => {
  pagination.page = page
  loadData()
}

// 查看详情
const handleView = (row: AlertLog) => {
  currentLog.value = row
  detailDialogVisible.value = true
}

onMounted(() => {
  loadClusters()
  loadData()
  loadStats()
})
</script>

<style scoped>
.alert-log-advanced-filters {
  flex-basis: 100%;
  padding-top: 12px;
  border-top: 1px solid var(--el-border-color-lighter);
}

.resource-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.resource-name {
  font-weight: 600;
  color: #303133;
}

.resource-meta {
  font-size: 12px;
  color: #909399;
}

/* 详情对话框 */
:deep(.detail-dialog) {
  border-radius: 12px;
}

:deep(.detail-dialog .el-dialog__header) {
  background: linear-gradient(135deg, #000 0%, #1a1a1a 100%);
  color: #d4af37;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
}

:deep(.detail-dialog .el-dialog__title) {
  color: #d4af37;
}

.detail-content {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.detail-toolbar {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: 12px;
}

.detail-info {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 16px;
  padding: 16px;
  background: #f8fafc;
  border-radius: 8px;
  border: 1px solid #e4e7ed;
}

.info-item {
  display: flex;
  gap: 10px;
  align-items: center;
}

.info-label {
  color: #606266;
  font-weight: 600;
  font-size: 14px;
  min-width: 70px;
}

.info-value {
  color: #303133;
  font-size: 14px;
  font-weight: 500;
}

.detail-section {
  padding: 16px;
  background: #f8fafc;
  border-radius: 8px;
  border: 1px solid #e4e7ed;
}

.section-title {
  margin: 0 0 12px 0;
  font-size: 15px;
  color: #303133;
  font-weight: 600;
}

.message-content {
  color: #303133;
  font-size: 14px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
}

.error-content {
  background: #fef0f0;
  color: #f56c6c;
  padding: 12px;
  border-radius: 6px;
  font-size: 13px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
