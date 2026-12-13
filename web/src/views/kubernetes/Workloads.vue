<template>
  <div class="workloads-container">
    <!-- 页面头部 -->
    <KubernetesPageHeader title="工作负载" description="管理 Kubernetes 工作负载资源" :icon="Tools">
      <template #actions>
        <el-select
          v-model="selectedClusterId"
          placeholder="选择集群"
          class="cluster-select"
          @change="handleClusterChange"
        >
          <template #prefix>
            <el-icon class="search-icon"><Platform /></el-icon>
          </template>
          <el-option
            v-for="cluster in clusterList"
            :key="cluster.id"
            :label="cluster.alias || cluster.name"
            :value="cluster.id"
          />
        </el-select>
        <el-button @click="router.push({ path: '/kubernetes/helm', query: { ...(selectedClusterId ? { clusterId: String(selectedClusterId) } : {}), ...(selectedNamespace ? { namespace: selectedNamespace } : {}) } })">
          <el-icon style="margin-right: 6px;"><Box /></el-icon>
          Helm 应用
        </el-button>
        <el-button class="black-button" @click="loadWorkloads">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </template>
    </KubernetesPageHeader>

    <el-alert v-if="accessError" :title="accessError" type="warning" :closable="false" show-icon>
      <el-button link @click="refreshAccess">重新检查权限</el-button>
    </el-alert>
    <!-- 工作负载类型标签 -->
    <KubernetesViewBar aria-label="工作负载类型">
      <button
        type="button"
        v-for="type in workloadTypes"
        :key="type.value"
        :class="['k8s-view-tab', 'type-tab', { active: selectedType === type.value }]"
        :aria-pressed="selectedType === type.value"
        @click="handleTypeChange(type.value)"
      >
        <el-icon class="type-icon">
          <component :is="type.icon" />
        </el-icon>
        <span class="type-label">{{ type.label }}</span>
        <span class="type-count" v-if="type.count !== undefined">({{ type.count }})</span>
      </button>
    </KubernetesViewBar>

    <!-- 操作栏 -->
    <KubernetesFilterBar as="section" aria-label="筛选和创建工作负载">
      <el-input
        v-model="searchName"
        placeholder="搜索工作负载名称..."
        clearable
        @clear="handleSearch"
        @keyup.enter="handleSearch"
        @input="handleSearch"
        class="search-input"
      >
        <template #prefix>
          <el-icon class="search-icon"><Search /></el-icon>
        </template>
      </el-input>

      <el-select
        v-model="selectedNamespace"
        placeholder="全部已授权命名空间"
        clearable
        filterable
        @change="handleNamespaceChange"
        class="namespace-select"
      >
        <template #prefix>
          <el-icon class="search-icon"><FolderOpened /></el-icon>
        </template>
        <el-option
          v-for="ns in namespaceList"
          :key="ns.name"
          :label="ns.name"
          :value="ns.name"
        />
      </el-select>
      <template #actions>
        <el-button type="primary" :disabled="!canCreateWorkload" @click="handleAddWorkloadYAML" class="add-button">
          <el-icon><Document /></el-icon>
          YAML创建
        </el-button>

        <el-button
          v-if="selectedType !== 'Pod'"
          type="success"
          :disabled="!canCreateWorkload" @click="handleAddWorkloadForm"
          class="add-button-form"
        >
          <el-icon><Edit /></el-icon>
          表单创建
        </el-button>
      </template>
    </KubernetesFilterBar>

    <div v-if="selectedNamespace" class="namespace-context-strip">
      <div class="namespace-context-main">
        <span class="context-muted">当前上下文</span>
        <span class="context-value">{{ selectedCluster?.alias || selectedCluster?.name || selectedClusterId }} / {{ selectedNamespace }}</span>
      </div>
      <div class="namespace-context-actions">
        <el-button link class="context-action" @click="handleShowNamespacePods">只看 Pod</el-button>
        <el-button link class="context-action" @click="handleClearNamespaceFilter">清除命名空间筛选</el-button>
      </div>
    </div>

    <!-- 批量操作栏 -->
    <div v-if="selectedWorkloads.length > 0" class="batch-action-bar">
      <div class="batch-action-left">
        <span class="selected-count">已选择 {{ selectedWorkloads.length }} 项</span>
      </div>
      <div class="batch-action-right">
        <el-button
          v-if="selectedType === 'Deployment' || selectedType === 'StatefulSet' || selectedType === 'DaemonSet'"
          :disabled="!canBatchWorkloads('update')" @click="handleBatchRestart"
          :loading="batchActionLoading"
          class="batch-btn"
        >
          <el-icon><Refresh /></el-icon>
          批量重启
        </el-button>
        <el-button
          v-if="selectedType === 'Deployment' || selectedType === 'StatefulSet'"
          :disabled="!canBatchWorkloads('update')" @click="handleBatchPause"
          :loading="batchActionLoading"
          type="warning"
          class="batch-btn"
        >
          <el-icon><VideoPause /></el-icon>
          批量停止
        </el-button>
        <el-button
          v-if="selectedType === 'Deployment' || selectedType === 'StatefulSet'"
          :disabled="!canBatchWorkloads('update')" @click="handleBatchResume"
          :loading="batchActionLoading"
          type="success"
          class="batch-btn"
        >
          <el-icon><VideoPlay /></el-icon>
          批量恢复
        </el-button>
        <el-button
          :disabled="!canBatchWorkloads('delete')" @click="handleBatchDelete"
          :loading="batchActionLoading"
          type="danger"
          class="batch-btn"
        >
          <el-icon><Delete /></el-icon>
          批量删除
        </el-button>
        <el-button @click="clearSelection" class="batch-btn">
          取消选择
        </el-button>
      </div>
    </div>

    <!-- 工作负载列表 -->
    <div class="table-wrapper">
      <el-table
        :data="paginatedWorkloadList"
        v-loading="loading"
        class="modern-table"
        size="default"
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        :row-style="{ height: '56px' }"
        :cell-style="{ padding: '8px 0' }"
      >
        <!-- 选择列 -->
        <el-table-column type="selection" width="55" fixed="left" />
        <!-- 名称列（所有类型通用，但显示内容不同） -->
        <el-table-column label="名称" min-width="200" fixed="left">
          <template #header>
            <span class="header-with-icon">
              <el-icon class="header-icon header-icon-blue"><Tools /></el-icon>
              名称
            </span>
          </template>
          <template #default="{ row }">
            <div class="workload-name-cell">
              <div class="workload-type-icon-box">
                <el-icon class="workload-type-icon-gold" :size="18">
                  <Tools />
                </el-icon>
              </div>
              <div class="workload-name-content">
                <el-tooltip :content="row.name" placement="top" effect="light">
                  <div class="workload-name clickable" @click="row.type === 'Pod' ? handlePodWorkloadClick(row) : handleShowDetail(row)">{{ row.name }}</div>
                </el-tooltip>
                <!-- Pod类型显示容器，其他类型显示命名空间 -->
                <div v-if="selectedType === 'Pod'" class="workload-namespace">{{ row.containers || '-' }}</div>
                <div v-else class="workload-namespace">{{ row.namespace }}</div>
              </div>
            </div>
          </template>
        </el-table-column>

        <!-- Pod 专用列 -->
        <template v-if="selectedType === 'Pod'">
          <!-- CPU/内存 列 -->
          <el-table-column label="CPU/内存配置" min-width="150">
            <template #default="{ row }">
              <div class="resource-cell">
                <div v-if="row.cpu || row.memory" class="resource-item">
                  <span v-if="row.cpu" class="resource-value">{{ row.cpu }}</span>
                  <span v-if="row.cpu && row.memory" class="resource-separator"> / </span>
                  <span v-if="row.memory" class="resource-value">{{ row.memory }}</span>
                </div>
                <div v-else class="resource-empty">-</div>
              </div>
            </template>
          </el-table-column>

          <!-- 状态列 -->
          <el-table-column label="状态" min-width="150" align="center">
            <template #default="{ row }">
              <div :class="['status-badge', `status-${row.podStatus?.toLowerCase()}`]">
                {{ row.podStatus || '-' }}
              </div>
            </template>
          </el-table-column>

          <!-- 重启次数 -->
          <el-table-column label="重启次数" width="100" align="center">
            <template #default="{ row }">
              <span>{{ row.restartCount ?? '-' }}</span>
            </template>
          </el-table-column>

          <!-- 命名空间 -->
          <el-table-column label="命名空间" width="150">
            <template #default="{ row }">
              <span>{{ row.namespace }}</span>
            </template>
          </el-table-column>

          <!-- Pod IP -->
          <el-table-column label="PodIP" width="140" align="center">
            <template #default="{ row }">
              <span class="pod-ip">{{ row.podIP || '-' }}</span>
            </template>
          </el-table-column>

          <!-- 调度节点 -->
          <el-table-column label="调度节点" min-width="150">
            <template #default="{ row }">
              <span>{{ row.node || '-' }}</span>
            </template>
          </el-table-column>
        </template>

        <!-- DaemonSet 专用列 -->
        <template v-if="selectedType === 'DaemonSet'">
          <!-- 准备就绪 -->
          <el-table-column label="准备就绪" width="120" align="center">
            <template #default="{ row }">
              <div class="pod-count-cell">
                <span class="pod-count">{{ row.readyPods || 0 }}/{{ row.desiredPods || 0 }}</span>
              </div>
            </template>
          </el-table-column>

          <!-- 当前调度 -->
          <el-table-column label="当前调度" width="100" align="center">
            <template #default="{ row }">
              <span>{{ row.currentScheduled ?? '-' }}</span>
            </template>
          </el-table-column>

          <!-- 期望调度 -->
          <el-table-column label="期望调度" width="100" align="center">
            <template #default="{ row }">
              <span>{{ row.desiredScheduled ?? '-' }}</span>
            </template>
          </el-table-column>
        </template>

        <!-- Deployment 和 StatefulSet 通用列 -->
        <template v-if="selectedType === 'Deployment' || selectedType === 'StatefulSet'">
          <!-- 标签 -->
          <el-table-column label="标签" width="120" align="center">
            <template #default="{ row }">
              <div class="label-cell" @click="showLabels(row)">
                <div class="label-badge-wrapper">
                  <span class="label-count">{{ Object.keys(row.labels || {}).length }}</span>
                  <el-icon class="label-icon"><PriceTag /></el-icon>
                </div>
              </div>
            </template>
          </el-table-column>

          <!-- 容器组 -->
          <el-table-column label="容器组" width="150" align="center">
            <template #default="{ row }">
              <div class="pod-count-cell">
                <span class="pod-count">{{ row.readyPods || 0 }}/{{ row.desiredPods || 0 }}</span>
                <span class="pod-label">Pods</span>
              </div>
            </template>
          </el-table-column>

          <!-- Requests/Limits -->
          <el-table-column label="Requests/Limits" min-width="200">
            <template #default="{ row }">
              <div class="resource-cell">
                <div v-if="row.requests?.cpu || row.limits?.cpu" class="resource-item">
                  <span class="resource-label">CPU:</span>
                  <span v-if="row.requests?.cpu" class="resource-value requests-value">{{ row.requests.cpu }}</span>
                  <span v-if="row.requests?.cpu && row.limits?.cpu" class="resource-separator">/</span>
                  <span v-if="row.limits?.cpu" class="resource-value limits-value">{{ row.limits.cpu }}</span>
                </div>
                <div v-if="row.requests?.memory || row.limits?.memory" class="resource-item">
                  <span class="resource-label">Mem:</span>
                  <span v-if="row.requests?.memory" class="resource-value requests-value">{{ row.requests.memory }}</span>
                  <span v-if="row.requests?.memory && row.limits?.memory" class="resource-separator">/</span>
                  <span v-if="row.limits?.memory" class="resource-value limits-value">{{ row.limits.memory }}</span>
                </div>
                <div v-if="!row.requests?.cpu && !row.requests?.memory && !row.limits?.cpu && !row.limits?.memory" class="resource-empty">-</div>
              </div>
            </template>
          </el-table-column>

          <!-- 镜像 -->
          <el-table-column label="镜像" min-width="300">
            <template #default="{ row }">
              <div class="image-cell">
                <el-tooltip
                  v-if="row.images && row.images.length > 0"
                  placement="top"
                  effect="light"
                >
                  <template #content>
                    <div class="image-tooltip-content">
                      <div v-for="(image, index) in row.images" :key="index" class="image-tooltip-item">
                        {{ image }}
                      </div>
                    </div>
                  </template>
                  <div class="image-list">
                    <span v-for="(image, index) in getDisplayImages(row.images)" :key="index" class="image-item">
                      {{ image }}
                    </span>
                    <span v-if="row.images.length > 2" class="image-more">
                      +{{ row.images.length - 2 }}
                    </span>
                  </div>
                </el-tooltip>
                <span v-else class="image-empty">-</span>
              </div>
            </template>
          </el-table-column>
        </template>

        <!-- Job 专用列 -->
        <template v-if="selectedType === 'Job'">
          <!-- 状态 -->
          <el-table-column label="状态" min-width="150" align="center">
            <template #default="{ row }">
              <div :class="['status-badge', `status-${row.status?.toLowerCase()}`]">
                {{ row.status || '-' }}
              </div>
            </template>
          </el-table-column>

          <!-- 耗时 -->
          <el-table-column label="耗时" width="150">
            <template #default="{ row }">
              <span>{{ row.duration || '-' }}</span>
            </template>
          </el-table-column>
        </template>

        <!-- CronJob 专用列 -->
        <template v-if="selectedType === 'CronJob'">
          <!-- 调度 -->
          <el-table-column label="调度" width="150">
            <template #default="{ row }">
              <span class="schedule-text">{{ row.schedule || '-' }}</span>
            </template>
          </el-table-column>

          <!-- 最后的调度时间 -->
          <el-table-column label="最后的调度时间" width="180">
            <template #default="{ row }">
              <span>{{ row.lastScheduleTime || '-' }}</span>
            </template>
          </el-table-column>

          <!-- 暂停 -->
          <el-table-column label="暂停" width="80" align="center">
            <template #default="{ row }">
              <el-tag v-if="row.suspended" type="info" size="small">是</el-tag>
              <el-tag v-else type="success" size="small">否</el-tag>
            </template>
          </el-table-column>
        </template>

        <!-- 存活时间（除 Pod 外的所有类型） -->
        <el-table-column v-if="selectedType !== 'Pod'" label="存活时间" width="150">
          <template #default="{ row }">
            <div class="age-cell">
              <el-icon class="age-icon"><Clock /></el-icon>
              <span>{{ formatAge(row.createdAt) }}</span>
            </div>
          </template>
        </el-table-column>

        <!-- Pod 的存活时间列 -->
        <el-table-column v-if="selectedType === 'Pod'" label="存活时间" width="150">
          <template #default="{ row }">
            <div class="age-cell">
              <el-icon class="age-icon"><Clock /></el-icon>
              <span>{{ formatAge(row.createdAt) }}</span>
            </div>
          </template>
        </el-table-column>

        <!-- 操作列 -->
        <el-table-column label="操作" width="365" fixed="right" align="center">
          <template #default="{ row }">
            <!-- Pod 类型工作负载的特殊菜单 -->
            <template v-if="selectedType === 'Pod'">
              <div class="action-buttons compact-actions">
                <AIOpsTriggerButton
                  v-if="selectedClusterId"
                  mode="table"
                  label="研判"
                  :highlight="row.status !== 'Running' && row.status !== 'Succeeded'"
                  :target="{
                    scenario: 'k8s_pod',
                    clusterId: selectedClusterId,
                    namespace: row.namespace,
                    resourceKind: 'Pod',
                    resourceName: row.name,
                  }"
                />
                <el-tooltip content="监控" placement="top">
                  <el-button link class="action-btn" aria-label="监控" @click="openPodMonitor(row)">
                    <el-icon :size="16"><Monitor /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip content="终端" placement="top">
                  <el-button link class="action-btn" :disabled="!canPodAction('exec', row)" @click="openPodTerminalFromRow(row)">
                    <el-icon :size="16"><Platform /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-button link class="action-btn" :disabled="!canPodAction('debug', row)" @click="openPodDebug(row)">调试</el-button>
                <el-tooltip content="文件浏览" placement="top">
                  <el-button link class="action-btn" :disabled="!canPodAction('exec', row)" @click="openPodFileBrowserFromRow(row)">
                    <el-icon :size="16"><FolderOpened /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip content="日志查询" placement="top">
                  <el-button link class="action-btn" aria-label="日志查询" :disabled="!canAccess('logs.query', row.namespace)" @click="openPodLogQuery(row)">
                    <el-icon :size="16"><DocumentChecked /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-popover
                  placement="bottom-end"
                  :width="240"
                  trigger="click"
                  popper-class="workload-action-popper"
                  @before-enter="fetchPodDetailsForMenu(row.name, row.namespace)"
                >
                  <template #reference>
                    <el-button link class="action-btn" title="更多">
                      <el-icon :size="16"><MoreFilled /></el-icon>
                    </el-button>
                  </template>
                  <div v-loading="podMenuLoading" class="pod-action-menu">
                    <template v-if="podMenuData && podMenuData.spec?.containers">
                      <!-- 容器选项 -->
                      <div v-for="container in podMenuData.spec.containers" :key="container.name" class="container-actions">
                        <div class="container-name">{{ container.name }}</div>
                        <div class="container-menu-items">
                          <div class="menu-item" v-if="canPodAction('exec', row)" @click="handleOpenFileBrowser(row.name, container.name, row.namespace)">
                            <el-icon><FolderOpened /></el-icon>
                            <span>文件浏览</span>
                          </div>
                          <div class="menu-item" v-if="canPodAction('exec', row)" @click="handleOpenTerminal(row.name, container.name, row.namespace, podMenuData, true)">
                            <el-icon><Monitor /></el-icon>
                            <span>终端</span>
                          </div>
                          <div class="menu-item" v-if="canPodAction('logs', row)" @click="handleOpenLogs(row.name, container.name, row.namespace)">
                            <el-icon><Document /></el-icon>
                            <span>实时日志</span>
                          </div>
                          <div class="menu-item" v-if="canAccess('logs.query', row.namespace)" @click="openContainerLogQuery(row, container.name)">
                            <el-icon><DocumentChecked /></el-icon>
                            <span>日志查询</span>
                          </div>
                        </div>
                      </div>
                      <!-- 分割线 -->
                      <el-divider style="margin: 8px 0" />
                      <!-- 删除 Pod -->
                      <div class="menu-item danger" v-if="canWorkload('delete', row)" @click="handleDeletePod(row.name, row.namespace)">
                        <el-icon><Delete /></el-icon>
                        <span>删除 Pod</span>
                      </div>
                    </template>
                    <div v-else-if="!podMenuLoading" class="menu-error">
                      加载失败
                    </div>
                  </div>
                </el-popover>
              </div>
            </template>
            <!-- 非Pod 类型工作负载的标准操作 -->
            <template v-else>
              <div class="action-buttons compact-actions">
                <AIOpsTriggerButton
                  v-if="selectedClusterId && ['Deployment', 'StatefulSet', 'DaemonSet'].includes(selectedType)"
                  mode="table"
                  label="研判"
                  :target="{
                    scenario: 'k8s_workload',
                    clusterId: selectedClusterId,
                    namespace: row.namespace,
                    resourceKind: selectedType,
                    resourceName: row.name,
                  }"
                />
                <!-- YAML 按钮 -->
                <el-tooltip content="YAML" placement="top">
                  <el-button link class="action-btn" @click="handleWorkloadYAML(row)">
                    <el-icon :size="16"><Document /></el-icon>
                  </el-button>
                </el-tooltip>
                <!-- 编辑按钮 -->
                <el-tooltip content="编辑" placement="top">
                  <el-button link class="action-btn" :disabled="!canWorkload('patch', row)" @click="handleWorkloadEdit(row)">
                    <el-icon :size="16"><Edit /></el-icon>
                  </el-button>
                </el-tooltip>
                <!-- 监控按钮 -->
                <el-tooltip v-if="isMonitorableWorkload(row.type)" content="监控" placement="top">
                  <el-button link class="action-btn" aria-label="监控" @click="openWorkloadMonitor(row)">
                    <el-icon :size="16"><Monitor /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip v-if="supportsLoggingWorkload(row.type)" content="日志查询" placement="top">
                  <el-button link class="action-btn" aria-label="日志查询" :disabled="!canAccess('logs.query', row.namespace)" @click="openWorkloadLogQuery(row)">
                    <el-icon :size="16"><DocumentChecked /></el-icon>
                  </el-button>
                </el-tooltip>

                <!-- 终端按钮 -->
                <el-tooltip v-if="supportsWorkloadTerminal(row.type)" content="终端" placement="top">
                  <el-button link class="action-btn" :disabled="!canAccess('pods.exec', row.namespace)" @click="openWorkloadTerminalSelector(row)">
                    <el-icon :size="16"><Platform /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip v-if="supportsWorkloadFileBrowser(row.type)" content="文件浏览" placement="top">
                  <el-button link class="action-btn" :disabled="!canAccess('pods.files', row.namespace)" @click="openWorkloadFileBrowserSelector(row)">
                    <el-icon :size="16"><FolderOpened /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-dropdown
                  trigger="click"
                  placement="bottom-end"
                  popper-class="workload-action-popper"
                  @command="(command) => handleWorkloadMoreCommand(command, row)"
                >
                  <el-button link class="action-btn" title="更多">
                    <el-icon :size="16"><MoreFilled /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="delete" :disabled="!canWorkload('delete', row)">
                        <el-icon><Delete /></el-icon>
                        <span class="danger-menu-text">删除</span>
                      </el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="filteredWorkloadList.length"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>

    <!-- 标签弹窗 -->
    <el-dialog
      v-model="labelDialogVisible"
      title="工作负载标签"
      width="700px"
      class="label-dialog"
    >
      <div class="label-dialog-content">
        <el-table :data="labelList" class="label-table" max-height="500">
          <el-table-column prop="key" label="Key" min-width="280">
            <template #default="{ row }">
              <div class="label-key-wrapper" @click="copyToClipboard(row.key, 'Key')">
                <span class="label-key-text">{{ row.key }}</span>
                <el-icon class="copy-icon"><CopyDocument /></el-icon>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="value" label="Value" min-width="350">
            <template #default="{ row }">
              <span class="label-value">{{ row.value }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="labelDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- YAML 查看 / 编辑 / 对比弹窗 -->
    <WorkloadYamlDialog
      v-model:visible="yamlDialogVisible"
      :cluster-id="selectedClusterId"
      :workload="selectedWorkload"
      :readonly="!canWorkload('patch', selectedWorkload)"
      @saved="loadWorkloads"
    />

    <!-- 工作负载详情对话框 -->
    <el-dialog
      v-model="detailDialogVisible"
      :title="`${detailData?.type || ''} - ${detailData?.name || ''}`"
      width="1200px"
      class="detail-dialog"
    >
      <div v-if="detailData" class="detail-wrapper">
        <!-- 基本信息区域 -->
        <div class="basic-info-section">
          <div class="detail-toolbar">
            <el-button size="small" :loading="detailStatusLoading" @click="refreshDetailWorkload">刷新状态</el-button>
            <span v-if="detailStatusCheckedAt">状态读取于 {{ detailStatusCheckedAt }}</span>
            <el-button v-if="isMonitorableWorkload(detailData.type)" size="small" class="black-button" @click="openWorkloadMonitor(detailData)">
              <el-icon><Monitor /></el-icon>
              监控
            </el-button>
            <el-button v-if="supportsLoggingWorkload(detailData.type)" size="small" @click="openWorkloadLogQuery(detailData)">
              <el-icon><DocumentChecked /></el-icon>
              日志查询
            </el-button>
          </div>
          <el-alert v-if="detailStatusError" :title="detailStatusError" type="error" :closable="false" show-icon />
          <el-alert v-else-if="detailRolloutStatus" :title="detailRolloutStatus.label" :description="detailRolloutStatus.message" :type="detailRolloutStatus.tone" :closable="false" show-icon />
          <!-- 第一行：名称、命名空间、存活时间 -->
          <div class="info-row">
            <div class="info-item">
              <span class="info-label">名称</span>
              <span class="info-value">{{ detailData.workload?.metadata?.name || detailData.name }}</span>
            </div>
            <div class="info-item">
              <span class="info-label">命名空间</span>
              <span class="info-value">{{ detailData.workload?.metadata?.namespace || detailData.namespace }}</span>
            </div>
            <div class="info-item">
              <span class="info-label">存活时间</span>
              <span class="info-value">{{ formatAgeShort(detailData.workload?.metadata?.creationTimestamp) }}</span>
            </div>
          </div>

          <!-- 第二行：镜像名称 -->
          <div class="info-row" v-if="getContainerImageList(detailData.workload).length > 0">
            <div class="info-item full-width">
              <span class="info-label">镜像名称</span>
              <div class="info-value images-list">
                <div v-for="(image, idx) in getContainerImageList(detailData.workload)" :key="idx" class="image-tag">
                  {{ image }}
                </div>
              </div>
            </div>
          </div>

          <!-- 第三行：标签 -->
          <div class="info-row" v-if="detailData.workload?.metadata?.labels && Object.keys(detailData.workload.metadata.labels).length > 0">
            <div class="info-item full-width">
              <span class="info-label">标签</span>
              <div class="info-value labels-list">
                <el-tag
                  v-for="(value, key) in detailData.workload.metadata.labels"
                  :key="key"
                  size="small"
                  class="label-tag"
                  type="info"
                >
                  {{ key }}: {{ value }}
                </el-tag>
              </div>
            </div>
          </div>

          <!-- 第四行：注解 -->
          <div class="info-row" v-if="detailData.workload?.metadata?.annotations && Object.keys(detailData.workload.metadata.annotations).length > 0">
            <div class="info-item full-width">
              <span class="info-label">注解</span>
              <div class="info-value">
                <el-tooltip :content="getAnnotationsTooltip(detailData.workload.metadata.annotations)" placement="top" effect="light" :show-after="500">
                  <span class="annotations-text">{{ getAnnotationsText(detailData.workload.metadata.annotations) }}</span>
                </el-tooltip>
              </div>
            </div>
          </div>
        </div>

        <!-- 标签页区域 -->
        <el-tabs v-model="activeDetailTab" type="border-card" class="detail-tabs">
          <el-tab-pane label="容器组" name="pods">
            <div class="tab-content">
              <el-table :data="detailData.pods" size="default" class="pods-table">
                <el-table-column prop="metadata.name" label="名称" min-width="220" show-overflow-tooltip>
                  <template #default="{ row }">
                    <div class="pod-name-cell" @click="showPodDetail(row)" style="cursor: pointer;">
                      <el-icon class="pod-icon"><Box /></el-icon>
                      <span class="pod-name">{{ row.metadata?.name }}</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="状态" width="90" align="center">
                  <template #default="{ row }">
                    <el-tag :type="getPodStatusType(row.status?.phase)" size="small" effect="plain">
                      {{ getPodStatusText(row.status?.phase) }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="CPU 使用量" width="120" align="center">
                  <template #default="{ row }">
                    <el-tooltip :content="getPodMetricTooltip(row)" placement="top"><span class="resource-value">{{ getPodCPU(row) }}</span></el-tooltip>
                    <small v-if="getPodMetricStatus(row) && getPodMetricStatus(row)?.state !== 'ready'" class="monitor-sample-warning">{{ sampleStatusLabel(getPodMetricStatus(row)) }}</small>
                  </template>
                </el-table-column>
                <el-table-column label="内存使用量" width="120" align="center">
                  <template #default="{ row }">
                    <el-tooltip :content="getPodMetricTooltip(row)" placement="top"><span class="resource-value">{{ getPodMemory(row) }}</span></el-tooltip>
                  </template>
                </el-table-column>
                <el-table-column label="重启" width="80" align="center">
                  <template #default="{ row }">
                    <span :class="{'restart-high': getRestartCount(row) > 5}">{{ getRestartCount(row) }}</span>
                  </template>
                </el-table-column>
                <el-table-column prop="spec.nodeName" label="节点" min-width="140" show-overflow-tooltip />
                <el-table-column label="操作" width="70" align="center" fixed="right">
                  <template #default="{ row }">
                    <el-dropdown trigger="click" @command="(cmd) => handlePodAction(cmd, row)">
                      <el-button type="primary" size="small" circle :icon="MoreFilled" />
                      <template #dropdown>
                        <el-dropdown-menu>
                          <el-dropdown-item :command="{ action: 'monitor', pod: row.metadata?.name }">
                            <el-icon><Monitor /></el-icon>
                            <span>监控</span>
                          </el-dropdown-item>
                          <el-dropdown-item v-for="container in row.spec?.containers || []" :key="container.name" disabled>
                            <div class="container-group-header">{{ container.name }}</div>
                          </el-dropdown-item>
                          <el-dropdown-item v-for="container in row.spec?.containers || []" :key="`terminal-${container.name}`" :command="{ action: 'terminal', container: container.name, pod: row.metadata?.name }">
                            <el-icon><Monitor /></el-icon>
                            <span>{{ container.name }} 终端</span>
                          </el-dropdown-item>
                          <el-dropdown-item v-for="container in row.spec?.containers || []" :key="`logs-${container.name}`" :command="{ action: 'logs', container: container.name, pod: row.metadata?.name }">
                            <el-icon><Document /></el-icon>
                            <span>{{ container.name }} 实时日志</span>
                          </el-dropdown-item>
                          <el-dropdown-item v-for="container in row.spec?.containers || []" :key="`query-logs-${container.name}`" :command="{ action: 'queryLogs', container: container.name, pod: row.metadata?.name }">
                            <el-icon><DocumentChecked /></el-icon>
                            <span>{{ container.name }} 日志查询</span>
                          </el-dropdown-item>
                        </el-dropdown-menu>
                      </template>
                    </el-dropdown>
                  </template>
                </el-table-column>
              </el-table>
            </div>
          </el-tab-pane>

          <el-tab-pane label="服务" name="services">
            <div class="tab-content">
              <el-table :data="detailData.services" class="detail-table services-table" v-if="detailData.services && detailData.services.length > 0">
                <el-table-column label="名称" min-width="220" show-overflow-tooltip>
                  <template #default="{ row }">
                    <div class="service-name-wrapper">
                      <el-icon class="service-icon"><Connection /></el-icon>
                      <span class="service-name-text">{{ row.metadata?.name || '-' }}</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="类型" width="110" align="center">
                  <template #default="{ row }">
                    <el-tag :type="getServiceTypeColor(row.spec?.type)" size="small" effect="plain">
                      {{ row.spec?.type || '-' }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="集群IP" width="130" align="center">
                  <template #default="{ row }">
                    <div class="ip-cell">
                      <span v-if="row.spec?.clusterIP" class="ip-text">{{ row.spec.clusterIP }}</span>
                      <span v-else class="empty-text">None</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="外部IP" width="130" align="center">
                  <template #default="{ row }">
                    <div class="ip-cell">
                      <span v-if="row.spec?.externalIPs && row.spec.externalIPs.length > 0" class="ip-text external-ip">
                        {{ row.spec.externalIPs[0] }}
                        <el-tooltip v-if="row.spec.externalIPs.length > 1" :content="row.spec.externalIPs.join(', ')" placement="top">
                          <span class="more-badge">+{{ row.spec.externalIPs.length - 1 }}</span>
                        </el-tooltip>
                      </span>
                      <span v-else-if="row.status?.loadBalancer?.ingress && row.status.loadBalancer.ingress.length > 0" class="ip-text external-ip">
                        {{ row.status.loadBalancer.ingress[0].ip || row.status.loadBalancer.ingress[0].hostname }}
                      </span>
                      <span v-else class="empty-text">-</span>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="端口" min-width="320">
                  <template #default="{ row }">
                    <div v-if="row.spec?.ports?.length > 0" class="ports-combined">
                      <div v-for="(port, idx) in row.spec.ports" :key="idx" class="port-row">
                        <div class="port-info">
                          <el-tag size="small" :type="port.protocol === 'TCP' ? '' : 'warning'" effect="plain">
                            {{ port.protocol || 'TCP' }}
                          </el-tag>
                          <span class="port-number">{{ port.port }}</span>
                          <el-icon class="port-arrow"><Right /></el-icon>
                          <span class="target-port">{{ port.targetPort || port.port }}</span>
                          <span v-if="row.spec?.type === 'NodePort' && port.nodePort" class="nodeport-badge">
                            NodePort: {{ port.nodePort }}
                          </span>
                        </div>
                        <div v-if="port.name" class="port-name">{{ port.name }}</div>
                      </div>
                    </div>
                    <span v-else class="empty-text">-</span>
                  </template>
                </el-table-column>
                <el-table-column label="存活时间" width="100" align="center">
                  <template #default="{ row }">
                    <span class="age-text">{{ calculateAge(row.metadata?.creationTimestamp) }}</span>
                  </template>
                </el-table-column>
              </el-table>
              <el-empty v-else description="暂无服务" :image-size="120" />
            </div>
          </el-tab-pane>

          <el-tab-pane label="路由" name="ingresses">
            <div class="tab-content">
              <div v-if="detailData.ingresses && detailData.ingresses.length > 0" class="ingress-content">
                <!-- 域名列表 -->
                <div class="ingress-hosts-section">
                  <div class="section-title">
                    <el-icon><Link /></el-icon>
                    <span>域名列表</span>
                  </div>
                  <div class="hosts-list">
                    <div v-for="ingress in ingressHosts" :key="ingress.host" class="host-item">
                      <div class="host-content">
                        <el-icon class="host-icon"><Platform /></el-icon>
                        <el-tooltip :content="ingress.host" placement="top">
                          <span class="host-text">{{ ingress.host }}</span>
                        </el-tooltip>
                      </div>
                      <div class="host-ingress-names">
                        <span v-for="name in ingress.names" :key="name" class="ingress-name-tag">{{ name }}</span>
                      </div>
                    </div>
                  </div>
                </div>

                <!-- 路由规则表格 -->
                <div class="ingress-rules-section">
                  <div class="section-title">
                    <el-icon><Guide /></el-icon>
                    <span>路由规则</span>
                  </div>
                  <el-table :data="ingressRules" class="ingress-rules-table">
                    <el-table-column label="名称" min-width="180">
                      <template #default="{ row }">
                        <div class="rule-name-cell">
                          <el-icon class="rule-icon"><Document /></el-icon>
                          <span class="rule-name-text">{{ row.ingressName }}</span>
                        </div>
                      </template>
                    </el-table-column>
                    <el-table-column label="域名" min-width="200" show-overflow-tooltip>
                      <template #default="{ row }">
                        <span class="host-text-cell">{{ row.host || '-' }}</span>
                      </template>
                    </el-table-column>
                    <el-table-column label="路径" min-width="180">
                      <template #default="{ row }">
                        <el-tooltip :content="`${row.pathType || 'Prefix'}: ${row.path || '/'}`" placement="top">
                          <span class="path-text-simple">{{ row.path || '/' }}</span>
                        </el-tooltip>
                      </template>
                    </el-table-column>
                    <el-table-column label="服务" min-width="150">
                      <template #default="{ row }">
                        <span class="service-name-cell">{{ row.serviceName || '-' }}</span>
                      </template>
                    </el-table-column>
                    <el-table-column label="端口" width="100" align="center">
                      <template #default="{ row }">
                        <span v-if="row.servicePort" class="port-number-cell">{{ row.servicePort }}</span>
                        <span v-else class="empty-text">-</span>
                      </template>
                    </el-table-column>
                  </el-table>
                </div>
              </div>
              <el-empty v-else description="暂无路由" :image-size="120" />
            </div>
          </el-tab-pane>

          <el-tab-pane label="运行时信息" name="runtime">
            <div class="tab-content">
              <div v-if="detailData.workload" class="runtime-content">
                <el-table :data="getRuntimeInfo()" class="runtime-table" border>
                  <el-table-column label="类别" width="150">
                    <template #default="{ row }">
                      <div class="runtime-category">
                        <el-icon :class="`category-icon ${row.iconClass}`"><component :is="row.icon" /></el-icon>
                        <span class="category-text">{{ row.category }}</span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="状态" min-width="150" align="center">
                    <template #default="{ row }">
                      <div class="status-cell">
                        <el-icon :class="`status-indicator status-${row.statusType} ${row.isLoading ? 'is-loading' : ''}`">
                          <component :is="row.statusIcon" />
                        </el-icon>
                        <span :class="`status-text status-${row.statusType}`">{{ row.status }}</span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="消息" min-width="350">
                    <template #default="{ row }">
                      <div class="message-cell">
                        <span class="message-text">{{ row.message }}</span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="最后更新时间" width="160" align="center">
                    <template #default="{ row }">
                      <span class="time-text">{{ row.lastUpdate }}</span>
                    </template>
                  </el-table-column>
                </el-table>
              </div>
              <el-empty v-else description="暂无运行时信息" :image-size="120" />
            </div>
          </el-tab-pane>

          <el-tab-pane v-if="detailData.type === 'Deployment'" label="暂停" name="paused">
            <div class="tab-content">
              <div class="paused-content">
                <div class="paused-header">
                  <div class="paused-icon-wrapper">
                    <el-icon class="paused-icon" :class="{ 'is-paused': isWorkloadPaused }">
                      <VideoPause v-if="isWorkloadPaused" />
                      <VideoPlay v-else />
                    </el-icon>
                  </div>
                  <div class="paused-title">
                    <h3>工作负载暂停状态</h3>
                    <p class="paused-status-text" :class="{ 'paused': isWorkloadPaused }">
                      {{ isWorkloadPaused ? '当前已暂停' : '当前运行中' }}
                    </p>
                  </div>
                </div>

                <div class="paused-control">
                  <div class="paused-switch-wrapper">
                    <span class="switch-label">暂停状态</span>
                    <el-switch
                      v-model="isWorkloadPaused"
                      size="large"
                      :loading="pauseLoading"
                      active-text="已暂停"
                      inactive-text="运行中"
                      :disabled="!canWorkload('update', detailData)" @change="handlePauseChange"
                      style="--el-switch-on-color: #f56c6c; --el-switch-off-color: #67c23a;"
                    />
                  </div>
                  <div class="paused-description">
                    <el-alert
                      :title="isWorkloadPaused ? '模板发布已暂停，已有副本仍由控制器维护。恢复更新后再确认发布结果。' : '模板更新未暂停，实际发布结果请查看控制器状态和就绪副本。'"
                      :type="isWorkloadPaused ? 'warning' : 'success'"
                      :closable="false"
                      show-icon
                    />
                  </div>
                </div>

                <div class="paused-info">
                  <el-descriptions :column="2" border>
                    <el-descriptions-item label="工作负载类型">
                      {{ workloadType }}
                    </el-descriptions-item>
                    <el-descriptions-item label="命名空间">
                      {{ detailData.workload?.metadata?.namespace || '-' }}
                    </el-descriptions-item>
                    <el-descriptions-item label="当前副本数">
                      {{ detailData.workload?.spec?.replicas || 0 }}
                    </el-descriptions-item>
                    <el-descriptions-item label="可用副本数">
                      {{ detailData.workload?.status?.availableReplicas || 0 }}
                    </el-descriptions-item>
                  </el-descriptions>
                </div>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane v-if="detailData.type === 'Deployment'" label="历史版本" name="revisions">
            <div class="tab-content">
              <el-alert v-if="detailData.revisionHistoryError" :title="detailData.revisionHistoryError" type="warning" :closable="false" show-icon />
              <div v-if="sortedReplicaSets.length > 0" class="revisions-content">
                <el-table :data="sortedReplicaSets" class="revisions-table" stripe>
                  <el-table-column label="版本" width="140" align="center">
                    <template #default="{ row }">
                      <div class="revision-cell">
                        <div class="revision-number-wrapper">
                          <span class="revision-icon">#</span>
                          <span class="revision-number">{{ getReplicaSetRevision(row) }}</span>
                        </div>
                        <el-tag v-if="isCurrentReplicaSet(row)" size="small" type="success" class="current-tag">
                          <el-icon><CircleCheck /></el-icon>
                          当前
                        </el-tag>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="镜像" min-width="350">
                    <template #default="{ row }">
                      <div class="images-column-enhanced">
                        <div v-for="(image, idx) in getReplicaSetImages(row)" :key="idx" class="image-card">
                          <div class="image-icon">
                            <el-icon><Box /></el-icon>
                          </div>
                          <div class="image-info">
                            <div class="image-name">{{ image }}</div>
                          </div>
                        </div>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="副本信息" width="160" align="center">
                    <template #default="{ row }">
                      <div class="replicas-info">
                        <div class="replica-item">
                          <span class="replica-label">期望</span>
                          <span class="replica-value">{{ row.spec?.replicas || 0 }}</span>
                        </div>
                        <div class="replica-divider"></div>
                        <div class="replica-item">
                          <span class="replica-label">就绪</span>
                          <span class="replica-value ready">{{ row.status?.availableReplicas || 0 }}</span>
                        </div>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="创建时间" width="180">
                    <template #default="{ row }">
                      <div class="time-cell">
                        <el-icon class="time-icon"><Clock /></el-icon>
                        <span class="time-text">{{ formatAgeShort(row.metadata?.creationTimestamp) }}</span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="状态" width="120" align="center">
                    <template #default="{ row }">
                      <div class="status-cell-enhanced">
                        <el-icon :class="`status-dot status-${getReplicaSetStatusType(row)}`">
                          <component :is="getStatusDotIcon(getReplicaSetStatusType(row))" />
                        </el-icon>
                        <span :class="`status-text-enhanced status-${getReplicaSetStatusType(row)}`">
                          {{ getReplicaSetStatusText(row) }}
                        </span>
                      </div>
                    </template>
                  </el-table-column>
                  <el-table-column label="操作" width="200" align="center" fixed="right">
                    <template #default="{ row }">
                      <div class="action-buttons">
                        <el-button
                          type="primary"
                          size="small"
                          plain
                          @click="handleViewReplicaSetYAML(row)"
                          class="action-btn view-btn"
                        >
                          <el-icon><Document /></el-icon>
                          <span>详情</span>
                        </el-button>
                        <el-button
                          v-if="!isCurrentReplicaSet(row)"
                          :disabled="!canWorkload('patch', detailData) || rollbackLoading || isWorkloadPaused || !/^[1-9]\d*$/.test(getReplicaSetRevision(row))"
                          :loading="rollbackLoading"
                          type="warning"
                          size="small"
                          plain
                          @click="handleRollback(row)"
                          class="action-btn rollback-btn"
                        >
                          <el-icon><RefreshLeft /></el-icon>
                          <span>回滚</span>
                        </el-button>
                      </div>
                    </template>
                  </el-table-column>
                </el-table>
              </div>
              <el-empty v-else description="暂无历史版本" :image-size="120" />
            </div>
          </el-tab-pane>
        </el-tabs>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="detailDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 工作负载编辑对话框 -->
    <el-dialog
      v-model="editDialogVisible"
      :title="isCreateMode ? '创建工作负载' : '编辑工作负载'"
      width="90%"
      :close-on-click-modal="false"
      class="workload-edit-dialog"
      @close="isCreateMode = false"
    >
      <div class="workload-edit-content" v-if="editWorkloadData">
        <!-- 左侧：基础信息 -->
        <div class="edit-sidebar">
          <BasicInfo
            :formData="editWorkloadData"
            :isCreateMode="isCreateMode"
            :namespaceList="namespaceList"
            @add-label="handleAddLabel"
            @remove-label="handleRemoveLabel"
            @add-annotation="handleAddAnnotation"
            @remove-annotation="handleRemoveAnnotation"
          />
        </div>

        <!-- 右侧：详细配置 -->
        <div class="edit-main">
          <el-tabs v-model="activeEditTab" type="border-card">
            <el-tab-pane label="容器配置" name="containers">
              <div class="tab-content">
                <ContainerConfig
                  :containers="editWorkloadData.containers || []"
                  :initContainers="editWorkloadData.initContainers || []"
                  :volumes="editWorkloadData.volumes || []"
                  @updateContainers="updateContainers"
                  @updateInitContainers="updateInitContainers"
                />
              </div>
            </el-tab-pane>
            <el-tab-pane label="存储" name="storage">
              <div class="tab-content">
                <VolumeConfig
                  :volumes="editWorkloadData.volumes || []"
                  :configMaps="configMaps"
                  :secrets="secrets"
                  :pvcs="pvcs"
                  @addVolume="handleAddVolume"
                  @removeVolume="handleRemoveVolume"
                  @update="handleUpdateVolumes"
                  @refreshConfigMaps="loadConfigMaps"
                  @refreshSecrets="loadSecrets"
                  @refreshPVCs="loadPVCs"
                />
              </div>
            </el-tab-pane>
            <el-tab-pane label="扩容配置" name="scaling">
              <div class="tab-content scaling-tab-content">
                <ScalingConfig
                  :workloadType="editWorkloadData.type"
                  :formData="editWorkloadData"
                  :scalingStrategy="scalingStrategyData"
                  :jobConfig="jobConfig"
                  :cronJobConfig="cronJobConfig"
                  @update:formData="handleUpdateFormData"
                  @update:scalingStrategy="handleUpdateScalingStrategy"
                  @update:jobConfig="updateJobConfig"
                  @update:cronJobConfig="updateCronJobConfig"
                />
              </div>
            </el-tab-pane>
            <el-tab-pane label="节点调度" name="scheduling">
              <div class="tab-content scheduling-tab-content">
                <!-- 调度类型 -->
                <div class="info-panel">
                  <div class="panel-header">
                    <span class="panel-icon">🎯</span>
                    <span class="panel-title">调度类型</span>
                  </div>
                  <div class="panel-content">
                    <NodeSelector
                      :formData="editWorkloadData"
                      :nodeList="nodeList"
                      :commonNodeLabels="[]"
                      @addMatchRule="handleAddMatchRule"
                      @removeMatchRule="handleRemoveMatchRule"
                      @update="handleUpdateScheduling"
                    />
                  </div>
                </div>

                <!-- 亲和性配置 -->
                <div class="info-panel">
                  <div class="panel-header">
                    <span class="panel-icon">🔗</span>
                    <span class="panel-title">亲和性配置</span>
                  </div>
                  <div class="panel-content">
                    <Affinity
                      :affinityRules="affinityRules"
                      :editingAffinityRule="editingAffinityRule"
                      :namespaceList="namespaceList"
                      @startAddAffinity="handleStartAddAffinity"
                      @cancelAffinityEdit="handleCancelAffinityEdit"
                      @saveAffinityRule="handleSaveAffinityRule"
                      @addMatchExpression="handleAddMatchExpression"
                      @removeMatchExpression="handleRemoveMatchExpression"
                      @addMatchLabel="handleAddMatchLabel"
                      @removeMatchLabel="handleRemoveMatchLabel"
                      @removeAffinityRule="handleRemoveAffinityRule"
                    />
                  </div>
                </div>

                <!-- 容忍度配置 -->
                <div class="info-panel">
                  <div class="panel-header">
                    <span class="panel-icon">✅</span>
                    <span class="panel-title">容忍度配置</span>
                  </div>
                  <div class="panel-content">
                    <Tolerations
                      :tolerations="editWorkloadData.tolerations || []"
                      @addToleration="handleAddToleration"
                      @removeToleration="handleRemoveToleration"
                    />
                  </div>
                </div>
              </div>
            </el-tab-pane>
            <el-tab-pane label="网络" name="network">
              <div class="tab-content">
                <Network
                  :formData="editWorkloadData"
                  @addDNSNameserver="handleAddDNSNameserver"
                  @removeDNSNameserver="handleRemoveDNSNameserver"
                  @addDNSSearch="handleAddDNSSearch"
                  @removeDNSSearch="handleRemoveDNSSearch"
                  @addDNSOption="handleAddDNSOption"
                  @removeDNSOption="handleRemoveDNSOption"
                />
              </div>
            </el-tab-pane>
            <el-tab-pane label="其他" name="others">
              <div class="tab-content">
                <Others :formData="editWorkloadData" />
              </div>
            </el-tab-pane>
          </el-tabs>
        </div>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="editDialogVisible = false">取消</el-button>
          <el-button type="primary" class="black-button" :disabled="!canWorkload(isCreateMode ? 'create' : 'patch', editWorkloadData)" @click="handleSaveEdit" :loading="editSaving">
            保存
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- Pod 容器选择对话框 -->
    <el-dialog
      v-model="containerSelectVisible"
      title="选择要进入的容器"
      width="min(920px, 88vw)"
      class="container-select-dialog"
      :close-on-click-modal="false"
    >
      <div class="container-select-content">
        <div class="container-select-context">
          <span>{{ selectedCluster?.alias || selectedCluster?.name || 'k8s' }}</span>
          <span>/</span>
          <span>{{ containerSelectContext.namespace }}</span>
          <span>/</span>
          <span>{{ containerSelectContext.pod }}</span>
        </div>
        <el-table
          :data="terminalContainerOptions"
          class="container-select-table"
          size="small"
          highlight-current-row
          @row-click="selectTerminalContainerRow"
        >
          <el-table-column width="48" align="center">
            <template #default="{ row }">
              <el-radio v-model="selectedContainerName" :label="row.name" />
            </template>
          </el-table-column>
          <el-table-column prop="name" label="容器" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="container-option-name">
                <span>{{ row.name }}</span>
                <el-tag v-if="row.recommended" size="small" type="success" effect="plain">推荐</el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="image" label="镜像" min-width="260" show-overflow-tooltip />
          <el-table-column prop="roleLabel" label="判断" width="120">
            <template #default="{ row }">
              <el-tag size="small" :type="row.recommended ? 'success' : 'info'" effect="plain">
                {{ row.roleLabel }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="state" label="状态" width="130">
            <template #default="{ row }">
              <div class="container-state-cell">
                <span>{{ row.state }}</span>
                <span v-if="row.reason" class="container-state-reason">{{ row.reason }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="Ready" width="86" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.ready ? 'success' : 'warning'" effect="plain">
                {{ row.ready ? '是' : '否' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="restartCount" label="重启" width="72" align="center" />
        </el-table>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="containerSelectVisible = false">取消</el-button>
          <el-button
            class="black-button"
            type="primary"
            :disabled="!selectedContainerName"
            @click="confirmContainerSelection"
          >
            进入终端
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 工作负载 Pod 终端选择 -->
    <el-dialog
      v-model="workloadPodSelectVisible"
      :title="`选择 Pod 终端 - ${workloadTerminalContext.type} ${workloadTerminalContext.namespace}/${workloadTerminalContext.name}`"
      width="min(1040px, 92vw)"
      :close-on-click-modal="false"
      class="workload-terminal-pod-dialog"
    >
      <div class="workload-terminal-pod-tip">
        优先展示 Running + Ready 的 Pod。DaemonSet 场景请确认节点后再进入终端。
      </div>
      <el-table
        v-loading="workloadPodSelectLoading"
        :data="workloadTerminalPods"
        size="default"
        class="terminal-pod-table"
        highlight-current-row
        @current-change="selectWorkloadTerminalPod"
        @row-dblclick="confirmWorkloadTerminalPod"
      >
        <el-table-column label="Pod" min-width="260" show-overflow-tooltip>
          <template #default="{ row }">
            <div class="terminal-pod-name-cell">
              <span class="terminal-pod-name">{{ row.metadata?.name }}</span>
              <small>{{ formatAge(row.metadata?.creationTimestamp) }}</small>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="getPodStatusType(row.status?.phase)" size="small" effect="plain">
              {{ getPodStatusText(row.status?.phase) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="Ready" width="100" align="center">
          <template #default="{ row }">
            {{ getReadyContainers(row) }}/{{ row.spec?.containers?.length || 0 }}
          </template>
        </el-table-column>
        <el-table-column label="重启" width="90" align="center">
          <template #default="{ row }">
            <span :class="{ 'restart-high': getRestartCount(row) > 5 }">{{ getRestartCount(row) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="spec.nodeName" label="节点" min-width="150" show-overflow-tooltip />
        <el-table-column label="容器" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">
            <span>{{ (row.spec?.containers || []).map(item => item.name).join(', ') || '-' }}</span>
          </template>
        </el-table-column>
      </el-table>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="workloadPodSelectVisible = false">取消</el-button>
          <el-button
            class="black-button"
            type="primary"
            :disabled="!selectedWorkloadTerminalPod"
            @click="confirmWorkloadTerminalPod"
          >
            进入终端
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 终端对话框 -->
    <el-dialog
      v-model="terminalDialogVisible"
      :width="terminalDialogWidth"
      :close-on-click-modal="false"
      :class="['terminal-dialog', 'terminal-shell-dialog', { 'is-terminal-fullscreen': terminalFullscreen }]"
      @close="handleCloseTerminal"
      @opened="handleDialogOpened"
    >
      <template #header>
        <div class="terminal-dialog-header">
          <div class="terminal-title-block">
            <div class="terminal-title">Pod 终端</div>
            <div class="terminal-subtitle">
              {{ selectedCluster?.alias || selectedCluster?.name || 'k8s' }} / {{ terminalData.namespace }} / {{ terminalData.pod }} / {{ terminalData.container }}
            </div>
          </div>
          <div class="terminal-header-actions">
            <span :class="['terminal-status-pill', `is-${terminalStatus}`]">
              <span class="terminal-status-dot"></span>
              {{ terminalStatusText }}
            </span>
            <span class="terminal-meta-pill is-audit">审计中</span>
            <el-dropdown
              v-if="terminalContainerOptions.length > 1"
              trigger="click"
              @command="handleSwitchTerminalContainer"
            >
              <el-button size="small" class="terminal-select-button" :disabled="terminalBusy">
                容器 {{ terminalData.container }}
                <el-icon><ArrowDown /></el-icon>
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item
                    v-for="option in terminalContainerOptions"
                    :key="option.name"
                    :command="option.name"
                  >
                    <div class="terminal-container-option">
                      <span>{{ option.name }}</span>
                      <small>{{ option.roleLabel }} / {{ option.state }}</small>
                    </div>
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <span v-else class="terminal-meta-pill">
              容器 {{ terminalData.container }}
            </span>
            <el-dropdown trigger="click" @command="handleSwitchTerminalShell">
              <el-button size="small" class="terminal-select-button" :disabled="terminalBusy">
                Shell {{ terminalShell }}
                <el-icon><ArrowDown /></el-icon>
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item
                    v-for="option in terminalShellOptions"
                    :key="option.value"
                    :command="option.value"
                  >
                    <div class="terminal-shell-option">
                      <span>{{ option.label }}</span>
                      <small>{{ option.description }}</small>
                    </div>
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button size="small" :disabled="terminalBusy" @click="handleReconnectTerminal">
              <el-icon><Refresh /></el-icon>
              重连
            </el-button>
            <el-button size="small" @click="handleClearTerminal">
              <el-icon><Delete /></el-icon>
              清屏
            </el-button>
            <el-button size="small" @click="handleToggleTerminalFullscreen">
              <el-icon><FullScreen /></el-icon>
              {{ terminalFullscreen ? '还原' : '全屏' }}
            </el-button>
            <el-button size="small" @click="handleOpenTerminalNewWindow">
              新窗口
            </el-button>
          </div>
        </div>
      </template>
      <div class="terminal-shell-container">
        <div class="terminal-container">
          <div v-if="terminalBusy" class="terminal-loading-overlay">
            <el-icon class="is-loading"><Loading /></el-icon>
            <span>{{ terminalLoadingText }}</span>
          </div>
          <div class="terminal-wrapper" ref="terminalWrapper"></div>
        </div>
      </div>
    </el-dialog>

    <!-- 日志对话框 -->
    <el-dialog
      v-model="logsDialogVisible"
      :title="`实时日志 - Pod: ${logsData.pod} | 容器: ${logsData.container}`"
      width="90%"
      :close-on-click-modal="false"
      class="logs-dialog"
      @opened="handleLogsDialogOpened"
    >
      <div class="logs-toolbar">
        <el-button size="small" @click="handleRefreshLogs" :loading="logsLoading">
          <el-icon><Refresh /></el-icon>
          刷新
        </el-button>
        <el-button size="small" @click="handleDownloadLogs">
          <el-icon><Download /></el-icon>
          下载
        </el-button>
        <el-button size="small" @click="logsAutoScroll = !logsAutoScroll" :type="logsAutoScroll ? 'primary' : 'default'">
          <el-icon><Bottom /></el-icon>
          {{ logsAutoScroll ? '自动滚动' : '停止滚动' }}
        </el-button>
        <el-select v-model="logsTailLines" size="small" style="width: 120px; margin-left: 10px;">
          <el-option label="最近100行" :value="100" />
          <el-option label="最近500行" :value="500" />
          <el-option label="最近1000行" :value="1000" />
          <el-option label="全部" :value="0" />
        </el-select>
      </div>
      <div class="logs-wrapper" ref="logsWrapper">
        <pre v-if="logsContent" class="logs-content">{{ logsContent }}</pre>
        <el-empty v-else-if="!logsLoading" description="暂无日志" />
        <div v-if="logsLoading" class="logs-loading">
          <el-icon class="is-loading"><Loading /></el-icon>
          <span>正在加载日志...</span>
        </div>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="logsDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- ReplicaSet YAML 对话框 -->
    <el-dialog
      v-model="replicaSetYamlDialogVisible"
      :title="`ReplicaSet YAML - ${replicaSetYamlData.name}`"
      width="900px"
      :close-on-click-modal="false"
      class="yaml-dialog"
    >
      <div class="yaml-dialog-content">
        <div class="yaml-editor-wrapper">
          <div class="yaml-line-numbers">
            <div v-for="line in replicaSetYamlLineCount" :key="line" class="line-number">{{ line }}</div>
          </div>
          <textarea
            v-model="replicaSetYamlContent"
            class="yaml-textarea"
            placeholder="YAML 内容"
            spellcheck="false"
            readonly
          ></textarea>
        </div>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="handleCopyReplicaSetYAML">
            <el-icon><CopyDocument /></el-icon>
            复制
          </el-button>
          <el-button type="primary" @click="replicaSetYamlDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 创建工作负载弹窗 -->
    <el-dialog
      v-model="createWorkloadDialogVisible"
      :title="`YAML创建${selectedType || ''}`"
      width="800px"
      :close-on-click-modal="false"
      class="create-workload-dialog"
    >
      <div class="yaml-create-mode">
        <div class="yaml-editor-container">
          <div class="yaml-editor-wrapper">
            <div class="yaml-line-numbers">
              <div v-for="line in createYamlLineCount" :key="line" class="line-number">{{ line }}</div>
            </div>
            <textarea
              v-model="createYamlContent"
              class="yaml-textarea"
              placeholder="请输入或修改 YAML 内容..."
              spellcheck="false"
            ></textarea>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="dialog-footer">
          <el-button @click="createWorkloadDialogVisible = false">取消</el-button>
          <el-button
            type="primary"
            :loading="createYamlLoading"
            @click="handleCreateFromYaml"
          >
            创建
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- Pod / 工作负载监控窗口 -->
    <el-dialog
      v-model="resourceMonitorDrawerVisible"
      width="min(94vw, 1440px)"
      top="3vh"
      :fullscreen="monitorFullscreen"
      destroy-on-close
      class="resource-monitor-dialog"
      @opened="resizeResourceHistoryChart"
      @close="handleCloseResourceMonitor"
    >
      <template #header>
        <div class="monitor-dialog-header">
          <div class="monitor-heading"><span>{{ resourceMonitorTitle }}</span><small>集群：{{ selectedCluster?.alias || selectedCluster?.name || '—' }}</small></div>
          <div class="monitor-window-actions">
            <el-button v-if="monitorParentTarget" size="small" @click="returnToWorkloadMonitor">返回工作负载</el-button>
            <el-button size="small" :aria-pressed="monitorFullscreen" @click="monitorFullscreen = !monitorFullscreen">{{ monitorFullscreen ? '退出全屏' : '全屏' }}</el-button>
          </div>
        </div>
        <div class="monitor-controls-row">
          <MonitorToolbar v-model:interval="monitorInterval" :admin="monitorAdmin" :refreshing="resourceMonitorRefreshing" :history-state="monitorHistoryState" :grafana-url="monitorGrafanaUrl" @refresh="refreshResourceMonitor" @configure="monitorDatasourceVisible = true" />
        </div>
      </template>
      <div ref="resourceMonitorBodyRef" class="resource-monitor-body">
        <el-skeleton v-if="resourceMonitorLoading" :rows="2" animated />
        <el-empty v-if="!resourceMonitorLoading && resourceMonitorError && !podMonitorOverview && !workloadMonitorOverview" :description="resourceMonitorError" />

        <template v-if="resourceMonitorDrawerVisible">
          <el-alert v-if="resourceMonitorError && (podMonitorOverview || workloadMonitorOverview)" :title="`刷新失败，以下为上次结果：${resourceMonitorError}`" type="warning" :closable="false" />
          <el-tabs v-model="monitorActiveTab" class="monitor-view-tabs" aria-label="监控视图">
            <el-tab-pane label="概览" name="overview" />
            <el-tab-pane v-if="workloadMonitorOverview" :label="`Pod（${workloadMonitorOverview.pods.total}）`" name="pods" />
            <el-tab-pane :label="`事件（${resourceMonitorEvents.length}）`" name="events" />
          </el-tabs>
          <MonitorCapabilityAlert compact :status="monitorSource?.metricsStatus" :message="resourceMonitorCapabilityMessage" :version="selectedCluster?.version" :container-scope="monitorSource?.containerScope" @retry="refreshResourceMonitor" />

          <MonitorMetricCards v-if="podMonitorOverview && monitorActiveTab === 'overview'" :cards="podMonitorCards" />

          <MonitorMetricCards v-else-if="workloadMonitorOverview && monitorActiveTab === 'overview'" :cards="workloadMonitorCards" />

          <section v-show="monitorActiveTab === 'overview'" class="monitor-section">
            <div class="monitor-section-title-row">
              <div class="monitor-section-title">
                资源趋势
                <span v-if="monitorContainerName" class="monitor-section-subtitle">/ {{ monitorContainerName }}</span>
              </div>
              <div class="monitor-section-actions">
                <el-button v-if="monitorContainerName" size="small" @click="showPodTotalHistory">Pod 整体</el-button>
                <el-radio-group v-model="resourceMonitorRange" size="small" :disabled="resourceHistoryLoading">
                  <el-radio-button label="1h">1h</el-radio-button>
                  <el-radio-button label="24h">24h</el-radio-button>
                  <el-radio-button label="7d">7d</el-radio-button>
                  <el-radio-button label="15d">15d</el-radio-button>
                </el-radio-group>
              </div>
            </div>
            <details v-if="workloadMonitorOverview" class="monitor-scope-note"><summary>历史统计口径</summary><p>当前仍存在的 Pod 在本次资源存续期内的历史合计；滚动更新或缩容后已删除的 Pod 不计入。</p></details>
            <el-alert v-if="monitorConfiguration?.configured && monitorConfiguration?.scopeStatus !== 'ready'" :title="monitorConfiguration?.message || '历史数据源范围需要管理员确认。'" type="warning" :closable="false" />
            <el-alert v-if="monitorHistoryConfigured === false" title="历史趋势尚未配置" type="info" :closable="false">
              <p>配置当前集群的 Prometheus 数据源后，可查询已采集并保留的历史资源指标；绑定不会补采过去的数据。</p>
              <el-button v-if="monitorAdmin" size="small" @click="monitorDatasourceVisible = true">配置 Prometheus</el-button>
              <span v-else>请联系管理员配置。</span>
            </el-alert>
            <MonitorSplitHistory
              v-else
              ref="resourceHistoryChartComponentRef"
              :points="resourceMonitorHistory?.points || []"
              :loading="resourceHistoryLoading"
              :error="resourceHistoryError"
              :metrics="resourceMonitorHistory?.metrics"
              :workload="!!workloadMonitorOverview"
              :start="resourceMonitorHistory?.start"
              :end="resourceMonitorHistory?.end"
            />
          </section>

          <template v-if="podMonitorOverview && monitorActiveTab === 'overview'">
            <section class="monitor-section">
              <div class="monitor-section-title">容器</div>
              <el-table :data="podMonitorOverview.containers" size="small" class="monitor-table">
                <el-table-column prop="name" label="名称" min-width="130" show-overflow-tooltip />
                <el-table-column label="Ready" width="80" align="center">
                  <template #default="{ row }">
                    <el-tag :type="row.ready ? 'success' : 'warning'" size="small">{{ row.ready ? '是' : '否' }}</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="CPU" width="90" align="right">
                  <template #default="{ row }">{{ formatMilliCPU(row.cpuUsedMilli) }}</template>
                </el-table-column>
                <el-table-column label="内存" width="100" align="right">
                  <template #default="{ row }">{{ formatBytes(row.memoryUsedBytes) }}</template>
                </el-table-column>
                <el-table-column label="采样状态" width="105"><template #default="{ row }">{{ sampleStatusLabel(row.metricsStatus) }}</template></el-table-column>
                <el-table-column prop="restartCount" label="重启" width="70" align="center" />
                <el-table-column label="CPU Request / Limit" min-width="155"><template #default="{ row }">{{ formatMilliCPU(row.cpuRequestMilli) }} / {{ formatMilliCPU(row.cpuLimitMilli) }}</template></el-table-column>
                <el-table-column label="内存 Request / Limit" min-width="165"><template #default="{ row }">{{ formatBytes(row.memoryRequestBytes) }} / {{ formatBytes(row.memoryLimitBytes) }}</template></el-table-column>
                <el-table-column label="操作" width="80" align="center">
                  <template #default="{ row }">
                    <el-button link size="small" @click="showContainerHistory(row.name)">趋势</el-button>
                  </template>
                </el-table-column>
              </el-table>
            </section>

            <section class="monitor-section">
              <div class="monitor-section-title">Conditions</div>
              <div v-if="podMonitorOverview.conditions.length" class="condition-list">
                <div v-for="condition in podMonitorOverview.conditions" :key="condition.type" class="condition-row">
                  <div>
                    <strong>{{ condition.type }}</strong>
                    <span>{{ condition.reason || '-' }}</span>
                  </div>
                  <el-tag :type="conditionTagType(condition.status)" size="small">{{ condition.status }}</el-tag>
                </div>
              </div>
              <el-empty v-else description="暂无 Conditions" :image-size="80" />
            </section>
          </template>

          <section v-if="workloadMonitorOverview && monitorActiveTab === 'pods'" class="monitor-section">
            <MonitorPodTable :key="monitorIdentity()" :pods="workloadMonitorOverview.pods.items || []" @open="drillIntoMonitorPod" />
          </section>
          <section v-if="workloadMonitorOverview && monitorActiveTab === 'overview'" class="monitor-section">
            <div class="monitor-section-title-row"><div class="monitor-section-title">Pod 状态</div><el-button link type="primary" @click="monitorActiveTab = 'pods'">查看全部 {{ workloadMonitorOverview.pods.total }} 个 Pod</el-button></div>
            <div class="monitor-pod-summary"><el-tag v-for="phase in workloadPhaseRows" :key="phase.name" type="info" effect="plain">{{ phase.name }} {{ phase.count }}</el-tag><span v-if="!workloadMonitorOverview.pods.total">当前没有 Pod</span></div>
            <MonitorPodTable v-if="workloadProblemPods.length" :pods="workloadProblemPods" @open="drillIntoMonitorPod" />
            <p v-else-if="workloadMonitorOverview.pods.total" class="monitor-section-subtitle">当前 Pod 均已就绪；资源采样状态见上方。</p>
          </section>

          <section v-if="monitorActiveTab === 'events'" class="monitor-section">
            <div class="monitor-section-title">事件</div>
            <MonitorEventsList :events="resourceMonitorEvents" empty-text="暂无事件" />
          </section>
        </template>
      </div>
    </el-dialog>

    <ClusterDatasourceDialog v-model="monitorDatasourceVisible" :cluster-id="selectedClusterId" :cluster-name="selectedCluster?.alias || selectedCluster?.name" @saved="monitorDatasourceSaved" />

    <!-- Pod 详情对话框 -->
    <PodDetail
      v-model:visible="podDetailVisible"
      :cluster-id="selectedClusterId"
      :namespace="selectedPodNamespace"
      :pod-name="selectedPodName"
      :uid="selectedPodUID"
    />

    <!-- 工作负载 / Pod 文件浏览目标选择 -->
    <el-dialog
      v-model="fileTargetSelectVisible"
      :title="fileTargetDialogTitle"
      width="min(1080px, 92vw)"
      :close-on-click-modal="false"
      class="file-target-dialog"
    >
      <div class="file-target-content">
        <div class="file-target-tip">
          选择 Running 状态的 Pod 和目标容器后打开文件浏览。多容器 Pod 默认不静默进入，避免误选 Sidecar。
        </div>
        <el-table
          v-loading="fileTargetLoading"
          :data="fileTargetPods"
          size="small"
          class="file-target-pod-table"
          highlight-current-row
          @current-change="selectFileTargetPod"
          @row-click="selectFileTargetPod"
        >
          <el-table-column label="Pod" min-width="260" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="terminal-pod-name-cell">
                <span class="terminal-pod-name">{{ row.metadata?.name }}</span>
                <small>{{ formatAge(row.metadata?.creationTimestamp) }}</small>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="110" align="center">
            <template #default="{ row }">
              <el-tag :type="getPodStatusType(row.status?.phase)" size="small" effect="plain">
                {{ getPodStatusText(row.status?.phase) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="Ready" width="96" align="center">
            <template #default="{ row }">
              {{ getReadyContainers(row) }}/{{ row.spec?.containers?.length || 0 }}
            </template>
          </el-table-column>
          <el-table-column label="重启" width="82" align="center">
            <template #default="{ row }">
              <span :class="{ 'restart-high': getRestartCount(row) > 5 }">{{ getRestartCount(row) }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="spec.nodeName" label="节点" min-width="150" show-overflow-tooltip />
          <el-table-column label="容器" min-width="220" show-overflow-tooltip>
            <template #default="{ row }">
              <span>{{ (row.spec?.containers || []).map(item => item.name).join(', ') || '-' }}</span>
            </template>
          </el-table-column>
        </el-table>

        <div class="file-target-section-title">容器</div>
        <el-table
          :data="fileTargetContainerOptions"
          size="small"
          class="container-select-table"
          highlight-current-row
          @row-click="selectFileTargetContainer"
        >
          <el-table-column width="48" align="center">
            <template #default="{ row }">
              <el-radio v-model="selectedFileTargetContainer" :label="row.name" />
            </template>
          </el-table-column>
          <el-table-column prop="name" label="容器" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="container-option-name">
                <span>{{ row.name }}</span>
                <el-tag v-if="row.recommended" size="small" type="success" effect="plain">推荐</el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="image" label="镜像" min-width="260" show-overflow-tooltip />
          <el-table-column prop="roleLabel" label="判断" width="120">
            <template #default="{ row }">
              <el-tag size="small" :type="row.recommended ? 'success' : 'info'" effect="plain">
                {{ row.roleLabel }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="state" label="状态" width="130">
            <template #default="{ row }">
              <div class="container-state-cell">
                <span>{{ row.state }}</span>
                <span v-if="row.reason" class="container-state-reason">{{ row.reason }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="Ready" width="86" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.ready ? 'success' : 'warning'" effect="plain">
                {{ row.ready ? '是' : '否' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="restartCount" label="重启" width="72" align="center" />
          <el-table-column label="文件浏览" width="170">
            <template #default="{ row }">
              <div class="file-browser-capability-cell">
                <el-tag
                  size="small"
                  :type="getFileTargetCapability(row).tagType"
                  effect="plain"
                >
                  <el-icon v-if="getFileTargetCapability(row).status === 'loading'" class="is-loading">
                    <Loading />
                  </el-icon>
                  {{ getFileTargetCapability(row).label }}
                </el-tag>
                <el-tooltip
                  v-if="getFileTargetCapability(row).reason"
                  :content="getFileTargetCapability(row).reason"
                  placement="top"
                  effect="light"
                >
                  <el-icon class="capability-reason-icon"><Warning /></el-icon>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>
        </el-table>
        <div v-if="selectedFileTargetCapability.reason" class="file-target-capability-summary">
          {{ selectedFileTargetCapability.reason }}
        </div>
      </div>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="fileTargetSelectVisible = false">取消</el-button>
          <el-button
            class="black-button"
            type="primary"
            :disabled="fileTargetConfirmDisabled"
            @click="confirmFileTargetSelection"
          >
            {{ fileTargetConfirmText }}
          </el-button>
        </div>
      </template>
    </el-dialog>

    <!-- File Browser 对话框 -->
    <FileBrowser
      v-model:visible="fileBrowserVisible"
      :cluster-id="selectedClusterId"
      :namespace="selectedFileBrowserNamespace"
      :pod-name="selectedFileBrowserPod"
      :container-name="selectedFileBrowserContainer"
      @open-terminal="handleOpenTerminalFromFileBrowser"
    />

    <ResourceOperationsDrawer v-model="operationDrawerVisible" :operation-id="currentOperationId" />
    <DebugSessionDialog v-model="debugSessionVisible" :target="debugSessionTarget" />

  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import KubernetesViewBar from './components/KubernetesViewBar.vue'
import KubernetesFilterBar from './components/KubernetesFilterBar.vue'
import AIOpsTriggerButton from '@/components/aiops/AIOpsTriggerButton.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { ref, onMounted, computed, nextTick, onUnmounted, watch } from 'vue'
import { ElMessage, ElMessageBox, ElLoading } from 'element-plus'
import { useRoute, useRouter } from 'vue-router'
import axios from 'axios'
import * as yaml from 'js-yaml'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import {
  Search,
  Tools,
  Grid,
  Platform,
  FolderOpened,
  PriceTag,
  Clock,
  Refresh,
  Edit,
  View,
  Document,
  Monitor,
  RefreshRight,
  RefreshLeft,
  Rank,
  Delete,
  CopyDocument,
  Box,
  ArrowDown,
  MoreFilled,
  Loading,
  Download,
  Bottom,
  Connection,
  Right,
  Link,
  Guide,
  CircleCheck,
  CircleClose,
  Warning,
  VideoPause,
  VideoPlay,
  Plus,
  FullScreen
} from '@element-plus/icons-vue'
import {
  getClusterList,
  getGrafanaLink,
  getPodContainerMonitorHistory,
  getPodMonitorHistory,
  getPodMonitorOverview,
  getWorkloadMonitorHistory,
  getWorkloadMonitorOverview,
  updateWorkload,
  getConfigMaps,
  getSecrets,
  getPersistentVolumeClaims,
  type Cluster,
  type PodMonitorHistory,
  type PodMonitorOverview,
  type WorkloadMonitorHistory,
  type WorkloadMonitorOverview,
  type ResourceMetricsStatus
} from '@/api/kubernetes'
// 导入工作负载编辑组件
import BasicInfo from './workload-components/BasicInfo.vue'
import ContainerConfig from './workload-components/ContainerConfig.vue'
import ScalingConfig from './workload-components/ScalingConfig.vue'
import NodeSelector from './workload-components/spec/NodeSelector.vue'
import Affinity from './workload-components/spec/Affinity.vue'
import Tolerations from './workload-components/spec/Tolerations.vue'
import Network from './workload-components/spec/Network.vue'
import Others from './workload-components/spec/Others.vue'
import VolumeConfig from './workload-components/VolumeConfig.vue'
import PodDetail from './PodDetail.vue'
import FileBrowser from './FileBrowser.vue'
import WorkloadYamlDialog from './components/WorkloadYamlDialog.vue'
import MonitorCapabilityAlert from './components/MonitorCapabilityAlert.vue'
import MonitorEventsList from './components/MonitorEventsList.vue'
import MonitorSplitHistory from './components/MonitorSplitHistory.vue'
import MonitorPodTable from './components/MonitorPodTable.vue'
import { formatMonitorCPU, sumPodMetric, type MonitorPod } from './components/monitorPresentation'
import MonitorMetricCards from './components/MonitorMetricCards.vue'
import MonitorToolbar from './components/MonitorToolbar.vue'
import ClusterDatasourceDialog from './components/ClusterDatasourceDialog.vue'
import { useMonitorChannel } from './composables/useMonitorChannel'
import { useKubernetesAccess } from './composables/useKubernetesAccess'
import { usePermissionStore } from '@/stores/permission'
import { buildResourceLoggingLocation, type ResourceLoggingTarget } from './logging-workbench/loggingResourceNavigation'
import { getWorkloadRolloutStatus, isCurrentDeploymentReplicaSet } from './workloadRolloutStatus'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import DebugSessionDialog from './components/DebugSessionDialog.vue'
import type { ResourceRef } from '@/api/resourceExplorer'
import { buildPodTerminalConnection } from '@/api/podTerminalTransport'
import { newOperationKey, submitResourceAction } from '@/api/resourceOperations'

// 工作负载接口定义
interface Workload {
  name: string
  namespace: string
  type: string
  labels?: Record<string, string>
  readyPods?: number
  desiredPods?: number
  requests?: { cpu: string; memory: string }
  limits?: { cpu: string; memory: string }
  images?: string[]
  createdAt?: string
  updatedAt?: string
  // DaemonSet 专用字段
  currentScheduled?: number
  desiredScheduled?: number
  // Job 专用字段
  status?: string
  duration?: string
  completionTime?: string
  // CronJob 专用字段
  schedule?: string
  lastScheduleTime?: string
  suspended?: boolean
  // Pod 专用字段
  containers?: string
  cpu?: string
  memory?: string
  podStatus?: string
  restartCount?: number
  podIP?: string
  node?: string
}

interface Namespace {
  name: string
}

const loading = ref(false)
const clusterList = ref<Cluster[]>([])
const namespaceList = ref<Namespace[]>([])
const selectedClusterId = ref<number>()
const selectedNamespace = ref<string>('')
const route = useRoute()
const router = useRouter()

// 计算属性：当前选中的集群对象
const selectedCluster = computed(() => {
  return clusterList.value.find(c => c.id === selectedClusterId.value)
})
const selectedType = ref<string>('Deployment') // 默认选择 Deployment
const workloadList = ref<Workload[]>([])
const { access: workloadAccess, loading: accessLoading, error: accessError, refresh: refreshAccess, can: canAccess, allows: allowsResource } = useKubernetesAccess(selectedClusterId, selectedNamespace)
const workloadResources: Record<string, [string, string]> = {
  Deployment: ['apps', 'deployments'], StatefulSet: ['apps', 'statefulsets'],
  DaemonSet: ['apps', 'daemonsets'], ReplicaSet: ['apps', 'replicasets'],
  ReplicationController: ['', 'replicationcontrollers'], Job: ['batch', 'jobs'],
  CronJob: ['batch', 'cronjobs'], Pod: ['', 'pods'],
}
function canWorkload(verb: string, row: any) {
  if (!row) return false
  const kind = row.type || row.kind || selectedType.value
  const resource = workloadResources[kind]
  if (!resource) return false
  const ns = row.namespace || row.metadata?.namespace || ''
  const name = row.name || row.metadata?.name || ''
  return allowsResource(verb, resource[0], resource[1], ns, verb === 'create' ? '' : name)
}
function canPodAction(action: 'exec' | 'logs' | 'debug', row: any) {
  if (!row) return false
  const ns = row.namespace || row.metadata?.namespace || ''
  const name = row.name || row.metadata?.name || ''
  if (action === 'debug') return allowsResource('patch', '', 'pods/ephemeralcontainers', ns, name) && allowsResource('create', '', 'pods/exec', ns, name)
  return allowsResource(action === 'logs' ? 'get' : 'create', '', `pods/${action === 'logs' ? 'log' : 'exec'}`, ns, name)
}
function requirePermission(allowed: boolean) {
  if (!allowed) ElMessage.warning('当前账号没有此操作权限，请在「访问控制 → 我的权限」查看授权范围')
  return allowed
}
const canCreateWorkload = computed(() => canWorkload('create', { type: selectedType.value, namespace: selectedNamespace.value }))
const canBatchWorkloads = (verb: string) => selectedWorkloads.value.length > 0 && selectedWorkloads.value.every(row => canWorkload(verb, row))
function captureResourceContext() {
  const key = () => JSON.stringify([selectedClusterId.value, selectedNamespace.value, selectedType.value])
  const initial = key()
  return () => initial === key()
}



type ResourceMonitorTarget = {
  type: 'pod' | 'workload'
  namespace: string
  name: string
  kind?: string
}

const resourceMonitorDrawerVisible = ref(false)
const resourceMonitorRange = ref('1h')
const resourceMonitorBodyRef = ref<HTMLElement | null>(null)
const monitorActiveTab = ref('overview')
const monitorFullscreen = ref(false)
const monitorParentTarget = ref<ResourceMonitorTarget | null>(null)
const monitorContainerName = ref('')
const selectedResourceMonitorTarget = ref<ResourceMonitorTarget | null>(null)
const resourceHistoryChartComponentRef = ref<{ resize: () => void } | null>(null)
const monitorInterval = ref(15)
const monitorHistoryInterval = computed(() => monitorInterval.value ? 60 : 0)
const monitorDatasourceVisible = ref(false)
const platformPermissions = usePermissionStore()
const monitorAdmin = computed(() => platformPermissions.has('kubernetes:datasource:manage'))
const monitorIdentity = () => `${selectedClusterId.value}/${selectedResourceMonitorTarget.value?.type}/${selectedResourceMonitorTarget.value?.kind}/${selectedResourceMonitorTarget.value?.namespace}/${selectedResourceMonitorTarget.value?.name}`
const monitorEnabled = () => resourceMonitorDrawerVisible.value && !!selectedClusterId.value && !!selectedResourceMonitorTarget.value
const currentMonitor = useMonitorChannel<PodMonitorOverview | WorkloadMonitorOverview>({
  enabled: monitorEnabled, identity: monitorIdentity, interval: monitorInterval,
  retryDelay: result => result?.source.metricsStatus?.state === 'not_provided' ? 60 : undefined,
  merge: (previous, incoming) => {
    const resource = 'pod' in incoming ? incoming.pod : incoming.workload
    const oldResource = previous && ('pod' in previous ? previous.pod : previous.workload)
    const sameResource = !!oldResource && (resource.uid || resource.createdAt) === (oldResource.uid || oldResource.createdAt)
    return { ...incoming, events: incoming.events ?? (sameResource ? previous?.events : []) ?? [] }
  },
  fetch: (signal, { silent }) => {
    const target = selectedResourceMonitorTarget.value!
    return target.type === 'pod'
      ? getPodMonitorOverview(selectedClusterId.value!, target.namespace, target.name, { signal, includeDetails: !silent })
      : getWorkloadMonitorOverview(selectedClusterId.value!, target.namespace, target.kind || '', target.name, { signal, includeDetails: !silent })
  }
})
const podMonitorOverview = computed(() => currentMonitor.data.value && 'pod' in currentMonitor.data.value ? currentMonitor.data.value : null)
const workloadMonitorOverview = computed(() => currentMonitor.data.value && 'workload' in currentMonitor.data.value ? currentMonitor.data.value : null)
const resourceMonitorLoading = currentMonitor.loading
const resourceMonitorError = currentMonitor.error
const historyMonitor = useMonitorChannel<PodMonitorHistory | WorkloadMonitorHistory>({
  enabled: () => monitorEnabled() && ![401, 403, 404].includes(currentMonitor.errorStatus.value || 0), identity: () => `${monitorIdentity()}/${resourceMonitorRange.value}/${monitorContainerName.value}`, interval: monitorHistoryInterval,
  fetch: signal => {
    const target = selectedResourceMonitorTarget.value!
    return target.type === 'pod'
      ? monitorContainerName.value
        ? getPodContainerMonitorHistory(selectedClusterId.value!, target.namespace, target.name, monitorContainerName.value, resourceMonitorRange.value, { signal })
        : getPodMonitorHistory(selectedClusterId.value!, target.namespace, target.name, resourceMonitorRange.value, { signal })
      : getWorkloadMonitorHistory(selectedClusterId.value!, target.namespace, target.kind || '', target.name, resourceMonitorRange.value, { signal })
  }
})
const resourceMonitorHistory = historyMonitor.data
watch(() => podMonitorOverview.value?.pod.uid || workloadMonitorOverview.value?.workload.uid || podMonitorOverview.value?.pod.createdAt || workloadMonitorOverview.value?.workload.createdAt, (identity, previous) => {
  if (identity && previous && identity !== previous) {
    monitorContainerName.value = ''
    void historyMonitor.refresh(true)
  }
})
const resourceHistoryLoading = historyMonitor.loading
const resourceHistoryError = computed(() => historyMonitor.error.value || (historyMonitor.data.value?.status === 'error' ? historyMonitor.data.value?.message : '') || '')
const grafanaMonitor = useMonitorChannel({
  enabled: () => monitorEnabled() && currentMonitor.data.value?.monitoring?.grafanaSupported === true, identity: () => `${monitorIdentity()}/${resourceMonitorRange.value}`, interval: ref(0),
  fetch: signal => {
    const target = selectedResourceMonitorTarget.value!
    return getGrafanaLink(selectedClusterId.value!, { resourceType: target.type, namespace: target.namespace, kind: target.kind, name: target.name, range: resourceMonitorRange.value }, { signal })
  }
})
const monitorGrafanaUrl = computed(() => grafanaMonitor.data.value?.supported && /^https?:\/\//.test(grafanaMonitor.data.value.url || '') ? grafanaMonitor.data.value.url : '')
const monitorDatasourceSaved = () => { void currentMonitor.refresh(true); void historyMonitor.refresh(true); void grafanaMonitor.refresh(true) }
const resourceMonitorRefreshing = computed(() => currentMonitor.refreshing.value || historyMonitor.refreshing.value)
const monitorSource = computed(() => currentMonitor.data.value?.source)
const monitorConfiguration = computed(() => currentMonitor.data.value?.monitoring)
const monitorHistoryConfigured = computed(() => currentMonitor.data.value?.monitoring?.configured ?? monitorSource.value?.prometheusConfigured ?? monitorSource.value?.prometheusAvailable)
const monitorHistoryState = computed(() => {
  if (resourceHistoryLoading.value) return '查询中'
  const status = resourceMonitorHistory.value?.status
  if (monitorHistoryConfigured.value === false) return '未配置'
  if (status === 'error' || historyMonitor.error.value) return '查询异常'
  if (status === 'partial') return '部分可用'
  if (status === 'ready' || resourceMonitorHistory.value?.points?.some(point => Object.entries(point).some(([key, value]) => key !== 'time' && typeof value === 'number'))) return '可用'
  return resourceHistoryError.value ? '查询异常 / 待配置' : '暂无数据'
})
const refreshResourceMonitor = () => {
  void currentMonitor.refresh()
  void historyMonitor.refresh()
  void grafanaMonitor.refresh()
}

// 工作负载类型配置
const workloadTypes = ref([
  { label: 'Deployment', value: 'Deployment', icon: 'Box', count: 0 },
  { label: 'StatefulSet', value: 'StatefulSet', icon: 'Rank', count: 0 },
  { label: 'DaemonSet', value: 'DaemonSet', icon: 'Connection', count: 0 },
  { label: 'Job', value: 'Job', icon: 'Guide', count: 0 },
  { label: 'CronJob', value: 'CronJob', icon: 'Clock', count: 0 },
  { label: 'Pod', value: 'Pod', icon: 'Box', count: 0 }
])

const tabQueryToWorkloadType: Record<string, string> = {
  deployment: 'Deployment',
  deployments: 'Deployment',
  statefulset: 'StatefulSet',
  statefulsets: 'StatefulSet',
  daemonset: 'DaemonSet',
  daemonsets: 'DaemonSet',
  job: 'Job',
  jobs: 'Job',
  cronjob: 'CronJob',
  cronjobs: 'CronJob',
  pod: 'Pod',
  pods: 'Pod'
}

const workloadTypeToTabQuery: Record<string, string> = {
  Deployment: 'deployments',
  StatefulSet: 'statefulsets',
  DaemonSet: 'daemonsets',
  Job: 'jobs',
  CronJob: 'cronjobs',
  Pod: 'pods'
}

// 搜索条件
const searchName = ref('')

// 分页状态
const currentPage = ref(1)
const pageSize = ref(10)
const pagePreferences = useKubernetesPreferences({ page: 'workloads', cluster: selectedClusterId, namespace: selectedNamespace, fields: {
  selectedType: preferenceField(selectedType, { query: 'tab', parse: value => tabQueryToWorkloadType[String(value).toLowerCase()] || 'Deployment', values: ['Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob', 'Pod'] }),
  searchName: preferenceField(searchName, { query: 'name', session: true }),
  pageSize: preferenceField(pageSize, { validate: value => Number.isInteger(value) && value > 0 && value <= 1000 })
}, onReset: async () => { currentPage.value = 1; syncWorkloadRouteQuery(true); await loadWorkloads() } })

// 标签弹窗
const labelDialogVisible = ref(false)
const labelList = ref<{ key: string; value: string }[]>([])

// YAML 编辑弹窗
const yamlDialogVisible = ref(false)
const selectedWorkload = ref<Workload | null>(null)

// 工作负载详情弹窗
const detailDialogVisible = ref(false)
const detailData = ref<any>(null)
const operationDrawerVisible = ref(false), currentOperationId = ref('')
const debugSessionVisible = ref(false), debugSessionTarget = ref<ResourceRef | null>(null)
let rollbackAttempt = { signature: '', key: '' }
const activeDetailTab = ref('pods')
const detailStatusLoading = ref(false)
const detailStatusError = ref('')
const detailStatusCheckedAt = ref('')
const rollbackLoading = ref(false)
const detailRolloutStatus = computed(() => detailData.value?.workload
  ? getWorkloadRolloutStatus(detailData.value.type, detailData.value.workload)
  : null)

// Pod 详情弹窗
const podDetailVisible = ref(false)
const selectedPodName = ref('')
const selectedPodNamespace = ref('')
const selectedPodUID = ref('')

// File Browser 对话框
const fileBrowserVisible = ref(false)
const selectedFileBrowserPod = ref('')
const selectedFileBrowserNamespace = ref('')
const selectedFileBrowserContainer = ref('')
const fileTargetSelectVisible = ref(false)
const fileTargetLoading = ref(false)
const fileTargetPods = ref<any[]>([])
const selectedFileTargetPod = ref<any | null>(null)
const selectedFileTargetContainer = ref('')
const fileTargetContainerOptions = ref<TerminalContainerOption[]>([])
const fileTargetCapabilities = ref<Record<string, FileTargetCapabilityState>>({})
const fileTargetCapabilityCache = new Map<string, FileTargetCapabilityState>()
let fileTargetCapabilitySeq = 0
const fileTargetContext = ref({
  name: '',
  namespace: '',
  type: ''
})
const fileTargetDialogTitle = computed(() => {
  const scope = fileTargetContext.value.type === 'Pod' ? 'Pod' : fileTargetContext.value.type || '工作负载'
  const namespace = fileTargetContext.value.namespace || '-'
  const name = fileTargetContext.value.name || '-'
  return `选择文件浏览目标 - ${scope} ${namespace}/${name}`
})
const selectedFileTargetCapability = computed(() => {
  if (!selectedFileTargetContainer.value) {
    return makeFileTargetCapabilityState('unknown', '待选择容器', '')
  }
  return getFileTargetCapabilityByName(selectedFileTargetContainer.value)
})
const fileTargetConfirmDisabled = computed(() => {
  return !selectedFileTargetPod.value ||
    !selectedFileTargetContainer.value ||
    selectedFileTargetCapability.value.status === 'loading'
})
const fileTargetConfirmText = computed(() => {
  if (selectedFileTargetCapability.value.status === 'loading') return '检测中...'
  if (selectedFileTargetCapability.value.status === 'unsupported') return '打开查看原因'
  if (selectedFileTargetCapability.value.status === 'forbidden') return '打开查看权限说明'
  return '打开文件浏览'
})

// Pod 操作菜单数据
const podMenuData = ref<any>(null)
const podMenuLoading = ref(false)

// 工作负载编辑弹窗
const editDialogVisible = ref(false)
const editSaving = ref(false)
const editWorkloadData = ref<any>(null)
const activeEditTab = ref('containers')
const isCreateMode = ref(false) // 区分创建模式还是编辑模式

// 存储资源配置
const configMaps = ref<{ name: string }[]>([])
const secrets = ref<{ name: string }[]>([])
const pvcs = ref<{ name: string }[]>([])

// 终端弹窗
type TerminalStatus =
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'disconnected'
  | 'failed'
  | 'forbidden'
  | 'container_not_found'
  | 'pod_not_running'
  | 'pod_deleted'
  | 'shell_not_found'
type TerminalShell = 'auto' | 'bash' | 'sh' | 'ash'

interface TerminalContainerOption {
  name: string
  image: string
  ready: boolean
  restartCount: number
  state: string
  reason: string
  roleLabel: string
  recommended: boolean
  nonPrimary: boolean
  sortWeight: number
}

type FileTargetCapabilityStatus =
  | 'unknown'
  | 'loading'
  | 'supported'
  | 'partial'
  | 'readonly'
  | 'listOnly'
  | 'unsupported'
  | 'forbidden'
  | 'error'

type FileBrowserMode = 'full' | 'partial' | 'readonly' | 'listOnly' | 'unsupported' | 'unknown'

interface ContainerFileCapabilities {
  canList?: boolean
  canReadFile?: boolean
  canDownload?: boolean
  canDownloadFile?: boolean
  canUpload?: boolean
  canUploadFile?: boolean
  canCreateFile?: boolean
  canCreateDirectory?: boolean
  canRename?: boolean
  canDelete?: boolean
  canPreview?: boolean
  canEdit?: boolean
  canOpenTerminal?: boolean
  mode?: FileBrowserMode
  unsupportedReason?: string
  missingCommands?: string[]
  disabledReasons?: Record<string, string>
}

interface FileTargetCapabilityState {
  status: FileTargetCapabilityStatus
  label: string
  reason: string
  tagType: '' | 'success' | 'warning' | 'info' | 'danger'
  mode?: FileBrowserMode
  missingCommands?: string[]
  canList?: boolean
  expiresAt?: number
}

const terminalShellOptions: Array<{ value: TerminalShell; label: string; description: string }> = [
  { value: 'auto', label: 'auto', description: '后端按 bash / sh / ash 自动选择' },
  { value: 'bash', label: 'bash', description: '优先进入 bash' },
  { value: 'sh', label: 'sh', description: '进入 POSIX sh' },
  { value: 'ash', label: 'ash', description: '进入 BusyBox / Alpine ash' }
]

const terminalDialogVisible = ref(false)
const terminalConnected = ref(false)
const terminalBusy = ref(false)
const terminalStatus = ref<TerminalStatus>('disconnected')
const terminalShell = ref<TerminalShell>('auto')
const terminalFullscreen = ref(false)
const terminalData = ref({
  pod: '',
  container: '',
  namespace: ''
})
const terminalInitialCommand = ref('')
const terminalDialogWidth = computed(() => terminalFullscreen.value ? 'calc(100vw - 24px)' : 'min(1760px, 96vw)')
const terminalWrapper = ref<HTMLDivElement | null>(null)
const terminalPodDetail = ref<any | null>(null)
const terminalContainerOptions = ref<TerminalContainerOption[]>([])
const containerSelectVisible = ref(false)
const selectedContainerName = ref('')
const containerSelectContext = ref({
  pod: '',
  namespace: ''
})
const workloadPodSelectVisible = ref(false)
const workloadPodSelectLoading = ref(false)
const workloadTerminalPods = ref<any[]>([])
const selectedWorkloadTerminalPod = ref<any | null>(null)
const workloadTerminalContext = ref({
  name: '',
  namespace: '',
  type: ''
})
let terminalWebSocket: WebSocket | null = null
let terminal: any = null
let terminalFitAddon: FitAddon | null = null
let terminalDataDisposable: { dispose: () => void } | null = null
let terminalResizeDisposable: { dispose: () => void } | null = null
let terminalConnectionId = 0
let terminalInputConfirming = false
const terminalRouteAutoOpenHandled = ref(false)

const terminalStatusText = computed(() => {
  const textMap: Record<TerminalStatus, string> = {
    connecting: '连接中',
    connected: '已连接',
    reconnecting: '重连中',
    disconnected: '已断开',
    failed: '连接失败',
    forbidden: '权限不足',
    container_not_found: '容器不存在',
    pod_not_running: 'Pod 不可用',
    pod_deleted: 'Pod 已删除',
    shell_not_found: 'Shell 不可用'
  }
  return textMap[terminalStatus.value] || '未知'
})

const terminalLoadingText = computed(() => {
  return terminalStatus.value === 'reconnecting' ? '正在重连终端...' : '正在连接终端...'
})

// 日志弹窗
const logsDialogVisible = ref(false)
const logsContent = ref('')
const logsLoading = ref(false)
const logsData = ref({
  pod: '',
  container: '',
  namespace: ''
})
const logsWrapper = ref<HTMLDivElement | null>(null)
const logsAutoScroll = ref(true)
const logsTailLines = ref(500)
let logsRefreshTimer: number | null = null

// 暂停状态
const isWorkloadPaused = ref(false)
const pauseLoading = ref(false)

// ReplicaSet YAML 弹窗
const replicaSetYamlDialogVisible = ref(false)
const replicaSetYamlContent = ref('')
const replicaSetYamlData = ref({
  name: '',
  namespace: ''
})

// 创建工作负载弹窗
const createWorkloadDialogVisible = ref(false)
const selectedWorkloadType = ref('Deployment')
const createYamlContent = ref('')
const createYamlLoading = ref(false)

// 批量操作
const selectedWorkloads = ref<Workload[]>([])
const batchActionLoading = ref(false)

// 工作负载类型模板
const workloadTemplates: Record<string, string> = {
  Deployment: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: nginx-deployment
  namespace: default
spec:
  replicas: 3
  selector:
    matchLabels:
      app: nginx
  template:
    metadata:
      labels:
        app: nginx
    spec:
      containers:
      - name: nginx
        image: nginx:1.21.0
        ports:
        - containerPort: 80
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 500m
            memory: 512Mi`,

  StatefulSet: `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: nginx-statefulset
  namespace: default
spec:
  serviceName: nginx-headless
  replicas: 3
  selector:
    matchLabels:
      app: nginx
  template:
    metadata:
      labels:
        app: nginx
    spec:
      containers:
      - name: nginx
        image: nginx:1.21.0
        ports:
        - containerPort: 80
        volumeMounts:
        - name: www
          mountPath: /usr/share/nginx/html
  volumeClaimTemplates:
  - metadata:
      name: www
    spec:
      accessModes: [ "ReadWriteOnce" ]
      resources:
        requests:
          storage: 1Gi`,

  DaemonSet: `apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: fluentd-daemonset
  namespace: default
spec:
  selector:
    matchLabels:
      app: fluentd
  template:
    metadata:
      labels:
        app: fluentd
    spec:
      containers:
      - name: fluentd
        image: fluentd:v1.14.0
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 500m
            memory: 512Mi`,

  Job: `apiVersion: batch/v1
kind: Job
metadata:
  name: pi-job
  namespace: default
spec:
  template:
    spec:
      containers:
      - name: pi
        image: perl:5.34.0
        command: ["perl", "-Mbignum=bpi", "-wle", "print bpi(2000)"]
      restartPolicy: Never
  backoffLimit: 4`,

  CronJob: `apiVersion: batch/v1
kind: CronJob
metadata:
  name: hello-cronjob
  namespace: default
spec:
  schedule: "*/1 * * * *"
  concurrencyPolicy: Allow
  successfulJobsHistoryLimit: 3
  failedJobsHistoryLimit: 1
  jobTemplate:
    spec:
      template:
        spec:
          containers:
          - name: hello
            image: busybox:1.36
            imagePullPolicy: IfNotPresent
            command:
            - /bin/sh
            - -c
            - date; echo Hello from the Kubernetes cluster
          restartPolicy: OnFailure`,

  Pod: `apiVersion: v1
kind: Pod
metadata:
  name: debug
  namespace: default
spec:
  containers:
    - name: debug
      image: nicolaka/netshoot
      command:
        - /bin/sh
      args:
        - '-c'
        - sleep 100000
      resources:
        limits:
          cpu: 100m
          memory: 128Mi
        requests:
          cpu: 50m
          memory: 64Mi`
}

// 亲和性规则
const affinityRules = ref<any[]>([])
const editingAffinityRule = ref<any>(null)

// 节点列表
const nodeList = ref<{ name: string }[]>([])

// 扩缩容策略
const scalingStrategyData = ref<any>({
  strategyType: 'RollingUpdate',
  maxSurge: '25%',
  maxUnavailable: '25%',
  minReadySeconds: 0,
  progressDeadlineSeconds: 600,
})

// CronJob 配置
const cronJobConfig = ref<any>({
  schedule: '0 * * * *',
  concurrencyPolicy: 'Allow',
  timeZone: '',
  successfulJobsHistoryLimit: 3,
  failedJobsHistoryLimit: 1,
  startingDeadlineSeconds: null,
  suspend: false,
})

// Job 配置
const jobConfig = ref<any>({
  completions: 1,
  parallelism: 1,
  backoffLimit: 6,
  activeDeadlineSeconds: null,
})

// 过滤后的工作负载列表
const filteredWorkloadList = computed(() => {
  let result = workloadList.value

  if (searchName.value) {
    result = result.filter(workload =>
      workload.name.toLowerCase().includes(searchName.value.toLowerCase())
    )
  }

  return result
})

// 分页后的工作负载列表
const paginatedWorkloadList = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  const end = start + pageSize.value
  return filteredWorkloadList.value.slice(start, end)
})

const getQueryString = (value: unknown) => {
  if (Array.isArray(value)) return value[0] ? String(value[0]) : ''
  return value ? String(value) : ''
}

const getRouteClusterId = () => {
  const rawClusterId = getQueryString(route.query.clusterId)
  const clusterId = Number(rawClusterId)
  return Number.isFinite(clusterId) && clusterId > 0 ? clusterId : undefined
}

const getRouteNamespace = () => getQueryString(route.query.namespace)

const getRouteWorkloadType = () => {
  const tab = getQueryString(route.query.tab).toLowerCase()
  return tabQueryToWorkloadType[tab] || ''
}

const applyWorkloadRouteQueryState = () => {
  const namespace = getRouteNamespace()
  const workloadType = getRouteWorkloadType()

  if (route.query.namespace !== undefined) selectedNamespace.value = namespace
  if (route.query.name !== undefined) searchName.value = getQueryString(route.query.name)
  if (workloadType) {
    selectedType.value = workloadType
  }
}

const isSameWorkloadQuery = (nextQuery: Record<string, string>) => {
  const currentQuery = {
    clusterId: getQueryString(route.query.clusterId),
    namespace: getRouteNamespace(),
    tab: getQueryString(route.query.tab)
  }
  return currentQuery.clusterId === (nextQuery.clusterId || '')
    && currentQuery.namespace === (nextQuery.namespace || '')
    && currentQuery.tab === (nextQuery.tab || '')
}

const syncWorkloadRouteQuery = (replace = false) => {
  const query: Record<string, string> = {}
  if (selectedClusterId.value) query.clusterId = String(selectedClusterId.value)
  if (selectedNamespace.value) query.namespace = selectedNamespace.value
  query.tab = workloadTypeToTabQuery[selectedType.value] || 'deployments'

  if (isSameWorkloadQuery(query)) return

  const navigation = {
    path: '/kubernetes/workloads',
    query
  }
  void (replace ? router.replace(navigation) : router.push(navigation))
}

const maybeOpenTerminalFromRoute = async () => {
  if (terminalRouteAutoOpenHandled.value) return
  if (getQueryString(route.query.terminal) !== 'pod') return
  const namespace = getQueryString(route.query.terminalNamespace) || getRouteNamespace()
  const podName = getQueryString(route.query.terminalPod)
  const containerName = getQueryString(route.query.terminalContainer)
  const shell = normalizeTerminalShell(getQueryString(route.query.terminalShell))
  if (!namespace || !podName || !containerName) return

  terminalRouteAutoOpenHandled.value = true
  terminalShell.value = shell
  rememberTerminalShell(shell)
  try {
    await handleOpenTerminal(podName, containerName, namespace)
  } catch (error: any) {
    ElMessage.error('打开终端失败: ' + (error.response?.data?.message || error.message))
  }
}

let openedResourceRoute = ''
const maybeOpenResourceDetailFromRoute = async () => {
  if (getQueryString(route.query.open) !== 'detail') return
  const clusterId = getRouteClusterId()
  const namespace = getRouteNamespace()
  const name = getQueryString(route.query.name)
  const uid = getQueryString(route.query.uid)
  const type = getRouteWorkloadType()
  if (!clusterId || clusterId !== selectedClusterId.value || !namespace || !name || !uid || !type) return
  const key = [clusterId, namespace, type, name, uid].join('/')
  if (key === openedResourceRoute) return
  openedResourceRoute = key
  if (type === 'Pod') {
    try {
      const response = await axios.get(`/api/v1/plugins/kubernetes/resources/pods/${namespace}/${name}`, {
        params: { clusterId }, headers: { Authorization: `Bearer ${localStorage.getItem('token')}` }
      })
      if (response.data.data?.metadata?.uid !== uid) throw new Error('资源已删除或重建，请返回来源页面刷新后重试')
      showPodDetail(response.data.data)
    } catch (error: any) { ElMessage.error(error.response?.data?.message || error.message || '资源详情读取失败') }
  } else {
    await handleShowDetail({ name, namespace, type } as Workload, uid)
  }
}

const resourceMonitorTitle = computed(() => {
  const target = selectedResourceMonitorTarget.value
  if (!target) return '资源监控'
  if (target.type === 'pod') return `Pod 监控 - ${target.namespace}/${target.name}`
  return `${target.kind} 监控 - ${target.namespace}/${target.name}`
})


const resourceMonitorCapabilityMessage = computed(() => monitorSource.value && !monitorSource.value.metricsStatus && !monitorSource.value.metricsApiAvailable ? '暂时无法确认资源指标服务状态，请重新检测。' : '')
const sampleStatusLabel = (status?: { state: string }) => ({ ready: '可用', no_sample: '等待采集', partial: '部分暂缺', stale: '数据已过期', forbidden: '无权限', unavailable: '服务不可用', not_provided: '未提供', unknown: '未确认' }[status?.state || ''] || '—')
const podMonitorCards = computed(() => {
  const overview = podMonitorOverview.value
  if (!overview) return []
  return [
    {
      label: 'CPU 实际使用',
      value: formatMilliCPU(overview.cpu.usedMilli),
      progress: overview.cpu.limitPercent,
      progressLabel: '占 Limit',
      sub: `Request ${overview.cpu.requestMilli ? formatMilliCPU(overview.cpu.requestMilli) : '—'} · Limit ${overview.cpu.limitMilli ? formatMilliCPU(overview.cpu.limitMilli) : '—'} · 占 Request ${displayMonitorPercent(overview.cpu.requestPercent)} · 占 Limit ${displayMonitorPercent(overview.cpu.limitPercent)}`
    },
    {
      label: '内存实际使用',
      value: formatBytes(overview.memory.usedBytes),
      progress: overview.memory.limitPercent,
      progressLabel: '占 Limit',
      sub: `Request ${overview.memory.requestBytes ? formatBytes(overview.memory.requestBytes) : '—'} · Limit ${overview.memory.limitBytes ? formatBytes(overview.memory.limitBytes) : '—'} · 占 Request ${displayMonitorPercent(overview.memory.requestPercent)} · 占 Limit ${displayMonitorPercent(overview.memory.limitPercent)}`
    },
    {
      label: '重启',
      value: overview.restarts,
      sub: `${overview.pod.phase} · ${overview.pod.nodeName || '-'}`
    },
    {
      label: '就绪容器',
      value: `${overview.containers.filter(container => container.ready).length} / ${overview.containers.length}`,
      sub: '当前普通容器的就绪状态'
    }
  ]
})

const workloadMonitorCards = computed(() => {
  const overview = workloadMonitorOverview.value
  if (!overview) return []
  const samples = overview.pods.items || []
  const metricSub = (key: 'cpuUsedMilli' | 'memoryUsedBytes') => {
    const count = samples.filter(pod => typeof pod[key] === 'number' && Number.isFinite(pod[key])).length
    return `已采集 ${count}/${overview.pods.total} 个 Pod${count < overview.pods.total ? ' · 仅含已采集部分' : ' · 普通容器合计'}`
  }
  const desired = overview.workload.desiredReplicas
  return [
    { label: 'CPU 实际使用合计', value: formatMilliCPU(sumPodMetric(samples, 'cpuUsedMilli')), sub: metricSub('cpuUsedMilli') },
    { label: '内存实际使用合计', value: formatBytes(sumPodMetric(samples, 'memoryUsedBytes')), sub: metricSub('memoryUsedBytes') },
    { label: '就绪副本 / 期望副本', value: desired > 0 ? `${overview.workload.readyReplicas} / ${desired}` : '期望为 0',
      progress: desired > 0 ? overview.workload.readyReplicas / desired * 100 : null,
      sub: `可用 ${overview.workload.availableReplicas} · 已更新 ${overview.workload.updatedReplicas}${desired === 0 ? ' · 不代表业务可用' : ''}` },
    { label: '累计重启', value: samples.reduce((total, pod) => total + (pod.restartCount || 0), 0), sub: '当前 Pod 的累计重启次数' }
  ]
})

const workloadPhaseRows = computed(() => {
  const distribution = workloadMonitorOverview.value?.pods.phaseDistribution || {}
  return Object.entries(distribution).map(([name, count]) => ({ name, count }))
})

const workloadProblemPods = computed(() => (workloadMonitorOverview.value?.pods.items || []).filter(pod => !pod.ready))

const resourceMonitorEvents = computed(() => {
  return podMonitorOverview.value?.events || workloadMonitorOverview.value?.events || []
})

// 计算ReplicaSet YAML行数
const replicaSetYamlLineCount = computed(() => {
  if (!replicaSetYamlContent.value) return 1
  return replicaSetYamlContent.value.split('\n').length
})

// 获取类型图标
const getTypeIcon = (type: string) => {
  return Tools
}

// 格式化资源显示
const formatResource = (resource: { cpu: string; memory: string }) => {
  const parts: string[] = []
  if (resource.cpu) parts.push(`cpu: ${resource.cpu}`)
  if (resource.memory) parts.push(`mem: ${resource.memory}`)
  return parts.join(' | ')
}

// 格式化存活时间
const formatAge = (createdAt: string | undefined): string => {
  if (!createdAt) return '-'

  const created = new Date(createdAt)
  const now = new Date()
  const diffMs = now.getTime() - created.getTime()
  const diffDays = Math.floor(diffMs / (1000 * 60 * 60 * 24))

  if (diffDays < 1) {
    const diffHours = Math.floor(diffMs / (1000 * 60 * 60))
    if (diffHours < 1) {
      const diffMinutes = Math.floor(diffMs / (1000 * 60))
      return diffMinutes < 1 ? '刚刚' : `${diffMinutes}分钟前`
    }
    return `${diffHours}小时前`
  }

  if (diffDays < 7) {
    return `${diffDays}天前`
  }

  const diffWeeks = Math.floor(diffDays / 7)
  if (diffWeeks < 4) {
    return `${diffWeeks}周前`
  }

  const diffMonths = Math.floor(diffDays / 30)
  if (diffMonths < 12) {
    return `${diffMonths}个月前`
  }

  const diffYears = Math.floor(diffDays / 365)
  return `${diffYears}年前`
}

const displayMonitorPercent = (value?: number | null) => typeof value === 'number' && Number.isFinite(value) ? `${value.toFixed(1)}%` : '—'

const formatMilliCPU = formatMonitorCPU

const formatBytes = (bytes?: number | null) => {
  if (bytes == null || !Number.isFinite(bytes)) return '—'
  if (bytes === 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let value = bytes
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value = value / 1024
    index++
  }
  return `${value >= 10 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`
}

const formatPercent = (value?: number) => {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0
  return Math.min(100, Math.max(0, Number(value.toFixed(1))))
}

const formatDateTime = (value?: string) => {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

const conditionTagType = (status: string) => {
  if (status === 'True') return 'success'
  if (status === 'False') return 'info'
  return 'warning'
}

// 获取显示的镜像（最多显示2个）
const getDisplayImages = (images?: string[]) => {
  if (!images || images.length === 0) return []
  return images.slice(0, 2).map(img => {
    // 只保留镜像名和tag，去掉registry部分
    const parts = img.split('/')
    const nameAndTag = parts[parts.length - 1]
    // 如果tag太长，截断显示
    if (nameAndTag.length > 50) {
      return nameAndTag.substring(0, 50) + '...'
    }
    return nameAndTag
  })
}

// 显示标签弹窗
const showLabels = (row: Workload) => {
  const labels = row.labels || {}
  labelList.value = Object.keys(labels).map(key => ({
    key,
    value: labels[key]
  }))
  labelDialogVisible.value = true
}

const isMonitorableWorkload = (kind?: string) => {
  return ['Deployment', 'StatefulSet', 'DaemonSet'].includes(kind || '')
}

const supportsWorkloadTerminal = (kind?: string) => {
  return ['Deployment', 'StatefulSet', 'DaemonSet', 'Job'].includes(kind || '')
}

const supportsWorkloadFileBrowser = (kind?: string) => {
  return ['Deployment', 'StatefulSet', 'DaemonSet'].includes(kind || '')
}

const supportsLoggingWorkload = (kind?: string) => {
  return ['Deployment', 'StatefulSet', 'DaemonSet', 'Job'].includes(kind || '')
}

const navigateToLogQuery = (target: ResourceLoggingTarget) => {
  if (!requirePermission(canAccess('logs.query', target.namespace))) return
  if (!selectedClusterId.value) return
  void router.push(buildResourceLoggingLocation(selectedClusterId.value, target, {
    namespace: selectedNamespace.value,
    tab: workloadTypeToTabQuery[selectedType.value] || 'deployments',
    name: searchName.value,
  }))
}

const openPodLogQuery = (pod: any) => {
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }
  const namespace = pod.namespace || pod.metadata?.namespace || detailData.value?.namespace
  const name = pod.name || pod.metadata?.name
  if (!namespace || !name) {
    ElMessage.warning('Pod 信息不完整')
    return
  }
  navigateToLogQuery({ scope: 'pod', namespace, pod: name })
}

const openContainerLogQuery = (pod: any, containerName: string) => {
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }
  const namespace = pod.namespace || pod.metadata?.namespace || detailData.value?.namespace
  const name = pod.name || pod.metadata?.name
  if (!namespace || !name || !containerName) {
    ElMessage.warning('容器信息不完整')
    return
  }
  navigateToLogQuery({ scope: 'container', namespace, pod: name, container: containerName })
}

const openWorkloadLogQuery = (workload: any) => {
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }
  const kind = workload.type || workload.kind
  if (!supportsLoggingWorkload(kind)) {
    ElMessage.info('当前阶段日志查询支持 Deployment、StatefulSet、DaemonSet 和 Job')
    return
  }
  const namespace = workload.namespace || workload.workload?.metadata?.namespace
  const name = workload.name || workload.workload?.metadata?.name
  if (!namespace || !name) {
    ElMessage.warning('工作负载信息不完整')
    return
  }
  navigateToLogQuery({ scope: 'workload', namespace, workloadKind: kind, workloadName: name })
}

const openPodMonitor = async (pod: any) => {
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }
  const namespace = pod.namespace || pod.metadata?.namespace || detailData.value?.namespace
  const name = pod.name || pod.metadata?.name
  if (!namespace || !name) {
    ElMessage.warning('Pod 信息不完整')
    return
  }
  monitorActiveTab.value = 'overview'
  monitorParentTarget.value = null
  selectedResourceMonitorTarget.value = { type: 'pod', namespace, name }
  resourceMonitorDrawerVisible.value = true
  resourceMonitorRange.value = '1h'
  monitorContainerName.value = ''

}

const openWorkloadMonitor = async (workload: any) => {
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }
  const kind = workload.type || workload.kind
  if (!isMonitorableWorkload(kind)) {
    ElMessage.info('当前阶段仅支持 Deployment、StatefulSet 和 DaemonSet 监控')
    return
  }
  const namespace = workload.namespace || workload.workload?.metadata?.namespace
  const name = workload.name || workload.workload?.metadata?.name
  if (!namespace || !name) {
    ElMessage.warning('工作负载信息不完整')
    return
  }
  monitorActiveTab.value = 'overview'
  monitorParentTarget.value = null
  selectedResourceMonitorTarget.value = { type: 'workload', namespace, name, kind }
  resourceMonitorDrawerVisible.value = true
  resourceMonitorRange.value = '1h'
  monitorContainerName.value = ''

}

const drillIntoMonitorPod = (pod: MonitorPod) => {
  if (selectedResourceMonitorTarget.value?.type === 'workload') monitorParentTarget.value = { ...selectedResourceMonitorTarget.value }
  selectedResourceMonitorTarget.value = { type: 'pod', namespace: pod.namespace, name: pod.name }
  monitorActiveTab.value = 'overview'
  monitorContainerName.value = ''
}
const returnToWorkloadMonitor = () => {
  selectedResourceMonitorTarget.value = monitorParentTarget.value
  monitorParentTarget.value = null
  monitorActiveTab.value = 'pods'
  monitorContainerName.value = ''
}
watch([monitorActiveTab, monitorFullscreen], async () => { await nextTick(); resizeResourceHistoryChart() })
watch(monitorActiveTab, async () => { await nextTick(); if (resourceMonitorBodyRef.value) resourceMonitorBodyRef.value.scrollTop = 0 })

const showContainerHistory = (containerName: string) => { monitorContainerName.value = containerName }
const showPodTotalHistory = () => { monitorContainerName.value = '' }

const resizeResourceHistoryChart = () => {
  resourceHistoryChartComponentRef.value?.resize()
}

const handleCloseResourceMonitor = () => {
  resourceMonitorDrawerVisible.value = false
  selectedResourceMonitorTarget.value = null
  monitorParentTarget.value = null
  monitorActiveTab.value = 'overview'
  monitorContainerName.value = ''
}
watch([selectedClusterId, selectedNamespace], () => {
  handleCloseResourceMonitor()
  monitorDatasourceVisible.value = false
})

// 复制到剪贴板
const copyToClipboard = async (text: string, type: string) => {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(`${type} 已复制到剪贴板`)
  } catch (error) {
    // 降级方案：使用传统方法
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    try {
      document.execCommand('copy')
      ElMessage.success(`${type} 已复制到剪贴板`)
    } catch (err) {
      ElMessage.error('复制失败')
    }
    document.body.removeChild(textarea)
  }
}

// 处理页码变化
const handlePageChange = (page: number) => {
  currentPage.value = page
}

// 处理每页数量变化
const handleSizeChange = (size: number) => {
  pageSize.value = size
  const maxPage = Math.ceil(filteredWorkloadList.value.length / size)
  if (currentPage.value > maxPage) {
    currentPage.value = maxPage || 1
  }
}

// 加载集群列表
const loadClusters = async () => {
  try {
    const data = await getClusterList()
    clusterList.value = data || []
    if (clusterList.value.length > 0) {
      selectedClusterId.value = pagePreferences.resolveCluster(clusterList.value)
      if (!selectedClusterId.value) return
      applyWorkloadRouteQueryState()
      await loadNamespaces()
      await loadWorkloads()
      await maybeOpenTerminalFromRoute()
      await maybeOpenResourceDetailFromRoute()
      if (route.query.clusterId || route.query.namespace || route.query.tab) {
        syncWorkloadRouteQuery(true)
      }
    }
  } catch (error) {
    ElMessage.error('获取集群列表失败')
  }
}

// 加载命名空间列表
const loadNamespaces = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!selectedClusterId.value) return

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/namespaces`,
      {
        params: { clusterId: selectedClusterId.value },
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    if (!contextStillCurrent()) return
    namespaceList.value = response.data.data || []
    pagePreferences.validateNamespaces(namespaceList.value)
  } catch (error) {
    if (!contextStillCurrent()) return
    namespaceList.value = []
  }
}

// 切换集群
const handleClusterChange = async () => {
  currentPage.value = 1
  await loadNamespaces()
  syncWorkloadRouteQuery()
  await loadWorkloads()
}

// 切换工作负载类型
const handleTypeChange = (type: string) => {
  selectedType.value = type
  currentPage.value = 1
  syncWorkloadRouteQuery()
  loadWorkloads()
}

// 添加标签
const handleAddLabel = () => {
  if (!editWorkloadData.value) return
  editWorkloadData.value.labels.push({ key: '', value: '' })
}

// 删除标签
const handleRemoveLabel = (index: number) => {
  if (!editWorkloadData.value) return
  editWorkloadData.value.labels.splice(index, 1)
}

// 添加注解
const handleAddAnnotation = () => {
  if (!editWorkloadData.value) return
  editWorkloadData.value.annotations.push({ key: '', value: '' })
}

// 删除注解
const handleRemoveAnnotation = (index: number) => {
  if (!editWorkloadData.value) return
  editWorkloadData.value.annotations.splice(index, 1)
}

// 处理搜索
const handleSearch = () => {
  currentPage.value = 1
  loadWorkloads()
}

const handleNamespaceChange = () => {
  currentPage.value = 1
  syncWorkloadRouteQuery()
  loadWorkloads()
}

const handleShowNamespacePods = () => {
  selectedType.value = 'Pod'
  currentPage.value = 1
  syncWorkloadRouteQuery()
  loadWorkloads()
}

const handleClearNamespaceFilter = () => {
  selectedNamespace.value = ''
  currentPage.value = 1
  syncWorkloadRouteQuery()
  loadWorkloads()
}

// YAML创建工作负载
const handleAddWorkloadYAML = () => {
  if (!requirePermission(canCreateWorkload.value)) return

  if (!selectedClusterId.value && clusterList.value.length > 0) {
    // 如果没有选择集群但有集群列表，自动选择第一个
    selectedClusterId.value = clusterList.value[0].id
  }

  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }

  // 使用当前选择的工作负载类型
  const workloadType = selectedType.value || 'Deployment'

  // 重置状态
  selectedWorkloadType.value = workloadType
  createYamlContent.value = (workloadTemplates[workloadType] || workloadTemplates.Deployment).replace(/namespace: default/g, `namespace: ${selectedNamespace.value || 'default'}`)
  createWorkloadDialogVisible.value = true
}

// 表单创建工作负载
const handleAddWorkloadForm = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canCreateWorkload.value)) return

  if (!selectedClusterId.value && clusterList.value.length > 0) {
    // 如果没有选择集群但有集群列表，自动选择第一个
    selectedClusterId.value = clusterList.value[0].id
  }

  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }

  // 使用当前选择的工作负载类型
  const workloadType = selectedType.value || 'Deployment'

  // 初始化空的表单数据
  isCreateMode.value = true

  // 初始化扩缩容策略数据
  scalingStrategyData.value = {
    strategyType: 'RollingUpdate',
    maxSurge: '25%',
    maxUnavailable: '25%',
    minReadySeconds: 0,
    progressDeadlineSeconds: 600
  }

  // 初始化 CronJob 配置（仅当类型为 CronJob 时使用）
  cronJobConfig.value = {
    schedule: '0 * * * *',
    concurrencyPolicy: 'Allow',
    timeZone: '',
    successfulJobsHistoryLimit: 3,
    failedJobsHistoryLimit: 1,
    startingDeadlineSeconds: null,
    suspend: false,
  }

  // 初始化 Job 配置（仅当类型为 Job 或 CronJob 时使用）
  jobConfig.value = {
    completions: 1,
    parallelism: 1,
    backoffLimit: 6,
    activeDeadlineSeconds: null,
  }

  // 初始化亲和性规则为空
  affinityRules.value = []

  // 初始化工作负载数据
  editWorkloadData.value = {
    name: '',
    namespace: selectedNamespace.value || 'default',
    type: workloadType,
    labels: [{ key: 'app', value: '' }],
    annotations: [],
    replicas: 1,
    containers: [],
    initContainers: [],
    volumes: [],
    nodeSelector: {},
    affinity: {},
    tolerations: [],
    strategy: {
      type: 'RollingUpdate',
      rollingUpdate: {
        maxUnavailable: '25%',
        maxSurge: '25%'
      }
    },
    hostNetwork: undefined,
    dnsPolicy: 'ClusterFirst',
    hostname: undefined,
    subdomain: undefined,
    dnsConfig: undefined,
    terminationGracePeriodSeconds: 30,
    serviceAccountName: 'default',
    restartPolicy: (workloadType === 'Job' || workloadType === 'CronJob') ? 'OnFailure' : 'Always'
  }

  // 加载节点列表
  await loadNodes()

    if (!contextStillCurrent()) return
  activeEditTab.value = 'containers'
  editDialogVisible.value = true
}

// 创建工作负载（YAML方式）
const handleCreateFromYaml = async () => {
  try {
    const objects = yaml.loadAll(createYamlContent.value).filter(Boolean) as any[]
    if (!objects.length || !objects.every(item => canWorkload('create', { type: item.kind, namespace: item.metadata?.namespace || 'default' }))) {
      requirePermission(false)
      return
    }
  } catch { ElMessage.warning('YAML 格式无效'); return }

  if (!createYamlContent.value.trim()) {
    ElMessage.warning('请输入YAML内容')
    return
  }

  createYamlLoading.value = true
  try {
    const token = localStorage.getItem('token')
    await axios.post(
      `/api/v1/plugins/kubernetes/resources/workloads/create`,
      {
        clusterId: selectedClusterId.value,
        yaml: createYamlContent.value
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )
    ElMessage.success('创建成功')
    createWorkloadDialogVisible.value = false
    loadWorkloads()
  } catch (error: any) {
    const errorMsg = error.response?.data?.message || '创建工作负载失败'
    ElMessage.error(errorMsg)
  } finally {
    createYamlLoading.value = false
  }
}

// 计算YAML行数
const createYamlLineCount = computed(() => {
  return createYamlContent.value.split('\n').length
})

// 加载工作负载列表
const loadWorkloads = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!selectedClusterId.value) return

  loading.value = true
  try {
    const token = localStorage.getItem('token')
    const params: any = { clusterId: selectedClusterId.value }
    // 不传 type 参数，获取所有类型的工作负载
    if (selectedNamespace.value) params.namespace = selectedNamespace.value

    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/workloads`,
      {
        params,
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    if (!contextStillCurrent()) return
    const allWorkloads = response.data.data || []

    // 根据选中的类型过滤
    if (selectedType.value) {
      workloadList.value = allWorkloads.filter((w: Workload) => w.type === selectedType.value)
    } else {
      workloadList.value = allWorkloads
    }

    // 更新每个类型的数量
    updateWorkloadTypeCounts(allWorkloads)
  } catch (error) {
    if (!contextStillCurrent()) return
    workloadList.value = []
    ElMessage.error('获取工作负载列表失败')
  } finally {
    loading.value = false
  }
}

// 更新工作负载类型的数量统计
const updateWorkloadTypeCounts = (allWorkloads: Workload[]) => {
  const typeCounts: Record<string, number> = {
    'Deployment': 0,
    'StatefulSet': 0,
    'DaemonSet': 0,
    'Job': 0,
    'CronJob': 0,
    'Pod': 0
  }

  allWorkloads.forEach((w: Workload) => {
    if (typeCounts[w.type] !== undefined) {
      typeCounts[w.type]++
    }
  })

  workloadTypes.value.forEach(type => {
    type.count = typeCounts[type.value] || 0
  })
}

// 处理下拉菜单命令
const handleActionCommand = async (command: string | any, row: Workload) => {
  selectedWorkload.value = row

  // 处理 Pod 特定的命令（对象格式）
  if (typeof command === 'object' && command !== null) {
    const { action, container, pod } = command
    if (action === 'file-browser') {
      handleOpenFileBrowser(pod, container, row.namespace)
    } else if (action === 'terminal') {
      handleOpenTerminal(pod, container, row.namespace)
    } else if (action === 'logs') {
      handleOpenLogs(pod, container, row.namespace)
    } else if (action === 'delete-pod') {
      handleDeletePod(pod, row.namespace)
    }
    return
  }

  // 处理字符串命令
  switch (command) {
    case 'edit':
      // 如果是 Pod 类型，先获取 Pod 详情
      if (row.type === 'Pod') {
        await fetchPodDetailsForMenu(row.name, row.namespace)
      } else {
        handleShowEditDialog()
      }
      break
    case 'yaml':
      yamlDialogVisible.value = true
      break
    case 'pods':
      ElMessage.info('Pods 列表功能开发中...')
      break
    case 'restart':
      handleRestart()
      break
    case 'scale':
      handleScale()
      break
    case 'delete':
      handleDelete()
      break
  }
}

// 获取 Pod 详情用于操作菜单
const fetchPodDetail = async (podName: string, namespace: string) => {
  const token = localStorage.getItem('token')
  const response = await axios.get(`/api/v1/plugins/kubernetes/resources/pods/${namespace}/${podName}`, {
    params: { clusterId: selectedClusterId.value },
    headers: { Authorization: `Bearer ${token}` }
  })
  return response.data.data
}

const fetchPodDetailsForMenu = async (podName: string, namespace: string) => {
  podMenuLoading.value = true
  try {
    podMenuData.value = await fetchPodDetail(podName, namespace)
  } catch (error: any) {
    ElMessage.error('获取 Pod 详情失败: ' + (error.response?.data?.message || error.message))
    podMenuData.value = null
  } finally {
    podMenuLoading.value = false
  }
}

const terminalUserKey = () => {
  return localStorage.getItem('userId') || localStorage.getItem('user_id') || localStorage.getItem('username') || 'default'
}

const getTerminalOwnerKey = (pod: any) => {
  const owner = pod?.metadata?.ownerReferences?.[0]
  const clusterId = selectedClusterId.value || 'unknown'
  const namespace = pod?.metadata?.namespace || 'default'
  if (owner?.uid) {
    return `${terminalUserKey()}:${clusterId}:${namespace}:${owner.kind || 'Owner'}:${owner.uid}`
  }
  if (pod?.metadata?.uid) {
    return `${terminalUserKey()}:${clusterId}:${namespace}:Pod:${pod.metadata.uid}`
  }
  return `${terminalUserKey()}:${clusterId}:${namespace}:Pod:${pod?.metadata?.name || 'unknown'}`
}

const getTerminalContainerCacheKey = (pod: any) => {
  return `opshub:k8s:terminal:last-container:${getTerminalOwnerKey(pod)}`
}

const getCachedTerminalContainer = (pod: any, options: TerminalContainerOption[]) => {
  try {
    const raw = localStorage.getItem(getTerminalContainerCacheKey(pod))
    if (!raw) return ''
    const parsed = JSON.parse(raw)
    const updatedAt = parsed?.updatedAt ? new Date(parsed.updatedAt).getTime() : 0
    if (!parsed?.container || !updatedAt || Date.now() - updatedAt > 30 * 24 * 60 * 60 * 1000) {
      localStorage.removeItem(getTerminalContainerCacheKey(pod))
      return ''
    }
    if (!options.some(option => option.name === parsed.container)) {
      localStorage.removeItem(getTerminalContainerCacheKey(pod))
      return ''
    }
    return parsed.container
  } catch (error) {
    localStorage.removeItem(getTerminalContainerCacheKey(pod))
    return ''
  }
}

const rememberTerminalContainer = (pod: any, containerName: string) => {
  if (!pod || !containerName) return
  localStorage.setItem(getTerminalContainerCacheKey(pod), JSON.stringify({
    container: containerName,
    updatedAt: new Date().toISOString()
  }))
}

const getTerminalShellCacheKey = () => {
  return `opshub:k8s:terminal:shell:${terminalUserKey()}:${selectedClusterId.value || 'unknown'}`
}

const normalizeTerminalShell = (value: unknown): TerminalShell => {
  const shell = String(value || 'auto').toLowerCase()
  return terminalShellOptions.some(option => option.value === shell) ? shell as TerminalShell : 'auto'
}

const loadPreferredTerminalShell = () => {
  terminalShell.value = normalizeTerminalShell(localStorage.getItem(getTerminalShellCacheKey()))
}

const rememberTerminalShell = (shell: TerminalShell) => {
  localStorage.setItem(getTerminalShellCacheKey(), shell)
}

const getContainerStatus = (pod: any, containerName: string) => {
  const status = pod?.status?.containerStatuses?.find((item: any) => item.name === containerName)
  if (!status) {
    return {
      ready: false,
      restartCount: 0,
      state: 'Unknown',
      reason: ''
    }
  }
  if (status.state?.running) {
    return {
      ready: !!status.ready,
      restartCount: status.restartCount || 0,
      state: 'Running',
      reason: status.ready ? '' : 'NotReady'
    }
  }
  if (status.state?.waiting) {
    return {
      ready: !!status.ready,
      restartCount: status.restartCount || 0,
      state: 'Waiting',
      reason: status.state.waiting.reason || ''
    }
  }
  if (status.state?.terminated) {
    return {
      ready: !!status.ready,
      restartCount: status.restartCount || 0,
      state: 'Terminated',
      reason: status.state.terminated.reason || ''
    }
  }
  return {
    ready: !!status.ready,
    restartCount: status.restartCount || 0,
    state: 'Unknown',
    reason: ''
  }
}

const classifyContainerRole = (containerName: string) => {
  const patterns: Array<{ pattern: RegExp; label: string; weight: number }> = [
    { pattern: /^istio-proxy$/i, label: '服务网格代理', weight: 80 },
    { pattern: /^envoy$/i, label: '服务网格代理', weight: 80 },
    { pattern: /^linkerd-proxy$/i, label: '服务网格代理', weight: 80 },
    { pattern: /fluent-bit/i, label: '日志采集', weight: 75 },
    { pattern: /filebeat/i, label: '日志采集', weight: 75 },
    { pattern: /log-agent/i, label: '日志采集', weight: 75 },
    { pattern: /config-reloader/i, label: '配置重载', weight: 70 },
    { pattern: /prometheus.*reloader/i, label: '配置重载', weight: 70 },
    { pattern: /^vector$/i, label: 'Agent', weight: 65 },
    { pattern: /otel-collector/i, label: 'Agent', weight: 65 },
    { pattern: /jaeger-agent/i, label: 'Agent', weight: 65 },
    { pattern: /skywalking-agent/i, label: 'Agent', weight: 65 },
    { pattern: /sidecar/i, label: '疑似 Sidecar', weight: 60 }
  ]
  const matched = patterns.find(item => item.pattern.test(containerName))
  if (matched) {
    return {
      label: matched.label,
      nonPrimary: true,
      weight: matched.weight
    }
  }
  return {
    label: '业务候选',
    nonPrimary: false,
    weight: 0
  }
}

const buildTerminalContainerOptions = (pod: any): TerminalContainerOption[] => {
  const containers = pod?.spec?.containers || []
  const defaultContainer = pod?.metadata?.annotations?.['kubectl.kubernetes.io/default-container'] || ''
  const options = containers.map((container: any) => {
    const status = getContainerStatus(pod, container.name)
    const role = classifyContainerRole(container.name)
    const runningWeight = status.state === 'Running' ? 0 : status.state === 'Waiting' ? 30 : 50
    const readyWeight = status.ready ? 0 : 10
    const annotationWeight = container.name === defaultContainer ? -100 : 0
    return {
      name: container.name,
      image: container.image || '-',
      ready: status.ready,
      restartCount: status.restartCount,
      state: status.state,
      reason: status.reason,
      roleLabel: container.name === defaultContainer ? '默认容器' : role.label,
      recommended: container.name === defaultContainer,
      nonPrimary: role.nonPrimary,
      sortWeight: annotationWeight + role.weight + runningWeight + readyWeight
    }
  })
  return options.sort((a, b) => a.sortWeight - b.sortWeight || a.restartCount - b.restartCount || a.name.localeCompare(b.name))
}

const resolveTerminalContainer = (pod: any, explicitContainer = '') => {
  const options = buildTerminalContainerOptions(pod)
  const containerExists = (name: string) => !!name && options.some(option => option.name === name)

  if (explicitContainer && containerExists(explicitContainer)) {
    return { container: explicitContainer, needsSelection: false, options, manual: true }
  }

  const cachedContainer = getCachedTerminalContainer(pod, options)
  if (cachedContainer) {
    options.forEach(option => {
      option.recommended = option.name === cachedContainer
    })
    return { container: cachedContainer, needsSelection: false, options, manual: false }
  }

  const annotationContainer = pod?.metadata?.annotations?.['kubectl.kubernetes.io/default-container'] || ''
  if (containerExists(annotationContainer)) {
    options.forEach(option => {
      option.recommended = option.name === annotationContainer
    })
    return { container: annotationContainer, needsSelection: false, options, manual: false }
  }

  if (options.length === 1) {
    return { container: options[0].name, needsSelection: false, options, manual: false }
  }

  const primaryCandidates = options.filter(option => !option.nonPrimary && option.state === 'Running')
  if (primaryCandidates.length === 1) {
    primaryCandidates[0].recommended = true
    return { container: primaryCandidates[0].name, needsSelection: false, options, manual: false }
  }

  const nonSidecarCandidates = options.filter(option => !option.nonPrimary)
  if (nonSidecarCandidates.length === 1) {
    nonSidecarCandidates[0].recommended = true
    return { container: nonSidecarCandidates[0].name, needsSelection: false, options, manual: false }
  }

  if (options.length > 0) {
    options[0].recommended = true
  }
  return { container: '', needsSelection: true, options, manual: false }
}

const openPodTerminalFromRow = async (row: Workload) => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canPodAction('exec', row))) return
  try {
    const pod = await fetchPodDetail(row.name, row.namespace)
    if (!contextStillCurrent()) return
    await openTerminalForPod(pod)
  } catch (error: any) {
    ElMessage.error('获取 Pod 详情失败: ' + (error.response?.data?.message || error.message))
  }
}
const openPodDebug = async (row: Workload) => {
  if (!requirePermission(canPodAction('debug', row))) return
  const clusterId = selectedClusterId.value
  if (!clusterId) return
  try {
    const pod = await fetchPodDetail(row.name, row.namespace)
    if (selectedClusterId.value !== clusterId) return
    if (!pod.metadata?.uid) throw new Error('Pod 身份不可读取，请刷新后重试')
    debugSessionTarget.value = { clusterId, apiGroup: '', version: 'v1', resource: 'pods', kind: 'Pod', namespace: row.namespace, name: row.name, uid: pod.metadata.uid, resourceVersion: pod.metadata.resourceVersion }
    debugSessionVisible.value = true
  } catch (error: any) { ElMessage.error(error.response?.data?.message || error.message || '读取 Pod 失败') }
}

const getPodTerminalScore = (pod: any) => {
  const phase = pod?.status?.phase
  const total = pod?.spec?.containers?.length || 0
  const ready = Number(getReadyContainers(pod)) || 0
  const deletionTimestamp = pod?.metadata?.deletionTimestamp
  if (deletionTimestamp) return 100
  if (phase === 'Running' && total > 0 && ready === total) return 0
  if (phase === 'Running') return 10
  if (phase === 'Pending') return 50
  return 80
}

const sortPodsForTerminal = (pods: any[]) => {
  return [...pods].sort((a, b) => {
    const scoreDiff = getPodTerminalScore(a) - getPodTerminalScore(b)
    if (scoreDiff !== 0) return scoreDiff
    return getRestartCount(a) - getRestartCount(b)
  })
}

const fileTargetCapabilityTTL = 60 * 1000

const makeFileTargetCapabilityState = (
  status: FileTargetCapabilityStatus,
  label: string,
  reason: string,
  tagType: FileTargetCapabilityState['tagType'] = 'info',
  extra: Partial<FileTargetCapabilityState> = {}
): FileTargetCapabilityState => ({
  status,
  label,
  reason,
  tagType,
  ...extra
})

const getRawContainerStatus = (pod: any, containerName: string) => {
  return [
    ...(pod?.status?.containerStatuses || []),
    ...(pod?.status?.initContainerStatuses || []),
    ...(pod?.status?.ephemeralContainerStatuses || [])
  ].find((item: any) => item.name === containerName)
}

const getFileTargetCapabilityKey = (pod: any, containerName: string) => {
  const namespace = pod?.metadata?.namespace || fileTargetContext.value.namespace || ''
  const podName = pod?.metadata?.name || ''
  const podUID = pod?.metadata?.uid || podName
  const status = getRawContainerStatus(pod, containerName)
  return [
    selectedClusterId.value || 'unknown',
    namespace,
    podUID,
    containerName,
    status?.containerID || '',
    status?.imageID || ''
  ].join('|')
}

const setFileTargetCapability = (key: string, state: FileTargetCapabilityState) => {
  fileTargetCapabilities.value = {
    ...fileTargetCapabilities.value,
    [key]: state
  }
}

const inferFileBrowserMode = (caps: ContainerFileCapabilities): FileBrowserMode => {
  if (caps.mode) return caps.mode
  if (!caps.canList) return 'unsupported'
  const readCapabilities = [
    caps.canReadFile,
    caps.canPreview,
    caps.canDownloadFile ?? caps.canDownload
  ]
  const writeCapabilities = [
    caps.canUploadFile ?? caps.canUpload,
    caps.canCreateFile,
    caps.canCreateDirectory,
    caps.canRename,
    caps.canDelete,
    caps.canEdit
  ]
  const hasAnyRead = readCapabilities.some(Boolean)
  const hasAnyWrite = writeCapabilities.some(Boolean)
  const hasAllCoreWrite = [
    caps.canUploadFile ?? caps.canUpload,
    caps.canCreateFile,
    caps.canCreateDirectory,
    caps.canRename,
    caps.canDelete
  ].every(Boolean)

  if (hasAnyRead && hasAllCoreWrite) return 'full'
  if (hasAnyRead && hasAnyWrite) return 'partial'
  if (hasAnyRead) return 'readonly'
  return 'listOnly'
}

const summarizeCapabilityDisabledReasons = (caps: ContainerFileCapabilities) => {
  const values = Object.values(caps.disabledReasons || {})
    .filter(Boolean)
    .filter((value, index, arr) => arr.indexOf(value) === index)
  if (values.length === 0) return ''
  return values.slice(0, 3).join('；')
}

const buildFileTargetCapabilityState = (caps: ContainerFileCapabilities): FileTargetCapabilityState => {
  const missing = caps.missingCommands || []
  if (!caps.canList) {
    const missingText = missing.length ? `缺少 ${missing.slice(0, 3).join('/')}` : '原因未知'
    const reason = caps.disabledReasons?.list || `不支持当前文件浏览模式：${missingText}`
    return makeFileTargetCapabilityState(
      'unsupported',
      `不支持：${missingText}`,
      reason,
      'danger',
      {
        mode: 'unsupported',
        missingCommands: missing,
        canList: false
      }
    )
  }

  const mode = inferFileBrowserMode(caps)
  const modeText: Record<FileBrowserMode, { label: string; status: FileTargetCapabilityStatus; tagType: FileTargetCapabilityState['tagType'] }> = {
    full: { label: '可浏览', status: 'supported', tagType: 'success' },
    partial: { label: '部分可用', status: 'partial', tagType: 'warning' },
    readonly: { label: '只读可浏览', status: 'readonly', tagType: 'warning' },
    listOnly: { label: '仅可列目录', status: 'listOnly', tagType: 'warning' },
    unsupported: { label: '不支持', status: 'unsupported', tagType: 'danger' },
    unknown: { label: '未知', status: 'unknown', tagType: 'info' }
  }
  const config = modeText[mode]
  return makeFileTargetCapabilityState(
    config.status,
    config.label,
    summarizeCapabilityDisabledReasons(caps),
    config.tagType,
    {
      mode,
      missingCommands: missing,
      canList: true
    }
  )
}

const parseFileTargetCapabilityError = (error: any) => {
  const data = error?.response?.data || {}
  const code = data.errorCode || 'UNKNOWN_ERROR'
  const message = data.msg || data.message || error?.message || '文件浏览能力检测失败'
  return { code, message }
}

const buildFileTargetErrorCapabilityState = (error: any): FileTargetCapabilityState => {
  const parsed = parseFileTargetCapabilityError(error)
  if (parsed.code === 'EXEC_FORBIDDEN') {
    return makeFileTargetCapabilityState('forbidden', '权限不足', '当前账号无 pods/exec 权限，无法检测或打开容器文件浏览。', 'danger')
  }
  if (['COMMAND_NOT_FOUND', 'SHELL_NOT_FOUND', 'LIST_COMMAND_NOT_FOUND', 'UNSUPPORTED_CONTAINER', 'CONTAINER_NOT_RUNNING', 'POD_NOT_RUNNING'].includes(parsed.code)) {
    return makeFileTargetCapabilityState('unsupported', '不支持', parsed.message, 'danger')
  }
  return makeFileTargetCapabilityState('error', '探测失败', parsed.message, 'warning')
}

const getFileTargetCapabilityByName = (containerName: string) => {
  if (!selectedFileTargetPod.value || !containerName) {
    return makeFileTargetCapabilityState('unknown', '待选择', '')
  }
  const key = getFileTargetCapabilityKey(selectedFileTargetPod.value, containerName)
  return fileTargetCapabilities.value[key] || makeFileTargetCapabilityState(
    containerName === selectedFileTargetContainer.value ? 'unknown' : 'unknown',
    containerName === selectedFileTargetContainer.value ? '待检测' : '选择后检测',
    '',
    'info'
  )
}

const getFileTargetCapability = (row: TerminalContainerOption) => {
  return getFileTargetCapabilityByName(row.name)
}

const loadSelectedFileTargetCapability = async () => {
  const pod = selectedFileTargetPod.value
  const containerName = selectedFileTargetContainer.value
  if (!pod || !containerName || !selectedClusterId.value) return

  const key = getFileTargetCapabilityKey(pod, containerName)
  const cached = fileTargetCapabilityCache.get(key)
  if (cached?.expiresAt && cached.expiresAt > Date.now()) {
    setFileTargetCapability(key, cached)
    return
  }

  const option = fileTargetContainerOptions.value.find(item => item.name === containerName)
  if (option && option.state !== 'Running') {
    setFileTargetCapability(key, makeFileTargetCapabilityState(
      'unsupported',
      '容器未运行',
      option.reason ? `容器未运行：${option.reason}` : '容器未运行，无法使用 exec 文件浏览。',
      'danger',
      { canList: false }
    ))
    return
  }

  const seq = ++fileTargetCapabilitySeq
  setFileTargetCapability(key, makeFileTargetCapabilityState('loading', '检测中', '', 'info'))
  try {
    const token = localStorage.getItem('token')
    const response = await axios.get('/api/v1/plugins/kubernetes/pods/files/capabilities', {
      params: {
        clusterId: selectedClusterId.value,
        namespace: pod?.metadata?.namespace || fileTargetContext.value.namespace,
        podName: pod?.metadata?.name,
        containerName
      },
      headers: { Authorization: `Bearer ${token}` },
      timeout: 20000
    })
    if (seq !== fileTargetCapabilitySeq || !fileTargetSelectVisible.value) return
    const caps = (response.data?.data || {}) as ContainerFileCapabilities
    const state = buildFileTargetCapabilityState(caps)
    const cachedState = { ...state, expiresAt: Date.now() + fileTargetCapabilityTTL }
    fileTargetCapabilityCache.set(key, cachedState)
    setFileTargetCapability(key, cachedState)
  } catch (error: any) {
    if (seq !== fileTargetCapabilitySeq || !fileTargetSelectVisible.value) return
    const state = buildFileTargetErrorCapabilityState(error)
    const cachedState = { ...state, expiresAt: Date.now() + 15 * 1000 }
    fileTargetCapabilityCache.set(key, cachedState)
    setFileTargetCapability(key, cachedState)
  }
}

const refreshFileTargetContainers = (pod: any) => {
  if (!pod) {
    fileTargetContainerOptions.value = []
    selectedFileTargetContainer.value = ''
    return
  }
  const options = buildTerminalContainerOptions(pod)
  fileTargetContainerOptions.value = options
  selectedFileTargetContainer.value = options.find(option => option.recommended)?.name || (options.length === 1 ? options[0].name : '')
  loadSelectedFileTargetCapability()
}

const selectFileTargetPod = (pod: any) => {
  selectedFileTargetPod.value = pod || null
  refreshFileTargetContainers(pod)
}

const selectFileTargetContainer = (row: TerminalContainerOption) => {
  selectedFileTargetContainer.value = row.name
  loadSelectedFileTargetCapability()
}

const resetFileTargetSelector = () => {
  fileTargetCapabilitySeq += 1
  fileTargetPods.value = []
  selectedFileTargetPod.value = null
  selectedFileTargetContainer.value = ''
  fileTargetContainerOptions.value = []
  fileTargetCapabilities.value = {}
}

const openFileBrowserForPod = async (pod: any, explicitContainer = '') => {
  if (!pod) return
  const podName = pod?.metadata?.name || ''
  const namespace = pod?.metadata?.namespace || ''
  const options = buildTerminalContainerOptions(pod)
  const containerExists = (name: string) => !!name && options.some(option => option.name === name)

  if (explicitContainer && containerExists(explicitContainer)) {
    handleOpenFileBrowser(podName, explicitContainer, namespace)
    return
  }

  if (options.length === 1) {
    handleOpenFileBrowser(podName, options[0].name, namespace)
    return
  }

  fileTargetContext.value = {
    name: podName,
    namespace,
    type: 'Pod'
  }
  fileTargetPods.value = [pod]
  selectedFileTargetPod.value = pod
  fileTargetContainerOptions.value = options
  selectedFileTargetContainer.value = options.find(option => option.recommended)?.name || ''
  fileTargetSelectVisible.value = true
  loadSelectedFileTargetCapability()
}

const openPodFileBrowserFromRow = async (row: Workload) => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canPodAction('exec', row))) return
  try {
    const pod = await fetchPodDetail(row.name, row.namespace)
    if (!contextStillCurrent()) return
    await openFileBrowserForPod(pod)
  } catch (error: any) {
    ElMessage.error('获取 Pod 详情失败: ' + (error.response?.data?.message || error.message))
  }
}

const openWorkloadFileBrowserSelector = async (row: Workload) => {
  if (!requirePermission(canAccess('pods.files', row.namespace))) return
  if (!supportsWorkloadFileBrowser(row.type)) {
    ElMessage.warning('当前资源类型暂不支持工作负载文件浏览')
    return
  }

  fileTargetContext.value = {
    name: row.name,
    namespace: row.namespace,
    type: row.type
  }
  resetFileTargetSelector()
  fileTargetSelectVisible.value = true
  fileTargetLoading.value = true

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${row.namespace}/${row.name}/pods`, {
      params: {
        clusterId: selectedClusterId.value,
        type: row.type
      },
      headers: { Authorization: `Bearer ${token}` }
    })
    const pods = sortPodsForTerminal(response.data?.data?.items || [])
    fileTargetPods.value = pods
    selectFileTargetPod(pods[0] || null)
    if (!pods.length) {
      ElMessage.warning('当前工作负载下没有可选择的 Pod')
    }
  } catch (error: any) {
    ElMessage.error('获取工作负载 Pod 失败: ' + (error.response?.data?.message || error.message))
    fileTargetSelectVisible.value = false
  } finally {
    fileTargetLoading.value = false
  }
}

const confirmFileTargetSelection = () => {
  if (!selectedFileTargetPod.value || !selectedFileTargetContainer.value) {
    ElMessage.warning('请选择 Pod 和容器')
    return
  }
  const pod = selectedFileTargetPod.value
  if (selectedFileTargetCapability.value.status === 'unsupported' || selectedFileTargetCapability.value.status === 'forbidden') {
    ElMessage.warning(selectedFileTargetCapability.value.reason || '当前容器预检显示文件浏览不可用，将打开详情说明')
  }
  fileTargetSelectVisible.value = false
  handleOpenFileBrowser(
    pod?.metadata?.name || '',
    selectedFileTargetContainer.value,
    pod?.metadata?.namespace || fileTargetContext.value.namespace
  )
}

const selectWorkloadTerminalPod = (pod: any) => {
  selectedWorkloadTerminalPod.value = pod || null
}

const openWorkloadTerminalSelector = async (row: Workload) => {
  if (!requirePermission(canAccess('pods.exec', row.namespace))) return
  if (!supportsWorkloadTerminal(row.type)) {
    ElMessage.warning('当前资源类型暂不支持工作负载终端')
    return
  }

  workloadTerminalContext.value = {
    name: row.name,
    namespace: row.namespace,
    type: row.type
  }
  workloadTerminalPods.value = []
  selectedWorkloadTerminalPod.value = null
  workloadPodSelectVisible.value = true
  workloadPodSelectLoading.value = true

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${row.namespace}/${row.name}/pods`, {
      params: {
        clusterId: selectedClusterId.value,
        type: row.type
      },
      headers: { Authorization: `Bearer ${token}` }
    })
    const pods = sortPodsForTerminal(response.data?.data?.items || [])
    workloadTerminalPods.value = pods
    selectedWorkloadTerminalPod.value = pods[0] || null
    if (!pods.length) {
      ElMessage.warning('当前工作负载下没有可选择的 Pod')
    }
  } catch (error: any) {
    ElMessage.error('获取工作负载 Pod 失败: ' + (error.response?.data?.message || error.message))
    workloadPodSelectVisible.value = false
  } finally {
    workloadPodSelectLoading.value = false
  }
}

const confirmWorkloadTerminalPod = async () => {
  if (!selectedWorkloadTerminalPod.value) return
  workloadPodSelectVisible.value = false
  await openTerminalForPod(selectedWorkloadTerminalPod.value)
}

const openTerminalForPod = async (pod: any, explicitContainer = '', rememberManualSelection = false, initialCommand = '') => {
  const resolved = resolveTerminalContainer(pod, explicitContainer)
  terminalPodDetail.value = pod
  terminalContainerOptions.value = resolved.options
  if (resolved.needsSelection) {
    containerSelectContext.value = {
      pod: pod?.metadata?.name || '',
      namespace: pod?.metadata?.namespace || ''
    }
    selectedContainerName.value = resolved.options.find(option => option.recommended)?.name || ''
    containerSelectVisible.value = true
    return
  }
  await startTerminalSession(
    pod?.metadata?.name || '',
    resolved.container,
    pod?.metadata?.namespace || '',
    pod,
    rememberManualSelection && resolved.manual,
    initialCommand
  )
}

const confirmContainerSelection = async () => {
  if (!terminalPodDetail.value || !selectedContainerName.value) return
  containerSelectVisible.value = false
  rememberTerminalContainer(terminalPodDetail.value, selectedContainerName.value)
  await startTerminalSession(
    terminalPodDetail.value?.metadata?.name || containerSelectContext.value.pod,
    selectedContainerName.value,
    terminalPodDetail.value?.metadata?.namespace || containerSelectContext.value.namespace,
    terminalPodDetail.value,
    false
  )
}

// 删除 Pod
const handleDeletePod = async (podName: string, namespace: string) => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('delete', { type: 'Pod', name: podName, namespace }))) return
  try {
    await ElMessageBox.confirm(
      `确定要删除 Pod "${podName}" 吗？此操作不可撤销！`,
      '删除确认',
      {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    const loadingInstance = ElLoading.service({
      lock: true,
      text: '正在删除 Pod...',
      background: 'rgba(0, 0, 0, 0.7)'
    })

    try {
      if (!contextStillCurrent() || !requirePermission(canWorkload('delete', { type: 'Pod', name: podName, namespace }))) return
    const token = localStorage.getItem('token')
      await axios.delete(`/api/v1/plugins/kubernetes/resources/workloads/${namespace}/${podName}`, {
        params: {
          clusterId: selectedClusterId.value,
          type: 'Pod'
        },
        headers: { Authorization: `Bearer ${token}` }
      })

      loadingInstance.setText('删除成功，正在刷新...')
      await new Promise(resolve => setTimeout(resolve, 500))
      await loadWorkloads()

      loadingInstance.close()
      ElMessage.success('Pod 删除成功')
    } catch (err) {
      loadingInstance.close()
      throw err
    }
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(error.response?.data?.message || '删除 Pod 失败')
    }
  }
}

// 工作负载 YAML 操作（用于非Pod类型）
const handleWorkloadYAML = (row: Workload) => {
  selectedWorkload.value = row
  yamlDialogVisible.value = true
}

// 工作负载编辑操作（用于非Pod类型）
const handleWorkloadEdit = (row: Workload) => {
  if (!requirePermission(canWorkload('patch', row))) return
  selectedWorkload.value = row
  handleShowEditDialog()
}

// 工作负载删除操作（用于非Pod类型）
const handleWorkloadDelete = (row: Workload) => {
  selectedWorkload.value = row
  handleDelete()
}

const handleWorkloadMoreCommand = (command: string, row: Workload) => {
  if (command === 'delete') {
    handleWorkloadDelete(row)
  }
}

// 批量操作相关函数
const handleSelectionChange = (selection: Workload[]) => {
  selectedWorkloads.value = selection
}

const clearSelection = () => {
  selectedWorkloads.value = []
}

const handleBatchDelete = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canBatchWorkloads('delete'))) return
  if (selectedWorkloads.value.length === 0) {
    ElMessage.warning('请先选择要删除的工作负载')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要删除选中的 ${selectedWorkloads.value.length} 个工作负载吗？`,
      '批量删除确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canBatchWorkloads('delete'))) return
    batchActionLoading.value = true
    const token = localStorage.getItem('token')

    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/workloads/batch/delete',
      {
        clusterId: selectedClusterId.value,
        workloads: selectedWorkloads.value.map(w => ({
          namespace: w.namespace,
          name: w.name,
          type: w.type || selectedType.value
        }))
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    if (response.data.code === 0) {
      const results = response.data.data.results || []
      const successCount = results.filter(r => r.success).length
      const failureCount = results.filter(r => !r.success).length

      if (failureCount > 0) {
        const failures = results.filter(r => !r.success)
        const failureMsg = failures.map(f => `${f.name}: ${f.message}`).join('; ')
        ElMessage.warning(`批量删除完成：成功 ${successCount} 个，失败 ${failureCount} 个。${failureMsg}`)
      } else {
        ElMessage.success(`成功删除 ${successCount} 个工作负载`)
      }

      clearSelection()
      await loadWorkloads()
    } else {
      ElMessage.error(response.data.message || '批量删除失败')
    }
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('批量删除失败')
    }
  } finally {
    batchActionLoading.value = false
  }
}

const handleBatchRestart = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canBatchWorkloads('update'))) return
  if (selectedWorkloads.value.length === 0) {
    ElMessage.warning('请先选择要重启的工作负载')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要重启选中的 ${selectedWorkloads.value.length} 个工作负载吗？`,
      '批量重启确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canBatchWorkloads('update'))) return
    batchActionLoading.value = true
    const token = localStorage.getItem('token')

    const workloadData = selectedWorkloads.value.map(w => ({
      namespace: w.namespace,
      name: w.name,
      type: w.type || selectedType.value
    }))

    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/workloads/batch/restart',
      {
        clusterId: selectedClusterId.value,
        workloads: workloadData
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    if (response.data.code === 0) {
      const results = response.data.data.results || []
      const successCount = results.filter(r => r.success).length
      const failureCount = results.filter(r => !r.success).length

      if (failureCount > 0) {
        // 显示失败详情
        const failures = results.filter(r => !r.success)
        const failureMsg = failures.map(f => `${f.name}: ${f.message}`).join('; ')
        ElMessage.warning(`批量重启完成：成功 ${successCount} 个，失败 ${failureCount} 个。${failureMsg}`)
      } else {
        ElMessage.success(`成功重启 ${successCount} 个工作负载`)
      }

      clearSelection()
      await loadWorkloads()
    } else {
      ElMessage.error(response.data.message || '批量重启失败')
    }
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(error.response?.data?.message || '批量重启失败')
    }
  } finally {
    batchActionLoading.value = false
  }
}

const handleBatchPause = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canBatchWorkloads('update'))) return
  if (selectedWorkloads.value.length === 0) {
    ElMessage.warning('请先选择要停止的工作负载')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要停止选中的 ${selectedWorkloads.value.length} 个工作负载吗？`,
      '批量停止确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canBatchWorkloads('update'))) return
    batchActionLoading.value = true
    const token = localStorage.getItem('token')

    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/workloads/batch/pause',
      {
        clusterId: selectedClusterId.value,
        workloads: selectedWorkloads.value.map(w => ({
          namespace: w.namespace,
          name: w.name,
          type: w.type || selectedType.value
        }))
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    if (response.data.code === 0) {
      const results = response.data.data.results || []
      const successCount = results.filter(r => r.success).length
      const failureCount = results.filter(r => !r.success).length

      if (failureCount > 0) {
        const failures = results.filter(r => !r.success)
        const failureMsg = failures.map(f => `${f.name}: ${f.message}`).join('; ')
        ElMessage.warning(`批量停止完成：成功 ${successCount} 个，失败 ${failureCount} 个。${failureMsg}`)
      } else {
        ElMessage.success(`成功停止 ${successCount} 个工作负载`)
      }

      clearSelection()
      await loadWorkloads()
    } else {
      ElMessage.error(response.data.message || '批量停止失败')
    }
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('批量停止失败')
    }
  } finally {
    batchActionLoading.value = false
  }
}

const handleBatchResume = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canBatchWorkloads('update'))) return
  if (selectedWorkloads.value.length === 0) {
    ElMessage.warning('请先选择要恢复的工作负载')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定要恢复选中的 ${selectedWorkloads.value.length} 个工作负载吗？`,
      '批量恢复确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canBatchWorkloads('update'))) return
    batchActionLoading.value = true
    const token = localStorage.getItem('token')

    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/workloads/batch/resume',
      {
        clusterId: selectedClusterId.value,
        workloads: selectedWorkloads.value.map(w => ({
          namespace: w.namespace,
          name: w.name,
          type: w.type || selectedType.value
        }))
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    if (response.data.code === 0) {
      const results = response.data.data.results || []
      const successCount = results.filter(r => r.success).length
      const failureCount = results.filter(r => !r.success).length

      if (failureCount > 0) {
        const failures = results.filter(r => !r.success)
        const failureMsg = failures.map(f => `${f.name}: ${f.message}`).join('; ')
        ElMessage.warning(`批量恢复完成：成功 ${successCount} 个，失败 ${failureCount} 个。${failureMsg}`)
      } else {
        ElMessage.success(`成功恢复 ${successCount} 个工作负载`)
      }

      clearSelection()
      await loadWorkloads()
    } else {
      ElMessage.error(response.data.message || '批量恢复失败')
    }
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('批量恢复失败')
    }
  } finally {
    batchActionLoading.value = false
  }
}

// 加载节点列表
const loadNodes = async () => {
  if (!canAccess('nodes.view')) { nodeList.value = []; return }
  if (!selectedClusterId.value) {
    nodeList.value = []
    return
  }

  try {
    const token = localStorage.getItem('token')
    const response = await axios.get(
      '/api/v1/plugins/kubernetes/resources/nodes',
      {
        params: { clusterId: selectedClusterId.value },
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    nodeList.value = response.data.data || []
  } catch (error: any) {
    nodeList.value = []
  }
}

// 添加匹配规则
const handleAddMatchRule = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.matchRules) {
    editWorkloadData.value.matchRules = []
  }
  // 自动切换到"调度规则匹配"类型
  editWorkloadData.value.schedulingType = 'match'
  editWorkloadData.value.matchRules.push({
    key: '',
    operator: 'In',
    value: ''
  })
}

// 删除匹配规则
const handleRemoveMatchRule = (index: number) => {
  if (!editWorkloadData.value || !editWorkloadData.value.matchRules) return
  editWorkloadData.value.matchRules.splice(index, 1)

  // 如果没有规则了，自动切换到"任意可用节点"
  if (editWorkloadData.value.matchRules.length === 0) {
    editWorkloadData.value.schedulingType = 'any'
  }
}

// 更新调度配置
const handleUpdateScheduling = (data: { schedulingType: string; specifiedNode: string }) => {
  if (!editWorkloadData.value) {
    return
  }

  // 使用 Object.assign 确保响应式更新
  Object.assign(editWorkloadData.value, {
    schedulingType: data.schedulingType,
    specifiedNode: data.specifiedNode
  })

}

// 更新表单数据
const handleUpdateFormData = (data: any) => {
  if (editWorkloadData.value) {
    Object.assign(editWorkloadData.value, data)
  }
}

// 更新扩缩容策略
const handleUpdateScalingStrategy = (data: any) => {
  if (editWorkloadData.value) {
    editWorkloadData.value.strategyType = data.strategyType
    editWorkloadData.value.maxSurge = data.maxSurge
    editWorkloadData.value.maxUnavailable = data.maxUnavailable
    editWorkloadData.value.minReadySeconds = data.minReadySeconds
    editWorkloadData.value.progressDeadlineSeconds = data.progressDeadlineSeconds
    editWorkloadData.value.revisionHistoryLimit = data.revisionHistoryLimit
    editWorkloadData.value.timeoutSeconds = data.timeoutSeconds
  }
  scalingStrategyData.value = { ...data }
}

// 更新 CronJob 配置
const updateCronJobConfig = (data: any) => {
  cronJobConfig.value = { ...data }
}

// 更新 Job 配置
const updateJobConfig = (data: any) => {
  jobConfig.value = { ...data }
}

// 显示 Pod 详情
const showPodDetail = (pod: any) => {
  selectedPodName.value = pod.metadata?.name || ''
  selectedPodNamespace.value = pod.metadata?.namespace || detailData.value.namespace || ''
  selectedPodUID.value = pod.metadata?.uid || ''
  podDetailVisible.value = true
}

// 处理工作负载列表中点击 Pod 类型项目
const handlePodWorkloadClick = async (workload: Workload) => {
  // 构造一个类似 Pod 对象的结构
  const pod = {
    metadata: {
      name: workload.name,
      namespace: workload.namespace
    }
  }
  showPodDetail(pod)
}

// 显示工作负载详情
const handleShowDetail = async (workload: Workload, expectedUID?: string) => {
  try {
    const token = localStorage.getItem('token')
    const clusterId = selectedClusterId.value

    // 并行获取所有数据
    const [workloadRes, replicaSetsRes, podsRes, servicesRes, ingressesRes] = await Promise.all([
      axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${workload.namespace}/${workload.name}`, {
        params: { clusterId, type: workload.type },
        headers: { Authorization: `Bearer ${token}` }
      }),
      workload.type === 'Deployment' ? axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${workload.namespace}/${workload.name}/replicasets`, {
        params: { clusterId, type: workload.type },
        headers: { Authorization: `Bearer ${token}` }
      }).catch((error: any) => ({ data: { data: { items: [], error: error.response?.data?.message || '历史版本读取失败' } } }))
        : Promise.resolve({ data: { data: { items: [], error: '' } } }),
      axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${workload.namespace}/${workload.name}/pods`, {
        params: { clusterId, type: workload.type },
        headers: { Authorization: `Bearer ${token}` }
      }),
      axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${workload.namespace}/${workload.name}/services`, {
        params: { clusterId },
        headers: { Authorization: `Bearer ${token}` }
      }),
      axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${workload.namespace}/${workload.name}/ingresses`, {
        params: { clusterId },
        headers: { Authorization: `Bearer ${token}` }
      })
    ])

    // 获取 Pods metrics
    try {
      const metricsRes = await axios.get(`/api/v1/plugins/kubernetes/resources/pods/metrics`, {
        params: { clusterId, namespace: workload.namespace },
        headers: { Authorization: `Bearer ${token}` }
      })
      podMetricsData.value = metricsRes.data.data.metrics || {}
    } catch (metricsError) {
      podMetricsData.value = {}
    }

    // 提取工作负载对象
    const workloadObj = workloadRes.data.data.items?.[0]
    if (!workloadObj || (expectedUID && workloadObj.metadata?.uid !== expectedUID)) {
      throw new Error('资源不存在或已重建，请返回来源页面刷新后重试')
    }

    // 整理详情数据
    detailData.value = {
      clusterId,
      name: workload.name,
      namespace: workload.namespace,
      type: workload.type,
      workload: workloadObj,
      replicaSets: replicaSetsRes.data.data.items || [],
      revisionHistoryError: replicaSetsRes.data.data.error || '',
      pods: podsRes.data.data.items || [],
      services: servicesRes.data.data.items || [],
      ingresses: ingressesRes.data.data.items || []
    }
    detailStatusError.value = ''
    detailStatusCheckedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })

    // 更新暂停状态
    isWorkloadPaused.value = !!workloadObj.spec?.paused

    // 如果是 CronJob，加载 CronJob 配置
    if (workload.type === 'CronJob' && workloadObj.spec) {
      cronJobConfig.value = {
        schedule: workloadObj.spec.schedule || '0 * * * *',
        concurrencyPolicy: workloadObj.spec.concurrencyPolicy || 'Allow',
        timeZone: workloadObj.spec.timeZone || '',
        successfulJobsHistoryLimit: workloadObj.spec.successfulJobsHistoryLimit || 3,
        failedJobsHistoryLimit: workloadObj.spec.failedJobsHistoryLimit || 1,
        startingDeadlineSeconds: workloadObj.spec.startingDeadlineSeconds || null,
        suspend: workloadObj.spec.suspend || false,
      }

      // 加载 CronJob 的 Job 配置
      const jobSpec = workloadObj.spec.jobTemplate?.spec
      if (jobSpec) {
        jobConfig.value = {
          completions: jobSpec.completions || 1,
          parallelism: jobSpec.parallelism || 1,
          backoffLimit: jobSpec.backoffLimit || 6,
          activeDeadlineSeconds: jobSpec.activeDeadlineSeconds || null,
        }
      }
    }

    // 如果是 Job，加载 Job 配置
    if (workload.type === 'Job' && workloadObj.spec) {
      jobConfig.value = {
        completions: workloadObj.spec.completions || 1,
        parallelism: workloadObj.spec.parallelism || 1,
        backoffLimit: workloadObj.spec.backoffLimit || 6,
        activeDeadlineSeconds: workloadObj.spec.activeDeadlineSeconds || null,
      }
    }

    activeDetailTab.value = 'pods'
    detailDialogVisible.value = true
  } catch (error: any) {
    ElMessage.error(error.response?.data?.message || error.message || '获取工作负载详情失败')
  }
}

// Refresh controller observations without treating submission as rollout completion.
const refreshDetailWorkload = async () => {
  const target = detailData.value
  if (!target || detailStatusLoading.value) return
  detailStatusLoading.value = true
  detailStatusError.value = ''
  try {
    const token = localStorage.getItem('token')
    const options = { params: { clusterId: target.clusterId, type: target.type }, headers: { Authorization: `Bearer ${token}` } }
    const response = await axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${target.namespace}/${target.name}`, options)
    if (detailData.value !== target) return
    const workload = response.data.data.items?.[0]
    if (!workload) throw new Error('工作负载状态为空')
    if (workload.metadata?.uid !== target.workload?.metadata?.uid) {
      detailStatusError.value = '工作负载已删除或重建，请关闭后重新打开详情。'
      target.replicaSets = []
      return
    }
    target.workload = workload
    isWorkloadPaused.value = !!workload.spec?.paused
    detailStatusCheckedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
    if (target.type === 'Deployment') {
      try {
        const history = await axios.get(`/api/v1/plugins/kubernetes/resources/workloads/${target.namespace}/${target.name}/replicasets`, options)
        if (detailData.value !== target) return
        target.replicaSets = history.data.data.items || []
        target.revisionHistoryError = ''
      } catch (error: any) {
        target.replicaSets = []
        target.revisionHistoryError = error.response?.data?.message || '历史版本读取失败'
      }
    }
  } catch (error: any) {
    if (detailData.value === target) detailStatusError.value = '状态刷新失败，之前的数据可能已过期：' + (error.response?.data?.message || error.message)
  } finally {
    detailStatusLoading.value = false
  }
}

// 格式化年龄显示（短格式）
const formatAgeShort = (timestamp: string) => {
  if (!timestamp) return '-'
  const now = new Date()
  const created = new Date(timestamp)
  const diff = now.getTime() - created.getTime()
  const days = Math.floor(diff / (1000 * 60 * 60 * 24))
  const hours = Math.floor((diff % (1000 * 60 * 60 * 24)) / (1000 * 60 * 60))
  const minutes = Math.floor((diff % (1000 * 60 * 60)) / (1000 * 60))

  if (days > 0) {
    return `${days}d${hours}h`
  } else if (hours > 0) {
    return `${hours}h${minutes}m`
  } else {
    return `${minutes}m`
  }
}

// 获取Pod的就绪容器数
const getReadyContainers = (pod: any) => {
  if (!pod.status?.containerStatuses) return '0'
  const ready = pod.status.containerStatuses.filter((cs: any) => cs.ready).length
  return ready
}

// 获取Pod的重启次数
const getRestartCount = (pod: any) => {
  if (!pod.status?.containerStatuses) return 0
  return pod.status.containerStatuses.reduce((sum: number, cs: any) => sum + (cs.restartCount || 0), 0)
}

// 获取Pod状态对应的标签类型
const getPodStatusType = (status: string) => {
  const statusMap: Record<string, string> = {
    'Running': 'success',
    'Pending': 'warning',
    'Failed': 'danger',
    'Succeeded': 'info',
    'Unknown': 'info'
  }
  return statusMap[status] || 'info'
}

// 清理状态文本，去除多余的标点符号
const getPodStatusText = (status: string | undefined) => {
  if (!status) return '-'
  // 去除所有结尾的标点符号（包括中文和英文）
  let cleaned = status.trim()
  // 持续去除结尾的标点符号，直到没有为止
  while (cleaned && /[.,，。、;；:：！!？?]/.test(cleaned.slice(-1))) {
    cleaned = cleaned.slice(0, -1)
  }
  return cleaned || '-'
}

// 计算资源年龄
const calculateAge = (creationTimestamp: string | undefined) => {
  if (!creationTimestamp) return '-'
  const now = new Date()
  const created = new Date(creationTimestamp)
  const diff = now.getTime() - created.getTime()

  const seconds = Math.floor(diff / 1000)
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)

  if (days > 0) {
    return `${days}天`
  } else if (hours > 0) {
    return `${hours}小时`
  } else if (minutes > 0) {
    return `${minutes}分钟`
  } else {
    return `${seconds}秒`
  }
}

// 获取Service类型颜色
const getServiceTypeColor = (type: string | undefined) => {
  const colorMap: Record<string, string> = {
    'ClusterIP': 'info',
    'NodePort': 'success',
    'LoadBalancer': 'warning',
    'ExternalName': 'danger'
  }
  return colorMap[type || ''] || 'info'
}

// 获取Ingress域名列表（computed）
const ingressHosts = computed(() => {
  if (!detailData.value?.ingresses || !Array.isArray(detailData.value.ingresses)) {
    return []
  }

  const hostMap: Record<string, string[]> = {}

  detailData.value.ingresses.forEach((ingress: any) => {
    if (ingress.spec?.rules) {
      ingress.spec.rules.forEach((rule: any) => {
        if (rule.host) {
          if (!hostMap[rule.host]) {
            hostMap[rule.host] = []
          }
          hostMap[rule.host].push(ingress.metadata?.name || '')
        }
      })
    }
  })

  return Object.keys(hostMap).map(host => ({
    host,
    names: hostMap[host]
  }))
})

// 获取Ingress路由规则列表（computed）
const ingressRules = computed(() => {
  if (!detailData.value?.ingresses || !Array.isArray(detailData.value.ingresses)) {
    return []
  }

  const rules: any[] = []

  detailData.value.ingresses.forEach((ingress: any) => {
    const ingressName = ingress.metadata?.name || ''

    if (ingress.spec?.rules) {
      ingress.spec.rules.forEach((rule: any) => {
        const host = rule.host || '-'

        if (rule.http?.paths) {
          rule.http.paths.forEach((path: any) => {
            rules.push({
              ingressName,
              host,
              path: path.path || '/',
              pathType: path.pathType || 'Prefix',
              serviceName: path.backend?.service?.name || '-',
              servicePort: path.backend?.service?.port?.number || path.backend?.service?.port?.name || '-'
            })
          })
        }
      })
    }
  })

  return rules
})

// 排序后的 ReplicaSet 列表（computed）
const sortedReplicaSets = computed(() => {
  if (!detailData.value?.replicaSets || !Array.isArray(detailData.value.replicaSets)) {
    return []
  }

  // 复制数组并排序
  return [...detailData.value.replicaSets].sort((a: any, b: any) => {
    const revisionA = getReplicaSetRevision(a)
    const revisionB = getReplicaSetRevision(b)

    // 如果都是数字，按数字降序排序（最新版本在前）
    const numA = parseInt(revisionA)
    const numB = parseInt(revisionB)

    if (!isNaN(numA) && !isNaN(numB)) {
      return numB - numA
    }

    // 如果不是数字，按字符串降序排序
    return revisionB.localeCompare(revisionA)
  })
})

// 工作负载类型（computed）
const workloadType = computed(() => {
  if (!detailData.value?.type) return '-'
  const typeMap: Record<string, string> = {
    'Deployment': 'Deployment',
    'StatefulSet': 'StatefulSet',
    'DaemonSet': 'DaemonSet',
    'ReplicaSet': 'ReplicaSet'
  }
  return typeMap[detailData.value.type] || detailData.value.type
})

// 处理暂停状态变化
const handlePauseChange = async (value: boolean) => {
  if (!requirePermission(canWorkload('update', detailData.value))) return
  if (!detailData.value?.workload) return

  pauseLoading.value = true
  try {
    const token = localStorage.getItem('token')
    const clusterId = selectedClusterId.value
    const namespace = detailData.value.namespace
    const name = detailData.value.name
    const type = detailData.value.type

    // 调用后端API更新暂停状态
    await axios.post(
      `/api/v1/plugins/kubernetes/workloads/pause`,
      {
        clusterId,
        namespace,
        name,
        type,
        paused: value
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    ElMessage.success(value ? '工作负载已暂停' : '工作负载已恢复运行')

    // 保存当前标签页
    const currentTab = activeDetailTab.value

    // 刷新详情
    await handleShowDetail({
      namespace,
      name,
      type
    } as Workload)

    // 恢复标签页
    activeDetailTab.value = currentTab
  } catch (error: any) {
    ElMessage.error('更新暂停状态失败: ' + (error.response?.data?.message || error.message))
    // 恢复开关状态
    isWorkloadPaused.value = !value
  } finally {
    pauseLoading.value = false
  }
}

// 获取 ReplicaSet 版本号
const getReplicaSetRevision = (replicaSet: any) => {
  const annotations = replicaSet.metadata?.annotations || {}
  const revision = annotations['deployment.kubernetes.io/revision']
  return revision || '-'
}

// 获取 ReplicaSet 镜像列表
const getReplicaSetImages = (replicaSet: any) => {
  const containers = replicaSet.spec?.template?.spec?.containers || []
  return containers.map((c: any) => {
    const image = c.image || ''
    // 只保留镜像名和tag，去掉registry部分
    const parts = image.split('/')
    const nameAndTag = parts[parts.length - 1]
    return nameAndTag
  })
}

// 获取 ReplicaSet 状态类型
const getReplicaSetStatusType = (replicaSet: any) => {
  const replicas = replicaSet.spec?.replicas || 0
  const availableReplicas = replicaSet.status?.availableReplicas || 0

  if (replicas === 0) return 'info'
  if (availableReplicas === replicas) return 'success'
  if (availableReplicas > 0) return 'warning'
  return 'danger'
}

// 获取 ReplicaSet 状态文本
const getReplicaSetStatusText = (replicaSet: any) => {
  const replicas = replicaSet.spec?.replicas || 0
  const availableReplicas = replicaSet.status?.availableReplicas || 0

  if (replicas === 0) return '已停止'
  if (availableReplicas === replicas) return '运行中'
  if (availableReplicas > 0) return `${availableReplicas}/${replicas} 就绪`
  return '未就绪'
}

// 判断是否为当前版本的 ReplicaSet
const isCurrentReplicaSet = (replicaSet: any) => {
  return detailData.value?.type === 'Deployment' && isCurrentDeploymentReplicaSet(detailData.value.workload, replicaSet)
}

// 获取状态点图标
const getStatusDotIcon = (statusType: string) => {
  const iconMap: Record<string, any> = {
    'success': CircleCheck,
    'warning': Warning,
    'danger': CircleClose,
    'info': CircleCheck,
    'primary': CircleCheck
  }
  return iconMap[statusType] || CircleCheck
}

// 查看 ReplicaSet YAML
const handleViewReplicaSetYAML = async (replicaSet: any) => {
  try {
    const token = localStorage.getItem('token')
    const clusterId = selectedClusterId.value
    const namespace = replicaSet.metadata?.namespace
    const name = replicaSet.metadata?.name

    // 直接将 ReplicaSet 对象转换为 YAML
    replicaSetYamlContent.value = yaml.dump(replicaSet, {
      lineWidth: -1,
      noRefs: true,
      sortKeys: false
    })

    replicaSetYamlData.value = {
      name,
      namespace
    }
    replicaSetYamlDialogVisible.value = true
  } catch (error: any) {
    ElMessage.error('获取 ReplicaSet YAML 失败')
  }
}

// 复制 ReplicaSet YAML
const handleCopyReplicaSetYAML = async () => {
  try {
    await navigator.clipboard.writeText(replicaSetYamlContent.value)
    ElMessage.success('YAML 已复制到剪贴板')
  } catch (error: any) {
    ElMessage.error('复制失败')
  }
}

// 回滚到指定版本
const handleRollback = async (replicaSet: any) => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('patch', detailData.value))) return
  const target = detailData.value
  if (!target || target.type !== 'Deployment' || rollbackLoading.value) return
  const revision = getReplicaSetRevision(replicaSet)
  const uid = target.workload?.metadata?.uid
  const resourceVersion = target.workload?.metadata?.resourceVersion
  if (!uid || !resourceVersion || !/^[1-9]\d*$/.test(revision)) {
    ElMessage.warning('缺少有效版本或资源身份，请刷新详情后重试')
    return
  }
  rollbackLoading.value = true
  try {
    await ElMessageBox.confirm(
      `确定提交 ${target.namespace}/${target.name} 到版本 #${revision} 的回滚吗？这会更新 Deployment 模板，提交后需要确认副本就绪状态。`,
      '回滚确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canWorkload('patch', target))) return
    const resource = { clusterId: target.clusterId, apiGroup: 'apps', version: 'v1', resource: 'deployments', kind: 'Deployment', namespace: target.namespace, name: target.name, uid, resourceVersion }
    const signature = JSON.stringify({ resource, revision })
    if (rollbackAttempt.signature !== signature) rollbackAttempt = { signature, key: newOperationKey() }
    const operation = await submitResourceAction(target.clusterId, { action: 'deployment-rollback', target: resource, parameters: { revision }, idempotencyKey: rollbackAttempt.key })
    rollbackAttempt = { signature: '', key: '' }
    currentOperationId.value = operation.id; operationDrawerVisible.value = true
    ElMessage.success('回滚任务已提交，将持续确认目标副本的更新和就绪结果')
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') {
      ElMessage.error('回滚提交失败: ' + (error.response?.data?.message || error.message))
    }
  } finally {
    rollbackLoading.value = false
  }
}

// 获取运行时信息
const getRuntimeInfo = () => {
  if (!detailData.value?.workload || !detailData.value?.pods) {
    return []
  }

  const workload = detailData.value.workload
  const pods = detailData.value.pods
  const now = new Date()

  const info: any[] = []

  // Pod 状态
  const runningPods = pods.filter((p: any) => p.status?.phase === 'Running')
  const readyPods = pods.filter((p: any) => p.status?.conditions?.some((condition: any) => condition.type === 'Ready' && condition.status === 'True'))
  const pendingPods = pods.filter((p: any) => p.status?.phase === 'Pending')
  const failedPods = pods.filter((p: any) => p.status?.phase === 'Failed')

  info.push({
    category: 'Pod 状态',
    icon: 'Box',
    iconClass: 'icon-pod',
    status: pods.length === 0 ? '暂无 Pod' : readyPods.length === pods.length ? '全部就绪' : '存在未就绪 Pod',
    statusIcon: pods.length > 0 && readyPods.length === pods.length ? 'CircleCheck' : 'Warning',
    statusType: pods.length > 0 && readyPods.length === pods.length ? 'success' : 'warning',
    isLoading: false,
    message: `总计 ${pods.length} 个 Pod：运行中 ${runningPods.length} 个，就绪 ${readyPods.length} 个，等待中 ${pendingPods.length} 个，失败 ${failedPods.length} 个。Pod 列表为打开详情时的快照。`,
    lastUpdate: calculateAge(workload.metadata?.creationTimestamp)
  })

  // Controller conditions are not a boolean "updating" flag: a completed
  // Deployment retains Progressing=True, while a deadline failure is False.
  const rollout = getWorkloadRolloutStatus(detailData.value.type, workload)
  const progressingCondition = workload.status?.conditions?.find((c: any) => c.type === 'Progressing')
  info.push({
    category: '发布状态',
    icon: 'Refresh',
    iconClass: 'icon-update',
    status: detailStatusError.value ? '状态待确认' : rollout.label,
    statusIcon: rollout.tone === 'success' ? 'CircleCheck' : rollout.tone === 'error' ? 'CircleClose' : 'Clock',
    statusType: detailStatusError.value ? 'warning' : rollout.tone === 'error' ? 'danger' : rollout.tone,
    isLoading: false,
    message: detailStatusError.value || rollout.message,
    lastUpdate: calculateAge(progressingCondition?.lastTransitionTime)
  })

  // 暂停状态
  const isPaused = workload.spec?.paused

  if (isPaused !== undefined) {
    info.push({
      category: '暂停状态',
      icon: 'VideoPause',
      iconClass: 'icon-paused',
      status: isPaused ? '已暂停' : '运行中',
      statusIcon: isPaused ? 'VideoPause' : 'VideoPlay',
      statusType: isPaused ? 'info' : 'success',
      isLoading: false,
      message: isPaused ? '模板更新已暂停，已有副本仍由控制器维护' : '模板更新未暂停，实际结果请查看发布状态',
      lastUpdate: '-'
    })
  }

  // 碰撞状态
  const collisionCount = workload.status?.collisionCount || 0

  if (collisionCount > 0) {
    info.push({
      category: '冲突计数',
      icon: 'Warning',
      iconClass: 'icon-collision',
      status: '有冲突',
      statusIcon: 'Warning',
      statusType: 'warning',
      isLoading: false,
      message: `检测到 ${collisionCount} 次更新冲突，可能有并发更新问题`,
      lastUpdate: calculateAge(workload.metadata?.creationTimestamp)
    })
  }

  // 观察者状态
  if (workload.status?.observedGeneration) {
    const observedGeneration = workload.status.observedGeneration
    const generation = workload.metadata?.generation || 0

    info.push({
      category: '观察者',
      icon: 'View',
      iconClass: 'icon-observer',
      status: observedGeneration === generation ? '同步' : '滞后',
      statusIcon: observedGeneration === generation ? 'CircleCheck' : 'Clock',
      statusType: observedGeneration === generation ? 'success' : 'warning',
      isLoading: false,
      message: `当前代数 ${generation}，已观察到代数 ${observedGeneration}${observedGeneration < generation ? '，控制器正在处理最新配置' : ''}`,
      lastUpdate: calculateAge(workload.metadata?.creationTimestamp)
    })
  }

  return info
}

// 获取容器镜像列表（返回数组）
const getContainerImageList = (workload: any) => {
  if (!workload?.spec?.template?.spec?.containers) return []
  return workload.spec.template.spec.containers.map((c: any) => c.image).filter((img: string) => img)
}

// 获取容器镜像列表（逗号分隔）
const getContainerImages = (workload: any) => {
  const images = getContainerImageList(workload)
  return images.length > 0 ? images.join(', ') : '-'
}

// 获取 Pod CPU 使用率
// Pod metrics 数据
const podMetricsData = ref<Record<string, { cpu: number | null; memory: number | null; cpuStr: string; memoryStr: string; metricsStatus?: ResourceMetricsStatus }>>({})
const getPodCPU = (pod: any) => formatMilliCPU(podMetricsData.value[`${pod.metadata?.namespace}/${pod.metadata?.name}`]?.cpu)
const getPodMemory = (pod: any) => formatBytes(podMetricsData.value[`${pod.metadata?.namespace}/${pod.metadata?.name}`]?.memory)

const getPodMetricStatus = (pod: any) => podMetricsData.value[`${pod.metadata?.namespace}/${pod.metadata?.name}`]?.metricsStatus
const getPodMetricTooltip = (pod: any) => {
  const status = getPodMetricStatus(pod)
  return `${sampleStatusLabel(status)} · 采样于 ${formatDateTime(status?.sampledAt)}${status?.message ? ` · ${status.message}` : ''} · 指标范围：Metrics API 返回的全部容器合计`
}

// 处理 Pod 操作
const handlePodAction = (command: any, pod: any) => {
  const { action, container, pod: podName } = command
  const namespace = pod.metadata?.namespace

  if (action === 'terminal') {
    handleOpenTerminal(podName, container, namespace, pod, true)
  } else if (action === 'logs') {
    handleOpenLogs(podName, container, namespace)
  } else if (action === 'queryLogs') {
    openContainerLogQuery(pod, container)
  } else if (action === 'monitor') {
    openPodMonitor(pod)
  }
}

const selectTerminalContainerRow = (row: TerminalContainerOption) => {
  selectedContainerName.value = row.name
}

// 打开终端
const handleOpenTerminal = async (podName: string, containerName: string, namespace: string, podDetail?: any, rememberManualSelection = false, initialCommand = '') => {
  if (!requirePermission(canPodAction('exec', { name: podName, namespace }))) return
  if (podDetail) {
    await openTerminalForPod(podDetail, containerName, rememberManualSelection, initialCommand)
    return
  }

  let pod: any = null
  try {
    pod = await fetchPodDetail(podName, namespace)
  } catch (error: any) {
    // 兼容历史路径：如果详情接口失败，仍按显式容器尝试连接。
  }

  if (pod) {
    await openTerminalForPod(pod, containerName, rememberManualSelection, initialCommand)
    return
  }

  await startTerminalSession(podName, containerName, namespace, null, false, initialCommand)
}

const startTerminalSession = async (podName: string, containerName: string, namespace: string, podDetail?: any, rememberManualSelection = false, initialCommand = '') => {
  if (!requirePermission(canPodAction('exec', { name: podName, namespace }))) return
  if (!containerName) {
    ElMessage.warning('请选择要进入的容器')
    return
  }
  const wasOpen = terminalDialogVisible.value
  loadPreferredTerminalShell()
  if (podDetail) {
    terminalPodDetail.value = podDetail
    terminalContainerOptions.value = buildTerminalContainerOptions(podDetail).map(option => ({
      ...option,
      recommended: option.name === containerName || option.recommended
    }))
    if (rememberManualSelection) {
      rememberTerminalContainer(podDetail, containerName)
    }
  }
  terminalData.value = {
    pod: podName,
    container: containerName,
    namespace
  }
  terminalInitialCommand.value = initialCommand
  selectedContainerName.value = containerName
  terminalConnected.value = false
  terminalStatus.value = 'connecting'
  terminalDialogVisible.value = true
  // 不在这里初始化终端，而是在对话框完全打开后通过 @opened 事件初始化
  if (wasOpen) {
    const preservedInitialCommand = terminalInitialCommand.value
    disposeTerminalConnection(false)
    terminalInitialCommand.value = preservedInitialCommand
    await nextTick()
    await initTerminal()
  }
}

// 对话框完全打开后的回调
const handleDialogOpened = async () => {
  await nextTick()
  if (terminal) {
    fitTerminalToContainer()
    terminal.focus?.()
    return
  }
  await initTerminal()
}

const fitTerminalToContainer = () => {
  if (!terminalDialogVisible.value || !terminalFitAddon) return
  try {
    terminalFitAddon.fit()
    sendTerminalResize()
  } catch {
    // xterm 在弹窗动画或隐藏状态下可能无法计算尺寸，忽略本次 fit。
  }
}

const sendTerminalResize = () => {
  if (!terminal || !terminalWebSocket || terminalWebSocket.readyState !== WebSocket.OPEN) return
  const cols = Number(terminal.cols || 0)
  const rows = Number(terminal.rows || 0)
  if (!cols || !rows) return
  terminalWebSocket.send(JSON.stringify({
    type: 'resize',
    cols,
    rows
  }))
}

const sendTerminalInput = (data: string) => {
  if (terminalWebSocket && terminalWebSocket.readyState === WebSocket.OPEN) {
    terminalWebSocket.send(data)
  }
}

const getTerminalInputRisk = (data: string) => {
  const normalized = data.replace(/\r/g, '\n')
  const lines = normalized.split('\n').filter(line => line.trim())
  const dangerousPatterns = [
    { label: '删除根目录或大范围文件', pattern: /\brm\s+(-[a-zA-Z]*[rf][a-zA-Z]*|-rf|-fr)\s+(\/|\*)/i },
    { label: '格式化磁盘', pattern: /\bmkfs(\.\w+)?\b/i },
    { label: '直接写磁盘', pattern: /\bdd\s+.*\bof=\/dev\//i },
    { label: '重启或关闭系统', pattern: /\b(reboot|shutdown|poweroff|halt)\b/i },
    { label: '删除 Kubernetes 资源', pattern: /\bkubectl\s+delete\b/i },
    { label: '卸载 Helm Release', pattern: /\bhelm\s+uninstall\b/i },
    { label: '清空防火墙规则', pattern: /\biptables\s+-F\b/i },
    { label: '递归放开根目录权限', pattern: /\bchmod\s+-R\s+777\s+\//i }
  ]
  const dangerous = dangerousPatterns.find(item => item.pattern.test(normalized))
  return {
    multiLine: lines.length > 1,
    largePaste: data.length > 2000,
    dangerousLabel: dangerous?.label || ''
  }
}

const handleTerminalInput = async (data: string) => {
  if (!data) return
  const risk = getTerminalInputRisk(data)
  if (!risk.multiLine && !risk.largePaste && !risk.dangerousLabel) {
    sendTerminalInput(data)
    return
  }

  if (terminalInputConfirming) {
    terminal?.writeln('\r\n\x1b[33m已有待确认输入，请先处理确认弹窗。\x1b[0m')
    return
  }

  terminalInputConfirming = true
  const riskText = [
    risk.multiLine ? '多行粘贴' : '',
    risk.largePaste ? '大段粘贴' : '',
    risk.dangerousLabel ? `疑似高危命令：${risk.dangerousLabel}` : ''
  ].filter(Boolean).join('，')

  try {
    await ElMessageBox.confirm(
      `检测到 ${riskText}。确认发送到当前容器终端吗？`,
      '终端输入确认',
      {
        confirmButtonText: '确认发送',
        cancelButtonText: '取消',
        type: risk.dangerousLabel ? 'error' : 'warning'
      }
    )
    sendTerminalInput(data)
  } catch {
    terminal?.writeln('\r\n\x1b[33m已取消本次终端输入。\x1b[0m')
  } finally {
    terminalInputConfirming = false
  }
}

const disposeTerminalConnection = (resetStatus = true) => {
  terminalConnectionId += 1
  if (terminalDataDisposable) {
    terminalDataDisposable.dispose()
    terminalDataDisposable = null
  }
  if (terminalResizeDisposable) {
    terminalResizeDisposable.dispose()
    terminalResizeDisposable = null
  }
  if (terminalWebSocket) {
    terminalWebSocket.onopen = null
    terminalWebSocket.onmessage = null
    terminalWebSocket.onerror = null
    terminalWebSocket.onclose = null
    if (terminalWebSocket.readyState === WebSocket.OPEN || terminalWebSocket.readyState === WebSocket.CONNECTING) {
      terminalWebSocket.close()
    }
    terminalWebSocket = null
  }
  if (terminal) {
    terminal.dispose()
    terminal = null
  }
  terminalFitAddon = null
  terminalConnected.value = false
  terminalBusy.value = false
  terminalInputConfirming = false
  terminalInitialCommand.value = ''
  if (resetStatus) {
    terminalStatus.value = 'disconnected'
  }
}

const updateTerminalStatusFromError = (message: string) => {
  const normalized = message.toLowerCase()
  if (normalized.includes('forbidden') || normalized.includes('unauthorized') || normalized.includes('permission')) {
    terminalStatus.value = 'forbidden'
  } else if (normalized.includes('shell') && (normalized.includes('not found') || normalized.includes('no supported shell') || normalized.includes('不可用'))) {
    terminalStatus.value = 'shell_not_found'
  } else if (normalized.includes('container') && (normalized.includes('not found') || normalized.includes('不存在'))) {
    terminalStatus.value = 'container_not_found'
  } else if (normalized.includes('pod') && (normalized.includes('deleted') || normalized.includes('已删除'))) {
    terminalStatus.value = 'pod_deleted'
  } else if (normalized.includes('pod') && (normalized.includes('not found') || normalized.includes('不存在') || normalized.includes('not running') || normalized.includes('不可 exec') || normalized.includes('不可用'))) {
    terminalStatus.value = 'pod_not_running'
  } else {
    terminalStatus.value = 'failed'
  }
}

// 初始化终端
const initTerminal = async () => {
  terminalBusy.value = true
  if (terminalStatus.value !== 'reconnecting') {
    terminalStatus.value = 'connecting'
  }

  // 等待 DOM 元素准备好，最多重试 10 次
  let retries = 0
  while (!terminalWrapper.value && retries < 10) {
    await new Promise(resolve => setTimeout(resolve, 100))
    retries++
  }

  if (!terminalWrapper.value) {
    terminalBusy.value = false
    terminalStatus.value = 'failed'
    return
  }

  // 清空容器
  terminalWrapper.value.innerHTML = ''

  // 创建终端实例
  terminal = new Terminal({
    cursorBlink: true,
    fontSize: 15,
    fontFamily: '"JetBrains Mono", Menlo, Monaco, "Courier New", monospace',
    lineHeight: 1.35,
    theme: {
      background: '#ffffff',
      foreground: '#111827',
      cursor: '#111827',
      selectionBackground: '#dbeafe',
      black: '#111827',
      red: '#dc2626',
      green: '#16a34a',
      yellow: '#ca8a04',
      blue: '#2563eb',
      magenta: '#9333ea',
      cyan: '#0891b2',
      white: '#f8fafc',
      brightBlack: '#64748b',
      brightRed: '#ef4444',
      brightGreen: '#22c55e',
      brightYellow: '#f59e0b',
      brightBlue: '#3b82f6',
      brightMagenta: '#a855f7',
      brightCyan: '#06b6d4',
      brightWhite: '#ffffff'
    }
  })

  // 加载插件
  terminalFitAddon = new FitAddon()
  const webLinksAddon = new WebLinksAddon()
  terminal.loadAddon(terminalFitAddon)
  terminal.loadAddon(webLinksAddon)

  // 打开终端
  terminal.open(terminalWrapper.value)
  fitTerminalToContainer()
  terminal.focus?.()
  terminalResizeDisposable = terminal.onResize(() => {
    sendTerminalResize()
  })
  setTimeout(() => {
    fitTerminalToContainer()
    terminal?.focus?.()
  }, 120)

  // 欢迎信息
  terminal.writeln('\x1b[1;32m正在连接到容器...\x1b[0m')

  // 获取token
  const token = localStorage.getItem('token')
  const clusterId = selectedClusterId.value

  // 构建WebSocket URL - 在开发环境直接连接后端，生产环境使用当前域名
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const host = window.location.hostname
  // 开发环境直接连接9876端口，生产环境使用当前端口
  const isDev = import.meta.env.DEV
  const port = isDev ? '9876' : (window.location.port || (window.location.protocol === 'https:' ? '443' : '9876'))
  const params = {
    clusterId: String(clusterId || ''),
    namespace: terminalData.value.namespace,
    podName: terminalData.value.pod,
    container: terminalData.value.container,
    shell: terminalShell.value,
    cols: String(terminal?.cols || 120),
    rows: String(terminal?.rows || 30)
  }

  try {
    // 建立WebSocket连接
    const connectionId = ++terminalConnectionId
    const connection = buildPodTerminalConnection(`${protocol}//${host}:${port}/api/v1/plugins/kubernetes/shell/pods`, params, token || '')
    terminalWebSocket = new WebSocket(connection.url, connection.protocols)

    terminalWebSocket.onopen = () => {
      if (connectionId !== terminalConnectionId) return
      terminalBusy.value = false
      terminalConnected.value = true
      terminalStatus.value = 'connected'
      terminal.clear()
      terminal.writeln('\x1b[1;32m✓ 已连接到容器 ' + terminalData.value.container + ' / shell ' + terminalShell.value + '\x1b[0m')
      terminal.writeln('')
      fitTerminalToContainer()
      sendTerminalResize()
      if (terminalInitialCommand.value) {
        terminalWebSocket?.send(terminalInitialCommand.value)
        terminalInitialCommand.value = ''
      }
      terminal.focus?.()
    }

    terminalWebSocket.onmessage = (event) => {
      if (connectionId !== terminalConnectionId) return
      if (typeof event.data === 'string' && event.data.trim()) {
        const data = event.data
        if (/forbidden|unauthorized|permission|权限不足|container.*not found|pod.*not found|不存在|not running|not supported shell|no supported shell|shell .*not found|不可 exec|不可用/i.test(data)) {
          updateTerminalStatusFromError(data)
          terminalBusy.value = false
        }
      }
      terminal.write(event.data)
    }

    terminalWebSocket.onerror = () => {
      if (connectionId !== terminalConnectionId) return
      terminalBusy.value = false
      terminalConnected.value = false
      terminalStatus.value = 'failed'
      terminal.writeln('\x1b[1;31m✗ 连接错误\x1b[0m')
      terminal.writeln('请检查:')
      terminal.writeln('1. 集群连接是否正常')
      terminal.writeln('2. Pod是否正在运行')
      terminal.writeln('3. 浏览器控制台是否有错误信息')
    }

    terminalWebSocket.onclose = (event) => {
      if (connectionId !== terminalConnectionId) return
      terminalBusy.value = false
      terminalConnected.value = false
      if (terminalStatus.value === 'connecting' || terminalStatus.value === 'reconnecting' || terminalStatus.value === 'connected') {
        terminalStatus.value = event.code === 1008 ? 'forbidden' : 'disconnected'
      }
      // 安全检查：terminal 可能已经被销毁
      if (terminal) {
        try {
          terminal.writeln('\x1b[1;33m连接已关闭\x1b[0m')
        } catch (e) {
        }
      }
    }

    // 处理用户输入
    terminalDataDisposable = terminal.onData((data: string) => {
      void handleTerminalInput(data)
    })

  } catch (error: any) {
    terminalBusy.value = false
    terminalConnected.value = false
    terminalStatus.value = 'failed'
    terminal?.writeln('\x1b[1;31m✗ 连接失败: ' + error.message + '\x1b[0m')
  }
}

// 关闭终端
const handleCloseTerminal = () => {
  disposeTerminalConnection()
  terminalFullscreen.value = false
}

const handleReconnectTerminal = async () => {
  if (!terminalDialogVisible.value || terminalBusy.value) return
  terminalStatus.value = 'reconnecting'
  terminalBusy.value = true
  disposeTerminalConnection(false)
  await nextTick()
  await initTerminal()
}

const handleClearTerminal = () => {
  terminal?.clear?.()
}

const handleSwitchTerminalContainer = async (containerName: string) => {
  if (!containerName || containerName === terminalData.value.container || terminalBusy.value) return
  const option = terminalContainerOptions.value.find(item => item.name === containerName)
  if (!option) {
    ElMessage.error('目标容器不存在')
    return
  }

  try {
    await ElMessageBox.confirm(
      `切换到容器 ${containerName} 会断开当前终端并重新连接，是否继续？`,
      '切换容器',
      {
        confirmButtonText: '切换',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }

  if (terminalPodDetail.value) {
    rememberTerminalContainer(terminalPodDetail.value, containerName)
    terminalContainerOptions.value = terminalContainerOptions.value.map(item => ({
      ...item,
      recommended: item.name === containerName
    }))
  }
  terminalData.value = {
    ...terminalData.value,
    container: containerName
  }
  selectedContainerName.value = containerName
  terminalStatus.value = 'reconnecting'
  terminalBusy.value = true
  disposeTerminalConnection(false)
  await nextTick()
  await initTerminal()
}

const handleSwitchTerminalShell = async (shell: unknown) => {
  const nextShell = normalizeTerminalShell(shell)
  if (nextShell === terminalShell.value || terminalBusy.value) return

  const previousShell = terminalShell.value
  terminalShell.value = nextShell
  rememberTerminalShell(nextShell)

  if (!terminalDialogVisible.value) return

  try {
    await ElMessageBox.confirm(
      `切换到 Shell ${nextShell} 会断开当前终端并重新连接，是否继续？`,
      '切换 Shell',
      {
        confirmButtonText: '切换',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    terminalShell.value = previousShell
    rememberTerminalShell(previousShell)
    return
  }

  terminalStatus.value = 'reconnecting'
  terminalBusy.value = true
  disposeTerminalConnection(false)
  await nextTick()
  await initTerminal()
}

const handleToggleTerminalFullscreen = async () => {
  terminalFullscreen.value = !terminalFullscreen.value
  await nextTick()
  setTimeout(() => {
    fitTerminalToContainer()
    terminal?.focus?.()
  }, 80)
}

const handleOpenTerminalNewWindow = () => {
  if (!terminalData.value.namespace || !terminalData.value.pod || !terminalData.value.container) return
  const query: Record<string, string> = {
    clusterId: String(selectedClusterId.value || ''),
    namespace: terminalData.value.namespace,
    tab: 'pods',
    terminal: 'pod',
    terminalNamespace: terminalData.value.namespace,
    terminalPod: terminalData.value.pod,
    terminalContainer: terminalData.value.container,
    terminalShell: terminalShell.value
  }
  const href = router.resolve({
    path: '/kubernetes/workloads',
    query
  }).href
  window.open(href, '_blank', 'noopener,noreferrer')
}

// 打开日志
const handleOpenLogs = async (podName: string, containerName: string, namespace: string) => {
  if (!requirePermission(canPodAction('logs', { name: podName, namespace }))) return
  logsData.value = {
    pod: podName,
    container: containerName,
    namespace
  }
  logsContent.value = ''
  logsDialogVisible.value = true
  // 不在这里加载日志，等待对话框打开后再加载
}

// 日志对话框打开后的事件处理
const handleLogsDialogOpened = async () => {
  await handleLoadLogs()

  // 启动自动刷新定时器（每3秒刷新一次）
  if (logsRefreshTimer) clearInterval(logsRefreshTimer)
  logsRefreshTimer = window.setInterval(() => {
    handleLoadLogs()
  }, 3000)
}

// 停止日志自动刷新
const stopLogsAutoRefresh = () => {
  if (logsRefreshTimer) {
    clearInterval(logsRefreshTimer)
    logsRefreshTimer = null
  }
}

// 打开文件浏览器
const handleOpenFileBrowser = (podName: string, containerName: string, namespace: string) => {
  if (!requirePermission(canPodAction('exec', { name: podName, namespace }))) return
  if (!selectedClusterId.value) {
    ElMessage.error('请先选择集群')
    return
  }
  selectedFileBrowserPod.value = podName
  selectedFileBrowserNamespace.value = namespace
  selectedFileBrowserContainer.value = containerName
  fileBrowserVisible.value = true
}

const quoteShellPath = (path: string) => {
  const normalized = path || '/'
  return `'${normalized.replace(/'/g, `'\\''`)}'`
}

const handleOpenTerminalFromFileBrowser = async (payload: { path: string; podName: string; namespace: string; containerName: string }) => {
  const targetPath = payload.path || '/'
  const initialCommand = `cd ${quoteShellPath(targetPath)}\n`
  await handleOpenTerminal(
    payload.podName,
    payload.containerName,
    payload.namespace,
    undefined,
    true,
    initialCommand
  )
}

// 加载日志
const handleLoadLogs = async () => {
  if (!canPodAction('logs', { name: logsData.value.pod, namespace: logsData.value.namespace })) {
    stopLogsAutoRefresh(); logsContent.value = ''; logsDialogVisible.value = false; return
  }
  logsLoading.value = true
  try {
    const token = localStorage.getItem('token')
    const clusterId = selectedClusterId.value
    const { pod, container, namespace } = logsData.value

    const response = await axios.get('/api/v1/plugins/kubernetes/resources/pods/logs', {
      params: {
        clusterId,
        namespace,
        podName: pod,
        container,
        tailLines: logsTailLines.value
      },
      headers: { Authorization: `Bearer ${token}` }
    })

    logsContent.value = response.data.data?.logs || ''

    // 自动滚动到底部 - 使用 setTimeout 确保 DOM 完全渲染
    if (logsAutoScroll.value) {
      setTimeout(() => {
        if (logsWrapper.value) {
          logsWrapper.value.scrollTop = logsWrapper.value.scrollHeight
        } else {
        }
      }, 100)
    }
  } catch (error: any) {
    ElMessage.error(`获取日志失败: ${error.response?.data?.message || error.message}`)
  } finally {
    logsLoading.value = false
  }
}

// 刷新日志
const handleRefreshLogs = () => {
  handleLoadLogs()
}

// 下载日志
const handleDownloadLogs = () => {
  const { pod, container } = logsData.value
  const blob = new Blob([logsContent.value], { type: 'text/plain' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `${pod}-${container}-${new Date().getTime()}.log`
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
  ElMessage.success('日志下载成功')
}

// 监听日志内容变化，自动滚动到底部
watch(logsContent, () => {
  if (logsAutoScroll.value && logsWrapper.value) {
    // 使用 setTimeout 确保 DOM 完全渲染
    setTimeout(() => {
      if (logsWrapper.value) {
        logsWrapper.value.scrollTop = logsWrapper.value.scrollHeight
      }
    }, 100)
  }
})

// 监听对话框关闭，停止自动刷新
watch(logsDialogVisible, (newVal) => {
  if (!newVal) {
    stopLogsAutoRefresh()
  }
})

watch(fileTargetSelectVisible, (visible) => {
  if (!visible) {
    fileTargetCapabilitySeq += 1
  }
})

// 监听编辑对话框打开和命名空间变化，加载存储资源
watch(
  () => [editDialogVisible.value, editWorkloadData.value?.namespace],
  ([visible, namespace]) => {
    if (visible && namespace) {
      loadConfigMaps()
      loadSecrets()
      loadPVCs()
    }
  },
  { deep: true }
)

watch(
  () => [route.query.clusterId, route.query.namespace, route.query.tab, route.query.name, route.query.uid, route.query.open],
  async () => {
    if (!clusterList.value.length) return

    let shouldReloadNamespaces = false
    let shouldReloadWorkloads = false

    const routeClusterId = getRouteClusterId()
    if (routeClusterId && routeClusterId !== selectedClusterId.value && clusterList.value.some(c => c.id === routeClusterId)) {
      selectedClusterId.value = routeClusterId
      shouldReloadNamespaces = true
      shouldReloadWorkloads = true
    }

    const namespace = getRouteNamespace()
    if (namespace !== selectedNamespace.value) {
      selectedNamespace.value = namespace
      shouldReloadWorkloads = true
    }

    const workloadType = getRouteWorkloadType()
    if (workloadType && workloadType !== selectedType.value) {
      selectedType.value = workloadType
      shouldReloadWorkloads = true
    }

    if (shouldReloadNamespaces) {
      await loadNamespaces()
    }

    if (shouldReloadWorkloads) {
      currentPage.value = 1
      await loadWorkloads()
    }
    searchName.value = getQueryString(route.query.name)
    await maybeOpenResourceDetailFromRoute()
  }
)

// 获取注解提示内容
const getAnnotationsTooltip = (annotations: Record<string, string>) => {
  return Object.entries(annotations).map(([k, v]) => `${k}: ${v}`).join('\n')
}

// 获取注解文本（只显示一行）
const getAnnotationsText = (annotations: Record<string, string>) => {
  const text = Object.entries(annotations).map(([k, v]) => `${k}: ${v}`).join(', ')
  if (text.length > 80) {
    return text.substring(0, 77) + '...'
  }
  return text
}

// 重启工作负载
const handleRestart = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('update', selectedWorkload.value))) return
  if (!selectedWorkload.value) return

  try {
    await ElMessageBox.confirm(
      `确定要重启工作负载 ${selectedWorkload.value.name} 吗？`,
      '重启确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'black-button'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canWorkload('update', selectedWorkload.value))) return
    const token = localStorage.getItem('token')
    await axios.post(
      `/api/v1/plugins/kubernetes/resources/workloads/${selectedWorkload.value.namespace}/${selectedWorkload.value.name}/restart`,
      {
        clusterId: selectedClusterId.value,
        type: selectedWorkload.value.type
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('工作负载重启成功')
    await loadWorkloads()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`重启失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 扩缩容工作负载
const handleScale = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('update', selectedWorkload.value))) return
  if (!selectedWorkload.value) return

  try {
    const { value } = await ElMessageBox.prompt(
      `请输入 ${selectedWorkload.value.name} 的副本数：`,
      '扩缩容',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        inputValue: selectedWorkload.value.desiredPods?.toString() || '1',
        confirmButtonClass: 'black-button'
      }
    )

    const replicas = parseInt(value)
    if (isNaN(replicas) || replicas < 0) {
      ElMessage.error('请输入有效的副本数')
      return
    }

    if (!contextStillCurrent() || !requirePermission(canWorkload('update', selectedWorkload.value))) return
    const token = localStorage.getItem('token')
    await axios.post(
      `/api/v1/plugins/kubernetes/resources/workloads/${selectedWorkload.value.namespace}/${selectedWorkload.value.name}/scale`,
      {
        clusterId: selectedClusterId.value,
        type: selectedWorkload.value.type,
        replicas
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('扩缩容成功')
    await loadWorkloads()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`扩缩容失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 显示编辑对话框
const handleShowEditDialog = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('patch', selectedWorkload.value))) return
  if (!selectedWorkload.value) return

  editSaving.value = true
  try {
    const token = localStorage.getItem('token')
    const clusterId = selectedClusterId.value
    const workloadType = selectedWorkload.value.type
    const name = selectedWorkload.value.name
    const namespace = selectedWorkload.value.namespace

    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/workloads/${namespace}/${name}/yaml`,
      {
        params: { clusterId, type: workloadType },
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    if (!contextStillCurrent()) return
    // 获取返回的 JSON 数据
    const workloadData = response.data.data?.items
    if (workloadData) {

      // CronJob 的数据路径不同，需要特殊处理
      const isCronJob = workloadType === 'CronJob'
      const templateSpec = isCronJob
        ? workloadData.spec?.jobTemplate?.spec?.template?.spec
        : workloadData.spec?.template?.spec

      // 转换 nodeSelector 为 matchRules 格式
      const nodeSelector = templateSpec?.nodeSelector || {}

      const matchRules = Object.entries(nodeSelector).map(([key, value]) => {
        // 如果值是布尔值 true，则是 Exists 操作符
        if (value === true) {
          return {
            key,
            operator: 'Exists',
            value: ''
          }
        }
        // 否则是 In 操作符
        return {
          key,
          operator: 'In',
          value: String(value)
        }
      })

      // 解析 DNS 配置 - 只有当后端有配置时才设置
      let parsedDnsConfig = undefined
      if (templateSpec?.dnsConfig) {
        parsedDnsConfig = {
          nameservers: templateSpec.dnsConfig.nameservers || [],
          searches: templateSpec.dnsConfig.searches || [],
          options: (templateSpec.dnsConfig.options || []).map((opt: any) => ({
            name: opt.name || '',
            value: opt.value || ''
          }))
        }
      }

      // 转换数据格式以适应组件
      const calculatedSchedulingType = templateSpec?.nodeName ? 'specified' :
                                        (Object.keys(nodeSelector).length > 0 ? 'match' : 'any')

      editWorkloadData.value = {
        name: workloadData.metadata?.name || name,
        namespace: workloadData.metadata?.namespace || namespace,
        type: workloadData.kind || workloadType,
        replicas: workloadData.spec?.replicas || 0,
        labels: objectToKeyValueArray(workloadData.metadata?.labels || {}),
        annotations: objectToKeyValueArray(workloadData.metadata?.annotations || {}),
        nodeSelector: nodeSelector,
        nodeName: templateSpec?.nodeName || '',
        specifiedNode: templateSpec?.nodeName || '',
        schedulingType: calculatedSchedulingType,
        matchRules: matchRules,
        affinity: templateSpec?.affinity || {},
        tolerations: templateSpec?.tolerations || [],
        containers: parseContainers(templateSpec?.containers || []),
        initContainers: parseContainers(templateSpec?.initContainers || []),
        volumes: parseVolumesFromKubernetes(templateSpec?.volumes || []),
        hostNetwork: templateSpec?.hostNetwork,
        dnsPolicy: templateSpec?.dnsPolicy || 'ClusterFirst',
        hostname: templateSpec?.hostname,
        subdomain: templateSpec?.subdomain,
        dnsConfig: parsedDnsConfig,
        priorityClassName: templateSpec?.priorityClassName,
        terminationGracePeriodSeconds: templateSpec?.terminationGracePeriodSeconds || 30,
        // activeDeadlineSeconds 对于 Job/CronJob 应该从 jobTemplate.spec 读取，而不是从 template.spec
        activeDeadlineSeconds: isCronJob
          ? (workloadData.spec?.jobTemplate?.spec?.activeDeadlineSeconds || null)
          : (workloadType === 'Job' ? (workloadData.spec?.activeDeadlineSeconds || null) : templateSpec?.activeDeadlineSeconds),
        serviceAccountName: templateSpec?.serviceAccountName || 'default',
        // 根据工作负载类型设置正确的重启策略默认值
        restartPolicy: templateSpec?.restartPolicy ||
          ((workloadType === 'Job' || workloadType === 'CronJob') ? 'OnFailure' : 'Always')
      }

      // 解析亲和性规则
      affinityRules.value = parseAffinityRules(templateSpec?.affinity || {})
      editingAffinityRule.value = null

      // 解析扩缩容策略
      const strategy = workloadData.spec?.strategy || {}
      const rollingParams = strategy.rollingUpdate || {}
      scalingStrategyData.value = {
        strategyType: strategy.type || 'RollingUpdate',
        maxSurge: rollingParams.maxSurge !== undefined ? rollingParams.maxSurge : '25%',
        maxUnavailable: rollingParams.maxUnavailable !== undefined ? rollingParams.maxUnavailable : '25%',
        minReadySeconds: workloadData.spec?.minReadySeconds ?? 0,
        progressDeadlineSeconds: workloadData.spec?.progressDeadlineSeconds ?? 600,
        revisionHistoryLimit: workloadData.spec?.revisionHistoryLimit ?? 10,
        timeoutSeconds: 600
      }

      // 解析 Job 配置（Job 类型）
      if (workloadType === 'Job' && workloadData.spec) {
        jobConfig.value = {
          completions: workloadData.spec.completions || 1,
          parallelism: workloadData.spec.parallelism || 1,
          backoffLimit: workloadData.spec.backoffLimit || 6,
          activeDeadlineSeconds: workloadData.spec.activeDeadlineSeconds || null,
        }
      }

      // 解析 CronJob 配置（CronJob 类型）
      if (workloadType === 'CronJob' && workloadData.spec) {
        cronJobConfig.value = {
          schedule: workloadData.spec.schedule || '0 * * * *',
          concurrencyPolicy: workloadData.spec.concurrencyPolicy || 'Allow',
          timeZone: workloadData.spec.timeZone || '',
          successfulJobsHistoryLimit: workloadData.spec.successfulJobsHistoryLimit || 3,
          failedJobsHistoryLimit: workloadData.spec.failedJobsHistoryLimit || 1,
          startingDeadlineSeconds: workloadData.spec.startingDeadlineSeconds || null,
          suspend: workloadData.spec.suspend || false,
        }

        // 解析 CronJob 的 Job 配置
        const jobSpec = workloadData.spec.jobTemplate?.spec
        if (jobSpec) {
          jobConfig.value = {
            completions: jobSpec.completions || 1,
            parallelism: jobSpec.parallelism || 1,
            backoffLimit: jobSpec.backoffLimit || 6,
            activeDeadlineSeconds: jobSpec.activeDeadlineSeconds || null,
          }
        }
      }

      // 加载节点列表
      await loadNodes()

      isCreateMode.value = false
      editDialogVisible.value = true
    } else {
      ElMessage.warning('未获取到工作负载数据')
    }
  } catch (error: any) {
    ElMessage.error(`获取工作负载详情失败: ${error.response?.data?.message || error.message}`)
  } finally {
    editSaving.value = false
  }
}

// 将对象转换为键值对数组
const objectToKeyValueArray = (obj: Record<string, any>): { key: string; value: string }[] => {
  return Object.entries(obj).map(([key, value]) => ({
    key,
    value: String(value)
  }))
}

// 解析 Kubernetes Volumes 数据
const parseVolumesFromKubernetes = (volumes: any[]): any[] => {
  if (!volumes || !Array.isArray(volumes)) return []

  return volumes.map(volume => {
    const base = { name: volume.name }

    if (volume.emptyDir) {
      return {
        ...base,
        type: 'emptyDir',
        medium: volume.emptyDir.medium || '',
        sizeLimit: volume.emptyDir.sizeLimit || ''
      }
    }
    if (volume.hostPath) {
      return {
        ...base,
        type: 'hostPath',
        hostPath: {
          path: volume.hostPath.path || '',
          type: volume.hostPath.type || ''
        }
      }
    }
    if (volume.nfs) {
      return {
        ...base,
        type: 'nfs',
        nfs: {
          server: volume.nfs.server || '',
          path: volume.nfs.path || '',
          readOnly: volume.nfs.readOnly || false
        }
      }
    }
    if (volume.persistentVolumeClaim) {
      return {
        ...base,
        type: 'persistentVolumeClaim',
        persistentVolumeClaim: {
          claimName: volume.persistentVolumeClaim.claimName || '',
          readOnly: volume.persistentVolumeClaim.readOnly || false
        }
      }
    }
    if (volume.configMap) {
      return {
        ...base,
        type: 'configMap',
        configMap: {
          name: volume.configMap.name || '',
          defaultMode: volume.configMap.defaultMode,
          items: volume.configMap.items || []
        }
      }
    }
    if (volume.secret) {
      return {
        ...base,
        type: 'secret',
        secret: {
          secretName: volume.secret.secretName || '',
          defaultMode: volume.secret.defaultMode,
          items: volume.secret.items || []
        }
      }
    }

    return { ...base, type: 'unknown' }
  })
}

// 解析亲和性规则
const parseAffinityRules = (affinity: any): any[] => {
  const rules: any[] = []

  if (!affinity) return rules

  // Node Affinity
  if (affinity.nodeAffinity) {
    const nodeAff = affinity.nodeAffinity
    // Required
    if (nodeAff.requiredDuringSchedulingIgnoredDuringExecution) {
      const matchExpressions = nodeAff.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms?.[0]?.matchExpressions || []
      rules.push({
        type: 'nodeAffinity',
        priority: 'Required',
        weight: undefined,
        matchExpressions: matchExpressions.map((exp: any) => ({
          key: exp.key,
          operator: exp.operator,
          valueStr: exp.values?.join(',') || ''
        })),
        matchLabels: []
      })
    }
    // Preferred
    if (nodeAff.preferredDuringSchedulingIgnoredDuringExecution) {
      nodeAff.preferredDuringSchedulingIgnoredDuringExecution.forEach((pref: any) => {
        const matchExpressions = pref.preference.matchExpressions || []
        rules.push({
          type: 'nodeAffinity',
          priority: 'Preferred',
          weight: pref.weight,
          matchExpressions: matchExpressions.map((exp: any) => ({
            key: exp.key,
            operator: exp.operator,
            valueStr: exp.values?.join(',') || ''
          })),
          matchLabels: []
        })
      })
    }
  }

  // Pod Affinity
  if (affinity.podAffinity) {
    const podAff = affinity.podAffinity
    // Required
    if (podAff.requiredDuringSchedulingIgnoredDuringExecution) {
      podAff.requiredDuringSchedulingIgnoredDuringExecution.forEach((rule: any) => {
        rules.push({
          type: 'podAffinity',
          priority: 'Required',
          namespaces: rule.labelSelector?.matchLabels ? Object.keys(rule.labelSelector.matchLabels) : [],
          matchExpressions: rule.labelSelector?.matchExpressions?.map((exp: any) => ({
            key: exp.key,
            operator: exp.operator,
            valueStr: exp.values?.join(',') || ''
          })) || [],
          matchLabels: rule.labelSelector?.matchLabels ? Object.entries(rule.labelSelector.matchLabels).map(([k, v]) => ({ key: k, value: v })) : [],
          weight: undefined
        })
      })
    }
    // Preferred
    if (podAff.preferredDuringSchedulingIgnoredDuringExecution) {
      podAff.preferredDuringSchedulingIgnoredDuringExecution.forEach((pref: any) => {
        rules.push({
          type: 'podAffinity',
          priority: 'Preferred',
          weight: pref.weight,
          namespaces: pref.podAffinityTerm?.labelSelector?.matchLabels ? Object.keys(pref.podAffinityTerm.labelSelector.matchLabels) : [],
          matchExpressions: pref.podAffinityTerm?.labelSelector?.matchExpressions?.map((exp: any) => ({
            key: exp.key,
            operator: exp.operator,
            valueStr: exp.values?.join(',') || ''
          })) || [],
          matchLabels: pref.podAffinityTerm?.labelSelector?.matchLabels ? Object.entries(pref.podAffinityTerm.labelSelector.matchLabels).map(([k, v]) => ({ key: k, value: v })) : [],
        })
      })
    }
  }

  // Pod Anti-Affinity
  if (affinity.podAntiAffinity) {
    const podAntiAff = affinity.podAntiAffinity
    // Required
    if (podAntiAff.requiredDuringSchedulingIgnoredDuringExecution) {
      podAntiAff.requiredDuringSchedulingIgnoredDuringExecution.forEach((rule: any) => {
        rules.push({
          type: 'podAntiAffinity',
          priority: 'Required',
          namespaces: rule.labelSelector?.matchLabels ? Object.keys(rule.labelSelector.matchLabels) : [],
          matchExpressions: rule.labelSelector?.matchExpressions?.map((exp: any) => ({
            key: exp.key,
            operator: exp.operator,
            valueStr: exp.values?.join(',') || ''
          })) || [],
          matchLabels: rule.labelSelector?.matchLabels ? Object.entries(rule.labelSelector.matchLabels).map(([k, v]) => ({ key: k, value: v })) : [],
          weight: undefined
        })
      })
    }
    // Preferred
    if (podAntiAff.preferredDuringSchedulingIgnoredDuringExecution) {
      podAntiAff.preferredDuringSchedulingIgnoredDuringExecution.forEach((pref: any) => {
        rules.push({
          type: 'podAntiAffinity',
          priority: 'Preferred',
          weight: pref.weight,
          namespaces: pref.podAffinityTerm?.labelSelector?.matchLabels ? Object.keys(pref.podAffinityTerm.labelSelector.matchLabels) : [],
          matchExpressions: pref.podAffinityTerm?.labelSelector?.matchExpressions?.map((exp: any) => ({
            key: exp.key,
            operator: exp.operator,
            valueStr: exp.values?.join(',') || ''
          })) || [],
          matchLabels: pref.podAffinityTerm?.labelSelector?.matchLabels ? Object.entries(pref.podAffinityTerm.labelSelector.matchLabels).map(([k, v]) => ({ key: k, value: v })) : [],
        })
      })
    }
  }

  return rules
}

// 添加亲和性规则
const handleStartAddAffinity = (type: 'pod' | 'node') => {
  const isPod = type === 'pod'
  editingAffinityRule.value = {
    type: isPod ? 'podAffinity' : 'nodeAffinity',
    namespaces: [],
    topologyKey: isPod ? 'kubernetes.io/hostname' : undefined,
    priority: 'Required',
    weight: 50,
    matchExpressions: [],
    matchLabels: []
  }

  // 滚动到配置区域
  nextTick(() => {
    const configContainer = document.querySelector('.affinity-config-container')
    if (configContainer) {
      configContainer.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }
  })
}

// 取消编辑亲和性
const handleCancelAffinityEdit = () => {
  editingAffinityRule.value = null
}

// 保存亲和性规则
const handleSaveAffinityRule = () => {
  if (!editingAffinityRule.value) return

  // 验证 Pod 亲和性的拓扑键
  if (editingAffinityRule.value.type.includes('pod') && !editingAffinityRule.value.topologyKey) {
    ElMessage.warning('Pod 亲和性必须指定拓扑键')
    return
  }

  // 验证必填字段
  if (editingAffinityRule.value.matchExpressions.length === 0 &&
      editingAffinityRule.value.matchLabels.length === 0) {
    ElMessage.warning('请至少添加一个匹配表达式或标签')
    return
  }

  affinityRules.value.push({ ...editingAffinityRule.value })
  editingAffinityRule.value = null
  ElMessage.success('亲和性规则添加成功')
}

// 添加匹配表达式
const handleAddMatchExpression = () => {
  if (!editingAffinityRule.value) return
  editingAffinityRule.value.matchExpressions.push({
    key: '',
    operator: 'In',
    valueStr: ''
  })
}

// 删除匹配表达式
const handleRemoveMatchExpression = (index: number) => {
  if (!editingAffinityRule.value) return
  editingAffinityRule.value.matchExpressions.splice(index, 1)
}

// 添加匹配标签
const handleAddMatchLabel = () => {
  if (!editingAffinityRule.value) return
  editingAffinityRule.value.matchLabels.push({
    key: '',
    value: ''
  })
}

// 删除匹配标签
const handleRemoveMatchLabel = (index: number) => {
  if (!editingAffinityRule.value) return
  editingAffinityRule.value.matchLabels.splice(index, 1)
}

// 删除亲和性规则
const handleRemoveAffinityRule = (index: number) => {
  affinityRules.value.splice(index, 1)
  ElMessage.success('亲和性规则删除成功')
}

// 添加容忍度
const handleAddToleration = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.tolerations) {
    editWorkloadData.value.tolerations = []
  }
  editWorkloadData.value.tolerations.push({
    key: '',
    operator: 'Equal',
    value: '',
    effect: 'NoSchedule',
    tolerationSeconds: ''
  })
}

// 删除容忍度
const handleRemoveToleration = (index: number) => {
  if (!editWorkloadData.value?.tolerations) return
  editWorkloadData.value.tolerations.splice(index, 1)
}

// DNS 配置处理方法
const handleAddDNSNameserver = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.dnsConfig) {
    editWorkloadData.value.dnsConfig = { nameservers: [], searches: [], options: [] }
  }
  editWorkloadData.value.dnsConfig.nameservers.push('')
}

const handleRemoveDNSNameserver = (index: number) => {
  if (!editWorkloadData.value?.dnsConfig?.nameservers) return
  editWorkloadData.value.dnsConfig.nameservers.splice(index, 1)
}

const handleAddDNSSearch = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.dnsConfig) {
    editWorkloadData.value.dnsConfig = { nameservers: [], searches: [], options: [] }
  }
  editWorkloadData.value.dnsConfig.searches.push('')
}

const handleRemoveDNSSearch = (index: number) => {
  if (!editWorkloadData.value?.dnsConfig?.searches) return
  editWorkloadData.value.dnsConfig.searches.splice(index, 1)
}

const handleAddDNSOption = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.dnsConfig) {
    editWorkloadData.value.dnsConfig = { nameservers: [], searches: [], options: [] }
  }
  editWorkloadData.value.dnsConfig.options.push({ name: '', value: '' })
}

const handleRemoveDNSOption = (index: number) => {
  if (!editWorkloadData.value?.dnsConfig?.options) return
  editWorkloadData.value.dnsConfig.options.splice(index, 1)
}

// 将前端数据转换为 Kubernetes YAML 格式
const convertToKubernetesYaml = (data: any, cluster: string, namespace: string): string => {
  const kindMap: Record<string, string> = {
    'Deployment': 'Deployment',
    'StatefulSet': 'StatefulSet',
    'DaemonSet': 'DaemonSet',
    'Job': 'Job',
    'CronJob': 'CronJob'
  }

  const kind = kindMap[data.type] || data.type
  const apiVersion = data.type === 'CronJob' ? 'batch/v1' : 'apps/v1'

  // 构建 labels
  const labels: Record<string, string> = {}
  if (data.labels) {
    data.labels.forEach((l: any) => {
      if (l.key) labels[l.key] = l.value
    })
  }

  // 构建 annotations
  const annotations: Record<string, string> = {}
  if (data.annotations) {
    data.annotations.forEach((a: any) => {
      if (a.key) annotations[a.key] = a.value
    })
  }

  // 构建 affinity
  const affinity = buildAffinityFromRules(affinityRules.value)

  // 构建 tolerations
  const tolerations = (data.tolerations || []).map((t: any) => {
    const toleration: any = {
      key: t.key,
      operator: t.operator,
      effect: t.effect
    }
    if (t.operator === 'Equal' && t.value) {
      toleration.value = t.value
    }
    if (t.effect === 'NoExecute' && t.tolerationSeconds) {
      toleration.tolerationSeconds = parseInt(t.tolerationSeconds)
    }
    return toleration
  })

  // 构建 volumes
  const volumes = (data.volumes || []).map((v: any) => {
    const volume: any = { name: v.name }
    if (v.type === 'emptyDir') {
      volume.emptyDir = {}
      if (v.medium) volume.emptyDir.medium = v.medium
      if (v.sizeLimit) volume.emptyDir.sizeLimit = v.sizeLimit
    } else if (v.type === 'hostPath' && v.hostPath) {
      volume.hostPath = {
        path: v.hostPath.path,
        type: v.hostPath.type || ''
      }
    } else if (v.type === 'nfs' && v.nfs) {
      volume.nfs = {
        server: v.nfs.server,
        path: v.nfs.path,
        readOnly: v.nfs.readOnly || false
      }
    } else if (v.type === 'configMap' && v.configMap) {
      const configMap: any = { name: v.configMap.name }
      if (v.configMap.defaultMode) configMap.defaultMode = v.configMap.defaultMode
      if (v.configMap.items && v.configMap.items.length > 0) {
        configMap.items = v.configMap.items
      }
      volume.configMap = configMap
    } else if (v.type === 'secret' && v.secret) {
      const secret: any = { secretName: v.secret.secretName }
      if (v.secret.defaultMode) secret.defaultMode = v.secret.defaultMode
      if (v.secret.items && v.secret.items.length > 0) {
        secret.items = v.secret.items
      }
      volume.secret = secret
    } else if (v.type === 'persistentVolumeClaim' && v.persistentVolumeClaim) {
      volume.persistentVolumeClaim = {
        claimName: v.persistentVolumeClaim.claimName,
        readOnly: v.persistentVolumeClaim.readOnly || false
      }
    }
    return volume
  })

  // 构建 containers
  const containers = (data.containers || []).map((c: any) => buildContainer(c, volumes))

  // 构建 initContainers
  const initContainers = (data.initContainers || []).map((c: any) => buildContainer(c, volumes))

  // 构建 pod template spec
  // 根据工作负载类型设置正确的 restartPolicy

  let restartPolicy = 'Always'  // 默认值
  if (data.type === 'Job' || data.type === 'CronJob') {
    // 如果用户明确设置了值，使用用户的值；否则使用默认值 OnFailure
    restartPolicy = (data.restartPolicy && data.restartPolicy !== '') ? data.restartPolicy : 'OnFailure'
  } else if (data.type === 'Pod') {
    restartPolicy = (data.restartPolicy && data.restartPolicy !== '') ? data.restartPolicy : 'Always'
  }
  // Deployment/StatefulSet/DaemonSet 使用 Always

  const podSpec: any = {
    containers,
    restartPolicy,
    dnsPolicy: data.dnsPolicy || 'ClusterFirst',
    serviceAccountName: data.serviceAccountName || 'default',
    terminationGracePeriodSeconds: data.terminationGracePeriodSeconds || 30
  }

  // 添加可选的 Pod 级别字段
  // 注意：对于编辑模式，需要明确发送这些字段来覆盖旧值，即使值是 "假" 值
  // 使用 !== undefined 而不是直接判断真值，以确保 false 和空字符串也能被发送
  if (data.hostNetwork !== undefined) {
    podSpec.hostNetwork = data.hostNetwork
  }
  if (data.hostname !== undefined) {
    // 空字符串需要转换为 null 来删除字段
    podSpec.hostname = data.hostname || null
  }
  if (data.subdomain !== undefined) {
    // 空字符串需要转换为 null 来删除字段
    podSpec.subdomain = data.subdomain || null
  }
  if (data.automountServiceAccountToken !== undefined) {
    podSpec.automountServiceAccountToken = data.automountServiceAccountToken
  }
  if (data.priorityClassName !== undefined) {
    // 空字符串需要转换为 null 来删除字段
    const value = data.priorityClassName || null
    podSpec.priorityClassName = value
  }

  // DNS 配置 - 明确处理删除情况
  // 如果 dnsConfig 存在，检查是否有内容
  if (data.dnsConfig !== undefined) {
    const hasContent = (data.dnsConfig.nameservers?.length > 0 || data.dnsConfig.searches?.length > 0 || data.dnsConfig.options?.length > 0)
    if (hasContent) {
      // 有内容，设置完整的 dnsConfig
      podSpec.dnsConfig = {
        nameservers: data.dnsConfig.nameservers,
        searches: data.dnsConfig.searches,
        options: data.dnsConfig.options
      }
    } else {
      // 没有内容，明确设置为 null 来删除配置
      // 注意：需要检查是否是编辑模式（有原始资源）
      // 对于 StrategicMergePatch，设置为 null 会删除字段
      podSpec.dnsConfig = null
    }
  }

  if (initContainers.length > 0) {
    podSpec.initContainers = initContainers
  }

  if (volumes.length > 0) {
    podSpec.volumes = volumes
  }

  if (affinity && Object.keys(affinity).length > 0) {
    podSpec.affinity = affinity
  }

  // 总是设置 tolerations，包括空数组，以确保删除旧的容忍度
  podSpec.tolerations = tolerations

  // 明确删除 Pod 级别的 securityContext（包括 sysctls 等可能导致问题的配置）
  // 通过设置为 null 来确保删除旧配置
  podSpec.securityContext = null

  // 处理调度类型 - 关键：先完全删除调度相关字段，然后根据类型重新设置
  delete podSpec.nodeName
  delete podSpec.nodeSelector

  if (data.schedulingType === 'specified' && data.specifiedNode) {
    // 指定节点 - 明确设置 nodeName
    podSpec.nodeName = data.specifiedNode
  } else if (data.schedulingType === 'match') {
    // 调度规则匹配 - 构建 nodeSelector
    const nodeSelector: Record<string, any> = {}
    if (data.matchRules && data.matchRules.length > 0) {
      data.matchRules.forEach((rule: any) => {
        if (rule.key) {
          if (rule.operator === 'In' || rule.operator === 'NotIn') {
            if (rule.value) {
              const values = rule.value.split(',').map((v: string) => v.trim()).filter((v: string) => v)
              if (values.length > 0) {
                nodeSelector[rule.key] = values.length === 1 ? values[0] : values
              }
            }
          } else if (rule.operator === 'Exists') {
            nodeSelector[rule.key] = true
          }
        }
      })
    }

    if (Object.keys(nodeSelector).length > 0) {
      podSpec.nodeSelector = nodeSelector
    } else {
    }
  } else {
    // 任意可用节点 - 明确设置为 null 以删除 Kubernetes 中的字段
    podSpec.nodeName = null
    podSpec.nodeSelector = null
  }

  // 构建 Pod template
  const podTemplate = {
    metadata: {
      labels
    },
    spec: podSpec
  }

  // 构建 metadata
  const metadata: any = {
    name: data.name,
    namespace,
    labels
  }

  if (Object.keys(annotations).length > 0) {
    metadata.annotations = annotations
  }

  // 根据类型构建不同的 spec
  let spec: any = {}

  if (data.type === 'Deployment' || data.type === 'StatefulSet') {
    // Deployment 或 StatefulSet spec
    spec = {
      replicas: data.replicas || 1,
      selector: {
        matchLabels: { app: labels.app || data.name }
      },
      template: podTemplate
    }

    // 添加扩缩容策略
    if (data.strategyType) {
      const strategy: any = {
        type: data.strategyType
      }

      if (data.strategyType === 'RollingUpdate') {
        strategy.rollingUpdate = {}
        if (data.maxSurge) strategy.rollingUpdate.maxSurge = data.maxSurge
        if (data.maxUnavailable) strategy.rollingUpdate.maxUnavailable = data.maxUnavailable
      }

      spec.strategy = strategy
    }

    if (data.minReadySeconds) {
      spec.minReadySeconds = data.minReadySeconds
    }

    if (data.progressDeadlineSeconds) {
      spec.progressDeadlineSeconds = data.progressDeadlineSeconds
    }

    if (data.revisionHistoryLimit) {
      spec.revisionHistoryLimit = data.revisionHistoryLimit
    }

    // StatefulSet 没有特殊的spec字段，serviceAccountName 在 podSpec 中
  } else if (data.type === 'DaemonSet') {
    // DaemonSet spec
    spec = {
      selector: {
        matchLabels: { app: labels.app || data.name }
      },
      template: podTemplate
    }
  } else if (data.type === 'Job') {
    // Job spec
    spec = {
      template: podTemplate
    }

    // 添加 Job 配置
    if (jobConfig.value.completions !== undefined) {
      spec.completions = jobConfig.value.completions
    }
    if (jobConfig.value.parallelism !== undefined) {
      spec.parallelism = jobConfig.value.parallelism
    }
    if (jobConfig.value.backoffLimit !== undefined && jobConfig.value.backoffLimit !== null) {
      spec.backoffLimit = jobConfig.value.backoffLimit
    }
    if (jobConfig.value.activeDeadlineSeconds !== undefined && jobConfig.value.activeDeadlineSeconds !== null) {
      spec.activeDeadlineSeconds = jobConfig.value.activeDeadlineSeconds
    }

    // Job 默认不自动清理
    spec.ttlSecondsAfterFinished = null
  } else if (data.type === 'CronJob') {
    // CronJob spec
    const jobSpec: any = {
      template: podTemplate
    }

    // 添加 Job 配置到 jobTemplate
    if (jobConfig.value.completions !== undefined) {
      jobSpec.completions = jobConfig.value.completions
    }
    if (jobConfig.value.parallelism !== undefined) {
      jobSpec.parallelism = jobConfig.value.parallelism
    }
    if (jobConfig.value.backoffLimit !== undefined && jobConfig.value.backoffLimit !== null) {
      jobSpec.backoffLimit = jobConfig.value.backoffLimit
    }
    if (jobConfig.value.activeDeadlineSeconds !== undefined && jobConfig.value.activeDeadlineSeconds !== null) {
      jobSpec.activeDeadlineSeconds = jobConfig.value.activeDeadlineSeconds
    }

    spec = {
      schedule: cronJobConfig.value.schedule,
      concurrencyPolicy: cronJobConfig.value.concurrencyPolicy,
      successfulJobsHistoryLimit: cronJobConfig.value.successfulJobsHistoryLimit,
      failedJobsHistoryLimit: cronJobConfig.value.failedJobsHistoryLimit,
      jobTemplate: {
        spec: jobSpec
      }
    }

    if (cronJobConfig.value.timeZone !== undefined && cronJobConfig.value.timeZone !== '') {
      spec.timeZone = cronJobConfig.value.timeZone
    }
    if (cronJobConfig.value.startingDeadlineSeconds !== undefined && cronJobConfig.value.startingDeadlineSeconds !== null) {
      spec.startingDeadlineSeconds = cronJobConfig.value.startingDeadlineSeconds
    }
    if (cronJobConfig.value.suspend !== undefined) {
      spec.suspend = cronJobConfig.value.suspend
    }
  } else if (data.type === 'Pod') {
    // Pod 直接使用 podTemplate 的 spec
    spec = podSpec
  }

  // 构建完整的资源对象
  const resource: any = {
    apiVersion,
    kind,
    metadata,
    spec
  }

  // 转换为 YAML 字符串
  const yamlStr = yaml.dump(resource, { indent: 2, lineWidth: -1 })

  return yamlStr
}

// 构建容器对象
const buildContainer = (container: any, volumes: any[]): any => {
  const c: any = {
    name: container.name,
    image: container.image,
    imagePullPolicy: container.imagePullPolicy || 'IfNotPresent'
  }

  // command 和 args
  if (container.command && container.command.length > 0) {
    c.command = container.command
  }
  if (container.args && container.args.length > 0) {
    c.args = container.args
  }

  // workingDir
  if (container.workingDir) {
    c.workingDir = container.workingDir
  }

  // ports
  if (container.ports && container.ports.length > 0) {
    c.ports = container.ports.map((p: any) => {
      const port: any = {
        containerPort: p.containerPort,
        protocol: p.protocol || 'TCP'
      }
      if (p.name) port.name = p.name
      if (p.hostPort) port.hostPort = p.hostPort
      if (p.hostIP) port.hostIP = p.hostIP
      return port
    })
  }

  // env
  if (container.env && container.env.length > 0) {
    c.env = container.env.map((e: any) => {
      const env: any = { name: e.name }
      if (e.valueFrom === 'configmap') {
        env.valueFrom = {
          configMapKeyRef: {
            name: e.configmapName,
            key: e.key
          }
        }
      } else if (e.valueFrom === 'secret') {
        env.valueFrom = {
          secretKeyRef: {
            name: e.secretName,
            key: e.key
          }
        }
      } else if (e.valueFrom === 'field') {
        env.valueFrom = {
          fieldRef: {
            fieldPath: e.fieldPath
          }
        }
      } else if (e.valueFrom === 'resource') {
        env.valueFrom = {
          resourceFieldRef: {
            container: container.name,
            resource: e.resourceField,
            divisor: e.divisor || '1'
          }
        }
      } else {
        env.value = e.value
      }
      return env
    })
  }

  // resources
  if (container.resources) {
    const resources: any = {}
    if (container.resources.requests && (container.resources.requests.cpu || container.resources.requests.memory)) {
      resources.requests = {}
      if (container.resources.requests.cpu) resources.requests.cpu = container.resources.requests.cpu
      if (container.resources.requests.memory) resources.requests.memory = container.resources.requests.memory
    }
    if (container.resources.limits && (container.resources.limits.cpu || container.resources.limits.memory)) {
      resources.limits = {}
      if (container.resources.limits.cpu) resources.limits.cpu = container.resources.limits.cpu
      if (container.resources.limits.memory) resources.limits.memory = container.resources.limits.memory
    }
    if (Object.keys(resources).length > 0) {
      c.resources = resources
    }
  }

  // volumeMounts
  if (container.volumeMounts && container.volumeMounts.length > 0) {
    c.volumeMounts = container.volumeMounts.map((vm: any) => {
      const mount: any = {
        name: vm.name,
        mountPath: vm.mountPath
      }
      if (vm.subPath) mount.subPath = vm.subPath
      if (vm.readOnly) mount.readOnly = true
      return mount
    })
  }

  // lifecycle (postStart, preStop)
  if (container.postStart || container.preStop) {
    c.lifecycle = {}
    if (container.postStart) {
      c.lifecycle.postStart = {
        exec: {
          command: container.postStart
        }
      }
    }
    if (container.preStop) {
      c.lifecycle.preStop = {
        exec: {
          command: container.preStop
        }
      }
    }
  }

  // probes
  if (container.livenessProbe) {
    c.livenessProbe = buildProbe(container.livenessProbe)
  }
  if (container.readinessProbe) {
    c.readinessProbe = buildProbe(container.readinessProbe)
  }
  if (container.startupProbe) {
    c.startupProbe = buildProbe(container.startupProbe)
  }

  return c
}

// 构建 probe 对象
const buildProbe = (probe: any): any => {
  if (!probe || !probe.enabled) return null

  const p: any = {
    initialDelaySeconds: probe.initialDelaySeconds || 0,
    timeoutSeconds: probe.timeoutSeconds || 3,
    periodSeconds: probe.periodSeconds || 10,
    successThreshold: probe.successThreshold || 1,
    failureThreshold: probe.failureThreshold || 3
  }

  // 根据类型构建探针
  if (probe.type === 'httpGet') {
    p.httpGet = {
      path: probe.path || '/',
      port: probe.port || 80,
      scheme: probe.scheme || 'HTTP'
    }
    if (probe.httpHeaders && probe.httpHeaders.length > 0) {
      p.httpGet.httpHeaders = probe.httpHeaders
    }
  } else if (probe.type === 'tcpSocket') {
    p.tcpSocket = {
      port: probe.port || 80
    }
  } else if (probe.type === 'exec') {
    if (probe.command && probe.command.length > 0) {
      p.exec = {
        command: probe.command
      }
    }
  } else if (probe.type === 'grpc') {
    p.grpc = {
      port: probe.port || 80,
      service: probe.service || null
    }
  }

  return p
}

// 从亲和性规则构建 Kubernetes affinity 对象
const buildAffinityFromRules = (rules: any[]): any => {

  const affinity: any = {}

  for (const rule of rules) {
    if (rule.type === 'nodeAffinity') {
      if (!affinity.nodeAffinity) {
        affinity.nodeAffinity = {}
      }
      if (rule.priority === 'Required') {
        if (!affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution) {
          affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution = {
            nodeSelectorTerms: []
          }
        }
        const term = buildNodeSelectorTerm(rule)
        affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms.push(term)
      } else {
        if (!affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution) {
          affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution.push({
          weight: rule.weight || 50,
          preference: buildNodeSelectorTerm(rule)
        })
      }
    } else if (rule.type === 'nodeAntiAffinity') {
      if (!affinity.nodeAffinity) {
        affinity.nodeAffinity = {}
      }
      if (rule.priority === 'Required') {
        if (!affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution) {
          affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution = {
            nodeSelectorTerms: []
          }
        }
        const term = buildNodeSelectorTerm(rule)
        affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms.push(term)
      } else {
        if (!affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution) {
          affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution.push({
          weight: rule.weight || 50,
          preference: buildNodeSelectorTerm(rule)
        })
      }
    } else if (rule.type === 'podAffinity') {
      if (!affinity.podAffinity) {
        affinity.podAffinity = {}
      }
      const podAffinityTerm = buildPodAffinityTerm(rule)
      if (!podAffinityTerm) {
        continue
      }
      if (rule.priority === 'Required') {
        if (!affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution) {
          affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution.push(podAffinityTerm)
      } else {
        if (!affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution) {
          affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution.push({
          weight: rule.weight || 50,
          podAffinityTerm
        })
      }
    } else if (rule.type === 'podAntiAffinity') {
      if (!affinity.podAntiAffinity) {
        affinity.podAntiAffinity = {}
      }
      const podAffinityTerm = buildPodAffinityTerm(rule)
      if (!podAffinityTerm) {
        continue
      }
      if (rule.priority === 'Required') {
        if (!affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution) {
          affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution.push(podAffinityTerm)
      } else {
        if (!affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution) {
          affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution = []
        }
        affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution.push({
          weight: rule.weight || 50,
          podAffinityTerm
        })
      }
    }
  }

  // 清理空对象
  if (affinity.nodeAffinity && Object.keys(affinity.nodeAffinity).length === 0) {
    delete affinity.nodeAffinity
  }

  if (affinity.podAffinity && Object.keys(affinity.podAffinity).length === 0) {
    delete affinity.podAffinity
  }

  if (affinity.podAntiAffinity && Object.keys(affinity.podAntiAffinity).length === 0) {
    delete affinity.podAntiAffinity
  }

  if (Object.keys(affinity).length === 0) return undefined
  return affinity
}

// 构建节点选择器条件
const buildNodeSelectorTerm = (rule: any): any => {
  const matchExpressions = (rule.matchExpressions || []).map((exp: any) => {
    const expression: any = {
      key: exp.key,
      operator: exp.operator
    }
    if (exp.operator !== 'Exists' && exp.operator !== 'DoesNotExist') {
      expression.values = exp.valueStr ? exp.valueStr.split(',').filter((v: string) => v) : []
    }
    return expression
  })

  // 添加 matchLabels
  const matchLabels: Record<string, string> = {}
  if (rule.matchLabels) {
    rule.matchLabels.forEach((l: any) => {
      if (l.key && l.value) matchLabels[l.key] = l.value
    })
  }

  const term: any = {}

  // 只有在有内容时才添加 matchExpressions
  if (matchExpressions.length > 0) {
    term.matchExpressions = matchExpressions
  }

  // 只有在有内容时才添加 matchLabels
  if (Object.keys(matchLabels).length > 0) {
    term.matchLabels = matchLabels
  }

  return term
}

// 构建 Pod 亲和性条件
const buildPodAffinityTerm = (rule: any): any => {

  const matchExpressions = (rule.matchExpressions || []).map((exp: any) => {
    const expression: any = {
      key: exp.key,
      operator: exp.operator
    }
    if (exp.operator !== 'Exists' && exp.operator !== 'DoesNotExist') {
      expression.values = exp.valueStr ? exp.valueStr.split(',').filter((v: string) => v) : []
    }
    return expression
  })

  // 添加 matchLabels
  const matchLabels: Record<string, string> = {}
  if (rule.matchLabels) {
    rule.matchLabels.forEach((l: any) => {
      if (l.key && l.value) matchLabels[l.key] = l.value
    })
  }

  const labelSelector: any = {}

  // 只有在有内容时才添加 matchExpressions
  if (matchExpressions.length > 0) {
    labelSelector.matchExpressions = matchExpressions
  }

  // 只有在有内容时才添加 matchLabels
  if (Object.keys(matchLabels).length > 0) {
    labelSelector.matchLabels = matchLabels
  }

  // 如果 labelSelector 为空，返回 null 以表示无效配置
  if (Object.keys(labelSelector).length === 0) {
    return null
  }

  const podAffinityTerm: any = {
    labelSelector,
    topologyKey: rule.topologyKey || 'kubernetes.io/hostname'
  }

  return podAffinityTerm
}

// 保存编辑
const handleSaveEdit = async () => {
  if (!requirePermission(canWorkload(isCreateMode.value ? 'create' : 'patch', editWorkloadData.value))) return
  if (!editWorkloadData.value) return

  // 创建模式下不需要selectedWorkload
  if (!isCreateMode.value && !selectedWorkload.value) return

  editSaving.value = true

  try {
    const clusterName = selectedCluster.value?.name || ''
    const yaml = convertToKubernetesYaml(
      editWorkloadData.value,
      clusterName,
      editWorkloadData.value.namespace || 'default'
    )

    if (isCreateMode.value) {
      // 创建模式：调用创建API
      const token = localStorage.getItem('token')
      await axios.post(
        `/api/v1/plugins/kubernetes/resources/workloads/create`,
        {
          clusterId: selectedClusterId.value,
          yaml: yaml  // 发送YAML字符串，不是JSON对象
        },
        { headers: { Authorization: `Bearer ${token}` } }
      )
      ElMessage.success('工作负载创建成功')
      isCreateMode.value = false
    } else {
      // 编辑模式：调用更新API
      await updateWorkload({
        cluster: clusterName,
        namespace: editWorkloadData.value.namespace || 'default',
        type: editWorkloadData.value.type,
        name: editWorkloadData.value.name,
        yaml
      })
      ElMessage.success('工作负载更新成功')
    }

    editDialogVisible.value = false

    // 重新加载列表
    await loadWorkloads()
  } catch (error: any) {
    ElMessage.error(error.response?.data?.message || (isCreateMode.value ? '创建工作负载失败' : '更新工作负载失败'))
  } finally {
    editSaving.value = false
  }
}

// 解析容器数据
const parseContainers = (containers: any[]): any[] => {
  if (!containers || !Array.isArray(containers)) return []

  return containers.map(container => {
    // 解析环境变量
    let envs: any[] = []
    if (container.env) {
      for (const e of container.env) {
        if (e.valueFrom?.configMapKeyRef) {
          // ConfigMap 引用
          envs.push({
            name: e.name,
            configmapName: e.valueFrom.configMapKeyRef.name,
            key: e.valueFrom.configMapKeyRef.key,
            valueFrom: {
              type: 'configmap',
              configMapName: e.valueFrom.configMapKeyRef.name,
              key: e.valueFrom.configMapKeyRef.key
            }
          })
        } else if (e.valueFrom?.secretKeyRef) {
          // Secret 引用
          envs.push({
            name: e.name,
            secretName: e.valueFrom.secretKeyRef.name,
            key: e.valueFrom.secretKeyRef.key,
            valueFrom: {
              type: 'secret',
              secretName: e.valueFrom.secretKeyRef.name,
              key: e.valueFrom.secretKeyRef.key
            }
          })
        } else if (e.valueFrom?.fieldRef) {
          // Pod 字段引用
          envs.push({
            name: e.name,
            value: e.value || '',
            valueFrom: {
              type: 'fieldRef',
              fieldPath: e.valueFrom.fieldRef.fieldPath
            }
          })
        } else if (e.valueFrom?.resourceFieldRef) {
          // 资源字段引用
          envs.push({
            name: e.name,
            value: e.value || '',
            valueFrom: {
              type: 'resourceFieldRef',
              resource: e.valueFrom.resourceFieldRef.resource,
              containerName: e.valueFrom.resourceFieldRef.containerName,
              divisor: e.valueFrom.resourceFieldRef.divisor
            }
          })
        } else {
          // 普通变量
          envs.push({
            name: e.name,
            value: e.value || ''
          })
        }
      }
    }

    return {
      name: container.name || '',
      image: container.image || '',
      imagePullPolicy: container.imagePullPolicy || 'IfNotPresent',
      workingDir: container.workingDir || '',
      command: container.command || [],
      args: container.args || [],
      env: envs,
      resources: {
        requests: {
          cpu: container.resources?.requests?.cpu || '',
          memory: container.resources?.requests?.memory || ''
        },
        limits: {
          cpu: container.resources?.limits?.cpu || '',
          memory: container.resources?.limits?.memory || ''
        }
      },
      ports: (container.ports || []).map((p: any) => ({
        name: p.name || '',
        containerPort: p.containerPort || 0,
        protocol: p.protocol || 'TCP',
        hostPort: p.hostPort,
        hostIP: p.hostIP || ''
      })),
      volumeMounts: (container.volumeMounts || []).map((vm: any) => ({
        name: vm.name || '',
        mountPath: vm.mountPath || '',
        subPath: vm.subPath || '',
        readOnly: vm.readOnly || false
      })),

      // 解析探针配置
      livenessProbe: parseProbe(container.livenessProbe),
      readinessProbe: parseProbe(container.readinessProbe),
      startupProbe: parseProbe(container.startupProbe),

      stdin: container.stdin || false,
      tty: container.tty || false,
      activeTab: 'basic'
    }
  })
}

// 解析探针配置
const parseProbe = (probe: any): any => {
  if (!probe) return null

  const result: any = {
    enabled: true,
    type: 'httpGet',
    initialDelaySeconds: probe.initialDelaySeconds || 0,
    timeoutSeconds: probe.timeoutSeconds || 3,
    periodSeconds: probe.periodSeconds || 10,
    successThreshold: probe.successThreshold || 1,
    failureThreshold: probe.failureThreshold || 3
  }

  // 确定探针类型
  if (probe.httpGet) {
    result.type = 'httpGet'
    result.path = probe.httpGet.path || '/'
    result.port = probe.httpGet.port || 80
    result.scheme = probe.httpGet.scheme || 'HTTP'
    if (probe.httpGet.httpHeaders) {
      result.httpHeaders = probe.httpGet.httpHeaders
    }
  } else if (probe.tcpSocket) {
    result.type = 'tcpSocket'
    result.port = probe.tcpSocket.port || 80
  } else if (probe.exec) {
    result.type = 'exec'
    result.command = probe.exec.command || []
  }

  return result
}

// 更新容器列表
const updateContainers = (containers: any[]) => {
  if (editWorkloadData.value) {
    editWorkloadData.value.containers = containers
  }
}

// 更新初始化容器列表
const updateInitContainers = (initContainers: any[]) => {
  if (editWorkloadData.value) {
    editWorkloadData.value.initContainers = initContainers
  }
}

// 添加数据卷
const handleAddVolume = () => {
  if (!editWorkloadData.value) return
  if (!editWorkloadData.value.volumes) {
    editWorkloadData.value.volumes = []
  }
  editWorkloadData.value.volumes.push({
    name: '',
    type: 'emptyDir',
    medium: '',
    sizeLimit: ''
  })
}

// 删除数据卷
const handleRemoveVolume = (index: number) => {
  if (!editWorkloadData.value?.volumes) return
  editWorkloadData.value.volumes.splice(index, 1)
}

// 更新数据卷
const handleUpdateVolumes = (volumes: any[]) => {
  if (editWorkloadData.value) {
    editWorkloadData.value.volumes = volumes
  }
}

// 加载 ConfigMap 列表
const loadConfigMaps = async () => {
  if (!selectedClusterId.value || !editWorkloadData.value?.namespace) return

  try {
    const data = await getConfigMaps(selectedClusterId.value, editWorkloadData.value.namespace)
    configMaps.value = data || []
  } catch (error) {
  }
}

// 加载 Secret 列表
const loadSecrets = async () => {
  if (!allowsResource('list', '', 'secrets', editWorkloadData.value?.namespace)) { secrets.value = []; return }
  if (!selectedClusterId.value || !editWorkloadData.value?.namespace) return

  try {
    const data = await getSecrets(selectedClusterId.value, editWorkloadData.value.namespace)
    secrets.value = data || []
  } catch (error) {
  }
}

// 加载 PVC 列表
const loadPVCs = async () => {
  if (!selectedClusterId.value || !editWorkloadData.value?.namespace) return

  try {
    const data = await getPersistentVolumeClaims(selectedClusterId.value, editWorkloadData.value.namespace)
    pvcs.value = data || []
  } catch (error) {
  }
}

// 删除工作负载
const handleDelete = async () => {
  const contextStillCurrent = captureResourceContext()
  if (!requirePermission(canWorkload('delete', selectedWorkload.value))) return
  if (!selectedWorkload.value) return

  try {
    await ElMessageBox.confirm(
      `确定要删除工作负载 ${selectedWorkload.value.name} 吗？此操作不可恢复！`,
      '删除确认',
      {
        confirmButtonText: '确定删除',
        cancelButtonText: '取消',
        type: 'error',
        confirmButtonClass: 'black-button'
      }
    )

    if (!contextStillCurrent() || !requirePermission(canWorkload('delete', selectedWorkload.value))) return
    const token = localStorage.getItem('token')
    await axios.delete(
      `/api/v1/plugins/kubernetes/resources/workloads/${selectedWorkload.value.namespace}/${selectedWorkload.value.name}`,
      {
        params: {
          clusterId: selectedClusterId.value,
          type: selectedWorkload.value.type
        },
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('删除成功')
    await loadWorkloads()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`删除失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

const handleTerminalWindowResize = () => {
  window.setTimeout(() => {
    fitTerminalToContainer()
  }, 0)
}

function closeAccessSensitiveViews() {
  terminalDialogVisible.value = false
  disposeTerminalConnection()
  logsDialogVisible.value = false
  logsContent.value = ''
  stopLogsAutoRefresh()
  fileBrowserVisible.value = false
  fileTargetSelectVisible.value = false
  workloadPodSelectVisible.value = false
  containerSelectVisible.value = false
  debugSessionVisible.value = false
  resourceMonitorDrawerVisible.value = false
  detailDialogVisible.value = false
  editDialogVisible.value = false
  createWorkloadDialogVisible.value = false
  yamlDialogVisible.value = false
}
watch([selectedClusterId, selectedNamespace], () => {
  closeAccessSensitiveViews()
  workloadList.value = []
  selectedWorkloads.value = []
  updateWorkloadTypeCounts([])
}, { flush: 'sync' })
watch(workloadAccess, (value) => {
  if (accessLoading.value) return
  if (!value) { closeAccessSensitiveViews(); workloadList.value = []; selectedWorkloads.value = []; updateWorkloadTypeCounts([]); return }
  workloadList.value = workloadList.value.filter(row => canWorkload('get', row) || canWorkload('list', row))
  selectedWorkloads.value = selectedWorkloads.value.filter(row => canWorkload('get', row) || canWorkload('list', row))
  if (terminalDialogVisible.value && !canPodAction('exec', { name: terminalData.value.pod, namespace: terminalData.value.namespace })) { terminalDialogVisible.value = false; disposeTerminalConnection() }
  if (logsDialogVisible.value && !canPodAction('logs', { name: logsData.value.pod, namespace: logsData.value.namespace })) { logsDialogVisible.value = false; logsContent.value = ''; stopLogsAutoRefresh() }
  if (fileBrowserVisible.value && !canPodAction('exec', { name: selectedFileBrowserPod.value, namespace: selectedFileBrowserNamespace.value })) fileBrowserVisible.value = false
  if (editDialogVisible.value && !canWorkload(isCreateMode.value ? 'create' : 'patch', editWorkloadData.value)) editDialogVisible.value = false
  if (debugSessionVisible.value && !canPodAction('debug', debugSessionTarget.value)) debugSessionVisible.value = false
})

// 组件卸载时清理资源
onUnmounted(() => {
  disposeTerminalConnection()
  window.removeEventListener('resize', handleTerminalWindowResize)
  // 停止日志自动刷新
  stopLogsAutoRefresh()
})

onMounted(() => {
  loadClusters()
  window.addEventListener('resize', handleTerminalWindowResize)
})
</script>

<style scoped>
.workloads-container {
  padding: 0;
  background-color: transparent;
}

.cluster-select {
  width: 280px;
}

.search-icon {
  color: #d4af37;
}

.black-button {
  background: #000 !important;
  color: #fff !important;
  border: none !important;
  border-radius: 8px;
  padding: 10px 20px;
  font-weight: 600;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.15);
}

.black-button:hover {
  background: #333 !important;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.25);
}

/* 上下文选择栏 */
.context-bar {
  margin-bottom: 12px;
  padding: 12px 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.context-selectors {
  display: flex;
  gap: 24px;
  align-items: center;
}

.context-item {
  display: flex;
  align-items: center;
  gap: 12px;
}

.context-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 500;
  color: #606266;
  white-space: nowrap;
}

.context-select {
  min-width: 200px;
}

.type-icon { font-size: 18px; }
.type-count { font-size: 12px; opacity: .8; margin-left: 2px; }

.search-input {
  width: 280px;
  max-width: 100%;
}

.namespace-select {
  width: 200px;
}

.action-section {
  display: flex;
  gap: 12px;
  align-items: center;
}

.action-buttons {
  display: flex;
  gap: 12px;
}

.namespace-context-strip {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  margin-bottom: 12px;
  padding: 10px 16px;
  background: #f8fbff;
  border: 1px solid #d9ecff;
  border-radius: 8px;
}

.namespace-context-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.context-muted {
  color: #7a8699;
  font-size: 13px;
  white-space: nowrap;
}

.context-value {
  color: #172033;
  font-size: 13px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.namespace-context-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.context-action {
  font-size: 13px;
  padding: 0 4px;
}

/* 批量操作栏 */
.batch-action-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 24px;
  margin-bottom: 16px;
  background: #ffffff;
  border-radius: 12px;
  border: 1px solid #e0e0e0;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.08);
  animation: slideDown 0.3s ease-out;
}

@keyframes slideDown {
  from {
    opacity: 0;
    transform: translateY(-8px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.batch-action-left {
  display: flex;
  align-items: center;
}

.selected-count {
  font-size: 15px;
  color: #1a1a1a;
  font-weight: 700;
  padding: 8px 16px;
  background: #ffffff;
  border: 2px solid #d4af37;
  border-radius: 8px;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.2);
}

.selected-count::before {
  content: '';
  width: 10px;
  height: 10px;
  background: #d4af37;
  border-radius: 50%;
  animation: pulse 2s ease-in-out infinite;
}

@keyframes pulse {
  0%, 100% {
    opacity: 1;
    transform: scale(1);
    box-shadow: 0 0 0 0 rgba(212, 175, 55, 0.7);
  }
  50% {
    opacity: 0.8;
    transform: scale(1.05);
    box-shadow: 0 0 0 6px rgba(212, 175, 55, 0);
  }
}

.batch-action-right {
  display: flex;
  gap: 10px;
  align-items: center;
}

.batch-btn {
  padding: 10px 18px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
  border: 2px solid #1a1a1a;
  background: #1a1a1a;
  color: #ffffff;
}

.batch-btn:hover {
  transform: translateY(-2px);
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.25);
  background: #333333;
  border-color: #333333;
  color: #ffffff;
}

/* 统一所有按钮类型为黑底白字 */
.batch-btn.el-button--danger,
.batch-btn.el-button--warning,
.batch-btn.el-button--success,
.batch-btn.el-button--info,
.batch-btn.el-button--primary {
  background: #1a1a1a;
  border-color: #1a1a1a;
  color: #ffffff;
}

.batch-btn.el-button--danger:hover,
.batch-btn.el-button--warning:hover,
.batch-btn.el-button--success:hover,
.batch-btn.el-button--info:hover,
.batch-btn.el-button--primary:hover {
  background: #333333;
  border-color: #333333;
  color: #ffffff;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.25);
}

/* 选择列样式优化 */
.modern-table :deep(.el-table__header .el-table-column--selection .cell) {
  display: flex;
  justify-content: center;
  align-items: center;
}

.modern-table :deep(.el-table__body .el-table-column--selection .cell) {
  display: flex;
  justify-content: center;
  align-items: center;
}

/* 自定义复选框样式 */
.modern-table :deep(.el-checkbox__inner) {
  border-radius: 4px;
  border: 2px solid #d4af37;
  background: transparent;
  width: 18px;
  height: 18px;
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

.modern-table :deep(.el-checkbox__inner:hover) {
  border-color: #c9a227;
  box-shadow: 0 0 0 2px rgba(212, 175, 55, 0.15);
}

.modern-table :deep(.el-checkbox__input.is-checked .el-checkbox__inner) {
  background: #d4af37;
  border-color: #d4af37;
}

.modern-table :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner) {
  background: #d4af37;
  border-color: #d4af37;
}

.modern-table :deep(.el-checkbox__input.is-checked .el-checkbox__inner::after) {
  border-color: #ffffff;
  border-width: 2px;
}

.modern-table :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner::before) {
  background-color: #ffffff;
}

/* 选中行的样式 */
.modern-table :deep(.el-table__body tr.current-row) {
  background: rgba(24, 144, 255, 0.05) !important;
}

.modern-table :deep(.el-table__body tr:hover td) {
  background: rgba(24, 144, 255, 0.03) !important;
}

/* 创建按钮样式 */
.add-button {
  background: #1a1a1a !important;
  color: #fff !important;
  border: none !important;
  font-weight: 500;
  padding: 10px 20px;
  border-radius: 8px;
  transition: all 0.3s ease;
}

.add-button:hover {
  background: #333 !important;
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
}

.add-button:active {
  transform: translateY(0);
}

.add-button-form {
  background: #1a1a1a !important;
  color: #fff !important;
  border: none !important;
  font-weight: 500;
  padding: 10px 20px;
  border-radius: 8px;
  transition: all 0.3s ease;
}

.add-button-form:hover {
  background: #333 !important;
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
}

.add-button-form:active {
  transform: translateY(0);
}

/* 搜索栏 */
.search-bar {
  margin-bottom: 12px;
  padding: 12px 16px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  gap: 16px;
}

.search-inputs {
  display: flex;
  gap: 12px;
  flex: 1;
}

.search-input {
  width: 280px;
}

.filter-select,
.cluster-select {
  width: 180px;
}

.search-icon {
  color: #d4af37;
}

/* 表格容器 */
.table-wrapper {
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}

/* 搜索框样式优化 */
.search-bar :deep(.el-input__wrapper) {
  border-radius: 8px;
  border: 1px solid #dcdfe6;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
  transition: all 0.3s ease;
  background-color: #fff;
}

.search-bar :deep(.el-input__wrapper:hover) {
  border-color: #d4af37;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.15);
}

.search-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #d4af37;
  box-shadow: 0 2px 12px rgba(212, 175, 55, 0.25);
}

.search-bar :deep(.el-select .el-input__wrapper) {
  border-radius: 8px;
  border: 1px solid #dcdfe6;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
}

/* 表头图标 */
.header-with-icon {
  display: flex;
  align-items: center;
  gap: 6px;
}

.header-icon {
  font-size: 16px;
}

.header-icon-blue {
  color: #d4af37;
}

/* 现代表格 */
.modern-table {
  width: 100%;
}

.modern-table :deep(.el-table__body-wrapper) {
  border-radius: 0 0 12px 12px;
}

.modern-table :deep(.el-table__row) {
  transition: background-color 0.2s ease;
  height: 56px !important;
}

.modern-table :deep(.el-table__row td) {
  height: 56px !important;
}

.modern-table :deep(.el-table__row:hover) {
  background-color: #f8fafc !important;
}

.modern-table :deep(.el-tag) {
  border-radius: 6px;
  padding: 4px 10px;
  font-weight: 500;
}

/* 工作负载名称单元格 */
.workload-name-cell {
  display: flex;
  align-items: center;
  gap: 12px;
}

.workload-icon-wrapper {
  width: 36px;
  height: 36px;
  border-radius: 8px;
  background: #d4af37;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  box-shadow: 0 2px 6px rgba(212, 175, 55, 0.25);
}

.workload-icon {
  color: #1a1a1a;
  font-size: 18px;
}

.workload-name-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.workload-name-cell {
  display: flex;
  align-items: center;
  gap: 12px;
}

.workload-type-icon-box {
  width: 36px;
  height: 36px;
  border-radius: 8px;
  background: linear-gradient(135deg, #000000 0%, #1a1a1a 100%);
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px solid #d4af37;
  flex-shrink: 0;
}

.workload-type-icon-gold {
  color: #d4af37;
}

.workload-name {
  font-weight: 500;
  color: #303133;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 400px;
}

.golden-text {
  color: #d4af37 !important;
}

.clickable {
  cursor: pointer;
  transition: opacity 0.2s;
}

.clickable:hover {
  opacity: 0.7;
}

.workload-namespace {
  font-size: 12px;
  color: #909399;
}

/* 标签单元格 */
.label-cell {
  display: flex;
  justify-content: center;
  align-items: center;
  cursor: pointer;
  padding: 5px 0;
}

.label-badge-wrapper {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.label-icon {
  color: #d4af37;
  font-size: 20px;
  transition: all 0.3s;
}

.label-count {
  position: absolute;
  top: -6px;
  right: -6px;
  background-color: #d4af37;
  color: #000;
  font-size: 10px;
  font-weight: 600;
  min-width: 16px;
  height: 16px;
  line-height: 16px;
  padding: 0 4px;
  border-radius: 8px;
  text-align: center;
  border: 1px solid #d4af37;
  z-index: 1;
}

.label-cell:hover .label-icon {
  color: #bfa13f;
  transform: scale(1.1);
}

.label-cell:hover .label-count {
  background-color: #bfa13f;
  border-color: #bfa13f;
}

/* Pod 数量 */
.pod-count-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
}

.pod-count {
  font-size: 18px;
  font-weight: 600;
  color: #d4af37;
}

.pod-label {
  font-size: 11px;
  color: #909399;
}

/* 资源单元格 */
.resource-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.resource-item {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
}

.resource-label {
  color: #909399;
  font-weight: 500;
  min-width: 45px;
}

.resource-value {
  color: #303133;
  font-family: 'Monaco', 'Menlo', monospace;
  font-weight: 500;
}

.requests-value {
  color: #67c23a;
}

.limits-value {
  color: #e6a23c;
}

.resource-separator {
  color: #dcdfe6;
  margin: 0 4px;
}

.resource-empty {
  color: #909399;
}

/* 状态标签 */
.status-badge {
  display: inline-block;
  padding: 4px 12px;
  border-radius: 12px;
  font-size: 12px;
  font-weight: 500;
}

.status-running {
  background: #f0f9ff;
  color: #1890ff;
}

.status-succeeded {
  background: #f6ffed;
  color: #52c41a;
}

.status-failed {
  background: #fff1f0;
  color: #ff4d4f;
}

.status-pending {
  background: #fffbe6;
  color: #faad14;
}

.status-unknown {
  background: #f5f5f5;
  color: #8c8c8c;
}

/* 其他错误状态的默认样式 */
.status-badge[class*="status-"]:not(.status-running):not(.status-succeeded):not(.status-failed):not(.status-pending):not(.status-unknown) {
  background: #fff1f0;
  color: #ff4d4f;
}

/* 常见错误状态 */
.status-imagepullbackoff,
.status-errimagepull,
.status-crashloopbackoff,
.status-oomkilled,
.status-error,
.status-containercannotrun,
.status-invalidimagename {
  background: #fff1f0;
  color: #ff4d4f;
}

/* Pod IP */
.pod-ip {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  color: #606266;
}

/* 调度时间文本 */
.schedule-text {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  color: #303133;
}

/* 镜像单元格 */
.image-cell {
  display: flex;
  align-items: center;
}

.image-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
}

.image-item {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 11px;
  color: #606266;
  background: #f5f7fa;
  padding: 2px 8px;
  border-radius: 4px;
  max-width: 280px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.image-more {
  font-size: 11px;
  color: #909399;
  background: #f5f7fa;
  padding: 2px 6px;
  border-radius: 4px;
  cursor: pointer;
}

.image-empty {
  color: #909399;
  font-size: 13px;
}

/* 镜像提示框样式 */
.image-tooltip-content {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-width: 500px;
}

.image-tooltip-item {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  color: #303133;
  line-height: 1.5;
  word-break: break-all;
}

/* 时间单元格 */
.age-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: #606266;
}

.age-icon {
  color: #d4af37;
}

/* 操作按钮 */
.action-buttons {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  font-size: 13px;
  color: #d4af37;
  padding: 4px;
}

.action-btn:hover {
  color: #bfa13f;
}

.action-btn.danger {
  color: #f56c6c;
}

.action-btn.danger:hover {
  color: #f78989;
}

/* 下拉菜单样式 */
.action-dropdown-menu {
  min-width: 140px;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item) {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 16px;
  font-size: 13px;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item .el-icon) {
  color: #d4af37;
  font-size: 16px;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item.danger-item) {
  color: #f56c6c;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item.danger-item .el-icon) {
  color: #f56c6c;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item:hover) {
  background-color: #f5f5f5;
  color: #d4af37;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item:hover .el-icon) {
  color: #d4af37;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item.danger-item:hover) {
  background-color: #fef0f0;
  color: #f56c6c;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item.danger-item:hover .el-icon) {
  color: #f56c6c;
}

/* 分页 */
.pagination-wrapper {
  display: flex;
  justify-content: flex-end;
  padding: 16px 20px;
  background: #fff;
  border-top: 1px solid #f0f0f0;
}

/* 标签弹窗 */
.label-dialog :deep(.el-dialog__header) {
  background: #d4af37;
  color: #1a1a1a;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
}

.label-dialog :deep(.el-dialog__title) {
  color: #1a1a1a;
  font-size: 16px;
  font-weight: 600;
}

.label-dialog-content {
  padding: 8px 0;
}

.label-table {
  width: 100%;
}

.label-table :deep(.el-table__cell) {
  padding: 8px 0;
}

.label-key-wrapper {
  display: inline-flex !important;
  align-items: center !important;
  gap: 6px !important;
  padding: 5px 12px !important;
  background: rgba(212, 175, 55, 0.1) !important;
  color: #d4af37 !important;
  border: 1px solid #d4af37 !important;
  border-radius: 6px !important;
  font-family: 'Monaco', 'Menlo', monospace !important;
  font-size: 12px !important;
  font-weight: 600 !important;
  cursor: pointer !important;
  transition: all 0.3s !important;
  user-select: none;
}

.label-key-wrapper:hover {
  background: rgba(212, 175, 55, 0.2) !important;
  border-color: #c9a227 !important;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.3) !important;
  transform: translateY(-1px);
}

.label-key-wrapper:active {
  transform: translateY(0);
}

.label-key-text {
  flex: 1;
  word-break: break-all;
  line-height: 1.4;
  white-space: pre-wrap;
}

.copy-icon {
  font-size: 14px;
  flex-shrink: 0;
  opacity: 0.7;
  transition: opacity 0.3s;
}

.label-key-wrapper:hover .copy-icon {
  opacity: 1;
}

.label-value {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 13px;
  color: #666;
  word-break: break-all;
  white-space: pre-wrap;
}

.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

/* YAML 编辑弹窗 */
.yaml-dialog :deep(.el-dialog__header) {
  background: #d4af37;
  color: #1a1a1a;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
}

.yaml-dialog :deep(.el-dialog__title) {
  color: #1a1a1a;
  font-size: 16px;
  font-weight: 600;
}

.yaml-dialog :deep(.el-dialog__body) {
  padding: 24px;
  background-color: #ffffff;
}

.yaml-dialog-content {
  padding: 0;
}

/* 详情对话框样式 */
.detail-wrapper {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.basic-info-section {
  padding: 24px;
  background: linear-gradient(135deg, #f5f7fa 0%, #ffffff 100%);
  border-radius: 12px;
  border: 1px solid #e4e7ed;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.05);
}

.info-row {
  display: flex;
  gap: 32px;
  margin-bottom: 20px;
  align-items: flex-start;
}

.info-row:last-child {
  margin-bottom: 0;
}

.basic-info-section .info-item {
  flex: 1;
  display: flex;
  flex-direction: row;
  align-items: flex-start;
  gap: 12px;
}

.basic-info-section .info-item.full-width {
  flex: 1;
}

.basic-info-section .info-label {
  min-width: 80px;
  font-size: 14px;
  color: #606266;
  font-weight: 600;
  white-space: nowrap;
  padding-top: 2px;
}

.basic-info-section .info-value {
  font-size: 14px;
  color: #303133;
  flex: 1;
  line-height: 1.6;
}

/* 镜像列表样式 */
.images-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  flex: 1;
}

.image-tag {
  padding: 8px 16px;
  background: linear-gradient(135deg, #e8f4fd 0%, #f5f9ff 100%);
  border: 1px solid #b3d8ff;
  border-radius: 6px;
  font-size: 13px;
  color: #409eff;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  word-break: break-all;
  transition: all 0.3s ease;
}

.image-tag:hover {
  background: linear-gradient(135deg, #d9ecff 0%, #e8f4fd 100%);
  border-color: #409eff;
  box-shadow: 0 2px 6px rgba(64, 158, 255, 0.2);
}

/* 标签列表样式 */
.labels-list {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  flex: 1;
}

.labels-list .label-tag {
  margin: 0;
  padding: 6px 14px;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  background: linear-gradient(135deg, #f0f2f5 0%, #ffffff 100%);
  border: 1px solid #dcdfe6;
  color: #606266;
  transition: all 0.3s ease;
}

.labels-list .label-tag:hover {
  background: linear-gradient(135deg, #e8f4fd 0%, #f5f9ff 100%);
  border-color: #409eff;
  color: #409eff;
  transform: translateY(-1px);
  box-shadow: 0 2px 6px rgba(64, 158, 255, 0.2);
}

/* 注解样式 */
.annotations-text {
  max-width: 100%;
  padding: 6px 12px;
  background: #fafafa;
  border: 1px solid #e4e7ed;
  border-radius: 4px;
  font-size: 13px;
  color: #606266;
  line-height: 1.6;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: help;
  transition: all 0.3s ease;
  display: inline-block;
}

.annotations-text:hover {
  background: #f0f2f5;
  border-color: #c0c4cc;
}

.basic-info-section .truncate-text {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.detail-tabs {
  margin-top: 0;
}

.tab-content {
  padding: 16px;
}

/* Pods 表格样式 */
.pods-table {
  border-radius: 8px;
  overflow: hidden;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.06);
}

.pods-table :deep(.el-table__body-wrapper) {
  max-height: 400px;
  overflow-y: auto;
}

.pods-table :deep(.el-table__header) {
  background: linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%);
}

.pods-table :deep(.el-table__header th) {
  background: transparent !important;
  color: #1f2329;
  font-weight: 700;
  font-size: 13px;
  border-bottom: 2px solid #e8eaed;
}

.pods-table :deep(.el-table__body tr) {
  transition: all 0.3s ease;
}

.pods-table :deep(.el-table__body tr:hover) {
  background: linear-gradient(135deg, #f0f9ff 0%, #ffffff 100%) !important;
  box-shadow: 0 2px 8px rgba(64, 158, 255, 0.1);
}

.pods-table :deep(.el-table__body tr td) {
  border-bottom: 1px solid #f0f2f5;
}

.pod-name-cell {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 8px;
  border-radius: 6px;
  transition: all 0.3s ease;
}

.pod-name-cell:hover {
  background: #ecf5ff;
}

.pod-name-cell:hover .pod-name {
  color: #409eff;
}

.pod-icon {
  color: #409eff;
  font-size: 16px;
}

.pod-name {
  font-size: 14px;
  color: #303133;
  font-weight: 500;
}

.resource-value {
  font-size: 13px;
  color: #606266;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

/* 端口列表样式 */
.ports-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.port-item {
  display: flex;
  align-items: center;
  gap: 6px;
}

.port-text {
  font-size: 13px;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-weight: 500;
}

.name-cell {
  display: flex;
  align-items: center;
}

/* 服务表格样式 */
.services-table {
  font-size: 13px;
  border-radius: 8px;
  overflow: hidden;
}

.services-table :deep(.el-table__header) {
  background: linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%);
}

.services-table :deep(.el-table__header th) {
  background: transparent !important;
  color: #1f2329;
  font-weight: 700;
  font-size: 13px;
  border-bottom: 2px solid #e8eaed;
}

.services-table :deep(.el-table__body tr) {
  transition: all 0.2s ease;
}

.services-table :deep(.el-table__body tr:hover) {
  background: linear-gradient(90deg, #f5f7ff 0%, #ffffff 100%) !important;
}

.service-name-wrapper {
  display: flex;
  align-items: center;
  gap: 8px;
}

.service-icon {
  color: #409eff;
  font-size: 18px;
  flex-shrink: 0;
}

.service-name-text {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
}

.ip-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
}

.ip-text {
  font-size: 13px;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-weight: 500;
  display: flex;
  align-items: center;
  gap: 4px;
}

.ip-text.external-ip {
  color: #67c23a;
  font-weight: 600;
}

.more-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  font-size: 11px;
  line-height: 18px;
  color: #fff;
  background-color: #909399;
  border-radius: 9px;
  margin-left: 4px;
}

.empty-text {
  font-size: 13px;
  color: #909399;
}

.ports-combined {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.port-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.port-info {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.port-number {
  font-size: 14px;
  font-weight: 600;
  color: #409eff;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

.target-port {
  font-size: 13px;
  font-weight: 500;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

.port-arrow {
  color: #909399;
  font-size: 12px;
}

.nodeport-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  font-size: 11px;
  font-weight: 500;
  color: #e6a23c;
  background: linear-gradient(135deg, #fdf6ec 0%, #faecd8 100%);
  border: 1px solid #f5dab1;
  border-radius: 4px;
}

.port-name {
  font-size: 11px;
  color: #909399;
  font-style: italic;
  margin-left: 4px;
}

.age-text {
  font-size: 13px;
  color: #606266;
}

/* Ingress 样式 */
.ingress-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.ingress-hosts-section,
.ingress-rules-section {
  background: #ffffff;
  border-radius: 8px;
  padding: 16px;
  border: 1px solid #ebeef5;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.04);
}

.section-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 15px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 16px;
  padding-bottom: 12px;
  border-bottom: 2px solid #f0f2f5;
  position: relative;
}

.section-title::after {
  content: '';
  position: absolute;
  bottom: -2px;
  left: 0;
  width: 50px;
  height: 2px;
  background: linear-gradient(90deg, #409eff 0%, #66b1ff 100%);
  border-radius: 2px;
}

.section-title .el-icon {
  color: #409eff;
  font-size: 18px;
}

.hosts-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(400px, 1fr));
  gap: 16px;
}

.host-item {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px;
  background: linear-gradient(135deg, #f0f7ff 0%, #e8f4ff 100%);
  border-radius: 8px;
  border: 1px solid #d4e7ff;
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
  position: relative;
  overflow: hidden;
}

.host-item::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  width: 4px;
  height: 100%;
  background: linear-gradient(180deg, #409eff 0%, #66b1ff 100%);
  opacity: 0;
  transition: opacity 0.3s ease;
}

.host-item:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(64, 158, 255, 0.15);
  border-color: #409eff;
}

.host-item:hover::before {
  opacity: 1;
}

.host-content {
  display: flex;
  align-items: center;
  gap: 8px;
}

.host-icon {
  color: #67c23a;
  font-size: 18px;
  flex-shrink: 0;
}

.host-text {
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 13px;
  color: #1f2329;
  font-weight: 600;
  letter-spacing: 0.3px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: help;
}

.host-ingress-names {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.ingress-name-tag {
  display: inline-flex;
  align-items: center;
  padding: 4px 10px;
  font-size: 12px;
  font-weight: 500;
  color: #409eff;
  background: #ffffff;
  border: 1px solid #b3d8ff;
  border-radius: 4px;
  box-shadow: 0 1px 3px rgba(64, 158, 255, 0.1);
  transition: all 0.2s ease;
}

.ingress-name-tag:hover {
  background: #ecf5ff;
  border-color: #409eff;
  transform: scale(1.05);
}

.ingress-rules-table {
  margin-top: 0;
  border-radius: 8px;
  overflow: hidden;
}

.ingress-rules-table :deep(.el-table__header) {
  background: linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%);
}

.ingress-rules-table :deep(.el-table__header th) {
  background: transparent !important;
  color: #1f2329;
  font-weight: 700;
  font-size: 13px;
  border-bottom: 2px solid #e8eaed;
}

.ingress-rules-table :deep(.el-table__body tr) {
  transition: all 0.2s ease;
}

.ingress-rules-table :deep(.el-table__body tr:hover) {
  background: linear-gradient(90deg, #f5f7ff 0%, #ffffff 100%) !important;
  transform: scale(1.005);
}

.rule-name-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.rule-icon {
  color: #409eff;
  font-size: 16px;
}

.rule-name-text {
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.host-text-cell {
  font-size: 13px;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-weight: 500;
  background: linear-gradient(135deg, #f0f7ff 0%, #e8f4ff 100%);
  padding: 4px 10px;
  border-radius: 4px;
  display: inline-block;
  border: 1px solid #d4e7ff;
}

.path-text-simple {
  font-size: 13px;
  font-weight: 500;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  background: linear-gradient(135deg, #fff9e6 0%, #fff3d6 100%);
  padding: 4px 10px;
  border-radius: 4px;
  border: 1px solid #ffe6a1;
  display: inline-block;
  cursor: help;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.path-cell {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.path-text {
  font-size: 13px;
  font-weight: 600;
  color: #1f2329;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  background: linear-gradient(135deg, #fff9e6 0%, #fff3d6 100%);
  padding: 4px 10px;
  border-radius: 4px;
  border: 1px solid #ffe6a1;
  display: inline-block;
}

.service-name-cell {
  font-size: 13px;
  font-weight: 600;
  color: #409eff;
  background: linear-gradient(135deg, #ecf5ff 0%, #d9ecff 100%);
  padding: 4px 10px;
  border-radius: 4px;
  border: 1px solid #b3d8ff;
  display: inline-block;
}

.port-number-cell {
  font-size: 13px;
  font-weight: 600;
  color: #e6a23c;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  background: linear-gradient(135deg, #fef3e6 0%, #fde7d0 100%);
  padding: 4px 10px;
  border-radius: 4px;
  border: 1px solid #fad295;
  display: inline-block;
  box-shadow: 0 1px 4px rgba(230, 162, 60, 0.1);
}

.restart-high {
  color: #f56c6c;
  font-weight: 600;
}

/* 下拉菜单样式 */
.pods-table :deep(.el-dropdown-menu__item) {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 16px;
}

.pods-table :deep(.el-dropdown-menu__item .el-icon) {
  color: #409eff;
  font-size: 14px;
}

/* 运行时信息表格样式 */
.runtime-content {
  background: #fff;
  border-radius: 8px;
  padding: 0;
}

.runtime-table {
  font-size: 13px;
  border-radius: 8px;
  overflow: hidden;
}

.runtime-table :deep(.el-table__header) {
  background: linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%);
}

.runtime-table :deep(.el-table__header th) {
  background: transparent !important;
  color: #1f2329;
  font-weight: 700;
  font-size: 13px;
  border-bottom: 2px solid #e8eaed;
}

.runtime-table :deep(.el-table__body tr) {
  transition: all 0.2s ease;
}

.runtime-table :deep(.el-table__body tr:hover) {
  background: linear-gradient(90deg, #f5f7ff 0%, #ffffff 100%) !important;
}

.runtime-table :deep(.el-table__body td) {
  border-bottom: 1px solid #f0f2f5;
}

.runtime-category {
  display: flex;
  align-items: center;
  gap: 8px;
}

.category-icon {
  font-size: 18px;
  flex-shrink: 0;
}

.category-icon.icon-pod {
  color: #409eff;
}

.category-icon.icon-replica {
  color: #67c23a;
}

.category-icon.icon-update {
  color: #e6a23c;
}

.category-icon.icon-available {
  color: #67c23a;
}

.category-icon.icon-paused {
  color: #909399;
}

.category-icon.icon-collision {
  color: #f56c6c;
}

.category-icon.icon-observer {
  color: #909399;
}

.category-text {
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.status-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.status-indicator {
  font-size: 18px;
  flex-shrink: 0;
}

.status-indicator.status-success {
  color: #67c23a;
}

.status-indicator.status-warning {
  color: #e6a23c;
}

.status-indicator.status-danger {
  color: #f56c6c;
}

.status-indicator.status-primary {
  color: #409eff;
}

.status-indicator.status-info {
  color: #909399;
}

.status-indicator.is-loading {
  animation: rotate 1s linear infinite;
}

@keyframes rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.status-text {
  font-size: 13px;
  font-weight: 700;
}

.status-text.status-success {
  color: #67c23a;
}

.status-text.status-warning {
  color: #e6a23c;
}

.status-text.status-danger {
  color: #f56c6c;
}

.status-text.status-primary {
  color: #409eff;
}

.status-text.status-info {
  color: #909399;
}

.message-cell {
  display: flex;
  align-items: center;
}

.message-text {
  font-size: 13px;
  color: #606266;
  line-height: 1.6;
}

.time-text {
  font-size: 13px;
  color: #909399;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

/* 暂停页面样式 */
.paused-content {
  display: flex;
  flex-direction: column;
  gap: 24px;
  background: #ffffff;
  border-radius: 8px;
  padding: 24px;
}

.paused-header {
  display: flex;
  align-items: center;
  gap: 20px;
  padding: 24px;
  background: linear-gradient(135deg, #f5f7fa 0%, #eef1f6 100%);
  border-radius: 12px;
  border: 1px solid #e8eaed;
}

.paused-icon-wrapper {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 80px;
  height: 80px;
  border-radius: 50%;
  background: #ffffff;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
  flex-shrink: 0;
}

.paused-icon {
  font-size: 40px;
  color: #67c23a;
  transition: all 0.3s ease;
}

.paused-icon.is-paused {
  color: #f56c6c;
}

.paused-title {
  flex: 1;
}

.paused-title h3 {
  margin: 0 0 8px 0;
  font-size: 20px;
  font-weight: 600;
  color: #303133;
}

.paused-status-text {
  margin: 0;
  font-size: 14px;
  font-weight: 500;
  color: #67c23a;
}

.paused-status-text.paused {
  color: #f56c6c;
}

.paused-control {
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding: 24px;
  background: #ffffff;
  border-radius: 12px;
  border: 1px solid #ebeef5;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.04);
}

.paused-switch-wrapper {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 20px;
  background: linear-gradient(135deg, #f5f7fa 0%, #eef1f6 100%);
  border-radius: 8px;
}

.switch-label {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
}

.paused-description {
  margin-top: 8px;
}

.paused-info {
  background: #ffffff;
  border-radius: 8px;
  overflow: hidden;
}

.paused-info :deep(.el-descriptions__label) {
  font-weight: 600;
  background: #f5f7fa !important;
}

.paused-info :deep(.el-descriptions__content) {
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

.container-group-header {
  font-size: 12px;
  color: #909399;
  font-weight: 600;
  padding: 4px 0;
  border-bottom: 1px solid #e4e7ed;
  margin-bottom: 4px;
}

/* 历史版本表格样式 */
.revisions-content {
  background: #fff;
  border-radius: 8px;
  overflow: hidden;
}

.revisions-table {
  font-size: 13px;
  border-radius: 8px;
  overflow: hidden;
}

.revisions-table :deep(.el-table__header) {
  background: linear-gradient(180deg, #f5f7fa 0%, #eef1f6 100%);
}

.revisions-table :deep(.el-table__header th) {
  background: transparent !important;
  color: #1f2329;
  font-weight: 700;
  font-size: 13px;
  border-bottom: 2px solid #e8eaed;
}

.revisions-table :deep(.el-table__body tr) {
  transition: all 0.2s ease;
}

.revisions-table :deep(.el-table__body tr:hover) {
  background: linear-gradient(90deg, #f5f7ff 0%, #ffffff 100%) !important;
}

.revisions-table :deep(.el-table__body td) {
  border-bottom: 1px solid #f0f2f5;
}

/* 版本单元格样式 */
.revision-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 8px 0;
}

.revision-number-wrapper {
  display: flex;
  align-items: baseline;
  gap: 2px;
}

.revision-icon {
  font-size: 14px;
  font-weight: 600;
  color: #409eff;
}

.revision-number {
  font-size: 16px;
  font-weight: 700;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

.current-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  padding: 2px 8px;
  border-radius: 12px;
}

/* 镜像列样式增强 */
.images-column-enhanced {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.image-card {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  background: linear-gradient(135deg, #f5f7fa 0%, #eef1f6 100%);
  border-radius: 6px;
  border: 1px solid #e4e7ed;
  transition: all 0.2s ease;
}

.image-card:hover {
  background: linear-gradient(135deg, #ecf5ff 0%, #d9ecff 100%);
  border-color: #b3d8ff;
  transform: translateX(4px);
}

.image-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  background: linear-gradient(135deg, #409eff 0%, #66b1ff 100%);
  border-radius: 6px;
  color: #fff;
  font-size: 14px;
  flex-shrink: 0;
}

.image-info {
  flex: 1;
  min-width: 0;
}

.image-name {
  font-size: 13px;
  font-weight: 500;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 副本信息样式 */
.replicas-info {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 8px 16px;
  background: linear-gradient(135deg, #f5f7fa 0%, #eef1f6 100%);
  border-radius: 6px;
}

.replica-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
}

.replica-label {
  font-size: 11px;
  color: #909399;
  font-weight: 500;
  text-transform: uppercase;
}

.replica-value {
  font-size: 16px;
  font-weight: 700;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
}

.replica-value.ready {
  color: #67c23a;
}

.replica-divider {
  width: 1px;
  height: 30px;
  background: #dcdfe6;
}

/* 时间单元格样式 */
.time-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.time-icon {
  color: #909399;
  font-size: 14px;
}

/* 增强的状态单元格 */
.status-cell-enhanced {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 6px 12px;
  border-radius: 6px;
  background: linear-gradient(135deg, #f5f7fa 0%, #eef1f6 100%);
}

.status-dot {
  font-size: 16px;
}

.status-dot.status-success {
  color: #67c23a;
}

.status-dot.status-warning {
  color: #e6a23c;
}

.status-dot.status-danger {
  color: #f56c6c;
}

.status-dot.status-info {
  color: #909399;
}

.status-text-enhanced {
  font-size: 13px;
  font-weight: 600;
}

.status-text-enhanced.status-success {
  color: #67c23a;
}

.status-text-enhanced.status-warning {
  color: #e6a23c;
}

.status-text-enhanced.status-danger {
  color: #f56c6c;
}

.status-text-enhanced.status-info {
  color: #909399;
}

/* 操作按钮样式 */
.action-buttons {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.action-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 6px 12px;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  transition: all 0.2s ease;
}

.action-btn:hover {
  transform: translateY(-1px);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.1);
}

.view-btn {
  background: linear-gradient(135deg, #ecf5ff 0%, #d9ecff 100%);
  border-color: #b3d8ff;
  color: #409eff;
}

.view-btn:hover {
  background: linear-gradient(135deg, #d9ecff 0%, #b3d8ff 100%);
  border-color: #409eff;
}

.rollback-btn {
  background: linear-gradient(135deg, #fef3e6 0%, #fde7d0 100%);
  border-color: #fad295;
  color: #e6a23c;
}

.rollback-btn:hover {
  background: linear-gradient(135deg, #fde7d0 0%, #fbd6b6 100%);
  border-color: #e6a23c;
}

/* 容器选择对话框 */
:deep(.container-select-dialog .el-dialog__body),
.container-select-dialog :deep(.el-dialog__body) {
  padding: 0 20px 18px;
}

.container-select-content {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.container-select-context {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  padding: 8px 10px;
  border: 1px solid #dbe3ef;
  border-radius: 6px;
  background: #f8fafc;
  color: #344054;
  font-size: 12px;
  font-family: "JetBrains Mono", Menlo, Monaco, "Courier New", monospace;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.container-select-table {
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  overflow: hidden;
}

:deep(.workload-terminal-pod-dialog .el-dialog__body),
.workload-terminal-pod-dialog :deep(.el-dialog__body) {
  padding: 0 20px 18px;
}

.workload-terminal-pod-tip {
  margin-bottom: 12px;
  padding: 9px 12px;
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  background: #f8fafc;
  color: #667085;
  font-size: 12px;
}

.terminal-pod-table {
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  overflow: hidden;
}

:deep(.file-target-dialog .el-dialog__body),
.file-target-dialog :deep(.el-dialog__body) {
  padding: 0 20px 18px;
}

.file-target-content {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.file-target-tip {
  padding: 9px 12px;
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  background: #f8fafc;
  color: #667085;
  font-size: 12px;
}

.file-target-pod-table {
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  overflow: hidden;
}

.file-target-section-title {
  margin-top: 2px;
  color: #111827;
  font-size: 13px;
  font-weight: 600;
}

.file-browser-capability-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.file-browser-capability-cell :deep(.el-tag) {
  max-width: 132px;
}

.file-browser-capability-cell :deep(.el-tag__content) {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

.capability-reason-icon {
  color: #909399;
  cursor: help;
}

.file-target-capability-summary {
  padding: 8px 10px;
  border: 1px solid #f3d19e;
  border-radius: 6px;
  background: #fdf6ec;
  color: #7a4b12;
  font-size: 12px;
  line-height: 1.5;
}

.terminal-pod-name-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  line-height: 1.25;
}

.terminal-pod-name {
  color: #111827;
  font-weight: 600;
}

.terminal-pod-name-cell small {
  color: #667085;
}

.container-option-name {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.container-state-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.25;
}

.container-state-reason {
  color: #f59e0b;
  font-size: 11px;
}

/* 终端对话框样式 */
:deep(.terminal-shell-dialog.el-dialog),
.terminal-shell-dialog :deep(.el-dialog) {
  max-height: calc(100vh - 72px);
  overflow: hidden;
  border-radius: 8px;
}

:deep(.terminal-shell-dialog.is-terminal-fullscreen.el-dialog),
.terminal-shell-dialog.is-terminal-fullscreen :deep(.el-dialog) {
  margin-top: 12px !important;
  max-height: calc(100vh - 24px);
}

:deep(.terminal-shell-dialog .el-dialog__header),
.terminal-shell-dialog :deep(.el-dialog__header) {
  padding: 14px 20px;
}

:deep(.terminal-shell-dialog .el-dialog__body),
.terminal-shell-dialog :deep(.el-dialog__body) {
  padding: 0 20px 20px;
  background: #ffffff !important;
  overflow: hidden;
}

.terminal-dialog-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 20px;
  padding-right: 40px;
}

.terminal-title-block {
  min-width: 0;
}

.terminal-title {
  color: #111827;
  font-size: 16px;
  font-weight: 700;
  line-height: 1.3;
}

.terminal-subtitle {
  margin-top: 3px;
  color: #667085;
  font-size: 12px;
  font-family: "JetBrains Mono", Menlo, Monaco, "Courier New", monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.terminal-header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.terminal-status-pill,
.terminal-meta-pill {
  display: inline-flex;
  align-items: center;
  height: 28px;
  padding: 0 10px;
  border: 1px solid #d7dde8;
  border-radius: 6px;
  background: #f8fafc;
  color: #344054;
  font-size: 12px;
  font-weight: 600;
}

.terminal-status-pill {
  gap: 6px;
}

.terminal-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #f59e0b;
}

.terminal-status-pill.is-connected {
  border-color: #bbf7d0;
  background: #f0fdf4;
  color: #166534;
}

.terminal-status-pill.is-connected .terminal-status-dot {
  background: #22c55e;
}

.terminal-status-pill.is-connecting,
.terminal-status-pill.is-reconnecting {
  border-color: #fde68a;
  background: #fffbeb;
  color: #92400e;
}

.terminal-status-pill.is-connecting .terminal-status-dot,
.terminal-status-pill.is-reconnecting .terminal-status-dot {
  background: #f59e0b;
}

.terminal-status-pill.is-disconnected {
  border-color: #e5e7eb;
  background: #f9fafb;
  color: #4b5563;
}

.terminal-status-pill.is-disconnected .terminal-status-dot {
  background: #9ca3af;
}

.terminal-status-pill.is-failed,
.terminal-status-pill.is-forbidden,
.terminal-status-pill.is-container_not_found,
.terminal-status-pill.is-pod_not_running,
.terminal-status-pill.is-pod_deleted,
.terminal-status-pill.is-shell_not_found {
  border-color: #fecaca;
  background: #fef2f2;
  color: #991b1b;
}

.terminal-status-pill.is-failed .terminal-status-dot,
.terminal-status-pill.is-forbidden .terminal-status-dot,
.terminal-status-pill.is-container_not_found .terminal-status-dot,
.terminal-status-pill.is-pod_not_running .terminal-status-dot,
.terminal-status-pill.is-pod_deleted .terminal-status-dot,
.terminal-status-pill.is-shell_not_found .terminal-status-dot {
  background: #ef4444;
}

.terminal-meta-pill.is-audit {
  border-color: #bbf7d0;
  background: #f0fdf4;
  color: #166534;
}

.terminal-meta-pill.is-disabled {
  color: #667085;
  background: #f3f4f6;
}

.terminal-select-button {
  height: 28px;
  font-weight: 600;
}

.terminal-container-option {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 160px;
  line-height: 1.25;
}

.terminal-container-option small {
  color: #667085;
}

.terminal-shell-option {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 190px;
  line-height: 1.25;
}

.terminal-shell-option small {
  color: #667085;
}

.terminal-shell-container {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.terminal-info-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 10px;
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  background: #f8fafc;
  color: #475467;
  font-size: 12px;
  font-family: "JetBrains Mono", Menlo, Monaco, "Courier New", monospace;
}

.terminal-container {
  position: relative;
  width: 100%;
  height: min(760px, calc(88vh - 128px));
  min-height: 560px;
  background: #ffffff !important;
  border: 1px solid #cfd8e3;
  border-radius: 8px;
  overflow: hidden;
}

.is-terminal-fullscreen .terminal-container {
  height: calc(100vh - 150px);
  min-height: 620px;
}

.terminal-shell-container .terminal-wrapper {
  width: 100%;
  height: 100%;
  background: #ffffff !important;
  border-radius: 8px;
  overflow: hidden;
}

.terminal-shell-container .terminal-wrapper :deep(.xterm) {
  padding: 14px;
}

.terminal-shell-container .terminal-wrapper :deep(.xterm-viewport),
.terminal-shell-container .terminal-wrapper :deep(.xterm-screen) {
  background: #ffffff !important;
}

.terminal-shell-container .terminal-loading-overlay {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  background: rgba(255, 255, 255, 0.92) !important;
  border-radius: 8px;
  z-index: 10;
  color: #2563eb;
  font-size: 14px;
  gap: 12px;
}

.terminal-loading-overlay .el-icon {
  font-size: 32px;
}

.terminal-iframe {
  width: 100%;
  height: 100%;
  border: none;
}

/* 日志对话框样式 */
.logs-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 16px;
  padding: 12px;
  background: #f5f7fa;
  border-radius: 8px;
}

.logs-wrapper {
  width: 100%;
  height: 500px;
  overflow: auto;
  background: #1e1e1e;
  border-radius: 8px;
  padding: 16px;
}

.logs-content {
  margin: 0;
  font-family: 'Monaco', 'Menlo', 'Consolas', monospace;
  font-size: 13px;
  line-height: 1.6;
  color: #d4af37;
  white-space: pre-wrap;
  word-wrap: break-word;
}

.logs-loading {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 100%;
  color: #409eff;
  font-size: 16px;
  gap: 16px;
}

.logs-loading .el-icon {
  font-size: 32px;
}

.detail-content {
  max-height: 600px;
  overflow-y: auto;
}

.detail-section {
  margin-bottom: 24px;
  padding-bottom: 24px;
  border-bottom: 1px solid #e4e7ed;
}

.detail-section:last-child {
  border-bottom: none;
}

.section-title {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 16px;
}

.info-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 16px;
}

.info-item {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.info-item.full-width {
  grid-column: 1 / -1;
}

.info-label {
  font-size: 13px;
  color: #909399;
  font-weight: 500;
}

.info-value {
  font-size: 14px;
  color: #303133;
}

.tags-container {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.tag-item {
  margin: 0;
}

.annotations-container {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.annotation-item {
  display: flex;
  gap: 12px;
  padding: 8px 12px;
  background: #f5f7fa;
  border-radius: 4px;
}

.annotation-key {
  font-size: 13px;
  font-weight: 500;
  color: #606266;
  min-width: 200px;
}

.annotation-value {
  font-size: 13px;
  color: #909399;
  word-break: break-all;
}

.images-container {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.image-item {
  padding: 8px 12px;
  background: #f5f7fa;
  border-radius: 4px;
}

.image-name {
  font-size: 13px;
  color: #303133;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
}

.image-in-cell, .port-in-cell {
  font-size: 12px;
  color: #606266;
  padding: 2px 0;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
}

.yaml-editor-wrapper {
  display: flex;
  border: 1px solid #333;
  border-radius: 8px;
  overflow: hidden;
  background-color: #000000;
}

.yaml-line-numbers {
  background-color: #0a0a0a;
  color: #666;
  padding: 16px 8px;
  text-align: right;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
  user-select: none;
  overflow: hidden;
  min-width: 40px;
  border-right: 1px solid #333;
}

.line-number {
  height: 20.8px;
  line-height: 1.6;
}

.yaml-textarea {
  flex: 1;
  background-color: #000000;
  color: #d4af37;
  border: none;
  outline: none;
  padding: 16px;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
  resize: vertical;
  min-height: 400px;
}

.yaml-textarea::placeholder {
  color: #555;
}

.yaml-textarea:focus {
  outline: none;
}

/* 响应式设计 */
@media (max-width: 1400px) {
  .search-inputs {
    flex-wrap: wrap;
  }
}

@media (max-width: 768px) {
  .filter-select {
    width: 100%;
  }
}

/* 工作负载编辑对话框 - 白金风格 */
.workload-edit-dialog :deep(.el-dialog__wrapper) {
  overflow: hidden;
}

.workload-edit-dialog :deep(.el-dialog) {
  background: #ffffff;
  border: 1px solid #e8e8e8;
  border-radius: 16px;
  overflow: hidden;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.1);
  margin: auto;
  max-height: calc(100vh - 100px);
  display: flex;
  flex-direction: column;
}

.workload-edit-dialog :deep(.el-dialog__header) {
  background: #d4af37;
  border-bottom: 2px solid #c9a227;
  padding: 24px 32px;
  margin: 0;
  position: relative;
}

.workload-edit-dialog :deep(.el-dialog__header::before) {
  display: none;
}

.workload-edit-dialog :deep(.el-dialog__title) {
  font-size: 20px;
  font-weight: 700;
  color: #1a1a1a;
  letter-spacing: 0.5px;
  font-family: 'Helvetica Neue', Arial, sans-serif;
}

.workload-edit-dialog :deep(.el-dialog__headerbtn .el-dialog__close) {
  color: #1a1a1a;
  font-size: 20px;
  transition: all 0.3s ease;
  font-weight: bold;
}

.workload-edit-dialog :deep(.el-dialog__headerbtn .el-dialog__close:hover) {
  color: #000000;
  transform: rotate(90deg);
}

.workload-edit-dialog :deep(.el-dialog__body) {
  padding: 0;
  background: #ffffff;
  flex: 1;
  overflow: hidden;
  min-height: 0;
}

.workload-edit-dialog :deep(.el-dialog__footer) {
  padding: 16px 32px;
  background: #ffffff;
  border-top: 1px solid #e8e8e8;
  flex-shrink: 0;
}

.workload-edit-content {
  display: flex;
  height: calc(100vh - 200px);
  max-height: 800px;
  background: #ffffff;
}

.edit-sidebar {
  width: 360px;
  flex-shrink: 0;
  background: linear-gradient(135deg, #fafafa 0%, #f5f5f5 100%);
  border-right: 2px solid #e8e8e8;
  overflow-y: auto;
}

.edit-sidebar::-webkit-scrollbar {
  width: 8px;
}

.edit-sidebar::-webkit-scrollbar-track {
  background: #f5f5f5;
}

.edit-sidebar::-webkit-scrollbar-thumb {
  background: #d4af37;
  border-radius: 4px;
}

.edit-sidebar::-webkit-scrollbar-thumb:hover {
  background: #c9a227;
}

.edit-main {
  flex: 1;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: #ffffff;
}

.edit-main :deep(.el-tabs) {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: transparent;
}

.edit-main :deep(.el-tabs__header) {
  margin: 0;
  background: linear-gradient(135deg, #fafafa 0%, #ffffff 100%);
  border-bottom: 2px solid #e8e8e8;
  padding: 0 32px;
}

.edit-main :deep(.el-tabs__nav-wrap::after) {
  display: none;
}

.edit-main :deep(.el-tabs__item) {
  color: #666;
  font-weight: 500;
  font-size: 15px;
  padding: 0 28px;
  height: 54px;
  line-height: 54px;
  border: none;
  transition: all 0.3s ease;
  letter-spacing: 0.3px;
}

.edit-main :deep(.el-tabs__item:hover) {
  color: #d4af37;
}

.edit-main :deep(.el-tabs__item.is-active) {
  color: #d4af37;
  background: transparent;
  font-weight: 600;
}

.edit-main :deep(.el-tabs__active-bar) {
  height: 3px;
  background: #d4af37;
}

.edit-main :deep(.el-tabs__content) {
  flex: 1;
  overflow-y: auto;
  padding: 0;
  background: transparent;
}

.edit-main :deep(.el-tabs__content)::-webkit-scrollbar {
  width: 10px;
}

.edit-main :deep(.el-tabs__content)::-webkit-scrollbar-track {
  background: #fafafa;
}

.edit-main :deep(.el-tabs__content)::-webkit-scrollbar-thumb {
  background: #d4af37;
  border-radius: 5px;
}

.edit-main :deep(.el-tabs__content)::-webkit-scrollbar-thumb:hover {
  background: #c9a227;
}

/* 调度页面样式 */
.scheduling-tab-content {
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding: 0;
}

.info-panel {
  background: #fff;
  border-radius: 4px;
  overflow: hidden;
}

.panel-header {
  display: flex;
  align-items: center;
  padding: 12px 20px;
  background: #d4af37;
  border-bottom: 1px solid #d4af37;
}

.panel-icon {
  font-size: 18px;
  margin-right: 8px;
}

.panel-title {
  font-size: 16px;
  font-weight: 600;
  color: #ffffff;
  flex: 1;
}

.panel-content {
  padding: 16px;
  background: #ffffff;
}

.placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 450px;
  color: #999;
  font-size: 16px;
  gap: 20px;
  background: #fafafa;
  border-radius: 12px;
  border: 1px dashed #e0e0e0;
}

.placeholder :deep(.el-icon) {
  font-size: 64px;
  opacity: 0.4;
  color: #d4af37;
}

/* 白金风格按钮样式 */
.edit-main :deep(.el-button--primary),
.edit-sidebar :deep(.el-button--primary) {
  background: #d4af37;
  border: none;
  color: #1a1a1a;
  font-weight: 600;
  letter-spacing: 0.3px;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.3);
  transition: all 0.3s ease;
}

.edit-main :deep(.el-button--primary:hover),
.edit-sidebar :deep(.el-button--primary:hover) {
  background: #c9a227;
  box-shadow: 0 4px 12px rgba(212, 175, 55, 0.4);
  transform: translateY(-1px);
}

.edit-main :deep(.el-button--primary:active),
.edit-sidebar :deep(.el-button--primary:active) {
  transform: translateY(0);
}

.edit-main :deep(.el-button--default),
.edit-sidebar :deep(.el-button--default) {
  background: #ffffff;
  border: 1px solid #e0e0e0;
  color: #666;
  font-weight: 500;
  transition: all 0.3s ease;
}

.edit-main :deep(.el-button--default:hover),
.edit-sidebar :deep(.el-button--default:hover) {
  background: #fafafa;
  border-color: #d4af37;
  color: #d4af37;
}

.edit-main :deep(.el-button--danger) {
  background: #ff4d4f;
  border: none;
  color: #ffffff;
  font-weight: 500;
}

.edit-main :deep(.el-button--danger:hover) {
  background: #ff7875;
}

/* 白金风格输入框 */
.edit-main :deep(.el-input__wrapper),
.edit-main :deep(.el-textarea__inner),
.edit-main :deep(.el-select .el-input__wrapper) {
  background: #fafafa;
  border: 1px solid #e0e0e0;
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
  transition: all 0.3s ease;
}

.edit-main :deep(.el-input__wrapper:hover),
.edit-main :deep(.el-textarea__inner:hover),
.edit-main :deep(.el-select .el-input__wrapper:hover) {
  border-color: #d4af37;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05), 0 0 0 3px rgba(212, 175, 55, 0.1);
}

.edit-main :deep(.el-input__wrapper.is-focus),
.edit-main :deep(.el-textarea__inner:focus),
.edit-main :deep(.el-select .el-input__wrapper.is-focus) {
  border-color: #d4af37;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05), 0 0 0 4px rgba(212, 175, 55, 0.15);
}

.edit-main :deep(.el-input__inner) {
  color: #333;
  font-weight: 500;
}

.edit-main :deep(.el-input__inner::placeholder) {
  color: #aaa;
}

.edit-main :deep(.el-textarea__inner) {
  color: #333;
  background: #fafafa;
}

.edit-main :deep(.el-select .el-input__inner) {
  color: #333;
}

/* 白金风格标签 */
.edit-main :deep(.el-tag) {
  background: rgba(212, 175, 55, 0.1);
  border: 1px solid #d4af37;
  color: #d4af37;
  font-weight: 600;
}

.edit-main :deep(.el-tag--success) {
  background: rgba(82, 196, 26, 0.1);
  border-color: #52c41a;
  color: #52c41a;
}

.edit-main :deep(.el-tag--warning) {
  background: rgba(250, 173, 20, 0.1);
  border-color: #faad14;
  color: #faad14;
}

.edit-main :deep(.el-tag--danger) {
  background: rgba(255, 77, 79, 0.1);
  border-color: #ff4d4f;
  color: #ff4d4f;
}

/* 白金风格表单 */
.edit-main :deep(.el-form-item__label) {
  color: #333;
  font-weight: 600;
  font-size: 14px;
  letter-spacing: 0.3px;
}

.edit-main :deep(.el-checkbox__label) {
  color: #333;
  font-weight: 500;
}

.edit-main :deep(.el-checkbox__input.is-checked .el-checkbox__inner) {
  background: #d4af37;
  border-color: #d4af37;
}

/* 白金风格表格 */
.edit-main :deep(.el-table) {
  background: #ffffff;
  color: #333;
}

.edit-main :deep(.el-table th) {
  background: linear-gradient(135deg, #fafafa 0%, #ffffff 100%);
  color: #333;
  font-weight: 600;
  border-bottom: 2px solid #e8e8e8;
}

.edit-main :deep(.el-table tr) {
  transition: all 0.3s ease;
}

.edit-main :deep(.el-table tr:hover) {
  background: #fafafa;
}

.edit-main :deep(.el-table td) {
  border-bottom: 1px solid #f0f0f0;
}

/* 白金风格折叠面板 */
.edit-main :deep(.el-collapse-item__header) {
  background: linear-gradient(135deg, #fafafa 0%, #ffffff 100%);
  border: 1px solid #e8e8e8;
  color: #333;
  font-weight: 600;
  transition: all 0.3s ease;
}

.edit-main :deep(.el-collapse-item__header:hover) {
  background: #ffffff;
  border-color: #d4af37;
}

.edit-main :deep(.el-collapse-item__wrap) {
  background: #ffffff;
  border: none;
}

/* 白金风格开关 */
.edit-main :deep(.el-switch.is-checked .el-switch__core) {
  background: #d4af37;
  border-color: #d4af37;
}

/* 白金风格选择器下拉 */
.edit-main :deep(.el-select-dropdown) {
  background: #ffffff;
  border: 1px solid #e8e8e8;
}

.edit-main :deep(.el-select-dropdown__item) {
  color: #333;
}

.edit-main :deep(.el-select-dropdown__item:hover) {
  background: #fafafa;
  color: #d4af37;
}

.edit-main :deep(.el-select-dropdown__item.is-selected) {
  background: rgba(212, 175, 55, 0.1);
  color: #d4af37;
}

/* 白金风格数字输入框 */
.edit-main :deep(.el-input-number .el-input__wrapper) {
  background: #fafafa;
  border: 1px solid #e0e0e0;
}

.edit-main :deep(.el-input-number__decrease),
.edit-main :deep(.el-input-number__increase) {
  background: #f5f5f5;
  border-left: 1px solid #e0e0e0;
  color: #d4af37;
}

.edit-main :deep(.el-input-number__decrease:hover),
.edit-main :deep(.el-input-number__increase:hover) {
  color: #c9a227;
}

/* 创建工作负载弹窗样式 */
.yaml-create-mode {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.yaml-editor-container {
  border: 1px solid #dcdfe6;
  border-radius: 8px;
  overflow: hidden;
  background: #fafbfc;
}

.yaml-create-mode .yaml-editor-wrapper {
  max-height: 500px;
  overflow: hidden;
}

.create-workload-dialog :deep(.el-dialog__footer) {
  padding: 16px 20px;
  border-top: 1px solid #ebeef5;
}

/* Pod 操作菜单样式 */
.pod-action-menu {
  min-width: 200px;
}

.container-actions {
  margin-bottom: 12px;
}

.container-actions:last-of-type {
  margin-bottom: 0;
}

.container-name {
  font-size: 12px;
  font-weight: 600;
  color: #909399;
  padding: 4px 8px;
  background: #f5f7fa;
  border-radius: 4px;
  margin-bottom: 6px;
}

.container-menu-items {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  cursor: pointer;
  border-radius: 4px;
  transition: all 0.2s ease;
  font-size: 14px;
  color: #606266;
}

.menu-item:hover {
  background: #f5f7fa;
  color: #d4af37;
}

.menu-item.danger {
  color: #f56c6c;
}

.menu-item.danger:hover {
  background: #fef0f0;
  color: #f56c6c;
}

.menu-item .el-icon {
  font-size: 16px;
}

.menu-error {
  text-align: center;
  padding: 20px;
  color: #909399;
  font-size: 14px;
}

.selected-count {
  background: #ffffff !important;
  color: #111827 !important;
  border-color: #111827 !important;
  box-shadow: none !important;
}

.selected-count::before {
  background: #111827 !important;
  box-shadow: none !important;
}

.modern-table :deep(.el-checkbox__inner) {
  border-color: #111827 !important;
  box-shadow: none !important;
}

.modern-table :deep(.el-checkbox__input.is-checked .el-checkbox__inner),
.modern-table :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner) {
  background: #111827 !important;
  border-color: #111827 !important;
}

.search-icon,
.header-icon-blue,
.workload-type-icon-gold,
.golden-text,
.label-icon,
.age-icon,
.action-btn:not(.danger),
.action-dropdown-menu :deep(.el-dropdown-menu__item .el-icon),
.action-dropdown-menu :deep(.el-dropdown-menu__item:hover),
.action-dropdown-menu :deep(.el-dropdown-menu__item:hover .el-icon),
.placeholder :deep(.el-icon),
.menu-item:hover {
  color: #111827 !important;
}

.workload-icon-wrapper,
.workload-type-icon-box,
.paused-icon-wrapper {
  background: #f5f7fa !important;
  color: #111827 !important;
  border: 1px solid #dcdfe6 !important;
  box-shadow: none !important;
}

.workload-icon {
  color: #111827 !important;
}

.label-count {
  background: #f5f7fa !important;
  color: #111827 !important;
  border-color: #dcdfe6 !important;
}

.label-cell:hover .label-icon,
.label-cell:hover .label-count {
  color: #111827 !important;
  background: #eef0f3 !important;
  border-color: #dcdfe6 !important;
}

.pod-count {
  color: #111827 !important;
}

.label-dialog :deep(.el-dialog__header),
.yaml-dialog :deep(.el-dialog__header),
.workload-edit-dialog :deep(.el-dialog__header) {
  background: #ffffff !important;
  color: #111827 !important;
  border-bottom: 1px solid #e4e7ed !important;
}

.label-dialog :deep(.el-dialog__title),
.yaml-dialog :deep(.el-dialog__title),
.workload-edit-dialog :deep(.el-dialog__title),
.workload-edit-dialog :deep(.el-dialog__headerbtn .el-dialog__close) {
  color: #111827 !important;
}

.label-key-wrapper,
.edit-main :deep(.el-tag) {
  background: #f5f7fa !important;
  color: #111827 !important;
  border-color: #dcdfe6 !important;
  box-shadow: none !important;
}

.label-key-wrapper:hover {
  background: #eef0f3 !important;
  border-color: #111827 !important;
  box-shadow: none !important;
}

.logs-wrapper,
.yaml-editor-wrapper,
.yaml-textarea {
  background: #ffffff !important;
  color: #111827 !important;
  border-color: #dcdfe6 !important;
}

.logs-content {
  color: #111827 !important;
}

.yaml-line-numbers {
  background: #f5f7fa !important;
  color: #606266 !important;
  border-right-color: #e4e7ed !important;
}

.edit-sidebar::-webkit-scrollbar-thumb,
.edit-main :deep(.el-tabs__content)::-webkit-scrollbar-thumb {
  background: #c0c4cc !important;
}

.edit-main :deep(.el-tabs__item:hover),
.edit-main :deep(.el-tabs__item.is-active),
.edit-main :deep(.el-select-dropdown__item:hover),
.edit-main :deep(.el-select-dropdown__item.is-selected),
.edit-main :deep(.el-input-number__decrease),
.edit-main :deep(.el-input-number__increase) {
  color: #111827 !important;
}

.edit-main :deep(.el-tabs__active-bar) {
  background: #111827 !important;
}

.panel-header {
  background: #f5f7fa !important;
  border-bottom-color: #dcdfe6 !important;
}

.panel-title {
  color: #111827 !important;
}

.edit-main :deep(.el-button--primary),
.edit-sidebar :deep(.el-button--primary) {
  background: #000000 !important;
  border-color: #000000 !important;
  color: #ffffff !important;
  box-shadow: none !important;
}

.edit-main :deep(.el-button--primary:hover),
.edit-sidebar :deep(.el-button--primary:hover) {
  background: #333333 !important;
  border-color: #333333 !important;
  box-shadow: none !important;
}

.edit-main :deep(.el-input__wrapper:hover),
.edit-main :deep(.el-textarea__inner:hover),
.edit-main :deep(.el-select .el-input__wrapper:hover),
.edit-main :deep(.el-input__wrapper.is-focus),
.edit-main :deep(.el-textarea__inner:focus),
.edit-main :deep(.el-select .el-input__wrapper.is-focus) {
  border-color: #111827 !important;
  box-shadow: 0 0 0 2px rgba(17, 24, 39, 0.08) !important;
}

.edit-main :deep(.el-checkbox__input.is-checked .el-checkbox__inner),
.edit-main :deep(.el-switch.is-checked .el-switch__core) {
  background: #111827 !important;
  border-color: #111827 !important;
}

.detail-toolbar {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 12px;
}

.resource-monitor-dialog :deep(.el-dialog__body) {
  padding: 0;
}

.resource-monitor-body {
  scroll-padding-top: 60px;
  font-variant-numeric: tabular-nums;
  max-height: calc(94vh - 155px);
  padding: 0 8px 16px;
  overflow: auto;
}

.resource-monitor-dialog.is-fullscreen .resource-monitor-body { max-height: calc(100dvh - 155px); }
.resource-monitor-body :deep(.monitor-metric-label) { color: var(--el-text-color-regular); }
.monitor-window-actions { display: flex; gap: 8px; margin-left: auto; }
.monitor-controls-row { padding-top: 14px; }
.monitor-view-tabs { position: sticky; top: 0; z-index: 2; background: var(--el-bg-color); }
.monitor-view-tabs :deep(.el-tabs__header) { margin: 0 0 10px; }
.monitor-view-tabs :deep(.el-tabs__content) { display: none; }
.monitor-scope-note { font-size: 12px; color: var(--el-text-color-secondary); margin-bottom: 8px; }
.monitor-scope-note summary { cursor: pointer; }
.monitor-pod-summary { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; }
@media (max-width: 768px) {
  .resource-monitor-body { max-height: calc(94dvh - 210px); padding: 0 0 12px; }
  .resource-monitor-dialog.is-fullscreen .resource-monitor-body { max-height: calc(100dvh - 210px); }
  .monitor-section-title-row { flex-wrap: wrap; }
  .monitor-dialog-header { align-items: flex-start; }
  .monitor-heading { width: 100%; }
  .monitor-heading span { white-space: normal !important; overflow-wrap: anywhere; }
}

.monitor-overview-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin: 12px 0;
}

.monitor-metric {
  min-height: 112px;
  padding: 12px;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  background: #ffffff;
}

.monitor-metric-label,
.monitor-metric-sub,
.monitor-section-subtitle {
  color: #909399;
  font-size: 12px;
}

.monitor-metric-value {
  margin: 6px 0;
  color: #111827;
  font-size: 20px;
  font-weight: 700;
  line-height: 28px;
}

.monitor-section {
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid #ebeef5;
}

.monitor-section-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}

.monitor-section-title {
  color: #111827;
  font-size: 14px;
  font-weight: 700;
}

.monitor-section-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.monitor-chart-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin: -2px 0 8px;
  color: #606266;
  font-size: 12px;
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  line-height: 18px;
  white-space: nowrap;
}

.legend-item i {
  display: inline-block;
  width: 18px;
  height: 3px;
  border-radius: 999px;
}

.legend-cpu i {
  background: #111827;
}

.legend-memory i {
  background: #409eff;
}

.legend-ready i {
  background: #67c23a;
}

.legend-desired i {
  background: #e6a23c;
}

.monitor-history-chart {
  height: 380px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
}

.monitor-table {
  border: 1px solid #ebeef5;
  border-radius: 8px;
}

.monitor-dialog-header {
  flex-wrap: wrap;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding-right: 28px;
}

.monitor-sample-warning { display: block; color: #a65e00; font-size: 11px; }
.monitor-heading { display: flex; flex-direction: column; gap: 5px; min-width: 0; }
.monitor-heading small { color: #606266; font-size: 12px; font-weight: normal; }

.monitor-dialog-header span {
  min-width: 0;
  overflow: hidden;
  color: #111827;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.condition-list,
.distribution-list,
.event-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.condition-row,
.distribution-row,
.event-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  background: #ffffff;
}

.condition-row span {
  display: block;
  margin-top: 2px;
  color: #909399;
  font-size: 12px;
}

.event-row {
  justify-content: flex-start;
}

.event-content {
  min-width: 0;
}

.event-content p {
  margin: 4px 0;
  color: #606266;
  line-height: 1.45;
}

.event-content span {
  color: #909399;
  font-size: 12px;
}

.compact-actions {
  justify-content: center;
  gap: 4px;
  padding-right: 0;
}

.compact-actions .action-btn {
  padding: 4px;
}

.danger-menu-text {
  color: #f56c6c;
}

:global(.workload-action-popper) {
  min-width: 112px;
}

@media (max-width: 768px) {
  .monitor-overview-grid {
    grid-template-columns: 1fr;
  }

  .monitor-section-title-row {
    align-items: flex-start;
    flex-direction: column;
  }
}

@media (max-width: 1180px) {
  .monitor-overview-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

</style>
