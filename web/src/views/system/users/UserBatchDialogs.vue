<template>
  <!-- 1. 批量划归部门弹窗 -->
  <el-dialog
    v-model="deptDialogVisible"
    title="批量划归部门"
    width="min(460px, 94vw)"
    destroy-on-close
  >
    <div class="ubd-lead">
      将为已选的 <strong>{{ targetUsers.length }}</strong> 名用户统一调整所属部门：
      <span class="ubd-names">{{ previewNames }}</span>
    </div>

    <el-form label-position="top">
      <el-form-item label="归属方式">
        <el-radio-group v-model="deptClearMode">
          <el-radio :value="false">划入指定部门</el-radio>
          <el-radio :value="true">设为未分配部门</el-radio>
        </el-radio-group>
      </el-form-item>

      <el-form-item v-if="!deptClearMode" label="目标部门">
        <el-tree-select
          v-model="selectedDeptId"
          :data="departmentTreeOptions"
          :props="{ label: 'label', value: 'id', children: 'children' }"
          placeholder="请选择目标部门"
          check-strictly
          filterable
          :render-after-expand="false"
          style="width: 100%"
        />
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button :disabled="submitting" @click="deptDialogVisible = false">取消</el-button>
      <el-button class="ug-black-btn" :loading="submitting" @click="submitBatchDept">
        确认调整
      </el-button>
    </template>
  </el-dialog>

  <!-- 2. 批量分配角色弹窗 -->
  <el-dialog
    v-model="roleDialogVisible"
    title="批量分配角色"
    width="min(500px, 94vw)"
    destroy-on-close
  >
    <div class="ubd-lead">
      将为已选的 <strong>{{ targetUsers.length }}</strong> 名用户批量变更角色授权：
      <span class="ubd-names">{{ previewNames }}</span>
    </div>

    <el-form label-position="top">
      <el-form-item label="变更模式">
        <el-radio-group v-model="roleAssignMode">
          <el-radio value="append">追加角色（保留用户已有角色）</el-radio>
          <el-radio value="replace">覆盖角色（替换为下方所选角色）</el-radio>
        </el-radio-group>
      </el-form-item>

      <el-form-item :label="roleAssignMode === 'append' ? '选择要追加的角色' : '选择替换后的角色（留空则清空非受保护账号角色）'">
        <el-select
          v-model="selectedRoleIds"
          multiple
          filterable
          placeholder="请选择角色"
          style="width: 100%"
        >
          <el-option
            v-for="role in roles"
            :key="role.ID || role.id"
            :label="role.name"
            :value="Number(role.ID || role.id)"
          >
            <div class="ubd-role-opt">
              <span>{{ role.name }}</span>
              <span class="ubd-role-code">{{ role.code }}</span>
            </div>
          </el-option>
        </el-select>
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button :disabled="submitting" @click="roleDialogVisible = false">取消</el-button>
      <el-button class="ug-black-btn" :loading="submitting" @click="submitBatchRoles">
        确认分配
      </el-button>
    </template>
  </el-dialog>

  <!-- 3. 重置登录密码弹窗 -->
  <el-dialog
    v-model="pwdDialogVisible"
    title="重置登录密码"
    width="min(480px, 94vw)"
    destroy-on-close
    @close="resetPwdState"
  >
    <div v-if="pwdUser" class="ubd-lead">
      正在重置账号 <strong>{{ pwdUser.username }}</strong>
      <span v-if="pwdUser.realName">（{{ pwdUser.realName }}）</span> 的登录密码。重置后该账号原有会话将被立即吊销。
    </div>

    <el-form ref="pwdFormRef" :model="pwdForm" :rules="pwdRules" label-position="top">
      <el-form-item label="新密码" prop="password">
        <div class="ubd-pwd-row">
          <el-input
            v-model="pwdForm.password"
            type="password"
            show-password
            :placeholder="`请输入至少 ${passwordMinLength} 位密码`"
          />
          <el-button @click="fillGeneratedPassword">
            <el-icon style="margin-right: 4px"><Refresh /></el-icon>
            随机强密码
          </el-button>
        </div>
        <div v-if="pwdForm.password" class="ubd-strength">
          <div class="ubd-strength-bars">
            <span
              v-for="idx in 3"
              :key="idx"
              class="ubd-strength-bar"
              :class="[idx <= strength.score ? `is-${strength.level}` : '']"
            />
          </div>
          <span class="ubd-strength-text" :class="`is-${strength.level}`">密码强度：{{ strength.label }}</span>
        </div>
      </el-form-item>

      <el-form-item label="确认新密码" prop="confirmPassword">
        <el-input
          v-model="pwdForm.confirmPassword"
          type="password"
          show-password
          placeholder="请再次输入新密码"
        />
      </el-form-item>

      <el-checkbox v-model="pwdForm.showNoticeAfter">
        重置成功后打开「账号通知凭证」方便一键复制发给用户
      </el-checkbox>
    </el-form>

    <template #footer>
      <el-button :disabled="submitting" @click="pwdDialogVisible = false">取消</el-button>
      <el-button class="ug-black-btn" :loading="submitting" @click="submitResetPassword">
        确认重置
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import {
  batchAssignUserDepartment,
  batchAssignUserRoles,
  evaluatePasswordStrength,
  generateStrongPassword,
  resetUserPassword,
  resolveUserId,
  type UserGovernanceItem,
  type UserRoleSummary,
} from '@/api/user'
import type { CredentialNoticePayload } from './UserCredentialNoticeDialog.vue'

