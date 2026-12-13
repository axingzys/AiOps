<template>
  <el-dialog
    v-model="visible"
    :title="isEdit ? `编辑用户 · ${form.username}` : '新增用户'"
    width="min(680px, 94vw)"
    :close-on-click-modal="false"
    destroy-on-close
    @close="handleClose"
  >
    <!-- 新建用户时支持一键套用现有用户组织与角色模板 -->
    <div v-if="!isEdit && templateCandidates.length > 0" class="ufd-template-bar">
      <div class="ufd-template-label">
        <el-icon><CopyDocument /></el-icon>
        <span>快速套用现有同事的部门、岗位与角色：</span>
      </div>
      <el-select
        v-model="templateUserId"
        placeholder="选择参照用户（可选）"
        clearable
        filterable
        size="small"
        class="ufd-template-select"
        @change="applyUserTemplate"
      >
        <el-option
          v-for="u in templateCandidates"
          :key="resolveUserId(u)"
          :label="u.realName ? `${u.realName} (@${u.username})` : u.username"
          :value="resolveUserId(u)"
        />
      </el-select>
    </div>

    <el-form ref="formRef" :model="form" :rules="rules" label-width="84px" class="ufd-form">
      <div class="ufd-section-head">账号身份</div>
      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item label="用户名" prop="username">
            <el-input v-model="form.username" :disabled="isEdit" placeholder="登录账号（如 zhangsan）" />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="真实姓名" prop="realName">
            <el-input v-model="form.realName" placeholder="员工姓名（选填，便于检索）" />
          </el-form-item>
        </el-col>
      </el-row>

      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item label="电子邮箱" prop="email">
            <el-input v-model="form.email" placeholder="name@example.com" />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="手机号码" prop="phone">
            <el-input v-model="form.phone" placeholder="选填，用于运维告警联系" />
          </el-form-item>
        </el-col>
      </el-row>

      <el-row v-if="!isEdit" :gutter="16">
        <el-col :xs="24" :sm="15">
          <el-form-item label="初始密码" prop="password">
            <div class="ufd-pwd-box">
              <div class="ufd-pwd-line">
                <el-input
                  v-model="form.password"
                  type="password"
                  show-password
                  :placeholder="`至少 ${passwordMinLength} 位字符`"
                />
                <el-button @click="generatePassword">
                  <el-icon style="margin-right: 4px"><Refresh /></el-icon>
                  随机生成
                </el-button>
              </div>
              <div v-if="form.password" class="ufd-strength">
                <div class="ufd-strength-bars">
                  <span
                    v-for="idx in 3"
                    :key="idx"
                    class="ufd-strength-bar"
                    :class="[idx <= strength.score ? `is-${strength.level}` : '']"
                  />
                </div>
                <span class="ufd-strength-label" :class="`is-${strength.level}`">{{ strength.label }}</span>
              </div>
            </div>
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="9">
          <el-form-item label="账号状态" prop="status">
            <el-radio-group v-model="form.status">
              <el-radio :value="1">启用</el-radio>
              <el-radio :value="0">停用</el-radio>
            </el-radio-group>
          </el-form-item>
        </el-col>
      </el-row>

      <el-row v-else :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item label="账号状态" prop="status">
            <el-radio-group v-model="form.status" :disabled="editingSelf">
              <el-radio :value="1">启用</el-radio>
              <el-radio :value="0">停用</el-radio>
            </el-radio-group>
          </el-form-item>
        </el-col>
      </el-row>

      <div class="ufd-section-head">组织归属与角色授权</div>
      <el-row :gutter="16">
        <el-col :xs="24" :sm="12">
          <el-form-item label="所属部门" prop="departmentId">
            <el-tree-select
              v-model="form.departmentId"
              :data="departmentTreeOptions"
              :props="{ label: 'label', value: 'id', children: 'children' }"
              placeholder="选择所属部门（可留空）"
              clearable
              check-strictly
              filterable
              :render-after-expand="false"
              style="width: 100%"
            />
          </el-form-item>
        </el-col>
        <el-col :xs="24" :sm="12">
          <el-form-item label="所属岗位" prop="positionIds">
            <el-select
              v-model="form.positionIds"
              multiple
              filterable
              placeholder="选择岗位（可多选）"
              style="width: 100%"
            >
              <el-option
                v-for="pos in positions"
                :key="pos.ID || pos.id"
                :label="pos.postName"
                :value="Number(pos.ID || pos.id)"
              />
            </el-select>
          </el-form-item>
        </el-col>
      </el-row>

      <el-form-item label="分配角色" prop="roleIds">
        <el-select
          v-model="form.roleIds"
          multiple
          filterable
          placeholder="选择平台与资源访问角色"
          style="width: 100%"
        >
          <el-option
            v-for="role in roles"
            :key="role.ID || role.id"
            :label="role.name"
            :value="Number(role.ID || role.id)"
          >
            <div class="ufd-role-opt">
              <span>{{ role.name }}</span>
              <span class="ufd-role-code">{{ role.code }}</span>
            </div>
          </el-option>
        </el-select>
      </el-form-item>

      <el-form-item label="备注简介" prop="bio">
        <el-input
          v-model="form.bio"
          type="textarea"
          :rows="2"
          placeholder="选填，如负责业务系统、值班职责说明等"
        />
      </el-form-item>

      <div v-if="!isEdit" class="ufd-checks">
        <el-checkbox v-if="templateHasPersonalGrants" v-model="copyPersonalGrants">
          同时复制参照用户的个人专属授权（含个人主机范围与附加功能权限）
        </el-checkbox>
        <el-checkbox v-model="showNoticeAfterCreate">
          创建成功后弹出「开户通知凭证」卡片以便一键复制发给用户
        </el-checkbox>
      </div>
    </el-form>

    <template #footer>
      <div class="ufd-footer">
        <el-button :disabled="submitting" @click="visible = false">取消</el-button>
        <el-button class="ug-black-btn" :loading="submitting" @click="submitForm">
          {{ isEdit ? '保存更改' : '创建用户' }}
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { CopyDocument, Refresh } from '@element-plus/icons-vue'
import {
  assignUserPositions,
  assignUserRoles,
  createUser,
  evaluatePasswordStrength,
  generateStrongPassword,
  resolveUserId,
  updateUser,
  type UserGovernanceItem,
  type UserPositionSummary,
  type UserRoleSummary,
} from '@/api/user'
import type { CredentialNoticePayload } from './UserCredentialNoticeDialog.vue'

