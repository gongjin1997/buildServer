// The parts of Kubernetes objects the runtime views read (apps/v1 workloads, core/v1 pods and events).
export interface ObjectMeta {
  name?: string
  namespace?: string
  uid?: string
  generation?: number
  creationTimestamp?: string
  deletionTimestamp?: string
  labels?: Record<string, string>
  annotations?: Record<string, string>
}
export interface Condition { type: string; status: string; reason?: string; message?: string; lastTransitionTime?: string }
export interface WorkloadStatus {
  replicas?: number
  readyReplicas?: number
  availableReplicas?: number
  updatedReplicas?: number
  observedGeneration?: number
  desiredNumberScheduled?: number
  numberReady?: number
  numberAvailable?: number
  updatedNumberScheduled?: number
  numberMisscheduled?: number
  conditions?: Condition[]
}
export interface Workload {
  kind?: string
  metadata?: ObjectMeta
  spec?: { replicas?: number; template?: { spec?: PodSpec } }
  status?: WorkloadStatus
}
export interface ContainerSpec { name?: string; image?: string }
export interface PodSpec { containers?: ContainerSpec[]; initContainers?: ContainerSpec[]; nodeName?: string }
export interface ContainerState {
  waiting?: { reason?: string; message?: string }
  running?: { startedAt?: string }
  terminated?: { reason?: string; exitCode?: number; message?: string; finishedAt?: string }
}
export interface ContainerStatus {
  name?: string
  image?: string
  ready?: boolean
  restartCount?: number
  state?: ContainerState
  lastState?: ContainerState
}
export interface Pod {
  metadata?: ObjectMeta
  spec?: PodSpec
  status?: {
    phase?: string
    reason?: string
    podIP?: string
    conditions?: Condition[]
    containerStatuses?: ContainerStatus[]
    initContainerStatuses?: ContainerStatus[]
  }
}
export interface KubeEvent {
  metadata?: ObjectMeta
  type?: string
  reason?: string
  message?: string
  count?: number
  series?: { lastObservedTime?: string; count?: number }
  lastTimestamp?: string
  note?: string
  eventTime?: string
  involvedObject?: { kind?: string; name?: string }
}

export interface ServiceRuntimeView {
  namespace?: string
  deployment?: Workload
  pods?: Pod[]
  events?: KubeEvent[]
  access_points?: { kind: string; type?: string; name: string; target: string }[]
  services_error?: string
  ingresses_error?: string
  pods_error?: string
  events_error?: string
}
