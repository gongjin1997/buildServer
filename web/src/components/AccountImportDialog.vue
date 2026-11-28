<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, useTemplateRef } from 'vue'
import { Download, Upload } from '@element-plus/icons-vue'
import { onBeforeRouteLeave, useRouter } from 'vue-router'
import { api, ApiError } from '@/api/http'
import type { AccountImportPreview, AccountImportResult, AccountPasswordStatus, ConfigWorkbook, ImportedAccount } from '@/api/generated'
import { downloadFile } from '@/domain/download'
import { useSession } from '@/stores/session'
import EditorDialog from './EditorDialog.vue'
import ListPager from './ListPager.vue'

const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ imported: [] }>()
const router = useRouter()
const session = useSession()
const base = '/api/users/import'
const workbookType = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
const maxFileBytes = 10 * 1024 * 1024
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')
const file = shallowRef<File>()
const preview = shallowRef<AccountImportPreview>()
const result = shallowRef<AccountImportResult>()
const passwordStatus = shallowRef<AccountPasswordStatus>()
const error = ref('')
const submitting = ref(false)
const downloading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const requests = new AbortController()
onScopeDispose(() => requests.abort())
onBeforeRouteLeave(() => !submitting.value)

const passwordMessage = computed(() => {
  if (!passwordStatus.value || passwordStatus.value.initial_password_usable) return ''
  return passwordStatus.value.initial_password_set ? '默认初始密码不可用。' : '尚未设置默认初始密码。'
})
const problemCount = computed(() => preview.value?.rows.filter((row) => row.errors.length).length || 0)
const canApply = computed(() => !!preview.value?.can_apply && !!preview.value.token)
const enabledAccounts = computed(() => result.value?.accounts.filter((account) => account.enabled) || [])
const canContinue = computed(() => !!enabledAccounts.value.length)
const confirmText = computed(() => {
  if (result.value) return '前往授权'
  if (canApply.value) return '确认导入'
  return preview.value ? '重新预检' : '预检工作簿'
})
const pageStart = computed(() => (page.value - 1) * pageSize.value)
const previewRows = computed(() => preview.value?.rows.slice(pageStart.value, pageStart.value + pageSize.value) || [])
const resultRows = computed(() => result.value?.accounts.slice(pageStart.value, pageStart.value + pageSize.value) || [])

