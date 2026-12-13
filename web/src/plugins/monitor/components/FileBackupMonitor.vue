<template>
  <div class="file-backup-container">
    <AssetPageHeader title="文件备份监控" description="对录音、终端录制、桌面录屏和业务目录进行周期备份与成功率监控">
      <template #icon><el-icon><Files /></el-icon></template>
      <template #actions>
        <el-button :icon="Refresh" :loading="policyLoading" @click="loadAll">刷新</el-button>
        <el-button class="asset-primary-action" :icon="Plus" @click="handleAdd">新增策略</el-button>
      </template>
    </AssetPageHeader>

    <div class="monitor-summary">
      <div class="stat-card">
        <div class="stat-icon stat-icon-primary" aria-hidden="true"><el-icon><Files /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">策略总数</div>
          <div class="stat-value">{{ summary.totalPolicies }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-success" aria-hidden="true"><el-icon><CircleCheck /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">启用策略</div>
          <div class="stat-value">{{ summary.enabledPolicies }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-danger" aria-hidden="true"><el-icon><Warning /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">当前告警</div>
          <div class="stat-value">{{ summary.firingAlerts }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-muted" aria-hidden="true"><el-icon><DataLine /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">累计备份</div>
          <div class="stat-value">{{ formatBytes(summary.totalArtifactBytes) }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-warning" aria-hidden="true"><el-icon><Timer /></el-icon></div>
        <div class="stat-content">
          <div class="stat-label">最近成功</div>
          <div class="stat-value stat-time">{{ formatDateTime(summary.lastSuccessAt) }}</div>
        </div>
      </div>
    </div>

    <div class="asset-filter-bar">
      <div class="asset-filter-fields">
        <el-input
          v-model="searchForm.keyword"
          placeholder="搜索策略名或目标路径"
          clearable
          class="asset-filter-search"
          @keyup.enter="loadPolicies"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <el-select v-model="searchForm.mode" placeholder="模式" clearable class="asset-filter-select">
          <el-option label="平台托管" value="managed" />
          <el-option label="外部监控" value="monitor_only" />
        </el-select>
        <el-select v-model="searchForm.sourceType" placeholder="源类型" clearable class="asset-filter-select">
          <el-option label="本地路径" value="local_path" />
          <el-option label="SSH 远端主机" value="ssh_host" />
          <el-option label="终端录制" value="terminal_recordings" />
          <el-option label="桌面录屏" value="desktop_recordings" />
        </el-select>
        <el-select v-model="searchForm.status" placeholder="最近状态" clearable class="asset-filter-select">
          <el-option label="成功" value="success" />
          <el-option label="失败" value="failed" />
          <el-option label="待执行" value="pending" />
        </el-select>
      </div>
      <div class="asset-filter-actions">
        <el-button type="primary" @click="loadPolicies">
          <el-icon><Search /></el-icon>
          搜索
        </el-button>
        <el-button @click="handleReset">
          <el-icon><RefreshLeft /></el-icon>
          重置
        </el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab" class="asset-tab-panel asset-tabs" @tab-change="handleTabChange">
      <el-tab-pane label="备份策略" name="policies">
        <div class="asset-table-panel">
          <el-table
            v-loading="policyLoading"
            :data="policies"
            class="asset-list-table"
          >
            <el-table-column label="策略" min-width="230">
              <template #default="{ row }">
                <div class="policy-cell">
                  <div class="policy-name-row">
                    <span class="policy-name">{{ row.name }}</span>
                    <el-tag size="small" :type="row.enabled ? 'success' : 'info'" effect="plain">
                      {{ row.enabled ? '启用' : '停用' }}
                    </el-tag>
                  </div>
                  <div class="policy-path">{{ row.destinationPath || '-' }}</div>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="模式" width="110" align="center">
              <template #default="{ row }">
                <el-tag :type="row.mode === 'managed' ? 'primary' : 'warning'" effect="plain">
                  {{ row.mode === 'managed' ? '托管' : '外部' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="源类型" width="130">
              <template #default="{ row }">{{ sourceTypeText(row.sourceType) }}</template>
            </el-table-column>
            <el-table-column label="周期" width="150">
              <template #default="{ row }">{{ scheduleText(row) }}</template>
            </el-table-column>
            <el-table-column label="最近状态" width="120" align="center">
              <template #default="{ row }">
                <el-tag :type="statusTag(row.lastStatus)" effect="dark">
                  {{ statusText(row.lastStatus) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="最近成功" width="170">
              <template #default="{ row }">{{ formatDateTime(row.lastSuccessAt) }}</template>
            </el-table-column>
            <el-table-column label="下次运行" width="170">
              <template #default="{ row }">{{ formatDateTime(row.nextRunAt) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="230" fixed="right" align="center">
              <template #default="{ row }">
                <div class="action-buttons">
                  <el-tooltip content="立即执行" placement="top">
                    <el-button link class="action-btn" :loading="runningIds[row.id]" @click="handleRun(row)">
                      <el-icon><VideoPlay /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip content="编辑" placement="top">
                    <el-button link class="action-btn" @click="handleEdit(row)">
                      <el-icon><Edit /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-tooltip content="删除" placement="top">
                    <el-button link class="action-btn action-delete" @click="handleDelete(row)">
                      <el-icon><Delete /></el-icon>
                    </el-button>
                  </el-tooltip>
                </div>
              </template>
            </el-table-column>
          </el-table>
          <div class="asset-table-footer">
            <el-pagination
              v-model:current-page="policyPagination.page"
              v-model:page-size="policyPagination.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="policyPagination.total"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadPolicies"
              @current-change="loadPolicies"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="执行记录" name="runs">
        <div class="asset-table-panel">
          <el-table
            v-loading="runLoading"
            :data="runs"
            class="asset-list-table"
          >
            <el-table-column label="策略" prop="policyName" min-width="180" />
            <el-table-column label="触发" width="90" align="center">
              <template #default="{ row }">
                <el-tag size="small" effect="plain">{{ row.triggerType === 'schedule' ? '调度' : '手动' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="100" align="center">
              <template #default="{ row }">
                <el-tag :type="statusTag(row.status)" effect="dark">{{ statusText(row.status) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="扫描" width="110" align="center">
              <template #default="{ row }">
                <el-tag :type="scanStatusTag(row.scanStatus)" effect="plain">
                  {{ scanStatusText(row.scanStatus) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="备份判断" width="120" align="center">
              <template #default="{ row }">
                <el-tooltip :content="row.reasonCode || '-'" placement="top">
                  <el-tag :type="backupStatusTag(row.backupStatus)" effect="plain">
                    {{ backupStatusText(row.backupStatus) }}
                  </el-tag>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column label="文件/大小" width="150">
              <template #default="{ row }">{{ row.fileCount || 0 }} / {{ formatBytes(row.totalBytes) }}</template>
            </el-table-column>
            <el-table-column label="校验" width="140" align="center">
              <template #default="{ row }">
                <el-tooltip :content="row.verifyMessage || '-'" placement="top">
                  <el-tag :type="verifyTag(row.verifyStatus)" effect="plain">
                    {{ verifyText(row.verifyStatus) }}
                  </el-tag>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column label="清理" width="130">
              <template #default="{ row }">{{ row.cleanupCount || 0 }} / {{ formatBytes(row.cleanupBytes) }}</template>
            </el-table-column>
            <el-table-column label="开始时间" width="170">
              <template #default="{ row }">{{ formatDateTime(row.startedAt) }}</template>
            </el-table-column>
            <el-table-column label="最新文件" width="170">
              <template #default="{ row }">{{ formatDateTime(row.latestModTime) }}</template>
            </el-table-column>
            <el-table-column label="耗时" width="100">
              <template #default="{ row }">{{ formatDuration(row.durationMs) }}</template>
            </el-table-column>
            <el-table-column label="产物" min-width="180">
              <template #default="{ row }">
                <span class="artifact-name">{{ row.artifactName || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="110" fixed="right" align="center">
              <template #default="{ row }">
                <el-tooltip content="下载产物" placement="top">
                  <el-button
                    link
                    class="action-btn"
                    :disabled="!isDownloadableRun(row)"
                    @click="handleDownload(row)"
                  >
                    <el-icon><Download /></el-icon>
                  </el-button>
                </el-tooltip>
              </template>
            </el-table-column>
          </el-table>
          <div class="asset-table-footer">
            <el-pagination
              v-model:current-page="runPagination.page"
              v-model:page-size="runPagination.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="runPagination.total"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadRuns"
              @current-change="loadRuns"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="告警状态" name="alerts">
        <div class="asset-table-panel">
          <el-table
            v-loading="alertLoading"
            :data="alerts"
            class="asset-list-table"
          >
            <el-table-column label="策略" prop="policyName" min-width="180" />
            <el-table-column label="告警类型" prop="issueType" min-width="180" />
            <el-table-column label="级别" width="90" align="center">
              <template #default="{ row }">
                <el-tag :type="row.severity === 'critical' ? 'danger' : 'warning'" effect="plain">
                  {{ row.severity || 'warning' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="100" align="center">
              <template #default="{ row }">
                <el-tag :type="row.status === 'firing' ? 'danger' : 'success'" effect="dark">
                  {{ row.status === 'firing' ? '告警中' : '已恢复' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="消息" prop="message" min-width="300" show-overflow-tooltip />
            <el-table-column label="最近触发" width="170">
              <template #default="{ row }">{{ formatDateTime(row.lastFiredAt) }}</template>
            </el-table-column>
            <el-table-column label="恢复时间" width="170">
              <template #default="{ row }">{{ formatDateTime(row.resolvedAt) }}</template>
            </el-table-column>
            <el-table-column label="通知次数" prop="notifyCount" width="100" align="center" />
          </el-table>
          <div class="asset-table-footer">
            <el-pagination
              v-model:current-page="alertPagination.page"
              v-model:page-size="alertPagination.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="alertPagination.total"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadAlerts"
              @current-change="loadAlerts"
            />
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog
      v-model="dialogVisible"
      :title="dialogTitle"
      width="1120px"
      class="backup-edit-dialog"
      :close-on-click-modal="false"
      @close="handleDialogClose"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="112px">
        <el-row :gutter="16">
          <el-col :span="14">
            <el-form-item label="策略名称" prop="name">
              <el-input v-model="form.name" placeholder="录音文件每日备份" />
            </el-form-item>
          </el-col>
          <el-col :span="10">
            <el-form-item label="启用">
              <el-switch v-model="form.enabled" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="备份模式" prop="mode">
              <el-segmented
                v-model="form.mode"
                :disabled="isSSHSource"
                :options="[
                  { label: '平台托管', value: 'managed' },
                  { label: '外部监控', value: 'monitor_only' }
                ]"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="源类型" prop="sourceType">
              <el-select v-model="form.sourceType" style="width: 100%;" @change="handleSourceTypeChange">
                <el-option label="本地路径" value="local_path" />
                <el-option label="SSH 远端主机" value="ssh_host" />
                <el-option label="终端录制" value="terminal_recordings" />
                <el-option label="桌面录屏" value="desktop_recordings" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <div v-if="isSSHSource" class="ssh-config-panel">
          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item label="资产主机">
                <el-select
                  v-model="form.sourceConfig.assetHostId"
                  filterable
                  clearable
                  style="width: 100%;"
                  placeholder="选择已有 SSH 主机"
                  @change="applySelectedSSHHost"
                >
                  <el-option
                    v-for="item in sshHostOptions"
                    :key="item.id"
                    :label="sshHostLabel(item)"
                    :value="item.id"
                  />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item label="SSH 主机指纹">
                <el-input
                  v-model="form.sourceConfig.hostKeyFingerprint"
                  placeholder="SHA256:..."
                  clearable
                />
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item label="多路径模式">
                <el-select v-model="form.ruleConfig.pathMode" style="width: 100%;">
                  <el-option label="全部路径必须成功" value="all_paths" />
                  <el-option label="任一路径成功" value="any_path" />
                  <el-option label="按路径记录状态" value="per_path" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item label="要求新产物">
                <el-switch v-model="form.ruleConfig.requireNewArtifact" />
              </el-form-item>
            </el-col>
          </el-row>
          <el-alert
            type="warning"
            :closable="false"
            show-icon
            title="凭据、地址和端口均从资产主机获取；连接前会强制校验 SHA256 主机密钥指纹。"
          />
        </div>

        <el-form-item :label="isSSHSource ? '远端路径' : '源路径'">
          <el-input
            v-model="sourcePathsText"
            type="textarea"
            :rows="3"
            :placeholder="isSSHSource ? '每行一个远端绝对路径，例如 /data/recordings-backup' : '每行一个 backend 可见路径；终端录制/桌面录屏可留空使用系统配置'"
          />
        </el-form-item>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="包含规则">
              <el-input v-model="includeGlobsText" type="textarea" :rows="2" placeholder="*.wav&#10;*.mp4" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="排除规则">
              <el-input v-model="excludeGlobsText" type="textarea" :rows="2" placeholder="*.tmp&#10;*.part" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row v-if="isSSHSource" :gutter="16" class="ssh-scan-settings">
          <el-col :span="12">
            <el-form-item label="最大深度">
              <el-input-number
                v-model="form.sourceConfig.maxScanDepth"
                :min="1"
                :max="30"
                controls-position="right"
                class="number-input-wide"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="最大文件数">
              <el-input-number
                v-model="form.sourceConfig.maxScanFiles"
                :min="100"
                :max="1000000"
                controls-position="right"
                class="number-input-wide"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row v-if="isSSHSource" :gutter="16" class="ssh-scan-settings">
          <el-col :span="12">
            <el-form-item label="扫描超时">
              <el-input-number
                v-model="form.sourceConfig.scanTimeoutSeconds"
                :min="5"
                :max="3600"
                controls-position="right"
                class="number-input-wide"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="跟随软链">
              <el-switch v-model="form.sourceConfig.followSymlink" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="调度类型" prop="scheduleType">
              <el-select v-model="form.scheduleType" style="width: 100%;">
                <el-option label="每天或每 N 天" value="interval_days" />
                <el-option label="Cron" value="cron" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item v-if="form.scheduleType === 'cron'" label="Cron" prop="schedule">
              <el-input v-model="form.schedule" placeholder="0 2 * * *" />
            </el-form-item>
            <el-form-item v-else label="间隔天数" prop="intervalDays">
              <el-input-number v-model="form.intervalDays" :min="1" :max="365" style="width: 100%;" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col :span="8">
            <el-form-item label="锚点时间">
              <el-time-picker v-model="anchorTimeValue" format="HH:mm" value-format="HH:mm" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="宽限分钟">
              <el-input-number v-model="form.graceMinutes" :min="0" :max="10080" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="稳定秒数">
              <el-input-number v-model="form.stabilitySeconds" :min="0" :max="86400" style="width: 100%;" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row v-if="!isSSHSource" :gutter="16">
          <el-col :span="8">
            <el-form-item label="目标类型">
              <el-select v-model="form.destinationType" style="width: 100%;">
                <el-option label="本地" value="local" />
                <el-option label="NFS" value="nfs" />
                <el-option label="外部" value="external" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="16">
            <el-form-item label="目标路径" prop="destinationPath">
              <el-input v-model="form.destinationPath" placeholder="./data/file-backups" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col v-if="!isSSHSource" :span="8">
            <el-form-item label="保留天数">
              <el-input-number v-model="form.retentionDays" :min="1" :max="3650" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="最少文件">
              <el-input-number v-model="form.minFileCount" :min="0" :max="1000000" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="最小字节">
              <el-input-number v-model="form.minTotalBytes" :min="0" :max="999999999999" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col v-if="isSSHSource" :span="8">
            <el-form-item label="单文件字节">
              <el-input-number v-model="form.ruleConfig.minFileBytes" :min="0" :max="999999999999" style="width: 100%;" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col v-if="!isSSHSource" :span="8">
            <el-form-item label="Checksum">
              <el-select v-model="form.checksumMode" style="width: 100%;">
                <el-option label="SHA256" value="sha256" />
                <el-option label="不计算" value="none" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="isSSHSource ? 24 : 16">
            <el-form-item label="告警通道">
              <el-input v-model="channelIdsText" placeholder="通道 ID，逗号分隔；留空使用所有启用通道" />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <template #footer>
        <div class="dialog-footer">
          <el-button @click="handleProbeSource" :loading="probingSource">
            <el-icon><Check /></el-icon>
            {{ isSSHSource ? '测试扫描' : '测试源' }}
          </el-button>
          <el-button v-if="!isSSHSource" @click="handleProbeDestination" :loading="probingDestination">
            <el-icon><FolderOpened /></el-icon>
            测试目标
          </el-button>
          <el-button @click="dialogVisible = false">取消</el-button>
          <el-button class="asset-primary-action" @click="handleSubmit" :loading="submitting">确定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog v-model="probeDialogVisible" title="测试扫描结果" width="860px" class="probe-result-dialog">
      <div v-if="probeResult" class="probe-summary">
        <el-descriptions :column="3" border>
          <el-descriptions-item label="远端主机">{{ probeResult.remoteHost || '-' }}</el-descriptions-item>
          <el-descriptions-item label="扫描状态">
            <el-tag :type="scanStatusTag(probeResult.scanStatus)" effect="plain">
              {{ scanStatusText(probeResult.scanStatus) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="备份判断">
            <el-tag :type="backupStatusTag(probeResult.backupStatus)" effect="plain">
              {{ backupStatusText(probeResult.backupStatus) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="文件/大小">
            {{ probeResult.fileCount || 0 }} / {{ formatBytes(probeResult.totalBytes) }}
          </el-descriptions-item>
          <el-descriptions-item label="最新文件">{{ formatDateTime(probeResult.latestModTime) }}</el-descriptions-item>
          <el-descriptions-item label="耗时">{{ formatDuration(probeResult.durationMs) }}</el-descriptions-item>
          <el-descriptions-item label="原因码">{{ probeResult.reasonCode || '-' }}</el-descriptions-item>
          <el-descriptions-item label="结果" :span="2">{{ probeResult.message || '-' }}</el-descriptions-item>
        </el-descriptions>
      </div>

      <el-table :data="probeResult?.pathResults || []" class="asset-list-table probe-path-table">
        <el-table-column type="expand">
          <template #default="{ row }">
            <el-table :data="row.sampleFiles || []" size="small">
              <el-table-column label="样例文件" prop="path" min-width="260" show-overflow-tooltip />
              <el-table-column label="大小" width="120">
                <template #default="{ row: file }">{{ formatBytes(file.size) }}</template>
              </el-table-column>
              <el-table-column label="修改时间" width="170">
                <template #default="{ row: file }">{{ formatDateTime(file.modTime) }}</template>
              </el-table-column>
            </el-table>
          </template>
        </el-table-column>
        <el-table-column label="路径" prop="path" min-width="240" show-overflow-tooltip />
        <el-table-column label="状态" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="backupStatusTag(row.backupStatus)" effect="plain">
              {{ backupStatusText(row.backupStatus) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="文件/大小" width="150">
          <template #default="{ row }">{{ row.matchedFileCount || 0 }} / {{ formatBytes(row.totalBytes) }}</template>
        </el-table-column>
        <el-table-column label="最新文件" width="170">
          <template #default="{ row }">{{ formatDateTime(row.latestModTime) }}</template>
        </el-table-column>
        <el-table-column label="截断" width="80" align="center">
          <template #default="{ row }">
            <el-tag :type="row.truncated ? 'warning' : 'success'" effect="plain">
              {{ row.truncated ? '是' : '否' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="原因" prop="reasonCode" width="150" show-overflow-tooltip />
      </el-table>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
import {
  Check,
  CircleCheck,
  DataLine,
  Delete,
  Download,
  Edit,
  Files,
  FolderOpened,
  Plus,
  Refresh,
  RefreshLeft,
  Search,
  Timer,
  VideoPlay,
  Warning
} from '@element-plus/icons-vue'
import {
  createFileBackupPolicy,
  deleteFileBackupPolicy,
  downloadFileBackupRunArtifact,
  getFileBackupAlerts,
  getFileBackupPolicies,
  getFileBackupRuns,
  getFileBackupSummary,
  runFileBackupPolicy,
  testFileBackupDestination,
  testFileBackupSource,
  updateFileBackupPolicy,
  type FileBackupAlertState,
  type FileBackupProbeResult,
  type FileBackupPolicy,
  type FileBackupRun,
  type FileBackupSourceConfig,
  type FileBackupRuleConfig,
  type FileBackupSSHHostOption,
  type FileBackupSummary,
  getFileBackupSSHHosts
} from '@/api/file-backup'

type FileBackupPolicyForm = FileBackupPolicy & {
  sourceConfig: FileBackupSourceConfig
  ruleConfig: FileBackupRuleConfig
}

const activeTab = ref('policies')
const policyLoading = ref(false)
const runLoading = ref(false)
const alertLoading = ref(false)
const dialogVisible = ref(false)
const dialogTitle = ref('')
const submitting = ref(false)
const probingSource = ref(false)
const probingDestination = ref(false)
const formRef = ref<FormInstance>()
const runningIds = reactive<Record<number, boolean>>({})
const sshHostOptions = ref<FileBackupSSHHostOption[]>([])
const probeDialogVisible = ref(false)
const probeResult = ref<FileBackupProbeResult | null>(null)

const summary = ref<FileBackupSummary>({
  totalPolicies: 0,
  enabledPolicies: 0,
  firingAlerts: 0,
  successfulRuns: 0,
  failedRuns: 0,
  totalArtifactBytes: 0
})

const searchForm = reactive({
  keyword: '',
  status: '',
  mode: '',
  sourceType: ''
})

const policyPagination = reactive({ page: 1, pageSize: 20, total: 0 })
const runPagination = reactive({ page: 1, pageSize: 20, total: 0 })
const alertPagination = reactive({ page: 1, pageSize: 20, total: 0 })
const policies = ref<FileBackupPolicy[]>([])
const runs = ref<FileBackupRun[]>([])
const alerts = ref<FileBackupAlertState[]>([])

const defaultSourceConfig = (): FileBackupSourceConfig => ({
  type: 'local_path',
  assetHostId: undefined,
  host: '',
  port: 22,
  username: '',
  credentialId: undefined,
  paths: [],
  scanMode: 'sftp',
  scanTimeoutSeconds: 60,
  maxScanDepth: 5,
  maxScanFiles: 10000,
  followSymlink: false,
  strictHostKeyCheck: true,
  hostKeyFingerprint: ''
})

const defaultRuleConfig = (): FileBackupRuleConfig => ({
  include: ['*.wav', '*.mp4', '*.guac'],
  exclude: ['*.tmp', '*.part', '*.uploading', '*.swp'],
  minFileCount: 1,
  minFileBytes: 1,
  minTotalBytes: 1,
  stabilitySeconds: 120,
  pathMode: 'all_paths',
  requireNewArtifact: true,
  sampleLimit: 100
})

const form = reactive<FileBackupPolicyForm>({
  id: 0,
  name: '',
  enabled: true,
  mode: 'managed',
  sourceType: 'local_path',
  sourcePaths: [],
  includeGlobs: ['*.wav', '*.mp4', '*.guac'],
  excludeGlobs: ['*.tmp', '*.part'],
  scheduleType: 'interval_days',
  schedule: '',
  intervalDays: 1,
  anchorTime: '02:00',
  graceMinutes: 60,
  stabilitySeconds: 120,
  destinationType: 'local',
  destinationPath: './data/file-backups',
  retentionDays: 30,
  minFileCount: 1,
  minTotalBytes: 1,
  checksumMode: 'sha256',
  channelIds: [],
  sourceConfig: defaultSourceConfig(),
  ruleConfig: defaultRuleConfig()
})

const sourcePathsText = ref('')
const includeGlobsText = ref('*.wav\n*.mp4\n*.guac')
const excludeGlobsText = ref('*.tmp\n*.part')
const channelIdsText = ref('')
const anchorTimeValue = computed({
  get: () => form.anchorTime || '02:00',
  set: (value: string) => {
    form.anchorTime = value || '02:00'
  }
})
const isSSHSource = computed(() => form.sourceType === 'ssh_host')

const validateDestinationPath = (_rule: any, value: string, callback: (error?: Error) => void) => {
  if (isSSHSource.value || String(value || '').trim()) {
    callback()
    return
  }
  callback(new Error('请输入目标路径'))
}

const rules: FormRules = {
  name: [{ required: true, message: '请输入策略名称', trigger: 'blur' }],
  mode: [{ required: true, message: '请选择备份模式', trigger: 'change' }],
  sourceType: [{ required: true, message: '请选择源类型', trigger: 'change' }],
  scheduleType: [{ required: true, message: '请选择调度类型', trigger: 'change' }],
  destinationPath: [{ validator: validateDestinationPath, trigger: 'blur' }]
}

const lineTextToArray = (value: string) => {
  return value
    .split(/\r?\n|,/)
    .map(item => item.trim())
    .filter(Boolean)
}

const idsTextToArray = (value: string) => {
  return lineTextToArray(value)
    .map(item => Number(item))
    .filter(item => Number.isFinite(item) && item > 0)
}

const buildPayload = (): FileBackupPolicy => {
  const sourcePaths = lineTextToArray(sourcePathsText.value)
  const includeGlobs = lineTextToArray(includeGlobsText.value)
  const excludeGlobs = lineTextToArray(excludeGlobsText.value)
  const ruleConfig: FileBackupRuleConfig = {
    ...form.ruleConfig,
    include: includeGlobs,
    exclude: excludeGlobs,
    minFileCount: form.minFileCount,
    minTotalBytes: form.minTotalBytes,
    stabilitySeconds: form.stabilitySeconds,
    sampleLimit: form.ruleConfig.sampleLimit || 100
  }
  const sourceConfig: FileBackupSourceConfig = {
    ...form.sourceConfig,
    type: form.sourceType,
    paths: sourcePaths,
    scanMode: 'sftp'
  }
  const payload: FileBackupPolicy = {
    ...form,
    sourcePaths,
    includeGlobs,
    excludeGlobs,
    channelIds: idsTextToArray(channelIdsText.value),
    sourceConfig,
    ruleConfig
  }
  if (form.sourceType === 'ssh_host') {
    payload.mode = 'monitor_only'
    payload.destinationType = 'external'
    payload.destinationPath = ''
    payload.checksumMode = 'none'
    payload.sourceConfig = {
      ...sourceConfig,
      host: '',
      username: '',
      credentialId: undefined,
      strictHostKeyCheck: true
    }
  }
  return payload
}

const resetForm = () => {
  Object.assign(form, {
    id: 0,
    name: '',
    enabled: true,
    mode: 'managed',
    sourceType: 'local_path',
    sourcePaths: [],
    includeGlobs: ['*.wav', '*.mp4', '*.guac'],
    excludeGlobs: ['*.tmp', '*.part'],
    scheduleType: 'interval_days',
    schedule: '',
    intervalDays: 1,
    anchorTime: '02:00',
    graceMinutes: 60,
    stabilitySeconds: 120,
    destinationType: 'local',
    destinationPath: './data/file-backups',
    retentionDays: 30,
    minFileCount: 1,
    minTotalBytes: 1,
    checksumMode: 'sha256',
    channelIds: [],
    sourceConfig: defaultSourceConfig(),
    ruleConfig: defaultRuleConfig()
  })
  sourcePathsText.value = ''
  includeGlobsText.value = '*.wav\n*.mp4\n*.guac'
  excludeGlobsText.value = '*.tmp\n*.part'
  channelIdsText.value = ''
  probeResult.value = null
}

const loadSummary = async () => {
  summary.value = await getFileBackupSummary()
}

const loadPolicies = async () => {
  policyLoading.value = true
  try {
    const data = await getFileBackupPolicies({
      page: policyPagination.page,
      pageSize: policyPagination.pageSize,
      keyword: searchForm.keyword,
      status: searchForm.status,
      mode: searchForm.mode,
      sourceType: searchForm.sourceType
    })
    policies.value = data?.list || []
    policyPagination.total = data?.total || 0
  } finally {
    policyLoading.value = false
  }
}

const loadRuns = async () => {
  runLoading.value = true
  try {
    const data = await getFileBackupRuns({
      page: runPagination.page,
      pageSize: runPagination.pageSize
    })
    runs.value = data?.list || []
    runPagination.total = data?.total || 0
  } finally {
    runLoading.value = false
  }
}

const loadAlerts = async () => {
  alertLoading.value = true
  try {
    const data = await getFileBackupAlerts({
      page: alertPagination.page,
      pageSize: alertPagination.pageSize
    })
    alerts.value = data?.list || []
    alertPagination.total = data?.total || 0
  } finally {
    alertLoading.value = false
  }
}

const loadAll = async () => {
  await Promise.all([loadSummary(), loadPolicies(), loadRuns(), loadAlerts(), loadReferenceData()])
}

const loadReferenceData = async () => {
  const hosts = await getFileBackupSSHHosts()
  sshHostOptions.value = hosts || []
}

const handleTabChange = async () => {
  if (activeTab.value === 'runs') await loadRuns()
  if (activeTab.value === 'alerts') await loadAlerts()
}

const handleReset = async () => {
  searchForm.keyword = ''
  searchForm.status = ''
  searchForm.mode = ''
  searchForm.sourceType = ''
  policyPagination.page = 1
  await loadPolicies()
}

const handleAdd = () => {
  resetForm()
  dialogTitle.value = '新增文件备份策略'
  dialogVisible.value = true
}

const handleSourceTypeChange = () => {
  form.sourceConfig.type = form.sourceType
  if (form.sourceType === 'ssh_host') {
    form.mode = 'monitor_only'
    form.destinationType = 'external'
    form.destinationPath = ''
    form.checksumMode = 'none'
    form.sourceConfig = {
      ...defaultSourceConfig(),
      ...form.sourceConfig,
      type: 'ssh_host',
      scanMode: 'sftp',
      paths: lineTextToArray(sourcePathsText.value)
    }
    form.ruleConfig = {
      ...defaultRuleConfig(),
      ...form.ruleConfig,
      include: lineTextToArray(includeGlobsText.value),
      exclude: lineTextToArray(excludeGlobsText.value),
      minFileCount: form.minFileCount,
      minTotalBytes: form.minTotalBytes,
      stabilitySeconds: form.stabilitySeconds
    }
  } else {
    form.mode = form.mode || 'managed'
    form.destinationType = form.destinationType === 'external' ? 'local' : form.destinationType
    form.destinationPath = form.destinationPath || './data/file-backups'
    form.checksumMode = form.checksumMode === 'none' ? 'sha256' : form.checksumMode
  }
  formRef.value?.clearValidate()
}

const applySelectedSSHHost = () => {
  const selected = sshHostOptions.value.find(item => item.id === form.sourceConfig.assetHostId)
  if (!selected) return
  form.sourceConfig.host = selected.ip || selected.primaryPrivateIp || selected.primaryPublicIp || ''
  form.sourceConfig.port = selected.managementPort || selected.port || 22
  form.sourceConfig.username = selected.sshUser || ''
  form.sourceConfig.credentialId = selected.managementCredentialId || selected.credentialId || undefined
}

const handleEdit = (row: FileBackupPolicy) => {
  resetForm()
  const sourceConfig = {
    ...defaultSourceConfig(),
    ...(row.sourceConfig || {}),
    type: row.sourceType,
    paths: row.sourceConfig?.paths?.length ? row.sourceConfig.paths : (row.sourcePaths || [])
  }
  const ruleConfig = {
    ...defaultRuleConfig(),
    ...(row.ruleConfig || {}),
    include: row.ruleConfig?.include?.length ? row.ruleConfig.include : (row.includeGlobs || []),
    exclude: row.ruleConfig?.exclude?.length ? row.ruleConfig.exclude : (row.excludeGlobs || []),
    minFileCount: row.ruleConfig?.minFileCount || row.minFileCount,
    minTotalBytes: row.ruleConfig?.minTotalBytes || row.minTotalBytes,
    stabilitySeconds: row.ruleConfig?.stabilitySeconds || row.stabilitySeconds
  }
  Object.assign(form, {
    ...row,
    sourcePaths: row.sourcePaths || [],
    includeGlobs: row.includeGlobs || [],
    excludeGlobs: row.excludeGlobs || [],
    channelIds: row.channelIds || [],
    sourceConfig,
    ruleConfig
  })
  sourcePathsText.value = (sourceConfig.paths || []).join('\n')
  includeGlobsText.value = (ruleConfig.include || []).join('\n')
  excludeGlobsText.value = (ruleConfig.exclude || []).join('\n')
  channelIdsText.value = (row.channelIds || []).join(',')
  dialogTitle.value = '编辑文件备份策略'
  dialogVisible.value = true
}

const handleDelete = async (row: FileBackupPolicy) => {
  if (!row.id) return
  await ElMessageBox.confirm(`确定删除策略「${row.name}」吗？执行记录和告警状态会一并删除。`, '提示', { type: 'warning' })
  await deleteFileBackupPolicy(row.id)
  ElMessage.success('删除成功')
  await loadAll()
}

const handleRun = async (row: FileBackupPolicy) => {
  if (!row.id) return
  runningIds[row.id] = true
  try {
    await runFileBackupPolicy(row.id)
    ElMessage.success('执行完成')
    await loadAll()
  } finally {
    runningIds[row.id] = false
  }
}

const handleSubmit = async () => {
  if (!formRef.value) return
  await formRef.value.validate(async valid => {
    if (!valid) return
    if (isSSHSource.value && !form.sourceConfig.assetHostId) {
      ElMessage.warning('请选择有文件管理权限的资产主机')
      return
    }
    if (isSSHSource.value && !/^SHA256:[A-Za-z0-9+/]{43}=?$/.test(form.sourceConfig.hostKeyFingerprint || '')) {
      ElMessage.warning('请填写有效的 SHA256 SSH 主机密钥指纹')
      return
    }
    submitting.value = true
    try {
      const payload = buildPayload()
      if (payload.id) {
        await updateFileBackupPolicy(payload.id, payload)
        ElMessage.success('更新成功')
      } else {
        await createFileBackupPolicy(payload)
        ElMessage.success('创建成功')
      }
      dialogVisible.value = false
      await loadAll()
    } finally {
      submitting.value = false
    }
  })
}

const handleProbeSource = async () => {
  probingSource.value = true
  try {
    const data = await testFileBackupSource(buildPayload())
    if (isSSHSource.value) {
      probeResult.value = data
      probeDialogVisible.value = true
    }
    ElMessage.success(`${data.message}，文件 ${data.fileCount} 个，大小 ${formatBytes(data.totalBytes)}`)
  } catch (error: any) {
    const data = error?.response?.data?.data as FileBackupProbeResult | undefined
    if (isSSHSource.value && data) {
      probeResult.value = data
      probeDialogVisible.value = true
    }
  } finally {
    probingSource.value = false
  }
}

const handleProbeDestination = async () => {
  probingDestination.value = true
  try {
    const data = await testFileBackupDestination(buildPayload())
    ElMessage.success(data.message || '目标路径检查通过')
  } finally {
    probingDestination.value = false
  }
}

const handleDownload = async (row: FileBackupRun) => {
  const blob = await downloadFileBackupRunArtifact(row.id)
  const url = window.URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = row.artifactName || `file-backup-${row.id}.tar.gz`
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  window.URL.revokeObjectURL(url)
}

const isDownloadableRun = (row: FileBackupRun) => {
  return row.status === 'success' && !!row.artifactName && !String(row.artifactUri || '').startsWith('ssh://')
}

const handleDialogClose = () => {
  formRef.value?.clearValidate()
}

const sourceTypeText = (value: string) => {
  const map: Record<string, string> = {
    local_path: '本地路径',
    ssh_host: 'SSH 远端主机',
    terminal_recordings: '终端录制',
    desktop_recordings: '桌面录屏'
  }
  return map[value] || value || '-'
}

const sshHostLabel = (item: FileBackupSSHHostOption) => {
  const host = item.ip || item.primaryPrivateIp || item.primaryPublicIp || '-'
  return `${item.name || `#${item.id}`} (${host})`
}

const scheduleText = (row: FileBackupPolicy) => {
  if (row.scheduleType === 'cron') return row.schedule || '-'
  return `每 ${row.intervalDays || 1} 天 ${row.anchorTime || '02:00'}`
}

const statusText = (value?: string) => {
  const map: Record<string, string> = {
    success: '成功',
    failed: '失败',
    running: '运行中',
    pending: '待执行'
  }
  return map[value || ''] || '待执行'
}

const statusTag = (value?: string) => {
  if (value === 'success') return 'success'
  if (value === 'failed') return 'danger'
  if (value === 'running') return 'warning'
  return 'info'
}

const verifyText = (value?: string) => {
  const map: Record<string, string> = {
    success: '校验通过',
    failed: '校验失败',
    skipped: '已跳过',
    pending: '待校验'
  }
  return map[value || 'pending'] || '待校验'
}

const verifyTag = (value?: string) => {
  if (value === 'success') return 'success'
  if (value === 'failed') return 'danger'
  if (value === 'skipped') return 'info'
  return 'warning'
}

const scanStatusText = (value?: string) => {
  const map: Record<string, string> = {
    success: '扫描成功',
    failed: '扫描失败',
    partial: '部分扫描'
  }
  return map[value || ''] || '-'
}

const scanStatusTag = (value?: string) => {
  if (value === 'success') return 'success'
  if (value === 'failed') return 'danger'
  if (value === 'partial') return 'warning'
  return 'info'
}

const backupStatusText = (value?: string) => {
  const map: Record<string, string> = {
    ok: '正常',
    missing: '缺失',
    too_small: '过小',
    stale: '过旧',
    partial: '不完整',
    scan_failed: '无法确认'
  }
  return map[value || ''] || '-'
}

const backupStatusTag = (value?: string) => {
  if (value === 'ok') return 'success'
  if (value === 'missing' || value === 'too_small' || value === 'stale' || value === 'scan_failed') return 'danger'
  if (value === 'partial') return 'warning'
  return 'info'
}

const formatDateTime = (dateTime?: string | null) => {
  if (!dateTime) return '-'
  return String(dateTime).replace('T', ' ').split('+')[0].split('.')[0]
}

const formatBytes = (value?: number) => {
  const size = Number(value || 0)
  if (size < 1024) return `${size} B`
  const units = ['KB', 'MB', 'GB', 'TB', 'PB']
  let current = size
  for (const unit of units) {
    current = current / 1024
    if (current < 1024) return `${current.toFixed(2)} ${unit}`
  }
  return `${current.toFixed(2)} PB`
}

const formatDuration = (value?: number) => {
  const ms = Number(value || 0)
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

onMounted(loadAll)
</script>

<style scoped>
.monitor-summary .stat-time { font-size: 14px; line-height: 1.4; overflow-wrap: anywhere; }

.policy-cell {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.policy-name-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.policy-name {
  font-weight: 600;
  color: #111827;
}

.policy-path,
.artifact-name {
  color: #6b7280;
  font-size: 12px;
  word-break: break-all;
}

.action-buttons {
  display: flex;
  justify-content: center;
  gap: 6px;
}

.action-btn {
  color: #374151;
}

.action-delete {
  color: #dc2626;
}

.ssh-config-panel {
  background: #f9fafb;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  padding: 14px 14px 0;
  margin-bottom: 16px;
}

.probe-summary {
  margin-bottom: 16px;
}

.probe-path-table {
  margin-top: 12px;
}

.number-input-wide {
  width: 100%;
}

:global(.backup-edit-dialog) {
  max-width: calc(100vw - 32px);
}

:global(.backup-edit-dialog .el-dialog__body) {
  max-height: calc(100vh - 180px);
  overflow-x: hidden;
  overflow-y: auto;
}

:global(.backup-edit-dialog .el-row) {
  margin-left: 0 !important;
  margin-right: 0 !important;
}

:global(.backup-edit-dialog .el-input-number .el-input__inner) {
  text-align: left;
}

</style>
