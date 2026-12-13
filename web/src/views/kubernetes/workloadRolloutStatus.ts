export interface WorkloadRolloutStatus {
  state: 'pending' | 'updating' | 'ready' | 'failed' | 'paused' | 'unknown'
  label: string
  tone: 'info' | 'warning' | 'success' | 'error'
  message: string
}

export function getWorkloadRolloutStatus(kind: string, workload: any): WorkloadRolloutStatus {
  const result = (state: WorkloadRolloutStatus['state'], label: string, tone: WorkloadRolloutStatus['tone'], message: string): WorkloadRolloutStatus => ({ state, label, tone, message })
  if (!workload?.status) return result('unknown', '状态未知', 'info', '尚未取得控制器状态，请刷新后确认。')
  const status = workload.status
  const spec = workload.spec || {}
  const conditions: any[] = status.conditions || []
  const condition = (type: string) => conditions.find(item => item.type === type)
  const reason = (value: any) => [value?.reason, value?.message].filter(Boolean).join('：')

  if (kind === 'CronJob') {
    return spec.suspend
      ? result('paused', '调度已暂停', 'warning', '已有 Job 不会因此停止；后续计划不会创建新 Job。')
      : result('unknown', '按计划调度', 'info', `当前活动 Job ${status.active?.length || 0} 个；请查看具体 Job 的完成或失败状态。`)
  }
  if (kind === 'Job') {
    const failed = conditions.find(item => ['Failed', 'FailureTarget'].includes(item.type) && item.status === 'True')
    if (failed) return result('failed', '任务失败', 'error', reason(failed))
    if (condition('Complete')?.status === 'True') return result('ready', '任务已完成', 'success', reason(condition('Complete')) || 'Job 控制器已报告完成。')
    return result('updating', '等待任务完成', 'info', `活动 ${status.active || 0} 个，成功 ${status.succeeded || 0} 个，失败重试 ${status.failed || 0} 次。`)
  }
  if (!['Deployment', 'StatefulSet', 'DaemonSet'].includes(kind)) {
    return result('unknown', '状态未知', 'info', '当前类型没有发布健康判定。')
  }

  const generation = workload.metadata?.generation
  if (typeof generation !== 'number' || typeof status.observedGeneration !== 'number') {
    return result('unknown', '等待控制器状态', 'info', '尚未确认控制器观察到的配置版本，请刷新状态。')
  }
  if (status.observedGeneration < generation) {
    return result('pending', '等待控制器处理', 'info', `配置代数 ${generation}，控制器已观察到 ${status.observedGeneration}；现有副本状态仍对应较旧配置。`)
  }

  const failure = conditions.find(item => item.type === 'ReplicaFailure' && item.status === 'True')
    || conditions.find(item => item.type === 'Progressing' && item.status === 'False')
  if (failure) return result('failed', '发布失败', 'error', reason(failure) || '控制器报告发布失败。')
  if (kind === 'Deployment' && spec.paused) return result('paused', '更新已暂停', 'warning', 'Deployment 模板更新已暂停，请恢复更新后确认发布状态。')

  const desired = kind === 'DaemonSet' ? status.desiredNumberScheduled : (spec.replicas ?? 1)
  if (typeof desired !== 'number') return result('unknown', '状态未知', 'info', '控制器尚未报告期望副本数。')
  const ready = kind === 'DaemonSet' ? (status.numberReady || 0) : (status.readyReplicas || 0)
  const updated = kind === 'DaemonSet' ? (status.updatedNumberScheduled || 0) : (status.updatedReplicas || 0)
  const available = kind === 'DaemonSet' ? (status.numberAvailable || 0)
    : kind === 'Deployment' ? (status.availableReplicas || 0) : (status.availableReplicas ?? ready)
  const counts = `期望 ${desired} 个，已更新 ${updated} 个，就绪 ${ready} 个，可用 ${available} 个。`
  if (desired === 0) {
    const remaining = kind === 'DaemonSet' ? (status.currentNumberScheduled || 0) : (status.replicas || 0)
    return remaining > 0
      ? result('updating', '等待副本退出', 'info', `${counts}仍有 ${remaining} 个副本等待退出。`)
      : result('ready', '无期望副本', 'info', `${counts}当前不需要运行副本，不代表业务可用。`)
  }

  if (kind === 'StatefulSet' && (spec.updateStrategy?.rollingUpdate?.partition || 0) > 0) {
    return result('updating', '分区更新', 'info', `${counts}分区 ${spec.updateStrategy.rollingUpdate.partition}；未将分区外旧副本视为完成全量发布。`)
  }
  const allUpdated = updated === desired && ready === desired && available >= desired
  const noOldReplicas = kind !== 'Deployment' || status.replicas === desired
  const revisionsMatch = kind !== 'StatefulSet'
    || (Boolean(status.currentRevision) && status.currentRevision === status.updateRevision)
  if (allUpdated && noOldReplicas && revisionsMatch) {
    return result('ready', '副本已就绪', 'success', `${counts}控制器已观察到当前配置；业务功能仍需按实际检查确认。`)
  }
  if (spec.updateStrategy?.type === 'OnDelete') return result('updating', '等待手动更新副本', 'warning', `${counts}OnDelete 策略不会自动替换旧 Pod。`)
  const detail = reason(condition('Available')) || reason(condition('Progressing'))
  return result('updating', '等待副本就绪', 'warning', `${counts}${detail}`)
}

export function isCurrentDeploymentReplicaSet(workload: any, replicaSet: any): boolean {
  const revision = workload?.metadata?.annotations?.['deployment.kubernetes.io/revision']
  const owner = replicaSet?.metadata?.ownerReferences?.find((value: any) => value.controller === true)
  return Boolean(revision && owner?.kind === 'Deployment' && owner?.uid === workload?.metadata?.uid
    && revision === replicaSet?.metadata?.annotations?.['deployment.kubernetes.io/revision'])
}
