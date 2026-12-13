import type { PGObject, PGObjectKind } from '@/api/databaseWorkbench'

export type StructureMode = 'live' | 'snapshot'
// Keep small labels legible on the existing light surfaces, including teleported drawers.
export const structureColors = {
  '--el-color-primary': '#2563eb', '--el-color-primary-light-3': '#1d4ed8',
  '--el-color-success': '#287a12', '--el-color-warning': '#926300',
  '--el-color-danger': '#b42318', '--el-color-info': '#606266',
}
export type ObjectGroup = Exclude<PGObjectKind, 'schemas'>
export type DetailPanel = 'columns' | 'indexes' | 'definition' | 'properties' | 'relations'
export interface StructureLocation {
  schemaName: string
  name?: string
  kind?: ObjectGroup
  oid?: number
}
export interface StructureObject extends PGObject {
  key: string
  group: ObjectGroup
  raw: Record<string, any>
}
export interface StructureColumn {
  name: string
  type: string
  nullable: string
  key: string
  defaultValue: string
  comment: string
  sensitive: boolean
}
export interface StructureIndex {
  name: string
  columns: string
  type: string
  unique: string
  definition: string
  comment: string
}
export const objectGroups: { value: ObjectGroup; label: string }[] = [
  { value: 'tables', label: '表' }, { value: 'views', label: '视图' },
  { value: 'functions', label: '函数 / 存储过程' },
  { value: 'sequences', label: '序列' }, { value: 'extensions', label: '扩展' },
]
export const objectKindLabel = (kind: string) => ({
  table: '表', view: '视图', materialized_view: '物化视图', foreign_table: '外部表',
  partitioned_table: '分区表', function: '函数', procedure: '存储过程',
  sequence: '序列', extension: '扩展', key: 'Key',
}[kind] || kind)

export function normalizeObject(row: any, live: boolean, dbType: string): StructureObject {
  const name = live ? row.name : row.tableName
  const type = String(live ? row.kind : row.tableType || '').toLowerCase()
  const kind = dbType === 'redis' ? 'key' : live ? row.kind
    : type.includes('materialized') ? 'materialized_view' : type.includes('view') ? 'view' : 'table'
  const group: ObjectGroup = ['function', 'procedure'].includes(kind) ? 'functions'
    : kind === 'sequence' ? 'sequences' : kind === 'extension' ? 'extensions'
      : kind.includes('view') ? 'views' : 'tables'
  return {
    key: JSON.stringify([row.schemaName || '', group, live ? row.oid : name]),
    oid: live ? row.oid : 0, name, schemaName: row.schemaName || '', kind, group,
    signature: row.signature || '', owner: row.owner || '',
    description: row.description || row.comment || '', raw: row,
  }
}

const booleanText = (value: unknown) => value === true || value === 1 || value === 'true' || value === 't' || value === 'YES' || value === '1'
export function normalizeColumns(rows: any[], live: boolean, dbType: string): StructureColumn[] {
  return rows.map(row => ({
    name: live ? row.name : row.columnName,
    type: dbType === 'postgresql'
      ? String(live ? row.type : row.dataType || '').replace(/^(bigint|integer|smallint)\(\d+,\s*0\)$/i, '$1')
      : String(live ? row.type : row.dataType || ''),
    nullable: (live ? row.nullable : row.isNullable) == null ? '—' : booleanText(live ? row.nullable : row.isNullable) ? '是' : '否',
    key: ({ PRI: '主键', UNI: '唯一', MUL: '索引' } as Record<string, string>)[row.columnKey] || row.columnKey || '',
    defaultValue: String((live ? row.default_value : row.defaultValue) ?? ''),
    comment: row.comment || '', sensitive: !!row.isSensitive,
  }))
}
export function normalizeIndexes(rows: any[], live: boolean): StructureIndex[] {
  return rows.map(row => ({
    name: live ? row.name : row.indexName,
    columns: row.columns || '',
    type: live ? booleanText(row.primary_key) ? '主键' : '索引' : row.indexType || '',
    unique: booleanText(live ? row.unique_key : row.isUnique) ? '是' : '否',
    definition: row.definition || '', comment: row.comment || '',
  }))
}
export function formatStructureTime(value?: string): string {
  if (!value) return '尚未同步'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(date)
}
export function formatStructureBytes(value?: number): string {
  if (value == null || !Number.isFinite(Number(value))) return '—'
  const number = Number(value)
  if (number < 1024) return number + ' B'
  const exponent = Math.min(Math.floor(Math.log(number) / Math.log(1024)), 4)
  return Number((number / 1024 ** exponent).toFixed(1)) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][exponent]
}
export function previewStructureSQL(dbType: string, object: StructureObject): string {
  const tick = String.fromCharCode(96)
  const quote = (value: string) => dbType === 'sqlserver' ? '[' + value.replace(/]/g, ']]') + ']'
    : ['postgresql', 'opengauss', 'kingbase', 'oracle'].includes(dbType)
      ? '"' + value.replace(/"/g, '""') + '"' : tick + value.split(tick).join(tick + tick) + tick
  const target = (object.schemaName ? quote(object.schemaName) + '.' : '') + quote(object.name)
  if (dbType === 'sqlserver') return 'SELECT TOP (100) * FROM ' + target + ';'
  if (dbType === 'oracle') return 'SELECT * FROM ' + target + ' FETCH FIRST 100 ROWS ONLY;'
  return 'SELECT * FROM ' + target + ' LIMIT 100;'
}
