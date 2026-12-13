<template>
  <div class="host-addresses" @click.stop>
    <div class="connection-address">
      <span>{{ connectionLabel }}</span>
      <button type="button" class="address-value" :title="`复制连接地址 ${endpoint}`" @click="copy(endpoint)">{{ endpoint }}</button>
    </div>
    <div v-if="host.primaryPrivateIp && host.primaryPrivateIp !== host.ip" class="connection-address">
      <span>内网地址</span><button type="button" class="address-value" :title="`复制内网地址 ${host.primaryPrivateIp}`" @click="copy(host.primaryPrivateIp)">{{ host.primaryPrivateIp }}</button>
    </div>
    <el-popover placement="bottom-start" :width="360" trigger="click" :popper-style="{ maxWidth: 'calc(100vw - 24px)', maxHeight: 'calc(100dvh - 32px)', overflowY: 'auto' }">
      <template #reference>
        <button type="button" class="network-summary" aria-label="查看公网地址与采集状态">
          <span v-for="item in rows" :key="item.family" class="network-summary-row">
            <span class="network-family">{{ item.label }}</span>
            <span class="network-address">{{ item.sample.address || stateText(item.sample) }}</span>
            <span v-if="item.sample.address && item.sample.state !== 'ready'" class="network-note">{{ stateText(item.sample) }}</span>
          </span>
        </button>
      </template>
      <div class="network-details">
        <strong>公网地址与采集状态</strong>
        <p>连接地址用于访问主机；出口地址来自主机主动探测。</p>
        <section v-for="item in rows" :key="item.family">
          <div class="network-detail-heading"><strong>{{ item.label }}</strong><span>{{ stateText(item.sample) }}</span></div>
          <button v-if="item.sample.address" type="button" class="address-value full-address" @click="copy(item.sample.address)">{{ item.sample.address }} <span>复制</span></button>
          <span v-else>尚未获取地址</span>
          <small>来源：{{ sourceText(item.sample.source) }}</small>
          <small>最近观测：{{ date(item.sample.observedAt) }}</small>
          <small>最近探测：{{ date(item.sample.checkedAt) }}</small>
          <small v-if="item.sample.state === 'unsupported' || item.sample.state === 'unverified'">旧版 Agent 未分别报告双栈探测状态，升级后可查看。</small>
          <small v-if="item.sample.state === 'failed'">本次未获取地址{{ item.sample.address ? '，保留上次结果' : '' }}。</small>
        </section>
      </div>
    </el-popover>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import type { HostPublicNetwork, HostPublicNetworkSample as Sample } from '@/api/host'
const props = defineProps<{ host: { ip?: string; port?: number; primaryPrivateIp?: string; primaryPublicIp?: string; publicNetwork?: HostPublicNetwork } }>()
const endpoint = computed(() => `${props.host.ip?.includes(':') ? `[${props.host.ip}]` : props.host.ip || '—'}${props.host.port ? `:${props.host.port}` : ''}`)
const connectionLabel = computed(() => ({ public_ipv4: '连接 · 公网 IPv4', public_ipv6: '连接 · 公网 IPv6', private_ipv4: '连接 · 内网 IPv4', private_ipv6: '连接 · 内网 IPv6' }[props.host.publicNetwork?.connectionKind || ''] || '连接地址'))
const rows = computed(() => [4, 6].map(family => {
  const legacy = props.host.primaryPublicIp
  const sample: Sample = (family === 4 ? props.host.publicNetwork?.ipv4 : props.host.publicNetwork?.ipv6) || { state: 'unknown', source: legacy ? 'legacy_record' : undefined, address: legacy && legacy.includes(':') === (family === 6) ? legacy : undefined }
  const observedEgress = ['egress_probe', 'opshub_echo'].includes(sample.source || '')
  return { family, sample, label: `${observedEgress || (!sample.address && family === 4) ? '出口' : '公网'} IPv${family}` }
}))
const stateText = (sample: Sample) => ({ ready: '已观测', failed: '探测失败', stale: '已过期', unknown: sample.address ? '时间未知' : '未采集', unsupported: '未探测', unverified: '旧版上报' }[sample.state] || '未确认')
const sourceText = (source?: string) => ({ egress_probe: '出口探测', opshub_echo: '平台回显', interface: '主机网卡', agent_legacy: '旧版 Agent（地址类型未区分）', legacy_record: '历史记录（来源未记录）' }[source || ''] || '暂无')
const date = (value?: string) => value ? new Date(value).toLocaleString() : '未知'
async function copy(value: string) { try { if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(value)
  else {
    const active = document.activeElement as HTMLElement | null
    const input = document.createElement('textarea'); input.value = value; input.style.position = 'fixed'; input.style.opacity = '0'; document.body.appendChild(input)
    try { input.select(); if (!document.execCommand('copy')) throw new Error('copy failed') } finally { input.remove(); active?.focus() }
  }; ElMessage.success('地址已复制') } catch { ElMessage.error('复制失败，请手动选择地址复制') } }
</script>

<style scoped>
.host-addresses { min-width: 0; font-size: 12px; line-height: 1.6; }
.connection-address { color: var(--el-text-color-secondary); display: flex; flex-wrap: wrap; gap: 0 6px; }
button { font: inherit; text-align: left; cursor: pointer; }
.address-value { border: 0; background: transparent; padding: 0; color: var(--el-text-color-regular); overflow-wrap: anywhere; }
button:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.network-summary { background: var(--el-fill-color-light); border: 1px solid var(--el-border-color-lighter); border-radius: 5px; padding: 4px 6px; width: 100%; margin-top: 4px; color: var(--el-text-color-regular); }
.network-summary-row { display: flex; align-items: center; gap: 6px; min-width: 0; }
.network-family { flex: none; color: var(--el-text-color-secondary); }
.network-address { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.network-note { margin-left: auto; flex: none; font-size: 12px; color: var(--el-text-color-regular); }
.network-details { font-size: 12px; color: var(--el-text-color-regular); }
.network-details p { color: var(--el-text-color-secondary); line-height: 1.6; }
.network-details section { border-top: 1px solid var(--el-border-color-lighter); padding-top: 10px; margin-top: 10px; display: grid; gap: 6px; }
.network-detail-heading { display: flex; justify-content: space-between; }
.network-details small { font-size: 12px; color: var(--el-text-color-secondary); }
.full-address { display: block; user-select: text; }
.full-address span { color: var(--el-color-primary); }
</style>
