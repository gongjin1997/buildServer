
export type BuildMode = 'incremental' | 'full'
export const erpArtifactPath = '/app/cnnc-erp-app.jar'
export const erpDockerfileRecipe = [
  'FROM <构建基线@sha256:…>',
  'MAINTAINER FAN',
  'WORKDIR /app',
  'COPY --chown=nonroot:nonroot ["<上传的 JAR 文件名>","cnnc-erp-app.jar"]',
  'EXPOSE 8080',
  `CMD ["-jar","${erpArtifactPath}"]`,
].join('\n')

const repositoryPart = /^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*$/
const registryTLDs = new Set([
  'com', 'cn', 'net', 'org', 'io', 'cloud', 'local', 'internal', 'lan', 'corp',
  'dev', 'app', 'gov', 'edu', 'info', 'biz', 'co', 'ai', 'example', 'test', 'invalid', 'localhost',
])

export function repositoryHasRegistryPrefix(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return false
  if (/^https?:\/\//i.test(trimmed)) return true
  const firstSlash = trimmed.indexOf('/')
  if (firstSlash <= 0) return false
  const first = trimmed.slice(0, firstSlash).toLowerCase()
  if (first === 'localhost' || first.includes(':')) return true
  const labels = first.split('.')
  if (labels.length >= 3) return true
  if (labels.length === 2 && registryTLDs.has(labels[1]!)) return true
  return false
}

export function validateRepositoryName(value: string): string {
  const trimmed = value.trim()
  if (!trimmed) return '请填写有效的镜像仓库名称'
  if (repositoryHasRegistryPrefix(trimmed)) {
    return '镜像仓库名称不应包含仓库域名或协议，仅填写组织内的仓库路径（如 orders/api 或 app-name）'
  }
  if (trimmed.length > 255 || !trimmed.split('/').every(part => repositoryPart.test(part))) {
    return '镜像仓库名称须为小写字母、数字和有效的连接符'
  }
  return ''
}

export function extractRepositoryPath(value: string): string {
  let cleaned = value.trim().replace(/^https?:\/\//i, '').replace(/\/+$/, '')
  const parts = cleaned.split('/').filter(Boolean)
  if (!parts.length) return ''
  // Drop leading registry host when present, and also drop tag/digest suffix if pasted.
  const start = repositoryHasRegistryPrefix(cleaned) ? 1 : 0
  const rest = parts.slice(start)
  if (!rest.length) return ''
  // If user pasted host/org/repo, keep the last segment (repo) when >=2 segments follow host.
  const candidate = start === 1 && rest.length >= 2 ? rest.slice(1).join('/') : rest.join('/')
  return candidate.replace(/@sha256:[a-f0-9]+$/i, '').replace(/:[^/]+$/, '').toLowerCase()
}

export function validERPJar(file: Pick<File, 'name' | 'size'>) {
  const { name, size } = file
  return size > 0 && name.trim() === name && name.length > 4 && /\.jar$/i.test(name) &&
    !/[\\/:\x00\r\n"$*?\[\]]/.test(name)
}

export function buildSelectionId(value: unknown): number | undefined {
  if (typeof value !== 'number' && typeof value !== 'string') return
  if (typeof value === 'string' && !/^\d+$/.test(value)) return
  const id = Number(value)
  if (Number.isSafeInteger(id) && id > 0) return id
}

/** What a build preview or submission is made of. */
export interface BuildInput {
  app_id?: number
  mode: BuildMode
  tag: string
  base_tag?: string
  registry_id?: number
  registry_version?: number
  organization?: string
  environment_id?: number
  build_profile?: string
  artifact?: { name: string; size: number }
  remark?: string
  preview_token?: string
  request_key?: string
}

export function buildPreview<T extends BuildInput>(draft: T) {
  if (!buildSelectionId(draft.app_id)) throw new Error('请选择应用')
  return {
    mode: draft.mode,
    ...(draft.registry_id != null && {registry_id:draft.registry_id, registry_version:draft.registry_version, organization:draft.organization}),
    ...(buildSelectionId(draft.environment_id) && { environment_id: draft.environment_id }),
    ...(draft.artifact && { artifact: draft.artifact }),
    tag: draft.tag,
    ...(draft.mode !== 'full' && { base_tag: draft.base_tag }),
  }
}

export function buildUpload<T extends BuildInput>(draft: T, files: File[]) {
  const plan = buildPreview(draft)
  if (!files.length) throw new Error('请选择应用并上传构建文件')
  if (draft.build_profile === 'erp' && (files.length !== 1 || !validERPJar(files[0]!))) {
    throw new Error('ERP 构建需要直接上传一个 JAR 文件')
  }
  const data = new FormData()
  const { artifact: _, ...selection } = plan
  const fields = { app_id: draft.app_id, ...selection, remark: draft.remark, preview_token: draft.preview_token, request_key: draft.request_key }
  for (const [key, value] of Object.entries(fields)) {
    if (value !== undefined && value !== null && value !== '') data.set(key, String(value))
  }
  for (const file of files) data.append('files', file)
  return data
}
