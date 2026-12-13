<template><section class="debug-terminal"><div class="terminal-heading"><span>{{ status }}</span><el-button size="small" @click="disconnect">断开终端连接</el-button></div><div ref="host" class="terminal-host" aria-label="临时调试终端" /><p>断开连接不会删除临时容器，也不代表容器中的进程已停止。</p></section></template>
<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { debugTerminalConnection, type DebugSession } from '@/api/debugSessions'
const props = defineProps<{ session: DebugSession }>()
const host = ref<HTMLElement>(), status = ref('正在连接临时调试终端')
let terminal: Terminal | null = null, socket: WebSocket | null = null, observer: ResizeObserver | null = null
function disconnect() { socket?.close(); socket = null; status.value = '终端连接已断开' }
onMounted(async () => {
  await nextTick(); if (!host.value) return
  try {
    const connection = debugTerminalConnection(props.session, localStorage.getItem('token') || '')
    terminal = new Terminal({ cursorBlink: true, fontSize: 13, cols: 100, rows: 24, scrollback: 2000, convertEol: true })
    const fit = new FitAddon(); terminal.loadAddon(fit); terminal.open(host.value); fit.fit()
    const ws = new WebSocket(connection.url, connection.protocols); socket = ws
    ws.onopen = () => { if (socket !== ws) return; status.value = '临时调试终端已连接'; terminal?.focus(); ws.send(JSON.stringify({ type: 'resize', cols: terminal?.cols, rows: terminal?.rows })) }
    ws.onmessage = event => { if (socket === ws && typeof event.data === 'string') terminal?.write(event.data) }
    ws.onerror = () => { if (socket === ws) status.value = '连接失败，请刷新会话状态和权限后重试' }
    ws.onclose = () => { if (socket === ws) { status.value = '终端连接已断开'; socket = null } }
    terminal.onData(data => { if (socket?.readyState === WebSocket.OPEN) socket.send(data) })
    observer = new ResizeObserver(() => { fit.fit(); if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'resize', cols: terminal?.cols, rows: terminal?.rows })) }); observer.observe(host.value)
  } catch (error: any) { status.value = error.message || '终端初始化失败' }
})
onBeforeUnmount(() => { disconnect(); observer?.disconnect(); terminal?.dispose() })
</script>
<style scoped>
.debug-terminal { margin-top: 18px; min-width: 0; }.terminal-heading { display: flex; justify-content: space-between; gap: 12px; align-items: center; margin-bottom: 10px; }.terminal-host { height: 360px; background: #000; padding: 10px; overflow: hidden; }p { font-size: 13px; color: #6b7280; }
</style>
