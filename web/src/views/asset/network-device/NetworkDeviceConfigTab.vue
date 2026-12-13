<template>
  <div class="nd-config-tab">
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="nd-config-alert" />

    <section class="asset-table-panel nd-compliance-panel" aria-label="配置合规与运行状态">
      <header class="nd-panel-head">
        <div class="nd-panel-title">
          <h3>配置保存与运行合规</h3>
          <span v-if="configuration?.lastReadAt" class="nd-muted">
            配置读取于 {{ displayTime(configuration.lastReadAt) }}
          </span>
        </div>
        <div class="nd-panel-actions">
          <el-button :icon="Refresh" :loading="loading" @click="loadConfiguration">读取设备配置</el-button>
          <el-button class="asset-primary-action" :disabled="!canPreview" @click="openPreview">
            预检端口映射
          </el-button>
        </div>
      </header>

      <dl class="nd-compliance-grid">
        <div>
          <dt>运行/启动配置一致性</dt>
          <dd>
            <el-tag v-if="inspection?.configStatus?.consistent === true" type="success" size="small" effect="plain">
              已保存且一致
            </el-tag>
            <el-tag v-else-if="inspection?.configStatus?.consistent === false" type="warning" size="small" effect="plain">
              存在未保存变更
            </el-tag>
            <span v-else class="nd-muted">待巡检采样</span>
          </dd>
        </div>
        <div>
          <dt>最近保存时间</dt>
          <dd>
            {{ inspection?.configStatus?.manualSavedAt || inspection?.configStatus?.autoSavedAt || '—' }}
          </dd>
        </div>
        <div>
          <dt>双机热备 (HRP)</dt>
          <dd>{{ inspection?.hrp?.summary || '—' }}</dd>
        </div>
        <div>
          <dt>License 授权</dt>
          <dd>
            {{
              inspection?.license
                ? `${inspection.license.status}${inspection.license.expireAt ? ' · ' + inspection.license.expireAt : ''}`
                : '—'
            }}
          </dd>
        </div>
        <div>
          <dt>设备管理证书到期</dt>
          <dd v-if="telemetry?.certificate?.notAfter">
            {{ timeText(telemetry.certificate.notAfter) }}（剩余 {{ telemetry.certificate.daysRemaining ?? '—' }} 天）
          </dd>
          <dd v-else>—</dd>
        </div>
        <div>
          <dt>设备型号 / 固件</dt>
          <dd>
            {{ [configuration?.model, configuration?.version].filter(Boolean).join(' · ') || '—' }}
          </dd>
        </div>
      </dl>
    </section>

    <section v-loading="loading" class="asset-table-panel nd-nat-panel" aria-label="防火墙当前配置">
      <el-tabs v-model="subTab" class="nd-config-tabs">
        <el-tab-pane :label="`DNAT 端口映射 (${(configuration?.mappings || []).length})`" name="ports">
          <div v-if="configuration?.lastReadAt" class="nd-toolbar">
            <el-input
              v-model.trim="search"
              clearable
              placeholder="搜索规则名、公网入口、端口或内网目标"
              aria-label="搜索映射"
              class="nd-search"
              :prefix-icon="Search"
            />
            <span class="nd-muted">匹配 {{ visibleMappings.length }} 条映射规则</span>
          </div>

          <el-table
            v-if="configuration?.lastReadAt"
            :data="rows"
            class="asset-list-table"
            row-key="name"
            :scrollbar-tabindex="0"
            empty-text="没有符合条件的端口映射"
          >
            <el-table-column prop="name" label="规则名称" min-width="175" show-overflow-tooltip />
            <el-table-column label="外网入口" min-width="225">
              <template #default="{ row }">
                <span class="nd-mono">{{ addressLabel(row) }}</span>
                <small class="nd-endpoint-port">{{ portRangeLabel(row.port, row.lastPort) }}</small>
              </template>
            </el-table-column>
            <el-table-column label="协议" width="95">
              <template #default="{ row }">
                <el-tag type="info" size="small" effect="plain">{{ row.protocol.toUpperCase() }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="内网目标" min-width="175">
              <template #default="{ row }">
                <span class="nd-mono">
                  {{ row.insideAddress ?? '—' }}<span v-if="row.insidePort">:{{ row.insidePort }}</span>
                </span>
              </template>
            </el-table-column>
            <el-table-column label="安全区域" min-width="105">
              <template #default="{ row }">{{ row.zone ?? '—' }}</template>
            </el-table-column>
          </el-table>
          <el-empty v-else-if="!loading" description="尚未读取设备端口映射，请点击右上角「读取设备配置」" :image-size="56" />

          <footer v-if="visibleMappings.length > pageSize" class="asset-table-footer">
            <span class="asset-table-total">共 {{ visibleMappings.length }} 条映射</span>
            <el-pagination
              v-model:current-page="page"
              :page-size="pageSize"
              :total="visibleMappings.length"
              layout="prev, pager, next"
            />
          </footer>
        </el-tab-pane>

        <el-tab-pane :label="`SNAT 地址池 (${snatGroups.length})`" name="snat">
          <el-table
            v-if="snatGroups.length"
            :data="snatGroups"
            row-key="name"
            class="asset-list-table"
          >
            <el-table-column prop="name" label="地址组名称" min-width="160" />
            <el-table-column prop="mode" label="转换模式" width="115" />
            <el-table-column prop="status" label="状态" width="105" />
            <el-table-column prop="referenceCount" label="引用策略数" width="115" />
            <el-table-column label="地址范围" min-width="220">
              <template #default="{ row }">
                <span class="nd-mono">{{ (row.sections || []).join('，') || '—' }}</span>
              </template>
            </el-table-column>
          </el-table>
          <el-empty
            v-else
            description="暂无 SNAT 地址池记录（启用 SSH 巡检后自动同步地址池信息）"
            :image-size="56"
          />
        </el-tab-pane>

        <el-tab-pane :label="`VPN 虚拟网关 (${gatewayRows.length})`" name="vpn">
          <p class="nd-gateway-note">开户或变更远程接入前，请核对对应虚拟网关的认证源、地址池与授权用户组。</p>
          <el-table
            v-if="gatewayRows.length"
            :data="gatewayRows"
            row-key="name"
            class="asset-list-table"
          >
            <el-table-column prop="name" label="虚拟网关名称" min-width="240" />
            <el-table-column label="配置来源" width="160">
              <template #default>设备 Web/配置读取</template>
            </el-table-column>
          </el-table>
          <el-empty v-else-if="!loading" description="当前未读取到虚拟网关配置" :image-size="56" />
        </el-tab-pane>
      </el-tabs>
    </section>

    <el-drawer v-model="previewVisible" title="端口映射冲突预检" size="min(560px, 100%)" destroy-on-close>
      <el-form label-position="top" :disabled="checking" class="nd-preview-form" @submit.prevent="checkMapping">
        <el-form-item label="拟建规则名称" required>
          <el-input v-model.trim="form.name" maxlength="63" placeholder="以字母或数字开头，例如 web_portal_8443" />
        </el-form-item>
        <div class="nd-form-columns">
          <el-form-item label="入口类型">
            <el-radio-group v-model="ingress">
              <el-radio-button value="address">公网地址</el-radio-button>
              <el-radio-button value="interface">出口接口</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <el-form-item label="传输协议">
            <el-radio-group v-model="form.protocol">
              <el-radio-button value="tcp">TCP</el-radio-button>
              <el-radio-button value="udp">UDP</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <el-form-item v-if="ingress === 'address'" label="公网 IPv4" required>
            <el-input v-model.trim="form.address" maxlength="15" placeholder="例如 203.0.113.10" />
          </el-form-item>
          <el-form-item v-else label="出口接口" required>
            <el-select
              v-if="interfaceChoices.length"
              v-model="form.interface"
              filterable
              allow-create
              default-first-option
              class="nd-full-input"
              placeholder="选择或输入接口名"
            >
              <el-option
                v-for="item in interfaceChoices"
                :key="item.name"
                :label="item.label"
                :value="item.name"
              />
            </el-select>
            <el-input v-else v-model.trim="form.interface" maxlength="48" placeholder="例如 GigabitEthernet1/0/1" />
          </el-form-item>
          <el-form-item label="外部端口" required>
            <el-input-number v-model="form.port" :min="1" :max="65535" :precision="0" controls-position="right" />
          </el-form-item>
          <el-form-item label="内网目标 IPv4" required>
            <el-input v-model.trim="form.insideAddress" maxlength="15" placeholder="例如 10.0.10.25" />
          </el-form-item>
          <el-form-item label="内网目标端口" required>
            <el-input-number v-model="form.insidePort" :min="1" :max="65535" :precision="0" controls-position="right" />
          </el-form-item>
        </div>
        <el-form-item label="允许访问来源 (CIDR)" required>
          <el-input v-model="form.sources" type="textarea" :rows="2" placeholder="每行或逗号分隔一个 IPv4 CIDR，如 0.0.0.0/0" maxlength="640" />
        </el-form-item>
        <el-button class="asset-primary-action" native-type="submit" :loading="checking">从设备核对端口冲突</el-button>
      </el-form>

      <div class="nd-preview-details" aria-live="polite">
        <el-alert v-if="previewError" :title="previewError" type="error" :closable="false" show-icon />
        <template v-else-if="preview">
          <el-alert
            :title="preview.conflict || '现有端口映射与已知管理端口未发现冲突'"
            :type="preview.conflict ? 'warning' : 'success'"
            :closable="false"
            show-icon
          />
          <dl class="nd-mapping-result">
            <dt>外网入口</dt>
            <dd class="nd-mono">{{ preview.mapping.address ?? preview.mapping.interface }}:{{ preview.mapping.port }} / {{ preview.mapping.protocol.toUpperCase() }}</dd>
            <dt>内网目标</dt>
            <dd class="nd-mono">{{ preview.mapping.insideAddress }}:{{ preview.mapping.insidePort }}</dd>
            <dt>允许来源</dt>
            <dd class="nd-mono">{{ preview.mapping.sources.join('、') }}</dd>
            <dt>核对时间</dt>
            <dd>{{ displayTime(preview.checkedAt) }}</dd>
          </dl>
          <p class="nd-gateway-note">此预检仅只读核对现有配置，不会向设备下发变更。</p>
        </template>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { Refresh, Search } from '@element-plus/icons-vue'
import { isAxiosError } from 'axios'
import {
  getFirewallConfiguration,
  previewFirewallPortMapping,
  type FirewallConfiguration,
  type FirewallPortMapping,
  type FirewallPortPreview
} from '@/api/networkDevice'
import type { NetworkFirewallTelemetry, NetworkPort } from '@/api/networkDeviceMonitoring'
import { timeText } from '@/views/monitor/network-device/presentation'

const props = defineProps<{
  deviceId: number
  telemetry?: NetworkFirewallTelemetry | null
  ports?: NetworkPort[]
}>()

const subTab = ref<'ports' | 'snat' | 'vpn'>('ports')
const configuration = ref<FirewallConfiguration>()
const loading = ref(false)
const error = ref('')
const search = ref('')
const page = ref(1)
const pageSize = 15

const inspection = computed(() => props.telemetry?.inspection)
const snatGroups = computed(() => inspection.value?.natAddressGroups || [])
const gatewayRows = computed(() => (configuration.value?.vpnGateways || []).map(name => ({ name })))
const canPreview = computed(() => Boolean(configuration.value?.lastReadAt) && !loading.value)

const interfaceChoices = computed(() =>
  (props.ports || [])
    .filter(port => port.name && port.state !== 'missing')
    .map(port => {
      const extras = [port.zone, ...(port.ipAddresses || []).slice(0, 1)].filter(Boolean)
      return {
        name: port.name,
        label: extras.length ? `${port.name} (${extras.join(' · ')})` : port.name
      }
    })
)

const visibleMappings = computed(() => {
  const term = search.value.toLowerCase()
  return (configuration.value?.mappings ?? []).filter(row =>
    [row.name, row.address, row.interface, row.insideAddress, row.zone, String(row.port)]
      .some(value => value?.toLowerCase().includes(term))
  )
})
const rows = computed(() => visibleMappings.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(search, () => { page.value = 1 })

let readRequest = 0
async function loadConfiguration() {
  const id = props.deviceId
  const current = ++readRequest
  if (!Number.isSafeInteger(id) || id <= 0) {
    error.value = '设备编号无效'
    loading.value = false
    return
  }
  loading.value = true
  error.value = ''
  try {
    const result = await getFirewallConfiguration(id)
    if (current !== readRequest) return
    configuration.value = result
    error.value = result.readError ?? ''
    page.value = 1
  } catch (fault) {
    if (current !== readRequest) return
    configuration.value = undefined
    error.value = errorMessage(fault, '读取设备配置失败')
  } finally {
    if (current === readRequest) loading.value = false
  }
}

const previewVisible = ref(false)
const checking = ref(false)
const preview = ref<FirewallPortPreview>()
const previewError = ref('')
const ingress = ref<'address' | 'interface'>('address')
const initialForm = {
  name: '',
  protocol: 'tcp' as 'tcp' | 'udp',
  interface: '',
  address: '',
  port: undefined as number | undefined,
  insideAddress: '',
  insidePort: undefined as number | undefined,
  sources: ''
}
const form = reactive({ ...initialForm })
let previewRequest = 0

watch(() => props.deviceId, () => {
  configuration.value = undefined
  previewVisible.value = false
  Object.assign(form, initialForm)
  ingress.value = 'address'
  search.value = ''
  void loadConfiguration()
}, { immediate: true })

watch(previewVisible, visible => {
  if (visible) return
  previewRequest++
  checking.value = false
})

watch([form, ingress], () => {
  preview.value = undefined
  previewError.value = ''
}, { deep: true })

function openPreview() {
  preview.value = undefined
  previewError.value = ''
  previewVisible.value = true
}

async function checkMapping() {
  preview.value = undefined
  previewError.value = ''
  if (!form.name || !form.port || !form.insidePort || !form.insideAddress || !form.sources.trim()) {
    previewError.value = '请填写规则名称、内外端口、目标地址和允许来源'
    return
  }
  const external = ingress.value === 'address' ? { address: form.address } : { interface: form.interface.trim() }
  if (!form[ingress.value]?.trim()) {
    previewError.value = '请填写外网入口'
    return
  }
  const current = ++previewRequest
  checking.value = true
  try {
    const result = await previewFirewallPortMapping(props.deviceId, {
      ...external,
      name: form.name,
      protocol: form.protocol,
      port: form.port,
      insideAddress: form.insideAddress,
      insidePort: form.insidePort,
      sources: form.sources.split(/[\s,，]+/).filter(Boolean)
    })
    if (current === previewRequest) preview.value = result
  } catch (fault) {
    if (current === previewRequest) previewError.value = errorMessage(fault, '预检失败')
  } finally {
    if (current === previewRequest) checking.value = false
  }
}

function errorMessage(fault: unknown, fallback: string) {
  if (isAxiosError(fault) && typeof fault.response?.data?.message === 'string') {
    return fault.response.data.message
  }
  if (typeof fault === 'object' && fault && 'message' in fault && typeof fault.message === 'string') {
    return fault.message
  }
  return fallback
}

function addressLabel(row: FirewallPortMapping) {
  if (row.interface) return row.interface
  if (!row.address) return '未限定地址'
  return row.lastAddress ? `${row.address} – ${row.lastAddress}` : row.address
}

function portRangeLabel(first: number, last?: number) {
  if (!first) return '全部端口'
  return last && last !== first ? `端口 ${first}–${last}` : `端口 ${first}`
}

function displayTime(value: string) {
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
}
</script>

<style scoped>
.nd-config-alert,
.nd-compliance-panel,
.nd-nat-panel {
  margin-bottom: 12px;
}

.nd-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-panel-title,
.nd-panel-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.nd-panel-title h3 {
  margin: 0;
  font-size: 15px;
  color: #0f172a;
}

.nd-panel-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.nd-muted {
  color: #64748b;
  font-size: 12px;
}

.nd-compliance-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  margin: 0;
}

.nd-compliance-grid > div {
  padding: 12px 16px;
  border-right: 1px solid var(--el-border-color-lighter);
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-compliance-grid dt {
  color: #64748b;
  font-size: 12px;
}

.nd-compliance-grid dd {
  margin: 6px 0 0;
  color: #0f172a;
  font-size: 13.5px;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.nd-config-tabs {
  padding: 4px 16px 14px;
}

.nd-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}

.nd-search {
  width: min(300px, 100%);
}

.nd-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.nd-endpoint-port {
  display: block;
  color: #64748b;
  font-size: 12px;
}

.nd-gateway-note {
  margin: 4px 0 12px;
  color: #64748b;
  font-size: 12.5px;
}

.nd-form-columns {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0 14px;
}

.nd-form-columns :deep(.el-input-number),
.nd-full-input {
  width: 100%;
}

.nd-preview-details {
  margin-top: 16px;
}

.nd-mapping-result {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 8px 16px;
  padding: 14px 0;
  margin: 0;
}

.nd-mapping-result dt {
  color: #64748b;
}

.nd-mapping-result dd {
  margin: 0;
  overflow-wrap: anywhere;
}

@media (max-width: 600px) {
  .nd-form-columns {
    grid-template-columns: 1fr;
  }
}
</style>
