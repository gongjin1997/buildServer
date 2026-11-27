<script setup lang="ts">
import { nextTick, reactive, ref, onMounted, watch } from 'vue'
import { Box, Cpu, Lock, Operation, Promotion, User, WarningFilled } from '@element-plus/icons-vue'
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
const capabilities = [
  { icon: Cpu, title: '镜像构建', text: '把交付的 JAR 构建成固定摘要的镜像并推送到 SWR' },
  { icon: Promotion, title: '审批发布', text: '按审批策略发布到 CCE / Kubernetes 命名空间' },
  { icon: Operation, title: '环境配置', text: '按 XAC 分层管理每套环境的资源与配置' },
]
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
    <section class="login-shell">
      <aside class="login-aside">
        <div class="login-brand">
          <span class="login-brand-mark" aria-hidden="true"><el-icon :size="22"><Box /></el-icon></span>
          <h1>{{ session.siteName }}</h1>
        </div>
        <div class="login-intro">
          <p class="login-headline">从构建到发布，<br />每一步都可追溯</p>
          <p class="login-lead">面向华为云 Stack 的 ERP 应用镜像构建与发布平台</p>
          <ul class="login-capabilities">
            <li v-for="item in capabilities" :key="item.title">
              <span class="capability-icon" aria-hidden="true"><el-icon><component :is="item.icon" /></el-icon></span>
              <strong>{{ item.title }}</strong>
              <span class="capability-text">{{ item.text }}</span>
            </li>
          </ul>
        </div>
      </aside>
      <div class="login-main">
        <div class="login-panel">
          <header class="login-panel-head">
            <h2>账号登录</h2>
            <p>请使用平台账号登录</p>
          </header>
          <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
          <el-form class="login-form" label-position="top" size="large" :disabled="busy" @submit.prevent="submit">
            <el-form-item label="用户名" :error="fieldErrors.username">
              <el-input ref="usernameInput" v-model="values.username" :prefix-icon="User" autocomplete="username" placeholder="请输入用户名" />
            </el-form-item>
            <el-form-item label="密码" :error="fieldErrors.password">
              <el-input v-model="values.password" type="password" :prefix-icon="Lock" placeholder="请输入密码" show-password
                autocomplete="current-password" @keydown="trackCapsLock" @keyup="trackCapsLock" @blur="capsLock = false" />
              <p v-if="capsLock" class="login-caps" role="status"><el-icon><WarningFilled /></el-icon>大写锁定已开启</p>
            </el-form-item>
            <el-button class="login-submit" type="primary" native-type="submit" :loading="busy">登录</el-button>
          </el-form>
          <p class="login-help">忘记密码请联系平台管理员重置</p>
        </div>
        <p v-if="session.version" class="login-version">版本 {{ session.version }}</p>
      </div>
    </section>
  </main>
</template>
<style scoped>
.login-page {
  position: relative;
  display: grid;
  place-items: center;
  min-height: 100dvh;
  padding: 32px 20px;
  overflow: hidden;
  background:
    radial-gradient(1100px 560px at 8% -12%, rgba(29, 99, 240, 0.13), transparent 62%),
    radial-gradient(900px 520px at 104% 112%, rgba(91, 79, 224, 0.1), transparent 60%),
    var(--hi-bg-page);
}
.login-page::before {
  content: '';
  position: absolute;
  inset: 0;
  background-image: radial-gradient(rgba(29, 99, 240, 0.16) 1px, transparent 1px);
  background-size: 22px 22px;
  mask-image: radial-gradient(ellipse 70% 60% at 50% 45%, #000 20%, transparent 80%);
  pointer-events: none;
}
.login-shell {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1.05fr) minmax(0, 1fr);
  width: min(100%, 960px);
  min-height: 560px;
  overflow: hidden;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: 20px;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04), 0 28px 64px -28px rgba(16, 24, 40, 0.28);
  animation: login-rise 0.5s cubic-bezier(0.2, 0.7, 0.2, 1) both;
}
@keyframes login-rise {
  from { opacity: 0; transform: translateY(12px); }
}

