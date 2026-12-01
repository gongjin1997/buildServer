<script setup lang="ts">
import { computed } from 'vue'
import type { NamedRecord } from '@/api/models'
import type { EntityDraft, Field } from '@/domain/forms'
import { editorSections } from '@/domain/editor'
import Fields from './Fields.vue'
import FormSection from './FormSection.vue'
import { useSession } from '@/stores/session'
import ProjectRegistryGrants from './ProjectRegistryGrants.vue'
const session = useSession()

const props = defineProps<{ entity: string; fields: Field[]; registryOptions: NamedRecord[]; disabled?: boolean }>()
const draft = defineModel<EntityDraft>({ required: true })
const sections = computed(() => editorSections(props.entity, props.fields))
</script>

<template>
  <div class="stack">
    <FormSection v-for="section in sections" :key="section.title" :title="section.title" :description="section.description">
      <Fields v-model="draft" :fields="section.fields" :disabled="disabled" />
    </FormSection>
    <ProjectRegistryGrants v-if="session.platformAdmin && entity === 'projects'" :model-value="draft.registry_orgs || []" @update:model-value="draft = { ...draft, registry_orgs: $event }" :options="registryOptions" :disabled="disabled" />
  </div>
</template>
