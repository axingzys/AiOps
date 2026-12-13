<template>
  <main class="status-page">
    <header><img v-if="page?.logoUrl" :src="page.logoUrl" class="logo" alt="" /><h1>{{page?.title || '服务状态'}}</h1><el-button :loading="loading" @click="load">刷新</el-button></header>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <template v-if="page">
      <p v-if="page.description" class="description">{{page.description}}</p>
      <section class="overall"><span :class="['dot',page.status]" /><strong>{{page.status === 'normal' ? '服务运行正常' : page.status === 'abnormal' ? '部分服务异常' : '服务状态更新中'}}</strong><span class="updated">{{time(page.updatedAt)}}</span></section>
      <section v-for="a in page.announcements" :key="a.id" :class="['announcement',a.status]"><div class="service-heading"><h2>{{a.title}}</h2><el-tag :type="a.status==='resolved'?'success':'warning'">{{a.status==='resolved'?'已恢复':'进行中'}}</el-tag></div><p>{{a.content}}</p><span>{{time(a.resolvedAt||a.createdAt)}}</span></section>
      <template v-for="g in groupedItems" :key="g.name"><h2 v-if="g.name" class="group-heading">{{g.name}}</h2>
      <section v-for="item in g.items" :key="item.key" class="service">
        <div class="service-heading"><h2>{{item.name}}</h2><el-tag :type="item.status==='normal'?'success':item.status==='abnormal'?'danger':'info'">{{state(item.status)}}</el-tag></div>
        <div class="history"><span v-for="(bar,j) in item.bars" :key="j" :class="['bar',bar.status]" :title="`${time(bar.start)} ${state(bar.status)}`" /></div>
        <div class="service-footer"><span>最近 24 小时</span><span>可用率 {{item.uptime == null ? '—' : item.uptime.toFixed(2)+'%'}}</span></div>
        <details v-if="item.incidents.length"><summary>故障记录 {{item.incidents.length}}</summary><div v-for="(incident,k) in item.incidents" :key="k" class="incident"><span>{{incident.status==='firing'?'故障中':incident.status==='resolved'?'已恢复':'已结束'}}</span><span>{{time(incident.startedAt)}} 至 {{incident.endedAt ? time(incident.endedAt) : '当前'}}</span></div></details>
      </section>
      </template>
      <div class="public-links"><a :href="`/api/v1/public/availability/status/${encodeURIComponent(page.slug)}/rss`">RSS</a><a :href="`/api/v1/public/availability/status/${encodeURIComponent(page.slug)}/badge.svg`" target="_blank" rel="noopener">状态徽章</a></div>
      <el-empty v-if="!page.items.length" description="暂无发布的服务" />
    </template>
  </main>
</template>
<script setup lang="ts">
import {computed,onBeforeUnmount,onMounted,ref} from 'vue'
import {useRoute} from 'vue-router'
const route=useRoute(),page=ref<any>(null),error=ref(''),loading=ref(false)
const groupedItems=computed(()=>{const groups=new Map<string,any[]>();for(const item of page.value?.items||[]){const name=item.group||'';if(!groups.has(name))groups.set(name,[]);groups.get(name)!.push(item)}return [...groups].map(([name,items])=>({name,items}))})
let timer:ReturnType<typeof setInterval>|undefined,controller:AbortController|undefined,disposed=false
const time=(s:string)=>new Date(s).toLocaleString('sv-SE',{hour12:false})
const state=(s:string)=>({normal:'正常',abnormal:'异常',pending:'待确认',paused:'暂停',maintenance:'维护',unknown:'状态未知'}[s]||'状态未知')
async function load(){if(loading.value)return;loading.value=true;controller=new AbortController();try{const r=await fetch(route.params.slug?`/api/v1/public/availability/status/${encodeURIComponent(String(route.params.slug))}`:'/api/v1/public/availability/status-domain',{signal:controller.signal,credentials:'omit'});const data=await r.json();if(!r.ok||data.code!==0)throw new Error('状态页不存在或尚未发布');if(!disposed){page.value=data.data;error.value=''}}catch(e:any){if(!disposed)error.value=e?.message||'暂时无法读取服务状态'}finally{loading.value=false}}
onMounted(()=>{void load();timer=setInterval(()=>{if(!document.hidden)void load()},30000)})
onBeforeUnmount(()=>{disposed=true;controller?.abort();if(timer)clearInterval(timer)})
</script>
<style scoped>.status-page{max-width:1000px;margin:64px auto;padding:0 28px 60px;font-size:14px;color:#242b36}header,.service-heading,.service-footer,.incident{display:flex;align-items:center;justify-content:space-between;gap:20px}.logo{width:44px;height:44px;object-fit:contain}header h1{margin-right:auto}.description{font-size:16px;line-height:1.7}.announcement{padding:22px 0;border-bottom:1px solid #e3e7ed}.announcement p{white-space:pre-wrap;line-height:1.8}.group-heading{padding:28px 0 0}.public-links{display:flex;gap:24px;padding:28px 0}.public-links a{color:#409eff}h1{font-size:28px;font-weight:600;margin:0}h2{font-size:18px;font-weight:500;margin:0}.overall{display:flex;align-items:center;gap:12px;padding:28px 0;border-bottom:1px solid #e3e7ed;margin-bottom:12px}.overall strong{font-size:20px;font-weight:500}.updated{margin-left:auto;color:#606266}.dot{width:10px;height:10px;border-radius:50%;background:#909399}.normal{background:#4ba667}.abnormal{background:#ef6565}.service{padding:30px 0;border-bottom:1px solid #e3e7ed}.history{display:flex;gap:3px;height:32px;margin:24px 0 12px}.bar{flex:1;min-width:1px;background:#dcdfe6;border-radius:2px}.bar.normal{background:#4ba667}.bar.abnormal{background:#ef6565}.service-footer{color:#606266}details{margin-top:22px}summary{cursor:pointer;color:#409eff}.incident{padding:14px 0;border-bottom:1px solid #f0f2f5}@media(max-width:600px){.status-page{margin:30px auto;padding:0 18px}.overall{flex-wrap:wrap}.updated{width:100%;margin-left:22px}.history{gap:2px}.incident{align-items:flex-start;flex-direction:column;gap:8px}}</style>