.login-aside {
  position: relative;
  isolation: isolate;
  display: flex;
  flex-direction: column;
  gap: 36px;
  padding: 40px 44px;
  overflow: hidden;
  color: #fff;
  background: linear-gradient(155deg, #2a6df4 0%, #1a4fd0 48%, #15399e 100%);
}
.login-aside::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  background-image:
    linear-gradient(rgba(255, 255, 255, 0.07) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, 0.07) 1px, transparent 1px);
  background-size: 32px 32px;
  mask-image: linear-gradient(180deg, #000, transparent 78%);
}
.login-aside::after {
  content: '';
  position: absolute;
  z-index: -1;
  right: -170px;
  bottom: -190px;
  width: 440px;
  height: 440px;
  border-radius: 50%;
  background: radial-gradient(circle, rgba(132, 176, 255, 0.5), transparent 66%);
}
.login-brand {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}
.login-brand-mark {
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border: 1px solid rgba(255, 255, 255, 0.3);
  border-radius: 11px;
  background: rgba(255, 255, 255, 0.16);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.22);
}
.login-brand h1 {
  margin: 0;
  overflow: hidden;
  font-size: 20px;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: 0.5px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.login-intro {
  margin-block: auto;
}
.login-headline {
  margin: 0 0 14px;
  font-size: 30px;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: 1px;
}
.login-lead {
  margin: 0 0 30px;
  color: rgba(255, 255, 255, 0.88);
  font-size: 14px;
  line-height: 1.7;
}
.login-capabilities {
  display: grid;
  gap: 12px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.login-capabilities li {
  display: grid;
  grid-template-columns: 36px minmax(0, 1fr);
  align-items: center;
  column-gap: 14px;
  padding: 12px 14px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.08);
}
.capability-icon {
  grid-row: span 2;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.16);
  font-size: 18px;
}
.login-capabilities strong {
  font-size: 14px;
  font-weight: 600;
  line-height: 1.5;
}
.capability-text {
  color: rgba(255, 255, 255, 0.88);
  font-size: 12px;
  line-height: 1.6;
}

.login-main {
  display: flex;
  flex-direction: column;
  padding: 48px 56px 24px;
}
.login-panel {
  width: 100%;
  max-width: 360px;
  margin: auto;
}
.login-panel-head h2 {
  margin: 0 0 6px;
  color: var(--hi-text-1);
  font-size: 22px;
  font-weight: 600;
  line-height: 1.4;
}
.login-panel-head p {
  margin: 0 0 28px;
  color: var(--hi-text-3);
  font-size: 14px;
}
.login-panel > .el-alert {
  margin-bottom: 20px;
}
.login-form :deep(.el-form-item) {
  margin-bottom: 22px;
}
.login-form :deep(.el-form-item__label) {
  color: var(--hi-text-1);
  font-weight: 500;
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
.login-form :deep(.el-form-item.is-error .el-input .el-input__wrapper.is-focus) {
  box-shadow: 0 0 0 1px var(--el-color-danger) inset, 0 0 0 3px rgba(217, 48, 38, 0.12);
}
.login-form :deep(.el-input__prefix) {
  color: var(--hi-text-3);
  transition: color 0.15s;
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
  margin-top: 6px;
  border-radius: 8px;
  font-size: 15px;
  box-shadow: 0 8px 18px -8px rgba(29, 99, 240, 0.6);
}
.login-form .el-button.login-submit.is-disabled {
  box-shadow: none;
}
.login-submit :deep(> span) {
  letter-spacing: 4px;
  text-indent: 4px;
}
.login-help {
  margin: 18px 0 0;
  color: var(--hi-text-3);
  font-size: 12px;
  text-align: center;
}
.login-version {
  margin: 28px 0 0;
  color: var(--hi-text-3);
  font-size: 12px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

@media (min-width: 860px) and (max-height: 660px) {
  .login-shell { min-height: 0; }
  .login-aside { gap: 24px; padding-block: 28px; }
  .login-lead { margin-bottom: 18px; }
  .capability-text { display: none; }
  .login-capabilities li { padding-block: 8px; }
  .capability-icon { grid-row: auto; width: 30px; height: 30px; font-size: 16px; }
  .login-main { padding-block: 32px 18px; }
}
@media (max-width: 859px) {
  .login-shell {
    grid-template-columns: minmax(0, 1fr);
    width: min(100%, 440px);
    min-height: 0;
    border-radius: 18px;
  }
  .login-aside { padding: 22px 28px; }
  .login-aside::after { right: -110px; bottom: -150px; width: 260px; height: 260px; }
  .login-intro { display: none; }
  .login-brand-mark { width: 36px; height: 36px; border-radius: 10px; }
  .login-brand h1 { font-size: 18px; }
  .login-main { padding: 30px 28px 20px; }
  .login-panel-head p { margin-bottom: 22px; }
  .login-version { margin-top: 22px; }
}
@media (max-width: 479px) {
  .login-page { padding: 16px 12px; }
  .login-aside { padding: 18px 20px; }
  .login-main { padding: 26px 20px 18px; }
  .login-form :deep(.el-input__wrapper) { min-height: 44px; }
}
@media (prefers-reduced-motion: reduce) {
  .login-shell { animation: none; }
}
</style>
