<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { safeNext } from '@/domain/navigation'
const route = useRoute(),
  router = useRouter()
const reason = computed(() => String(route.query.reason || 'missing'))
const hasHistory = computed(() => typeof window !== 'undefined' && window.history.length > 1)
const titles: Record<string,string> = {network:'连接中断',forbidden:'访问受限',disabled:'功能未启用',missing:'页面不存在'}
const descriptions: Record<string, string> = {
  network: '暂时无法连接平台，请检查网络后重试。',
  forbidden: '当前账号没有此页面的访问权限，请联系管理员。',
  disabled: '应用发布功能尚未启用。',
  missing: '请检查访问地址。',
}
</script>
<template>
  <main class="unavailable">
    <section class="hi-card">
      <el-result
        :icon="reason === 'network' ? 'error' : 'warning'"
        :sub-title="descriptions[reason] || descriptions.missing"
        ><template #title><h1>{{titles[reason] || titles.missing}}</h1></template><template #extra
          ><el-button
            v-if="reason === 'network'"
            type="primary"
            @click="router.replace(safeNext(route.query.next, '/'))"
            >重试</el-button
          ><el-button :type="reason === 'network' ? 'default' : 'primary'" @click="router.replace('/')"
            >返回工作台</el-button
          ><el-button v-if="hasHistory" @click="router.back()"
            >返回上一页</el-button
          ><el-button v-if="reason === 'forbidden'" @click="router.replace('/account')"
            >个人账号</el-button
          ></template
        ></el-result
      >
    </section>
  </main>
</template>
<style scoped>
h1{font-size:24px;line-height:1.4;margin:0}
.unavailable {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: 18px;
}
.unavailable section {
  width: min(100%, 450px);
}
.unavailable :deep(.el-result) {
  padding: 22px 10px;
}
</style>
