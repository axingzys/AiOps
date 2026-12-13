<template>
  <el-drawer
    :model-value="modelValue"
    :size="drawerSize"
    append-to-body
    destroy-on-close
    class="credential-editor-drawer"
    @update:model-value="emit('update:modelValue', $event)"
    @closed="handleClosed"
  >
    <template #header>
      <div class="drawer-heading">
        <div class="drawer-heading-icon"><el-icon><Key /></el-icon></div>
        <div>
          <h2>{{ credential ? '编辑凭据' : '新建凭据' }}</h2>
          <p>秘密只写入、不回显；留空表示保持现有秘密</p>
        </div>
      </div>
    </template>

    <el-form ref="formRef" :model="form" :rules="rules" label-position="top" class="credential-form">
      <section class="form-section">
        <div class="section-heading">
          <div><span class="section-index">1</span><strong>选择适用目标</strong></div>
          <small>目标类型决定凭据可被哪些资源选择</small>
        </div>

        <div v-if="!credential" class="category-switch" role="tablist" aria-label="凭据分类">
          <button
            v-for="item in templateCategories"
            :key="item.key"
            type="button"
            :class="{ active: templateCategory === item.key }"
            :disabled="Boolean(credential)"
            @click="templateCategory = item.key"
          >
            {{ item.label }}
          </button>
        </div>

        <div v-if="!credential" class="template-grid">
          <button
            v-for="item in visibleTemplates"
            :key="item.key"
            type="button"
            class="template-card"
            :class="{ active: selectedTemplateKey === item.key }"
            :disabled="Boolean(credential)"
            @click="selectTemplate(item)"
          >
            <span class="template-icon" :class="`is-${item.category}`">
              <el-icon v-if="item.category === 'host'"><Monitor /></el-icon>
              <el-icon v-else-if="item.category === 'database'"><Coin /></el-icon>
              <el-icon v-else-if="item.category === 'middleware'"><Connection /></el-icon>
              <el-icon v-else-if="item.category === 'platform'"><DataBoard /></el-icon>
              <el-icon v-else><Key /></el-icon>
            </span>
            <span class="template-copy"><strong>{{ item.label }}</strong><small>{{ item.description }}</small></span>
            <el-icon class="template-check"><CircleCheckFilled /></el-icon>
          </button>
        </div>
        <div v-else class="locked-target">
          <span class="template-icon" :class="`is-${form.category}`">
            <el-icon v-if="form.category === 'host'"><Monitor /></el-icon>
            <el-icon v-else-if="form.category === 'database'"><Coin /></el-icon>
            <el-icon v-else-if="form.category === 'middleware'"><Connection /></el-icon>
            <el-icon v-else-if="form.category === 'platform'"><DataBoard /></el-icon>
            <el-icon v-else><Key /></el-icon>
          </span>
          <div><strong>{{ currentTemplate?.label || targetInfo(form.targetType).label }}</strong><small>适用目标锁定；如需变更类型，请新建对应凭据并替换绑定。</small></div>
          <el-tag size="small" effect="plain">{{ targetInfo(form.targetType).label }}</el-tag>
        </div>
      </section>

      <section class="form-section">
        <div class="section-heading">
          <div><span class="section-index">2</span><strong>账号与认证</strong></div>
          <small>{{ currentTemplate?.label || '通用账号' }} · {{ targetInfo(form.targetType).label }}</small>
        </div>

        <el-form-item v-if="form.targetType === 'windows'" label="兼容通道" prop="protocol">
          <el-radio-group v-model="form.protocol" :disabled="Boolean(credential)">
            <el-radio-button value="winrm">WinRM 管理</el-radio-button>
            <el-radio-button value="rdp">RDP 桌面</el-radio-button>
            <el-radio-button value="ssh">SSH 兼容</el-radio-button>
          </el-radio-group>
          <div class="field-help">通道用于兼容现有主机选择器；账号秘密仍只保存一份。</div>
        </el-form-item>

        <el-form-item label="认证方式" prop="authMethod">
          <el-radio-group v-model="form.authMethod" :disabled="Boolean(credential)" @change="handleAuthMethodChange">
            <el-radio-button v-for="method in currentAuthMethods" :key="method" :value="method">
              {{ authMethodInfo(method).label }}
            </el-radio-button>
          </el-radio-group>
        </el-form-item>

        <div class="form-grid">
          <el-form-item label="用户名" prop="username">
            <el-input v-model="form.username" :placeholder="usernamePlaceholder" autocomplete="off" />
            <div v-if="form.authMethod === 'redis_password'" class="field-help">Redis 仅密码模式可不填写用户名。</div>
          </el-form-item>
          <el-form-item v-if="form.targetType === 'windows'" label="Windows 域">
            <el-input v-model="form.domain" placeholder="如 CORP，可选" autocomplete="off" />
          </el-form-item>
        </div>

        <el-alert
          v-if="credential"
          class="secret-alert"
          type="info"
          :closable="false"
          show-icon
          title="编辑仅更新账号标识和管理信息，不读取、不回显也不改写秘密；需要更换密码或私钥时，请使用“轮换秘密”。"
        />

        <template v-else-if="form.authMethod === 'ssh_key'">
          <el-form-item label="私钥" prop="privateKey">
            <el-input
              v-model="form.privateKey"
              type="textarea"
              :rows="7"
              autocomplete="off"
              placeholder="粘贴 PEM / OpenSSH 私钥内容"
            />
          </el-form-item>
          <el-form-item label="私钥口令（可选）">
            <el-input v-model="form.passphrase" type="password" show-password autocomplete="new-password" placeholder="如私钥有口令，请填写" />
          </el-form-item>
        </template>

        <el-form-item v-else-if="form.authMethod === 'bearer'" label="访问令牌" prop="privateKey">
          <el-input
            v-model="form.privateKey"
            type="password"
            show-password
            autocomplete="new-password"
            placeholder="请输入访问令牌"
          />
        </el-form-item>

        <template v-else-if="form.authMethod === 'x509'">
          <el-form-item label="客户端证书与私钥（合并 PEM）" prop="privateKey"><el-input v-model="form.privateKey" type="textarea" :rows="9" autocomplete="off" /></el-form-item>
          <el-form-item label="信任 CA（PEM，可选）"><el-input v-model="form.password" type="textarea" :rows="4" autocomplete="off" /></el-form-item>
        </template>
        <el-form-item v-else :label="secretLabel" prop="password">
          <el-input
            v-model="form.password"
            type="password"
            show-password
            autocomplete="new-password"
            :placeholder="`请输入${secretLabel}`"
          />
        </el-form-item>
        <el-form-item v-if="!credential && form.authMethod === 'snmp_v3'" label="加密密码（authPriv）"><el-input v-model="form.passphrase" type="password" show-password autocomplete="new-password" /></el-form-item>
      </section>

      <section class="form-section">
        <div class="section-heading">
          <div><span class="section-index">3</span><strong>管理信息</strong></div>
          <small>用于检索、责任归属与轮换提醒</small>
        </div>

        <el-form-item label="凭据名称" prop="name">
          <el-input v-model="form.name" placeholder="如：生产环境 PostgreSQL 只读账号" />
        </el-form-item>

        <div class="form-grid two-columns">
          <el-form-item label="负责人">
            <el-input v-model="form.owner" placeholder="姓名或团队，可选" />
          </el-form-item>
          <el-form-item label="环境">
            <el-select v-model="form.environment" clearable placeholder="选择环境" style="width: 100%">
              <el-option label="生产" value="prod" />
              <el-option label="预发" value="staging" />
              <el-option label="测试" value="test" />
              <el-option label="开发" value="dev" />
            </el-select>
          </el-form-item>
          <el-form-item label="到期时间">
            <el-date-picker
              v-model="form.expiresAt"
              type="datetime"
              value-format="YYYY-MM-DDTHH:mm:ssZ"
              placeholder="选择日期和时间（可选）"
              clearable
              style="width: 100%"
            />
          </el-form-item>
          <el-form-item label="状态">
            <el-radio-group v-model="form.status">
              <el-radio value="enabled">启用</el-radio>
              <el-radio value="disabled">停用</el-radio>
            </el-radio-group>
          </el-form-item>
        </div>

        <el-form-item label="标签">
          <el-input v-model="form.tags" placeholder="多个标签用逗号分隔，如：核心、只读、DBA" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.description" type="textarea" :rows="3" placeholder="用途、申请单号或维护说明" />
        </el-form-item>
      </section>
    </el-form>

    <template #footer>
      <div class="drawer-footer">
        <span><el-icon><Lock /></el-icon>敏感内容加密写入，页面不会再次回显</span>
        <div>
          <el-button @click="emit('update:modelValue', false)">取消</el-button>
          <el-button type="primary" :loading="submitting" @click="submit">
            {{ credential ? '保存元数据' : '创建凭据' }}
          </el-button>
        </div>
      </div>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { CircleCheckFilled, Coin, Connection, DataBoard, Key, Lock, Monitor } from '@element-plus/icons-vue'
