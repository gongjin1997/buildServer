<script setup lang="ts">
import { computed, nextTick, onMounted, useTemplateRef, watch } from 'vue'
import { isFileKind, type SystemConfigNewItem } from '@/domain/systemConfig'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'

// New configuration items, added above the list as on 基础设施配置项: one line per item, 再添加一项, 取消 and 保存.
// 用途 is offered when the list takes more than one kind; a file item gets a second line for its file name and
// mount path. Each line shows why it was not saved. The page checks and saves the items.
const props = defineProps<{
  kinds: ReadonlyArray<{ value: string; label: string }>
  secret: boolean
  /** Whether new items take 分组 (environment items do; a unit's own items do not). */
  groups: boolean
  busy: boolean
  /** Some line has input, so 保存 has something to save. */
  ready: boolean
  error: string
}>()
const items = defineModel<SystemConfigNewItem[]>('items', { required: true })
const emit = defineEmits<{ add: []; cancel: []; save: [] }>()
const frame = useTemplateRef<HTMLElement>('frame')
const columns = computed(() => ['minmax(0, 1fr)', props.kinds.length > 1 && '132px', 'minmax(0, 1.2fr)', 'minmax(0, 1fr)',
  props.groups && 'minmax(0, .8fr)', 'auto'].filter(Boolean).join(' '))
/** Puts the cursor in the key of a line: the first one when the panel opens, a new one when it is added. */
function focusKey(index: number) {
  void nextTick(() => frame.value?.querySelectorAll<HTMLInputElement>('input[aria-label="配置键"]')[index]?.focus())
}
onMounted(() => focusKey(0))
watch(() => items.value.length, (count, previous) => { if (count > previous) focusKey(count - 1) })
</script>

<template>
  <section ref="frame" class="config-add-frame" aria-label="新增配置项">
    <el-form class="config-add" label-position="top" :disabled="busy" @submit.prevent="emit('save')">
      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
      <div v-for="(item, index) in items" :key="item.id" class="config-add-item" :style="{ '--config-add-columns': columns }">
        <el-input v-model="item.key" aria-label="配置键" placeholder="配置键" :maxlength="128" />
        <el-select v-if="kinds.length > 1" v-model="item.kind" aria-label="用途">
          <el-option v-for="kind in kinds" :key="kind.value" :value="kind.value" :label="kind.label" />
        </el-select>
        <EnvironmentConfigValueField v-model="item.value" inline :secret="secret" :label="secret ? '敏感值' : '配置值'"
          :placeholder="secret ? '敏感值' : isFileKind(item.kind) ? '文件内容' : '配置值'" />
        <el-input v-model="item.description" aria-label="描述" placeholder="描述" />
        <el-input v-if="groups" v-model="item.groupsText" aria-label="分组" placeholder="分组" title="多个分组用逗号或顿号分隔" />
        <el-button v-if="items.length > 1" link type="danger" :aria-label="'移除第 ' + (index + 1) + ' 项'" @click="items.splice(index, 1)">移除</el-button>
        <div v-if="isFileKind(item.kind)" class="config-add-file">
          <el-input v-model="item.filename" aria-label="文件名" placeholder="文件名" />
          <el-input v-model="item.mount_path" aria-label="挂载路径" placeholder="挂载路径，如 /etc/app/config" />
        </div>
        <p v-if="item.error" class="config-add-error" role="alert">{{ item.error }}</p>
      </div>
      <div class="config-add-actions">
        <el-button class="config-add-more" @click="emit('add')">再添加一项</el-button>
        <el-button @click="emit('cancel')">取消</el-button>
        <el-button native-type="submit" type="primary" :loading="busy" :disabled="!ready">保存</el-button>
      </div>
    </el-form>
  </section>
</template>

<style scoped>
/* Same frame as the add panel of 基础设施配置项. */
.config-add-frame { margin-bottom: 12px; }
.config-add {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--hi-border);
  border-radius: 4px;
  background: var(--hi-bg-soft);
}
.config-add-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.config-add-actions .el-button { margin: 0; }
.config-add-actions .config-add-more { margin-inline-end: auto; }
.config-add-item { display: grid; grid-template-columns: var(--config-add-columns); gap: 8px; align-items: center; }
/* The file line sits under the key, 用途 and value of its item. */
.config-add-file { display: grid; grid-column: 1 / -1; grid-template-columns: minmax(0, 1fr) minmax(0, 2fr); gap: 8px; }
@supports (grid-template-columns: subgrid) {
  .config-add-file { grid-template-columns: subgrid; }
  .config-add-file > :last-child { grid-column: span 2; }
}
.config-add-error { grid-column: 1 / -1; margin: -2px 0 0; color: var(--el-color-danger); font-size: var(--hi-type-caption); line-height: 18px; }
@media (max-width: 767px) {
  .config-add-item { grid-template-columns: minmax(0, 1fr) auto; }
  .config-add-item > :not(:first-child):not(.el-button) { grid-column: 1 / -1; }
  .config-add-item > .el-button { grid-row: 1; grid-column: 2; justify-self: start; }
  .config-add-file { grid-template-columns: minmax(0, 1fr); }
  .config-add-file > :last-child { grid-column: auto; }
}
</style>
