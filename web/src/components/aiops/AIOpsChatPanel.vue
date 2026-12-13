<template>
  <div class="aiops-chat-panel" :class="`is-${mode}`">
    <!-- Workbench 模式左侧历史对话列表 -->
    <aside v-if="mode === 'workbench'" class="chat-sidebar">
      <div class="sidebar-top">
        <el-button class="new-chat-btn" @click="startNewSession">
          <el-icon style="margin-right: 5px"><Plus /></el-icon>
          新建调查对话
        </el-button>
        <el-input
          v-model="sessionKeyword"
          size="small"
          clearable
          placeholder="搜索历史调查对话..."
          class="sess-search-input"
          @keyup.enter="loadSessionList"
          @clear="loadSessionList"
        />
      </div>
      <div v-loading="sessionsLoading" class="session-list">
        <div v-if="!sessions.length" class="empty-sessions">暂无匹配的调查对话</div>
        <div
          v-for="s in sessions"
          :key="s.id"
          class="session-item"
          :class="{ active: currentSession?.id === s.id }"
          @click="selectSession(s.id)"
        >
          <div class="sess-title-row">
            <span class="sess-title" :title="s.title">{{ s.title }}</span>
            <div class="sess-actions">
              <el-button
                link
                size="small"
                class="sess-op-btn"
                @click.stop="handleRenameSession(s)"
              >
                改名
              </el-button>
              <el-button
                link
                type="danger"
                size="small"
                class="sess-op-btn"
                @click.stop="handleDeleteSession(s.id)"
              >
                删除
              </el-button>
            </div>
          </div>
          <div class="sess-meta">
            <span v-if="s.status === 'awaiting_approval'" class="sess-badge-pending">待确认上机</span>
            <span>{{ s.updatedAt }}</span>
          </div>
        </div>
      </div>
    </aside>

    <!-- 主对话区 -->
    <div class="chat-main">
      <!-- 顶部控制条 -->
      <div class="chat-toolbar">
        <div class="toolbar-left">
          <span class="toolbar-title">
            <el-icon><ChatDotRound /></el-icon>
            <span>{{ mode === 'drawer' ? '结合当前现场继续深潜对话' : (currentSession?.title || 'AI 全链路交互式深潜调查') }}</span>
          </span>
          <span v-if="anchorHint" class="anchor-pill">{{ anchorHint }}</span>
        </div>
        <div class="toolbar-right">
          <el-tooltip
            content="关闭时：上主机执行只读 SSH 命令前会弹出确认卡由你点击批准；开启后：本次会话内经 AST 白名单校验通过的只读命令将自动上机执行并连续分析"
            placement="top"
          >
            <div class="ssh-policy-switch">
              <span class="policy-label">只读上机命令自动执行</span>
              <el-switch v-model="autoApproveSsh" size="small" />
            </div>
          </el-tooltip>
          <el-button
            v-if="messages.length > 0"
            link
            size="small"
            class="toolbar-link-btn"
            @click="exportSessionMarkdown"
          >
            <el-icon style="margin-right: 3px"><Download /></el-icon>
            导出排障简报
          </el-button>
          <el-button v-if="messages.length > 0 && mode === 'drawer'" link size="small" @click="startNewSession">
            清空重问
          </el-button>
        </div>
      </div>

      <!-- 消息流滚动区 -->
      <div ref="msgScrollRef" class="chat-messages">
        <!-- 空状态引导卡片 -->
        <div v-if="!messages.length && !streaming" class="chat-welcome">
          <div class="welcome-title">
            {{ mode === 'drawer' ? '对当前研判结论还有疑问？直接让 AI 去目标主机或集群深潜核查' : '直接用自然语言提问，AI 可自动检索资产、读取指标日志并受控连接主机只读排查' }}
          </div>
          <div class="welcome-desc">
            支持直连 Linux 主机与跨网段站点网关反向隧道 SSH、Windows Agent 快照分流、K8s 容器日志与数据库实时锁等待穿透；所有上机命令均经 AST 语法树与敏感路径黑名单校验并留存审计。
          </div>
          <div class="suggestion-grid">
            <button
              v-for="(sug, idx) in suggestions"
              :key="idx"
              type="button"
              class="suggestion-card"
              @click="sendPrompt(sug)"
            >
              <span class="sug-index">{{ idx + 1 }}</span>
              <span>{{ sug }}</span>
            </button>
          </div>
        </div>

        <!-- 聚合后的对话与取证区块 -->
        <template v-for="block in displayBlocks" :key="block.key">
          <!-- 1. 用户提问 -->
          <div v-if="block.kind === 'user'" class="msg-row is-user">
            <div class="user-bubble">{{ block.message.content }}</div>
          </div>

          <!-- 2. 待人工批准的上机只读 SSH 卡片（始终醒目独立展示） -->
          <div v-else-if="block.kind === 'pending_ssh' && block.message.toolMeta" class="msg-row is-tool">
            <div class="ssh-approval-card">
              <div class="approval-head">
                <span class="approval-badge">待批准上机只读排查</span>
                <span class="approval-target">
                  目标主机：<strong>{{ block.message.toolMeta.hostName }} ({{ block.message.toolMeta.hostIp }})</strong>
                  <em v-if="block.message.toolMeta.viaSiteGateway" class="gw-tag">
                    经站点网关 {{ block.message.toolMeta.viaSiteGateway }} 穿透
                  </em>
                </span>
              </div>
              <div v-if="block.message.toolMeta.purpose" class="approval-purpose">
                排查目的：{{ block.message.toolMeta.purpose }}
              </div>
              <div class="approval-cmd-box">
                <code>{{ block.message.toolMeta.command }}</code>
                <div class="cmd-mini-actions">
                  <el-button link size="small" @click="copyText(block.message.toolMeta.command || '')">复制</el-button>
                  <el-button
                    v-if="block.message.toolMeta.hostId"
                    link
                    type="primary"
                    size="small"
                    @click="openInWebSSH(block.message.toolMeta)"
                  >
                    WebSSH 草稿 ↗
                  </el-button>
                </div>
              </div>
              <div class="approval-foot">
                <el-checkbox v-model="autoApproveSsh" size="small">
                  本次会话后续自动批准白名单只读命令
                </el-checkbox>
                <div class="approval-btns">
                  <el-button size="small" :disabled="streaming" @click="handleApproval(block.message, false)">
                    跳过此步
                  </el-button>
                  <el-button
                    size="small"
                    type="primary"
                    class="approve-run-btn"
                    :loading="streaming"
                    @click="handleApproval(block.message, true)"
                  >
                    批准上机执行
                  </el-button>
                </div>
              </div>
            </div>
          </div>

          <!-- 3. 同轮连续现场取证工具轨迹（紧凑时间轴折叠栏） -->
          <div v-else-if="block.kind === 'tool_group'" class="msg-row is-tool">
            <div class="tool-trace-group" :class="{ 'is-open': isGroupOpen(block) }">
              <div class="trace-group-bar" @click="toggleGroupOpen(block)">
                <div class="trace-bar-left">
                  <span class="trace-dot" :class="{ 'is-running': block.hasRunning, 'is-warn': block.hasIssue }" />
                  <strong class="trace-title">
                    {{ block.hasRunning ? '正在执行现场只读取证...' : `现场取证轨迹 · 共 ${block.tools.length} 步` }}
                  </strong>
                  <div class="trace-pills">
                    <span
                      v-for="(tItem, tIdx) in block.tools.slice(0, 3)"
                      :key="tIdx"
                      class="trace-step-pill"
                    >
                      {{ shortStepSummary(tItem) }}
                    </span>
                    <span v-if="block.tools.length > 3" class="trace-step-pill is-more">
                      +{{ block.tools.length - 3 }}
                    </span>
                  </div>
                </div>
                <div class="trace-bar-right">
                  <span v-if="block.totalMs > 0" class="trace-cost">总耗时 {{ block.totalMs }}ms</span>
                  <span class="trace-toggle-txt">{{ isGroupOpen(block) ? '收起明细 ▴' : '展开明细 ▾' }}</span>
                </div>
              </div>

              <div v-if="isGroupOpen(block)" class="trace-steps-body">
                <div v-if="block.leadNotes.length" class="trace-lead-note">
                  {{ block.leadNotes.join(' → ') }}
                </div>
                <div
                  v-for="tMsg in block.tools"
                  :key="tMsg.toolCallId || tMsg.id"
                  class="tool-exec-card"
                  :class="`is-${tMsg.toolMeta?.approvalStatus || 'auto'}`"
                >
                  <div class="tool-card-head" @click="toggleToolOutput(tMsg.toolCallId || String(tMsg.id))">
                    <div class="tool-head-left">
                      <span class="tool-status-dot" :class="`is-${tMsg.toolMeta?.approvalStatus || 'auto'}`" />
                      <strong class="tool-label">{{ tMsg.toolMeta?.toolLabel || tMsg.toolName }}</strong>
                      <span v-if="tMsg.toolMeta?.targetLabel" class="tool-target">{{ tMsg.toolMeta.targetLabel }}</span>
                      <span v-if="tMsg.toolMeta?.viaSiteGateway" class="gw-tag">
                        网关 {{ tMsg.toolMeta.viaSiteGateway }}
                      </span>
                    </div>
                    <div class="tool-head-right">
                      <span v-if="tMsg.toolMeta?.command" class="tool-exit-tag">exit={{ tMsg.toolMeta.exitCode }}</span>
                      <span v-if="(tMsg.toolMeta?.durationMs || 0) > 0" class="tool-cost">
                        {{ tMsg.toolMeta?.durationMs }}ms
                      </span>
                      <span class="tool-status-text">
                        {{ approvalStatusText(tMsg.toolMeta?.approvalStatus || 'auto') }}
                      </span>
                      <span v-if="tMsg.content || tMsg.toolMeta?.outputPreview" class="expand-caret">
                        {{ expandedTools[tMsg.toolCallId || String(tMsg.id)] ? '收起输出 ▴' : '原始输出 ▾' }}
                      </span>
                    </div>
                  </div>
                  <div v-if="tMsg.toolMeta?.command" class="tool-cmd-inline">
                    <code>$ {{ tMsg.toolMeta.command }}</code>
                  </div>
                  <div
                    v-if="tMsg.toolMeta?.summary && tMsg.toolMeta?.approvalStatus !== 'running'"
                    class="tool-summary-line"
                  >
                    {{ tMsg.toolMeta.summary }}
                  </div>
                  <pre
                    v-if="expandedTools[tMsg.toolCallId || String(tMsg.id)] && (tMsg.content || tMsg.toolMeta?.outputPreview)"
                    class="tool-output-pre"
                  >{{ tMsg.content || tMsg.toolMeta?.outputPreview }}</pre>
                </div>
              </div>
            </div>
          </div>

          <!-- 4. 结构化 AI 调查研判报告卡片 -->
          <div v-else-if="block.kind === 'assistant'" class="msg-row is-assistant">
            <article class="assistant-report-card">
              <header class="report-card-head">
                <div class="report-head-left">
                  <span class="report-badge">智能排障研判</span>
                  <span v-if="block.message.createdAt" class="report-time">{{ block.message.createdAt }}</span>
                </div>
                <div class="report-head-actions">
                  <button
                    type="button"
                    class="report-act-btn"
                    @click="copyText(stripFollowUps(block.message.content))"
                  >
                    复制结论
                  </button>
                  <button
                    type="button"
                    class="report-act-btn is-accent"
                    @click="toggleArchiveForMsg(block.message)"
                  >
                    {{ archivingMsgId === block.message.id ? '收起归档' : '沉淀为排障案例' }}
                  </button>
                </div>
              </header>

              <details v-if="block.message.reasoningText" class="reasoning-details">
                <summary>查看深度推理思考链</summary>
                <pre class="reasoning-pre">{{ block.message.reasoningText }}</pre>
              </details>

              <!-- eslint-disable-next-line vue/no-v-html -->
              <div
                class="assistant-md"
                @click="handleMarkdownAction"
                v-html="renderRichMarkdown(block.message.content)"
              />

              <!-- 内联 10 秒沉淀排障案例表单 -->
              <div v-if="archivingMsgId === block.message.id" class="inline-archive-box">
                <div class="inline-archive-title">归档至排障案例记忆库（Case Memory · 下次同类故障自动提示）</div>
                <div class="inline-archive-row">
                  <el-select v-model="archiveForm.rootCauseCategory" size="small" style="width: 175px">
                    <el-option value="config_change" label="配置与发版变更" />
                    <el-option value="node_resource" label="节点与宿主机资源瓶颈" />
                    <el-option value="network_dependency" label="网络与下游依赖故障" />
                    <el-option value="app_runtime" label="应用代码与运行时异常" />
                    <el-option value="hardware_storage" label="存储与硬件异常" />
                    <el-option value="false_positive" label="监控误报或日常核查" />
                  </el-select>
                  <el-input
                    v-model="archiveForm.symptomTitle"
                    size="small"
                    placeholder="故障对象 / 现象标题"
                    style="flex: 1"
                  />
                </div>
                <el-input
                  v-model="archiveForm.confirmedCause"
                  size="small"
                  placeholder="已确认的真实根因结论"
                />
                <div class="inline-archive-row">
                  <el-input
                    v-model="archiveForm.resolutionAction"
                    size="small"
                    placeholder="实际生效的恢复或优化处置措施（必填）"
                    style="flex: 1"
                  />
                  <el-button
                    size="small"
                    type="primary"
                    class="archive-save-btn"
                    :loading="archiveSubmitting"
                    @click="submitInlineArchive"
                  >
                    保存案例
                  </el-button>
                </div>
              </div>

              <!-- 仅在最新一条 AI 结论底部展示动态上下文下一步追问（不再常驻答非所问的通用提示词） -->
              <div
                v-if="block.isLastAssistant && !streaming && block.contextualFollowUps.length"
                class="contextual-followups"
              >
                <span class="followup-label">建议继续深潜：</span>
                <div class="followup-chips">
                  <button
                    v-for="(fu, fIdx) in block.contextualFollowUps"
                    :key="fIdx"
                    type="button"
                    class="followup-chip"
                    @click="sendPrompt(fu)"
                  >
                    <span>{{ fu }}</span>
                  </button>
                </div>
              </div>
            </article>
          </div>
        </template>

        <!-- 正在流式生成的实时气泡 -->
        <div v-if="streaming && (liveReasoning || liveContent || livePhase)" class="msg-row is-assistant">
          <article class="assistant-report-card is-streaming">
            <div v-if="livePhase && !liveContent" class="live-phase-line">
              <span class="pulse-dot" />
              <span>{{ livePhase }}</span>
            </div>
            <details v-if="liveReasoning" open class="reasoning-details">
              <summary>正在推演思考链...</summary>
              <pre class="reasoning-pre">{{ liveReasoning }}</pre>
            </details>
            <!-- eslint-disable-next-line vue/no-v-html -->
            <div
              v-if="liveContent"
              class="assistant-md"
              v-html="renderRichMarkdown(liveContent)"
            />
          </article>
        </div>
      </div>

      <!-- 底部输入框 -->
      <div class="chat-composer">
        <div class="composer-box">
          <el-input
            v-model="draft"
            type="textarea"
            :rows="2"
            resize="none"
            :disabled="streaming"
            placeholder="输入想排查的问题，例如：去 192.168.169.59 查看 p1c 容器退出日志，或查一下当前异常告警与高水位主机（Enter 发送，Shift+Enter 换行）"
            @keydown="handleKeydown"
          />
          <el-button
            v-if="!streaming"
            type="primary"
            class="send-btn"
            :disabled="!draft.trim()"
            @click="sendPrompt(draft)"
          >
            发送调查
          </el-button>
          <el-button v-else type="danger" plain class="send-btn" @click="stopStream">
            停止
          </el-button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ChatDotRound, Download, Plus } from '@element-plus/icons-vue'