const props = defineProps<{
  departmentTreeOptions: Array<{ id: number; label: string; children?: any[] }>
  roles: UserRoleSummary[]
  passwordMinLength: number
  mfaPolicyEnabled?: boolean
  mfaPolicyEnforced?: boolean
}>()

const emit = defineEmits<{
  saved: []
  'show-credential': [payload: CredentialNoticePayload]
}>()

const submitting = ref(false)
const targetUsers = ref<UserGovernanceItem[]>([])

const previewNames = computed(() => {
  const names = targetUsers.value.slice(0, 4).map(u => u.realName || u.username)
  const suffix = targetUsers.value.length > 4 ? ` 等 ${targetUsers.value.length} 人` : ''
  return names.join('、') + suffix
})

// 1. Batch Department
const deptDialogVisible = ref(false)
const deptClearMode = ref(false)
const selectedDeptId = ref<number | undefined>(undefined)

function openBatchDepartment(users: UserGovernanceItem[]) {
  targetUsers.value = users
  deptClearMode.value = false
  selectedDeptId.value = undefined
  deptDialogVisible.value = true
}

async function submitBatchDept() {
  if (!deptClearMode.value && (!selectedDeptId.value || selectedDeptId.value <= 0)) {
    ElMessage.warning('请选择目标部门')
    return
  }
  const ids = targetUsers.value.map(resolveUserId).filter(id => id > 0)
  submitting.value = true
  try {
    await batchAssignUserDepartment(ids, deptClearMode.value ? 0 : Number(selectedDeptId.value))
    ElMessage.success(deptClearMode.value ? '已将所选用户设为未分配部门' : '已批量更新部门归属')
    deptDialogVisible.value = false
    emit('saved')
  } finally {
    submitting.value = false
  }
}

// 2. Batch Roles
const roleDialogVisible = ref(false)
const roleAssignMode = ref<'append' | 'replace'>('append')
const selectedRoleIds = ref<number[]>([])

function openBatchRoles(users: UserGovernanceItem[]) {
  targetUsers.value = users
  roleAssignMode.value = 'append'
  selectedRoleIds.value = []
  roleDialogVisible.value = true
}

async function submitBatchRoles() {
  if (roleAssignMode.value === 'append' && selectedRoleIds.value.length === 0) {
    ElMessage.warning('请至少选择一个要追加的角色')
    return
  }
  const ids = targetUsers.value.map(resolveUserId).filter(id => id > 0)
  submitting.value = true
  try {
    await batchAssignUserRoles(ids, selectedRoleIds.value, roleAssignMode.value)
    ElMessage.success('已批量更新角色分配')
    roleDialogVisible.value = false
    emit('saved')
  } finally {
    submitting.value = false
  }
}

