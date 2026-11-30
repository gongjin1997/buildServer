<script setup lang="ts">
import { useSession } from '@/stores/session'
import type { DeploymentUnit, UnitBindingOption } from '@/api/services'
import UnitBindingsEditor from './UnitBindingsEditor.vue'
import ServiceBindingsTab from './ServiceBindingsTab.vue'
import EnvironmentCertificateReferences from './EnvironmentCertificateReferences.vue'

defineProps<{ id: number; environmentId: number; environmentUnit: boolean; writable: boolean;
  unit?: DeploymentUnit; bindable: UnitBindingOption[]; tabRefresh: number }>()
const emit = defineEmits<{ saved: [unit: DeploymentUnit] }>()
const session = useSession()
</script>

<template>
  <div class="stack">
    <template v-if="environmentUnit">
      <UnitBindingsEditor v-if="unit" :environment-id="environmentId" :unit="unit" :resources="bindable" @saved="emit('saved', $event)" />
      <EnvironmentCertificateReferences v-if="session.can('certificate.view')" :environment-id="environmentId" :unit-id="id"
        :writable="writable" />
    </template>
    <ServiceBindingsTab v-else :key="id" :service-id="id" :environment-id="environmentId || undefined"
      :writable="writable" :can-read-resources="session.can('resource.view')" :refresh-key="tabRefresh" />
  </div>
</template>