import {
  archiveAIOpsCase,
  deleteAIOpsChatSession,
  getAIOpsChatSessionDetail,
  getAIOpsChatSuggestions,
  listAIOpsChatSessions,
  renameAIOpsChatSession,
  streamAIOpsChatApprove,
  streamAIOpsChatMessage,
  type ChatMessageItem,
  type ChatSessionItem,
  type ChatToolMeta,
  type DiagnosisTarget,
} from '@/api/aiops'
import { launchHostWebSSH } from '@/stores/aiopsDrawer'
import {
  deriveContextualFollowUps,
  normalizeCmdKey,
  renderInvestigationMarkdown,
  stripFollowUpsMarker,
} from './aiopsMarkdown'

const props = withDefaults(
  defineProps<{
    mode?: 'drawer' | 'workbench'
    baseRunId?: number
    anchorTarget?: DiagnosisTarget | null
    anchorTitle?: string
    initialPrompt?: string
  }>(),
  {
    mode: 'workbench',
    baseRunId: 0,
    anchorTarget: null,
    anchorTitle: '',
    initialPrompt: '',
  }
)

const sessions = ref<ChatSessionItem[]>([])
const sessionKeyword = ref('')
const sessionsLoading = ref(false)
const currentSession = ref<ChatSessionItem | null>(null)
const messages = ref<ChatMessageItem[]>([])
const suggestions = ref<string[]>([])

