<template>
  <el-dropdown trigger="click">
    <el-button>更多管理<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
    <template #dropdown>
      <el-dropdown-menu>
        <slot />
        <el-dropdown-item divided @click="openNodes">探测节点</el-dropdown-item>
        <el-dropdown-item v-if="admin" @click="openPages">状态页</el-dropdown-item>
        <el-dropdown-item v-if="admin" @click="openRetention">保留策略</el-dropdown-item>
        <el-dropdown-item v-if="admin" @click="metricsVisible = true">Prometheus</el-dropdown-item>
      </el-dropdown-menu>
    </template>
  </el-dropdown>
  <el-dialog v-model="nodesVisible" title="探测节点" width="min(850px,96vw)">
    <el-table :data="nodes" empty-text="暂无探测节点"><el-table-column prop="name" label="节点" /><el-table-column prop="location" label="机房" /><el-table-column label="运行状态"><template #default="{row}"><el-tag :type="row.online ? 'success' : 'info'">{{row.enabled ? row.online ? '在线' : '离线' : '停用'}}</el-tag></template></el-table-column><el-table-column prop="agentVersion" label="Agent 版本" min-width="170" /><el-table-column label="操作" width="125"><template #default="{row}"><el-button link type="primary" :disabled="!row.canEdit" @click="Object.assign(nodeForm,row)">编辑</el-button><el-button link type="danger" :disabled="!row.canEdit" @click="removeNode(row)">删除</el-button></template></el-table-column></el-table>
    <el-divider>{{nodeForm.id ? '编辑节点' : '新增节点'}}</el-divider>
    <el-form label-position="top" class="grid"><el-form-item label="节点名称"><el-input v-model="nodeForm.name" maxlength="100" /></el-form-item><el-form-item label="执行主机"><el-select v-model="nodeForm.hostId" filterable :disabled="!!nodeForm.id"><el-option v-for="h in hosts.filter(h=>h.agentId)" :key="h.id" :label="`${h.name || h.ip} · ${h.ip}`" :value="h.id" /></el-select></el-form-item><el-form-item label="机房／位置"><el-input v-model="nodeForm.location" maxlength="100" placeholder="上海机房" /></el-form-item><el-form-item label="启用"><el-switch v-model="nodeForm.enabled" /></el-form-item></el-form>
    <template #footer><el-button @click="resetNode">新增节点</el-button><el-button type="primary" :loading="saving" @click="saveNode">保存节点</el-button></template>
  </el-dialog>
  <el-dialog v-model="pagesVisible" title="状态页" width="min(820px,96vw)">
    <el-table :data="pages" empty-text="暂无状态页"><el-table-column prop="title" label="名称" /><el-table-column prop="slug" label="页面标识" /><el-table-column label="状态"><template #default="{row}">{{row.published ? '已发布' : '草稿'}}</template></el-table-column><el-table-column label="操作" width="180"><template #default="{row}"><el-button link type="primary" @click="editPage(row)">编辑</el-button><el-link v-if="row.published" :href="`/status/${row.slug}`" target="_blank" type="primary">查看</el-link><el-button link type="danger" @click="removePage(row)">删除</el-button></template></el-table-column></el-table>
    <el-divider>{{pageForm.id ? '编辑状态页' : '新增状态页'}}</el-divider>
    <el-form label-position="top"><div class="grid"><el-form-item label="页面名称"><el-input v-model="pageForm.title" maxlength="100" /></el-form-item><el-form-item label="页面标识"><el-input v-model="pageForm.slug" maxlength="80" placeholder="production" /></el-form-item></div>
      <el-form-item label="页面描述"><el-input v-model="pageForm.description" maxlength="1000" /></el-form-item>
      <div class="grid"><el-form-item label="Logo 地址"><el-input v-model="pageForm.logoUrl" placeholder="/uploads/logo.png 或 HTTPS 地址" /></el-form-item><el-form-item label="自定义域名"><el-input v-model="domainText" placeholder="status.example.com，多个域名用逗号分隔" /></el-form-item></div>
      <div v-for="(entry,i) in pageForm.entries" :key="i" class="entry"><el-select v-model="entry.monitorId" filterable placeholder="选择监控"><el-option v-for="m in monitors" :key="m.id" :value="m.id" :label="m.name" /></el-select><el-input v-model="entry.name" maxlength="100" placeholder="公开服务名称" /><el-input v-model="entry.group" maxlength="100" placeholder="公开分组（可选）" /><el-button @click="pageForm.entries.splice(i,1)">移除</el-button></div>
      <el-button @click="pageForm.entries.push({monitorId:0,name:''})">添加服务</el-button><el-form-item label="发布" style="margin-top:20px"><el-switch v-model="pageForm.published" /></el-form-item>
      <el-divider>公告</el-divider>
      <div v-for="(a,i) in pageForm.announcements" :key="a.id||i" class="announcement-form"><div class="grid"><el-form-item label="标题"><el-input v-model="a.title" maxlength="150" /></el-form-item><el-form-item label="状态"><el-select v-model="a.status"><el-option label="进行中" value="active" /><el-option label="已恢复" value="resolved" /></el-select></el-form-item></div><el-input v-model="a.content" type="textarea" :rows="3" maxlength="2000" /><el-button @click="pageForm.announcements!.splice(i,1)">移除公告</el-button></div>
      <el-button @click="addAnnouncement">添加公告</el-button>
    </el-form>
    <template #footer><el-button @click="resetPage">新增页面</el-button><el-button type="primary" :loading="saving" @click="savePage">保存状态页</el-button></template>
  </el-dialog>
  <el-dialog v-model="retentionVisible" title="历史保留策略" width="min(500px,95vw)"><el-form label-position="top"><el-form-item label="原始检测记录（天）"><el-input-number v-model="retention.rawDays" :min="31" :max="366" /></el-form-item><el-form-item label="小时统计（天）"><el-input-number v-model="retention.rollupDays" :min="366" :max="3650" /></el-form-item></el-form><template #footer><el-button @click="retentionVisible=false">取消</el-button><el-button type="primary" :loading="saving" @click="saveRetention">保存策略</el-button></template></el-dialog>
  <el-dialog v-model="metricsVisible" title="Prometheus 指标" width="min(700px,96vw)"><el-form label-position="top"><el-form-item label="采集地址"><el-input :model-value="`${location.origin}/api/v1/public/availability/metrics`" readonly /></el-form-item><el-form-item v-if="metricsToken" label="Bearer Token（仅本次显示）"><el-input v-model="metricsToken" type="password" show-password readonly /></el-form-item><el-form-item v-if="metricsExpires" label="到期时间">{{new Date(metricsExpires).toLocaleString()}}</el-form-item></el-form><template #footer><el-button @click="metricsVisible=false">关闭</el-button><el-button type="primary" :loading="saving" @click="rotateMetrics">{{metricsToken?'重新生成令牌':'生成采集令牌'}}</el-button></template></el-dialog>
