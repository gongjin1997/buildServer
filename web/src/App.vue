<script setup lang="ts">
import { watchEffect } from 'vue'
import { useRoute } from 'vue-router'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import { useSession } from '@/stores/session'

const route = useRoute()
const session = useSession()
watchEffect(() => {
  const title = route.name === 'service-onboarding'
    ? (route.params.method === 'import' ? '纳管已有工作负载' : '新增部署单元')
    : route.meta.title
  document.title = `${title || 'SWR'} · ${session.siteName}`
})
</script>
<template><el-config-provider :locale="zhCn"><router-view /></el-config-provider></template>