// 3. Reset Password
const pwdDialogVisible = ref(false)
const pwdUser = ref<UserGovernanceItem | null>(null)
const pwdFormRef = ref<FormInstance>()
const pwdForm = reactive({
  password: '',
  confirmPassword: '',
  showNoticeAfter: true,
})

const strength = computed(() => evaluatePasswordStrength(pwdForm.password, props.passwordMinLength))

const pwdRules = computed<FormRules>(() => ({
  password: [
    { required: true, message: '请输入新密码', trigger: 'blur' },
    { min: props.passwordMinLength, message: `密码长度不能少于 ${props.passwordMinLength} 位`, trigger: 'blur' },
  ],
  confirmPassword: [
    { required: true, message: '请再次输入新密码', trigger: 'blur' },
    {
      validator: (_rule, value, callback) => {
        if (value !== pwdForm.password) callback(new Error('两次输入的密码不一致'))
        else callback()
      },
      trigger: 'blur',
    },
  ],
}))

function openResetPassword(user: UserGovernanceItem) {
  pwdUser.value = user
  pwdForm.password = ''
  pwdForm.confirmPassword = ''
  pwdForm.showNoticeAfter = true
  pwdDialogVisible.value = true
}

function fillGeneratedPassword() {
  const generated = generateStrongPassword(props.passwordMinLength)
  pwdForm.password = generated
  pwdForm.confirmPassword = generated
}

function resetPwdState() {
  pwdFormRef.value?.resetFields()
  pwdForm.password = ''
  pwdForm.confirmPassword = ''
}

async function submitResetPassword() {
  if (!pwdFormRef.value || !pwdUser.value) return
  const valid = await pwdFormRef.value.validate().catch(() => false)
  if (!valid) return

  const user = pwdUser.value
  const plainPassword = pwdForm.password
  submitting.value = true
  try {
    await resetUserPassword(resolveUserId(user), plainPassword)
    ElMessage.success('密码重置成功')
    pwdDialogVisible.value = false
    emit('saved')
    if (pwdForm.showNoticeAfter) {
      emit('show-credential', {
        mode: 'reset',
        username: user.username,
        realName: user.realName,
        password: plainPassword,
        departmentName: user.department?.deptName || user.department?.name,
        roleNames: (user.roles || []).map(r => r.name),
        mfaPolicyEnabled: props.mfaPolicyEnabled,
        mfaPolicyEnforced: props.mfaPolicyEnforced,
      })
    }
  } finally {
    submitting.value = false
  }
}

defineExpose({
  openBatchDepartment,
  openBatchRoles,
  openResetPassword,
})
</script>

<style scoped>
.ubd-lead {
  margin-bottom: 16px;
  padding: 10px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  font-size: 13px;
  color: #334155;
  line-height: 1.5;
}

.ubd-names {
  color: #64748b;
}

.ubd-role-opt {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ubd-role-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #94a3b8;
}

.ubd-pwd-row {
  width: 100%;
  display: flex;
  gap: 8px;
}

.ubd-pwd-row .el-input {
  flex: 1;
}

.ubd-strength {
  margin-top: 8px;
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.ubd-strength-bars {
  flex: 1;
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 5px;
}

.ubd-strength-bar {
  height: 4px;
  border-radius: 2px;
  background: #e2e8f0;
  transition: background-color 0.18s ease;
}

.ubd-strength-bar.is-weak {
  background: #ef4444;
}

.ubd-strength-bar.is-medium {
  background: #f59e0b;
}

.ubd-strength-bar.is-strong {
  background: #10b981;
}

.ubd-strength-text {
  font-size: 12px;
  color: #64748b;
}

.ubd-strength-text.is-weak {
  color: #dc2626;
}

.ubd-strength-text.is-medium {
  color: #d97706;
}

.ubd-strength-text.is-strong {
  color: #059669;
}

.el-button.ug-black-btn {
  background-color: #0f172a !important;
  border-color: #0f172a !important;
  color: #fff !important;
}

.el-button.ug-black-btn:hover {
  background-color: #1e293b !important;
  border-color: #1e293b !important;
}
</style>
