<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '@/api/http'
import { errorMessage, formatValue } from '@/domain/format'
import { ledgerCheckTag, ledgerStateTag, type InfrastructureKey, type LedgerResource, type ResourceTypeDefinition } from '@/domain/environmentInfrastructure'
import ResourceConfigKeys from './ResourceConfigKeys.vue'

// 查看 of a 资源台账 row, as the reference platform's 资源管理 opens a resource's details: what it is and where it came
// from, its parameters (secrets only say whether they are set), the resource items (KEYs) it serves, the projects and
// applications that bind it, the configuration keys it provides and what still refers to it.
type Row = LedgerResource
const props = defineProps<{
  row?: Row
  types: Record<string, ResourceTypeDefinition>
  configKeys: Record<string, InfrastructureKey[]>
  environmentId: number
  writable: boolean
}>()
const open = defineModel<boolean>({ default: false })
const emit = defineEmits<{ edit: [row: Row] }>()

const definition = computed(() => props.types[props.row?.type || ''])
const parameters = computed(() => Object.entries(definition.value?.attributes || {}).map(([key, def]) => {
  const value = props.row?.attributes?.[key]
  let text = '—'
  if (def.secret) text = value && typeof value === 'object' && (value as { has_value?: boolean }).has_value ? '已配置' : '未配置'
  else if (value !== undefined && value !== null && value !== '') text = typeof value === 'object' ? JSON.stringify(value) : String(value)
  return { key, label: String(def.label || key), text, required: !!def.required }
}))
const usageKindNames: Record<string, string> = {
  service_binding: '服务绑定', resource_parent: '下级资源', resource_dependency: '依赖资源', environment_slot: '环境资源项',
  environment_catalog: '环境配置目录', application_template: '应用部署模板', namespace_profile: '命名空间档案',
}
const usage = ref<{ kind: string; name: string }[]>()
const usageError = ref('')
watch([open, () => props.row?.id], async ([visible, id]) => {
  usage.value = undefined
  usageError.value = ''
  if (!visible || typeof id !== 'number') return
  try {
    const result = await api.get<{ items: { kind: string; name: string }[] }>('/api/resources/' + id + '/usage')
    if (open.value && props.row?.id === id) usage.value = result.items
  } catch (reason) {
    usageError.value = errorMessage(reason, '读取引用失败')
  }
}, { immediate: true })
const slotLink = (key: string) => ({ path: '/environments/' + props.environmentId, query: { tab: 'infra', panel: 'resources', slot: key } })
const who = (at?: string, name?: string) => [at ? formatValue('updated_at', at) : '', name || ''].filter(Boolean).join(' · ') || '—'
</script>

