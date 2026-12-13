<template>
  <div class="asset-table-panel nd-settings-ledger">
    <section
      id="nd-section-basic"
      ref="basicSectionRef"
      class="nd-ledger-row"
      :class="{ 'is-highlighted': highlighted === 'basic' }"
    >
      <div class="nd-ledger-aside">
        <h3>基础台账与管理凭据</h3>
        <p>维护设备名称、设备类型、管理地址及 Web/管理配置读取凭据。变更管理地址会重置历史采集快照。</p>
      </div>

      <div class="nd-ledger-main">
        <el-form
          v-if="canBind && assetDevice"
          ref="basicFormRef"
          :model="basicForm"
          :rules="basicRules"
          :disabled="savingBasic"
          label-position="top"
          @submit.prevent="saveBasic"
        >
          <div class="nd-grid-2">
            <el-form-item label="设备名称" prop="name">
              <el-input v-model.trim="basicForm.name" maxlength="100" placeholder="请输入设备名称" />
            </el-form-item>
            <el-form-item label="设备类型" prop="deviceType">
              <el-select v-model="basicForm.deviceType" class="nd-full">
                <el-option v-for="opt in deviceTypeOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
              </el-select>
            </el-form-item>
          </div>

          <div class="nd-grid-2">
            <el-form-item label="管理地址" prop="address">
              <el-input v-model.trim="basicForm.address" maxlength="255" placeholder="IP、域名或 HTTP(S) 管理地址" />
            </el-form-item>
            <el-form-item label="管理绑定凭据" prop="credentialId">
              <el-select
                v-model="basicForm.credentialId"
                filterable
                :loading="mgmtCredsLoading"
                class="nd-full"
                placeholder="请选择管理凭据"
              >
                <el-option
                  v-if="currentBoundMgmtCred"
                  :value="currentBoundMgmtCred.id"
                  :label="currentBoundMgmtCred.name"
                  disabled
                />
                <el-option
                  v-for="cred in mgmtCreds"
                  :key="cred.id"
                  :value="cred.id"
                  :label="cred.name"
                />
              </el-select>
              <div v-if="mgmtCredsError" class="nd-help">
                凭据加载失败
                <el-button link type="primary" @click="loadMgmtCredentials">重试</el-button>
              </div>
              <div v-else class="nd-help">
                如需新建或轮换凭据，请前往 <RouterLink to="/asset/credentials">凭据中心</RouterLink>。
              </div>
            </el-form-item>
          </div>

          <el-form-item label="备注说明" prop="remark">
            <el-input
              v-model.trim="basicForm.remark"
              type="textarea"
              :rows="2"
              maxlength="500"
              placeholder="可填写机柜位置、所属网络区域或维护说明"
            />
          </el-form-item>

          <div class="nd-form-footer">
            <el-button class="asset-primary-action" native-type="submit" :loading="savingBasic">
              保存基础信息
            </el-button>
          </div>
        </el-form>

        <dl v-else class="nd-readonly-dl">
          <div><dt>设备名称</dt><dd>{{ displayName }}</dd></div>
          <div><dt>设备类型</dt><dd>{{ effectiveDeviceType ? deviceTypeLabels[effectiveDeviceType] : '—' }}</dd></div>
          <div><dt>管理地址</dt><dd class="nd-mono">{{ displayAddress }}</dd></div>
          <div><dt>管理凭据</dt><dd>{{ assetDevice?.credentialName || '—' }}</dd></div>
          <div class="nd-span-2"><dt>备注说明</dt><dd>{{ assetDevice?.remark || '—' }}</dd></div>
        </dl>
      </div>
    </section>

    <section
      v-if="monitorDetail"
      id="nd-section-snmp"
      ref="snmpSectionRef"
      class="nd-ledger-row"
      :class="{ 'is-highlighted': highlighted === 'snmp' }"
    >
      <div class="nd-ledger-aside">
        <div class="nd-aside-head">
          <h3>SNMP 监控采集</h3>
          <el-tag :type="collectionTone[monitorDetail.device.status]" size="small" effect="plain">
            {{ collectionLabel[monitorDetail.device.status] }}
          </el-tag>
        </div>
        <p>通过 SNMP 轮询设备健康指标（CPU、内存、温度、风扇、电源）与全量接口流量、错包、丢包计数。</p>
        <div v-if="monitorDetail.device.lastSuccessAt" class="nd-aside-meta">
          最近成功采集：{{ timeText(monitorDetail.device.lastSuccessAt) }}
        </div>
      </div>

      <div class="nd-ledger-main">
        <el-form
          v-if="monitorDetail.canConfigure"
          :disabled="savingSnmp"
          label-position="top"
          @submit.prevent="saveSnmp"
        >
          <el-form-item label="启用 SNMP 定时采集">
            <el-switch v-model="snmpForm.enabled" aria-label="启用 SNMP 定时采集" />
          </el-form-item>

          <template v-if="snmpForm.enabled">
            <div class="nd-grid-2">
              <el-form-item label="只读 SNMP 凭据" required>
                <el-select
                  v-model="snmpForm.credentialId"
                  filterable
                  :loading="snmpCredsLoading"
                  class="nd-full"
                  placeholder="选择只读 SNMP 凭据"
                >
                  <el-option v-for="item in snmpCreds" :key="item.id" :label="item.name" :value="item.id" />
                </el-select>
                <div v-if="snmpCredsError" class="nd-help">
                  加载 SNMP 凭据失败
                  <el-button link type="primary" @click="loadSnmpCredentials">重试</el-button>
                </div>
                <div v-else-if="!snmpCredsLoading && !snmpCreds.length" class="nd-help">
                  暂无只读 SNMP 凭据，请先前往 <RouterLink to="/asset/credentials">凭据中心</RouterLink> 创建。
                </div>
              </el-form-item>

              <el-form-item label="UDP 端口">
                <el-input-number v-model="snmpForm.port" :min="1" :max="65535" class="nd-full" />
              </el-form-item>
            </div>

            <template v-if="isSnmpV3">
              <div class="nd-grid-2">
                <el-form-item label="v3 认证算法">
                  <el-select v-model="snmpForm.auth" class="nd-full">
                    <el-option label="SHA" value="SHA" />
                    <el-option label="SHA-256" value="SHA256" />
                    <el-option label="SHA-512" value="SHA512" />
                  </el-select>
                </el-form-item>
                <el-form-item label="v3 加密算法">
                  <el-select v-model="snmpForm.privacy" class="nd-full">
                    <el-option label="AES" value="AES" />
                    <el-option label="AES-256" value="AES256" />
                  </el-select>
                </el-form-item>
              </div>
              <el-form-item label="SNMP Context 上下文">
                <el-input v-model="snmpForm.context" maxlength="100" placeholder="设备未指定 Context 时留空" />
              </el-form-item>
            </template>
          </template>

          <div class="nd-form-footer">
            <el-button class="asset-primary-action" native-type="submit" :loading="savingSnmp">
              保存 SNMP 采集
            </el-button>
          </div>
        </el-form>

        <dl v-else class="nd-readonly-dl">
          <div><dt>采集开关</dt><dd>{{ monitorDetail.settings?.enabled ? '已启用' : '未启用' }}</dd></div>
          <div><dt>UDP 端口</dt><dd>{{ monitorDetail.settings?.port || 161 }}</dd></div>
        </dl>
      </div>
    </section>

    <section
      v-if="monitorDetail && effectiveDeviceType === 'firewall'"
      id="nd-section-vpn"
      ref="vpnSectionRef"
      class="nd-ledger-row"
      :class="{ 'is-highlighted': highlighted === 'vpn' }"
    >
      <div class="nd-ledger-aside">
        <div class="nd-aside-head">
          <h3>防火墙 SSH 深度采集与入口探测</h3>
          <el-tag v-if="vpnDetail" :type="collectionTone[vpnDetail.status]" size="small" effect="plain">
            {{ collectionLabel[vpnDetail.status] }}
          </el-tag>
        </div>
        <p>通过只读 SSH 采集 SSL VPN 在线用户、地址池、PPPoE 拨号、Eth-Trunk、IPsec、HRP 双机与配置保存状态，并可关联外网入口 HTTPS 可用性探测。</p>
      </div>

      <div class="nd-ledger-main">
        <div v-loading="vpnLoading" class="nd-substack">
          <el-form
            v-if="vpnDetail?.canConfigure"
            :disabled="savingVpn"
            label-position="top"
            @submit.prevent="saveVpn"
          >
            <el-form-item label="启用 SSH 深度巡检与 SSL VPN 在线用户采集">
              <el-switch v-model="vpnForm.enabled" aria-label="启用 SSH 深度巡检与 SSL VPN 在线用户采集" />
            </el-form-item>

            <template v-if="vpnForm.enabled">
              <div class="nd-grid-2">
                <el-form-item label="只读 SSH 凭据" required>
                  <el-select
                    v-model="vpnForm.credentialId"
                    filterable
                    :loading="vpnCredsLoading"
                    class="nd-full"
                    placeholder="选择只读 SSH 凭据"
                  >
                    <el-option v-for="item in vpnCreds" :key="item.id" :label="item.name" :value="item.id" />
                  </el-select>
                  <div v-if="vpnCredsError" class="nd-help">
                    加载 SSH 凭据失败
                    <el-button link type="primary" @click="loadVpnCredentials">重试</el-button>
                  </div>
                </el-form-item>
                <el-form-item label="SSH 端口">
                  <el-input-number v-model="vpnForm.port" :min="1" :max="65535" class="nd-full" />
                </el-form-item>
              </div>
              <el-form-item label="主机公钥 SHA-256 指纹 (Hex)" required>
                <el-input
                  v-model="vpnForm.fingerprint"
                  maxlength="100"
                  class="nd-mono"
                  placeholder="64 位十六进制指纹，支持带冒号粘贴"
                />
              </el-form-item>
            </template>

            <div class="nd-form-footer">
              <el-button class="asset-primary-action" native-type="submit" :loading="savingVpn">
                保存 SSH 采集配置
              </el-button>
            </div>
          </el-form>
          <p v-else class="nd-readonly-text">
            当前账号无权修改防火墙 SSH 采集设置（状态：{{ vpnDetail ? collectionLabel[vpnDetail.status] : '—' }}）。
          </p>

          <div
            v-if="monitorDetail.canConfigurePortal || monitorDetail.vpnPortal"
            class="nd-portal-subform"
          >
            <h4>SSL VPN 外网入口 HTTPS 探测关联</h4>
            <el-form
              v-if="monitorDetail.canConfigurePortal"
              :disabled="savingPortal"
              label-position="top"
              @submit.prevent="savePortal"
            >
              <el-form-item label="关联可用性监控任务">
                <el-select
                  v-model="selectedPortalId"
                  filterable
                  :loading="portalProbesLoading"
                  class="nd-full"
                  placeholder="选择 HTTPS 可用性监控任务"
                >
                  <el-option label="不关联探测任务" :value="0" />
                  <el-option
                    v-for="probe in portalProbes"
                    :key="probe.id"
                    :label="`${probe.name} (${probe.target})`"
                    :value="probe.id"
                  />
                </el-select>
                <div class="nd-help">
                  可在 <RouterLink to="/monitor/domain">可用性监控</RouterLink> 中新增或管理 HTTPS 探测任务。
                </div>
              </el-form-item>
              <div class="nd-form-footer">
                <el-button native-type="submit" :loading="savingPortal">保存入口关联</el-button>
              </div>
            </el-form>
            <p v-else-if="monitorDetail.vpnPortal" class="nd-readonly-text">
              当前已关联：{{ monitorDetail.vpnPortal.name }}（{{ monitorDetail.vpnPortal.target }}）
            </p>
          </div>
        </div>
      </div>
    </section>

    <section
      v-if="monitorDetail"
      id="nd-section-alerts"
      ref="alertsSectionRef"
      class="nd-ledger-row"
      :class="{ 'is-highlighted': highlighted === 'alerts' }"
    >
      <div class="nd-ledger-aside">
        <h3>告警阈值与通知策略</h3>
        <p>配置该设备关键接口掉线、资源水位超限、证书临期及防火墙运行异常的告警阈值与统一推送通道。</p>
      </div>

      <div class="nd-ledger-main">
        <el-form
          v-if="monitorDetail.canConfigureLinkAlerts"
          :disabled="savingAlerts"
          label-position="top"
          @submit.prevent="saveAlerts"
        >
          <el-form-item label="统一告警通知通道">
            <el-select
              v-model="alertForm.channelId"
              filterable
              :loading="channelsLoading"
              class="nd-full"
              aria-label="通知通道"
            >
              <el-option label="仅在平台内记录告警事件" :value="0" />
              <el-option v-for="ch in channels" :key="ch.id" :label="ch.name" :value="ch.id" />
            </el-select>
          </el-form-item>

          <div class="nd-grid-3">
            <el-form-item label="CPU 告警阈值 (%)">
              <el-input-number v-model="alertForm.cpuThreshold" :min="0" :max="100" class="nd-full" />
            </el-form-item>
            <el-form-item label="内存告警阈值 (%)">
              <el-input-number v-model="alertForm.memoryThreshold" :min="0" :max="100" class="nd-full" />
            </el-form-item>
            <el-form-item label="温度告警阈值 (°C)">
              <el-input-number v-model="alertForm.temperatureThreshold" :min="0" :max="200" class="nd-full" />
            </el-form-item>
            <el-form-item label="关键口利用率阈值 (%)">
              <el-input-number v-model="alertForm.utilizationThreshold" :min="0" :max="100" class="nd-full" />
            </el-form-item>
            <el-form-item v-if="effectiveDeviceType === 'firewall'" label="VPN 地址池占用阈值 (%)">
              <el-input-number v-model="alertForm.vpnPoolThreshold" :min="0" :max="100" class="nd-full" />
            </el-form-item>
            <el-form-item v-if="effectiveDeviceType === 'firewall'" label="证书临期提醒 (天)">
              <el-input-number v-model="alertForm.certExpireDays" :min="0" :max="365" class="nd-full" />
            </el-form-item>
          </div>

          <div class="nd-checkbox-grid">
            <el-checkbox v-model="alertForm.errorRateEnabled">关键口错包 / 丢包告警</el-checkbox>
            <el-checkbox v-model="alertForm.rebootEnabled">设备意外重启检测</el-checkbox>
            <el-checkbox v-model="alertForm.hardwareEnabled">风扇 / 电源硬件异常</el-checkbox>
            <template v-if="effectiveDeviceType === 'firewall'">
              <el-checkbox v-model="alertForm.unsavedConfigEnabled">存在未保存配置变更提示</el-checkbox>
              <el-checkbox v-model="alertForm.pppoeDownEnabled">PPPoE 拨号中断告警</el-checkbox>
              <el-checkbox v-model="alertForm.publicIpChangeEnabled">外网公网 IP 变更通知</el-checkbox>
              <el-checkbox v-model="alertForm.ipsecDownEnabled">IPsec 隧道中断告警</el-checkbox>
            </template>
          </div>

          <div class="nd-form-footer">
            <el-button class="asset-primary-action" native-type="submit" :loading="savingAlerts">
              保存告警策略
            </el-button>
          </div>
        </el-form>

        <dl v-else class="nd-readonly-dl">
          <div><dt>CPU / 内存阈值</dt><dd>{{ alertForm.cpuThreshold }}% / {{ alertForm.memoryThreshold }}%</dd></div>
          <div><dt>温度 / 关键口利用率</dt><dd>{{ alertForm.temperatureThreshold }} °C / {{ alertForm.utilizationThreshold }}%</dd></div>
        </dl>
      </div>
    </section>

    <section v-if="canManage && !monitorOnly" class="nd-ledger-row is-danger-zone">
      <div class="nd-ledger-aside">
        <h3>删除设备</h3>
        <p>从资产台账中移除该设备，同时清理其采集配置、关键接口标记与历史链路告警事件。</p>
      </div>
      <div class="nd-ledger-main nd-danger-main">
        <el-button type="danger" plain :loading="deleting" @click="confirmDelete">
          删除此网络设备
        </el-button>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance } from 'element-plus'