const props = defineProps<{
  departmentTreeOptions: Array<{ id: number; label: string; children?: any[] }>
  roles: UserRoleSummary[]
  positions: UserPositionSummary[]
  templateCandidates: UserGovernanceItem[]
  passwordMinLength: number
  currentUserId: number
  mfaPolicyEnabled?: boolean
  mfaPolicyEnforced?: boolean
}>()

const emit = defineEmits<{
  saved: []
  'show-credential': [payload: CredentialNoticePayload]
}>()

const visible = ref(false)
const isEdit = ref(false)
const submitting = ref(false)
const formRef = ref<FormInstance>()
const templateUserId = ref<number | undefined>(undefined)
const copyPersonalGrants = ref(true)
const showNoticeAfterCreate = ref(true)

const form = reactive({
  id: 0,
  username: '',
  password: '',
  realName: '',
  email: '',
  phone: '',
  status: 1,
  departmentId: null as number | null,
  positionIds: [] as number[],
  roleIds: [] as number[],
  bio: '',
})

const editingSelf = computed(() => isEdit.value && form.id > 0 && form.id === props.currentUserId)
const strength = computed(() => evaluatePasswordStrength(form.password, props.passwordMinLength))
const selectedTemplateUser = computed(() =>
  templateUserId.value
    ? props.templateCandidates.find(u => resolveUserId(u) === templateUserId.value)
    : undefined
)
const templateHasPersonalGrants = computed(() => {
  const u = selectedTemplateUser.value
  if (!u || u.isPlatformAdmin) return false
  return (u.personalHostGrantCount || 0) + (u.personalMenuGrantCount || 0) > 0
})

const rules = computed<FormRules>(() => ({
  username: [{ required: true, message: '请输入用户名', trigger: 'blur' }],
  email: [
    { required: true, message: '请输入电子邮箱', trigger: 'blur' },
    { type: 'email', message: '邮箱格式不正确', trigger: 'blur' },
  ],
  password: isEdit.value
    ? []
    : [
        { required: true, message: '请输入初始密码', trigger: 'blur' },
        { min: props.passwordMinLength, message: `密码长度不能少于 ${props.passwordMinLength} 位`, trigger: 'blur' },
      ],
}))

function findDepartmentLabel(id: number | null, nodes: Array<{ id: number; label: string; children?: any[] }>): string | undefined {
  if (!id) return undefined
  for (const node of nodes) {
    if (node.id === id) return node.label
    if (node.children?.length) {
      const found = findDepartmentLabel(id, node.children)
      if (found) return found
    }
  }
  return undefined
}

function openCreate(defaults?: { departmentId?: number | null; roleId?: number | null; templateUser?: UserGovernanceItem }) {
  isEdit.value = false
  resetForm()
  showNoticeAfterCreate.value = true
  if (defaults?.templateUser) {
    const tplId = resolveUserId(defaults.templateUser)
    templateUserId.value = tplId || undefined
    applyUserObjectTemplate(defaults.templateUser)
  } else {
    if (defaults?.departmentId) form.departmentId = defaults.departmentId
    if (defaults?.roleId) form.roleIds = [defaults.roleId]
  }
  visible.value = true
}

function openEdit(row: UserGovernanceItem) {
  isEdit.value = true
  resetForm()
  form.id = resolveUserId(row)
  form.username = row.username
  form.realName = row.realName || ''
  form.email = row.email || ''
  form.phone = row.phone || ''
  form.status = row.status ?? 1
  form.departmentId = row.departmentId ? Number(row.departmentId) : null
  form.positionIds = (row.positions || []).map(p => Number(p.ID || p.id)).filter(Boolean)
  form.roleIds = (row.roles || []).map(r => Number(r.ID || r.id)).filter(Boolean)
  form.bio = row.bio || ''
  visible.value = true
}

