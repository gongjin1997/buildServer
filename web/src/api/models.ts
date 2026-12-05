// Client-side shapes of API responses that the Go side builds as maps rather than contract structs. Each interface
// lists the fields the frontend reads; optional fields may be absent for some rows or roles. Responses that have a
// Go contract use the generated types in ./generated instead.
import type { GrantLimits, ProductApp, ProductProject, ReleasePlan } from './generated'

export type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue }
export type JsonObject = Record<string, unknown>

/** Per-object permission flags the server attaches to rows (`permissions: { 'service.config': true }`). */
export type PermissionFlags = Partial<Record<string, boolean>>

// ---- GET /api/environments/{id}/app-bindings ----

export interface CatalogUnit {
  id: number
  service_id: number
  name: string
  project_id: number
  project_name?: string
  app_id: number
  app_name?: string
  namespace_id: number
  namespace_name?: string
  cluster_name?: string
  permissions?: PermissionFlags
  mode?: string
  lifecycle_mode?: string
  revision?: number | null
  deployed_revision?: number | null
  latest_deployment_id?: number | null
  active_deployment_id?: number | null
  deployment_status?: string | null
  latest_image?: string | null
  workload_kind?: string
  workload_name?: string
  container?: string
  observed_image?: string
  ready?: boolean
  missing?: string[]
}

export interface CatalogNamespace {
  id: number
  name: string
  cluster_id: number
  cluster_name?: string
  permissions?: PermissionFlags
}

export interface ProjectNamespaceLink {
  project_id: number
  namespace_id: number
}

export interface BindingResource {
  id: number
  name: string
  type: string
  scope_type: string
  scope_id: number
  version: number
  /** The parent resource (gauss_schema → gauss_db). */
  parent_id?: number | null
  check_status?: string | null
  /** 添加方式: manual, baseline, deploy_arch (named in 部署架构) … */
  source?: string
  /** Labels of required details not filled in yet: a resource named before they were known (待创建). */
  missing?: string[]
}

export interface DefaultBinding {
  resource_id: number
  name: string
  type: string
  scope_type: string
  scope_id: number
  requirement?: string
  version: number
  alias: string
}

export interface EnvironmentUnitCatalog {
  projects: Omit<ProductProject, 'apps'>[]
  apps: ProductApp[]
  namespaces: CatalogNamespace[]
  project_namespaces: ProjectNamespaceLink[]
  units: CatalogUnit[]
  resources: BindingResource[]
  defaults: { namespace_id: number; bindings: DefaultBinding[] }[]
}

export const emptyUnitCatalog = (): EnvironmentUnitCatalog => ({
  projects: [], apps: [], namespaces: [], project_namespaces: [], units: [], resources: [], defaults: [],
})

// ---- GET /api/workspace/context: everything the account can see, for filters and context trails ----

export interface NamedRecord { id: number; name: string }
export interface WorkspaceApp extends NamedRecord { project_id: number; display_name?: string }
export interface WorkspaceNamespace extends NamedRecord {
  environment_id: number | null
  cluster_id: number
  tier?: string
  cluster_name?: string
}
export interface WorkspaceService extends NamedRecord {
  project_id: number
  app_id: number | null
  namespace_id: number
  environment_id: number | null
  project_name?: string
  app_name?: string
  namespace_name?: string
  environment_name?: string
  permissions?: PermissionFlags
}
export interface WorkspaceContextData {
  projects: NamedRecord[]
  apps: WorkspaceApp[]
  environments: NamedRecord[]
  namespaces: WorkspaceNamespace[]
  services: WorkspaceService[]
  project_namespaces: ProjectNamespaceLink[]
}

// ---- GET /api/bindings: role grants ----

export type GrantScopeType = 'global' | 'project' | 'environment' | 'namespace'
export interface Grant {
  production_scope?: boolean
  id: number
  subject_id: number
  username: string
  display_name?: string
  account_enabled?: boolean
  role: string
  role_name?: string
  custom_role_id?: number | null
  scope_type: GrantScopeType
  scope_id: number
  scope_name?: string
  cluster_name?: string
  expires_at?: string | null
  expired?: boolean
  expiring?: boolean
  status?: string
  note?: string
  created_at?: string
  created_by?: number | null
  created_by_name?: string
  can_revoke?: boolean
  can_update?: boolean
  /** What the role allows, in plain words. */
  capabilities?: string[]
  /** A production-only role, or a grant on a production target or with production permissions. */
  production?: boolean
  production_only?: boolean
  /** Namespaces an environment grant currently covers. */
  namespace_count?: number
  /** Which namespaces, projects or applications a limited grant covers, e.g. "命名空间 sit-a · 应用 订单". */
  limits_text?: string
  /** The limits themselves, for the edit form. */
  limits?: GrantLimits
}

// ---- GET /api/audit ----

export interface AuditChange { field: string; from?: unknown; to?: unknown }
export interface AuditDetail {
  build_id?: number
  deployment_id?: number
  config_release_id?: number
  user_id?: number
  scope_id?: number
  object_name?: string
  scope_type?: string
  scope_name?: string
  role?: string
  setting_section?: string
  mode?: string
  result?: string
  changed_fields?: string[]
  changes?: AuditChange[]
  permissions_added?: string[]
  permissions_removed?: string[]
  /** An edit that took over an earlier grant: the revived grant's entry names the edited grant, whose entry names the revived one. */
  replaces?: number
  replaced_by?: number
  [key: string]: unknown
}
export interface AuditEvent {
  id: number
  created_at: string
  username: string
  action: string
  action_label?: string
  target?: string
  ip?: string
  module?: string
  module_name?: string
  object_type?: string
  object_label?: string
  object_id?: string
  result?: string
  detail: AuditDetail
  build_id?: number
  deployment_id?: number
  config_release_id?: number
}

