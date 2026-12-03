import type { BindingResource, JsonObject, PermissionFlags, RecordContext } from './models'

interface Probe {
  type?: string; scheme?: string; path?: string; port?: number
  periodSeconds?: number; timeoutSeconds?: number; failureThreshold?: number
}
interface Port { name?: string; port?: number; target_port?: string | number }

/** Settings supported by the service editor. Preserve other keys when editing existing workload specifications. */
export interface WorkloadSpec extends JsonObject {
  mode?: string
  base?: string
  target?: { kind?: string; name?: string; container?: string; uid?: string; image?: string }
  container?: { name?: string }
  replicas?: number | null
  workload?: { kind?: string; pre_stop_seconds?: number; termination_grace_period_seconds?: number }
  resources?: Record<string, string>
  service?: { enabled?: boolean; type?: string; ports?: Port[] }
  ingress?: { annotations?: Record<string,string>; enabled?: boolean; path?: string; port?: number; host?: string; url_match_mode?: string }
  hpa?: { enabled?: boolean; min_replicas?: number; max_replicas?: number; cpu_utilization?: number; metrics?: Record<string, { target?: number | string; enabled?: boolean }> }
  probe?: Probe
  probes?: Record<string, Probe>
}

export interface ServiceRecord extends RecordContext {
  id: number
  name: string
  project_id: number
  namespace_id: number
  environment_bound?: boolean
  mode?: string
  lifecycle_mode?: string
  spec?: WorkloadSpec
  permissions?: PermissionFlags
  current_revision_id?: number
  deployed_revision_id?: number | null
  revision?: number
  deployed_revision?: number | null
  active_deployment_id?: number | null
  latest_deployment_id?: number | null
  latest_image?: string
  deployment_status?: string
  workload_kind?: string
  workload_name?: string
  container_name?: string
  observed_image?: string
  ready?: boolean
  origin_du?: string
  real_du_name?: string
  cluster_name?: string
  config_delivery_profile?: string
  updated_at?: string
}

export interface UnitBinding {
  resource_id?: number
  alias?: string
  version?: number
  /** A pinned binding keeps its version; otherwise it follows the resource, as in XAC. */
  pinned?: boolean
  /** Sent on save: bind the resource itself rather than a version. */
  follow?: boolean
  name?: string
  type?: string
  architecture?: boolean
  has_check_permission?: boolean
  check_status?: string
  check_message?: string
  checked_at?: string
}
export interface DeploymentUnit extends ServiceRecord {
  /** The image pull secret the unit's workloads reference (XAC 镜像鉴权密钥). */
  image_pull_secret?: string
  base_version?: number
  version?: number
  missing?: string[]
  own_attributes?: Record<string, string>
  attributes?: Record<string, string>
  own_origin_du?: string
  own_real_du_name?: string
  env_config_delivery_profile?: string
  unit_resource_requirements?: string[]
  resource_needs?: { key: string; type: string; name?: string; source: string; bound: boolean }[]
  bindings: UnitBinding[]
}

export type UnitBindingOption = Pick<BindingResource, 'id' | 'name'> & Partial<Pick<BindingResource, 'type' | 'version' | 'scope_type' | 'scope_id'>>