const draft = ref('')
const autoApproveSsh = ref(false)
const streaming = ref(false)
const livePhase = ref('')
const liveReasoning = ref('')
const liveContent = ref('')
const expandedTools = reactive<Record<string, boolean>>({})
const groupOpenMap = reactive<Record<string, boolean>>({})
const msgScrollRef = ref<HTMLElement | null>(null)

// Inline Case Memory Archival state
const archivingMsgId = ref<number | null>(null)
const archiveSubmitting = ref(false)
const archiveForm = reactive({
  rootCauseCategory: 'app_runtime',
  symptomTitle: '',
  confirmedCause: '',
  resolutionAction: '',
})

let abortCtrl: AbortController | null = null

const anchorHint = computed(() => {
  if (props.anchorTitle) return `已锚定现场：${props.anchorTitle}`
  if (currentSession.value?.anchorTargetKey) return `关联对象：${currentSession.value.anchorTargetKey}`
  return ''
})

// Track commands already executed in this session so we don't offer redundant "让 AI 执行" buttons for commands that already ran
const executedCommandsSet = computed(() => {
  const set = new Set<string>()
  for (const m of messages.value) {
    if (
      m.role === 'tool' &&
      m.toolMeta?.command &&
      (m.toolMeta.approvalStatus === 'auto' || m.toolMeta.approvalStatus === 'approved')
    ) {
      set.add(normalizeCmdKey(m.toolMeta.command))
    }
  }
  return set
})

// Track the most recently referenced Linux host in this conversation for 1-click WebSSH & contextual command execution
const latestKnownHost = computed(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    const meta = messages.value[i].toolMeta
    if (meta?.hostId) {
      return { hostId: meta.hostId, hostName: meta.hostName, hostIp: meta.hostIp }
    }
  }
  if (props.anchorTarget?.hostId) {
    return { hostId: props.anchorTarget.hostId, hostName: props.anchorTitle || '', hostIp: '' }
  }
  return null
})

type DisplayBlock =
  | { kind: 'user'; key: string; message: ChatMessageItem }
  | { kind: 'pending_ssh'; key: string; message: ChatMessageItem }
  | {
      kind: 'tool_group'
      key: string
      tools: ChatMessageItem[]
      leadNotes: string[]
      totalMs: number
      hasRunning: boolean
      hasIssue: boolean
    }
  | {
      kind: 'assistant'
      key: string
      message: ChatMessageItem
      isLastAssistant: boolean
      contextualFollowUps: string[]
    }

function isShortTransitionAssistant(msg: ChatMessageItem, nextMsg?: ChatMessageItem): boolean {
  if (msg.role !== 'assistant' || !nextMsg || nextMsg.role !== 'tool') return false
  const clean = stripFollowUpsMarker(msg.content).cleanText
  return clean.length > 0 && clean.length <= 100 && !clean.includes('## ') && !clean.includes('|---')
}

