<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { CopyDocument, WarningFilled } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { AccountPasswordResetResult, AccountPasswordStatus } from '@/api/generated'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{ account: { id: number; username: string; display_name?: string } }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ reset: [] }>()
const session = useSession()
const mode = ref<'generate' | 'default' | 'manual'>('generate')
const password = ref('')
const status = ref<AccountPasswordStatus>()
const generated = ref('')
const busy = ref(false)
const error = ref('')
const name = computed(() => props.account.display_name ? `${props.account.display_name}（${props.account.username}）` : props.account.username)
const minimum = computed(() => status.value?.password_min_length ?? 10)
const manualError = computed(() => {
  if (mode.value !== 'manual' || !password.value) return ''
  if (password.value.length < minimum.value || password.value.length > 128) return `长度须为 ${minimum.value}–128 位`
  return /\p{L}/u.test(password.value) && /\p{N}/u.test(password.value) ? '' : '须同时包含字母和数字'
})
const canSubmit = computed(() => mode.value !== 'manual' || (!!password.value && !manualError.value))

onMounted(async () => {
  try {
    status.value = await api.get<AccountPasswordStatus>('/api/users/initial-password')
  } catch {
    // The reset still works with a generated or entered password.
  }
})
async function submit() {
  if (generated.value) {
    open.value = false
    return
  }
  if (busy.value || !canSubmit.value) return
  busy.value = true
  error.value = ''
  try {
    const body = mode.value === 'manual' ? { mode: mode.value, password: password.value } : { mode: mode.value }
    const result = await api.post<AccountPasswordResetResult>(`/api/users/${props.account.id}/reset-password`, body)
    password.value = ''
    emit('reset')
    if (result.password) generated.value = result.password
    else {
      ElMessage.success('密码已重置，该账号下次登录须修改密码')
      open.value = false
    }
  } catch (reason) {
    error.value = errorMessage(reason, '重置密码失败')
  } finally {
    busy.value = false
  }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(generated.value)
    ElMessage.success('已复制新密码')
  } catch {
    ElMessage.warning('无法访问剪贴板，请手动选择密码复制')
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" size="small" :title="generated ? '密码已重置' : '重置密码'" :busy="busy" :error="error"
    :confirm-text="generated ? '我已记下' : '重置密码'" :cancel-text="generated ? '关闭' : undefined" :confirm-disabled="!canSubmit" @save="submit">
    <div v-if="generated" class="reset-result">
      <p>已为 <strong>{{ name }}</strong> 生成新密码：</p>
      <div class="reset-secret">
        <code aria-label="新密码">{{ generated }}</code>
        <el-button :icon="CopyDocument" @click="copy">复制</el-button>
      </div>
      <p class="reset-warning"><el-icon><WarningFilled /></el-icon>密码只显示这一次，请通过安全渠道交给账号本人。对方首次登录后须修改密码。</p>
    </div>
    <div v-else class="reset-form">
      <p class="reset-target">为 <strong>{{ name }}</strong> 设置新密码。重置后该账号的所有登录会话与 API 令牌立即失效，下次登录须修改密码。</p>
      <el-radio-group v-model="mode" class="reset-modes" :disabled="busy" aria-label="重置方式">
        <el-radio value="generate">
          <span class="reset-mode-title">随机生成</span><span class="reset-mode-help">生成至少 {{ Math.max(16, minimum) }} 位的随机密码，仅显示一次</span>
        </el-radio>
        <el-radio value="default" :disabled="!status?.initial_password_usable">
          <span class="reset-mode-title">使用默认初始密码</span>
          <span class="reset-mode-help">{{ status?.initial_password_usable ? '使用参数设置中的默认初始密码' : '默认初始密码尚未设置或不可用' }}</span>
        </el-radio>
        <el-radio value="manual">
          <span class="reset-mode-title">指定密码</span><span class="reset-mode-help">至少 {{ minimum }} 位，同时包含字母和数字</span>
        </el-radio>
      </el-radio-group>
      <div v-if="mode === 'manual'" class="reset-manual">
        <el-input v-model="password" type="password" show-password autocomplete="new-password" aria-label="新密码" placeholder="输入新密码" />
        <p v-if="manualError" class="reset-error" role="alert">{{ manualError }}</p>
      </div>
      <RouterLink v-if="!status?.initial_password_usable && session.global('settings.manage')" class="reset-link"
        :to="{ path: '/settings', query: { tab: 'security' } }">前往参数设置配置默认初始密码</RouterLink>
    </div>
  </EditorDialog>
</template>

<style scoped>
.reset-form, .reset-result { display: grid; gap: 14px; }
.reset-form p, .reset-result p { margin: 0; color: var(--hi-text-2); line-height: 1.7; }
.reset-target strong, .reset-result strong { color: var(--hi-text-1); }
.reset-modes { display: grid; gap: 8px; }
.reset-modes :deep(.el-radio) {
  height: auto; margin: 0; padding: 10px 12px; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm);
  align-items: flex-start; white-space: normal;
}
.reset-modes :deep(.el-radio.is-checked) { border-color: var(--el-color-primary-light-5); background: var(--el-color-primary-light-9); }
.reset-modes :deep(.el-radio__input) { margin-top: 3px; }
.reset-modes :deep(.el-radio__label) { display: grid; gap: 2px; }
.reset-mode-title { color: var(--hi-text-1); font-weight: 500; }
.reset-mode-help { color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; }
.reset-error { color: var(--el-color-danger) !important; font-size: var(--hi-type-caption); margin-top: 6px !important; }
.reset-secret {
  display: flex; align-items: center; gap: 10px; padding: 12px 14px; border: 1px dashed var(--el-color-primary-light-5);
  border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft);
}
.reset-secret code { flex: 1; min-width: 0; color: var(--hi-text-1); font-size: 16px; letter-spacing: .5px; overflow-wrap: anywhere; user-select: all; }
.reset-warning { display: flex; gap: 6px; color: var(--hi-warning-text) !important; font-size: var(--hi-type-label); }
.reset-warning .el-icon { flex: none; margin-top: 4px; }
.reset-link { justify-self: start; font-size: var(--hi-type-label); }
</style>
