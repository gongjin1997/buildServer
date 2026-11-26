import type { Row } from '@/api/types'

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

export function buildPreview(draft: Row) {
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

export function buildUpload(draft: Row, files: File[]) {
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
