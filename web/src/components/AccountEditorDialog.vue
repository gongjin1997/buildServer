<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { AccountListItem, AccountPasswordStatus, AccountRecord } from '@/api/generated'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{ account?: AccountListItem }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [] }>()
const session = useSession()
const creating = computed(() => !props.account)
const draft = ref({
  username: props.account?.username ?? '',
  display_name: props.account?.display_name ?? '',
  email: props.account?.email ?? '',
  password: '',
  enabled: props.account?.enabled ?? true,
  platform_admin: props.account?.platform_admin ?? false,
})
const status = ref<AccountPasswordStatus>()
const busy = ref(false)
const error = ref('')
const touched = ref(false)
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const isSelf = computed(() => props.account?.id === session.user?.id)
const canAssignAdmin = computed(() => session.global('platform.admin'))
const defaultUsable = computed(() => !!status.value?.initial_password_usable && !draft.value.platform_admin)
const minimum = computed(() => status.value?.password_min_length ?? 10)
const errors = computed(() => {
  const out: Record<string, string> = {}
  const value = draft.value
  if (creating.value && !/^[A-Za-z0-9][A-Za-z0-9_.@-]{1,31}$/.test(value.username.trim())) {
    out.username = '2–32 位，可包含字母、数字、下划线、点、@ 和连字符，首位为字母或数字'
  }
  if ([...value.display_name.trim()].length > 100) out.display_name = '最多 100 字'
  if (value.email.trim() && !/^[^\s@<>]+@[^\s@<>]+$/.test(value.email.trim())) out.email = '邮箱格式无效'
  if (creating.value) {
    if (!value.password && !defaultUsable.value) out.password = '请填写初始密码'
    else if (value.password && (value.password.length < minimum.value || value.password.length > 128)) out.password = `长度须为 ${minimum.value}–128 位`
    else if (value.password && !(/\p{L}/u.test(value.password) && /\p{N}/u.test(value.password))) out.password = '须同时包含字母和数字'
  }
  return out
})
const shown = (key: string) => touched.value ? errors.value[key] : ''

onMounted(async () => {
  clean()
  if (!creating.value) return
  try {
    status.value = await api.get<AccountPasswordStatus>('/api/users/initial-password')
  } catch {
    // Without the status the password stays required.
  }
})
async function save() {
  touched.value = true
  if (busy.value || Object.keys(errors.value).length) return
  const value = draft.value
  busy.value = true
  error.value = ''
  try {
    if (creating.value) {
      await api.post<AccountRecord>('/api/users', {
        username: value.username.trim(), display_name: value.display_name.trim(), email: value.email.trim(), enabled: value.enabled,
        ...(value.password && { password: value.password }), ...(canAssignAdmin.value && { platform_admin: value.platform_admin }),
      })
    } else {
      const old = props.account!
      const changes: Record<string, unknown> = {}
      if (value.display_name.trim() !== old.display_name) changes.display_name = value.display_name.trim()
      if (value.email.trim() !== old.email) changes.email = value.email.trim()
      if (value.enabled !== old.enabled) changes.enabled = value.enabled
      if (canAssignAdmin.value && value.platform_admin !== old.platform_admin) changes.platform_admin = value.platform_admin
      if (Object.keys(changes).length) await api.put(`/api/users/${old.id}`, changes)
    }
    clean()
    open.value = false
    emit('saved')
    ElMessage.success(creating.value ? '账号已创建，首次登录须修改密码' : '账号已保存')
  } catch (reason) {
    error.value = errorMessage(reason, '保存失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" size="small" :title="creating ? '新增账号' : `编辑账号 · ${account!.username}`"
    :busy="busy" :error="error" :before-close="allowed" :confirm-text="creating ? '创建账号' : '保存'" @save="save">
    <el-form label-position="top" :disabled="busy" class="account-form" @submit.prevent="save">
      <el-form-item label="用户名" :required="creating" :error="shown('username')">
        <el-input v-model="draft.username" :disabled="!creating" autocomplete="off" placeholder="登录使用的用户名" maxlength="32" />
      </el-form-item>
      <div class="account-form-pair">
        <el-form-item label="显示名称" :error="shown('display_name')">
          <el-input v-model="draft.display_name" placeholder="例如：张三" maxlength="100" />
        </el-form-item>
        <el-form-item label="邮箱" :error="shown('email')">
          <el-input v-model="draft.email" placeholder="name@example.com" autocomplete="off" />
        </el-form-item>
      </div>
      <el-form-item v-if="creating" label="初始密码" :required="!defaultUsable" :error="shown('password')">
        <el-input v-model="draft.password" type="password" show-password autocomplete="new-password"
          :placeholder="defaultUsable ? '留空使用默认初始密码' : `至少 ${minimum} 位，包含字母和数字`" />
        <p class="field-help">账号首次登录须修改密码。{{ draft.platform_admin ? '平台管理员必须单独设置初始密码。' : '' }}</p>
      </el-form-item>
      <div class="account-switches">
        <label class="account-switch">
          <span><strong>启用账号</strong><small>停用后立即退出所有会话，API 令牌失效</small></span>
          <el-switch v-model="draft.enabled" :disabled="isSelf" aria-label="启用账号" />
        </label>
        <label v-if="canAssignAdmin" class="account-switch">
          <span><strong>平台管理员</strong><small>拥有全部权限；在授权页面无法撤销</small></span>
          <el-switch v-model="draft.platform_admin" :disabled="isSelf" aria-label="平台管理员" />
        </label>
      </div>
      <p v-if="isSelf" class="field-help">不能停用自己的账号或修改自己的管理员身份。</p>
    </el-form>
  </EditorDialog>
</template>

<style scoped>
.account-form-pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); column-gap: 16px; }
.account-switches { display: grid; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); }
.account-switch { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 12px 14px; cursor: pointer; }
.account-switch + .account-switch { border-top: 1px solid var(--hi-border-light); }
.account-switch span { display: grid; gap: 2px; }
.account-switch strong { color: var(--hi-text-1); font-weight: 500; font-size: var(--hi-type-body); }
.account-switch small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
@media (max-width: 559px) {
  .account-form-pair { grid-template-columns: minmax(0, 1fr); }
}
</style>
