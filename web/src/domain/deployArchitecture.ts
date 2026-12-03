// XAC 部署架构 (deploy-arch): per deployment unit, its identity fields and the instance bound for each XAC resource
// type. The order and keys follow XAC's DeployArch export and the 资源绑定 page.
export interface XacArchitectureItem {
  /** XAC column key without the infrastructure:: / application:: prefix. */
  key: string
  category: 'infrastructure' | 'application'
  /** SWR resource type bound for this item; absent for items that follow where the unit runs. */
  type?: string
  /** The CCE cluster and namespace are where the unit runs, not a binding. */
  fixed?: 'cluster' | 'namespace'
}

export const xacArchitecture: XacArchitectureItem[] = [
  { key: 'redis_cluster', category: 'infrastructure', type: 'redis' },
  { key: 'kafka', category: 'infrastructure', type: 'kafka' },
  { key: 'ingress_elb', category: 'infrastructure', type: 'elb' },
  { key: 'gauss_cluster', category: 'infrastructure', type: 'gauss_cluster' },
  { key: 'etcd', category: 'infrastructure', type: 'etcd' },
  { key: 'elb_certificate', category: 'infrastructure', type: 'elb_certificate' },
  { key: 'cce_cluster', category: 'infrastructure', fixed: 'cluster' },
  { key: 'namespace', category: 'application', fixed: 'namespace' },
  { key: 'kafka_app', category: 'application', type: 'kafka_app' },
  { key: 'gauss_user', category: 'application', type: 'gauss_user' },
  { key: 'gauss_schema', category: 'application', type: 'gauss_schema' },
  { key: 'gauss_db', category: 'application', type: 'gauss_db' },
]

export const xacCategoryLabels: Record<XacArchitectureItem['category'], string> = { infrastructure: '基础设施', application: '应用' }

/** 部署单元信息 as XAC names it. The container type is always CCE. */
export const xacInfoFields = [
  { key: 'appId', label: '项目ID' },
  { key: 'opAccount', label: 'OP账号 / API集成账号' },
  { key: 'templateRenterScope', label: '模板租户' },
] as const
