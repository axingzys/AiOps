import { describe, expect, it } from 'vitest'
import type { AgentUpgradeBatch, AgentUpgradeItem } from '@/api/agent'
import { defaultUpgradeFilter, filterUpgradeItems, upgradeBatchOverview, upgradeBatchState, upgradeMessageSummary, upgradePercentage } from './agentUpgradePresentation'

const batch: AgentUpgradeBatch = {
  id: 4, currentVersion: 'opshub-agent/0.2.2', status: 'success', total: 6,
  pending: 0, running: 0, success: 6, failed: 0, skipped: 0, createdAt: '2026-10-11T10:00:00Z',
}

describe('upgrade result semantics', () => {
  it.each([
    [{}, '全部成功', 'success'],
    [{ success: 5, skipped: 1 }, '已结束 · 有跳过', 'warning'],
    [{ success: 0, skipped: 6 }, '未执行升级', 'warning'],
    [{ success: 4, failed: 1, skipped: 1 }, '已结束 · 有失败', 'danger'],
    [{ success: 3, running: 2, pending: 1 }, '执行中', 'primary'],
    [{ success: 0, pending: 6 }, '等待执行', 'info'],
    [{ total: 0, success: 0 }, '暂无执行结果', 'info'],
  ])('derives the visible state from counts: %j', (counts, label, type) => {
    expect(upgradeBatchState({ ...batch, ...counts })).toEqual({ label, type })
  })

  it('counts failures and skipped hosts as processed without reporting full success', () => {
    const mixed = { ...batch, success: 4, failed: 1, skipped: 1 }
    expect(upgradePercentage(mixed)).toBe(100)
    expect(upgradeBatchState(mixed).type).toBe('danger')
    expect(defaultUpgradeFilter(mixed)).toBe('attention')
    expect(upgradePercentage({ ...batch, success: 3, running: 2, pending: 1 })).toBe(50)
  })

  it.each([
    [{}, 'success', '全部成功', 6],
    [{ success: 4, failed: 1, skipped: 1 }, 'finished', '已结束', 4],
    [{ success: 5, skipped: 1 }, 'finished', '已结束', 5],
    [{ success: 0, skipped: 6 }, 'skipped', '未执行升级', 6],
    [{ success: 2, failed: 1, skipped: 1, running: 1, pending: 1 }, 'active', '执行中', 4],
    [{ success: 0, pending: 6 }, 'active', '等待执行', 0],
    [{ total: 0, success: 0 }, 'empty', '暂无执行结果', 0],
  ])('presents the appropriate compact count for %j', (counts, kind, label, count) => {
    expect(upgradeBatchOverview({ ...batch, ...counts })).toMatchObject({ kind, label, count })
  })

  it('shows both failure types first without changing the source task items', () => {
    const items = ['success', 'skipped', 'running', 'failed', 'pending'].map((status, id) => ({
      id, batchId: 4, hostId: id, status, stage: 'precheck', message: '',
    })) as AgentUpgradeItem[]
    expect(filterUpgradeItems(items, 'attention').map(item => item.status)).toEqual(['failed', 'skipped'])
    expect(filterUpgradeItems(items, 'active').map(item => item.status)).toEqual(['running', 'pending'])
    expect(filterUpgradeItems(items, 'failed').map(item => item.status)).toEqual(['failed'])
    expect(filterUpgradeItems(items, 'skipped').map(item => item.status)).toEqual(['skipped'])
    expect(items[0].status).toBe('success')
  })

  it('summarizes service errors and omits raw PowerShell output from the preview', () => {
    const item: AgentUpgradeItem = { id: 1, batchId: 4, hostId: 2, status: 'failed', stage: 'windows_apply', message: '' }
    expect(upgradeMessageSummary({ ...item, message: '执行失败，stderr: #< CLIXML <S>CouldNotStartService</S>' })).toBe('Windows 服务启动失败')
    expect(upgradeMessageSummary({ ...item, message: '命令退出码 3, stderr: #< CLIXML <S>其他错误</S>' })).toBe('命令退出码 3')
    expect(upgradeMessageSummary({ ...item, message: 'SSH 连接超时\n重试结果留档' })).toBe('SSH 连接超时')
  })
})
