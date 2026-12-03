<script setup lang="ts">
import { nextTick, reactive, ref, onMounted, watch } from 'vue'
import { Box, Lock, User, WarningFilled } from '@element-plus/icons-vue'
import type { InputInstance } from 'element-plus'
import { useRoute, useRouter } from 'vue-router'
import { useSession } from '@/stores/session'
import { errorMessage } from '@/domain/format'
import { safeNext } from '@/domain/navigation'
const route = useRoute(), router = useRouter(), session = useSession()
const usernameInput = ref<InputInstance>(), values = reactive({ username: '', password: '' })
const busy = ref(false), error = ref(''), capsLock = ref(false)
// Checked by hand and shown through the form item `error` prop: the two required checks need no
// async validator, and both messages appear together on submit.
const fieldErrors = reactive({ username: '', password: '' })
watch(() => values.username, () => { fieldErrors.username = '' })
watch(() => values.password, () => { fieldErrors.password = '' })
function trackCapsLock(event: Event) {
  capsLock.value = (event as KeyboardEvent).getModifierState?.('CapsLock') ?? false
}
async function submit() {
  if (busy.value) return
  error.value = ''
  fieldErrors.username = values.username.trim() ? '' : '请输入用户名'
  fieldErrors.password = values.password ? '' : '请输入密码'
  if (fieldErrors.username || fieldErrors.password) return
  busy.value = true
  try {
    const user = await session.login({ username: values.username.trim(), password: values.password })
    values.password = ''
    const next = safeNext(route.query.next, '/')
    await router.replace(user.must_change_password ? { path: '/account/password', query: { next } } : next)
  } catch (e) { error.value = errorMessage(e, '登录失败') } finally { busy.value = false }
}
onMounted(() => { session.loadBrand().catch(() => {}); void nextTick(() => usernameInput.value?.focus()) })
</script>
<template>
  <main class="login-page">
    <section class="login-card" aria-labelledby="login-title">
      <header class="login-brand">
        <span class="login-brand-mark" aria-hidden="true"><el-icon :size="24"><Box /></el-icon></span>
        <h1 id="login-title">{{ session.siteName }}</h1>
      </header>
      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
      <el-form class="login-form" size="large" :disabled="busy" @submit.prevent="submit">
        <el-form-item :error="fieldErrors.username">
          <el-input ref="usernameInput" v-model="values.username" :prefix-icon="User" autocomplete="username" placeholder="用户名" aria-label="用户名" />
        </el-form-item>
        <el-form-item :error="fieldErrors.password">
          <el-input v-model="values.password" type="password" :prefix-icon="Lock" placeholder="密码" aria-label="密码" show-password
            autocomplete="current-password" @keydown="trackCapsLock" @keyup="trackCapsLock" @blur="capsLock = false" />
          <p v-if="capsLock" class="login-caps" role="status"><el-icon><WarningFilled /></el-icon>大写锁定已开启</p>
        </el-form-item>
        <el-button class="login-submit" type="primary" native-type="submit" :loading="busy">登录</el-button>
      </el-form>
    </section>
  </main>
</template>
<style scoped>
.login-page {
  display: grid;
  place-items: center;
  min-height: 100dvh;
  padding: 32px 16px;
  background:
    radial-gradient(900px 520px at 50% -10%, rgba(29, 99, 240, 0.12), transparent 65%),
    var(--hi-bg-page);
}
.login-card {
  width: min(100%, 380px);
  padding: 40px 36px 36px;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: 16px;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04), 0 24px 56px -28px rgba(16, 24, 40, 0.24);
  animation: login-rise 0.4s cubic-bezier(0.2, 0.7, 0.2, 1) both;
}
@keyframes login-rise {
  from { opacity: 0; transform: translateY(10px); }
}
.login-brand {
  display: grid;
  justify-items: center;
  gap: 14px;
  margin-bottom: 30px;
  text-align: center;
}
.login-brand-mark {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 13px;
  color: #fff;
  background: linear-gradient(155deg, #2a6df4, #1a4fd0);
  box-shadow: 0 10px 22px -10px rgba(29, 99, 240, 0.7);
}
.login-brand h1 {
  margin: 0;
  color: var(--hi-text-1);
  font-size: 20px;
  font-weight: 600;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.login-card > .el-alert {
  margin-bottom: 18px;
}
.login-form :deep(.el-form-item) {
  margin-bottom: 20px;
}
.login-form :deep(.el-input__wrapper) {
  background-color: var(--hi-bg-soft);
  box-shadow: 0 0 0 1px var(--hi-border) inset;
}
.login-form :deep(.el-input__wrapper:hover) {
  box-shadow: 0 0 0 1px var(--el-border-color-hover) inset;
}
.login-form :deep(.el-input .el-input__wrapper.is-focus) {
  background-color: var(--hi-bg-card);
  box-shadow: 0 0 0 1px var(--el-color-primary) inset, var(--hi-focus-ring);
}
.login-form :deep(.el-form-item.is-error .el-input .el-input__wrapper) {
  background-color: var(--hi-bg-card);
  box-shadow: 0 0 0 1px var(--el-color-danger) inset;
}
.login-form :deep(.el-input__prefix) {
  color: var(--hi-text-3);
}
.login-form :deep(.el-input__wrapper.is-focus .el-input__prefix) {
  color: var(--el-color-primary);
}
/* Keep browser autofill from painting its own background inside the soft field. */
.login-form :deep(input:-webkit-autofill) {
  -webkit-text-fill-color: var(--hi-text-1);
  transition: background-color 600000s 0s;
}
.login-caps {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  margin: 6px 0 0;
  color: var(--hi-warning-text);
  font-size: 12px;
  line-height: 1.5;
}
.login-form .el-button.login-submit {
  width: 100%;
  height: 44px;
  margin-top: 4px;
  border-radius: 8px;
  font-size: 15px;
}
.login-submit :deep(> span) {
  letter-spacing: 4px;
  text-indent: 4px;
}
@media (max-width: 479px) {
  .login-card { padding: 32px 22px 28px; border-radius: 14px; }
}
@media (prefers-reduced-motion: reduce) {
  .login-card { animation: none; }
}
</style>
