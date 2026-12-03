import { computed, onScopeDispose, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, type UploadUserFile, type UploadFiles } from 'element-plus'
import { request, upload } from '@/api/http'
import type { BuildPlan } from '@/api/generated'
import { buildPreview, buildUpload, erpArtifactPath, validERPJar, type BuildMode } from '@/domain/build'
import { formatBytes, requestErrorText } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useDraft } from './workflow'
import { contextKeys } from './useWorkspace'
import type { useBuildCatalog } from './useBuildCatalog'

interface Draft {
  mode?: BuildMode
  tag: string
  base_tag: string
  remark: string
  files: { name: string; size?: number }[]
}
function emptyDraft(): Draft {
  return { tag: '', base_tag: '', remark: '', files: [] }
}

export function useBuildSubmission(catalog: ReturnType<typeof useBuildCatalog>) {
  const router = useRouter()
  const route = useRoute()
  const { app, appId, erp, environmentId, projectId, registryTarget, versionPlan, canBuild, scopeEdited } = catalog
  const draft = ref(emptyDraft())
  const { clean, allowed } = useDraft(draft)
  // Full builds unless the application asks for incremental ones.
  const mode = computed<BuildMode>(() => draft.value.mode ?? (app.value?.default_mode === 'incremental' ? 'incremental' : 'full'))
  const fileList = ref<UploadUserFile[]>([])
  const files = computed(() => fileList.value.flatMap(file => file.raw ? [file.raw] : []))
  const totalSize = computed(() => formatBytes(files.value.reduce((count, file) => count + file.size, 0)))
  const plan = shallowRef<BuildPlan>()
  const previewOpen = shallowRef(false)
  const previewing = shallowRef(false)
  const uploading = shallowRef(false)
  const progress = shallowRef(0)
  const busy = computed(() => uploading.value || previewing.value)
  const actionError = shallowRef('')
  const tagError = computed(() => {
    const tag = draft.value.tag.trim()
    if (tag && !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/.test(tag))
      return '版本号只支持字母、数字、下划线、点和连字符，且不能以点或连字符开头'
    if (tag && versionPlan.value?.tags.includes(tag)) return '此版本已存在，请使用新的版本号'
    return ''
  })
  let actionController: AbortController | undefined
  let prepared: { input: string; file?: File; plan: BuildPlan } | undefined
  let previousUpload: { key: string; fingerprint: string; files: File[] } | undefined

  function cancel() { actionController?.abort() }
  onScopeDispose(cancel)
  function changeTarget() {
    draft.value.base_tag = ''
    plan.value = undefined
    previewOpen.value = false
    prepared = undefined
  }
  function changeApplication() {
    draft.value.mode = undefined
    draft.value.tag = ''
    if (!draft.value.files.length && !draft.value.remark) clean()
    actionError.value = ''
  }
  function checkFiles() {
    if (files.value.length > 1 || !files.value.every(validERPJar)) updateFiles([])
  }
  function resetDraft() {
    cancel()
    draft.value = emptyDraft()
    updateFiles([])
    changeTarget()
    previousUpload = undefined
    actionError.value = ''
    clean()
  }
  function setMode(value: BuildMode) {
    draft.value.mode = value
    if (value === 'full') draft.value.base_tag = ''
  }
  function destination(name: string) {
    if (erp.value) return erpArtifactPath
    const dir = String(app.value?.target_dir || '/app').replace(/\/+$/, '')
    if (app.value?.extract_zip && /\.zip$/i.test(name)) return `${dir}/（解压后合并）`
    return `${dir}/${files.value.length === 1 && app.value?.target_name ? app.value.target_name : name}`
  }
  function updateFiles(list: UploadUserFile[]) {
    fileList.value = list
    draft.value.files = list.map(file => ({ name: file.name, size: file.size }))
  }
  function selectFiles(_file: unknown, list: UploadFiles) {
    if (erp.value && (list.length !== 1 || !list[0]?.raw || !validERPJar(list[0].raw))) {
      updateFiles([])
      actionError.value = 'ERP 构建需要直接上传一个 JAR 文件'
      return
    }
    actionError.value = ''
    const unique = new Map(list.map(file => [file.name, file]))
    updateFiles([...unique.values()])
  }
  function removeFile(uid?: number) {
    updateFiles(fileList.value.filter(file => file.uid !== uid))
  }
  function replaceExceeded(selected: File[]) {
    const first = selected[0]
    if (!erp.value || !first || !validERPJar(first)) {
      actionError.value = 'ERP 构建需要直接上传一个 JAR 文件'
      return
    }
    actionError.value = ''
    updateFiles([{ name: first.name, size: first.size, uid: Date.now(), status: 'ready', raw: first as UploadUserFile['raw'] }])
  }
  async function runBuild(submit: boolean) {
    if (busy.value || !canBuild.value) return
    if (tagError.value) {
      actionError.value = tagError.value
      return
    }
    const controller = new AbortController()
    actionController = controller
    const { signal } = controller
    const id = appId.value
    const currentFiles = files.value
    const jar = erp.value ? currentFiles[0] : undefined
    const input = { ...draft.value, registry_id:registryTarget.value?.id, registry_version:registryTarget.value?.version, organization:registryTarget.value?.organization, app_id: id, mode: mode.value, tag: draft.value.tag.trim(),
      ...(erp.value && { build_profile: 'erp', environment_id: environmentId.value, ...(jar && { artifact: { name: jar.name, size: jar.size } }) }) }
    uploading.value = submit
    previewing.value = !submit
    progress.value = 0
    actionError.value = ''
    try {
      const legacyUpload = submit && !erp.value ? buildUpload(input, currentFiles) : undefined
      if (submit && erp.value && (currentFiles.length !== 1 || !jar || !validERPJar(jar))) {
        throw new Error('ERP 构建需要直接上传一个 JAR 文件')
      }
      const payload = buildPreview(input)
      const fingerprint = JSON.stringify([id, payload])
      const cached = submit && prepared?.input === fingerprint && (!erp.value || prepared.file === jar) ? prepared.plan : undefined
      const result = cached ?? await request<BuildPlan>(`/api/apps/${id}/preview`, { method: 'POST', data: payload, signal, timeoutMs: (Math.max(90, 3 * (Number(registryTarget.value?.timeout) || 30)) + 10) * 1000 })
      if (signal.aborted) return
      prepared = { input: fingerprint, file: jar, plan: result }
      if (!submit) {
        plan.value = result
        previewOpen.value = true
        return
      }
      let data = legacyUpload
      if (!erp.value && data) {
        // A retried upload of the same files and inputs reuses its request key, so the server returns the first job.
        const uploadFingerprint = JSON.stringify([fingerprint, input.remark, currentFiles.map(file => [file.name, file.size, file.lastModified])])
        if (!previousUpload || previousUpload.fingerprint !== uploadFingerprint || currentFiles.some((file, index) => file !== previousUpload?.files[index])) {
          previousUpload = { key: requestId(), fingerprint: uploadFingerprint, files: currentFiles.slice() }
        }
        data.set('request_key', previousUpload.key)
      }
      if (erp.value) {
        if (!result.preview_token) throw new Error('构建预览未包含制品，请重新预览')
        const uploadFingerprint = JSON.stringify([fingerprint, result.preview_token, input.remark])
        if (!previousUpload || previousUpload.fingerprint !== uploadFingerprint || previousUpload.files[0] !== jar) {
          previousUpload = { key: requestId(), fingerprint: uploadFingerprint, files: currentFiles.slice() }
        }
        data = buildUpload({ ...input, preview_token: result.preview_token, request_key: previousUpload.key }, currentFiles)
      }
      if (!data) return
      const job = await upload(data, percent => { if (!signal.aborted) progress.value = percent }, signal)
      if (signal.aborted) return
      updateFiles([])
      prepared = undefined
      previousUpload = undefined
      draft.value.tag = ''
      draft.value.remark = ''
      clean()
      const query = { ...route.query }
      if (scopeEdited.value) {
        for (const key of [...contextKeys, 'app']) delete query[key]
        query.project_id = String(projectId.value)
        query.app_id = String(id)
      }
      if (erp.value && environmentId.value) query.environment_id = String(environmentId.value)
      query.job = String(job.id)
      ElMessage.success(`构建任务 #${job.id} 已提交`)
      await router.replace({ query })
    } catch (e) {
      if (e && typeof e === 'object' && 'code' in e && e.code === 'BUILD_PLAN_CHANGED') prepared = undefined
      if (!signal.aborted) actionError.value = requestErrorText(e, submit ? '上传失败' : '预览失败')
    } finally {
      if (actionController === controller) {
        uploading.value = false
        previewing.value = false
        actionController = undefined
      }
    }
  }

  return {
    draft, mode, fileList, files, totalSize, plan, previewOpen, previewing, uploading, progress, busy, tagError, actionError,
    selectFiles, replaceExceeded, removeFile, destination, runBuild, setMode, cancel,
    allowed, resetDraft, changeApplication, changeTarget, checkFiles,
  }
}