import { getCredentialOptions, type CredentialOption } from '@/api/credential'
import {
  deleteNetworkDevice,
  updateNetworkDevice,
  type NetworkDevice,
  type NetworkDeviceType
} from '@/api/networkDevice'
import {
  getNetworkVPN,
  listNetworkLinkChannels,
  listVPNPortalProbes,
  saveNetworkAlertPolicy,
  saveNetworkMonitorSettings,
  saveNetworkVPNPortal,
  saveNetworkVPNSettings,
  type NetworkAlertPolicy,
  type NetworkMonitorDetail,
  type NetworkMonitorSettings,
  type NetworkVPNDetail,
  type NetworkVPNSettings
} from '@/api/networkDeviceMonitoring'
import { collectionLabel, collectionTone, timeText } from '@/views/monitor/network-device/presentation'
import { deviceTypeLabels, type NetworkSettingsSection } from './networkDeviceModel'

const props = withDefaults(defineProps<{
  deviceId: number
  assetDevice?: NetworkDevice | null
  monitorDetail?: NetworkMonitorDetail | null
  canManage: boolean
  canBind: boolean
  monitorOnly?: boolean
  focusSection?: NetworkSettingsSection
}>(), {
  assetDevice: null,
  monitorDetail: null,
  monitorOnly: false
})

