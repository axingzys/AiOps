import request from '@/utils/request'

export interface TerminalConnectionTicket {
  ticket: string
  expiresAt: string
  expiresIn: number
  path: string
  subprotocol: string
}

/**
 * 申请仅能用于指定主机一次 WebSocket 握手的短期凭据。
 * 长期登录 token 只通过 Authorization header 发送，不再放入 WebSocket URL。
 */
export const createTerminalConnectionTicket = (hostId: number) => {
  return request.post<any, TerminalConnectionTicket>(`/api/v1/asset/terminal/${hostId}/ticket`)
}

export const terminalWebSocketProtocols = (ticket: TerminalConnectionTicket) => [
  ticket.subprotocol,
  `opshub-ticket.${ticket.ticket}`
]

// 终端审计API

/**
 * 获取终端会话列表
 */
export const getTerminalSessions = (params: {
  page: number
  pageSize: number
  keyword?: string
}) => {
  return request.get('/api/v1/terminal-sessions', { params })
}

/**
 * 播放终端会话录制
 */
export const playTerminalSession = (id: number) => {
  return request.get(`/api/v1/terminal-sessions/${id}/play`, {
    responseType: 'text'
  })
}

/**
 * 下载终端会话录制
 */
export const downloadTerminalSession = (id: number) => {
  return request.get(`/api/v1/terminal-sessions/${id}/download`, {
    responseType: 'blob'
  })
}

/**
 * 获取终端会话高危命令记录
 */
export const getTerminalSessionEvents = (id: number) => {
  return request.get(`/api/v1/terminal-sessions/${id}/events`)
}
