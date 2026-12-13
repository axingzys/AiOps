<template>
  <div class="storage-overview">
    <el-skeleton v-if="loading && !overview" :rows="10" animated />

    <div v-else-if="overviewError" class="state-panel" :class="overviewError.type">
      <div class="state-icon">
        <el-icon><Warning /></el-icon>
      </div>
      <div>
        <strong>{{ overviewError.type === 'forbidden' ? '无 PVC 读取权限' : '存储资源加载失败' }}</strong>
        <p>{{ overviewError.message }}</p>
      </div>
      <el-button class="state-retry" @click="loadData">
        <el-icon><Refresh /></el-icon>
        重试
      </el-button>
    </div>

    <template v-else>
      <el-alert
        class="boundary-alert"
        type="info"
        :closable="false"
        show-icon
        title="只读工作台：不读取 PVC 文件，不创建 helper Pod。"
      />

      <StorageMetricCards :cards="summaryCards" />

      <el-alert
        v-if="overview?.degraded"
        class="degraded-alert"
        type="warning"
        show-icon
        :closable="false"
      >
        <template #title>
          <div class="degraded-title">
            <span>{{ degradedText }}</span>
            <el-button link type="warning" @click="loadDiagnostics">查看诊断</el-button>
          </div>
        </template>
      </el-alert>

      <div v-if="shouldShowDataSourceStrip" class="datasource-strip">
        <div v-for="item in dataSourceItems" :key="item.key" class="datasource-item">
          <span>{{ item.label }}</span>
          <el-tag :type="item.type" size="small">{{ item.value }}</el-tag>
        </div>
      </div>

      <div v-if="isEmptyResourceScope" class="state-panel empty">
        <div class="state-icon">
          <el-icon><Box /></el-icon>
        </div>
        <div>
          <strong>当前范围内没有存储资源</strong>
          <p>没有发现 StorageClass、PV 或 PVC。可以调整 Namespace / StorageClass / 诊断筛选后重新查看。</p>
        </div>
      </div>

      <StorageFilterBar
        v-model:keyword="filters.keyword"
        v-model:namespace="filters.namespace"
        v-model:storage-class="filters.storageClass"
        v-model:phase="filters.phase"
        v-model:usage-status="filters.usageStatus"
        v-model:risk-level="filters.riskLevel"
        v-model:risk-severity="filters.riskSeverity"
        v-model:risk-code="filters.riskCode"
        :namespace-options="namespaceOptions"
        :storage-class-options="storageClassOptions"
        :finding-code-options="findingCodeOptions"
        :loading="loading"
        @search="reloadFirstPage"
      />

      <div v-if="findingSummaryOptions.length" class="quick-filter-row">
        <span class="quick-label">诊断快捷筛选</span>
        <button
          v-for="item in findingSummaryOptions"
          :key="`${item.resource}-${item.code}-${item.severity}`"
          type="button"
          class="quick-chip"
          @click="applyFindingSummary(item)"
        >
          <span>{{ item.label || findingLabel(item.code) }}</span>
          <strong>{{ item.count }}</strong>
        </button>
      </div>

      <section v-if="storageClassGroups.length" class="storage-class-band">
        <article
          v-for="group in storageClassGroups"
          :key="group.storageClassName || '__empty__'"
          class="storage-class-card"
          @click="filterByStorageClass(group.storageClassName)"
        >
          <header class="sc-header">
            <div class="sc-title">
              <strong>{{ group.displayName || group.storageClassName || '未指定 StorageClass' }}</strong>
              <p>{{ group.provisioner || 'provisioner 未知' }}</p>
            </div>
            <el-tag v-if="group.defaultClass || group.isDefault" size="small" type="success">默认</el-tag>
          </header>
          <div class="sc-meta">
            <span>绑定 {{ group.volumeBindingMode || '-' }}</span>
            <span>回收 {{ group.reclaimPolicy || '-' }}</span>
            <span>{{ group.allowExpansion ? '扩容已启用' : '扩容未启用' }}</span>
          </div>
          <div class="sc-counts">
            <span>PVC {{ group.pvcCount }}</span>
            <span>Bound {{ group.boundCount }}</span>
            <span>Pending {{ group.pendingCount }}</span>
            <span>Lost {{ group.failedCount }}</span>
            <span>PV {{ group.pvCount }}</span>
          </div>
          <div v-if="group.mountOptions?.length || group.allowedTopologies?.length" class="sc-meta">
            <span v-if="group.mountOptions?.length">mount {{ group.mountOptions.slice(0, 2).join(', ') }}</span>
            <span v-if="group.allowedTopologies?.length">topology {{ group.allowedTopologies.length }} 条</span>
          </div>
          <div class="sc-stats">
            <div>
              <span>申请容量</span>
              <strong>{{ formatBytes(group.requestedBytes) }}</strong>
            </div>
            <div>
              <span>用量采集</span>
              <strong>{{ storageClassUsageText(group) }}</strong>
            </div>
          </div>
          <div v-if="storageClassParameterEntries(group).length" class="sc-params">
            <span
              v-for="param in storageClassParameterEntries(group)"
              :key="param.key"
              class="sc-param"
            >
              {{ param.key }}={{ param.value }}
            </span>
          </div>
          <div class="sc-findings">
            <el-tag v-if="group.riskCounts?.error || group.riskCounts?.warning" size="small" type="warning">
              风险 {{ (group.riskCounts?.error || 0) + (group.riskCounts?.warning || 0) }}
            </el-tag>
            <el-tag v-if="group.riskCounts?.info" size="small" type="info">提示 {{ group.riskCounts.info }}</el-tag>
            <span v-if="group.redaction?.redactedKeys" class="redaction-text">已隐藏 {{ group.redaction.redactedKeys }} 个敏感参数</span>
          </div>
        </article>
      </section>

      <div class="list-toolbar">
        <div>
          <strong>PersistentVolumeClaims</strong>
          <span>默认按异常优先展示，卡片视图仅展示前 10 个重点对象。</span>
        </div>
        <el-radio-group v-model="viewMode" size="small">
          <el-radio-button label="table">
            <el-icon><Tickets /></el-icon>
            表格
          </el-radio-button>
          <el-radio-button label="cards">
            <el-icon><Grid /></el-icon>
            卡片
          </el-radio-button>
        </el-radio-group>
      </div>

      <div v-if="viewMode === 'cards'" class="volume-card-panel">
        <div v-if="pvcCardItems.length" class="volume-card-grid">
          <article
            v-for="item in pvcCardItems"
            :key="`${item.namespace}/${item.pvcName || item.name}`"
            class="volume-card"
            @click="openDetail(item)"
          >
            <header>
              <div>
                <strong>{{ item.pvcName || item.name }}</strong>
                <span>{{ item.namespace }}</span>
              </div>
              <el-tag :type="phaseTagType(item.phase)" size="small">{{ item.phase || 'Unknown' }}</el-tag>
            </header>
            <div class="volume-card-meta">
              <span>SC {{ storageClassText(item) }}</span>
              <span>PV {{ item.pvName || '-' }}</span>
              <span>申请 {{ formatBytes(item.requestedBytes) }}</span>
              <span>Pod {{ podRefText(item) }}</span>
              <span>Age {{ ageText(item.ageSeconds) }}</span>
            </div>
            <div class="volume-card-usage">
              <el-tag :type="usageTagType(usageStatus(item))" size="small">{{ usageText(item) }}</el-tag>
              <span v-if="item.usage?.status === 'collected' || item.usagePercent !== undefined">
                used {{ formatBytes(item.usage?.usedBytes ?? item.usedBytes) }}
              </span>
              <span v-else>未采集运行时用量</span>
            </div>
            <div class="finding-tags">
              <StorageFindingTags :findings="visibleFindingTags(item)" :max="4" empty-text="无诊断项" success-when-empty />
            </div>
          </article>
        </div>
        <el-empty v-else description="当前范围内没有 PersistentVolumeClaim" />
        <div v-if="hiddenPVCInCardView > 0" class="card-limit-note">
          卡片视图只展示当前结果中最需要关注的 {{ pvcCardItems.length }} 个对象；还有 {{ hiddenPVCInCardView }} 个对象，请切回表格查看完整列表。
        </div>
      </div>

      <div v-else class="table-wrapper">
        <el-table
          :data="pvcItems"
          v-loading="loading"
          class="modern-table"
          empty-text="当前范围内没有 PersistentVolumeClaim"
          :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
          :row-style="{ height: '56px' }"
          :cell-style="{ padding: '8px 0' }"
        >
          <el-table-column label="PVC" min-width="260" fixed>
            <template #default="{ row }">
              <button class="resource-name-cell" @click="openDetail(row)">
                <span class="resource-icon-wrapper">
                  <el-icon><Coin /></el-icon>
                </span>
                <span class="resource-name-content">
                  <strong>{{ row.pvcName || row.name }}</strong>
                  <span>{{ row.namespace }}</span>
                </span>
              </button>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="110">
            <template #default="{ row }">
              <el-tag :type="phaseTagType(row.phase)" size="small">{{ row.phase || 'Unknown' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="StorageClass" min-width="160">
            <template #default="{ row }">{{ storageClassText(row) }}</template>
          </el-table-column>
          <el-table-column label="PV" min-width="180">
            <template #default="{ row }">
              <div class="relation-cell">
                <strong>{{ row.pvName || '-' }}</strong>
                <el-tag v-if="row.relationStatus && row.relationStatus !== 'bound'" size="small" type="warning">
                  {{ relationText(row.relationStatus) }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="容量" min-width="160">
            <template #default="{ row }">
              <div class="capacity-cell">
                <span>申请 {{ formatBytes(row.requestedBytes) }}</span>
                <span>PV {{ formatBytes(row.pvCapacityBytes || row.capacityBytes) }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="用量" width="170">
            <template #default="{ row }">
              <StorageUsageCell :row="row" />
            </template>
          </el-table-column>
          <el-table-column label="Pod" width="120">
            <template #default="{ row }">
              <div class="pod-cell">
                <strong>{{ row.podRefs?.activePods ?? row.podCount ?? 0 }}</strong>
                <span>/ {{ row.podRefs?.totalPods ?? row.podCount ?? 0 }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="诊断" min-width="220">
            <template #default="{ row }">
              <StorageFindingTags :findings="itemFindings(row)" />
            </template>
          </el-table-column>
          <el-table-column label="操作" width="150" fixed="right" align="center">
            <template #default="{ row }">
              <el-button link @click="openDetail(row)">详情</el-button>
              <el-button link @click="copyKubectl(row)">kubectl</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div v-if="overview?.preview?.persistentVolumeClaims" class="pagination-wrapper">
        <el-pagination
          v-model:current-page="filters.page"
          v-model:page-size="filters.limit"
          :page-sizes="[10, 20, 50, 100]"
          :total="paginationTotal"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </template>

    <el-drawer v-model="detailVisible" :size="detailDrawerSize" :title="detailTitle" class="storage-detail-drawer">
      <el-skeleton v-if="detailLoading" :rows="8" animated />
      <template v-else-if="detail">
        <section class="detail-identity">
          <div>
            <span class="detail-eyebrow">PersistentVolumeClaim</span>
            <h3>{{ detail.pvc.namespace }}/{{ detail.pvc.name }}</h3>
          </div>
          <el-tag :type="phaseTagType(detail.pvc.phase)" effect="dark">{{ detail.pvc.phase }}</el-tag>
        </section>
        <div class="detail-summary-grid">
          <div v-for="item in detailSummaryItems" :key="item.label" class="detail-summary-card">
            <span>{{ item.label }}</span>
            <strong>{{ item.value }}</strong>
          </div>
        </div>
        <el-tabs v-model="detailTab">
          <el-tab-pane label="概览" name="overview">
            <el-descriptions :column="1" border>
              <el-descriptions-item label="Namespace">{{ detail.pvc.namespace }}</el-descriptions-item>
              <el-descriptions-item label="Name">{{ detail.pvc.name }}</el-descriptions-item>
              <el-descriptions-item label="UID">{{ detail.pvc.uid || '-' }}</el-descriptions-item>
              <el-descriptions-item label="Phase">{{ detail.pvc.phase }}</el-descriptions-item>
              <el-descriptions-item label="StorageClass">{{ detail.pvc.storageClass?.name || detail.pvc.storageClassName || '-' }}</el-descriptions-item>
              <el-descriptions-item label="来源">{{ detailSourceText }}</el-descriptions-item>
              <el-descriptions-item label="绑定方式">{{ detailBindingText }}</el-descriptions-item>
              <el-descriptions-item label="VolumeMode">{{ detail.pvc.volumeMode || 'Filesystem' }}</el-descriptions-item>
              <el-descriptions-item label="VolumeAttributesClass">{{ detail.pvc.volumeAttributesClassName || '-' }}</el-descriptions-item>
              <el-descriptions-item label="AccessModes">{{ detail.pvc.accessModes.join(', ') || '-' }}</el-descriptions-item>
              <el-descriptions-item label="Requested">{{ formatBytes(detail.pvc.requestedBytes) }}</el-descriptions-item>
              <el-descriptions-item label="PV Capacity">{{ formatBytes(detail.pv?.capacityBytes || detail.pvc.capacityBytes) }}</el-descriptions-item>
              <el-descriptions-item label="Usage">{{ detailUsageText }}</el-descriptions-item>
              <el-descriptions-item label="Created">{{ detail.pvc.createdAt || '-' }}</el-descriptions-item>
              <el-descriptions-item v-if="detail.pvc.conditions?.length" label="PVC Conditions">
                <div class="condition-tags">
                  <el-tag v-for="condition in detail.pvc.conditions" :key="condition.type" size="small" :type="condition.status === 'True' ? 'warning' : 'info'">
                    {{ condition.type }}={{ condition.status }}
                  </el-tag>
                </div>
              </el-descriptions-item>
              <el-descriptions-item v-if="Object.keys(detail.pvc.allocatedResources || {}).length" label="Allocated Resources">
                <div class="resource-lines">
                  <span v-for="(value, key) in detail.pvc.allocatedResources" :key="key">{{ key }} {{ formatBytes(value) }}</span>
                </div>
              </el-descriptions-item>
              <el-descriptions-item v-if="Object.keys(detail.pvc.allocatedResourceStatuses || {}).length" label="Resize Status">
                <div class="condition-tags">
                  <el-tag v-for="(value, key) in detail.pvc.allocatedResourceStatuses" :key="key" size="small" type="warning">
                    {{ key }}={{ value }}
                  </el-tag>
                </div>
              </el-descriptions-item>
            </el-descriptions>
          </el-tab-pane>

          <el-tab-pane label="趋势" name="history">
            <StorageUsageHistoryPanel
              :cluster-id="clusterId"
              :namespace="detail.pvc.namespace"
              :pvc-name="detail.pvc.name"
              :active="detailTab === 'history'"
            />
          </el-tab-pane>

          <el-tab-pane label="绑定关系" name="relation">
            <div class="relation-path">
              <template v-for="(node, index) in relationNodes" :key="node.key">
                <div class="relation-node" :class="node.status">
                  <span class="relation-kind">{{ node.kind }}</span>
                  <strong>{{ node.name }}</strong>
                  <small v-if="node.description">{{ node.description }}</small>
                </div>
                <span v-if="index < relationNodes.length - 1" class="relation-arrow">→</span>
              </template>
            </div>
            <el-alert
              v-if="detail.pvc.relationStatus && detail.pvc.relationStatus !== 'bound'"
              class="events-note"
              type="warning"
              show-icon
              :closable="false"
              :title="relationText(detail.pvc.relationStatus)"
            />
            <div class="backend-panel">
              <strong>Backend</strong>
              <span>{{ detail.backend.type || 'unknown' }} {{ detail.backend.summary || '' }}</span>
            </div>
            <div v-if="detail.pv?.nodeAffinity?.length" class="node-affinity-panel">
              <h4>PV nodeAffinity</h4>
              <div class="node-affinity-tags">
                <el-tag v-for="item in detail.pv.nodeAffinity" :key="`${item.key}-${item.operator}-${(item.values || []).join(',')}`" size="small" type="info">
                  {{ item.key }} {{ item.operator }} {{ (item.values || []).join(', ') }}
                </el-tag>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane label="使用 Pod" name="pods">
            <el-alert
              v-if="detail.permissions?.pods === 'denied'"
              class="events-note"
              type="warning"
              :closable="false"
              title="当前用户无 Pod 读取权限，无法判断该 PVC 是否被工作负载使用。"
            />
            <div v-else class="pod-summary-grid">
              <div>
                <span>Active Pods</span>
                <strong>{{ detailPodSummary.active }}</strong>
              </div>
              <div>
                <span>Terminating</span>
                <strong>{{ detailPodSummary.terminating }}</strong>
              </div>
              <div>
                <span>Nodes</span>
                <strong>{{ detailPodSummary.nodes }}</strong>
              </div>
              <div>
                <span>Workloads</span>
                <strong>{{ detailPodSummary.workloads }}</strong>
              </div>
            </div>
            <el-table v-if="detail.permissions?.pods !== 'denied'" :data="detailVolumeUseRows" size="small" empty-text="当前没有 Pod 使用该 PVC">
              <el-table-column label="Pod" min-width="180">
                <template #default="{ row }">{{ row.podNamespace }}/{{ row.podName }}</template>
              </el-table-column>
              <el-table-column label="Workload" min-width="150">
                <template #default="{ row }">{{ volumeUseWorkloadText(row) }}</template>
              </el-table-column>
              <el-table-column prop="containerName" label="Container" min-width="130" />
              <el-table-column label="Mount" min-width="180">
                <template #default="{ row }">{{ row.mountPath || row.devicePath || '-' }}</template>
              </el-table-column>
              <el-table-column prop="nodeName" label="Node" min-width="140" />
              <el-table-column label="状态" width="110">
                <template #default="{ row }">
                  <el-tag size="small" :type="row.terminating ? 'warning' : 'info'">{{ row.terminating ? '终止中' : row.phase || '-' }}</el-tag>
                </template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane label="Events" name="events">
            <el-alert class="events-note" type="info" :closable="false" title="Events 不长期保存，缺失不代表没有发生过问题。" />
            <el-alert
              v-if="detail.permissions?.events === 'denied'"
              class="events-note"
              type="warning"
              :closable="false"
              title="当前用户无 Events 读取权限，事件诊断不可用。"
            />
            <el-table v-else :data="detail.events" size="small" empty-text="暂无事件">
              <el-table-column prop="type" label="类型" width="90" />
              <el-table-column prop="reason" label="原因" width="140" />
              <el-table-column prop="message" label="消息" min-width="240" show-overflow-tooltip />
              <el-table-column prop="lastTimestamp" label="时间" min-width="160" />
            </el-table>
          </el-tab-pane>

          <el-tab-pane label="诊断" name="findings">
            <div class="detail-findings">
              <div v-for="finding in detailFindings" :key="finding.code || finding.type" class="finding-item">
                <el-tag :type="findingTagType(finding.severity || levelToSeverity(finding.level))">
                  {{ severityText(finding.severity || levelToSeverity(finding.level)) }}
                </el-tag>
                <div class="finding-body">
                  <strong>{{ finding.message }}</strong>
                  <p v-if="finding.suggestion">{{ finding.suggestion }}</p>
                  <div class="finding-actions">
                    <el-button size="small" text @click="copyText(`kubectl describe pvc -n ${detail.pvc.namespace} ${detail.pvc.name}`)">PVC describe</el-button>
                    <el-button v-if="detail.pvc.pvName" size="small" text @click="copyText(`kubectl describe pv ${detail.pvc.pvName}`)">PV describe</el-button>
                    <el-button size="small" text @click="copyText(`kubectl events -n ${detail.pvc.namespace} --for pvc/${detail.pvc.name}`)">Events</el-button>
                    <el-button size="small" text @click="copyText(`kubectl get events -n ${detail.pvc.namespace} --field-selector involvedObject.kind=PersistentVolumeClaim,involvedObject.name=${detail.pvc.name} --sort-by=.lastTimestamp`)">兼容 Events</el-button>
                  </div>
                  <el-collapse v-if="hasEvidence(finding)" class="evidence-collapse">
                    <el-collapse-item title="证据">
                      <div class="evidence-sections">
                        <div v-if="evidenceSection(finding, 'strongEvidence')">
                          <strong>强证据</strong>
                          <pre class="evidence-json">{{ formatEvidence(evidenceSection(finding, 'strongEvidence')) }}</pre>
                        </div>
                        <div v-if="evidenceSection(finding, 'weakEvidence')">
                          <strong>弱证据</strong>
                          <pre class="evidence-json">{{ formatEvidence(evidenceSection(finding, 'weakEvidence')) }}</pre>
                        </div>
                        <div v-if="evidenceRemainder(finding)">
                          <strong>其他证据</strong>
                          <pre class="evidence-json">{{ formatEvidence(evidenceRemainder(finding)) }}</pre>
                        </div>
                      </div>
                    </el-collapse-item>
                  </el-collapse>
                </div>
              </div>
              <el-empty v-if="!detailFindings.length" description="暂无诊断项" />
            </div>
          </el-tab-pane>

          <el-tab-pane label="YAML" name="yaml">
            <div class="yaml-section-list">
              <el-skeleton v-if="yamlLoading" :rows="8" animated />
              <template v-else>
                <div v-for="section in yamlSections" :key="section.key" class="yaml-section">
                  <div class="yaml-section-header">
                    <strong>{{ section.title }}</strong>
                    <el-button link :disabled="!section.content" @click="copyText(section.content)">复制</el-button>
                  </div>
                  <pre v-if="section.content" class="yaml-view">{{ section.content }}</pre>
                  <el-alert
                    v-else
                    type="info"
                    :closable="false"
                    :title="section.emptyText"
                  />
                </div>
              </template>
            </div>
          </el-tab-pane>

          <el-tab-pane label="kubectl" name="kubectl">
            <div class="kubectl-list">
              <div v-for="command in kubectlCommands" :key="command" class="kubectl-command">
                <code>{{ command }}</code>
                <el-button size="small" @click="copyText(command)">复制</el-button>
              </div>
            </div>
          </el-tab-pane>
        </el-tabs>
      </template>
    </el-drawer>

    <el-drawer v-model="diagnosticsVisible" :size="diagnosticsDrawerSize" title="存储诊断">
      <el-skeleton v-if="diagnosticsLoading" :rows="8" animated />
      <template v-else-if="diagnostics">
        <div class="diagnostics-summary">
          <div>
            <span>PVC</span>
            <strong>{{ diagnostics.summary.pvcCount }}</strong>
          </div>
          <div>
            <span>未采集</span>
            <strong>{{ diagnostics.summary.uncollectedPVCCount }}</strong>
          </div>
          <div>
            <span>风险对象</span>
            <strong>{{ diagnostics.summary.riskVolumeCount }}</strong>
          </div>
        </div>
        <div class="diagnostic-checks">
          <div v-for="check in diagnostics.checks" :key="check.key" class="diagnostic-check">
            <div>
              <strong>{{ check.title }}</strong>
              <p>{{ check.message }}</p>
            </div>
            <el-tag :type="diagnosticTagType(check.status, check.severity)">{{ check.status }}</el-tag>
          </div>
        </div>
      </template>
      <el-empty v-else description="暂无诊断数据" />
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Box, Coin, DataAnalysis, DataLine, Folder, Grid, Refresh, Tickets, Warning } from '@element-plus/icons-vue'
import { dump } from 'js-yaml'
import {
  getStorageDiagnostics,
  getStorageOverview,
  getPersistentVolumeClaimYAML,
  getPersistentVolumeYAML,
  getStorageClassYAML,
  getStorageVolumeDetail,
  type StorageDiagnosticsResponse,
  type StorageFinding,
  type StorageFindingSummary,
  type StorageOverviewQuery,
  type StorageOverviewResponse,
  type StoragePodVolumeUse,
  type StorageVolumeCardItem,
  type StorageVolumeDetail
} from '@/api/kubernetes'
import {
  formatStorageBytes,
  formatStorageEvidence,
  levelToStorageSeverity,
  normalizeStorageFindings,
  sanitizeStorageEvidence,
  storageFindingLabel,
  storageFindingTagType,
  storagePermissionTagType,
  storagePermissionText,
  storagePhaseTagType,
  storageRelationText,
  storageSeverityText,
  storageStatusTagType,
  storageStatusText,
  storageUsagePercent,
  storageUsageSourceLabel,
  storageUsageStatus,
  storageUsageTagType,
  storageUsageText,
  storageUsageUsedText
} from './storageDisplay'
import StorageFindingTags from './StorageFindingTags.vue'
import StorageFilterBar from './StorageFilterBar.vue'
import StorageMetricCards from './StorageMetricCards.vue'
import StorageUsageCell from './StorageUsageCell.vue'
import StorageUsageHistoryPanel from './StorageUsageHistoryPanel.vue'

const props = defineProps<{
  clusterId?: number
}>()

const emit = defineEmits<{
  (e: 'count-update', value: number): void
  (e: 'summary-update', value: StorageOverviewResponse['summary']): void
}>()

const overview = ref<StorageOverviewResponse | null>(null)
const diagnostics = ref<StorageDiagnosticsResponse | null>(null)
const loading = ref(false)
const diagnosticsLoading = ref(false)
const detailLoading = ref(false)
const detailVisible = ref(false)
const diagnosticsVisible = ref(false)
const detail = ref<StorageVolumeDetail | null>(null)
const detailTab = ref('overview')
const viewMode = ref<'table' | 'cards'>('table')
const overviewError = ref<{ type: 'forbidden' | 'error'; message: string } | null>(null)
const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1366)
const yamlLoading = ref(false)
const yamlSections = ref<Array<{ key: string; title: string; content: string; emptyText: string }>>([])
let overviewRequestSeq = 0
let detailRequestSeq = 0
let yamlRequestSeq = 0
let routeSyncInProgress = false
const route = useRoute()
const router = useRouter()
const overviewQueryKeys = ['namespace', 'storageClass', 'phase', 'accessMode', 'volumeMode', 'provisioner', 'usageStatus', 'riskLevel', 'riskSeverity', 'riskCode', 'keyword', 'sortBy', 'sortOrder']

interface SummaryCardDetail {
  label: string
  action?: () => void
}

interface SummaryCard {
  key: string
  label: string
  value: string
  description?: string
  icon: Component
  tone: string
  clickable?: boolean
  action?: () => void
  details?: SummaryCardDetail[]
}

const filters = reactive<StorageOverviewQuery>({
  namespace: '*',
  page: 1,
  limit: 10,
  sortBy: 'risk',
  sortOrder: 'desc'
})

const pvcItems = computed(() => overview.value?.preview?.persistentVolumeClaims?.items || [])
const paginationTotal = computed(() => overview.value?.preview?.persistentVolumeClaims?.totalEstimated ?? overview.value?.total ?? pvcItems.value.length)
const storageClassGroups = computed(() => overview.value?.storageClassGroups || overview.value?.groups || [])
const pvcCardItems = computed(() => [...pvcItems.value].sort(comparePVCForTriage).slice(0, 10))
const hiddenPVCInCardView = computed(() => Math.max(0, pvcItems.value.length - pvcCardItems.value.length))
const namespaceOptions = computed(() => Array.from(new Set(pvcItems.value.map(item => item.namespace))).sort())
const storageClassOptions = computed(() => storageClassGroups.value.map(item => item.storageClassName).filter((item): item is string => item !== undefined).sort())
const findingSummaryOptions = computed(() => overview.value?.findingSummary || [])
const findingCodeOptions = computed(() => {
  const fromSummary = findingSummaryOptions.value.map(item => item.code).filter(Boolean)
  if (fromSummary.length) return Array.from(new Set(fromSummary)).sort()
  return Array.from(new Set(pvcItems.value.flatMap(item => itemFindings(item).map(finding => finding.code || finding.type || '')))).filter(Boolean).sort()
})

const summaryCards = computed<SummaryCard[]>(() => {
  const summary = overview.value?.summary
  const riskSummary = overview.value?.riskSummary
  return [
    {
      key: 'pvc',
      label: 'PVC',
      value: String(summary?.pvcCount ?? 0),
      description: 'PersistentVolumeClaims',
      icon: Coin,
      tone: 'tone-blue',
      clickable: true,
      action: () => applyQuickFilter({ phase: undefined, riskLevel: undefined, riskSeverity: undefined, riskCode: undefined, usageStatus: undefined }),
      details: [
        { label: `Bound ${summary?.boundPVCCount ?? 0}`, action: () => applyQuickFilter({ phase: 'Bound' }) },
        { label: `Pending ${summary?.pendingPVCCount ?? 0}`, action: () => applyQuickFilter({ phase: 'Pending' }) },
        { label: `Lost ${summary?.lostPVCCount ?? 0}`, action: () => applyQuickFilter({ phase: 'Lost' }) }
      ]
    },
    {
      key: 'pv',
      label: 'PV',
      value: String(summary?.pvCount ?? 0),
      description: 'PersistentVolumes',
      icon: Folder,
      tone: 'tone-green',
      clickable: true,
      action: () => navigateToTab('pvs', {}),
      details: [
        { label: `Released ${summary?.releasedPVCount ?? 0}`, action: () => navigateToTab('pvs', { phase: 'Released' }) },
        { label: `Failed ${summary?.failedPVCount ?? 0}`, action: () => navigateToTab('pvs', { phase: 'Failed' }) }
      ]
    },
    {
      key: 'sc',
      label: 'StorageClass',
      value: String(summary?.storageClassCount ?? 0),
      description: overview.value?.scope?.allNamespaces ? '全部可见 namespace' : overview.value?.scope?.namespace,
      icon: Box,
      tone: 'tone-slate',
      clickable: true,
      action: () => navigateToTab('storageclasses', {})
    },
    {
      key: 'risk',
      label: '风险 / 诊断',
      value: String(riskSummary?.riskObjectCount ?? summary?.riskVolumeCount ?? 0),
      description: `提示 ${riskSummary?.noticeObjectCount ?? summary?.noticeVolumeCount ?? 0}`,
      icon: Warning,
      tone: 'tone-orange',
      clickable: true,
      action: () => applyQuickFilter({ riskLevel: 'problem', riskSeverity: undefined, riskCode: undefined })
    },
    {
      key: 'metrics',
      label: '用量采集',
      value: usageSourceText(),
      description: prometheusText(),
      icon: DataLine,
      tone: usageSummaryTone(),
      clickable: true,
      action: () => applyQuickFilter({ usageStatus: 'not_collected', riskCode: undefined })
    },
    {
      key: 'requested',
      label: '申请容量',
      value: formatBytes(summary?.totalRequestedBytes),
      description: 'PVC requested',
      icon: DataAnalysis,
      tone: 'tone-purple'
    }
  ]
})

const degradedText = computed(() => {
  const reasons = overview.value?.degradedReasons || []
  if (!reasons.length) return '当前视图已降级，部分关联信息可能不完整。'
  return `当前视图已降级：${reasons.map(item => item.message).join('；')}`
})

const dataSourceItems = computed(() => {
  const dataSources = overview.value?.dataSources
  const permissions = overview.value?.permissions
  return [
    { key: 'kubernetesApi', label: 'Kubernetes API', value: statusText(dataSources?.kubernetesApi || 'ok'), type: statusTagType(dataSources?.kubernetesApi || 'ok') },
    { key: 'prometheus', label: 'Prometheus', value: statusText(dataSources?.prometheus || 'unknown'), type: statusTagType(dataSources?.prometheus || 'unknown') },
    { key: 'metrics', label: '用量指标', value: statusText(dataSources?.metrics || 'not_collected'), type: statusTagType(dataSources?.metrics || 'not_collected') },
    { key: 'pvPermission', label: 'PV 权限', value: permissionText(permissions?.persistentVolumes), type: permissionTagType(permissions?.persistentVolumes) },
    { key: 'eventsPermission', label: 'Events 权限', value: permissionText(permissions?.events), type: permissionTagType(permissions?.events) }
  ]
})

const shouldShowDataSourceStrip = computed(() => {
  const dataSources = overview.value?.dataSources
  const permissions = overview.value?.permissions
  return !!overview.value?.degraded ||
    dataSources?.prometheus === 'not_configured' ||
    dataSources?.prometheus === 'error' ||
    dataSources?.metrics === 'error' ||
    permissions?.persistentVolumes === 'denied' ||
    permissions?.events === 'denied'
})

const isEmptyResourceScope = computed(() => {
  const summary = overview.value?.summary
  if (!summary) return false
  return (summary.storageClassCount || 0) === 0 && (summary.pvCount || 0) === 0 && (summary.pvcCount || 0) === 0
})

const detailTitle = computed(() => detail.value ? `${detail.value.pvc.namespace}/${detail.value.pvc.name}` : 'PVC 详情')
const detailFindings = computed(() => detail.value ? normalizeFindings(detail.value.findings, detail.value.riskReasons) : [])
const detailUsageText = computed(() => detail.value ? usageFromStatus(detail.value.usage.status, detail.value.usage.usagePercent) : '-')
const detailDrawerSize = computed(() => {
  if (viewportWidth.value < 1024) return '100vw'
  if (viewportWidth.value < 1366) return '78vw'
  if (viewportWidth.value < 1536) return '720px'
  return '820px'
})
const diagnosticsDrawerSize = computed(() => viewportWidth.value < 1024 ? '100vw' : '560px')
const detailSummaryItems = computed(() => {
  if (!detail.value) return []
  return [
    { label: 'StorageClass', value: detailStorageClassName() },
    { label: 'PV', value: detail.value.pvc.pvName || detail.value.pv?.name || '-' },
    { label: '申请容量', value: formatBytes(detail.value.pvc.requestedBytes) },
    { label: 'PV 容量', value: formatBytes(detail.value.pv?.capacityBytes || detail.value.pvc.capacityBytes) },
    { label: '用量', value: detailUsageText.value },
    { label: 'Pod', value: `${detailPodSummary.value.active}/${detailPodSummary.value.total}` }
  ]
})
const relationNodes = computed(() => {
  if (!detail.value) return []
  const podSummary = detailPodSummary.value
  return [
    {
      key: 'storageclass',
      kind: 'StorageClass',
      name: detailStorageClassName(),
      description: detail.value.storageClass?.provisioner || relationReason('storageclass'),
      status: relationNodeStatus(detail.value.storageClass ? 'ok' : detail.value.permissions?.storageClasses === 'denied' ? 'degraded' : 'missing')
    },
    {
      key: 'pvc',
      kind: 'PVC',
      name: `${detail.value.pvc.namespace}/${detail.value.pvc.name}`,
      description: detail.value.pvc.phase,
      status: relationNodeStatus(detail.value.pvc.phase === 'Bound' ? 'ok' : 'degraded')
    },
    {
      key: 'pv',
      kind: 'PV',
      name: detail.value.pvc.pvName || detail.value.pv?.name || '-',
      description: detail.value.pvc.relationStatus && detail.value.pvc.relationStatus !== 'bound' ? relationText(detail.value.pvc.relationStatus) : detail.value.pv?.phase,
      status: relationNodeStatus(detail.value.pv ? 'ok' : detail.value.permissions?.persistentVolumes === 'denied' ? 'degraded' : 'missing')
    },
    {
      key: 'pod',
      kind: 'Pod',
      name: detail.value.permissions?.pods === 'denied' ? '无权限' : podSummary.total ? `${podSummary.active}/${podSummary.total} active` : '未挂载',
      description: podSummary.workloadNames || relationReason('pod'),
      status: relationNodeStatus(detail.value.permissions?.pods === 'denied' ? 'degraded' : podSummary.active > 0 ? 'ok' : 'missing')
    },
    {
      key: 'node',
      kind: 'Node',
      name: detail.value.permissions?.pods === 'denied' ? '无权限' : podSummary.nodeNames || '-',
      description: podSummary.nodes ? `${podSummary.nodes} 个节点` : '无运行中 Pod 节点',
      status: relationNodeStatus(detail.value.permissions?.pods === 'denied' ? 'degraded' : podSummary.nodes > 0 ? 'ok' : 'missing')
    }
  ]
})
const detailPodSummary = computed(() => {
  const pods = detail.value?.pods || []
  const activePods = pods.filter(pod => !pod.terminating && !['Succeeded', 'Failed'].includes(pod.phase || ''))
  const nodeNames = Array.from(new Set(activePods.map(pod => pod.nodeName).filter(Boolean))) as string[]
  const workloadNames = Array.from(new Set(pods.map(pod => pod.workload).filter(Boolean))) as string[]
  return {
    total: pods.length,
    active: activePods.length,
    terminating: pods.filter(pod => pod.terminating).length,
    nodes: nodeNames.length,
    workloads: workloadNames.length,
    nodeNames: nodeNames.slice(0, 3).join(', '),
    workloadNames: workloadNames.slice(0, 3).join(', ')
  }
})
const detailVolumeUseRows = computed<StoragePodVolumeUse[]>(() => {
  if (!detail.value) return []
  if (detail.value.volumeUses?.length) return detail.value.volumeUses
  return (detail.value.pods || []).map(pod => ({
    podNamespace: pod.namespace,
    podName: pod.name,
    workloadName: pod.workload,
    volumeName: '',
    nodeName: pod.nodeName,
    phase: pod.phase,
    terminating: pod.terminating
  }))
})
const detailSourceText = computed(() => {
  const source = detail.value?.source
  if (!source) return '-'
  if (source.dataSource) return `${source.dataSource.kind}/${source.dataSource.name}`
  if (source.dataSourceRef) return `${source.dataSourceRef.kind}/${source.dataSourceRef.name}`
  return source.volumeName || '-'
})
const detailBindingText = computed(() => {
  const mode = detail.value?.source?.bindingMode
  const map: Record<string, string> = {
    dynamic: '动态供应',
    'static-volume-name': '指定 volumeName',
    'static-selector': 'selector 绑定',
    unknown: '未知'
  }
  return map[mode || 'unknown'] || mode || '未知'
})
const kubectlCommands = computed(() => {
  if (!detail.value) return []
  const pvc = detail.value.pvc
  const commands = [
    `kubectl get pvc -n ${pvc.namespace} ${pvc.name} -o yaml`,
    `kubectl describe pvc -n ${pvc.namespace} ${pvc.name}`
  ]
  if (pvc.pvName) {
    commands.push(`kubectl get pv ${pvc.pvName} -o yaml`)
    commands.push(`kubectl describe pv ${pvc.pvName}`)
  }
  const scName = detail.value.storageClass?.name || pvc.storageClass?.name || pvc.storageClassName
  if (scName) {
    commands.push(`kubectl get storageclass ${scName} -o yaml`)
    commands.push(`kubectl describe storageclass ${scName}`)
  }
  commands.push(`kubectl events -n ${pvc.namespace} --for pvc/${pvc.name}`)
  commands.push(`kubectl get events -n ${pvc.namespace} --field-selector involvedObject.kind=PersistentVolumeClaim,involvedObject.name=${pvc.name} --sort-by=.lastTimestamp`)
  return commands
})

const applyRouteToFilters = () => {
  if (route.query.tab && route.query.tab !== 'overview') return
  const query = route.query
  for (const key of overviewQueryKeys) {
    const value = query[key]
    ;(filters as any)[key] = typeof value === 'string' ? value : undefined
  }
  normalizeOverviewFilterConflicts()
  filters.namespace = typeof query.namespace === 'string' && query.namespace ? query.namespace : '*'
  filters.page = 1
  filters.limit = Number(filters.limit || 10)
  filters.sortBy = filters.sortBy || 'risk'
  filters.sortOrder = filters.sortOrder || 'desc'
  delete filters.continue
}

const syncFiltersToRoute = () => {
  normalizeOverviewFilterConflicts()
  const next: Record<string, any> = { ...route.query, tab: 'overview' }
  for (const key of overviewQueryKeys) {
    const value = (filters as any)[key]
    if (value === undefined || value === null || value === '' || value === '*') {
      delete next[key]
    } else {
      next[key] = value
    }
  }
  delete next.continue
  delete next.page
  routeSyncInProgress = true
  router.replace({ query: next }).finally(() => {
    nextTick(() => {
      routeSyncInProgress = false
    })
  })
}

const applyQuickFilter = (patch: Partial<StorageOverviewQuery>) => {
  Object.assign(filters, patch)
  normalizeOverviewFilterConflicts()
  filters.page = 1
  delete filters.continue
  syncFiltersToRoute()
  loadData()
}

const normalizeOverviewFilterConflicts = () => {
  if (filters.riskCode) {
    filters.riskSeverity = undefined
    filters.riskLevel = undefined
    if (String(filters.riskCode).startsWith('usage_metrics_')) {
      filters.usageStatus = undefined
    }
    return
  }
  if (filters.riskSeverity) {
    filters.riskLevel = undefined
  }
}

const navigateToTab = (tab: string, patch: Record<string, any>) => {
  const next: Record<string, any> = { clusterId: route.query.clusterId, tab, ...patch }
  Object.keys(next).forEach((key) => {
    const value = next[key]
    if (value === undefined || value === null || value === '' || value === '*') delete next[key]
  })
  router.replace({ query: next })
}

const applyFindingSummary = (item: StorageFindingSummary) => {
  const tab = item.resource === 'pv' ? 'pvs' : item.resource === 'storageclass' ? 'storageclasses' : 'pvcs'
  if (tab === 'pvcs') {
    applyQuickFilter({ riskCode: item.code, riskSeverity: undefined, riskLevel: undefined })
    return
  }
  navigateToTab(tab, { riskCode: item.code })
}

const loadData = async () => {
  if (!props.clusterId) return
  const requestSeq = ++overviewRequestSeq
  loading.value = true
  overviewError.value = null
  try {
    const query: StorageOverviewQuery = { ...filters }
    if (query.namespace === '*') delete query.namespace
    const data = await getStorageOverview(props.clusterId, query)
    if (requestSeq !== overviewRequestSeq) return
    overview.value = data
    emit('count-update', data.summary?.pvcCount || 0)
    if (data.summary) emit('summary-update', data.summary)
  } catch (error: any) {
    if (requestSeq !== overviewRequestSeq) return
    if (error?.response?.status === 403) {
      overview.value = null
      overviewError.value = {
        type: 'forbidden',
        message: '当前用户无 persistentvolumeclaims list/get 权限，无法展示存储工作台主资源。'
      }
    } else {
      overviewError.value = {
        type: 'error',
        message: error?.message || '加载存储资源总览失败'
      }
    }
  } finally {
    if (requestSeq === overviewRequestSeq) loading.value = false
  }
}

const reloadFirstPage = () => {
  filters.page = 1
  delete filters.continue
  syncFiltersToRoute()
  loadData()
}

const handlePageChange = (page: number) => {
  filters.page = page
  delete filters.continue
  loadData()
}

const handleSizeChange = (size: number) => {
  filters.limit = size
  filters.page = 1
  delete filters.continue
  loadData()
}

const loadDiagnostics = async () => {
  if (!props.clusterId) return
  diagnosticsVisible.value = true
  diagnosticsLoading.value = true
  try {
    const query: StorageOverviewQuery = { ...filters }
    if (query.namespace === '*') delete query.namespace
    diagnostics.value = await getStorageDiagnostics(props.clusterId, query)
  } catch (error: any) {
    ElMessage.error(error?.message || '加载存储诊断失败')
  } finally {
    diagnosticsLoading.value = false
  }
}

const openDetail = async (volume: StorageVolumeCardItem) => {
  if (!props.clusterId) return
  const requestSeq = ++detailRequestSeq
  detailVisible.value = true
  detailTab.value = 'overview'
  detailLoading.value = true
  detail.value = null
  yamlSections.value = []
  try {
    const data = await getStorageVolumeDetail(props.clusterId, volume.namespace, volume.pvcName || volume.name || '')
    if (requestSeq !== detailRequestSeq) return
    detail.value = data
  } catch (error: any) {
    if (requestSeq !== detailRequestSeq) return
    ElMessage.error(error?.message || '加载 PVC 详情失败')
  } finally {
    if (requestSeq === detailRequestSeq) detailLoading.value = false
  }
}

const loadDetailYAML = async () => {
  if (!props.clusterId || !detail.value) return
  if (yamlSections.value.length || yamlLoading.value) return
  const requestSeq = ++yamlRequestSeq
  yamlLoading.value = true
  const pvc = detail.value.pvc
  const pvName = pvc.pvName || detail.value.pv?.name
  const scName = detailStorageClassName()
  const sections: Array<{ key: string; title: string; content: string; emptyText: string }> = []
  const loadSection = async (key: string, title: string, loader: () => Promise<unknown>, emptyText: string) => {
    try {
      const payload = await loader()
      sections.push({ key, title, content: dump(payload, { indent: 2, lineWidth: -1 }), emptyText })
    } catch (error: any) {
      sections.push({ key, title, content: '', emptyText: error?.message || emptyText })
    }
  }
  try {
    await loadSection(
      'pvc',
      `PVC ${pvc.namespace}/${pvc.name}`,
      () => getPersistentVolumeClaimYAML(props.clusterId!, pvc.namespace, pvc.name),
      'PVC YAML 不可用'
    )
    if (pvName) {
      await loadSection(
        'pv',
        `PV ${pvName}`,
        () => getPersistentVolumeYAML(props.clusterId!, pvName),
        'PV YAML 不可用，可能是权限不足或 PV 不存在'
      )
    } else {
      sections.push({ key: 'pv', title: 'PV', content: '', emptyText: '当前 PVC 尚未绑定 PV' })
    }
    if (scName && scName !== '-') {
      await loadSection(
        'storageclass',
        `StorageClass ${scName}`,
        () => getStorageClassYAML(props.clusterId!, scName),
        'StorageClass YAML 不可用，可能是权限不足或对象不存在'
      )
    } else {
      sections.push({ key: 'storageclass', title: 'StorageClass', content: '', emptyText: '当前 PVC 未指定 StorageClass' })
    }
    if (requestSeq === yamlRequestSeq) {
      yamlSections.value = sections
    }
  } finally {
    if (requestSeq === yamlRequestSeq) {
      yamlLoading.value = false
    }
  }
}

const filterByStorageClass = (name?: string) => {
  filters.storageClass = name || ''
  reloadFirstPage()
}

const copyKubectl = (row: StorageVolumeCardItem) => {
  const command = `kubectl get pvc -n ${row.namespace} ${row.pvcName || row.name} -o yaml`
  copyText(command)
}

const copyText = async (value: string) => {
  await navigator.clipboard.writeText(value)
  ElMessage.success('已复制')
}

const itemFindings = (item: StorageVolumeCardItem) => normalizeFindings(item.findings, item.riskReasons)
const normalizeFindings = normalizeStorageFindings

const comparePVCForTriage = (left: StorageVolumeCardItem, right: StorageVolumeCardItem) => {
  const rankDelta = pvcTriageRank(left) - pvcTriageRank(right)
  if (rankDelta !== 0) return rankDelta
  return (right.ageSeconds || 0) - (left.ageSeconds || 0)
}

const pvcTriageRank = (item: StorageVolumeCardItem) => {
  const findings = itemFindings(item)
  if (findings.some(finding => (finding.severity || levelToSeverity(finding.level)) === 'error')) return 0
  if (findings.some(finding => (finding.severity || levelToSeverity(finding.level)) === 'warning')) return 1
  if (item.phase === 'Lost' || item.phase === 'Failed') return 2
  if (item.phase === 'Pending') return 3
  if (usageStatus(item) === 'not_collected') return 4
  if (findings.length) return 5
  return 6
}

const usageStatus = storageUsageStatus

const visibleFindingTags = (row: StorageVolumeCardItem) => itemFindings(row).slice(0, 4)

const podRefText = (row: StorageVolumeCardItem) => `${row.podRefs?.activePods ?? row.podCount ?? 0} / ${row.podRefs?.totalPods ?? row.podCount ?? 0}`

const ageText = (seconds?: number) => {
  if (!seconds || seconds <= 0) return '-'
  const days = Math.floor(seconds / 86400)
  if (days >= 365) return `${Math.floor(days / 365)} 年`
  if (days >= 30) return `${Math.floor(days / 30)} 月`
  if (days >= 1) return `${days} 天`
  const hours = Math.floor(seconds / 3600)
  if (hours >= 1) return `${hours} 小时`
  return `${Math.max(1, Math.floor(seconds / 60))} 分钟`
}

const storageClassUsageText = (group: { pvcCount?: number; usageCollectedCount?: number; usagePartialCount?: number; usageErrorCount?: number; usageNotCollectedCount?: number; usedBytes?: number; usageSource?: string }) => {
  const collected = group.usageCollectedCount || 0
  const partial = group.usagePartialCount || 0
  const failed = group.usageErrorCount || 0
  const total = group.pvcCount || 0
  if (total > 0 && (collected || partial || failed || group.usageNotCollectedCount)) {
    return `用量 ${collected + partial}/${total} 已采集`
  }
  if (group.usedBytes && group.usedBytes > 0) return `用量 ${formatBytes(group.usedBytes)}`
  return group.usageSource === 'prometheus' ? '用量部分采集' : '用量未采集'
}

const storageClassParameterEntries = (group: { parametersSummary?: Record<string, string> }) =>
  Object.entries(group.parametersSummary || {}).slice(0, 4).map(([key, value]) => ({ key, value }))

const formatBytes = formatStorageBytes
const phaseTagType = storagePhaseTagType
const findingTagType = storageFindingTagType

const diagnosticTagType = (status: string, severity: string) => {
  if (severity === 'error' || status === 'error') return 'danger'
  if (severity === 'warning' || status === 'warning') return 'warning'
  return 'success'
}

const levelToSeverity = levelToStorageSeverity
const severityText = storageSeverityText

const usageSourceText = () => {
  const metrics = overview.value?.dataSources?.metrics
  if (metrics === 'collected') return '已采集'
  if (metrics === 'partial') return '部分采集'
  if (metrics === 'error') return '采集异常'
  return '未采集'
}

const usageSummaryTone = () => {
  const metrics = overview.value?.dataSources?.metrics
  if (metrics === 'collected') return 'tone-green'
  if (metrics === 'partial') return 'tone-blue'
  if (metrics === 'error') return 'tone-red'
  return 'tone-muted'
}

const prometheusText = () => overview.value?.dataSources?.prometheus === 'not_configured' ? 'Prometheus：未配置' : `Prometheus：${overview.value?.dataSources?.prometheus || '未知'}`

const usageText = (row: StorageVolumeCardItem) => usageFromStatus(usageStatus(row), row.usage?.usagePercent ?? row.usagePercent)

const usagePercent = storageUsagePercent
const usageSourceLabel = storageUsageSourceLabel
const usageUsedText = storageUsageUsedText
const usageFromStatus = storageUsageText
const usageTagType = storageUsageTagType

const storageClassText = (row: StorageVolumeCardItem) => {
  if (row.storageClass?.state === 'empty') return '不使用默认类'
  if (row.storageClass?.state === 'unset') return row.storageClass.resolvedDefaultClass ? `默认：${row.storageClass.resolvedDefaultClass}` : '未设置'
  if (row.storageClass?.state === 'denied') return `${row.storageClass.name || row.storageClassName || '-'}（无权限）`
  return row.storageClass?.name || row.storageClassName || '-'
}

const relationText = storageRelationText
const statusText = storageStatusText
const statusTagType = storageStatusTagType
const permissionText = storagePermissionText
const permissionTagType = storagePermissionTagType

const detailStorageClassName = () => {
  if (!detail.value) return '-'
  return detail.value.storageClass?.name || detail.value.pvc.storageClass?.name || detail.value.pvc.storageClassName || '-'
}

const relationNodeStatus = (status: 'ok' | 'degraded' | 'missing') => status

const relationReason = (kind: 'storageclass' | 'pod') => {
  if (!detail.value) return ''
  if (kind === 'storageclass') {
    if (detail.value.permissions?.storageClasses === 'denied') return 'StorageClass 权限不足'
    return 'StorageClass 信息不可用'
  }
  if (detail.value.permissions?.pods === 'denied') return 'Pod 权限不足'
  return '当前没有非终态 Pod 使用该 PVC'
}

const volumeUseWorkloadText = (row: StoragePodVolumeUse) =>
  row.workloadKind && row.workloadName ? `${row.workloadKind}/${row.workloadName}` : row.workloadName || '-'

const hasEvidence = (finding: StorageFinding) => !!finding.evidence && Object.keys(finding.evidence).length > 0

const evidenceSection = (finding: StorageFinding, section: 'strongEvidence' | 'weakEvidence') => {
  const value = finding.evidence?.[section]
  if (!value || typeof value !== 'object') return null
  return sanitizeEvidenceForDisplay(value)
}

const evidenceRemainder = (finding: StorageFinding) => {
  if (!finding.evidence) return null
  const rest: Record<string, unknown> = {}
  Object.entries(finding.evidence).forEach(([key, value]) => {
    if (key !== 'strongEvidence' && key !== 'weakEvidence') rest[key] = value
  })
  return Object.keys(rest).length ? sanitizeEvidenceForDisplay(rest) : null
}

const formatEvidence = formatStorageEvidence
const sanitizeEvidenceForDisplay = sanitizeStorageEvidence
const findingLabel = storageFindingLabel

const handleViewportResize = () => {
  viewportWidth.value = window.innerWidth
}

applyRouteToFilters()

onMounted(() => {
  handleViewportResize()
  window.addEventListener('resize', handleViewportResize)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleViewportResize)
})

watch(() => props.clusterId, () => {
  overview.value = null
  detail.value = null
  yamlSections.value = []
})

watch(() => route.query, () => {
  if (route.query.tab && route.query.tab !== 'overview') return
  if (routeSyncInProgress) return
  applyRouteToFilters()
  if (props.clusterId) loadData()
})

watch(detailTab, (tab) => {
  if (tab === 'yaml') loadDetailYAML()
})

defineExpose({ loadData, loadDiagnostics })
</script>

<style scoped>
.storage-overview {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.boundary-alert,
.degraded-alert,
.events-note {
  border-radius: 8px;
}

.state-panel {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 104px;
  padding: 18px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.state-panel strong {
  display: block;
  color: #111827;
  font-size: 15px;
}

.state-panel p {
  margin: 6px 0 0;
  color: #64748b;
  line-height: 1.5;
}

.state-panel.forbidden {
  border-color: #fecaca;
  background: #fff7f7;
}

.state-panel.error {
  border-color: #fed7aa;
  background: #fffbeb;
}

.state-panel.empty {
  border-style: dashed;
  background: #f8fafc;
}

.state-icon {
  width: 42px;
  height: 42px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  background: #f1f5f9;
  color: #334155;
}

.state-panel.forbidden .state-icon,
.state-panel.error .state-icon {
  background: #fff1f2;
  color: #dc2626;
}

.state-retry {
  margin-left: auto;
}

.datasource-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 14px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.datasource-item {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-height: 28px;
  padding: 4px 8px;
  border-radius: 8px;
  background: #f8fafc;
  color: #475569;
  font-size: 12px;
}

.degraded-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.storage-class-band {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 380px));
  gap: 12px;
  justify-content: flex-start;
}

.quick-filter-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 12px 14px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.quick-label {
  color: #64748b;
  font-size: 12px;
}

.quick-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 28px;
  padding: 4px 10px;
  border: 1px solid #dbe3ef;
  border-radius: 8px;
  background: #f8fafc;
  color: #0f172a;
  cursor: pointer;
}

.quick-chip:hover,
.quick-chip:focus-visible {
  border-color: #2563eb;
  outline: none;
}

.storage-class-card {
  min-height: 168px;
  padding: 14px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
  cursor: pointer;
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.storage-class-card:hover,
.storage-class-card:focus-visible {
  border-color: #111827;
  box-shadow: 0 8px 24px rgba(17, 24, 39, 0.08);
  transform: translateY(-1px);
  outline: none;
}

.sc-header,
.sc-meta,
.sc-counts,
.sc-findings,
.sc-params {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}

.sc-header {
  justify-content: space-between;
  align-items: flex-start;
}

.sc-title {
  min-width: 0;
}

.sc-title strong {
  display: block;
  color: #111827;
  font-size: 15px;
  line-height: 1.25;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sc-title p {
  margin: 4px 0 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.storage-class-card p,
.sc-meta,
.sc-counts,
.redaction-text {
  color: #64748b;
  font-size: 12px;
}

.sc-meta {
  margin-top: 10px;
  gap: 6px;
}

.sc-meta span {
  padding: 3px 8px;
  border: 1px solid #e2e8f0;
  border-radius: 999px;
  background: #f8fafc;
  color: #475569;
}

.sc-counts span,
.sc-param {
  padding: 3px 8px;
  border-radius: 999px;
  background: #f1f5f9;
  color: #475569;
}

.sc-counts {
  margin-top: 10px;
}

.sc-stats {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin-top: 10px;
}

.sc-stats > div {
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid #eef2f7;
  border-radius: 8px;
  background: #fbfdff;
}

.sc-stats span {
  display: block;
  color: #94a3b8;
  font-size: 11px;
}

.sc-stats strong {
  display: block;
  margin-top: 3px;
  color: #334155;
  font-size: 12px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sc-params {
  margin-top: 8px;
}

.sc-param {
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.list-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.list-toolbar > div:first-child {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.list-toolbar span {
  color: #64748b;
  font-size: 12px;
}

.list-toolbar :deep(.el-radio-button__inner) {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.volume-card-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.volume-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: 12px;
}

.volume-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 210px;
  padding: 14px;
  border: 1px solid #dbe3ef;
  border-radius: 8px;
  background: #fff;
  cursor: pointer;
}

.volume-card:hover,
.volume-card:focus-visible {
  border-color: #2563eb;
  box-shadow: 0 10px 24px rgba(37, 99, 235, 0.12);
  outline: none;
}

.volume-card header,
.volume-card-usage {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.volume-card header div,
.volume-card-meta {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.volume-card header span,
.volume-card-meta,
.volume-card-usage span {
  color: #64748b;
  font-size: 12px;
}

.volume-card-meta {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.volume-card-meta span {
  overflow-wrap: anywhere;
}

.card-limit-note {
  padding: 10px 12px;
  border: 1px dashed #cbd5e1;
  border-radius: 8px;
  background: #f8fafc;
  color: #475569;
  font-size: 12px;
}

.table-wrapper {
  border: 0;
  border-radius: 12px;
  overflow: hidden;
  background: #fff;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.modern-table {
  width: 100%;
}

.modern-table :deep(.el-table__body-wrapper) {
  border-radius: 0 0 12px 12px;
}

.modern-table :deep(.el-table__row) {
  transition: background-color 0.2s ease;
}

.modern-table :deep(.el-table__row:hover) {
  background-color: #f8fafc !important;
}

.modern-table :deep(.el-tag) {
  border-radius: 6px;
  padding: 3px 9px;
  font-weight: 500;
}

.resource-name-cell {
  border: 0;
  background: transparent;
  padding: 0;
  text-align: left;
  color: #0f172a;
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 12px;
  max-width: 100%;
}

.resource-icon-wrapper {
  width: 34px;
  height: 34px;
  border-radius: 8px;
  background: #f5f7fa;
  border: 1px solid #dcdfe6;
  color: #111827;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.resource-name-content {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.resource-name-content strong {
  color: #111827;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 190px;
}

.link-cell {
  border: 0;
  background: transparent;
  padding: 0;
  text-align: left;
  color: #0f172a;
  cursor: pointer;
  display: flex;
  flex-direction: column;
}

.link-cell span,
.capacity-cell span,
.resource-name-content span {
  color: #64748b;
  font-size: 12px;
}

.capacity-cell,
.relation-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.relation-cell strong {
  color: #111827;
  font-weight: 500;
  overflow-wrap: anywhere;
}

.usage-cell {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.usage-cell-main {
  display: flex;
  align-items: center;
  gap: 6px;
}

.usage-collected {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.usage-collected strong {
  color: #111827;
  font-size: 14px;
  font-weight: 700;
}

.usage-collected span {
  color: #64748b;
  font-size: 11px;
}

.usage-source {
  color: #94a3b8;
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pod-cell {
  display: inline-flex;
  align-items: baseline;
  gap: 3px;
  color: #64748b;
}

.pod-cell strong {
  color: #111827;
  font-size: 16px;
}

.finding-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.pagination-wrapper {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  padding: 16px 20px;
  border-top: 1px solid #f0f0f0;
  border-radius: 0 0 8px 8px;
  background: #fff;
}

.relation-chain,
.kubectl-list,
.detail-findings,
.resource-lines,
.evidence-sections {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.storage-detail-drawer :deep(.el-drawer__body) {
  overflow: auto;
}

.detail-identity {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 14px;
  padding: 14px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #f8fafc;
}

.detail-identity h3 {
  margin: 4px 0 0;
  color: #111827;
  font-size: 18px;
  line-height: 1.3;
  overflow-wrap: anywhere;
}

.detail-eyebrow {
  color: #64748b;
  font-size: 12px;
  font-weight: 600;
}

.detail-summary-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  margin-bottom: 14px;
}

.detail-summary-card {
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.detail-summary-card span,
.relation-kind,
.pod-summary-grid span {
  display: block;
  color: #64748b;
  font-size: 12px;
}

.detail-summary-card strong,
.pod-summary-grid strong {
  display: block;
  margin-top: 4px;
  color: #111827;
  overflow-wrap: anywhere;
}

.relation-path {
  display: flex;
  align-items: stretch;
  gap: 8px;
  margin-bottom: 12px;
  overflow-x: auto;
  padding-bottom: 4px;
}

.relation-node {
  min-width: 132px;
  max-width: 180px;
  padding: 12px;
  border: 1px solid #dbe3ef;
  border-radius: 8px;
  background: #fff;
  flex: 0 0 auto;
}

.relation-node strong {
  display: block;
  margin-top: 5px;
  color: #111827;
  line-height: 1.35;
  overflow-wrap: anywhere;
}

.relation-node small {
  display: block;
  margin-top: 4px;
  color: #64748b;
  line-height: 1.35;
  overflow-wrap: anywhere;
}

.relation-node.ok {
  border-color: #bbf7d0;
  background: #f0fdf4;
}

.relation-node.degraded {
  border-color: #fed7aa;
  background: #fffbeb;
}

.relation-node.missing {
  border-color: #dbe3ef;
  background: #f8fafc;
}

.relation-arrow {
  display: flex;
  align-items: center;
  color: #94a3b8;
  font-size: 18px;
  flex: 0 0 auto;
}

.backend-panel {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.backend-panel span {
  color: #64748b;
  overflow-wrap: anywhere;
}

.pod-summary-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
  margin-bottom: 12px;
}

.pod-summary-grid > div {
  padding: 10px 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.yaml-section-list {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.yaml-section {
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
  overflow: hidden;
}

.yaml-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  background: #f8fafc;
  border-bottom: 1px solid #e5e7eb;
}

.yaml-view {
  margin: 0;
  max-height: 420px;
  overflow: auto;
  padding: 12px;
  background: #0f172a;
  color: #e2e8f0;
  font-size: 12px;
  line-height: 1.5;
}

.condition-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.relation-chain span,
.kubectl-command,
.finding-item {
  padding: 10px 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #f8fafc;
}

.finding-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.finding-body {
  flex: 1;
  min-width: 0;
}

.finding-item p {
  margin: 4px 0 0;
  color: #64748b;
}

.finding-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 8px;
}

.evidence-collapse {
  margin-top: 8px;
}

.evidence-json {
  margin: 6px 0 0;
  padding: 10px;
  max-height: 260px;
  overflow: auto;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 6px;
  font-size: 12px;
  line-height: 1.5;
}

.node-affinity-panel {
  margin-top: 12px;
}

.node-affinity-panel h4 {
  margin: 0 0 8px;
}

.node-affinity-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.kubectl-command {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  align-items: center;
}

.kubectl-command code {
  overflow-wrap: anywhere;
}

.diagnostics-summary {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 12px;
  margin-bottom: 16px;
}

.diagnostics-summary > div,
.diagnostic-check {
  padding: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #fff;
}

.diagnostics-summary span {
  color: #64748b;
  font-size: 12px;
}

.diagnostics-summary strong {
  display: block;
  margin-top: 6px;
  font-size: 22px;
}

.diagnostic-checks {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.diagnostic-check {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}

.diagnostic-check p {
  margin: 4px 0 0;
  color: #64748b;
}

@media (max-width: 1365px) {
  .detail-summary-grid,
  .pod-summary-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 1023px) {
  .volume-card-grid,
  .storage-class-band {
    grid-template-columns: 1fr;
  }

  .list-toolbar {
    flex-direction: column;
    align-items: stretch;
  }

  .state-panel,
  .detail-identity {
    align-items: stretch;
    flex-direction: column;
  }

  .state-retry {
    margin-left: 0;
    width: 100%;
  }

  .detail-summary-grid,
  .pod-summary-grid {
    grid-template-columns: 1fr;
  }

  .relation-path {
    align-items: stretch;
  }

  .relation-node {
    min-width: 156px;
  }

  .kubectl-command {
    align-items: stretch;
    flex-direction: column;
  }
}
</style>
