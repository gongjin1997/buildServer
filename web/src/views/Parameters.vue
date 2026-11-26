<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import PageHeader from '@/components/PageHeader.vue'
import ScopePicker from '@/components/ScopePicker.vue'
import { environmentOwnsScope, useWorkspaceContext } from '@/composables/useWorkspace'
import { useDraft } from '@/composables/workflow'
import { recycleObject } from '@/composables/useRecycle'
import { useSession } from '@/stores/session'

const props = defineProps<{ environmentId?: number }>()
const route = useRoute(),
  session = useSession(),
  context = useWorkspaceContext({ eager: !!props.environmentId || route.query.scope_type !== 'platform' })
const target = ref<Row>(
  props.environmentId
    ? { scope_type: 'environment', scope_id: props.environmentId }
    : {
        scope_type: String(route.query.scope_type || 'platform'),
        scope_id: Number(route.query.scope_id) || 0,
      },
)
const draft = ref<Row>({ entries: [], inherit_enabled: false, version: 0 })
const { clean, allowed } = useDraft(draft)
const catalog = ref<Row[]>([]),
  selected = ref<string>(),
  error = ref(''),
  busy = ref(false),
  ready = ref(false)
const platformOnly = computed(() => !props.environmentId && route.query.scope_type === 'platform')
const canSave = computed(() => {
  const { scope_type: scope, scope_id: id } = target.value
  if (
    !ready.value ||
    (props.environmentId && !environmentOwnsScope(context.data.value, props.environmentId, target.value))
  )
    return false
  if (scope === 'platform') return session.global('config.manage')
  if (scope === 'project') return session.scoped('project', id, 'config.manage')
  if (scope === 'environment') return session.global('environment.config')
  if (scope === 'namespace') return session.scoped('namespace', id, 'environment.config')
  const service = context.data.value.services.find((s) => s.id === id)
  return !!service && session.scoped('namespace', service.namespace_id, 'service.config')
})
const available = computed(() =>
  catalog.value.filter((f) => !draft.value.entries.some((e: Row) => e.key === f.key)),
)
const field = (key: string) => catalog.value.find((f) => f.key === key) || {}
let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())

async function load() {
  controller?.abort()
  controller = new AbortController()
  const { signal } = controller
  const { scope_type, scope_id } = target.value
  ready.value = false
  error.value = ''
  selected.value = undefined
  draft.value = { entries: [], inherit_enabled: false, version: 0 }
  clean()
  if (scope_type !== 'platform' && !scope_id) return
  try {
    const data = await api.get('/api/parameters', { scope_type, scope_id }, signal)
    if (!signal.aborted) {
      draft.value = data
      clean()
      ready.value = true
    }
  } catch (e) {
    if (!signal.aborted) error.value = String(e)
  }
}
async function refresh() {
  if (!(await allowed())) return
  try {
    catalog.value = (await api.get('/api/parameters/catalog')).items
    await load()
  } catch (e) {
    error.value = String(e)
  }
}
onMounted(refresh)
async function select(value: Row) {
  if (busy.value || !(await allowed())) return
  target.value = { scope_type: value.scope_type, scope_id: Number(value.scope_id) || 0 }
  await load()
}
function add() {
  const f = field(selected.value || '')
  if (f.key) draft.value.entries.push({ key: f.key, value: f.default, locked: false })
  selected.value = undefined
}
async function save() {
  if (busy.value || !canSave.value) return
  busy.value = true
  try {
    await api.put('/api/parameters', {
      ...target.value,
      base_version: draft.value.version,
      entries: draft.value.entries,
      inherit_enabled: draft.value.inherit_enabled,
    })
    clean()
    await load()
    ElMessage.success('结构参数已保存，发布后生效')
  } catch (e) {
    error.value = String(e)
  } finally {
    busy.value = false
  }
}
async function remove() {
  if (draft.value.id && !busy.value && await allowed() && await recycleObject('parameters', draft.value.id)) await load()
}
</script>

<template>
  <div class="stack">
    <PageHeader :compact="!!environmentId" :title="platformOnly ? '平台结构参数' : '结构参数'" :refresh="refresh" />
    <section v-if="!platformOnly" class="hi-card">
      <ScopePicker
        :model-value="target"
        :environment-id="environmentId"
        :scopes="environmentId ? ['environment', 'namespace', 'service'] : undefined"
        :disabled="busy"
        @update:model-value="select"
      />
    </section>
    <el-alert v-if="error" :title="error" type="error" :closable="false"
      ><el-button link @click="refresh">重试</el-button></el-alert
    >
    <section v-if="ready" class="hi-card stack page-fill">
      <div class="panel-heading">
        <h2>{{ environmentId ? '结构参数' : '参数覆盖' }}</h2>
        <el-switch
          v-model="draft.inherit_enabled"
          :disabled="!canSave || busy"
          active-text="启用继承"
          aria-label="启用参数继承"
        />
      </div>
      <div v-for="(entry, index) in draft.entries" :key="entry.key" class="entry">
        <div class="panel-heading">
          <b>{{ field(entry.key).label || entry.key }}</b
          ><span class="muted">{{ field(entry.key).group }}</span>
        </div>
        <div class="filter-bar">
          <el-switch
            v-if="field(entry.key).type === 'boolean'"
            v-model="entry.value"
            :disabled="!canSave || busy"
            aria-label="参数值"
          />
          <el-input-number
            v-else-if="field(entry.key).type === 'integer'"
            v-model="entry.value"
            :disabled="!canSave || busy"
            :min="field(entry.key).constraints?.min"
            :max="field(entry.key).constraints?.max"
            aria-label="参数值"
          />
          <el-input v-else v-model="entry.value" :disabled="!canSave || busy" aria-label="参数值" />
          <el-switch
            v-model="entry.locked"
            :disabled="!canSave || busy"
            active-text="锁定"
            inactive-text="可覆盖"
          />
          <el-button
            v-if="canSave"
            :disabled="busy"
            type="danger"
            plain
            @click="draft.entries.splice(index, 1)"
            >恢复继承</el-button
          >
        </div>
      </div>
      <el-empty
        v-if="!draft.entries.length"
        description="当前范围未设置覆盖，使用默认值或继承值"
        :image-size="64"
      />
      <template v-if="canSave">
        <div class="filter-bar">
          <el-select v-model="selected" placeholder="选择结构参数" aria-label="选择结构参数" filterable>
            <el-option
              v-for="f in available"
              :key="f.key"
              :label="f.group + ' · ' + f.label"
              :value="f.key"
            />
          </el-select>
          <el-button :disabled="!selected || busy" @click="add">添加覆盖</el-button>
        </div>
        <div class="form-actions">
          <el-button type="primary" :loading="busy" @click="save">保存参数</el-button>
          <el-button v-if="draft.id" link type="danger" :disabled="busy" @click="remove">删除参数配置</el-button>
        </div>
      </template>
    </section>
  </div>
</template>
