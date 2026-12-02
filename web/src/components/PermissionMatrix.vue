<script setup lang="ts">
import { computed } from 'vue'
import { Check, Minus } from '@element-plus/icons-vue'
import { expandPermissions, impliedSources, permissionGroups, type PermissionDef, type PermissionGroup } from '@/domain/access'

// Grouped permissions for one scope. Read-only it shows what a role grants; editable it selects the explicit set,
// and implied permissions follow the permissions that bring them in.
const props = defineProps<{
  scope: string
  catalog: Record<string, PermissionDef>
  groups: PermissionGroup[]
  effectivePermissions?: string[]
  editable?: boolean
  grantedOnly?: boolean
  disabled?: boolean
  canGrant?: (code: string) => boolean
}>()
const selected = defineModel<string[]>({ default: () => [] })
const explicit = computed(() => new Set(selected.value))
const effective = computed(() => props.effectivePermissions ? new Set(props.effectivePermissions) : expandPermissions(selected.value, props.scope, props.catalog))
const sources = computed(() => impliedSources(selected.value, props.scope, props.catalog))
// Retired permissions (the legacy group) are never shown; read-only views list the rest, granted or not.
const visible = computed(() => permissionGroups(props.scope, props.catalog, props.groups, permission =>
  permission.group !== 'legacy' && (props.editable ? permission.grantable
    : (permission.grantable || effective.value.has(permission.code)) && (!props.grantedOnly || effective.value.has(permission.code)))))
const label = (code: string) => props.catalog[code]?.label || code
function implied(code: string) {
  return !explicit.value.has(code) && effective.value.has(code)
}
function selectable(permission: PermissionDef) {
  return !props.disabled && !implied(permission.code) && (!props.canGrant || props.canGrant(permission.code))
}
function toggle(code: string, on: boolean) {
  const next = new Set(selected.value)
  if (on) next.add(code)
  else next.delete(code)
  selected.value = [...next].sort()
}
function groupState(permissions: PermissionDef[]) {
  const choosable = permissions.filter(selectable)
  const on = permissions.filter(p => effective.value.has(p.code)).length
  return { all: on === permissions.length, some: on > 0 && on < permissions.length, choosable }
}
function toggleGroup(permissions: PermissionDef[], on: boolean) {
  const next = new Set(selected.value)
  for (const permission of permissions.filter(selectable)) {
    if (on) next.add(permission.code)
    else next.delete(permission.code)
  }
  selected.value = [...next].sort()
}
const grantedCount = computed(() => visible.value.reduce((n, group) => n + group.permissions.filter(p => effective.value.has(p.code)).length, 0))
defineExpose({ grantedCount })
</script>

<template>
  <div class="permission-matrix" :class="{ 'is-editable': editable }">
    <section v-for="group in visible" :key="group.code" class="permission-group" :aria-label="group.label">
      <header>
        <el-checkbox v-if="editable" :model-value="groupState(group.permissions).all" :indeterminate="groupState(group.permissions).some"
          :disabled="disabled || !groupState(group.permissions).choosable.length" @update:model-value="toggleGroup(group.permissions, !!$event)">
          {{ group.label }}
        </el-checkbox>
        <h4 v-else>{{ group.label }}</h4>
        <span class="permission-count">{{ group.permissions.filter(p => effective.has(p.code)).length }}/{{ group.permissions.length }}</span>
      </header>
      <p v-if="group.code === 'production'" class="production-note">在生产环境执行操作，还需持有同一范围的对应业务权限。</p>
      <ul>
        <li v-for="permission in group.permissions" :key="permission.code" :class="{ granted: effective.has(permission.code) }">
          <el-checkbox v-if="editable" :model-value="effective.has(permission.code)" :disabled="!selectable(permission)"
            @update:model-value="toggle(permission.code, !!$event)">{{ permission.label }}</el-checkbox>
          <template v-else>
            <el-icon class="permission-mark" aria-hidden="true"><component :is="effective.has(permission.code) ? Check : Minus" /></el-icon>
            <span class="permission-label">{{ permission.label }}</span>
            <span class="visually-hidden">{{ effective.has(permission.code) ? '已授予' : '未授予' }}</span>
          </template>
          <el-tooltip v-if="sources.has(permission.code) && implied(permission.code)" :content="'由「' + label(sources.get(permission.code)!) + '」带入'" placement="top">
            <span class="permission-implied" tabindex="0">隐含</span>
          </el-tooltip>
          <el-tooltip v-else-if="editable && canGrant && !canGrant(permission.code)" content="你没有这项权限，不能授予给角色" placement="top">
            <span class="permission-implied" tabindex="0">不可授予</span>
          </el-tooltip>
          <code class="permission-code">{{ permission.code }}</code>
        </li>
      </ul>
    </section>
    <p v-if="!visible.length" class="permission-empty">{{ grantedOnly ? '此角色暂无权限' : '此作用域没有可授予的权限' }}</p>
  </div>
</template>

<style scoped>
.permission-matrix { columns: 300px; column-gap: 12px; }
.permission-group {
  display: block; width: 100%; min-width: 0; margin-bottom: 12px; break-inside: avoid;
  border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); background: var(--hi-bg-card);
}
.permission-group header {
  display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 40px;
  padding: 6px 12px; border-bottom: 1px solid var(--hi-border-light); background: var(--hi-bg-soft); border-radius: var(--hi-radius-sm) var(--hi-radius-sm) 0 0;
}
.permission-group h4 { margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-1); }
.permission-group header :deep(.el-checkbox__label) { font-weight: 600; color: var(--hi-text-1); }
.production-note { margin: 10px 12px 4px; font-size: var(--hi-type-caption); color: var(--hi-text-2); }
.permission-count { color: var(--hi-text-3); font: 500 var(--hi-type-caption)/1 var(--hi-font-num); font-variant-numeric: tabular-nums; }
.permission-group ul { margin: 0; padding: 4px 12px; list-style: none; }
.permission-group li { position: relative; display: flex; align-items: center; gap: 8px; min-height: 34px; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.permission-group li + li { border-top: 1px dashed var(--hi-border-light); }
.permission-group li.granted { color: var(--hi-text-1); }
.permission-mark { flex: none; font-size: 14px; color: var(--hi-text-3); }
.granted .permission-mark { color: var(--el-color-success); }
.permission-label { min-width: 0; }
.permission-group li :deep(.el-checkbox) { min-width: 0; height: auto; margin-right: 0; white-space: normal; }
.permission-group li :deep(.el-checkbox__label) { line-height: 1.5; padding-block: 6px; }
.permission-implied {
  flex: none; padding: 0 6px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-3);
  font-size: 11px; line-height: 18px; cursor: help;
}
.permission-code { margin-left: auto; flex: none; color: var(--hi-text-3); font-size: 11px; opacity: .8; }
.permission-empty { margin: 0; color: var(--hi-text-3); column-span: all; }
.visually-hidden { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
@media (max-width: 767px) {
  .permission-code { display: none; }
}
</style>