const displayBlocks = computed<DisplayBlock[]>(() => {
  const list = messages.value
  const blocks: DisplayBlock[] = []
  let i = 0

  while (i < list.length) {
    const m = list[i]
    if (m.role === 'user') {
      blocks.push({ kind: 'user', key: `u-${m.id || i}`, message: m })
      i++
      continue
    }

    if (m.role === 'tool' && m.toolMeta?.approvalStatus === 'pending') {
      blocks.push({ kind: 'pending_ssh', key: `p-${m.id || m.toolCallId || i}`, message: m })
      i++
      continue
    }

    // Group short pre-tool transition sentences + consecutive non-pending tool calls into one sleek trace rail
    if (m.role === 'tool' || isShortTransitionAssistant(m, list[i + 1])) {
      const groupKey = `tg-${m.id || m.toolCallId || i}`
      const tools: ChatMessageItem[] = []
      const leadNotes: string[] = []

      while (i < list.length) {
        const cur = list[i]
        if (cur.role === 'tool') {
          if (cur.toolMeta?.approvalStatus === 'pending') break
          tools.push(cur)
          i++
        } else if (isShortTransitionAssistant(cur, list[i + 1])) {
          leadNotes.push(stripFollowUpsMarker(cur.content).cleanText)
          i++
        } else {
          break
        }
      }

      if (tools.length > 0) {
        const totalMs = tools.reduce((sum, t) => sum + Number(t.toolMeta?.durationMs || 0), 0)
        const hasRunning = tools.some(t => t.toolMeta?.approvalStatus === 'running')
        const hasIssue = tools.some(t =>
          t.toolMeta?.approvalStatus === 'blocked' || t.toolMeta?.approvalStatus === 'error'
        )
        blocks.push({
          kind: 'tool_group',
          key: groupKey,
          tools,
          leadNotes,
          totalMs,
          hasRunning,
          hasIssue,
        })
        continue
      }
    }

    if (m.role === 'assistant') {
      blocks.push({
        kind: 'assistant',
        key: `a-${m.id || i}`,
        message: m,
        isLastAssistant: false,
        contextualFollowUps: [],
      })
    }
    i++
  }

  // Mark the final assistant block and attach dynamic contextual follow-ups
  for (let bIdx = blocks.length - 1; bIdx >= 0; bIdx--) {
    const blk = blocks[bIdx]
    if (blk.kind === 'assistant') {
      blk.isLastAssistant = true
      const hostHint = latestKnownHost.value?.hostIp || latestKnownHost.value?.hostName || ''
      blk.contextualFollowUps = deriveContextualFollowUps(
        blk.message.content,
        blk.message.followUps,
        hostHint,
        executedCommandsSet.value
      )
      break
    }
  }
  return blocks
})

function isGroupOpen(block: Extract<DisplayBlock, { kind: 'tool_group' }>): boolean {
  if (groupOpenMap[block.key] !== undefined) {
    return groupOpenMap[block.key]
  }
  return block.hasRunning
}

function toggleGroupOpen(block: Extract<DisplayBlock, { kind: 'tool_group' }>) {
  groupOpenMap[block.key] = !isGroupOpen(block)
}

function shortStepSummary(tMsg: ChatMessageItem): string {
  const meta = tMsg.toolMeta
  if (!meta) return tMsg.toolName || '取证步骤'
  if (meta.command) {
    const shortCmd = meta.command.length > 26 ? meta.command.slice(0, 26) + '…' : meta.command
    return `${meta.hostIp || meta.hostName || 'SSH'}: ${shortCmd}`
  }
  return meta.toolLabel.replace(/^(检索|读取|穿透核查)\s*/, '')
}

function stripFollowUps(raw: string): string {
  return stripFollowUpsMarker(raw).cleanText
}

function renderRichMarkdown(raw: string): string {
  return renderInvestigationMarkdown(raw, {
    canWebSSH: Boolean(latestKnownHost.value?.hostId),
    executedCommands: executedCommandsSet.value,
  })
}

function handleMarkdownAction(e: MouseEvent) {
  const target = (e.target as HTMLElement | null)?.closest?.('[data-md-action]') as HTMLElement | null
  if (!target) return
  const action = target.getAttribute('data-md-action')
  const payload = decodeURIComponent(target.getAttribute('data-payload') || '')
  if (!payload) return

  if (action === 'copy') {
    copyText(payload)
  } else if (action === 'run') {
    if (streaming.value) {
      ElMessage.info('请等待当前步骤完成后再执行')
      return
    }
    const hostHint = latestKnownHost.value?.hostIp || latestKnownHost.value?.hostName
    const prompt = hostHint
      ? `请在主机 ${hostHint} 上继续执行只读排查命令：\`${payload}\` 并结合结果分析`
      : `请执行只读排查命令：\`${payload}\` 并分析结果`
    sendPrompt(prompt)
  } else if (action === 'webssh') {
    if (latestKnownHost.value?.hostId) {
      launchHostWebSSH({
        hostId: latestKnownHost.value.hostId,
        hostName: latestKnownHost.value.hostName,
        hostIp: latestKnownHost.value.hostIp,
        prefillCommand: payload,
      })
    }
  }
}

function scrollToBottom() {
  nextTick(() => {
    const el = msgScrollRef.value
    if (el) {
      el.scrollTop = el.scrollHeight
    }
  })
}

function toggleToolOutput(key: string) {
  expandedTools[key] = !expandedTools[key]
}

function approvalStatusText(st: string) {
  const map: Record<string, string> = {
    running: '正在核查...',
    auto: '已自动读取',
    approved: '已批准上机',
    skipped: '已跳过',
    blocked: '安全护栏拦截',
    error: '执行异常',
    pending: '待批准',
  }
  return map[st] || st
}

async function loadSuggestions() {
  try {
    const sc = props.anchorTarget?.scenario || currentSession.value?.anchorScenario || ''
    const list = await getAIOpsChatSuggestions(sc || undefined)
    if (Array.isArray(list)) suggestions.value = list
  } catch {
    /* ignore */
  }
}

async function loadSessionList() {
  sessionsLoading.value = true
  try {
    const list = await listAIOpsChatSessions({
      baseRunId: props.mode === 'drawer' && props.baseRunId ? props.baseRunId : undefined,
      keyword: sessionKeyword.value.trim() || undefined,
      limit: 30,
    })
    sessions.value = Array.isArray(list) ? list : []
    if (props.mode === 'drawer' && props.baseRunId && sessions.value.length > 0 && !currentSession.value) {
      await selectSession(sessions.value[0].id)
    }
  } catch {
    /* ignore */
  } finally {
    sessionsLoading.value = false
  }
}

async function selectSession(sessionId: number) {
  if (!sessionId) return
  archivingMsgId.value = null
  try {
    const detail = await getAIOpsChatSessionDetail(sessionId)
    currentSession.value = detail.session
    autoApproveSsh.value = Boolean(detail.session.autoApproveSsh)
    messages.value = Array.isArray(detail.messages) ? detail.messages : []
    if (Array.isArray(detail.quickSuggestions) && detail.quickSuggestions.length) {
      suggestions.value = detail.quickSuggestions
    }
    scrollToBottom()
  } catch (err: any) {
    ElMessage.error(err?.message || '加载对话记录失败')
  }
}

function startNewSession() {
  stopStream()
  currentSession.value = null
  messages.value = []
  archivingMsgId.value = null
  liveReasoning.value = ''
  liveContent.value = ''
  livePhase.value = ''
  loadSuggestions()
}

async function handleRenameSession(sess: ChatSessionItem) {
  try {
    const res = await ElMessageBox.prompt('请输入新的调查对话标题', '重命名对话', {
      inputValue: sess.title,
      confirmButtonText: '保存',
      cancelButtonText: '取消',
      inputValidator: v => (v && v.trim().length > 0 ? true : '标题不能为空'),
    })
    const updated = await renameAIOpsChatSession(sess.id, res.value.trim())
    if (currentSession.value?.id === sess.id && updated) {
      currentSession.value.title = updated.title
    }
    await loadSessionList()
    ElMessage.success('会话标题已更新')
  } catch {
    /* cancelled */
  }
}

async function handleDeleteSession(id: number) {
  try {
    await ElMessageBox.confirm('确定删除该调查对话记录？', '删除确认', { type: 'warning' })
    await deleteAIOpsChatSession(id)
    if (currentSession.value?.id === id) {
      startNewSession()
    }
    await loadSessionList()
  } catch {
    /* cancelled */
  }
}

