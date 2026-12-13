<template>
  <main class="custom-resources k8s-page-flow">
    <KubernetesPageHeader
      title="扩展资源 (CRD)"
      description="按生态分组浏览集群扩展 API 资源、查看控制器条件、事件与脱敏 YAML。"
      :icon="Connection"
    />
    <section class="surface">
      <CustomResourcesPanel />
    </section>
  </main>
</template>

<script setup lang="ts">
import { Connection } from '@element-plus/icons-vue'
import KubernetesPageHeader from './components/KubernetesPageHeader.vue'
import CustomResourcesPanel from './components/CustomResourcesPanel.vue'
</script>

<style scoped>
.custom-resources {
  color: var(--k8s-text-primary);
}
.surface {
  padding: 20px 24px;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
}
@media (max-width: 650px) {
  .surface {
    padding: 14px;
  }
}
</style>