<template>
  <el-dialog v-model="open" :title="'查看资源 · ' + (row?.name || '')" width="min(720px, 94vw)" append-to-body class="resource-detail-dialog">
    <template v-if="row">
      <dl class="resource-facts">
        <div><dt>资源名称</dt><dd>{{ row.name }}</dd></div>
        <div><dt>资源类型</dt><dd>{{ definition?.label || row.type_label || row.type }}<small v-if="row.type"> · {{ row.type }}</small></dd></div>
        <div><dt>所属范围</dt><dd>{{ row.scope_name || '—' }}</dd></div>
        <div><dt>添加方式</dt><dd>{{ row.source_label || '—' }}</dd></div>
        <div><dt>状态</dt><dd><el-tag size="small" effect="light" :type="ledgerStateTag(row).tone" disable-transitions>{{ ledgerStateTag(row).label }}</el-tag></dd></div>
        <div><dt>检测结果</dt><dd><el-tag size="small" effect="light" :type="ledgerCheckTag(row).tone" disable-transitions>{{ ledgerCheckTag(row).label }}</el-tag></dd></div>
        <div><dt>创建</dt><dd>{{ who(row.created_at, row.created_by_name) }}</dd></div>
        <div><dt>最后更新</dt><dd>{{ who(row.updated_at, row.updated_by_name) }}</dd></div>
        <div v-if="row.description" class="is-wide"><dt>描述</dt><dd>{{ row.description }}</dd></div>
      </dl>
      <el-alert v-if="row.missing?.length" type="warning" :closable="false" show-icon :title="'待补充：' + row.missing.join('、')"
        description="补齐这些参数后，部署单元才能取到这项资源的配置。" />
      <section aria-labelledby="resource-detail-params">
        <h4 id="resource-detail-params">参数</h4>
        <dl v-if="parameters.length" class="resource-facts">
          <div v-for="item in parameters" :key="item.key"><dt>{{ item.label }}<small v-if="item.required"> · 必填</small></dt><dd>{{ item.text }}</dd></div>
        </dl>
        <p v-else class="muted">此类资源没有登记参数。</p>
      </section>
      <section v-if="row.slot_names?.length" aria-labelledby="resource-detail-slots">
        <h4 id="resource-detail-slots">关联资源项</h4>
        <ul class="resource-links">
          <li v-for="(name, index) in row.slot_names" :key="name">
            <span>{{ name }}</span>
            <RouterLink v-if="row.requirement_keys?.[index]" :to="slotLink(row.requirement_keys[index]!)" @click="open = false">更换关联</RouterLink>
          </li>
        </ul>
      </section>
      <section aria-labelledby="resource-detail-bindings">
        <h4 id="resource-detail-bindings">绑定项目 / 应用</h4>
        <div v-if="row.bound_apps?.length || row.bound_services?.length" class="resource-links">
          <RouterLink v-for="app in row.bound_apps || []" :key="'app-' + app.app_id" @click="open = false"
            :to="{ path: '/environments/' + environmentId, query: { tab: 'units', panel: 'units', project_id: app.project_id, app_id: app.app_id } }">{{ app.project_name }} / {{ app.app_name }}</RouterLink>
          <RouterLink v-for="svc in row.bound_services || []" :key="svc.id" @click="open = false"
            :to="{ path: '/environments/' + environmentId, query: { tab: 'units', panel: 'units', project_id: svc.project_id, app_id: svc.app_id, unit_id: svc.id } }">{{ svc.project_name }} / {{ svc.app_name }} / {{ svc.name }}</RouterLink>
        </div>
        <p v-else class="muted">没有部署单元绑定此资源。</p>
      </section>
      <section v-if="configKeys[row.type || '']?.length" aria-label="输出配置键">
        <ResourceConfigKeys expanded :items="configKeys[row.type || ''] || []" />
      </section>
      <section aria-labelledby="resource-detail-usage">
        <h4 id="resource-detail-usage">引用与删除影响</h4>
        <p v-if="usageError" class="muted">{{ usageError }}</p>
        <p v-else-if="!usage" class="muted">正在读取引用…</p>
        <p v-else-if="!usage.length" class="muted">没有可见的引用，删除不影响其他对象。</p>
        <ul v-else class="resource-links">
          <li v-for="(item, index) in usage" :key="index"><span class="muted">{{ usageKindNames[item.kind] || item.kind }}</span><span>{{ item.name }}</span></li>
        </ul>
      </section>
    </template>
    <template #footer>
      <el-button @click="open = false">关闭</el-button>
      <el-button v-if="row && writable" type="primary" @click="open = false; emit('edit', row)">编辑</el-button>
    </template>
  </el-dialog>
</template>

<style>
/* The dialog is teleported to <body>, outside this component's scope. */
.resource-detail-dialog .el-dialog__body { display: grid; gap: 18px; }
.resource-detail-dialog section { display: grid; gap: 8px; }
.resource-detail-dialog h4 { margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-1); }
</style>
<style scoped>
.resource-facts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px 20px; margin: 0; }
.resource-facts > div { display: grid; gap: 2px; min-width: 0; }
.resource-facts > div.is-wide { grid-column: 1 / -1; }
.resource-facts dt { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.resource-facts dd { margin: 0; overflow-wrap: anywhere; color: var(--hi-text-1); }
.resource-facts small { color: var(--hi-text-3); }
.resource-links { display: grid; gap: 4px; margin: 0; padding: 0; list-style: none; }
.resource-links li { display: flex; flex-wrap: wrap; gap: 4px 12px; overflow-wrap: anywhere; }
@media (max-width: 640px) { .resource-facts { grid-template-columns: minmax(0, 1fr); } }
</style>
