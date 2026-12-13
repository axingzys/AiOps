import { describe, expect, it } from 'vitest'
import {
  getAgentProgressStageDisplayText,
  getCollectStatusDisplayText,
  getSecondaryCollectStatusDisplayText,
} from './assetStatusPresentation'

describe('asset status presentation', () => {
  it('labels collection state explicitly instead of repeating the host state', () => {
    expect(getCollectStatusDisplayText('online')).toBe('采集在线')
    expect(getCollectStatusDisplayText('offline')).toBe('采集离线')
    expect(getCollectStatusDisplayText('not_configured')).toBe('未配置采集')
    expect(getCollectStatusDisplayText()).toBe('采集未知')
  })

  it('omits a collection state that is identical to the host state', () => {
    expect(getSecondaryCollectStatusDisplayText(1, 'online')).toBe('')
    expect(getSecondaryCollectStatusDisplayText(0, 'offline')).toBe('')
    expect(getSecondaryCollectStatusDisplayText(undefined, undefined)).toBe('')
    expect(getSecondaryCollectStatusDisplayText(1, 'offline')).toBe('采集离线')
    expect(getSecondaryCollectStatusDisplayText(1, 'not_configured')).toBe('未配置采集')
  })

  it('hides a lifecycle stage when it duplicates the Agent status', () => {
    expect(getAgentProgressStageDisplayText({
      installProgress: 100,
      installStageText: '运行中',
      statusText: '运行中',
    })).toBe('')

    expect(getAgentProgressStageDisplayText({
      installProgress: 80,
      installStageText: '配置中',
      statusText: '部署中',
    })).toBe('配置中')
  })

  it('keeps the first-collection stage because it adds useful information', () => {
    expect(getAgentProgressStageDisplayText({
      healthStatus: 'collecting',
      installProgress: 100,
      installStageText: '运行中',
      statusText: '运行中',
    })).toBe('等待首次采集')
  })
})
