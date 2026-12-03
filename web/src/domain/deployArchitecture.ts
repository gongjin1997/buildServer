// 部署架构 (deploy-arch): per deployment unit, its identity fields and the instance bound for each resource
// type. The order and keys follow the reference platform's DeployArch export and the 资源绑定 page.
export interface DeployArchitectureItem {
  /** The export column key without the infrastructure:: / application:: prefix. */
  key: string
  /** The SWR resource type's display name (the reference platform shows the key only). */
  label: string
  category: 'infrastructure' | 'application'
  /** SWR resource type bound for this item; absent for items that follow where the unit runs. */
  type?: string
  /** The CCE cluster and namespace are where the unit runs; the image pull secret (镜像鉴权密钥) comes with the namespace. */
  fixed?: 'cluster' | 'namespace' | 'secret'
}

/** Application resources follow their parent: kafka_app under kafka, gauss_user under gauss_schema under gauss_db. */
export const deployArchParentType: Record<string, string> = { kafka_app: 'kafka', gauss_schema: 'gauss_db', gauss_user: 'gauss_schema' }

export const deployArchitecture: DeployArchitectureItem[] = [
  { key: 'redis_cluster', label: 'DCS (Redis)', category: 'infrastructure', type: 'redis' },
  { key: 'kafka', label: 'Kafka', category: 'infrastructure', type: 'kafka' },
  { key: 'ingress_elb', label: 'ELB 负载均衡', category: 'infrastructure', type: 'elb' },
  { key: 'gauss_cluster', label: 'Gauss 集群', category: 'infrastructure', type: 'gauss_cluster' },
  { key: 'etcd', label: 'etcd 集群', category: 'infrastructure', type: 'etcd' },
  { key: 'elb_certificate', label: 'ELB 证书', category: 'infrastructure', type: 'elb_certificate' },
  { key: 'cce_cluster', label: 'CCE 集群', category: 'infrastructure', fixed: 'cluster' },
  { key: 'namespace', label: '命名空间', category: 'application', fixed: 'namespace' },
  { key: 'image_secret', label: '镜像鉴权密钥', category: 'application', fixed: 'secret' },
  { key: 'kafka_app', label: 'Kafka 应用', category: 'application', type: 'kafka_app' },
  { key: 'gauss_user', label: 'GaussDB 用户', category: 'application', type: 'gauss_user' },
  { key: 'gauss_schema', label: 'GaussDB Schema', category: 'application', type: 'gauss_schema' },
  { key: 'gauss_db', label: 'GaussDB 数据库', category: 'application', type: 'gauss_db' },
]

export const deployArchCategoryLabels: Record<DeployArchitectureItem['category'], string> = { infrastructure: '基础设施', application: '应用' }

/** 部署单元信息 as the export names it. The container type is always CCE. */
export const deployArchInfoFields = [
  { key: 'appId', label: '项目ID' },
  { key: 'opAccount', label: 'OP账号 / API集成账号' },
] as const
