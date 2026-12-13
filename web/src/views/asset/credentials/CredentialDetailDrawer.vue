<template>
  <el-drawer
    :model-value="modelValue"
    :size="drawerSize"
    append-to-body
    class="credential-detail-drawer"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template #header>
      <div v-if="credential" class="detail-heading">
        <span class="detail-icon" :class="`is-${credential.category}`">
          <el-icon v-if="credential.category === 'host'"><Monitor /></el-icon>
          <el-icon v-else-if="credential.category === 'database'"><Coin /></el-icon>
          <el-icon v-else-if="credential.category === 'middleware'"><Connection /></el-icon>
          <el-icon v-else-if="credential.category === 'platform'"><DataBoard /></el-icon>
          <el-icon v-else><Key /></el-icon>
        </span>
        <div class="detail-heading-copy">
          <div><h2>{{ credential.name }}</h2><el-tag :type="health.tone" effect="plain" size="small">{{ health.label }}</el-tag></div>
          <p>{{ categoryInfo(credential.category).label }} · {{ targetInfo(credential.targetType).label }} · #{{ credential.id }}</p>
        </div>
      </div>
    </template>

    <div v-if="credential" v-loading="loading" class="detail-content">
      <section class="detail-hero">
        <div class="hero-title">
          <div>
            <span>账号标识</span>
            <strong>{{ credentialPrincipal(credential) }}</strong>
          </div>
          <el-tag :type="authMethodInfo(credential.authMethod).tone" effect="light">
            {{ authMethodInfo(credential.authMethod).label }}
          </el-tag>
        </div>
        <div class="hero-metrics">
          <div><span>敏感信息</span><strong>{{ secretStateText(credential) }}</strong></div>
          <div><span>绑定资源</span><strong>{{ credential.totalUsage }} 个</strong></div>
          <div><span>最近校验</span><strong>{{ compactDate(credential.lastVerifiedAt) }}</strong></div>
        </div>
      </section>

      <div class="detail-actions">
        <el-button :loading="testing" @click="emit('test', credential)">
          <el-icon><CircleCheck /></el-icon>完整性校验
        </el-button>
        <el-button @click="emit('rotate', credential)"><el-icon><Refresh /></el-icon>轮换秘密</el-button>
        <el-button type="primary" @click="emit('edit', credential)"><el-icon><Edit /></el-icon>编辑信息</el-button>
      </div>

      <el-tabs v-model="activeTab" class="detail-tabs">
        <el-tab-pane label="概览" name="overview">
          <section class="drawer-card">
            <header><strong>凭据档案</strong><span>不展示任何秘密原文</span></header>
            <dl class="detail-grid">
              <div><dt>分类</dt><dd>{{ categoryInfo(credential.category).label }}</dd></div>
              <div><dt>目标系统</dt><dd>{{ targetInfo(credential.targetType).label }}</dd></div>
              <div><dt>认证方式</dt><dd>{{ authMethodInfo(credential.authMethod).label }}</dd></div>
              <div><dt>兼容协议</dt><dd>{{ credential.protocol?.toUpperCase() || '-' }}</dd></div>
              <div><dt>负责人</dt><dd>{{ credential.owner || '-' }}</dd></div>
              <div><dt>环境</dt><dd>{{ environmentInfo(credential.environment).label || '-' }}</dd></div>
              <div><dt>创建时间</dt><dd>{{ credential.createTime || '-' }}</dd></div>
              <div><dt>更新时间</dt><dd>{{ credential.updateTime || '-' }}</dd></div>
              <div><dt>到期时间</dt><dd :class="{ danger: isCredentialExpired(credential) }">{{ credential.expiresAt || '未设置到期时间' }}</dd></div>
              <div><dt>状态</dt><dd>{{ credential.status === 'disabled' ? '已停用' : '已启用' }}</dd></div>
            </dl>
          </section>

          <section v-if="credentialTags(credential).length" class="drawer-card compact-card">
            <header><strong>标签</strong></header>
            <div class="tag-cloud">
              <el-tag v-for="tag in credentialTags(credential)" :key="tag" size="small" effect="plain">{{ tag }}</el-tag>
            </div>
          </section>

          <section class="drawer-card compact-card">
            <header><strong>用途说明</strong></header>
            <p class="description-text">{{ credential.description || '暂无备注' }}</p>
          </section>

          <el-alert
            type="success"
            :closable="false"
            show-icon
            title="安全边界：详情和编辑接口只返回秘密状态，密码、私钥与口令不会回显到浏览器。"
          />
        </el-tab-pane>

        <el-tab-pane :label="`绑定 ${credential.totalUsage}`" name="bindings">
          <section v-if="credential.bindings.length" class="binding-list">
            <button
              v-for="binding in credential.bindings"
              :key="`${binding.resourceType}-${binding.resourceId}-${binding.purpose}`"
              type="button"
              class="binding-card"
              @click="emit('open-binding', binding)"
            >
              <span class="binding-icon"><el-icon><Link /></el-icon></span>
              <span class="binding-copy">
                <strong>{{ binding.resourceName || `#${binding.resourceId}` }}</strong>
                <small>{{ resourceTypeLabel(binding.resourceType) }} · {{ purposeLabel(binding.purpose) }}</small>
              </span>
              <span class="binding-state">
                <el-tag size="small" :type="binding.status === 'disabled' ? 'info' : 'success'" effect="plain">
                  {{ binding.status === 'disabled' ? '停用' : '使用中' }}
                </el-tag>
                <el-icon><ArrowRight /></el-icon>
              </span>
            </button>
          </section>

          <section v-else-if="credential.totalUsage" class="drawer-card usage-fallback">
            <header><strong>资源引用汇总</strong><span>后端暂未返回逐项绑定</span></header>
            <div class="usage-grid">
              <div v-for="item in usageItems" :key="item.label" :class="{ muted: !item.value }">
                <strong>{{ item.value }}</strong><span>{{ item.label }}</span>
              </div>
            </div>
          </section>

          <el-empty v-else description="尚未绑定任何资源" :image-size="70">
            <template #description><p>该凭据目前未被主机、数据库或中间件引用</p></template>
          </el-empty>
        </el-tab-pane>

        <el-tab-pane label="版本" name="versions">
          <el-timeline v-if="credential.versions.length" class="record-timeline">
            <el-timeline-item
              v-for="(item, index) in credential.versions"
              :key="String(item.id || item.version || index)"
              :timestamp="item.createdAt || '-'"
              :type="index === 0 ? 'primary' : 'info'"
            >
              <div class="timeline-card">
                <strong>秘密版本 {{ item.version || credential.versions.length - index }}</strong>
                <span>{{ item.createdBy || '系统' }} · {{ item.status || (index === 0 ? '当前版本' : '历史版本') }}</span>
                <p v-if="item.remark">{{ item.remark }}</p>
              </div>
            </el-timeline-item>
          </el-timeline>
          <el-empty v-else description="暂无历史版本记录" :image-size="64">
            <template #description>
              <p>当前仅能确认：{{ secretStateText(credential) }} · 最近更新 {{ credential.updateTime || credential.createTime || '-' }}</p>
            </template>
          </el-empty>
          <el-alert type="info" :closable="false" title="轮换秘密后，新版本会在此留档；历史秘密不会返回浏览器。" />
        </el-tab-pane>

        <el-tab-pane label="完整性" name="validations">
          <el-alert
            class="integrity-alert"
            type="info"
            :closable="false"
            show-icon
            title="完整性校验仅检查凭据结构与加密秘密是否可用，不探测目标网络连通性或账号权限。"
          />
          <section class="validation-summary" :class="`is-${health.tone}`">
            <el-icon><CircleCheckFilled v-if="health.tone === 'success'" /><WarningFilled v-else /></el-icon>
            <div><strong>{{ health.label }}</strong><span>最近校验：{{ credential.lastVerifiedAt || '尚未校验' }}</span></div>
            <el-button size="small" :loading="testing" @click="emit('test', credential)">立即校验</el-button>
          </section>
          <div v-if="credential.validations.length" class="record-list">
            <article v-for="(item, index) in credential.validations" :key="String(item.id || index)">
              <span class="record-dot" :class="item.status || 'pending'" />
              <div><strong>{{ item.targetName || '凭据完整性校验' }}</strong><p>{{ item.message || '校验完成' }}</p></div>
              <time>{{ item.createdAt || '-' }}</time>
            </article>
          </div>
          <el-empty v-else description="暂无逐次校验记录" :image-size="64" />
        </el-tab-pane>

        <el-tab-pane label="审计" name="audits">
          <div v-if="auditRows.length" class="record-list audit-list">
            <article v-for="(item, index) in auditRows" :key="String(item.id || index)">
              <span class="record-dot success" />
              <div><strong>{{ item.actionText || item.action || '凭据变更' }}</strong><p>{{ item.detail || item.operator || '系统记录' }}</p></div>
              <time>{{ item.createdAt || '-' }}</time>
            </article>
          </div>
          <el-empty v-else description="暂无审计记录" :image-size="64" />
        </el-tab-pane>
      </el-tabs>
    </div>

    <template #footer>
      <div v-if="credential" class="detail-footer">
        <div>
          <el-icon><Warning /></el-icon>
          <span>{{ credential.totalUsage ? `正在被 ${credential.totalUsage} 个资源引用，需先完成替换才能删除` : '未被引用，可安全删除' }}</span>
        </div>
        <el-button type="danger" plain :disabled="credential.totalUsage > 0" @click="emit('delete', credential)">
          删除凭据
        </el-button>
      </div>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowRight,
  CircleCheck,
  CircleCheckFilled,
  Coin,
  Connection,
  DataBoard,
  Edit,
  Key,
  Link,
  Monitor,
  Refresh,
  Warning,
  WarningFilled
} from '@element-plus/icons-vue'
import type { CredentialBinding, CredentialRecord } from '@/api/credential'
import {
  authMethodInfo,
  categoryInfo,
  credentialHealth,
  credentialPrincipal,
  credentialTags,
  environmentInfo,
  isCredentialExpired,
  purposeLabel,
  resourceTypeLabel,
  secretStateText,
  targetInfo
} from './credentialModel'

