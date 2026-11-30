/** The address fields of a registry connection or form draft. */
export interface RegistryAddress { server?: string | null; insecure?: boolean | null }

// 与后端的地址解析一致：显式协议优先；裸主机默认 HTTPS。
export function registryEndpoint(connection: RegistryAddress) {
  const address = String(connection.server || '').trim().replace(/\/$/, '')
  if (!address) return ''
  if (/^https?:\/\//i.test(address)) return address
  return `${connection.insecure === true ? 'http' : 'https'}://${address}`
}

export function registryUsesHTTP(connection: RegistryAddress) {
  const scheme = /^(https?):\/\//i.exec(String(connection.server || '').trim())
  return scheme ? scheme[1]!.toLowerCase() === 'http' : connection.insecure === true
}