function toggleArchiveForMsg(msg: ChatMessageItem) {
  if (archivingMsgId.value === msg.id) {
    archivingMsgId.value = null
    return
  }
  const clean = stripFollowUps(msg.content)
  const firstMeaningful =
    clean
      .split('\n')
      .map(l => l.replace(/^[#*\-\d.\s>【】]+/, '').trim())
      .find(l => l.length >= 10 && !l.startsWith('|')) || clean.slice(0, 140)

  archiveForm.rootCauseCategory = 'app_runtime'
  archiveForm.symptomTitle =
    props.anchorTitle || currentSession.value?.title || 'AI 调查对话排障案例'
  archiveForm.confirmedCause = firstMeaningful.slice(0, 220)
  archiveForm.resolutionAction = ''
  archivingMsgId.value = msg.id
}

async function submitInlineArchive() {
  if (!archiveForm.symptomTitle.trim() || !archiveForm.confirmedCause.trim() || !archiveForm.resolutionAction.trim()) {
    ElMessage.warning('请填写故障现象标题、确认根因与实际恢复处置措施')
    return
  }
  archiveSubmitting.value = true
  try {
    const scenario = (props.anchorTarget?.scenario ||
      currentSession.value?.anchorScenario ||
      'host_incident') as any
    const targetScope =
      currentSession.value?.anchorTargetKey ||
      (latestKnownHost.value?.hostId ? `host:${latestKnownHost.value.hostId}` : 'chat:global')
    await archiveAIOpsCase({
      runId: props.baseRunId || currentSession.value?.baseRunId || undefined,
      scenario,
      targetScope,
      symptomTitle: archiveForm.symptomTitle.trim(),
      rootCauseCategory: archiveForm.rootCauseCategory,
      confirmedCause: archiveForm.confirmedCause.trim(),
      resolutionAction: archiveForm.resolutionAction.trim(),
    })
    ElMessage.success('已沉淀至排障案例记忆库')
    archivingMsgId.value = null
  } finally {
    archiveSubmitting.value = false
  }
}

function exportSessionMarkdown() {
  if (!messages.value.length) return
  const title = currentSession.value?.title || props.anchorTitle || 'OpsCenter-AI调查简报'
  const lines: string[] = [
    `# ${title}`,
    ``,
    `- 导出时间：${new Date().toLocaleString('zh-CN')}`,
    anchorHint.value ? `- ${anchorHint.value}` : '',
    ``,
    `---`,
    ``,
  ].filter((x, idx) => idx !== 3 || Boolean(x))

  for (const m of messages.value) {
    if (m.role === 'user') {
      lines.push(`## 提问 (${m.createdAt || ''})`, ``, m.content, ``)
    } else if (m.role === 'tool' && m.toolMeta) {
      lines.push(
        `> **取证工具**：${m.toolMeta.toolLabel}` +
          (m.toolMeta.targetLabel ? ` · \`${m.toolMeta.targetLabel}\`` : '') +
          (m.toolMeta.command ? ` · 命令 \`${m.toolMeta.command}\` (exit=${m.toolMeta.exitCode}, ${m.toolMeta.durationMs}ms)` : ''),
        ``
      )
    } else if (m.role === 'assistant' && m.content.trim()) {
      const clean = stripFollowUps(m.content)
      if (clean) {
        lines.push(clean, ``, `---`, ``)
      }
    }
  }

  const blob = new Blob([lines.join('\n')], { type: 'text/markdown;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  const safeName = title.replace(/[\\/:*?"<>|\s]+/g, '-').slice(0, 40) || 'aiops-report'
  a.href = url
  a.download = `${safeName}.md`
  a.click()
  URL.revokeObjectURL(url)
  ElMessage.success('已导出 Markdown 排障简报')
}

function stopStream() {
  if (abortCtrl) {
    abortCtrl.abort()
    abortCtrl = null
  }
  streaming.value = false
  livePhase.value = ''
}

function wireStreamCallbacks() {
  return {
    onSessionInit: (payload: { session: ChatSessionItem; userMessage: ChatMessageItem }) => {
      currentSession.value = payload.session
      autoApproveSsh.value = Boolean(payload.session.autoApproveSsh)
      const exists = messages.value.some(m => m.id === payload.userMessage.id)
      if (!exists) {
        messages.value.push(payload.userMessage)
      }
      livePhase.value = '正在分析问题并调度只读核查工具...'
      scrollToBottom()
    },
    onReasoningDelta: (delta: string) => {
      liveReasoning.value += delta
      scrollToBottom()
    },
    onContentDelta: (delta: string) => {
      livePhase.value = ''
      liveContent.value += delta
      scrollToBottom()
    },
    onToolStart: (meta: ChatToolMeta) => {
      liveContent.value = ''
      livePhase.value = `正在执行：${meta.toolLabel}${meta.targetLabel ? ` (${meta.targetLabel})` : ''}...`
      const idx = messages.value.findIndex(m => m.toolCallId && m.toolCallId === meta.toolCallId)
      const item: ChatMessageItem = {
        id: 0,
        sessionId: currentSession.value?.id || 0,
        role: 'tool',
        content: '',
        toolCallId: meta.toolCallId,
        toolName: meta.toolName,
        toolMeta: meta,
        createdAt: '',
      }
      if (idx >= 0) {
        messages.value[idx] = item
      } else {
        messages.value.push(item)
      }
      scrollToBottom()
    },
    onToolDone: (msg: ChatMessageItem) => {
      const idx = messages.value.findIndex(
        m => (msg.toolCallId && m.toolCallId === msg.toolCallId) || (msg.id && m.id === msg.id)
      )
      if (idx >= 0) {
        messages.value[idx] = msg
      } else {
        messages.value.push(msg)
      }
      if (msg.toolName === 'run_host_readonly_ssh' && msg.toolCallId) {
        expandedTools[msg.toolCallId] = true
      }
      livePhase.value = '已获取现场结果，正在综合研判...'
      scrollToBottom()
    },
    onPendingApproval: (msg: ChatMessageItem) => {
      const idx = messages.value.findIndex(
        m => (msg.toolCallId && m.toolCallId === msg.toolCallId) || (msg.id && m.id === msg.id)
      )
      if (idx >= 0) {
        messages.value[idx] = msg
      } else {
        messages.value.push(msg)
      }
      if (currentSession.value) {
        currentSession.value.status = 'awaiting_approval'
      }
      livePhase.value = ''
      liveContent.value = ''
      liveReasoning.value = ''
      scrollToBottom()
    },
    onTurnDone: (payload: { session: ChatSessionItem; message: ChatMessageItem }) => {
      currentSession.value = payload.session
      messages.value.push(payload.message)
      livePhase.value = ''
      liveContent.value = ''
      liveReasoning.value = ''
      if (props.mode === 'workbench') {
        loadSessionList()
      }
      scrollToBottom()
    },
    onError: (message: string) => {
      ElMessage.error(message || '调查对话失败')
    },
  }
}

async function sendPrompt(rawText: string) {
  const text = (rawText || '').trim()
  if (!text || streaming.value) return
  draft.value = ''
  liveReasoning.value = ''
  liveContent.value = ''
  livePhase.value = '正在连接智能调查引擎...'
  streaming.value = true
  abortCtrl = new AbortController()

  try {
    await streamAIOpsChatMessage(
      {
        sessionId: currentSession.value?.id || undefined,
        message: text,
        baseRunId: props.baseRunId || undefined,
        anchorTarget: props.anchorTarget || undefined,
        autoApproveSsh: autoApproveSsh.value,
      },
      wireStreamCallbacks(),
      abortCtrl.signal
    )
  } catch (err: any) {
    if (err?.name !== 'AbortError') {
      ElMessage.error(err?.message || '发送调查提问失败')
    }
  } finally {
    streaming.value = false
    livePhase.value = ''
    abortCtrl = null
  }
}

async function handleApproval(msg: ChatMessageItem, approve: boolean) {
  if (!currentSession.value || !msg.id || streaming.value) return
  liveReasoning.value = ''
  liveContent.value = ''
  livePhase.value = approve ? '正在连接目标主机执行只读排查命令...' : '正在跳过命令并继续汇总...'
  streaming.value = true
  abortCtrl = new AbortController()

  try {
    await streamAIOpsChatApprove(
      {
        sessionId: currentSession.value.id,
        messageId: msg.id,
        approve,
        autoApproveSession: autoApproveSsh.value,
      },
      wireStreamCallbacks(),
      abortCtrl.signal
    )
  } catch (err: any) {
    if (err?.name !== 'AbortError') {
      ElMessage.error(err?.message || '处理上机命令确认失败')
    }
  } finally {
    streaming.value = false
    livePhase.value = ''
    abortCtrl = null
  }
}

function handleKeydown(e: KeyboardEvent | Event) {
  const ke = e as KeyboardEvent
  if (ke.key === 'Enter' && !ke.shiftKey) {
    ke.preventDefault()
    sendPrompt(draft.value)
  }
}

async function copyText(txt: string) {
  if (!txt) return
  try {
    await navigator.clipboard.writeText(txt)
    ElMessage.success('内容已复制')
  } catch {
    ElMessage.warning('复制失败，请手动选中复制')
  }
}

function openInWebSSH(meta: ChatToolMeta) {
  if (!meta.hostId) return
  launchHostWebSSH({
    hostId: meta.hostId,
    hostName: meta.hostName,
    hostIp: meta.hostIp,
    prefillCommand: meta.command,
  })
}

watch(
  () => [props.baseRunId, props.anchorTarget],
  () => {
    if (props.mode === 'drawer') {
      currentSession.value = null
      messages.value = []
      loadSuggestions()
      if (props.baseRunId) {
        loadSessionList()
      }
    }
  }
)

watch(
  () => props.initialPrompt,
  val => {
    if (val && val.trim()) {
      startNewSession()
      nextTick(() => sendPrompt(val))
    }
  }
)

onMounted(() => {
  loadSuggestions()
  loadSessionList()
  if (props.initialPrompt && props.initialPrompt.trim()) {
    nextTick(() => sendPrompt(props.initialPrompt))
  }
})

onBeforeUnmount(() => {
  stopStream()
})
</script>

<style scoped>
.aiops-chat-panel {
  display: flex;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  overflow: hidden;
}

.aiops-chat-panel.is-workbench {
  min-height: 640px;
  max-height: 76vh;
}

.aiops-chat-panel.is-drawer {
  min-height: 260px;
  max-height: 580px;
}

/* 左侧历史会话栏 */
.chat-sidebar {
  width: 248px;
  flex-shrink: 0;
  border-right: 1px solid #e2e8f0;
  background: #f8fafc;
  display: flex;
  flex-direction: column;
}

.sidebar-top {
  padding: 12px;
  border-bottom: 1px solid #e2e8f0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.new-chat-btn {
  width: 100%;
  background: #0f172a;
  border-color: #0f172a;
  color: #ffffff;
  font-weight: 600;
}
.new-chat-btn:hover {
  background: #1e293b;
  border-color: #1e293b;
  color: #fde68a;
}

.session-list {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.empty-sessions {
  padding: 24px 12px;
  text-align: center;
  color: #94a3b8;
  font-size: 12.5px;
}

.session-item {
  padding: 9px 10px;
  border-radius: 8px;
  cursor: pointer;
  border: 1px solid transparent;
  transition: background-color 0.15s, border-color 0.15s;
}
.session-item:hover {
  background: #f1f5f9;
}
.session-item.active {
  background: #ffffff;
  border-color: #cbd5e1;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.05);
}

.sess-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}
.sess-title {
  font-size: 13px;
  font-weight: 600;
  color: #1e293b;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sess-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  opacity: 0;
  flex-shrink: 0;
  transition: opacity 0.15s;
}
.session-item:hover .sess-actions {
  opacity: 1;
}
.sess-op-btn {
  padding: 0 2px !important;
  font-size: 11.5px;
}
.sess-meta {
  margin-top: 4px;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}
.sess-badge-pending {
  padding: 1px 6px;
  border-radius: 4px;
  background: #fef3c7;
  color: #b45309;
  font-weight: 600;
}

/* 主对话面板 */
.chat-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: #f8fafc;
}

.chat-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 18px;
  background: #ffffff;
  border-bottom: 1px solid #e2e8f0;
}

.toolbar-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.toolbar-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}

.anchor-pill {
  padding: 2px 9px;
  border-radius: 999px;
  background: #fbf3da;
  border: 1px solid #ebd594;
  color: #7c580b;
  font-size: 11.5px;
  font-weight: 600;
}

.toolbar-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.toolbar-link-btn {
  color: #334155;
  font-weight: 500;
}
.toolbar-link-btn:hover {
  color: #0f172a;
}

.ssh-policy-switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
}
.policy-label {
  font-size: 12px;
  color: #475569;
}

.chat-messages {
  flex: 1;
  overflow-y: auto;
  padding: 18px 20px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

/* 欢迎空状态 */
.chat-welcome {
  max-width: 780px;
  margin: auto;
  padding: 22px 24px;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
}
.welcome-title {
  font-size: 15px;
  font-weight: 700;
  color: #0f172a;
  margin-bottom: 6px;
}
.welcome-desc {
  font-size: 12.5px;
  color: #64748b;
  margin-bottom: 16px;
  line-height: 1.65;
}
.suggestion-grid {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.suggestion-card {
  display: flex;
  align-items: center;
  gap: 10px;
  text-align: left;
  padding: 10px 14px;
  border-radius: 8px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #1e293b;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s, background-color 0.15s;
}
.suggestion-card:hover {
  border-color: #d4af37;
  background: #fffdf7;
  color: #0f172a;
}
.sug-index {
  width: 20px;
  height: 20px;
  border-radius: 5px;
  background: #0f172a;
  color: #fde68a;
  font-size: 11px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

/* 消息气泡行 */
.msg-row {
  display: flex;
  width: 100%;
}
.msg-row.is-user {
  justify-content: flex-end;
}
.user-bubble {
  max-width: 78%;
  padding: 10px 15px;
  border-radius: 12px 12px 2px 12px;
  background: #0f172a;
  color: #f8fafc;
  font-size: 13.5px;
  line-height: 1.58;
  white-space: pre-wrap;
  word-break: break-word;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
}

.msg-row.is-assistant,
.msg-row.is-tool {
  justify-content: flex-start;
}

/* 同轮取证工具折叠时间轴 */
.tool-trace-group {
  width: 100%;
  border-radius: 10px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  overflow: hidden;
}
.trace-group-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 14px;
  background: #f1f5f9;
  cursor: pointer;
  user-select: none;
}
.trace-group-bar:hover {
  background: #e2e8f0;
}
.trace-bar-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}
.trace-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #15803d;
  flex-shrink: 0;
}
.trace-dot.is-running {
  background: #d97706;
  animation: aiopsPulse 1.1s infinite ease-in-out;
}
.trace-dot.is-warn {
  background: #b91c1c;
}
.trace-title {
  font-size: 12.5px;
  color: #0f172a;
  white-space: nowrap;
}
.trace-pills {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}
.trace-step-pill {
  padding: 1px 8px;
  border-radius: 5px;
  background: #ffffff;
  border: 1px solid #cbd5e1;
  color: #334155;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11px;
}
.trace-step-pill.is-more {
  background: #0f172a;
  border-color: #0f172a;
  color: #fde68a;
}
.trace-bar-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}
.trace-cost {
  font-size: 11.5px;
  color: #64748b;
  font-variant-numeric: tabular-nums;
}
.trace-toggle-txt {
  font-size: 11.5px;
  font-weight: 600;
  color: #0f172a;
}
.trace-steps-body {
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  border-top: 1px solid #e2e8f0;
  background: #f8fafc;
}
.trace-lead-note {
  font-size: 12px;
  color: #64748b;
  padding: 2px 4px;
}

