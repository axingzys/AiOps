<template>
  <el-dialog :model-value="modelValue" title="Service 临时访问" width="min(780px, 96vw)" :close-on-click-modal="false" @update:model-value="emit('update:modelValue', $event)">
    <p v-if="target" class="context">{{ target.clusterId }} / {{ target.namespace }} / {{ target.name }} · UID {{ target.uid }}</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" /><el-skeleton v-if="loading" :rows="4" animated />
    <template v-else>
      <el-alert v-if="config && !config.enabled" title="尚未配置完整的独立访问域名，当前不能创建临时访问。" :description="config.reason" type="info" :closable="false" /><el-alert v-for="warning in config?.warnings || []" :key="warning" :title="warning" type="warning" :closable="false" />
      <p class="hint">临时访问在独立域名的新窗口打开，最长 {{ config?.maxSessionSeconds || 900 }} 秒，仅支持 GET / HEAD。不能用于上游登录、表单提交或 WebSocket；复杂控制台可能无法完整显示。</p>
      <el-form v-if="!session && config?.enabled && originValid" label-position="top"><el-form-item label="明确声明 HTTP(S) 的 Service TCP 端口"><el-select v-model="port" :disabled="creating" aria-label="临时访问端口"><el-option v-for="item in ports" :key="item.port" :label="`${item.name || item.scheme} : ${item.port}`" :value="item.port" /></el-select></el-form-item><el-form-item label="端口声明的上游协议"><el-input :model-value="protocol.toUpperCase()" readonly aria-label="上游协议" /></el-form-item><el-alert v-if="!ports.length" title="没有明确声明 HTTP(S) 的可用 TCP 端口。请核实 appProtocol 或 http-/https- 端口名称。" type="info" :closable="false" /></el-form>
      <template v-if="session">
        <el-descriptions :column="1" border><el-descriptions-item label="会话状态">{{ session.status }}</el-descriptions-item><el-descriptions-item label="到期时间">{{ displayTimestamp(session.expiresAt) }}</el-descriptions-item><el-descriptions-item label="独立访问域">{{ config?.origin }}</el-descriptions-item></el-descriptions><el-alert v-if="session.reason" :title="session.reason" type="info" :closable="false" />
        <p class="hint">访问会话创建成功不代表后端服务健康。关闭会话会停止此临时入口，不会修改或删除 Service。</p>
        <div class="actions"><el-button :loading="polling" @click="refreshSession">刷新状态</el-button><el-button :loading="bootstrapping" :disabled="session.status !== 'Active'" @click="renewBootstrap">获取新的访问票据</el-button><el-button :loading="closing" :disabled="session.status !== 'Active'" @click="closeSession">关闭访问会话</el-button></div>
        <form v-if="bootstrap && session.status === 'Active'" :action="bootstrapAction" method="post" target="_blank" rel="noopener noreferrer" @submit="consumeBootstrap"><input type="hidden" name="ticket" :value="bootstrap.fields.ticket" /><el-button type="primary" native-type="submit">打开隔离访问窗口</el-button><p class="hint">票据仅可使用一次，60 秒内有效；再次打开请重新获取票据。</p></form>
      </template>
    </template>
    <template #footer><el-button @click="emit('update:modelValue', false)">关闭窗口</el-button><el-button v-if="!session" type="primary" :loading="creating" :disabled="!config?.enabled || !originValid || !port" @click="createSession">创建临时访问</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { getServices } from '@/api/kubernetes'
