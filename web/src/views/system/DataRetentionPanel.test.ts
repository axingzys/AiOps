import { mount, flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
const api=vi.hoisted(()=>({policies:vi.fn(),storage:vi.fn(),audit:vi.fn(),cleanup:vi.fn(),save:vi.fn()}))
vi.mock('@/api/nginx',()=>({getNginxRetentionPolicies:api.policies,cleanupNginxRetention:api.cleanup,saveNginxRetentionPolicies:api.save}))
vi.mock('@/api/system',()=>({getMySQLStorageUsage:api.storage,getAuditRetentionPreview:api.audit}))
import DataRetentionPanel from './DataRetentionPanel.vue'
const button={template:'<button><slot /></button>'}
const wrapper=()=>mount(DataRetentionPanel,{global:{stubs:{DatabaseHistoryRetentionPanel:true,ElButton:button,ElAlert:{props:['title'],template:'<p>{{title}}</p>'},ElTable:{props:['data'],template:'<div><slot /></div>'},ElTableColumn:true,ElDialog:true,RouterLink:true}}})
describe('log retention preview boundaries',()=>{
 it('only requests read-only audit preview and exposes deletion pause',async()=>{
 api.policies.mockResolvedValue({list:[],total:0,page:1,pageSize:20,deletionExecutionEnabled:false});api.storage.mockResolvedValue({supported:false})
 api.audit.mockResolvedValue({dryRun:true,deletionExecutionEnabled:false,totalRows:12,buckets:[]})
 const view=wrapper();await flushPromises()
 expect(view.text()).toContain('删除执行已暂停')
 const preview=view.findAll('button').find(b=>b.text()==='预览审计清理')!;await preview.trigger('click');await flushPromises()
 expect(api.audit).toHaveBeenCalledTimes(1);expect(view.text()).toContain('12 行');expect(api.cleanup).not.toHaveBeenCalled();expect(api.save).not.toHaveBeenCalled()
 view.unmount()
 })
 it('shows preview failures without pretending there is nothing to clean',async()=>{
 api.audit.mockRejectedValue(new Error('无法读取预览'))
 const view=wrapper();await flushPromises();await view.findAll('button').find(b=>b.text()==='预览审计清理')!.trigger('click');await flushPromises()
 expect(view.text()).toContain('无法读取预览');expect(view.text()).not.toContain('共 0 行');view.unmount()
 })
})
