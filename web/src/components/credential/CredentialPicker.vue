<template>
  <el-select
    :model-value="modelValue"
    :placeholder="placeholder || `选择适用于 ${targetLabel} 的凭据`"
    :clearable="clearable"
    :disabled="disabled"
    :loading="loading"
    filterable
    style="width: 100%"
    @update:model-value="emit('update:modelValue', $event)"
    @visible-change="handleVisibleChange"
  >
    <el-option
      v-for="option in displayOptions"
      :key="option.id"
      :label="optionLabel(option)"
      :value="option.id"
      :disabled="option.__currentIncompatible"
    >
      <div class="credential-option">
        <div class="credential-option__main">
          <span class="credential-option__name">{{ option.name }}</span>
          <span v-if="option.username" class="credential-option__principal">
            {{ [option.domain, option.username].filter(Boolean).join('\\') }}
          </span>
        </div>
        <span class="credential-option__type">
          {{ option.__currentIncompatible ? '当前绑定 · 类型待确认' : authLabel(option) }}
        </span>
      </div>
    </el-option>

    <template #empty>
      <div class="credential-empty">
        <span>{{ loadError || `暂无适用于 ${targetLabel} 的凭据` }}</span>
        <el-button v-if="loadError" link type="primary" @click.stop="loadOptions">重试</el-button>
        <el-button v-else-if="allowManage" link type="primary" @click.stop="openCredentialCenter">
          去凭据中心创建
        </el-button>
      </div>
    </template>

    <template #footer>
      <div class="credential-footer">
        <span>{{ loadError || `仅显示适用于 ${targetLabel} 的凭据` }}</span>
        <el-button v-if="allowManage && !loadError" link type="primary" @click.stop="openCredentialCenter">
          <el-icon><Plus /></el-icon>
          凭据中心
        </el-button>
      </div>
    </template>
  </el-select>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Plus } from '@element-plus/icons-vue'
import { useRoute, useRouter } from 'vue-router'
import { getCredentialOptions, type CredentialOption } from '@/api/credential'
import {
  credentialOptionLabel,
  credentialTargetLabel,
  filterCompatibleCredentials,
  isCredentialOptionsEndpointUnavailable,
  type CompatibleCredentialOption,
  type CredentialPurpose
} from './credentialCompatibility'

type DisplayCredentialOption = CompatibleCredentialOption & { __currentIncompatible?: boolean }

const props = withDefaults(defineProps<{
  modelValue?: number | null
  targetType: string
  purpose: CredentialPurpose
  protocol?: 'ssh' | 'winrm' | 'rdp' | string
  fallbackOptions?: readonly CredentialOption[]
  placeholder?: string
  clearable?: boolean
  disabled?: boolean
  allowManage?: boolean
}>(), {
  modelValue: null,
  protocol: '',
  fallbackOptions: () => [],
  placeholder: '',
  clearable: true,
  disabled: false,
  allowManage: true
})

const emit = defineEmits<{
  'update:modelValue': [value: number | null | undefined]
}>()

const route = useRoute()
const router = useRouter()
const loading = ref(false)
const remoteOptions = ref<CredentialOption[]>([])
// 默认以受权限保护的服务端结果为权威；只有明确 404/405/501 后才开放旧列表降级。
const remoteAvailable = ref(true)
const loadError = ref('')
let requestSequence = 0

const targetLabel = computed(() => credentialTargetLabel(props.targetType, props.purpose, props.protocol))

const localOptions = computed(() => filterCompatibleCredentials(
  props.fallbackOptions,
  props.targetType,
  props.purpose,
  props.protocol
))

const authoritativeOptions = computed<DisplayCredentialOption[]>(() =>
  (remoteAvailable.value ? remoteOptions.value : localOptions.value) as DisplayCredentialOption[]
)

const displayOptions = computed<DisplayCredentialOption[]>(() => {
  const options = [...authoritativeOptions.value]
  const selectedID = Number(props.modelValue || 0)
  if (!selectedID || options.some(option => option.id === selectedID)) return options

  const selected = props.fallbackOptions.find(option => option.id === selectedID)
  if (!selected) return options
  return [{ ...selected, __currentIncompatible: true }, ...options]
})

const optionLabel = (option: DisplayCredentialOption) => {
  const label = credentialOptionLabel(option)
  return option.__currentIncompatible ? `${label}（当前绑定，类型待确认）` : label
}

const authLabel = (option: CredentialOption) =>
  option.typeText || option.authMethod || option.type || option.protocol?.toUpperCase() || '凭据'

const loadOptions = async () => {
  const sequence = ++requestSequence
  loading.value = true
  loadError.value = ''
  remoteAvailable.value = true
  remoteOptions.value = []
  try {
    const result = await getCredentialOptions({
      targetType: props.targetType || undefined,
      purpose: props.purpose || undefined,
      protocol: props.protocol || undefined
    })
    if (sequence !== requestSequence) return
    remoteOptions.value = Array.isArray(result) ? result : []
    remoteAvailable.value = true
  } catch (error) {
    if (sequence !== requestSequence) return
    remoteOptions.value = []
    if (isCredentialOptionsEndpointUnavailable(error)) {
      remoteAvailable.value = false
    } else {
      // 只有明确“不支持该端点”才能退回旧列表。权限、网络和服务端错误
      // 必须保持权威结果为空并禁用选择，避免绕过 credential:bind。
      remoteAvailable.value = true
      const status = Number((error as any)?.response?.status ?? (error as any)?.status)
      loadError.value = status === 401 || status === 403
        ? '无权读取可绑定凭据'
        : '凭据选项加载失败，请重试'
    }
  } finally {
    if (sequence === requestSequence) loading.value = false
  }
}

const handleVisibleChange = (visible: boolean) => {
  if (visible) loadOptions()
}

const openCredentialCenter = () => {
  const query: Record<string, string> = {
    create: '1',
    targetType: props.targetType,
    purpose: props.purpose,
    returnTo: route.fullPath
  }
  if (props.protocol) query.protocol = props.protocol
  router.push({ path: '/asset/credentials', query })
}

watch(
  () => [props.targetType, props.purpose, props.protocol],
  () => loadOptions(),
  { immediate: true }
)
</script>

<style scoped>
.credential-option,
.credential-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}

.credential-option__main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.credential-option__name {
  overflow: hidden;
  color: #303133;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.credential-option__principal,
.credential-option__type,
.credential-footer > span {
  color: #909399;
  font-size: 12px;
}

.credential-option__principal {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.credential-option__type {
  flex: 0 0 auto;
}

.credential-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 10px 12px;
  color: #909399;
  font-size: 13px;
}

.credential-footer {
  min-height: 28px;
}
</style>