const emit = defineEmits<{
  'updated-basic': [device: NetworkDevice]
  'updated-monitor': []
  deleted: []
}>()

const deviceTypeOptions = (Object.entries(deviceTypeLabels) as [NetworkDeviceType, string][]).map(
  ([value, label]) => ({ value, label })
)
const effectiveDeviceType = computed<NetworkDeviceType | undefined>(
  () => props.assetDevice?.deviceType ?? props.monitorDetail?.device.deviceType
)
const displayName = computed(() => props.assetDevice?.name || props.monitorDetail?.device.name || '—')
const displayAddress = computed(() => props.assetDevice?.address || props.monitorDetail?.device.address || '—')

// --- Section 1: Basic Asset Form ---
const basicFormRef = ref<FormInstance>()
const basicForm = reactive({
  name: '',
  deviceType: 'switch' as NetworkDeviceType,
  address: '',
  credentialId: undefined as number | undefined,
  remark: ''
})
const basicRules = {
  name: [{ required: true, message: '请输入设备名称', trigger: 'blur' }],
  deviceType: [{ required: true, message: '请选择设备类型', trigger: 'change' }],
  address: [{ required: true, message: '请输入管理地址', trigger: 'blur' }],
  credentialId: [{ required: true, message: '请选择管理凭据', trigger: 'change' }]
}
const savingBasic = ref(false)
const mgmtCreds = ref<CredentialOption[]>([])
const mgmtCredsLoading = ref(false)
const mgmtCredsError = ref(false)
const currentBoundMgmtCred = computed(() => {
  const dev = props.assetDevice
  if (!dev?.credentialId) return undefined
  if (mgmtCreds.value.some(c => c.id === dev.credentialId)) return undefined
  return { id: dev.credentialId, name: dev.credentialName || '当前已绑定凭据' }
})

