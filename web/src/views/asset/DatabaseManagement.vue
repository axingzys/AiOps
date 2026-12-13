<template>
  <div class="database-page" :class="{ 'database-asset-page': surface === 'asset' }">
    <AssetPageHeader v-if="surface === 'asset'" :title="pageTitle" description="管理数据库实例、访问权限和 SQL 控制台">
      <template #icon><el-icon><DataLine /></el-icon></template>
      <template v-if="uiPermissions.instanceCreate" #actions>
        <el-button class="asset-primary-action" :icon="Plus" @click="openInstanceDialog()">新增实例</el-button>
      </template>
    </AssetPageHeader>
    <div v-else class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><DataLine /></el-icon>
        </div>
        <div>
          <h2 class="page-title">{{ pageTitle }}</h2>
        </div>
      </div>
      <div class="header-actions">
        <RouterLink v-if="surface === 'monitor'" class="database-nav-link" :to="{ path: '/monitor/databases', query: normalizeDatabaseRouteQuery(route.query, 'diagnosis', { instanceId: undefined, panel: undefined, range: undefined, databaseName: undefined }) }">返回数据库列表</RouterLink>
        <RouterLink v-if="surface === 'audit' && uiPermissions.platformAuditView" class="database-nav-link" :to="{ path: '/audit/operation-logs', query: { module: '数据库管理' } }">平台变更与拒绝记录</RouterLink>
      </div>
    </div>

    <el-alert v-if="surface !== 'asset' && uiPermissionsLoaded && !visibleDatabaseTabs.length" title="当前账号没有此页面的访问权限" type="warning" :closable="false" show-icon />
    <el-tabs v-else v-model="activeTab" :class="surface === 'asset' ? 'asset-tab-panel asset-tabs' : 'main-tabs database-single-view'">
      <el-tab-pane v-if="isDatabaseTabVisible('instances')" label="实例管理" name="instances">
        <div class="asset-filter-bar">
          <div class="asset-filter-fields">
            <el-input
              v-model="query.keyword"
              placeholder="搜索实例名称、地址、默认库、业务系统..."
              clearable
              class="asset-filter-search"
              @keyup.enter="loadInstances"
              @clear="loadInstances"
            >
              <template #prefix>
                <el-icon><Search /></el-icon>
              </template>
            </el-input>

            <el-select v-model="query.dbType" placeholder="数据库类型" clearable class="asset-filter-select" @change="loadInstances">
              <el-option v-for="item in supportedTypes" :key="item.type" :label="item.name" :value="item.type" />
            </el-select>

            <el-select v-model="query.status" placeholder="状态" clearable class="asset-filter-select" @change="loadInstances">
              <el-option label="启用" value="enabled" />
              <el-option label="禁用" value="disabled" />
            </el-select>

            <el-select v-model="query.environment" placeholder="环境" clearable class="asset-filter-select" @change="loadInstances">
              <el-option label="生产" value="prod" />
              <el-option label="预发" value="staging" />
              <el-option label="测试" value="test" />
              <el-option label="开发" value="dev" />
            </el-select>
          </div>
          <div class="asset-filter-actions">
            <el-button class="reset-btn" @click="resetQuery">
              <el-icon style="margin-right: 4px;"><RefreshLeft /></el-icon>
              重置
            </el-button>
          </div>
        </div>

        <div class="asset-table-panel">
          <el-table
            :data="instances"
            v-loading="loading"
            class="asset-list-table"
          >
            <el-table-column label="实例名称" min-width="170">
              <template #default="{ row }">
                <div class="instance-name">
                  <button
                    type="button"
                    class="instance-workbench-trigger"
                    :aria-label="`打开 ${row.name || `实例 #${row.id}`} 的实例工作台`"
                    @click="openInstanceWorkbench(row)"
                  >
                    {{ row.name }}
                  </button>
                  <el-tag v-if="row.environment" size="small" type="info">{{ environmentText(row.environment) }}</el-tag>
                  <el-button
                    v-if="hasDatabaseTabPermission('diagnosis') && hasDatabasePermission(row, DATABASE_PERMISSION.DIAGNOSIS)"
                    type="primary"
                    link
                    @click="handleDatabaseWorkspaceNavigate({ tab: 'diagnosis', instanceId: row.id, sourceKey: 'instance-overview' })"
                  >
                    查看监控
                  </el-button>
                </div>
              </template>
            </el-table-column>
            <el-table-column v-if="uiPermissions.tabDiagnosis" label="采集状态" min-width="136">
              <template #default="{ row }">
                <div>{{ databaseCollectionStatusText[collectionStates.get(row.id)?.status || ''] || '—' }}</div>
                <small v-if="collectionStates.get(row.id)?.lastSuccessAt" class="collection-time">{{ formatCollectionTime(collectionStates.get(row.id)?.lastSuccessAt) }}</small>
              </template>
            </el-table-column>
            <el-table-column label="类型" width="130" align="center">
              <template #default="{ row }">
                <el-tag :type="dbTypeTag(row.dbType)">
                  {{ row.dbTypeText || row.dbType }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="版本" width="120" show-overflow-tooltip>
              <template #default="{ row }">
                <el-tooltip :content="row.versionDetail || row.version || '-'" placement="top" :disabled="!(row.versionDetail || row.version)">
                  <span>{{ row.version || '-' }}</span>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column label="地址" min-width="220">
              <template #default="{ row }">
                <span class="mono">{{ row.endpoint || `${row.host}:${row.port}` }}</span>
              </template>
            </el-table-column>
            <el-table-column label="默认库" min-width="130">
              <template #default="{ row }">
                <span>{{ row.defaultDatabase || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="业务系统" min-width="140">
              <template #default="{ row }">
                <span>{{ row.businessSystem || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="负责人" min-width="110">
              <template #default="{ row }">
                <span>{{ row.owner || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="90" align="center">
              <template #default="{ row }">
                <el-tag :type="row.status === 'enabled' ? 'success' : 'info'">
                  {{ row.statusText || (row.status === 'enabled' ? '启用' : '禁用') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="最近测试" width="170" align="center">
              <template #default="{ row }">
                {{ row.lastTestAt || '-' }}
              </template>
            </el-table-column>
            <el-table-column label="最近同步" width="170" align="center">
              <template #default="{ row }">
                {{ row.lastSyncAt || '-' }}
              </template>
            </el-table-column>
            <el-table-column label="容量增长" width="170" align="center">
              <template #default="{ row }">
                <div v-if="row.capacitySizeText" class="capacity-summary-cell">
                  <span>{{ row.capacitySizeText }}</span>
                  <el-tag size="small" :type="Number(row.capacityGrowthPercent || 0) >= 50 ? 'warning' : 'info'">
                    {{ row.capacityGrowthText || '0 B' }}
                  </el-tag>
                </div>
                <span v-else>-</span>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="300" align="center" fixed="right">
              <template #default="{ row }">
                <el-tooltip :content="canUseDatabaseFeature(row, DATABASE_PERMISSION.MANAGE, 'testEnabled') ? '连接测试' : '无连接测试权限或该类型暂未接入'" placement="top">
                  <el-button link type="primary" :loading="testingId === row.id" :disabled="!canUseDatabaseFeature(row, DATABASE_PERMISSION.MANAGE, 'testEnabled')" @click="handleTest(row)">
                    <el-icon><Connection /></el-icon>
                  </el-button>
                </el-tooltip>

                <el-tooltip :content="canUseDatabaseFeature(row, DATABASE_PERMISSION.MANAGE, 'metadataEnabled') ? '同步结构' : '无同步权限或该类型暂未接入'" placement="top">
                  <el-button link type="success" :loading="syncingId === row.id" :disabled="!canUseDatabaseFeature(row, DATABASE_PERMISSION.MANAGE, 'metadataEnabled')" @click="handleSync(row)">
                    <el-icon><Refresh /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip :content="row.status === 'enabled' ? '禁用' : '启用'" placement="top">
                  <el-button link :type="row.status === 'enabled' ? 'warning' : 'success'" :disabled="!hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)" @click="toggleInstanceStatus(row)">
                    <el-icon><Switch /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip content="编辑" placement="top">
                  <el-button link type="primary" :disabled="!hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)" @click="openInstanceDialog(row)">
                    <el-icon><Edit /></el-icon>
                  </el-button>
                </el-tooltip>
                <el-tooltip content="删除" placement="top">
                  <el-button link type="danger" :disabled="!hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)" @click="handleDelete(row)">
                    <el-icon><Delete /></el-icon>
                  </el-button>
                </el-tooltip>
              </template>
            </el-table-column>
          </el-table>

          <div class="asset-table-footer">
            <el-pagination
              v-model:current-page="query.page"
              v-model:page-size="query.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="total"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadInstances"
              @current-change="loadInstances"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('permissions') && canManageInstancePermissions" label="实例权限" name="permissions" lazy>
        <div class="backup-card">
          <el-alert
            :title="permissionModeAlertTitle"
            :type="permissionMode === 'whitelist' ? 'success' : 'warning'"
            :closable="false"
            show-icon
            class="permission-mode-alert"
          />
          <div class="backup-toolbar">
            <div class="backup-toolbar-group">
              <el-input
                v-model="permissionQuery.keyword"
                placeholder="搜索角色或实例"
                clearable
                class="audit-search-input"
                @keyup.enter="loadInstancePermissions"
                @clear="loadInstancePermissions"
              >
                <template #prefix>
                  <el-icon><Search /></el-icon>
                </template>
              </el-input>
              <el-select v-model="permissionQuery.roleId" placeholder="角色" clearable filterable class="audit-select" @change="loadInstancePermissions">
                <el-option v-for="role in roleOptions" :key="role.id" :label="role.name" :value="role.id" />
              </el-select>
              <el-select v-model="permissionQuery.instanceId" placeholder="实例" clearable filterable class="audit-select" @change="loadInstancePermissions">
                <el-option v-for="item in instanceOptions" :key="item.id" :label="item.name" :value="item.id" />
              </el-select>
            </div>
            <el-button
              v-if="canManageInstancePermissions"
              type="primary"
              plain
              @click="router.push({ path: '/roles', query: { tab: 'databases' } })"
            >
              前往角色管理配置授权
            </el-button>
          </div>
          <p class="permission-readonly-note">数据库实例角色授权已统一收口至「系统管理 → 角色管理」，此处提供按实例/角色的只读查看。</p>

          <el-table
            :data="permissionRows"
            v-loading="permissionLoading"
            stripe
            class="modern-table"
            :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
          >
            <el-table-column label="角色" min-width="180">
              <template #default="{ row }">
                <div class="instance-name">
                  <span>{{ row.roleName || '-' }}</span>
                  <el-tag v-if="row.roleCode" size="small" type="info">{{ row.roleCode }}</el-tag>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="数据库实例" min-width="200">
              <template #default="{ row }">{{ row.instanceName || '-' }}</template>
            </el-table-column>
            <el-table-column label="权限" min-width="360">
              <template #default="{ row }">
                <div class="permission-tag-list">
                  <el-tag
                    v-for="item in databasePermissionOptions.filter(option => hasPermissionMask(row.permissions, option.value))"
                    :key="item.value"
                    size="small"
                    type="primary"
                  >
                    {{ item.label }}
                  </el-tag>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="数据库范围" min-width="160">
              <template #default="{ row }">{{ row.databaseScope === 'all' ? '全部数据库' : row.databaseScope === 'selected' ? (row.databaseNames || []).join('、') : '初始数据库' }}</template>
            </el-table-column>
            <el-table-column label="更新时间" width="170" align="center">
              <template #default="{ row }">{{ row.updatedAt || '-' }}</template>
            </el-table-column>
            <el-table-column v-if="canManageInstancePermissions" label="操作" width="130" align="center" fixed="right">
              <template #default="{ row }">
                <el-button
                  link
                  type="primary"
                  @click="router.push({ path: '/roles', query: { roleId: String(row.roleId), tab: 'databases' } })"
                >
                  前往角色管理
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="pagination-container">
            <el-pagination
              v-model:current-page="permissionQuery.page"
              v-model:page-size="permissionQuery.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="permissionTotal"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadInstancePermissions"
              @current-change="loadInstancePermissions"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('schemas')" label="结构浏览" name="schemas" lazy>
        <div class="metadata-browser" :style="structureColors">
          <div class="metadata-toolbar">
            <div class="metadata-selector">
              <span class="toolbar-label">数据库实例</span>
              <el-select
                v-model="metadataInstanceId"
                placeholder="请选择实例"
                filterable
                class="metadata-instance-select"
                @change="handleMetadataInstanceChange"
              >
                <el-option
                  v-for="item in metadataInstances"
                  :key="item.id"
                  :label="`${item.name}（${item.endpoint || `${item.host}:${item.port}`}）`"
                  :value="item.id"
                />
              </el-select>
              <el-radio-group v-if="currentMetadataInstance?.dbType === 'postgresql'" v-model="metadataBrowseMode" size="small" aria-label="结构数据来源">
                <el-radio-button value="live">实时目录</el-radio-button>
                <el-radio-button value="snapshot">结构快照</el-radio-button>
              </el-radio-group>
            </div>
            <MetadataSyncPanel v-if="metadataInstanceId && currentMetadataInstance?.dbType === 'postgresql'" ref="metadataSyncPanel" :instance-id="metadataInstanceId" :databases="metadataDatabases" :current-database="metadataDatabaseName" :can-sync="canUseDatabaseFeature(currentMetadataInstance, DATABASE_PERMISSION.MANAGE, 'metadataEnabled')" @completed="handleMetadataBatchComplete" />
            <el-button v-else
              type="primary"
              :disabled="!metadataInstanceId || !canUseDatabaseFeature(currentMetadataPermissionInstance, DATABASE_PERMISSION.MANAGE, 'metadataEnabled')"
              :loading="syncingId === metadataInstanceId"
              @click="handleSync()"
            >
              <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
              {{ currentMetadataInstance?.dbType === 'postgresql' ? '同步本库' : '同步元数据' }}
            </el-button>
          </div>

          <el-alert v-if="metadataBrowseMode === 'snapshot' && selectedMetadataDatabase?.syncStatus === 'failed'" type="warning" :closable="false" show-icon :title="`本库同步失败：${selectedMetadataDatabase.syncError || '请重试'}`" :description="selectedMetadataDatabase.lastSyncAt ? '当前显示上一次成功同步的结构快照。' : '本库尚无成功同步的结构快照。'" />
          <div v-if="!metadataInstanceId || !currentMetadataInstance" class="metadata-empty"><el-empty description="请先选择一个数据库实例" :image-size="82" /></div>
          <DatabaseStructureWorkbench
            v-else ref="metadataWorkbench"
            :instance-id="metadataInstanceId" :instance-name="currentMetadataInstance.name" :db-type="currentMetadataInstance.dbType"
            :database-name="metadataDatabaseName" :mode="currentMetadataInstance.dbType === 'postgresql' ? metadataBrowseMode : 'snapshot'"
            :databases="metadataDatabases" :catalog-loading="metadataDatabasesLoading" :can-browse="canBrowseMetadataDatabase"
            :can-query="canUseDatabaseFeature(currentMetadataPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled') && isDatabaseTabVisible('query')"
            :can-export="hasDatabasePermission(currentMetadataPermissionInstance, DATABASE_PERMISSION.EXPORT)" :exporting="dictionaryExporting"
            :sync-time="currentMetadataInstance.dbType === 'postgresql' ? selectedMetadataDatabase?.lastSyncAt : currentMetadataInstance.lastSyncAt" :initial-location="metadataRequestedLocation"
            @selection="handleStructureSelection" @update:database-name="handleMetadataDatabaseChange" @update:mode="metadataBrowseMode = $event"
            @refresh-databases="refreshMetadataDatabases" @query="openBrowserQuery" @export="handleExportDictionary"
            @relations="loadTableDetails(selectedTable)" @contextmenu="handleStructureContextMenu"
          >
            <template #relations>
              <div v-if="selectedTable && !isRedisMetadataInstance" class="relation-panel">
                <el-alert v-if="metadataRelationsError" :title="metadataRelationsError" type="error" :closable="false"><el-button link @click="loadTableDetails(selectedTable)">重新加载</el-button></el-alert>
                <div class="panel-title relation-panel-title">
                  <div class="detail-panel-heading">
                    <el-icon><Connection /></el-icon>
                    <span>表关系</span>
                    <el-tag size="small" type="info">{{ tableRelations.length }}</el-tag>
                  </div>
                  <div class="relation-filters">
                    <el-select v-model="relationSourceFilter" size="small" class="relation-filter-select" @change="handleRelationFilterChange">
                      <el-option label="全部关系" value="all" />
                      <el-option label="数据库外键" value="foreign_key" />
                      <el-option label="推断关系" value="inferred" />
                    </el-select>
                    <el-switch
                      v-model="includeInferredRelations"
                      size="small"
                      active-text="含推断"
                      inactive-text="仅外键"
                      @change="handleRelationFilterChange"
                    />
                  </div>
                </div>

                <div class="relation-toolbar relation-toolbar-wide">
                  <div class="relation-summary">
                    <el-tag type="success" size="small">外键 {{ relationSummary?.foreignKeys || 0 }}</el-tag>
                    <el-tag type="warning" size="small">推断 {{ relationSummary?.inferred || 0 }}</el-tag>
                    <el-tag type="primary" size="small">引用外部 {{ relationSummary?.outgoing || 0 }}</el-tag>
                    <el-tag type="success" size="small">被引用 {{ relationSummary?.incoming || 0 }}</el-tag>
                  </div>
                  <span class="relation-current-table">
                    当前表：{{ relationEndpointLabel(selectedTable.schemaName, selectedTable.tableName) }}
                  </span>
                </div>

                <div v-if="tableRelations.length > 0" class="relation-mini-graph relation-mini-graph-wide">
                  <div class="relation-graph-column">
                    <span class="relation-graph-title">引用当前表</span>
                    <button
                      v-for="item in incomingTableRelations"
                      :key="`in-${item.id}`"
                      type="button"
                      class="relation-node relation-node-related"
                      @click="handleOpenRelationTable(item)"
                    >
                      {{ relationEndpointLabel(item.schemaName, item.tableName) }}
                    </button>
                  </div>
                  <div class="relation-node relation-node-current">
                    <strong>{{ selectedTable.tableName }}</strong>
                    <span>{{ selectedTable.schemaName }}</span>
                  </div>
                  <div class="relation-graph-column">
                    <span class="relation-graph-title">当前表引用</span>
                    <button
                      v-for="item in outgoingTableRelations"
                      :key="`out-${item.id}`"
                      type="button"
                      class="relation-node relation-node-related"
                      @click="handleOpenRelationTable(item)"
                    >
                      {{ relationEndpointLabel(item.referencedSchemaName, item.referencedTableName) }}
                    </button>
                  </div>
                </div>

                <el-table :data="tableRelations" v-loading="detailsLoading" stripe height="460" class="metadata-table relation-table relation-table-wide">
                  <el-table-column label="方向" width="96">
                    <template #default="{ row }">
                      <el-tag :type="relationDirectionTagType(row.direction)" size="small">{{ relationDirectionText(row.direction) }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="来源表" min-width="210" show-overflow-tooltip>
                    <template #default="{ row }">{{ relationEndpointLabel(row.schemaName, row.tableName) }}</template>
                  </el-table-column>
                  <el-table-column label="来源字段" min-width="150" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.columnName || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="目标表" min-width="210" show-overflow-tooltip>
                    <template #default="{ row }">{{ relationEndpointLabel(row.referencedSchemaName, row.referencedTableName) }}</template>
                  </el-table-column>
                  <el-table-column label="目标字段" min-width="150" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.referencedColumnName || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="类型" width="96">
                    <template #default="{ row }">
                      <el-tag :type="relationTypeTagType(row.relationType)" size="small">{{ row.relationTypeText }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="来源" min-width="130" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.relationSourceText || row.relationSource || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="可信度" width="90" align="center">
                    <template #default="{ row }">
                      <el-tag :type="relationConfidenceTagType(row.confidence)" size="small">{{ row.confidence || '-' }}</el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column label="影响" min-width="260" show-overflow-tooltip>
                    <template #default="{ row }">
                      <el-tag :type="relationImpactTagType(row.impactLevel)" size="small">{{ relationImpactText(row.impactLevel) }}</el-tag>
                      <span class="relation-impact-text">{{ row.impactText || '-' }}</span>
                    </template>
                  </el-table-column>
                  <el-table-column label="ON UPDATE" width="120" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.onUpdate || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="ON DELETE" width="120" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.onDelete || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="规则" min-width="180" show-overflow-tooltip>
                    <template #default="{ row }">
                      {{ row.constraintName || row.comment || '-' }}
                    </template>
                  </el-table-column>
                  <el-table-column label="操作" width="176" fixed="right">
                    <template #default="{ row }">
                      <el-button link type="primary" @click.stop="handleOpenRelationTable(row)">跳转</el-button>
                      <el-button link type="primary" @click.stop="handleCopyRelationJoin(row)">JOIN</el-button>
                      <el-button link type="primary" @click.stop="openRelationDetail(row)">详情</el-button>
                    </template>
                  </el-table-column>
                  <template #empty>
                    <el-empty description="暂无表关系，重新同步后可查看外键或推断关系" :image-size="64" />
                  </template>
                </el-table>
              </div>
            </template>
          </DatabaseStructureWorkbench>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('query')" label="SQL 控制台" name="query" lazy>
        <div class="query-console">
          <div class="query-editor-tabs" role="tablist" aria-label="SQL 编辑器">
            <div v-for="tab in editorTabs" :key="tab.id" class="query-editor-tab">
              <el-button role="tab" :aria-selected="activeEditorTab === tab.id" :type="activeEditorTab === tab.id ? 'primary' : 'default'" :disabled="queryTargetBusy" @click="selectEditorTab(tab.id)">{{ tab.title }}</el-button>
              <el-button v-if="editorTabs.length > 1" link :aria-label="`关闭 ${tab.title}`" :disabled="queryTargetBusy" @click="closeEditorTab(tab.id)">×</el-button>
            </div>
            <el-button :disabled="queryTargetBusy || editorTabs.length >= 8" @click="addEditorTab">+ 新建查询</el-button>
            <span class="toolbar-label">切换标签保留各自 SQL 和结果</span>
          </div>
          <el-alert
            :title="queryConsoleAlert"
            type="info"
            show-icon
            :closable="false"
            class="query-safety-alert"
          />

          <div class="query-context-panel">
            <div class="query-context-selects">
              <div class="query-field query-instance-field">
                <span class="query-field-label">实例</span>
                <el-select
                  v-model="queryInstanceId"
                  :disabled="queryTargetBusy"
                  placeholder="请选择实例"
                  filterable
                  class="query-select"
                  @change="handleQueryInstanceChange"
                >
                  <el-option
                    v-for="item in queryInstances"
                    :key="item.id"
                    :label="`${item.name}（${item.endpoint || `${item.host}:${item.port}`}）`"
                    :value="item.id"
                  />
                </el-select>
              </div>
              <div v-if="currentQueryInstance?.dbType === 'postgresql'" class="query-field">
                <span class="query-field-label">数据库</span>
                <el-select v-model="queryDatabaseName" placeholder="请选择数据库" filterable :loading="queryDatabasesLoading" :disabled="queryTargetBusy" class="query-select" @change="handleQueryDatabaseChange">
                  <el-option v-for="db in queryDatabases" :key="db.databaseName" :label="db.databaseName" :value="db.databaseName" :disabled="!db.allowsConnections || !db.hasConnectPrivilege" />
                </el-select>
              </div>
              <div class="query-field">
                <span class="query-field-label">{{ isRedisQueryInstance ? '逻辑 DB' : 'Schema' }}</span>
                <el-select :disabled="queryTargetBusy" v-model="querySchemaName" :placeholder="querySchemaPlaceholder" clearable filterable class="query-select query-schema-select">
                  <el-option v-for="item in querySchemas" :key="item.schemaName" :label="item.schemaName" :value="item.schemaName" />
                </el-select>
              </div>
            </div>
            <div class="query-context-tags">
              <el-tag size="small" :type="dbTypeTag(currentQueryInstance?.dbType || '')">
                {{ currentQueryInstance?.dbTypeText || currentQueryInstance?.dbType || '未选择' }}
              </el-tag>
              <el-tag v-if="currentQueryInstance?.environment" size="small" :type="currentQueryInstance.environment === 'prod' ? 'danger' : 'info'">
                {{ environmentText(currentQueryInstance.environment) }}
              </el-tag>
              <span class="query-endpoint">
                {{ currentQueryInstance?.endpoint || (currentQueryInstance ? `${currentQueryInstance.host}:${currentQueryInstance.port}` : '-') }}
              </span>
              <el-tag v-if="canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.EXPORT, 'queryEnabled')" size="small" type="success">可导出</el-tag>
              <el-tag v-if="canUseQueryUnlimitedRows" size="small" type="danger">可不限行数</el-tag>
            </div>
          </div>

          <div class="query-workbench">
            <div class="query-editor-panel">
              <div class="query-panel-header">
                <div>
                  <span class="query-section-eyebrow">{{ isRedisQueryInstance ? 'COMMAND' : 'SQL' }}</span>
                  <h3>编辑器</h3>
                </div>
                <div class="query-mode-control">
                  <el-radio-group v-if="!isRedisQueryInstance" v-model="queryConsoleMode" size="small">
                    <el-radio-button label="read">查询</el-radio-button>
                    <el-radio-button label="write" :disabled="!canWriteCurrentQueryInstance">写入</el-radio-button>
                    <el-radio-button label="ddl" :disabled="!canDDLCurrentQueryInstance">DDL</el-radio-button>
                  </el-radio-group>
                  <el-tag :type="queryConsoleModeTagType">{{ queryConsoleModeLabel }}</el-tag>
                </div>
              </div>

              <el-alert
                v-if="isProductionQueryInstance"
                :title="queryConsoleMode === 'read' ? '当前连接生产实例，请确认查询范围和返回行数。' : '当前连接生产实例，写入或 DDL 操作必须确认影响范围、原因和回滚方案。'"
                type="error"
                show-icon
                :closable="false"
                class="query-prod-alert"
              />

              <div class="query-action-bar">
                <template v-if="isRedisQueryInstance || queryConsoleMode === 'read'">
                  <el-button type="primary" :loading="queryRunning" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled')" @click="executeQuery()">
                    {{ isRedisQueryInstance ? '执行命令' : '执行查询' }}
                  </el-button>
                  <el-button :loading="queryFormatting" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled')" @click="handleFormatQuery">
                    {{ isRedisQueryInstance ? '格式化命令' : '格式化 SQL' }}
                  </el-button>
                  <el-button v-if="!isRedisQueryInstance" :loading="queryExplaining" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled')" @click="handleExplainQuery">
                    执行计划
                  </el-button>
                  <el-button type="success" plain :loading="queryExporting" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.EXPORT, 'queryEnabled')" @click="handleExportQuery">
                    <el-icon style="margin-right: 4px;"><Download /></el-icon>
                    导出结果
                  </el-button>
                </template>
                <template v-else-if="queryConsoleMode === 'write'">
                  <el-button :loading="queryFormatting" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled')" @click="handleFormatQuery">
                    格式化 SQL
                  </el-button>
                  <el-button :loading="queryExplaining" :disabled="!queryInstanceId || !canUseWriteExplainCurrentQueryInstance" @click="handleExplainQuery">
                    写 SQL 计划
                  </el-button>
                  <el-button type="warning" plain :loading="queryWriteChecking" :disabled="!queryInstanceId || !canWriteCurrentQueryInstance" @click="handleValidateWriteQuery">
                    写前检查
                  </el-button>
                  <el-button type="danger" plain :loading="queryWritePreparing" :disabled="!queryInstanceId || !canWriteCurrentQueryInstance" @click="handlePrepareWriteExecute">
                    受控写入
                  </el-button>
                </template>
                <template v-else>
                  <el-button :loading="queryFormatting" :disabled="!queryInstanceId || !canUseDatabaseFeature(currentQueryPermissionInstance, DATABASE_PERMISSION.QUERY, 'queryEnabled')" @click="handleFormatQuery">
                    格式化 SQL
                  </el-button>
                  <el-button type="warning" plain :loading="queryDDLChecking" :disabled="!queryInstanceId || !canDDLCurrentQueryInstance" @click="handleValidateDDLQuery">
                    DDL 检查
                  </el-button>
                  <el-button type="danger" :loading="queryDDLPreparing" :disabled="!queryInstanceId || !canDDLCurrentQueryInstance" @click="handlePrepareDDLExecute">
                    DDL 执行
                  </el-button>
                </template>
                <el-button type="primary" plain :loading="queryHistoryLoading" @click="openQueryHistory">
                  最近历史
                </el-button>
                <el-button plain :disabled="!querySQL.trim()" @click="saveCurrentQueryFavorite">
                  收藏 SQL
                </el-button>
                <el-button @click="resetQueryConsole">清空</el-button>
              </div>

              <el-input
                v-model="querySQL"
                type="textarea"
                :rows="13"
                class="sql-editor"
                :placeholder="queryEditorPlaceholder"
              />

              <div class="query-hints">
                <template v-if="isRedisQueryInstance">
                  <el-tag size="small">只读命令</el-tag>
                  <el-tag size="small" type="success">SCAN 自动 COUNT</el-tag>
                  <el-tag size="small" type="primary">命令格式化</el-tag>
                  <el-tag size="small" type="warning">CSV 导出</el-tag>
                  <el-tag size="small" type="danger">禁止写命令</el-tag>
                </template>
                <template v-else>
                  <el-tag size="small">只读</el-tag>
                  <el-tag size="small" type="danger">受控写入</el-tag>
                  <el-tag size="small" type="success">自动 LIMIT</el-tag>
                  <el-tag v-if="canUseQueryUnlimitedRows" size="small" type="danger">可不限行数</el-tag>
                  <el-tag size="small" type="primary">SQL 格式化</el-tag>
                  <el-tag size="small" type="warning">执行计划 / CSV 导出</el-tag>
                  <el-tag size="small" type="warning">禁止多语句</el-tag>
                  <el-tag size="small" type="warning">原因 / 高风险确认</el-tag>
                </template>
              </div>
            </div>

            <aside class="query-side-panel">
              <div class="query-side-card">
                <div class="query-side-title">执行参数</div>
                <div class="query-param-list">
                  <div class="query-param-item">
                    <span class="query-option-label">最大行数</span>
                    <el-input-number v-model="queryLimit" :min="1" :max="500" :step="50" class="query-number" :disabled="queryUnlimitedRows" />
                  </div>
                  <div class="query-param-item">
                    <span class="query-option-label">超时秒数</span>
                    <el-input-number v-model="queryTimeoutSeconds" :min="1" :max="30" class="query-number" />
                  </div>
                  <div class="query-param-item">
                    <span class="query-option-label">导出上限</span>
                    <el-input-number v-model="queryExportLimit" :min="1" :max="5000" :step="100" class="query-number" />
                  </div>
                  <div v-if="!isRedisQueryInstance && canUseQueryUnlimitedRows" class="query-param-item query-param-switch">
                    <span class="query-option-label">行数限制</span>
                    <el-switch
                      v-model="queryUnlimitedRows"
                      active-text="不限"
                      inactive-text="限制"
                    />
                  </div>
                </div>
              </div>

              <div v-if="!isRedisQueryInstance" class="query-side-card query-policy-card">
                <div class="query-policy-header">
                  <div class="query-side-title">安全策略</div>
                  <el-button link type="primary" :loading="databaseWriteConfigLoading" @click="loadDatabaseWriteConfig">
                    刷新
                  </el-button>
                </div>
                <div class="query-policy-list">
                  <div class="query-policy-row">
                    <span>写操作</span>
                    <el-switch
                      v-model="databaseConfig.writeEnabled"
                      :loading="databaseWriteConfigLoading || databaseWriteConfigSaving"
                      :disabled="!canManageDatabaseConfig"
                      active-text="开"
                      inactive-text="关"
                      :before-change="handleBeforeDatabaseWriteToggle"
                    />
                  </div>
                  <el-tag :type="databaseConfig.writeEnabled ? 'success' : 'warning'">
                    {{ databaseConfig.writeEnabled ? '可预检查' : '统一拦截' }}
                  </el-tag>
                  <div class="query-policy-row">
                    <span>写 SQL 计划</span>
                    <el-switch
                      v-model="databaseConfig.writeExplainEnabled"
                      :loading="databaseWriteConfigLoading || databaseWriteConfigSaving"
                      :disabled="!canManageDatabaseConfig"
                      active-text="开"
                      inactive-text="关"
                      :before-change="handleBeforeDatabaseWriteExplainToggle"
                    />
                  </div>
                  <el-tag :type="databaseConfig.writeExplainEnabled ? 'success' : 'info'">
                    {{ databaseConfig.writeExplainEnabled ? '可查看计划' : '计划关闭' }}
                  </el-tag>
                  <div class="query-policy-row">
                    <span>DDL 变更</span>
                    <el-switch
                      v-model="databaseConfig.ddlEnabled"
                      :loading="databaseWriteConfigLoading || databaseWriteConfigSaving"
                      :disabled="!canManageDatabaseConfig"
                      active-text="开"
                      inactive-text="关"
                      :before-change="handleBeforeDatabaseDDLToggle"
                    />
                  </div>
                  <el-tag :type="databaseConfig.ddlEnabled ? 'danger' : 'info'">
                    {{ databaseConfig.ddlEnabled ? 'DDL 可执行' : 'DDL 关闭' }}
                  </el-tag>
                  <div class="query-policy-tags">
                    <el-tag v-if="!canManageDatabaseConfig" type="info">需系统配置权限</el-tag>
                    <el-tag :type="databaseConfig.highRiskRequiresConfirm ? 'warning' : 'info'">
                      {{ databaseConfig.highRiskRequiresConfirm ? '高风险确认' : '确认非强制' }}
                    </el-tag>
                    <el-tag :type="databaseConfig.operationReasonRequired ? 'warning' : 'info'">
                      {{ databaseConfig.operationReasonRequired ? '原因必填' : '原因选填' }}
                    </el-tag>
                    <el-tag type="info">阈值 {{ formatNumber(databaseConfig.maxAffectedRows) }} 行</el-tag>
                  </div>
                </div>
              </div>

              <div class="query-side-card">
                <div class="query-side-header">
                  <div class="query-side-title">收藏 SQL</div>
                  <el-button link type="primary" :disabled="!querySQL.trim()" @click="saveCurrentQueryFavorite">收藏当前</el-button>
                </div>
                <div v-if="queryFavorites.length" class="query-side-list">
                  <div v-for="item in queryFavorites.slice(0, 5)" :key="item.id" class="query-side-list-item">
                    <div class="query-side-item-main" @click="applyQueryFavorite(item)">
                      <strong>{{ item.title }}</strong>
                      <span>{{ item.sqlText }}</span>
                    </div>
                    <el-button link type="danger" @click.stop="removeQueryFavorite(item.id)">删除</el-button>
                  </div>
                </div>
                <el-empty v-else description="暂无收藏" :image-size="48" />
              </div>

              <div class="query-side-card">
                <div class="query-side-header">
                  <div class="query-side-title">最近 SQL</div>
                  <div>
                    <el-button link type="primary" :loading="queryHistoryLoading" @click="loadQueryHistory">刷新</el-button>
                    <el-button link type="primary" :loading="queryHistoryLoading" @click="openQueryHistory">更多</el-button>
                  </div>
                </div>
                <div v-if="queryHistoryItems.length" v-loading="queryHistoryLoading" class="query-side-list">
                  <div v-for="item in queryHistoryItems.slice(0, 5)" :key="`${item.id || item.auditId || item.createdAt}-${item.sqlText}`" class="query-side-list-item">
                    <div class="query-side-item-main" @click="applyHistoryQuery(item)">
                      <strong>{{ item.sqlType || '-' }} / {{ item.statusText || item.status || '-' }}</strong>
                      <span>{{ item.sqlSummary || item.sqlText || '-' }}</span>
                    </div>
                    <el-button link type="primary" @click.stop="saveHistoryQueryFavorite(item)">收藏</el-button>
                  </div>
                </div>
                <el-empty v-else description="暂无历史" :image-size="48" />
              </div>
            </aside>
          </div>

          <div class="query-result-panel">
            <div class="query-result-header">
              <div>
                <span class="query-section-eyebrow">RESULT</span>
                <h3>执行结果</h3>
              </div>
              <div class="query-result-status">
                <el-tag v-if="writeResult" :type="riskLevelTag(writeResult.riskLevel)">{{ writeResult.riskLevelText }}</el-tag>
                <el-tag v-if="ddlCheckResult" :type="riskLevelTag(ddlCheckResult.riskLevel)">{{ ddlCheckResult.riskLevelText }}</el-tag>
                <el-tag v-if="writeCheckResult" :type="riskLevelTag(writeCheckResult.riskLevel)">{{ writeCheckResult.riskLevelText }}</el-tag>
                <el-tag v-if="queryResult?.truncated" type="warning">结果已截断</el-tag>
                <el-tag v-if="queryResult?.cellsMasked" type="info">敏感字段已脱敏</el-tag>
              </div>
            </div>

            <div v-if="writeResult" class="query-result">
              <div class="result-summary">
                <div class="summary-card">
                  <span class="summary-label">{{ isDDLWriteResult ? '结构变更' : '影响行数' }}</span>
                  <strong>{{ isDDLWriteResult ? '已执行' : writeResult.rowsAffected }}</strong>
                </div>
              <div class="summary-card">
                <span class="summary-label">耗时</span>
                <strong>{{ writeResult.durationMs }} ms</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">SQL 类型</span>
                <strong>{{ writeResult.sqlType }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">风险等级</span>
                <strong>{{ writeResult.riskLevelText }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">审计 ID</span>
                <strong>{{ writeResult.auditId }}</strong>
              </div>
                <div class="summary-card">
                  <span class="summary-label">{{ isDDLWriteResult ? '执行通道' : '影响阈值' }}</span>
                  <strong>{{ isDDLWriteResult ? 'DDL' : writeResult.rowsAffectedLimit }}</strong>
                </div>
              </div>
              <el-alert
                :title="writeResult.message || (isDDLWriteResult ? 'DDL 结构变更执行完成' : '写操作执行完成')"
                type="success"
                show-icon
                :closable="false"
              />
              <el-tabs v-model="queryResultTab" class="query-result-tabs">
                <el-tab-pane v-if="writeResult.executedSql" label="实际执行 SQL" name="sql">
                  <div class="audit-sql-block">
                    <div class="audit-sql-title">
                      <span>实际执行 SQL</span>
                      <el-button link type="primary" @click="copyText(writeResult.executedSql || '', '实际执行 SQL')">复制</el-button>
                    </div>
                    <pre>{{ writeResult.executedSql }}</pre>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="审计信息" name="audit">
                  <el-descriptions :column="3" border class="query-audit-descriptions">
                    <el-descriptions-item label="审计 ID">{{ writeResult.auditId }}</el-descriptions-item>
                    <el-descriptions-item label="SQL 类型">{{ writeResult.sqlType }}</el-descriptions-item>
                    <el-descriptions-item label="风险等级">{{ writeResult.riskLevelText }}</el-descriptions-item>
                    <el-descriptions-item label="耗时">{{ writeResult.durationMs }} ms</el-descriptions-item>
                    <el-descriptions-item label="原因">{{ writeResult.reason || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="确认状态">{{ writeResult.confirmRequired ? (writeResult.confirmed ? '已确认' : '未确认') : '无需确认' }}</el-descriptions-item>
                  </el-descriptions>
                </el-tab-pane>
                <el-tab-pane v-if="writeResult.rollbackSql" label="回滚提示" name="rollback">
                  <div class="audit-sql-block">
                    <div class="audit-sql-title">
                      <span>回滚 SQL / 恢复提示</span>
                      <el-button link type="primary" @click="copyText(writeResult.rollbackSql || '', '回滚提示')">复制</el-button>
                    </div>
                    <pre>{{ writeResult.rollbackSql }}</pre>
                  </div>
                </el-tab-pane>
              </el-tabs>
            </div>
            <div v-else-if="ddlCheckResult" class="query-result">
              <div class="result-summary">
              <div class="summary-card">
                <span class="summary-label">DDL 检查</span>
                <strong>{{ ddlCheckResult.allowed ? '通过' : '未通过' }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">SQL 类型</span>
                <strong>{{ ddlCheckResult.sqlType }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">风险等级</span>
                <strong>{{ ddlCheckResult.riskLevelText }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">备份提示</span>
                <strong>{{ ddlCheckResult.backupRequired ? '需要' : '不要求' }}</strong>
              </div>
            </div>
            <el-alert
              :title="ddlCheckResult.message || 'DDL 结构变更检查完成'"
              :type="ddlCheckResult.allowed ? 'success' : 'warning'"
              show-icon
              :closable="false"
            />
              <el-tabs v-model="queryResultTab" class="query-result-tabs">
                <el-tab-pane label="检查详情" name="check">
                  <div class="write-meta-tags">
                    <el-tag :type="riskLevelTag(ddlCheckResult.riskLevel)">{{ ddlCheckResult.riskLevelText }}</el-tag>
                    <el-tag :type="ddlCheckResult.reasonRequired ? 'warning' : 'info'">
                      {{ ddlCheckResult.reasonRequired ? '执行时必须填写原因' : '原因非必填' }}
                    </el-tag>
                    <el-tag :type="ddlCheckResult.confirmRequired ? 'danger' : 'success'">
                      {{ ddlCheckResult.confirmRequired ? '执行前需二次确认' : '无需二次确认' }}
                    </el-tag>
                    <el-tag v-if="ddlCheckResult.backupRequired" type="warning">建议先确认备份</el-tag>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="待执行 SQL" name="sql">
                  <div class="audit-sql-block">
                    <div class="audit-sql-title">
                      <span>待执行 DDL</span>
                      <el-button link type="primary" @click="copyText(querySQL, '待执行 DDL')">复制</el-button>
                    </div>
                    <pre>{{ querySQL }}</pre>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="审计信息" name="audit">
                  <el-descriptions :column="3" border class="query-audit-descriptions">
                    <el-descriptions-item label="实例">{{ ddlCheckResult.instanceName || currentQueryInstance?.name || '-' }}</el-descriptions-item>
                    <el-descriptions-item v-if="ddlCheckResult.databaseName" label="数据库">{{ ddlCheckResult.databaseName }}</el-descriptions-item>
                    <el-descriptions-item label="Schema">{{ ddlCheckResult.schemaName || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="SQL 类型">{{ ddlCheckResult.sqlType || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="风险等级">{{ ddlCheckResult.riskLevelText || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="备份提示">{{ ddlCheckResult.backupRequired ? '建议确认备份' : '不要求' }}</el-descriptions-item>
                    <el-descriptions-item label="确认要求">{{ ddlCheckResult.confirmRequired ? '需要二次确认' : '无需二次确认' }}</el-descriptions-item>
                  </el-descriptions>
                </el-tab-pane>
              </el-tabs>
            </div>
            <div v-else-if="writeCheckResult" class="query-result">
              <div class="result-summary">
              <div class="summary-card">
                <span class="summary-label">预检查结果</span>
                <strong>{{ writeCheckResult.allowed ? '通过' : '未通过' }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">SQL 类型</span>
                <strong>{{ writeCheckResult.sqlType }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">风险等级</span>
                <strong>{{ writeCheckResult.riskLevelText }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">影响阈值</span>
                <strong>{{ writeCheckResult.rowsAffectedLimit }}</strong>
              </div>
            </div>
            <el-alert
              :title="writeCheckResult.message || '写操作预检查完成'"
              :type="writeCheckResult.allowed ? 'success' : 'warning'"
              show-icon
              :closable="false"
            />
              <el-tabs v-model="queryResultTab" class="query-result-tabs">
                <el-tab-pane label="检查详情" name="check">
                  <div class="write-meta-tags">
                    <el-tag :type="riskLevelTag(writeCheckResult.riskLevel)">{{ writeCheckResult.riskLevelText }}</el-tag>
                    <el-tag :type="writeCheckResult.reasonRequired ? 'warning' : 'info'">
                      {{ writeCheckResult.reasonRequired ? '执行时必须填写原因' : '原因非必填' }}
                    </el-tag>
                    <el-tag :type="writeCheckResult.confirmRequired ? 'danger' : 'success'">
                      {{ writeCheckResult.confirmRequired ? '执行前需二次确认' : '无需二次确认' }}
                    </el-tag>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="待执行 SQL" name="sql">
                  <div class="audit-sql-block">
                    <div class="audit-sql-title">
                      <span>待执行 SQL</span>
                      <el-button link type="primary" @click="copyText(querySQL, '待执行 SQL')">复制</el-button>
                    </div>
                    <pre>{{ querySQL }}</pre>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="审计信息" name="audit">
                  <el-descriptions :column="3" border class="query-audit-descriptions">
                    <el-descriptions-item label="实例">{{ writeCheckResult.instanceName || currentQueryInstance?.name || '-' }}</el-descriptions-item>
                    <el-descriptions-item v-if="writeCheckResult.databaseName" label="数据库">{{ writeCheckResult.databaseName }}</el-descriptions-item>
                    <el-descriptions-item label="Schema">{{ writeCheckResult.schemaName || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="SQL 类型">{{ writeCheckResult.sqlType || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="风险等级">{{ writeCheckResult.riskLevelText || '-' }}</el-descriptions-item>
                    <el-descriptions-item label="影响阈值">{{ writeCheckResult.rowsAffectedLimit }}</el-descriptions-item>
                    <el-descriptions-item label="确认要求">{{ writeCheckResult.confirmRequired ? '需要二次确认' : '无需二次确认' }}</el-descriptions-item>
                  </el-descriptions>
                </el-tab-pane>
              </el-tabs>
            </div>
            <div v-else-if="queryResult" class="query-result">
              <div class="result-summary">
              <el-tag v-if="queryResult.databaseName" type="info">数据库：{{ queryResult.databaseName }}</el-tag>
              <div class="summary-card">
                <span class="summary-label">返回行数</span>
                <strong>{{ queryResult.rowsReturned }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">耗时</span>
                <strong>{{ queryResult.durationMs }} ms</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">{{ isRedisQueryInstance ? '命令类型' : 'SQL 类型' }}</span>
                <strong>{{ queryResult.sqlType }}</strong>
              </div>
              <div class="summary-card">
                <span class="summary-label">审计 ID</span>
                <strong>{{ queryResult.auditId }}</strong>
              </div>
              <el-tag v-if="queryResult.truncated" type="warning">结果已截断</el-tag>
              <el-tag v-if="queryUnlimitedRows" type="danger">不限行数</el-tag>
              <el-tag v-if="queryResult.cellTruncated" type="warning">字段已截断</el-tag>
              <el-tag v-if="queryResult.cellsMasked" type="info">敏感字段已脱敏</el-tag>
              <el-tag v-if="queryResult.binaryPreviewed" type="info">二进制已预览</el-tag>
            </div>
              <el-tabs v-model="queryResultTab" class="query-result-tabs">
                <el-tab-pane label="结果集" name="result">
                  <div class="query-result-toolbar">
                    <span>{{ queryResult.columns?.length || 0 }} 列 / {{ queryResult.rowsReturned || 0 }} 行</span>
                    <span>点击单元格可复制内容</span>
                  </div>
                  <el-table :data="queryResult.rows || []" border stripe height="420" class="query-result-table">
                    <el-table-column
                      v-for="column in queryResult.columns || []"
                      :key="column"
                      :prop="column"
                      :label="column"
                      min-width="150"
                      show-overflow-tooltip
                    >
                      <template #default="{ row }">
                        <span class="query-cell query-cell-copyable" @click="copyQueryCell(row[column], column)">{{ formatQueryCell(row[column]) }}</span>
                      </template>
                    </el-table-column>
                  </el-table>
                </el-tab-pane>
                <el-tab-pane v-if="queryResult.executedSql" :label="isRedisQueryInstance ? '实际执行命令' : '实际执行 SQL'" name="sql">
                  <div class="audit-sql-block">
                    <div class="audit-sql-title">
                      <span>{{ isRedisQueryInstance ? '实际执行命令' : '实际执行 SQL' }}</span>
                      <el-button link type="primary" @click="copyText(queryResult.executedSql || '', isRedisQueryInstance ? '实际执行命令' : '实际执行 SQL')">复制</el-button>
                    </div>
                    <pre>{{ queryResult.executedSql }}</pre>
                  </div>
                </el-tab-pane>
                <el-tab-pane label="审计信息" name="audit">
                  <el-descriptions :column="3" border class="query-audit-descriptions">
                    <el-descriptions-item label="审计 ID">{{ queryResult.auditId }}</el-descriptions-item>
                    <el-descriptions-item :label="isRedisQueryInstance ? '命令类型' : 'SQL 类型'">{{ queryResult.sqlType }}</el-descriptions-item>
                    <el-descriptions-item label="耗时">{{ queryResult.durationMs }} ms</el-descriptions-item>
                    <el-descriptions-item label="返回行数">{{ queryResult.rowsReturned }}</el-descriptions-item>
                    <el-descriptions-item label="截断">{{ queryResult.truncated ? '是' : '否' }}</el-descriptions-item>
                    <el-descriptions-item label="导出上限">{{ formatNumber(queryExportLimit) }} 行</el-descriptions-item>
                  </el-descriptions>
                </el-tab-pane>
              </el-tabs>
            </div>
            <el-empty v-else :description="isRedisQueryInstance ? '执行 Redis 只读命令后查看结果' : '执行查询、预检查或受控操作后查看结果'" :image-size="72" />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('diagnosis')" label="诊断" name="diagnosis" lazy>
        <div class="diagnosis-panel">
          <div class="metadata-toolbar">
            <div class="metadata-selector">
              <span class="toolbar-label">数据库实例</span>
              <el-select
                v-model="diagnosisInstanceId"
                placeholder="请选择实例"
                filterable
                class="metadata-instance-select"
                @change="handleDiagnosisInstanceChange"
              >
                <el-option
                  v-for="item in diagnosisInstances"
                  :key="item.id"
                  :label="`${item.name}（${item.endpoint || `${item.host}:${item.port}`}）`"
                  :value="item.id"
                />
              </el-select>
              <template v-if="performanceEngine === 'postgresql' && !isPerformanceOverview && !isPostgreSQLInventory && !isReplicationPanel">
                <span class="toolbar-label">诊断数据库</span>
                <el-select
                  v-model="diagnosisDatabaseName"
                  placeholder="选择有诊断权限的数据库"
                  filterable
                  class="metadata-instance-select"
                  :loading="diagnosisDatabasesLoading"
                  :disabled="capacityCollecting"
                  @change="handleDiagnosisDatabaseChange"
                >
                  <el-option
                    v-for="db in diagnosisDatabases"
                    :key="db.databaseName"
                    :label="db.databaseName"
                    :value="db.databaseName"
                    :disabled="!db.allowsConnections || !db.hasConnectPrivilege || !(db.permissions & DATABASE_PERMISSION.DIAGNOSIS)"
                  />
                </el-select>
              </template>
              <template v-if="showDiagnosisSessions">
                <span class="toolbar-label">会话条数</span>
                <el-input-number v-model="diagnosisQuery.sessionLimit" :min="5" :max="50" :step="5" class="query-number" />
              </template>
              <template v-if="showDiagnosisSlow">
                <span class="toolbar-label">{{ isRedisDiagnosisInstance ? '慢日志条数' : '慢 SQL 条数' }}</span>
                <el-input-number v-model="diagnosisQuery.slowLimit" :min="5" :max="50" :step="5" class="query-number" />
              </template>
              <template v-if="showDiagnosisCapacity">
                <span class="toolbar-label">容量范围</span>
                <el-select v-model="capacityRange" class="audit-select" @change="handleCapacityRangeChange">
                  <el-option label="近 24 小时" value="24h" />
                  <el-option label="近 7 天" value="7d" />
                  <el-option label="近 30 天" value="30d" />
                </el-select>
              </template>
              <el-tag v-if="!isPerformanceDiagnosis && currentDiagnosisInstance?.dbTypeText" type="success">
                {{ currentDiagnosisInstance.dbTypeText }}
              </el-tag>
            </div>
            <div class="backup-toolbar-group">
              <AIOpsTriggerButton
                v-if="diagnosisInstanceId && hasDatabasePermission(currentDiagnosisInstance, DATABASE_PERMISSION.DIAGNOSIS)"
                label="AI 联合研判"
                highlight
                :target="{
                  scenario: 'database_diagnosis',
                  databaseId: Number(diagnosisInstanceId),
                  databaseName: diagnosisDatabaseName || undefined,
                }"
              />
              <template v-if="!isPerformanceOverview && !isPostgreSQLInventory && !isReplicationPanel">
                <el-button v-if="showDiagnosisCapacity && uiPermissions.capacityCollect" :disabled="!diagnosisInstanceId || !hasDatabasePermission(currentCapacityPermissionInstance, DATABASE_PERMISSION.DIAGNOSIS)" :loading="capacityCollecting" @click="handleCollectCapacity">
                  采集容量
                </el-button>
                <el-button type="primary" :disabled="!diagnosisInstanceId || !hasDatabasePermission(currentDiagnosisInstance, DATABASE_PERMISSION.DIAGNOSIS)" :loading="diagnosisLoading" @click="loadDiagnosisData">
                  刷新诊断
                </el-button>
              </template>
            </div>
          </div>

          <el-radio-group
            v-if="isPerformanceDiagnosis"
            :model-value="instanceDiagnosisPanel"
            class="instance-diagnosis-tabs"
            aria-label="数据库实例视图"
            @change="openInstanceDiagnosisPanel"
          >
            <el-radio-button value="overview">实例概况</el-radio-button>
            <el-radio-button v-if="performanceEngine === 'postgresql'" value="inventory">数据库清单</el-radio-button>
            <el-radio-button value="sessions">{{ isRedisDiagnosisInstance ? '当前客户端' : '当前会话' }}</el-radio-button>
            <el-radio-button value="slow">{{ isRedisDiagnosisInstance ? '慢日志' : '慢 SQL' }}</el-radio-button>
            <el-radio-button v-if="uiPermissions.capacityView" value="capacity">{{ isRedisDiagnosisInstance ? '内存容量' : '容量' }}</el-radio-button>
            <el-radio-button v-if="canViewReplication" value="replication">复制状态</el-radio-button>
          </el-radio-group>

          <div v-if="!diagnosisInstanceId" class="metadata-empty">
            <el-empty description="请先选择一个数据库实例" :image-size="82" />
          </div>
          <el-empty v-else-if="instanceOptionsLoaded && !diagnosisInstances.some(item => item.id === diagnosisInstanceId)" description="实例不存在或没有诊断权限" :image-size="82" />
          <template v-else-if="isPerformanceOverview && performanceEngine && currentDiagnosisInstance">
            <InstancePerformanceOverview
              v-if="activeTab === 'diagnosis'"
              :key="`${diagnosisInstanceId}-${performanceEngine}`"
              :engine="performanceEngine"
              :instance-id="diagnosisInstanceId"
              :instance-name="currentDiagnosisInstance.name"
              :endpoint="currentDiagnosisInstance.endpoint || `${currentDiagnosisInstance.host}:${currentDiagnosisInstance.port}`"
              :version="currentDiagnosisInstance.version"
              :can-configure="uiPermissions.instanceUpdate === true && hasDatabasePermission(currentDiagnosisInstance, DATABASE_PERMISSION.MANAGE)"
              v-model:range="diagnosisPerformanceRange"
              @open="openInstanceDiagnosisPanel"
            >
              <template #actions>
                <el-button
                  v-for="action in instancePerformanceActions"
                  :key="action.tab"
                  @click="handleDatabaseWorkspaceNavigate({ tab: action.tab, instanceId: diagnosisInstanceId, sourceKey: 'instance-overview' })"
                >{{ action.label }}</el-button>
              </template>
            </InstancePerformanceOverview>
          </template>
          <div v-else-if="isPostgreSQLInventory && activeTab === 'diagnosis'" class="diagnosis-section">
            <PostgreSQLDatabaseInventory :instance-id="diagnosisInstanceId" />
          </div>
          <DatabaseReplicationBrief v-else-if="isReplicationPanel && canViewReplication" :instance-id="diagnosisInstanceId" />
          <el-alert v-else-if="diagnosisDatabaseMessage" :title="diagnosisDatabaseMessage" type="info" :closable="false" />
          <div v-else class="diagnosis-content" v-loading="diagnosisLoading">
            <div v-if="showDiagnosisCapacity" class="diagnosis-section capacity-section" v-loading="capacityLoading">
              <div class="panel-title">
                <span>{{ isRedisDiagnosisInstance ? '内存趋势' : '容量趋势' }}</span>
                <el-tag v-if="capacityTrend?.databaseName" size="small">统计数据库：{{ capacityTrend.databaseName }}</el-tag>
                <el-tag size="small" type="info">{{ capacityTrend?.rangeText || '-' }}</el-tag>
              </div>
              <el-alert v-if="isPerformanceDiagnosis && diagnosisSectionErrors.capacity" title="容量趋势读取失败" type="error" :closable="false" class="diagnosis-alert" />
              <el-alert
                  v-if="capacityTrend?.message && !capacityTrendPoints.length"
                  :title="capacityTrend.message"
                  type="info"
                  show-icon
                  :closable="false"
                  class="diagnosis-alert"
                />
                <div v-if="capacityTrend" class="table-overview-cards diagnosis-cards capacity-summary-cards">
                  <div class="table-overview-card">
                    <span class="summary-label">{{ isRedisDiagnosisInstance ? '当前内存' : '当前容量估算' }}</span>
                    <strong>{{ capacityTrend.latestSizeText || '-' }}</strong>
                    <div class="diagnosis-card-desc">{{ isRedisDiagnosisInstance ? '最近一次 Redis 内存快照' : '数据与索引估算，非磁盘文件占用' }}</div>
                  </div>
                  <div class="table-overview-card">
                    <span class="summary-label">区间增长</span>
                    <strong>{{ capacityTrend.growthText || '0 B' }}</strong>
                    <div class="diagnosis-card-desc">{{ Number(capacityTrend.growthPercent || 0).toFixed(2) }}%</div>
                  </div>
                  <div class="table-overview-card">
                    <span class="summary-label">采样点</span>
                    <strong>{{ capacityTrend.points?.length || 0 }}</strong>
                    <div class="diagnosis-card-desc">后台定时采集或手动采集</div>
                  </div>
                </div>
                <div class="capacity-chart-panel">
                  <div class="capacity-chart-header">
                    <div class="capacity-chart-title">
                      <span>{{ currentDiagnosisInstance?.name || (isRedisDiagnosisInstance ? '内存趋势' : '容量趋势') }}</span>
                      <span class="capacity-chart-meta">
                        {{ isRedisDiagnosisInstance ? '时间从左到右递增，展示 Redis used_memory 变化' : '时间从左到右递增，最新采样位于右侧' }}
                      </span>
                    </div>
                    <span class="capacity-chart-meta">{{ capacityTrend?.points?.length || 0 }} 个采样点</span>
                  </div>
                  <div class="capacity-chart-body">
                    <div
                      :key="`${diagnosisInstanceId || 0}-${capacityRange}`"
                      ref="capacityChartRef"
                      class="capacity-chart"
                    ></div>
                    <div v-if="!capacityTrendPoints.length" class="capacity-chart-empty">
                      <el-empty description="暂无容量趋势数据" :image-size="72" />
                    </div>
                  </div>
                </div>
                <div v-if="capacityTrend?.topTables?.length" class="topology-section">
                  <div class="panel-title">
                    <span>{{ isRedisDiagnosisInstance ? 'Top Key 样本' : '容量 Top 表' }}</span>
                    <el-tag size="small" type="warning">{{ capacityTrend.topTables.length }}</el-tag>
                  </div>
                  <el-alert
                    v-if="isRedisDiagnosisInstance"
                    title="Top Key 列表基于容量采样时的 Key 样本，不代表全量 Key 排名。"
                    type="info"
                    show-icon
                    :closable="false"
                    class="diagnosis-alert"
                  />
                  <el-table :data="capacityTrend.topTables" stripe height="260" class="modern-table">
                    <template v-if="isRedisDiagnosisInstance">
                      <el-table-column label="逻辑 DB" prop="schemaName" min-width="120" show-overflow-tooltip />
                      <el-table-column label="Key" prop="tableName" min-width="220" show-overflow-tooltip />
                      <el-table-column label="长度" width="110" align="right">
                        <template #default="{ row }">{{ formatNumber(row.rowCount) }}</template>
                      </el-table-column>
                      <el-table-column label="估算内存" width="130" align="right">
                        <template #default="{ row }">{{ row.totalSizeText || formatBytes(row.totalSizeBytes) }}</template>
                      </el-table-column>
                      <el-table-column label="采样时间" width="170">
                        <template #default="{ row }">{{ row.collectedAt || '-' }}</template>
                      </el-table-column>
                    </template>
                    <template v-else>
                      <el-table-column label="数据库" prop="databaseName" min-width="120" />
                      <el-table-column label="Schema" prop="schemaName" min-width="140" show-overflow-tooltip />
                      <el-table-column label="表" prop="tableName" min-width="180" show-overflow-tooltip />
                      <el-table-column label="估算行数" width="120" align="right">
                        <template #header>
                          <el-tooltip content="MySQL/InnoDB 行数来自 information_schema.TABLES.TABLE_ROWS，为估算值。" placement="top">
                            <span>估算行数</span>
                          </el-tooltip>
                        </template>
                        <template #default="{ row }">{{ formatNumber(row.rowCount) }}</template>
                      </el-table-column>
                      <el-table-column label="数据容量" width="130" align="right">
                        <template #default="{ row }">{{ formatBytes(row.dataSizeBytes) }}</template>
                      </el-table-column>
                      <el-table-column label="索引容量" width="130" align="right">
                        <template #default="{ row }">{{ formatBytes(row.indexSizeBytes) }}</template>
                      </el-table-column>
                      <el-table-column label="总容量" width="130" align="right">
                        <template #default="{ row }">{{ row.totalSizeText || formatBytes(row.totalSizeBytes) }}</template>
                      </el-table-column>
                    </template>
                  </el-table>
                </div>
            </div>

            <div v-if="!isPerformanceDiagnosis && diagnosisMetrics?.cards?.length" class="table-overview-cards diagnosis-cards diagnosis-metric-cards">
              <div v-for="card in diagnosisMetrics?.cards || []" :key="card.key" class="table-overview-card">
                <span class="summary-label">{{ card.label }}</span>
                <strong>{{ card.value }}</strong>
                <div class="diagnosis-card-desc">{{ card.description }}</div>
              </div>
            </div>

            <div v-if="showDiagnosisSessions || showDiagnosisSlow" class="diagnosis-grid" :class="{ 'diagnosis-grid-wide': isPerformanceDiagnosis }">
              <div v-if="showDiagnosisSessions" class="diagnosis-section">
                <div class="panel-title">
                  <span>{{ isRedisDiagnosisInstance ? '当前客户端' : '当前会话' }}</span>
                  <span v-if="diagnosisSessionsAt" class="collection-time">查询于 {{ diagnosisSessionsAt }}</span>
                  <el-tag size="small" type="info">{{ diagnosisSessions.length }}</el-tag>
                </div>
                <el-alert v-if="isPerformanceDiagnosis && diagnosisSectionErrors.sessions" title="会话列表读取失败" type="error" :closable="false" />
                <el-table
                  v-else-if="diagnosisSessions.length > 0"
                  :data="diagnosisSessions"
                  stripe
                  height="360"
                  class="modern-table"
                >
                  <el-table-column label="会话 ID" prop="sessionId" width="110" />
                  <el-table-column label="用户" prop="user" width="120" />
                  <el-table-column :label="isRedisDiagnosisInstance ? '逻辑 DB' : '库 / Schema'" min-width="130">
                    <template #default="{ row }">{{ row.databaseName || '-' }}</template>
                  </el-table-column>
                  <el-table-column v-if="isRedisDiagnosisInstance" label="命令" min-width="130">
                    <template #default="{ row }">{{ row.command || '-' }}</template>
                  </el-table-column>
                  <el-table-column label="状态" width="120">
                    <template #default="{ row }">{{ row.state || row.command || '-' }}</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '标记 / 空闲' : '等待事件'" min-width="130">
                    <template #default="{ row }">{{ row.waitEvent || '-' }}</template>
                  </el-table-column>
                  <el-table-column v-if="isRedisDiagnosisInstance" label="空闲时长" width="100" align="right">
                    <template #default="{ row }">{{ row.idleSeconds || 0 }}s</template>
                  </el-table-column>
                  <el-table-column label="持续时长" width="100" align="right">
                    <template #default="{ row }">{{ row.durationSeconds || 0 }}s</template>
                  </el-table-column>
                  <el-table-column label="客户端" min-width="150">
                    <template #default="{ row }">{{ row.clientAddr || '-' }}</template>
                  </el-table-column>
                  <el-table-column v-if="isRedisDiagnosisInstance" label="节点" min-width="150" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.nodeAddress || '-' }}</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '详情' : 'SQL'" min-width="260" show-overflow-tooltip>
                    <template #default="{ row }">
                      <span class="mono">{{ row.sqlText || '-' }}</span>
                    </template>
                  </el-table-column>
                </el-table>
                <el-empty v-else :description="isRedisDiagnosisInstance ? '暂无客户端会话' : '暂无活跃会话'" :image-size="64" />
              </div>

              <div v-if="showDiagnosisSlow" class="diagnosis-section">
                <div class="panel-title">
                  <span>{{ isRedisDiagnosisInstance ? '慢日志' : '慢 SQL' }}</span>
                  <span v-if="diagnosisSlowAt" class="collection-time">查询于 {{ diagnosisSlowAt }}</span>
                  <el-tag size="small" type="warning">{{ diagnosisSlowQueries.length }}</el-tag>
                </div>
                <el-alert
                  v-if="isPerformanceDiagnosis && diagnosisSectionErrors.slow"
                  title="慢 SQL 读取失败"
                  type="error"
                  :closable="false"
                  class="diagnosis-alert"
                />
                <el-alert
                  v-else-if="diagnosisSlowMessage"
                  :title="diagnosisSlowMessage"
                  type="info"
                  show-icon
                  :closable="false"
                  class="diagnosis-alert"
                />
                <el-table
                  v-if="diagnosisSlowQueries.length > 0"
                  :data="diagnosisSlowQueries"
                  stripe
                  height="360"
                  class="modern-table"
                >
                  <el-table-column :label="isRedisDiagnosisInstance ? '逻辑 DB' : '库 / Schema'" min-width="130">
                    <template #default="{ row }">{{ row.schemaName || '-' }}</template>
                  </el-table-column>
                  <el-table-column v-if="isRedisDiagnosisInstance" label="节点" min-width="150" show-overflow-tooltip>
                    <template #default="{ row }">{{ row.nodeAddress || '-' }}</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '命令摘要' : 'SQL 摘要'" min-width="280" show-overflow-tooltip>
                    <template #default="{ row }">
                      <span class="mono">{{ row.sqlSummary || row.sqlText || '-' }}</span>
                    </template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '慢日志 ID' : '执行次数'" width="100" align="right">
                    <template #default="{ row }">{{ formatNumber(row.execCount) }}</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '耗时' : '平均耗时'" width="110" align="right">
                    <template #default="{ row }">{{ Number(row.avgDurationMs || 0).toFixed(2) }} ms</template>
                  </el-table-column>
                  <el-table-column v-if="!isRedisDiagnosisInstance" label="最大耗时" width="110" align="right">
                    <template #default="{ row }">{{ Number(row.maxDurationMs || 0).toFixed(2) }} ms</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '参数数' : '行数指标'" width="110" align="right">
                    <template #default="{ row }">{{ formatNumber(row.rowsMetric) }}</template>
                  </el-table-column>
                  <el-table-column :label="isRedisDiagnosisInstance ? '记录时间' : '最近观测'" width="170">
                    <template #default="{ row }">{{ row.lastSeen || '-' }}</template>
                  </el-table-column>
                </el-table>
                <el-empty v-else-if="!diagnosisSlowMessage && !(isPerformanceDiagnosis && diagnosisSectionErrors.slow)" :description="isRedisDiagnosisInstance ? '暂无慢日志数据' : '暂无慢 SQL 数据'" :image-size="64" />
              </div>
            </div>
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('topology')" label="拓扑" name="topology" lazy>
        <DatabaseTopologyWorkbench
          v-model="topologyInstanceId"
          v-model:detail-visible="topologyDetailVisible"
          v-model:raw-visible="replicationRawDialogVisible"
          v-model:mark-visible="replicaMarkDialogVisible"
          :instances="topologyInstances"
          :replication-instances="replicationInstances"
          :result="topologyResult"
          :loading="topologyLoading"
          :auto-refreshing="topologyAutoRefreshing"
          :collecting-id="topologyCollectingId"
          :collecting-all="topologyCollectingAll"
          :active="activeTab === 'topology'"
          :can-check="uiPermissions.replicaCheck"
          :can-view-raw="uiPermissions.replicaView"
          :can-delete-relation="uiPermissions.replicaRecordDelete"
          :selected-node="selectedTopologyNode"
          :selected-link="selectedTopologyLink"
          :raw-title="replicationRawDialogTitle"
          :raw-content="replicationRawDialogContent"
          :mark-submitting="replicaMarkSubmitting"
          @instance-change="handleTopologyInstanceChange"
          @check-current="handleCheckCurrentTopology"
          @check-related="handleCheckTopologyRelated"
          @refresh="loadTopology"
          @finding-action="handleTopologyFindingAction"
          @select-node="openTopologyNodeDetail"
          @select-link="openTopologyLinkDetail"
          @detail-check="handleTopologyDetailCheck"
          @detail-raw="handleTopologyDetailRaw"
          @delete-relation="handleDeleteTopologyReplicaRelation"
          @save-relation="submitReplicaMark"
        />
      </el-tab-pane>

      <el-tab-pane v-if="isDatabaseTabVisible('audit')" label="操作审计" name="audit" lazy>
        <div class="audit-panel">
          <div class="audit-search-bar">
            <el-input
              v-model="auditQuery.keyword"
              placeholder="搜索操作者、SQL 指纹、Schema、客户端 IP…"
              clearable
              class="audit-search-input"
              @keyup.enter="loadQueryAudits"
              @clear="loadQueryAudits"
            >
              <template #prefix>
                <el-icon><Search /></el-icon>
              </template>
            </el-input>
            <el-select v-model="auditQuery.instanceId" placeholder="实例" clearable filterable class="audit-select" @change="clearAuditDatabaseFilter">
              <el-option v-for="item in instanceOptions" :key="item.id" :label="item.name" :value="item.id" />
            </el-select>
            <el-tag v-if="auditQuery.databaseName" closable @close="clearAuditDatabaseFilter">{{ auditQuery.databaseName }}</el-tag>
            <el-select v-model="auditQuery.status" placeholder="状态" clearable class="audit-select" @change="loadQueryAudits">
              <el-option label="成功" value="success" />
              <el-option label="失败" value="failed" />
              <el-option label="已拦截" value="denied" />
              <el-option label="执行中" value="pending" />
            </el-select>
            <el-select v-model="auditQuery.action" placeholder="审计动作" clearable class="audit-select" @change="loadQueryAudits">
              <el-option v-for="item in auditActions" :key="item.value" :label="item.label" :value="item.value" />
            </el-select>
            <el-select v-model="auditQuery.riskLevel" placeholder="风险" clearable class="audit-select" @change="loadQueryAudits">
              <el-option label="低" value="low" />
              <el-option label="中" value="medium" />
              <el-option label="高" value="high" />
              <el-option label="严重" value="critical" />
            </el-select>
            <el-select v-model="auditQuery.sqlType" placeholder="SQL 类型" clearable class="audit-select" @change="loadQueryAudits">
              <el-option v-for="item in sqlTypes" :key="item" :label="item" :value="item" />
            </el-select>
            <el-button @click="resetAuditQuery">
              <el-icon style="margin-right: 4px;"><RefreshLeft /></el-icon>
              重置
            </el-button>
            <el-button type="primary" plain :loading="auditExporting" @click="handleExportAudits">
              <el-icon style="margin-right: 4px;"><Download /></el-icon>
              导出 CSV
            </el-button>
          </div>

          <el-table
            :data="queryAudits"
            v-loading="auditLoading"
            stripe
            class="modern-table"
            :header-cell-style="{ background: '#fafbfc', color: '#606266', fontWeight: '600' }"
          >
            <el-table-column label="执行时间" prop="createdAt" width="170" />
            <el-table-column label="实例" min-width="150">
              <template #default="{ row }">
                <span>{{ row.instanceName || `#${row.instanceId}` }}</span>
              </template>
            </el-table-column>
            <el-table-column label="数据库" prop="databaseName" min-width="120" />
            <el-table-column label="Schema" min-width="120">
              <template #default="{ row }">{{ row.schemaName || '-' }}</template>
            </el-table-column>
            <el-table-column label="动作" width="120" align="center">
              <template #default="{ row }">
                <el-tag size="small" type="info">{{ row.actionText || row.action || '-' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="SQL 指纹" min-width="160" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="mono">{{ row.sqlFingerprint || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="类型" width="100" align="center">
              <template #default="{ row }">
                <el-tag size="small">{{ row.sqlType || '-' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="风险" width="80" align="center">
              <template #default="{ row }">
                <el-tag :type="riskLevelTag(row.riskLevel)" size="small">
                  {{ row.riskLevelText || row.riskLevel }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="90" align="center">
              <template #default="{ row }">
                <el-tag :type="auditStatusTag(row.status)" size="small">
                  {{ row.statusText || row.status }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="返回行" prop="rowsReturned" width="90" align="right" />
            <el-table-column label="耗时" width="100" align="right">
              <template #default="{ row }">{{ row.durationMs }} ms</template>
            </el-table-column>
            <el-table-column label="操作者" min-width="110">
              <template #default="{ row }">{{ row.operatorName || '-' }}</template>
            </el-table-column>
            <el-table-column label="客户端 IP" min-width="130">
              <template #default="{ row }">{{ row.clientIp || '-' }}</template>
            </el-table-column>
            <el-table-column label="操作" width="90" align="center" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="openAuditDetail(row)">详情</el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="pagination-container">
            <el-pagination
              v-model:current-page="auditQuery.page"
              v-model:page-size="auditQuery.pageSize"
              :page-sizes="[10, 20, 50, 100]"
              :total="auditTotal"
              layout="total, sizes, prev, pager, next, jumper"
              @size-change="loadQueryAudits"
              @current-change="loadQueryAudits"
            />
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <DatabaseInstanceWorkbenchDrawer
      v-model="instanceWorkbenchVisible"
      :instance-id="instanceWorkbenchInstanceId"
      @navigate="handleDatabaseWorkspaceNavigate"
    />

    <div
      v-if="tableContextMenu.visible"
      class="metadata-context-menu"
      :style="{ left: `${tableContextMenu.x}px`, top: `${tableContextMenu.y}px` }"
      @click.stop
      @contextmenu.prevent
    >
      <button
        type="button"
        class="metadata-context-menu-item"
        :disabled="!canPreviewContextTable"
        @click="handlePreviewContextTable(false)"
      >
        查看表内容
      </button>
      <button
        v-if="canUseContextTableUnlimited"
        type="button"
        class="metadata-context-menu-item"
        @click="handlePreviewContextTable(true)"
      >
        查看全部内容
      </button>
    </div>

    <el-dialog
      v-model="dialogVisible"
      :title="form.id ? '编辑数据库实例' : '新增数据库实例'"
      width="680px"
      @close="resetForm"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="120px">
        <el-form-item label="实例名称" prop="name">
          <el-input v-model="form.name" placeholder="如：生产-核心MySQL" />
        </el-form-item>
        <el-form-item label="数据库类型" prop="dbType">
          <el-select v-model="form.dbType" placeholder="请选择数据库类型" style="width: 100%;" @change="handleTypeChange">
            <el-option v-for="item in supportedTypes" :key="item.type" :label="item.name" :value="item.type">
              <div class="type-option">
                <span>{{ item.name }}</span>
                <el-tag size="small" :type="item.testEnabled ? 'success' : 'info'">
                  {{ item.phase }}
                </el-tag>
              </div>
            </el-option>
          </el-select>
        </el-form-item>
        <el-row :gutter="16">
          <el-col :span="14">
            <el-form-item label="主机地址" prop="host">
              <el-input v-model="form.host" placeholder="IP、域名或内网地址" />
            </el-form-item>
          </el-col>
          <el-col :span="10">
            <el-form-item label="端口" prop="port" label-width="56px">
              <el-input-number v-model="form.port" :min="1" :max="65535" class="port-input" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item :label="defaultDatabaseLabel">
          <el-input v-model="form.defaultDatabase" :placeholder="defaultDatabasePlaceholder" />
        </el-form-item>
        <template v-if="form.dbType === 'postgresql'">
          <el-form-item label="数据库展示">
            <el-checkbox v-model="form.showAllDatabases">显示所有数据库</el-checkbox>
            <div class="field-tip">初始数据库用于建立连接；库列表仅展示当前用户授权范围内的数据库。</div>
          </el-form-item>
          <el-form-item v-if="form.showAllDatabases" label="高级显示">
            <el-checkbox v-model="form.showTemplateDatabases">显示模板数据库</el-checkbox>
            <el-checkbox v-model="form.showUnavailableDatabases">显示不可连接的数据库</el-checkbox>
          </el-form-item>
        </template>
        <el-form-item label="连接参数">
          <el-input
            v-model="form.connectionParams"
            type="textarea"
            :rows="3"
            :placeholder="connectionParamsPlaceholder"
          />
          <div class="field-tip">{{ connectionParamsTip }}</div>
        </el-form-item>
        <el-form-item label="连接凭据" prop="credentialId">
          <CredentialPicker
            v-model="form.credentialId"
            :target-type="form.dbType"
            purpose="database.connection"
            :fallback-options="credentials"
            placeholder="选择数据库连接凭据"
            :clearable="false"
          />
          <div class="field-tip">{{ credentialFieldTip }}</div>
        </el-form-item>
        <el-row :gutter="16">
          <el-col :span="8">
            <el-form-item label="环境">
              <el-select v-model="form.environment" clearable placeholder="环境" style="width: 100%;">
                <el-option label="生产" value="prod" />
                <el-option label="预发" value="staging" />
                <el-option label="测试" value="test" />
                <el-option label="开发" value="dev" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="业务系统">
              <el-input v-model="form.businessSystem" placeholder="业务系统" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="负责人">
              <el-input v-model="form.owner" placeholder="负责人" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="状态">
          <el-radio-group v-model="form.status">
            <el-radio value="enabled">启用</el-radio>
            <el-radio value="disabled">禁用</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="TLS">
          <el-switch v-model="form.tlsEnabled" active-text="启用" inactive-text="关闭" />
        </el-form-item>
        <el-form-item label="标签">
          <el-input v-model="form.tags" placeholder="多个标签用逗号分隔" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.remark" type="textarea" :rows="3" placeholder="实例说明、维护窗口、注意事项等" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="submitForm">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="auditDetailVisible" title="数据库审计详情" width="820px">
      <el-descriptions v-if="currentAudit" :column="2" border>
        <el-descriptions-item label="审计 ID">{{ currentAudit.id }}</el-descriptions-item>
        <el-descriptions-item label="执行时间">{{ currentAudit.createdAt }}</el-descriptions-item>
        <el-descriptions-item label="实例">{{ currentAudit.instanceName || `#${currentAudit.instanceId}` }}</el-descriptions-item>
        <el-descriptions-item v-if="currentAudit.databaseName" label="数据库">{{ currentAudit.databaseName }}</el-descriptions-item>
        <el-descriptions-item label="Schema">{{ currentAudit.schemaName || '-' }}</el-descriptions-item>
        <el-descriptions-item label="操作者">{{ currentAudit.operatorName || '-' }}</el-descriptions-item>
        <el-descriptions-item label="客户端 IP">{{ currentAudit.clientIp || '-' }}</el-descriptions-item>
        <el-descriptions-item label="审计动作">{{ currentAudit.actionText || currentAudit.action || '-' }}</el-descriptions-item>
        <el-descriptions-item label="SQL 类型">{{ currentAudit.sqlType || '-' }}</el-descriptions-item>
        <el-descriptions-item label="风险">{{ currentAudit.riskLevelText || currentAudit.riskLevel }}</el-descriptions-item>
        <el-descriptions-item label="状态">{{ currentAudit.statusText || currentAudit.status }}</el-descriptions-item>
        <el-descriptions-item label="耗时">{{ currentAudit.durationMs }} ms</el-descriptions-item>
	        <el-descriptions-item label="返回行">{{ currentAudit.rowsReturned }}</el-descriptions-item>
	        <el-descriptions-item :label="isDDLAudit(currentAudit) ? '变更类型' : '影响阈值'">
	          {{ isDDLAudit(currentAudit) ? 'DDL' : (currentAudit.rowsAffectedLimit || 0) }}
	        </el-descriptions-item>
	        <el-descriptions-item :label="isDDLAudit(currentAudit) ? '执行结果' : '影响行'">
	          {{ isDDLAudit(currentAudit) ? (currentAudit.statusText || currentAudit.status) : currentAudit.rowsAffected }}
	        </el-descriptions-item>
        <el-descriptions-item label="原因">{{ currentAudit.reason || '-' }}</el-descriptions-item>
        <el-descriptions-item label="确认状态">
          {{ currentAudit.confirmRequired ? (currentAudit.confirmed ? '需要确认，已确认' : '需要确认，未确认') : '无需确认' }}
        </el-descriptions-item>
        <el-descriptions-item label="错误信息" :span="2">{{ currentAudit.errorMessage || '-' }}</el-descriptions-item>
        <el-descriptions-item label="SQL 指纹" :span="2">
          <span class="mono">{{ currentAudit.sqlFingerprint || '-' }}</span>
        </el-descriptions-item>
      </el-descriptions>
      <template #footer>
        <el-button @click="auditDetailVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="relationDetailVisible" title="表关系详情" width="960px">
      <div v-if="currentRelation">
        <el-descriptions :column="2" border>
          <el-descriptions-item label="方向">
            <el-tag :type="relationDirectionTagType(currentRelation.direction)" size="small">
              {{ relationDirectionText(currentRelation.direction) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="影响">
            <el-tag :type="relationImpactTagType(currentRelation.impactLevel)" size="small">
              {{ relationImpactText(currentRelation.impactLevel) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="来源字段">{{ relationEndpointLabel(currentRelation.schemaName, currentRelation.tableName, currentRelation.columnName) }}</el-descriptions-item>
          <el-descriptions-item label="目标字段">{{ relationEndpointLabel(currentRelation.referencedSchemaName, currentRelation.referencedTableName, currentRelation.referencedColumnName) }}</el-descriptions-item>
          <el-descriptions-item label="关系类型">{{ currentRelation.relationTypeText || currentRelation.relationType }}</el-descriptions-item>
          <el-descriptions-item label="关系来源">{{ currentRelation.relationSourceText || currentRelation.relationSource }}</el-descriptions-item>
          <el-descriptions-item label="可信度">{{ currentRelation.confidence || '-' }}</el-descriptions-item>
          <el-descriptions-item label="基数">{{ currentRelation.cardinalityText || currentRelation.cardinality || '-' }}</el-descriptions-item>
          <el-descriptions-item label="ON UPDATE">{{ currentRelation.onUpdate || '-' }}</el-descriptions-item>
          <el-descriptions-item label="ON DELETE">{{ currentRelation.onDelete || '-' }}</el-descriptions-item>
          <el-descriptions-item label="规则" :span="2">{{ currentRelation.constraintName || '-' }}</el-descriptions-item>
          <el-descriptions-item label="影响说明" :span="2">{{ currentRelation.impactText || '-' }}</el-descriptions-item>
        </el-descriptions>

        <div class="relation-sql-grid">
          <div class="audit-sql-block relation-sql-block">
            <div class="audit-sql-title">
              <span>JOIN 片段</span>
              <el-button link type="primary" @click="handleCopyRelationSQL(currentRelation.joinSql)">复制</el-button>
            </div>
            <pre>{{ currentRelation.joinSql || '-' }}</pre>
          </div>
          <div class="audit-sql-block relation-sql-block">
            <div class="audit-sql-title">
              <span>反向 JOIN</span>
              <el-button link type="primary" @click="handleCopyRelationSQL(currentRelation.reverseJoinSql)">复制</el-button>
            </div>
            <pre>{{ currentRelation.reverseJoinSql || '-' }}</pre>
          </div>
          <div class="audit-sql-block relation-sql-block">
            <div class="audit-sql-title">
              <span>孤儿记录检查</span>
              <el-button link type="primary" @click="handleCopyRelationSQL(currentRelation.orphanCheckSql)">复制</el-button>
            </div>
            <pre>{{ currentRelation.orphanCheckSql || '-' }}</pre>
          </div>
          <div class="audit-sql-block relation-sql-block">
            <div class="audit-sql-title">
              <span>依赖数量检查</span>
              <el-button link type="primary" @click="handleCopyRelationSQL(currentRelation.dependencyCheckSql)">复制</el-button>
            </div>
            <pre>{{ currentRelation.dependencyCheckSql || '-' }}</pre>
          </div>
        </div>
      </div>
      <template #footer>
        <el-button @click="relationDetailVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="explainDialogVisible" title="SQL 执行计划" width="960px">
      <div v-if="explainResult">
        <div class="result-summary explain-summary">
          <div class="summary-card">
            <span class="summary-label">返回行数</span>
            <strong>{{ explainResult.rowsReturned || 0 }}</strong>
          </div>
          <div class="summary-card">
            <span class="summary-label">耗时</span>
            <strong>{{ explainResult.durationMs || 0 }} ms</strong>
          </div>
          <div class="summary-card">
            <span class="summary-label">SQL 类型</span>
            <strong>{{ explainResult.sqlType || 'EXPLAIN' }}</strong>
          </div>
          <div class="summary-card">
            <span class="summary-label">审计 ID</span>
            <strong>{{ explainResult.auditId || '-' }}</strong>
          </div>
        </div>
        <el-alert
          v-if="explainResult.executedSql"
          :title="`实际执行 SQL：${explainResult.executedSql}`"
          type="info"
          show-icon
          :closable="false"
          class="executed-sql-alert"
        />
        <el-table
          :data="explainResult.rows || []"
          border
          stripe
          height="420"
          class="query-result-table"
        >
          <el-table-column
            v-for="column in explainResult.columns || []"
            :key="column"
            :prop="column"
            :label="column"
            min-width="150"
            show-overflow-tooltip
          >
            <template #default="{ row }">
              <span class="query-cell">{{ formatQueryCell(row[column]) }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <el-empty v-else description="暂无执行计划" :image-size="72" />
      <template #footer>
        <el-button @click="explainDialogVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="writeConfirmVisible" title="写操作执行确认" width="760px" @close="resetWriteConfirmForm">
      <div v-if="writeCheckResult" class="write-confirm-dialog">
        <el-alert
          :title="writeCheckResult.message || '写操作预检查通过'"
          :type="writeCheckResult.allowed ? 'success' : 'warning'"
          show-icon
          :closable="false"
        />
        <el-descriptions :column="2" border class="write-confirm-desc">
          <el-descriptions-item label="实例">{{ currentQueryInstance?.name || '-' }}</el-descriptions-item>
          <el-descriptions-item v-if="writeCheckResult.databaseName" label="数据库">{{ writeCheckResult.databaseName }}</el-descriptions-item>
          <el-descriptions-item label="Schema">{{ writeCheckResult.schemaName || '-' }}</el-descriptions-item>
          <el-descriptions-item label="SQL 类型">{{ writeCheckResult.sqlType || '-' }}</el-descriptions-item>
          <el-descriptions-item label="风险等级">
            <el-tag :type="riskLevelTag(writeCheckResult.riskLevel)">{{ writeCheckResult.riskLevelText }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="影响阈值">{{ writeCheckResult.rowsAffectedLimit }}</el-descriptions-item>
          <el-descriptions-item label="确认要求">
            {{ writeCheckResult.confirmRequired ? '需要二次确认' : '无需二次确认' }}
          </el-descriptions-item>
        </el-descriptions>
        <el-form label-width="100px" class="write-confirm-form">
          <el-form-item :label="writeCheckResult.reasonRequired ? '操作原因' : '操作说明'" :required="writeCheckResult.reasonRequired">
            <el-input
              v-model="writeConfirmForm.reason"
              type="textarea"
              :rows="3"
              :placeholder="writeCheckResult.reasonRequired ? '请填写本次写操作原因' : '可选，建议填写变更背景或工单号'"
            />
          </el-form-item>
          <el-form-item v-if="writeCheckResult.confirmRequired" label="执行确认" required>
            <el-checkbox v-model="writeConfirmForm.confirmed">
              我已确认该 SQL 的影响范围和风险，继续执行写操作
            </el-checkbox>
          </el-form-item>
        </el-form>
        <div class="audit-sql-block">
          <div class="audit-sql-title">待执行 SQL</div>
          <pre>{{ querySQL }}</pre>
        </div>
      </div>
      <template #footer>
        <el-button @click="writeConfirmVisible = false">取消</el-button>
        <el-button type="danger" :loading="queryWriteSubmitting" @click="handleExecuteWrite">确认执行</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="ddlConfirmVisible" title="DDL 结构变更确认" width="760px" @close="resetDDLConfirmForm">
      <div v-if="ddlCheckResult" class="write-confirm-dialog">
        <el-alert
          :title="ddlCheckResult.message || 'DDL 结构变更检查通过'"
          :type="ddlCheckResult.allowed ? 'success' : 'warning'"
          show-icon
          :closable="false"
        />
        <el-alert
          v-if="ddlCheckResult.backupRequired"
          title="DDL 可能改变数据库结构，执行前请确认已有可用备份或回滚方案。"
          type="warning"
          show-icon
          :closable="false"
          class="executed-sql-alert"
        />
        <el-descriptions :column="2" border class="write-confirm-desc">
          <el-descriptions-item label="实例">{{ currentQueryInstance?.name || '-' }}</el-descriptions-item>
          <el-descriptions-item v-if="ddlCheckResult.databaseName" label="数据库">{{ ddlCheckResult.databaseName }}</el-descriptions-item>
          <el-descriptions-item label="Schema">{{ ddlCheckResult.schemaName || '-' }}</el-descriptions-item>
          <el-descriptions-item label="SQL 类型">{{ ddlCheckResult.sqlType || '-' }}</el-descriptions-item>
          <el-descriptions-item label="风险等级">
            <el-tag :type="riskLevelTag(ddlCheckResult.riskLevel)">{{ ddlCheckResult.riskLevelText }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="备份提示">
            {{ ddlCheckResult.backupRequired ? '建议先确认备份' : '不要求' }}
          </el-descriptions-item>
          <el-descriptions-item label="确认要求">
            {{ ddlCheckResult.confirmRequired ? '需要二次确认' : '无需二次确认' }}
          </el-descriptions-item>
        </el-descriptions>
        <el-form label-width="100px" class="write-confirm-form">
          <el-form-item :label="ddlCheckResult.reasonRequired ? '变更原因' : '变更说明'" :required="ddlCheckResult.reasonRequired">
            <el-input
              v-model="ddlConfirmForm.reason"
              type="textarea"
              :rows="3"
              :placeholder="ddlCheckResult.reasonRequired ? '请填写本次 DDL 结构变更原因' : '可选，建议填写变更背景或工单号'"
            />
          </el-form-item>
          <el-form-item v-if="ddlCheckResult.confirmRequired" label="执行确认" required>
            <el-checkbox v-model="ddlConfirmForm.confirmed">
              我已确认该 DDL 的影响范围、备份状态和回滚方案，继续执行结构变更
            </el-checkbox>
          </el-form-item>
        </el-form>
        <div class="audit-sql-block">
          <div class="audit-sql-title">待执行 DDL</div>
          <pre>{{ querySQL }}</pre>
        </div>
      </div>
      <template #footer>
        <el-button @click="ddlConfirmVisible = false">取消</el-button>
        <el-button type="danger" :loading="queryDDLSubmitting" @click="handleExecuteDDL">确认执行</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="queryHistoryDialogVisible" title="最近 SQL 历史" width="980px">
      <div class="query-history-toolbar">
        <el-input
          v-model="queryHistoryQuery.keyword"
          placeholder="搜索最近 SQL..."
          clearable
          class="query-history-input"
          @keyup.enter="loadQueryHistory"
          @clear="loadQueryHistory"
        >
          <template #prefix>
            <el-icon><Search /></el-icon>
          </template>
        </el-input>
        <span class="query-option-label">历史条数</span>
        <el-input-number v-model="queryHistoryQuery.limit" :min="5" :max="50" :step="5" class="query-number" />
        <el-switch
          v-model="queryHistoryQuery.currentInstanceOnly"
          active-text="当前实例"
          inactive-text="全部实例"
          @change="loadQueryHistory"
        />
        <el-button type="primary" plain :loading="queryHistoryLoading" @click="loadQueryHistory">
          刷新
        </el-button>
      </div>
      <el-table :data="queryHistoryItems" v-loading="queryHistoryLoading" stripe class="modern-table">
        <el-table-column label="执行时间" prop="createdAt" width="170" />
        <el-table-column label="实例" min-width="150">
          <template #default="{ row }">{{ row.instanceName || `#${row.instanceId}` }}</template>
        </el-table-column>
        <el-table-column label="数据库" prop="databaseName" min-width="120" />
        <el-table-column label="Schema" min-width="120">
          <template #default="{ row }">{{ row.schemaName || '-' }}</template>
        </el-table-column>
        <el-table-column label="类型" width="100" align="center">
          <template #default="{ row }">
            <el-tag size="small">{{ row.sqlType || '-' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag :type="auditStatusTag(row.status)" size="small">
              {{ row.statusText || row.status || '-' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="SQL" min-width="320" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="mono">{{ row.sqlSummary || row.sqlText || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="110" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="applyHistoryQuery(row)">
              复用 SQL
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="queryHistoryQuery.currentInstanceOnly && queryInstanceId" class="query-history-tip">
        当前按实例 {{ currentQueryInstance?.name || `#${queryInstanceId}` }} 过滤，若已选择 Schema 也会一起过滤。
      </div>
      <template #footer>
        <el-button @click="queryHistoryDialogVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="permissionDialogVisible"
      :title="permissionForm.id ? '编辑实例权限' : '添加实例权限'"
      width="720px"
      @close="resetPermissionForm"
    >
      <el-form ref="permissionFormRef" :model="permissionForm" :rules="permissionRules" label-width="100px">
        <el-form-item label="角色" prop="roleId">
          <el-select v-model="permissionForm.roleId" placeholder="请选择角色" filterable style="width: 100%;">
            <el-option v-for="role in roleOptions" :key="role.id" :label="`${role.name}（${role.code}）`" :value="role.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="实例" prop="instanceId">
          <el-select v-model="permissionForm.instanceId" placeholder="请选择数据库实例" filterable style="width: 100%;">
            <el-option
              v-for="item in instanceOptions"
              :key="item.id"
              :label="`${item.name}（${item.dbTypeText || item.dbType} / ${item.endpoint || `${item.host}:${item.port}`}）`"
              :value="item.id"
            />
          </el-select>
        </el-form-item>
        <template v-if="instanceOptions.find(item => item.id === permissionForm.instanceId)?.dbType === 'postgresql'">
          <el-form-item label="数据库范围">
            <el-select v-model="permissionForm.databaseScope">
              <el-option label="初始数据库" value="default" />
              <el-option label="指定数据库" value="selected" />
              <el-option label="全部数据库" value="all" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="permissionForm.databaseScope === 'selected'" label="数据库名">
            <el-select v-model="permissionForm.databaseNames" multiple filterable allow-create default-first-option placeholder="输入数据库名称后回车" style="width: 100%" />
          </el-form-item>
        </template>
        <el-form-item label="权限" prop="permissions">
          <el-checkbox-group v-model="permissionForm.permissions" class="permission-checkbox-grid">
            <el-checkbox v-for="item in databasePermissionOptions" :key="item.value" :label="item.value">
              {{ item.label }}
            </el-checkbox>
          </el-checkbox-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="permissionDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="permissionSubmitting" @click="submitPermissionForm">保存</el-button>
      </template>
    </el-dialog>

  </div>
</template>

<script setup lang="ts">
import { databasePermissionOptions, databasePermissionQueryDependency } from './components/database/databasePermissionOptions'
import * as echarts from 'echarts'
import MetadataSyncPanel from './components/database/MetadataSyncPanel.vue'
import DatabaseStructureWorkbench from './components/database/DatabaseStructureWorkbench.vue'
import { structureColors, type StructureLocation, type StructureMode, type StructureObject, type ObjectGroup } from './components/database/structureBrowserModel'
import type { StructureSelection } from './components/database/useStructureBrowser'
import { useQueryTabs } from './components/database/useQueryTabs'
import { useDatabaseCatalog } from './components/database/useDatabaseCatalog'
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AssetPageHeader from './components/AssetPageHeader.vue'
import AIOpsTriggerButton from '@/components/aiops/AIOpsTriggerButton.vue'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  DataLine,
  Delete,
  Download,
  Edit,
  Connection,
  Plus,
  Refresh,
  RefreshLeft,
  Search,
  Switch
} from '@element-plus/icons-vue'
import CredentialPicker from '@/components/credential/CredentialPicker.vue'
import { getCredentials } from '@/api/host'
import {
  DATABASE_PERMISSION,
  checkDatabaseReplicationBatch,
  createDatabaseInstance,
  collectDatabaseCapacitySnapshot,
  deleteDatabaseInstance,
  deleteDatabaseInstancePermission,
  deleteDatabaseReplicaRelation,
  disableDatabaseInstance,
  executeDatabaseDDLQuery,
  explainDatabaseQuery,
  enableDatabaseInstance,
  executeDatabaseQuery,
  executeDatabaseWriteQuery,
  explainDatabaseWriteQuery,
  getDatabaseCapacityTrend,
  getDatabaseDiagnosisMetrics,
  getDatabaseReplicationStatus,
  getDatabaseTopology,
  getDatabaseUIPermissions,
  exportDatabaseQueryResult,
  exportDatabaseQueryAudits,
  exportDatabaseTableDictionary,
  formatDatabaseQuery,
  listDatabaseDiagnosisSessions,
  getDatabaseSupportedTypes,
  listDatabaseQueryHistory,
  listDatabaseInstances,
  listDatabaseInstancePermissions,
  listDatabaseTableRelations,
  listDatabaseQueryAudits,
  listDatabaseSchemas,
  listDatabaseSlowQueries,
  markDatabaseReplicaRelation,
  syncDatabaseMetadata,
  testDatabaseInstance,
  updateDatabaseInstance,
  upsertDatabaseInstancePermission,
  validateDatabaseDDLQuery,
  type DatabaseCapacityCollectResult,
  type DatabaseCapacityTrendResult,
  type DatabaseDDLValidateResult,
  type DatabaseInstancePayload,
  type DatabaseInstanceReplicaMarkPayload,
  type DatabaseQueryPayload,
  type DatabaseReplicationCheckBatchResult,
  type DatabaseReplicationStatusResult,
  type DatabaseSupportedType,
  type DatabaseTableRelationGraphResult,
  type DatabaseTableRelationResult,
  type DatabaseTopologyFinding,
  type DatabaseTopologyLink,
  type DatabaseTopologyNode,
  type DatabaseTopologyResult,
  type DatabaseWriteExecuteResult,
  type DatabaseWriteValidateResult,
  validateDatabaseWriteQuery
} from '@/api/database'
import {
  getDatabaseConfig as getSystemDatabaseConfig,
  getDatabaseRuntimePolicy,
  saveDatabaseConfig as saveSystemDatabaseConfig,
  normalizeDatabasePermissionMode,
  type DatabasePermissionMode,
  type DatabaseConfig as SystemDatabaseConfig
} from '@/api/system'
import { getAllRoles } from '@/api/role'
import DatabaseInstanceWorkbenchDrawer from '@/views/asset/components/database/DatabaseInstanceWorkbenchDrawer.vue'
import InstancePerformanceOverview from '@/views/asset/components/database/InstancePerformanceOverview.vue'
import PostgreSQLDatabaseInventory from '@/views/asset/components/database/PostgreSQLDatabaseInventory.vue'
import DatabaseReplicationBrief from '@/views/asset/components/database/DatabaseReplicationBrief.vue'
import { instancePerformanceRanges, supportsInstancePerformance, type InstancePerformanceRange } from '@/api/instancePerformance'
import { databaseCollectionStatusText, listDatabaseMonitoringInstances, type DatabaseMonitoringInstance } from '@/api/databaseMonitoring'
import {
  databaseRouteInstanceID,
  databaseRouteText,
  databaseWorkbenchTabs,
  normalizeDatabaseRouteQuery,
  normalizeDatabaseTab,
  resolveVisibleDatabaseTab,
  useDatabaseRouteQuery,
  type DatabaseRouteQuery,
  type DatabaseWorkbenchTab
} from '@/views/asset/components/database/useDatabaseRouteQuery'

const DatabaseTopologyWorkbench = defineAsyncComponent(
  () => import('@/views/asset/components/DatabaseTopologyWorkbench.vue')
)

const route = useRoute()
const router = useRouter()
const { pushDatabaseRoute, replaceDatabaseRoute } = useDatabaseRouteQuery(route, router)

const props = withDefaults(defineProps<{ surface?: 'asset' | 'monitor' | 'audit' }>(), { surface: 'asset' })
const surfaceTab: DatabaseWorkbenchTab = props.surface === 'monitor' ? 'diagnosis' : props.surface === 'audit' ? 'audit' : 'instances'
const pageTitle = props.surface === 'monitor' ? '数据库监控' : props.surface === 'audit' ? '数据库操作' : '数据库管理'
const activeTab = ref<DatabaseWorkbenchTab>(surfaceTab)
const collectionStates = ref(new Map<number, DatabaseMonitoringInstance>())
const formatCollectionTime = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : ''
const loading = ref(false)
const submitting = ref(false)
const testingId = ref(0)
const syncingId = ref(0)
const dialogVisible = ref(false)
const instances = ref<any[]>([])
const instanceOptions = ref<any[]>([])
const supportedTypes = ref<DatabaseSupportedType[]>([])
const credentials = ref<any[]>([])
const roleOptions = ref<any[]>([])
const uiPermissions = ref<Record<string, boolean>>({})
const uiPermissionsLoaded = ref(false)
const uiPermissionsFailed = ref(false)
const instanceWorkbenchVisible = ref(false)
const instanceWorkbenchInstanceId = ref<number>()
const total = ref(0)
const credentialsLoaded = ref(false)
const rolesLoaded = ref(false)
const instanceOptionsLoaded = ref(false)

let credentialsLoadPromise: Promise<void> | null = null
let rolesLoadPromise: Promise<void> | null = null
let instanceOptionsLoadPromise: Promise<void> | null = null
let databaseWarmupTimer: number | undefined

type DatabaseCapabilityKey = 'metadataEnabled' | 'queryEnabled' | 'testEnabled' | 'topologyEnabled'
const structuredCapabilityKeys: Record<DatabaseCapabilityKey, 'metadata' | 'query' | 'connectionTest' | 'topology'> = {
  metadataEnabled: 'metadata',
  queryEnabled: 'query',
  testEnabled: 'connectionTest',
  topologyEnabled: 'topology'
}

const supportedTypeMap = computed(() => {
  const result = new Map<string, DatabaseSupportedType>()
  supportedTypes.value.forEach(item => result.set(item.type, item))
  return result
})

const hasDatabaseCapability = (dbType: string | undefined, capability: DatabaseCapabilityKey) => {
  if (!dbType) return false
  const supportedType = supportedTypeMap.value.get(dbType)
  if (!supportedType) return false
  const structuredCapability = supportedType.capabilities?.[structuredCapabilityKeys[capability]]
  if (structuredCapability) return structuredCapability.supported === true
  return !!supportedType[capability]
}

const hasInstanceCapability = (item: any, capability: DatabaseCapabilityKey) =>
  hasDatabaseCapability(item?.dbType, capability)

const hasDatabasePermission = (item: any, permission: number) =>
  (Number(item?.permissions || 0) & permission) > 0

const canUseDatabaseFeature = (item: any, permission: number, capability?: DatabaseCapabilityKey) =>
  !!item && hasDatabasePermission(item, permission) && (!capability || hasInstanceCapability(item, capability))

const canManageInstancePermissions = computed(() => uiPermissions.value.instancePermissionManage === true)
const canManageDatabaseConfig = computed(() => uiPermissions.value.systemConfigManage === true)
const databaseTabPermissionKeys: Record<DatabaseWorkbenchTab, string> = {
  instances: 'tabInstances',
  permissions: 'tabPermissions',
  schemas: 'tabSchemas',
  query: 'tabQuery',
  diagnosis: 'tabDiagnosis',
  topology: 'tabTopology',
  audit: 'tabAudit'
}

const hasDatabaseTabPermission = (tab: DatabaseWorkbenchTab) => {
  // Keep a stable first paint while the permission endpoint is pending (or
  // temporarily unavailable). Once loaded, every tab is fail-closed against
  // the dedicated tab* capability returned by the backend.
  if (!uiPermissionsLoaded.value || uiPermissionsFailed.value) return tab === 'instances'
  if (uiPermissions.value[databaseTabPermissionKeys[tab]] !== true) return false
  return tab !== 'permissions' || canManageInstancePermissions.value
}
const isDatabaseTabVisible = (tab: DatabaseWorkbenchTab) => hasDatabaseTabPermission(tab) && (
  props.surface === 'asset' ? tab !== 'diagnosis' && tab !== 'audit' : tab === surfaceTab
)

const visibleDatabaseTabs = computed<DatabaseWorkbenchTab[]>(() =>
  databaseWorkbenchTabs.filter(tab => isDatabaseTabVisible(tab))
)
const permissionModeAlertTitle = computed(() => {
  if (permissionMode.value === 'whitelist') {
    return permissionRulesEnabled.value
      ? '实例对象权限处于白名单模式：非 admin 用户只能访问已授权实例。'
      : '实例对象权限处于白名单模式：当前没有授权规则，非 admin 用户默认无法访问数据库实例。'
  }
  if (permissionMode.value === 'open_compat') {
    return '当前为开放兼容模式，实例和库级规则暂时不限制访问。功能权限和全局写入开关继续生效。'
  }
  if (permissionModeEnforced.value) {
    return '实例对象权限处于兼容模式，但已存在授权规则，非 admin 用户会按实例权限收敛。'
  }
  return '实例对象权限处于兼容模式：当前没有授权规则，非 admin 用户不会被实例级权限收敛。'
})

const hasPermissionMask = (mask: number | undefined, permission: number) =>
  (Number(mask || 0) & permission) > 0

const formRef = ref<FormInstance>()
const metadataInstanceId = ref<number>()
const metadataBrowseMode = ref<StructureMode>('live')
const metadataWorkbench = ref<InstanceType<typeof DatabaseStructureWorkbench>>()
const metadataRequestedLocation = ref<StructureLocation>()
const metadataObjectKind = ref<ObjectGroup>('tables')
const metadataObjectOid = ref<number>()
const metadataSyncPanel = ref<InstanceType<typeof MetadataSyncPanel>>()
const detailsLoading = ref(false)
const tableRelations = ref<DatabaseTableRelationResult[]>([])
const tableRelationGraph = ref<DatabaseTableRelationGraphResult>()
const relationSourceFilter = ref('all')
const includeInferredRelations = ref(true)
const relationDetailVisible = ref(false)
const currentRelation = ref<DatabaseTableRelationResult>()
const selectedSchema = ref('')
const selectedTable = ref<any>()
const dictionaryExporting = ref(false)
const tableContextMenu = reactive({
  visible: false,
  x: 0,
  y: 0,
  row: undefined as any
})
const queryInstanceId = ref<number>()
const querySchemaName = ref('')
const querySchemas = ref<any[]>([])
const querySQL = ref('SELECT 1')
type QueryConsoleMode = 'read' | 'write' | 'ddl'
const queryConsoleMode = ref<QueryConsoleMode>('read')
type QueryResultTab = 'result' | 'sql' | 'audit' | 'rollback' | 'check'
const queryResultTab = ref<QueryResultTab>('result')
interface QuerySQLFavorite {
  instanceId?: number
  databaseName?: string
  id: string
  title: string
  sqlText: string
  schemaName: string
  dbType: string
  createdAt: string
}
const queryFavorites = ref<QuerySQLFavorite[]>([])
const queryFavoriteStorageKey = 'opshub.database.query.favorites'
const queryLimit = ref(500)
const queryUnlimitedRows = ref(false)
const queryTimeoutSeconds = ref(30)
const queryExportLimit = ref(1000)
const queryRunning = ref(false)
const queryFormatting = ref(false)
const queryExplaining = ref(false)
const queryExporting = ref(false)
const queryWriteChecking = ref(false)
const queryWritePreparing = ref(false)
const queryWriteSubmitting = ref(false)
const queryDDLChecking = ref(false)
const queryDDLPreparing = ref(false)
const queryDDLSubmitting = ref(false)
const queryResult = ref<any>()
const writeCheckResult = ref<DatabaseWriteValidateResult>()
const ddlCheckResult = ref<DatabaseDDLValidateResult>()
const writeResult = ref<DatabaseWriteExecuteResult>()
const ddlSQLTypes = new Set(['CREATE', 'ALTER', 'DROP', 'TRUNCATE', 'RENAME'])
const writeConfirmVisible = ref(false)
const ddlConfirmVisible = ref(false)
const writeConfirmForm = reactive({
  reason: '',
  confirmed: false
})
const ddlConfirmForm = reactive({
  reason: '',
  confirmed: false
})
const explainDialogVisible = ref(false)
const explainResult = ref<any>()
const queryHistoryDialogVisible = ref(false)
const queryHistoryLoading = ref(false)
const queryHistoryItems = ref<any[]>([])
const databaseWriteConfigLoading = ref(false)
const databaseWriteConfigSaving = ref(false)
const databaseConfig = reactive<SystemDatabaseConfig>({
  writeEnabled: false,
  writeExplainEnabled: false,
  ddlEnabled: false,
  ddlHighRiskRequiresConfirm: true,
  ddlReasonRequired: true,
  ddlRequireBackupHint: true,
  highRiskRequiresConfirm: true,
  operationReasonRequired: true,
  maxAffectedRows: 1000,
  defaultBackupRetentionDays: 7,
  backupStoragePath: './data/database-backups',
  instancePermissionMode: 'auto_compat',
  replicationCheckCleanupEnabled: false,
  replicationCheckRoutineRetentionDays: 3,
  replicationCheckCleanupBatchSize: 500,
  replicationCheckCleanupMaxBatches: 20
})
const diagnosisInstanceId = ref<number>()
type InstanceDiagnosisPanel = 'overview' | 'inventory' | 'sessions' | 'slow' | 'capacity' | 'replication'
const instanceDiagnosisPanel = ref<InstanceDiagnosisPanel>('overview')
const diagnosisPerformanceRange = ref<InstancePerformanceRange>('1h')
const diagnosisDatabaseMessage = ref('')
const diagnosisSectionErrors = reactive({ sessions: false, slow: false, capacity: false })
const diagnosisLoading = ref(false)
const diagnosisMetrics = ref<any>()
const diagnosisSessions = ref<any[]>([])
const diagnosisSessionsAt = ref('')
const diagnosisSlowQueries = ref<any[]>([])
const diagnosisSlowAt = ref('')
const diagnosisSlowMessage = ref('')
const capacityLoading = ref(false)
const capacityCollecting = ref(false)
const capacityRange = ref('7d')
const capacityTrend = ref<DatabaseCapacityTrendResult>()
const capacityChartRef = ref<HTMLElement>()
const topologyInstanceId = ref<number>()
const topologyLoading = ref(false)
const topologyAutoRefreshing = ref(false)
const topologyResult = ref<DatabaseTopologyResult>()
const topologyCollectingId = ref(0)
const topologyCollectingAll = ref(false)
const topologyDetailVisible = ref(false)
const selectedTopologyNode = ref<DatabaseTopologyNode>()
const selectedTopologyLink = ref<DatabaseTopologyLink>()
const replicationRawDialogVisible = ref(false)
const replicationRawDialogTitle = ref('')
const replicationRawDialogContent = ref('')
const replicaMarkDialogVisible = ref(false)
const replicaMarkSubmitting = ref(false)
const permissionFormRef = ref<FormInstance>()
const permissionLoading = ref(false)
const permissionSubmitting = ref(false)
const permissionDialogVisible = ref(false)
const permissionRows = ref<any[]>([])
const permissionTotal = ref(0)
const permissionMode = ref<DatabasePermissionMode>('auto_compat')
const permissionModeEnforced = ref(false)
const permissionRulesEnabled = ref(false)
const auditLoading = ref(false)
const auditExporting = ref(false)
const queryAudits = ref<any[]>([])
const auditTotal = ref(0)
const auditDetailVisible = ref(false)
const currentAudit = ref<any>()
const sqlTypes = ['SELECT', 'SHOW', 'DESC', 'DESCRIBE', 'EXPLAIN', 'WITH', 'INSERT', 'UPDATE', 'DELETE', 'CREATE', 'ALTER', 'DROP', 'TRUNCATE', 'REPLACE', 'RENAME', 'GRANT', 'REVOKE', 'MERGE', 'EXPORT', 'DIAGNOSIS', 'BACKUP', 'RESTORE', 'CAPACITY', 'INSPECTION', 'PERMISSION', 'UNKNOWN']
const auditActions = [
  { label: '只读查询', value: 'query' },
  { label: '执行计划', value: 'explain' },
  { label: '写 SQL 执行计划', value: 'write_explain' },
  { label: '查询结果导出', value: 'query_export' },
  { label: '写操作执行', value: 'change_execute' },
  { label: 'DDL 结构变更', value: 'ddl_execute' },
  { label: '逻辑备份执行', value: 'backup_run' },
  { label: '备份文件下载', value: 'backup_download' },
  { label: '备份文件校验', value: 'backup_verify' },
  { label: '备份告警规则创建', value: 'backup_alert_rule_create' },
  { label: '备份告警规则更新', value: 'backup_alert_rule_update' },
  { label: '备份告警规则删除', value: 'backup_alert_rule_delete' },
  { label: '备份告警测试发送', value: 'backup_alert_rule_test' },
  { label: '拓扑查看', value: 'topology_view' },
  { label: '恢复演练', value: 'restore_dry_run' },
  { label: '容量趋势查看', value: 'capacity_view' },
  { label: '巡检报告生成', value: 'inspection_generate' },
  { label: '副本状态查看', value: 'replica_status_view' },
  { label: '副本状态采集', value: 'replica_check_run' },
  { label: '副本事故指引', value: 'replica_incident_guide' },
  { label: '暂停副本 Apply', value: 'replica_pause_apply' },
  { label: '恢复副本 Apply', value: 'replica_resume_apply' },
  { label: '实例权限保存', value: 'instance_permission_upsert' },
  { label: '实例权限删除', value: 'instance_permission_delete' },
  { label: '数据字典导出', value: 'metadata_export' },
  { label: '诊断指标查看', value: 'diagnosis_metrics' },
  { label: '活跃会话查看', value: 'diagnosis_sessions' },
  { label: '慢 SQL 查看', value: 'diagnosis_slow_queries' }
]

const isDDLAudit = (item: any) =>
  item?.action === 'ddl_execute' || item?.auditAction === 'ddl_execute'

const isDDLWriteResult = computed(() =>
  writeResult.value?.auditAction === 'ddl_execute' || ddlSQLTypes.has(String(writeResult.value?.sqlType || '').toUpperCase())
)

const query = reactive({
  page: 1,
  pageSize: 10,
  keyword: '',
  dbType: '',
  status: '',
  environment: ''
})

const auditQuery = reactive({
  page: 1,
  pageSize: 10,
  keyword: '',
  instanceId: undefined as number | undefined,
  databaseName: '',
  action: '',
  status: '',
  riskLevel: '',
  sqlType: ''
})

const queryHistoryQuery = reactive({
  keyword: '',
  limit: 20,
  currentInstanceOnly: true
})

const diagnosisQuery = reactive({
  sessionLimit: 20,
  slowLimit: 10
})

const permissionQuery = reactive({
  page: 1,
  pageSize: 10,
  keyword: '',
  roleId: undefined as number | undefined,
  instanceId: undefined as number | undefined
})

const form = reactive<DatabaseInstancePayload & { id?: number }>({
  id: undefined,
  name: '',
  dbType: 'mysql',
  host: '',
  port: 3306,
  defaultDatabase: '',
  showAllDatabases: true,
  showTemplateDatabases: false,
  showUnavailableDatabases: false,
  credentialId: 0,
  tlsEnabled: false,
  connectionParams: '',
  status: 'enabled',
  environment: '',
  businessSystem: '',
  owner: '',
  tags: '',
  remark: ''
})

const rules: FormRules = {
  name: [{ required: true, message: '请输入实例名称', trigger: 'blur' }],
  dbType: [{ required: true, message: '请选择数据库类型', trigger: 'change' }],
  host: [{ required: true, message: '请输入主机地址', trigger: 'blur' }],
  port: [{ required: true, message: '请输入端口', trigger: 'change' }],
  credentialId: [{ required: true, message: '请选择连接凭据', trigger: 'change' }]
}

const runnerToolScriptForm = reactive({
  profiles: ['mysql_80_physical', 'mysql_binlog_archiver', 'postgres_barman', 'postgres_native_pg_basebackup', 'restore_runner'] as string[],
  installMode: 'online',
  executionMode: 'host_tools',
  toolImage: '',
  toolImageDigest: '',
  datadirMount: '',
  workdirMount: '',
  networkMode: 'host',
  readOnlyDatadir: true,
  dryRun: false,
  mysqlVersion: '',
  postgresqlVersion: '',
  reason: '',
  confirmInstall: false,
  confirmPackages: false,
  offlinePackageId: undefined as number | undefined
})

const mysqlPhysicalRunnerToolProfiles = ['mysql_57_physical', 'mysql_80_physical', 'mysql_84_physical'] as const

const isMysqlPhysicalRunnerToolProfile = (value: string) =>
  (mysqlPhysicalRunnerToolProfiles as readonly string[]).includes(value)

const mysqlPhysicalRunnerToolProfileForVersion = (version: string) => {
  const match = String(version || '').match(/(\d+)\.(\d+)/)
  if (!match) return ''
  const major = Number(match[1])
  const minor = Number(match[2])
  if (major === 5) return 'mysql_57_physical'
  if (major === 8 && minor >= 4) return 'mysql_84_physical'
  if (major === 8) return 'mysql_80_physical'
  return ''
}

const syncRunnerToolProfilesWithMySQLVersion = () => {
  const expected = mysqlPhysicalRunnerToolProfileForVersion(runnerToolScriptForm.mysqlVersion)
  if (!expected || !runnerToolScriptForm.profiles.some(isMysqlPhysicalRunnerToolProfile)) return
  const nonMySQLProfiles = runnerToolScriptForm.profiles.filter(item => !isMysqlPhysicalRunnerToolProfile(item))
  runnerToolScriptForm.profiles = [expected, ...nonMySQLProfiles]
}

watch(() => runnerToolScriptForm.mysqlVersion, syncRunnerToolProfilesWithMySQLVersion)

const permissionForm = reactive({
  databaseScope: 'default' as 'default' | 'selected' | 'all',
  databaseNames: [] as string[],
  id: undefined as number | undefined,
  roleId: undefined as number | undefined,
  instanceId: undefined as number | undefined,
  permissions: [DATABASE_PERMISSION.VIEW] as number[]
})

const permissionRules: FormRules = {
  roleId: [{ required: true, message: '请选择角色', trigger: 'change' }],
  instanceId: [{ required: true, message: '请选择数据库实例', trigger: 'change' }],
  permissions: [{ type: 'array', required: true, min: 1, message: '请选择权限', trigger: 'change' }]
}

const currentMetadataInstance = computed(() =>
  instanceOptions.value.find(item => item.id === metadataInstanceId.value)
)

const metadataInstances = computed(() =>
  instanceOptions.value.filter(item => canUseDatabaseFeature(item, DATABASE_PERMISSION.VIEW, 'metadataEnabled'))
)

const currentQueryInstance = computed(() =>
  instanceOptions.value.find(item => item.id === queryInstanceId.value)
)

const metadataCatalog = useDatabaseCatalog(currentMetadataInstance)
const { databases: metadataDatabases, databaseName: metadataDatabaseName, loading: metadataDatabasesLoading } = metadataCatalog
const queryCatalog = useDatabaseCatalog(currentQueryInstance)
const { databases: queryDatabases, databaseName: queryDatabaseName, loading: queryDatabasesLoading } = queryCatalog
const currentQueryPermissionInstance = computed(() => currentQueryInstance.value?.dbType === 'postgresql' ? { ...currentQueryInstance.value, permissions: queryDatabases.value.find(db => db.databaseName === queryDatabaseName.value)?.permissions || 0 } : currentQueryInstance.value)
const currentMetadataPermissionInstance = computed(() => currentMetadataInstance.value?.dbType === 'postgresql' ? { ...currentMetadataInstance.value, permissions: metadataDatabases.value.find(db => db.databaseName === metadataDatabaseName.value)?.permissions || 0 } : currentMetadataInstance.value)
const canBrowseMetadataDatabase = computed(() => canUseDatabaseFeature(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.VIEW, 'metadataEnabled') && (currentMetadataInstance.value?.dbType !== 'postgresql' || !!selectedMetadataDatabase.value?.allowsConnections && !!selectedMetadataDatabase.value?.hasConnectPrivilege))

const queryTabSwitching = ref(false)
const queryTargetBusy = computed(() => queryTabSwitching.value || queryFormatting.value || queryRunning.value || queryExplaining.value || queryExporting.value || queryWriteChecking.value || queryWritePreparing.value || queryWriteSubmitting.value || queryDDLChecking.value || queryDDLPreparing.value || queryDDLSubmitting.value)
let queryContextVersion = 0
const selectedMetadataDatabase = computed(() => metadataDatabases.value.find(item => item.databaseName === metadataDatabaseName.value))

const queryInstances = computed(() =>
  instanceOptions.value.filter(item => canUseDatabaseFeature(item, DATABASE_PERMISSION.QUERY, 'queryEnabled'))
)

const isRedisMetadataInstance = computed(() =>
  currentMetadataInstance.value?.dbType === 'redis'
)

const relationSummary = computed(() => tableRelationGraph.value?.summary)

const incomingTableRelations = computed(() =>
  tableRelations.value.filter(item => item.direction === 'incoming')
)

const outgoingTableRelations = computed(() =>
  tableRelations.value.filter(item => item.direction === 'outgoing')
)

const isRedisQueryInstance = computed(() =>
  currentQueryInstance.value?.dbType === 'redis'
)

const canWriteCurrentQueryInstance = computed(() =>
  ['mysql', 'mariadb', 'postgresql'].includes(currentQueryInstance.value?.dbType || '') &&
  hasDatabasePermission(currentQueryPermissionInstance.value, DATABASE_PERMISSION.WRITE)
)

const canDDLCurrentQueryInstance = computed(() =>
  ['mysql', 'mariadb', 'postgresql'].includes(currentQueryInstance.value?.dbType || '') &&
  uiPermissions.value.queryDDL === true &&
  hasDatabasePermission(currentQueryPermissionInstance.value, DATABASE_PERMISSION.DDL)
)

const canUseQueryUnlimitedRows = computed(() =>
  !isRedisQueryInstance.value &&
  canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled') &&
  hasDatabasePermission(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY_UNLIMITED)
)

const canUseWriteExplainCurrentQueryInstance = computed(() =>
  !isRedisQueryInstance.value &&
  uiPermissions.value.queryWriteExplain === true &&
  canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled') &&
  hasDatabasePermission(currentQueryPermissionInstance.value, DATABASE_PERMISSION.WRITE_EXPLAIN)
)

const canPreviewContextTable = computed(() =>
  !!tableContextMenu.row &&
  !isRedisMetadataInstance.value &&
  canUseDatabaseFeature(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled')
)

const canUseContextTableUnlimited = computed(() =>
  canPreviewContextTable.value &&
  hasDatabasePermission(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.QUERY_UNLIMITED)
)

const queryConsoleAlert = computed(() =>
  isRedisQueryInstance.value
    ? '命令控制台支持 Redis 白名单只读命令。当前支持 GET / MGET / HGET / HGETALL / LRANGE / SMEMBERS / ZRANGE / XRANGE / SCAN / INFO / DBSIZE / MEMORY USAGE / CLUSTER INFO|NODES|SLOTS，所有动作都会写入统一审计。'
    : 'SQL 控制台支持只读查询、执行计划、受控 DML 和独立 DDL 结构变更。只读链路仅允许 SELECT / SHOW / DESC / DESCRIBE / EXPLAIN / WITH；DML 仅支持 INSERT / UPDATE / DELETE；DDL 由独立开关和权限控制，所有动作都会写入统一审计。'
)

const querySchemaPlaceholder = computed(() =>
  isRedisQueryInstance.value ? '逻辑 DB' : '默认库 / Schema'
)

const queryEditorPlaceholder = computed(() =>
  isRedisQueryInstance.value
    ? '请输入 Redis 只读命令，例如：SCAN 0 MATCH user:* COUNT 50 或 GET app:config'
    : '请输入 SQL。只读查询可直接执行；写操作请先做预检查，再走受控确认执行。'
)

const queryConsoleModeLabel = computed(() => {
  if (isRedisQueryInstance.value) return 'Redis 只读'
  if (queryConsoleMode.value === 'write') return '受控写入'
  if (queryConsoleMode.value === 'ddl') return 'DDL 变更'
  return '只读查询'
})

const queryConsoleModeTagType = computed(() => {
  if (isRedisQueryInstance.value) return 'primary'
  if (queryConsoleMode.value === 'write') return 'warning'
  if (queryConsoleMode.value === 'ddl') return 'danger'
  return 'primary'
})

const isProductionQueryInstance = computed(() =>
  currentQueryInstance.value?.environment === 'prod'
)

const currentDiagnosisInstance = computed(() =>
  instanceOptions.value.find(item => item.id === diagnosisInstanceId.value)
)

const diagnosisCatalog = useDatabaseCatalog(currentDiagnosisInstance)
const { databases: diagnosisDatabases, databaseName: diagnosisDatabaseName, loading: diagnosisDatabasesLoading } = diagnosisCatalog
const currentCapacityPermissionInstance = computed(() => currentDiagnosisInstance.value?.dbType === 'postgresql' ? { ...currentDiagnosisInstance.value, permissions: diagnosisDatabases.value.find(db => db.databaseName === diagnosisDatabaseName.value)?.permissions || 0 } : currentDiagnosisInstance.value)

const diagnosisInstances = computed(() =>
  instanceOptions.value.filter(item => hasDatabasePermission(item, DATABASE_PERMISSION.DIAGNOSIS))
)

const isRedisDiagnosisInstance = computed(() =>
  currentDiagnosisInstance.value?.dbType === 'redis'
)
const performanceEngine = computed(() => {
  const type = currentDiagnosisInstance.value?.dbType
  return supportsInstancePerformance(type) ? type : undefined
})
const isPerformanceDiagnosis = computed(() => performanceEngine.value !== undefined)
const selectedDiagnosisDatabase = computed(() => diagnosisDatabases.value.find(row =>
  row.databaseName === diagnosisDatabaseName.value && row.allowsConnections && row.hasConnectPrivilege
  && (row.permissions & DATABASE_PERMISSION.DIAGNOSIS) !== 0
))
const isPerformanceOverview = computed(() => isPerformanceDiagnosis.value && instanceDiagnosisPanel.value === 'overview')
const isPostgreSQLInventory = computed(() => performanceEngine.value === 'postgresql' && instanceDiagnosisPanel.value === 'inventory')
const isReplicationPanel = computed(() => instanceDiagnosisPanel.value === 'replication')
const canViewReplication = computed(() => uiPermissions.value.replicaView === true && hasDatabasePermission(currentDiagnosisInstance.value, DATABASE_PERMISSION.TOPOLOGY) && ['mysql', 'postgresql'].includes(currentDiagnosisInstance.value?.dbType))
const showDiagnosisSessions = computed(() => !isPerformanceDiagnosis.value || instanceDiagnosisPanel.value === 'sessions')
const showDiagnosisSlow = computed(() => !isPerformanceDiagnosis.value || instanceDiagnosisPanel.value === 'slow')
const showDiagnosisCapacity = computed(() => uiPermissions.value.capacityView === true && (!isPerformanceDiagnosis.value || instanceDiagnosisPanel.value === 'capacity'))

const instancePerformanceActions = computed(() => {
  const instance = currentDiagnosisInstance.value
  const options: { tab: DatabaseWorkbenchTab; label: string; permission: number; capability?: DatabaseCapabilityKey }[] = [
    { tab: 'schemas', label: '结构浏览', permission: DATABASE_PERMISSION.VIEW, capability: 'metadataEnabled' },
    { tab: 'query', label: 'SQL 控制台', permission: DATABASE_PERMISSION.QUERY, capability: 'queryEnabled' },
    { tab: 'audit', label: '查看本实例审计', permission: DATABASE_PERMISSION.VIEW }
  ]
  return options.filter(action => hasDatabaseTabPermission(action.tab) && canUseDatabaseFeature(instance, action.permission, action.capability))
})

const capacityTrendPoints = computed(() =>
  [...(capacityTrend.value?.points || [])].sort((left, right) => left.collectedAt.localeCompare(right.collectedAt))
)

let capacityChart: echarts.ECharts | null = null
let diagnosisRequestSeq = 0
let capacityTrendRequestSeq = 0

const topologyInstances = computed(() =>
  instanceOptions.value.filter(item => canUseDatabaseFeature(item, DATABASE_PERMISSION.TOPOLOGY, 'topologyEnabled'))
)

const replicationInstances = computed(() =>
  instanceOptions.value.filter(item => ['mysql', 'mariadb', 'postgresql'].includes(item.dbType) && hasDatabasePermission(item, DATABASE_PERMISSION.TOPOLOGY))
)

const formatJSONText = (raw: string) => {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

const defaultDatabaseLabel = computed(() => {
  if (form.dbType === 'postgresql') return '初始数据库'
  switch (form.dbType) {
    case 'oracle':
      return '服务名'
    case 'mongodb':
      return '认证库'
    case 'elasticsearch':
    case 'opensearch':
      return '集群名'
    default:
      return '默认库'
  }
})

const defaultDatabasePlaceholder = computed(() => {
  switch (form.dbType) {
    case 'mysql':
    case 'mariadb':
      return '可选，如 opshub'
    case 'postgresql':
      return '如 postgres'
    case 'sqlserver':
      return '如 master / appdb'
    case 'clickhouse':
      return '如 default'
    case 'oracle':
      return '如 XEPDB1'
    case 'tidb':
      return '可选，如 test'
    case 'oceanbase':
      return 'MySQL 模式租户下的库名'
    case 'opengauss':
      return '如 postgres'
    case 'kingbase':
      return '如 test'
    case 'dameng':
      return '可选，后续专用驱动接入'
    case 'mongodb':
      return '如 admin'
    case 'elasticsearch':
    case 'opensearch':
      return '可选，用于标记集群'
    default:
      return '可选'
  }
})

const connectionParamsPlaceholder = computed(() => {
  switch (form.dbType) {
    case 'sqlserver':
      return '{"encrypt":"true","trustServerCertificate":"true","applicationIntent":"ReadOnly"}'
    case 'clickhouse':
      return '{"protocol":"native","readTimeoutSeconds":10}'
    case 'oracle':
      return '{"serviceName":"XEPDB1"} 或 {"sid":"XE"}'
    case 'redis':
      return '{"db":0,"insecureSkipVerify":false} 或 {"masterName":"mymaster","sentinelAddrs":["10.0.0.1:26379","10.0.0.2:26379"]}'
    case 'mongodb':
      return '{"authSource":"admin","replicaSet":"rs0","insecureSkipVerify":false}'
    case 'elasticsearch':
    case 'opensearch':
      return '{"scheme":"https","insecureSkipVerify":false} 或 {"url":"https://search.example.com:9200"}'
    case 'tidb':
    case 'oceanbase':
      return '兼容 MySQL 协议，可选 JSON 格式'
    case 'opengauss':
    case 'kingbase':
      return '兼容 PostgreSQL 协议，可选 JSON 格式'
    default:
      return '可选，JSON 格式'
  }
})

const connectionParamsTip = computed(() => {
  switch (form.dbType) {
    case 'sqlserver':
      return 'SQL Server 可填写 encrypt、trustServerCertificate、applicationIntent、appName。'
    case 'clickhouse':
      return 'ClickHouse 可填写 protocol=http/native、readTimeoutSeconds、insecureSkipVerify。'
    case 'oracle':
      return 'Oracle 建议填写 serviceName；如果走 SID，可填 sid，也可追加 server=DEDICATED。'
    case 'redis':
      return 'Redis 可填写 db、masterName、sentinelAddrs；TLS 场景可填写 insecureSkipVerify。Cluster 拓扑会读取 CLUSTER NODES / SLOTS，Sentinel 拓扑会读取 SENTINEL masters / replicas / sentinels。'
    case 'mongodb':
      return 'MongoDB 可填写 authSource、replicaSet；拓扑会优先读取 replSetGetStatus。'
    case 'elasticsearch':
    case 'opensearch':
      return '搜索集群可填写 scheme 或完整 url；拓扑会读取 cluster health、cat nodes 和 cat shards。'
    case 'tidb':
    case 'oceanbase':
      return '当前按 MySQL 兼容协议接入，差异项后续批次补齐。'
    case 'opengauss':
    case 'kingbase':
      return '当前按 PostgreSQL 兼容协议接入，差异项后续批次补齐。'
    case 'dameng':
      return '达梦本批先完成实例纳管和类型注册，连接与元数据待专用驱动接入。'
    default:
      return '连接参数为可选 JSON，未填写时使用系统默认连接策略。'
  }
})

const credentialFieldTip = computed(() => {
  if (form.dbType === 'redis') {
    return 'Redis 复用资产凭据模块；支持密码认证、只填密码，以及空用户名空密码的无认证凭据。'
  }
  if (['mongodb', 'elasticsearch', 'opensearch'].includes(form.dbType)) {
    return '该类型复用资产凭据模块；如果实例未开启认证，可选择空用户名空密码的无认证凭据。'
  }
  return '一期复用资产凭据模块，数据库密码使用凭据中的用户名和密码。'
})


const loadSupportedTypes = async () => {
  supportedTypes.value = await getDatabaseSupportedTypes()
}

const loadCredentials = async () => {
  credentials.value = await getCredentials()
  credentialsLoaded.value = true
}

const loadUIPermissions = async () => {
  try {
    const res: any = await getDatabaseUIPermissions()
    uiPermissions.value = res || {}
    uiPermissionsFailed.value = false
  } catch (error: any) {
    uiPermissions.value = {}
    uiPermissionsFailed.value = true
    ElMessage.warning('加载数据库页面权限失败')
  } finally {
    uiPermissionsLoaded.value = true
    await applyDatabaseRouteFromURL({ normalizeURL: true, warnUnauthorized: true })
  }
}

const applyDatabaseWriteConfig = (res: Partial<SystemDatabaseConfig> | undefined) => {
  if (!res) return
  databaseConfig.writeEnabled = !!res.writeEnabled
  databaseConfig.writeExplainEnabled = !!res.writeExplainEnabled
  databaseConfig.ddlEnabled = !!res.ddlEnabled
  databaseConfig.ddlHighRiskRequiresConfirm = res.ddlHighRiskRequiresConfirm !== false
  databaseConfig.ddlReasonRequired = res.ddlReasonRequired !== false
  databaseConfig.ddlRequireBackupHint = res.ddlRequireBackupHint !== false
  databaseConfig.highRiskRequiresConfirm = res.highRiskRequiresConfirm !== false
  databaseConfig.operationReasonRequired = res.operationReasonRequired !== false
  databaseConfig.maxAffectedRows = res.maxAffectedRows || 1000
  databaseConfig.defaultBackupRetentionDays = res.defaultBackupRetentionDays || 7
  databaseConfig.backupStoragePath = res.backupStoragePath || './data/database-backups'
  databaseConfig.instancePermissionMode = normalizeDatabasePermissionMode(res.instancePermissionMode)
  databaseConfig.replicationCheckCleanupEnabled = res.replicationCheckCleanupEnabled === true
  databaseConfig.replicationCheckRoutineRetentionDays = res.replicationCheckRoutineRetentionDays || 3
  databaseConfig.replicationCheckCleanupBatchSize = res.replicationCheckCleanupBatchSize || 500
  databaseConfig.replicationCheckCleanupMaxBatches = res.replicationCheckCleanupMaxBatches || 20
}

const loadDatabaseWriteConfig = async () => {
  databaseWriteConfigLoading.value = true
  try {
    const res = await getDatabaseRuntimePolicy()
    applyDatabaseWriteConfig(res)
  } catch {
    ElMessage.warning('加载数据库写操作配置失败')
  } finally {
    databaseWriteConfigLoading.value = false
  }
}

const saveDatabasePolicyChange = async (
  change: Partial<Pick<SystemDatabaseConfig, 'writeEnabled' | 'writeExplainEnabled' | 'ddlEnabled'>>
) => {
  const saved: SystemDatabaseConfig = await getSystemDatabaseConfig()
  await saveSystemDatabaseConfig({ ...saved, ...change })
}

const handleBeforeDatabaseWriteToggle = async () => {
  if (!canManageDatabaseConfig.value) {
    ElMessage.warning('无权切换数据库写操作总开关')
    return false
  }
  if (databaseWriteConfigSaving.value) {
    return false
  }
  const nextEnabled = !databaseConfig.writeEnabled
  if (nextEnabled) {
    try {
      await ElMessageBox.confirm(
        '开启后，拥有写入权限的用户可通过预检查和受控确认执行数据库写操作。确认开启？',
        '开启数据库写操作总开关',
        {
          type: 'warning',
          confirmButtonText: '开启',
          cancelButtonText: '取消'
        }
      )
    } catch {
      return false
    }
  }
  databaseWriteConfigSaving.value = true
  try {
    await saveDatabasePolicyChange({ writeEnabled: nextEnabled })
    clearWriteConsoleState()
    ElMessage.success(nextEnabled ? '数据库写操作总开关已开启' : '数据库写操作总开关已关闭')
    return true
  } catch {
    return false
  } finally {
    databaseWriteConfigSaving.value = false
  }
}

const handleBeforeDatabaseWriteExplainToggle = async () => {
  if (!canManageDatabaseConfig.value) {
    ElMessage.warning('无权切换写 SQL 执行计划开关')
    return false
  }
  if (databaseWriteConfigSaving.value) {
    return false
  }
  const nextEnabled = !databaseConfig.writeExplainEnabled
  if (nextEnabled) {
    try {
      await ElMessageBox.confirm(
        '开启后，拥有写 SQL 计划权限的用户可以对 INSERT / UPDATE / DELETE 等语句查看 EXPLAIN。确认开启？',
        '开启写 SQL 执行计划',
        {
          type: 'warning',
          confirmButtonText: '开启',
          cancelButtonText: '取消'
        }
      )
    } catch {
      return false
    }
  }
  databaseWriteConfigSaving.value = true
  try {
    await saveDatabasePolicyChange({ writeExplainEnabled: nextEnabled })
    clearWriteConsoleState()
    ElMessage.success(nextEnabled ? '写 SQL 执行计划已开启' : '写 SQL 执行计划已关闭')
    return true
  } catch {
    return false
  } finally {
    databaseWriteConfigSaving.value = false
  }
}

const handleBeforeDatabaseDDLToggle = async () => {
  if (!canManageDatabaseConfig.value) {
    ElMessage.warning('无权切换 DDL 结构变更开关')
    return false
  }
  if (databaseWriteConfigSaving.value) {
    return false
  }
  const nextEnabled = !databaseConfig.ddlEnabled
  if (nextEnabled) {
    try {
      await ElMessageBox.confirm(
        '开启后，拥有 DDL 实例权限的用户可执行受控 CREATE TABLE / CREATE INDEX。确认开启？',
        '开启 DDL 结构变更',
        {
          type: 'warning',
          confirmButtonText: '开启',
          cancelButtonText: '取消'
        }
      )
    } catch {
      return false
    }
  }
  databaseWriteConfigSaving.value = true
  try {
    await saveDatabasePolicyChange({ ddlEnabled: nextEnabled })
    clearWriteConsoleState()
    ElMessage.success(nextEnabled ? 'DDL 结构变更开关已开启' : 'DDL 结构变更开关已关闭')
    return true
  } catch {
    return false
  } finally {
    databaseWriteConfigSaving.value = false
  }
}

const loadRoles = async () => {
  const res: any = await getAllRoles()
  roleOptions.value = (res || []).map((item: any) => ({
    ...item,
    id: item.id || item.ID,
    name: item.name || item.Name,
    code: item.code || item.Code
  }))
  rolesLoaded.value = true
}

const loadInstances = async () => {
  loading.value = true
  try {
    const res: any = await listDatabaseInstances(query)
    instances.value = res.list || []
    total.value = res.total || 0
    if (res.page) query.page = res.page
    if (res.pageSize) query.pageSize = res.pageSize
  } finally {
    loading.value = false
  }
}

const pruneSelectedInstanceRefs = () => {
  if (metadataInstanceId.value && !metadataInstances.value.some(item => item.id === metadataInstanceId.value)) {
    metadataInstanceId.value = undefined
    resetMetadataSelection()
  }
  if (queryInstanceId.value && !queryInstances.value.some(item => item.id === queryInstanceId.value)) {
    queryInstanceId.value = undefined
    querySchemaName.value = ''
    querySchemas.value = []
    queryUnlimitedRows.value = false
    clearQueryConsoleState()
  }
  if (queryUnlimitedRows.value && !canUseQueryUnlimitedRows.value) {
    queryUnlimitedRows.value = false
  }
  if (diagnosisInstanceId.value && !diagnosisInstances.value.some(item => item.id === diagnosisInstanceId.value)) {
    resetDiagnosisState()
  }
  if (topologyInstanceId.value && !topologyInstances.value.some(item => item.id === topologyInstanceId.value)) {
    topologyInstanceId.value = undefined
    topologyResult.value = undefined
  }

}

const loadInstanceOptions = async () => {
  const pageSize = 100
  const options: any[] = []
  let page = 1
  let totalCount = 0

  while (page <= 100) {
    const res: any = await listDatabaseInstances({ page, pageSize })
    const list = Array.isArray(res?.list) ? res.list : []
    options.push(...list)
    totalCount = Number(res?.total || options.length)
    if (list.length === 0 || options.length >= totalCount) {
      break
    }
    page += 1
  }

  const seen = new Set<number>()
  instanceOptions.value = options.filter(item => {
    const id = Number(item?.id || 0)
    if (!id || seen.has(id)) return false
    seen.add(id)
    return true
  })
  instanceOptionsLoaded.value = true
  pruneSelectedInstanceRefs()
}

const ensureCredentialsLoaded = async () => {
  if (credentialsLoaded.value) return
  if (!credentialsLoadPromise) {
    credentialsLoadPromise = loadCredentials().finally(() => {
      credentialsLoadPromise = null
    })
  }
  await credentialsLoadPromise
}

const ensureRolesLoaded = async () => {
  if (rolesLoaded.value) return
  if (!rolesLoadPromise) {
    rolesLoadPromise = loadRoles().finally(() => {
      rolesLoadPromise = null
    })
  }
  await rolesLoadPromise
}

const ensureInstanceOptionsLoaded = async () => {
  if (instanceOptionsLoaded.value) return
  if (!instanceOptionsLoadPromise) {
    instanceOptionsLoadPromise = loadInstanceOptions().finally(() => {
      instanceOptionsLoadPromise = null
    })
  }
  await instanceOptionsLoadPromise
}

const scheduleDatabaseWarmup = () => {
  if (databaseWarmupTimer !== undefined) return
  databaseWarmupTimer = window.setTimeout(() => {
    databaseWarmupTimer = undefined
    void Promise.allSettled([
      ensureCredentialsLoaded(),
      ...(canManageInstancePermissions.value ? [ensureRolesLoaded()] : []),
      ensureInstanceOptionsLoaded()
    ])
  }, 800)
}

const ensureMetadataInstance = async () => {
  if (!metadataInstanceId.value && metadataInstances.value.length > 0) {
    metadataInstanceId.value = metadataInstances.value[0].id
  }
  if (metadataInstanceId.value) {
    await loadSchemas()
  }
}

const resetMetadataSelection = () => {
  tableRelations.value = []
  tableRelationGraph.value = undefined
  selectedSchema.value = ''
  selectedTable.value = undefined
}

const loadSchemas = async () => {
  if (!metadataInstanceId.value) { resetMetadataSelection(); return }
  await metadataCatalog.ensure()
  await nextTick()
}

let metadataRelationsVersion = 0
const metadataRelationsError = ref('')
const loadTableDetails = async (table: any) => {
  if (!metadataInstanceId.value || !table?.tableName || metadataBrowseMode.value === 'live' && currentMetadataInstance.value?.dbType === 'postgresql') return
  const version = ++metadataRelationsVersion, instanceId = metadataInstanceId.value, databaseName = metadataDatabaseName.value
  detailsLoading.value = true
  metadataRelationsError.value = ''
  try {
    const result = await listDatabaseTableRelations(instanceId, {
      databaseName: databaseName || undefined, schemaName: table.schemaName, tableName: table.tableName,
      direction: 'all', source: relationSourceFilter.value, includeInferred: includeInferredRelations.value
    })
    if (version !== metadataRelationsVersion || instanceId !== metadataInstanceId.value || databaseName !== metadataDatabaseName.value || table.tableName !== selectedTable.value?.tableName || table.schemaName !== selectedTable.value?.schemaName) return
    tableRelationGraph.value = result as DatabaseTableRelationGraphResult
    tableRelations.value = tableRelationGraph.value?.relations || []
  } catch (error: any) {
    if (version === metadataRelationsVersion) metadataRelationsError.value = error?.message || '表关系加载失败，请重试'
  } finally {
    if (version === metadataRelationsVersion) detailsLoading.value = false
  }
}

const ensureQueryInstance = async () => {
  if (!queryInstanceId.value && queryInstances.value.length > 0) {
    queryInstanceId.value = queryInstances.value[0].id
  }
  if (queryUnlimitedRows.value && !canUseQueryUnlimitedRows.value) {
    queryUnlimitedRows.value = false
  }
  if (queryInstanceId.value) {
    await loadQuerySchemas()
    await loadQueryHistory()
  }
}

const loadQuerySchemas = async () => {
  if (!queryInstanceId.value) {
    querySchemas.value = []
    querySchemaName.value = ''
    return
  }
  const instanceId = queryInstanceId.value
  await queryCatalog.ensure()
  if (instanceId !== queryInstanceId.value) return
  if (currentQueryInstance.value?.dbType === 'postgresql' && !queryDatabaseName.value) { querySchemas.value = []; return }
  const databaseName = queryDatabaseName.value
  const rows = await listDatabaseSchemas(instanceId, databaseName || undefined)
  if (instanceId !== queryInstanceId.value || databaseName !== queryDatabaseName.value) return
  querySchemas.value = rows
  const schemaNames = querySchemas.value.map(item => item.schemaName)
  if (!querySchemaName.value || !schemaNames.includes(querySchemaName.value)) {
    querySchemaName.value = defaultQuerySchemaName()
  }
}

const resetWriteConfirmForm = () => {
  writeConfirmForm.reason = ''
  writeConfirmForm.confirmed = false
}

const resetDDLConfirmForm = () => {
  ddlConfirmForm.reason = ''
  ddlConfirmForm.confirmed = false
}

const clearReadOnlyConsoleState = () => {
  queryResult.value = undefined
  explainResult.value = undefined
}

const clearWriteConsoleState = () => {
  writeCheckResult.value = undefined
  ddlCheckResult.value = undefined
  writeResult.value = undefined
  writeConfirmVisible.value = false
  ddlConfirmVisible.value = false
  resetWriteConfirmForm()
  resetDDLConfirmForm()
}

const clearQueryConsoleState = () => {
  clearReadOnlyConsoleState()
  clearWriteConsoleState()
  queryResultTab.value = 'result'
}

const captureEditor = () => ({
  instanceId: queryInstanceId.value, databaseName: queryDatabaseName.value, schemaName: querySchemaName.value,
  sql: querySQL.value, mode: queryConsoleMode.value, result: queryResult.value, explain: explainResult.value,
  writeResult: writeResult.value, resultTab: queryResultTab.value, limit: queryLimit.value,
  timeout: queryTimeoutSeconds.value, unlimited: queryUnlimitedRows.value
})
const editorController = useQueryTabs({
  capture: captureEditor,
  busy: () => queryTargetBusy.value,
  blank: () => ({ ...captureEditor(), sql: '', mode: 'read' as QueryConsoleMode, result: undefined, explain: undefined, writeResult: undefined, resultTab: 'result' as QueryResultTab, unlimited: false }),
  restore: async (state) => {
    queryTabSwitching.value = true
    try {
      clearQueryConsoleState(); queryContextVersion++
      queryInstanceId.value = state.instanceId
      queryDatabaseName.value = state.databaseName
      querySchemaName.value = state.schemaName
      querySQL.value = state.sql
      queryConsoleMode.value = state.mode
      queryLimit.value = state.limit; queryTimeoutSeconds.value = state.timeout; queryUnlimitedRows.value = state.unlimited
      await loadQuerySchemas().catch(() => { querySchemas.value = []; queryDatabaseName.value = ''; ElMessage.warning('标签目标暂不可用，请重新选择数据库') })
      // Unknown/removed targets stay unselected; stored results never imply a new execution.
      if (queryDatabaseName.value === state.databaseName) querySchemaName.value = state.schemaName
      if (queryDatabaseName.value === state.databaseName) { queryResult.value = state.result; explainResult.value = state.explain; writeResult.value = state.writeResult }
      queryResultTab.value = state.resultTab
    } finally { queryTabSwitching.value = false }
  }
})
const { tabs: editorTabs, active: activeEditorTab, select: selectEditorTab, add: addEditorTab } = editorController
const closeEditorTab = async (id: string) => {
  if (queryTargetBusy.value) return
  const tab = editorTabs.value.find(item => item.id === id)
  const sql = id === activeEditorTab.value ? querySQL.value : tab?.state?.sql
  if (sql?.trim()) {
    try { await ElMessageBox.confirm('关闭后会丢弃此标签的 SQL 和结果，确定关闭？', '关闭查询标签', { type: 'warning' }) } catch { return }
  }
  await editorController.close(id)
}

const resetDiagnosisState = () => {
  diagnosisMetrics.value = undefined
  diagnosisSessions.value = []
  diagnosisSessionsAt.value = ''
  diagnosisSlowQueries.value = []
  diagnosisSlowAt.value = ''
  diagnosisSlowMessage.value = ''
  capacityTrend.value = undefined
  capacityTrendRequestSeq++
  capacityLoading.value = false
  diagnosisDatabaseMessage.value = ''
  Object.assign(diagnosisSectionErrors, { sessions: false, slow: false, capacity: false })
}

const ensureDiagnosisInstance = async () => {
  if (!diagnosisInstanceId.value && diagnosisInstances.value.length > 0) {
    diagnosisInstanceId.value = diagnosisInstances.value[0].id
  }
  if (diagnosisInstanceId.value) {
    await loadDiagnosisData()
  }
}

const loadDiagnosisData = async () => {
  const instanceId = diagnosisInstanceId.value
  const requestSeq = ++diagnosisRequestSeq
  if (!instanceId || !currentDiagnosisInstance.value || isPerformanceOverview.value || isPostgreSQLInventory.value || isReplicationPanel.value) {
    resetDiagnosisState()
    diagnosisLoading.value = false
    return
  }
  diagnosisLoading.value = true
  diagnosisDatabaseMessage.value = ''
  try {
    let databaseName: string | undefined
    if (performanceEngine.value === 'postgresql') {
      try {
        await diagnosisCatalog.ensure()
      } catch {
        if (requestSeq === diagnosisRequestSeq && diagnosisInstanceId.value === instanceId) {
          diagnosisDatabaseMessage.value = '数据库列表读取失败，请重新刷新诊断'
        }
        return
      }
      if (requestSeq !== diagnosisRequestSeq || diagnosisInstanceId.value !== instanceId) return
      databaseName = selectedDiagnosisDatabase.value?.databaseName
      if (!databaseName) {
        diagnosisDatabaseMessage.value = '请选择有诊断权限的数据库'
        return
      }
    }
    const results = await Promise.allSettled([
      isPerformanceDiagnosis.value ? Promise.resolve(undefined) : getDatabaseDiagnosisMetrics(instanceId),
      showDiagnosisSessions.value ? listDatabaseDiagnosisSessions(instanceId, { limit: diagnosisQuery.sessionLimit, databaseName }) : Promise.resolve(undefined),
      showDiagnosisSlow.value ? listDatabaseSlowQueries(instanceId, { limit: diagnosisQuery.slowLimit, databaseName }) : Promise.resolve(undefined),
      showDiagnosisCapacity.value ? loadCapacityTrend(instanceId) : Promise.resolve()
    ])
    if (requestSeq !== diagnosisRequestSeq || instanceId !== diagnosisInstanceId.value) return
    const [metrics, sessions, slow] = results
    if (metrics.status === 'fulfilled') diagnosisMetrics.value = metrics.value
    if (sessions.status === 'fulfilled') {
      diagnosisSessions.value = (sessions.value as any)?.items || []
      diagnosisSessionsAt.value = (sessions.value as any)?.collectedAt || ''
    }
    if (slow.status === 'fulfilled') {
      diagnosisSlowQueries.value = (slow.value as any)?.items || []
      diagnosisSlowAt.value = (slow.value as any)?.collectedAt || ''
      diagnosisSlowMessage.value = (slow.value as any)?.message || ''
    }
    diagnosisSectionErrors.sessions = sessions.status === 'rejected'
    diagnosisSectionErrors.slow = slow.status === 'rejected'
    if (sessions.status === 'rejected' && isPerformanceDiagnosis.value) diagnosisSessions.value = []
    if (slow.status === 'rejected' && isPerformanceDiagnosis.value) diagnosisSlowQueries.value = []
  } finally { if (requestSeq === diagnosisRequestSeq) diagnosisLoading.value = false }
}

const loadCapacityTrend = async (instanceId = diagnosisInstanceId.value) => {
  if (!instanceId) {
    capacityTrend.value = undefined
    capacityLoading.value = false
    return
  }
  await diagnosisCatalog.ensure()
  if (instanceId !== diagnosisInstanceId.value || !showDiagnosisCapacity.value) return
  const databaseName = diagnosisDatabaseName.value
  if (performanceEngine.value === 'postgresql' && !selectedDiagnosisDatabase.value) {
    capacityTrend.value = undefined
    return
  }
  const range = capacityRange.value
  const requestSeq = ++capacityTrendRequestSeq
  capacityTrend.value = undefined
  capacityLoading.value = true
  diagnosisSectionErrors.capacity = false
  try {
    const result = await getDatabaseCapacityTrend(instanceId, {
      range,
      topLimit: 10,
      databaseName: databaseName || undefined
    }) as DatabaseCapacityTrendResult
    if (
      requestSeq !== capacityTrendRequestSeq ||
      diagnosisInstanceId.value !== instanceId ||
      capacityRange.value !== range || diagnosisDatabaseName.value !== databaseName
    ) {
      return
    }
    capacityTrend.value = result
    await renderCapacityChart()
  } catch (error) {
    if (requestSeq === capacityTrendRequestSeq && diagnosisInstanceId.value === instanceId) {
      diagnosisSectionErrors.capacity = true
    }
    if (!isPerformanceDiagnosis.value) throw error
  } finally {
    if (requestSeq === capacityTrendRequestSeq) {
      capacityLoading.value = false
    }
  }
}

const handleCollectCapacity = async () => {
  const instanceId = diagnosisInstanceId.value
  if (!instanceId) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  const instanceName = currentDiagnosisInstance.value?.name || `#${instanceId}`
  capacityCollecting.value = true
  try {
    const databaseName = diagnosisDatabaseName.value
    if (currentDiagnosisInstance.value?.dbType === 'postgresql' && !databaseName) { ElMessage.warning('请选择统计数据库'); return }
    const res = await collectDatabaseCapacitySnapshot(instanceId, databaseName || undefined) as DatabaseCapacityCollectResult
    ElMessage.success(`${res.instanceName || instanceName} ${res.message || `容量快照已采集：${res.snapshotsCount || 0} 条`}${res.statisticsNote ? `；${res.statisticsNote}` : ''}`)
    if (diagnosisInstanceId.value === instanceId && databaseName === diagnosisDatabaseName.value) {
      await loadCapacityTrend()
    }
  } finally {
    capacityCollecting.value = false
  }
}

const ensureTopologyInstance = async () => {
  if (!topologyInstanceId.value && topologyInstances.value.length > 0) {
    topologyInstanceId.value = topologyInstances.value[0].id
  }
  if (topologyInstanceId.value) {
    await loadTopology()
  }
}

const loadTopology = async () => {
  if (!topologyInstanceId.value) {
    topologyResult.value = undefined
    return
  }
  topologyLoading.value = true
  try {
    const result = await getDatabaseTopology(topologyInstanceId.value) as DatabaseTopologyResult
    topologyResult.value = result
    const staleIds = topologyStaleInstanceIds(result)
    if (staleIds.length > 0 && uiPermissions.value.replicaCheck) {
      topologyAutoRefreshing.value = true
      try {
        const batch = await checkDatabaseReplicationBatch({
          instanceIds: staleIds,
          onlyStale: true,
          staleSeconds: 300,
          includeRelated: true,
          maxConcurrency: 2,
          triggerSource: 'topology_auto_refresh'
        }) as DatabaseReplicationCheckBatchResult
        if ((batch.success || 0) > 0 || (batch.failed || 0) > 0) {
          topologyResult.value = await getDatabaseTopology(topologyInstanceId.value) as DatabaseTopologyResult
        }
      } finally {
        topologyAutoRefreshing.value = false
      }
    }
  } finally {
    topologyLoading.value = false
  }
}

const topologyInstanceIdFromNodeId = (nodeId?: string) => {
  const match = String(nodeId || '').match(/^instance:(\d+)$/)
  return match ? Number(match[1]) : 0
}

const topologyNodeInstanceId = (node?: DatabaseTopologyNode) => {
  const metricId = Number(node?.metrics?.instance_id || 0)
  if (metricId > 0) return metricId
  return topologyInstanceIdFromNodeId(node?.id)
}

const topologyLinkInstanceId = (link?: DatabaseTopologyLink) => {
  const metricReplicaId = Number(link?.metrics?.replica_instance_id || 0)
  if (metricReplicaId > 0) return metricReplicaId
  return topologyInstanceIdFromNodeId(link?.target) || topologyInstanceIdFromNodeId(link?.source)
}

const topologyRelatedInstanceIds = () => {
  const ids = new Set<number>()
  ;(topologyResult.value?.nodes || []).forEach((node) => {
    const id = topologyNodeInstanceId(node)
    if (id > 0 && replicationInstances.value.some(item => item.id === id)) {
      ids.add(id)
    }
  })
  if (topologyInstanceId.value && replicationInstances.value.some(item => item.id === topologyInstanceId.value)) {
    ids.add(topologyInstanceId.value)
  }
  return [...ids]
}

const topologyStaleInstanceIds = (result?: DatabaseTopologyResult) => {
  const ids = new Set<number>()
  const addIfCollectable = (id: number) => {
    if (id > 0 && replicationInstances.value.some(item => item.id === id)) {
      ids.add(id)
    }
  }
  const isStale = (metrics?: Record<string, string>) => {
    const freshness = String(metrics?.check_freshness || '').toLowerCase()
    return freshness === 'stale' || freshness === 'unknown'
  }
  ;(result?.nodes || []).forEach((node) => {
    if (isStale(node.metrics)) {
      addIfCollectable(topologyNodeInstanceId(node))
    }
  })
  ;(result?.links || []).forEach((link) => {
    if (isStale(link.metrics)) {
      addIfCollectable(topologyLinkInstanceId(link))
    }
  })
  if (topologyInstanceId.value) {
    addIfCollectable(topologyInstanceId.value)
  }
  return [...ids]
}

const collectTopologyReplicationChecks = async (ids: number[]) => {
  if (!ids.length) {
    ElMessage.warning('当前拓扑没有可采集的 MySQL / MariaDB / PostgreSQL 实例')
    return
  }
  try {
    topologyCollectingId.value = ids.length === 1 ? ids[0] : 0
    const result = await checkDatabaseReplicationBatch({
      instanceIds: ids,
      onlyStale: false,
      includeRelated: true,
      maxConcurrency: 2
    }) as DatabaseReplicationCheckBatchResult
    await loadTopology()
    if ((result.failed || 0) > 0) {
      ElMessage.warning(`拓扑相关实例采集完成：成功 ${result.success || 0}，失败 ${result.failed || 0}`)
    } else {
      ElMessage.success(`拓扑相关实例采集完成：成功 ${result.success || 0}，跳过 ${result.skipped || 0}`)
    }
  } finally {
    topologyCollectingId.value = 0
  }
}

const handleCheckCurrentTopology = async () => {
  const id = topologyInstanceId.value || 0
  if (!id) {
    ElMessage.warning('请先选择拓扑实例')
    return
  }
  await collectTopologyReplicationChecks([id])
}

const handleCheckTopologyRelated = async () => {
  topologyCollectingAll.value = true
  try {
    await collectTopologyReplicationChecks(topologyRelatedInstanceIds())
  } finally {
    topologyCollectingAll.value = false
  }
}

const openTopologyNodeDetail = (row: DatabaseTopologyNode) => {
  selectedTopologyNode.value = row
  selectedTopologyLink.value = undefined
  topologyDetailVisible.value = true
}

const openTopologyLinkDetail = (row: DatabaseTopologyLink) => {
  selectedTopologyLink.value = row
  selectedTopologyNode.value = undefined
  topologyDetailVisible.value = true
}

const handleTopologyDetailCheck = async (instanceId: number) => {
  if (!instanceId) {
    ElMessage.warning('该拓扑对象未匹配到已纳管实例')
    return
  }
  await collectTopologyReplicationChecks([instanceId])
}

const handleTopologyDetailRaw = async (instanceId: number) => {
  if (!instanceId) {
    ElMessage.warning('该拓扑对象未匹配到已纳管实例')
    return
  }
  topologyDetailVisible.value = false
  await handleViewReplicationStatus(instanceId)
}

const handleDeleteTopologyReplicaRelation = async (relationId: number) => {
  if (!relationId) return
  await ElMessageBox.confirm(
    '确认解除这条复制关系记录？若数据库仍存在真实复制关系，后续状态采集可能重新识别并恢复该链路。',
    '解除复制关系',
    {
      type: 'warning',
      confirmButtonText: '解除',
      cancelButtonText: '取消'
    }
  )
  await deleteDatabaseReplicaRelation(relationId)
  topologyDetailVisible.value = false
  ElMessage.success('复制关系已解除')
  await loadTopology()
}

const handleTopologyFindingAction = (item: DatabaseTopologyFinding) => {
  const nodeId = item.nodeId || ''
  const link = item.linkId
    ? (topologyResult.value?.links || []).find(row => `${row.source}->${row.target}` === item.linkId)
    : undefined
  const node = nodeId
    ? (topologyResult.value?.nodes || []).find(row => row.id === nodeId)
    : undefined
  if (node) {
    openTopologyNodeDetail(node)
    return
  }
  if (link) {
    openTopologyLinkDetail(link)
    return
  }
  ElMessage.info(item.suggestion || '请在当前拓扑中查看相关节点和链路详情')
}

const handleViewReplicationStatus = async (instanceId?: number) => {
  if (!instanceId) return
  const detail = await getDatabaseReplicationStatus(instanceId) as DatabaseReplicationStatusResult
  const last = detail?.lastCheck
  replicationRawDialogTitle.value = `副本状态详情 - ${detail?.instance?.name || instanceId}`
  replicationRawDialogContent.value = last?.rawStatusJson ? formatJSONText(last.rawStatusJson) : JSON.stringify(detail, null, 2)
  if (last?.firstRawStatusJson && (last.repeatCount || 1) > 1) {
    const decodeStatus = (value: string) => { try { return JSON.parse(value) } catch { return value } }
    replicationRawDialogContent.value = JSON.stringify({
      firstCheckedAt: last.firstCheckedAt, checkedAt: last.checkedAt, repeatCount: last.repeatCount,
      firstStatus: decodeStatus(last.firstRawStatusJson), latestStatus: decodeStatus(last.rawStatusJson)
    }, null, 2)
  }
  replicationRawDialogVisible.value = true
}

const loadQueryAudits = async () => {
  auditLoading.value = true
  try {
    const res: any = await listDatabaseQueryAudits(auditQuery)
    queryAudits.value = res.list || []
    auditTotal.value = res.total || 0
    if (res.page) auditQuery.page = res.page
    if (res.pageSize) auditQuery.pageSize = res.pageSize
  } finally {
    auditLoading.value = false
  }
}

const copyText = async (value: string, label: string) => {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      ElMessage.success(`${label}已复制`)
      return
    } catch {
      // fall back to textarea copy below
    }
  }
  const textarea = document.createElement('textarea')
  textarea.value = value
  textarea.style.position = 'fixed'
  textarea.style.left = '-9999px'
  document.body.appendChild(textarea)
  textarea.select()
  document.execCommand('copy')
  document.body.removeChild(textarea)
  ElMessage.success(`${label}已复制`)
}

const loadQueryFavorites = () => {
  try {
    const raw = window.localStorage.getItem(queryFavoriteStorageKey)
    const parsed = raw ? JSON.parse(raw) : []
    queryFavorites.value = Array.isArray(parsed) ? parsed.slice(0, 20) : []
  } catch {
    queryFavorites.value = []
  }
}

const persistQueryFavorites = () => {
  try {
    window.localStorage.setItem(queryFavoriteStorageKey, JSON.stringify(queryFavorites.value.slice(0, 20)))
  } catch {
    ElMessage.warning('浏览器本地存储不可用，收藏未持久化')
  }
}

const buildQueryFavoriteTitle = (sqlText: string) => {
  const normalized = sqlText.replace(/\s+/g, ' ').trim()
  return normalized.length > 36 ? `${normalized.slice(0, 36)}...` : normalized
}

const addQueryFavorite = (sqlText: string, schemaName = querySchemaName.value, context = { instanceId: queryInstanceId.value, databaseName: queryDatabaseName.value }) => {
  const normalizedSQL = sqlText.trim()
  if (!normalizedSQL) {
    ElMessage.warning('请输入 SQL')
    return
  }
  const duplicatedIndex = queryFavorites.value.findIndex(item =>
    item.instanceId === context.instanceId &&
    item.databaseName === context.databaseName &&
    item.sqlText === normalizedSQL &&
    item.schemaName === (schemaName || '') &&
    item.dbType === (currentQueryInstance.value?.dbType || '')
  )
  const favorite: QuerySQLFavorite = {
    instanceId: context.instanceId,
    databaseName: context.databaseName,
    id: `${Date.now()}-${Math.random().toString(16).slice(2)}`,
    title: buildQueryFavoriteTitle(normalizedSQL),
    sqlText: normalizedSQL,
    schemaName: schemaName || '',
    dbType: currentQueryInstance.value?.dbType || '',
    createdAt: new Date().toISOString()
  }
  if (duplicatedIndex >= 0) {
    queryFavorites.value.splice(duplicatedIndex, 1)
  }
  queryFavorites.value.unshift(favorite)
  queryFavorites.value = queryFavorites.value.slice(0, 20)
  persistQueryFavorites()
  ElMessage.success('SQL 已收藏')
}

const saveCurrentQueryFavorite = () => {
  addQueryFavorite(querySQL.value)
}

const saveHistoryQueryFavorite = (row: any) => {
  if (!row?.sqlText) return
  addQueryFavorite(row.sqlText, row.schemaName || '', { instanceId: row.instanceId, databaseName: row.databaseName || '' })
}

const applyQueryFavorite = async (item: QuerySQLFavorite) => {
  if (item.instanceId) queryInstanceId.value = item.instanceId
  await queryCatalog.ensure()
  if (currentQueryInstance.value?.dbType === 'postgresql') {
    queryDatabaseName.value = queryDatabases.value.some(db => db.databaseName === item.databaseName) ? item.databaseName! : ''
    await loadQuerySchemas()
    if (!queryDatabaseName.value) ElMessage.info('请选择此次执行的数据库')
  }
  querySQL.value = item.sqlText
  if (item.schemaName) {
    querySchemaName.value = item.schemaName
  }
  clearQueryConsoleState()
  ElMessage.success('已填入 SQL 编辑器')
}

const removeQueryFavorite = (id: string) => {
  queryFavorites.value = queryFavorites.value.filter(item => item.id !== id)
  persistQueryFavorites()
  ElMessage.success('收藏已删除')
}

const copyQueryCell = (value: any, column: string) => {
  copyText(formatQueryCell(value), `字段 ${column}`)
}

const loadInstancePermissions = async () => {
  permissionLoading.value = true
  try {
    const res: any = await listDatabaseInstancePermissions(permissionQuery)
    permissionRows.value = res.list || []
    permissionTotal.value = res.total || 0
    permissionMode.value = normalizeDatabasePermissionMode(res.permissionMode)
    permissionModeEnforced.value = !!res.permissionModeEnforced
    permissionRulesEnabled.value = !!res.permissionRulesEnabled
    if (res.page) permissionQuery.page = res.page
    if (res.pageSize) permissionQuery.pageSize = res.pageSize
  } finally {
    permissionLoading.value = false
  }
}

const permissionMaskToBits = (mask: number | undefined) =>
  databasePermissionOptions
    .filter(item => hasPermissionMask(mask, item.value))
    .map(item => item.value)

const permissionBitsToMask = (bits: number[]) =>
  bits.reduce((mask, item) => mask | item, 0)

const resetPermissionForm = () => {
  permissionForm.id = undefined
  permissionForm.roleId = undefined
  permissionForm.instanceId = undefined
  permissionForm.permissions = [DATABASE_PERMISSION.VIEW]
  permissionForm.databaseScope = 'default'
  permissionForm.databaseNames = []
  permissionFormRef.value?.clearValidate()
}

const openPermissionDialog = async (row?: any) => {
  if (!canManageInstancePermissions.value) {
    ElMessage.warning('无权配置实例权限')
    return
  }
  try {
    await Promise.all([ensureRolesLoaded(), ensureInstanceOptionsLoaded()])
  } catch {
    ElMessage.error('加载实例权限基础数据失败')
    return
  }
  resetPermissionForm()
  if (row?.id) {
    permissionForm.id = row.id
    permissionForm.roleId = row.roleId
    permissionForm.instanceId = row.instanceId
    permissionForm.permissions = permissionMaskToBits(row.permissions)
    permissionForm.databaseScope = row.databaseScope || 'default'
    permissionForm.databaseNames = row.databaseNames || []
  }
  permissionDialogVisible.value = true
}

const submitPermissionForm = async () => {
  if (!canManageInstancePermissions.value) {
    ElMessage.warning('无权配置实例权限')
    return
  }
  if (!permissionFormRef.value) return
  await permissionFormRef.value.validate()
  const dependency = databasePermissionQueryDependency(permissionForm.permissions)
  if (dependency) {
    ElMessage.warning(dependency)
    return
  }
  permissionSubmitting.value = true
  try {
    await upsertDatabaseInstancePermission({
      roleId: permissionForm.roleId!,
      instanceId: permissionForm.instanceId!,
      permissions: permissionBitsToMask(permissionForm.permissions),
      databaseScope: permissionForm.databaseScope,
      databaseNames: permissionForm.databaseNames
    })
    ElMessage.success('实例权限已保存')
    permissionDialogVisible.value = false
    await Promise.all([loadInstancePermissions(), loadInstances(), loadInstanceOptions()])
  } finally {
    permissionSubmitting.value = false
  }
}

const handleDeletePermission = async (row: any) => {
  if (!canManageInstancePermissions.value) {
    ElMessage.warning('无权配置实例权限')
    return
  }
  await ElMessageBox.confirm(`确定删除「${row.roleName || '-'}」对「${row.instanceName || '-'}」的实例权限吗？`, '删除确认', {
    type: 'warning',
    confirmButtonText: '删除',
    cancelButtonText: '取消'
  })
  await deleteDatabaseInstancePermission(row.id)
  ElMessage.success('实例权限已删除')
  await Promise.all([loadInstancePermissions(), loadInstances(), loadInstanceOptions()])
}

const resetQuery = () => {
  query.page = 1
  query.pageSize = 10
  query.keyword = ''
  query.dbType = ''
  query.status = ''
  query.environment = ''
  loadInstances()
}

const resetForm = () => {
  form.id = undefined
  form.name = ''
  form.dbType = 'mysql'
  form.host = ''
  form.port = 3306
  form.defaultDatabase = ''
  form.showAllDatabases = true
  form.showTemplateDatabases = false
  form.showUnavailableDatabases = false
  form.credentialId = 0
  form.tlsEnabled = false
  form.connectionParams = ''
  form.status = 'enabled'
  form.environment = ''
  form.businessSystem = ''
  form.owner = ''
  form.tags = ''
  form.remark = ''
  formRef.value?.clearValidate()
}

const openInstanceDialog = async (row?: any) => {
  if (row?.id && !hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)) {
    ElMessage.warning('无实例管理权限')
    return
  }
  try {
    await ensureCredentialsLoaded()
  } catch {
    ElMessage.error('加载凭据列表失败')
    return
  }
  resetForm()
  if (row?.id) {
    form.id = row.id
    form.name = row.name || ''
    form.dbType = row.dbType || 'mysql'
    form.host = row.host || ''
    form.port = row.port || defaultPort(form.dbType)
    form.defaultDatabase = row.defaultDatabase || ''
    form.showAllDatabases = !!row.showAllDatabases
    form.showTemplateDatabases = !!row.showTemplateDatabases
    form.showUnavailableDatabases = !!row.showUnavailableDatabases
    form.credentialId = row.credentialId || 0
    form.tlsEnabled = !!row.tlsEnabled
    form.connectionParams = row.connectionParams || ''
    form.status = row.status || 'enabled'
    form.environment = row.environment || ''
    form.businessSystem = row.businessSystem || ''
    form.owner = row.owner || ''
    form.tags = row.tags || ''
    form.remark = row.remark || ''
  }
  dialogVisible.value = true
}

const submitForm = async () => {
  if (!formRef.value) return
  await formRef.value.validate()
  submitting.value = true
  try {
    const payload: DatabaseInstancePayload = {
      name: form.name,
      dbType: form.dbType,
      host: form.host,
      port: form.port,
      defaultDatabase: form.defaultDatabase,
      showAllDatabases: form.dbType === 'postgresql' && form.showAllDatabases,
      showTemplateDatabases: form.showTemplateDatabases,
      showUnavailableDatabases: form.showUnavailableDatabases,
      credentialId: form.credentialId,
      tlsEnabled: form.tlsEnabled,
      connectionParams: form.connectionParams,
      status: form.status,
      environment: form.environment,
      businessSystem: form.businessSystem,
      owner: form.owner,
      tags: form.tags,
      remark: form.remark
    }
    if (form.id) {
      await updateDatabaseInstance(form.id, payload)
      ElMessage.success('更新成功')
    } else {
      await createDatabaseInstance(payload)
      ElMessage.success('创建成功')
    }
    dialogVisible.value = false
    await Promise.all([loadInstances(), loadInstanceOptions()])
  } finally {
    submitting.value = false
  }
}

const handleDelete = async (row: any) => {
  if (!hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)) {
    ElMessage.warning('无实例管理权限')
    return
  }
  await ElMessageBox.confirm(`确定删除数据库实例「${row.name}」吗？`, '删除确认', {
    type: 'warning',
    confirmButtonText: '删除',
    cancelButtonText: '取消'
  })
  await deleteDatabaseInstance(row.id)
  ElMessage.success('删除成功')
  await Promise.all([loadInstances(), loadInstanceOptions()])
}

const toggleInstanceStatus = async (row: any) => {
  if (!hasDatabasePermission(row, DATABASE_PERMISSION.MANAGE)) {
    ElMessage.warning('无实例管理权限')
    return
  }
  if (row.status === 'enabled') {
    await disableDatabaseInstance(row.id)
    ElMessage.success('已禁用')
  } else {
    await enableDatabaseInstance(row.id)
    ElMessage.success('已启用')
  }
  await Promise.all([loadInstances(), loadInstanceOptions()])
}

const handleTest = async (row: any) => {
  if (!canUseDatabaseFeature(row, DATABASE_PERMISSION.MANAGE, 'testEnabled')) {
    ElMessage.warning('无连接测试权限或该数据库类型暂未接入')
    return
  }
  testingId.value = row.id
  try {
    const res: any = await testDatabaseInstance(row.id)
    ElMessage.success(`${res.message || '连接测试成功'}${res.version ? `，版本：${res.version}` : ''}`)
    await Promise.all([loadInstances(), loadInstanceOptions()])
  } finally {
    testingId.value = 0
  }
}

const handleSync = async (row?: any) => {
  const id = row?.id || metadataInstanceId.value
  if (!id) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  const instance = row || instanceOptions.value.find(item => item.id === id)
  if (!canUseDatabaseFeature(instance, DATABASE_PERMISSION.MANAGE, 'metadataEnabled')) {
    ElMessage.warning('无元数据同步权限或该数据库类型暂未接入')
    return
  }
  if (!row && instance?.dbType === 'postgresql') {
    if (!metadataDatabaseName.value) { ElMessage.warning('请先选择数据库'); return }
    await metadataSyncPanel.value?.start([metadataDatabaseName.value]); return
  }
  syncingId.value = id
  try {
    if (!row && instance?.dbType === 'postgresql' && !metadataDatabaseName.value) { ElMessage.warning('请先选择数据库'); return }
    const res: any = await syncDatabaseMetadata(id, !row ? metadataDatabaseName.value || undefined : undefined)
    if (instance?.dbType === 'postgresql' && metadataInstanceId.value === id) await metadataCatalog.ensure(true)
    if (instance?.dbType === 'redis') {
      ElMessage.success(
        `${res.message || '同步成功'}：${res.schemasCount || 0} 个逻辑 DB，${res.tablesCount || 0} 个 Key 样本`
      )
    } else {
      ElMessage.success(
        `${res.message || '同步成功'}：${res.schemasCount || 0} 个 Schema，${res.tablesCount || 0} 张表，${res.columnsCount || 0} 个字段，${res.relationsCount || 0} 个关系`
      )
    }
    await Promise.all([loadInstances(), loadInstanceOptions()])
    if (metadataInstanceId.value === id || !metadataInstanceId.value) {
      metadataInstanceId.value = id
      await loadSchemas()
      await metadataWorkbench.value?.refresh()
    }
  } catch (error) {
    if (instance?.dbType === 'postgresql' && metadataInstanceId.value === id) {
      await metadataCatalog.ensure(true).catch(() => undefined)
    }
    throw error
  } finally {
    syncingId.value = 0
  }
}

const handleMetadataBatchComplete = async () => {
  const id = metadataInstanceId.value
  await metadataCatalog.ensure(false, true)
  if (id === metadataInstanceId.value) await metadataWorkbench.value?.refresh()
}
const openBrowserQuery = async (target: { instanceId: number; databaseName: string; schemaName: string; sql: string }) => {
  if (queryTargetBusy.value) { ElMessage.warning('请等待当前查询结束'); return }
  if (target.instanceId !== metadataInstanceId.value || target.databaseName !== metadataDatabaseName.value || !canUseDatabaseFeature(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled') || !isDatabaseTabVisible('query')) return
  queryTabSwitching.value = true
  try {
    queryInstanceId.value = target.instanceId
    queryDatabaseName.value = target.databaseName
    await loadQuerySchemas()
    if (target.instanceId !== queryInstanceId.value || target.databaseName !== queryDatabaseName.value) return
    querySchemaName.value = target.schemaName
    querySQL.value = target.sql
    queryConsoleMode.value = 'read'
    clearQueryConsoleState()
    activeTab.value = 'query'
  } finally { queryTabSwitching.value = false }
}

const handleStructureSelection = (selection: StructureSelection) => {
  metadataRelationsVersion++
  detailsLoading.value = false
  metadataRelationsError.value = ''
  tableRelations.value = []
  tableRelationGraph.value = undefined
  selectedSchema.value = selection.schemaName
  selectedTable.value = selection.object ? { ...selection.object.raw, schemaName: selection.object.schemaName, tableName: selection.object.name } : undefined
  metadataObjectKind.value = selection.kind || 'tables'
  metadataObjectOid.value = selection.oid
  metadataRouteSchemaName.value = selection.schemaName
  metadataRouteTableName.value = selection.name || ''
  metadataRequestedLocation.value = { schemaName: selection.schemaName, name: selection.name, kind: selection.kind, oid: selection.oid }
  closeTableContextMenu()
}
const clearMetadataLocation = () => {
  metadataRequestedLocation.value = undefined
  metadataRouteSchemaName.value = ''
  metadataRouteTableName.value = ''
  metadataObjectKind.value = 'tables'
  metadataObjectOid.value = undefined
  metadataRelationsVersion++
  closeTableContextMenu()
  resetMetadataSelection()
}
const handleMetadataDatabaseChange = async (name: string) => {
  clearMetadataLocation()
  metadataDatabaseName.value = name
  await loadSchemas()
}

const refreshMetadataDatabases = async () => {
  const manage = canUseDatabaseFeature(currentMetadataInstance.value, DATABASE_PERMISSION.MANAGE, 'metadataEnabled')
  await metadataCatalog.ensure(manage, !manage)
  await metadataWorkbench.value?.refresh()
}

const handleQueryDatabaseChange = async () => {
  querySchemaName.value = ''
  querySchemas.value = []
  clearQueryConsoleState()
  await loadQuerySchemas()
  await loadQueryHistory()
}

const handleMetadataInstanceChange = async () => {
  clearMetadataLocation()
  await loadSchemas()
}

const handleStructureContextMenu = (object: StructureObject, event: MouseEvent) => {
  event.preventDefault()
  event.stopPropagation()
  tableContextMenu.row = { ...object.raw, tableName: object.name, schemaName: object.schemaName }
  tableContextMenu.x = event.clientX
  tableContextMenu.y = event.clientY
  tableContextMenu.visible = true
}

const closeTableContextMenu = () => {
  tableContextMenu.visible = false
  tableContextMenu.row = undefined
}

const quoteQueryIdentifier = (dbType: string | undefined, value: string) => {
  const text = String(value || '').trim()
  if (!text) return text
  switch (dbType) {
    case 'postgresql':
    case 'opengauss':
    case 'kingbase':
    case 'oracle':
      return `"${text.replace(/"/g, '""')}"`
    case 'sqlserver':
      return `[${text.replace(/]/g, ']]')}]`
    default:
      return `\`${text.replace(/`/g, '``')}\``
  }
}

const qualifiedQueryTableName = (dbType: string | undefined, schemaName: string, tableName: string) => {
  const quotedTable = quoteQueryIdentifier(dbType, tableName)
  if (!String(schemaName || '').trim()) return quotedTable
  return `${quoteQueryIdentifier(dbType, schemaName)}.${quotedTable}`
}

const buildTablePreviewSQL = (instance: any, table: any, unlimitedRows: boolean) => {
  const dbType = instance?.dbType || ''
  const qualifiedName = qualifiedQueryTableName(dbType, table?.schemaName || '', table?.tableName || '')
  if (unlimitedRows) {
    return `SELECT * FROM ${qualifiedName}`
  }
  if (dbType === 'sqlserver') {
    return `SELECT TOP (100) * FROM ${qualifiedName}`
  }
  if (dbType === 'oracle') {
    return `SELECT * FROM ${qualifiedName} FETCH FIRST 100 ROWS ONLY`
  }
  return `SELECT * FROM ${qualifiedName} LIMIT 100`
}

const handlePreviewContextTable = async (unlimitedRows: boolean) => {
  const table = tableContextMenu.row
  closeTableContextMenu()
  if (!metadataInstanceId.value || !table?.tableName) {
    ElMessage.warning('请先选择一张表')
    return
  }
  if (isRedisMetadataInstance.value) {
    ElMessage.warning('Redis Key 暂不支持表内容预览')
    return
  }
  if (!canUseDatabaseFeature(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled')) {
    ElMessage.warning('无查询权限或该数据库类型暂未接入查询控制台')
    return
  }
  if (unlimitedRows && !hasDatabasePermission(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.QUERY_UNLIMITED)) {
    ElMessage.warning('无不限行数查询权限')
    return
  }
  if (unlimitedRows) {
    try {
      await ElMessageBox.confirm('该操作可能返回大量数据，确认继续？', '不限行数查询确认', {
        type: 'warning',
        confirmButtonText: '继续',
        cancelButtonText: '取消'
      })
    } catch {
      return
    }
  }

  queryInstanceId.value = metadataInstanceId.value
  await queryCatalog.ensure()
  queryDatabaseName.value = metadataDatabaseName.value
  await loadQuerySchemas()
  querySchemaName.value = table.schemaName || ''
  queryLimit.value = 100
  queryUnlimitedRows.value = unlimitedRows
  querySQL.value = buildTablePreviewSQL(currentMetadataInstance.value, table, unlimitedRows)
  clearQueryConsoleState()
  activeTab.value = 'query'
  await executeQuery({ skipUnlimitedConfirm: true })
}

const handleExportDictionary = async () => {
  if (!metadataInstanceId.value || !selectedTable.value?.tableName) {
    ElMessage.warning('请先选择一张表')
    return
  }
  if (!hasDatabasePermission(currentMetadataPermissionInstance.value, DATABASE_PERMISSION.EXPORT)) {
    ElMessage.warning('无数据字典导出权限')
    return
  }
  if (dictionaryExporting.value) return
  const scope = { databaseName: metadataDatabaseName.value || undefined, schemaName: selectedTable.value.schemaName, tableName: selectedTable.value.tableName }
  dictionaryExporting.value = true
  try {
    const blob = await exportDatabaseTableDictionary(metadataInstanceId.value, scope) as Blob
    downloadBlob(
      blob,
      `database-dictionary-${scope.schemaName || 'default'}-${scope.tableName}-${formatFileTimestamp()}.csv`
    )
  } finally {
    dictionaryExporting.value = false
  }
}

const relationDirectionText = (direction: string) => {
  if (direction === 'incoming') return '被引用'
  if (direction === 'outgoing') return '引用外部'
  return '相关'
}

const relationDirectionTagType = (direction: string) => {
  if (direction === 'incoming') return 'success'
  if (direction === 'outgoing') return 'primary'
  return 'info'
}

const relationTypeTagType = (relationType: string) =>
  relationType === 'foreign_key' ? 'success' : 'warning'

const relationConfidenceTagType = (confidence: number) => {
  if (confidence >= 90) return 'success'
  if (confidence >= 80) return 'primary'
  if (confidence >= 70) return 'warning'
  return 'danger'
}

const relationImpactTagType = (level: string) => {
  if (level === 'high') return 'danger'
  if (level === 'warning') return 'warning'
  return 'info'
}

const relationImpactText = (level: string) => {
  if (level === 'high') return '高影响'
  if (level === 'warning') return '需关注'
  return '提示'
}

const relationEndpointLabel = (schemaName: string, tableName: string, columnName?: string) => {
  const table = schemaName ? `${schemaName}.${tableName}` : tableName
  return columnName ? `${table}.${columnName}` : table
}

const relationJumpEndpoint = (row: DatabaseTableRelationResult) => {
  if (row.direction === 'incoming') {
    return {
      schemaName: row.schemaName,
      tableName: row.tableName
    }
  }
  return {
    schemaName: row.referencedSchemaName,
    tableName: row.referencedTableName
  }
}

const handleRelationFilterChange = async () => {
  if (selectedTable.value) {
    await loadTableDetails(selectedTable.value)
  }
}

const handleOpenRelationTable = async (row: DatabaseTableRelationResult) => {
  const target = relationJumpEndpoint(row)
  if (!target.tableName) return
  await metadataWorkbench.value?.reveal({ schemaName: target.schemaName || selectedSchema.value, name: target.tableName, kind: 'tables' })
}

const copyRelationText = async (text: string, successMessage = '内容已复制') => {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(successMessage)
  } catch {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    document.execCommand('copy')
    document.body.removeChild(textarea)
    ElMessage.success(successMessage)
  }
}

const handleCopyRelationJoin = async (row: DatabaseTableRelationResult) => {
  await copyRelationText(row.joinSql || '', 'JOIN 片段已复制')
}

const handleCopyRelationSQL = async (text?: string) => {
  await copyRelationText(text || '', 'SQL 已复制')
}

const openRelationDetail = (row: DatabaseTableRelationResult) => {
  currentRelation.value = row
  relationDetailVisible.value = true
}

const handleQueryInstanceChange = async () => {
  querySchemaName.value = ''
  queryUnlimitedRows.value = false
  clearQueryConsoleState()
  await loadQuerySchemas()
  await loadQueryHistory()
}

const handleDiagnosisInstanceChange = async () => {
  instanceDiagnosisPanel.value = 'overview'
  resetDiagnosisState()
  await loadDiagnosisData()
  await renderCapacityChart()
}

function normalizeInstanceDiagnosisPanel(value: unknown, dbType = currentDiagnosisInstance.value?.dbType): InstanceDiagnosisPanel {
  if (value === 'sessions' || value === 'slow') return value
  if (value === 'replication' && (!uiPermissionsLoaded.value || uiPermissions.value.replicaView === true)) return 'replication'
  if (value === 'inventory' && (!dbType || dbType === 'postgresql')) return 'inventory'
  if (value === 'capacity' && (!uiPermissionsLoaded.value || uiPermissions.value.capacityView === true)) return 'capacity'
  return 'overview'
}

const openInstanceDiagnosisPanel = async (value: unknown, databaseName?: string) => {
  const next = normalizeInstanceDiagnosisPanel(value)
  if (instanceDiagnosisPanel.value === next) return
  if (next === 'capacity' && databaseName && performanceEngine.value === 'postgresql') {
    diagnosisDatabaseName.value = databaseName
  }
  instanceDiagnosisPanel.value = next
  resetDiagnosisState()
  await loadDiagnosisData()
  await renderCapacityChart()
}

const handleDiagnosisDatabaseChange = async () => {
  resetDiagnosisState()
  await loadDiagnosisData()
}

const handleCapacityRangeChange = async () => {
  await loadCapacityTrend()
  await renderCapacityChart()
}

const handleTopologyInstanceChange = async () => {
  topologyResult.value = undefined
  await loadTopology()
}

const buildQueryPayload = (limit: number, options?: { unlimitedRows?: boolean }): DatabaseQueryPayload => ({
  databaseName: queryDatabaseName.value || undefined,
  schemaName: querySchemaName.value,
  sqlText: querySQL.value,
  limit: options?.unlimitedRows ? undefined : limit,
  timeoutSeconds: queryTimeoutSeconds.value,
  unlimitedRows: !!options?.unlimitedRows
})

const buildWriteValidatePayload = () => ({
  databaseName: queryDatabaseName.value || undefined,
  schemaName: querySchemaName.value,
  sqlText: querySQL.value
})

type ExplainRoute = 'readonly' | 'write' | 'ddl' | 'analyze' | 'unsupported'

const sqlKeywordsForRouting = (sqlText: string) => {
  const masked = sqlText
    .replace(/\/\*[\s\S]*?\*\//g, ' ')
    .replace(/--.*$/gm, ' ')
    .replace(/'(?:''|[^'])*'/g, ' ')
    .replace(/"(?:\\"|[^"])*"/g, ' ')
    .replace(/`(?:``|[^`])*`/g, ' ')
  return (masked.match(/[a-zA-Z_][a-zA-Z0-9_]*/g) || []).map(item => item.toLowerCase())
}

const classifyExplainRoute = (sqlText: string): ExplainRoute => {
  const keywords = sqlKeywordsForRouting(sqlText)
  if (keywords.length === 0) return 'unsupported'
  if (keywords[0] === 'explain' && keywords[1] === 'analyze') return 'analyze'
  const target = keywords[0] === 'explain' ? keywords[1] : keywords[0]
  if (!target) return 'unsupported'
  if (['select', 'with'].includes(target)) return 'readonly'
  if (['insert', 'update', 'delete', 'replace', 'merge'].includes(target)) return 'write'
  if (['create', 'alter', 'drop', 'truncate', 'rename', 'grant', 'revoke'].includes(target)) return 'ddl'
  return 'unsupported'
}

const requireQueryDatabase = () => {
  if (currentQueryInstance.value?.dbType === 'postgresql' && !queryDatabaseName.value) {
    ElMessage.warning('请先选择数据库')
    return false
  }
  return true
}

const executeQuery = async (options?: { skipUnlimitedConfirm?: boolean }) => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled')) {
    ElMessage.warning('无查询权限或该数据库类型暂未接入查询控制台')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning(isRedisQueryInstance.value ? '请输入 Redis 命令' : '请输入 SQL')
    return
  }
  if (queryUnlimitedRows.value && !canUseQueryUnlimitedRows.value) {
    queryUnlimitedRows.value = false
    ElMessage.warning('无不限行数查询权限')
    return
  }
  if (queryUnlimitedRows.value && !options?.skipUnlimitedConfirm) {
    try {
      await ElMessageBox.confirm('该操作可能返回大量数据，确认继续？', '不限行数查询确认', {
        type: 'warning',
        confirmButtonText: '继续',
        cancelButtonText: '取消'
      })
    } catch {
      return
    }
  }
  if (requestVersion !== queryContextVersion) return
  queryRunning.value = true
  try {
    clearWriteConsoleState()
    const result = await executeDatabaseQuery(queryInstanceId.value, buildQueryPayload(queryLimit.value, {
      unlimitedRows: queryUnlimitedRows.value
    }))
    if (requestVersion !== queryContextVersion) return
    queryResult.value = result
    queryResultTab.value = 'result'
    ElMessage.success(
      isRedisQueryInstance.value
        ? `命令执行成功，返回 ${queryResult.value?.rowsReturned || 0} 行`
        : `查询成功，返回 ${queryResult.value?.rowsReturned || 0} 行`
    )
  } finally {
    queryRunning.value = false
  }
}

const handleFormatQuery = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled')) {
    ElMessage.warning('无查询权限或该数据库类型暂未接入查询控制台')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryFormatting.value = true
  try {
    const res: any = await formatDatabaseQuery(queryInstanceId.value, { sqlText: querySQL.value })
    if (requestVersion !== queryContextVersion) return
    querySQL.value = res.sqlText || querySQL.value
    ElMessage.success('SQL 已格式化')
  } finally {
    queryFormatting.value = false
  }
}

const handleExplainQuery = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.QUERY, 'queryEnabled')) {
    ElMessage.warning('无查询权限或该数据库类型暂未接入执行计划')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  const explainRoute = classifyExplainRoute(querySQL.value)
  if (explainRoute === 'analyze') {
    ElMessage.warning('执行计划仅支持 EXPLAIN，不允许 EXPLAIN ANALYZE')
    return
  }
  if (explainRoute === 'ddl') {
    ElMessage.warning('DDL 不支持执行计划，请使用 DDL 检查')
    return
  }
  if (explainRoute === 'write') {
    if (!databaseConfig.writeExplainEnabled) {
      ElMessage.warning('写 SQL 执行计划开关未开启')
      return
    }
    if (!canUseWriteExplainCurrentQueryInstance.value) {
      ElMessage.warning('无写 SQL 执行计划权限')
      return
    }
  }
  queryExplaining.value = true
  try {
    clearWriteConsoleState()
    const result = explainRoute === 'write'
      ? await explainDatabaseWriteQuery(queryInstanceId.value, buildQueryPayload(queryLimit.value))
      : await explainDatabaseQuery(queryInstanceId.value, buildQueryPayload(queryLimit.value))
    if (requestVersion !== queryContextVersion) return
    explainResult.value = result
    explainDialogVisible.value = true
  } finally {
    queryExplaining.value = false
  }
}

const handleExportQuery = async () => {
  if (queryTabSwitching.value) return
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canUseDatabaseFeature(currentQueryPermissionInstance.value, DATABASE_PERMISSION.EXPORT, 'queryEnabled')) {
    ElMessage.warning('无导出权限或该数据库类型暂未接入查询导出')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryExporting.value = true
  try {
    clearWriteConsoleState()
    const name = queryDatabaseName.value.replace(/[\\/:*?"<>|\x00-\x1f]/g, '_')
    const blob = await exportDatabaseQueryResult(queryInstanceId.value, buildQueryPayload(queryExportLimit.value)) as Blob
    downloadBlob(blob, `database-query-result-${name ? `${name}-` : ''}${formatFileTimestamp()}.csv`)
    ElMessage.success('查询结果已导出')
  } finally {
    queryExporting.value = false
  }
}

const handleValidateWriteQuery = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canWriteCurrentQueryInstance.value) {
    ElMessage.warning('该数据库类型暂未接入受控写操作')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryWriteChecking.value = true
  try {
    clearReadOnlyConsoleState()
    writeResult.value = undefined
    ddlCheckResult.value = undefined
    const result = await validateDatabaseWriteQuery(queryInstanceId.value, buildWriteValidatePayload())
    if (requestVersion !== queryContextVersion) return
    writeCheckResult.value = result
    queryResultTab.value = 'check'
    if (writeCheckResult.value?.allowed) {
      ElMessage.success(writeCheckResult.value.message || '写操作预检查通过')
      return
    }
    ElMessage.warning(writeCheckResult.value?.message || '写操作预检查未通过')
  } finally {
    queryWriteChecking.value = false
  }
}

const handlePrepareWriteExecute = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canWriteCurrentQueryInstance.value) {
    ElMessage.warning('该数据库类型暂未接入受控写操作')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryWritePreparing.value = true
  try {
    clearReadOnlyConsoleState()
    writeResult.value = undefined
    ddlCheckResult.value = undefined
    const result = await validateDatabaseWriteQuery(queryInstanceId.value, buildWriteValidatePayload())
    if (requestVersion !== queryContextVersion) return
    writeCheckResult.value = result
    queryResultTab.value = 'check'
    if (!result?.allowed) {
      ElMessage.warning(result?.message || '写操作预检查未通过')
      return
    }
    resetWriteConfirmForm()
    writeConfirmForm.confirmed = !result.confirmRequired
    writeConfirmVisible.value = true
  } finally {
    queryWritePreparing.value = false
  }
}

const handleExecuteWrite = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canWriteCurrentQueryInstance.value) {
    ElMessage.warning('该数据库类型暂未接入受控写操作')
    return
  }
  if (!writeCheckResult.value?.allowed) {
    ElMessage.warning('请先完成写操作预检查')
    return
  }
  if (writeCheckResult.value.reasonRequired && !writeConfirmForm.reason.trim()) {
    ElMessage.warning('请填写操作原因')
    return
  }
  if (writeCheckResult.value.confirmRequired && !writeConfirmForm.confirmed) {
    ElMessage.warning('请确认高风险写操作')
    return
  }
  queryWriteSubmitting.value = true
  try {
    const result = await executeDatabaseWriteQuery(queryInstanceId.value, {
      databaseName: queryDatabaseName.value || undefined,
      schemaName: querySchemaName.value,
      sqlText: querySQL.value,
      reason: writeConfirmForm.reason.trim(),
      confirmed: writeConfirmForm.confirmed,
      timeoutSeconds: queryTimeoutSeconds.value
    })
    if (requestVersion !== queryContextVersion) return
    writeResult.value = result
    queryResultTab.value = writeResult.value?.executedSql ? 'sql' : 'audit'
    writeConfirmVisible.value = false
    await loadQueryAudits()
    ElMessage.success(writeResult.value?.message || '写操作执行成功')
  } finally {
    queryWriteSubmitting.value = false
  }
}

const handleValidateDDLQuery = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canDDLCurrentQueryInstance.value) {
    ElMessage.warning('无 DDL 权限或该数据库类型暂未接入结构变更')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryDDLChecking.value = true
  try {
    clearReadOnlyConsoleState()
    writeCheckResult.value = undefined
    writeResult.value = undefined
    const result = await validateDatabaseDDLQuery(queryInstanceId.value, buildWriteValidatePayload())
    if (requestVersion !== queryContextVersion) return
    ddlCheckResult.value = result
    queryResultTab.value = 'check'
    if (ddlCheckResult.value?.allowed) {
      ElMessage.success(ddlCheckResult.value.message || 'DDL 结构变更检查通过')
      return
    }
    ElMessage.warning(ddlCheckResult.value?.message || 'DDL 结构变更检查未通过')
  } finally {
    queryDDLChecking.value = false
  }
}

const handlePrepareDDLExecute = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canDDLCurrentQueryInstance.value) {
    ElMessage.warning('无 DDL 权限或该数据库类型暂未接入结构变更')
    return
  }
  if (!databaseConfig.ddlEnabled) {
    ElMessage.warning('DDL 结构变更开关未开启')
    return
  }
  if (!querySQL.value.trim()) {
    ElMessage.warning('请输入 SQL')
    return
  }
  queryDDLPreparing.value = true
  try {
    clearReadOnlyConsoleState()
    writeCheckResult.value = undefined
    writeResult.value = undefined
    const result = await validateDatabaseDDLQuery(queryInstanceId.value, buildWriteValidatePayload())
    if (requestVersion !== queryContextVersion) return
    ddlCheckResult.value = result
    queryResultTab.value = 'check'
    if (!result?.allowed) {
      ElMessage.warning(result?.message || 'DDL 结构变更检查未通过')
      return
    }
    resetDDLConfirmForm()
    ddlConfirmForm.confirmed = !result.confirmRequired
    ddlConfirmVisible.value = true
  } finally {
    queryDDLPreparing.value = false
  }
}

const handleExecuteDDL = async () => {
  if (queryTabSwitching.value) return
  const requestVersion = queryContextVersion
  if (!requireQueryDatabase()) return
  if (!queryInstanceId.value) {
    ElMessage.warning('请先选择数据库实例')
    return
  }
  if (!canDDLCurrentQueryInstance.value) {
    ElMessage.warning('无 DDL 权限或该数据库类型暂未接入结构变更')
    return
  }
  if (!ddlCheckResult.value?.allowed) {
    ElMessage.warning('请先完成 DDL 结构变更检查')
    return
  }
  if (ddlCheckResult.value.reasonRequired && !ddlConfirmForm.reason.trim()) {
    ElMessage.warning('请填写 DDL 结构变更原因')
    return
  }
  if (ddlCheckResult.value.confirmRequired && !ddlConfirmForm.confirmed) {
    ElMessage.warning('请确认 DDL 结构变更风险')
    return
  }
  queryDDLSubmitting.value = true
  try {
    const result = await executeDatabaseDDLQuery(queryInstanceId.value, {
      databaseName: queryDatabaseName.value || undefined,
      schemaName: querySchemaName.value,
      sqlText: querySQL.value,
      reason: ddlConfirmForm.reason.trim(),
      confirmed: ddlConfirmForm.confirmed,
      timeoutSeconds: queryTimeoutSeconds.value
    })
    if (requestVersion !== queryContextVersion) return
    writeResult.value = result
    queryResultTab.value = writeResult.value?.executedSql ? 'sql' : 'audit'
    ddlConfirmVisible.value = false
    ddlCheckResult.value = undefined
    await loadQueryAudits()
    ElMessage.success(writeResult.value?.message || 'DDL 结构变更执行成功')
  } finally {
    queryDDLSubmitting.value = false
  }
}

const loadQueryHistory = async () => {
  queryHistoryLoading.value = true
  try {
    const params: any = {
      keyword: queryHistoryQuery.keyword,
      limit: queryHistoryQuery.limit
    }
    if (queryHistoryQuery.currentInstanceOnly && queryInstanceId.value) {
      params.instanceId = queryInstanceId.value
      params.databaseName = queryDatabaseName.value || undefined
      if (querySchemaName.value) {
        params.schemaName = querySchemaName.value
      }
    }
    const res: any = await listDatabaseQueryHistory(params)
    queryHistoryItems.value = res.list || []
    if (res.limit) queryHistoryQuery.limit = res.limit
  } finally {
    queryHistoryLoading.value = false
  }
}

const openQueryHistory = async () => {
  queryHistoryDialogVisible.value = true
  await loadQueryHistory()
}

const applyHistoryQuery = async (row: any) => {
  if (!row?.sqlText) return
  if (row.instanceId && row.instanceId !== queryInstanceId.value) {
    queryInstanceId.value = row.instanceId
    await loadQuerySchemas()
  }
  if (currentQueryInstance.value?.dbType === 'postgresql') {
    await queryCatalog.ensure()
    queryDatabaseName.value = queryDatabases.value.some(db => db.databaseName === row.databaseName) ? row.databaseName : ''
    await loadQuerySchemas()
    if (!queryDatabaseName.value) ElMessage.info('此历史记录的数据库未知或不可用，请重新选择数据库')
  }
  if (row.schemaName) {
    querySchemaName.value = row.schemaName
  } else if (!querySchemaName.value) {
    querySchemaName.value = defaultQuerySchemaName()
  }
  querySQL.value = row.sqlText
  clearQueryConsoleState()
  queryHistoryDialogVisible.value = false
  ElMessage.success('已填入 SQL 编辑器')
}

const resetQueryConsole = () => {
  querySQL.value = ''
  queryUnlimitedRows.value = false
  clearQueryConsoleState()
}

const resetAuditQuery = () => {
  auditQuery.page = 1
  auditQuery.pageSize = 10
  auditQuery.keyword = ''
  auditQuery.instanceId = undefined
  auditQuery.databaseName = ''
  auditQuery.action = ''
  auditQuery.status = ''
  auditQuery.riskLevel = ''
  auditQuery.sqlType = ''
  loadQueryAudits()
}

const clearAuditDatabaseFilter = () => {
  auditQuery.databaseName = ''
  auditQuery.page = 1
  void loadQueryAudits()
}

const formatCapacityBytes = (value?: number | null) => {
  const size = Number(value || 0)
  if (size <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = size
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const formatCapacityXAxisLabel = (_value: string | number, index: number) => {
  const point = capacityTrendPoints.value[index]
  if (!point) return ''
  if (capacityRange.value === '24h') {
    return point.collectedAt.slice(11, 16)
  }
  if (capacityRange.value === '30d') {
    return point.collectedAt.slice(5, 10)
  }
  const previous = index > 0 ? capacityTrendPoints.value[index - 1] : null
  if (!previous || previous.collectedAt.slice(0, 10) !== point.collectedAt.slice(0, 10)) {
    return point.collectedAt.slice(5, 10)
  }
  return point.collectedAt.slice(11, 16)
}

const buildCapacityTooltip = (params: any) => {
  const items = Array.isArray(params) ? params : [params]
  const item = items[0]
  if (!item || typeof item.dataIndex !== 'number') return ''
  const point = capacityTrendPoints.value[item.dataIndex]
  if (!point) return ''
  return [
    point.collectedAt,
    `${item.marker || ''}${isRedisDiagnosisInstance.value ? '内存' : '容量'}: ${formatCapacityBytes(point.totalSizeBytes)}`
  ].join('<br/>')
}

const renderCapacityChart = async () => {
  await nextTick()
  if (activeTab.value !== 'diagnosis' || !capacityChartRef.value) {
    capacityChart?.dispose()
    capacityChart = null
    return
  }

  if (!capacityTrendPoints.value.length) {
    capacityChart?.clear()
    return
  }

  if (capacityChart && capacityChart.getDom() !== capacityChartRef.value) {
    capacityChart.dispose()
    capacityChart = null
  }

  if (!capacityChart) {
    capacityChart = echarts.init(capacityChartRef.value)
  }

  capacityChart.setOption({
    animationDuration: 320,
    grid: {
      left: 64,
      right: 24,
      top: 28,
      bottom: 54
    },
    tooltip: {
      trigger: 'axis',
      backgroundColor: 'rgba(15, 23, 42, 0.92)',
      borderWidth: 0,
      padding: [10, 12],
      textStyle: {
        color: '#f8fafc'
      },
      formatter: buildCapacityTooltip
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: capacityTrendPoints.value.map(point => point.collectedAt),
      axisLine: {
        lineStyle: {
          color: '#cbd5e1'
        }
      },
      axisLabel: {
        color: '#64748b',
        interval: 'auto',
        formatter: formatCapacityXAxisLabel
      }
    },
    yAxis: {
      type: 'value',
      min: 0,
      axisLine: {
        show: false
      },
      axisTick: {
        show: false
      },
      axisLabel: {
        color: '#64748b',
        formatter: (value: number) => formatCapacityBytes(value)
      },
      splitLine: {
        lineStyle: {
          color: '#e2e8f0',
          type: 'dashed'
        }
      }
    },
    series: [
      {
        name: isRedisDiagnosisInstance.value ? '内存' : '容量',
        type: 'line',
        smooth: true,
        showSymbol: capacityTrendPoints.value.length <= 12,
        symbolSize: 7,
        data: capacityTrendPoints.value.map(point => point.totalSizeBytes),
        lineStyle: {
          width: 3,
          color: '#2563eb'
        },
        itemStyle: {
          color: '#1d4ed8',
          borderColor: '#dbeafe',
          borderWidth: 2
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(37, 99, 235, 0.24)' },
            { offset: 1, color: 'rgba(37, 99, 235, 0.03)' }
          ])
        }
      }
    ]
  }, { notMerge: true })

  requestAnimationFrame(() => {
    requestAnimationFrame(() => {
      capacityChart?.resize()
    })
  })
}

const resizeCapacityChart = () => {
  capacityChart?.resize()
}

const openAuditDetail = (row: any) => {
  currentAudit.value = row
  auditDetailVisible.value = true
}

const submitReplicaMark = async (payload: DatabaseInstanceReplicaMarkPayload) => {
  if (!payload.primaryInstanceId || !payload.replicaInstanceId) {
    ElMessage.warning('请选择主库和从库实例')
    return
  }
  replicaMarkSubmitting.value = true
  try {
    await markDatabaseReplicaRelation(payload)
    ElMessage.success('复制关系已标记')
    replicaMarkDialogVisible.value = false
    await loadTopology()
  } finally {
    replicaMarkSubmitting.value = false
  }
}

const handleExportAudits = async () => {
  auditExporting.value = true
  try {
    const blob = await exportDatabaseQueryAudits(auditQuery) as Blob
    downloadBlob(blob, `database-query-audits-${formatFileTimestamp()}.csv`)
  } finally {
    auditExporting.value = false
  }
}

const handleTypeChange = (dbType: string) => {
  if (dbType === 'postgresql' && !form.id && !form.defaultDatabase) form.defaultDatabase = 'postgres'
  form.port = defaultPort(dbType)
}

const defaultPort = (dbType: string) => {
  const item = supportedTypes.value.find(type => type.type === dbType)
  return item?.defaultPort || 0
}

const databaseInstanceOptionLabel = (item: any) => {
  if (!item) return '-'
  const endpoint = item.endpoint || `${item.host || '-'}:${item.port || '-'}`
  return `${item.name}（${item.dbTypeText || item.dbType || '-'} / ${endpoint}）`
}

const defaultQuerySchemaName = () => {
  if (currentQueryInstance.value?.dbType === 'redis') {
    return querySchemas.value[0]?.schemaName || currentQueryInstance.value?.defaultDatabase || 'db0'
  }
  if (['postgresql', 'sqlserver', 'oracle'].includes(currentQueryInstance.value?.dbType || '')) {
    return querySchemas.value[0]?.schemaName || ''
  }
  return currentQueryInstance.value?.defaultDatabase || querySchemas.value[0]?.schemaName || ''
}

const dbTypeTag = (dbType: string) => {
  switch (dbType) {
    case 'mysql':
    case 'mariadb':
      return 'primary'
    case 'postgresql':
      return 'success'
    case 'sqlserver':
      return 'warning'
    case 'clickhouse':
      return 'success'
    case 'oracle':
      return 'danger'
    case 'redis':
      return 'danger'
    case 'mongodb':
      return 'warning'
    case 'elasticsearch':
    case 'opensearch':
      return 'success'
    case 'tidb':
    case 'oceanbase':
      return 'primary'
    case 'opengauss':
    case 'kingbase':
      return 'success'
    case 'dameng':
      return 'warning'
    default:
      return 'info'
  }
}

const replicationDelayText = (value?: number) => {
  const seconds = Number(value ?? -1)
  if (seconds < 0) return '-'
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  const rest = seconds % 60
  if (minutes < 60) return rest ? `${minutes}m ${rest}s` : `${minutes}m`
  const hours = Math.floor(minutes / 60)
  const minuteRest = minutes % 60
  return minuteRest ? `${hours}h ${minuteRest}m` : `${hours}h`
}

const auditStatusTag = (status: string) => {
  switch (status) {
    case 'success':
      return 'success'
    case 'failed':
      return 'danger'
    case 'denied':
      return 'warning'
    case 'pending':
      return 'info'
    default:
      return 'info'
  }
}

const riskLevelTag = (riskLevel?: string) => {
  switch (riskLevel) {
    case 'critical':
      return 'danger'
    case 'high':
      return 'warning'
    case 'medium':
      return 'primary'
    case 'low':
      return 'success'
    default:
      return 'info'
  }
}

const environmentText = (value: string) => {
  const map: Record<string, string> = {
    prod: '生产',
    staging: '预发',
    test: '测试',
    dev: '开发'
  }
  return map[value] || value
}

const formatNumber = (value?: number) => {
  return Number(value || 0).toLocaleString()
}

const formatBytes = (value?: number) => {
  const size = Number(value || 0)
  if (size <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = size
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const formatQueryCell = (value: any) => {
  if (value === null || value === undefined) return 'NULL'
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

const formatFileTimestamp = () => {
  const now = new Date()
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`
}

const downloadBlob = (blob: Blob, filename: string) => {
  const url = window.URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  window.URL.revokeObjectURL(url)
}

const handleDocumentClick = () => {
  closeTableContextMenu()
}
const metadataRouteSchemaName = ref('')
const metadataRouteTableName = ref('')
let applyingDatabaseRoute = false
let navigatingDatabaseWorkspace = false
let restoringDatabaseSchemaRoute = false
let databaseRouteReady = false
let databaseRouteApplySequence = 0
let unauthorizedTabWarningShown = false
const pendingDatabaseRouteSignatures = new Set<string>()

const databaseTabLabels: Record<DatabaseWorkbenchTab, string> = {
  instances: '实例管理',
  permissions: '实例权限',
  schemas: '结构浏览',
  query: 'SQL 控制台',
  diagnosis: '诊断',
  topology: '拓扑',
  audit: '操作审计'
}

const databaseRouteSignature = (value: DatabaseRouteQuery) => JSON.stringify(
  Object.entries(value)
    .map(([key, raw]) => [key, Array.isArray(raw) ? raw[0] : raw] as const)
    .filter(([, raw]) => raw !== undefined && raw !== null && raw !== '')
    .map(([key, raw]) => [key, String(raw)] as const)
    .sort(([left], [right]) => left.localeCompare(right))
)

const currentDatabaseRoutePatch = (tab: DatabaseWorkbenchTab): DatabaseRouteQuery => {
  switch (tab) {
    case 'instances':
      return {
        instanceId: instanceWorkbenchVisible.value ? instanceWorkbenchInstanceId.value : undefined,
        environment: query.environment,
        keyword: query.keyword,
        dbType: query.dbType,
        status: query.status
      }
    case 'permissions':
      return {
        instanceId: permissionQuery.instanceId,
        roleId: permissionQuery.roleId,
        keyword: permissionQuery.keyword
      }
    case 'schemas':
      return {
        databaseName: metadataDatabaseName.value || undefined,
        instanceId: metadataInstanceId.value,
        schemaName: metadataRouteSchemaName.value || selectedSchema.value,
        tableName: metadataRouteTableName.value || undefined,
        browseMode: metadataBrowseMode.value,
        objectKind: metadataObjectKind.value,
        objectOid: metadataObjectOid.value || undefined
      }
    case 'query':
      return {
        databaseName: queryDatabaseName.value || undefined,
        instanceId: queryInstanceId.value,
        schemaName: querySchemaName.value
      }
    case 'diagnosis':
      return {
        instanceId: diagnosisInstanceId.value,
        databaseName: diagnosisDatabaseName.value || undefined,
        range: capacityRange.value,
        panel: instanceDiagnosisPanel.value === 'overview' ? undefined : instanceDiagnosisPanel.value,
        performanceRange: diagnosisPerformanceRange.value === '1h' ? undefined : diagnosisPerformanceRange.value
      }
    case 'topology':
      return { instanceId: topologyInstanceId.value }
    case 'audit':
      return {
        instanceId: auditQuery.instanceId,
        databaseName: auditQuery.databaseName,
        action: auditQuery.action,
        status: auditQuery.status,
        riskLevel: auditQuery.riskLevel,
        sqlType: auditQuery.sqlType,
        keyword: auditQuery.keyword
      }
  }
}

const commitDatabaseRoute = async (
  mode: 'push' | 'replace',
  tab: DatabaseWorkbenchTab,
  patch: DatabaseRouteQuery = currentDatabaseRoutePatch(tab)
) => {
  const next = normalizeDatabaseRouteQuery(route.query as DatabaseRouteQuery, tab, patch)
  const nextSignature = databaseRouteSignature(next)
  if (nextSignature === databaseRouteSignature(route.query as DatabaseRouteQuery)) return
  pendingDatabaseRouteSignatures.add(nextSignature)
  try {
    if (mode === 'push') await pushDatabaseRoute(tab, patch)
    else await replaceDatabaseRoute(tab, patch)
  } catch (error) {
    pendingDatabaseRouteSignatures.delete(nextSignature)
    throw error
  }
}

const applyInstanceContextToTab = (tab: DatabaseWorkbenchTab, instanceId?: number) => {
  if (!instanceId) return
  switch (tab) {
    case 'instances':
      instanceWorkbenchInstanceId.value = instanceId
      instanceWorkbenchVisible.value = true
      return
    case 'permissions':
      permissionQuery.instanceId = instanceId
      return
    case 'schemas':
      if (metadataInstanceId.value !== instanceId) clearMetadataLocation()
      metadataInstanceId.value = instanceId
      return
    case 'query':
      queryInstanceId.value = instanceId
      return
    case 'diagnosis':
      diagnosisInstanceId.value = instanceId
      return
    case 'topology':
      topologyInstanceId.value = instanceId
      return
    case 'audit':
      auditQuery.instanceId = instanceId
  }
}

const applySafeOverviewSourceFilter = (tab: DatabaseWorkbenchTab, sourceKey: string) => {
  switch (sourceKey) {
    case 'instance_prod':
      if (tab === 'instances') query.environment = 'prod'
      return
    case 'instance_enabled':
      if (tab === 'instances') query.status = 'enabled'
      return
    case 'sql_denied_24h':
      if (tab === 'audit') auditQuery.status = 'denied'
      return
    case 'sql_failed_24h':
      if (tab === 'audit') auditQuery.status = 'failed'
      return
    case 'sql_high_risk_24h':
      if (tab === 'audit') auditQuery.riskLevel = 'high'
      return
  }
}

const normalizeWorkspaceTargetTab = (value: string): DatabaseWorkbenchTab =>
  databaseRouteText(value).toLowerCase() === 'capacity' ? 'diagnosis' : normalizeDatabaseTab(value)

const openInstanceWorkbench = async (row: any) => {
  const instanceId = Number(row?.id || 0)
  if (!instanceId) return
  navigatingDatabaseWorkspace = true
  try {
    instanceWorkbenchInstanceId.value = instanceId
    instanceWorkbenchVisible.value = true
    await nextTick()
    if (databaseRouteReady) await commitDatabaseRoute('replace', 'instances')
  } finally {
    navigatingDatabaseWorkspace = false
  }
}

const handleDatabaseWorkspaceNavigate = async (payload: { tab: string; instanceId?: number; sourceKey: string }) => {
  const targetTab = normalizeWorkspaceTargetTab(payload.tab)
  if (!hasDatabaseTabPermission(targetTab)) {
    ElMessage.warning(`无权访问「${databaseTabLabels[targetTab]}」`)
    return
  }

  const path = targetTab === 'diagnosis' ? '/monitor/databases' : targetTab === 'audit' ? '/audit/database-operations' : '/asset/databases'
  if (path !== route.path) {
    const selected = collectionStates.value.get(payload.instanceId || 0)
    applySafeOverviewSourceFilter(targetTab, payload.sourceKey)
    const query = normalizeDatabaseRouteQuery(route.query, targetTab, {
      ...currentDatabaseRoutePatch(targetTab),
      instanceId: payload.instanceId,
      databaseName: props.surface === 'monitor' ? diagnosisDatabaseName.value : undefined,
      schemaName: props.surface === 'monitor' ? undefined : currentDatabaseRoutePatch(targetTab).schemaName,
      panel: payload.sourceKey === 'capacity' ? 'capacity' : selected?.status === 'database_scope' ? 'sessions' : undefined
    })
    await router.push({ path, query })
    return
  }

  const previousTab = activeTab.value
  navigatingDatabaseWorkspace = true
  try {
    if (payload.sourceKey === 'instance-overview' && targetTab === 'query' && queryInstanceId.value !== payload.instanceId) {
      queryDatabaseName.value = ''
      querySchemaName.value = ''
    }
    applyInstanceContextToTab(targetTab, payload.instanceId)
    if (targetTab === 'diagnosis') {
      instanceDiagnosisPanel.value = normalizeInstanceDiagnosisPanel(payload.sourceKey === 'capacity' ? 'capacity' : 'overview')
      resetDiagnosisState()
    }
    applySafeOverviewSourceFilter(targetTab, payload.sourceKey)
    if (targetTab !== 'instances') instanceWorkbenchVisible.value = false
    activeTab.value = targetTab
    await nextTick()
    await commitDatabaseRoute('push', targetTab)
    if (previousTab === targetTab) await loadDatabaseTab(targetTab)
  } finally {
    navigatingDatabaseWorkspace = false
  }
}

const applyDatabaseRouteFilters = (tab: DatabaseWorkbenchTab) => {
  const instanceId = databaseRouteInstanceID(route.query.instanceId)
  const text = (key: string) => {
    const value = Array.isArray(route.query[key]) ? route.query[key][0] : route.query[key]
    return key === 'databaseName' && typeof value === 'string' ? value : databaseRouteText(value)
  }

  if (tab !== 'instances') instanceWorkbenchVisible.value = false
  switch (tab) {
    case 'instances':
      query.page = 1
      query.environment = text('environment')
      query.keyword = text('keyword')
      query.dbType = text('dbType')
      query.status = text('status')
      instanceWorkbenchInstanceId.value = instanceId
      instanceWorkbenchVisible.value = !!instanceId
      return
    case 'permissions':
      permissionQuery.page = 1
      permissionQuery.instanceId = instanceId
      permissionQuery.roleId = databaseRouteInstanceID(route.query.roleId)
      permissionQuery.keyword = text('keyword')
      return
    case 'schemas':
      metadataRouteSchemaName.value = text('schemaName')
      metadataRouteTableName.value = text('tableName')
      metadataObjectKind.value = ['tables', 'views', 'functions', 'sequences', 'extensions'].includes(text('objectKind')) ? text('objectKind') as ObjectGroup : 'tables'
      metadataObjectOid.value = databaseRouteInstanceID(route.query.objectOid)
      metadataRequestedLocation.value = { schemaName: metadataRouteSchemaName.value, name: metadataRouteTableName.value || undefined, kind: metadataObjectKind.value, oid: metadataObjectOid.value }
      metadataInstanceId.value = instanceId
      metadataDatabaseName.value = text('databaseName')
      metadataBrowseMode.value = text('browseMode') === 'live' ? 'live' : text('browseMode') === 'snapshot' || text('schemaName') || text('tableName') ? 'snapshot' : 'live'
      selectedSchema.value = metadataRouteSchemaName.value
      selectedTable.value = undefined
      return
    case 'query':
      queryInstanceId.value = instanceId
      queryDatabaseName.value = text('databaseName')
      querySchemaName.value = text('schemaName')
      return
    case 'diagnosis': {
      const panel = normalizeInstanceDiagnosisPanel(text('panel'), instanceOptions.value.find(item => item.id === instanceId)?.dbType)
      const database = text('databaseName')
      if (diagnosisInstanceId.value !== instanceId || instanceDiagnosisPanel.value !== panel || diagnosisDatabaseName.value !== database) {
        resetDiagnosisState()
      }
      diagnosisInstanceId.value = instanceId
      diagnosisDatabaseName.value = database
      capacityRange.value = text('range') || '7d'
      const performanceRange = text('performanceRange')
      diagnosisPerformanceRange.value = instancePerformanceRanges.find(range => range === performanceRange) || '1h'
      instanceDiagnosisPanel.value = panel
      return
    }
    case 'topology':
      topologyInstanceId.value = instanceId
      return
    case 'audit':
      auditQuery.page = 1
      auditQuery.instanceId = instanceId
      auditQuery.databaseName = text('databaseName')
      auditQuery.action = text('action')
      auditQuery.status = text('status')
      auditQuery.riskLevel = text('riskLevel')
      auditQuery.sqlType = text('sqlType')
      auditQuery.keyword = text('keyword')
  }
}

const clearDatabaseTabRouteFilters = (tab: DatabaseWorkbenchTab) => {
  switch (tab) {
    case 'instances':
      query.page = 1
      query.environment = ''
      query.keyword = ''
      query.dbType = ''
      query.status = ''
      instanceWorkbenchInstanceId.value = undefined
      instanceWorkbenchVisible.value = false
      return
    case 'permissions':
      permissionQuery.page = 1
      permissionQuery.instanceId = undefined
      permissionQuery.roleId = undefined
      permissionQuery.keyword = ''
      return
    case 'schemas':
      clearMetadataLocation()
      metadataInstanceId.value = undefined
      metadataDatabaseName.value = ''
      return
    case 'query':
      queryInstanceId.value = undefined
      querySchemaName.value = ''
      return
    case 'diagnosis':
      diagnosisInstanceId.value = undefined
      capacityRange.value = '7d'
      diagnosisPerformanceRange.value = '1h'
      instanceDiagnosisPanel.value = 'overview'
      return
    case 'topology':
      topologyInstanceId.value = undefined
      return
    case 'audit':
      auditQuery.page = 1
      auditQuery.instanceId = undefined
      auditQuery.databaseName = ''
      auditQuery.action = ''
      auditQuery.status = ''
      auditQuery.riskLevel = ''
      auditQuery.sqlType = ''
      auditQuery.keyword = ''
  }
}

const restoreSchemaSelectionFromRoute = async () => {
  await nextTick()
  if (metadataRequestedLocation.value) await metadataWorkbench.value?.reveal(metadataRequestedLocation.value)
}

const loadDatabaseTab = async (tab: DatabaseWorkbenchTab) => {
  if (tab === 'instances') {
    await loadInstances()
    return
  }
  if (tab === 'schemas') {
    restoringDatabaseSchemaRoute = true
    try {
      await ensureInstanceOptionsLoaded()
      await ensureMetadataInstance()
      await restoreSchemaSelectionFromRoute()
    } finally {
      restoringDatabaseSchemaRoute = false
      syncDatabaseStateToURL('schemas')
    }
    return
  }
  if (tab === 'query') {
    await ensureInstanceOptionsLoaded()
    await ensureQueryInstance()
    return
  }
  if (tab === 'diagnosis') {
    await ensureInstanceOptionsLoaded()
    await ensureDiagnosisInstance()
    return
  }
  if (tab === 'topology') {
    await ensureInstanceOptionsLoaded()
    await ensureTopologyInstance()
    return
  }
  if (tab === 'permissions') {
    if (!isDatabaseTabVisible('permissions')) return
    await Promise.all([ensureRolesLoaded(), ensureInstanceOptionsLoaded(), loadInstancePermissions()])
    return
  }
  if (tab === 'audit') {
    await ensureInstanceOptionsLoaded()
    await loadQueryAudits()
  }
}

const applyDatabaseRouteFromURL = async (options: { normalizeURL?: boolean; warnUnauthorized?: boolean } = {}) => {
  const sequence = ++databaseRouteApplySequence
  const routeSignature = databaseRouteSignature(route.query as DatabaseRouteQuery)
  const locallyCommitted = pendingDatabaseRouteSignatures.delete(routeSignature)
  const requestedValue = route.query.tab || surfaceTab
  const requestedTab = normalizeDatabaseTab(requestedValue)
  const visibleTabs = visibleDatabaseTabs.value
  const resolved = uiPermissionsLoaded.value
    ? resolveVisibleDatabaseTab(requestedValue, visibleTabs)
    : { tab: 'instances' as DatabaseWorkbenchTab, redirected: requestedTab !== 'instances' }
  const targetTab = resolved.tab
  const retiredTab = requestedValue === 'backup' || requestedValue === 'inspection'
  const unauthorized = uiPermissionsLoaded.value && !uiPermissionsFailed.value && (retiredTab || !visibleTabs.includes(requestedTab))
  const wasReady = databaseRouteReady
  const previousTab = activeTab.value
  if (props.surface !== 'asset' && uiPermissionsLoaded.value && !visibleTabs.length) return

  applyingDatabaseRoute = true
  try {
    if (unauthorized) clearDatabaseTabRouteFilters(targetTab)
    else if (!(locallyCommitted && targetTab === 'schemas')) applyDatabaseRouteFilters(uiPermissionsLoaded.value ? targetTab : requestedTab)
    if (uiPermissionsLoaded.value) activeTab.value = targetTab
    await nextTick()
  } finally {
    if (sequence === databaseRouteApplySequence) applyingDatabaseRoute = false
  }
  if (sequence !== databaseRouteApplySequence) return

  databaseRouteReady = uiPermissionsLoaded.value
  if (unauthorized && options.warnUnauthorized && !unauthorizedTabWarningShown) {
    unauthorizedTabWarningShown = true
    ElMessage.warning(`无权访问目标页签，已切换到「${databaseTabLabels[targetTab]}」`)
  }

  const normalizedPatch = currentDatabaseRoutePatch(targetTab)
  if (unauthorized) normalizedPatch.instanceId = undefined
  if (databaseRouteReady && (options.normalizeURL || resolved.redirected)) {
    await commitDatabaseRoute('replace', targetTab, normalizedPatch)
  }
  if (wasReady && !locallyCommitted && previousTab === targetTab) {
    await loadDatabaseTab(targetTab)
  }
}

const syncDatabaseStateToURL = (tab: DatabaseWorkbenchTab) => {
  if (!databaseRouteReady || applyingDatabaseRoute || navigatingDatabaseWorkspace || activeTab.value !== tab) return
  void commitDatabaseRoute('replace', tab)
}

watch(
  () => databaseRouteSignature(route.query as DatabaseRouteQuery),
  () => { void applyDatabaseRouteFromURL({ warnUnauthorized: true }) },
  { immediate: true }
)

watch(
  () => [query.environment, query.keyword, query.dbType, query.status, instanceWorkbenchVisible.value, instanceWorkbenchInstanceId.value],
  () => syncDatabaseStateToURL('instances')
)
watch(
  () => [permissionQuery.instanceId, permissionQuery.roleId, permissionQuery.keyword],
  () => syncDatabaseStateToURL('permissions')
)
watch(
  () => [metadataInstanceId.value, metadataDatabaseName.value, selectedSchema.value, metadataRouteTableName.value, metadataBrowseMode.value, metadataObjectKind.value, metadataObjectOid.value],
  () => syncDatabaseStateToURL('schemas')
)
watch(
  () => [queryInstanceId.value, queryDatabaseName.value, querySchemaName.value],
  () => syncDatabaseStateToURL('query')
)
watch(
  () => [queryInstanceId.value, queryDatabaseName.value, querySchemaName.value],
  () => { queryContextVersion++; clearQueryConsoleState() },
  { flush: 'sync' }
)
watch(querySQL, () => { queryContextVersion++; clearWriteConsoleState() }, { flush: 'sync' })
watch(
  () => [diagnosisInstanceId.value, capacityRange.value, diagnosisDatabaseName.value, instanceDiagnosisPanel.value, diagnosisPerformanceRange.value],
  () => syncDatabaseStateToURL('diagnosis')
)
watch(
  () => topologyInstanceId.value,
  () => syncDatabaseStateToURL('topology')
)
watch(
  () => [auditQuery.instanceId, auditQuery.databaseName, auditQuery.action, auditQuery.status, auditQuery.riskLevel, auditQuery.sqlType, auditQuery.keyword],
  () => syncDatabaseStateToURL('audit')
)

watch(activeTab, async (tab) => {
  if (uiPermissionsLoaded.value && !isDatabaseTabVisible(tab)) {
    const fallbackTab = visibleDatabaseTabs.value[0] || 'instances'
    if (!unauthorizedTabWarningShown) {
      unauthorizedTabWarningShown = true
      ElMessage.warning(`无权访问「${databaseTabLabels[tab]}」，已切换到「${databaseTabLabels[fallbackTab]}」`)
    }
    applyingDatabaseRoute = true
    clearDatabaseTabRouteFilters(fallbackTab)
    activeTab.value = fallbackTab
    await nextTick()
    applyingDatabaseRoute = false
    await commitDatabaseRoute('replace', fallbackTab)
    return
  }
  if (databaseRouteReady && !applyingDatabaseRoute && !navigatingDatabaseWorkspace) {
    await commitDatabaseRoute('push', tab)
  }
  await loadDatabaseTab(tab)
})

watch(canUseQueryUnlimitedRows, (canUse) => {
  if (!canUse && queryUnlimitedRows.value) {
    queryUnlimitedRows.value = false
  }
})

watch([isRedisQueryInstance, canWriteCurrentQueryInstance, canDDLCurrentQueryInstance], ([isRedis, canWrite, canDDL]) => {
  if (isRedis && queryConsoleMode.value !== 'read') {
    queryConsoleMode.value = 'read'
    return
  }
  if (queryConsoleMode.value === 'write' && !canWrite) {
    queryConsoleMode.value = 'read'
    return
  }
  if (queryConsoleMode.value === 'ddl' && !canDDL) {
    queryConsoleMode.value = 'read'
  }
})

watch(
  () => [
    diagnosisInstanceId.value,
    capacityRange.value,
    capacityTrend.value?.collectedAt || '',
    capacityTrendPoints.value.length,
    capacityLoading.value,
    instanceDiagnosisPanel.value,
    activeTab.value
  ],
  () => {
    if (!capacityLoading.value) {
      renderCapacityChart()
    }
  },
  { flush: 'post' }
)

const loadCollectionStates = async () => {
  if (!hasDatabaseTabPermission('diagnosis')) return
  try {
    const rows = await listDatabaseMonitoringInstances()
    collectionStates.value = new Map(rows.map(row => [row.id, row]))
  } catch {
    collectionStates.value = new Map()
  }
}

let pendingDatabasePrefill: { dbType: string; host: string; port: number; name: string } | null = null

const captureDatabasePrefillFromRoute = () => {
  if (props.surface !== 'asset') return
  const flag = Array.isArray(route.query.prefillCreate) ? route.query.prefillCreate[0] : route.query.prefillCreate
  if (flag !== '1') return
  const qStr = (k: string) => {
    const v = Array.isArray(route.query[k]) ? route.query[k][0] : route.query[k]
    return typeof v === 'string' ? v.trim() : ''
  }
  const p = Number(qStr('prefillPort'))
  pendingDatabasePrefill = {
    dbType: qStr('prefillDbType'),
    host: qStr('prefillHost'),
    port: Number.isInteger(p) && p > 0 && p <= 65535 ? p : 0,
    name: qStr('prefillName')
  }
}

const applyCapturedDatabasePrefill = async () => {
  if (!pendingDatabasePrefill) return
  const payload = pendingDatabasePrefill
  pendingDatabasePrefill = null
  const nextQuery: Record<string, any> = { ...route.query }
  delete nextQuery.prefillCreate
  delete nextQuery.prefillDbType
  delete nextQuery.prefillHost
  delete nextQuery.prefillPort
  delete nextQuery.prefillName
  await router.replace({ path: route.path, query: nextQuery })
  await openInstanceDialog()
  if (payload.dbType) {
    form.dbType = payload.dbType
    form.port = payload.port || defaultPort(payload.dbType)
  } else if (payload.port) {
    form.port = payload.port
  }
  if (payload.host) form.host = payload.host
  if (payload.name) form.name = payload.name
}

watch(
  () => route.query.prefillCreate,
  () => {
    captureDatabasePrefillFromRoute()
    if (uiPermissionsLoaded.value && pendingDatabasePrefill) {
      void applyCapturedDatabasePrefill()
    }
  },
  { immediate: true }
)

onMounted(async () => {
  captureDatabasePrefillFromRoute()
  if (props.surface !== 'asset') {
    window.addEventListener('resize', resizeCapacityChart)
    await loadUIPermissions()
    if (isDatabaseTabVisible(surfaceTab)) await loadDatabaseTab(surfaceTab)
    return
  }
  window.addEventListener('resize', resizeCapacityChart)
  document.addEventListener('click', handleDocumentClick)
  loadQueryFavorites()
  await Promise.all([loadSupportedTypes(), loadUIPermissions(), loadDatabaseWriteConfig(), loadInstances()])
  await applyCapturedDatabasePrefill()
  void loadCollectionStates()
  scheduleDatabaseWarmup()
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', resizeCapacityChart)
  document.removeEventListener('click', handleDocumentClick)
  if (databaseWarmupTimer !== undefined) {
    window.clearTimeout(databaseWarmupTimer)
    databaseWarmupTimer = undefined
  }
  capacityChart?.dispose()
  capacityChart = null
})
</script>

<style scoped>
.database-single-view > :deep(.el-tabs__header) { display: none; }
.database-nav-link { color: var(--el-color-primary); font-size: 14px; font-weight: 600; }
.database-nav-link:hover { text-decoration: underline; }
.collection-time { color: var(--el-text-color-secondary); font-size: 12px; font-weight: 400; }
.database-page {
  padding: 24px;
  background: #f5f7fa;
  min-height: 100vh;
}

.database-asset-page {
  padding: 0;
  background: transparent;
  min-height: 0;
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 20px;
  background: #ffffff;
  padding: 24px;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-title-group {
  display: flex;
  align-items: center;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 12px;
  background: linear-gradient(135deg, #0f766e, #0ea5e9);
  color: #ffffff;
  font-size: 24px;
}

.page-title {
  margin: 0 0 6px;
  font-size: 24px;
  font-weight: 600;
  color: #1f2937;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.main-tabs {
  background: #ffffff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  padding: 0 24px 24px;
}

.reset-btn {
  background: #ffffff;
  border-color: #dcdfe6;
  color: #606266;
}

.modern-table {
  width: 100%;
}

.pagination-container {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

.instance-name {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-weight: 600;
  color: #1f2937;
}

.instance-workbench-trigger {
  margin: 0;
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: #0f766e;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.instance-workbench-trigger:hover {
  color: #0ea5e9;
  text-decoration: underline;
}

.instance-workbench-trigger:focus-visible {
  outline: 2px solid #0ea5e9;
  outline-offset: 3px;
  border-radius: 2px;
}

.capacity-summary-cell {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-width: 0;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  color: #374151;
}

.field-tip {
  margin-top: 6px;
  line-height: 1.5;
  font-size: 12px;
  color: #909399;
}

.field-tip-warning {
  color: #b88230;
}

.field-tip-danger {
  color: #f56c6c;
}

.backup-scope-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

.backup-scope-option span:last-child {
  color: #909399;
  font-size: 12px;
}

.type-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.port-input {
  width: 100%;
  min-width: 170px;
}

.metadata-browser > .metadata-toolbar { padding: 12px 14px; gap: 12px; flex-wrap: wrap; background: var(--el-bg-color); border-color: var(--el-border-color-light); }
.metadata-browser > .metadata-toolbar .metadata-selector { flex: 1; min-width: 0; }
.metadata-browser .metadata-instance-select { width: min(320px, 100%); }
.metadata-browser .relation-panel { margin: 0; border: 0; padding: 0; }

.metadata-browser {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.metadata-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.metadata-selector {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.toolbar-label {
  font-size: 13px;
  font-weight: 600;
  color: #4b5563;
}

.metadata-instance-select {
  width: 360px;
}

.metadata-empty {
  padding: 52px 0;
  background: #ffffff;
  border: 1px dashed #d1d5db;
  border-radius: 8px;
}

.panel-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 14px;
  font-size: 15px;
  font-weight: 700;
  color: #111827;
}

.detail-panel-heading {
  display: flex;
  align-items: center;
  gap: 8px;
}

.table-name-cell { display: flex; align-items: center; gap: 8px; }
.table-name-cell span:first-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.metadata-table :deep(.el-table__row) {
  cursor: pointer;
}

.metadata-context-menu {
  position: fixed;
  z-index: 3000;
  min-width: 150px;
  padding: 6px;
  background: #ffffff;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  box-shadow: 0 12px 28px rgba(15, 23, 42, 0.16);
}

.metadata-context-menu-item {
  display: block;
  width: 100%;
  padding: 8px 10px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: #111827;
  font-size: 13px;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
}

.metadata-context-menu-item:hover:not(:disabled) {
  background: #eff6ff;
  color: #2563eb;
}

.metadata-context-menu-item:disabled {
  color: #9ca3af;
  cursor: not-allowed;
}

.table-overview-cards {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 12px;
}

.table-overview-card {
  padding: 12px 14px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.table-overview-card strong {
  color: #111827;
  font-size: 16px;
}

.relation-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.relation-summary,
.relation-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.relation-filter-select {
  width: 130px;
}

.relation-panel {
  padding: 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.relation-panel-title {
  margin-bottom: 12px;
}

.relation-toolbar-wide {
  margin-bottom: 12px;
  padding-bottom: 0;
}

.relation-current-table {
  min-width: 0;
  color: #6b7280;
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.relation-mini-graph {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 170px minmax(0, 1fr);
  align-items: center;
  gap: 12px;
  min-height: 118px;
  margin-bottom: 12px;
  padding: 12px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.relation-mini-graph-wide {
  grid-template-columns: minmax(220px, 1fr) 220px minmax(220px, 1fr);
}

.relation-graph-column {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.relation-graph-title {
  color: #6b7280;
  font-size: 12px;
}

.relation-node {
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid #bfdbfe;
  border-radius: 6px;
  background: #eff6ff;
  color: #1f2937;
  font-size: 12px;
  line-height: 1.35;
  overflow: hidden;
  text-align: center;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.relation-node-related {
  cursor: pointer;
}

.relation-node-related:hover {
  border-color: #60a5fa;
  color: #2563eb;
}

.relation-node-current {
  display: flex;
  flex-direction: column;
  gap: 4px;
  background: #ecfdf5;
  border-color: #86efac;
}

.relation-node-current span {
  overflow: hidden;
  color: #6b7280;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.relation-table {
  margin-top: 2px;
}

.relation-table-wide {
  margin-top: 12px;
}

.relation-impact-text {
  margin-left: 6px;
  color: #4b5563;
}

.relation-sql-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  margin-top: 14px;
}

.relation-sql-block {
  margin-top: 0;
}

.relation-sql-block pre {
  min-height: 94px;
  max-height: 210px;
}

.query-console {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.query-safety-alert :deep(.el-alert__title) {
  line-height: 1.5;
}

.query-context-panel {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 14px;
  padding: 14px 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.query-context-selects {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  flex: 1;
  min-width: 0;
}

.query-field {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.query-instance-field {
  flex: 1;
  min-width: 320px;
}

.query-field-label {
  flex: 0 0 auto;
  color: #4b5563;
  font-size: 13px;
  font-weight: 600;
}

.query-select {
  width: 300px;
}

.query-instance-field .query-select {
  width: min(520px, 100%);
}

.query-schema-select {
  width: 240px;
}

.query-context-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

.query-endpoint {
  max-width: 360px;
  overflow: hidden;
  color: #374151;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.query-workbench {
  position: relative;
  display: block;
  padding-right: 336px;
}

.query-editor-panel,
.query-side-card,
.query-result-panel {
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.query-editor-panel,
.query-result-panel {
  padding: 16px;
}

.query-side-panel {
  position: absolute;
  top: 0;
  right: 0;
  display: flex;
  flex-direction: column;
  gap: 14px;
  width: 320px;
}

.query-side-card {
  padding: 14px;
}

.query-panel-header,
.query-result-header,
.query-policy-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.query-panel-header,
.query-result-header {
  margin-bottom: 12px;
}

.query-panel-header h3,
.query-result-header h3 {
  margin: 2px 0 0;
  color: #111827;
  font-size: 16px;
  font-weight: 650;
}

.query-section-eyebrow {
  color: #6b7280;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0;
}

.query-mode-control,
.query-result-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}

.query-action-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
  padding: 10px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.query-prod-alert {
  margin-bottom: 12px;
}

.query-number {
  width: 130px;
}

.query-option-label {
  color: #4b5563;
  font-size: 13px;
  font-weight: 600;
}

.sql-editor :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  line-height: 1.6;
  color: #111827;
  background: #fbfdff;
  border-color: #d7dde6;
  min-height: 312px;
}

.mono-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  line-height: 1.6;
  color: #111827;
}

.query-hints {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
  color: #6b7280;
  font-size: 13px;
}

.query-side-title {
  color: #111827;
  font-size: 14px;
  font-weight: 650;
}

.query-side-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.query-param-list,
.query-policy-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-top: 12px;
}

.query-param-item,
.query-policy-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 32px;
}

.query-param-switch {
  justify-content: flex-start;
}

.query-policy-card {
  background: #fffaf3;
  border-color: #fed7aa;
}

.query-policy-row span {
  color: #374151;
  font-size: 13px;
  font-weight: 600;
}

.query-policy-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 2px;
}

.query-side-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 10px;
}

.query-side-list-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 8px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.query-side-item-main {
  flex: 1;
  min-width: 0;
  cursor: pointer;
}

.query-side-item-main strong,
.query-side-item-main span {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.query-side-item-main strong {
  color: #111827;
  font-size: 12px;
  font-weight: 650;
}

.query-side-item-main span {
  margin-top: 4px;
  color: #6b7280;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
}

.query-result-panel {
  margin-right: 336px;
  min-height: 180px;
}

.query-result {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.write-meta-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.query-result-tabs {
  margin-top: 2px;
}

.query-result-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
  color: #6b7280;
  font-size: 13px;
}

.query-audit-descriptions {
  width: 100%;
}

.explain-summary {
  margin-bottom: 12px;
}

.result-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.summary-card {
  min-width: 118px;
  padding: 12px 14px;
  background: #f9fafb;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.summary-label {
  display: block;
  margin-bottom: 4px;
  font-size: 12px;
  color: #6b7280;
}

.summary-card strong {
  color: #111827;
  font-size: 16px;
}

.executed-sql-alert {
  word-break: break-all;
}

.query-result-table {
  width: 100%;
}

.query-cell {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}

.query-cell-copyable {
  cursor: pointer;
}

.query-cell-copyable:hover {
  color: #2563eb;
}

.query-history-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 16px;
}

.query-history-input {
  width: 320px;
}

.query-history-tip {
  margin-top: 12px;
  color: #6b7280;
  font-size: 13px;
}

.diagnosis-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.diagnosis-content {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.diagnosis-cards {
  margin-bottom: 0;
}

.diagnosis-metric-cards {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.capacity-summary-cards {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.diagnosis-card-desc {
  margin-top: 6px;
  color: #6b7280;
  font-size: 12px;
  line-height: 1.5;
}

.diagnosis-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.instance-diagnosis-tabs { flex-wrap: wrap; }
.diagnosis-grid-wide { grid-template-columns: minmax(0, 1fr); }

.diagnosis-section {
  min-height: 460px;
  padding: 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.capacity-section {
  min-height: 0;
}

.capacity-chart-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 12px;
  margin-bottom: 12px;
}

.capacity-chart-header {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.capacity-chart-title {
  display: flex;
  flex-direction: column;
  gap: 4px;
  color: #0f172a;
  font-size: 14px;
  font-weight: 700;
}

.capacity-chart-meta {
  color: #64748b;
  font-size: 12px;
  font-weight: 500;
}

.capacity-chart-body {
  min-height: 320px;
  padding: 8px 4px 0;
  background: linear-gradient(180deg, #f8fbff 0%, #ffffff 100%);
  border: 1px solid #e2e8f0;
  border-radius: 10px;
}

.capacity-chart-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 320px;
}

.capacity-chart {
  width: 100%;
  height: 320px;
}

.diagnosis-alert {
  margin-bottom: 12px;
}

.inspection-detail {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.inspection-section-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.topology-section {
  padding: 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.topology-detail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 18px;
}
.backup-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.backup-card {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 16px;
  background: #ffffff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.backup-workbench-card {
  order: 1;
}

.backup-support-card {
  order: 2;
}

.backup-overview-summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0;
  overflow: hidden;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #ffffff;
}

.backup-summary-metric {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 6px;
  padding: 14px 16px;
  border-left: 1px solid #e5e7eb;
}

.backup-summary-metric:first-child {
  border-left: 0;
}

.backup-summary-metric strong {
  overflow: hidden;
  color: #111827;
  font-size: 20px;
  line-height: 1.2;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.backup-summary-label {
  color: #6b7280;
  font-size: 12px;
}

.backup-summary-help {
  overflow: hidden;
  color: #6b7280;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.backup-summary-metric.is-success {
  box-shadow: inset 3px 0 0 #67c23a;
}

.backup-summary-metric.is-warning {
  box-shadow: inset 3px 0 0 #e6a23c;
}

.backup-summary-metric.is-danger {
  box-shadow: inset 3px 0 0 #f56c6c;
}

.backup-summary-metric.is-neutral {
  box-shadow: inset 3px 0 0 #909399;
}

.backup-risk-strip {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.backup-risk-strip-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid #fde2e2;
  border-radius: 8px;
  background: #fef2f2;
}

.backup-risk-strip-main {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 8px;
  color: #4b5563;
  font-size: 13px;
}

.backup-risk-strip-main span:last-child {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.backup-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 16px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.backup-toolbar-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.backup-risk-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-top: 6px;
  line-height: 1.5;
}

.backup-task-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 6px;
}

.backup-inline-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.pitr-tabs {
  width: 100%;
}

.pitr-sub-toolbar {
  margin-bottom: 12px;
  padding: 12px;
}

.advanced-resource-health-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
}

.advanced-resource-health-card {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #ffffff;
  text-align: left;
  cursor: pointer;
}

.advanced-resource-health-card:hover,
.advanced-resource-health-card.is-active {
  border-color: #93c5fd;
  background: #f8fbff;
}

.advanced-resource-health-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  color: #111827;
  font-size: 13px;
  font-weight: 600;
}

.advanced-resource-health-card strong {
  color: #111827;
  font-size: 22px;
  line-height: 1;
}

.advanced-resource-health-meta {
  overflow: hidden;
  color: #6b7280;
  font-size: 12px;
  line-height: 1.5;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.advanced-resource-issue-panel {
  padding: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #ffffff;
}

.advanced-resource-issue-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 10px;
}

.advanced-resource-issue-heading span {
  display: block;
  color: #111827;
  font-weight: 600;
}

.advanced-resource-issue-heading small {
  display: block;
  margin-top: 4px;
  color: #6b7280;
  font-size: 12px;
}

.advanced-resource-layout {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: 14px;
  align-items: start;
}

.advanced-resource-nav {
  display: flex;
  flex-direction: column;
  gap: 12px;
  position: sticky;
  top: 76px;
  padding: 12px;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  background: #ffffff;
}

.advanced-resource-nav-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.advanced-resource-nav-title {
  color: #6b7280;
  font-size: 12px;
  font-weight: 600;
}

.advanced-resource-nav-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 8px 10px;
  color: #374151;
  font-size: 13px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  cursor: pointer;
}

.advanced-resource-nav-item:hover,
.advanced-resource-nav-item.is-active {
  color: #1d4ed8;
  border-color: #bfdbfe;
  background: #eff6ff;
}

.advanced-resource-detail {
  min-width: 0;
}

.advanced-resource-tabs :deep(.el-tabs__header) {
  display: none;
}

.compact-resource-table {
  margin-top: 4px;
}

.permission-tag-list {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.permission-checkbox-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(120px, 1fr));
  gap: 8px 16px;
  width: 100%;
}

.backup-dialog-alert {
  margin-bottom: 16px;
}

.backup-dialog-alert.compact-alert {
  margin-top: 8px;
  margin-bottom: 0;
}

.enable-protection-recommendation {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-height: 32px;
  color: #4b5563;
  line-height: 1.5;
}

.wizard-primary-section {
  padding: 14px 14px 2px;
  margin-bottom: 14px;
  border: 1px solid #dbeafe;
  border-radius: 8px;
  background: #f8fbff;
}

.wizard-section-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 14px;
}

.wizard-section-heading span {
  color: #111827;
  font-weight: 600;
}

.wizard-section-heading small {
  max-width: 70%;
  color: #6b7280;
  font-size: 12px;
  line-height: 1.5;
  text-align: right;
}

.wizard-advanced-collapse {
  margin-bottom: 14px;
  border-top: 1px solid #e5e7eb;
  border-bottom: 1px solid #e5e7eb;
}

.wizard-advanced-collapse :deep(.el-collapse-item__header) {
  color: #4b5563;
  font-weight: 500;
}

.wizard-advanced-collapse :deep(.el-collapse-item__content) {
  padding-top: 14px;
  padding-bottom: 4px;
}

.backup-task-dialog :deep(.el-dialog__body) {
  max-height: calc(100vh - 180px);
  overflow-y: auto;
}

.postgres-barman-wizard-dialog :deep(.el-dialog__body) {
  max-height: calc(100vh - 180px);
  overflow-y: auto;
}

.postgres-barman-wizard-switch-row :deep(.el-form-item__content) {
  min-width: 180px;
}

.backup-summary-descriptions,
.backup-preview-table {
  margin-bottom: 14px;
}

.backup-preview-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 14px 0;
}

.backup-inline-alert {
  margin: 0;
}

.protection-detail-drawer :deep(.el-drawer__body) {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.protection-detail-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.protection-detail-timeline {
  display: flex;
  flex-direction: column;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  overflow: hidden;
}

.protection-detail-timeline > div {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr);
  gap: 12px;
  padding: 10px 12px;
  border-top: 1px solid #e5e7eb;
}

.protection-detail-timeline > div:first-child {
  border-top: 0;
}

.protection-detail-timeline span {
  color: #6b7280;
}

.protection-detail-timeline strong {
  min-width: 0;
  overflow: hidden;
  color: #111827;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.protection-detail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 4px;
}

.restore-assertions {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
}

.restore-assertions-header,
.restore-assertion-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.restore-empty-tip {
  color: #909399;
  font-size: 12px;
}

.restore-runtime-checks {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}

.restore-assertion-item {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.restore-assertion-toolbar {
  color: #4b5563;
  font-size: 13px;
  font-weight: 600;
}

.restore-assertion-fields {
  width: 100%;
}

.assertion-number {
  width: 100%;
}

.form-number-full {
  width: 100%;
}

.permission-mode-alert {
  margin-bottom: 14px;
}

.permission-readonly-note {
  margin: 0 0 12px;
  font-size: 13px;
  color: #606266;
}

.audit-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.audit-search-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  padding: 16px;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.audit-search-input {
  width: 320px;
}

.audit-select {
  width: 150px;
}

.audit-sql-block {
  margin-top: 16px;
}

.write-confirm-dialog {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.write-confirm-desc {
  margin-top: 4px;
}

.write-confirm-form {
  max-width: none;
}

.audit-sql-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
  font-size: 14px;
  font-weight: 700;
  color: #111827;
}

.audit-sql-block pre {
  max-height: 320px;
  margin: 0;
  padding: 14px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
  background: #111827;
  border-radius: 8px;
  color: #e5e7eb;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  line-height: 1.6;
}

.ddl-block pre {
  max-height: 460px;
}

.pitr-state-stack {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.muted-text {
  color: #6b7280;
}

.storage-posture-current {
  margin-top: 8px;
  padding: 10px 12px;
  color: #4b5563;
  background: #f8fafc;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  line-height: 1.6;
}

.storage-posture-detail {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.storage-posture-checks {
  margin-top: 4px;
}

.runner-config-section {
  margin-top: 16px;
}

.runner-config-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  font-weight: 700;
  color: #1f2937;
}

.runner-tool-section {
  margin: 16px 0;
}

.runner-tool-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.runner-tool-script-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 4px 0 14px;
}

.runner-tool-script-textarea {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
}

.restore-job-detail {
  display: flex;
  flex-direction: column;
  gap: 18px;
  max-height: 70vh;
  overflow-y: auto;
}

.restore-job-detail-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.restore-job-timeline {
  padding-top: 6px;
}

.restore-step-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.restore-step-name {
  font-weight: 600;
  color: #1f2937;
}

.pitr-catalog-meta,
.pitr-wal-meta {
  display: flex;
  flex-direction: column;
  gap: 2px;
  line-height: 1.45;
  font-size: 12px;
  color: #4b5563;
}

.pitr-wal-stream-card {
  margin-bottom: 16px;
  padding: 12px 14px;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #ffffff;
}

.pitr-wal-stream-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}

.pitr-wal-stream-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 600;
  color: #1f2937;
}

.pitr-wal-stream-stats {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: #4b5563;
}

.pitr-wal-stream-empty {
  padding: 24px 0;
}

.inline-control-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.inline-control-row .el-input {
  flex: 1;
  min-width: 0;
}

@media (max-width: 900px) {
  .page-header,
  .metadata-toolbar,
  .backup-toolbar,
  .relation-toolbar,
  .relation-panel-title {
    flex-direction: column;
    align-items: stretch;
  }

  .metadata-instance-select,
  .query-select,
  .query-number,
  .query-history-input,
  .audit-search-input,
  .audit-select,
  .port-input {
    width: 100%;
    min-width: 0;
  }

  .relation-mini-graph-wide {
    grid-template-columns: 1fr;
  }

  .relation-current-table {
    white-space: normal;
  }

  .diagnosis-grid,
  .inspection-section-grid,
  .table-overview-cards,
  .diagnosis-metric-cards,
  .capacity-summary-cards,
  .backup-overview-summary,
  .advanced-resource-health-grid,
  .advanced-resource-layout {
    grid-template-columns: 1fr;
  }

  .advanced-resource-nav {
    position: static;
  }

  .backup-summary-metric {
    border-top: 1px solid #e5e7eb;
    border-left: 0;
  }

  .backup-summary-metric:first-child {
    border-top: 0;
  }

  .capacity-chart-body,
  .capacity-chart {
    min-height: 260px;
    height: 260px;
  }

  .query-workbench {
    padding-right: 0;
  }

  .query-side-panel {
    position: static;
    width: 100%;
    margin-top: 16px;
  }

  .query-result-panel {
    margin-right: 0;
  }

  .query-context-panel,
  .query-panel-header,
  .query-result-header,
  .query-policy-header {
    align-items: stretch;
    flex-direction: column;
  }

  .query-context-selects,
  .query-field,
  .query-instance-field,
  .query-mode-control,
  .query-result-status {
    width: 100%;
  }

  .query-field {
    align-items: stretch;
    flex-direction: column;
  }

  .query-context-tags,
  .query-mode-control,
  .query-result-status {
    justify-content: flex-start;
  }

.query-param-item,
.query-policy-row {
  align-items: stretch;
  flex-direction: column;
}
}
</style>

<style scoped>
.query-editor-tabs { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; }
.query-editor-tab { display: flex; align-items: center; gap: 4px; }
</style>
