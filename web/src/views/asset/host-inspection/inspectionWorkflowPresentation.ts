export const inspectionCategories = [
  { value: 'connectivity', label: '连接与基础信息' }, { value: 'resource', label: 'CPU 与内存' },
  { value: 'disk', label: '磁盘与文件系统' }, { value: 'network', label: '网络端口' },
  { value: 'process', label: '进程' }, { value: 'agent', label: 'Agent 状态' },
  { value: 'metric', label: '历史指标' }, { value: 'alert', label: '全部主机告警' }
]
export const categoryText = (value: string) => value === 'monitor' ? '主机监控规则' : inspectionCategories.find(item => item.value === value)?.label || value
export const checkStatusText: Record<string, string> = { passed: '正常', failed: '异常', skipped: '数据不足', not_applicable: '不适用' }
export const issueStatusText: Record<string, string> = { open: '待处理', acknowledged: '处理中', ignored: '已忽略', resolved: '已恢复' }
export const changeText: Record<string, string> = { new: '新增', persistent: '持续', resolved: '恢复', unknown: '待核实' }
export const deliveryStatusText: Record<string, string> = { pending: '等待发送', sending: '发送中', success: '已发送', failed: '发送失败' }
export const thresholdFields = [
  { key: 'cpuWarning', label: 'CPU 关注 (%)', value: 75, max: 100 }, { key: 'cpuHigh', label: 'CPU 高风险 (%)', value: 90, max: 100 },
  { key: 'memoryWarning', label: '内存关注 (%)', value: 75, max: 100 }, { key: 'memoryHigh', label: '内存高风险 (%)', value: 90, max: 100 },
  { key: 'diskWarning', label: '磁盘使用关注 (%)', value: 80, max: 100 }, { key: 'diskHigh', label: '磁盘使用高风险 (%)', value: 90, max: 100 },
  { key: 'inodeWarning', label: 'Inode 关注 (%)', value: 85, max: 100 }, { key: 'inodeHigh', label: 'Inode 高风险 (%)', value: 95, max: 100 },
  { key: 'processMemoryWarning', label: '进程内存异常 (%)', value: 80, max: 100 },
  { key: 'diskBusyWarning', label: '磁盘繁忙关注 (%)', value: 80, max: 100 }, { key: 'diskBusyHigh', label: '磁盘繁忙高风险 (%)', value: 95, max: 100 },
  { key: 'diskAwaitWarningMs', label: '磁盘延迟关注 (ms)', value: 50, max: 60000 }, { key: 'diskAwaitHighMs', label: '磁盘延迟高风险 (ms)', value: 100, max: 60000 },
  { key: 'hostStaleHours', label: '基础信息有效期 (小时)', value: 24, max: 8760 }, { key: 'inventoryStaleHours', label: '库存有效期 (小时)', value: 24, max: 8760 },
  { key: 'agentHeartbeatStaleSeconds', label: 'Agent 心跳有效期 (秒)', value: 180, max: 86400 }, { key: 'agentInventoryStaleSeconds', label: 'Agent 库存有效期 (秒)', value: 180, max: 86400 }
]
// Retain the legacy field for old template serialization; CPU checks now belong
// to host alert rules and the template editor no longer offers this setting.
export const defaultInspectionThresholds = () => ({ ...Object.fromEntries(thresholdFields.map(field => [field.key, field.value])), processCpuWarning: 80 })
export const inspectionTime = (value?: string | null) => {
  if (!value) return '—'
  if (!value.includes('T')) return value
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat('sv-SE', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(date)
}
