<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import type { LegacyFields } from '@/api/legacy'
import { useSession } from '@/stores/session'
import EnvironmentRequirements from './EnvironmentRequirements.vue'

const props = defineProps<{ environmentId: number; items: LegacyFields[]; onlyKey?: string }>()
const selections = defineModel<LegacyFields>('selections', { required: true })
const organization = defineModel<string>('organization', { required: true })
const route = useRoute()
const session = useSession()
const showRegistry = computed(() => !props.onlyKey || props.onlyKey === 'swr')
const registryMissing = computed(() => !props.items.find(row => row.key === 'swr')?.options?.length)
</script>

<template>
  <EnvironmentRequirements :items="items" v-model:selections="selections" :only-key="onlyKey" editable />
  <RouterLink v-if="(!onlyKey || onlyKey === 'namespace') && session.can('environment.config', 'namespace.view', 'project.manage')"
    :to="{ query: { ...route.query, tab: 'infra', panel: 'namespaces', focus_slot: undefined } }">管理环境关联的命名空间</RouterLink>
  <el-form-item v-if="showRegistry && selections.swr" label="目标镜像组织">
    <el-input v-model="organization" aria-label="目标镜像组织" placeholder="留空沿用构建产物的组织" />
  </el-form-item>
  <RouterLink v-if="showRegistry && session.global('settings.manage') && registryMissing"
    :to="{ path: '/connections', query: { tab: 'registry', return_environment: environmentId, return_panel: 'slots', focus_slot: 'swr', project_id: route.query.project_id, app_id: route.query.app_id } }">配置镜像仓库</RouterLink>
</template>
