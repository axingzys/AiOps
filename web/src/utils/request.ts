import axios from 'axios'
import type { AxiosRequestConfig } from 'axios'
import { ElMessage } from 'element-plus'

type OpsHubRequestConfig<D = any> = AxiosRequestConfig<D> & {
  skipErrorMessage?: boolean
}

type ApiRequestInstance = {
  <T = any>(config: OpsHubRequestConfig): Promise<T>
  request<T = any>(config: OpsHubRequestConfig): Promise<T>
  get<T = any, R = T>(url: string, config?: OpsHubRequestConfig): Promise<R>
  delete<T = any, R = T>(url: string, config?: OpsHubRequestConfig): Promise<R>
  head<T = any, R = T>(url: string, config?: OpsHubRequestConfig): Promise<R>
  options<T = any, R = T>(url: string, config?: OpsHubRequestConfig): Promise<R>
  post<T = any, R = T, D = any>(url: string, data?: D, config?: OpsHubRequestConfig<D>): Promise<R>
  put<T = any, R = T, D = any>(url: string, data?: D, config?: OpsHubRequestConfig<D>): Promise<R>
  patch<T = any, R = T, D = any>(url: string, data?: D, config?: OpsHubRequestConfig<D>): Promise<R>
}

const service = axios.create({
  baseURL: '/',
  timeout: 60000, // 60秒超时
  withCredentials: true // 携带cookie（用于MFA信任设备等）
})

// Both the shared client and older resource pages using axios directly must
// refresh their UI permissions after the server rejects an operation.
function notifyKubernetesDenied(config?: AxiosRequestConfig) {
  const url = config?.url || ''
  if (!url.includes('/plugins/kubernetes/') || /\/clusters\/\d+\/access(?:\?|$)/.test(url)) return
  let clusterId = Number(url.match(/\/clusters\/(\d+)/)?.[1] || config?.params?.clusterId)
  if (!clusterId && config?.data) {
    try {
      const data = typeof config.data === 'string' ? JSON.parse(config.data) : config.data
      clusterId = Number(data?.clusterId)
    } catch { /* A non-JSON request has no scope metadata. */ }
  }
  window.dispatchEvent(new CustomEvent('kubernetes-access-denied', { detail: { clusterId: clusterId || undefined } }))
}

for (const client of [service, axios]) {
  client.interceptors.response.use(response => {
    if (response.status === 403 || response.data?.code === 403) notifyAccessDenied(response.config)
    return response
  }, error => {
    if (error.response?.status === 403 || error.response?.data?.code === 403) notifyAccessDenied(error.config)
    return Promise.reject(error)
  })
}

function notifyAccessDenied(config?: AxiosRequestConfig) {
  notifyKubernetesDenied(config)
  if (!config?.url?.includes('/permissions/current')) window.dispatchEvent(new Event('permissions-denied'))
}

// Token过期跳转标志，防止重复跳转
let isRedirecting = false

// 请求拦截器
service.interceptors.request.use(
  (config) => {
    const token = localStorage.getItem('token')
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    return config
  },
  (error) => {
    return Promise.reject(error)
  }
)

// 响应拦截器
service.interceptors.response.use(
  (response) => {
    // blob类型响应直接返回
    if (response.config.responseType === 'blob') {
      if ((response.config as any).rawResponse) {
        return response
      }
      return response.data
    }

    // text类型响应直接返回（用于.cast文件等）
    if (response.config.responseType === 'text') {
      return response.data
    }

    const res = response.data
    // 检查业务状态码
    if (res.code !== 0 && res.code !== 200) {
      const url = response.config.url || ''
      const skipErrorMessage = (response.config as OpsHubRequestConfig).skipErrorMessage

      // 检查是否是Token过期错误（排除MFA相关接口，MFA token错误不应触发登出）
      if (res.message && !url.includes('/auth/mfa') && (
        res.message.includes('Token无效') ||
        res.message.includes('Token已过期') ||
        res.message.includes('token无效') ||
        res.message.includes('token已过期') ||
        res.message.includes('未登录') ||
        res.message.includes('登录已过期')
      )) {
        // 避免重复跳转
        if (!isRedirecting) {
          isRedirecting = true
          ElMessage.error('登录已过期，请重新登录')
          localStorage.removeItem('token')
          localStorage.removeItem('mfa_setup_required')
          window.dispatchEvent(new Event('session-expired'))
          // 延迟跳转，让用户看到提示
          setTimeout(() => {
            window.location.href = '/login'
          }, 1000)
        }
        return Promise.reject({
          code: res.code,
          message: res.message || '请求失败',
          response: response
        })
      }

      // 只在非登录接口的情况下自动显示错误消息
      // 登录接口和验证码接口的错误由调用方处理,避免重复提示
      if (!skipErrorMessage && !url.includes('/login') && !url.includes('/captcha') && !url.includes('/auth/mfa')) {
        ElMessage.error(res.message || '请求失败')
      }
      // 返回完整的响应对象，让调用方可以访问code和message
      return Promise.reject({
        code: res.code,
        message: res.message || '请求失败',
        response: response
      })
    }
    // 返回实际数据 (res.data)
    return res.data
  },
  (error) => {
    const status = error.response?.status
    const url = error.config?.url || ''
    const skipErrorMessage = (error.config as OpsHubRequestConfig | undefined)?.skipErrorMessage

    // 401 - 未登录，跳转到登录页（排除登录和MFA相关接口）
    if (status === 401) {
      // 只在非登录、非MFA请求时自动跳转到登录页
      if (!url.includes('/login') && !url.includes('/auth/mfa') && !isRedirecting) {
        isRedirecting = true
        ElMessage.error('登录已过期，请重新登录')
        localStorage.removeItem('token')
        window.dispatchEvent(new Event('session-expired'))
        setTimeout(() => {
          window.location.href = '/login'
        }, 1000)
      } else if (url.includes('/login')) {
        // 登录接口的401错误,返回错误信息给调用方处理
        const errorMsg = error.response?.data?.message || '用户名或密码错误'
        return Promise.reject(new Error(errorMsg))
      }
      return Promise.reject(error)
    }

    // 403 - 权限不足，只显示错误消息，不跳转
    if (status === 403) {
      const errorMsg = error.response?.data?.message || '权限不足'
      if (!skipErrorMessage) {
        ElMessage.error({
          message: errorMsg,
          duration: 5000,
          showClose: true
        })
      }
      return Promise.reject(error)
    }

    // 其他错误 - 只对非登录接口显示错误消息
    if (!skipErrorMessage && !url.includes('/login')) {
      const errorMsg = error.response?.data?.message || error.message || '网络错误'
      ElMessage.error(errorMsg)
    }
    return Promise.reject(error)
  }
)

const request = service as unknown as ApiRequestInstance

export default request
