import request from '@/utils/request'
import type {ResourceRef} from './resourceExplorer'
import type {StorageResourceDetail} from './storageWorkbench'
export interface StorageInventory {items:Array<{ref:ResourceRef;overview:Record<string,unknown>}>;total:number;totalComplete:boolean;page:number;pageSize:number;observedAt:string;sources:StorageResourceDetail['sources']}
export const getStorageCSI=(cluster:number,resource:string,namespace='',page=1,signal?:AbortSignal)=>request<StorageInventory>({url:`/api/v1/plugins/kubernetes/clusters/${cluster}/storage/v3/csi/${encodeURIComponent(resource)}`,method:'get',params:{namespace:namespace||undefined,page,pageSize:20},signal,skipErrorMessage:true})
