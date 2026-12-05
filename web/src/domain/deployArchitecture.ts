// 部署架构 (deploy-arch): per deployment unit, its identity fields and the instance bound for each resource
// type. The order and keys follow the reference platform's DeployArch export and the 资源绑定 page; Kafka left the
// deployment configuration in 2026-12.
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

/** Application resources follow their parent: a schema sits under its database (and an older user under its schema). */
export const deployArchParentType: Record<string, string> = { gauss_schema: 'gauss_db', gauss_user: 'gauss_schema' }

export const deployArchitecture: DeployArchitectureItem[] = [
  { key: 'redis_cluster', label: 'DCS (Redis)', category: 'infrastructure', type: 'redis' },
  { key: 'ingress_elb', label: 'ELB 负载均衡', category: 'infrastructure', type: 'elb' },
  { key: 'gauss_cluster', label: 'Gauss 集群', category: 'infrastructure', type: 'gauss_cluster' },
  { key: 'etcd', label: 'etcd 集群', category: 'infrastructure', type: 'etcd' },
  { key: 'elb_certificate', label: 'ELB 证书', category: 'infrastructure', type: 'elb_certificate' },
  { key: 'cce_cluster', label: 'CCE 集群', category: 'infrastructure', fixed: 'cluster' },
  { key: 'namespace', label: '命名空间', category: 'application', fixed: 'namespace' },
  { key: 'image_secret', label: '镜像鉴权密钥', category: 'application', fixed: 'secret' },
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

/** The database application resources are named by their database identifiers (erp_db_uat15, ae, ae_uat). */
export const databaseTypes = new Set(['gauss_db', 'gauss_schema', 'gauss_user'])
export const databaseName = /^[A-Za-z0-9_][A-Za-z0-9_$-]{0,62}$/
/** Other resources take DNS names, except the ELB types, which also allow display names. */
const dnsName = /^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$/
const elbName = /^[\p{L}\p{N} ._()（）-]{1,253}$/u

/** Why a new name cannot name a resource of a type, or '' when it can. */
export function newNameProblem(type: string, name: string) {
  if (databaseTypes.has(type)) return databaseName.test(name) ? '' : '可使用字母、数字、下划线、$ 或连字符，最长 63 位'
  if (type === 'elb' || type === 'elb_certificate') return elbName.test(name) ? '' : 'ELB 名称可使用文字、数字、空格、括号、点、下划线或连字符'
  return dnsName.test(name) ? '' : '请使用小写字母、数字、点或连字符'
}

/** What the 修改资源绑定 dialog says about a type: where a new name goes and what it still needs. */
export function bindingHint(type: string) {
  switch (type) {
    case 'gauss_db': return '填写数据库名，例如 erp_db_uat15。新名称保存后登记在资源台账，数据库属于本单元的 Gauss 集群。'
    case 'gauss_schema': return '填写 Schema 名，例如 ae。Schema 属于本单元的数据库，按填写顺序对应 gauss_user。'
    case 'gauss_user': return '填写数据库用户名，例如 ae_uat。密码在敏感配置填写 gauss_password_用户名，或在「维护」中填写。'
    default: return '选择资源台账中的实例，或输入新名称后回车：新名称保存后在资源台账登记为待创建，再点「维护」补充连接参数。'
  }
}
