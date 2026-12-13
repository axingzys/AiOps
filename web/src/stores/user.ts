import { defineStore } from 'pinia'
import { login, register, getProfile } from '@/api/auth'
import type { LoginParams, RegisterParams } from '@/api/auth'
import { useInvestigationWorkspace } from './investigationWorkspace'
import { usePermissionStore } from './permission'

interface UserState {
  token: string
  userInfo: any
  avatarTimestamp: number
}

export const useUserStore = defineStore('user', {
  state: (): UserState => ({
    token: localStorage.getItem('token') || '',
    userInfo: null,
    avatarTimestamp: Date.now()
  }),

  getters: {
    isLogin: (state) => !!state.token
  },

  actions: {
    // 登录
    async login(params: LoginParams) {
      const res = await login(params)
      // 仅在获取到有效token时才更新store（MFA验证时token为空）
      if (res.token) {
        this.setToken(res.token)
        this.userInfo = res.user
      }
      return res
    },

    // 注册
    async register(params: RegisterParams) {
      const res = await register(params)
      return res
    },

    // 获取用户信息
    async getProfile() {
      const res = await getProfile()
      this.userInfo = res
      // 更新时间戳，确保头像等资源能刷新
      this.avatarTimestamp = Date.now()
      return res
    },

    // 退出登录
    logout() {
      useInvestigationWorkspace().clear()
      usePermissionStore().reset()
      this.token = ''
      this.userInfo = null
      localStorage.removeItem('token')
      localStorage.removeItem('mfa_setup_required')
      sessionStorage.removeItem('mfaToken')
      sessionStorage.removeItem('mfaSetupToken')
      void fetch('/api/v1/public/logout', { method: 'POST', keepalive: true }).catch(() => {})
    },

    // 更新头像
    updateAvatar(avatarUrl: string) {
      if (this.userInfo) {
        // 创建新对象以触发响应式更新
        this.userInfo = {
          ...this.userInfo,
          avatar: avatarUrl
        }
        this.avatarTimestamp = Date.now()
      }
    },

    // 设置Token
    setToken(token: string) {
      if (this.token !== token) usePermissionStore().reset()
      this.token = token
      localStorage.setItem('token', token)
    },

    // 设置用户信息
    setUserInfo(userInfo: any) {
      this.userInfo = userInfo
      this.avatarTimestamp = Date.now()
    }
  }
})
