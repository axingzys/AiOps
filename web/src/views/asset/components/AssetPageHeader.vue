<template>
  <header class="asset-page-header">
    <div class="asset-page-heading">
      <span class="asset-page-icon" aria-hidden="true"><slot name="icon" /></span>
      <div class="asset-page-heading-text">
        <h2>{{ title }}</h2>
        <p v-if="description">{{ description }}</p>
      </div>
    </div>
    <div v-if="$slots.actions" class="asset-page-actions">
      <slot name="actions" />
    </div>
  </header>
</template>

<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>

<style src="./assetWorkspace.css"></style>
