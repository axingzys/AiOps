<template>
  <div class="kubernetes-container">
    <router-view />
  </div>
</template>

<script setup lang="ts">
// Kubernetes 插件的布局容器组件
</script>

<style scoped>
.kubernetes-container {
  height: 100%;
  --k8s-text-primary: #111827;
  --k8s-text-regular: #303133;
  --k8s-text-secondary: #606266;
  --k8s-text-muted: #909399;
  --k8s-surface: #ffffff;
  --k8s-surface-muted: #f5f7fa;
  --k8s-surface-soft: #fafbfc;
  --k8s-border: #dcdfe6;
  --k8s-border-soft: #e4e7ed;
  --k8s-shadow-soft: 0 2px 12px rgba(0, 0, 0, 0.04);
  --k8s-shadow-hover: 0 4px 20px rgba(0, 0, 0, 0.08);
  --k8s-focus-shadow: 0 2px 12px rgba(17, 24, 39, 0.14);
  --k8s-action: #000000;
  --k8s-action-hover: #333333;
  --k8s-page-gap: 12px;
  --k8s-page-padding: 20px;
  --k8s-page-radius: 8px;
  --k8s-page-title-size: 20px;
  --k8s-page-caption-size: 13px;
  --k8s-page-control-size: 14px;
}

.kubernetes-container :deep(.k8s-page-flow) {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-content: start;
  gap: var(--k8s-page-gap);
  min-width: 0;
}

.kubernetes-container :deep(.k8s-page-flow > .k8s-layout-section) {
  margin-bottom: 0;
}

.kubernetes-container :deep(.k8s-page-toolbar) {
  min-width: 0;
  flex-wrap: wrap;
  gap: var(--k8s-page-gap);
  padding: 12px var(--k8s-page-padding);
  font-size: var(--k8s-page-control-size);
}

.kubernetes-container :deep(.k8s-layout-section :is(.el-button, .el-input__inner, .el-select)),
.kubernetes-container :deep(.k8s-page-toolbar :is(.el-button, .el-input__inner, .el-select)) {
  font-family: inherit;
}

@media (max-width: 680px) {
  .kubernetes-container { --k8s-page-padding: 14px; }
}

.kubernetes-container :deep(.page-header),
.kubernetes-container :deep(.stat-card),
.kubernetes-container :deep(.search-bar),
.kubernetes-container :deep(.context-bar),
.kubernetes-container :deep(.workload-types-bar),
.kubernetes-container :deep(.network-types-bar),
.kubernetes-container :deep(.config-types-bar),
.kubernetes-container :deep(.storage-types-bar),
.kubernetes-container :deep(.access-types-bar),
.kubernetes-container :deep(.access-type-tabs),
.kubernetes-container :deep(.selector-bar),
.kubernetes-container :deep(.action-bar),
.kubernetes-container :deep(.result-section),
.kubernetes-container :deep(.progress-card),
.kubernetes-container :deep(.inspection-result),
.kubernetes-container :deep(.inspection-history),
.kubernetes-container :deep(.filter-card),
.kubernetes-container :deep(.table-wrapper),
.kubernetes-container :deep(.content-wrapper),
.kubernetes-container :deep(.audit-content),
.kubernetes-container :deep(.selector-card),
.kubernetes-container :deep(.diagnosis-panel),
.kubernetes-container :deep(.empty-state),
.kubernetes-container :deep(.tabs-container) {
  background: var(--k8s-surface) !important;
  border-color: var(--k8s-border-soft) !important;
  border-radius: 8px !important;
  box-shadow: var(--k8s-shadow-soft) !important;
}

.kubernetes-container :deep(.stat-card:hover) {
  box-shadow: var(--k8s-shadow-hover) !important;
}

