<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'
import type { LegacyFields } from '@/api/legacy'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'
import WorkloadTemplateVersionPicker from './WorkloadTemplateVersionPicker.vue'

interface CertificatePin {
  certificate_id?: number
  name?: string
  version?: number
  mount_path: string
}
interface ApplicationTemplate {
  version: number
  config_artifact_version_id?: number | null
  workload_kind?: string
  workload_template_version_id?: number
  workload_template_id?: number
  workload_template_version?: number
  required_params: string[]
  secret_refs: string[]
  required_resources: string[]
  certificate_refs: CertificatePin[]
}
type TemplateDraft = Omit<ApplicationTemplate, 'required_params' | 'secret_refs' | 'workload_template_id' | 'workload_template_version'> & {
  requiredParams: string
  secretRefs: string
}

const props = withDefaults(defineProps<{ environmentId: number; appId: number; appName: string; standalone?: boolean }>(), { standalone: true })
const emit = defineEmits<{ saved: [] }>()
const session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const endpoint = computed(() => base.value + '/app-bindings/' + props.appId + '/template')
const open = ref(false), busy = ref(false), loading = ref(false), error = ref('')
const writable = computed(() => session.environment(props.environmentId, 'environment.config'))
const certificateAccess = computed(() => session.can('certificate.view'))
const draft = ref<TemplateDraft>()
const templateInfo = ref<{ id?: number; number?: number }>({})
const { clean, allowed } = useDraft(draft)
const artifactOptions=ref<LegacyFields[]>([])
const certificates = ref<LegacyFields[]>([]), versions = ref<Record<number, LegacyFields[]>>({})
const resourceKinds = ref<Record<string, LegacyFields>>({})
let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())

