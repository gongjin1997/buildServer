<script setup lang="ts">
import type { RecordContext } from "@/api/models";
import { useSession } from "@/stores/session";
defineProps<{ record: RecordContext; environmentContext?: boolean; serviceName?: string }>();
const session = useSession();
</script>
<template>
  <div class="context-trail" aria-label="业务归属">
    <span v-if="record.project_id"
      >项目
      <RouterLink
        v-if="session.scoped('project', record.project_id, 'project.view')"
        :to="`/projects/${record.project_id}`"
        >{{ record.project_name || `#${record.project_id}` }}</RouterLink
      ><b v-else>{{ record.project_name || `#${record.project_id}` }}</b></span
    ><span v-if="record.app_id"
      >应用
      <RouterLink
        v-if="session.scoped('project', record.project_id ?? 0, 'app.view')"
        :to="`/apps/${record.app_id}`"
        >{{ record.app_name || `#${record.app_id}` }}{{ record.app_display_name ? `（${record.app_display_name}）` : '' }}</RouterLink
      ><b v-else>{{ record.app_name || `#${record.app_id}` }}{{ record.app_display_name ? `（${record.app_display_name}）` : '' }}</b></span
    ><span v-if="serviceName || record.service_name">服务 <b>{{ serviceName || record.service_name }}</b></span
    ><span v-if="record.environment_id"
      >环境
      <RouterLink
        v-if="session.can('namespace.view', 'environment.config', 'config.manage', 'resource.view', 'service.config', 'certificate.view', 'project.view', 'app.view')"
        :to="`/environments/${record.environment_id}`"
        >{{
          record.environment_name || `#${record.environment_id}`
        }}</RouterLink
      ><b v-else>{{
        record.environment_name || `#${record.environment_id}`
      }}</b></span
    ><span v-if="record.namespace_id"
      >命名空间
      <RouterLink
        v-if="
          session.scoped('namespace', record.namespace_id, 'namespace.view')
        "
        :to="(environmentContext && record.environment_id != null ? '/environments/'+record.environment_id : '')+'/namespaces/'+record.namespace_id"
        >{{ record.namespace_name || `#${record.namespace_id}` }}</RouterLink
      ><b v-else>{{
        record.namespace_name || `#${record.namespace_id}`
      }}</b></span
    >
  </div>
</template>
<style scoped>
.context-trail {
  display: flex;
  gap: 12px 24px;
  flex-wrap: wrap;
  color: var(--hi-text-3);
  font-size: 12px;
}
.context-trail span {
  display: flex;
  gap: 8px;
  align-items: baseline;
  overflow-wrap: anywhere;
}
.context-trail b {
  font-weight: 400;
  color: var(--hi-text-2);
}
</style>