/* 结构化 AI 调查研判报告卡片 */
.assistant-report-card {
  width: 100%;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  padding: 14px 20px 16px;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.03);
}
.assistant-report-card.is-streaming {
  border-color: #ebd594;
}

.report-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid #f1f5f9;
}
.report-head-left {
  display: flex;
  align-items: center;
  gap: 8px;
}
.report-badge {
  padding: 2px 8px;
  border-radius: 5px;
  background: #111827;
  color: #fde68a;
  font-size: 11.5px;
  font-weight: 600;
}
.report-time {
  font-size: 11.5px;
  color: #94a3b8;
  font-variant-numeric: tabular-nums;
}
.report-head-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.report-act-btn {
  padding: 3px 9px;
  border-radius: 6px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #475569;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}
.report-act-btn:hover {
  border-color: #94a3b8;
  color: #0f172a;
}
.report-act-btn.is-accent {
  border-color: #ebd594;
  background: #fffcf2;
  color: #7c580b;
}
.report-act-btn.is-accent:hover {
  background: #111827;
  border-color: #111827;
  color: #fde68a;
}

.live-phase-line {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12.5px;
  color: #8c6816;
  font-weight: 600;
}
.pulse-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #d97706;
  animation: aiopsPulse 1.2s infinite ease-in-out;
}
@keyframes aiopsPulse {
  0%, 100% { opacity: 0.35; transform: scale(0.9); }
  50% { opacity: 1; transform: scale(1.15); }
}

