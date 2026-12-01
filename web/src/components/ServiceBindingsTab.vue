<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, fetchAll } from '@/api/http'
import { confirmAction } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'

interface ResourceOption { id: number; name: string; scope_name?: string }
interface ServiceBinding { resource_id: number; name: string; type: string; alias: string; version: number; parent_name?: string; dependency_names?: string[] }
const props = defineProps<{ serviceId: number; environmentId?: number; writable: boolean; canReadResources: boolean; refreshKey: number }>()
const router = useRouter()
const resource = ref<number>()
const alias = ref('')
const available = ref<ResourceOption[]>([])
const bound = ref<ServiceBinding[]>([])
const error = ref('')
const busy = ref(false)
const generation = ref(0)
function reload() { generation.value++ }
watch(() => [props.serviceId, props.refreshKey, props.writable, props.canReadResources, generation.value] as const, async (_, previous, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  const { signal } = controller
  if (previous?.[0] !== props.serviceId) {
    resource.value = undefined
    alias.value = ''
    bound.value = []
  }
  available.value = []
  error.value = ''
  try {
    const rows = await fetchAll<ServiceBinding>(`/api/services/${props.serviceId}/bindings`, {}, signal)
    if (signal.aborted) return
    bound.value = rows
    if (props.writable && props.canReadResources) {
      const options = await fetchAll<ResourceOption>('/api/resources', { available_for_service_id: props.serviceId }, signal, Infinity)
      if (!signal.aborted) available.value = options.filter(r => !rows.some(b => b.resource_id === r.id))
    }
  } catch (reason) {
    if (!signal.aborted) error.value = errorMessage(reason, '读取资源绑定失败')
  }
}, { immediate: true })
async function bind() {
  if (!resource.value || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.post(`/api/services/${props.serviceId}/bindings`, { resource_id: resource.value, alias: alias.value.trim() });
    resource.value = undefined;
    alias.value = "";
    reload();
    ElMessage.success("资源已绑定");
  } catch (e) {
    error.value = e instanceof Error ? e.message : "绑定失败";
  } finally {
    busy.value = false;
  }
}
async function unbind(resourceId: number, name: string) {
  if (busy.value || !(await confirmAction(`解除 ${name} 的绑定？`, "引用此资源的服务配置可能无法解析，请同步检查。"))) return;
  busy.value = true;
  error.value = "";
  try {
    await api.del(`/api/services/${props.serviceId}/bindings/${resourceId}`);
    reload();
    ElMessage.success("资源绑定已解除");
  } catch (e) {
    error.value = errorMessage(e, "解绑失败");
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="stack">
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-alert title="配置中可用 ${别名.属性} 引用已绑定的资源。" type="info" :closable="false" />
    <el-form v-if="writable && canReadResources" label-position="top" :disabled="busy" class="binding-form">
      <el-form-item label="资源"><el-select v-model="resource" filterable placeholder="选择当前环境可用资源" aria-label="绑定资源">
        <el-option v-for="r in available" :key="r.id" :value="r.id" :label="`${r.name} · ${r.scope_name}`" /></el-select></el-form-item>
      <el-form-item label="绑定别名（可选）"><el-input v-model="alias" aria-label="绑定别名" placeholder="例如 DATABASE" maxlength="63" /></el-form-item>
      <el-button :disabled="!resource" :loading="busy" @click="bind">绑定资源</el-button>
    </el-form>
    <el-table :data="bound" empty-text="此服务还没有绑定资源">
      <el-table-column prop="name" label="资源" /><el-table-column prop="type" label="类型" /><el-table-column prop="alias" label="引用别名" />
      <el-table-column prop="parent_name" label="取值上级" />
      <el-table-column label="创建依赖"><template #default="{ row }">{{ row.dependency_names?.join('、') || '—' }}</template></el-table-column>
      <el-table-column prop="version" label="当前引用版本" />
      <el-table-column fixed="right" label="操作" align="center" header-align="center" class-name="operation-column" width="160"><template #default="{ row }">
        <el-button v-if="canReadResources" link type="primary"
          @click="router.push({ path: '/resources', query: { environment_id: environmentId, service_id: serviceId, q: row.name } })">查看</el-button>
        <el-button v-if="writable" link type="danger" @click="unbind(row.resource_id, row.name)">解除绑定</el-button>
      </template></el-table-column>
    </el-table>
  </div>
</template>

<style scoped>
.binding-form { display: grid; grid-template-columns: 2fr 1fr auto; gap: 16px; align-items: end; }
.binding-form :deep(.el-form-item) { margin: 0; }
@media (max-width: 900px) { .binding-form { grid-template-columns: 1fr; } }
</style>