const props = withDefaults(defineProps<{
  modelValue: boolean
  credential?: CredentialRecord | null
  loading?: boolean
  testing?: boolean
  initialTab?: string
}>(), {
  credential: null,
  loading: false,
  testing: false,
  initialTab: 'overview'
})

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'edit', value: CredentialRecord): void
  (event: 'rotate', value: CredentialRecord): void
  (event: 'test', value: CredentialRecord): void
  (event: 'delete', value: CredentialRecord): void
  (event: 'open-binding', value: CredentialBinding): void
}>()

const drawerSize = 'min(620px, 96vw)'
const activeTab = ref('overview')
const health = computed(() => props.credential ? credentialHealth(props.credential) : { key: 'pending', label: '待校验', tone: 'info' as const })

const usageItems = computed(() => {
  const summary = props.credential?.usageSummary
  return [
    { label: '主机', value: summary?.hosts || 0 },
    { label: '数据库', value: summary?.databaseInstances || 0 },
    { label: 'Runner', value: summary?.runnerHosts || 0 },
    { label: '配置引用', value: summary?.secretProfiles || 0 }
  ]
})

const auditRows = computed(() => props.credential?.audits || [])

const compactDate = (value: string) => value ? value.replace(/^\d{4}-/, '').slice(0, 11) : '未校验'

