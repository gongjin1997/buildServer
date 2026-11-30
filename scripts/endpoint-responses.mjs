// Generate frontend method/route response types from the same OpenAPI document as the DTOs.
export function endpointResponseTypes(spec) {
  const routes = new Map()
  for (const [path, operations] of Object.entries(spec.paths)) {
    for (const [method, op] of Object.entries(operations)) {
      if (!['get', 'post', 'put', 'patch', 'delete'].includes(method)) continue
      const success = Object.entries(op.responses ?? {}).filter(([status]) => /^2\d\d$/.test(status))
      const refs = success.map(([, response]) => response.content?.['application/json']?.schema?.$ref)
      if (!refs.length || !refs[0]?.startsWith('#/components/schemas/') || refs.some(ref => ref !== refs[0])) continue
      const name = refs[0].slice('#/components/schemas/'.length)
      if (!/^[A-Za-z_$][\w$]*$/.test(name) || !spec.components?.schemas?.[name]) continue
      const url = path
      if (/[\x60$]/.test(url)) continue
      const params = [...(operations.parameters ?? []), ...(op.parameters ?? [])]
      let supported = true
      const typed = url.replace(/\{([^{}]+)\}/g, (_, key) => {
        const param = params.find(p => p.in === 'path' && p.name === key)
        const numericId = ['id', 'env', 'app', 'item', 'dep', 'namespace_id', 'task', 'field', 'unit', 'resource', 'resource_id', 'version'].includes(key)
        if (param?.schema?.type !== 'integer' && !(param?.schema?.type === 'string' && numericId)) supported = false
        return '${number}'
      })
      if (!supported) continue
      if (!routes.has(method)) routes.set(method, new Map())
      const map = routes.get(method)
      if (map.has(typed) && map.get(typed) !== name) throw new Error('Conflicting response contracts for '+method+' '+typed)
      map.set(typed, name)
    }
  }
  const result = ['export interface ApiEndpointResponses {']
  for (const method of [...routes.keys()].sort()) {
    result.push('  '+method+': {')
    for (const [url, name] of [...routes.get(method)].sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0)) {
      const property = url.includes('${number}') ? '[path: `'+url+'`]' : JSON.stringify(url)
      result.push('    '+property+': '+name)
    }
    result.push('  }')
  }
  result.push('}')
  return result.join('\n')
}
