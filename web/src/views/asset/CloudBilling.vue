<template>
  <div>
    <AssetPageHeader title="费用管理" description="查看云资源与 API 服务费用">
      <template #icon><el-icon><Money /></el-icon></template>
      <template #actions>
        <el-button :loading="loading" @click="loadAll">
          <el-icon><Refresh /></el-icon>
          刷新数据
        </el-button>
        <el-button @click="openAmapBillingSourcePanel">
          费用数据源
        </el-button>
        <el-button :loading="detailSyncing" :disabled="availableAliyunAccounts.length === 0" @click="openAliyunDetailSyncDialog">
          补全阿里云账单日
        </el-button>
        <el-button @click="openAliyunOSSSourceDialog">
          账单详单来源
        </el-button>
        <el-button type="success" :disabled="enabledOssSources.length === 0" @click="openAliyunOSSImportDialog">
          从 OSS 导入时间
        </el-button>
        <el-button class="asset-primary-action" :icon="Connection" :loading="syncing" @click="openSyncDialog">同步云账单</el-button>
      </template>
    </AssetPageHeader>

    <el-alert
      class="billing-notice"
      title="费用数据由供应商出账节奏决定，当前月金额可能变化；云资源账单可关联主机，高德等 API 服务账单将按产品、Key 别名和项目归属展示。系统不会用产品或金额猜测补齐。"
      type="info"
      :closable="false"
      show-icon
    />

    <div class="asset-filter-bar">
      <div class="asset-filter-fields">
        <el-date-picker
          v-model="filters.billingMonth"
          type="month"
          value-format="YYYY-MM"
          format="YYYY 年 MM 月"
          placeholder="选择账期"
          class="asset-filter-select"
          :clearable="false"
        />
        <el-select v-model="filters.provider" clearable placeholder="全部供应商" class="asset-filter-select" @change="handleProviderFilterChange">
          <el-option label="阿里云" value="aliyun" />
          <el-option label="腾讯云" value="tencent" />
          <el-option label="高德开放平台" value="amap" />
        </el-select>
        <el-select v-if="filters.provider !== 'amap'" v-model="filters.accountId" clearable filterable placeholder="全部云账号" class="asset-filter-select">
          <el-option
            v-for="account in availableAccounts"
            :key="account.id"
            :label="`${account.name} · ${providerLabel(account.provider)}`"
            :value="account.id"
          />
        </el-select>
        <el-select v-else v-model="filters.amapSourceId" clearable filterable placeholder="全部高德费用源" class="asset-filter-select">
          <el-option
            v-for="source in amapBillingSources"
            :key="source.id"
            :label="source.name"
            :value="source.id"
          />
        </el-select>
        <el-select v-model="filters.matchStatus" placeholder="资产 / 项目归属" class="asset-filter-select">
          <el-option label="全部费用" value="all" />
          <el-option label="已关联资产" value="matched" />
          <el-option label="待关联资产" value="unmatched" />
        </el-select>
        <div v-if="filters.provider !== 'amap'" class="tencent-zero-toggle">
          <span>显示腾讯云 0 元记录</span>
          <el-switch v-model="filters.includeTencentZero" @change="handleTencentZeroVisibilityChange" />
        </div>
        <el-input v-model="filters.keyword" clearable placeholder="资源、产品、项目或成本中心" class="asset-filter-search" @keyup.enter="handleSearch">
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>
      </div>
      <div class="asset-filter-actions">
        <el-button type="primary" @click="handleSearch">查询</el-button>
        <el-button @click="resetFilters">重置</el-button>
      </div>
    </div>

    <div class="metric-grid" v-loading="loading">
      <div class="metric-card primary-metric">
        <span class="metric-label">本期应付金额</span>
        <strong class="metric-value">{{ formatAmount(overview?.totalAmount) }}</strong>
        <span class="metric-unit">{{ currency }}</span>
        <span class="metric-hint">原价 {{ formatAmount(overview?.originalAmount) }} {{ currency }}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">优惠金额</span>
        <strong class="metric-value">{{ formatAmount(overview?.discountAmount) }}</strong>
        <span class="metric-unit">{{ currency }}</span>
        <span class="metric-hint">现金支付 {{ formatAmount(overview?.cashAmount) }} {{ currency }}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">环比上月</span>
        <strong :class="['metric-value', monthOverMonthClass]">{{ formatPercent(overview?.monthOverMonth) }}</strong>
        <span class="metric-hint">上月 {{ formatAmount(overview?.previousAmount) }} {{ currency }}</span>
      </div>
      <div class="metric-card">
        <span class="metric-label">已关联 / 已归属</span>
        <strong class="metric-value">{{ overview?.matchedRecordCount ?? 0 }} <small>/ {{ overview?.recordCount ?? 0 }}</small></strong>
        <span class="metric-hint">已关联金额 {{ formatAmount(overview?.matchedAmount) }} {{ currency }}</span>
      </div>
    </div>

    <div class="sync-info" v-if="overview?.latestSyncedAt">
      最近成功数据同步于 {{ overview.latestSyncedAt }} · 覆盖 {{ overview.accountCount }} 个费用账户
    </div>

    <el-tabs v-model="activeTab" class="asset-tab-panel asset-tabs" @tab-change="handleTabChange">
      <el-tab-pane label="账单明细" name="records">
        <div class="asset-table-panel">
          <el-table :data="records" v-loading="loading" class="asset-list-table" empty-text="暂无本账期账单，请先同步">
            <el-table-column label="云账号" min-width="160" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="account-cell">
                  <span>{{ row.accountName || (row.provider === 'amap' ? `高德费用源 #${row.amapBillingSourceId || '-'}` : `账号 #${row.cloudAccountId}`) }}</span>
                  <el-tag size="small" :type="providerTagType(row.provider)">{{ providerLabel(row.provider) }}</el-tag>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="产品 / 计费项" min-width="180" show-overflow-tooltip>
              <template #default="{ row }">
                <div>{{ row.productName || row.productCode || '-' }}</div>
                <span class="secondary-text">{{ row.billingItem || row.paymentMode || '-' }}</span>
                <span v-if="amapUsageSummary(row)" class="secondary-text">{{ amapUsageSummary(row) }}</span>
                <el-tooltip v-if="row.dataQualityMessage" :content="row.dataQualityMessage" placement="top">
                  <el-tag size="small" type="warning" effect="plain">{{ row.dataQualityStatus === 'partial' ? '增量数据' : '数据说明' }}</el-tag>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column label="资源" min-width="210" show-overflow-tooltip>
              <template #default="{ row }">
                <div>{{ row.resourceName || row.resourceId || '-' }}</div>
                <span class="secondary-text">{{ row.resourceId || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="地域" min-width="125" show-overflow-tooltip>
              <template #default="{ row }">{{ row.regionName || row.region || '-' }}</template>
            </el-table-column>
            <el-table-column label="付费方式" min-width="110" show-overflow-tooltip>
              <template #default="{ row }">{{ formatPaymentMode(row.paymentMode) }}</template>
            </el-table-column>
            <el-table-column label="扣费时间 / 服务周期" min-width="198">
              <template #default="{ row }">
                <div class="billing-time-cell">
                  <el-tooltip
                    v-if="isAliyunMissingPaymentTime(row)"
                    content="阿里云资源汇总账单未返回该资源的扣费时间或账单日；系统不会使用无法稳定关联的数据进行推测。"
                    placement="top"
                  >
                    <span class="billing-time-line missing-provider-time">扣费：资源账单未提供</span>
                  </el-tooltip>
                  <span v-else class="billing-time-line">扣费：{{ formatBillingTime(row.paymentTime, row.provider, row.billingDate, row.billingDateEnd, row.billingDateCount) }}</span>
                  <span
                    class="billing-time-line secondary-text"
                    :title="formatServicePeriodSource(row.servicePeriod, row.servicePeriodUnit)"
                  >
                    服务：{{ formatServicePeriod(row.usageStartTime, row.usageEndTime, row.servicePeriod, row.servicePeriodUnit) }}
                  </span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="应付金额" width="145" align="right">
              <template #default="{ row }"><span class="amount">{{ formatAmount(row.amount) }} {{ row.currency || currency }}</span></template>
            </el-table-column>
            <el-table-column label="关联资产 / 归属" min-width="165" show-overflow-tooltip>
              <template #default="{ row }">
                <template v-if="row.provider === 'amap'">
                  <el-tag type="success" effect="light">{{ row.projectName || row.costCenter || '待标记归属' }}</el-tag>
                  <span v-if="row.costCenter && row.projectName" class="secondary-text">{{ row.costCenter }}</span>
                </template>
                <el-tag v-else-if="row.hostId" type="success" effect="light">{{ row.hostName || `主机 #${row.hostId}` }}</el-tag>
                <el-tag v-else type="info" effect="plain">待关联</el-tag>
              </template>
            </el-table-column>
          </el-table>
          <div class="asset-table-footer">
            <span class="asset-table-total">共 {{ recordPaging.total }} 条账单明细</span>
            <el-pagination
              v-model:current-page="recordPaging.page"
              v-model:page-size="recordPaging.pageSize"
              :total="recordPaging.total"
              :page-sizes="[20, 50, 100, 200]"
              layout="sizes, prev, pager, next"
              @size-change="handleRecordSizeChange"
              @current-change="loadRecords"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="费用分布" name="breakdown">
        <div class="breakdown-grid" v-loading="loading">
          <div class="asset-table-panel">
            <div class="card-heading"><span>按产品</span><small>Top 8</small></div>
            <el-table :data="productBreakdown" size="small" empty-text="暂无数据">
              <el-table-column label="产品" min-width="180" show-overflow-tooltip>
                <template #default="{ row }">{{ row.name || row.key || '未标记' }}</template>
              </el-table-column>
              <el-table-column label="金额" width="140" align="right">
                <template #default="{ row }">{{ formatAmount(row.amount) }} {{ currency }}</template>
              </el-table-column>
              <el-table-column label="条目" width="80" align="right" prop="recordCount" />
            </el-table>
          </div>
          <div class="asset-table-panel">
            <div class="card-heading"><span>按地域</span><small>Top 8</small></div>
            <el-table :data="regionBreakdown" size="small" empty-text="暂无数据">
              <el-table-column label="地域" min-width="180" show-overflow-tooltip>
                <template #default="{ row }">{{ row.name || row.key || '未标记' }}</template>
              </el-table-column>
              <el-table-column label="金额" width="140" align="right">
                <template #default="{ row }">{{ formatAmount(row.amount) }} {{ currency }}</template>
              </el-table-column>
              <el-table-column label="条目" width="80" align="right" prop="recordCount" />
            </el-table>
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="同步记录" name="jobs">
        <div class="asset-table-panel">
          <el-table :data="syncJobs" v-loading="loading" class="asset-list-table" empty-text="暂无同步记录">
            <el-table-column label="云账号" min-width="170" show-overflow-tooltip>
              <template #default="{ row }">{{ row.accountName || (row.provider === 'amap' ? `高德费用源 #${row.amapBillingSourceId || '-'}` : `账号 #${row.cloudAccountId}`) }}</template>
            </el-table-column>
            <el-table-column label="云厂商" width="100">
              <template #default="{ row }">{{ providerLabel(row.provider) }}</template>
            </el-table-column>
            <el-table-column label="账期" prop="billingMonth" width="110" />
            <el-table-column label="触发方式" width="118">
              <template #default="{ row }">{{ syncTriggerLabel(row.triggerType) }}</template>
            </el-table-column>
            <el-table-column label="状态" width="100">
              <template #default="{ row }"><el-tag :type="jobStatusType(row.status)">{{ jobStatusLabel(row.status) }}</el-tag></template>
            </el-table-column>
            <el-table-column label="账单条数" prop="recordCount" width="110" align="right" />
            <el-table-column label="开始时间" min-width="170"><template #default="{ row }">{{ formatTime(row.startedAt) }}</template></el-table-column>
            <el-table-column label="结果" min-width="220" show-overflow-tooltip>
              <template #default="{ row }">{{ row.errorMessage || (row.finishedAt ? '同步完成' : '-') }}</template>
            </el-table-column>
          </el-table>
          <div class="asset-table-footer">
            <span class="asset-table-total">共 {{ jobPaging.total }} 条同步记录</span>
            <el-pagination
              v-model:current-page="jobPaging.page"
              :page-size="jobPaging.pageSize"
              :total="jobPaging.total"
              layout="prev, pager, next"
              @current-change="loadSyncJobs"
            />
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="费用数据源" name="sources">
        <div class="source-panel">
          <el-alert type="info" :closable="false" show-icon>
            高德开放平台使用已授权的 Cookie 进行只读采集。Cookie 仅加密保存、不会回显，也不会用于购买、充值或 Key 管理操作；账单使用固定列表接口并读取分页，只有识别到可安全归一化的账期、金额和唯一账单标识才会写入。探测只保留字段名称和类型，不保存响应原文。
          </el-alert>
          <div class="dialog-toolbar">
            <el-button type="primary" @click="openCreateAmapBillingSource">新增高德数据源</el-button>
          </div>
          <el-table :data="amapBillingSources" v-loading="amapSourcesLoading" stripe empty-text="尚未配置高德开放平台费用数据源">
            <el-table-column label="费用账户" min-width="165" show-overflow-tooltip prop="name" />
            <el-table-column label="供应商" width="130">
              <template #default><el-tag type="success">高德开放平台</el-tag></template>
            </el-table-column>
            <el-table-column label="授权 / 工单" min-width="175" show-overflow-tooltip prop="authorizationReference" />
            <el-table-column label="Cookie 状态" min-width="135">
              <template #default="{ row }">
                <el-tag :type="row.cookieConfigured ? 'success' : 'danger'">{{ row.cookieConfigured ? '已加密保存' : '未配置' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="授权状态" min-width="145">
              <template #default="{ row }"><el-tag :type="amapAuthorizationTagType(row.authorizationStatus)">{{ row.authorizationStatusText || '待验证' }}</el-tag></template>
            </el-table-column>
            <el-table-column label="自动同步" width="100">
              <template #default="{ row }"><el-tag :type="row.autoSyncEnabled && row.enabled ? 'success' : 'info'">{{ row.autoSyncEnabled && row.enabled ? '已启用' : '未启用' }}</el-tag></template>
            </el-table-column>
            <el-table-column label="最近验证" min-width="168"><template #default="{ row }">{{ formatTime(row.lastVerifiedAt) }}</template></el-table-column>
            <el-table-column label="账单字段探测" min-width="210" show-overflow-tooltip>
              <template #default="{ row }">{{ row.lastProbeSummary || (row.lastProbedAt ? formatTime(row.lastProbedAt) : '待探测') }}</template>
            </el-table-column>
            <el-table-column label="预计失效" min-width="168"><template #default="{ row }">{{ formatTime(row.cookieExpiresAt) }}</template></el-table-column>
            <el-table-column label="最近状态" min-width="215" show-overflow-tooltip>
              <template #default="{ row }">{{ row.lastError || '待验证' }}</template>
            </el-table-column>
            <el-table-column label="操作" width="370" fixed="right">
              <template #default="{ row }">
                <el-button link type="success" :loading="amapVerifyingId === row.id" @click="handleVerifyAmapBillingSource(row)">测试授权</el-button>
                <el-button link type="warning" :loading="amapProbingId === row.id" @click="handleProbeAmapBillingSource(row)">探测字段</el-button>
                <el-button link type="primary" :loading="amapSyncingId === row.id" :disabled="!row.enabled" @click="handleSyncAmapBillingSource(row)">同步账单</el-button>
                <el-button link type="primary" :loading="amapUsageSyncingId === row.id" :disabled="!row.enabled" @click="handleSyncAmapServiceUsage(row)">同步用量</el-button>
                <el-button link type="primary" @click="openEditAmapBillingSource(row)">编辑</el-button>
                <el-button link type="danger" @click="handleDeleteAmapBillingSource(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <el-tab-pane label="高德服务用量" name="amap-usage">
        <div class="usage-panel">
          <el-alert type="info" :closable="false" show-icon>
            展示高德开放平台“已购服务”的用量快照（已用次数、总额度、剩余额度、计费周期和有效期）。该数据不属于账单金额，不会计入本期应付金额或费用分布。
          </el-alert>
          <div class="dialog-toolbar usage-toolbar">
            <el-select v-model="amapUsageSourceId" clearable filterable placeholder="全部高德费用源" class="usage-source-select" @change="loadAmapServiceUsage">
              <el-option v-for="source in amapBillingSources" :key="source.id" :label="source.name" :value="source.id" />
            </el-select>
            <el-button :loading="amapUsageLoading" @click="loadAmapServiceUsage">刷新用量</el-button>
            <el-button type="primary" :loading="amapUsageSyncingId !== null" :disabled="!amapUsageSourceId" @click="handleSyncSelectedAmapServiceUsage">同步选中用量</el-button>
          </div>
          <el-table :data="amapServiceUsage" v-loading="amapUsageLoading" stripe empty-text="暂无高德服务用量快照；请选择费用数据源后同步用量">
            <el-table-column label="费用账户" min-width="160" show-overflow-tooltip>
              <template #default="{ row }">{{ row.sourceName || `高德费用源 #${row.amapBillingSourceId}` }}</template>
            </el-table-column>
            <el-table-column label="服务" min-width="180" show-overflow-tooltip>
              <template #default="{ row }">
                <div>{{ row.serviceName }}</div>
                <span class="secondary-text">{{ row.productCode || '高德已购服务' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="已用 / 总额度" min-width="205">
              <template #default="{ row }">
                <div>{{ formatAmapUsageQuantity(row.usedQuantity, row.usageUnit) }} / {{ formatAmapUsageQuantity(row.totalQuantity, row.usageUnit) }}</div>
                <el-progress :percentage="amapUsagePercent(row.usagePercent)" :show-text="false" :stroke-width="7" />
              </template>
            </el-table-column>
            <el-table-column label="剩余额度" min-width="130">
              <template #default="{ row }">{{ formatAmapUsageQuantity(row.remainingQuantity, row.usageUnit) }}</template>
            </el-table-column>
            <el-table-column label="购买渠道 / 可用接口" min-width="220" show-overflow-tooltip>
              <template #default="{ row }">
                <div>{{ row.purchaseChannel || '-' }}</div>
                <span class="secondary-text">{{ row.availableApis || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="计费周期 / 有效期" min-width="190" show-overflow-tooltip>
              <template #default="{ row }">
                <div>{{ row.billingPeriod || '-' }}</div>
                <span class="secondary-text">有效期：{{ formatTime(row.expiresAt) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="快照时间" min-width="170"><template #default="{ row }">{{ formatTime(row.observedAt) }}</template></el-table-column>
            <el-table-column label="数据状态" min-width="135" show-overflow-tooltip>
              <template #default="{ row }"><el-tag type="success" effect="plain">{{ row.dataQualityStatus === 'collected' ? '已采集' : row.dataQualityStatus || '已采集' }}</el-tag></template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <el-tab-pane label="OSS 导入记录" name="oss-imports">
        <div class="asset-table-panel">
          <el-table :data="ossImports" v-loading="ossImportsLoading" class="asset-list-table" empty-text="暂无 OSS 账单文件导入记录">
            <el-table-column label="来源" min-width="180" show-overflow-tooltip>
              <template #default="{ row }">{{ ossSourceName(row.sourceId) }}</template>
            </el-table-column>
            <el-table-column label="账期" prop="billingMonth" width="110" />
            <el-table-column label="OSS 文件" min-width="280" show-overflow-tooltip>
              <template #default="{ row }">{{ row.objectKey }}</template>
            </el-table-column>
            <el-table-column label="状态" width="92">
              <template #default="{ row }"><el-tag :type="jobStatusType(row.status)">{{ jobStatusLabel(row.status) }}</el-tag></template>
            </el-table-column>
            <el-table-column label="校验 / 回填" min-width="170" align="right">
              <template #default="{ row }">{{ row.validatedCount || 0 }} / {{ row.appliedCount || 0 }}</template>
            </el-table-column>
            <el-table-column label="跳过" min-width="90" align="right">
              <template #default="{ row }">{{ row.rejectedCount || 0 }}</template>
            </el-table-column>
            <el-table-column label="未匹配 / 歧义" min-width="145" align="right">
              <template #default="{ row }">{{ row.unmatchedCount || 0 }} / {{ row.ambiguousCount || 0 }}</template>
            </el-table-column>
            <el-table-column label="开始时间" min-width="170"><template #default="{ row }">{{ formatTime(row.startedAt) }}</template></el-table-column>
            <el-table-column label="结果" min-width="230" show-overflow-tooltip>
              <template #default="{ row }">{{ row.errorMessage || (row.finishedAt ? '导入完成' : '-') }}</template>
            </el-table-column>
          </el-table>
          <div class="asset-table-footer">
            <span class="asset-table-total">共 {{ ossImportPaging.total }} 条 OSS 导入记录</span>
            <el-pagination
              v-model:current-page="ossImportPaging.page"
              :page-size="ossImportPaging.pageSize"
              :total="ossImportPaging.total"
              layout="prev, pager, next"
              @current-change="loadOssImports"
            />
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="syncDialogVisible" title="同步云费用" width="520px" :close-on-click-modal="false">
      <el-form label-width="105px" class="sync-form">
        <el-form-item label="云账号">
          <el-select v-model="syncForm.accountIds" multiple collapse-tags collapse-tags-tooltip placeholder="不选择则同步全部已启用账号" style="width: 100%">
            <el-option
              v-for="account in availableAccounts"
              :key="account.id"
              :label="`${account.name} · ${providerLabel(account.provider)}`"
              :value="account.id"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="同步范围">
          <el-radio-group v-model="syncForm.mode">
            <el-radio value="month">指定账期</el-radio>
            <el-radio value="backfill">回溯账期</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="syncForm.mode === 'month'" label="账期">
          <el-date-picker v-model="syncForm.billingMonth" type="month" value-format="YYYY-MM" format="YYYY 年 MM 月" style="width: 100%" :clearable="false" />
        </el-form-item>
        <el-form-item v-else label="回溯范围">
          <el-select v-model="syncForm.backfillMonths" style="width: 100%">
            <el-option :value="1" label="仅当前账期" />
            <el-option :value="3" label="最近 3 个账期（含当前）" />
            <el-option :value="6" label="最近 6 个账期（含当前）" />
            <el-option :value="12" label="最近 12 个账期（含当前）" />
          </el-select>
        </el-form-item>
        <el-alert type="warning" :closable="false" show-icon>
          同步会调用已选云账号的官方账单 API。该过程可能需要数分钟，失败项可在“同步记录”查看。
        </el-alert>
      </el-form>
      <template #footer>
        <el-button @click="syncDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="syncing" @click="handleSync">开始同步</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="aliyunDetailSyncDialogVisible" title="补全阿里云账单日（按天）" width="560px" :close-on-click-modal="false">
      <el-form label-width="105px" class="sync-form">
        <el-form-item label="阿里云账号" required>
          <el-select v-model="aliyunDetailSyncForm.accountIds" multiple collapse-tags collapse-tags-tooltip placeholder="请选择需要补全的阿里云账号" style="width: 100%">
            <el-option
              v-for="account in availableAliyunAccounts"
              :key="account.id"
              :label="account.name"
              :value="account.id"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="账期" required>
          <el-date-picker v-model="aliyunDetailSyncForm.billingMonth" type="month" value-format="YYYY-MM" format="YYYY 年 MM 月" style="width: 100%" :clearable="false" />
        </el-form-item>
        <el-alert type="warning" :closable="false" show-icon>
          将调用阿里云 DescribeInstanceBill 的 DAILY 按日资源账单接口，为现有资源账单补全账单日或日期范围。不会改写费用，也不会生成或推测时分秒；精确扣费时间仍需从 OSS 账单详单导入。
        </el-alert>
      </el-form>
      <template #footer>
        <el-button @click="aliyunDetailSyncDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="detailSyncing" @click="handleAliyunDetailSync">开始补全账单日</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="amapBillingSourceDialogVisible" :title="amapBillingSourceEditingId ? '编辑高德费用数据源' : '新增高德费用数据源'" width="650px" :close-on-click-modal="false">
      <el-form label-width="132px" class="sync-form">
        <el-form-item label="费用账户名称" required>
          <el-input v-model="amapBillingSourceForm.name" maxlength="100" placeholder="例如：生产环境高德开放平台" />
        </el-form-item>
        <el-form-item label="授权 / 工单编号" required>
          <el-input v-model="amapBillingSourceForm.authorizationReference" maxlength="255" placeholder="记录高德已批准的工单号或授权编号" />
        </el-form-item>
        <el-form-item label="授权 Cookie" :required="!amapBillingSourceEditingId">
          <el-input
            v-model="amapBillingSourceForm.sessionCookie"
            type="textarea"
            :rows="4"
            :placeholder="amapBillingSourceEditingId ? '已配置 Cookie；留空表示不更换，粘贴新值可轮换会话' : '粘贴已授权浏览器会话的 Cookie 请求头值'"
            autocomplete="off"
          />
        </el-form-item>
        <el-form-item label="预计失效时间">
          <el-date-picker
            v-model="amapBillingSourceForm.cookieExpiresAt"
            type="datetime"
            value-format="YYYY-MM-DD HH:mm:ss"
            format="YYYY-MM-DD HH:mm:ss"
            placeholder="可选，用于提前提醒"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item label="默认项目">
          <el-input v-model="amapBillingSourceForm.defaultProjectName" maxlength="255" placeholder="可选，后续高德账单的默认归属" />
        </el-form-item>
        <el-form-item label="默认成本中心">
          <el-input v-model="amapBillingSourceForm.defaultCostCenter" maxlength="255" placeholder="可选" />
        </el-form-item>
        <el-form-item label="启用数据源">
          <el-switch v-model="amapBillingSourceForm.enabled" />
        </el-form-item>
        <el-form-item label="自动同步（预设）">
          <el-switch v-model="amapBillingSourceForm.autoSyncEnabled" :disabled="!amapBillingSourceForm.enabled" />
        </el-form-item>
        <el-alert type="warning" :closable="false" show-icon>
          不保存高德账号密码。Cookie 会使用服务端密钥加密，提交后无法查看或导出；“测试授权”仅访问高德的只读账户验证接口，不读取或修改 Key、订单、充值等数据。自动同步开关会作为采集器启用后的默认策略保存。
        </el-alert>
      </el-form>
      <template #footer>
        <el-button @click="amapBillingSourceDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="amapSourceSaving" @click="handleSaveAmapBillingSource">保存数据源</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="ossSourceDialogVisible" title="阿里云 OSS 账单详单来源" width="1050px" :close-on-click-modal="false">
      <el-alert type="info" :closable="false" show-icon>
        保存这里的配置不会创建 Bucket、不会授予权限，也不会创建或修改阿里云账单订阅。请先在阿里云费用与成本中将官方账单详单投递到已有 OSS Bucket，再由平台以只读权限扫描和导入。
      </el-alert>
      <div class="dialog-toolbar">
        <el-button type="primary" @click="openCreateAliyunOSSSource">新增来源</el-button>
      </div>
      <el-table :data="ossSources" v-loading="ossSourcesLoading" stripe empty-text="尚未配置 OSS 账单详单来源">
        <el-table-column label="名称" min-width="165" show-overflow-tooltip prop="name" />
        <el-table-column label="目标云账号" min-width="135" show-overflow-tooltip>
          <template #default="{ row }">{{ row.targetAccountName || `账号 #${row.targetCloudAccountId}` }}</template>
        </el-table-column>
        <el-table-column label="Bucket / 目录" min-width="250" show-overflow-tooltip>
          <template #default="{ row }">{{ row.bucket }}{{ row.pathPrefix ? ` / ${row.pathPrefix}` : '' }}</template>
        </el-table-column>
        <el-table-column label="格式" min-width="150">
          <template #default="{ row }">{{ ossFormatLabel(row.fileFormat) }}</template>
        </el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{ row }"><el-tag :type="row.enabled ? 'success' : 'info'">{{ row.enabled ? '启用' : '停用' }}</el-tag></template>
        </el-table-column>
        <el-table-column label="最近扫描" min-width="168"><template #default="{ row }">{{ formatTime(row.lastScannedAt) }}</template></el-table-column>
        <el-table-column label="最近导入" min-width="168"><template #default="{ row }">{{ formatTime(row.lastImportedAt) }}</template></el-table-column>
        <el-table-column label="最近状态" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">{{ row.lastError || '正常' }}</template>
        </el-table-column>
        <el-table-column label="操作" width="150" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEditAliyunOSSSource(row)">编辑</el-button>
            <el-button link type="danger" @click="handleDeleteAliyunOSSSource(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-dialog>

    <el-dialog v-model="ossSourceFormDialogVisible" :title="ossSourceEditingId ? '编辑 OSS 账单详单来源' : '新增 OSS 账单详单来源'" width="650px" append-to-body :close-on-click-modal="false">
      <el-form label-width="128px" class="sync-form">
        <el-form-item label="来源名称">
          <el-input v-model="ossSourceForm.name" maxlength="100" placeholder="例如：生产阿里云账单详单" />
        </el-form-item>
        <el-form-item label="OSS 读取账号" required>
          <el-select v-model="ossSourceForm.readerCloudAccountId" filterable placeholder="使用其已有 AK 只读 OSS" style="width: 100%">
            <el-option v-for="account in availableAliyunAccounts" :key="account.id" :label="account.name" :value="account.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="目标云账号" required>
          <el-select v-model="ossSourceForm.targetCloudAccountId" filterable placeholder="回填该账号的资源账单时间" style="width: 100%">
            <el-option v-for="account in availableAliyunAccounts" :key="account.id" :label="account.name" :value="account.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="阿里云账号 UID" required>
          <el-input v-model="ossSourceForm.expectedAccountUid" maxlength="64" inputmode="numeric" placeholder="文件内“资源购买账号 ID”" />
        </el-form-item>
        <el-form-item label="OSS Bucket" required>
          <el-input v-model="ossSourceForm.bucket" maxlength="63" placeholder="已存在 Bucket 名称" />
        </el-form-item>
        <el-form-item label="OSS Endpoint" required>
          <el-input v-model="ossSourceForm.endpoint" placeholder="https://oss-cn-hangzhou.aliyuncs.com" />
        </el-form-item>
        <el-form-item label="目录前缀" required>
          <el-input v-model="ossSourceForm.pathPrefix" maxlength="1024" placeholder="例如 billing/opshub/（必须限定账单目录）" />
        </el-form-item>
        <el-form-item label="账单格式" required>
          <el-select v-model="ossSourceForm.fileFormat" style="width: 100%">
            <el-option label="新版消费明细（推荐）" value="v2_consume_detail" />
            <el-option label="旧版实例明细（InstanceDetailForBillingPeriod）" value="legacy_instance_detail" />
          </el-select>
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="ossSourceForm.enabled" />
        </el-form-item>
        <el-alert type="warning" :closable="false" show-icon>
          读取账号仅需配置 Bucket/目录的 oss:ListObjects 和 oss:GetObject 权限。导入会按文件中的账号 UID、资源 ID 和产品 Code 唯一匹配；金额、优惠和账单行不会被改写。
        </el-alert>
      </el-form>
      <template #footer>
        <el-button @click="ossSourceFormDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="ossSourceSaving" @click="handleSaveAliyunOSSSource">保存来源</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="ossImportDialogVisible" title="从 OSS 账单详单补全时间" width="920px" :close-on-click-modal="false">
      <el-form label-width="96px" class="sync-form">
        <el-form-item label="OSS 来源" required>
          <el-select v-model="ossImportForm.sourceId" filterable placeholder="请选择已配置来源" style="width: 100%" @change="resetAliyunOSSCandidates">
            <el-option
              v-for="source in enabledOssSources"
              :key="source.id"
              :label="`${source.name} · ${source.targetAccountName || `账号 #${source.targetCloudAccountId}`}`"
              :value="source.id"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="账期" required>
          <div class="oss-import-filter-row">
            <el-date-picker v-model="ossImportForm.billingMonth" type="month" value-format="YYYY-MM" format="YYYY 年 MM 月" :clearable="false" style="width: 245px" @change="resetAliyunOSSCandidates" />
            <el-button type="primary" :loading="ossScanning" @click="handleScanAliyunOSSObjects">扫描候选文件</el-button>
          </div>
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon>
        先扫描，再明确勾选本次要导入的官方 CSV/ZIP 文件。每日文件是账期快照，建议优先选择同一投递批次中的最新文件；系统不会自动选择或删除 OSS 文件。
      </el-alert>
      <el-table :data="ossCandidates" v-loading="ossScanning" max-height="320" class="oss-candidate-table" empty-text="请先扫描 OSS 候选文件" @selection-change="handleAliyunOSSCandidateSelection">
        <el-table-column type="selection" width="52" :selectable="isAliyunOSSCandidateSelectable" />
        <el-table-column label="对象键" min-width="480" show-overflow-tooltip prop="key" />
        <el-table-column label="大小" width="110" align="right"><template #default="{ row }">{{ formatByteSize(row.size) }}</template></el-table-column>
        <el-table-column label="更新时间" min-width="180"><template #default="{ row }">{{ formatTime(row.lastModified) }}</template></el-table-column>
      </el-table>
      <p :class="['oss-selection-hint', { 'is-warning': selectedOssCandidates.length > maxAliyunOSSImportObjects }]">
        已选择 {{ selectedOssCandidates.length }} 个文件（单次最多 {{ maxAliyunOSSImportObjects }} 个；超过 {{ maxAliyunOSSObjectMiB }} MiB 的文件不可选）
      </p>
      <template #footer>
        <el-button @click="ossImportDialogVisible = false">取消</el-button>
        <el-button type="success" :loading="ossImporting" :disabled="!canImportAliyunOSSDetails" @click="handleImportAliyunOSSDetails">导入已选文件并补全</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import AssetPageHeader from './components/AssetPageHeader.vue'
import { Connection, Money, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getCloudAccounts } from '@/api/host'
import {
  getCloudBillBreakdown,
  getCloudBillOverview,
  getCloudBillRecords,
  getCloudBillSyncJobs,
  createAliyunBillOSSSource,
  createAmapBillingSource,
  deleteAmapBillingSource,
  deleteAliyunBillOSSSource,
  getAmapBillingSources,
  getAmapServiceUsage,
  getAliyunBillOSSImports,
  getAliyunBillOSSSources,
  importAliyunBillOSSDetails,
  probeAmapBillingSource,
  scanAliyunBillOSSObjects,
  syncAmapBilling,
  syncAmapServiceUsage,
  syncAliyunBillDates,
  syncCloudBills,
  updateAmapBillingSource,
  updateAliyunBillOSSSource,
  verifyAmapBillingSource,
  type AmapBillingSource,
  type AmapServiceUsageSnapshot,
  type AliyunBillOSSFileFormat,
  type AliyunBillOSSImport,
  type AliyunBillOSSObject,
  type AliyunBillOSSSource,
  type CloudBillBreakdown,
  type CloudBillOverview,
  type CloudBillRecord,
  type CloudBillSyncJob,
  type CloudBillingProvider,
  type CloudBillQuery
} from '@/api/cloudBilling'

interface CloudAccountOption {
  id: number
  name: string
  provider: string
  providerText?: string
  status: number
}

const localMonth = () => {
  const now = new Date()
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`
}

const filters = reactive({
  billingMonth: localMonth(),
  provider: '' as CloudBillingProvider | '',
  accountId: undefined as number | undefined,
  amapSourceId: undefined as number | undefined,
  matchStatus: 'all' as 'all' | 'matched' | 'unmatched',
  includeTencentZero: false,
  keyword: ''
})

const accounts = ref<CloudAccountOption[]>([])
const overview = ref<CloudBillOverview | null>(null)
const records = ref<CloudBillRecord[]>([])
const productBreakdown = ref<CloudBillBreakdown[]>([])
const regionBreakdown = ref<CloudBillBreakdown[]>([])
const syncJobs = ref<CloudBillSyncJob[]>([])
const activeTab = ref('records')
const loading = ref(false)
const syncing = ref(false)
const detailSyncing = ref(false)
const amapSourcesLoading = ref(false)
const amapSourceSaving = ref(false)
const amapVerifyingId = ref<number | null>(null)
const amapProbingId = ref<number | null>(null)
const amapSyncingId = ref<number | null>(null)
const amapUsageSyncingId = ref<number | null>(null)
const amapUsageLoading = ref(false)
const ossSourcesLoading = ref(false)
const ossSourceSaving = ref(false)
const ossScanning = ref(false)
const ossImporting = ref(false)
const ossImportsLoading = ref(false)
const syncDialogVisible = ref(false)
const aliyunDetailSyncDialogVisible = ref(false)
const amapBillingSourceDialogVisible = ref(false)
const ossSourceDialogVisible = ref(false)
const ossSourceFormDialogVisible = ref(false)
const ossImportDialogVisible = ref(false)
const ossSourceEditingId = ref<number | null>(null)
const amapBillingSourceEditingId = ref<number | null>(null)

const amapBillingSources = ref<AmapBillingSource[]>([])
const amapServiceUsage = ref<AmapServiceUsageSnapshot[]>([])
const amapUsageSourceId = ref<number | undefined>(undefined)
const ossSources = ref<AliyunBillOSSSource[]>([])
const ossImports = ref<AliyunBillOSSImport[]>([])
const ossCandidates = ref<AliyunBillOSSObject[]>([])
const selectedOssCandidates = ref<AliyunBillOSSObject[]>([])
const maxAliyunOSSImportObjects = 64
const maxAliyunOSSObjectMiB = 64
const maxAliyunOSSObjectBytes = maxAliyunOSSObjectMiB * 1024 * 1024

const recordPaging = reactive({ page: 1, pageSize: 20, total: 0 })
const jobPaging = reactive({ page: 1, pageSize: 10, total: 0 })
const ossImportPaging = reactive({ page: 1, pageSize: 10, total: 0 })
const syncForm = reactive({
  accountIds: [] as number[],
  mode: 'month' as 'month' | 'backfill',
  billingMonth: localMonth(),
  backfillMonths: 1
})
const aliyunDetailSyncForm = reactive({
  accountIds: [] as number[],
  billingMonth: localMonth()
})
const amapBillingSourceForm = reactive({
  name: '',
  authorizationReference: '',
  sessionCookie: '',
  cookieExpiresAt: '',
  defaultProjectName: '',
  defaultCostCenter: '',
  enabled: true,
  autoSyncEnabled: true
})
const ossSourceForm = reactive({
  name: '',
  readerCloudAccountId: undefined as number | undefined,
  targetCloudAccountId: undefined as number | undefined,
  expectedAccountUid: '',
  bucket: '',
  endpoint: '',
  pathPrefix: '',
  fileFormat: 'v2_consume_detail' as AliyunBillOSSFileFormat,
  enabled: true
})
const ossImportForm = reactive({
  sourceId: undefined as number | undefined,
  billingMonth: localMonth()
})

const availableAccounts = computed(() => accounts.value.filter((account) => (
  account.status === 1 && ['aliyun', 'tencent'].includes(account.provider)
)))
const availableAliyunAccounts = computed(() => availableAccounts.value.filter((account) => account.provider === 'aliyun'))
const enabledOssSources = computed(() => ossSources.value.filter((source) => source.enabled))
const canImportAliyunOSSDetails = computed(() => (
  selectedOssCandidates.value.length > 0 &&
  selectedOssCandidates.value.length <= maxAliyunOSSImportObjects &&
  selectedOssCandidates.value.every((candidate) => Number(candidate.size || 0) <= maxAliyunOSSObjectBytes)
))
const currency = computed(() => overview.value?.currency || 'CNY')
const monthOverMonthClass = computed(() => {
  const value = overview.value?.monthOverMonth || 0
  if (value > 0) return 'is-increase'
  if (value < 0) return 'is-decrease'
  return ''
})

const baseQuery = (): CloudBillQuery => ({
  billingMonth: filters.billingMonth,
  provider: filters.provider,
  accountId: filters.accountId,
  amapSourceId: filters.amapSourceId,
  keyword: filters.keyword.trim(),
  matchStatus: filters.matchStatus
})

// Tencent Cloud can return many no-charge resource lines. Keep them out of
// the resource table by default, without changing summary or breakdown data.
const recordQuery = (): CloudBillQuery => ({
  ...baseQuery(),
  includeTencentZero: filters.includeTencentZero
})

const loadAccounts = async () => {
  const result = await getCloudAccounts()
  accounts.value = Array.isArray(result) ? result : []
}

const loadOverview = async () => {
  overview.value = await getCloudBillOverview(baseQuery())
}

const loadRecords = async () => {
  const result = await getCloudBillRecords({
    ...recordQuery(),
    page: recordPaging.page,
    pageSize: recordPaging.pageSize
  })
  records.value = result.list || []
  recordPaging.total = result.total || 0
}

const loadBreakdowns = async () => {
  const [products, regions] = await Promise.all([
    getCloudBillBreakdown({ ...baseQuery(), dimension: 'product', limit: 8 }),
    getCloudBillBreakdown({ ...baseQuery(), dimension: 'region', limit: 8 })
  ])
  productBreakdown.value = products.list || []
  regionBreakdown.value = regions.list || []
}

const loadSyncJobs = async () => {
  const result = await getCloudBillSyncJobs({
    billingMonth: filters.billingMonth,
    accountId: filters.accountId,
    amapSourceId: filters.amapSourceId,
    page: jobPaging.page,
    pageSize: jobPaging.pageSize
  })
  syncJobs.value = result.list || []
  jobPaging.total = result.total || 0
}

const loadAmapBillingSources = async () => {
  amapSourcesLoading.value = true
  try {
    const result = await getAmapBillingSources()
    amapBillingSources.value = result.list || []
  } finally {
    amapSourcesLoading.value = false
  }
}

const loadAmapServiceUsage = async () => {
  amapUsageLoading.value = true
  try {
    const result = await getAmapServiceUsage(amapUsageSourceId.value)
    amapServiceUsage.value = result.list || []
  } finally {
    amapUsageLoading.value = false
  }
}

const loadOssSources = async () => {
  ossSourcesLoading.value = true
  try {
    const result = await getAliyunBillOSSSources()
    ossSources.value = result.list || []
  } finally {
    ossSourcesLoading.value = false
  }
}

const loadOssImports = async () => {
  ossImportsLoading.value = true
  try {
    const result = await getAliyunBillOSSImports({
      billingMonth: filters.billingMonth,
      page: ossImportPaging.page,
      pageSize: ossImportPaging.pageSize
    })
    ossImports.value = result.list || []
    ossImportPaging.total = result.total || 0
  } finally {
    ossImportsLoading.value = false
  }
}

const loadAll = async () => {
  loading.value = true
  try {
    await Promise.all([loadOverview(), loadRecords(), loadBreakdowns(), loadSyncJobs(), loadOssImports()])
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    loading.value = false
  }
}

const openAmapBillingSourcePanel = async () => {
  activeTab.value = 'sources'
  try {
    await loadAmapBillingSources()
  } catch {
    // The request interceptor already reports a concise server-side error.
  }
}

const handleTabChange = async (tabName: string | number) => {
  try {
    if (tabName === 'sources') {
      await loadAmapBillingSources()
    } else if (tabName === 'amap-usage') {
      await Promise.all([loadAmapBillingSources(), loadAmapServiceUsage()])
    }
  } catch {
    // The request interceptor already reports a concise server-side error.
  }
}

const resetAmapBillingSourceForm = () => {
  Object.assign(amapBillingSourceForm, {
    name: '',
    authorizationReference: '',
    sessionCookie: '',
    cookieExpiresAt: '',
    defaultProjectName: '',
    defaultCostCenter: '',
    enabled: true,
    autoSyncEnabled: true
  })
}

const openCreateAmapBillingSource = () => {
  amapBillingSourceEditingId.value = null
  resetAmapBillingSourceForm()
  amapBillingSourceDialogVisible.value = true
}

const openEditAmapBillingSource = (source: AmapBillingSource) => {
  amapBillingSourceEditingId.value = source.id
  Object.assign(amapBillingSourceForm, {
    name: source.name || '',
    authorizationReference: source.authorizationReference || '',
    sessionCookie: '',
    cookieExpiresAt: source.cookieExpiresAt || '',
    defaultProjectName: source.defaultProjectName || '',
    defaultCostCenter: source.defaultCostCenter || '',
    enabled: source.enabled,
    autoSyncEnabled: source.autoSyncEnabled
  })
  amapBillingSourceDialogVisible.value = true
}

const handleSaveAmapBillingSource = async () => {
  if (!amapBillingSourceForm.name.trim() || !amapBillingSourceForm.authorizationReference.trim()) {
    ElMessage.warning('请填写费用账户名称和高德授权 / 工单编号')
    return
  }
  if (!amapBillingSourceEditingId.value && !amapBillingSourceForm.sessionCookie.trim()) {
    ElMessage.warning('新增高德费用数据源时必须填写授权 Cookie')
    return
  }
  amapSourceSaving.value = true
  try {
    const payload = {
      name: amapBillingSourceForm.name.trim(),
      authorizationReference: amapBillingSourceForm.authorizationReference.trim(),
      cookieExpiresAt: amapBillingSourceForm.cookieExpiresAt || undefined,
      defaultProjectName: amapBillingSourceForm.defaultProjectName.trim(),
      defaultCostCenter: amapBillingSourceForm.defaultCostCenter.trim(),
      enabled: amapBillingSourceForm.enabled,
      autoSyncEnabled: amapBillingSourceForm.enabled && amapBillingSourceForm.autoSyncEnabled
    }
    const cookie = amapBillingSourceForm.sessionCookie.trim()
    if (amapBillingSourceEditingId.value) {
      await updateAmapBillingSource(amapBillingSourceEditingId.value, {
        ...payload,
        sessionCookie: cookie || undefined
      })
      ElMessage.success('高德费用数据源已更新')
    } else {
      await createAmapBillingSource({ ...payload, sessionCookie: cookie })
      ElMessage.success('高德费用数据源已保存，请执行测试授权')
    }
    amapBillingSourceDialogVisible.value = false
    await loadAmapBillingSources()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    amapSourceSaving.value = false
  }
}

const handleVerifyAmapBillingSource = async (source: AmapBillingSource) => {
  amapVerifyingId.value = source.id
  try {
    await verifyAmapBillingSource(source.id)
    ElMessage.success('高德授权 Cookie 验证成功')
    await loadAmapBillingSources()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    amapVerifyingId.value = null
  }
}

const handleProbeAmapBillingSource = async (source: AmapBillingSource) => {
  amapProbingId.value = source.id
  try {
    const result = await probeAmapBillingSource(source.id, filters.billingMonth || localMonth())
    const probe = result.probe
    if (probe?.canImport) {
      ElMessage.success(probe.summary || `已识别 ${probe.candidateRecordCount} 条可安全导入的高德账单记录`)
    } else {
      ElMessage.warning(probe?.summary || '账单接口已连通，但当前响应不会写入费用数据')
    }
    if (probe?.canReadServiceUsage) {
      ElMessage.success(probe.serviceUsageSummary || `已识别 ${probe.serviceUsageCount} 项高德服务用量`)
    }
    await loadAmapBillingSources()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    amapProbingId.value = null
  }
}

const handleSyncAmapBillingSource = async (source: AmapBillingSource) => {
  amapSyncingId.value = source.id
  try {
    const result = await syncAmapBilling({
      sourceIds: [source.id],
      billingMonth: filters.billingMonth || localMonth()
    })
    const parts = [`${result.successCount} 项成功`]
    if (result.failedCount > 0) parts.push(`${result.failedCount} 项失败`)
    if (result.skippedCount > 0) parts.push(`${result.skippedCount} 项跳过`)
    if (result.failedCount > 0) {
      ElMessage.warning(`高德费用同步完成：${parts.join('，')}`)
    } else {
      ElMessage.success(`高德费用同步完成：${parts.join('，')}`)
    }
    await Promise.all([loadAmapBillingSources(), loadOverview(), loadRecords(), loadBreakdowns(), loadSyncJobs()])
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    amapSyncingId.value = null
  }
}

const handleSyncAmapServiceUsage = async (source: AmapBillingSource) => {
  amapUsageSyncingId.value = source.id
  try {
    const result = await syncAmapServiceUsage(source.id)
    ElMessage.success(result.summary || `已同步 ${result.snapshotCount} 项高德服务用量`)
    if (activeTab.value === 'amap-usage') {
      await loadAmapServiceUsage()
    }
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    amapUsageSyncingId.value = null
  }
}

const handleSyncSelectedAmapServiceUsage = async () => {
  if (!amapUsageSourceId.value) {
    ElMessage.warning('请先选择一个高德费用数据源')
    return
  }
  const source = amapBillingSources.value.find((item) => item.id === amapUsageSourceId.value)
  if (!source) {
    ElMessage.warning('所选高德费用数据源不存在或尚未加载')
    return
  }
  await handleSyncAmapServiceUsage(source)
}

const handleDeleteAmapBillingSource = async (source: AmapBillingSource) => {
  try {
    await ElMessageBox.confirm(`删除“${source.name}”会永久移除已加密的高德 Cookie 配置，但不会删除未来已导入的账单快照，是否继续？`, '删除高德费用数据源', {
      type: 'warning',
      confirmButtonText: '删除数据源',
      cancelButtonText: '取消'
    })
    await deleteAmapBillingSource(source.id)
    ElMessage.success('高德费用数据源已删除')
    await loadAmapBillingSources()
  } catch {
    // Cancellation and HTTP errors are already represented in the UI.
  }
}

const handleSearch = () => {
  recordPaging.page = 1
  jobPaging.page = 1
  ossImportPaging.page = 1
  loadAll()
}

const handleProviderFilterChange = () => {
  if (filters.provider === 'amap') {
    filters.accountId = undefined
  } else {
    filters.amapSourceId = undefined
  }
}

const resetFilters = () => {
  filters.billingMonth = localMonth()
  filters.provider = ''
  filters.accountId = undefined
  filters.amapSourceId = undefined
  filters.matchStatus = 'all'
  filters.includeTencentZero = false
  filters.keyword = ''
  handleSearch()
}

const handleTencentZeroVisibilityChange = () => {
  recordPaging.page = 1
  loadRecords()
}

const handleRecordSizeChange = () => {
  recordPaging.page = 1
  loadRecords()
}

const openSyncDialog = () => {
  syncForm.accountIds = filters.accountId ? [filters.accountId] : []
  syncForm.mode = 'month'
  syncForm.billingMonth = filters.billingMonth || localMonth()
  syncForm.backfillMonths = 1
  syncDialogVisible.value = true
}

const openAliyunDetailSyncDialog = () => {
  const selected = filters.accountId
    ? availableAliyunAccounts.value.filter((account) => account.id === filters.accountId).map((account) => account.id)
    : []
  aliyunDetailSyncForm.accountIds = selected
  aliyunDetailSyncForm.billingMonth = filters.billingMonth || localMonth()
  aliyunDetailSyncDialogVisible.value = true
}

const handleSync = async () => {
  syncing.value = true
  try {
    const result = await syncCloudBills({
      accountIds: syncForm.accountIds.length > 0 ? syncForm.accountIds : undefined,
      billingMonth: syncForm.mode === 'month' ? syncForm.billingMonth : undefined,
      backfillMonths: syncForm.mode === 'backfill' ? syncForm.backfillMonths : 1
    })
    const parts = [`${result.successCount} 项成功`]
    if (result.failedCount > 0) parts.push(`${result.failedCount} 项失败`)
    if (result.skippedCount > 0) parts.push(`${result.skippedCount} 项跳过（已有同步进行中）`)
    const message = `同步完成：${parts.join('，')}`
    ElMessage.success(message)
    syncDialogVisible.value = false
    handleSearch()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    syncing.value = false
  }
}

const handleAliyunDetailSync = async () => {
  if (aliyunDetailSyncForm.accountIds.length === 0) {
    ElMessage.warning('请选择至少一个阿里云账号')
    return
  }
  detailSyncing.value = true
  try {
    const result = await syncAliyunBillDates({
      accountIds: aliyunDetailSyncForm.accountIds,
      billingMonth: aliyunDetailSyncForm.billingMonth
    })
    const applied = (result.results || []).reduce((total, item) => total + (item.dateApplyResult?.appliedCount || 0), 0)
    const alreadyPresent = (result.results || []).reduce((total, item) => total + (item.dateApplyResult?.alreadyPresentCount || 0), 0)
    const ambiguous = (result.results || []).reduce((total, item) => total + (item.dateApplyResult?.ambiguousCount || 0), 0)
    const unmatched = (result.results || []).reduce((total, item) => total + (item.dateApplyResult?.unmatchedCount || 0), 0)
    const invalidDate = (result.results || []).reduce((total, item) => total + (item.dateApplyResult?.invalidDateCount || 0), 0)
    const parts = [`${result.successCount} 个账号完成`]
    if (applied > 0) parts.push(`补全 ${applied} 条账单日期`)
    if (alreadyPresent > 0) parts.push(`${alreadyPresent} 条已有账单日期`)
    if (ambiguous > 0) parts.push(`${ambiguous} 条匹配不唯一未写入`)
    if (unmatched > 0) parts.push(`${unmatched} 条没有安全关联，未写入`)
    if (invalidDate > 0) parts.push(`${invalidDate} 条日期无效未写入`)
    if (result.failedCount > 0) parts.push(`${result.failedCount} 个账号失败`)
    if (result.skippedCount > 0) parts.push(`${result.skippedCount} 个账号未回填`)
    const noSafeFill = applied === 0 && alreadyPresent === 0 && (unmatched > 0 || ambiguous > 0 || invalidDate > 0)
    if (result.failedCount > 0 || result.skippedCount > 0 || noSafeFill) {
      const firstFailure = (result.results || []).find((item) => item.status !== 'success' && item.errorMessage)
      const noSafeFillMessage = noSafeFill && !firstFailure ? '；按日账单已查询，但无法与当前资源账单安全关联，未回填账单日' : ''
      ElMessage.warning(`${parts.join('，')}${firstFailure ? `；${firstFailure.accountName}：${firstFailure.errorMessage}` : noSafeFillMessage}`)
    } else {
      ElMessage.success(parts.join('，'))
    }
    aliyunDetailSyncDialogVisible.value = false
    handleSearch()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    detailSyncing.value = false
  }
}

const resetOssSourceForm = () => {
  const selectedAliyunAccount = filters.accountId && availableAliyunAccounts.value.some((account) => account.id === filters.accountId)
    ? filters.accountId
    : undefined
  Object.assign(ossSourceForm, {
    name: '',
    readerCloudAccountId: selectedAliyunAccount,
    targetCloudAccountId: selectedAliyunAccount,
    expectedAccountUid: '',
    bucket: '',
    endpoint: '',
    pathPrefix: '',
    fileFormat: 'v2_consume_detail' as AliyunBillOSSFileFormat,
    enabled: true
  })
}

const openAliyunOSSSourceDialog = async () => {
  try {
    await loadOssSources()
    ossSourceDialogVisible.value = true
  } catch {
    // The request interceptor already reports a concise server-side error.
  }
}

const openCreateAliyunOSSSource = () => {
  ossSourceEditingId.value = null
  resetOssSourceForm()
  ossSourceFormDialogVisible.value = true
}

const openEditAliyunOSSSource = (source: AliyunBillOSSSource) => {
  ossSourceEditingId.value = source.id
  Object.assign(ossSourceForm, {
    name: source.name || '',
    readerCloudAccountId: source.readerCloudAccountId,
    targetCloudAccountId: source.targetCloudAccountId,
    expectedAccountUid: source.expectedAccountUid || '',
    bucket: source.bucket || '',
    endpoint: source.endpoint || '',
    pathPrefix: source.pathPrefix || '',
    fileFormat: source.fileFormat,
    enabled: source.enabled
  })
  ossSourceFormDialogVisible.value = true
}

const handleSaveAliyunOSSSource = async () => {
  if (!ossSourceForm.readerCloudAccountId || !ossSourceForm.targetCloudAccountId) {
    ElMessage.warning('请选择 OSS 读取账号和目标云账号')
    return
  }
  if (!ossSourceForm.expectedAccountUid.trim() || !ossSourceForm.bucket.trim() || !ossSourceForm.endpoint.trim() || !ossSourceForm.pathPrefix.trim()) {
    ElMessage.warning('请填写阿里云账号 UID、OSS Bucket、Endpoint 和账单目录前缀')
    return
  }
  ossSourceSaving.value = true
  try {
    const payload = {
      name: ossSourceForm.name.trim(),
      readerCloudAccountId: ossSourceForm.readerCloudAccountId,
      targetCloudAccountId: ossSourceForm.targetCloudAccountId,
      expectedAccountUid: ossSourceForm.expectedAccountUid.trim(),
      bucket: ossSourceForm.bucket.trim(),
      endpoint: ossSourceForm.endpoint.trim(),
      pathPrefix: ossSourceForm.pathPrefix.trim(),
      fileFormat: ossSourceForm.fileFormat,
      enabled: ossSourceForm.enabled
    }
    if (ossSourceEditingId.value) {
      await updateAliyunBillOSSSource(ossSourceEditingId.value, payload)
      ElMessage.success('OSS 账单详单来源已更新')
    } else {
      await createAliyunBillOSSSource(payload)
      ElMessage.success('OSS 账单详单来源已保存')
    }
    ossSourceFormDialogVisible.value = false
    await loadOssSources()
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    ossSourceSaving.value = false
  }
}

const handleDeleteAliyunOSSSource = async (source: AliyunBillOSSSource) => {
  try {
    await ElMessageBox.confirm(`删除来源“${source.name}”仅会移除平台配置和不会删除 OSS 文件或阿里云账单订阅，是否继续？`, '删除 OSS 账单来源', {
      type: 'warning',
      confirmButtonText: '删除配置',
      cancelButtonText: '取消'
    })
    await deleteAliyunBillOSSSource(source.id)
    ElMessage.success('OSS 账单详单来源已删除')
    await loadOssSources()
  } catch {
    // Cancellation and HTTP errors are already represented in the UI.
  }
}

const resetAliyunOSSCandidates = () => {
  ossCandidates.value = []
  selectedOssCandidates.value = []
}

const openAliyunOSSImportDialog = async () => {
  try {
    await loadOssSources()
    if (enabledOssSources.value.length === 0) {
      ElMessage.warning('请先新增并启用 OSS 账单详单来源')
      ossSourceDialogVisible.value = true
      return
    }
    const selectedSource = filters.accountId
      ? enabledOssSources.value.find((source) => source.targetCloudAccountId === filters.accountId)
      : undefined
    ossImportForm.sourceId = selectedSource?.id || enabledOssSources.value[0].id
    ossImportForm.billingMonth = filters.billingMonth || localMonth()
    resetAliyunOSSCandidates()
    ossImportDialogVisible.value = true
  } catch {
    // The request interceptor already reports a concise server-side error.
  }
}

const handleScanAliyunOSSObjects = async () => {
  if (!ossImportForm.sourceId) {
    ElMessage.warning('请选择 OSS 账单详单来源')
    return
  }
  ossScanning.value = true
  try {
    const result = await scanAliyunBillOSSObjects(ossImportForm.sourceId, ossImportForm.billingMonth)
    ossCandidates.value = result.list || []
    selectedOssCandidates.value = []
    if (ossCandidates.value.length === 0) {
      ElMessage.warning('该账期没有扫描到 CSV 或 ZIP 账单文件，请检查 Bucket、目录和订阅投递时间')
    } else {
      ElMessage.success(`扫描到 ${ossCandidates.value.length} 个候选文件，请明确勾选要导入的文件`)
    }
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    ossScanning.value = false
  }
}

const handleAliyunOSSCandidateSelection = (rows: AliyunBillOSSObject[]) => {
  selectedOssCandidates.value = rows || []
  if (selectedOssCandidates.value.length > maxAliyunOSSImportObjects) {
    ElMessage.warning(`单次最多导入 ${maxAliyunOSSImportObjects} 个 OSS 账单文件，请缩小选择范围`)
  }
}

const isAliyunOSSCandidateSelectable = (candidate: AliyunBillOSSObject) => Number(candidate.size || 0) <= maxAliyunOSSObjectBytes

const handleImportAliyunOSSDetails = async () => {
  if (!ossImportForm.sourceId || selectedOssCandidates.value.length === 0) {
    ElMessage.warning('请先扫描并选择至少一个 OSS 账单文件')
    return
  }
  if (selectedOssCandidates.value.length > maxAliyunOSSImportObjects) {
    ElMessage.warning(`单次最多导入 ${maxAliyunOSSImportObjects} 个 OSS 账单文件`)
    return
  }
  if (selectedOssCandidates.value.some((candidate) => Number(candidate.size || 0) > maxAliyunOSSObjectBytes)) {
    ElMessage.warning(`单个 OSS 账单文件不能超过 ${maxAliyunOSSObjectMiB} MiB`)
    return
  }
  ossImporting.value = true
  try {
    const result = await importAliyunBillOSSDetails({
      sourceId: ossImportForm.sourceId,
      billingMonth: ossImportForm.billingMonth,
      objectKeys: selectedOssCandidates.value.map((item) => item.key)
    })
    const imports = result.imports || []
    const applied = imports.reduce((total, item) => total + (item.appliedCount || 0), 0)
    const unmatched = imports.reduce((total, item) => total + (item.unmatchedCount || 0), 0)
    const ambiguous = imports.reduce((total, item) => total + (item.ambiguousCount || 0), 0)
    const parts = [`${result.successCount} 个文件完成`]
    if (applied > 0) parts.push(`补全 ${applied} 条时间字段`)
    if (unmatched > 0) parts.push(`${unmatched} 条未匹配`)
    if (ambiguous > 0) parts.push(`${ambiguous} 条歧义未写入`)
    if (result.failedCount > 0) parts.push(`${result.failedCount} 个文件失败`)
    if (result.skippedCount > 0) parts.push(`${result.skippedCount} 个文件已跳过（可能已导入或无新增可补全项）`)
    if (result.failedCount > 0 || result.skippedCount > 0 || (applied === 0 && (unmatched > 0 || ambiguous > 0))) {
      const firstIssue = imports.find((item) => item.status !== 'success' && item.errorMessage)
      ElMessage.warning(`${parts.join('，')}${firstIssue ? `；${firstIssue.errorMessage}` : ''}`)
    } else {
      ElMessage.success(parts.join('，'))
    }
    ossImportDialogVisible.value = false
    resetAliyunOSSCandidates()
    await Promise.all([loadOssImports(), loadRecords(), loadOverview()])
  } catch {
    // The request interceptor already reports a concise server-side error.
  } finally {
    ossImporting.value = false
  }
}

const providerLabel = (provider?: string) => ({ aliyun: '阿里云', tencent: '腾讯云', amap: '高德开放平台' }[provider || ''] || provider || '-')
const providerTagType = (provider?: string) => provider === 'aliyun' ? 'warning' : provider === 'amap' ? 'success' : provider === 'tencent' ? 'info' : 'info'
const formatPaymentMode = (value?: string) => {
  const raw = value?.trim()
  if (!raw) return '-'
  const normalized = raw.toLowerCase().replace(/[\s_-]/g, '')
  const labels: Record<string, string> = {
    subscription: '包年包月',
    subscriptionorder: '包年包月',
    prepaid: '包年包月',
    payasyougo: '按量付费',
    postpaid: '按量付费',
    freequota: '免费配额',
    package: '套餐 / 流量包',
    flowpackage: '流量包抵扣',
    packagededuction: '套餐 / 流量包抵扣',
    balancededuction: '余额扣费',
    balance: '余额扣费'
  }
  return labels[normalized] || raw
}
const amapUsageSummary = (row: CloudBillRecord) => {
  if (row.provider !== 'amap') return ''
  const parts: string[] = []
  const unit = row.usageUnit || ''
  if (Number(row.usageQuantity || 0) > 0) parts.push(`计费用量 ${row.usageQuantity}${unit}`)
  if (Number(row.freeQuota || 0) > 0) parts.push(`免费额度 ${row.freeQuota}${unit}`)
  if (Number(row.deductionQuantity || 0) > 0) parts.push(`套餐抵扣 ${row.deductionQuantity}${unit}`)
  if (row.packageName) parts.push(row.packageName)
  if (Number(row.balanceAmount || 0) > 0) parts.push(`余额 ${formatAmount(row.balanceAmount)} ${row.currency || 'CNY'}`)
  return parts.join(' · ')
}
const syncTriggerLabel = (triggerType?: string) => ({
  manual: '手动同步',
  manual_amap: '高德手动同步',
  manual_aliyun_detail: '阿里云详单校验',
  manual_aliyun_bill_date: '阿里云账单日补全',
  manual_aliyun_oss_detail: '阿里云 OSS 详单导入',
  scheduled: '自动同步',
  scheduled_daily: '每日自动同步',
  scheduled_monthly: '月初补齐'
}[triggerType || ''] || triggerType || '-')
const jobStatusType = (status?: string) => ({ success: 'success', failed: 'danger', running: 'warning', skipped: 'info' }[status || ''] || 'info')
const jobStatusLabel = (status?: string) => ({ success: '成功', failed: '失败', running: '同步中', skipped: '已跳过' }[status || ''] || status || '-')
const amapAuthorizationTagType = (status?: string) => ({
  active: 'success',
  expiring: 'warning',
  expired: 'danger',
  attention: 'warning',
  unverified: 'info',
  missing: 'danger',
  disabled: 'info'
}[status || ''] || 'info')
const formatAmount = (value?: number) => new Intl.NumberFormat('zh-CN', {
  minimumFractionDigits: 2,
  maximumFractionDigits: 2
}).format(Number(value || 0))
const formatAmapUsageQuantity = (value?: number, unit?: string) => {
  const amount = Number(value || 0)
  const formatted = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 }).format(amount)
  return `${formatted}${unit?.trim() || '次'}`
}
const amapUsagePercent = (value?: number) => {
  const amount = Number(value || 0)
  if (!Number.isFinite(amount) || amount <= 0) return 0
  return Math.min(100, Math.round(amount * 100) / 100)
}
const formatPercent = (value?: number) => {
  const amount = Number(value || 0)
  return `${amount > 0 ? '+' : ''}${amount.toFixed(2)}%`
}
const formatTime = (value?: string) => value || '-'
const formatByteSize = (value?: number) => {
  const bytes = Number(value || 0)
  if (!Number.isFinite(bytes) || bytes < 0) return '-'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
const ossSourceName = (sourceId?: number) => ossSources.value.find((source) => source.id === sourceId)?.name || `来源 #${sourceId || '-'}`
const ossFormatLabel = (format?: AliyunBillOSSFileFormat) => ({
  v2_consume_detail: '新版消费明细',
  legacy_instance_detail: '旧版实例明细'
}[format || ''] || format || '-')
const formatDateTime = (value?: string) => {
  const dateTime = value?.trim()
  if (!dateTime) return '-'
  return dateTime.replace('T', ' ').replace(/\.\d+(?=(?:Z|[+-]\d{2}:?\d{2})?$)/, '')
}
const formatBillingTime = (value?: string, provider?: string, billingDate?: string, billingDateEnd?: string, billingDateCount?: number) => {
  const dateTime = formatDateTime(value)
  if (dateTime !== '-') return dateTime
  if (provider === 'aliyun' && billingDate?.trim()) {
    const start = billingDate.trim()
    const end = billingDateEnd?.trim()
    const count = Number(billingDateCount || 0)
    const range = end && end !== start ? `${start} 至 ${end}` : start
    return count > 1 ? `账单日 ${range}（${count} 天）` : `账单日 ${range}`
  }
  if (billingDate?.trim()) return `账单日 ${billingDate.trim()}`
  return provider === 'aliyun' ? '资源账单未提供' : '-'
}
const isAliyunMissingPaymentTime = (record: CloudBillRecord) => record.provider === 'aliyun' && !record.paymentTime?.trim() && !record.billingDate?.trim()
const formatServicePeriod = (startTime?: string, endTime?: string, duration?: string, durationUnit?: string) => {
  const start = formatDateTime(startTime)
  const end = formatDateTime(endTime)
  if (start !== '-' || end !== '-') return `${start} 至 ${end}`

  const value = duration?.trim()
  if (!value) return '-'
  const secondsDuration = formatSecondsDuration(value, durationUnit)
  if (secondsDuration) return `时长：${secondsDuration}`
  const unit = formatServicePeriodUnit(durationUnit)
  return unit ? `时长：${value}${unit}` : `时长：${value}（云厂商未提供单位）`
}

const secondsUnits = new Set(['秒', '秒钟', 's', 'sec', 'secs', 'second', 'seconds'])
const formatSecondsDuration = (value: string, unit?: string) => {
  const normalizedUnit = unit?.trim().toLowerCase() || ''
  if (!secondsUnits.has(normalizedUnit) || !/^\d+(?:\.0+)?$/.test(value)) return ''
  const totalSeconds = Number(value)
  if (!Number.isSafeInteger(totalSeconds) || totalSeconds < 0) return ''
  if (totalSeconds === 0) return '0秒'

  let remaining = totalSeconds
  const days = Math.floor(remaining / 86400)
  remaining %= 86400
  const hours = Math.floor(remaining / 3600)
  remaining %= 3600
  const minutes = Math.floor(remaining / 60)
  const seconds = remaining % 60
  const parts: string[] = []
  if (days > 0) parts.push(`${days}天`)
  if (hours > 0) parts.push(`${hours}小时`)
  if (minutes > 0) parts.push(`${minutes}分钟`)
  if (seconds > 0) parts.push(`${seconds}秒`)
  return parts.join('')
}

const formatServicePeriodSource = (value?: string, unit?: string) => {
  const duration = value?.trim()
  if (!duration) return ''
  const durationUnit = unit?.trim()
  return durationUnit ? `云厂商原始时长：${duration} ${durationUnit}` : `云厂商原始时长：${duration}`
}

const formatServicePeriodUnit = (value?: string) => {
  const normalized = value?.trim().toLowerCase()
  if (!normalized || normalized === '?' || normalized === '-') return ''
  const labels: Record<string, string> = {
    month: '个月', months: '个月', m: '个月',
    '月': '个月', '个月': '个月',
    year: '年', years: '年', y: '年', '年': '年',
    day: '天', days: '天', d: '天', '天': '天',
    hour: '小时', hours: '小时', h: '小时', '小时': '小时',
    second: '秒', seconds: '秒', sec: '秒', secs: '秒', s: '秒', '秒': '秒', '秒钟': '秒'
  }
  return labels[normalized] || ` ${value?.trim()}`
}

onMounted(async () => {
  try {
    await Promise.all([loadAccounts(), loadOssSources(), loadAmapBillingSources()])
  } catch {
    // The bill page remains usable for existing local data when account loading fails.
  }
  await loadAll()
})
</script>

<style scoped>
.sync-info,
.account-cell,
.card-heading {
  display: flex;
  align-items: center;
}

.secondary-text,
.metric-hint,
.sync-info,
.card-heading small {
  color: #909399;
  font-size: 13px;
}

.billing-notice {
  margin-bottom: 12px;
}

.tencent-zero-toggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: #606266;
  font-size: 13px;
  white-space: nowrap;
}

.metric-grid,
.breakdown-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}

.metric-grid {
  margin-bottom: 8px;
}

.metric-card {
  min-height: 128px;
  display: flex;
  flex-direction: column;
  padding: 18px;
  border: 1px solid #ebeef5;
  border-radius: 12px;
  background: #fff;
  box-shadow: 0 2px 10px rgb(31 41 55 / 4%);
}

.primary-metric {
  border-color: #dbeafe;
  background: linear-gradient(135deg, #eff6ff, #fff);
}

.metric-label {
  color: #606266;
  font-size: 13px;
}

.metric-value {
  margin-top: 12px;
  color: #1f2937;
  font-size: 26px;
  line-height: 30px;
}

.metric-value small {
  color: #909399;
  font-size: 14px;
  font-weight: 500;
}

.metric-unit {
  margin-top: 4px;
  color: #909399;
  font-size: 12px;
}

.metric-hint {
  margin-top: auto;
  padding-top: 10px;
}

.is-increase { color: #dc2626; }
.is-decrease { color: #16a34a; }

.sync-info {
  justify-content: flex-end;
  min-height: 28px;
  padding-right: 2px;
}

.source-panel {
  overflow: hidden;
}

.usage-panel {
  overflow: hidden;
}

.usage-panel :deep(.el-alert) {
  margin-bottom: 2px;
}

.usage-toolbar {
  justify-content: flex-end;
}

.usage-source-select {
  width: 220px;
}

.source-panel :deep(.el-alert) {
  margin-bottom: 2px;
}

.account-cell {
  gap: 7px;
}

.secondary-text {
  display: block;
  margin-top: 3px;
}

.billing-time-cell {
  min-width: 0;
  font-size: 12px;
  line-height: 18px;
}

.billing-time-line {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.missing-provider-time {
  cursor: help;
}

.amount {
  color: #1d4ed8;
  font-weight: 600;
}

.breakdown-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.card-heading {
  justify-content: space-between;
  padding: 15px 16px 10px;
  color: #303133;
  font-weight: 600;
}

.sync-form :deep(.el-alert) {
  align-items: flex-start;
}

.dialog-toolbar {
  display: flex;
  justify-content: flex-end;
  margin: 14px 0;
}

.oss-import-filter-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.oss-candidate-table {
  margin-top: 14px;
}

.oss-selection-hint {
  margin: 10px 0 0;
  color: #909399;
  font-size: 13px;
}

.oss-selection-hint.is-warning {
  color: #e6a23c;
}

@media (max-width: 1100px) {
  .metric-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 760px) {
  .metric-grid,
  .breakdown-grid { grid-template-columns: 1fr; }
  .oss-import-filter-row { align-items: stretch; flex-direction: column; width: 100%; }
  .oss-import-filter-row .el-button { width: 100%; }
  .sync-info { justify-content: flex-start; margin: 6px 0; }
}
</style>