function syncBasicForm() {
  if (!props.assetDevice) return
  basicForm.name = props.assetDevice.name
  basicForm.deviceType = props.assetDevice.deviceType
  basicForm.address = props.assetDevice.address
  basicForm.credentialId = props.assetDevice.credentialId
  basicForm.remark = props.assetDevice.remark || ''
}

async function loadMgmtCredentials() {
  if (!props.canBind || mgmtCredsLoading.value) return
  mgmtCredsLoading.value = true
  mgmtCredsError.value = false
  try {
    mgmtCreds.value = await getCredentialOptions({ purpose: 'network_device.management' })
  } catch {
    mgmtCredsError.value = true
  } finally {
    mgmtCredsLoading.value = false
  }
}

async function saveBasic() {
  if (!basicFormRef.value || savingBasic.value) return
  const valid = await basicFormRef.value.validate().catch(() => false)
  if (!valid || !basicForm.credentialId) return
  savingBasic.value = true
  try {
    const saved = await updateNetworkDevice(props.deviceId, {
      name: basicForm.name,
      deviceType: basicForm.deviceType,
      address: basicForm.address,
      credentialId: basicForm.credentialId,
      remark: basicForm.remark
    })
    ElMessage.success('设备基础信息已更新')
    emit('updated-basic', saved)
  } catch {
    // Error toast shown by request interceptor.
  } finally {
    savingBasic.value = false
  }
}

