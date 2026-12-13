export const kubernetesFeatureFlags = {
  monitoring: {
    metricsApi: {
      enabled: true
    }
  }
}

export function isKubernetesMetricsApiMonitoringEnabled() {
  return kubernetesFeatureFlags.monitoring.metricsApi.enabled
}
