import { isMap, parseDocument } from 'yaml'
import type { ObjectField } from './workload-template-meta'

export * from './workload-template-meta'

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
