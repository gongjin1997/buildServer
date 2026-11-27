<script setup lang="ts">
import { nextTick, reactive, ref, onMounted } from 'vue'
import { Box } from '@element-plus/icons-vue'
import type { FormInstance, FormRules, InputInstance } from 'element-plus'
import { useRoute, useRouter } from 'vue-router'
import { useSession } from '@/stores/session'
import { errorMessage } from '@/domain/format'
import { safeNext } from '@/domain/navigation'
const route = useRoute(),
  router = useRouter(),
  session = useSession()
const form = ref<FormInstance>(),
  usernameInput = ref<InputInstance>(),
  values = reactive({ username: '', password: '' })
const busy = ref(false),
  error = ref('')
const rules: FormRules = {
  username: [{ required: true, whitespace: true, message: '请输入用户名', trigger: 'blur' }],
  password: [{ required: true, message: '请输入密码', trigger: 'blur' }],
}
async function submit() {
  if (busy.value) return
  error.value = ''
  if (!values.username.trim()) {
    error.value = '请输入用户名'
    return
  }
  if (!values.password) {
    error.value = '请输入密码'
    return
  }
  if (!(await form.value?.validate().catch(() => false))) return
  busy.value = true
  try {
    const user = await session.login({ username: values.username.trim(), password: values.password })
    values.password = ''
    const next = safeNext(route.query.next, '/')
    await router.replace(user.must_change_password ? { path: '/account/password', query: { next } } : next)
  } catch (e) {
    error.value = errorMessage(e, '登录失败')
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  session.loadBrand().catch(() => {})
  void nextTick(() => usernameInput.value?.focus())
})
</script>
<template>
  <main class="login-page">
    <section class="hi-card login-card">
      <div class="login-form">
        <div class="login-brand">
          <el-icon class="login-brand-mark" :size="28"><Box /></el-icon>
          <h1>{{session.siteName}}</h1>
        </div>
        <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
        <el-form
          ref="form"
          :model="values"
          :rules="rules"
          label-position="top"
          :disabled="busy"
          @submit.prevent="submit"
        >
          <el-form-item label="用户名" prop="username"
            ><el-input ref="usernameInput" v-model="values.username" autocomplete="username" placeholder="输入用户名"
          /></el-form-item>
          <el-form-item label="密码" prop="password"
            ><el-input
              v-model="values.password"
              type="password"
              placeholder="输入密码"
              show-password
              autocomplete="current-password"
          /></el-form-item>
          <el-button class="w-full" type="primary" native-type="submit" :loading="busy">登录</el-button>
        </el-form>
      </div>
    </section>
  </main>
</template>
<style scoped>
.login-page {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: 24px;
}
.login-card {
  width: min(100%, 420px);
  padding: 32px;
}
.login-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 22px;
}
.login-brand-mark {
  color: var(--el-color-primary);
  flex: none;
}
.login-form h1 {
  margin: 0;
  font-size: 22px;
}
.login-form .el-alert {
  margin-bottom: 16px;
}
</style>