import type { CredentialPayload, CredentialRecord } from '@/api/credential'
import {
  authMethodInfo,
  credentialSecretLabel,
  credentialSecretSlot,
  credentialSecretWriteFields,
  credentialTemplates,
  normalizeCredentialExpiryForRequest,
  targetInfo,
  type CredentialTemplate
} from './credentialModel'

const props = withDefaults(defineProps<{
  modelValue: boolean
  credential?: CredentialRecord | null
  submitting?: boolean
  presetTargetType?: string
  presetProtocol?: string
  presetPurpose?: string
}>(), {
  credential: null,
  submitting: false,
  presetTargetType: '',
  presetProtocol: '',
  presetPurpose: ''
})

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'submit', value: CredentialPayload): void
}>()

const drawerSize = 'min(620px, 96vw)'
const formRef = ref<FormInstance>()
const selectedTemplateKey = ref('linux')
const templateCategory = ref('host')
const customTemplate = ref<CredentialTemplate | null>(null)

const form = reactive({
  id: 0,
  name: '',
  category: 'host',
  targetType: 'linux',
  authMethod: 'ssh_key',
  protocol: 'ssh',
  username: '',
  domain: '',
  password: '',
  privateKey: '',
  passphrase: '',
  owner: '',
  environment: '',
  expiresAt: '',
  status: 'enabled',
  tags: '',
  description: ''
})

