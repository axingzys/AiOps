<template>
  <div class="nginx-config-container">
    <!-- 页面标题和操作按钮 -->
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><Setting /></el-icon>
        </div>
        <div>
          <h2 class="page-title">数据源配置</h2>
          <p class="page-subtitle">管理 Nginx 数据源</p>
        </div>
      </div>
      <div class="header-actions">
        <el-button class="black-button" @click="handleAdd">
          <el-icon style="margin-right: 6px;"><Plus /></el-icon>
          新增数据源
        </el-button>
        <el-button @click="loadData">
          <el-icon style="margin-right: 6px;"><Refresh /></el-icon>
          刷新
        </el-button>
      </div>
    </div>

    <!-- 筛选条件 -->
    <div class="search-bar">
      <div class="search-inputs">
        <el-select v-model="filterForm.type" placeholder="数据源类型" clearable class="search-input">
          <el-option label="主机Nginx" value="host" />
          <el-option label="K8s Ingress" value="k8s_ingress" />
        </el-select>
        <el-select v-model="filterForm.status" placeholder="状态" clearable class="search-input-xs">
          <el-option label="启用" :value="1" />
          <el-option label="禁用" :value="0" />
        </el-select>
        <el-select v-model="filterForm.clusterId" placeholder="K8s 集群" clearable filterable class="search-input" :disabled="filterForm.type === 'host'">
          <el-option
            v-for="cluster in clusters"
            :key="cluster.ID || cluster.id"
            :label="cluster.name"
            :value="cluster.ID || cluster.id"
          />
        </el-select>
        <el-input v-model="filterForm.namespace" placeholder="Namespace" clearable class="search-input-xs" :disabled="filterForm.type === 'host'" />
      </div>
      <div class="search-actions">
        <el-button class="black-button" @click="loadData">查询</el-button>
        <el-button class="reset-btn" @click="handleReset">重置</el-button>
      </div>
    </div>

    <!-- 表格 -->
    <div class="table-wrapper">
      <el-table :data="tableData" v-loading="loading" class="modern-table">
        <el-table-column label="名称" prop="name" min-width="150" />
        <el-table-column label="类型" prop="type" width="120" align="center">
          <template #default="{ row }">
            <el-tag v-if="row.type === 'host'" type="primary" effect="dark">主机Nginx</el-tag>
            <el-tag v-else type="success" effect="dark">K8s Ingress</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="描述" prop="description" min-width="200" show-overflow-tooltip />
        <el-table-column label="状态" prop="status" width="100" align="center">
          <template #default="{ row }">
            <el-switch
              v-model="row.status"
              :active-value="1"
              :inactive-value="0"
              @change="handleStatusChange(row)"
            />
          </template>
        </el-table-column>
        <el-table-column label="健康" width="110" align="center">
          <template #default="{ row }">
            <el-tag :type="healthTagType(row)" effect="dark">{{ healthText(row) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="采集间隔" prop="collectInterval" width="100" align="center">
          <template #default="{ row }">
            {{ row.collectInterval }}秒
          </template>
        </el-table-column>
        <el-table-column label="最近采集" prop="lastCollectAt" width="180">
          <template #default="{ row }">
            {{ formatTime(row.lastCollectAt) || '-' }}
          </template>
        </el-table-column>
        <el-table-column label="最近入库" prop="lastCollectLogs" width="100" align="right">
          <template #default="{ row }">
            {{ row.lastCollectLogs || 0 }}
          </template>
        </el-table-column>
        <el-table-column label="最近错误" prop="lastError" min-width="180" show-overflow-tooltip>
          <template #default="{ row }">
            <span :class="{ 'error-text': row.lastError }">{{ row.lastError || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="创建时间" prop="createdAt" width="180">
          <template #default="{ row }">
            {{ formatTime(row.createdAt) }}
          </template>
        </el-table-column>
        <el-table-column label="操作" width="180" fixed="right" align="center">
          <template #default="{ row }">
            <div class="action-btns">
              <el-tooltip content="立即采集" placement="top">
                <el-button link type="success" @click="handleCollect(row)" class="action-btn" :disabled="row.status !== 1">
                  <el-icon :size="18"><VideoPlay /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="健康详情" placement="top">
                <el-button link type="info" @click="handleHealth(row)" class="action-btn">
                  <el-icon :size="18"><View /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="编辑" placement="top">
                <el-button link type="primary" @click="handleEdit(row)" class="action-btn">
                  <el-icon :size="18"><Edit /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="删除" placement="top">
                <el-button link type="danger" class="action-btn" @click="handleDelete(row)">
                  <el-icon :size="18"><Delete /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <!-- 分页 -->
      <div class="pagination-wrapper">
        <el-pagination
          v-model:current-page="pagination.page"
          v-model:page-size="pagination.pageSize"
          :total="pagination.total"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next, jumper"
          @size-change="loadData"
          @current-change="loadData"
        />
      </div>
    </div>

    <!-- 新增/编辑对话框 -->
    <el-dialog
      v-model="dialogVisible"
      :title="isEdit ? '编辑数据源' : '新增数据源'"
      width="50%"
      destroy-on-close
      class="config-dialog"
      :close-on-click-modal="false"
    >
      <el-form
        ref="formRef"
        :model="formData"
        :rules="formRules"
        label-width="90px"
        label-position="left"
        class="dialog-form"
      >
        <!-- 基本信息 -->
        <div class="form-section">
          <div class="section-header">
            <el-icon><InfoFilled /></el-icon>
            <span>基本信息</span>
          </div>
          <div class="section-content">
            <el-form-item label="名称" prop="name">
              <el-input v-model="formData.name" placeholder="请输入数据源名称" />
            </el-form-item>

            <el-form-item label="类型" prop="type">
              <el-select v-model="formData.type" placeholder="请选择数据源类型" style="width: 100%">
                <el-option label="主机Nginx" value="host" />
                <el-option label="K8s Ingress" value="k8s_ingress" />
              </el-select>
            </el-form-item>

            <el-form-item label="描述">
              <el-input
                v-model="formData.description"
                type="textarea"
                :rows="2"
                placeholder="请输入描述（选填）"
                resize="none"
              />
            </el-form-item>
          </div>
        </div>

        <!-- 主机配置 -->
        <div class="form-section" v-if="formData.type === 'host'">
          <div class="section-header">
            <el-icon><Monitor /></el-icon>
            <span>主机配置</span>
          </div>
          <div class="section-content">
            <el-form-item label="关联主机" prop="hostId">
              <el-select v-model="formData.hostId" placeholder="请选择主机" style="width: 100%" filterable>
                <el-option
                  v-for="host in hosts"
                  :key="host.ID || host.id"
                  :label="`${host.name} (${host.ip})`"
                  :value="host.ID || host.id"
                />
              </el-select>
            </el-form-item>

            <el-form-item label="日志路径" prop="logPath">
              <el-input v-model="formData.logPath" placeholder="/var/log/nginx/access.log" />
            </el-form-item>

            <el-form-item label="日志格式" prop="logFormat">
              <el-select v-model="formData.logFormat" placeholder="请选择日志格式" style="width: 100%">
                <el-option label="combined" value="combined" />
                <el-option label="main" value="main" />
                <el-option label="json" value="json" />
              </el-select>
            </el-form-item>
          </div>
        </div>

        <!-- K8s Ingress 配置 -->
        <div class="form-section" v-if="formData.type === 'k8s_ingress'">
          <div class="section-header">
            <el-icon><Platform /></el-icon>
            <span>K8s 配置</span>
          </div>
          <div class="section-content">
            <el-form-item label="关联集群" prop="clusterId">
              <el-select v-model="formData.clusterId" placeholder="请选择集群" style="width: 100%" filterable>
                <el-option
                  v-for="cluster in clusters"
                  :key="cluster.ID || cluster.id"
                  :label="cluster.name"
                  :value="cluster.ID || cluster.id"
                />
              </el-select>
            </el-form-item>

            <el-form-item label="命名空间" prop="namespace">
              <el-input v-model="formData.namespace" placeholder="ingress-nginx" />
            </el-form-item>

            <el-form-item label="Ingress名称" prop="ingressName">
              <el-input v-model="formData.ingressName" placeholder="nginx-ingress-controller (可选)" />
            </el-form-item>

            <el-form-item label="Pod选择器">
              <el-input
                v-model="formData.k8sPodSelector"
                placeholder="app.kubernetes.io/name=ingress-nginx"
              />
            </el-form-item>

            <el-form-item label="容器名称">
              <el-input v-model="formData.k8sContainerName" placeholder="controller" />
            </el-form-item>

            <el-form-item label="日志格式" prop="logFormat">
              <el-select v-model="formData.logFormat" placeholder="请选择日志格式" style="width: 100%">
                <el-option label="combined" value="combined" />
                <el-option label="json" value="json" />
              </el-select>
            </el-form-item>
          </div>
        </div>

        <!-- 采集配置 -->
        <div class="form-section">
          <div class="section-header">
            <el-icon><Timer /></el-icon>
            <span>采集配置</span>
          </div>
          <div class="section-content">
            <el-form-item label="采集间隔" prop="collectInterval">
              <div class="number-input-wrapper">
                <el-input-number
                  v-model="formData.collectInterval"
                  :min="10"
                  :max="3600"
                  :step="10"
                  controls-position="right"
                  size="default"
                />
                <span class="unit">秒</span>
              </div>
            </el-form-item>

            <el-form-item label="启用状态" prop="status">
              <el-switch
                v-model="formData.status"
                :active-value="1"
                :inactive-value="0"
                inline-prompt
                active-text="启用"
                inactive-text="禁用"
                style="--el-switch-on-color: #000; --el-switch-off-color: #dcdfe6"
              />
            </el-form-item>
          </div>
        </div>

        <!-- 高级功能 -->
        <div class="form-section">
          <div class="section-header">
            <el-icon><Operation /></el-icon>
            <span>高级功能</span>
          </div>
          <div class="section-content">
            <div class="feature-item">
              <div class="feature-info">
                <div class="feature-title">
                  <el-icon><Location /></el-icon>
                  <span>地理位置解析</span>
                </div>
                <div class="feature-desc">启用后将自动解析访问者 IP 的地理位置信息</div>
              </div>
              <el-switch
                v-model="formData.geoEnabled"
                inline-prompt
                active-text="开"
                inactive-text="关"
                style="--el-switch-on-color: #000; --el-switch-off-color: #dcdfe6"
              />
            </div>

            <div class="feature-item session-feature">
              <div class="feature-info">
                <div class="feature-title">
                  <el-icon><User /></el-icon>
                  <span>会话跟踪</span>
                  <el-tag size="small" type="success" effect="plain">已开放</el-tag>
                </div>
                <div class="feature-desc">按访客连续请求生成会话，用于真实新老访客、跳出率和访问路径分析</div>
                <div v-if="formData.sessionEnabled" class="session-settings">
                  <span class="session-setting-label">超时</span>
                  <el-input-number
                    v-model="formData.sessionTimeoutMinutes"
                    :min="5"
                    :max="1440"
                    :step="5"
                    size="small"
                    controls-position="right"
                  />
                  <span class="session-setting-unit">分钟</span>
                  <el-select v-model="formData.visitorKeyStrategy" size="small" style="width: 160px">
                    <el-option label="IP + User-Agent" value="ip_ua" />
                    <el-option label="仅 IP" value="ip" />
                    <el-option label="Header/Cookie" value="custom" />
                  </el-select>
                  <el-input
                    v-if="formData.visitorKeyStrategy === 'custom'"
                    v-model="formData.visitorKeyHeader"
                    size="small"
                    placeholder="Header 名，例如 X-Visitor-ID"
                    style="width: 210px"
                  />
                  <el-input
                    v-if="formData.visitorKeyStrategy === 'custom'"
                    v-model="formData.visitorKeyCookie"
                    size="small"
                    placeholder="Cookie 名，例如 sid"
                    style="width: 190px"
                  />
                </div>
              </div>
              <el-switch
                v-model="formData.sessionEnabled"
                inline-prompt
                active-text="开"
                inactive-text="关"
                style="--el-switch-on-color: #000; --el-switch-off-color: #dcdfe6"
              />
            </div>

            <div class="feature-item">
              <div class="feature-info">
                <div class="feature-title">
                  <el-icon><Platform /></el-icon>
                  <span>真实 IP 提取</span>
                  <el-tag size="small" type="success" effect="plain">P2</el-tag>
                </div>
                <div class="feature-desc">从 CDN / 代理 Header 中提取真实访客 IP，影响 UV、Geo、Top IP、安全分析和会话识别</div>
                <div v-if="formData.realIpEnabled" class="advanced-settings">
                  <el-input
                    v-model="formData.realIpHeaderPriority"
                    placeholder="Header 优先级，逗号分隔"
                    size="small"
                  />
                  <el-select v-model="formData.realIpXffMode" size="small" style="width: 160px">
                    <el-option label="首个非可信代理" value="first_untrusted" />
                    <el-option label="首个 IP" value="first" />
                  </el-select>
                  <el-input
                    v-model="formData.trustedProxyCidrs"
                    type="textarea"
                    :rows="2"
                    placeholder="可信代理 CIDR，逗号或换行分隔"
                  />
                </div>
              </div>
              <el-switch
                v-model="formData.realIpEnabled"
                inline-prompt
                active-text="开"
                inactive-text="关"
                style="--el-switch-on-color: #000; --el-switch-off-color: #dcdfe6"
              />
            </div>

            <div class="feature-item">
              <div class="feature-info">
                <div class="feature-title">
                  <el-icon><Delete /></el-icon>
                  <span>保留策略自动清理</span>
                  <el-tag size="small" type="success" effect="plain">审计</el-tag>
                </div>
                <div class="feature-desc">按保留天数定期清理明细、任务、失败样例和导出审计，执行记录可在采集任务页查看</div>
                <div class="advanced-settings">
                  <div class="inline-switches">
                    <el-checkbox v-model="formData.retentionAutoCleanupEnabled">启用自动清理</el-checkbox>
                  </div>
                  <div v-if="formData.retentionAutoCleanupEnabled" class="session-settings">
                    <span class="session-setting-label">保留</span>
                    <el-input-number v-model="formData.retentionDays" :min="1" :max="3650" size="small" controls-position="right" />
                    <span class="session-setting-unit">天</span>
                    <span class="session-setting-label">间隔</span>
                    <el-input-number
                      v-model="formData.retentionCleanupIntervalHour"
                      :min="1"
                      :max="720"
                      size="small"
                      controls-position="right"
                    />
                    <span class="session-setting-unit">小时</span>
                  </div>
                </div>
              </div>
            </div>

            <div class="feature-item">
              <div class="feature-info">
                <div class="feature-title">
                  <el-icon><View /></el-icon>
                  <span>日志展示脱敏</span>
                  <el-tag size="small" type="warning" effect="plain">安全</el-tag>
                </div>
                <div class="feature-desc">访问明细、会话列表和访问路径展示时隐藏 IP 尾段与敏感 Query 参数，不影响原始采集入库</div>
                <div class="advanced-settings">
                  <div class="inline-switches">
                    <el-checkbox v-model="formData.maskIpEnabled">IP 脱敏</el-checkbox>
                    <el-checkbox v-model="formData.maskQueryEnabled">Query 参数脱敏</el-checkbox>
                  </div>
                  <el-input
                    v-if="formData.maskQueryEnabled"
                    v-model="formData.sensitiveQueryKeys"
                    placeholder="敏感参数名，逗号分隔。默认已包含 token/password/sign/code/phone/email 等"
                    size="small"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>
      </el-form>

      <template #footer>
        <div class="dialog-footer">
          <el-button @click="dialogVisible = false" class="cancel-btn">取消</el-button>
          <el-button class="black-button" :loading="submitLoading" @click="handleSubmit">
            {{ isEdit ? '保存' : '创建' }}
          </el-button>
        </div>
      </template>
    </el-dialog>

    <el-drawer v-model="healthVisible" title="数据源健康" size="520px">
      <div v-loading="healthLoading">
        <template v-if="currentHealth">
          <el-alert
            v-if="currentHealth.lastError"
            :title="currentHealth.lastError"
            type="warning"
            show-icon
            :closable="false"
            class="health-alert"
          />
          <el-descriptions :column="1" border>
            <el-descriptions-item label="数据源">{{ currentHealth.sourceName }}</el-descriptions-item>
            <el-descriptions-item label="健康状态">
              <el-tag :type="healthStatusTagType(currentHealth.status)" effect="dark">
                {{ healthStatusText(currentHealth.status) }}
              </el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="最近采集">{{ formatTime(currentHealth.lastCollectAt) || '-' }}</el-descriptions-item>
            <el-descriptions-item label="最近成功">{{ formatTime(currentHealth.lastSuccessAt) || '-' }}</el-descriptions-item>
            <el-descriptions-item label="最近失败">{{ formatTime(currentHealth.lastFailureAt) || '-' }}</el-descriptions-item>
            <el-descriptions-item label="连续失败">{{ currentHealth.consecutiveFailures }}</el-descriptions-item>
            <el-descriptions-item label="读取字节">{{ formatBytes(currentHealth.lastBytesRead) }}</el-descriptions-item>
            <el-descriptions-item label="读取/解析/入库">
              {{ currentHealth.lastLineTotal }}/{{ currentHealth.lastLineParsed }}/{{ currentHealth.lastLineInserted }}
            </el-descriptions-item>
            <el-descriptions-item label="重复/失败">
              {{ currentHealth.lastLineDuplicate }}/{{ currentHealth.lastLineFailed }}
            </el-descriptions-item>
            <el-descriptions-item label="解析失败率">
              {{ (currentHealth.parseFailureRate * 100).toFixed(2) }}%
            </el-descriptions-item>
            <el-descriptions-item label="文件大小">{{ formatBytes(currentHealth.logFileSize) }}</el-descriptions-item>
            <el-descriptions-item label="当前 offset">{{ currentHealth.currentOffset }}</el-descriptions-item>
            <el-descriptions-item label="当前 inode">{{ currentHealth.currentInode }}</el-descriptions-item>
            <el-descriptions-item label="采集延迟">{{ currentHealth.collectDelaySeconds }}s</el-descriptions-item>
            <el-descriptions-item label="下次采集">{{ formatTime(currentHealth.nextCollectAt) || '-' }}</el-descriptions-item>
          </el-descriptions>
          <div v-if="currentHealth.checkpoints?.length" class="checkpoint-section">
            <div class="section-title">采集 Checkpoint</div>
            <el-table :data="currentHealth.checkpoints" size="small" border max-height="260">
              <el-table-column label="来源" prop="sourceIdentity" min-width="180" show-overflow-tooltip />
              <el-table-column label="对象" prop="filePath" min-width="220" show-overflow-tooltip />
              <el-table-column label="Offset" prop="lastOffset" width="110" align="right" />
              <el-table-column label="大小" width="100" align="right">
                <template #default="{ row }">{{ formatBytes(row.fileSize) }}</template>
              </el-table-column>
              <el-table-column label="inode" prop="fileInode" width="100" align="right" />
              <el-table-column label="最近采集" width="160">
                <template #default="{ row }">{{ formatTime(row.lastCollectAt) || '-' }}</template>
              </el-table-column>
              <el-table-column label="最后行 Hash" prop="lastLineHash" width="150" show-overflow-tooltip />
            </el-table>
          </div>
        </template>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
import { Setting, Plus, Refresh, InfoFilled, Monitor, Platform, Timer, Operation, Location, User, Edit, Delete, VideoPlay, View } from '@element-plus/icons-vue'
import {
  getNginxSources,
  createNginxSource,
  updateNginxSource,
  deleteNginxSource,
  collectNginxSource,
  getNginxSourceHealth,
  type NginxSource,
  type NginxSourceHealth,
} from '@/api/nginx'
import { getHostList } from '@/api/host'
import { getClusterList } from '@/api/kubernetes'

const loading = ref(false)
const submitLoading = ref(false)
const dialogVisible = ref(false)
const healthVisible = ref(false)
const healthLoading = ref(false)
const isEdit = ref(false)
const tableData = ref<NginxSource[]>([])
const hosts = ref<any[]>([])
const clusters = ref<any[]>([])
const formRef = ref<FormInstance>()
const currentHealth = ref<NginxSourceHealth | null>(null)

const filterForm = ref({
  type: '',
  status: undefined as number | undefined,
  clusterId: undefined as number | undefined,
  namespace: '',
})

const pagination = ref({
  page: 1,
  pageSize: 10,
  total: 0,
})

const defaultFormData: NginxSource = {
  name: '',
  type: 'host',
  description: '',
  status: 1,
  hostId: undefined,
  logPath: '/var/log/nginx/access.log',
  logFormat: 'combined',
  clusterId: undefined,
  namespace: 'ingress-nginx',
  ingressName: '',
  k8sPodSelector: '',
  k8sContainerName: 'controller',
  geoEnabled: true,
  sessionEnabled: false,
  sessionTimeoutMinutes: 30,
  visitorKeyStrategy: 'ip_ua',
  visitorKeyHeader: '',
  visitorKeyCookie: '',
  realIpEnabled: true,
  realIpHeaderPriority: 'CF-Connecting-IP, True-Client-IP, X-Real-IP, X-Client-IP, X-Forwarded-For, remote_addr',
  realIpXffMode: 'first_untrusted',
  trustedProxyCidrs: '',
  maskIpEnabled: false,
  maskQueryEnabled: false,
  sensitiveQueryKeys: '',
  collectInterval: 60,
  retentionDays: 30,
  retentionAutoCleanupEnabled: false,
  retentionCleanupIntervalHour: 24,
}

const formData = ref<NginxSource>({ ...defaultFormData })

const formRules: FormRules = {
  name: [
    { required: true, message: '请输入数据源名称', trigger: 'blur' },
  ],
  type: [
    { required: true, message: '请选择数据源类型', trigger: 'change' },
  ],
}

// 格式化时间
const formatTime = (timeStr: string) => {
  if (!timeStr) return ''
  const date = new Date(timeStr)
  return date.toLocaleString('zh-CN')
}

// 加载数据
const loadData = async () => {
  loading.value = true
  try {
    const params: any = {
      page: pagination.value.page,
      pageSize: pagination.value.pageSize,
    }
    if (filterForm.value.type) {
      params.type = filterForm.value.type
    }
    if (filterForm.value.status !== undefined) {
      params.status = filterForm.value.status
    }
    if (filterForm.value.clusterId) {
      params.clusterId = filterForm.value.clusterId
    }
    if (filterForm.value.namespace) {
      params.namespace = filterForm.value.namespace
    }

    const res = await getNginxSources(params)
    // request.ts 拦截器已解包响应，直接返回 data
    tableData.value = res.list || res || []
    pagination.value.total = res.total || 0
  } catch (error) {
    console.error('获取数据源列表失败:', error)
    ElMessage.error('获取数据源列表失败')
  } finally {
    loading.value = false
  }
}

// 重置筛选
const handleReset = () => {
  filterForm.value = {
    type: '',
    status: undefined,
    clusterId: undefined,
    namespace: '',
  }
  pagination.value.page = 1
  loadData()
}

// 新增
const handleAdd = () => {
  isEdit.value = false
  formData.value = { ...defaultFormData }
  dialogVisible.value = true
}

// 编辑
const handleEdit = (row: NginxSource) => {
  isEdit.value = true
  formData.value = {
    ...defaultFormData,
    ...row,
    sessionTimeoutMinutes: row.sessionTimeoutMinutes || 30,
    visitorKeyStrategy: row.visitorKeyStrategy || 'ip_ua',
    visitorKeyHeader: row.visitorKeyHeader || '',
    visitorKeyCookie: row.visitorKeyCookie || '',
    realIpEnabled: row.realIpEnabled !== false,
    realIpHeaderPriority: row.realIpHeaderPriority || defaultFormData.realIpHeaderPriority,
    realIpXffMode: row.realIpXffMode || 'first_untrusted',
    trustedProxyCidrs: row.trustedProxyCidrs || '',
    maskIpEnabled: !!row.maskIpEnabled,
    maskQueryEnabled: !!row.maskQueryEnabled,
    sensitiveQueryKeys: row.sensitiveQueryKeys || '',
    retentionAutoCleanupEnabled: !!row.retentionAutoCleanupEnabled,
    retentionCleanupIntervalHour: row.retentionCleanupIntervalHour || 24,
  }
  dialogVisible.value = true
}

// 状态变更
const handleStatusChange = async (row: NginxSource) => {
  try {
    await updateNginxSource(row.id!, row)
    ElMessage.success('状态更新成功')
  } catch (error) {
    console.error('状态更新失败:', error)
    ElMessage.error('状态更新失败')
    row.status = row.status === 1 ? 0 : 1
  }
}

const handleCollect = async (row: NginxSource) => {
  try {
    await collectNginxSource(row.id!)
    ElMessage.success('已完成采集')
    loadData()
  } catch (error) {
    console.error('采集失败:', error)
    ElMessage.error('采集失败')
  }
}

const handleHealth = async (row: NginxSource) => {
  healthVisible.value = true
  healthLoading.value = true
  currentHealth.value = null
  try {
    currentHealth.value = await getNginxSourceHealth(row.id!)
  } catch (error) {
    console.error('获取健康状态失败:', error)
    ElMessage.error('获取健康状态失败')
  } finally {
    healthLoading.value = false
  }
}

// 删除
const handleDelete = async (row: NginxSource) => {
  try {
    await ElMessageBox.confirm(
      `确定要删除数据源「${row.name}」吗？`,
      '删除确认',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning',
      }
    )
    await deleteNginxSource(row.id!)
    ElMessage.success('删除成功')
    loadData()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('删除失败:', error)
      ElMessage.error('删除失败')
    }
  }
}

// 提交表单
const handleSubmit = async () => {
  if (!formRef.value) return

  try {
    await formRef.value.validate()
    submitLoading.value = true

    if (isEdit.value) {
      await updateNginxSource(formData.value.id!, formData.value)
      ElMessage.success('更新成功')
    } else {
      await createNginxSource(formData.value)
      ElMessage.success('创建成功')
    }

    dialogVisible.value = false
    loadData()
  } catch (error: any) {
    if (error !== 'cancel') {
      console.error('提交失败:', error)
      ElMessage.error(error.response?.data?.message || '提交失败')
    }
  } finally {
    submitLoading.value = false
  }
}

onMounted(() => {
  loadData()
  loadHosts()
  loadClusters()
})

// 加载主机列表
const loadHosts = async () => {
  try {
    const res = await getHostList({ page: 1, pageSize: 1000 })
    // request.ts 拦截器已解包，res 直接是 data 内容
    hosts.value = res.list || res || []
  } catch (error) {
    console.error('获取主机列表失败:', error)
  }
}

// 加载集群列表
const loadClusters = async () => {
  try {
    const res = await getClusterList() as any
    // request.ts 拦截器已解包，res 直接是 data 内容
    clusters.value = Array.isArray(res) ? res : (res.list || [])
  } catch (error) {
    console.error('获取集群列表失败:', error)
  }
}

const healthText = (row: NginxSource) => {
  if (row.status === 0) return '已禁用'
  if (row.lastError) return '异常'
  if (!row.lastCollectAt) return '未采集'
  const last = new Date(row.lastCollectAt).getTime()
  const interval = (row.collectInterval || 60) * 2 * 1000
  if (Date.now() - last > interval) return '延迟'
  return '正常'
}

const healthTagType = (row: NginxSource) => {
  const text = healthText(row)
  if (text === '正常') return 'success'
  if (text === '异常') return 'danger'
  if (text === '延迟' || text === '未采集') return 'warning'
  return 'info'
}

const healthStatusText = (status: string) => {
  const map: Record<string, string> = {
    healthy: '正常',
    warning: '告警',
    failed: '失败',
    stale: '采集延迟',
    disabled: '已禁用',
    running: '采集中',
  }
  return map[status] || status
}

const healthStatusTagType = (status: string) => {
  if (status === 'healthy') return 'success'
  if (status === 'failed') return 'danger'
  if (status === 'warning' || status === 'stale') return 'warning'
  if (status === 'running') return 'primary'
  return 'info'
}

const formatBytes = (bytes?: number) => {
  if (!bytes) return '0 B'
  if (bytes >= 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`
  if (bytes >= 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(2)} MB`
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(2)} KB`
  return `${bytes} B`
}
</script>

<style scoped>
.nginx-config-container {
  padding: 0;
  background-color: transparent;
}

/* 页面头部 */
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 12px;
  padding: 16px 20px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-title-group {
  display: flex;
  align-items: flex-start;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  background: linear-gradient(135deg, #000 0%, #1a1a1a 100%);
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #d4af37;
  font-size: 22px;
  flex-shrink: 0;
  border: 1px solid #d4af37;
}

.page-title {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  color: #303133;
  line-height: 1.3;
}

.page-subtitle {
  margin: 4px 0 0 0;
  font-size: 13px;
  color: #909399;
  line-height: 1.4;
}

.header-actions {
  display: flex;
  gap: 12px;
  align-items: center;
}

/* 搜索栏 */
.search-bar {
  margin-bottom: 12px;
  padding: 12px 16px;
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
}

.search-inputs {
  display: flex;
  gap: 12px;
  flex: 1;
}

.search-input {
  width: 150px;
}

.search-input-xs {
  width: 120px;
}

.search-actions {
  display: flex;
  gap: 10px;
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

.reset-btn {
  background: #f5f7fa;
  border-color: #dcdfe6;
  color: #606266;
}

.reset-btn:hover {
  background: #e6e8eb;
  border-color: #c0c4cc;
}

.search-bar :deep(.el-input__wrapper) {
  border-radius: 8px;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
}

.search-bar :deep(.el-input__wrapper:hover) {
  border-color: #d4af37;
  box-shadow: 0 2px 8px rgba(212, 175, 55, 0.15);
}

.search-bar :deep(.el-input__wrapper.is-focus) {
  border-color: #d4af37;
  box-shadow: 0 2px 12px rgba(212, 175, 55, 0.25);
}

/* 表格 */
.table-wrapper {
  background: #fff;
  border-radius: 8px;
  padding: 20px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

/* 操作按钮 */
.action-btns {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  white-space: nowrap;
}

.action-btn {
  padding: 4px 6px;
}

.action-btn .el-icon {
  transition: transform 0.2s;
}

.action-btn:hover .el-icon {
  transform: scale(1.1);
}

.error-text {
  color: #f56c6c;
}

.health-alert {
  margin-bottom: 16px;
}

.checkpoint-section {
  margin-top: 14px;
}

.checkpoint-section .section-title {
  margin-bottom: 8px;
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.pagination-wrapper {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}

/* 表单样式 */
.dialog-form {
  padding: 0;
}

.dialog-form :deep(.el-form-item) {
  margin-bottom: 16px;
}

.dialog-form :deep(.el-form-item__label) {
  font-weight: 500;
  color: #606266;
  font-size: 13px;
}

.dialog-form :deep(.el-input__wrapper),
.dialog-form :deep(.el-textarea__inner) {
  border-radius: 6px;
}

.dialog-form :deep(.el-input__wrapper:hover),
.dialog-form :deep(.el-textarea__inner:hover) {
  border-color: #909399;
}

.dialog-form :deep(.el-input__wrapper.is-focus),
.dialog-form :deep(.el-textarea__inner:focus) {
  border-color: #000;
  box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.1);
}

.dialog-form :deep(.el-select .el-input__wrapper:hover) {
  border-color: #909399;
}

.dialog-form :deep(.el-select .el-input.is-focus .el-input__wrapper) {
  border-color: #000 !important;
  box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.1) !important;
}

/* 表单分区 */
.form-section {
  margin-bottom: 0;
}

.section-header {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 24px;
  background: #f8f9fa;
  border-bottom: 1px solid #ebeef5;
  font-size: 13px;
  font-weight: 600;
  color: #303133;
}

.section-header .el-icon {
  font-size: 16px;
  color: #606266;
}

.section-content {
  padding: 20px 24px 8px;
}

/* 内联表单项 */
.inline-form-items {
  display: flex;
  gap: 24px;
}

.inline-item {
  flex: 1;
}

.number-input-wrapper {
  display: flex;
  align-items: center;
  gap: 8px;
}

.number-input-wrapper .el-input-number {
  width: 120px;
}

.number-input-wrapper .unit {
  color: #909399;
  font-size: 13px;
}

/* 功能开关样式 */
.feature-item {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 14px 16px;
  background: #fafafa;
  border-radius: 8px;
  margin-bottom: 12px;
  border: 1px solid #ebeef5;
  transition: all 0.2s;
}

.feature-item:hover {
  border-color: #dcdfe6;
  background: #f5f7fa;
}

.feature-item:last-child {
  margin-bottom: 0;
}

.feature-info {
  flex: 1;
}

.feature-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 500;
  color: #303133;
  margin-bottom: 4px;
}

.feature-title .el-icon {
  color: #606266;
  font-size: 16px;
}

.feature-title .el-tag {
  margin-left: 4px;
}

.feature-desc {
  font-size: 12px;
  color: #909399;
  line-height: 1.5;
}

.session-settings {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
}

.session-settings .el-input-number {
  width: 120px;
}

.advanced-settings {
  display: grid;
  grid-template-columns: minmax(220px, 1fr) auto;
  gap: 8px;
  margin-top: 10px;
  max-width: 620px;
}

.advanced-settings .el-textarea {
  grid-column: 1 / -1;
}

.inline-switches {
  grid-column: 1 / -1;
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
}

.session-setting-label,
.session-setting-unit {
  font-size: 12px;
  color: #606266;
}

/* 对话框底部 */
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

.cancel-btn {
  background: #fff;
  border-color: #dcdfe6;
  color: #606266;
}

.cancel-btn:hover {
  background: #f5f7fa;
  border-color: #c0c4cc;
  color: #606266;
}

.form-tip {
  font-size: 12px;
  color: #909399;
  margin-top: 4px;
  line-height: 1.5;
}

.config-dialog :deep(.el-divider__text) {
  font-size: 13px;
  font-weight: 500;
  color: #606266;
}
</style>

<!-- 非 scoped 样式：弹窗被传送到 body，scoped 样式无法作用 -->
<style>
.config-dialog .el-dialog {
  border-radius: 12px;
  max-width: 800px;
}

.config-dialog .el-dialog__header {
  background: linear-gradient(135deg, #000 0%, #1a1a1a 100%);
  padding: 16px 24px;
  margin-right: 0;
}

.config-dialog .el-dialog__title {
  font-size: 16px;
  font-weight: 600;
  color: #fff;
}

.config-dialog .el-dialog__headerbtn .el-dialog__close {
  color: #fff;
}

.config-dialog .el-dialog__headerbtn:hover .el-dialog__close {
  color: #d4af37;
}

.config-dialog .el-dialog__body {
  padding: 0;
  max-height: calc(80vh - 130px);
  overflow-y: auto;
}

.config-dialog .el-dialog__footer {
  border-top: 1px solid #f0f0f0;
  padding: 16px 24px;
  background: #fafafa;
}
</style>