onMounted(async () => {
  try {
    const status = await api.get<AccountPasswordStatus>('/api/users/initial-password', {}, requests.signal)
    if (!preview.value) passwordStatus.value = status
  } catch {
    // The preflight request also supplies the current status.
  }
})
function chooseFile(event: Event) {
  const input = event.target as HTMLInputElement
  const selected = input.files?.[0]
  input.value = ''
  if (!selected) return
  preview.value = undefined
  file.value = undefined
  error.value = ''
  page.value = 1
  if (!/\.xlsx$/i.test(selected.name) || !selected.size || selected.size > maxFileBytes) {
    error.value = '请选择非空的 .xlsx 文件，大小最多为 10 MiB。'
    return
  }
  file.value = selected
}
async function downloadTemplate() {
  if (downloading.value) return
  downloading.value = true
  error.value = ''
  try {
    const data = await api.get<ConfigWorkbook>(base + '/template', {}, requests.signal)
    if (!requests.signal.aborted) downloadFile(data, workbookType)
  } catch (reason) {
    if (!requests.signal.aborted) error.value = reason instanceof Error ? reason.message : '模板下载失败'
  } finally {
    downloading.value = false
  }
}
function grantLocation(account: ImportedAccount) {
  return { path: '/bindings', query: { user_id: String(account.id), user_name: account.display_name || account.username } }
}
async function submit() {
  if (result.value) {
    // The grant page opens its form with the imported accounts selected (one grant request takes up to 100).
    await router.push({ path: '/bindings', query: { grant: enabledAccounts.value.slice(0, 100).map(account => account.id).join(',') } })
    return
  }
  if (!file.value || submitting.value) return
  const token = canApply.value ? preview.value?.token : undefined
  const body = new FormData()
  body.append('file', file.value)
  if (token) body.append('token', token)
  submitting.value = true
  error.value = ''
  try {
    if (token) {
      const saved = await api.postForm<AccountImportResult>(base + '/apply', body, {}, requests.signal)
      if (requests.signal.aborted) return
      result.value = saved
      emit('imported')
    } else {
      const checked = await api.postForm<AccountImportPreview>(base + '/preview', body, {}, requests.signal)
      if (requests.signal.aborted) return
      passwordStatus.value = checked.default_password
      preview.value = checked
    }
    page.value = 1
  } catch (reason) {
    if (requests.signal.aborted) return
    if (token && reason instanceof ApiError && reason.status === 409) preview.value = undefined
    error.value = reason instanceof Error ? reason.message : '账号导入失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" title="批量导入账号" :size="preview || result ? 'large' : 'medium'"
    :busy="submitting" :error="error" :confirm-text="confirmText" :cancel-text="result ? '关闭' : undefined"
    :can-save="!result || canContinue" :confirm-disabled="!result && !file" @save="submit">
    <div class="stack">
      <template v-if="result">
        <el-alert :title="'已创建 ' + result.created + ' 个账号'" :closable="false" type="success" show-icon>
          {{ canContinue ? '点击「前往授权」可一次为启用的账号分配角色与授权范围。' : '启用账号后可配置授权。' }}
        </el-alert>
        <ul class="import-accounts" aria-label="已导入账号">
          <li v-for="account in resultRows" :key="account.id" class="import-account">
            <div class="import-account-line">
              <strong>{{ account.username }}</strong>
              <span v-if="account.display_name" class="muted">{{ account.display_name }}</span>
              <el-tag :type="account.enabled ? 'success' : 'info'" size="small">{{ account.enabled ? '启用' : '停用' }}</el-tag>
              <RouterLink v-if="account.enabled && enabledAccounts.length > 1" class="import-grant" :to="grantLocation(account)">查看授权</RouterLink>
            </div>
          </li>
        </ul>
        <ListPager v-if="result.accounts.length > 20" v-model:page="page" v-model:size="pageSize" :total="result.accounts.length" />
      </template>
      <template v-else>
        <p class="import-hint">填写用户名、显示名称、邮箱和启用状态。账号使用确认导入时的默认初始密码，首次登录须改密。</p>
        <el-alert v-if="passwordMessage" :title="passwordMessage" :closable="false" type="warning" show-icon>
          <RouterLink v-if="session.global('settings.manage')" :to="{ path: '/settings', query: { tab: 'security' } }">前往安全策略</RouterLink>
          <span v-else>请联系管理员配置默认初始密码。</span>
        </el-alert>
        <div class="import-file">
          <input ref="fileInput" type="file" :accept="'.xlsx,' + workbookType" hidden aria-label="账号导入工作簿"
            :disabled="submitting" @change="chooseFile" />
          <el-button :icon="Upload" :disabled="submitting" @click="fileInput?.click()">{{ file ? '更换工作簿' : '选择工作簿' }}</el-button>
          <el-button :icon="Download" :disabled="submitting" :loading="downloading" @click="downloadTemplate">下载模板</el-button>
        </div>
        <p class="import-hint muted" :aria-live="file ? 'polite' : undefined">{{ file?.name || '支持 .xlsx，最大 10 MiB。' }}</p>
        <template v-if="preview">
          <el-alert v-if="problemCount" :title="'有 ' + problemCount + ' 行需要修正'" type="error" :closable="false" show-icon>
            修正工作簿后重新选择文件并预检。
          </el-alert>
          <el-alert v-else :title="'通过预检 ' + preview.rows.length + ' 行'" type="success" :closable="false" show-icon />
          <ul class="import-accounts" aria-label="预检明细">
            <li v-for="row in previewRows" :key="row.row" class="import-account">
              <div class="import-account-line">
                <strong>{{ row.username || '用户名未填写' }}</strong>
                <span v-if="row.display_name" class="muted">{{ row.display_name }}</span>
                <el-tag v-if="!row.errors.length" :type="row.enabled ? 'success' : 'info'" size="small">{{ row.enabled ? '启用' : '停用' }}</el-tag>
                <small class="import-grant muted">第 {{ row.row }} 行</small>
              </div>
              <span v-if="row.email" class="muted">{{ row.email }}</span>
              <p v-if="row.errors.length" class="import-row-error">{{ row.errors.join('。') }}</p>
            </li>
          </ul>
          <ListPager v-if="preview.rows.length > 20" v-model:page="page" v-model:size="pageSize" :total="preview.rows.length" />
        </template>
      </template>
    </div>
    <template v-if="result && session.global('audit.view')" #footer-leading>
      <RouterLink :to="{ path: '/audit', query: { object_type: 'account_import', object_id: String(result.import_id) } }">查看导入审计</RouterLink>
    </template>
  </EditorDialog>
</template>

<style scoped>
.import-hint, .import-accounts, .import-row-error { margin: 0; overflow-wrap: anywhere; }
.import-file, .import-account-line { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.import-file :deep(.el-button) { margin: 0; }
.import-accounts { list-style: none; padding: 0; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius); }
.import-account { display: grid; gap: 4px; padding: 9px 12px; }
.import-account + .import-account { border-top: 1px solid var(--hi-border-light); }
.import-grant { margin-inline-start: auto; }
.import-row-error { color: var(--el-color-danger); }
</style>
