<template>
  <main class="availability-page">
    <AssetPageHeader title="可用性监控">
      <template #icon><el-icon><Monitor /></el-icon></template>
      <template #actions>
        <el-button @click="openMaintenance()">维护窗口</el-button>
        <AvailabilityManagement :hosts="hosts" :monitors="monitors" :admin="isAdmin" @changed="loadOptions">
          <el-dropdown-item @click="groupsVisible = true">分组管理</el-dropdown-item>
          <el-dropdown-item @click="fileInput?.click()">导入配置</el-dropdown-item>
          <el-dropdown-item @click="downloadConfig">导出配置</el-dropdown-item>
        </AvailabilityManagement>
        <el-button class="asset-primary-action" :icon="Plus" @click="openEditor()">新建监控</el-button>
      </template>
    </AssetPageHeader>

    <section class="asset-table-panel" aria-label="可用性监控列表">
      <div class="status-summary">
        <button
          v-for="item in summary"
          :key="item.key"
          type="button"
          class="summary-item"
          :aria-pressed="filters.status === item.key"
          @click="filters.status = filters.status === item.key ? '' : item.key"
        >
          <span :class="['status-dot', item.key || 'total']" aria-hidden="true" />
          <span>{{ item.label }}</span>
          <strong>{{ item.count }}</strong>
        </button>
      </div>
      <div class="asset-filter-bar asset-filter-bar--inline">
        <div class="asset-filter-fields">
          <el-input v-model="filters.keyword" class="asset-filter-search" placeholder="搜索名称、目标或标签" clearable :prefix-icon="Search" aria-label="搜索监控" />
          <el-select v-model="filters.groupId" class="asset-filter-select" placeholder="全部分组" clearable aria-label="筛选分组">
            <el-option v-for="group in groups" :key="group.id" :label="group.name" :value="group.id" />
          </el-select>
          <el-select v-model="filters.type" class="asset-filter-select" placeholder="全部类型" clearable aria-label="筛选类型">
            <el-option-group v-for="group in availabilityTypeGroups" :key="group.label" :label="group.label">
              <el-option v-for="type in group.types" :key="type.value" :label="type.label" :value="type.value" />
            </el-option-group>
          </el-select>
          <el-select v-model="filters.status" class="asset-filter-select" placeholder="全部状态" clearable aria-label="筛选状态">
            <el-option v-for="state in states" :key="state.key" :label="state.label" :value="state.key" />
          </el-select>
        </div>
        <div class="asset-filter-actions">
          <el-button :loading="loading" :icon="Refresh" @click="load()">刷新</el-button>
        </div>
      </div>
      <div v-if="selected.length" class="bulk-actions"><span>已选 {{ selected.length }} 项</span><el-button size="small" @click="batchEnabled(true)">启用</el-button><el-button size="small" @click="batchEnabled(false)">暂停</el-button><el-button size="small" @click="openMaintenance()">设置维护</el-button><el-button size="small" @click="endMaintenance()">结束维护</el-button></div>
      <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon />
      <el-table v-loading="loading" class="asset-list-table availability-table" :data="filtered" row-key="id" empty-text="暂无监控，点击新建监控添加目标" @selection-change="selected = $event">
        <el-table-column type="selection" width="42" :selectable="(row: AvailabilityMonitor) => row.canEdit" />
        <el-table-column label="监控名称 / 目标" min-width="235"><template #default="{ row }"><button class="monitor-link" @click="openDetail(row.id)">{{ row.name }}</button><div class="target-text" :title="row.target">{{row.target}}</div></template></el-table-column>
        <el-table-column label="探测位置" min-width="135" show-overflow-tooltip><template #default="{row}">{{row.location}}</template></el-table-column>
 <el-table-column label="类型" width="120"><template #default="{ row }">{{ typeName(row.type) }}</template></el-table-column>
        <el-table-column label="状态" width="95"><template #default="{ row }"><el-tag :title="`最近检测：${formatTime(row.lastCheck)}`" :type="tagType(row.status)" effect="light">{{ stateName(row.status) }}</el-tag></template></el-table-column>
        <el-table-column label="最近 24 小时" min-width="185"><template #default="{ row }"><div class="heartbeat" :aria-label="`${row.name} 最近 24 小时检测记录`"><span v-for="(bar, i) in row.bars" :key="i" :class="['heartbeat-bar', bar.status]" :title="`${formatTime(bar.start)} 至 ${formatTime(bar.end)} ${stateName(bar.status)}`" /></div></template></el-table-column>
        <el-table-column label="响应时间" width="110"><template #default="{ row }">{{ latency(row.responseTime) }}</template></el-table-column>
        <el-table-column label="24h 可用率" width="105"><template #default="{ row }">{{ percent(row.stats.uptime) }}</template></el-table-column>

        <el-table-column label="操作" width="185" fixed="right">
          <template #default="{ row }">
            <div class="asset-row-actions">
              <el-button link type="primary" @click="openDetail(row.id)">详情</el-button>
              <el-button link type="primary" :disabled="!row.canEdit" @click="openEditor(row)">编辑</el-button>
              <el-dropdown v-if="row.canEdit" @command="(action: string) => rowAction(row, action)">
                <el-button link type="primary">更多<el-icon><ArrowDown /></el-icon></el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="clone" :disabled="!row.canEdit">复制</el-dropdown-item>
                  <el-dropdown-item command="check" :disabled="!row.enabled || row.status === 'maintenance'">立即检测</el-dropdown-item>
                    <el-dropdown-item command="toggle">{{ row.enabled ? '暂停' : '启用' }}</el-dropdown-item>
                    <el-dropdown-item command="maintenance">维护窗口</el-dropdown-item>
                    <el-dropdown-item v-if="row.type==='push'" command="push">上报令牌</el-dropdown-item>
                    <el-dropdown-item command="delete" divided>删除</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </template>
        </el-table-column>
      </el-table>
      <footer class="asset-table-footer"><span class="asset-table-total">共 {{ filtered.length }} 项</span></footer>
    </section>

    <el-drawer v-model="editorVisible" :title="form.id ? '编辑监控' : '新建监控'" size="min(720px, 96vw)" destroy-on-close>
      <el-form ref="formRef" :model="form" label-position="top" class="monitor-form" @submit.prevent="save">
        <el-form-item label="监控名称" prop="name" :rules="[{ required: true, message: '请输入监控名称', trigger: 'blur' }]"><el-input v-model="form.name" maxlength="200" /></el-form-item>
        <div class="form-grid"><el-form-item label="监控类型"><el-select v-model="form.type" @change="changeType"><el-option-group v-for="g in availabilityTypeGroups" :key="g.label" :label="g.label"><el-option v-for="t in g.types" :key="t.value" :label="t.label" :value="t.value" /></el-option-group></el-select></el-form-item><el-form-item label="分组"><el-select v-model="form.groupId" clearable @clear="form.groupId = 0"><el-option label="未分组" :value="0" /><el-option v-for="g in groups" :key="g.id" :label="g.name" :value="g.id" /></el-select></el-form-item></div>
        <el-form-item v-if="!['manual','group'].includes(form.type)" :label="targetLabel" prop="target" :rules="[{ required: true, message: '请输入检测目标', trigger: 'blur' }]"><el-input v-model="form.target" :placeholder="targetPlaceholder" /></el-form-item>
        <AvailabilityTypeFields :form="form" :monitors="monitors" />
 <el-form-item v-if="!availabilityPassive(form.type)" label="探测位置"><el-select v-model="form.probeNodeId" filterable><el-option v-if="!availabilityAgentOnly(form.type)" :value="0" label="OpsHub 服务端" /><el-option v-for="n in probeNodes.filter(n=>(n.enabled||n.id===form.probeNodeId)&&(form.type!=='pm2'||n.osType==='linux'))" :key="n.id" :value="n.id!" :label="`${n.name} · ${n.location || '未分配机房'}${n.online ? '' : '（离线）'}`" /></el-select></el-form-item>
 <div class="form-grid"><el-form-item label="关联主机"><el-select v-model="form.hostId" filterable clearable @clear="form.hostId = 0"><el-option label="未关联" :value="0" /><el-option v-for="h in hosts" :key="h.id" :label="`${h.name || h.ip} · ${h.ip || h.primaryPrivateIp || ''}`" :value="h.id" /></el-select></el-form-item><el-form-item label="标签"><el-input v-model="form.tags" placeholder="生产、业务名称" maxlength="500" /></el-form-item></div>
        <div v-if="form.type!=='manual'" class="form-grid"><el-form-item label="检测间隔（秒）"><el-input-number v-model="form.interval" :min="10" :max="86400" /></el-form-item><el-form-item label="超时（秒）"><el-input-number v-model="form.timeout" :min="1" :max="Math.min(120, form.interval)" /></el-form-item><el-form-item label="连续失败次数"><el-input-number v-model="form.failureThreshold" :min="1" :max="100" /></el-form-item><el-form-item label="恢复成功次数"><el-input-number v-model="form.recoveryThreshold" :min="1" :max="100" /></el-form-item></div>
        <div class="switch-row"><span>启用监控</span><el-switch v-model="form.enabled" /></div>
        <div class="switch-row"><span>告警通知</span><el-switch v-model="form.notify" /></div>
        <template v-if="form.notify"><el-form-item label="告警通道"><el-select v-model="form.channelIds" multiple placeholder="选择现有告警通道"><el-option v-for="c in channels" :key="c.id" :label="c.name" :value="c.id" /></el-select></el-form-item><div class="form-grid"><el-form-item label="重复提醒间隔（秒，0 为不重复）"><el-input-number v-model="form.repeatInterval" :min="0" :max="604800" /></el-form-item><el-form-item label="恢复通知"><el-switch v-model="form.notifyRecovery" /></el-form-item></div></template>
        <el-form-item v-if="supportsCredential" label="认证凭据"><el-select v-model="form.credentialId" clearable filterable @clear="form.credentialId=0"><el-option label="无需认证" :value="0" /><el-option v-for="c in compatibleCredentials" :key="c.id" :label="`${c.name} · ${c.authMethod}`" :value="c.id" /></el-select></el-form-item>
 <el-form-item label="上游服务"><el-select v-model="form.dependencies" multiple filterable><el-option v-for="m in monitors.filter(m=>m.id!==form.id)" :key="m.id" :label="m.name" :value="m.id" /></el-select></el-form-item>
 <AvailabilityScheduleFields :schedule="form.maintenanceSchedule" />
 <AvailabilityConnectionFields :form="form" :credentials="credentials" />
 <el-collapse v-if="availabilityHasRequest(form.type)" class="advanced-config"><el-collapse-item title="请求高级配置" name="http">
          <div v-if="['http','http_keyword','http_json'].includes(form.type)" class="form-grid"><el-form-item label="请求方法"><el-select v-model="form.method"><el-option v-for="m in ['GET','HEAD','POST','PUT','PATCH','DELETE','OPTIONS']" :key="m" :label="m" :value="m" /></el-select></el-form-item><el-form-item label="允许状态码"><el-input v-model="form.acceptedCodes" placeholder="200-399" /></el-form-item></div>
          <div class="form-grid"><el-form-item label="验证 TLS 证书"><el-switch v-model="form.verifyTLS" /></el-form-item><el-form-item label="证书提前提醒（天，0 为关闭）"><el-input-number v-model="form.sslWarningDays" :min="0" :max="365" /></el-form-item><el-form-item label="响应时间阈值（毫秒，0 为关闭）"><el-input-number v-model="form.responseThreshold" :min="0" :max="120000" /></el-form-item></div>
          <el-checkbox v-if="existingRequest && !['rabbitmq','rabbitmq_queue'].includes(form.type)" v-model="replaceRequest">替换已保存的请求头和请求体</el-checkbox>
          <template v-if="(!existingRequest || replaceRequest) && !['rabbitmq','rabbitmq_queue'].includes(form.type)"><el-form-item label="请求头（JSON）"><el-input v-model="headersText" type="textarea" :rows="3" placeholder='{"Accept":"application/json"}' /></el-form-item><el-form-item label="请求体"><el-input v-model="bodyText" type="textarea" :rows="4" /></el-form-item></template>
        </el-collapse-item></el-collapse>
      </el-form>
      <template #footer><el-button @click="editorVisible = false">取消</el-button><el-button type="primary" :loading="saving" @click="save">保存监控</el-button></template>
    </el-drawer>

    <el-drawer v-model="detailVisible" :title="detail?.monitor.name || '监控详情'" size="min(1100px, 96vw)" destroy-on-close @closed="closeDetail">
      <div v-if="detail" v-loading="detailLoading" class="monitor-detail">
        <div class="detail-heading"><div><el-tag :type="tagType(detail.monitor.status)">{{ stateName(detail.monitor.status) }}</el-tag><span class="detail-target">{{ detail.monitor.target }}</span></div><el-radio-group v-model="detailWindow" size="small" @change="loadDetail()"><el-radio-button value="24h">24 小时</el-radio-button><el-radio-button value="7d">7 天</el-radio-button><el-radio-button value="30d">30 天</el-radio-button></el-radio-group></div>
        <div class="detail-metrics"><div><span>响应时间</span><strong>{{ latency(detail.monitor.responseTime) }}</strong></div><div><span>周期可用率</span><strong>{{ percent(detail.stats.uptime) }}</strong></div><div><span>周期故障</span><strong>{{ detail.stats.alerts }} 次</strong></div><div><span>离线时长</span><strong>{{ duration(detail.stats.offlineSeconds) }}</strong></div></div>
        <div class="detail-period">{{ formatTime(detail.start) }} 至 {{ formatTime(detail.end) }}</div>
        <div ref="chartElement" class="latency-chart" role="img" aria-label="检测响应时间趋势" />
        <el-descriptions :column="2" border><el-descriptions-item label="探测位置">{{detail.monitor.location}}</el-descriptions-item><el-descriptions-item label="检测类型">{{typeName(detail.monitor.type)}}</el-descriptions-item><el-descriptions-item v-if="detail.monitor.observed" label="检测值">{{detail.monitor.observed}}</el-descriptions-item><el-descriptions-item v-if="detail.monitor.value!=null" label="检测数值">{{detail.monitor.value}} 条</el-descriptions-item><el-descriptions-item v-if="detail.monitor.maintenanceSchedule?.enabled" label="周期维护">{{detail.monitor.maintenanceSchedule.timezone}} {{detail.monitor.maintenanceSchedule.start}} / {{detail.monitor.maintenanceSchedule.durationMinutes}} 分钟</el-descriptions-item><el-descriptions-item label="告警条件">连续 {{ detail.monitor.failureThreshold }} 次失败</el-descriptions-item><el-descriptions-item label="恢复条件">连续 {{ detail.monitor.recoveryThreshold }} 次成功</el-descriptions-item><el-descriptions-item label="检测间隔">{{ detail.monitor.interval }} 秒</el-descriptions-item><el-descriptions-item label="本次启用">{{ formatTime(detail.monitor.enabledAt) }}</el-descriptions-item><el-descriptions-item label="最近检测">{{ formatTime(detail.monitor.lastCheck) }}</el-descriptions-item><el-descriptions-item label="检测结果">{{ detail.monitor.message || '等待检测' }}</el-descriptions-item><el-descriptions-item v-if="detail.monitor.sslExpiry" label="证书到期">{{ formatTime(detail.monitor.sslExpiry) }}</el-descriptions-item><el-descriptions-item label="维护窗口">{{ detail.monitor.maintenanceStart ? `${formatTime(detail.monitor.maintenanceStart)} 至 ${formatTime(detail.monitor.maintenanceEnd)}` : '未设置' }}</el-descriptions-item></el-descriptions>
        <el-alert v-if="detail.monitor.suppressedBy?.length" :title="`通知已由上游服务抑制：${detail.monitor.suppressedBy.join('、')}`" type="warning" :closable="false" />
 <el-tabs v-model="detailTab" class="detail-tabs">
          <el-tab-pane :label="`故障记录（${detail.incidentTotal}）`" name="incidents"><el-table :data="detail.incidents" empty-text="本周期无故障"><el-table-column label="状态" width="95"><template #default="{ row }"><el-tag :type="row.status === 'firing' ? 'danger' : row.status === 'resolved' ? 'success' : 'info'">{{ row.status === 'firing' ? '故障中' : row.status === 'resolved' ? '已恢复' : '已关闭' }}</el-tag></template></el-table-column><el-table-column label="发现时间" min-width="170"><template #default="{ row }">{{ formatTime(row.startedAt) }}</template></el-table-column><el-table-column label="恢复／关闭时间" min-width="170"><template #default="{ row }">{{ formatTime(row.recoveredAt || row.closedAt) }}</template></el-table-column><el-table-column label="持续时间" width="130"><template #default="{ row }">{{ duration(row.durationSeconds) }}</template></el-table-column><el-table-column label="原因" min-width="180"><template #default="{ row }">{{ row.closeReason || row.reason }}</template></el-table-column></el-table></el-tab-pane>
          <el-tab-pane label="检测记录" name="checks"><el-table :data="detail.checks" empty-text="本周期暂无检测"><el-table-column label="检测时间" min-width="175"><template #default="{ row }">{{ formatTime(row.checkedAt) }}</template></el-table-column><el-table-column label="结果" width="105"><template #default="{ row }"><el-tag :type="tagType(row.status)">{{ stateName(row.status) }}</el-tag></template></el-table-column><el-table-column label="响应时间" width="120"><template #default="{ row }">{{ latency(row.responseTime) }}</template></el-table-column><el-table-column label="状态码" width="100"><template #default="{ row }">{{ row.statusCode || '—' }}</template></el-table-column><el-table-column prop="location" label="探测位置" min-width="150" /><el-table-column prop="message" label="检测结果" min-width="200" /></el-table><el-pagination v-model:current-page="checkPage" :page-size="30" :total="detail.checkTotal" layout="prev, pager, next, total" @current-change="loadDetail(false)" /></el-tab-pane>
          <el-tab-pane label="启停与变更记录" name="events"><el-table :data="detail.events" empty-text="本周期无变更"><el-table-column label="时间" min-width="180"><template #default="{ row }">{{ formatTime(row.occurredAt) }}</template></el-table-column><el-table-column label="操作" width="120"><template #default="{ row }">{{ eventName(row.action) }}</template></el-table-column><el-table-column prop="revision" label="版本" width="80" /><el-table-column prop="summary" label="内容" /></el-table></el-tab-pane>
        </el-tabs>
      </div>
      <el-alert v-if="detailError" :title="detailError" type="error" :closable="false" />
    </el-drawer>

    <el-dialog v-model="groupsVisible" title="分组管理" width="min(560px, 95vw)"><div class="group-create"><el-input v-model="groupName" placeholder="分组名称" maxlength="100" @keyup.enter="addGroup" /><el-button type="primary" @click="addGroup">添加分组</el-button></div><el-table :data="groups" empty-text="暂无分组"><el-table-column prop="name" label="分组名称" /><el-table-column label="操作" width="90"><template #default="{ row }"><el-button link type="danger" @click="removeGroup(row)">删除</el-button></template></el-table-column></el-table></el-dialog>
    <el-dialog v-model="maintenanceVisible" title="维护窗口" width="min(620px, 95vw)"><el-form label-position="top"><el-form-item label="监控项"><el-select v-model="maintenanceIds" multiple filterable><el-option v-for="m in monitors.filter(m => m.canEdit)" :key="m.id" :label="m.name" :value="m.id" /></el-select></el-form-item><el-form-item label="维护时间"><el-date-picker v-model="maintenanceRange" type="datetimerange" start-placeholder="开始时间" end-placeholder="结束时间" style="width:100%" /></el-form-item></el-form><template #footer><el-button @click="applyMaintenance(true)">清除维护窗口</el-button><el-button type="primary" :loading="saving" @click="applyMaintenance(false)">保存维护窗口</el-button></template></el-dialog>
    <el-dialog v-model="pushVisible" title="心跳上报令牌" width="min(760px,96vw)" @closed="pushCommand=''"><el-alert title="令牌仅显示一次，重新生成后旧令牌失效。" type="warning" :closable="false" /><el-input v-model="pushCommand" type="textarea" :rows="6" readonly style="margin-top:18px" /><template #footer><el-button type="primary" @click="pushVisible=false">完成</el-button></template></el-dialog>
    <input ref="fileInput" type="file" accept=".json,application/json" class="file-input" @change="readImport" />
    <el-dialog v-model="importVisible" title="导入监控配置" width="min(900px, 96vw)"><el-alert title="通知默认关闭；凭据和探测节点需在导入后绑定。" type="info" :closable="false" /><el-alert v-for="warning in importWarnings" :key="warning" :title="warning" type="warning" :closable="false" /><el-table :data="importPreview"><el-table-column prop="name" label="监控名称" min-width="160" /><el-table-column prop="type" label="类型" width="80" /><el-table-column prop="target" label="检测目标" min-width="220" show-overflow-tooltip /><el-table-column prop="groupName" label="分组" width="120" /><el-table-column label="导入状态" width="100"><template #default="{ row }">{{ row.exists ? '已存在，跳过' : row.enabled ? '启用' : '暂停' }}</template></el-table-column></el-table><template #footer><el-button @click="importVisible = false">取消</el-button><el-button type="primary" :loading="saving" @click="confirmImport">确认导入</el-button></template></el-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance } from 'element-plus'
