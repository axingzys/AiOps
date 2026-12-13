export interface InspectionRuleEvent {
  id: number; ruleId: number; source?: string; action: string; occurredAt: string
  enabled: boolean; enabledAt?: string; revision: number; name: string; target: string; condition: string
}
export interface InspectionActivePeriod { start: string; end: string; confirmed: boolean }

export const inspectionRuleAction = (event: InspectionRuleEvent) => ({
  created: event.enabled ? '创建并启用' : '创建规则', enabled: '启用规则', disabled: '停用规则',
  updated: '调整规则', source_updated: '调整日志源', source_start: '启动采集', source_pause: '暂停采集', source_delete: '删除日志源', deleted: '删除规则', observed: '记录现有状态'
} as Record<string, string>)[event.action] || event.action
