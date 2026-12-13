import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

// https://vite.dev/config/
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const apiBaseURL = env.VITE_API_BASE_URL || 'http://localhost:9876'

  return {
    plugins: [vue()],
    resolve: {
      alias: {
        '@': fileURLToPath(new URL('./src', import.meta.url))
      }
    },
    optimizeDeps: {
      include: ['js-yaml']
    },
    server: {
      port: 5173,
      host: "0.0.0.0",
      proxy: {
        '/api/v1/public/desktop-sessions/': {
          target: apiBaseURL,
          changeOrigin: false,
          ws: true,
        },
        '/api': {
          target: apiBaseURL,
          changeOrigin: true,
          ws: true,  // 启用 WebSocket 代理
          cookieDomainRewrite: '',  // 重写 cookie domain
          cookiePathRewrite: '/'    // 重写 cookie path
        },
        '/oauth2': {
          target: apiBaseURL,
          changeOrigin: true,
          cookieDomainRewrite: '',  // 重写 cookie domain
          cookiePathRewrite: '/'    // 重写 cookie path
        }
      }
    }
  }
})