.reasoning-details {
  margin-bottom: 12px;
  font-size: 12px;
  color: #64748b;
}
.reasoning-details summary {
  cursor: pointer;
  user-select: none;
  font-weight: 500;
}
.reasoning-pre {
  margin: 6px 0 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  color: #475569;
  font-size: 12px;
  line-height: 1.55;
  white-space: pre-wrap;
  max-height: 190px;
  overflow-y: auto;
}

/* ==================== 富文本 GFM 排障报告排版系统 ==================== */
.assistant-md {
  font-size: 13.5px;
  line-height: 1.7;
  color: #1e293b;
  word-break: break-word;
}

.assistant-md :deep(.md-sec-heading) {
  margin: 16px 0 9px;
  padding: 4px 0 4px 10px;
  border-left: 3px solid #334155;
  font-size: 14.5px;
  font-weight: 700;
  color: #0f172a;
  line-height: 1.35;
}
.assistant-md :deep(.md-sec-heading:first-child) {
  margin-top: 2px;
}
.assistant-md :deep(.md-sec-heading.is-verdict) {
  border-left-color: #d97706;
  background: linear-gradient(90deg, #fffbeb 0%, rgba(255, 251, 235, 0) 85%);
  padding: 6px 10px;
  border-radius: 0 6px 6px 0;
}
.assistant-md :deep(.md-sec-heading.is-next) {
  border-left-color: #0f172a;
}

.assistant-md :deep(.md-sub-heading) {
  margin: 13px 0 6px;
  font-size: 13.5px;
  font-weight: 700;
  color: #0f172a;
}
.assistant-md :deep(.md-minor-heading) {
  margin: 10px 0 4px;
  font-size: 13px;
  font-weight: 600;
  color: #334155;
}

.assistant-md :deep(.md-para) {
  margin: 6px 0 9px;
}

.assistant-md :deep(.md-list) {
  margin: 6px 0 11px;
  padding-left: 20px;
}
.assistant-md :deep(.md-list li) {
  margin: 4px 0;
  line-height: 1.66;
}
.assistant-md :deep(.md-sub-item) {
  margin-top: 3px;
  padding-left: 4px;
  font-size: 12.8px;
  color: #475569;
}

.assistant-md :deep(.md-quote) {
  margin: 10px 0;
  padding: 8px 13px;
  border-left: 3px solid #cbd5e1;
  background: #f8fafc;
  border-radius: 0 8px 8px 0;
  color: #475569;
  font-size: 13px;
}

.assistant-md :deep(.md-hr) {
  border: 0;
  border-top: 1px solid #e2e8f0;
  margin: 14px 0;
}

/* GFM 数据表格与语义状态徽章 */
.assistant-md :deep(.md-table-wrap) {
  margin: 10px 0 14px;
  width: 100%;
  overflow-x: auto;
  border: 1px solid #e2e8f0;
  border-radius: 9px;
  background: #ffffff;
}
.assistant-md :deep(.md-table) {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
  line-height: 1.5;
  font-variant-numeric: tabular-nums;
}
.assistant-md :deep(.md-table thead th) {
  padding: 8px 12px;
  background: #f1f5f9;
  color: #0f172a;
  font-weight: 700;
  border-bottom: 1px solid #cbd5e1;
  white-space: nowrap;
}
.assistant-md :deep(.md-table tbody td) {
  padding: 8px 12px;
  border-bottom: 1px solid #f1f5f9;
  color: #1e293b;
  vertical-align: middle;
}
.assistant-md :deep(.md-table tbody tr:nth-child(even) td) {
  background: #fafbfd;
}
.assistant-md :deep(.md-table tbody tr:last-child td) {
  border-bottom: none;
}
.assistant-md :deep(.md-table tbody tr:hover td) {
  background: #f8fafc;
}

.assistant-md :deep(.md-status-pill) {
  display: inline-block;
  padding: 1px 7px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1.45;
}
.assistant-md :deep(.md-status-pill.is-ok) {
  background: #dcfce7;
  color: #15803d;
}
.assistant-md :deep(.md-status-pill.is-danger) {
  background: #fee2e2;
  color: #b91c1c;
}
.assistant-md :deep(.md-status-pill.is-warn) {
  background: #fef3c7;
  color: #b45309;
}
.assistant-md :deep(.md-metric-hot) {
  font-weight: 700;
  color: #b91c1c;
  background: #fef2f2;
  padding: 0 5px;
  border-radius: 4px;
}
.assistant-md :deep(.md-cell-muted) {
  color: #94a3b8;
}

/* 行内代码与一键可执行命令胶囊 */
.assistant-md :deep(.md-inline-code) {
  padding: 1.5px 6px;
  border-radius: 5px;
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
}
.assistant-md :deep(.md-cmd-inline-wrap) {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  vertical-align: baseline;
}
.assistant-md :deep(.md-inline-code.is-cmd) {
  background: #0f172a;
  border-color: #0f172a;
  color: #f8fafc;
}
.assistant-md :deep(.md-inline-run-btn) {
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid #ebd594;
  background: #fbf3da;
  color: #7c580b;
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
  line-height: 1.4;
}
.assistant-md :deep(.md-inline-run-btn:hover) {
  background: #111827;
  border-color: #111827;
  color: #fde68a;
}

/* 终端代码块卡片 */
.assistant-md :deep(.md-code-card) {
  margin: 10px 0 12px;
  border-radius: 9px;
  border: 1px solid #1e293b;
  background: #0f172a;
  overflow: hidden;
}
.assistant-md :deep(.md-code-head) {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 12px;
  background: #1e293b;
  border-bottom: 1px solid #334155;
}
.assistant-md :deep(.md-code-lang) {
  font-size: 11px;
  font-weight: 600;
  color: #94a3b8;
}
.assistant-md :deep(.md-code-actions) {
  display: flex;
  align-items: center;
  gap: 6px;
}
.assistant-md :deep(.md-code-btn) {
  padding: 2px 8px;
  border-radius: 5px;
  border: 1px solid #475569;
  background: transparent;
  color: #e2e8f0;
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s;
}
.assistant-md :deep(.md-code-btn:hover) {
  background: #334155;
  color: #ffffff;
}
.assistant-md :deep(.md-code-btn.is-run) {
  border-color: #d97706;
  background: #d97706;
  color: #ffffff;
  font-weight: 600;
}
.assistant-md :deep(.md-code-btn.is-run:hover) {
  background: #b45309;
}
.assistant-md :deep(.md-code-btn.is-ssh) {
  border-color: #fde68a;
  color: #fde68a;
}
.assistant-md :deep(.md-code-block) {
  margin: 0;
  padding: 10px 13px;
  color: #f1f5f9;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12.3px;
  line-height: 1.55;
  overflow-x: auto;
}

.assistant-md :deep(.md-link) {
  color: #1d4ed8;
  text-decoration: underline;
}

/* 内联沉淀案例面板 */
.inline-archive-box {
  margin-top: 12px;
  padding: 12px 14px;
  border-radius: 9px;
  background: #f8fafc;
  border: 1px solid #cbd5e1;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.inline-archive-title {
  font-size: 12.5px;
  font-weight: 700;
  color: #0f172a;
}
.inline-archive-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.archive-save-btn {
  background: #0f172a !important;
  border-color: #0f172a !important;
}

/* 动态上下文下一步追问 */
.contextual-followups {
  margin-top: 14px;
  padding-top: 11px;
  border-top: 1px dashed #e2e8f0;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.followup-label {
  font-size: 11.5px;
  font-weight: 600;
  color: #64748b;
}
.followup-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
}
.followup-chip {
  padding: 5px 12px;
  border-radius: 7px;
  border: 1px solid #e2e8f0;
  background: #f8fafc;
  color: #1e293b;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  text-align: left;
  transition: all 0.15s;
}
.followup-chip:hover {
  border-color: #111827;
  background: #111827;
  color: #fde68a;
}