const templateCategories = [
  { key: 'host', label: '主机' },
  { key: 'database', label: '数据服务' },
  { key: 'middleware', label: '中间件' },
  { key: 'platform', label: '平台/API' },
  { key: 'legacy', label: '通用' }
]

const visibleTemplates = computed(() => {
  const templates = credentialTemplates.filter(item => item.category === templateCategory.value)
  if (customTemplate.value?.category === templateCategory.value && !templates.some(item => item.key === customTemplate.value?.key)) {
    return [customTemplate.value, ...templates]
  }
  return templates
})
const currentTemplate = computed(() =>
  credentialTemplates.find(item => item.key === selectedTemplateKey.value)
  || (customTemplate.value?.key === selectedTemplateKey.value ? customTemplate.value : null)
  || credentialTemplates[0]
)
const currentAuthMethods = computed(() => currentTemplate.value?.authMethods || ['password'])

const usernamePlaceholder = computed(() => {
  if (form.targetType === 'windows') return '如 Administrator'
  if (form.targetType === 'postgresql') return '如 postgres'
  if (form.targetType === 'mysql') return '如 root'
  if (form.targetType === 'redis') return form.authMethod === 'redis_acl' ? 'Redis ACL 用户名' : '可不填写'
  if (form.targetType === 'pve') return '如 root@pam'
  if (form.targetType === 'vcenter') return '如 administrator@vsphere.local'
  return '请输入账号名'
})

const secretLabel = computed(() => credentialSecretLabel(form.authMethod))

