import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { createArthasWebSocket, newArthasTaskId, type ArthasCommandSpec } from '@/api/arthas'
import { ArthasOutputParser, cleanArthasOutput, type MonitorRecord } from './arthasOutput'
interface Target { clusterId: number | null; namespace: string; pod: string; container: string; processId: string; podUid?: string; attached: boolean }
export function useArthasCommand(props: Target, kind: 'trace' | 'watch' | 'monitor') {
  const phase = ref('idle'), rawOutput = ref(''), count = ref(0), records = ref<MonitorRecord[]>([])
  const starting = computed(() => phase.value === 'starting')
  const running = computed(() => phase.value === 'running' || phase.value === 'stopping')
  const cleanOutput = computed(() => cleanArthasOutput(rawOutput.value))
  let socket: WebSocket | null = null, generation = 0, stopping = false, terminal = false
  let parser = makeParser()
  function makeParser() { return new ArthasOutputParser(kind, record => { count.value++; if (record) records.value = [...records.value.slice(-499), record] }) }
  function append(value: string) { rawOutput.value = (rawOutput.value + value).slice(-2 * 1024 * 1024) }
  function clear() { rawOutput.value = ''; count.value = 0; records.value = []; parser = makeParser() }
  function stop() { stopping = true; if (socket?.readyState === WebSocket.OPEN) { phase.value = 'stopping'; socket.send(JSON.stringify({ type: 'stop' })) } }
  function dispose() { generation++; stopping = true; if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'stop' })); socket?.close(); socket = null; phase.value = 'idle' }
  function start(spec: Omit<ArthasCommandSpec, 'kind'>) {
    if (!props.attached || !props.clusterId || !spec.classPattern || !spec.methodPattern) { ElMessage.warning('请选择进程并填写类名和方法名'); return }
    dispose(); const ticket = generation; stopping = false; terminal = false; clear(); phase.value = 'starting'
    const current = createArthasWebSocket({ clusterId: props.clusterId, namespace: props.namespace, pod: props.pod, container: props.container, processId: props.processId, podUid: props.podUid, taskId: newArthasTaskId() }); socket = current
    current.onopen = () => { if (ticket !== generation) return; current.send(JSON.stringify(stopping ? {type:'stop'} : {type:'command',spec:{...spec,kind}})) }
    current.onmessage = message => {
      if (ticket !== generation) return
      try {
        const data = JSON.parse(message.data)
        if (data.type === 'output') { append(data.content || ''); parser.push(data.content || ''); return }
        if (data.type === 'running') { if (!stopping) phase.value = 'running'; append('[INFO] 诊断命令已开始\n'); return }
        if (data.type === 'starting') { append('[INFO] '+data.content+'\n'); return }
        if (['completed','stopped','failed'].includes(data.type)) {
          parser.finish(); terminal = true; phase.value = data.type; append(`\n[${data.type === 'failed' ? 'ERROR' : 'INFO'}] ${data.content || ''}\n`)
          if (data.type === 'failed') ElMessage.error(data.content || '诊断失败')
          current.close(); if (socket === current) socket = null
        }
      } catch { append('[ERROR] 收到无法解析的诊断响应\n'); phase.value = 'failed'; terminal = true; current.close() }
    }
    current.onerror = () => { if (ticket !== generation || terminal) return; terminal = true; phase.value = 'failed'; append('[ERROR] 诊断连接失败，请检查网络与访问权限\n') }
    current.onclose = () => { if (ticket !== generation || terminal) return; parser.finish(); phase.value = 'failed'; append('\n[ERROR] 连接意外断开，未收到结束确认；后端正在清理任务\n'); socket = null }
  }
  watch(() => [props.attached, props.clusterId, props.namespace, props.pod, props.podUid, props.container, props.processId], () => { dispose(); clear() })
  onBeforeUnmount(dispose)
  return { starting, running, rawOutput, cleanOutput, count, records, phase, start, stop, clear }
}
