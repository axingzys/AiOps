<template>
  <AvailabilityConditions v-if="['http_json','mongodb','grpc'].includes(form.type)" :options="form.options" />
  <el-collapse v-if="!availabilityPassive(form.type)" class="advanced-config"><el-collapse-item title="检测策略与连接" name="policy">
    <div class="grid"><el-form-item label="失败重试间隔（秒，0 为原间隔）"><el-input-number v-model="form.options.retryInterval" :min="0" :max="86400" /></el-form-item><el-form-item label="反向检测"><el-switch v-model="form.options.invert" /></el-form-item></div>
    <template v-if="httpTypes.includes(form.type)">
      <el-form-item label="代理地址（可选）"><el-input v-model="form.options.proxyUrl" placeholder="http://192.168.1.12:7890 或 socks5://192.168.1.12:1080" /></el-form-item>
      <el-form-item v-if="form.options.proxyUrl" label="代理认证凭据"><el-select v-model="form.options.proxyCredentialId" clearable @clear="form.options.proxyCredentialId=0"><el-option label="无需认证" :value="0" /><el-option v-for="c in credentials.filter(c=>c.targetType==='proxy'&&c.authMethod==='basic')" :key="c.id" :value="c.id" :label="c.name" /></el-select></el-form-item>
      <el-form-item v-if="form.type!=='websocket'" label="最大重定向次数"><el-input-number v-model="form.options.maxRedirects" :min="0" :max="20" /></el-form-item>

    </template>
      <template v-if="credentials.find(c=>c.id===form.credentialId)?.authMethod==='oauth2'">
        <el-form-item label="OAuth2 令牌地址"><el-input v-model="form.options.oauthUrl" placeholder="https://example.com/oauth/token" /></el-form-item>
        <div class="grid"><el-form-item label="Scope（可选）"><el-input v-model="form.options.oauthScope" /></el-form-item><el-form-item label="Audience（可选）"><el-input v-model="form.options.oauthAudience" /></el-form-item></div>
      </template>
  </el-collapse-item></el-collapse>
</template>
<script setup lang="ts">
import {availabilityPassive,type AvailabilityConfig} from '@/api/availability'
import AvailabilityConditions from './AvailabilityConditions.vue'
defineProps<{form:AvailabilityConfig;credentials:{id:number;name:string;authMethod:string;targetType:string}[]}>()
const httpTypes=['http','http_keyword','http_json','websocket','rabbitmq','rabbitmq_queue']
</script>
<style scoped>.grid{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.el-select{width:100%}@media(max-width:600px){.grid{grid-template-columns:1fr}}</style>
