import { isMap, parseDocument } from 'yaml'
import { api } from '@/api/http'
import type { PageResult, Row } from '@/api/types'

export interface TemplateParameter {
  name: string
  type: 'string' | 'integer' | 'boolean'
  source?: string
  required?: boolean
  default?: string | number | boolean
}
export interface TemplateObject {
  key: string
  base: 'workload' | 'service' | 'ingress' | 'hpa' | 'configmap' | 'secret' | 'files' | 'custom'
  when?: string
  enabled?: boolean
  yaml: string
}
export interface TemplateDefinition {
  list_merge?: 'position' | 'identity'
  pre_stop_action?: 'sleep' | 'exec'
  java_opts_refs?: boolean
  parameters: TemplateParameter[]
  objects: TemplateObject[]
}
export interface ObjectField {
  label: string
  path: Array<string | number>
  type: 'string' | 'integer'
}
export const templateBases = [
  { label: '工作负载', value: 'workload' }, { label: 'Service', value: 'service' },
  { label: 'Ingress', value: 'ingress' }, { label: 'HPA', value: 'hpa' },
  { label: '运行 ConfigMap', value: 'configmap' }, { label: '运行 Secret', value: 'secret' },
  { label: '配置文件对象', value: 'files' }, { label: '自定义对象', value: 'custom' },
] as const
const container = ['spec', 'template', 'spec', 'containers', 0]
const workloadFields: ObjectField[] = [
  { label: '副本数', path: ['spec', 'replicas'], type: 'integer' },
  { label: 'CPU 请求', path: [...container, 'resources', 'requests', 'cpu'], type: 'string' },
  { label: '内存请求', path: [...container, 'resources', 'requests', 'memory'], type: 'string' },
  { label: 'CPU 上限', path: [...container, 'resources', 'limits', 'cpu'], type: 'string' },
  { label: '内存上限', path: [...container, 'resources', 'limits', 'memory'], type: 'string' },
]
export const commonFields: Record<TemplateObject['base'], ObjectField[]> = {
  workload: workloadFields,
  service: [
    { label: 'Service 类型', path: ['spec', 'type'], type: 'string' },
    { label: '首个服务端口', path: ['spec', 'ports', 0, 'port'], type: 'integer' },
    { label: '首个目标端口', path: ['spec', 'ports', 0, 'targetPort'], type: 'string' },
  ],
  ingress: [
    { label: 'IngressClass', path: ['spec', 'ingressClassName'], type: 'string' },
    { label: '首个域名', path: ['spec', 'rules', 0, 'host'], type: 'string' },
    { label: '首个路径', path: ['spec', 'rules', 0, 'http', 'paths', 0, 'path'], type: 'string' },
  ],
  hpa: [
    { label: '最小副本数', path: ['spec', 'minReplicas'], type: 'integer' },
    { label: '最大副本数', path: ['spec', 'maxReplicas'], type: 'integer' },
  ],
  configmap: [],
  secret: [],
  files: [],
  custom: [
    { label: 'API 版本', path: ['apiVersion'], type: 'string' },
    { label: '对象类型', path: ['kind'], type: 'string' },
    { label: '对象名称', path: ['metadata', 'name'], type: 'string' },
  ],
}
export async function listWorkloadTemplates(environmentId: number | undefined, signal: AbortSignal) {
  const templates: Row[] = []
  let total = 1
  while (templates.length < total) {
    const page = await api.get<PageResult>('/api/workload-templates', { environment_id: environmentId, limit: 100, offset: templates.length }, signal)
    if (!page.items.length) break
    templates.push(...page.items)
    total = page.total
  }
  return templates
}
function readDocument(yaml: string) {
  const doc = parseDocument(yaml || '{}', { strict: true, uniqueKeys: true, version: '1.2' })
  if (doc.errors.length) throw new Error('YAML 有语法错误，请在 YAML 页签修正。' + doc.errors[0]?.message.split('\n')[0])
  if (doc.contents && !isMap(doc.contents)) throw new Error('对象 YAML 的根节点必须是映射。')
  return doc
}
export function readObjectFields(yaml: string, fields: ObjectField[]) {
  const doc = readDocument(yaml)
  return fields.map(({ path }) => {
    const value = doc.getIn(path)
    return typeof value === 'number' || typeof value === 'string' ? String(value) : ''
  })
}
export function updateObjectField(yaml: string, field: ObjectField, input: string) {
  const doc = readDocument(yaml)
  if (isMap(doc.contents) && !doc.contents.items.length) doc.contents.flow = false
  if (!input) doc.deleteIn(field.path)
  else {
    const isWhole = /^-?\d+$/.test(input) && Number.isSafeInteger(Number(input))
    if (field.type === 'integer' && !isWhole && !/^\$\{params\.[^}]+\}$/.test(input)) throw new Error(field.label + '须为整数或参数引用。')
    const asNumber = field.type === 'integer' || field.path.at(-1) === 'targetPort'
    doc.setIn(field.path, asNumber && isWhole ? Number(input) : input)
  }
  return doc.toString()
}
