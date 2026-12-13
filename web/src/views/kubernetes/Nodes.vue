<template>
  <div class="nodes-container">
    <!-- 页面头部 -->
    <KubernetesPageHeader title="节点管理" description="管理 Kubernetes 集群节点，监控节点状态和资源使用" :icon="Monitor">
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
        <el-button link @click="openMyPermissions">我的权限</el-button>
        <el-button class="black-button" @click="refreshAccess(); loadNodes()">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </template>
    </KubernetesPageHeader>

    <!-- 统计卡片 -->
    <div class="stats-grid">
      <div class="stat-card">
        <div class="stat-icon stat-icon-blue">
          <el-icon><Monitor /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">节点总数</div>
          <div class="stat-value">{{ nodeList.length }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-green">
          <el-icon><CircleCheck /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">运行正常</div>
          <div class="stat-value">{{ readyNodeCount }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-orange">
          <el-icon><Odometer /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">Pod总数</div>
          <div class="stat-value">{{ totalPodCount }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon stat-icon-purple">
          <el-icon><Cpu /></el-icon>
        </div>
        <div class="stat-content">
          <div class="stat-label">总CPU核数</div>
          <div class="stat-value">{{ totalCPUCores }}</div>
        </div>
      </div>
    </div>

    <!-- 页面标题和操作按钮 -->
    <el-alert v-if="accessError" :title="`权限加载失败：${accessError}`" type="warning" show-icon :closable="false" style="margin-bottom: 12px" />
    <el-alert v-else-if="resourceAccess && !can('nodes.view')" title="当前账号没有节点查看权限，可前往「我的权限」查看授权范围。" type="info" show-icon :closable="false" style="margin-bottom: 12px" />

    <!-- 搜索和筛选 -->
    <div class="search-bar k8s-page-toolbar">
      <div class="search-inputs">
        <el-input
          v-model="searchName"
          placeholder="搜索节点名称..."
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
          v-model="searchStatus"
          placeholder="节点状态"
          clearable
          @change="handleSearch"
          class="filter-select"
        >
          <template #prefix>
            <el-icon class="search-icon"><CircleCheck /></el-icon>
          </template>
          <el-option label="正常" value="Ready" />
          <el-option label="异常" value="NotReady" />
        </el-select>

        <el-select
          v-model="searchRole"
          placeholder="节点角色"
          clearable
          @change="handleSearch"
          class="filter-select"
        >
          <template #prefix>
            <el-icon class="search-icon"><User /></el-icon>
          </template>
          <el-option label="Master" value="master" />
          <el-option label="Control Plane" value="control-plane" />
          <el-option label="Worker" value="worker" />
        </el-select>

      </div>
    </div>

    <!-- 批量操作栏 -->
    <div v-if="selectedNodes.length > 0 && canBatchNodes" class="batch-actions-bar">
      <div class="batch-actions-left">
        <el-checkbox
          v-model="selectAllCurrentPage"
          :indeterminate="isIndeterminate"
          @change="handleSelectAllCurrentPage"
        >
          <span class="selected-count">已选择 {{ selectedNodes.length }} 个节点</span>
        </el-checkbox>
      </div>
      <div class="batch-actions-right">
        <el-button type="primary" :icon="PriceTag" v-if="can('nodes.update')" @click="showBatchLabelsDialog" plain>
          批量打标签
        </el-button>
        <el-button type="warning" :icon="WarnTriangleFilled" v-if="can('nodes.update')" @click="showBatchTaintsDialog" plain>
          批量设置污点
        </el-button>
        <el-button type="info" :icon="CircleClose" :loading="draining" v-if="can('nodes.drain')" @click="handleBatchDrain" plain>
          批量排空
        </el-button>
        <el-button type="warning" :icon="Warning" v-if="can('nodes.update')" @click="handleBatchCordon" plain>
          批量不可调度
        </el-button>
        <el-button type="success" :icon="CircleCheck" v-if="can('nodes.update')" @click="handleBatchUncordon" plain>
          批量可调度
        </el-button>
        <el-button type="danger" :icon="Delete" v-if="can('nodes.delete')" @click="handleBatchDelete" plain>
          批量删除
        </el-button>
        <el-button @click="clearSelection">取消选择</el-button>
      </div>
    </div>

    <!-- 节点列表 -->
    <div class="table-wrapper">
      <el-table
        ref="nodeTableRef"
        :data="paginatedNodeList"
        v-loading="loading"
        class="modern-table"
        size="default"
        :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
        :row-style="{ height: '56px' }"
        :cell-style="{ padding: '8px 0' }"
        @selection-change="handleSelectionChange"
      >
      <el-table-column v-if="canBatchNodes" type="selection" width="55" fixed="left" />
      <el-table-column label="节点名称" min-width="180" fixed="left">
        <template #header>
          <span class="header-with-icon">
            <el-icon class="header-icon header-icon-blue"><Monitor /></el-icon>
            节点名称
          </span>
        </template>
        <template #default="{ row }">
          <div class="node-name-cell">
            <div class="node-icon-wrapper">
              <el-icon class="node-icon" :size="16"><Platform /></el-icon>
            </div>
            <div class="node-name-content">
              <div class="node-name link-text" @click="goToNodeDetail(row)">{{ row.name }}</div>
              <div class="node-ip">{{ row.internalIP }}</div>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="状态" min-width="90" align="center">
        <template #default="{ row }">
          <el-tag
            :type="row.status === 'Ready' ? 'success' : 'danger'"
            effect="dark"
            size="small"
            class="status-tag"
          >
            {{ row.status === 'Ready' ? '正常' : '异常' }}
          </el-tag>
        </template>
      </el-table-column>

      <el-table-column label="角色" min-width="100" align="center">
        <template #default="{ row }">
          <div :class="['role-badge', 'role-' + (row.roles || 'worker')]">
            <el-icon :size="13"><User /></el-icon>
            <span>{{ getRoleText(row.roles) }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="Kubelet版本" min-width="110">
        <template #default="{ row }">
          <div class="version-cell">
            <el-icon class="version-icon" :size="13"><InfoFilled /></el-icon>
            <span class="version-text">{{ row.version || '-' }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="标签" min-width="85" align="center">
        <template #default="{ row }">
          <div class="label-cell" @click="showLabels(row)">
            <div class="label-badge-wrapper">
              <span class="label-count">{{ Object.keys(row.labels || {}).length }}</span>
              <el-icon class="label-icon" :size="14"><PriceTag /></el-icon>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="运行时间" min-width="110">
        <template #default="{ row }">
          <div class="age-cell">
            <el-icon class="age-icon" :size="13"><Clock /></el-icon>
            <span>{{ row.age || '-' }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="CPU" min-width="130">
        <template #default="{ row }">
          <div class="resource-cell">
            <div class="resource-icon resource-icon-cpu">
              <el-icon :size="14"><Cpu /></el-icon>
            </div>
            <span class="resource-value">{{ formatCPUWithUsage(row) }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="内存" min-width="130">
        <template #default="{ row }">
          <div class="resource-cell">
            <div class="resource-icon resource-icon-memory">
              <el-icon :size="14"><Coin /></el-icon>
            </div>
            <span class="resource-value">{{ formatMemoryWithUsage(row) }}</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="Pod数量" min-width="95" align="center">
        <template #default="{ row }">
          <div class="pod-count-cell">
            <span class="pod-count">{{ row.podCount ?? 0 }}/{{ row.podCapacity ?? 0 }}</span>
            <span class="pod-label">Pods</span>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="调度" min-width="90" align="center">
        <template #default="{ row }">
          <el-tag
            :type="row.schedulable ? 'success' : 'warning'"
            effect="dark"
            size="small"
          >
            {{ row.schedulable ? '可调度' : '不可' }}
          </el-tag>
        </template>
      </el-table-column>

      <el-table-column label="污点" min-width="90" align="center">
        <template #default="{ row }">
          <div class="taint-cell" @click="showTaints(row)">
            <div class="taint-badge-wrapper">
              <el-icon class="taint-icon" :size="14"><WarnTriangleFilled /></el-icon>
              <span class="taint-count">{{ row.taintCount ?? 0 }}</span>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="操作" width="75" fixed="right" align="center">
        <template #default="{ row }">
          <el-dropdown v-if="can('nodes.view') || canBatchNodes || can('nodes.shell')" trigger="click" @command="(command: string) => handleActionCommand(command, row)">
            <el-button link class="action-btn">
              <el-icon :size="18"><Edit /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu class="action-dropdown-menu">
                <el-dropdown-item v-if="can('nodes.view')" command="aiops">
                  <el-icon><MagicStick /></el-icon>
                  <span>AI 穿透研判</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.shell')" command="shell">
                  <el-icon><Monitor /></el-icon>
                  <span>Shell</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.view')" command="monitor">
                  <el-icon><DataAnalysis /></el-icon>
                  <span>监控</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.view')" command="yaml">
                  <el-icon><Document /></el-icon>
                  <span>YAML</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.drain')" command="drain" divided>
                  <el-icon><CircleClose /></el-icon>
                  <span>节点排空</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.update')" command="cordon">
                  <el-icon><Warning /></el-icon>
                  <span>设为不可调度</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.update')" command="uncordon">
                  <el-icon><CircleCheck /></el-icon>
                  <span>设为可调度</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="can('nodes.delete')" command="delete" divided class="danger-item">
                  <el-icon><Delete /></el-icon>
                  <span>删除</span>
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </template>
      </el-table-column>
    </el-table>

      <!-- 分页 -->
      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :page-sizes="[10, 20, 50, 100]"
          :total="filteredNodeList.length"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>

    <!-- 标签弹窗 -->
    <el-dialog
      v-model="labelDialogVisible"
      :title="labelEditMode ? '编辑节点标签' : '节点标签'"
      width="850px"
      class="label-dialog"
      :close-on-click-modal="!labelEditMode"
    >
      <div class="label-dialog-content">
        <!-- 编辑模式 -->
        <div v-if="labelEditMode" class="label-edit-container">
          <div class="label-edit-header">
            <div class="label-edit-info">
              <el-icon class="info-icon"><InfoFilled /></el-icon>
              <span>编辑 {{ selectedNode?.name }} 的标签</span>
            </div>
            <div class="label-edit-count">
              共 {{ editLabelList.length }} 个标签
            </div>
          </div>

          <div class="label-edit-list">
            <div v-for="(label, index) in editLabelList" :key="index" class="label-edit-row">
              <div class="label-row-number">{{ index + 1 }}</div>
              <div class="label-row-content">
                <div class="label-input-group">
                  <div class="label-input-wrapper">
                    <span class="label-input-label">Key</span>
                    <el-input
                      v-model="label.key"
                      placeholder="如: app"
                      size="default"
                      class="label-edit-input"
                    />
                  </div>
                  <span class="label-separator">=</span>
                  <div class="label-input-wrapper">
                    <span class="label-input-label">Value</span>
                    <el-input
                      v-model="label.value"
                      placeholder="可为空"
                      size="default"
                      class="label-edit-input"
                    />
                  </div>
                </div>
              </div>
              <el-button
                type="danger"
                :icon="Delete"
                size="default"
                @click="removeEditLabel(index)"
                class="remove-btn"
                circle
              />
            </div>
            <div v-if="editLabelList.length === 0" class="empty-labels">
              <el-icon class="empty-icon"><PriceTag /></el-icon>
              <p>暂无标签</p>
              <span>点击下方按钮添加新标签</span>
            </div>
          </div>

          <el-button
            type="primary"
            :icon="Plus"
            @click="addEditLabel"
            class="add-label-btn"
            plain
          >
            添加标签
          </el-button>
        </div>

        <!-- 查看模式 -->
        <el-table v-else :data="labelList" class="label-table" max-height="500">
          <el-table-column prop="key" label="Key" min-width="200">
            <template #default="{ row }">
              <div class="label-key-wrapper" @click="copyToClipboard(row.key, 'Key')">
                <span class="label-key-text">{{ row.key }}</span>
                <el-icon class="copy-icon"><CopyDocument /></el-icon>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="value" label="Value" min-width="200">
            <template #default="{ row }">
              <span class="label-value">{{ row.value || '-' }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <template #footer>
        <div class="dialog-footer">
          <template v-if="labelEditMode">
            <el-button @click="cancelLabelEdit" size="large">取消</el-button>
            <el-button type="primary" v-if="can('nodes.update')" @click="saveLabels" :loading="labelSaving" size="large" class="save-btn">
              <el-icon v-if="!labelSaving"><Check /></el-icon>
              {{ labelSaving ? '保存中...' : '保存更改' }}
            </el-button>
          </template>
          <template v-else>
            <el-button @click="labelDialogVisible = false" size="large">关闭</el-button>
            <el-button type="primary" v-if="can('nodes.update')" @click="startLabelEdit" :icon="Edit" size="large" class="edit-btn">
              编辑标签
            </el-button>
          </template>
        </div>
      </template>
    </el-dialog>

    <!-- 污点弹窗 -->
    <el-dialog
      v-model="taintDialogVisible"
      :title="taintEditMode ? '编辑节点污点' : '节点污点'"
      width="900px"
      class="taint-dialog"
      :close-on-click-modal="!taintEditMode"
    >
      <div class="taint-dialog-content">
        <!-- 编辑模式 -->
        <div v-if="taintEditMode" class="taint-edit-container">
          <div class="taint-edit-header">
            <div class="taint-edit-info">
              <el-icon class="info-icon"><WarnTriangleFilled /></el-icon>
              <span>编辑 {{ selectedNode?.name }} 的污点</span>
            </div>
            <div class="taint-edit-count">
              共 {{ editTaintList.length }} 个污点
            </div>
          </div>

          <div class="taint-edit-list">
            <div v-for="(taint, index) in editTaintList" :key="index" class="taint-edit-row">
              <div class="taint-row-number">{{ index + 1 }}</div>
              <div class="taint-row-content">
                <div class="taint-input-group">
                  <div class="taint-input-wrapper">
                    <span class="taint-input-label">Key</span>
                    <el-input
                      v-model="taint.key"
                      placeholder="如: key1"
                      size="default"
                      class="taint-edit-input"
                    />
                  </div>
                  <span class="taint-separator">=</span>
                  <div class="taint-input-wrapper">
                    <span class="taint-input-label">Value</span>
                    <el-input
                      v-model="taint.value"
                      placeholder="可选"
                      size="default"
                      class="taint-edit-input"
                    />
                  </div>
                  <span class="taint-separator">:</span>
                  <div class="taint-effect-wrapper">
                    <span class="taint-input-label">Effect</span>
                    <el-select
                      v-model="taint.effect"
                      placeholder="选择"
                      size="default"
                      class="taint-effect-select"
                    >
                      <el-option label="NoSchedule" value="NoSchedule">
                        <div class="effect-option">
                          <el-tag type="warning" size="small" effect="plain">NoSchedule</el-tag>
                          <span class="effect-desc">Pod 不会被调度</span>
                        </div>
                      </el-option>
                      <el-option label="PreferNoSchedule" value="PreferNoSchedule">
                        <div class="effect-option">
                          <el-tag type="info" size="small" effect="plain">PreferNoSchedule</el-tag>
                          <span class="effect-desc">尽量不调度</span>
                        </div>
                      </el-option>
                      <el-option label="NoExecute" value="NoExecute">
                        <div class="effect-option">
                          <el-tag type="danger" size="small" effect="plain">NoExecute</el-tag>
                          <span class="effect-desc">驱逐已有 Pod</span>
                        </div>
                      </el-option>
                    </el-select>
                  </div>
                </div>
              </div>
              <el-button
                type="danger"
                :icon="Delete"
                size="default"
                @click="removeEditTaint(index)"
                class="remove-btn"
                circle
              />
            </div>
            <div v-if="editTaintList.length === 0" class="empty-taints">
              <el-icon class="empty-icon"><WarnTriangleFilled /></el-icon>
              <p>暂无污点</p>
              <span>点击下方按钮添加新污点</span>
            </div>
          </div>

          <el-button
            type="primary"
            :icon="Plus"
            @click="addEditTaint"
            class="add-taint-btn"
            plain
          >
            添加污点
          </el-button>
        </div>

        <!-- 查看模式 -->
        <el-table v-else :data="taintList" class="taint-table" max-height="500">
          <el-table-column prop="key" label="Key" min-width="200">
            <template #default="{ row }">
              <div class="taint-key-wrapper" @click="copyToClipboard(row.key, 'Key')">
                <span class="taint-key-text">{{ row.key }}</span>
                <el-icon class="copy-icon"><CopyDocument /></el-icon>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="value" label="Value" min-width="200">
            <template #default="{ row }">
              <span class="taint-value">{{ row.value || '-' }}</span>
            </template>
          </el-table-column>
          <el-table-column prop="effect" label="Effect" width="120" align="center">
            <template #default="{ row }">
              <el-tag :type="getEffectTagType(row.effect)" class="effect-tag">
                {{ row.effect }}
              </el-tag>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <template #footer>
        <div class="dialog-footer">
          <template v-if="taintEditMode">
            <el-button @click="cancelTaintEdit" size="large">取消</el-button>
            <el-button type="primary" v-if="can('nodes.update')" @click="saveTaints" :loading="taintSaving" size="large" class="save-btn">
              <el-icon v-if="!taintSaving"><Check /></el-icon>
              {{ taintSaving ? '保存中...' : '保存更改' }}
            </el-button>
          </template>
          <template v-else>
            <el-button @click="taintDialogVisible = false" size="large">关闭</el-button>
            <el-button type="primary" v-if="can('nodes.update')" @click="startTaintEdit" :icon="Edit" size="large" class="edit-btn">
              编辑污点
            </el-button>
          </template>
        </div>
      </template>
    </el-dialog>

    <!-- 批量标签弹窗 -->
    <el-dialog
      v-model="batchLabelDialogVisible"
      title="批量设置节点标签"
      width="700px"
      class="batch-label-dialog"
      :close-on-click-modal="false"
    >
      <div class="batch-label-content">
        <el-alert
          title="将对选中的 {{ selectedNodes.length }} 个节点执行标签操作"
          type="info"
          :closable="false"
          show-icon
          style="margin-bottom: 20px"
        />

        <el-form :model="batchLabelForm" label-width="100px">
          <el-form-item label="操作类型">
            <el-radio-group v-model="batchLabelForm.operation">
              <el-radio value="add">添加标签</el-radio>
              <el-radio value="remove">删除标签</el-radio>
              <el-radio value="replace">替换标签</el-radio>
            </el-radio-group>
            <div class="form-tip">
              添加：仅添加新标签，不覆盖已有标签 | 删除：删除指定标签 | 替换：覆盖指定标签的值
            </div>
          </el-form-item>

          <el-form-item label="标签列表">
            <div class="batch-label-list">
              <div v-for="(label, index) in batchLabelForm.labels" :key="index" class="batch-label-row">
                <el-input
                  v-model="label.key"
                  placeholder="标签键（如: app）"
                  style="width: 200px; margin-right: 10px"
                />
                <span class="label-separator">=</span>
                <el-input
                  v-model="label.value"
                  placeholder="标签值（如: nginx）"
                  style="width: 200px; margin-right: 10px"
                />
                <el-button
                  type="danger"
                  :icon="Delete"
                  circle
                  size="small"
                  @click="removeBatchLabel(index)"
                />
              </div>
              <el-button
                type="primary"
                :icon="Plus"
                @click="addBatchLabel"
                plain
                style="width: 100%; margin-top: 10px"
              >
                添加标签
              </el-button>
            </div>
          </el-form-item>
        </el-form>
      </div>

      <template #footer>
        <el-button @click="batchLabelDialogVisible = false">取消</el-button>
        <el-button type="primary" v-if="can('nodes.update')" @click="handleBatchLabels" :loading="batchLabelSaving">
          确定执行
        </el-button>
      </template>
    </el-dialog>

    <!-- 批量污点弹窗 -->
    <el-dialog
      v-model="batchTaintDialogVisible"
      title="批量设置节点污点"
      width="800px"
      class="batch-taint-dialog"
      :close-on-click-modal="false"
    >
      <div class="batch-taint-content">
        <el-alert
          title="将对选中的 {{ selectedNodes.length }} 个节点执行污点操作"
          type="warning"
          :closable="false"
          show-icon
          style="margin-bottom: 20px"
        />

        <el-form :model="batchTaintForm" label-width="100px">
          <el-form-item label="操作类型">
            <el-radio-group v-model="batchTaintForm.operation">
              <el-radio value="add">添加污点</el-radio>
              <el-radio value="remove">删除污点</el-radio>
            </el-radio-group>
          </el-form-item>

          <el-form-item label="污点列表">
            <div class="batch-taint-list">
              <div v-for="(taint, index) in batchTaintForm.taints" :key="index" class="batch-taint-row">
                <el-input
                  v-model="taint.key"
                  placeholder="键（如: key1）"
                  style="width: 150px; margin-right: 8px"
                />
                <span class="taint-separator">=</span>
                <el-input
                  v-model="taint.value"
                  placeholder="值（可选）"
                  style="width: 150px; margin-right: 8px"
                />
                <span class="taint-separator">:</span>
                <el-select
                  v-model="taint.effect"
                  placeholder="Effect"
                  style="width: 150px; margin-right: 8px"
                >
                  <el-option label="NoSchedule" value="NoSchedule" />
                  <el-option label="PreferNoSchedule" value="PreferNoSchedule" />
                  <el-option label="NoExecute" value="NoExecute" />
                </el-select>
                <el-button
                  type="danger"
                  :icon="Delete"
                  circle
                  size="small"
                  @click="removeBatchTaint(index)"
                />
              </div>
              <el-button
                type="primary"
                :icon="Plus"
                @click="addBatchTaint"
                plain
                style="width: 100%; margin-top: 10px"
              >
                添加污点
              </el-button>
            </div>
          </el-form-item>
        </el-form>
      </div>

      <template #footer>
        <el-button @click="batchTaintDialogVisible = false">取消</el-button>
        <el-button type="primary" v-if="can('nodes.update')" @click="handleBatchTaints" :loading="batchTaintSaving">
          确定执行
        </el-button>
      </template>
    </el-dialog>

    <!-- 批量操作结果弹窗 -->
    <el-dialog
      v-model="batchResultDialogVisible"
      title="节点操作结果"
      width="700px"
      class="batch-result-dialog"
    >
      <div class="batch-result-content">
        <div class="result-summary">
          <el-tag :type="getBatchResultSummary().successCount === getBatchResultSummary().totalCount ? 'success' : 'warning'" size="large">
            成功: {{ getBatchResultSummary().successCount }} / {{ getBatchResultSummary().totalCount }}
          </el-tag>
        </div>
        <el-table :data="batchResults" max-height="400" class="result-table">
          <el-table-column v-if="batchResults.some(result => result.pods?.length)" type="expand">
            <template #default="{ row }">
              <el-table :data="row.pods || []" size="small">
                <el-table-column prop="namespace" label="命名空间" width="150" />
                <el-table-column prop="name" label="Pod" min-width="180" />
                <el-table-column prop="message" label="处理结果 / 阻塞原因" min-width="260" />
              </el-table>
            </template>
          </el-table-column>
          <el-table-column prop="nodeName" label="节点名称" width="200" />
          <el-table-column label="状态" width="100" align="center">
            <template #default="{ row }">
              <el-tag :type="row.success ? 'success' : 'danger'" size="small">
                {{ row.success ? '成功' : '失败' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="message" label="消息" min-width="200" />
        </el-table>
      </div>
      <template #footer>
        <el-button type="primary" @click="batchResultDialogVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <ResourceYamlDialog
      v-model:visible="yamlDialogVisible"
      :target="selectedYamlTarget"
      :readonly="!can('nodes.update')"
      @saved="loadNodes"
    />

    <!-- Shell 终端弹窗 -->
    <el-dialog
      v-model="shellDialogVisible"
      :title="`Shell - ${selectedNode?.name || ''}`"
      width="70%"
      class="shell-dialog"
      @close="handleCloseShell"
      @opened="handleShellOpened"
    >
      <div class="shell-dialog-content">
        <div ref="terminalRef" class="terminal-container"></div>
      </div>
      <template #footer>
        <span></span>
      </template>
    </el-dialog>

    <!-- 节点监控窗口 -->
    <el-dialog
      v-model="monitorDrawerVisible"
      width="min(78vw, 1180px)"
      top="5vh"
      destroy-on-close
      class="node-monitor-dialog"
      @opened="resizeNodeHistoryChart"
      @close="handleCloseNodeMonitor"
    >
      <template #header>
        <div class="monitor-dialog-header">
          <div class="monitor-heading"><span>节点监控 - {{ selectedNode?.name || '' }}</span><small>集群：{{ monitorCluster?.alias || monitorCluster?.name || '—' }}</small></div>
          <MonitorToolbar v-model:interval="monitorInterval" :admin="monitorAdmin" :refreshing="monitorRefreshing" :history-state="monitorHistoryState" :grafana-url="monitorGrafanaUrl" @refresh="refreshNodeMonitor" @configure="monitorDatasourceVisible = true" />
        </div>
      </template>
      <div class="monitor-drawer-body">
        <el-skeleton v-if="monitorLoading" :rows="2" animated />
        <el-empty v-if="!monitorLoading && monitorError && !nodeMonitorOverview" :description="monitorError" />

        <template v-if="monitorDrawerVisible">
          <el-alert v-if="monitorError && nodeMonitorOverview" :title="`刷新失败，以下为上次结果：${monitorError}`" type="warning" :closable="false" />
          <MonitorCapabilityAlert :status="nodeMonitorOverview?.source.metricsStatus" :message="nodeMonitorCapabilityMessage" :version="monitorCluster?.version" @retry="refreshNodeMonitor" />

          <MonitorMetricCards :cards="nodeMonitorCards" />

          <section class="monitor-section">
            <div class="monitor-section-title-row">
              <div class="monitor-section-title">资源趋势</div>
              <el-radio-group v-model="monitorHistoryRange" size="small" :disabled="historyLoading">
                <el-radio-button label="1h">1h</el-radio-button>
                <el-radio-button label="24h">24h</el-radio-button>
                <el-radio-button label="7d">7d</el-radio-button>
                <el-radio-button label="15d">15d</el-radio-button>
              </el-radio-group>
            </div>
            <el-alert v-if="nodeMonitorOverview?.monitoring?.configured && nodeMonitorOverview?.monitoring?.scopeStatus !== 'ready'" :title="nodeMonitorOverview?.monitoring?.message || '历史数据源范围需要管理员确认。'" type="warning" :closable="false" />
            <el-alert v-if="monitorHistoryConfigured === false" title="历史趋势尚未配置" type="info" :closable="false">
              <p>配置当前集群的 Prometheus 数据源后，可查询已采集并保留的节点历史指标。</p>
              <el-button v-if="monitorAdmin" size="small" @click="monitorDatasourceVisible = true">配置 Prometheus</el-button>
              <span v-else>请联系管理员配置。</span>
            </el-alert>
            <MonitorHistoryChart
              v-else
              ref="nodeHistoryChartRef"
              :points="nodeMonitorHistory?.points || []"
              :loading="historyLoading"
              :error="historyError"
              :metrics="nodeMonitorHistory?.metrics"
              mode="node"
              height="340px"
            />
          </section>

          <div v-if="nodeMonitorOverview" class="monitor-detail-grid">
            <section class="monitor-section">
              <div class="monitor-section-title">节点状态</div>
              <div class="condition-list">
                <div v-for="condition in nodeMonitorOverview.conditions" :key="condition.type" class="condition-row">
                  <div>
                    <strong>{{ condition.type }}</strong>
                    <span>{{ condition.reason || '-' }}</span>
                  </div>
                  <el-tag :type="conditionTagType(condition.status)" size="small">{{ condition.status }}</el-tag>
                </div>
              </div>
            </section>

            <section class="monitor-section">
              <div class="monitor-section-title">Pod 分布</div>
              <div v-if="monitorNamespaceRows.length" class="distribution-list">
                <div v-for="item in monitorNamespaceRows" :key="item.name" class="distribution-row">
                  <span>{{ item.name }}</span>
                  <strong>{{ item.count }}</strong>
                </div>
              </div>
              <el-empty v-else description="当前节点暂无 Pod" :image-size="80" />
            </section>
          </div>

          <section class="monitor-section">
            <div class="monitor-section-title">节点事件</div>
            <MonitorEventsList :events="nodeMonitorOverview?.events || []" empty-text="当前节点暂无事件" />
          </section>

        </template>
      </div>
    </el-dialog>
    <ClusterDatasourceDialog v-model="monitorDatasourceVisible" :cluster-id="selectedClusterId" :cluster-name="monitorCluster?.alias || monitorCluster?.name" @saved="monitorDatasourceSaved" />
    <ResourceOperationsDrawer v-model="operationDrawerVisible" :operation-id="currentOperationId" />
  </div>
</template>

<script setup lang="ts">
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import { preferenceField, useKubernetesPreferences } from './composables/useKubernetesPreferences'
import { rememberNodeSnapshot } from './nodeDetailSnapshot'
import { ref, onMounted, computed, onUnmounted, nextTick, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import axios from 'axios'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import MonitorCapabilityAlert from './components/MonitorCapabilityAlert.vue'
import MonitorEventsList from './components/MonitorEventsList.vue'
import MonitorHistoryChart from './components/MonitorHistoryChart.vue'
import MonitorMetricCards from './components/MonitorMetricCards.vue'
import MonitorToolbar from './components/MonitorToolbar.vue'
import ClusterDatasourceDialog from './components/ClusterDatasourceDialog.vue'
import { useMonitorChannel } from './composables/useMonitorChannel'
import { usePermissionStore } from '@/stores/permission'
import { useKubernetesAccess } from './composables/useKubernetesAccess'
import ResourceYamlDialog from './components/ResourceYamlDialog.vue'
import ResourceOperationsDrawer from './components/ResourceOperationsDrawer.vue'
import { newOperationKey, submitResourceAction } from '@/api/resourceOperations'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import {
  Search,
  PriceTag,
  Monitor,
  Platform,
  CircleCheck,
  User,
  InfoFilled,
  Clock,
  Cpu,
  Coin,
  View,
  Odometer,
  Refresh,
  CopyDocument,
  WarnTriangleFilled,
  Edit,
  DataAnalysis,
  Document,
  CircleClose,
  Delete,
  Warning,
  MagicStick,
  Plus,
  Check
} from '@element-plus/icons-vue'
import {
  getClusterList,
  getGrafanaLink,
  getNodeMonitorHistory,
  getNodeMonitorOverview,
  getNodes,
  type Cluster,
  type NodeMonitorHistory,
  type NodeInfo,
  type NodeMonitorOverview,
  type ResourceYamlTarget
} from '@/api/kubernetes'

const loading = ref(false)
const router = useRouter()
const clusterList = ref<Cluster[]>([])
const selectedClusterId = ref<number>()
const { access: resourceAccess, loading: accessLoading, error: accessError, refresh: refreshAccess, can } = useKubernetesAccess(selectedClusterId)
const canBatchNodes = computed(() => ['nodes.update', 'nodes.drain', 'nodes.delete'].some(action => can(action)))
const openMyPermissions = () => router.push({ path: '/kubernetes/access', query: { clusterId: String(selectedClusterId.value || ''), tab: 'mine' } })
const requireNodeAccess = (action: string) => {
  if (can(action)) return true
  ElMessage.warning(accessLoading.value ? '正在加载权限，请稍后重试' : '没有此操作权限，可在「我的权限」中查看授权范围')
  return false
}
const nodeList = ref<NodeInfo[]>([])

// 批量操作相关
const nodeTableRef = ref()
const selectedNodes = ref<NodeInfo[]>([])
const selectAllCurrentPage = ref(false)
const isIndeterminate = ref(false)
const batchLabelDialogVisible = ref(false)
const batchTaintDialogVisible = ref(false)
const batchResultDialogVisible = ref(false)
const batchLabelSaving = ref(false)
const batchTaintSaving = ref(false)
const batchResults = ref<{
  nodeName: string
  success: boolean
  message: string
  pods?: { namespace: string; name: string; status: string; message: string }[]
}[]>([])
const draining = ref(false)
const operationDrawerVisible = ref(false), currentOperationId = ref('')
let drainAttempt = { signature: '', key: '' }

const batchLabelForm = ref({
  operation: 'add',
  labels: [] as { key: string; value: string }[]
})

const batchTaintForm = ref({
  operation: 'add',
  taints: [] as { key: string; value: string; effect: string }[]
})

// 搜索条件
const searchName = ref('')
const searchStatus = ref('')
const searchRole = ref('')

// 分页状态
const currentPage = ref(1)
const pageSize = ref(10)

const pagePreferences = useKubernetesPreferences({ page: 'nodes', cluster: selectedClusterId, fields: {
  pageSize: preferenceField(pageSize, { validate: value => Number.isInteger(value) && value >= 1 && value <= 1000 }),
  currentPage: preferenceField(currentPage, { session: true, validate: value => Number.isInteger(value) && value > 0 }),
  searchName: preferenceField(searchName, { session: true }),
  searchStatus,
  searchRole
}, onReset: () => { currentPage.value = 1 } })

// 标签弹窗
const labelDialogVisible = ref(false)
const labelList = ref<{ key: string; value: string }[]>([])
const labelEditMode = ref(false)
const labelSaving = ref(false)
const editLabelList = ref<{ key: string; value: string }[]>([])
const labelOriginalYaml = ref('')

// 污点弹窗
const taintDialogVisible = ref(false)
const taintList = ref<{ key: string; value: string; effect: string }[]>([])
const taintEditMode = ref(false)
const taintSaving = ref(false)
const editTaintList = ref<{ key: string; value: string; effect: string }[]>([])
const taintOriginalYaml = ref('')

// YAML 编辑弹窗
const yamlDialogVisible = ref(false)
const selectedNode = ref<NodeInfo | null>(null)
const selectedYamlTarget = ref<ResourceYamlTarget | null>(null)

// 节点监控窗口
const monitorDrawerVisible = ref(false)
const monitorHistoryRange = ref('1h')
const nodeHistoryChartRef = ref<{ resize: () => void } | null>(null)
const monitorInterval = ref(15)
const monitorHistoryInterval = computed(() => monitorInterval.value ? 60 : 0)
const monitorDatasourceVisible = ref(false)
const platformPermissions = usePermissionStore()
const monitorAdmin = computed(() => platformPermissions.has('kubernetes:datasource:manage'))
const monitorCluster = computed(() => clusterList.value.find(cluster => cluster.id === selectedClusterId.value))
const monitorIdentity = () => `${selectedClusterId.value}/${selectedNode.value?.name}`
const monitorEnabled = () => monitorDrawerVisible.value && !!selectedClusterId.value && !!selectedNode.value
const currentMonitor = useMonitorChannel<NodeMonitorOverview>({
  enabled: monitorEnabled, identity: monitorIdentity, interval: monitorInterval,
  retryDelay: result => result?.source.metricsStatus?.state === 'not_provided' ? 60 : undefined,
  merge: (previous, incoming) => ({ ...incoming, events: incoming.events ?? (previous?.node.uid === incoming.node.uid ? previous?.events : []) ?? [] }),
  fetch: (signal, { silent }) => getNodeMonitorOverview(selectedClusterId.value!, selectedNode.value!.name, { signal, includeDetails: !silent })
})
const nodeMonitorOverview = currentMonitor.data
const monitorLoading = currentMonitor.loading
const monitorError = currentMonitor.error
const historyMonitor = useMonitorChannel<NodeMonitorHistory>({
  enabled: () => monitorEnabled() && ![401, 403, 404].includes(currentMonitor.errorStatus.value || 0), identity: () => `${monitorIdentity()}/${monitorHistoryRange.value}`, interval: monitorHistoryInterval,
  fetch: signal => getNodeMonitorHistory(selectedClusterId.value!, selectedNode.value!.name, monitorHistoryRange.value, { signal })
})
const nodeMonitorHistory = historyMonitor.data
watch(() => nodeMonitorOverview.value?.node.uid, (identity, previous) => {
  if (identity && previous && identity !== previous) void historyMonitor.refresh(true)
})
const historyLoading = historyMonitor.loading
const historyError = computed(() => historyMonitor.error.value || (historyMonitor.data.value?.status === 'error' ? historyMonitor.data.value?.message : '') || '')
const grafanaMonitor = useMonitorChannel({
  enabled: () => monitorEnabled() && nodeMonitorOverview.value?.monitoring?.grafanaSupported === true, identity: () => `${monitorIdentity()}/${monitorHistoryRange.value}`, interval: ref(0),
  fetch: signal => getGrafanaLink(selectedClusterId.value!, { resourceType: 'node', name: selectedNode.value!.name, range: monitorHistoryRange.value }, { signal })
})
const monitorGrafanaUrl = computed(() => grafanaMonitor.data.value?.supported && /^https?:\/\//.test(grafanaMonitor.data.value.url || '') ? grafanaMonitor.data.value.url : '')
const monitorRefreshing = computed(() => currentMonitor.refreshing.value || historyMonitor.refreshing.value)
const monitorHistoryConfigured = computed(() => nodeMonitorOverview.value?.monitoring?.configured ?? nodeMonitorOverview.value?.source.prometheusConfigured ?? nodeMonitorOverview.value?.source.prometheusAvailable)
const monitorHistoryState = computed(() => {
  if (historyLoading.value) return '查询中'
  const status = nodeMonitorHistory.value?.status
  if (monitorHistoryConfigured.value === false) return '未配置'
  if (status === 'error' || historyMonitor.error.value) return '查询异常'
  if (status === 'partial') return '部分可用'
  if (status === 'ready' || nodeMonitorHistory.value?.points?.some(point => typeof point.cpuUsage === 'number' || typeof point.memoryUsage === 'number')) return '可用'
  return historyError.value ? '查询异常 / 待配置' : '暂无数据'
})
const refreshNodeMonitor = () => { void currentMonitor.refresh(); void historyMonitor.refresh(); void grafanaMonitor.refresh() }
const monitorDatasourceSaved = () => { void currentMonitor.refresh(true); void historyMonitor.refresh(true); void grafanaMonitor.refresh(true) }

// Shell 终端弹窗
const shellDialogVisible = ref(false)
const terminalRef = ref<HTMLElement | null>(null)
let terminal: Terminal | null = null
let fitAddon: FitAddon | null = null
let ws: WebSocket | null = null

const monitorNamespaceRows = computed(() => {
  const distribution = nodeMonitorOverview.value?.pods.namespaceDistribution || {}
  return Object.entries(distribution)
    .map(([name, count]) => ({ name, count }))
    .sort((a, b) => b.count - a.count)
})

const nodeMonitorCapabilityMessage = computed(() => nodeMonitorOverview.value && !nodeMonitorOverview.value.source.metricsStatus && !nodeMonitorOverview.value.source.metricsApiAvailable ? '暂时无法确认节点资源指标服务状态，请重新检测。' : '')

const nodeMonitorCards = computed(() => {
  const overview = nodeMonitorOverview.value
  if (!overview) return []
  return [
    {
      label: 'CPU',
      value: formatMilliCPU(overview.cpu.usedMilli),
      progress: overview.cpu.usagePercent,
      progressLabel: '占可分配 CPU',
      sub: `可分配 ${formatMilliCPU(overview.cpu.allocatableMilli)}`
    },
    {
      label: '内存',
      value: formatBytes(overview.memory.usedBytes),
      progress: overview.memory.usagePercent,
      progressLabel: '占可分配内存',
      sub: `可分配 ${formatBytes(overview.memory.allocatableBytes)}`
    },
    {
      label: 'Pod',
      value: `${overview.pods.used}/${overview.pods.capacity}`,
      progress: overview.pods.usagePercent,
      progressLabel: '占 Pod 容量',
      sub: '当前节点 Pod 使用量'
    },
    {
      label: '当前指标数据源',
      value: overview.source.metricsApiAvailable ? 'Metrics API' : '暂不可用',
      sub: `采样于 ${formatDateTime(overview.source.metricsStatus?.sampledAt)}`
    }
  ]
})

// 过滤后的节点列表
const filteredNodeList = computed(() => {
  let result = nodeList.value

  if (searchName.value) {
    result = result.filter(node =>
      node.name.toLowerCase().includes(searchName.value.toLowerCase())
    )
  }

  if (searchStatus.value) {
    result = result.filter(node => node.status === searchStatus.value)
  }

  if (searchRole.value) {
    result = result.filter(node => node.roles === searchRole.value)
  }

  return result
})

// 分页后的节点列表
const paginatedNodeList = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  const end = start + pageSize.value
  return filteredNodeList.value.slice(start, end)
})

// 统计数据
const readyNodeCount = computed(() => {
  return nodeList.value.filter(node => node.status === 'Ready').length
})

const totalPodCount = computed(() => {
  const usedPods = nodeList.value.reduce((sum, node) => sum + (node.podCount || 0), 0)
  const totalPods = nodeList.value.reduce((sum, node) => sum + (node.podCapacity || 0), 0)
  return `${usedPods}/${totalPods}`
})

const totalCPUCores = computed(() => {
  let totalCores = 0
  nodeList.value.forEach(node => {
    if (node.cpuCapacity) {
      const cores = parseCPU(node.cpuCapacity)
      totalCores += cores
    }
  })
  return totalCores.toFixed(1)
})

// 解析 CPU 核数
const parseCPU = (cpu: string): number => {
  if (!cpu) return 0
  if (cpu.endsWith('m')) {
    return parseInt(cpu) / 1000
  }
  return parseFloat(cpu) || 0
}

// 格式化 CPU 显示
const formatCPU = (cpu: string) => {
  if (!cpu) return '-'
  if (cpu.endsWith('m')) {
    const millicores = parseInt(cpu)
    if (isNaN(millicores)) return cpu
    return (millicores / 1000).toFixed(2) + ' 核'
  }
  return cpu + ' 核'
}

// 格式化内存显示
const formatMemory = (memory: string) => {
  if (!memory) return '-'

  const match = memory.match(/^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti)?$/i)
  if (!match) return memory

  const value = parseFloat(match[1])
  const unit = match[2]?.toUpperCase()

  if (!unit) {
    const bytes = value
    const tb = bytes / (1024 * 1024 * 1024 * 1024)
    if (tb >= 1) return Math.ceil(tb) + ' TB'
    const gb = bytes / (1024 * 1024 * 1024)
    if (gb >= 1) return Math.ceil(gb) + ' GB'
    const mb = bytes / (1024 * 1024)
    if (mb >= 1) return Math.ceil(mb) + ' MB'
    return memory
  }

  let bytes = 0
  switch (unit) {
    case 'KI':
      bytes = value * 1024
      break
    case 'MI':
      bytes = value * 1024 * 1024
      break
    case 'GI':
      bytes = value * 1024 * 1024 * 1024
      break
    case 'TI':
      bytes = value * 1024 * 1024 * 1024 * 1024
      break
  }

  const tb = bytes / (1024 * 1024 * 1024 * 1024)
  if (tb >= 1) return Math.ceil(tb) + ' TB'

  const gb = bytes / (1024 * 1024 * 1024)
  if (gb >= 1) return Math.ceil(gb) + ' GB'

  const mb = bytes / (1024 * 1024)
  if (mb >= 1) return Math.ceil(mb) + ' MB'

  return memory
}

// 格式化 CPU 显示（包含使用量）
const formatCPUWithUsage = (node: NodeInfo) => {
  const usedCores = (node.cpuUsed || 0) / 1000 // 毫核转核
  const totalCores = parseCPU(node.cpuCapacity)

  const used = usedCores.toFixed(1) // 已使用保留1位小数
  const total = Math.round(totalCores) // 总数不保留小数

  return `${used}/${total}核`
}

// 格式化内存显示（包含使用量）
const formatMemoryWithUsage = (node: NodeInfo) => {
  const usedBytes = node.memoryUsed || 0

  // 解析总内存
  const match = node.memoryCapacity.match(/^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti)?$/i)
  if (!match) return '-'

  const value = parseFloat(match[1])
  const unit = match[2]?.toUpperCase()

  let totalBytes = 0
  if (!unit) {
    totalBytes = value
  } else {
    switch (unit) {
      case 'KI':
        totalBytes = value * 1024
        break
      case 'MI':
        totalBytes = value * 1024 * 1024
        break
      case 'GI':
        totalBytes = value * 1024 * 1024 * 1024
        break
      case 'TI':
        totalBytes = value * 1024 * 1024 * 1024 * 1024
        break
    }
  }

  // 转换为GB
  const usedGB = usedBytes / (1024 * 1024 * 1024)
  const totalGB = totalBytes / (1024 * 1024 * 1024)

  const used = usedGB >= 1 ? usedGB.toFixed(1) : (usedBytes / (1024 * 1024)).toFixed(1)
  const total = totalGB >= 1 ? Math.ceil(totalGB) + 'G' : Math.ceil(totalBytes / (1024 * 1024)) + 'M'

  return `内存:${used}/${total}`
}

const formatMilliCPU = (milli?: number | null) => {
  if (milli == null || !Number.isFinite(milli)) return '—'
  if (milli === 0) return '0m'
  if (milli < 1000) return `${milli}m`
  return `${(milli / 1000).toFixed(2)} 核`
}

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

// 获取角色文本
const getRoleText = (role: string | undefined) => {
  if (!role) return 'Worker'
  if (role === 'master') return 'Master'
  if (role === 'control-plane') return 'Control Plane'
  if (role === 'worker') return 'Worker'
  return role
}

// 获取 Effect 标签类型
const getEffectTagType = (effect: string) => {
  switch (effect) {
    case 'NoSchedule':
      return 'warning'
    case 'NoExecute':
      return 'danger'
    case 'PreferNoSchedule':
      return 'info'
    default:
      return ''
  }
}

// 显示标签弹窗
const showLabels = (row: NodeInfo) => {
  const labels = row.labels || {}
  labelList.value = Object.keys(labels).map(key => ({
    key,
    value: labels[key]
  }))
  labelEditMode.value = false
  selectedNode.value = row
  labelDialogVisible.value = true
}

// 开始编辑标签
const startLabelEdit = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  try {
    const token = localStorage.getItem('token')
    const nodeName = selectedNode.value.name

    // 获取节点当前 YAML
    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/nodes/${nodeName}/yaml?clusterId=${selectedClusterId.value}`,
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    labelOriginalYaml.value = response.data.data?.yaml || ''

    // 复制当前标签到编辑列表
    editLabelList.value = labelList.value.map(label => ({
      key: label.key,
      value: label.value
    }))

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    labelEditMode.value = true
  } catch (error) {
    ElMessage.error('获取节点信息失败')
  }
}

// 取消编辑标签
const cancelLabelEdit = () => {
  labelEditMode.value = false
  editLabelList.value = []
}

// 添加编辑标签
const addEditLabel = () => {
  editLabelList.value.push({ key: '', value: '' })
}

// 删除编辑标签
const removeEditLabel = (index: number) => {
  editLabelList.value.splice(index, 1)
}

// 保存标签
const saveLabels = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  // 验证标签 - 只验证 key，value 可以为空
  const validLabels = editLabelList.value.filter(label => label.key.trim() !== '')
  if (validLabels.some(label => !label.key)) {
    ElMessage.warning('标签键不能为空')
    return
  }

  // 检查是否有重复的键
  const keys = validLabels.map(l => l.key)
  const uniqueKeys = new Set(keys)
  if (keys.length !== uniqueKeys.size) {
    ElMessage.warning('存在重复的标签键，请检查')
    return
  }

  labelSaving.value = true
  try {
    const token = localStorage.getItem('token')
    const nodeName = selectedNode.value.name

    // 判断是否为系统标签
    const isSystemLabel = (key: string) => {
      return key.startsWith('kubernetes.io/') ||
             key.startsWith('node-role.') ||
             key.startsWith('node.kubernetes.io/') ||
             key.startsWith('beta.kubernetes.io/')
    }

    // 从 editLabelList 中分离系统标签和用户标签
    const systemLabels: { key: string; value: string }[] = []
    const userLabels: { key: string; value: string }[] = []

    validLabels.forEach(l => {
      if (isSystemLabel(l.key)) {
        systemLabels.push(l)
      } else {
        userLabels.push(l)
      }
    })

    // 合并系统标签和用户标签
    const allLabels = [...systemLabels, ...userLabels]

    // 构建包含所有标签的 YAML
    const labelsStr = allLabels
      .map(l => {
        if (l.value === '') {
          return `    ${l.key}: ""`
        }
        return `    ${l.key}: ${l.value}`
      })
      .join('\n')

    const labelsYaml = `apiVersion: v1
kind: Node
metadata:
  name: ${nodeName}
  labels:
${labelsStr}
`

    // 调用 API 保存
    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const response = await axios.put(
      `/api/v1/plugins/kubernetes/resources/nodes/${nodeName}/yaml`,
      {
        clusterId: selectedClusterId.value,
        yaml: labelsYaml
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('标签保存成功')
    labelEditMode.value = false
    // 刷新节点列表
    await loadNodes()
    // 从刷新后的节点数据中重新获取标签
    const updatedNode = nodeList.value.find(n => n.name === nodeName)
    if (updatedNode) {
      selectedNode.value = updatedNode
      labelList.value = Object.keys(updatedNode.labels || {}).map(key => ({
        key,
        value: updatedNode.labels![key]
      }))
    }
  } catch (error: any) {
    ElMessage.error(`保存失败: ${error.response?.data?.message || error.message}`)
  } finally {
    labelSaving.value = false
  }
}

// 跳转到节点详情页
const goToNodeDetail = (row: NodeInfo) => {
  if (selectedClusterId.value) rememberNodeSnapshot(selectedClusterId.value, row)
  const cluster = clusterList.value.find(c => c.id === selectedClusterId.value)
  router.push({
    name: 'K8sNodeDetail',
    params: {
      clusterId: selectedClusterId.value,
      nodeName: row.name
    },
    query: {
      clusterName: cluster?.alias || cluster?.name
    }
  })
}

// 显示污点弹窗
const showTaints = (row: NodeInfo) => {
  const taints = row.taints || []
  taintList.value = taints.map(taint => ({
    key: taint.key,
    value: taint.value || '',
    effect: taint.effect
  }))
  // 重置编辑模式
  taintEditMode.value = false
  selectedNode.value = row
  taintDialogVisible.value = true
}

// 开始编辑污点
const startTaintEdit = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  try {
    const token = localStorage.getItem('token')
    const nodeName = selectedNode.value.name

    // 获取节点当前 YAML
    const response = await axios.get(
      `/api/v1/plugins/kubernetes/resources/nodes/${nodeName}/yaml?clusterId=${selectedClusterId.value}`,
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )
    taintOriginalYaml.value = response.data.data?.yaml || ''

    // 复制当前污点到编辑列表
    editTaintList.value = taintList.value.map(taint => ({
      key: taint.key,
      value: taint.value || '',
      effect: taint.effect
    }))

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    taintEditMode.value = true
  } catch (error) {
    ElMessage.error('获取节点信息失败')
  }
}

// 取消编辑污点
const cancelTaintEdit = () => {
  taintEditMode.value = false
  editTaintList.value = []
}

// 添加编辑污点
const addEditTaint = () => {
  editTaintList.value.push({ key: '', value: '', effect: 'NoSchedule' })
}

// 删除编辑污点
const removeEditTaint = (index: number) => {
  editTaintList.value.splice(index, 1)
}

// 保存污点
const saveTaints = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  // 验证污点
  const validTaints = editTaintList.value.filter(taint => taint.key.trim() !== '')
  if (validTaints.some(taint => !taint.key || !taint.effect)) {
    ElMessage.warning('请填写完整的污点键和Effect')
    return
  }

  // 检查是否有重复的键
  const keys = validTaints.map(t => t.key)
  const uniqueKeys = new Set(keys)
  if (keys.length !== uniqueKeys.size) {
    ElMessage.warning('存在重复的污点键，请检查')
    return
  }

  taintSaving.value = true
  try {
    const token = localStorage.getItem('token')
    const nodeName = selectedNode.value.name

    // 将 YAML 按行分割处理
    const lines = taintOriginalYaml.value.split('\n')
    let updatedLines: string[] = []
    let i = 0
    let inSpec = false
    let taintsFound = false

    while (i < lines.length) {
      const line = lines[i]

      // 检测 spec: 开始
      if (/^spec:\s*$/.test(line)) {
        inSpec = true
        updatedLines.push(line)
        i++
        // 处理 spec 下的内容
        while (i < lines.length) {
          const specLine = lines[i]

          // 检测 taints: 开始（在 spec 下的 2 空格缩进）
          if (/^  taints:\s*$/.test(specLine)) {
            taintsFound = true
            // 如果有污点，保留 taints 并添加新内容
            if (validTaints.length > 0) {
              updatedLines.push(specLine)
              // 添加污点内容（列表项2空格，属性4空格）
              for (const taint of validTaints) {
                if (taint.value) {
                  updatedLines.push(`  - key: ${taint.key}`)
                  updatedLines.push(`    value: ${taint.value}`)
                  updatedLines.push(`    effect: ${taint.effect}`)
                } else {
                  updatedLines.push(`  - key: ${taint.key}`)
                  updatedLines.push(`    effect: ${taint.effect}`)
                }
              }
            }
            // 跳过原有的污点内容
            i++
            // 跳过所有污点条目（2 空格缩进的 "- " 开头）
            while (i < lines.length && /^  -\s/.test(lines[i])) {
              i++
              // 跳过污点的属性行（4 空格缩进）
              while (i < lines.length && /^    /.test(lines[i])) {
                i++
              }
            }
            continue
          }

          // 如果遇到新的2空格缩进字段，且还没找到taints，则在这里插入
          if (!taintsFound && /^  [a-z]/.test(specLine)) {
            // 先添加 taints（如果有）
            if (validTaints.length > 0) {
              updatedLines.push(`  taints:`)
              for (const taint of validTaints) {
                if (taint.value) {
                  updatedLines.push(`  - key: ${taint.key}`)
                  updatedLines.push(`    value: ${taint.value}`)
                  updatedLines.push(`    effect: ${taint.effect}`)
                } else {
                  updatedLines.push(`  - key: ${taint.key}`)
                  updatedLines.push(`    effect: ${taint.effect}`)
                }
              }
            }
            taintsFound = true
          }

          // 添加当前行
          updatedLines.push(specLine)
          i++
        }
        // 如果 spec 下没有其他字段且没有找到 taints，添加 taints
        if (!taintsFound && validTaints.length > 0) {
          updatedLines.push(`  taints:`)
          for (const taint of validTaints) {
            if (taint.value) {
              updatedLines.push(`  - key: ${taint.key}`)
              updatedLines.push(`    value: ${taint.value}`)
              updatedLines.push(`    effect: ${taint.effect}`)
            } else {
              updatedLines.push(`  - key: ${taint.key}`)
              updatedLines.push(`    effect: ${taint.effect}`)
            }
          }
        }

        inSpec = false
        continue
      }

      // 如果不在 spec 中，直接添加行
      if (!inSpec) {
        updatedLines.push(line)
      }
      i++
    }

    const updatedYaml = updatedLines.join('\n')

    // 调用 API 保存
    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    await axios.put(
      `/api/v1/plugins/kubernetes/resources/nodes/${nodeName}/yaml`,
      {
        clusterId: selectedClusterId.value,
        yaml: updatedYaml
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('污点保存成功')
    taintEditMode.value = false
    // 刷新节点列表
    await loadNodes()
    // 更新当前选中的节点为最新数据
    const updatedNode = nodeList.value.find(n => n.name === nodeName)
    if (updatedNode) {
      selectedNode.value = updatedNode
      // 更新当前显示的污点列表
      taintList.value = (updatedNode.taints || []).map(t => ({
        key: t.key,
        value: t.value,
        effect: t.effect
      }))
    } else {
      taintList.value = validTaints
    }
  } catch (error: any) {
    ElMessage.error(`保存失败: ${error.response?.data?.message || error.message}`)
  } finally {
    taintSaving.value = false
  }
}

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
  const maxPage = Math.ceil(filteredNodeList.value.length / size)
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
      await loadNodes()
    }
  } catch (error) {
    ElMessage.error('获取集群列表失败')
  }
}

// 切换集群
const handleClusterChange = async () => {
  monitorDrawerVisible.value = false
  nodeMonitorOverview.value = null
  monitorError.value = ''
  // 切换集群时重置分页
  currentPage.value = 1
  await loadNodes()
}

// 加载节点列表
const loadNodes = async () => {
  if (!selectedClusterId.value) return

  loading.value = true
  try {
    const data = await getNodes(selectedClusterId.value)
    nodeList.value = data || []
    // Warm the detail route while the user is choosing a node.
    void import('./NodeDetail.vue').catch(() => {})
  } catch (error) {
    nodeList.value = []
    ElMessage.error('获取节点列表失败')
  } finally {
    loading.value = false
  }
}

// 处理搜索
const handleSearch = () => {
  // 搜索时重置到第一页
  currentPage.value = 1
}

// 查看详情
const handleViewDetails = (row: NodeInfo) => {
  ElMessage.info('详情功能开发中...')
}

const openNodeMonitor = (row: NodeInfo) => {
  if (!requireNodeAccess('nodes.view')) return
  if (!selectedClusterId.value) { ElMessage.warning('请先选择集群'); return }
  selectedNode.value = row
  monitorHistoryRange.value = '1h'
  monitorDrawerVisible.value = true
}
const handleCloseNodeMonitor = () => { monitorDrawerVisible.value = false }
watch(selectedClusterId, () => { handleCloseNodeMonitor(); monitorDatasourceVisible.value = false })

const resizeNodeHistoryChart = () => {
  nodeHistoryChartRef.value?.resize()
}

// 处理下拉菜单命令
const aiopsDrawerStore = useAIOpsDrawerStore()
const handleActionCommand = (command: string, row: NodeInfo) => {
  const action = ({ aiops: 'nodes.view', shell: 'nodes.shell', monitor: 'nodes.view', yaml: 'nodes.view', drain: 'nodes.drain', cordon: 'nodes.update', uncordon: 'nodes.update', delete: 'nodes.delete', schedule: 'nodes.update' } as Record<string, string>)[command]
  if (!action || !requireNodeAccess(action)) return
  selectedNode.value = row

  switch (command) {
    case 'aiops':
      if (selectedClusterId.value) {
        aiopsDrawerStore.open({
          scenario: 'k8s_node',
          clusterId: selectedClusterId.value,
          resourceKind: 'Node',
          resourceName: row.name,
        })
      }
      break
    case 'shell':
      handleShell()
      break
    case 'monitor':
      openNodeMonitor(row)
      break
    case 'yaml':
      handleShowYAML()
      break
    case 'drain':
      handleDrainNode()
      break
    case 'cordon':
      handleCordonNode()
      break
    case 'uncordon':
      handleUncordonNode()
      break
    case 'delete':
      handleDeleteNode()
      break
    case 'schedule':
      ElMessage.info('调度设置功能开发中...')
      break
  }
}

// 节点排空
const handleDrainNode = async () => {
  if (!requireNodeAccess('nodes.drain')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value || !selectedClusterId.value || draining.value) return
  const node = selectedNode.value, clusterId = selectedClusterId.value
  const nodeName = node.name
  if (!node.uid || !node.resourceVersion) { ElMessage.warning('节点身份缺失，请刷新列表后重试'); return }

  try {
    await ElMessageBox.confirm(
      `确定要提交节点 ${nodeName} 的排空任务吗？预检查通过后将禁止调度并按 PDB 约束驱逐 Pod。跳过 DaemonSet 和静态 Pod；本地卷或无控制器 Pod 会阻止操作。任务进度可持续查看。节点排空后保持不可调度，替代副本是否就绪需另行检查。`,
      '节点排空确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.drain')) return
    // 用户确认后执行排空
    draining.value = true
    const target = { clusterId, apiGroup: '', version: 'v1', resource: 'nodes', kind: 'Node', namespace: '', name: nodeName, uid: node.uid, resourceVersion: node.resourceVersion }
    const signature = JSON.stringify(target)
    if (drainAttempt.signature !== signature) drainAttempt = { signature, key: newOperationKey() }
    const operation = await submitResourceAction(clusterId, { action: 'node-drain', target, parameters: {}, idempotencyKey: drainAttempt.key })
    drainAttempt = { signature: '', key: '' }
    currentOperationId.value = operation.id; operationDrawerVisible.value = true
    ElMessage.success('节点排空任务已提交，请查看驱逐进度和结果')
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') {
      ElMessage.error(`节点排空提交失败: ${error.response?.data?.message || error.message}`)
    }
  } finally {
    draining.value = false
  }
}

// 设为不可调度
const handleCordonNode = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  try {
    await ElMessageBox.confirm(
      `确定要将节点 ${selectedNode.value.name} 设为不可调度吗？该节点将不再接受新的Pod调度。`,
      '设为不可调度确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const token = localStorage.getItem('token')
    await axios.post(
      `/api/v1/plugins/kubernetes/resources/nodes/${selectedNode.value.name}/cordon`,
      {
        clusterId: selectedClusterId.value
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('节点已设为不可调度')
    await loadNodes()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`设为不可调度失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 设为可调度
const handleUncordonNode = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  try {
    await ElMessageBox.confirm(
      `确定要将节点 ${selectedNode.value.name} 设为可调度吗？该节点将重新接受新的Pod调度。`,
      '设为可调度确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'info',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const token = localStorage.getItem('token')
    await axios.post(
      `/api/v1/plugins/kubernetes/resources/nodes/${selectedNode.value.name}/uncordon`,
      {
        clusterId: selectedClusterId.value
      },
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('节点已设为可调度')
    await loadNodes()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`设为可调度失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 删除节点
const handleDeleteNode = async () => {
  if (!requireNodeAccess('nodes.delete')) return
  const actionClusterId = selectedClusterId.value
  if (!selectedNode.value) return

  try {
    await ElMessageBox.confirm(
      `确定要删除节点 ${selectedNode.value.name} 吗？此操作不可恢复！`,
      '删除节点确认',
      {
        confirmButtonText: '确定删除',
        cancelButtonText: '取消',
        type: 'error',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.delete')) return
    const token = localStorage.getItem('token')
    await axios.delete(
      `/api/v1/plugins/kubernetes/resources/nodes/${selectedNode.value.name}?clusterId=${selectedClusterId.value}`,
      {
        headers: { Authorization: `Bearer ${token}` }
      }
    )

    ElMessage.success('节点删除成功')
    await loadNodes()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`删除节点失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 显示 YAML 编辑器
const handleShowYAML = () => {
  if (!requireNodeAccess('nodes.view')) return
  if (!selectedNode.value) return
  if (!selectedClusterId.value) {
    ElMessage.warning('请先选择集群')
    return
  }

  selectedYamlTarget.value = {
    clusterId: selectedClusterId.value,
    apiGroup: '',
    apiVersion: 'v1',
    version: 'v1',
    resource: 'nodes',
    kind: 'Node',
    namespaced: false,
    name: selectedNode.value.name
  }
  yamlDialogVisible.value = true
}

// 打开 Shell 终端
const handleShell = () => {
  if (!requireNodeAccess('nodes.shell')) return
  if (!selectedNode.value) return
  shellDialogVisible.value = true
}

// Shell 终端初始化
const handleShellOpened = async () => {
  if (!requireNodeAccess('nodes.shell')) return
  await nextTick()
  const container = terminalRef.value
  if (!container || !selectedNode.value) return

  // 清空容器
  container.innerHTML = ''

  // 创建终端实例
  terminal = new Terminal({
    theme: {
      background: '#ffffff',
      foreground: '#111827',
      cursor: '#111827',
      selectionBackground: '#e5e7eb'
    },
    fontFamily: 'Monaco, Menlo, Courier New, monospace',
    fontSize: 14,
    lineHeight: 1.2,
    cursorBlink: true,
    scrollback: 1000
  })
  const shellTerminal = terminal

  // 加载插件
  fitAddon = new FitAddon()
  terminal.loadAddon(fitAddon)
  terminal.loadAddon(new WebLinksAddon())

  // 打开终端
  terminal.open(container)
  fitAddon.fit()

  // 建立WebSocket连接（使用子协议携带令牌，不在 URL 查询串暴露凭据）
  const token = (localStorage.getItem('token') || '').trim()
  const wsUrl = new URL(`/api/v1/plugins/kubernetes/shell/nodes/${encodeURIComponent(selectedNode.value.name)}`, window.location.origin)
  wsUrl.protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  wsUrl.searchParams.set('clusterId', String(selectedClusterId.value || ''))

  ws = token ? new WebSocket(wsUrl.toString(), ['opshub-terminal-v1', `opshub-bearer.${token}`]) : new WebSocket(wsUrl.toString())

  ws.onopen = () => {
    shellTerminal.writeln('连接成功...\r\n')
  }

  ws.onmessage = (event) => {
    shellTerminal.write(event.data)
  }

  ws.onerror = (error) => {
    shellTerminal.writeln('\r\n\x1b[31m连接错误\x1b[0m')
  }

  ws.onclose = () => {
    shellTerminal.writeln('\r\n\x1b[33m连接已关闭\x1b[0m')
  }

  // 监听终端输入
  terminal.onData((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(data)
    }
  })

  // 监听窗口大小变化
  const resizeObserver = new ResizeObserver(() => {
    if (fitAddon) {
      fitAddon.fit()
    }
  })
  resizeObserver.observe(container)
}

// 关闭 Shell 终端
const handleCloseShell = () => {
  if (ws) {
    ws.close()
    ws = null
  }
  if (terminal) {
    terminal.dispose()
    terminal = null
  }
  if (fitAddon) {
    fitAddon = null
  }
  shellDialogVisible.value = false
}

// 批量操作相关函数
// 处理选择变化
const handleSelectionChange = (selection: NodeInfo[]) => {
  selectedNodes.value = selection
  updateSelectAllStatus()
}

// 更新全选状态
const updateSelectAllStatus = () => {
  const currentPageCount = paginatedNodeList.value.length
  const selectedCount = selectedNodes.value.length

  if (selectedCount === 0) {
    selectAllCurrentPage.value = false
    isIndeterminate.value = false
  } else if (selectedCount === currentPageCount) {
    selectAllCurrentPage.value = true
    isIndeterminate.value = false
  } else {
    selectAllCurrentPage.value = false
    isIndeterminate.value = true
  }
}

// 处理当前页全选
const handleSelectAllCurrentPage = (checked: boolean) => {
  if (checked) {
    // 添加当前页所有节点到已选择列表（去重）
    const currentPageNames = new Set(selectedNodes.value.map(n => n.name))
    paginatedNodeList.value.forEach(node => {
      if (!currentPageNames.has(node.name)) {
        selectedNodes.value.push(node)
      }
    })
  } else {
    // 移除当前页的节点
    const currentPageNames = new Set(paginatedNodeList.value.map(n => n.name))
    selectedNodes.value = selectedNodes.value.filter(n => !currentPageNames.has(n.name))
  }
  updateSelectAllStatus()
  // 同步表格选择状态
  syncTableSelection()
}

// 同步表格选择状态
const syncTableSelection = () => {
  if (nodeTableRef.value) {
    const selectedNames = new Set(selectedNodes.value.map(n => n.name))
    paginatedNodeList.value.forEach(row => {
      const isSelected = selectedNames.has(row.name)
      nodeTableRef.value.toggleRowSelection(row, isSelected)
    })
  }
}

// 清除选择
const clearSelection = () => {
  selectedNodes.value = []
  selectAllCurrentPage.value = false
  isIndeterminate.value = false
  if (nodeTableRef.value) {
    nodeTableRef.value.clearSelection()
  }
}

// 监听分页列表变化，保持选中状态
watch(paginatedNodeList, () => {
  if (selectedNodes.value.length > 0) {
    nextTick(() => {
      syncTableSelection()
    })
  }
}, { flush: 'post' })

// 显示批量标签对话框
const showBatchLabelsDialog = () => {
  if (!requireNodeAccess('nodes.update')) return
  batchLabelForm.value = {
    operation: 'add',
    labels: [{ key: '', value: '' }]
  }
  batchLabelDialogVisible.value = true
}

// 添加批量标签
const addBatchLabel = () => {
  batchLabelForm.value.labels.push({ key: '', value: '' })
}

// 删除批量标签
const removeBatchLabel = (index: number) => {
  if (batchLabelForm.value.labels.length > 1) {
    batchLabelForm.value.labels.splice(index, 1)
  } else {
    ElMessage.warning('至少保留一个标签')
  }
}

// 处理批量标签
const handleBatchLabels = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  const validLabels = batchLabelForm.value.labels.filter(l => l.key.trim() !== '')
  if (validLabels.length === 0) {
    ElMessage.warning('请至少填写一个有效的标签')
    return
  }

  // 检查是否有重复的键
  const keys = validLabels.map(l => l.key)
  const uniqueKeys = new Set(keys)
  if (keys.length !== uniqueKeys.size) {
    ElMessage.warning('存在重复的标签键，请检查')
    return
  }

  batchLabelSaving.value = true
  try {
    const token = localStorage.getItem('token')
    const labelsMap: Record<string, string> = {}
    validLabels.forEach(l => {
      labelsMap[l.key] = l.value
    })

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/labels',
      {
        clusterId: selectedClusterId.value,
        nodeNames: selectedNodes.value.map(n => n.name),
        labels: labelsMap,
        operation: batchLabelForm.value.operation
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true
    batchLabelDialogVisible.value = false

    await loadNodes()
    clearSelection()
  } catch (error: any) {
    ElMessage.error(`批量设置标签失败: ${error.response?.data?.message || error.message}`)
  } finally {
    batchLabelSaving.value = false
  }
}

// 显示批量污点对话框
const showBatchTaintsDialog = () => {
  if (!requireNodeAccess('nodes.update')) return
  batchTaintForm.value = {
    operation: 'add',
    taints: [{ key: '', value: '', effect: 'NoSchedule' }]
  }
  batchTaintDialogVisible.value = true
}

// 添加批量污点
const addBatchTaint = () => {
  batchTaintForm.value.taints.push({ key: '', value: '', effect: 'NoSchedule' })
}

// 删除批量污点
const removeBatchTaint = (index: number) => {
  if (batchTaintForm.value.taints.length > 1) {
    batchTaintForm.value.taints.splice(index, 1)
  } else {
    ElMessage.warning('至少保留一个污点')
  }
}

// 处理批量污点
const handleBatchTaints = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  const validTaints = batchTaintForm.value.taints.filter(t => t.key.trim() !== '')
  if (validTaints.length === 0) {
    ElMessage.warning('请至少填写一个有效的污点')
    return
  }

  batchTaintSaving.value = true
  try {
    const token = localStorage.getItem('token')
    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/taints',
      {
        clusterId: selectedClusterId.value,
        nodeNames: selectedNodes.value.map(n => n.name),
        taints: validTaints,
        operation: batchTaintForm.value.operation
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true
    batchTaintDialogVisible.value = false

    await loadNodes()
    clearSelection()
  } catch (error: any) {
    ElMessage.error(`批量设置污点失败: ${error.response?.data?.message || error.message}`)
  } finally {
    batchTaintSaving.value = false
  }
}

// 批量排空
const handleBatchDrain = async () => {
  if (!requireNodeAccess('nodes.drain')) return
  const actionClusterId = selectedClusterId.value
  if (draining.value || !selectedNodes.value.length) return
  const nodeNames = selectedNodes.value.map(n => n.name)
  let submitted = false
  try {
    await ElMessageBox.confirm(
      `确定要依次排空选中的 ${nodeNames.length} 个节点吗？当前批量排空需要保持页面等待结果，整个请求最多等待 45 秒；每个节点预检查后禁止调度，再按 PDB 约束驱逐 Pod，任一节点未完成就停止后续节点。节点保持不可调度，替代副本是否就绪需另行检查。单节点排空可使用持久任务跟踪。`,
      '批量排空确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'black-button'
      }
    )

    draining.value = true
    submitted = true
    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.drain')) return
    const token = localStorage.getItem('token')
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/drain',
      {
        clusterId: selectedClusterId.value,
        nodeNames
      },
      { headers: { Authorization: `Bearer ${token}` }, timeout: 60000 }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true
    if (!response.data.data?.success) {
      ElMessage.warning(response.data.message || '批量排空未全部完成，请查看结果')
    }

    clearSelection()
  } catch (error: any) {
    if (error !== 'cancel' && error !== 'close') {
      ElMessage.error(`批量排空失败: ${error.response?.data?.message || error.message}`)
    }
  } finally {
    draining.value = false
    if (submitted) await loadNodes()
  }
}

// 批量设为不可调度
const handleBatchCordon = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  try {
    await ElMessageBox.confirm(
      `确定要将选中的 ${selectedNodes.value.length} 个节点设为不可调度吗？这些节点将不再接受新的Pod调度。`,
      '批量设为不可调度确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const token = localStorage.getItem('token')
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/cordon',
      {
        clusterId: selectedClusterId.value,
        nodeNames: selectedNodes.value.map(n => n.name)
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true

    await loadNodes()
    clearSelection()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`批量设为不可调度失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 批量设为可调度
const handleBatchUncordon = async () => {
  if (!requireNodeAccess('nodes.update')) return
  const actionClusterId = selectedClusterId.value
  try {
    await ElMessageBox.confirm(
      `确定要将选中的 ${selectedNodes.value.length} 个节点设为可调度吗？这些节点将重新接受新的Pod调度。`,
      '批量设为可调度确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'info',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.update')) return
    const token = localStorage.getItem('token')
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/uncordon',
      {
        clusterId: selectedClusterId.value,
        nodeNames: selectedNodes.value.map(n => n.name)
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true

    await loadNodes()
    clearSelection()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`批量设为可调度失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 批量删除节点
const handleBatchDelete = async () => {
  if (!requireNodeAccess('nodes.delete')) return
  const actionClusterId = selectedClusterId.value
  try {
    await ElMessageBox.confirm(
      `确定要删除选中的 ${selectedNodes.value.length} 个节点吗？此操作不可恢复！`,
      '批量删除节点确认',
      {
        confirmButtonText: '确定删除',
        cancelButtonText: '取消',
        type: 'error',
        confirmButtonClass: 'black-button'
      }
    )

    if (actionClusterId !== selectedClusterId.value || !requireNodeAccess('nodes.delete')) return
    const token = localStorage.getItem('token')
    const response = await axios.post(
      '/api/v1/plugins/kubernetes/resources/nodes/batch/delete',
      {
        clusterId: selectedClusterId.value,
        nodeNames: selectedNodes.value.map(n => n.name)
      },
      { headers: { Authorization: `Bearer ${token}` } }
    )

    batchResults.value = response.data.data?.results || []
    batchResultDialogVisible.value = true

    await loadNodes()
    clearSelection()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error(`批量删除节点失败: ${error.response?.data?.message || error.message}`)
    }
  }
}

// 获取批量操作结果摘要
const getBatchResultSummary = () => {
  const totalCount = batchResults.value.length
  const successCount = batchResults.value.filter(r => r.success).length
  return { totalCount, successCount }
}

onMounted(() => {
  loadClusters()
})

onUnmounted(() => {
  handleCloseShell()
})

watch(selectedClusterId, () => {
  labelDialogVisible.value = false; taintDialogVisible.value = false; batchLabelDialogVisible.value = false; batchTaintDialogVisible.value = false; yamlDialogVisible.value = false
  labelEditMode.value = false; taintEditMode.value = false; selectedNode.value = null; clearSelection(); handleCloseShell()
})
watch(() => [can('nodes.update'), can('nodes.shell'), can('nodes.view')], ([update, shell, view]) => {
  if (accessLoading.value) return
  if (!update) { labelEditMode.value = false; taintEditMode.value = false; batchLabelDialogVisible.value = false; batchTaintDialogVisible.value = false }
  if (!shell) handleCloseShell()
  if (!view) { yamlDialogVisible.value = false; monitorDrawerVisible.value = false }
})

</script>

<style scoped>
.nodes-container {
  padding: 0;
  background-color: transparent;
}

/* 统计卡片 */
.stats-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 20px;
  margin-bottom: 12px;
}

.stat-card {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  transition: all 0.3s ease;
}

.stat-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 20px rgba(0, 0, 0, 0.08);
}

.stat-icon {
  width: 64px;
  height: 64px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 32px;
  flex-shrink: 0;
}

.stat-icon .el-icon {
  font-size: 32px;
  color: inherit;
}

.stat-icon-blue {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #dcdfe6;
}

.stat-icon-green {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #dcdfe6;
}

.stat-orange {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #dcdfe6;
}

.stat-icon-purple {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #dcdfe6;
}

.stat-content {
  flex: 1;
}

.stat-label {
  font-size: 14px;
  color: #909399;
  margin-bottom: 8px;
}

.stat-value {
  font-size: 28px;
  font-weight: 700;
  color: #111827;
  line-height: 1;
}

/* 页面头部 */






.cluster-select {
  width: 280px;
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

.filter-select {
  width: 150px;
}

/* Shell对话框 */
.shell-dialog {
  width: 70% !important;
  max-width: 90vw;
}

.search-icon {
  color: #111827;
}

/* 表格容器 */
.table-wrapper {
  background: #fff;
  border-radius: 12px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  overflow-x: hidden;
  width: 100%;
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
  border-color: #111827;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.08);
}

.search-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #111827;
  box-shadow: 0 2px 12px rgba(17, 24, 39, 0.14);
}

.search-bar :deep(.el-select .el-input__wrapper) {
  border-radius: 8px;
  border: 1px solid #dcdfe6;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
}

.cluster-select :deep(.el-input__wrapper) {
  border-radius: 8px;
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
  color: #111827;
}

/* 现代表格 */
.modern-table {
  width: 100%;
}

.modern-table :deep(.el-table__body-wrapper) {
  border-radius: 0 0 12px 12px;
  overflow-x: hidden !important;
}

.modern-table :deep(.el-table__header-wrapper) {
  overflow-x: hidden !important;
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

/* 节点名称单元格 */
.node-name-cell {
  display: flex;
  align-items: center;
  gap: 12px;
}

.node-icon-wrapper {
  width: 36px;
  height: 36px;
  border-radius: 8px;
  background: #f5f7fa;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px solid #111827;
  flex-shrink: 0;
}

.node-icon {
  color: #111827;
}

.node-name-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.node-name {
  font-weight: 500;
  color: #303133;
}

.link-text {
  color: #303133;
  cursor: pointer;
  transition: all 0.3s;
}

.link-text:hover {
  color: #409eff;
  text-decoration: underline;
}

.node-ip {
  font-size: 12px;
  color: #909399;
}

/* 角色标签 */
.role-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  padding: 6px 14px;
  border-radius: 16px;
  font-size: 13px;
  font-weight: 500;
}

.role-master {
  background: transparent;
  color: #111827;
  border: 1px solid #111827;
}

.role-control-plane {
  background: transparent;
  color: #111827;
  border: 1px solid #111827;
}

.role-worker {
  background: transparent;
  color: #606266;
  border: 1px solid #dcdfe6;
}

/* 版本单元格 */
.version-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: #606266;
}

.version-icon {
  color: #111827;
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
  color: #111827;
}

/* 资源单元格 */
.resource-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.resource-icon {
  width: 28px;
  height: 28px;
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.resource-icon-cpu {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #111827;
}

.resource-icon-memory {
  background: #f5f7fa;
  color: #111827;
  border: 1px solid #111827;
}

.resource-value {
  font-size: 13px;
  font-weight: 500;
  color: #303133;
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
  color: #111827;
}

.pod-label {
  font-size: 11px;
  color: #909399;
}

/* 污点单元格 */
.taint-cell {
  display: flex;
  justify-content: center;
  align-items: center;
  cursor: pointer;
  padding: 5px 0;
}

.taint-badge-wrapper {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.taint-icon {
  color: #111827;
  font-size: 20px;
  transition: all 0.3s;
}

.taint-count {
  position: absolute;
  top: -6px;
  right: -6px;
  background-color: #111827;
  color: #000;
  font-size: 10px;
  font-weight: 600;
  min-width: 16px;
  height: 16px;
  line-height: 16px;
  padding: 0 4px;
  border-radius: 8px;
  text-align: center;
  border: 1px solid #111827;
  z-index: 1;
}

.taint-cell:hover .taint-icon {
  color: #374151;
  transform: scale(1.1);
}

.taint-cell:hover .taint-count {
  background-color: #374151;
  border-color: #374151;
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
  color: #111827;
  font-size: 20px;
  transition: all 0.3s;
}

.label-count {
  position: absolute;
  top: -6px;
  right: -6px;
  background-color: #111827;
  color: #000;
  font-size: 10px;
  font-weight: 600;
  min-width: 16px;
  height: 16px;
  line-height: 16px;
  padding: 0 4px;
  border-radius: 8px;
  text-align: center;
  border: 1px solid #111827;
  z-index: 1;
}

.label-cell:hover .label-icon {
  color: #374151;
  transform: scale(1.1);
}

.label-cell:hover .label-count {
  background-color: #374151;
  border-color: #374151;
}

/* 操作按钮 */
.action-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  color: #111827;
}

.action-btn:hover {
  color: #374151;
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
  color: #111827;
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
  color: #111827;
}

.action-dropdown-menu :deep(.el-dropdown-menu__item:hover .el-icon) {
  color: #111827;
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

/* 状态标签 */
.status-tag {
  border-radius: 8px;
  padding: 6px 14px;
  font-weight: 500;
}

/* 标签弹窗 */
.label-dialog :deep(.el-dialog__header) {
  background: #f5f7fa;
  color: #111827;
  border-radius: 12px 12px 0 0;
  padding: 20px 28px;
  border-bottom: 2px solid #111827;
}

.label-dialog :deep(.el-dialog__title) {
  color: #111827;
  font-size: 18px;
  font-weight: 600;
  letter-spacing: 0.5px;
}

.label-dialog :deep(.el-dialog__body) {
  padding: 24px 28px;
}

.label-dialog :deep(.el-dialog__footer) {
  padding: 16px 28px;
  background: #fafbfc;
  border-top: 1px solid #e0e0e0;
}

/* 标签编辑模式 */
.label-edit-container {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.label-edit-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px 20px;
  background: #f5f7fa;
  border-radius: 8px;
  border: 1px solid #111827;
}

.label-edit-info {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 15px;
  color: #111827;
  font-weight: 500;
}

.label-edit-info .info-icon {
  font-size: 18px;
}

.label-edit-count {
  font-size: 14px;
  color: #111827;
  padding: 6px 14px;
  background: rgba(17, 24, 39, 0.08);
  border-radius: 20px;
  font-weight: 500;
}

.label-edit-list {
  max-height: 420px;
  overflow-y: auto;
  padding: 12px;
  background: linear-gradient(135deg, #f8fafc 0%, #f1f5f9 100%);
  border-radius: 8px;
  border: 1px solid #e0e0e0;
}

.label-edit-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
  padding: 16px;
  background: #fff;
  border-radius: 8px;
  border: 1px solid #e0e0e0;
  transition: all 0.3s;
}

.label-edit-row:hover {
  border-color: #111827;
  box-shadow: 0 4px 12px rgba(17, 24, 39, 0.08);
  transform: translateY(-2px);
}

.label-row-number {
  flex-shrink: 0;
  width: 32px;
  height: 32px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #f5f7fa;
  color: #111827;
  border-radius: 6px;
  font-weight: 600;
  font-size: 14px;
}

.label-row-content {
  flex: 1;
  min-width: 0;
}

.label-input-group {
  display: flex;
  align-items: center;
  gap: 12px;
}

.label-input-wrapper {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.label-input-label {
  font-size: 12px;
  color: #909399;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.label-edit-input {
  width: 100%;
}

.label-edit-input :deep(.el-input__wrapper) {
  background: #fafbfc;
  border: 1px solid #d0d0d0;
  border-radius: 6px;
  transition: all 0.3s;
}

.label-edit-input :deep(.el-input__wrapper:hover) {
  border-color: #111827;
  background: #fff;
}

.label-edit-input :deep(.el-input__wrapper.is-focus) {
  border-color: #111827;
  background: #fff;
  box-shadow: 0 0 0 3px rgba(17, 24, 39, 0.08);
}

.label-edit-input :deep(.el-input__inner) {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 13px;
}

.label-separator {
  color: #909399;
  font-weight: 600;
  font-size: 18px;
  flex-shrink: 0;
}

.remove-btn {
  flex-shrink: 0;
}

.remove-btn:hover {
  transform: scale(1.1);
}

.empty-labels {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  text-align: center;
}

.empty-labels .empty-icon {
  font-size: 48px;
  color: #111827;
  margin-bottom: 16px;
  opacity: 0.5;
}

.empty-labels p {
  font-size: 16px;
  color: #606266;
  margin: 0 0 8px 0;
}

.empty-labels span {
  font-size: 14px;
  color: #909399;
}

.add-label-btn {
  width: 100%;
  height: 44px;
  font-size: 15px;
  border: 2px dashed #111827;
  border-radius: 8px;
  transition: all 0.3s;
}

.add-label-btn:hover {
  border-style: solid;
  border-color: #374151;
  background: rgba(17, 24, 39, 0.05);
  transform: translateY(-2px);
}

.dialog-footer .edit-btn {
  background: #f5f7fa;
  border-color: #111827;
  color: #111827;
}

.dialog-footer .edit-btn:hover {
  background: #f5f7fa;
  border-color: #374151;
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(17, 24, 39, 0.16);
}

.dialog-footer .save-btn {
  background: #f5f7fa;
  border-color: #111827;
  color: #111827;
  min-width: 120px;
}

.dialog-footer .save-btn:hover {
  background: #f5f7fa;
  border-color: #374151;
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(17, 24, 39, 0.16);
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
  background: #f5f7fa !important;
  color: #111827 !important;
  border: 1px solid #111827 !important;
  border-radius: 6px !important;
  font-family: 'Monaco', 'Menlo', monospace !important;
  font-size: 12px !important;
  font-weight: 500 !important;
  cursor: pointer !important;
  transition: all 0.3s !important;
  user-select: none;
}

.label-key-wrapper:hover {
  background: #f5f7fa !important;
  border-color: #374151 !important;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.16) !important;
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
  color: #606266;
  word-break: break-all;
  white-space: pre-wrap;
}

.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

/* 污点弹窗 */
.taint-dialog :deep(.el-dialog__header) {
  background: #f5f7fa;
  color: #111827;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
}

.taint-dialog :deep(.el-dialog__title) {
  color: #111827;
  font-size: 16px;
  font-weight: 600;
}

.taint-dialog-content {
  padding: 8px 0;
}

/* 污点编辑模式 */
.taint-edit-container {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.taint-edit-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px 20px;
  background: #f5f7fa;
  border-radius: 8px;
  border: 1px solid #111827;
}

.taint-edit-info {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 15px;
  color: #111827;
  font-weight: 500;
}

.taint-edit-info .info-icon {
  font-size: 18px;
}

.taint-edit-count {
  font-size: 14px;
  color: #111827;
  padding: 6px 14px;
  background: rgba(17, 24, 39, 0.08);
  border-radius: 20px;
  font-weight: 500;
}

.taint-edit-list {
  max-height: 420px;
  overflow-y: auto;
  padding: 12px;
  background: linear-gradient(135deg, #f8fafc 0%, #f1f5f9 100%);
  border-radius: 8px;
  border: 1px solid #e0e0e0;
}

.taint-edit-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
  padding: 16px;
  background: #fff;
  border-radius: 8px;
  border: 1px solid #e0e0e0;
  transition: all 0.3s;
}

.taint-edit-row:hover {
  border-color: #111827;
  box-shadow: 0 4px 12px rgba(17, 24, 39, 0.08);
  transform: translateY(-2px);
}

.taint-row-number {
  flex-shrink: 0;
  width: 32px;
  height: 32px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #f5f7fa;
  color: #111827;
  border-radius: 6px;
  font-weight: 600;
  font-size: 14px;
}

.taint-row-content {
  flex: 1;
  min-width: 0;
}

.taint-input-group {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.taint-input-wrapper {
  flex: 1;
  min-width: 120px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.taint-input-label {
  font-size: 12px;
  color: #909399;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.taint-edit-input {
  width: 100%;
}

.taint-edit-input :deep(.el-input__wrapper) {
  background: #fafbfc;
  border: 1px solid #d0d0d0;
  border-radius: 6px;
  transition: all 0.3s;
}

.taint-edit-input :deep(.el-input__wrapper:hover) {
  border-color: #111827;
  background: #fff;
}

.taint-edit-input :deep(.el-input__wrapper.is-focus) {
  border-color: #111827;
  background: #fff;
  box-shadow: 0 0 0 2px rgba(17, 24, 39, 0.08);
}

.taint-separator {
  color: #909399;
  font-weight: 600;
  font-size: 14px;
  flex-shrink: 0;
}

.taint-effect-wrapper {
  min-width: 160px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.taint-effect-select {
  width: 100%;
}

.taint-effect-select :deep(.el-input__wrapper) {
  background: #fafbfc;
  border: 1px solid #d0d0d0;
  border-radius: 6px;
}

.taint-effect-select :deep(.el-input__wrapper:hover) {
  border-color: #111827;
  background: #fff;
}

.effect-option {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
}

.effect-desc {
  font-size: 12px;
  color: #909399;
}

.empty-taints {
  padding: 40px 20px;
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}

.empty-taints .empty-icon {
  font-size: 48px;
  color: #111827;
  opacity: 0.5;
}

.empty-taints p {
  font-size: 16px;
  color: #606266;
  margin: 0 0 4px 0;
}

.empty-taints span {
  font-size: 14px;
  color: #909399;
}

.add-taint-btn {
  width: 100%;
  height: 44px;
  font-size: 15px;
  border: 2px dashed #111827;
  border-radius: 8px;
  transition: all 0.3s;
}

.add-taint-btn:hover {
  border-style: solid;
  border-color: #374151;
  background: rgba(17, 24, 39, 0.05);
  transform: translateY(-2px);
}

/* 表格样式 */
.taint-table {
  width: 100%;
}

.taint-table :deep(.el-table__cell) {
  padding: 8px 0;
}

.taint-key-wrapper {
  display: inline-flex !important;
  align-items: center !important;
  gap: 6px !important;
  padding: 5px 12px !important;
  background: #f5f7fa !important;
  color: #111827 !important;
  border: 1px solid #111827 !important;
  border-radius: 6px !important;
  font-family: 'Monaco', 'Menlo', monospace !important;
  font-size: 12px !important;
  font-weight: 500 !important;
  cursor: pointer !important;
  transition: all 0.3s !important;
  user-select: none;
}

.taint-key-wrapper:hover {
  background: #f5f7fa !important;
  border-color: #374151 !important;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.16) !important;
  transform: translateY(-1px);
}

.taint-key-wrapper:active {
  transform: translateY(0);
}

.taint-key-text {
  flex: 1;
  word-break: break-all;
  line-height: 1.4;
  white-space: pre-wrap;
}

.copy-icon {
  font-size: 14px;
  flex-shrink: 0;
  opacity: 0.6;
  transition: opacity 0.3s;
}

.taint-key-wrapper:hover .copy-icon {
  opacity: 1;
}

.taint-value {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 13px;
  color: #606266;
  word-break: break-all;
  white-space: pre-wrap;
}

.effect-tag {
  font-family: 'Monaco', 'Menlo', monospace;
  font-size: 12px;
  font-weight: 500;
}

/* 响应式设计 */
@media (max-width: 1400px) {
  .stats-grid {
    grid-template-columns: repeat(2, 1fr);
  }
}

@media (max-width: 768px) {
  .stats-grid {
    grid-template-columns: 1fr;
  }



  .cluster-select {
    width: 100%;
  }
}

/* YAML 编辑弹窗 */
.yaml-dialog :deep(.el-dialog__header) {
  background: #ffffff;
  color: #111827;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
  border-bottom: 1px solid #dcdfe6;
}

.yaml-dialog :deep(.el-dialog__title) {
  color: #111827;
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

.yaml-editor-wrapper {
  display: flex;
  border: 1px solid #dcdfe6;
  border-radius: 6px;
  overflow: hidden;
  background-color: #ffffff;
}

.yaml-line-numbers {
  background-color: #f5f7fa;
  color: #606266;
  padding: 16px 8px;
  text-align: right;
  font-family: 'Monaco', 'Menlo', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
  user-select: none;
  overflow: hidden;
  min-width: 40px;
  border-right: 1px solid #e4e7ed;
}

.line-number {
  height: 20.8px;
  line-height: 1.6;
}

.yaml-textarea {
  flex: 1;
  background-color: #ffffff;
  color: #111827;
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

/* Shell 终端对话框 */
.shell-dialog-content {
  padding: 0;
}

.terminal-container {
  width: 100%;
  height: 500px;
  background-color: #ffffff;
  border-radius: 4px;
  overflow: hidden;
}

/* 批量操作栏 */
.batch-actions-bar {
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

.batch-actions-left {
  display: flex;
  align-items: center;
}

.batch-actions-left :deep(.el-checkbox__label) {
  font-size: 15px;
  color: #1a1a1a;
  font-weight: 600;
}

/* 批量操作栏内的复选框样式 */
.batch-actions-left :deep(.el-checkbox__inner) {
  border: 2px solid #111827;
  background: #ffffff;
  width: 20px;
  height: 20px;
  border-radius: 4px;
}

.batch-actions-left :deep(.el-checkbox__inner:hover) {
  border-color: #374151;
  box-shadow: 0 0 0 3px rgba(17, 24, 39, 0.08);
}

.batch-actions-left :deep(.el-checkbox__input.is-checked .el-checkbox__inner) {
  background: #111827;
  border-color: #111827;
}

.batch-actions-left :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner) {
  background: #111827;
  border-color: #111827;
}

.batch-actions-left :deep(.el-checkbox__input.is-checked .el-checkbox__inner::after) {
  border-color: #ffffff;
  border-width: 2px;
}

.batch-actions-left :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner::before) {
  background-color: #ffffff;
}

.selected-count {
  font-size: 15px;
  color: #1a1a1a;
  font-weight: 700;
  padding: 8px 16px;
  background: #ffffff;
  border: 2px solid #111827;
  border-radius: 8px;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.12);
}

.selected-count::before {
  content: '';
  width: 10px;
  height: 10px;
  background: #111827;
  border-radius: 50%;
  animation: pulse 2s ease-in-out infinite;
}

@keyframes pulse {
  0%, 100% {
    opacity: 1;
    transform: scale(1);
    box-shadow: 0 0 0 0 rgba(17, 24, 39, 0.35);
  }
  50% {
    opacity: 0.8;
    transform: scale(1.05);
    box-shadow: 0 0 0 6px rgba(17, 24, 39, 0);
  }
}

.batch-actions-right {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}

.batch-actions-right .el-button {
  border-radius: 8px;
  font-weight: 600;
  font-size: 14px;
  padding: 10px 18px;
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
  border: 2px solid currentColor;
  background: #1a1a1a;
  color: #ffffff;
  border-color: #1a1a1a;
}

.batch-actions-right .el-button:hover {
  transform: translateY(-2px);
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.25);
  background: #333333;
  border-color: #333333;
  color: #ffffff;
}

/* 移除特定按钮类型的颜色样式，统一使用黑底白字 */
.batch-actions-right .el-button--primary,
.batch-actions-right .el-button--warning,
.batch-actions-right .el-button--info,
.batch-actions-right .el-button--danger,
.batch-actions-right .el-button--success {
  background: #1a1a1a;
  border-color: #1a1a1a;
  color: #ffffff;
}

.batch-actions-right .el-button--primary:hover,
.batch-actions-right .el-button--warning:hover,
.batch-actions-right .el-button--info:hover,
.batch-actions-right .el-button--danger:hover,
.batch-actions-right .el-button--success:hover {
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
  border: 2px solid #111827;
  background: transparent;
  width: 18px;
  height: 18px;
  transition: all 0.3s cubic-bezier(0.4, 0, 0.2, 1);
}

.modern-table :deep(.el-checkbox__inner:hover) {
  border-color: #4b5563;
  box-shadow: 0 0 0 2px rgba(17, 24, 39, 0.08);
}

.modern-table :deep(.el-checkbox__input.is-checked .el-checkbox__inner) {
  background: linear-gradient(135deg, #111827 0%, #374151 100%);
  border-color: #111827;
}

.modern-table :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner) {
  background: linear-gradient(135deg, #111827 0%, #374151 100%);
  border-color: #111827;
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
  background: rgba(17, 24, 39, 0.05) !important;
}

.modern-table :deep(.el-table__body tr:hover td) {
  background: rgba(17, 24, 39, 0.03) !important;
}

/* 批量标签对话框 */
.batch-label-dialog :deep(.el-dialog__header) {
  background: #ffffff;
  color: #111827;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
  border-bottom: 1px solid #dcdfe6;
}

.batch-label-dialog :deep(.el-dialog__title) {
  color: #111827;
  font-size: 16px;
  font-weight: 600;
}

.batch-label-content {
  padding: 10px 0;
}

.form-tip {
  font-size: 12px;
  color: #909399;
  margin-top: 8px;
  line-height: 1.4;
}

.batch-label-list {
  width: 100%;
}

.batch-label-row {
  display: flex;
  align-items: center;
  margin-bottom: 12px;
}

.label-separator {
  color: #909399;
  font-weight: 600;
  margin: 0 8px;
}

/* 批量污点对话框 */
.batch-taint-dialog :deep(.el-dialog__header) {
  background: #ffffff;
  color: #111827;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
  border-bottom: 1px solid #dcdfe6;
}

.batch-taint-dialog :deep(.el-dialog__title) {
  color: #111827;
  font-size: 16px;
  font-weight: 600;
}

.batch-taint-content {
  padding: 10px 0;
}

.batch-taint-list {
  width: 100%;
}

.batch-taint-row {
  display: flex;
  align-items: center;
  margin-bottom: 12px;
}

.taint-separator {
  color: #909399;
  font-weight: 600;
  margin: 0 4px;
}

/* 批量操作结果对话框 */
.batch-result-dialog :deep(.el-dialog__header) {
  background: #ffffff;
  color: #111827;
  border-radius: 8px 8px 0 0;
  padding: 20px 24px;
  border-bottom: 1px solid #dcdfe6;
}

.batch-result-dialog :deep(.el-dialog__title) {
  color: #111827;
  font-size: 16px;
  font-weight: 600;
}

.batch-result-content {
  padding: 10px 0;
}

.result-summary {
  display: flex;
  justify-content: center;
  padding: 20px 0;
}

.result-table {
  margin-top: 20px;
}

.node-monitor-dialog :deep(.el-dialog__body) {
  padding: 0;
}

.monitor-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
  max-height: 74vh;
  min-height: 240px;
  padding: 20px;
  overflow: auto;
}

.monitor-overview-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.monitor-metric {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  padding: 14px;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  background: #ffffff;
}

.monitor-metric-label {
  color: #909399;
  font-size: 12px;
  font-weight: 600;
}

.monitor-metric-value {
  color: #111827;
  font-size: 20px;
  font-weight: 700;
  line-height: 1.2;
}

.monitor-metric-sub {
  color: #606266;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.monitor-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.monitor-section-title {
  color: #111827;
  font-size: 14px;
  font-weight: 700;
}

.monitor-section-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.monitor-chart-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-top: -4px;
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

.monitor-history-chart {
  width: 100%;
  height: 340px;
  min-height: 340px;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  background: #ffffff;
}

.monitor-detail-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 0.8fr);
  gap: 16px;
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
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid #e4e7ed;
  border-radius: 8px;
  background: #ffffff;
}

.condition-row div,
.event-content {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: 4px;
}

.condition-row span,
.event-content span {
  color: #909399;
  font-size: 12px;
}

.distribution-row {
  align-items: center;
}

.event-row {
  justify-content: flex-start;
}

.event-content p {
  margin: 0;
  color: #606266;
  font-size: 13px;
  line-height: 1.45;
  word-break: break-word;
}

@media (max-width: 1180px) {
  .monitor-overview-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .monitor-overview-grid {
    grid-template-columns: 1fr;
  }

  .monitor-detail-grid {
    grid-template-columns: 1fr;
  }

  .monitor-section-title-row {
    align-items: stretch;
    flex-direction: column;
  }
}
</style>