.kubernetes-container :deep(.page-title-icon),
.kubernetes-container :deep(.stat-icon),
.kubernetes-container :deep(.cluster-icon),
.kubernetes-container :deep(.namespace-icon),
.kubernetes-container :deep(.namespace-icon-wrapper),
.kubernetes-container :deep(.workload-icon),
.kubernetes-container :deep(.workload-icon-wrapper),
.kubernetes-container :deep(.workload-type-icon-box),
.kubernetes-container :deep(.node-icon-wrapper),
.kubernetes-container :deep(.name-icon-wrapper),
.kubernetes-container :deep(.stat-icon-wrapper),
.kubernetes-container :deep(.resource-icon),
.kubernetes-container :deep(.resource-icon-wrapper),
.kubernetes-container :deep(.metric-icon),
.kubernetes-container :deep(.summary-icon),
.kubernetes-container :deep(.check-icon),
.kubernetes-container :deep(.history-icon),
.kubernetes-container :deep(.role-icon),
.kubernetes-container :deep(.type-icon-wrapper),
.kubernetes-container :deep(.paused-icon-wrapper),
.kubernetes-container :deep(.table-avatar),
.kubernetes-container :deep(.config-type-badge),
.kubernetes-container :deep(.rule-type-badge) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border: 1px solid var(--k8s-border) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.name-cell > .name-icon) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border: 1px solid var(--k8s-border) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.page-title-icon .el-icon),
.kubernetes-container :deep(.stat-icon .el-icon),
.kubernetes-container :deep(.cluster-icon .el-icon),
.kubernetes-container :deep(.namespace-icon .el-icon),
.kubernetes-container :deep(.workload-icon .el-icon),
.kubernetes-container :deep(.workload-type-icon-gold),
.kubernetes-container :deep(.resource-icon .el-icon),
.kubernetes-container :deep(.name-icon),
.kubernetes-container :deep(.type-icon),
.kubernetes-container :deep(.search-icon),
.kubernetes-container :deep(.header-icon-blue),
.kubernetes-container :deep(.version-icon),
.kubernetes-container :deep(.age-icon),
.kubernetes-container :deep(.label-icon),
.kubernetes-container :deep(.taint-icon),
.kubernetes-container :deep(.info-icon),
.kubernetes-container :deep(.section-icon),
.kubernetes-container :deep(.copy-icon),
.kubernetes-container :deep(.golden-text) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.stat-value),
.kubernetes-container :deep(.page-title),
.kubernetes-container :deep(.cluster-name),
.kubernetes-container :deep(.namespace-name),
.kubernetes-container :deep(.workload-name),
.kubernetes-container :deep(.node-name),
.kubernetes-container :deep(.resource-value),
.kubernetes-container :deep(.detail-title),
.kubernetes-container :deep(.section-title),
.kubernetes-container :deep(.panel-title),
.kubernetes-container :deep(.score-value),
.kubernetes-container :deep(.metric-value),
.kubernetes-container :deep(.pod-name),
.kubernetes-container :deep(.pod-count),
.kubernetes-container :deep(.counter-value),
.kubernetes-container :deep(.total-count),
.kubernetes-container :deep(.cycle-count),
.kubernetes-container :deep(.watch-count),
.kubernetes-container :deep(.trace-count) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.page-subtitle),
.kubernetes-container :deep(.stat-label),
.kubernetes-container :deep(.cluster-meta),
.kubernetes-container :deep(.namespace-meta),
.kubernetes-container :deep(.workload-meta),
.kubernetes-container :deep(.node-ip),
.kubernetes-container :deep(.metric-label),
.kubernetes-container :deep(.info-label),
.kubernetes-container :deep(.empty-desc) {
  color: var(--k8s-text-muted) !important;
}

.kubernetes-container :deep(.black-button) {
  background: var(--k8s-action) !important;
  color: #ffffff !important;
  border-color: var(--k8s-action) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.black-button:hover) {
  background: var(--k8s-action-hover) !important;
  border-color: var(--k8s-action-hover) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.attach-btn),
.kubernetes-container :deep(.start-btn),
.kubernetes-container :deep(.add-button) {
  background: var(--k8s-action) !important;
  color: #ffffff !important;
  border-color: var(--k8s-action) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.attach-btn:hover),