// --- Section 2: SNMP Settings ---
const defaultSnmpSettings = (): NetworkMonitorSettings => ({
  enabled: false,
  credentialId: 0,
  port: 161,
  auth: 'SHA',
  privacy: 'AES',
  context: ''
})
const snmpForm = reactive<NetworkMonitorSettings>(defaultSnmpSettings())
const savingSnmp = ref(false)
const snmpCreds = ref<CredentialOption[]>([])
const snmpCredsLoading = ref(false)
const snmpCredsError = ref(false)
const isSnmpV3 = computed(
  () => snmpCreds.value.find(item => item.id === snmpForm.credentialId)?.authMethod === 'snmp_v3'
)

function syncSnmpForm() {
  Object.assign(snmpForm, defaultSnmpSettings(), props.monitorDetail?.settings || {})
}

async function loadSnmpCredentials() {
  if (!props.monitorDetail?.canConfigure || snmpCredsLoading.value) return
  snmpCredsLoading.value = true
  snmpCredsError.value = false
  try {
    snmpCreds.value = await getCredentialOptions({ purpose: 'network_device.snmp' })
  } catch {
    snmpCredsError.value = true
  } finally {
    snmpCredsLoading.value = false
  }
}

async function saveSnmp() {
  if (snmpForm.enabled && (!snmpForm.credentialId || !snmpCreds.value.some(c => c.id === snmpForm.credentialId))) {
    ElMessage.warning('请选择可用的只读 SNMP 凭据')
    return
  }
  savingSnmp.value = true
  try {
    await saveNetworkMonitorSettings(props.deviceId, { ...snmpForm })
    ElMessage.success('SNMP 采集配置已保存')
    emit('updated-monitor')
  } catch {
    // Handled by interceptor.
  } finally {
    savingSnmp.value = false
  }
}

