import request from '@/utils/request'
import type { ResourceRef } from './resourceExplorer'
import type { ResourceOperation } from './resourceOperations'
export type StorageAction = 'pvc.create'|'pvc.expand'|'storageclass.create'|'snapshot.create'|'snapshot.delete'|'snapshot.restore'|'metadata.update'
export interface StoragePlanInput { action:StorageAction; target?:ResourceRef; source?:ResourceRef; namespace?:string; name?:string; capacity?:string; accessModes?:string[]; volumeMode?:string; storageClassMode?:string; storageClassName?:string; volumeName?:string; snapshotClassName?:string; template?:Record<string,unknown> }
export interface StoragePlan { id:string; hash:string; action:StorageAction; target:ResourceRef; expiresAt:string; operationId?:string; policyRevision:string; sources:ResourceRef[]; summary:Record<string,unknown>; risks:string[]; yaml?:string; completionGoal:string }
export interface StorageCapability { available:boolean; environmentEnabled:boolean; policyEnabled:boolean; reasonCode?:string; message?:string }
export interface StorageCapabilities { platformAdmin:boolean; actions:Record<StorageAction,StorageCapability> }
export interface StoragePolicy { action:StorageAction; enabled:boolean; revision:number }
export interface StoragePolicyStatus { revision:number; allInstancesAcknowledged:boolean; inFlight:number; instancesTruncated:boolean; policies:StoragePolicy[]; instances:Array<{id:string; revision:number; lastSeenAt:string}> }
const base=(id:number)=>`/api/v1/plugins/kubernetes/clusters/${id}/storage/v3`
export const getStorageCapabilities=(id:number,namespace='',name='',signal?:AbortSignal)=>request<StorageCapabilities>({url:`${base(id)}/capabilities`,params:{namespace,name},method:'get',signal,skipErrorMessage:true})
export const createStoragePlan=(id:number,data:StoragePlanInput,signal?:AbortSignal)=>request<StoragePlan>({url:`${base(id)}/plans`,method:'post',data,signal,skipErrorMessage:true})
export const getStoragePlan=(id:number,planId:string)=>request<StoragePlan>({url:`${base(id)}/plans/${encodeURIComponent(planId)}`,method:'get',skipErrorMessage:true})
export const submitStoragePlan=(id:number,plan:StoragePlan,key:string)=>request<ResourceOperation>({url:`${base(id)}/operations`,method:'post',data:{planId:plan.id,hash:plan.hash,idempotencyKey:key,confirmation:'I_REVIEWED_STORAGE_PLAN',targetName:plan.target.name},skipErrorMessage:true})
export const getStoragePolicies=(id:number)=>request<StoragePolicyStatus>({url:`${base(id)}/action-policies`,method:'get',skipErrorMessage:true})
export const updateStoragePolicy=(id:number,p:StoragePolicy,enabled:boolean)=>request<StoragePolicy>({url:`${base(id)}/action-policies`,method:'put',data:{action:p.action,enabled,expectedRevision:p.revision},skipErrorMessage:true})
export const retireStorageInstance=(id:number,instance:string)=>request({url:`${base(id)}/policy-instances/${encodeURIComponent(instance)}/retire`,method:'post',data:{acknowledgement:'I_VERIFIED_INSTANCE_STOPPED'},skipErrorMessage:true})
export const storageActionLabel=(action:string)=>({'pvc.create':'创建 PVC','pvc.expand':'扩容 PVC','storageclass.create':'创建存储类','snapshot.create':'创建快照','snapshot.delete':'删除快照','snapshot.restore':'恢复为新 PVC','metadata.update':'更新标签和注解'} as Record<string,string>)[action]||action

export interface StorageVerification {id:string;kind:string;target:ResourceRef;status:string;liveRef?:ResourceRef;resourceAbsent:boolean;resolved:boolean;sourceDependencyHeld:boolean;sourceSnapshot?:ResourceRef}
export const getStorageVerification=(cluster:number,id:string)=>request<StorageVerification>({url:`${base(cluster)}/operations/${encodeURIComponent(id)}/verification-context`,method:'get',skipErrorMessage:true})