.kubernetes-container :deep(.start-btn:hover),
.kubernetes-container :deep(.add-button:hover) {
  background: var(--k8s-action-hover) !important;
  border-color: var(--k8s-action-hover) !important;
  color: #ffffff !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.type-tab),
.kubernetes-container :deep(.access-tab),
.kubernetes-container :deep(.category-tab),
.kubernetes-container :deep(.resource-type-tab) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border: 1px solid var(--k8s-border) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.type-tab:hover),
.kubernetes-container :deep(.access-tab:hover),
.kubernetes-container :deep(.category-tab:hover),
.kubernetes-container :deep(.resource-type-tab:hover) {
  background: var(--k8s-surface-soft) !important;
  border-color: var(--k8s-text-primary) !important;
  transform: none !important;
}

.kubernetes-container :deep(.type-tab.active),
.kubernetes-container :deep(.access-tab.active),
.kubernetes-container :deep(.category-tab.active),
.kubernetes-container :deep(.resource-type-tab.active) {
  background: var(--k8s-surface) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-text-primary) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.type-tab.active .type-icon),
.kubernetes-container :deep(.access-tab.active .el-icon),
.kubernetes-container :deep(.category-tab.active .el-icon),
.kubernetes-container :deep(.resource-type-tab.active .el-icon) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.el-tabs__item.is-active) {
  background: transparent !important;
  color: var(--k8s-text-primary) !important;
  border-color: transparent !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.el-tabs__item:hover) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.el-tabs__active-bar) {
  background: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.el-input__wrapper:hover),
.kubernetes-container :deep(.el-select .el-input__wrapper:hover),
.kubernetes-container :deep(.el-textarea__inner:hover) {
  border-color: var(--k8s-text-primary) !important;
  box-shadow: 0 2px 8px rgba(17, 24, 39, 0.08) !important;
}

.kubernetes-container :deep(.el-input__wrapper.is-focus),
.kubernetes-container :deep(.el-select .el-input__wrapper.is-focus),
.kubernetes-container :deep(.el-textarea__inner:focus) {
  border-color: var(--k8s-text-primary) !important;
  box-shadow: var(--k8s-focus-shadow) !important;
}

.kubernetes-container :deep(.batch-actions-bar) {
  background: var(--k8s-surface) !important;
  border: 1px solid var(--k8s-border) !important;
  box-shadow: var(--k8s-shadow-soft) !important;
}

.kubernetes-container :deep(.batch-actions-left .el-checkbox__inner) {
  border-color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.el-checkbox__inner) {
  border-color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.el-checkbox__input.is-checked .el-checkbox__inner),
.kubernetes-container :deep(.el-checkbox__input.is-indeterminate .el-checkbox__inner),
.kubernetes-container :deep(.batch-actions-left .el-checkbox__input.is-checked .el-checkbox__inner),
.kubernetes-container :deep(.batch-actions-left .el-checkbox__input.is-indeterminate .el-checkbox__inner) {
  background: var(--k8s-text-primary) !important;
  border-color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.label-count),
.kubernetes-container :deep(.node-count),
.kubernetes-container :deep(.event-count),
.kubernetes-container :deep(.item-count),
.kubernetes-container :deep(.counter-count) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border: 1px solid var(--k8s-border) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.selected-count) {
  background: var(--k8s-surface) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-text-primary) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.selected-count::before) {
  background: var(--k8s-text-primary) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.el-table th.el-table__cell) {
  background: var(--k8s-surface-soft) !important;
  color: var(--k8s-text-secondary) !important;
  font-weight: 600 !important;
}

.kubernetes-container :deep(.yaml-dialog .el-dialog__header),
.kubernetes-container :deep(.terminal-dialog .el-dialog__header),
.kubernetes-container :deep(.detail-dialog .el-dialog__header),
.kubernetes-container :deep(.audit-detail-dialog .el-dialog__header),
.kubernetes-container :deep(.el-dialog__header) {
  background: var(--k8s-surface) !important;
  color: var(--k8s-text-primary) !important;
  border-bottom: 1px solid var(--k8s-border-soft) !important;
}

.kubernetes-container :deep(.el-dialog__title) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.play-dialog .el-dialog__body) {
  background: var(--k8s-surface) !important;
}

