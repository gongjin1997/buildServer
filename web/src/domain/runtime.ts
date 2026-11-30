import type { KubeEvent, Pod, Workload, WorkloadStatus } from '@/api/kubernetes'

type Tone = 'success' | 'warning' | 'danger' | 'info'
function badge(label: string, tone: Tone, reason = '', detail = '') { return { label, tone, reason, detail } }

export function workloadStatus(work: Workload) {
  const status: WorkloadStatus = work.status || {}
  const daemon = work.kind === 'DaemonSet'
  const desired: number | undefined = daemon ? status.desiredNumberScheduled : work.spec ? (work.spec.replicas ?? 1) : undefined
  const observed = Object.keys(status).length > 0
  const count = (name: keyof WorkloadStatus): number | undefined => observed ? Number(status[name] ?? 0) : undefined
  const ready = count(daemon ? 'numberReady' : 'readyReplicas')
  const available = count(daemon ? 'numberAvailable' : 'availableReplicas')
  const updated = count(daemon ? 'updatedNumberScheduled' : 'updatedReplicas')
  const metrics = [
    [daemon ? '目标节点' : '期望副本', desired], [daemon ? '就绪节点' : '就绪副本', ready],
    [daemon ? '可用节点' : '可用副本', available], [daemon ? '已更新节点' : '已更新副本', updated],
  ] as const
  const conditions = status.conditions || []
  const failure = conditions.find(c => c.type === 'ReplicaFailure' && c.status === 'True' || c.type === 'Progressing' && c.status === 'False')
  let state = badge('等待集群上报', 'info')
  if (work.metadata?.deletionTimestamp) state = badge('正在删除', 'warning')
  else if (observed && (status.observedGeneration ?? 0) >= (work.metadata?.generation ?? 0)) {
    if (failure) state = badge('工作负载异常', 'danger', failure.reason || '', failure.message || '')
    else if (daemon && (status.numberMisscheduled ?? 0) > 0) state = badge('存在错调度节点', 'warning')
    else if (desired === 0) state = daemon ? badge('暂无匹配节点', 'info') : (status.replicas ?? 0) > 0 ? badge('缩容中', 'warning') : badge('已缩容至零', 'info')
    else if (desired != null && ready === desired && available === desired && updated === desired && (daemon || (status.replicas ?? 0) <= desired)) state = badge('已就绪', 'success')
    else state = badge('等待就绪', 'warning')
  }
  return { state, metrics }
}

const reasons: Record<string,string> = {
  CrashLoopBackOff:'容器反复重启', ErrImagePull:'镜像拉取失败', ImagePullBackOff:'等待重试拉取镜像',
  CreateContainerConfigError:'容器配置错误', CreateContainerError:'容器创建失败', ContainerCreating:'创建容器中',
  PodInitializing:'初始化中', Unschedulable:'无法调度', OOMKilled:'内存超限', Error:'容器异常退出',
}
function formatAge(timestamp?: string): string {
  if (!timestamp) return ''
  const ms = Date.now() - Date.parse(timestamp)
  if (!Number.isFinite(ms) || ms < 0) return ''
  const mins = Math.floor(ms / 60000)
  if (mins < 1) return '刚刚'
  if (mins < 60) return `${mins} 分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} 小时前`
  return `${Math.floor(hours / 24)} 天前`
}
export function podStatus(pod: Pod) {
  const status = pod.status || {}
  const containers = status.containerStatuses || []
  const init = status.initContainerStatuses || []
  const specContainers = pod.spec?.containers || []
  const total: number = specContainers.length || containers.length
  const ready = containers.filter(c => c.ready).length
  const restarts = [...init,...containers].reduce((n,c) => n + (c.restartCount || 0),0)
  const images = (containers.length ? containers : specContainers).map(c => String(c.image || '')).filter(Boolean)
  const lastTerm = [...init, ...containers].find(c => c.lastState?.terminated?.reason)?.lastState?.terminated
  const lastTerminated = lastTerm?.reason
    ? `${reasons[lastTerm.reason] || lastTerm.reason}（${lastTerm.reason}）`
    : ''
  function condition() {
    if (pod.metadata?.deletionTimestamp) return badge('终止中','info')
    if (status.phase === 'Succeeded') return badge('已完成','success')
    if (status.phase === 'Failed') return badge('失败','danger',status.reason)
    const blocked = [...init,...containers].find(c => c.state?.waiting?.reason || (c.state?.terminated?.exitCode ?? 0) > 0)
    const reason = blocked?.state?.waiting?.reason || blocked?.state?.terminated?.reason
    if (reason) return badge(reasons[reason] || '容器未就绪', ['PodInitializing','ContainerCreating'].includes(reason) ? 'info' : 'warning', reason)
    const scheduling = (status.conditions || []).find((c) => c.type === 'PodScheduled' && c.status === 'False')
    if (scheduling) return badge(reasons[scheduling.reason || ''] || '等待调度','warning',scheduling.reason)
    if (status.phase === 'Running') {
      const podReady = (status.conditions || []).find((c) => c.type === 'Ready')
      return total > 0 && ready === total && (!podReady || podReady.status === 'True') ? badge('运行就绪','success') : badge('运行中，未就绪','warning')
    }
    return status.phase === 'Pending' ? badge('等待启动','info') : badge('状态未知','info',status.phase)
  }
  return {
    name: pod.metadata?.name,
    state: condition(),
    ready,
    total,
    restarts,
    node: pod.spec?.nodeName,
    ip: status.podIP,
    images,
    age: formatAge(pod.metadata?.creationTimestamp),
    lastTerminated,
  }
}

export function eventTime(event: KubeEvent): string {
  return event.series?.lastObservedTime || event.lastTimestamp || event.eventTime || event.metadata?.creationTimestamp || ''
}