async function loadVersions(id: number) {
  if (versions.value[id]) return
  const result = await api.get<LegacyFields>(base.value + '/certificates/' + id, {}, controller?.signal)
  versions.value[id] = result.versions || []
}
async function chooseCertificate(pin: CertificatePin) {
  pin.version = undefined
  if (!pin.certificate_id) return
  try {
    await loadVersions(pin.certificate_id)
  } catch (reason) {
    error.value = errorMessage(reason, '加载证书版本失败')
  }
}
async function loadCertificateChoices(signal: AbortSignal) {
  const items: LegacyFields[] = []
  let total = 1
  while (items.length < total) {
    const result = await api.get<PageResult<LegacyFields>>(base.value + '/certificates', { offset: items.length, limit: 100, versioned_only: 1 }, signal)
    if (!result.items.length) break
    items.push(...result.items)
    total = result.total
  }
  return items
}
async function load() {
  controller?.abort()
  const request = new AbortController()
  controller = request
  open.value = true
  loading.value = true
  error.value = ''
  draft.value = undefined
  versions.value = {}
  try {
    const result = await api.get<ApplicationTemplate>(endpoint.value, {}, request.signal)
    const options:LegacyFields[]=[]
    for(let offset=0;;){
      const page=await api.get<PageResult<LegacyFields>>('/api/apps/'+props.appId+'/config-artifacts',{offset,limit:100},request.signal)
      options.push(...page.items);offset+=page.items.length
      if(!page.items.length || offset>=page.total)break
    }
    if(!request.signal.aborted)artifactOptions.value=options
    if (request.signal.aborted) return
    templateInfo.value = { id: result.workload_template_id, number: result.workload_template_version }
    draft.value = {
      version: result.version,
      config_artifact_version_id: result.config_artifact_version_id || 0,
      workload_kind: result.workload_kind || 'Deployment',
      ...(result.workload_template_version_id !== undefined && { workload_template_version_id: result.workload_template_version_id }),
      requiredParams: (result.required_params || []).join('\n'),
      secretRefs: (result.secret_refs || []).join('\n'),
      required_resources: result.required_resources || [],
      certificate_refs: (result.certificate_refs || []).map(({ certificate_id, version, mount_path, name }) => ({
        certificate_id, version, mount_path, name,
      })),
    }
    clean()
    if (!writable.value) return
    const [resources, certificatesResult] = await Promise.allSettled([
      api.get<LegacyFields>('/api/resource-types', {}, request.signal),
      certificateAccess.value ? loadCertificateChoices(request.signal) : Promise.resolve([]),
    ])
    if (request.signal.aborted) return
    if (resources.status === 'fulfilled') resourceKinds.value = resources.value.types || {}
    if (certificatesResult.status === 'fulfilled') {
      certificates.value = certificatesResult.value
      await Promise.all(draft.value.certificate_refs.map((pin) =>
        pin.certificate_id && certificates.value.some((certificate) => certificate.id === pin.certificate_id)
          ? loadVersions(pin.certificate_id) : undefined,
      ))
    } else error.value = errorMessage(certificatesResult.reason, '加载证书列表失败')
  } catch (reason) {
    if (!request.signal.aborted) error.value = errorMessage(reason, '加载应用部署模板失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
async function save() {
  if (busy.value || loading.value || !draft.value || !writable.value) return
  const { version, requiredParams, secretRefs, ...body } = draft.value
  const keys = (value: string) => [...new Set(value.split(/\s+/).filter(Boolean))]
  const pins = body.certificate_refs.map(({ certificate_id, version, mount_path }) => ({
    certificate_id, version, mount_path: mount_path.trim(),
  }))
  if (pins.some((pin) => !pin.certificate_id || !pin.version || !pin.mount_path.startsWith('/'))) {
    error.value = '请选择证书及版本，并填写挂载文件的绝对路径。'
    return
  }
  if (new Set(pins.map((pin) => pin.mount_path)).size !== pins.length) {
    error.value = '证书的挂载路径不得重复。'
    return
  }
  if (new Set(pins.map((pin) => pin.certificate_id)).size !== pins.length) {
    error.value = '每个应用模板对同一证书只能固定一个版本。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.put(endpoint.value, {
      ...body, required_params: keys(requiredParams), secret_refs: keys(secretRefs),
      certificate_refs: pins, base_version: version,
    })
    draft.value = undefined
    clean()
    open.value = false
    emit('saved')
    ElMessage.success('应用部署模板已保存')
  } catch (reason) {
    error.value = errorMessage(reason, '保存应用部署模板失败')
  } finally {
    busy.value = false
  }
}
function certificateName(id?: number) {
  return certificates.value.find((row) => row.id === id)?.name || '证书 #' + id
}
</script>

<template>
  <el-button @click="load">{{ standalone ? '应用部署模板' : '查看应用模板' }}</el-button>
  <EditorDialog v-model="open" :title="appName + ' · 应用部署模板'" size="large" :error="error"
    description="用于当前环境中此应用的部署单元。必需项缺失时可以登记，补齐后才可发布。"
    :busy="busy" :before-close="allowed" :can-save="writable && !!draft && !loading" @save="save">
    <div v-loading="loading" class="template-content">
      <el-button v-if="error && !draft && !loading" link type="primary" @click="load">重试</el-button>
      <el-form v-if="draft" label-position="top" :disabled="busy || loading || !writable" class="stack">
        <el-form-item v-if="!standalone" label="工作负载模板版本">
          <p class="field-help">{{ draft.workload_template_version_id ? '已固定版本 ' + (templateInfo.number ? 'v' + templateInfo.number : '#' + draft.workload_template_version_id) : '沿用当前环境模板' }}</p>
          <WorkloadTemplateVersionPicker v-model="draft.workload_template_version_id" :environment-id="environmentId"
            :template-id="templateInfo.id" :disabled="!writable || busy" inherit
            @change="(version) => templateInfo = { id: version?.template_id, number: version?.number }" />
        </el-form-item>
        <el-form-item label="新服务的配置制品"><el-select v-model="draft.config_artifact_version_id" aria-label="新服务的配置制品" filterable>
          <el-option label="通用配置" :value="0"/><el-option v-for="item in artifactOptions" :key="item.id" :label="item.version" :value="item.id"/>
        </el-select></el-form-item>
        <el-form-item label="默认工作负载">
          <el-select v-model="draft.workload_kind" aria-label="默认工作负载" placeholder="选择工作负载">
            <el-option label="Deployment" value="Deployment" />
            <el-option label="DaemonSet" value="DaemonSet" />
          </el-select>
        </el-form-item>
        <el-form-item label="必需配置键">
          <el-input v-model="draft.requiredParams" type="textarea" :rows="2" aria-label="必需配置键" placeholder="每行一个键名" />
        </el-form-item>
        <el-form-item label="必需敏感引用">
          <el-input v-model="draft.secretRefs" type="textarea" :rows="2" aria-label="必需敏感引用" placeholder="每行一个键名" />
          <p class="field-help">使用敏感配置的键名。在系统配置中维护敏感值。</p>
        </el-form-item>
        <el-form-item label="必需资源">
          <el-select v-model="draft.required_resources" aria-label="必需资源" placeholder="选择资源类型，或输入类型/名称"
            multiple filterable allow-create default-first-option>
            <el-option v-for="(kind, value) in resourceKinds" :key="value" :value="value" :label="kind.label + ' · ' + value" />
          </el-select>
          <p class="field-help">可只填写类型，也可添加 /名称 或 /别名 来限定所需资源。</p>
        </el-form-item>
        <div class="panel-heading template-certificate-heading">
          <h3>证书引用</h3>
          <el-button v-if="writable && certificateAccess && certificates.length" @click="draft.certificate_refs.push({ mount_path: '' })">添加证书引用</el-button>
        </div>
        <p v-if="!draft.certificate_refs.length" class="muted">暂无证书引用</p>
        <div v-for="(pin, index) in draft.certificate_refs" :key="index" class="template-pin">
          <template v-if="writable && certificateAccess">
            <el-form-item label="证书" required>
              <el-select v-model="pin.certificate_id" aria-label="模板证书" filterable @change="chooseCertificate(pin)">
                <el-option v-if="pin.certificate_id && !certificates.some((certificate) => certificate.id === pin.certificate_id)"
                  :label="certificateName(pin.certificate_id)" :value="pin.certificate_id" disabled />
                <el-option v-for="certificate in certificates" :key="certificate.id" :label="certificate.name" :value="certificate.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="固定版本" required>
              <el-select v-model="pin.version" aria-label="模板证书固定版本" filterable :disabled="!pin.certificate_id">
                <el-option v-if="pin.version && !versions[pin.certificate_id!]?.some((version) => version.number === pin.version)"
                  :label="'v' + pin.version" :value="pin.version" />
                <el-option v-for="version in versions[pin.certificate_id!]" :key="version.number" :label="'v' + version.number" :value="version.number" />
              </el-select>
            </el-form-item>
            <el-form-item label="挂载文件路径" required>
              <el-input v-model="pin.mount_path" aria-label="模板证书挂载路径" placeholder="/etc/app/tls.pem" />
            </el-form-item>
            <el-button link type="danger" @click="draft.certificate_refs.splice(index, 1)">移除</el-button>
          </template>
          <p v-else>{{ pin.name || certificateName(pin.certificate_id) }} · v{{ pin.version }} · {{ pin.mount_path }}</p>
        </div>
      </el-form>
    </div>
  </EditorDialog>
</template>

<style scoped>
.template-content { min-height: 80px; }
.template-content .el-form { gap: 0; }
.template-certificate-heading { margin: 8px 0; }
.template-pin { display: grid; grid-template-columns: 1.1fr 95px 1.2fr auto; align-items: center; gap: 8px; }
.template-pin .el-select { min-width: 0; width: 100%; }
@media (max-width: 650px) {
  .template-pin { grid-template-columns: 1fr 1fr; gap: 4px; }
}
</style>
