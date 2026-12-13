import request from '@/utils/request'
import type {StorageInventory} from './storageCSI'
import type {ResourceRef} from './resourceExplorer'
const base=(id:number)=>`/api/v1/plugins/kubernetes/clusters/${id}/storage/v3`
export const getStorageSnapshots=(cluster:number,classes=false,namespace='',page=1,signal?:AbortSignal)=>request<StorageInventory>({url:`${base(cluster)}/${classes?'snapshot-classes':'snapshots'}`,method:'get',params:{namespace:!classes&&namespace?namespace:undefined,page,pageSize:20},signal,skipErrorMessage:true})
export interface SnapshotUseStatus {operationId:string;source:ResourceRef;target:ResourceRef;state:string;evidenceCode?:string}
export const reconcileSnapshotUse=(cluster:number,id:string)=>request<SnapshotUseStatus>({url:`${base(cluster)}/snapshot-uses/${encodeURIComponent(id)}/reconcile`,method:'post',skipErrorMessage:true})
export const releaseSnapshotUse=(cluster:number,id:string,target:ResourceRef,live?:ResourceRef)=>request({url:`${base(cluster)}/snapshot-uses/${encodeURIComponent(id)}/release`,method:'post',data:{acknowledgement:'I_VERIFIED_RESTORE_DEPENDENCY_RESOLVED',executionStopped:true,expectedTargetUID:target.uid,resourceAbsent:!live,observedUID:live?.uid||'',observedResourceVersion:live?.resourceVersion||''},skipErrorMessage:true})
