<template>
  <div class="aiops-settings-wrap">
    <!-- 1. 供应商快捷预设模板卡 -->
    <div class="preset-label">选择大模型供应商预设（点击自动填入推荐接口地址与模型）：</div>
    <div class="preset-grid">
      <button
        v-for="p in presets"
        :key="p.key"
        type="button"
        class="preset-card"
        :class="{ active: form.provider === p.key }"
        @click="applyPreset(p)"
      >
        <div class="preset-top">
          <span class="preset-name">{{ p.title }}</span>
          <span v-if="p.badge" class="preset-badge">{{ p.badge }}</span>
        </div>
        <div class="preset-desc">{{ p.desc }}</div>
      </button>
    </div>

    <!-- 2. 核心配置表单 -->
    <el-form :model="form" label-width="160px" class="config-form mt-16">
      <el-form-item label="启用 AI 交叉研判">
        <el-switch
          v-model="form.enabled"
          active-text="已启用"
          inactive-text="仅本地全链路取证"
        />
        <span class="form-tip">关闭时仍可正常使用五层全链路自动取证、第一现场快照与拓扑事件簇</span>
      </el-form-item>

      <el-form-item label="模型服务地址 (BaseURL)">
        <el-input
          v-model="form.baseUrl"
          placeholder="例如 https://api.deepseek.com/v1"
          clearable
        />
        <span class="form-tip">遵循 OpenAI /v1/chat/completions 兼容协议，无需在末尾填写 /chat/completions</span>
      </el-form-item>

      <el-form-item label="模型名称 (Model)">
        <div class="model-select-row">
          <el-select
            v-model="form.model"
            filterable
            allow-create
            default-first-option
            placeholder="选择或输入模型名称"
            style="width: 340px"
          >
            <el-option
              v-for="m in recommendedModels"
              :key="m.value"
              :label="m.label"
              :value="m.value"
            />
          </el-select>
          <span class="form-tip">支持直接下拉选择或手动输入任意私有化模型名</span>
        </div>
      </el-form-item>

      <el-form-item label="访问密钥 (API Key)">
        <div class="key-control-col">
          <div class="key-status-row" v-if="form.keyConfigured && !clearKey">
            <span class="saved-key-pill">已加密存储密钥（不修改请留空，保存配置时会自动保留原密钥）</span>
            <el-button link type="danger" size="small" @click="clearKey = true">清除已存密钥</el-button>
          </div>
          <div class="key-status-row" v-else-if="clearKey">
            <span class="clear-key-pill">将在点击保存配置后清除已存密钥</span>
            <el-button link size="small" @click="clearKey = false">撤销清除</el-button>
          </div>
          <el-input
            v-model="apiKeyInput"
            type="password"
            show-password
            :placeholder="form.keyConfigured && !clearKey ? '已保存密钥 · 如需更换请输入新 API Key，否则留空即可' : '输入模型 API Key（内网免鉴权 Ollama/vLLM 可留空）'"
          />
        </div>
      </el-form-item>

      <el-form-item label="SSE 实时流式推演">
        <el-switch v-model="form.enableStreaming" active-text="开启" inactive-text="关闭" />
        <span class="form-tip">开启后先秒级渲染五层真实证据，并实时输出 deepseek-reasoner 思考过程</span>
      </el-form-item>

      <el-form-item label="推理超时上限">
        <el-input-number v-model="form.timeoutSeconds" :min="10" :max="120" :step="5" />
        <span class="form-tip">单位：秒（deepseek-chat 建议 45 秒；deepseek-reasoner 深度推理建议 90 秒）</span>
      </el-form-item>

      <el-form-item label="允许内网推理地址">
        <el-switch v-model="form.allowPrivateEndpoint" active-text="允许" inactive-text="禁止" />
        <span class="form-tip">连接机房内网私有部署的 Ollama / vLLM (10.x / 192.168.x / 172.16.x) 时需开启</span>
      </el-form-item>

      <el-form-item label="连接与输出自检">
        <div class="test-action-box">
          <el-button :loading="testing" @click="handleTestConnection">
            测试模型连通性与四维 JSON 输出
          </el-button>
          <div v-if="testResult" class="test-feedback" :class="testResult.success ? 'is-ok' : 'is-err'">
            <strong>{{ testResult.message }}</strong>
            <div v-if="testResult.verdict" class="test-verdict">自检返回结论样例：{{ testResult.verdict }}</div>
          </div>
        </div>
      </el-form-item>

      <el-divider content-position="left">现场定格与存储治理</el-divider>

      <el-form-item label="告警第一现场快照">
        <el-switch v-model="form.enableSceneSnapshot" active-text="开启" inactive-text="关闭" />
        <span class="form-tip">仅在重要告警首次触发与升级为紧急时定格 Top 进程与错误日志（单条 ≤ 32KB）</span>
      </el-form-item>

      <el-form-item label="现场快照保留天数">
        <el-input-number v-model="form.snapshotRetentionDays" :min="3" :max="180" />
        <span class="form-tip">天（到期由后台任务自动小批量回收）</span>
      </el-form-item>

      <el-form-item label="研判审计保留天数">
        <el-input-number v-model="form.runAuditRetentionDays" :min="7" :max="365" />
        <span class="form-tip">天（人工确认归档的排障案例记忆库不受此清理影响）</span>
      </el-form-item>
    </el-form>

    <!-- 3. 最近模型研判调用审计表 -->
    <div class="audit-section">
      <div class="audit-head">
        <h4>最近智能研判调用审计</h4>
        <el-button size="small" :loading="auditLoading" @click="loadAudit">刷新记录</el-button>
      </div>
      <el-table :data="auditRows" v-loading="auditLoading" size="small" border stripe>
        <el-table-column prop="createdAt" label="时间" width="155" />
        <el-table-column prop="operatorName" label="触发用户" width="105" />
        <el-table-column prop="scenarioLabel" label="研判场景" width="175" />
        <el-table-column prop="subjectTitle" label="诊断目标" min-width="190" show-overflow-tooltip />
        <el-table-column label="执行状态" width="135">
          <template #default="{ row }">
            <el-tag
              size="small"
              :type="row.status === 'completed' ? 'success' : row.status === 'context_only' ? 'info' : 'warning'"
            >
              {{ row.statusLabel }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="主因分类" width="140">
          <template #default="{ row }">
            <span>{{ row.primaryCategory ? row.categoryLabel : '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="耗时 (取证 / 模型)" width="145">
          <template #default="{ row }">
            <span>{{ row.contextCostMs }}ms / {{ row.llmLatencyMs ? `${row.llmLatencyMs}ms` : '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Tokens (入/出)" width="120">
          <template #default="{ row }">
            <span>{{ row.promptTokens || 0 }} / {{ row.completionTokens || 0 }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  getAIOpsConfig,
  listAIOpsSystemRuns,
  saveAIOpsConfig,
  testAIOpsConnectivity,
  type AIOpsConfig,
  type ConnectivityTestResult,
} from '@/api/aiops'

interface PresetDef {
  key: string
  title: string
  badge?: string
  desc: string
  baseUrl: string
  defaultModel: string
  timeoutSeconds: number
  allowPrivate: boolean
  models: Array<{ label: string; value: string }>
}

const presets: PresetDef[] = [
  {
    key: 'deepseek',
    title: 'DeepSeek 官方',
    badge: '推荐主力',
    desc: '支持 deepseek-chat 极速排他与 deepseek-reasoner 深度推演',
    baseUrl: 'https://api.deepseek.com/v1',
    defaultModel: 'deepseek-chat',
    timeoutSeconds: 45,
    allowPrivate: false,
    models: [
      { label: 'deepseek-chat (极速结构化研判 · 推荐)', value: 'deepseek-chat' },
      { label: 'deepseek-reasoner (R1 深度思考链推演)', value: 'deepseek-reasoner' },
    ],
  },
  {
    key: 'qwen',
    title: '阿里云通义千问',
    desc: 'DashScope OpenAI 兼容接口 (qwen-plus / qwen-max)',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    defaultModel: 'qwen-plus',
    timeoutSeconds: 45,
    allowPrivate: false,
    models: [
      { label: 'qwen-plus (均衡推荐)', value: 'qwen-plus' },
      { label: 'qwen-max (复杂推演)', value: 'qwen-max' },
    ],
  },
  {
    key: 'ollama',
    title: '内网 Ollama / vLLM',
    badge: '离线私有化',
    desc: '连接客户机房内网私有推理服务，数据不出机房',
    baseUrl: 'http://127.0.0.1:11434/v1',
    defaultModel: 'qwen2.5:14b',
    timeoutSeconds: 60,
    allowPrivate: true,
    models: [
      { label: 'qwen2.5:14b', value: 'qwen2.5:14b' },
      { label: 'deepseek-r1:14b', value: 'deepseek-r1:14b' },
      { label: 'deepseek-r1:32b', value: 'deepseek-r1:32b' },
    ],
  },
  {
    key: 'custom',
    title: '企业自定义 AI 网关',
    desc: '兼容任意标准 OpenAI /v1/chat/completions 协议服务',
    baseUrl: '',
    defaultModel: 'gpt-4o-mini',
    timeoutSeconds: 45,
    allowPrivate: false,
    models: [
      { label: 'gpt-4o-mini', value: 'gpt-4o-mini' },
      { label: 'gpt-4o', value: 'gpt-4o' },
    ],
  },
]

const form = reactive<AIOpsConfig>({
  enabled: false,
  provider: 'deepseek',
  baseUrl: 'https://api.deepseek.com/v1',
  model: 'deepseek-chat',
  enableStreaming: true,
  timeoutSeconds: 45,
  allowPrivateEndpoint: false,
  enableSceneSnapshot: true,
  snapshotRetentionDays: 30,
  runAuditRetentionDays: 90,
  keyConfigured: false,
})

const apiKeyInput = ref('')
const clearKey = ref(false)
const testing = ref(false)
const testResult = ref<ConnectivityTestResult | null>(null)
const auditLoading = ref(false)
const auditRows = ref<any[]>([])

const recommendedModels = computed(() => {
  const found = presets.find(p => p.key === form.provider)
  return found ? found.models : presets[0].models
})

function applyPreset(p: PresetDef) {
  form.provider = p.key
  if (p.baseUrl) form.baseUrl = p.baseUrl
  form.model = p.defaultModel
  form.timeoutSeconds = p.timeoutSeconds
  if (p.allowPrivate) form.allowPrivateEndpoint = true
  testResult.value = null
}

async function loadConfig() {
  const data = await getAIOpsConfig()
  Object.assign(form, data)
  apiKeyInput.value = ''
  clearKey.value = false
}

async function loadAudit() {
  auditLoading.value = true
  try {
    const res: any = await listAIOpsSystemRuns({ page: 1, pageSize: 12 })
    auditRows.value = res?.data || []
  } finally {
    auditLoading.value = false
  }
}

async function handleTestConnection() {
  testing.value = true
  testResult.value = null
  try {
    const res = await testAIOpsConnectivity({
      ...form,
      apiKey: apiKeyInput.value.trim() || undefined,
    })
    testResult.value = res
    ElMessage.success('模型连接与四维输出校验成功')
  } catch (err: any) {
    testResult.value = {
      success: false,
      latencyMs: 0,
      model: form.model,
      verdict: '',
      message: err?.message || '模型连接自检失败',
    }
  } finally {
    testing.value = false
  }
}

async function save() {
  const saved = await saveAIOpsConfig({
    ...form,
    apiKey: apiKeyInput.value.trim() || undefined,
    clearApiKey: clearKey.value,
  })
  Object.assign(form, saved)
  apiKeyInput.value = ''
  clearKey.value = false
  await loadAudit()
}

defineExpose({ save, loadConfig })

onMounted(() => {
  loadConfig()
  loadAudit()
})
</script>

<style scoped>
.aiops-settings-wrap {
  padding-bottom: 16px;
}

.preset-label {
  font-size: 13px;
  font-weight: 600;
  color: #334155;
  margin-bottom: 10px;
}

.preset-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.preset-card {
  text-align: left;
  padding: 12px 14px;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  cursor: pointer;
  transition: all 0.16s ease;
}
.preset-card:hover {
  border-color: #cbd5e1;
  background: #ffffff;
}
.preset-card.active {
  border-color: #111827;
  background: #fffdf7;
  box-shadow: 0 0 0 1px #111827;
}
.preset-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 5px;
}
.preset-name { font-size: 13.5px; font-weight: 600; color: #0f172a; }
.preset-badge {
  padding: 1px 6px;
  border-radius: 4px;
  background: #fbf3da;
  color: #7c580b;
  font-size: 11px;
  font-weight: 600;
}
.preset-desc { font-size: 12px; color: #64748b; line-height: 1.45; }

.mt-16 { margin-top: 18px; }
.model-select-row { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.form-tip { font-size: 12px; color: #64748b; margin-left: 10px; }

.key-control-col { display: flex; flex-direction: column; gap: 6px; width: 100%; max-width: 560px; }
.key-status-row { display: flex; align-items: center; gap: 10px; }
.saved-key-pill {
  padding: 2px 9px;
  border-radius: 6px;
  background: #dcfce7;
  color: #166534;
  font-size: 12px;
  font-weight: 500;
}
.clear-key-pill {
  padding: 2px 9px;
  border-radius: 6px;
  background: #fee2e2;
  color: #b91c1c;
  font-size: 12px;
  font-weight: 500;
}

.test-action-box { display: flex; flex-direction: column; align-items: flex-start; gap: 8px; }
.test-feedback {
  padding: 9px 12px;
  border-radius: 8px;
  font-size: 12.5px;
  line-height: 1.5;
}
.test-feedback.is-ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #166534; }
.test-feedback.is-err { background: #fef2f2; border: 1px solid #fecaca; color: #b91c1c; }
.test-verdict { margin-top: 4px; color: #334155; }

.audit-section {
  margin-top: 24px;
  padding-top: 16px;
  border-top: 1px solid var(--el-border-color-lighter);
}
.audit-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.audit-head h4 { margin: 0; font-size: 14px; color: #0f172a; }

@media (max-width: 960px) {
  .preset-grid { grid-template-columns: repeat(2, 1fr); }
}
</style>
