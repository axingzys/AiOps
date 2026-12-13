<template>
  <el-dialog
    v-model="visible"
    :title="notice?.mode === 'reset' ? '密码已重置 · 账号通知凭证' : '账号已开通 · 开户通知凭证'"
    width="min(520px, 94vw)"
    destroy-on-close
  >
    <div v-if="notice" class="ucn-body">
      <div class="ucn-banner">
        <el-icon class="ucn-banner-icon"><CircleCheckFilled /></el-icon>
        <div>
          <div class="ucn-banner-title">
            {{ notice.mode === 'reset' ? `已重置「${notice.username}」的登录密码` : `已创建用户「${notice.username}」` }}
          </div>
          <div class="ucn-banner-sub">临时密码仅在此窗口展示一次，请复制并安全发送给使用人。</div>
        </div>
      </div>

      <div class="ucn-card" aria-label="开户通知单预览">
        <div class="ucn-row">
          <span class="ucn-label">登录地址</span>
          <span class="ucn-val ucn-mono">{{ loginUrl }}</span>
        </div>
        <div class="ucn-row">
          <span class="ucn-label">登录账号</span>
          <span class="ucn-val">
            <strong class="ucn-mono">{{ notice.username }}</strong>
            <span v-if="notice.realName" class="ucn-muted">（{{ notice.realName }}）</span>
          </span>
        </div>
        <div class="ucn-row">
          <span class="ucn-label">{{ notice.mode === 'reset' ? '新密码' : '初始密码' }}</span>
          <div class="ucn-pwd-line">
            <code class="ucn-pwd">{{ showPassword ? notice.password : '••••••••••••' }}</code>
            <el-button link size="small" @click="showPassword = !showPassword">
              {{ showPassword ? '隐藏' : '显示' }}
            </el-button>
            <el-button link type="primary" size="small" @click="copyText(notice.password, '已复制密码')">
              仅复制密码
            </el-button>
          </div>
        </div>
        <div v-if="notice.departmentName" class="ucn-row">
          <span class="ucn-label">所属部门</span>
          <span class="ucn-val">{{ notice.departmentName }}</span>
        </div>
        <div v-if="notice.roleNames?.length" class="ucn-row">
          <span class="ucn-label">已配角色</span>
          <span class="ucn-val">{{ notice.roleNames.join('、') }}</span>
        </div>
        <div class="ucn-tip">
          安全提示：请首次登录后及时修改密码{{ mfaHint }}。
        </div>
      </div>
    </div>

    <template #footer>
      <div class="ucn-footer">
        <el-button @click="visible = false">关闭</el-button>
        <el-button class="ug-black-btn" :icon="CopyDocument" @click="copyFullNotice">
          一键复制通知单
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleCheckFilled, CopyDocument } from '@element-plus/icons-vue'

export interface CredentialNoticePayload {
  mode: 'create' | 'reset'
  username: string
  realName?: string
  password: string
  departmentName?: string
  roleNames?: string[]
  mfaPolicyEnabled?: boolean
  mfaPolicyEnforced?: boolean
}

const visible = defineModel<boolean>({ required: true })
const props = defineProps<{ notice: CredentialNoticePayload | null }>()

const showPassword = ref(true)

watch(visible, open => {
  if (open) showPassword.value = true
})

const loginUrl = computed(() => {
  if (typeof window === 'undefined') return '/login'
  return `${window.location.origin}/login`
})

const mfaHint = computed(() => {
  if (props.notice?.mfaPolicyEnforced) return '，并按页面引导完成两步验证（MFA）绑定'
  if (props.notice?.mfaPolicyEnabled) return '，建议在个人中心开启两步验证（MFA）'
  return ''
})

const formattedText = computed(() => {
  const n = props.notice
  if (!n) return ''
  const lines = [
    n.mode === 'reset' ? '【OpsCenter 登录密码重置通知】' : '【OpsCenter 平台账号开通通知】',
    `登录地址：${loginUrl.value}`,
    `登录账号：${n.username}${n.realName ? `（${n.realName}）` : ''}`,
    `${n.mode === 'reset' ? '临时密码' : '初始密码'}：${n.password}`,
  ]
  if (n.departmentName) lines.push(`所属部门：${n.departmentName}`)
  if (n.roleNames?.length) lines.push(`分配角色：${n.roleNames.join('、')}`)
  lines.push(`安全提示：请登录后及时修改密码${mfaHint.value}。`)
  return lines.join('\n')
})

async function copyText(text: string, successMsg: string) {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    ElMessage.success(successMsg)
  } catch {
    ElMessage.warning('当前浏览器环境限制自动复制，请手动选中文本复制')
  }
}

function copyFullNotice() {
  if (!formattedText.value) return
  void copyText(formattedText.value, '已复制完整账号通知单')
}
</script>

<style scoped>
.ucn-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.ucn-banner {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border-radius: 8px;
  background: #ecfdf5;
  border: 1px solid #a7f3d0;
}

.ucn-banner-icon {
  font-size: 20px;
  color: #059669;
  margin-top: 1px;
  flex-shrink: 0;
}

.ucn-banner-title {
  font-size: 14px;
  font-weight: 600;
  color: #065f46;
}

.ucn-banner-sub {
  margin-top: 2px;
  font-size: 12px;
  color: #047857;
}

.ucn-card {
  padding: 14px 16px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.ucn-row {
  display: flex;
  align-items: baseline;
  gap: 12px;
  font-size: 13px;
}

.ucn-label {
  width: 64px;
  flex-shrink: 0;
  color: #64748b;
}

.ucn-val {
  flex: 1;
  min-width: 0;
  color: #0f172a;
  word-break: break-all;
}

.ucn-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.ucn-muted {
  color: #64748b;
}

.ucn-pwd-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.ucn-pwd {
  padding: 2px 8px;
  border-radius: 5px;
  background: #fff;
  border: 1px solid #cbd5e1;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13.5px;
  font-weight: 600;
  color: #0f172a;
}

.ucn-tip {
  margin-top: 4px;
  padding-top: 10px;
  border-top: 1px dashed #cbd5e1;
  font-size: 12px;
  color: #475569;
  line-height: 1.5;
}

.ucn-footer {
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
