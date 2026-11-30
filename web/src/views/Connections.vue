<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Coin, Connection } from '@element-plus/icons-vue'
import PageHeader from '@/components/PageHeader.vue'
import SectionNav from '@/components/SectionNav.vue'
import InfrastructureConnections from '@/components/InfrastructureConnections.vue'
import { useSession } from '@/stores/session'

const route = useRoute(), router = useRouter(), session = useSession()
const list = ref<InstanceType<typeof InfrastructureConnections>>()
const sections = computed(() => [
  ...(session.global('settings.manage') ? [{ key: 'registry' as const, title: '镜像仓库', icon: Coin }] : []),
  ...(session.global('cluster.manage') ? [{ key: 'clusters' as const, title: '集群连接', icon: Connection }] : []),
])
const selected = computed(() => sections.value.find(({ key }) => key === route.query.tab) || sections.value[0])
const environmentReturn = computed(() => {
  const { return_environment, return_panel, project_id, app_id } = route.query
  if (!/^[1-9]\d*$/.test(String(return_environment))) return
  return { path: '/environments/' + return_environment, query: { tab: 'infra', panel: return_panel==='slots' ? 'baseline' : return_panel==='catalog' ? 'resources' : 'namespaces', focus_slot: return_panel === 'slots' ? route.query.focus_slot : undefined, project_id, app_id } }
})
function select(key: 'registry' | 'clusters') {
  if (key === selected.value?.key) return
  const { create, edit, q, page, size, status, tier, ...query } = route.query
  void router.push({ query: { ...query, tab: key } })
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="基础设施" :refresh="() => list?.reload()" />
    <SectionNav v-if="selected && sections.length > 1" label="连接分类" :items="sections" :selected="selected.key" @select="select" />
    <RouterLink v-if="environmentReturn" :to="environmentReturn">{{ environmentReturn.query.panel==='baseline'?'返回环境资源清单':environmentReturn.query.panel==='resources'?'返回资源台账':'返回环境命名空间' }}</RouterLink>
    <InfrastructureConnections v-if="selected" :key="selected.key" ref="list" :kind="selected.key" />
  </div>
</template>