// ---- GET /api/projects, /api/apps (catalog rows; app build settings are flattened from apps.data) ----

export interface ProjectRegistryOrg { namespace: string; registry_id?: number | null; registry_name?: string; base_prefixes?: string[] }
export interface ProjectNamespace {
  id: number
  name: string
  cluster_id: number
  tier?: string
  environment_id?: number | null
  environment_name?: string
  cluster_name?: string
}
export interface ProjectRecord {
  id: number
  slug: string
  name: string
  created_at?: string
  updated_at?: string
  registry_orgs?: ProjectRegistryOrg[]
  namespaces?: ProjectNamespace[]
}
export interface AppRecord {
  id: number
  name: string
  project_id: number
  project_name?: string
  display_name?: string
  origin_du?: string
  real_du_name?: string
  build_profile?: string
  build_config_version?: string
  repository?: string
  description?: string
  platform?: string
  base_image?: string
  default_mode?: 'incremental' | 'full' | string
  target_dir?: string
  target_name?: string
  extract_zip?: boolean
  push_latest?: boolean
  registry_id?: number | null
  organization?: string
  tier_repositories?: Record<string, string>
  tier_organizations?: Record<string, string>
  attributes?: Record<string, string>
  created_at?: string
  updated_at?: string
  /** Further build settings stored with the application. */
  [setting: string]: unknown
}

// ---- GET /api/deployments, /api/deployments/{id} ----

export interface Approval {
  id: number
  deployment_id: number
  approver_id: number
  display_name?: string
  decision: string
  comment?: string
  created_at?: string
}
export interface DeploymentRecord {
  id: number
  kind: string
  status: string
  release_phase?: string
  project_id: number
  project_name?: string
  service_id: number | null
  service_name?: string
  target_name?: string
  target_type?: string
  app_id?: number | null
  app_name?: string
  namespace_id: number | null
  namespace_name?: string
  environment_id?: number | null
  environment_name?: string
  tier?: string
  cluster_name?: string
  cluster_version?: number | null
  job_id?: number | null
  image?: string
  digest?: string | null
  source_image?: string | null
  registry_id?: number | null
  registry_name?: string
  revision_id?: number | null
  trigger?: string
  operator?: string
  created_by?: number | null
  remark?: string
  message?: string
  error?: string
  created_at?: string
  started_at?: string | null
  finished_at?: string | null
  approval_requested_at?: string | null
  approval_count?: number
  required_approvals?: number
  require_admin_approval?: boolean
  review_reason?: string
  reviewed_by_me?: number | boolean
  needs_reconciliation?: boolean
  can_approve?: boolean
  can_reject?: boolean
  can_cancel?: boolean
  can_resume?: boolean
  can_resolve?: boolean
  can_abort_rollout?: boolean
  approvals?: Approval[]
  removed_objects?: string[]
  release_plan?: ReleasePlan
  config_artifact?: JsonObject
  permissions?: PermissionFlags
}

// ---- POST /api/clusters/{id}/snapshot, GET /api/namespaces/{id}/snapshot: redacted live inventory ----

export interface SnapshotWorkload {
  kind: string
  name: string
  management_status?: 'managed' | 'image_only' | 'unmanaged' | string
  app_name?: string
  app_display_name?: string
  service_id?: number
  service_name?: string
  containers?: { name?: string; image?: string }[]
}
export interface SnapshotConfigObject { name: string; key_count?: number; keys?: string[] }
export interface SnapshotNamespace {
  name: string
  workloads?: SnapshotWorkload[]
  configmaps?: SnapshotConfigObject[]
  secrets?: SnapshotConfigObject[]
}
export interface ClusterSnapshot {
  warnings?: string[]
  summary?: { namespaces?: number; workloads?: number; managed?: number; image_only?: number; unmanaged?: number; configmaps?: number; secrets?: number }
  insights?: {
    discovered_registries?: { registry_host: string; organization: string; namespaces?: string[]; repositories?: string[] }[]
    discovered_elbs?: { elb_id: string; elb_class?: string; elb_port?: number | string; tls_certificate_ids?: string[] }[]
    discovered_config_files?: { filename: string; count: number }[]
    image_pull_secrets?: string[]
    discovered_secrets?: { secret: string; keys?: string[] }[]
    discovered_endpoints?: { database?: string[]; endpoint?: string[] }
  }
  namespaces?: SnapshotNamespace[]
}

/** The business context a record belongs to, as shown by <ContextTrail>. */
export interface RecordContext {
  service_name?: string | null
  project_id?: number | null
  project_name?: string | null
  app_id?: number | null
  app_name?: string | null
  app_display_name?: string | null
  environment_id?: number | null
  environment_name?: string | null
  namespace_id?: number | null
  namespace_name?: string | null
}

// ---- GET /api/services/{id}/effective-config ----

export interface ConfigOrigin {
  scope_type?: string
  scope_id?: number
  level?: string
  config_set_id?: number
  version?: number
  source_label?: string
}
export interface EffectiveEntry { key: string; value?: string; origin?: ConfigOrigin }
export interface EffectiveFile { name: string; kind?: string; origin?: ConfigOrigin; entries?: { key: string; value?: string }[] }
export interface EffectiveConfigView {
  env?: EffectiveEntry[]
  secret_env?: EffectiveEntry[]
  files?: EffectiveFile[]
  warnings?: unknown[]
}

export interface ScopeSelection { scope_type?: string; scope_id?: number | null }
