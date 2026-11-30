<script setup lang="ts">
import { useRouter } from 'vue-router'
import { useSession } from '@/stores/session'
import EnvironmentSystemConfig from './EnvironmentSystemConfig.vue'
import EffectiveConfig from './EffectiveConfig.vue'
import ServiceConfigArtifact from './ServiceConfigArtifact.vue'

defineProps<{ id: number; environmentId: number; environmentUnit: boolean; writable: boolean }>()
const sub = defineModel<string>('sub', { required: true })
const emit = defineEmits<{ saved: []; settings: [] }>()
const session = useSession()
const router = useRouter()
</script>

<template>
  <div class="stack">
    <nav class="section-menu is-pill" aria-label="配置视图">
      <template v-if="environmentUnit">
        <button type="button" :aria-current="sub === 'values' ? 'true' : undefined" @click="sub = 'values'">本单元配置</button>
        <button type="button" :aria-current="sub === 'sensitive' ? 'true' : undefined" @click="sub = 'sensitive'">敏感配置</button>
      </template>
      <button type="button" :aria-current="sub === 'effective' ? 'true' : undefined" @click="sub = 'effective'">生效结果</button>
      <button type="button" :aria-current="sub === 'artifact' ? 'true' : undefined" @click="sub = 'artifact'">配置制品</button>
    </nav>
    <template v-if="sub === 'values' || sub === 'sensitive'">
      <p class="muted section-hint">本单元的覆盖值优先于环境基础值，环境锁定的管控项不可覆盖。同一键在环境内的取值可在
        <RouterLink :to="{ path: '/environments/' + environmentId, query: { tab: 'config', panel: 'global' } }">环境配置</RouterLink> 中查看。</p>
      <EnvironmentSystemConfig :key="sub + '/' + id" :environment-id="environmentId" :view="sub === 'values' ? 'unit' : 'sensitive'" :fixed-unit="id" />
    </template>
    <template v-else-if="sub === 'effective'">
      <div class="table-actions">
        <el-button v-if="!environmentUnit && writable" @click="emit('settings')">维护服务配置</el-button>
        <el-button v-if="environmentUnit && session.can('environment.config', 'namespace.view')"
          @click="router.push({ path: '/environments/' + environmentId, query: { tab: 'config', panel: 'global' } })">查看环境配置</el-button>
      </div>
      <EffectiveConfig :endpoint="`/api/services/${id}/effective-config`" />
    </template>
    <ServiceConfigArtifact v-else :service-id="id" @saved="emit('saved')" />
  </div>
</template>

<style scoped>
.section-hint { margin: 0; font-size: 12px; }
</style>
