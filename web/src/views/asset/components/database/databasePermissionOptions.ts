import { DATABASE_PERMISSION } from '@/api/database'

export const databasePermissionOptions = [
  { label: '查看', value: DATABASE_PERMISSION.VIEW },
  { label: '查询', value: DATABASE_PERMISSION.QUERY },
  { label: '导出', value: DATABASE_PERMISSION.EXPORT },
  { label: '写入', value: DATABASE_PERMISSION.WRITE },
  { label: '备份', value: DATABASE_PERMISSION.BACKUP },
  { label: '恢复', value: DATABASE_PERMISSION.RESTORE },
  { label: '诊断', value: DATABASE_PERMISSION.DIAGNOSIS },
  { label: '拓扑', value: DATABASE_PERMISSION.TOPOLOGY },
  { label: '管理', value: DATABASE_PERMISSION.MANAGE },
  { label: '不限行数', value: DATABASE_PERMISSION.QUERY_UNLIMITED },
  { label: '写SQL计划', value: DATABASE_PERMISSION.WRITE_EXPLAIN },
  { label: 'DDL变更', value: DATABASE_PERMISSION.DDL }
]

export function databasePermissionQueryDependency(permissions: number[]): string | undefined {
  if (permissions.includes(DATABASE_PERMISSION.QUERY)) return
  if (permissions.includes(DATABASE_PERMISSION.QUERY_UNLIMITED)) return '不限行数需要同时授予查询权限'
  if (permissions.includes(DATABASE_PERMISSION.WRITE_EXPLAIN)) return '写 SQL 计划需要同时授予查询权限'
  if (permissions.includes(DATABASE_PERMISSION.DDL)) return 'DDL 变更需要同时授予查询权限'
}