watch(
  () => [props.credential?.id, props.initialTab, props.modelValue],
  ([, tab, visible]) => {
    if (visible) activeTab.value = String(tab || 'overview')
  }
)
</script>

<style scoped>
.detail-heading,
.detail-heading-copy > div,
.detail-actions,
.hero-title,
.hero-metrics,
.binding-state,
.detail-footer,
.detail-footer > div,
.validation-summary,
.version-current {
  display: flex;
  align-items: center;
}

.detail-heading {
  min-width: 0;
  gap: 12px;
}

.detail-icon {
  display: flex;
  width: 42px;
  height: 42px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 11px;
  color: #2563eb;
  background: #dbeafe;
  font-size: 20px;
}

.detail-icon.is-database { color: #059669; background: #d1fae5; }
.detail-icon.is-middleware { color: #d97706; background: #fef3c7; }
.detail-icon.is-platform { color: #7c3aed; background: #ede9fe; }
.detail-icon.is-legacy { color: #64748b; background: #f1f5f9; }

.detail-heading-copy {
  min-width: 0;
}

.detail-heading-copy > div {
  gap: 8px;
}

.detail-heading h2,
.detail-heading p {
  margin: 0;
}

.detail-heading h2 {
  max-width: 370px;
  overflow: hidden;
  color: #0f172a;
  font-size: 18px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.detail-heading p {
  margin-top: 4px;
  color: #64748b;
  font-size: 12px;
}

.detail-content {
  display: flex;
  min-height: 100%;
  flex-direction: column;
}

.detail-hero {
  padding: 16px;
  border: 1px solid #dbeafe;
  border-radius: 12px;
  background: linear-gradient(135deg, #eff6ff 0%, #f8fafc 75%);
}

.hero-title {
  justify-content: space-between;
  gap: 12px;
}

.hero-title > div span,
.hero-title > div strong {
  display: block;
}

.hero-title > div span,
.hero-metrics span {
  color: #64748b;
  font-size: 12px;
}

.hero-title > div strong {
  margin-top: 3px;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 16px;
}

.hero-metrics {
  display: grid;
  grid-template-columns: 1.2fr 0.7fr 1fr;
  gap: 10px;
  margin-top: 14px;
  padding-top: 13px;
  border-top: 1px solid rgba(147, 197, 253, 0.42);
}

.hero-metrics div {
  min-width: 0;
}

.hero-metrics span,
.hero-metrics strong {
  display: block;
}

.hero-metrics strong {
  margin-top: 4px;
  overflow: hidden;
  color: #1e293b;
  font-size: 13px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.detail-actions {
  justify-content: flex-end;
  gap: 8px;
  margin: 12px 0 2px;
}

.integrity-alert {
  margin-bottom: 12px;
}

.detail-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.detail-tabs {
  flex: 1;
}

.detail-tabs :deep(.el-tabs__header) {
  margin: 0 0 14px;
}

.detail-tabs :deep(.el-tabs__item) {
  height: 42px;
  padding: 0 13px;
  font-size: 12px;
}

.drawer-card {
  margin-bottom: 12px;
  padding: 15px;
  border: 1px solid #e2e8f0;
  border-radius: 11px;
  background: #fff;
}

.drawer-card header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 13px;
}

.drawer-card header strong {
  color: #1e293b;
  font-size: 13px;
}

.drawer-card header span {
  color: #94a3b8;
  font-size: 11px;
}

.compact-card header {
  margin-bottom: 10px;
}

.detail-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1px;
  margin: 0;
  overflow: hidden;
  border: 1px solid #eef2f7;
  border-radius: 8px;
  background: #eef2f7;
}

.detail-grid > div {
  min-width: 0;
  padding: 9px 10px;
  background: #f8fafc;
}

.detail-grid dt {
  color: #94a3b8;
  font-size: 12px;
}

.detail-grid dd {
  margin: 4px 0 0;
  overflow-wrap: anywhere;
  color: #334155;
  font-size: 13px;
  font-weight: 600;
}

.detail-grid dd.danger {
  color: #dc2626;
}

.tag-cloud {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.description-text {
  margin: 0;
  color: #64748b;
  font-size: 12px;
  line-height: 1.65;
  white-space: pre-wrap;
}

.binding-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.binding-card {
  display: grid;
  grid-template-columns: 36px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 11px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  color: #334155;
  background: #fff;
  text-align: left;
  cursor: pointer;
}

.binding-card:hover {
  border-color: #93c5fd;
  background: #f8fbff;
}

.binding-icon {
  display: flex;
  width: 36px;
  height: 36px;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  color: #2563eb;
  background: #eff6ff;
}

.binding-copy strong,
.binding-copy small {
  display: block;
}

.binding-copy strong {
  overflow: hidden;
  color: #1e293b;
  font-size: 13px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.binding-copy small {
  margin-top: 4px;
  color: #94a3b8;
  font-size: 11px;
}

.binding-state {
  gap: 7px;
  color: #94a3b8;
}

.usage-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}

.usage-grid > div {
  padding: 10px;
  border-radius: 8px;
  background: #f8fafc;
  text-align: center;
}

.usage-grid > div.muted {
  opacity: 0.45;
}

.usage-grid strong,
.usage-grid span {
  display: block;
}

.usage-grid strong {
  color: #0f172a;
  font-size: 18px;
}

.usage-grid span {
  margin-top: 3px;
  color: #64748b;
  font-size: 11px;
}

.version-current {
  gap: 12px;
}

.version-badge {
  display: inline-flex;
  width: 42px;
  height: 42px;
  flex: 0 0 auto;
  align-items: center;
  justify-content: center;
  border-radius: 50%;
  color: #1d4ed8;
  background: #dbeafe;
  font-size: 13px;
  font-weight: 800;
}

.version-current strong,
.version-current p {
  display: block;
  margin: 0;
}

.version-current strong { color: #1e293b; font-size: 13px; }
.version-current p { margin-top: 5px; color: #64748b; font-size: 11px; }

.record-timeline {
  padding: 8px 6px 0;
}

.timeline-card {
  padding: 11px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 9px;
  background: #fff;
}

.timeline-card strong,
.timeline-card span {
  display: block;
}

.timeline-card strong { color: #1e293b; font-size: 13px; }
.timeline-card span,
.timeline-card p { margin: 4px 0 0; color: #64748b; font-size: 11px; }

.validation-summary {
  gap: 11px;
  margin-bottom: 12px;
  padding: 13px;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  color: #64748b;
  background: #f8fafc;
}

.validation-summary.is-success { color: #15803d; border-color: #bbf7d0; background: #f0fdf4; }
.validation-summary.is-warning { color: #b45309; border-color: #fde68a; background: #fffbeb; }
.validation-summary.is-danger { color: #b91c1c; border-color: #fecaca; background: #fef2f2; }

.validation-summary > .el-icon {
  flex: 0 0 auto;
  font-size: 21px;
}

.validation-summary > div {
  min-width: 0;
  flex: 1;
}

.validation-summary strong,
.validation-summary span {
  display: block;
}

.validation-summary strong { font-size: 13px; }
.validation-summary span { margin-top: 3px; color: #64748b; font-size: 11px; }

.record-list {
  overflow: hidden;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  background: #fff;
}

.record-list article {
  display: grid;
  grid-template-columns: 8px minmax(0, 1fr) auto;
  align-items: start;
  gap: 10px;
  padding: 11px 12px;
  border-bottom: 1px solid #eef2f7;
}

.record-list article:last-child { border-bottom: 0; }
.record-list strong { color: #1e293b; font-size: 13px; }
.record-list p { margin: 3px 0 0; color: #64748b; font-size: 12px; }
.record-list time { color: #94a3b8; font-size: 11px; white-space: nowrap; }

.record-dot {
  width: 7px;
  height: 7px;
  margin-top: 4px;
  border-radius: 50%;
  background: #94a3b8;
}

.record-dot.success,
.record-dot.passed { background: #22c55e; }
.record-dot.failed,
.record-dot.error { background: #ef4444; }

.detail-footer {
  justify-content: space-between;
  gap: 14px;
}

.detail-footer > div {
  min-width: 0;
  gap: 6px;
  color: #64748b;
  font-size: 11px;
}

.detail-footer > div span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 640px) {
  .hero-metrics,
  .detail-grid,
  .usage-grid {
    grid-template-columns: 1fr;
  }

  .detail-actions {
    justify-content: flex-start;
    overflow-x: auto;
  }

  .detail-footer > div {
    display: none;
  }

  .detail-footer {
    justify-content: flex-end;
  }
}
</style>
