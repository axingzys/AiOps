<template>
  <main class="setup-page">
    <el-card class="setup-card" shadow="never">
      <h1>绑定两步验证</h1>
      <template v-if="completed">
        <p>请保存备用码。验证码应用不可用时，每个备用码可使用一次。</p>
        <ul class="backup-codes">
          <li v-for="backupCode in completed.backupCodes" :key="backupCode"><code>{{ backupCode }}</code></li>
        </ul>
        <el-button type="primary" @click="finish">我已保存，进入系统</el-button>
      </template>
      <template v-else>
        <p>用验证器应用扫描二维码，再输入 6 位验证码。</p>
        <el-alert v-if="errorMessage" :title="errorMessage" type="error" :closable="false" />
        <form v-if="enrollment" class="setup-form" @submit.prevent="verify">
          <img :src="enrollment.qrCodeUrl" alt="两步验证二维码" width="180" height="180" />
          <p>手动输入密钥 <code class="manual-code">{{ enrollment.manualCode }}</code></p>
          <label for="setup-code">验证码</label>
          <el-input
            id="setup-code"
            v-model="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            maxlength="6"
          />
          <el-button type="primary" native-type="submit" :loading="verifying" :disabled="!/^\d{6}$/.test(code)">
            确认绑定
          </el-button>
        </form>
        <p v-else-if="loading" role="status">正在生成二维码</p>
        <el-button text @click="goToLogin">返回登录</el-button>
      </template>
    </el-card>
  </main>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { completeForcedMFASetup, startForcedMFASetup, type MFASetupResponse } from '@/api/mfa'
import { useUserStore } from '@/stores/user'

const route = useRoute()
const router = useRouter()
const userStore = useUserStore()
const setupToken = sessionStorage.getItem('mfaSetupToken')
const enrollment = ref<MFASetupResponse>()
const completed = ref<Awaited<ReturnType<typeof completeForcedMFASetup>>>()
const code = ref('')
const loading = ref(false)
const verifying = ref(false)
const errorMessage = ref('')

const goToLogin = () => {
  sessionStorage.removeItem('mfaSetupToken')
  void router.replace({ path: '/login', query: { redirect: route.query.redirect } })
}

onMounted(async () => {
  if (!setupToken) {
    goToLogin()
    return
  }
  loading.value = true
  try {
    enrollment.value = await startForcedMFASetup(setupToken)
  } catch (error) {
    errorMessage.value = (error as Error).message || '绑定已失效，请重新登录'
  } finally {
    loading.value = false
  }
})

const verify = async () => {
  if (!setupToken || !enrollment.value || !/^\d{6}$/.test(code.value) || verifying.value) return
  verifying.value = true
  errorMessage.value = ''
  try {
    completed.value = await completeForcedMFASetup(setupToken, enrollment.value.enrollmentId, code.value)
    sessionStorage.removeItem('mfaSetupToken')
    enrollment.value = undefined
  } catch (error) {
    errorMessage.value = (error as Error).message || '验证码校验失败'
    code.value = ''
  } finally {
    verifying.value = false
  }
}

const finish = async () => {
  if (!completed.value) return
  userStore.setToken(completed.value.token)
  userStore.setUserInfo(completed.value.user)
  completed.value = undefined
  const { updateMFACache } = await import('@/router')
  updateMFACache(true, true)
  const redirect = route.query.redirect
  const destination = typeof redirect === 'string' && /^\/(?![\\/])/.test(redirect) ? redirect : '/'
  await router.replace(destination)
}
</script>

<style scoped>
.setup-page {
  min-height: 100vh;
  display: grid;
  place-items: center;
  padding: 24px;
  background: var(--el-fill-color-light);
}

.setup-card {
  width: min(100%, 450px);
}

.setup-card h1 {
  margin: 0 0 12px;
  font-size: 24px;
}

.setup-form {
  display: grid;
  gap: 12px;
  margin: 16px 0;
}

.setup-form img {
  justify-self: center;
}

.manual-code {
  overflow-wrap: anywhere;
}

.backup-codes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  padding: 0;
  list-style: none;
}
</style>