import type { ResourceRef } from '@/api/resourceExplorer'
import { newOperationKey } from '@/api/resourceOperations'
import { closeServiceAccessSession, createServiceAccessBootstrap, createServiceAccessSession, getServiceAccessConfig, getServiceAccessSession, serviceHTTPPorts, validateServiceAccessBootstrap, validateServiceAccessOrigin, type ServiceAccessBootstrap, type ServiceAccessConfig, type ServiceAccessSession } from '@/api/serviceAccess'
import { displayTimestamp, requestError } from '../resourceExplorerModel'
const props = defineProps<{ modelValue: boolean; target: ResourceRef | null }>()
const emit = defineEmits<{ 'update:modelValue': [visible: boolean] }>()
const config = ref<ServiceAccessConfig | null>(null), session = ref<ServiceAccessSession | null>(null), bootstrap = ref<ServiceAccessBootstrap | null>(null), bootstrapAction = ref(''), ports = ref<Array<{ port: number; name?: string; scheme: 'http' | 'https' }>>([]), port = ref<number>(), protocol = ref<'http' | 'https'>('http'), originValid = ref(false)
const error = ref(''), loading = ref(false), creating = ref(false), bootstrapping = ref(false), closing = ref(false), polling = ref(false)
let epoch = 0, key = '', signature = '', identity = '', timer: ReturnType<typeof setTimeout> | null = null, ticketTimer: ReturnType<typeof setTimeout> | null = null
function clearTicket() { bootstrap.value = null; bootstrapAction.value = ''; if (ticketTimer) clearTimeout(ticketTimer); ticketTimer = null }
function setTicket(value: ServiceAccessBootstrap) { clearTicket(); bootstrapAction.value = validateServiceAccessBootstrap(config.value?.origin || '', value); bootstrap.value = value; ticketTimer = setTimeout(clearTicket, 60000) }
function consumeBootstrap() { setTimeout(clearTicket, 0) }
function stop() { epoch++; if (timer) clearTimeout(timer); timer = null; clearTicket(); loading.value = false; creating.value = false; polling.value = false; closing.value = false; bootstrapping.value = false }
function schedule() { if (timer) clearTimeout(timer); if (props.modelValue && session.value?.status === 'Active') timer = setTimeout(refreshSession, 5000) }
async function createSession() {
  const target = props.target, current = epoch
  if (!target || !port.value || !config.value?.enabled || !originValid.value || creating.value) return
  const body = { namespace: target.namespace, serviceName: target.name, serviceUid: target.uid, port: port.value, protocol: protocol.value }
  if (signature !== JSON.stringify(body)) { signature = JSON.stringify(body); key = newOperationKey() }
  creating.value = true; error.value = ''
  try { const result = await createServiceAccessSession(target.clusterId, { ...body, idempotencyKey: key }); if (current === epoch) { session.value = result.session; setTicket(result.bootstrap); schedule() } }
  catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) creating.value = false }
}
async function renewBootstrap() { const target = session.value, current = epoch; if (!target || target.status !== 'Active' || bootstrapping.value) return; clearTicket(); bootstrapping.value = true; try { const result = await createServiceAccessBootstrap(target.clusterId, target.id); if (current === epoch) { setTicket(result.bootstrap); error.value = '' } } catch (err: any) { if (current === epoch) error.value = requestError(err) } finally { if (current === epoch) bootstrapping.value = false } }
async function refreshSession() { const target = session.value, current = epoch; if (!target || polling.value || closing.value) return; polling.value = true; try { const result = await getServiceAccessSession(target.clusterId, target.id); if (current === epoch) { session.value = result; error.value = ''; if (result.status !== 'Active') clearTicket(); schedule() } } catch (err: any) { if (current === epoch) { error.value = requestError(err); clearTicket() } } finally { if (current === epoch) polling.value = false } }
async function closeSession() { const target = session.value; if (!target || closing.value) return; const current = ++epoch; if (timer) clearTimeout(timer); timer = null; polling.value = false; bootstrapping.value = false; closing.value = true; clearTicket(); try { const result = await closeServiceAccessSession(target.clusterId, target.id); if (current === epoch) { session.value = result; error.value = ''; schedule() } } catch (err: any) { if (current === epoch) error.value = requestError(err) } finally { if (current === epoch) closing.value = false } }
watch(() => [props.modelValue, props.target] as const, async ([visible, target]) => {
  stop(); if (!visible || !target) return
  const nextIdentity = `${target.clusterId}/${target.uid}`
  if (identity === nextIdentity && session.value) { void refreshSession(); return }
  identity = nextIdentity; session.value = null; config.value = null; ports.value = []; port.value = undefined; protocol.value = 'http'; originValid.value = false; key = ''; signature = ''; error.value = ''
  const current = epoch; loading.value = true
  try {
    const result = await getServiceAccessConfig(target.clusterId); if (current !== epoch) return; config.value = result
    if (result.enabled) { validateServiceAccessOrigin(result.origin); originValid.value = true; const services = await getServices(target.clusterId, target.namespace); if (current !== epoch) return; const service = services.find(item => item.name === target.name && item.namespace === target.namespace); if (!service || service.uid !== target.uid) throw new Error('Service 已不可读取或已重建，请刷新资源身份'); ports.value = serviceHTTPPorts(service.ports || []); port.value = ports.value[0]?.port }
  } catch (err: any) { if (current === epoch) error.value = requestError(err) }
  finally { if (current === epoch) loading.value = false }
}, { immediate: true })
onBeforeUnmount(stop)
watch(port, value => { protocol.value = ports.value.find(item => item.port === value)?.scheme || 'http' })
</script>
<style scoped>
.context { overflow-wrap: anywhere; font-size: 13px; }.hint { font-size: 13px; color: #6b7280; line-height: 1.7; }.actions { display: flex; flex-wrap: wrap; gap: 10px; margin: 18px 0; }.el-select { width: 100%; }:deep(.el-alert) { margin: 12px 0; }
</style>