</template>
<script setup lang="ts">
import {computed,reactive,ref} from 'vue'
import {ElMessage,ElMessageBox} from 'element-plus'
import { ArrowDown } from '@element-plus/icons-vue'
import {rotateAvailabilityMetricsToken,listAvailabilityNodes,saveAvailabilityNode,deleteAvailabilityNode,listAvailabilityPages,saveAvailabilityPage,deleteAvailabilityPage,getAvailabilityRetention,saveAvailabilityRetention,type AvailabilityNode,type AvailabilityPage,type AvailabilityMonitor} from '@/api/availability'
defineProps<{hosts:any[];monitors:AvailabilityMonitor[];admin:boolean}>()
const emit=defineEmits<{changed:[]}>()
const metricsVisible=ref(false),metricsToken=ref(''),metricsExpires=ref('')
const saving=ref(false),nodesVisible=ref(false),pagesVisible=ref(false),retentionVisible=ref(false),nodes=ref<AvailabilityNode[]>([]),pages=ref<AvailabilityPage[]>([])
const nodeForm=reactive<AvailabilityNode>({hostId:0,name:'',location:'',enabled:true}),pageForm=reactive<AvailabilityPage>({title:'',slug:'',published:false,entries:[],description:'',logoUrl:'',domains:[],announcements:[]}),retention=reactive({rawDays:31,rollupDays:366})
const location=window.location
const domainText=computed({get:()=>pageForm.domains?.join(', ')||'',set:(v:string)=>pageForm.domains=v.split(/[,，\n]+/).map(s=>s.trim()).filter(Boolean)})
function addAnnouncement(){if(!pageForm.announcements)pageForm.announcements=[];pageForm.announcements.push({title:'',content:'',status:'active'})}
async function rotateMetrics(){try{await ElMessageBox.confirm('重新生成后，旧采集令牌立即失效。','生成采集令牌',{confirmButtonText:'生成',cancelButtonText:'取消'});saving.value=true;const out=await rotateAvailabilityMetricsToken();metricsToken.value=out.token;metricsExpires.value=out.expiresAt}catch(e){if(e!=='cancel'&&e!=='close')fail(e)}finally{saving.value=false}}
const fail=(e:any)=>ElMessage.error(e?.message||'操作失败')
function resetNode(){Object.keys(nodeForm).forEach(k=>delete (nodeForm as any)[k]);Object.assign(nodeForm,{hostId:0,name:'',location:'',enabled:true})}
function resetPage(){Object.keys(pageForm).forEach(k=>delete (pageForm as any)[k]);Object.assign(pageForm,{title:'',slug:'',published:false,entries:[],description:'',logoUrl:'',domains:[],announcements:[]})}
async function openNodes(){try{nodes.value=await listAvailabilityNodes();resetNode();nodesVisible.value=true}catch(e){fail(e)}}
async function saveNode(){saving.value=true;try{await saveAvailabilityNode({...nodeForm});nodes.value=await listAvailabilityNodes();resetNode();emit('changed');ElMessage.success('节点已保存')}catch(e){fail(e)}finally{saving.value=false}}
async function removeNode(n:AvailabilityNode){try{await ElMessageBox.confirm(`删除节点“${n.name}”？`,'删除节点');await deleteAvailabilityNode(n.id!);nodes.value=await listAvailabilityNodes();emit('changed')}catch(e){if(e!=='cancel'&&e!=='close')fail(e)}}
async function openPages(){try{pages.value=await listAvailabilityPages();resetPage();pagesVisible.value=true}catch(e){fail(e)}}
function editPage(p:AvailabilityPage){resetPage();Object.assign(pageForm,JSON.parse(JSON.stringify(p)))}
async function savePage(){if(!pageForm.title.trim()||!pageForm.slug.trim()||pageForm.entries.some(e=>!e.monitorId||!e.name.trim())){ElMessage.warning('请填写页面信息和公开服务名称');return} saving.value=true;try{await saveAvailabilityPage({...pageForm});pages.value=await listAvailabilityPages();resetPage();ElMessage.success('状态页已保存')}catch(e){fail(e)}finally{saving.value=false}}
async function removePage(p:AvailabilityPage){try{await ElMessageBox.confirm(`删除状态页“${p.title}”？`,'删除状态页');await deleteAvailabilityPage(p.id!);pages.value=await listAvailabilityPages()}catch(e){if(e!=='cancel'&&e!=='close')fail(e)}}
async function openRetention(){try{Object.assign(retention,await getAvailabilityRetention());retentionVisible.value=true}catch(e){fail(e)}}
async function saveRetention(){saving.value=true;try{await saveAvailabilityRetention(retention);retentionVisible.value=false;ElMessage.success('保留策略已保存')}catch(e){fail(e)}finally{saving.value=false}}
</script>
<style scoped>.grid{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.entry{display:grid;grid-template-columns:1fr 1fr 1fr auto;gap:12px;margin-bottom:12px}.el-select{width:100%}.announcement-form{padding:16px 0;border-bottom:1px solid #e4e7ed;margin-bottom:16px}.announcement-form>.el-button{margin-top:12px}@media(max-width:600px){.grid{grid-template-columns:1fr}.entry{grid-template-columns:1fr}.entry .el-button{justify-self:end}}</style>
