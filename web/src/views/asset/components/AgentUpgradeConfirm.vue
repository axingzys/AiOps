<template>
  <div class="upgrade-confirmation">
    <dl>
      <div><dt>目标版本</dt><dd>{{ version || '服务端当前版本' }}</dd></div>
      <div><dt>升级范围</dt><dd>{{ scope }}，共 {{ targets.length }} 台</dd></div>
    </dl>
    <div class="target-list-label">本次升级主机</div>
    <ul aria-label="本次升级主机" tabindex="0">
      <li v-for="target in targets" :key="target.id"><span>{{ target.name }}</span><span class="target-id">主机 #{{ target.id }}</span></li>
    </ul>
    <p>提交后逐台检查心跳、SSH / WinRM 管理通道与 OpsHub 回连。预检通过后才会升级，不满足条件的主机会跳过。</p>
  </div>
</template>

<script setup lang="ts">
defineProps<{ version: string; scope: string; targets: { id: number; name: string }[] }>()
</script>

<style scoped>
.upgrade-confirmation { color: var(--el-text-color-primary); font-size: 14px; line-height: 1.6; }
dl { margin: 0 0 14px; }
dl > div { display: grid; grid-template-columns: 70px minmax(0, 1fr); gap: 10px; margin: 8px 0; }
dt, .target-id { color: var(--el-text-color-regular); }
dd { margin: 0; overflow-wrap: anywhere; }
.target-list-label { font-weight: 600; margin-bottom: 6px; }
ul { list-style: none; margin: 0; padding: 0 10px; max-height: 180px; overflow-y: auto; border: 1px solid var(--el-border-color-light); border-radius: 6px; }
ul:focus-visible { outline: 2px solid var(--el-color-primary-dark-2); outline-offset: 2px; }
li { display: flex; justify-content: space-between; gap: 12px; padding: 8px 0; overflow-wrap: anywhere; }
li + li { border-top: 1px solid var(--el-border-color-lighter); }
.target-id { flex-shrink: 0; font-size: 12px; }
p { margin: 14px 0 0; color: var(--el-text-color-regular); }
</style>
