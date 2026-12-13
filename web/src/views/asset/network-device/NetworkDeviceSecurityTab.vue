<template>
  <div class="nd-security-tab">
    <NetworkVPNPortal
      v-if="detail.vpnPortal || detail.canConfigurePortal || detail.portalUnavailable"
      :key="`portal-${device.id}`"
      :device-id="device.id"
      :probe="detail.vpnPortal"
      :can-configure="detail.canConfigurePortal"
      :unavailable="detail.portalUnavailable"
      external-configure
      @configure="emit('open-settings', 'vpn')"
      @changed="emit('refresh', true)"
    />

    <NetworkDeviceVPN
      :key="`vpn-${device.id}`"
      :device="device"
      external-configure
      @configure="emit('open-settings', 'vpn')"
    />

    <NetworkDeviceSessions :device="device" :telemetry="detail.telemetry" />

    <section class="asset-table-panel nd-wan-panel">
      <header class="nd-wan-header">
        <div class="nd-wan-heading">
          <h3>外网链路、聚合与 IPsec 隧道巡检</h3>
          <span v-if="telemetry?.inspectedAt" class="nd-muted">
            巡检于 {{ timeText(telemetry.inspectedAt) }}
          </span>
        </div>
        <div class="nd-wan-actions">
          <el-button
            v-if="!telemetry && detail.canConfigure"
            size="small"
            @click="emit('open-settings', 'vpn')"
          >
            配置 SSH 巡检凭据
          </el-button>
          <el-button
            v-if="detail.canManage"
            size="small"
            :loading="inspecting"
            @click="emit('inspect')"
          >
            立即巡检
          </el-button>
        </div>
      </header>

      <template v-if="telemetry">
        <dl class="nd-kpi-strip">
          <div>
            <dt>PPPoE 在线拨号</dt>
            <dd>{{ pppoeUpCount }} / {{ (telemetry.pppoeSessions || []).length }}</dd>
          </div>
          <div>
            <dt>IPsec SA / IKE SA</dt>
            <dd>{{ telemetry.ipsec ? `${telemetry.ipsec.ipsecSaCount} / ${telemetry.ipsec.ikeSaCount}` : '0 / 0' }}</dd>
          </div>
          <div>
            <dt>活跃路由 / 总路由</dt>
            <dd>
              {{
                inspection?.routingStats
                  ? `${countText(inspection.routingStats.activeRoutes)} / ${countText(inspection.routingStats.totalRoutes)}`
                  : '—'
              }}
            </dd>
          </div>
          <div>
            <dt>动态黑名单条目</dt>
            <dd>{{ inspection?.blacklistCount != null ? countText(inspection.blacklistCount) : '—' }}</dd>
          </div>
        </dl>

        <el-tabs v-model="wanTab" class="nd-wan-tabs">
          <el-tab-pane label="PPPoE 拨号与外网 IP 变更" name="pppoe">
            <div class="nd-sub-block">
              <h4>PPPoE 拨号会话</h4>
              <el-table :data="telemetry.pppoeSessions || []" size="small" empty-text="当前无 PPPoE 拨号会话">
                <el-table-column prop="dialer" label="拨号口" width="120" />
                <el-table-column prop="interface" label="绑定物理口" width="135" />
                <el-table-column label="公网 IP" min-width="155">
                  <template #default="{ row }">
                    <code class="nd-mono">{{ dialerIP(row.dialer) }}</code>
                  </template>
                </el-table-column>
                <el-table-column label="状态" width="96">
                  <template #default="{ row }">
                    <el-tag :type="row.state.toUpperCase() === 'UP' ? 'success' : 'danger'" size="small" effect="plain">
                      {{ row.state }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column prop="acName" label="接入集中器 (BRAS)" min-width="200" show-overflow-tooltip />
              </el-table>
            </div>

            <div class="nd-sub-block">
              <h4>近期外网 IP 变更记录</h4>
              <el-table
                v-if="inspection?.publicIpChanges?.length"
                :data="inspection.publicIpChanges"
                size="small"
              >
                <el-table-column prop="interface" label="接口" width="130" />
                <el-table-column prop="oldIp" label="变更前地址" min-width="145" />
                <el-table-column prop="newIp" label="变更后地址" min-width="145" />
                <el-table-column label="检测时间" min-width="175">
                  <template #default="{ row }">{{ timeText(row.detectedAt) }}</template>
                </el-table-column>
              </el-table>
              <p v-else class="nd-empty-note">近期未检测到外网公网 IP 变更。</p>
            </div>
          </el-tab-pane>

          <el-tab-pane label="Eth-Trunk 聚合与链路健康检查" name="trunk">
            <div class="nd-sub-block">
              <h4>Eth-Trunk 聚合口</h4>
              <template v-if="inspection?.ethTrunks?.length">
                <div v-for="trunk in inspection.ethTrunks" :key="trunk.name" class="nd-trunk-card">
                  <div class="nd-trunk-head">
                    <strong>{{ trunk.name }}</strong>
                    <span class="nd-muted">模式：{{ trunk.workingMode }} · 活跃成员：{{ trunk.upPorts }}</span>
                    <el-tag :type="trunk.status === 'up' ? 'success' : 'danger'" size="small" effect="plain">
                      {{ trunk.status }}
                    </el-tag>
                  </div>
                  <el-table :data="trunk.members || []" size="small">
                    <el-table-column prop="name" label="成员端口" min-width="140" />
                    <el-table-column prop="flags" label="标记" width="90" />
                    <el-table-column prop="portType" label="协商速率" width="110" />
                    <el-table-column label="选中状态" width="115">
                      <template #default="{ row }">
                        <el-tag :type="row.status === 'Selected' ? 'success' : 'warning'" size="small" effect="plain">
                          {{ row.status }}
                        </el-tag>
                      </template>
                    </el-table-column>
                  </el-table>
                </div>
              </template>
              <p v-else class="nd-empty-note">设备当前未配置 Eth-Trunk 聚合链路。</p>
            </div>

            <div class="nd-sub-block">
              <h4>链路健康检查 (Healthcheck)</h4>
              <el-table v-if="inspection?.healthchecks?.length" :data="inspection.healthchecks" size="small">
                <el-table-column prop="name" label="探测策略名称" min-width="150" />
                <el-table-column prop="state" label="状态" width="110" />
                <el-table-column label="Up / Down / Init" width="150">
                  <template #default="{ row }">{{ row.up }} / {{ row.down }} / {{ row.init }}</template>
                </el-table-column>
              </el-table>
              <p v-else class="nd-empty-note">设备当前未配置链路健康检查。</p>
            </div>
          </el-tab-pane>

          <el-tab-pane label="IPsec 隧道与路由分布" name="ipsec">
            <div class="nd-sub-block">
              <h4>IPsec 活跃隧道</h4>
              <el-table v-if="telemetry.ipsec?.tunnels?.length" :data="telemetry.ipsec.tunnels" size="small">
                <el-table-column prop="peer" label="对端地址" min-width="160" />
                <el-table-column prop="vpn" label="VPN 实例" width="130" />
                <el-table-column prop="flags" label="状态标识" width="110" />
                <el-table-column prop="phase" label="阶段" width="110" />
              </el-table>
              <p v-else class="nd-empty-note">当前无活跃 IPsec 隧道。</p>
            </div>

            <div class="nd-sub-block">
              <h4>路由协议分布</h4>
              <el-table v-if="inspection?.routingStats?.protocols?.length" :data="inspection.routingStats.protocols" size="small">
                <el-table-column prop="protocol" label="路由协议" min-width="130" />
                <el-table-column prop="active" label="活跃路由数" width="130" />
                <el-table-column prop="total" label="总路由数" width="130" />
              </el-table>
              <p v-else class="nd-empty-note">暂无路由协议统计数据。</p>
            </div>
          </el-tab-pane>
        </el-tabs>
      </template>

      <div v-else class="nd-empty-panel">
        <p>启用防火墙 SSH 巡检后，可在此查看 PPPoE 拨号、Eth-Trunk 聚合链路、IPsec 隧道及公网 IP 变更历史。</p>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { NetworkMonitorDetail, NetworkMonitoringDevice } from '@/api/networkDeviceMonitoring'
import NetworkDeviceSessions from '@/views/monitor/network-device/NetworkDeviceSessions.vue'
import NetworkDeviceVPN from '@/views/monitor/network-device/NetworkDeviceVPN.vue'
import NetworkVPNPortal from '@/views/monitor/network-device/NetworkVPNPortal.vue'
import { countText, timeText } from '@/views/monitor/network-device/presentation'
import type { NetworkSettingsSection } from './networkDeviceModel'

const props = defineProps<{
  device: NetworkMonitoringDevice
  detail: NetworkMonitorDetail
  inspecting?: boolean
}>()

const emit = defineEmits<{
  refresh: [background?: boolean]
  inspect: []
  'open-settings': [section: NetworkSettingsSection]
}>()

const wanTab = ref<'pppoe' | 'trunk' | 'ipsec'>('pppoe')
const telemetry = computed(() => props.detail.telemetry)
const inspection = computed(() => telemetry.value?.inspection)
const pppoeUpCount = computed(() =>
  (telemetry.value?.pppoeSessions || []).filter(item => item.state?.toUpperCase() === 'UP').length
)

function dialerIP(dialer: string) {
  const row = inspection.value?.interfaceIPs?.find(item => item.interface.toLowerCase() === dialer.toLowerCase())
  return row?.ipMask || '—'
}
</script>

<style scoped>
.nd-wan-panel {
  margin-bottom: 12px;
}

.nd-wan-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-wan-heading,
.nd-wan-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.nd-wan-heading h3 {
  margin: 0;
  font-size: 15px;
  color: #0f172a;
}

.nd-muted {
  color: #64748b;
  font-size: 12px;
}

.nd-kpi-strip {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
  margin: 0;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-kpi-strip > div {
  padding: 12px 16px;
  border-right: 1px solid var(--el-border-color-lighter);
}

.nd-kpi-strip > div:last-child {
  border-right: 0;
}

.nd-kpi-strip dt {
  color: #64748b;
  font-size: 12px;
}

.nd-kpi-strip dd {
  margin: 5px 0 0;
  color: #0f172a;
  font-size: 16px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}

.nd-wan-tabs {
  padding: 4px 16px 16px;
}

.nd-sub-block + .nd-sub-block {
  margin-top: 16px;
}

.nd-sub-block h4 {
  margin: 0 0 8px;
  color: #475569;
  font-size: 13px;
  font-weight: 600;
}

.nd-trunk-card {
  padding: 10px 12px;
  margin-bottom: 8px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
}

.nd-trunk-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 8px;
  font-size: 13px;
}

.nd-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.nd-empty-note {
  margin: 0;
  color: #64748b;
  font-size: 12.5px;
}

.nd-empty-panel {
  padding: 18px 16px;
  color: #64748b;
  font-size: 13px;
}

.nd-empty-panel p {
  margin: 0;
}
</style>
