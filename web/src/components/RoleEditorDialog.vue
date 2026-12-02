<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { expandPermissions, roleScopeLabels, scopeOrder, type RoleCatalog, type RoleRecord, type RoleScope } from '@/domain/access'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EditorDialog from './EditorDialog.vue'
import PermissionMatrix from './PermissionMatrix.vue'

// create: a new role; edit: an existing custom role; copy: a new role prefilled from any role.
const props = defineProps<{ mode: 'create' | 'edit' | 'copy'; role?: RoleRecord; catalog: RoleCatalog }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [code: string] }>()
const session = useSession()
const source = props.role
const canGrant = (code: string) => session.global('platform.admin') || session.can(code)
const draft = ref({
  code: props.mode === 'edit' ? source!.code : '',
  name: props.mode === 'copy' ? `${source!.name}（副本）` : source?.name ?? '',
  scope_type: (source?.scope_type ?? 'project') as RoleScope,
  description: source?.description ?? '',
  enabled: props.mode === 'edit' ? source!.enabled : true,
  // "*" and retired permissions cannot be granted to custom roles; a copy also drops what the editor cannot grant.
  permissions: (source?.permissions ?? []).filter(code => props.catalog.permission_catalog[code]?.grantable && (props.mode !== 'copy' || canGrant(code))),
})
const busy = ref(false)
const error = ref('')
const touched = ref(false)
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
onMounted(clean)
watch(() => draft.value.scope_type, (scope) => {
  // Keep only permissions that still apply to the new scope.
  draft.value.permissions = draft.value.permissions.filter(code => props.catalog.permission_catalog[code]?.scopes.includes(scope))
})
const effective = computed(() => expandPermissions(draft.value.permissions, draft.value.scope_type, props.catalog.permission_catalog))
const errors = computed(() => {
  const out: Record<string, string> = {}
  if (props.mode !== 'edit' && !/^[A-Za-z0-9][A-Za-z0-9_.@-]{1,31}$/.test(draft.value.code.trim())) {
    out.code = '2–32 位，可包含字母、数字、下划线、点、@ 和连字符，首位为字母或数字'
  } else if (props.mode !== 'edit' && props.catalog.items.some(role => role.code === draft.value.code.trim())) {
    out.code = '角色编码已存在'
  }
  if (!draft.value.name.trim()) out.name = '请填写角色名称'
  else if ([...draft.value.name.trim()].length > 100) out.name = '最多 100 字'
  if ([...draft.value.description.trim()].length > 500) out.description = '最多 500 字'
  if (!draft.value.permissions.length) out.permissions = '请至少选择一项权限'
  return out
})
const shown = (key: string) => touched.value ? errors.value[key] : ''
const title = computed(() => props.mode === 'edit' ? `编辑角色 · ${source!.name}` : props.mode === 'copy' ? `复制角色 · ${source!.name}` : '新增角色')

async function save() {
  touched.value = true
  if (busy.value || Object.keys(errors.value).length) return
  const value = draft.value
  const body = { code: value.code.trim(), name: value.name.trim(), scope_type: value.scope_type, description: value.description.trim(),
    enabled: value.enabled, permissions: value.permissions, ...(props.mode === 'edit' && source?.id && { id: source.id }) }
  busy.value = true
  error.value = ''
  try {
    if (props.mode === 'edit') await api.put(`/api/roles/${encodeURIComponent(body.code)}`, body)
    else await api.post('/api/roles', body)
    clean()
    open.value = false
    emit('saved', body.code)
    ElMessage.success(props.mode === 'edit' ? '角色已保存' : '角色已创建')
  } catch (reason) {
    error.value = errorMessage(reason, '保存角色失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" size="wide" :title="title" :busy="busy" :error="error" :before-close="allowed"
    :confirm-text="mode === 'edit' ? '保存角色' : '创建角色'" @save="save">
    <el-form label-position="top" :disabled="busy" class="role-form" @submit.prevent="save">
      <div class="role-form-grid">
        <el-form-item label="角色名称" required :error="shown('name')">
          <el-input v-model="draft.name" maxlength="100" placeholder="例如：财务项目观察员" />
        </el-form-item>
        <el-form-item label="角色编码" :required="mode !== 'edit'" :error="shown('code')">
          <el-input v-model="draft.code" :disabled="mode === 'edit'" maxlength="32" placeholder="例如：finance-viewer" />
        </el-form-item>
        <el-form-item label="作用域" required>
          <el-radio-group v-model="draft.scope_type" :disabled="mode === 'edit'">
            <el-radio-button v-for="scope in scopeOrder" :key="scope" :value="scope">{{ roleScopeLabels[scope] }}</el-radio-button>
          </el-radio-group>
          <p class="field-help">{{ draft.scope_type === 'global' ? '全平台角色在所有项目与环境生效。' : draft.scope_type === 'project' ? '授权时选择具体项目，只在该项目内生效。' : '授权时选择环境或命名空间；按环境授予覆盖环境内全部命名空间。' }}</p>
        </el-form-item>
        <el-form-item label="状态">
          <el-switch v-model="draft.enabled" inline-prompt active-text="启用" inactive-text="停用" />
          <p class="field-help">停用后，已有授权暂停生效，也不能再授予此角色。</p>
        </el-form-item>
        <el-form-item label="说明" class="wide" :error="shown('description')">
          <el-input v-model="draft.description" type="textarea" :rows="2" maxlength="500" show-word-limit placeholder="说明此角色的用途和适用人员" />
        </el-form-item>
      </div>
      <div class="role-permissions-head">
        <h3>权限 <span class="muted">已选 {{ effective.size }} 项（含隐含权限）</span></h3>
        <p v-if="shown('permissions')" class="role-permissions-error" role="alert">{{ shown('permissions') }}</p>
      </div>
      <PermissionMatrix v-model="draft.permissions" editable :scope="draft.scope_type" :catalog="catalog.permission_catalog"
        :groups="catalog.permission_groups" :can-grant="canGrant" :disabled="busy" />
    </el-form>
  </EditorDialog>
</template>

<style scoped>
.role-form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); column-gap: 20px; }
.role-form-grid .wide { grid-column: 1 / -1; }
.role-permissions-head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin: 4px 0 12px; }
.role-permissions-head h3 { margin: 0; font-size: var(--hi-type-body); font-weight: 600; }
.role-permissions-error { margin: 0; color: var(--el-color-danger); font-size: var(--hi-type-caption); }
@media (max-width: 767px) {
  .role-form-grid { grid-template-columns: minmax(0, 1fr); }
}
</style>