const validateUsername = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
  if (['redis_password','bearer','snmp_community','x509'].includes(form.authMethod) || value.trim()) callback()
  else callback(new Error('请输入用户名'))
}

const validatePassword = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
  const canKeepExisting = props.credential
    && props.credential.authMethod !== 'ssh_key'
    && props.credential.type !== 'key'
    && props.credential.secretConfigured
  if (['ssh_key','x509','snmp_v3'].includes(form.authMethod) || canKeepExisting || value) callback()
  else callback(new Error(`请输入${secretLabel.value}`))
}

const validatePrivateKey = (_rule: unknown, value: string, callback: (error?: Error) => void) => {
  const canKeepExisting = props.credential
    && credentialSecretSlot(props.credential.authMethod, props.credential.type) === 'privateKey'
    && props.credential.secretConfigured
  if (credentialSecretSlot(form.authMethod) !== 'privateKey' || canKeepExisting || value) callback()
  else callback(new Error(`请输入${credentialSecretLabel(form.authMethod)}`))
}

const rules: FormRules = {
  name: [
    { required: true, message: '请输入凭据名称', trigger: 'blur' },
    { min: 2, max: 100, message: '名称长度为 2 到 100 个字符', trigger: 'blur' }
  ],
  protocol: [{ required: true, message: '请选择兼容通道', trigger: 'change' }],
  authMethod: [{ required: true, message: '请选择认证方式', trigger: 'change' }],
  username: [{ validator: validateUsername, trigger: 'blur' }],
  password: [{ validator: validatePassword, trigger: 'blur' }],
  privateKey: [{ validator: validatePrivateKey, trigger: 'blur' }]
}

const dynamicTemplate = (targetType: string, category: string, authMethod: string, protocol: string): CredentialTemplate => ({
  key: `custom-${category}-${targetType}`,
  label: targetInfo(targetType).label,
  category,
  targetType,
  protocol: protocol || (targetType === 'windows' ? 'winrm' : 'ssh'),
  description: '按调用资源指定的目标类型创建',
  authMethods: [authMethod],
  defaultAuthMethod: authMethod
})

const findTemplateForCredential = (credential: CredentialRecord) => {
  const exact = credentialTemplates.find(item => item.category === credential.category && item.targetType === credential.targetType)
  if (exact) return exact
  if (credential.protocol === 'winrm' || credential.protocol === 'rdp') return credentialTemplates.find(item => item.key === 'windows')!
  const authMethod = credential.authMethod === 'legacy'
    ? credential.type === 'key' ? 'ssh_key' : 'password'
    : credential.authMethod
  return dynamicTemplate(credential.targetType, credential.category, authMethod, credential.protocol)
}

const findTemplateForPreset = () => {
  const targetType = props.presetTargetType.toLowerCase()
  const aliases: Record<string, string> = {
    postgres: 'postgresql',
    pgsql: 'postgresql'
  }
  const canonicalTarget = aliases[targetType] || targetType
  const exact = credentialTemplates.find(item => item.targetType === canonicalTarget)
  if (exact || !targetType) return exact || credentialTemplates[0]

  const purpose = props.presetPurpose.toLowerCase()
  const category = purpose.startsWith('host.') || purpose === 'runner.execution'
    ? 'host'
    : purpose === 'database.connection'
      ? 'database'
      : purpose.includes('platform') ? 'platform' : 'legacy'
  const authMethod = category === 'host'
    ? canonicalTarget === 'windows' ? 'windows_password' : 'ssh_key'
    : category === 'database' ? 'db_password' : 'password'
  return dynamicTemplate(canonicalTarget, category, authMethod, props.presetProtocol)
}