function applyUserObjectTemplate(tpl: UserGovernanceItem) {
  form.departmentId = tpl.departmentId ? Number(tpl.departmentId) : null
  form.positionIds = (tpl.positions || []).map(p => Number(p.ID || p.id)).filter(Boolean)
  form.roleIds = (tpl.roles || []).map(r => Number(r.ID || r.id)).filter(Boolean)
  copyPersonalGrants.value = true
}

function applyUserTemplate(uid?: number) {
  if (!uid) return
  const tpl = props.templateCandidates.find(u => resolveUserId(u) === uid)
  if (tpl) {
    applyUserObjectTemplate(tpl)
    ElMessage.success(`已套用「${tpl.realName || tpl.username}」的部门、岗位与角色`)
  }
}

function generatePassword() {
  form.password = generateStrongPassword(props.passwordMinLength)
}

function resetForm() {
  templateUserId.value = undefined
  copyPersonalGrants.value = true
  Object.assign(form, {
    id: 0,
    username: '',
    password: '',
    realName: '',
    email: '',
    phone: '',
    status: 1,
    departmentId: null,
    positionIds: [],
    roleIds: [],
    bio: '',
  })
}

function handleClose() {
  formRef.value?.resetFields()
  resetForm()
}

async function submitForm() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  const roleIds = (form.roleIds || []).filter(id => id != null && id > 0)
  const positionIds = (form.positionIds || []).filter(id => id != null && id > 0)

  submitting.value = true
  try {
    if (isEdit.value) {
      await updateUser(form.id, {
        username: form.username,
        realName: form.realName,
        email: form.email,
        phone: form.phone,
        status: form.status,
        departmentId: form.departmentId,
        bio: form.bio,
      })
      await assignUserRoles(form.id, roleIds)
      await assignUserPositions(form.id, positionIds)
      ElMessage.success('用户信息已更新')
      visible.value = false
      emit('saved')
    } else {
      const plainPassword = form.password
      await createUser({
        username: form.username.trim(),
        password: plainPassword,
        realName: form.realName.trim(),
        email: form.email.trim(),
        phone: form.phone.trim(),
        status: form.status,
        departmentId: form.departmentId || 0,
        roleIds,
        positionIds,
        bio: form.bio,
        copyPersonalPermissionsFromUserId:
          templateHasPersonalGrants.value && copyPersonalGrants.value && templateUserId.value
            ? templateUserId.value
            : 0,
      })
      ElMessage.success('新用户已创建')
      const noticePayload: CredentialNoticePayload = {
        mode: 'create',
        username: form.username.trim(),
        realName: form.realName.trim(),
        password: plainPassword,
        departmentName: findDepartmentLabel(form.departmentId, props.departmentTreeOptions),
        roleNames: props.roles
          .filter(r => roleIds.includes(Number(r.ID || r.id)))
          .map(r => r.name),
        mfaPolicyEnabled: props.mfaPolicyEnabled,
        mfaPolicyEnforced: props.mfaPolicyEnforced,
      }
      const shouldShowNotice = showNoticeAfterCreate.value
      visible.value = false
      emit('saved')
      if (shouldShowNotice) {
        emit('show-credential', noticePayload)
      }
    }
  } finally {
    submitting.value = false
  }
}

defineExpose({
  openCreate,
  openEdit,
})
</script>

<style scoped>
.ufd-template-bar {
  margin-bottom: 16px;
  padding: 10px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.ufd-template-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: #475569;
}

.ufd-template-select {
  width: 220px;
}

.ufd-section-head {
  margin: 4px 0 14px;
  padding-bottom: 8px;
  border-bottom: 1px solid #f1f5f9;
  font-size: 13.5px;
  font-weight: 600;
  color: #0f172a;
}

.ufd-checks {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.ufd-checks .el-checkbox {
  margin-right: 0;
  height: 26px;
}

.ufd-pwd-box {
  width: 100%;
}

.ufd-pwd-line {
  display: flex;
  gap: 8px;
}

.ufd-pwd-line .el-input {
  flex: 1;
}

.ufd-strength {
  margin-top: 6px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.ufd-strength-bars {
  flex: 1;
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 4px;
}

.ufd-strength-bar {
  height: 4px;
  border-radius: 2px;
  background: #e2e8f0;
}

.ufd-strength-bar.is-weak {
  background: #ef4444;
}

.ufd-strength-bar.is-medium {
  background: #f59e0b;
}

.ufd-strength-bar.is-strong {
  background: #10b981;
}

.ufd-strength-label {
  font-size: 12px;
  white-space: nowrap;
}

.ufd-strength-label.is-weak {
  color: #dc2626;
}

.ufd-strength-label.is-medium {
  color: #d97706;
}

.ufd-strength-label.is-strong {
  color: #059669;
}

.ufd-role-opt {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.ufd-role-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: #94a3b8;
}

.ufd-footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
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
