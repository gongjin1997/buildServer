<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Cpu, Document, Coin } from '@element-plus/icons-vue'
import PageHeader from '@/components/PageHeader.vue'
import SectionNav from '@/components/SectionNav.vue'
import ArtifactSourceEditor from '@/components/ArtifactSourceEditor.vue'
import CommonDefaults from '@/components/CommonDefaults.vue'
import WorkloadTemplateLibrary from '@/components/WorkloadTemplateLibrary.vue'
import { useSession } from '@/stores/session'

const session = useSession(), route = useRoute(), router = useRouter()
const artifact = ref<InstanceType<typeof ArtifactSourceEditor>>()
const library = ref<InstanceType<typeof WorkloadTemplateLibrary>>()
const defaults = ref<InstanceType<typeof CommonDefaults>>()
// 公共默认值 are platform-wide, so they live here beside the templates that render them, not in each environment.
const sections = computed(() => session.global('config.manage') ? [
  { key: 'workload-templates', title: '工作负载模板', icon: Cpu }, { key: 'artifact-template', title: '应用配置制品模板', icon: Document },
  { key: 'common-defaults', title: '公共默认值', icon: Coin },
] : [])
const tab = computed(() => sections.value.find((item) => item.key === route.query.tab)?.key || sections.value[0]?.key || '')
const environmentReturn = computed(() => {
  const { return_environment, project_id, app_id } = route.query
  if (!/^[1-9]\d*$/.test(String(return_environment))) return
  return { path: '/environments/' + return_environment, query: { tab: 'units', panel: 'templates', project_id, app_id } }
})
function select(key: string) {
  if (key === tab.value) return
  const { create, edit, ...query } = route.query
  void router.push({ query: { ...query, tab: key } })
}
function reload() {
  return tab.value === 'artifact-template' ? artifact.value?.reload() : tab.value === 'common-defaults' ? defaults.value?.reload() : library.value?.reload()
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="配置模板" :refresh="reload" />
    <SectionNav v-if="sections.length > 1" label="模板分类" :items="sections" :selected="tab" @select="select" />
    <RouterLink v-if="environmentReturn" :to="environmentReturn">返回所属环境</RouterLink>
    <ArtifactSourceEditor v-if="tab === 'artifact-template'" ref="artifact" />
    <CommonDefaults v-else-if="tab === 'common-defaults'" ref="defaults" />
    <WorkloadTemplateLibrary v-else-if="tab === 'workload-templates'" ref="library" />
  </div>
</template>