const resetForm = () => {
  const credential = props.credential
  const template = credential ? findTemplateForCredential(credential) : findTemplateForPreset()
  customTemplate.value = credentialTemplates.some(item => item.key === template.key) ? null : template
  selectedTemplateKey.value = template.key
  templateCategory.value = template.category
  Object.assign(form, {
    id: credential?.id || 0,
    name: credential?.name || '',
    category: credential?.category || template.category,
    targetType: credential?.targetType || template.targetType,
    authMethod: credential?.authMethod && credential.authMethod !== 'legacy'
      ? credential.authMethod
      : credential?.type === 'key' ? 'ssh_key' : template.defaultAuthMethod,
    protocol: credential?.protocol || props.presetProtocol || template.protocol,
    username: credential?.username || '',
    domain: credential?.domain || '',
    password: '',
    privateKey: '',
    passphrase: '',
    owner: credential?.owner || '',
    environment: credential?.environment || '',
    expiresAt: credential?.expiresAt || '',
    status: credential?.status || 'enabled',
    tags: credential?.tags || '',
    description: credential?.description || ''
  })
  formRef.value?.clearValidate()
}

const selectTemplate = (template: CredentialTemplate) => {
  if (props.credential) return
  selectedTemplateKey.value = template.key
  form.category = template.category
  form.targetType = template.targetType
  form.protocol = template.protocol
  if (!template.authMethods.includes(form.authMethod)) form.authMethod = template.defaultAuthMethod
  form.domain = template.targetType === 'windows' ? form.domain : ''
  handleAuthMethodChange()
}

const handleAuthMethodChange = () => {
  form.password = ''
  form.privateKey = ''
  form.passphrase = ''
  formRef.value?.clearValidate(['password', 'privateKey', 'username'])
}

const handleClosed = () => resetForm()

const submit = async () => {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  const payload: CredentialPayload = {
    id: form.id || undefined,
    name: form.name.trim(),
    category: form.category,
    targetType: form.targetType,
    authMethod: form.authMethod,
    protocol: form.protocol,
    type: form.authMethod === 'ssh_key' ? 'key' : 'password',
    username: form.username.trim(),
    domain: form.domain.trim(),
    owner: form.owner.trim(),
    environment: form.environment,
    tags: form.tags.trim(),
    expiresAt: normalizeCredentialExpiryForRequest(form.expiresAt),
    status: form.status,
    description: form.description.trim()
  }
  Object.assign(payload, credentialSecretWriteFields(form.authMethod, form, !props.credential))
  emit('submit', payload)
}

watch(
  () => [props.modelValue, props.credential?.id, props.presetTargetType, props.presetProtocol, props.presetPurpose],
  ([visible]) => {
    if (visible) resetForm()
  },
  { immediate: true }
)
</script>

<style scoped>
.drawer-heading {
  display: flex;
  align-items: center;
  gap: 12px;
}

.drawer-heading-icon {
  display: flex;
  width: 42px;
  height: 42px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border: 1px solid #bfdbfe;
  border-radius: 11px;
  color: #2563eb;
  background: #eff6ff;
  font-size: 20px;
}

.drawer-heading h2,
.drawer-heading p {
  margin: 0;
}

.drawer-heading h2 {
  color: #0f172a;
  font-size: 18px;
}

.drawer-heading p {
  margin-top: 4px;
  color: #64748b;
  font-size: 12px;
}

.credential-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.form-section {
  padding: 16px;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  background: #fff;
}

.section-heading,
.section-heading > div {
  display: flex;
  align-items: center;
}

.section-heading {
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 15px;
}

.section-heading > div {
  gap: 8px;
}

.section-heading strong {
  color: #0f172a;
  font-size: 14px;
}

.section-heading small {
  color: #94a3b8;
  font-size: 12px;
  text-align: right;
}

.section-index {
  display: inline-flex;
  width: 22px;
  height: 22px;
  align-items: center;
  justify-content: center;
  border-radius: 7px;
  color: #1d4ed8;
  background: #dbeafe;
  font-size: 12px;
  font-weight: 800;
}

.category-switch {
  display: flex;
  gap: 4px;
  margin-bottom: 12px;
  padding: 4px;
  overflow-x: auto;
  border-radius: 9px;
  background: #f1f5f9;
}

