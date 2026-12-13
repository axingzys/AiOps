<template>
  <el-dialog
    :model-value="modelValue"
    width="min(500px, 94vw)"
    append-to-body
    destroy-on-close
    class="rotate-credential-dialog"
    @update:model-value="emit('update:modelValue', $event)"
    @closed="resetForm"
  >
    <template #header>
      <div class="dialog-heading">
        <span><el-icon><Refresh /></el-icon></span>
        <div>
          <h3>轮换凭据秘密</h3>
          <p>{{ credential?.name || '当前凭据' }} · 原秘密不会被读取或回显</p>
        </div>
      </div>
    </template>

    <el-alert
      type="warning"
      :closable="false"
      show-icon
      title="保存后将创建新的秘密版本。请同步确认所有绑定资源仍可正常连接。"
    />

    <el-form ref="formRef" :model="form" :rules="rules" label-position="top" class="rotate-form">
      <template v-if="usesSshKey">
        <el-form-item label="新私钥" prop="privateKey">
          <el-input
            v-model="form.privateKey"
            type="textarea"
            :rows="7"
            autocomplete="off"
            placeholder="粘贴新的 PEM / OpenSSH 私钥"
          />
        </el-form-item>
        <el-form-item label="新私钥口令（可选）">
          <el-input
            v-model="form.passphrase"
            type="password"
            show-password
            autocomplete="new-password"
            :disabled="form.clearPassphrase"
            :placeholder="form.clearPassphrase ? '将清除已保存的私钥口令' : '私钥无口令时留空'"
          />
          <div v-if="credential?.hasPassphrase" class="passphrase-clear">
            <el-checkbox v-model="form.clearPassphrase" @change="handleClearPassphraseChange">
              新私钥无口令，清除原口令
            </el-checkbox>
            <span>若留空且不勾选，将继续保留当前口令。</span>
          </div>
        </el-form-item>
      </template>
      <template v-else-if="credential?.authMethod==='x509'"><el-form-item label="新客户端证书与私钥（合并 PEM）" prop="privateKey"><el-input v-model="form.privateKey" type="textarea" :rows="8" autocomplete="off" /></el-form-item><el-form-item label="新信任 CA（PEM，留空保留）"><el-input v-model="form.password" type="textarea" :rows="4" autocomplete="off" /></el-form-item></template>
      <el-form-item v-else-if="usesPrivateKeySlot" :label="`新${secretLabel}`" prop="privateKey">
        <el-input
          v-model="form.privateKey"
          type="password"
          show-password
          autocomplete="new-password"
          :placeholder="`输入新的${secretLabel}`"
        />
      </el-form-item>
      <el-form-item v-else :label="`新${secretLabel}`" prop="password">
        <el-input
          v-model="form.password"
          type="password"
          show-password
          autocomplete="new-password"
          :placeholder="secretPlaceholder"
        />
      </el-form-item>
      <el-form-item v-if="credential?.authMethod==='snmp_v3'" label="新加密密码（留空保留）"><el-input v-model="form.passphrase" type="password" show-password autocomplete="new-password" /></el-form-item>
      <el-form-item label="变更说明（可选）">
        <el-input v-model="form.remark" type="textarea" :rows="2" placeholder="如：季度例行轮换 / 离职交接" />
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="emit('update:modelValue', false)">取消</el-button>
      <el-button type="primary" :loading="submitting" @click="submit">确认轮换</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import type { CredentialRecord, RotateCredentialPayload } from '@/api/credential'
import { credentialRotationSecretWriteFields, credentialSecretLabel, credentialSecretSlot } from './credentialModel'

const props = withDefaults(defineProps<{
  modelValue: boolean
  credential?: CredentialRecord | null
  submitting?: boolean
}>(), {
  credential: null,
  submitting: false
})

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'submit', value: RotateCredentialPayload): void
}>()

const formRef = ref<FormInstance>()
const form = reactive({ password: '', privateKey: '', passphrase: '', clearPassphrase: false, remark: '' })
const usesPrivateKeySlot = computed(() => credentialSecretSlot(
  props.credential?.authMethod || '',
  props.credential?.type || ''
) === 'privateKey')
const usesSshKey = computed(() => props.credential?.authMethod === 'ssh_key' || (!props.credential?.authMethod && props.credential?.type === 'key'))
const effectiveAuthMethod = computed(() => usesSshKey.value ? 'ssh_key' : (props.credential?.authMethod || 'password'))
const secretLabel = computed(() => credentialSecretLabel(effectiveAuthMethod.value))
const secretPlaceholder = computed(() => {
  if (props.credential?.authMethod === 'sasl_plain') return '输入新的 SASL 密码'
  return '输入新的密码或秘密'
})

const rules: FormRules = {
  password: [{ required: true, message: '请输入新秘密', trigger: 'blur' }],
  privateKey: [{ required: true, message: '请输入新私钥', trigger: 'blur' }]
}

const resetForm = () => {
  Object.assign(form, { password: '', privateKey: '', passphrase: '', clearPassphrase: false, remark: '' })
  formRef.value?.clearValidate()
}

const handleClearPassphraseChange = (clear: boolean | string | number) => {
  if (Boolean(clear)) form.passphrase = ''
}

const submit = async () => {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return
  const payload: RotateCredentialPayload = { remark: form.remark.trim() || undefined }
  Object.assign(payload, credentialRotationSecretWriteFields(effectiveAuthMethod.value, form))
  emit('submit', payload)
}
</script>

<style scoped>
.dialog-heading {
  display: flex;
  align-items: center;
  gap: 11px;
}

.dialog-heading > span {
  display: flex;
  width: 38px;
  height: 38px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 10px;
  color: #2563eb;
  background: #dbeafe;
  font-size: 18px;
}

.dialog-heading h3,
.dialog-heading p {
  margin: 0;
}

.dialog-heading h3 {
  color: #0f172a;
  font-size: 17px;
}

.dialog-heading p {
  margin-top: 3px;
  color: #64748b;
  font-size: 12px;
}

.rotate-form {
  margin-top: 16px;
}

.rotate-form :deep(.el-form-item__label) {
  padding-bottom: 6px;
  color: #475569;
  font-size: 12px;
  font-weight: 650;
}

.passphrase-clear {
  display: grid;
  gap: 2px;
  margin-top: 7px;
  color: #64748b;
  font-size: 12px;
  line-height: 1.5;
}

.passphrase-clear :deep(.el-checkbox) {
  height: auto;
}
</style>
