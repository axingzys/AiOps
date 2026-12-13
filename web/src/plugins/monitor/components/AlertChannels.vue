<template>
  <div class="alert-channels-container">
    <AssetPageHeader title="告警通道配置" description="配置邮件、企业微信、钉钉、飞书等告警通知通道">
      <template #icon><el-icon><Bell /></el-icon></template>
      <template #actions>
        <el-button :icon="Refresh" :loading="loading" @click="loadData">刷新</el-button>
        <el-button class="asset-primary-action" :icon="Plus" @click="handleAdd">新增通道</el-button>
      </template>
    </AssetPageHeader>

    <!-- 表格容器 -->
    <div class="asset-table-panel">
      <el-table
        :data="tableData"
        v-loading="loading"
        class="asset-list-table"
      >
        <el-table-column label="通道名称" prop="name" min-width="200" />

        <el-table-column label="通道类型" width="120" align="center">
          <template #default="{ row }">
            <el-tag :type="getChannelTypeColor(row.channelType)" size="small" effect="light">
              {{ getChannelTypeName(row.channelType) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag v-if="row.enabled" type="success" size="small" effect="light">启用</el-tag>
            <el-tag v-else type="info" size="small" effect="light">禁用</el-tag>
          </template>
        </el-table-column>

        <el-table-column label="创建时间" prop="createdAt" width="180">
          <template #default="{ row }">
            <span>{{ formatDateTime(row.createdAt) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="144" fixed="right" align="right">
          <template #default="{ row }">
            <div class="asset-row-actions">
              <el-tooltip content="编辑" placement="top">
                <el-button link class="monitor-icon-action" :aria-label="'编辑 ' + row.name" @click="handleEdit(row)">
                  <el-icon><Edit /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="测试" placement="top">
                <el-button link class="monitor-icon-action" :aria-label="`测试 ${row.name}`" @click="handleTest(row)">
                  <el-icon><Message /></el-icon>
                </el-button>
              </el-tooltip>
              <el-tooltip content="删除" placement="top">
                <el-button link class="monitor-icon-action" :aria-label="'删除 ' + row.name" @click="handleDelete(row)">
                  <el-icon><Delete /></el-icon>
                </el-button>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 新增/编辑对话框 -->
    <el-dialog
      v-model="dialogVisible"
      :title="dialogTitle"
      width="700px"
      class="channel-edit-dialog"
      :close-on-click-modal="false"
      @close="handleDialogClose"
    >
      <el-form :model="form" :rules="rules" ref="formRef" label-width="140px">
        <el-form-item label="通道名称" prop="name">
          <el-input v-model="form.name" placeholder="请输入通道名称，如：企业微信通知" />
        </el-form-item>

        <el-form-item label="通道类型" prop="channelType">
          <el-select v-model="form.channelType" placeholder="请选择通道类型" style="width: 100%;">
            <el-option label="邮件通知" value="email" />
            <el-option label="Webhook" value="webhook" />
            <el-option label="企业微信" value="wechat" />
            <el-option label="钉钉" value="dingtalk" />
            <el-option label="飞书" value="feishu" />
          </el-select>
        </el-form-item>

        <el-form-item label="启用状态" prop="enabled">
          <el-switch v-model="form.enabled" />
        </el-form-item>

        <el-form-item v-if="form.id" label="已保存配置">
          <span class="masked-config-note">星号表示已保存的值。保留原值可直接保存，替换时填写新值。</span>
        </el-form-item>

        <!-- 邮件配置 -->
        <template v-if="form.channelType === 'email'">
          <el-divider content-position="left">邮件服务器配置</el-divider>
          <el-form-item label="SMTP服务器" prop="config.smtpHost">
            <el-input v-model="form.config.smtpHost" placeholder="smtp.example.com" />
          </el-form-item>
          <el-form-item label="SMTP端口" prop="config.smtpPort">
            <el-input-number v-model="form.config.smtpPort" :min="1" :max="65535" style="width: 100%;" />
          </el-form-item>
          <el-form-item label="加密方式" prop="config.smtpSecurity">
            <el-select v-model="form.config.smtpSecurity" style="width: 100%;">
              <el-option label="自动" value="auto" />
              <el-option label="SSL" value="ssl" />
              <el-option label="STARTTLS" value="starttls" />
              <el-option label="不加密" value="none" />
            </el-select>
          </el-form-item>
          <el-form-item label="发件人邮箱" prop="config.fromEmail">
            <el-input v-model="form.config.fromEmail" placeholder="noreply@example.com" />
          </el-form-item>
          <el-form-item label="发件人名称" prop="config.fromName">
            <el-input v-model="form.config.fromName" placeholder="OpsHub监控" />
          </el-form-item>
          <el-form-item label="SMTP用户名" prop="config.smtpUser">
            <el-input v-model="form.config.smtpUser" placeholder="user@example.com" />
          </el-form-item>
          <el-form-item label="SMTP密码" prop="config.smtpPassword">
            <el-input v-model="form.config.smtpPassword" type="password" placeholder="请输入SMTP密码" show-password />
          </el-form-item>
        </template>

        <!-- Webhook配置 -->
        <template v-if="form.channelType === 'webhook'">
          <el-divider content-position="left">Webhook配置</el-divider>
          <el-form-item label="Webhook URL" prop="config.webhookUrl">
            <el-input v-model="form.config.webhookUrl" placeholder="https://example.com/webhook" />
          </el-form-item>
        </template>

        <!-- 企业微信配置 -->
        <template v-if="form.channelType === 'wechat'">
          <el-divider content-position="left">企业微信配置</el-divider>
          <el-form-item label="Webhook URL" prop="config.wechatWebhook">
            <el-input v-model="form.config.wechatWebhook" placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx" />
          </el-form-item>
        </template>

        <!-- 钉钉配置 -->
        <template v-if="form.channelType === 'dingtalk'">
          <el-divider content-position="left">钉钉配置</el-divider>
          <el-form-item label="Webhook URL" prop="config.dingtalkWebhook">
            <el-input v-model="form.config.dingtalkWebhook" placeholder="https://oapi.dingtalk.com/robot/send?access_token=xxx" />
          </el-form-item>
          <el-form-item label="加签密钥" prop="config.dingtalkSecret">
            <el-input v-model="form.config.dingtalkSecret" type="password" placeholder="SEC开头的密钥（可选）" show-password />
          </el-form-item>
        </template>

        <!-- 飞书配置 -->
        <template v-if="form.channelType === 'feishu'">
          <el-divider content-position="left">飞书配置</el-divider>
          <el-form-item label="Webhook URL" prop="config.feishuWebhook">
            <el-input v-model="form.config.feishuWebhook" placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/xxx" />
          </el-form-item>
        </template>
      </el-form>

      <template #footer>
        <div class="dialog-footer">
          <el-button @click="dialogVisible = false">取消</el-button>
          <el-button class="asset-primary-action" @click="handleSubmit" :loading="submitting">确定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog
      v-model="testVisible"
      title="测试告警通道"
      width="min(480px, calc(100vw - 32px))"
      :close-on-click-modal="false"
      :close-on-press-escape="!testSending"
      :show-close="!testSending"
    >
      <template v-if="testChannel">
        <div class="channel-test-target">
          <strong>{{ testChannel.name }}</strong>
          <el-tag :type="getChannelTypeColor(testChannel.channelType)" size="small">
            {{ getChannelTypeName(testChannel.channelType) }}
          </el-tag>
        </div>
        <el-form v-if="testChannel.channelType === 'email'" label-position="top" @submit.prevent="sendTest">
          <el-form-item label="测试收件邮箱">
            <el-input v-model.trim="testRecipient" type="email" maxlength="254" aria-label="测试收件邮箱"
              placeholder="name@example.com" :disabled="testSending" />
          </el-form-item>
        </el-form>
        <p v-else class="channel-test-note">使用该通道已保存的接收地址发送一条测试通知。</p>
        <el-alert v-if="testResult" :title="testResult.message" :type="testResult.ok ? 'success' : 'error'"
          :description="testResult.elapsedMs == null ? undefined : `耗时 ${testResult.elapsedMs} ms`" show-icon :closable="false" />
      </template>
      <template #footer>
        <el-button :disabled="testSending" @click="testVisible = false">关闭</el-button>
        <el-button class="asset-primary-action" :loading="testSending"
          :disabled="testChannel?.channelType === 'email' && !testRecipient" @click="sendTest">发送测试通知</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import { ref, reactive, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules, TagProps } from 'element-plus'
import {
  Plus,
  Refresh,
  Edit,
  Delete,
  Message,
  Bell
} from '@element-plus/icons-vue'
import {
  getAlertChannels,
  getAlertChannel,
  createAlertChannel,
  updateAlertChannel,
  deleteAlertChannel,
  testAlertChannel,
  type AlertChannel
} from '@/api/alert-config'

const loading = ref(false)
const dialogVisible = ref(false)
const dialogTitle = ref('')
const submitting = ref(false)
const formRef = ref<FormInstance>()
const testVisible = ref(false)
const testChannel = ref<Pick<AlertChannel, 'id' | 'name' | 'channelType'>>()
const testRecipient = ref('')
const testSending = ref(false)
const testResult = ref<{ ok: boolean; message: string; elapsedMs?: number }>()

// 表格数据
const tableData = ref<any[]>([])

// 表单数据
const form = reactive({
  id: 0,
  name: '',
  channelType: 'email' as AlertChannel['channelType'],
  enabled: true,
  config: {
    smtpHost: '',
    smtpPort: 465,
    smtpSecurity: 'auto',
    fromEmail: '',
    fromName: '',
    smtpUser: '',
    smtpPassword: '',
    webhookUrl: '',
    wechatWebhook: '',
    dingtalkWebhook: '',
    dingtalkSecret: '',
    feishuWebhook: ''
  }
})

const rules: FormRules = {
  name: [{ required: true, message: '请输入通道名称', trigger: 'blur' }],
  channelType: [{ required: true, message: '请选择通道类型', trigger: 'change' }]
}

// 获取通道类型颜色
const getChannelTypeColor = (type: string): TagProps['type'] => {
  const colorMap: Record<string, TagProps['type']> = {
    email: 'primary',
    webhook: 'success',
    wechat: 'warning',
    dingtalk: 'danger',
    feishu: 'info'
  }
  return colorMap[type] || 'info'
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

// 格式化时间
const formatDateTime = (dateTime: string | null | undefined) => {
  if (!dateTime) return '-'
  return String(dateTime).replace('T', ' ').split('+')[0].split('.')[0]
}

// 加载数据
const loadData = async () => {
  loading.value = true
  try {
    const data = await getAlertChannels()
    tableData.value = data || []
  } catch (error: any) {
    ElMessage.error('加载数据失败')
  } finally {
    loading.value = false
  }
}

// 新增
const handleAdd = () => {
  dialogTitle.value = '新增告警通道'
  Object.assign(form, {
    id: 0,
    name: '',
    channelType: 'email',
    enabled: true,
    config: {
      smtpHost: '',
      smtpPort: 465,
      smtpSecurity: 'auto',
      fromEmail: '',
      fromName: '',
      smtpUser: '',
      smtpPassword: '',
      webhookUrl: '',
      wechatWebhook: '',
      dingtalkWebhook: '',
      dingtalkSecret: '',
      feishuWebhook: ''
    }
  })
  dialogVisible.value = true
}

// 编辑
const handleEdit = async (row: AlertChannel) => {
  if (!row.id || loading.value) return
  loading.value = true
  try {
    const channel = await getAlertChannel(row.id) as unknown as AlertChannel
    const config = typeof channel.config === 'string' ? JSON.parse(channel.config || '{}') : (channel.config || {})
    dialogTitle.value = '编辑告警通道'
    Object.assign(form, {
      id: channel.id,
      name: channel.name,
      channelType: channel.channelType,
      enabled: channel.enabled,
      config: {
        smtpHost: config.smtpHost || '',
        smtpPort: config.smtpPort,
        smtpSecurity: config.smtpSecurity || '',
        fromEmail: config.fromEmail || '',
        fromName: config.fromName || '',
        smtpUser: config.smtpUser || '',
        smtpPassword: config.smtpPassword || '',
        webhookUrl: config.webhookUrl || '',
        wechatWebhook: config.wechatWebhook || '',
        dingtalkWebhook: config.dingtalkWebhook || '',
        dingtalkSecret: config.dingtalkSecret || '',
        feishuWebhook: config.feishuWebhook || ''
      }
    })
    dialogVisible.value = true
  } catch {
    ElMessage.error('加载告警通道配置失败')
  } finally {
    loading.value = false
  }
}

// 测试
const handleTest = (row: AlertChannel) => {
  testChannel.value = { id: row.id, name: row.name, channelType: row.channelType }
  testRecipient.value = ''
  testResult.value = undefined
  testVisible.value = true
}

const sendTest = async () => {
  const channel = testChannel.value
  if (!channel?.id || testSending.value || (channel.channelType === 'email' && !testRecipient.value)) return
  testSending.value = true
  testResult.value = undefined
  try {
    const result = await testAlertChannel(channel.id, channel.channelType === 'email' ? testRecipient.value : undefined)
    testResult.value = { ok: true, ...result }
  } catch (cause) {
    const error = cause as { response?: { data?: { message?: string; data?: { elapsedMs?: number } } } }
    const result = error.response?.data
    testResult.value = {
      ok: false,
      message: result?.message || '无法获取测试结果，请检查连接后重试',
      elapsedMs: result?.data?.elapsedMs,
    }
  } finally {
    testSending.value = false
  }
}

// 删除
const handleDelete = async (row: any) => {
  try {
    await ElMessageBox.confirm('确定要删除该告警通道吗？', '提示', { type: 'warning' })
    loading.value = true
    await deleteAlertChannel(row.id)
    ElMessage.success('删除成功')
    await loadData()
  } catch (error: any) {
    if (error !== 'cancel') {
      ElMessage.error('删除失败')
    }
  } finally {
    loading.value = false
  }
}

// 提交表单
const handleSubmit = async () => {
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (valid) {
      submitting.value = true
      try {
        const submitData = {
          name: form.name,
          channelType: form.channelType,
          enabled: form.enabled,
          config: JSON.stringify(form.config)
        } as AlertChannel

        if (form.id) {
          await updateAlertChannel(form.id, submitData)
          ElMessage.success('更新成功')
        } else {
          await createAlertChannel(submitData)
          ElMessage.success('创建成功')
        }
        dialogVisible.value = false
        await loadData()
      } catch (error: any) {
        ElMessage.error(error.response?.data?.message || '操作失败')
      } finally {
        submitting.value = false
      }
    }
  })
}

// 对话框关闭
const handleDialogClose = () => {
  formRef.value?.resetFields()
}

onMounted(() => {
  loadData()
})
</script>

<style scoped>
.masked-config-note {
  color: var(--el-text-color-secondary);
  line-height: 1.5;
}

/* 对话框样式 */
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}

.channel-test-target {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
  padding: 12px 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  background: var(--el-fill-color-light);
  color: var(--el-text-color-primary);
}

.channel-test-target strong {
  overflow-wrap: anywhere;
}

.channel-test-note {
  margin: 0 0 14px;
  color: var(--el-text-color-regular);
}

:deep(.channel-edit-dialog) {
  border-radius: 12px;
}

:deep(.channel-edit-dialog .el-dialog__header) {
  padding: 20px 24px 16px;
  border-bottom: 1px solid #f0f0f0;
}

:deep(.channel-edit-dialog .el-dialog__body) {
  padding: 24px;
}

:deep(.channel-edit-dialog .el-dialog__footer) {
  padding: 16px 24px;
  border-top: 1px solid #f0f0f0;
}
</style>