import { ArrowDown, Monitor, Plus, Refresh, Search } from '@element-plus/icons-vue'
import * as echarts from 'echarts'
import { getHostList } from '@/api/host'
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import AvailabilityTypeFields from './AvailabilityTypeFields.vue'
import AvailabilityConnectionFields from './AvailabilityConnectionFields.vue'
import AvailabilityScheduleFields from './AvailabilityScheduleFields.vue'
import AvailabilityManagement from './AvailabilityManagement.vue'
import { cloneAvailability,availabilityTypeGroups,availabilityAgentOnly,availabilityPassive,batchAvailability, checkAvailability, createAvailabilityGroup, deleteAvailability, deleteAvailabilityGroup, getAvailability, getAvailabilityGroups, getAvailabilityOptions, importAvailability, listAvailability, newAvailabilityConfig, parseKumaExport, saveAvailability, type AvailabilityConfig, type AvailabilityDetail, type AvailabilityGroup, type AvailabilityImportEntry, type AvailabilityMonitor, availabilityTypes, availabilityHasRequest, newAvailabilityOptions, newAvailabilitySchedule, listAvailabilityNodes, exportAvailability, rotateAvailabilityPushToken, type AvailabilityNode } from '@/api/availability'

const monitors = ref<AvailabilityMonitor[]>([]), groups = ref<AvailabilityGroup[]>([])
const route = useRoute(), router = useRouter()
const channels = ref<{ id: number; name: string }[]>([]), credentials = ref<{ id: number; name: string; authMethod: string; category: string; targetType: string }[]>([]), hosts = ref<any[]>([]), probeNodes=ref<AvailabilityNode[]>([]), isAdmin=ref(false)
const loading = ref(false), saving = ref(false), loadError = ref(''), selected = ref<AvailabilityMonitor[]>([])
const filters = reactive({ keyword: '', type: '', groupId: undefined as number | undefined, status: '' })
const states = [{ key: 'normal', label: '正常' }, { key: 'abnormal', label: '异常' }, { key: 'pending', label: '待确认' }, { key: 'paused', label: '暂停' }, { key: 'maintenance', label: '维护' }, { key: 'unknown', label: '待检测' }]
const summary = computed(() => [{ key: '', label: '全部', count: monitors.value.length }, ...states.filter(s => ['normal','abnormal','paused','maintenance'].includes(s.key)).map(s => ({ ...s, count: monitors.value.filter(m => m.status === s.key).length })), { key: 'pending', label: '待确认', count: monitors.value.filter(m => m.status === 'pending' || m.status === 'unknown').length }])
const filtered = computed(() => monitors.value.filter(m => (!filters.keyword || `${m.name} ${m.target} ${m.tags}`.toLowerCase().includes(filters.keyword.toLowerCase())) && (!filters.type || m.type === filters.type) && (!filters.groupId || m.groupId === filters.groupId) && (!filters.status || m.status === filters.status || filters.status === 'pending' && m.status === 'unknown')))
const stateName = (s: string) => states.find(x => x.key === s)?.label || s
const tagType = (s: string): 'success' | 'danger' | 'warning' | 'info' => s === 'normal' ? 'success' : s === 'abnormal' ? 'danger' : s === 'pending' || s === 'maintenance' ? 'warning' : 'info'
const typeName = (s: string) => availabilityTypes.find(t=>t.value===s)?.label || s
const eventName = (s: string) => ({ created: '创建', enabled: '启用', paused: '暂停', updated: '配置变更', deleted: '删除', maintenance: '进入维护' }[s] || s)
const formatTime = (v?: string | null) => { if (!v) return '—'; const d = new Date(v); return Number.isNaN(d.getTime()) ? '—' : d.toLocaleString('sv-SE', { hour12: false }) }
const latency = (v: number | null | undefined) => v == null ? '—' : `${v.toFixed(v < 10 ? 2 : 1)} ms`
const percent = (v: number | null | undefined) => v == null ? '—' : `${v.toFixed(2)}%`
const duration = (n: number) => { n = Math.max(0, Math.floor(n)); return n >= 86400 ? `${Math.floor(n / 86400)} 天 ${Math.floor(n % 86400 / 3600)} 小时` : n >= 3600 ? `${Math.floor(n / 3600)} 小时 ${Math.floor(n % 3600 / 60)} 分钟` : n >= 60 ? `${Math.floor(n / 60)} 分钟 ${n % 60} 秒` : `${n} 秒` }
const errorText = (e: any) => e?.message || '操作失败，请稍后重试'
let poll: ReturnType<typeof setInterval> | undefined, refreshTimer: ReturnType<typeof setTimeout> | undefined, disposed = false
async function load(silent = false) { if (loading.value) return; if (!silent) loading.value = true; try { const data = await listAvailability(); if (!disposed) { monitors.value = data.list || []; loadError.value = '' } } catch (e) { loadError.value = errorText(e) } finally { loading.value = false } }
async function loadOptions() { const results = await Promise.allSettled([getAvailabilityGroups(), getAvailabilityOptions(), getHostList({ page: 1, pageSize: 1000 }),listAvailabilityNodes()]); if (results[0].status === 'fulfilled') groups.value = results[0].value || []; if (results[1].status === 'fulfilled') { channels.value = results[1].value.channels || []; credentials.value = results[1].value.credentials || []; isAdmin.value=!!results[1].value.admin } if (results[2].status === 'fulfilled') hosts.value = results[2].value.list || []; if(results[3].status==='fulfilled')probeNodes.value=results[3].value || [] }
const form = reactive<AvailabilityConfig>(newAvailabilityConfig()), formRef = ref<FormInstance>(), editorVisible = ref(false), headersText = ref(''), bodyText = ref(''), existingRequest = ref(false), replaceRequest = ref(false)
function openEditor(row?: AvailabilityMonitor) { Object.keys(form).forEach(k => delete (form as any)[k]); Object.assign(form, newAvailabilityConfig(), row ? JSON.parse(JSON.stringify(row)) : {}); form.options={...newAvailabilityOptions(),...(row?.options||{})};form.maintenanceSchedule={...newAvailabilitySchedule(),...(row?.maintenanceSchedule||{})};if(!form.maintenanceSchedule.weekdays?.length)form.maintenanceSchedule.weekdays=[0,1,2,3,4,5,6];form.dependencies=row?.dependencies||[];existingRequest.value = Boolean(row?.requestConfigured); replaceRequest.value = false; headersText.value = ''; bodyText.value = ''; editorVisible.value = true; void loadOptions() }
function changeType() { form.method='GET';form.credentialId = 0;form.options=newAvailabilityOptions();if(availabilityPassive(form.type))form.probeNodeId=0;if(availabilityAgentOnly(form.type)){form.probeNodeId=probeNodes.value.find(n=>n.enabled)?.id||0;}else if(['mysql','postgres','sqlserver','oracle'].includes(form.type)){form.options.expected='1'} existingRequest.value = false; replaceRequest.value = true; headersText.value = ''; bodyText.value = '' }
async function save() { if(availabilityPassive(form.type)&&form.type!=='push')form.target=form.name; if (!await formRef.value?.validate().catch(() => false)) return; if (form.notify && !form.channelIds.length) { ElMessage.warning('请选择告警通道'); return } saving.value = true; try { const payload = { ...form, groupId: form.groupId || 0, hostId: form.hostId || 0, credentialId: form.credentialId || 0 }; delete payload.request; if (availabilityHasRequest(payload.type) && (!existingRequest.value || replaceRequest.value)) { const headers = headersText.value.trim() ? JSON.parse(headersText.value) : {}; if (!headers || typeof headers !== 'object' || Array.isArray(headers) || Object.values(headers).some(v => typeof v !== 'string')) throw new Error('请求头应为字符串键值组成的 JSON 对象'); payload.request = { headers, body: bodyText.value } } await saveAvailability(payload); ElMessage.success('监控已保存'); editorVisible.value = false; await load() } catch (e) { ElMessage.error(errorText(e)) } finally { saving.value = false } }
async function rowAction(row: AvailabilityMonitor, action: string) { try { if(action==='clone'){const out=await cloneAvailability(row.id);await load();const copy=monitors.value.find(m=>m.id===out.id);if(copy)openEditor(copy);ElMessage.success('副本已创建并暂停')}else if (action === 'check') { await checkAvailability(row.id); ElMessage.success('已安排检测'); refreshTimer = setTimeout(() => load(true), 2000) } else if (action === 'toggle') { await batchAvailability({ ids: [row.id], enabled: !row.enabled }); await load() } else if (action === 'maintenance') openMaintenance(row); else if(action==='push')await showPush(row); else if (action === 'delete') { await ElMessageBox.confirm(`删除监控“${row.name}”？`, '删除监控', { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }); await deleteAvailability(row.id); ElMessage.success('监控已删除'); await load() } } catch (e) { if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e)) } }
async function batchEnabled(enabled: boolean) { if (!selected.value.length) return; try { await batchAvailability({ ids: selected.value.map(m => m.id), enabled }); await load() } catch (e) { ElMessage.error(errorText(e)) } }
const supportsCredential=computed(()=>!['ping','tcp','dns','push','ntp','docker','system_service','pm2','group','manual','browser'].includes(form.type))
const compatibleCredentials=computed(()=>credentials.value.filter(c=>{
 if(['http','http_keyword','http_json','websocket'].includes(form.type))return ['basic','bearer','oauth2','x509'].includes(c.authMethod)
 if(['rabbitmq','rabbitmq_queue'].includes(form.type))return c.authMethod==='basic'&&c.category==='middleware'&&c.targetType==='rabbitmq'
 if(['kafka','kafka_lag','kafka_producer'].includes(form.type))return c.targetType==='kafka'&&c.authMethod==='sasl_plain'
 if(form.type==='sftp')return c.category==='host'&&['password','ssh_key'].includes(c.authMethod)
 if(form.type==='snmp')return c.targetType==='snmp'&&c.authMethod===(form.options.snmpVersion==='3'?'snmp_v3':'snmp_community')
 if(['mqtt','smtp'].includes(form.type))return c.targetType===form.type&&c.authMethod==='basic'
 if(form.type==='grpc')return ['basic','bearer','oauth2','x509'].includes(c.authMethod)
 if(form.type==='redis')return c.targetType==='redis'&&['redis_password','redis_acl'].includes(c.authMethod)
 return c.targetType===(form.type==='postgres'?'postgresql':form.type)&&c.authMethod==='db_password'
}))
const targetLabel=computed(()=>({push:'心跳任务标识',websocket:'WebSocket 地址',docker:'容器名称或 ID',system_service:'服务名称',pm2:'PM2 进程名称',dns:'查询域名'}[form.type]||(['http','http_keyword','http_json','rabbitmq','rabbitmq_queue','browser'].includes(form.type)?'请求地址':['ping'].includes(form.type)?'IP 或主机名':'主机与端口')))
const targetPlaceholder=computed(()=>({push:'backup-daily',websocket:'wss://example.com/ws',docker:'rabbitmq',system_service:'nginx.service',pm2:'api-server',dns:'example.com',ping:'192.168.1.12'}[form.type]||(['http','http_keyword','http_json','rabbitmq','rabbitmq_queue','browser'].includes(form.type)?'https://example.com':'192.168.1.12:'+({ntp:123,sftp:22,smtp:587,mqtt:1883,snmp:161,sqlserver:1433,mongodb:27017,oracle:1521,grpc:50051,postgres:5432,redis:6379,kafka:9092,kafka_lag:9092,kafka_producer:9092}[form.type]||3306))))
const pushVisible=ref(false),pushCommand=ref('')
async function showPush(row:AvailabilityMonitor){if(row.pushTokenConfigured)await ElMessageBox.confirm('重新生成后，旧的上报令牌立即失效。','重新生成令牌',{confirmButtonText:'重新生成',cancelButtonText:'取消',type:'warning'});const data=await rotateAvailabilityPushToken(row.id);pushCommand.value=[`curl -X POST '${location.origin}${data.endpoint}'`,`  -H 'Authorization: Bearer ${data.token}'`,"  -H 'Content-Type: application/json'",`  -d '{"status":"up"}'`].join(' \\'+String.fromCharCode(10));pushVisible.value=true}
async function downloadConfig(){try{const data=await exportAvailability();const blob=new Blob([JSON.stringify(data,null,2)],{type:'application/json'}),url=URL.createObjectURL(blob),link=document.createElement('a');link.href=url;link.download=`opshub-availability-${new Date().toISOString().slice(0,10)}.json`;link.click();URL.revokeObjectURL(url)}catch(e){ElMessage.error(errorText(e))}}
const detailVisible = ref(false), detailLoading = ref(false), detail = ref<AvailabilityDetail | null>(null), detailWindow = ref('24h'), detailTab = ref('incidents'), detailError = ref(''), detailID = ref(0), checkPage = ref(1), chartElement = ref<HTMLElement>()
let chart: echarts.ECharts | undefined, chartObserver: ResizeObserver | undefined
async function openDetail(id: number) {
  detailID.value = id
  detail.value = null
  detailError.value = ''
  detailWindow.value = '24h'
  detailTab.value = 'incidents'
  detailVisible.value = true
  await loadDetail()
}
function closeDetail() {
  disposeChart()
  if (route.query.monitorId != null && route.path === '/monitor/domain') {
    const query = { ...route.query }
    delete query.monitorId
    void router.replace({ query })
  }
}
watch(() => route.query.monitorId, value => {
  if (route.path !== '/monitor/domain' || typeof value !== 'string') return
  const id = Number(value)
  if (Number.isSafeInteger(id) && id > 0) void openDetail(id)
}, { immediate: true })
watch(() => route.query.prefillCreate, value => {
  const flag = Array.isArray(value) ? value[0] : value
  if (route.path !== '/monitor/domain' || flag !== '1') return
  const qStr = (k: string) => {
    const v = Array.isArray(route.query[k]) ? route.query[k][0] : route.query[k]
    return typeof v === 'string' ? v.trim() : ''
  }
  const pType = qStr('prefillType')
  const pTarget = qStr('prefillTarget')
  const pName = qStr('prefillName')
  openEditor()
  if (pType && availabilityTypes.some(t => t.value === pType)) {
    form.type = pType as any
    changeType()
  }
  if (pTarget) form.target = pTarget
  if (pName) form.name = pName
  const nextQuery = { ...route.query }
  delete nextQuery.prefillCreate
  delete nextQuery.prefillType
  delete nextQuery.prefillTarget
  delete nextQuery.prefillName
  void router.replace({ query: nextQuery })
}, { immediate: true })
async function loadDetail(reset = true) { if (!detailID.value) return; if (reset) checkPage.value = 1; const id = detailID.value; detailLoading.value = true; try { const data = await getAvailability(id, detailWindow.value, checkPage.value); if (id !== detailID.value || !detailVisible.value) return; detail.value = data; detailError.value = ''; await nextTick(); renderChart() } catch (e) { detailError.value = errorText(e) } finally { detailLoading.value = false } }
function renderChart() { if (!chartElement.value || !detail.value) return; if (!chart || chart.getDom() !== chartElement.value) { disposeChart(); chart = echarts.init(chartElement.value); chartObserver = new ResizeObserver(() => chart?.resize()); chartObserver.observe(chartElement.value) } chart.setOption({ animation: false, color: ['#409eff'], grid: { left: 55, right: 18, top: 22, bottom: 34 }, tooltip: { trigger: 'axis', valueFormatter: (v: any) => v == null ? '—' : `${Number(v).toFixed(2)} ms` }, xAxis: { type: 'time', axisLine: { lineStyle: { color: '#dcdfe6' } }, axisLabel: { color: '#606266', hideOverlap: true } }, yAxis: { type: 'value', name: 'ms', axisLabel: { color: '#606266' }, splitLine: { lineStyle: { color: '#ebeef5' } } }, series: [{ type: 'line', showSymbol: detail.value.trend.filter(b => b.responseTime != null).length < 3, symbolSize: 6, connectNulls: false, data: detail.value.trend.map(b => [b.start, b.responseTime]), lineStyle: { width: 2 } }] }) }
function disposeChart() { chartObserver?.disconnect(); chartObserver = undefined; chart?.dispose(); chart = undefined }
const groupsVisible = ref(false), groupName = ref('')
async function addGroup() { if (!groupName.value.trim()) return; try { await createAvailabilityGroup(groupName.value); groupName.value = ''; groups.value = await getAvailabilityGroups() } catch (e) { ElMessage.error(errorText(e)) } }
async function removeGroup(g: AvailabilityGroup) { try { await ElMessageBox.confirm(`删除分组“${g.name}”？`, '删除分组'); await deleteAvailabilityGroup(g.id); groups.value = await getAvailabilityGroups() } catch (e) { if (e !== 'cancel' && e !== 'close') ElMessage.error(errorText(e)) } }
const maintenanceVisible = ref(false), maintenanceIds = ref<number[]>([]), maintenanceRange = ref<[Date, Date] | null>(null)
function openMaintenance(row?: AvailabilityMonitor) { maintenanceIds.value = row ? [row.id] : selected.value.map(m => m.id); maintenanceRange.value = row?.maintenanceStart && row?.maintenanceEnd ? [new Date(row.maintenanceStart), new Date(row.maintenanceEnd)] : [new Date(), new Date(Date.now() + 3600000)]; maintenanceVisible.value = true }
async function applyMaintenance(clear: boolean) { if (!maintenanceIds.value.length) { ElMessage.warning('请选择监控项'); return } if (!clear && (!maintenanceRange.value || maintenanceRange.value[1] <= maintenanceRange.value[0])) { ElMessage.warning('请填写有效维护时间'); return } saving.value = true; try { await batchAvailability({ ids: maintenanceIds.value, ...(clear ? { clearMaintenance: true } : { maintenanceStart: maintenanceRange.value![0].toISOString(), maintenanceEnd: maintenanceRange.value![1].toISOString() }) }); maintenanceVisible.value = false; await load(); ElMessage.success(clear ? '维护窗口已清除' : '维护窗口已保存') } catch (e) { ElMessage.error(errorText(e)) } finally { saving.value = false } }
async function endMaintenance() { try { await batchAvailability({ ids: selected.value.map(m => m.id), clearMaintenance: true }); await load() } catch (e) { ElMessage.error(errorText(e)) } }
const fileInput = ref<HTMLInputElement>(), importVisible = ref(false), importItems = ref<AvailabilityImportEntry[]>([]), importWarnings = ref<string[]>([]), importPreview = ref<any[]>([])
async function readImport(event: Event) { const input = event.target as HTMLInputElement, file = input.files?.[0]; if (!file) return; try { if (file.size > 4 * 1024 * 1024) throw new Error('配置文件不能超过 4 MB'); const data = parseKumaExport(await file.text()); importItems.value = data.items; importWarnings.value = data.skipped; const preview = await importAvailability(data.items, true); importPreview.value = preview.preview || []; importVisible.value = true } catch (e) { ElMessage.error(errorText(e)) } finally { input.value = '' } }
async function confirmImport() { saving.value = true; try { const result = await importAvailability(importItems.value, false); ElMessage.success(`已导入 ${result.created || 0} 项，跳过 ${result.skipped || 0} 项`); importVisible.value = false; await Promise.all([load(), loadOptions()]) } catch (e) { ElMessage.error(errorText(e)) } finally { saving.value = false } }
onMounted(() => { void load(); void loadOptions(); poll = setInterval(() => { if (!document.hidden) { void load(true); if (detailVisible.value && !detailLoading.value) void loadDetail(false) } }, 15000) })
onBeforeUnmount(() => { disposed = true; if (poll) clearInterval(poll); if (refreshTimer) clearTimeout(refreshTimer); disposeChart() })
</script>

