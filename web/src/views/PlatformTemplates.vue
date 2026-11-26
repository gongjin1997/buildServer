<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Cpu, Document } from '@element-plus/icons-vue'
import PageHeader from '@/components/PageHeader.vue'
import SectionNav from '@/components/SectionNav.vue'
import ArtifactSourceEditor from '@/components/ArtifactSourceEditor.vue'
import WorkloadTemplateLibrary from '@/components/WorkloadTemplateLibrary.vue'
import { useSession } from '@/stores/session'
import EntityList from './EntityList.vue'

const session = useSession(), route = useRoute(), router = useRouter()
const presets = ref<InstanceType<typeof EntityList>>()
const artifact = ref<InstanceType<typeof ArtifactSourceEditor>>()
const library = ref<InstanceType<typeof WorkloadTemplateLibrary>>()
const sections = computed(() => [
  ...(session.can('config.manage','environment.config') ? [{ key: 'presets', title: '环境预置', icon: Document }] : []),
  ...(session.global('config.manage') ? [{ key: 'workload-templates', title: '工作负载模板', icon: Cpu }, { key: 'artifact-template', title: '应用配置制品模板', icon: Document }] : []),
])
const tab = computed(() => sections.value.find((item) => item.key === route.query.tab)?.key || sections.value[0]?.key || '')
const environmentReturn = computed(() => {
  const { return_environment, project_id, app_id } = route.query
  if (!/^[1-9]\d*$/.test(String(return_environment))) return
  return { path: '/environments/' + return_environment, query: { tab: 'application-resources', panel: 'templates', project_id, app_id } }
})
function select(key: string) {
  if (key === tab.value) return
  const { create, edit, ...query } = route.query
  void router.push({ query: { ...query, tab: key } })
}
function reload() {
  if (tab.value === 'artifact-template') return artifact.value?.reload()
  return tab.value === 'presets' ? presets.value?.reload() : library.value?.reload()
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="配置模板" :refresh="reload" />
    <SectionNav v-if="sections.length > 1" label="模板分类" :items="sections" :selected="tab" @select="select" />
    <RouterLink v-if="environmentReturn" :to="environmentReturn">返回所属环境</RouterLink>
    <EntityList v-if="tab === 'presets'" ref="presets" entity="presets" />
    <ArtifactSourceEditor v-else-if="tab === 'artifact-template'" ref="artifact" />
    <WorkloadTemplateLibrary v-else-if="tab === 'workload-templates'" ref="library" />
  </div>
</template>
