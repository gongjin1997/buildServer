<script setup lang="ts">
import { computed } from 'vue'
import type { Row } from '@/api/types'
import type { Field } from '@/domain/forms'
import { editorSections } from '@/domain/editor'
import Fields from './Fields.vue'
import FormSection from './FormSection.vue'
import ProjectRegistryGrants from './ProjectRegistryGrants.vue'

const props = defineProps<{ entity: string; fields: Field[]; registryOptions: Row[]; disabled?: boolean }>()
const draft = defineModel<Row>({ required: true })
const sections = computed(() => editorSections(props.entity, props.fields))
</script>

<template>
  <div class="stack">
    <FormSection v-for="section in sections" :key="section.title" :title="section.title" :description="section.description">
      <Fields v-model="draft" :fields="section.fields" :disabled="disabled" />
    </FormSection>
    <ProjectRegistryGrants v-if="entity === 'projects'" v-model="draft.registry_orgs" :options="registryOptions" :disabled="disabled" />
  </div>
</template>