<style scoped>
.availability-page { min-width: 0; }

.status-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 20px;
  padding: 4px 16px 0;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.summary-item {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 10px 0;
  border: 0;
  border-bottom: 2px solid transparent;
  background: none;
  color: var(--el-text-color-regular);
  cursor: pointer;
  font: inherit;
  font-size: 14px;
}

.summary-item strong {
  color: var(--el-text-color-primary);
  font-size: 18px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.summary-item[aria-pressed='true'] {
  border-bottom-color: #d4af37;
  color: var(--el-text-color-primary);
  font-weight: 600;
}

.status-dot { width: 8px; height: 8px; border-radius: 50%; background: var(--el-color-info); }
.status-dot.normal, .heartbeat-bar.normal { background: #4ba667; }
.status-dot.abnormal, .heartbeat-bar.abnormal { background: #ef6565; }
.status-dot.maintenance, .status-dot.pending, .heartbeat-bar.pending { background: var(--el-color-warning); }
.status-dot.total { background: #b4902b; }

.bulk-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  background: var(--el-fill-color-light);
}

.bulk-actions :deep(.el-button + .el-button) { margin-left: 0; }
.availability-table :deep(.asset-row-actions) { flex-wrap: nowrap; }
.monitor-link { border: 0; background: none; padding: 0; color: var(--el-color-primary); font: inherit; text-align: left; cursor: pointer; }
.target-text { color: var(--el-text-color-regular); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; font-size: 13px; margin-top: 4px; }
.heartbeat { display: flex; gap: 2px; align-items: center; height: 30px; }
.heartbeat-bar { flex: 1; min-width: 1px; height: 21px; border-radius: 2px; background: var(--el-fill-color-darker); }
.monitor-form .el-select,.monitor-form .el-input-number{width:100%}.form-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.switch-row{display:flex;align-items:center;justify-content:space-between;margin-bottom:20px}.advanced-config{margin-top:12px}.detail-heading{display:flex;justify-content:space-between;align-items:center;gap:16px;flex-wrap:wrap}.detail-target{margin-left:15px;overflow-wrap:anywhere}.detail-metrics{display:grid;grid-template-columns:repeat(4,1fr);border-top:1px solid var(--el-border-color-lighter);border-bottom:1px solid var(--el-border-color-lighter);margin-top:24px;padding:22px 0;gap:20px}.detail-metrics span{display:block;color:var(--el-text-color-regular);margin-bottom:12px}.detail-metrics strong{font-size:24px;font-weight:500;font-variant-numeric:tabular-nums}.detail-period{margin-top:20px}.latency-chart{height:245px;width:100%;margin:8px 0 20px}.detail-tabs{margin-top:28px}.group-create{display:flex;gap:12px;margin-bottom:18px}.file-input{display:none}.monitor-detail .el-pagination{justify-content:flex-end;margin-top:16px}.monitor-detail :deep(.el-descriptions__label){width:125px}button:focus-visible,.heartbeat-bar:focus-visible{outline:2px solid var(--el-color-primary);outline-offset:3px}
@media (max-width: 1000px) {
  .detail-metrics { grid-template-columns: 1fr 1fr; }
  .form-grid { gap: 0 12px; }
}

@media (max-width: 560px) {
  .status-summary { gap: 2px 12px; padding-inline: 12px; }
  .summary-item { gap: 5px; padding-block: 7px; }
  .form-grid { grid-template-columns: 1fr; }
  .detail-metrics strong { font-size: 21px; }
}
</style>