.kubernetes-container :deep(.code-editor-wrapper),
.kubernetes-container :deep(.code-block-wrapper),
.kubernetes-container :deep(.yaml-editor-wrapper),
.kubernetes-container :deep(.terminal-wrapper),
.kubernetes-container :deep(.logs-wrapper),
.kubernetes-container :deep(.player-wrapper),
.kubernetes-container :deep(.play-info),
.kubernetes-container :deep(.recording-player),
.kubernetes-container :deep(.command-output),
.kubernetes-container :deep(.output-content) {
  background: var(--k8s-surface) !important;
  border: 1px solid var(--k8s-border) !important;
  border-radius: 8px !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.line-numbers),
.kubernetes-container :deep(.code-line-numbers),
.kubernetes-container :deep(.yaml-line-numbers) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-secondary) !important;
  border-right: 1px solid var(--k8s-border-soft) !important;
}

.kubernetes-container :deep(.code-textarea),
.kubernetes-container :deep(.yaml-textarea),
.kubernetes-container :deep(.code-block),
.kubernetes-container :deep(.logs-content),
.kubernetes-container :deep(pre) {
  background: var(--k8s-surface) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-border) !important;
}

.kubernetes-container :deep(.terminal-container) {
  background: var(--k8s-surface) !important;
}

.kubernetes-container :deep(.terminal-loading-overlay) {
  background: rgba(255, 255, 255, 0.92) !important;
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.empty-icon),
.kubernetes-container :deep(.score-card) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-border) !important;
}

