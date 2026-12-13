import { mount, flushPromises } from '@vue/test-utils'
import { describe,it,expect,vi,beforeEach } from 'vitest'
const api=vi.hoisted(()=>({settings:vi.fn(),save:vi.fn(),preview:vi.fn(),logs:vi.fn()}))
const permission=vi.hoisted(()=>({has:vi.fn()}))
vi.mock('@/api/system',()=>({getDatabaseHistorySettings:api.settings,saveDatabaseHistorySettings:api.save,getDatabaseHistoryPreview:api.preview,getHistoricalLogPreview:api.logs}))
vi.mock('@/stores/permission',()=>({usePermissionStore:()=>permission}))
import DatabaseHistoryRetentionPanel from './DatabaseHistoryRetentionPanel.vue'
const create=()=>mount(DatabaseHistoryRetentionPanel,{global:{stubs:{ElButton:{template:'<button><slot /></button>'},ElAlert:{props:['title'],template:'<p>{{title}}</p>'},ElForm:{template:'<div><slot /></div>'},ElFormItem:{template:'<div><slot /></div>'},ElInputNumber:true,ElSwitch:{props:["modelValue"],emits:["update:modelValue"],template:`<button role="switch" :aria-checked="modelValue" @click="$emit('update:modelValue',!modelValue)"><slot /></button>`},ElTable:true,ElTableColumn:true}}})
describe('database history preview',()=>{
 beforeEach(()=>{
  vi.clearAllMocks()
  permission.has.mockImplementation(code=>code==='platform:administer')
  api.settings.mockResolvedValue({policy:{capacityAutoCleanup:false,replicaAutoCleanup:false,capacityTrendDays:180,capacityDetailDays:7,replicaRoutineDays:3,replicaEventDays:90,replicaLegacyDays:30,batchSize:500,maxBatches:20},deletionExecutionEnabled:false,tableDetailLimit:100})
 })
 it('lets a delegated reader preview history without offering a save',async()=>{
  permission.has.mockReturnValue(false)
  api.preview.mockResolvedValue({totalRows:0,generatedAt:new Date().toISOString(),buckets:[]})
  const view=create()
  await flushPromises()
  expect(view.text()).not.toContain('保存留存策略')
  await view.findAll('button').find(b=>b.text()==='预览数据库历史清理')!.trigger('click')
  await flushPromises()
  expect(api.preview).toHaveBeenCalledTimes(1)
  expect(api.save).not.toHaveBeenCalled()
  view.unmount()
 })
 it('keeps loading and preview separate from saving or deletion',async()=>{

  api.preview.mockResolvedValue({totalRows:123,generatedAt:new Date().toISOString(),buckets:[]})
  const view=create();await flushPromises();expect(api.save).not.toHaveBeenCalled()
  await view.findAll('button').find(b=>b.text()==='预览数据库历史清理')!.trigger('click');await flushPromises()
  expect(api.preview).toHaveBeenCalledTimes(1);expect(api.save).not.toHaveBeenCalled();expect(view.text()).toContain('123 行，未执行删除');view.unmount()
 })
 it('exposes independent auto policies without enabling global deletion',async()=>{
  api.save.mockResolvedValue({policy:{capacityAutoCleanup:true,replicaAutoCleanup:false},deletionExecutionEnabled:false,tableDetailLimit:100})
  const view=create();await flushPromises();const toggles=view.findAll('[role="switch"]');expect(toggles).toHaveLength(2)
  await toggles[0].trigger('click');expect(api.save).not.toHaveBeenCalled()
  await view.findAll('button').find(b=>b.text()==='保存留存策略')!.trigger('click');await flushPromises()
  expect(api.save).toHaveBeenCalledWith(expect.objectContaining({capacityAutoCleanup:true,replicaAutoCleanup:false}))
  expect(view.text()).toContain('删除执行已暂停');view.unmount()
 })
 it('does not turn an unavailable preview into zero rows',async()=>{
  api.preview.mockRejectedValue(new Error('预览未完成'))
  const view=create();await flushPromises();await view.findAll('button').find(b=>b.text()==='预览数据库历史清理')!.trigger('click');await flushPromises()
  expect(view.text()).toContain('预览未完成');expect(view.text()).not.toContain('待清理 0');view.unmount()
 })
 it('distinguishes approved capacity cleanup from unapproved replication cleanup',async()=>{
  api.settings.mockResolvedValue({policy:{capacityAutoCleanup:true,replicaAutoCleanup:false},deletionExecutionEnabled:true,capacityDeletionEnabled:true,replicaDeletionEnabled:false,tableDetailLimit:100})
  const view=create();await flushPromises();expect(view.text()).toContain('容量清理已授权');expect(view.text()).toContain('复制清理未授权');expect(api.save).not.toHaveBeenCalled();view.unmount()
 })
})