// --- Section 3: Firewall SSH VPN & Portal Probe ---
const vpnDetail = ref<NetworkVPNDetail>()
const vpnLoading = ref(false)
const vpnForm = reactive<NetworkVPNSettings>({
  enabled: false,
  credentialId: 0,
  port: 22,
  fingerprint: ''
})
const savingVpn = ref(false)
const vpnCreds = ref<CredentialOption[]>([])
const vpnCredsLoading = ref(false)
const vpnCredsError = ref(false)

const selectedPortalId = ref<number>(0)
const portalProbes = ref<Awaited<ReturnType<typeof listVPNPortalProbes>>>([])
const portalProbesLoading = ref(false)
const savingPortal = ref(false)

async function loadVpnCredentials() {
  if (vpnCredsLoading.value) return
  vpnCredsLoading.value = true
  vpnCredsError.value = false
  try {
    vpnCreds.value = await getCredentialOptions({ purpose: 'network_device.vpn' })
  } catch {
    vpnCredsError.value = true
  } finally {
    vpnCredsLoading.value = false
  }
}

async function loadVpnSection() {
  if (!props.monitorDetail || effectiveDeviceType.value !== 'firewall') return
  vpnLoading.value = true
  try {
    const res = await getNetworkVPN(props.deviceId)
    vpnDetail.value = res
    Object.assign(vpnForm, { enabled: false, credentialId: 0, port: 22, fingerprint: '' }, res.settings || {})
    if (res.canConfigure) {
      void loadVpnCredentials()
    }
  } catch {
    // Non-fatal on read-only errors.
  } finally {
    vpnLoading.value = false
  }

  selectedPortalId.value = props.monitorDetail.vpnPortal?.id ?? 0
  if (props.monitorDetail.canConfigurePortal) {
    portalProbesLoading.value = true
    try {
      const list = await listVPNPortalProbes()
      const current = props.monitorDetail.vpnPortal
      if (current && !list.some(item => item.id === current.id)) {
        list.push({ id: current.id, name: current.name, target: current.target })
      }
      portalProbes.value = list
    } catch {
      portalProbes.value = []
    } finally {
      portalProbesLoading.value = false
    }
  }
}