.kubernetes-container :deep(.panel-header),
.kubernetes-container :deep(.section-header),
.kubernetes-container :deep(.gc-card),
.kubernetes-container :deep(.memory-card),
.kubernetes-container :deep(.runtime-item),
.kubernetes-container :deep(.label-key-wrapper),
.kubernetes-container :deep(.taint-key-wrapper) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-border) !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.panel-title),
.kubernetes-container :deep(.gc-name),
.kubernetes-container :deep(.gc-label),
.kubernetes-container :deep(.gc-value),
.kubernetes-container :deep(.runtime-name),
.kubernetes-container :deep(.runtime-value),
.kubernetes-container :deep(.memory-type),
.kubernetes-container :deep(.memory-detail strong) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.edit-main .el-button--primary),
.kubernetes-container :deep(.edit-sidebar .el-button--primary),
.kubernetes-container :deep(.el-button--primary:not(.is-link):not(.is-text)) {
  background: var(--k8s-action) !important;
  border-color: var(--k8s-action) !important;
  color: #ffffff !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.edit-main .el-button--primary:hover),
.kubernetes-container :deep(.edit-sidebar .el-button--primary:hover),
.kubernetes-container :deep(.el-button--primary:not(.is-link):not(.is-text):hover) {
  background: var(--k8s-action-hover) !important;
  border-color: var(--k8s-action-hover) !important;
  color: #ffffff !important;
  box-shadow: none !important;
}

.kubernetes-container :deep(.menu-item:hover),
.kubernetes-container :deep(.el-dropdown-menu__item:hover) {
  color: var(--k8s-text-primary) !important;
  background: var(--k8s-surface-muted) !important;
}

.kubernetes-container :deep(.feature-item .el-icon),
.kubernetes-container :deep(.cluster-icon),
.kubernetes-container :deep(.pod-icon),
.kubernetes-container :deep(.user-icon),
.kubernetes-container :deep(.action-btn:not(.danger)),
.kubernetes-container :deep(.progress-text) {
  color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.progress-spinner) {
  border-top-color: var(--k8s-text-primary) !important;
}

.kubernetes-container :deep(.score-circle) {
  background: var(--k8s-surface-muted) !important;
  color: var(--k8s-text-primary) !important;
  border-color: var(--k8s-border) !important;
}

.kubernetes-container :deep(.el-progress-circle__track) {
  stroke: var(--k8s-border-soft) !important;
}

.kubernetes-container :deep(.el-progress-circle__path) {
  stroke: var(--k8s-text-primary) !important;
}
</style>

<style>
.yaml-dialog .el-dialog__header,
.label-dialog .el-dialog__header,
.taint-dialog .el-dialog__header,
.batch-label-dialog .el-dialog__header,
.batch-taint-dialog .el-dialog__header,
.batch-result-dialog .el-dialog__header,
.terminal-dialog .el-dialog__header,
.logs-dialog .el-dialog__header,
.detail-dialog .el-dialog__header,
.form-dialog .el-dialog__header,
.create-dialog .el-dialog__header,
.cluster-edit-dialog .el-dialog__header,
.workload-edit-dialog .el-dialog__header,
.create-workload-dialog .el-dialog__header,
.service-detail-dialog .el-dialog__header,
.play-dialog .el-dialog__header,
.create-role-dialog .el-dialog__header,
.workload-yaml-dialog .el-dialog__header {
  background: #ffffff !important;
  color: #111827 !important;
  border-bottom: 1px solid #e4e7ed !important;
}

.yaml-dialog .el-dialog__title,
.label-dialog .el-dialog__title,
.taint-dialog .el-dialog__title,
.batch-label-dialog .el-dialog__title,
.batch-taint-dialog .el-dialog__title,
.batch-result-dialog .el-dialog__title,
.terminal-dialog .el-dialog__title,
.logs-dialog .el-dialog__title,
.detail-dialog .el-dialog__title,
.form-dialog .el-dialog__title,
.create-dialog .el-dialog__title,
.cluster-edit-dialog .el-dialog__title,
.workload-edit-dialog .el-dialog__title,
.create-workload-dialog .el-dialog__title,
.service-detail-dialog .el-dialog__title,
.play-dialog .el-dialog__title,
.create-role-dialog .el-dialog__title,
.workload-yaml-dialog .el-dialog__title {
  color: #111827 !important;
}

.yaml-dialog .el-dialog__body,
.logs-dialog .el-dialog__body,
.terminal-dialog .el-dialog__body,
.form-dialog .el-dialog__body,
.create-workload-dialog .el-dialog__body,
.workload-edit-dialog .el-dialog__body,
.workload-yaml-dialog .el-dialog__body {
  background: #ffffff !important;
}

.yaml-dialog .yaml-editor-wrapper,
.yaml-dialog .yaml-textarea,
.logs-dialog .logs-wrapper,
.logs-dialog .logs-content,
.workload-yaml-dialog .yaml-editor,
.workload-yaml-dialog pre {
  background: #ffffff !important;
  color: #111827 !important;
  border-color: #dcdfe6 !important;
}

.yaml-dialog .yaml-line-numbers,
.workload-yaml-dialog .yaml-line-numbers {
  background: #f5f7fa !important;
  color: #606266 !important;
  border-right-color: #e4e7ed !important;
}

.yaml-dialog .el-button--primary,
.label-dialog .el-button--primary,
.taint-dialog .el-button--primary,
.form-dialog .el-button--primary,
.workload-edit-dialog .el-button--primary,
.create-workload-dialog .el-button--primary,
.cluster-edit-dialog .el-button--primary,
.service-detail-dialog .el-button--primary,
.workload-yaml-dialog .el-button--primary {
  background: #000000 !important;
  border-color: #000000 !important;
  color: #ffffff !important;
  box-shadow: none !important;
}

.yaml-dialog .el-tabs__item.is-active,
.form-dialog .el-tabs__item.is-active,
.workload-edit-dialog .el-tabs__item.is-active,
.create-workload-dialog .el-tabs__item.is-active,
.service-detail-dialog .el-tabs__item.is-active,
.workload-yaml-dialog .el-tabs__item.is-active {
  color: #111827 !important;
  background: transparent !important;
}

.yaml-dialog .el-tabs__active-bar,
.form-dialog .el-tabs__active-bar,
.workload-edit-dialog .el-tabs__active-bar,
.create-workload-dialog .el-tabs__active-bar,
.service-detail-dialog .el-tabs__active-bar,
.workload-yaml-dialog .el-tabs__active-bar {
  background: #111827 !important;
}
</style>
