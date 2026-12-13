<template>
  <div class="parser-page">
    <div class="page-header">
      <div class="page-title-group">
        <div class="page-title-icon">
          <el-icon><DocumentChecked /></el-icon>
        </div>
        <div>
          <h2 class="page-title">解析规则</h2>
          <p class="page-subtitle">粘贴一行 Nginx 日志，验证字段映射和请求分类</p>
        </div>
      </div>
    </div>

    <div class="parser-layout">
      <div class="parser-panel">
        <el-form label-position="top">
          <el-form-item label="数据源">
            <el-select v-model="form.sourceId" placeholder="可选，使用数据源日志格式" clearable filterable>
              <el-option v-for="source in sources" :key="source.id" :label="source.name" :value="source.id" />
            </el-select>
          </el-form-item>
          <el-form-item label="日志格式">
            <el-segmented v-model="form.logFormat" :options="formatOptions" />
          </el-form-item>
          <el-form-item label="规则名称">
            <el-input v-model="form.name" placeholder="保存规则版本时使用" />
          </el-form-item>
          <el-form-item v-if="form.logFormat === 'custom'" label="Nginx log_format">
            <el-input
              v-model="form.formatText"
              type="textarea"
              :rows="6"
              resize="vertical"
              placeholder='log_format main "$remote_addr - $remote_user [$time_local] \"$request\" $status $body_bytes_sent \"$http_referer\" \"$http_user_agent\" $request_time";'
            />
          </el-form-item>
          <el-form-item v-if="form.logFormat === 'json'" label="JSON 字段映射">
            <el-input
              v-model="form.jsonMapping"
              type="textarea"
              :rows="6"
              resize="vertical"
              placeholder='{"time":"ts","remote_addr":"client.ip","request_uri":"url","status":"code","http_user_agent":"ua","visitor_key":"visitor.id"}'
            />
          </el-form-item>
          <el-form-item label="Visitor Key 字段">
            <div class="inline-fields">
              <el-input v-model="form.visitorKeyHeader" placeholder="Header 名，例如 X-Visitor-ID" />
              <el-input v-model="form.visitorKeyCookie" placeholder="Cookie 名，例如 sid" />
            </div>
          </el-form-item>
          <el-form-item label="示例日志">
            <el-input
              v-model="form.line"
              type="textarea"
              :rows="8"
              resize="vertical"
              placeholder='127.0.0.1 - - [10/May/2026:13:45:22 +0800] "GET /api/users HTTP/1.1" 200 123 "-" "Mozilla/5.0" 0.132'
            />
          </el-form-item>
          <div class="form-actions">
            <el-button class="black-button" :loading="testing" @click="testParser">
              <el-icon style="margin-right: 6px;"><Check /></el-icon>
              测试解析
            </el-button>
            <el-button @click="fillSample">填入示例</el-button>
            <el-button type="primary" plain :loading="saving" @click="saveParserConfig">保存规则版本</el-button>
          </div>
        </el-form>

        <div class="config-section">
          <div class="section-title">规则版本</div>
          <el-table :data="configs" border size="small" max-height="280">
            <el-table-column label="名称" prop="name" min-width="130" show-overflow-tooltip />
            <el-table-column label="类型" prop="parserType" width="90" />
            <el-table-column label="版本" prop="version" width="72" align="center" />
            <el-table-column label="启用" prop="enabled" width="72" align="center">
              <template #default="{ row }">
                <el-tag :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '是' : '否' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="120" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="testSavedConfig(row)">测试</el-button>
                <el-button link type="success" :disabled="row.enabled" @click="enableParser(row)">启用</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>

        <div class="config-section">
          <div class="section-title">失败样例回放</div>
          <div class="failure-toolbar">
            <el-select v-model="failureStatus" size="small" style="width: 120px" @change="loadFailures">
              <el-option label="未解决" value="open" />
              <el-option label="已解决" value="resolved" />
              <el-option label="全部" value="" />
            </el-select>
            <el-button size="small" @click="loadFailures">刷新</el-button>
            <el-button size="small" @click="dryRunReplayFailures" :disabled="!form.sourceId">Dry-run 重跑</el-button>
            <el-button size="small" type="primary" plain @click="replayFailures" :disabled="!form.sourceId">按当前规则重跑</el-button>
          </div>
          <el-descriptions v-if="replayDryRunResult" :column="2" border size="small" class="replay-result">
            <el-descriptions-item label="样例数">{{ replayDryRunResult.lineTotal || 0 }}</el-descriptions-item>
            <el-descriptions-item label="可解析">{{ replayDryRunResult.lineParsed || 0 }}</el-descriptions-item>
            <el-descriptions-item label="预计入库">{{ replayDryRunResult.wouldInsert || replayDryRunResult.lineInserted || 0 }}</el-descriptions-item>
            <el-descriptions-item label="重复跳过">{{ replayDryRunResult.lineDuplicate || 0 }}</el-descriptions-item>
            <el-descriptions-item label="仍失败">{{ replayDryRunResult.lineFailed || 0 }}</el-descriptions-item>
          </el-descriptions>
          <el-table :data="failures" border size="small" max-height="260" v-loading="failureLoading">
            <el-table-column label="任务" prop="collectBatchId" width="86" />
            <el-table-column label="错误" prop="failureReason" min-width="160" show-overflow-tooltip />
            <el-table-column label="样例" prop="rawLine" min-width="220" show-overflow-tooltip />
            <el-table-column label="状态" prop="status" width="82">
              <template #default="{ row }">
                <el-tag :type="row.status === 'resolved' ? 'success' : 'warning'" size="small">
                  {{ row.status === 'resolved' ? '已解决' : '未解决' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="76" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="retryFailure(row)">测试</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </div>

      <div class="result-panel">
        <template v-if="!result">
          <el-empty description="等待测试解析" />
        </template>

        <template v-else-if="!result.success">
          <el-result icon="warning" title="解析失败" :sub-title="result.error || '日志格式与样例不匹配'" />
        </template>

        <template v-else>
          <el-alert title="解析成功" type="success" show-icon :closable="false" class="result-alert" />
          <div class="result-section">
            <div class="section-title">字段映射</div>
            <el-table :data="fieldRows" border size="small">
              <el-table-column label="字段" prop="key" width="170" />
              <el-table-column label="解析值" prop="value" show-overflow-tooltip />
            </el-table>
          </div>

          <div class="result-grid">
            <div class="result-section">
              <div class="section-title">请求分类</div>
              <el-descriptions :column="1" border size="small">
                <el-descriptions-item label="类型">{{ result.classification?.requestType }}</el-descriptions-item>
                <el-descriptions-item label="静态资源">{{ boolText(result.classification?.isStaticAsset) }}</el-descriptions-item>
                <el-descriptions-item label="API 请求">{{ boolText(result.classification?.isApiRequest) }}</el-descriptions-item>
                <el-descriptions-item label="健康检查">{{ boolText(result.classification?.isHealthCheck) }}</el-descriptions-item>
                <el-descriptions-item label="Bot">{{ boolText(result.classification?.isBot) }}</el-descriptions-item>
              </el-descriptions>
            </div>
            <div class="result-section">
              <div class="section-title">User-Agent</div>
              <el-descriptions :column="1" border size="small">
                <el-descriptions-item label="浏览器">{{ result.userAgent?.browser || '-' }}</el-descriptions-item>
                <el-descriptions-item label="系统">{{ result.userAgent?.os || '-' }}</el-descriptions-item>
                <el-descriptions-item label="设备">{{ result.userAgent?.deviceType || '-' }}</el-descriptions-item>
                <el-descriptions-item label="Bot">{{ boolText(result.userAgent?.isBot) }}</el-descriptions-item>
              </el-descriptions>
            </div>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, DocumentChecked } from '@element-plus/icons-vue'
import {
  createNginxParserConfig,
  enableNginxParserConfig,
  getNginxParseFailureSamples,
  getNginxParserConfigs,
  getNginxSources,
  replayNginxParseFailureSamples,
  retryNginxParseFailureSample,
  testNginxParser,
  testNginxParserConfig,
  type NginxParseFailureSample,
  type NginxParserConfig,
  type NginxSource,
  type ParserTestResult,
} from '@/api/nginx'

const sources = ref<NginxSource[]>([])
const configs = ref<NginxParserConfig[]>([])
const testing = ref(false)
const saving = ref(false)
const failureLoading = ref(false)
const result = ref<ParserTestResult | null>(null)
const failures = ref<NginxParseFailureSample[]>([])
const failureStatus = ref('open')
const replayDryRunResult = ref<Record<string, any> | null>(null)

const formatOptions = [
  { label: 'combined', value: 'combined' },
  { label: 'json', value: 'json' },
  { label: 'custom', value: 'custom' },
]

const form = ref({
  sourceId: undefined as number | undefined,
  name: '默认解析规则',
  logFormat: 'combined',
  formatText: '',
  jsonMapping: '',
  visitorKeyHeader: '',
  visitorKeyCookie: '',
  line: '',
})

const fieldRows = computed(() => {
  if (!result.value?.fields) return []
  return Object.entries(result.value.fields).map(([key, value]) => ({
    key,
    value: value === '' || value === undefined || value === null ? '-' : String(value),
  }))
})

const loadSources = async () => {
  try {
    const res = await getNginxSources({ page: 1, pageSize: 1000 })
    sources.value = res?.list || []
  } catch (error) {
    console.error('获取数据源失败:', error)
  }
}

const loadConfigs = async () => {
  try {
    const res = await getNginxParserConfigs({ sourceId: form.value.sourceId })
    configs.value = res?.list || []
  } catch (error) {
    console.error('获取解析规则版本失败:', error)
  }
}

const loadFailures = async () => {
  if (!form.value.sourceId) {
    failures.value = []
    return
  }
  failureLoading.value = true
  try {
    const res = await getNginxParseFailureSamples({
      sourceId: form.value.sourceId,
      status: failureStatus.value || undefined,
      page: 1,
      pageSize: 20,
    })
    failures.value = res?.list || []
  } catch (error) {
    console.error('获取解析失败样例失败:', error)
  } finally {
    failureLoading.value = false
  }
}

const testParser = async () => {
  if (!form.value.line.trim()) {
    ElMessage.warning('请先粘贴一行示例日志')
    return
  }
  testing.value = true
  try {
    result.value = await testNginxParser({
      sourceId: form.value.sourceId,
      logFormat: form.value.logFormat,
      line: form.value.line.trim(),
      formatText: form.value.formatText.trim(),
      jsonMapping: form.value.jsonMapping.trim(),
      visitorKeyHeader: form.value.visitorKeyHeader.trim(),
      visitorKeyCookie: form.value.visitorKeyCookie.trim(),
    })
  } catch (error) {
    console.error('测试解析失败:', error)
    ElMessage.error('测试解析失败')
  } finally {
    testing.value = false
  }
}

const saveParserConfig = async () => {
  if (!form.value.sourceId) {
    ElMessage.warning('保存规则版本前请选择数据源')
    return
  }
  if (!form.value.line.trim()) {
    ElMessage.warning('请先粘贴一行示例日志')
    return
  }
  if (form.value.logFormat === 'custom' && !form.value.formatText.trim()) {
    ElMessage.warning('请填写自定义 log_format')
    return
  }
  saving.value = true
  try {
    await createNginxParserConfig({
      sourceId: form.value.sourceId,
      name: form.value.name || '解析规则',
      parserType: form.value.logFormat,
      formatText: form.value.formatText.trim(),
      jsonMapping: form.value.jsonMapping.trim(),
      testLine: form.value.line.trim(),
      enabled: false,
    })
    ElMessage.success('解析规则版本已保存')
    await loadConfigs()
  } catch (error) {
    console.error('保存解析规则失败:', error)
    ElMessage.error('保存解析规则失败')
  } finally {
    saving.value = false
  }
}

const testSavedConfig = async (row: NginxParserConfig) => {
  try {
    result.value = await testNginxParserConfig(row.id, { line: form.value.line.trim() || row.testLine })
    ElMessage.success('规则测试完成')
    await loadConfigs()
  } catch (error) {
    console.error('测试规则版本失败:', error)
    ElMessage.error('测试规则版本失败')
  }
}

const enableParser = async (row: NginxParserConfig) => {
  try {
    await enableNginxParserConfig(row.id)
    ElMessage.success('解析规则已启用')
    await loadConfigs()
  } catch (error) {
    console.error('启用解析规则失败:', error)
    ElMessage.error('启用解析规则失败')
  }
}

const retryFailure = async (row: NginxParseFailureSample) => {
  try {
    const res = await retryNginxParseFailureSample(row.id)
    if (res?.success) {
      ElMessage.success('当前解析规则可解析该样例')
      await loadFailures()
    } else {
      ElMessage.warning(res?.error || '仍无法解析')
    }
  } catch (error) {
    console.error('测试失败样例失败:', error)
    ElMessage.error('测试失败样例失败')
  }
}

const replayFailures = async () => {
  if (!form.value.sourceId) return
  try {
    const res = await replayNginxParseFailureSamples({
      sourceId: form.value.sourceId,
      limit: 200,
      rebuildAggregation: true,
      dryRun: false,
    })
    replayDryRunResult.value = null
    ElMessage.success(`重跑完成，入库 ${res?.lineInserted || 0} 条`)
    await loadFailures()
  } catch (error) {
    console.error('重跑失败样例失败:', error)
    ElMessage.error('重跑失败样例失败')
  }
}

const dryRunReplayFailures = async () => {
  if (!form.value.sourceId) return
  try {
    const res = await replayNginxParseFailureSamples({
      sourceId: form.value.sourceId,
      limit: 200,
      rebuildAggregation: true,
      dryRun: true,
    })
    replayDryRunResult.value = res || null
    ElMessage.success('Dry-run 完成')
  } catch (error) {
    console.error('Dry-run 重跑失败样例失败:', error)
    ElMessage.error('Dry-run 重跑失败样例失败')
  }
}

const fillSample = () => {
  form.value.logFormat = 'combined'
  form.value.name = 'combined 规则'
  form.value.formatText = ''
  form.value.jsonMapping = ''
  form.value.line = '127.0.0.1 - - [10/May/2026:13:45:22 +0800] "GET /api/users HTTP/1.1" 200 123 "-" "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" 0.132'
}

const boolText = (value: any) => value ? '是' : '否'

watch(() => form.value.sourceId, async () => {
  await loadConfigs()
  await loadFailures()
})

onMounted(async () => {
  await loadSources()
  await loadConfigs()
  await loadFailures()
})
</script>

<style scoped>
.parser-page {
  padding: 0;
}

.page-header,
.parser-panel,
.result-panel {
  background: #fff;
  border-radius: 8px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, 0.04);
}

.page-header {
  padding: 16px 20px;
  margin-bottom: 12px;
}

.page-title-group {
  display: flex;
  gap: 16px;
}

.page-title-icon {
  width: 48px;
  height: 48px;
  border-radius: 8px;
  background: #111;
  color: #d4af37;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 22px;
}

.page-title {
  margin: 0;
  font-size: 20px;
  color: #303133;
}

.page-subtitle {
  margin: 4px 0 0;
  color: #909399;
  font-size: 13px;
}

.parser-layout {
  display: grid;
  grid-template-columns: minmax(360px, 520px) 1fr;
  gap: 12px;
}

.parser-panel,
.result-panel {
  padding: 20px;
}

.form-actions {
  display: flex;
  gap: 10px;
}

.black-button {
  background: #111;
  color: #fff;
  border-color: #111;
}

.result-alert {
  margin-bottom: 16px;
}

.result-section {
  margin-bottom: 16px;
}

.section-title {
  font-size: 14px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 10px;
}

.failure-toolbar {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 10px;
}

.inline-fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  width: 100%;
}

.result-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

@media (max-width: 1100px) {
  .parser-layout,
  .result-grid,
  .inline-fields {
    grid-template-columns: 1fr;
  }
}
</style>
  type NginxParseFailureSample,