async function saveVpn() {
  const fingerprint = vpnForm.fingerprint.trim().replace(/:/g, '')
  if (vpnForm.enabled && (!vpnForm.credentialId || !/^[\da-f]{64}$/i.test(fingerprint))) {
    ElMessage.warning('请选择只读 SSH 凭据并填写 64 位 SHA-256 指纹')
    return
  }
  savingVpn.value = true
  try {
    await saveNetworkVPNSettings(props.deviceId, { ...vpnForm, fingerprint })
    ElMessage.success('防火墙 SSH 采集配置已保存')
    await loadVpnSection()
    emit('updated-monitor')
  } catch {
    // Handled by interceptor.
  } finally {
    savingVpn.value = false
  }
}

async function savePortal() {
  savingPortal.value = true
  try {
    await saveNetworkVPNPortal(props.deviceId, selectedPortalId.value || 0)
    ElMessage.success(selectedPortalId.value ? 'SSL VPN 入口探测已关联' : '已解除入口探测关联')
    emit('updated-monitor')
  } catch {
    // Handled by interceptor.
  } finally {
    savingPortal.value = false
  }
}

// --- Section 4: Alert Policy ---
const defaultAlertPolicy = (): NetworkAlertPolicy => ({
  channelId: 0,
  cpuThreshold: 85,
  memoryThreshold: 85,
  temperatureThreshold: 70,
  utilizationThreshold: 85,
  vpnPoolThreshold: 85,
  certExpireDays: 30,
  errorRateEnabled: true,
  rebootEnabled: true,
  hardwareEnabled: true,
  unsavedConfigEnabled: true,
  pppoeDownEnabled: true,
  publicIpChangeEnabled: true,
  ipsecDownEnabled: true
})
const alertForm = reactive<NetworkAlertPolicy>(defaultAlertPolicy())
const channels = ref<Awaited<ReturnType<typeof listNetworkLinkChannels>>>([])
const channelsLoading = ref(false)
const savingAlerts = ref(false)

function syncAlertForm() {
  const currentChannel = props.monitorDetail?.alertPolicy?.channelId ?? props.monitorDetail?.linkChannelId ?? 0
  Object.assign(alertForm, defaultAlertPolicy(), props.monitorDetail?.alertPolicy || {}, {
    channelId: currentChannel
  })
}

async function loadAlertChannels() {
  if (!props.monitorDetail?.canConfigureLinkAlerts || channelsLoading.value) return
  channelsLoading.value = true
  try {
    const list = await listNetworkLinkChannels()
    if (alertForm.channelId && !list.some(ch => ch.id === alertForm.channelId)) {
      list.push({ id: alertForm.channelId, name: '原告警通道已停用或移除', channelType: '' })
    }
    channels.value = list
  } catch {
    channels.value = []
  } finally {
    channelsLoading.value = false
  }
}

async function saveAlerts() {
  savingAlerts.value = true
  try {
    await saveNetworkAlertPolicy(props.deviceId, { ...alertForm })
    ElMessage.success('告警阈值与通知策略已保存')
    emit('updated-monitor')
  } catch {
    // Handled by interceptor.
  } finally {
    savingAlerts.value = false
  }
}

// --- Section 5: Delete Device ---
const deleting = ref(false)
async function confirmDelete() {
  try {
    await ElMessageBox.confirm(`确认删除网络设备「${displayName.value}」？此操作不可撤销。`, '删除网络设备', {
      type: 'warning',
      confirmButtonText: '确认删除',
      cancelButtonText: '取消'
    })
  } catch {
    return
  }
  deleting.value = true
  try {
    await deleteNetworkDevice(props.deviceId)
    ElMessage.success('网络设备已删除')
    emit('deleted')
  } catch {
    // Handled by interceptor.
  } finally {
    deleting.value = false
  }
}

// --- Scroll & highlight focused section ---
const basicSectionRef = ref<HTMLElement>()
const snmpSectionRef = ref<HTMLElement>()
const vpnSectionRef = ref<HTMLElement>()
const alertsSectionRef = ref<HTMLElement>()
const highlighted = ref<NetworkSettingsSection>()