.category-switch button {
  min-height: 30px;
  flex: 1 0 auto;
  padding: 4px 9px;
  border: 0;
  border-radius: 7px;
  color: #64748b;
  background: transparent;
  font-size: 12px;
  cursor: pointer;
}

.category-switch button.active {
  color: #1d4ed8;
  background: #fff;
  box-shadow: 0 1px 4px rgba(15, 23, 42, 0.08);
  font-weight: 700;
}

.category-switch button:disabled,
.template-card:disabled {
  cursor: not-allowed;
}

.category-switch button:disabled:not(.active),
.template-card:disabled:not(.active) {
  opacity: 0.45;
}

.template-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.locked-target {
  display: grid;
  grid-template-columns: 34px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  padding: 10px;
  border: 1px solid #dbeafe;
  border-radius: 9px;
  background: #f8fbff;
}

.locked-target strong,
.locked-target small {
  display: block;
}

.locked-target strong {
  color: #1e293b;
  font-size: 13px;
}

.locked-target small {
  margin-top: 3px;
  color: #94a3b8;
  font-size: 11px;
}

.template-card {
  display: grid;
  grid-template-columns: 34px minmax(0, 1fr) 16px;
  min-height: 60px;
  align-items: center;
  gap: 9px;
  padding: 8px 10px;
  border: 1px solid #e2e8f0;
  border-radius: 9px;
  color: #334155;
  background: #fff;
  text-align: left;
  cursor: pointer;
}

.template-card:hover {
  border-color: #93c5fd;
  background: #f8fbff;
}

.template-card.active {
  border-color: #60a5fa;
  background: #eff6ff;
  box-shadow: 0 0 0 1px rgba(37, 99, 235, 0.08);
}

.template-icon {
  display: flex;
  width: 34px;
  height: 34px;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  color: #2563eb;
  background: #dbeafe;
}

.template-icon.is-database { color: #059669; background: #d1fae5; }
.template-icon.is-middleware { color: #d97706; background: #fef3c7; }
.template-icon.is-platform { color: #7c3aed; background: #ede9fe; }
.template-icon.is-legacy { color: #64748b; background: #f1f5f9; }

.template-copy {
  min-width: 0;
}

.template-copy strong,
.template-copy small {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.template-copy strong {
  color: #1e293b;
  font-size: 13px;
}

.template-copy small {
  margin-top: 3px;
  color: #94a3b8;
  font-size: 11px;
}

.template-check {
  visibility: hidden;
  color: #2563eb;
}

.template-card.active .template-check {
  visibility: visible;
}

.form-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
}

.form-grid > :only-child {
  grid-column: 1 / -1;
}

.credential-form :deep(.el-form-item) {
  margin-bottom: 15px;
}

.credential-form :deep(.el-form-item:last-child) {
  margin-bottom: 0;
}

.credential-form :deep(.el-form-item__label) {
  padding-bottom: 6px;
  color: #475569;
  font-size: 12px;
  font-weight: 650;
}

.credential-form :deep(.el-radio-group) {
  display: flex;
  flex-wrap: wrap;
}

.field-help {
  margin-top: 5px;
  color: #94a3b8;
  font-size: 12px;
  line-height: 1.45;
}

.secret-alert {
  margin-bottom: 14px;
}

.secret-alert :deep(.el-alert__title) {
  font-size: 12px;
  line-height: 1.5;
}

.drawer-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}

.drawer-footer > span,
.drawer-footer > div {
  display: flex;
  align-items: center;
}

.drawer-footer > span {
  gap: 5px;
  color: #64748b;
  font-size: 11px;
}

.drawer-footer > div {
  gap: 8px;
}

@media (max-width: 640px) {
  .template-grid,
  .form-grid {
    grid-template-columns: 1fr;
  }

  .drawer-footer > span {
    display: none;
  }

  .drawer-footer {
    justify-content: flex-end;
  }

  .section-heading {
    align-items: flex-start;
    flex-direction: column;
  }

  .section-heading small {
    text-align: left;
  }
}
</style>
