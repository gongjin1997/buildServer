import { shallowRef, watch, type Ref } from 'vue'
import { api } from '@/api/http'
import { templateBases, type TemplateDefinition } from '@/domain/workload-template-meta'

interface Edition { id: number; template_id: number; name: string; number: number }
interface ApplicationTemplate {
  effective_workload_template?: Edition
  workload_template_id?: number
  workload_template_version_id?: number
  required_params?: string[]
  secret_refs?: string[]
  certificate_refs?: { name: string }[]
}
export interface ServiceTemplateSummary {
  name: string
  version: number
  source: string
  objects: string[]
  parameters: string[]
  secrets: string[]
  certificates: string[]
}

export function useServiceTemplate(
  envId: Readonly<Ref<number | undefined>>, appId: Readonly<Ref<number | undefined>>, importing: Readonly<Ref<boolean>>,
) {
  const summary = shallowRef<ServiceTemplateSummary>()
  const error = shallowRef('')
  const loading = shallowRef(false)
  const refresh = shallowRef(0)
  watch([envId, appId, importing, refresh], async ([env, app, imageOnly], _, cleanup) => {
    summary.value = undefined
    error.value = ''
    loading.value = !!env && !imageOnly
    if (!env || imageOnly) return
    const controller = new AbortController()
    cleanup(() => controller.abort())
    const base = '/api/environments/' + env
    try {
      const [environment, application] = await Promise.all([
        api.get<{ template: Edition }>(base + '/workload-template', {}, controller.signal),
        app ? api.get<ApplicationTemplate>(base + '/app-bindings/' + app + '/template', {}, controller.signal) : undefined,
      ])
      const versionId = application?.effective_workload_template?.id ?? application?.workload_template_version_id ?? environment.template.id
      const templateId = application?.effective_workload_template?.template_id ?? application?.workload_template_id ?? environment.template.template_id
      const edition = await api.get<Edition & { definition: TemplateDefinition }>(
        '/api/workload-templates/' + templateId + '/versions/' + versionId, {}, controller.signal,
      )
      if (controller.signal.aborted) return
      const objects = edition.definition.objects.filter(object => object.enabled !== false).map(object => {
        const label = object.base === 'custom' ? object.key : templateBases.find(base => base.value === object.base)?.label || object.key
        if (object.when) return label + '（' + object.when + '）'
        if (object.enabled == null && ['hpa', 'ingress', 'service'].includes(object.base)) return label + '（按单元启用）'
        return label
      })
      summary.value = {
        name: edition.name,
        version: edition.number,
        source: application?.workload_template_version_id ? '应用指定模板' : '环境默认模板',
        objects,
        parameters: application?.required_params || [],
        secrets: application?.secret_refs || [],
        certificates: application?.certificate_refs?.map(cert => cert.name) || [],
      }
    } catch (reason) {
      if (!controller.signal.aborted) error.value = reason instanceof Error ? reason.message : '读取部署模板失败'
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  }, { immediate: true })
  return { summary, error, loading, retry: () => { refresh.value++ } }
}