async function focusRequestedSection(section?: NetworkSettingsSection) {
  if (!section) return
  await nextTick()
  const map: Record<NetworkSettingsSection, HTMLElement | undefined> = {
    basic: basicSectionRef.value,
    snmp: snmpSectionRef.value,
    vpn: vpnSectionRef.value,
    alerts: alertsSectionRef.value
  }
  const target = map[section]
  if (target) {
    highlighted.value = section
    target.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
    window.setTimeout(() => {
      if (highlighted.value === section) highlighted.value = undefined
    }, 1800)
  }
}

watch(() => props.assetDevice, () => {
  syncBasicForm()
  if (props.canBind) void loadMgmtCredentials()
}, { immediate: true })

watch(() => props.monitorDetail, () => {
  syncSnmpForm()
  syncAlertForm()
  if (props.monitorDetail?.canConfigure) void loadSnmpCredentials()
  if (props.monitorDetail?.canConfigureLinkAlerts) void loadAlertChannels()
  selectedPortalId.value = props.monitorDetail?.vpnPortal?.id ?? 0
}, { immediate: true })

watch([() => props.deviceId, effectiveDeviceType, () => Boolean(props.monitorDetail)], () => {
  void loadVpnSection()
}, { immediate: true })

watch(() => props.focusSection, section => {
  void focusRequestedSection(section)
})

onMounted(() => {
  if (props.focusSection) {
    void focusRequestedSection(props.focusSection)
  }
})
</script>

<style scoped>
.nd-settings-ledger {
  margin-bottom: 12px;
}

.nd-ledger-row {
  display: grid;
  grid-template-columns: minmax(220px, 290px) minmax(0, 1fr);
  gap: 20px 28px;
  padding: 20px 22px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  transition: background-color 0.25s ease;
}

.nd-ledger-row:last-child {
  border-bottom: 0;
}

.nd-ledger-row.is-highlighted {
  background-color: #fefce8;
}

.nd-aside-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.nd-ledger-aside h3 {
  margin: 0;
  color: #0f172a;
  font-size: 15px;
  font-weight: 650;
}

.nd-ledger-aside p {
  margin: 6px 0 0;
  color: #64748b;
  font-size: 12.5px;
  line-height: 1.6;
}

.nd-aside-meta {
  margin-top: 8px;
  color: #475569;
  font-size: 12px;
}

.nd-ledger-main {
  min-width: 0;
  max-width: 760px;
}

.nd-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 16px;
}

.nd-grid-3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0 14px;
}

.nd-full {
  width: 100%;
}

.nd-help {
  margin-top: 4px;
  color: #64748b;
  font-size: 12px;
  line-height: 1.5;
}

.nd-help a {
  color: var(--el-color-primary);
}

.nd-form-footer {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}

.nd-checkbox-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(195px, 1fr));
  gap: 8px 16px;
  margin-bottom: 12px;
}

.nd-portal-subform {
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px dashed var(--el-border-color-lighter);
}

.nd-portal-subform h4 {
  margin: 0 0 10px;
  color: #334155;
  font-size: 13.5px;
  font-weight: 600;
}

.nd-readonly-dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px 20px;
  margin: 0;
}

.nd-readonly-dl .nd-span-2 {
  grid-column: 1 / -1;
}

.nd-readonly-dl dt {
  color: #64748b;
  font-size: 12px;
}

.nd-readonly-dl dd {
  margin: 4px 0 0;
  color: #0f172a;
  font-size: 13.5px;
  overflow-wrap: anywhere;
}

.nd-readonly-text {
  margin: 0;
  color: #64748b;
  font-size: 13px;
}

.nd-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.is-danger-zone {
  background: #fffafa;
}

.nd-danger-main {
  display: flex;
  align-items: center;
}

@media (max-width: 900px) {
  .nd-ledger-row {
    grid-template-columns: 1fr;
    gap: 12px;
    padding: 16px;
  }
  .nd-grid-3 {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 580px) {
  .nd-grid-2,
  .nd-grid-3,
  .nd-readonly-dl {
    grid-template-columns: 1fr;
  }
}
</style>
