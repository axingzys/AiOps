import request from '@/utils/request'

export interface MetadataTask {
  ID: number
  batchId: string
  databaseName: string
  status: 'queued' | 'running' | 'success' | 'failed'
  progress: number
  attempts: number
  message: string
}
export const enqueueMetadata = (id: number, databaseNames: string[]) => request.post<never, { batchId: string }>(`/api/v1/databases/instances/${id}/metadata-tasks`, { databaseNames })
export const listMetadataTasks = (id: number, batchId?: string) => request.get<never, MetadataTask[]>(`/api/v1/databases/instances/${id}/metadata-tasks`, { params: { batchId } })
export const retryMetadataTasks = (id: number, batchId: string) => request.post<never, { retried: number }>(`/api/v1/databases/instances/${id}/metadata-tasks/retry`, { batchId })
export type PGObjectKind = 'schemas' | 'tables' | 'views' | 'functions' | 'sequences' | 'extensions'
export interface PGObject { oid: number; kind: string; schemaName: string; name: string; signature: string; owner: string; description: string }
export interface PGBrowseRequest { databaseName: string; kind: PGObjectKind; schemaName?: string; search?: string; showSystem?: boolean; offset?: number; limit?: number; oid?: number }
export interface PGObjectDetail { databaseName: string; object: PGObject; definition: string; columns: Record<string, string>[]; indexes: Record<string, string>[]; properties: Record<string, string>[] }
export const browsePostgreSQL = (id: number, params: PGBrowseRequest) => request.get<never, { databaseName: string; items: PGObject[]; hasMore: boolean; offset: number }>(`/api/v1/databases/instances/${id}/browse`, { params })
export const getPostgreSQLObject = (id: number, params: PGBrowseRequest) => request.get<never, PGObjectDetail>(`/api/v1/databases/instances/${id}/browse/detail`, { params })
