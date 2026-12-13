import { fileURLToPath, URL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  test: {
    environment: 'happy-dom',
    setupFiles: ['./e2e/support/unit-setup.ts'],
    include: ['src/**/*.test.ts'],
    clearMocks: true,
    restoreMocks: true,
    unstubEnvs: true,
    unstubGlobals: true,
    coverage: {
      provider: 'v8',
      reportsDirectory: './node_modules/.cache/opshub-coverage',
      reporter: ['text', 'json-summary', 'html'],
      include: [
        'src/views/kubernetes/logging-workbench/loggingWorkbenchModel.ts',
        'src/views/kubernetes/network-components/networkRouteState.ts',
        'src/views/kubernetes/network-components/trafficGovernanceModel.ts',
      ],
      exclude: ['**/*.test.ts', '**/*.d.ts', '**/index.ts'],
      thresholds: {
        branches: 90,
        functions: 90,
        lines: 90,
        statements: 90,
        'src/views/kubernetes/{logging-workbench/loggingWorkbenchModel.ts,network-components/{networkRouteState,trafficGovernanceModel}.ts}': {
          branches: 90,
          functions: 90,
          lines: 90,
          statements: 90,
        },
      },
    },
  },
})
