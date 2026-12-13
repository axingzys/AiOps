import { describe, expect, it } from 'vitest'
import { getWorkloadRolloutStatus, isCurrentDeploymentReplicaSet } from './workloadRolloutStatus'

const readyDeployment = () => ({
  metadata: { uid: 'deployment-uid', generation: 4, annotations: { 'deployment.kubernetes.io/revision': '3' } },
  spec: { replicas: 2 },
  status: { observedGeneration: 4, replicas: 2, updatedReplicas: 2, readyReplicas: 2, availableReplicas: 2,
    conditions: [{ type: 'Progressing', status: 'True', reason: 'NewReplicaSetAvailable' }] }
})

describe('workload rollout observations', () => {
  it('recognizes completed Deployment even though Progressing stays True', () => {
    expect(getWorkloadRolloutStatus('Deployment', readyDeployment()).state).toBe('ready')
  })
  it('shows ProgressDeadlineExceeded as failed, never completed', () => {
    const workload = readyDeployment()
    workload.status.conditions = [{ type: 'Progressing', status: 'False', reason: 'ProgressDeadlineExceeded' }]
    expect(getWorkloadRolloutStatus('Deployment', workload)).toMatchObject({ state: 'failed', tone: 'error', message: 'ProgressDeadlineExceeded' })
  })
  it('does not report stale readiness or stale failure as the new rollout result', () => {
    const workload = readyDeployment()
    workload.status.observedGeneration = 3
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('pending')
    workload.status.conditions = [{ type: 'Progressing', status: 'False', reason: 'ProgressDeadlineExceeded' }]
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('pending')
  })
  it('requires updated replicas and termination of old replicas', () => {
    const workload = readyDeployment()
    workload.status.updatedReplicas = 1
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('updating')
    workload.status.updatedReplicas = 2
    workload.status.replicas = 3
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('updating')
  })
  it('does not call scale-to-zero healthy or missing status complete', () => {
    expect(getWorkloadRolloutStatus('Deployment', { spec: { replicas: 0 } }).state).toBe('unknown')
    const workload = readyDeployment()
    workload.spec.replicas = 0
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('updating')
    workload.status.replicas = workload.status.readyReplicas = workload.status.updatedReplicas = workload.status.availableReplicas = 0
    expect(getWorkloadRolloutStatus('Deployment', workload)).toMatchObject({ label: '无期望副本', tone: 'info' })
  })
  it('recognizes ReplicaFailure and paused deployments', () => {
    const workload = readyDeployment()
    workload.status.conditions = [{ type: 'ReplicaFailure', status: 'True', reason: 'FailedCreate' }]
    expect(getWorkloadRolloutStatus('Deployment', workload).state).toBe('failed')
    expect(getWorkloadRolloutStatus('Deployment', { ...readyDeployment(), spec: { replicas: 2, paused: true } }).state).toBe('paused')
  })
  it('uses DaemonSet status counts instead of nonexistent spec.replicas', () => {
    expect(getWorkloadRolloutStatus('DaemonSet', { metadata: { generation: 1 }, spec: {}, status: {
      observedGeneration: 1, desiredNumberScheduled: 3, numberReady: 3, numberAvailable: 3, updatedNumberScheduled: 3
    } }).state).toBe('ready')
  })
  it('does not promise full rollout for partitioned or OnDelete StatefulSets', () => {
    const workload = { ...readyDeployment(), spec: { replicas: 2, updateStrategy: { type: 'RollingUpdate', rollingUpdate: { partition: 1 } } } }
    expect(getWorkloadRolloutStatus('StatefulSet', workload).label).toBe('分区更新')
    workload.spec.updateStrategy = { type: 'OnDelete', rollingUpdate: { partition: 0 } }
    expect(getWorkloadRolloutStatus('StatefulSet', workload).label).toBe('等待手动更新副本')
  })
  it('does not treat Job failures or CronJob schedules as Deployment completion', () => {
    expect(getWorkloadRolloutStatus('Job', { status: { conditions: [{ type: 'Failed', status: 'True', reason: 'BackoffLimitExceeded' }] } }).state).toBe('failed')
    expect(getWorkloadRolloutStatus('CronJob', { spec: {}, status: {} }).state).toBe('unknown')
  })
  it('recognizes current revision by owner UID without status.currentReplicas', () => {
    const workload = readyDeployment()
    const replicaSet = { metadata: { annotations: { 'deployment.kubernetes.io/revision': '3' }, ownerReferences: [{ kind: 'Deployment', controller: true, uid: 'deployment-uid' }] } }
    expect(isCurrentDeploymentReplicaSet(workload, replicaSet)).toBe(true)
    replicaSet.metadata.ownerReferences[0].uid = 'old-deployment-uid'
    expect(isCurrentDeploymentReplicaSet(workload, replicaSet)).toBe(false)
  })
})
