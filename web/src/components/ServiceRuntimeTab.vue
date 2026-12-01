<script setup lang="ts">
import type { useServiceRuntime } from '@/composables/useServiceRuntime'
import ServiceRuntime from './ServiceRuntime.vue'
import ServiceLiveConfig from './ServiceLiveConfig.vue'
import ServiceLiveDrift from './ServiceLiveDrift.vue'

import { useSession } from '@/stores/session'
const session = useSession()

defineProps<{ id: number; state: ReturnType<typeof useServiceRuntime> }>()
const sub = defineModel<string>('sub', { required: true })
</script>

<template>
  <div class="stack">
    <nav v-if="session.platformAdmin" class="section-menu is-pill" aria-label="运行与线上视图">
      <button type="button" :aria-current="sub === 'status' ? 'true' : undefined" @click="sub = 'status'">运行状态</button>
      <button type="button" :aria-current="sub === 'live' ? 'true' : undefined" @click="sub = 'live'">线上配置</button>
      <button type="button" :aria-current="sub === 'drift' ? 'true' : undefined" @click="sub = 'drift'">配置漂移</button>
    </nav>
    <ServiceRuntime v-if="sub === 'status'" :runtime="state.runtime.value" :loading="state.loading.value" :error="state.error.value" :error-code="state.code.value"
      :updated="state.updated.value" v-model:auto-refresh="state.autoRefresh.value" @refresh="state.refresh" />
    <ServiceLiveConfig v-else-if="session.platformAdmin && sub === 'live'" :service-id="id" />
    <ServiceLiveDrift v-else-if="session.platformAdmin" :service-id="id" />
  </div>
</template>
