export type WorkloadKind = 'Deployment' | 'DaemonSet'
export interface Named { id: number; name: string }
export interface Application extends Named { project_id: number; repository?: string }
export interface Namespace extends Named { cluster_name?: string; permissions?: Record<string, boolean> }
export interface Resource extends Named { type: string; version?: number; scope_type?: string; scope_id?: number }
export interface Binding {
  resource_id: number
  alias?: string
  version?: number
  name?: string
  type?: string
  requirement?: string
}
export interface BindingDraft { key: number; resource_id?: number; alias: string; version?: number }
export interface Catalog {
  projects: Named[]
  apps: Application[]
  namespaces: Namespace[]
  project_namespaces: { project_id: number; namespace_id: number }[]
  resources: Resource[]
  defaults: { namespace_id: number; bindings: Binding[] }[]
}
export interface ManagedPreview {
  name: string
  workload_kind: WorkloadKind
  bindings?: Binding[]
  missing?: string[]
  ready: boolean
  objects?: { kind: string; metadata: { name: string } }[]
  preview_token: string
}
export interface ImportedContainer {
  name: string
  image: string
  registry_host?: string
  registry_id?: number
  registry_name?: string
  organization?: string
  repository?: string
  tag?: string
  matched_app_id?: number
  matched_app_name?: string
  matched_project_id?: number
}
export interface ImportedWorkload {
  kind: WorkloadKind
  name: string
  containers: ImportedContainer[]
}
export interface ImportPreview {
  items: ImportedWorkload[]
  source_hash: string
}
export interface ManagedRequest {
  project_id: number
  app_id: number
  namespace_id: number
  name?: string
  workload_kind?: WorkloadKind
  bindings?: Binding[]
}

export const workloadIdentity = (item: Pick<ImportedWorkload, 'kind' | 'name'>) => item.kind + '/' + item.name