/* 待确认上机只读 SSH 卡片 */
.ssh-approval-card {
  width: 100%;
  padding: 13px 16px;
  border-radius: 10px;
  background: #fffbeb;
  border: 1px solid #f59e0b;
}
.approval-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 6px;
}
.approval-badge {
  padding: 2px 8px;
  border-radius: 5px;
  background: #d97706;
  color: #ffffff;
  font-size: 11.5px;
  font-weight: 700;
}
.approval-target {
  font-size: 13px;
  color: #1e293b;
}
.gw-tag {
  margin-left: 6px;
  padding: 1px 6px;
  border-radius: 4px;
  background: #e0f2fe;
  color: #0369a1;
  font-style: normal;
  font-size: 11.5px;
}
.approval-purpose {
  font-size: 12.5px;
  color: #78350f;
  margin-bottom: 8px;
}
.approval-cmd-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 12px;
  border-radius: 7px;
  background: #0f172a;
  color: #f8fafc;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12.5px;
  margin-bottom: 10px;
}
.approval-cmd-box code {
  word-break: break-all;
}
.cmd-mini-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}
.approval-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}
.approval-btns {
  display: flex;
  align-items: center;
  gap: 8px;
}
.approve-run-btn {
  background: #0f172a;
  border-color: #0f172a;
}

/* 单步工具明细卡片 */
.tool-exec-card {
  width: 100%;
  border-radius: 8px;
  border: 1px solid #e2e8f0;
  background: #ffffff;
  overflow: hidden;
}
.tool-exec-card.is-blocked,
.tool-exec-card.is-error {
  border-color: #fecaca;
  background: #fef2f2;
}
.tool-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 7px 12px;
  cursor: pointer;
  user-select: none;
}
.tool-head-left,
.tool-head-right {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
}
.tool-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #10b981;
}
.tool-status-dot.is-running {
  background: #d97706;
}
.tool-status-dot.is-blocked,
.tool-status-dot.is-error {
  background: #ef4444;
}
.tool-status-dot.is-skipped {
  background: #94a3b8;
}
.tool-label {
  font-size: 12.5px;
  color: #0f172a;
}
.tool-target {
  font-size: 12px;
  color: #475569;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.tool-exit-tag,
.tool-cost {
  font-size: 11.5px;
  color: #64748b;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.tool-status-text {
  font-size: 11.5px;
  font-weight: 600;
  color: #475569;
}
.expand-caret {
  font-size: 11.5px;
  color: #0f172a;
  font-weight: 600;
}
.tool-cmd-inline {
  padding: 2px 12px 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: #0369a1;
}
.tool-summary-line {
  padding: 0 12px 7px;
  font-size: 12px;
  color: #64748b;
}
.tool-output-pre {
  margin: 0;
  padding: 10px 12px;
  background: #0f172a;
  color: #e2e8f0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  max-height: 260px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

/* 底部输入栏 */
.chat-composer {
  padding: 10px 16px 12px;
  border-top: 1px solid #e2e8f0;
  background: #ffffff;
}
.composer-box {
  display: flex;
  align-items: flex-end;
  gap: 10px;
}
.send-btn {
  height: 52px;
  padding: 0 20px;
  background: #0f172a;
  border-color: #0f172a;
  font-weight: 600;
}
.send-btn:hover:not(:disabled) {
  background: #1e293b;
  border-color: #1e293b;
  color: #fde68a;
}
</style>
