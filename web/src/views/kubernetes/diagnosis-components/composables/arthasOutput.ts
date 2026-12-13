export interface MonitorRecord {
  timestamp: string; class: string; method: string; total: number; success: number; fail: number;
  avgRt: number; failRate: string; minRt: number | null; maxRt: number | null
}
export const cleanArthasOutput = (value: string) => value.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '').replace(/\x1b\][^\x07]*(?:\x07)/g, '')
export class ArthasOutputParser {
  private pending = ''
  private readonly kind: 'trace' | 'watch' | 'monitor'
  private readonly onRecord: (record?: MonitorRecord) => void

  constructor(kind: 'trace' | 'watch' | 'monitor', onRecord: (record?: MonitorRecord) => void) {
    this.kind = kind
    this.onRecord = onRecord
  }

  push(chunk: string) {
    this.pending += chunk
    if (this.pending.length > 1024 * 1024) this.pending = this.pending.slice(-1024 * 1024)
    let index: number
    while ((index = this.pending.indexOf('\n')) >= 0) {
      this.line(this.pending.slice(0, index)); this.pending = this.pending.slice(index + 1)
    }
  }
  finish() { if (this.pending) this.line(this.pending); this.pending = '' }
  private line(value: string) {
    const line = cleanArthasOutput(value).replace(/\r/g, '').trim()
    if (this.kind === 'trace') { if (/^[`|+\-\s]*ts=/.test(line)) this.onRecord(); return }
    if (this.kind === 'watch') { if (/^ts=.*\[cost=[\d.]+ms\]\s*result=/.test(line)) this.onRecord(); return }
    // Do not turn a wrapped date/class/method into shifted numeric columns.
    const match = line.match(/^(\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}(?:\.\d+)?)\s+(\S+)\s+(\S+)\s+(\d+)\s+(\d+)\s+(\d+)\s+([\d.]+)\s+([\d.]+)%\s*$/)
    if (!match) return
    const [,timestamp,clazz,method,total,success,fail,avgRt,failRate] = match
    if (Number(success) + Number(fail) !== Number(total)) return
    this.onRecord({ timestamp, class: clazz!, method: method!, total: Number(total), success: Number(success), fail: Number(fail), avgRt: Number(avgRt), failRate: failRate!, minRt: null, maxRt: null })
  }
}
