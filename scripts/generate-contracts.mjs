// 从 Go 导出的 OpenAPI 生成前端 DTO 和端点响应表。
import { readFile, writeFile } from 'node:fs/promises'
import { endpointResponseTypes } from './endpoint-responses.mjs'

const root = new URL('../', import.meta.url)
const spec = JSON.parse(await readFile(new URL('api/openapi.json', root), 'utf8'))
const target = new URL('web/src/api/generated.ts', root)

function typeOf(schema) {
  const nullable = schema.nullable ? ' | null' : ''
  if (schema.$ref) return schema.$ref.split('/').at(-1) + nullable
  if (!schema.type) return 'unknown'
  if (schema.enum) return schema.enum.map(value => JSON.stringify(value)).join(' | ') + nullable
  let value
  switch (schema.type) {
    case 'array':
      value = `Array<${typeOf(schema.items)}>`
      break
    case 'object':
      if (schema.additionalProperties) value = `Record<string, ${typeOf(schema.additionalProperties)}>`
      else {
        const fields = Object.entries(schema.properties || {}).map(([key, property]) =>
          JSON.stringify(key) + (schema.required?.includes(key) ? '' : '?') + ': ' + typeOf(property))
        value = '{ ' + fields.join('; ') + ' }'
      }
      break
    case 'number':
    case 'integer':
      value = 'number'
      break
    case 'boolean':
      value = 'boolean'
      break
    default:
      value = 'string'
  }
  return value + nullable
}

const declarations = Object.entries(spec.components.schemas)
  .map(([name, schema]) => `export type ${name} = ${typeOf(schema)};`)
const output = [
  '// 此文件由 scripts/generate-contracts.mjs 生成，请修改 Go contracts 后重建。',
  ...declarations,
  'export const environmentTiers = ' + JSON.stringify(spec['x-environment-tiers']) + ' as const;',
  '',
  endpointResponseTypes(spec),
  '',
].join('\n')

if (process.argv.includes('--check')) {
  const current = await readFile(target, 'utf8').catch(() => '')
  if (current !== output) {
    console.error('web/src/api/generated.ts 与 api/openapi.json 不一致，请执行 make contract')
    process.exitCode = 1
  }
} else {
  await writeFile(target, output)
}
