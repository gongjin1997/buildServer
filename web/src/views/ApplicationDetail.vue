<script setup lang="ts">
import type { ProjectRegistryOrg, NamedRecord } from '@/api/models'
import { unitLifecycle } from "@/domain/environment";
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { api } from "@/api/http";
import type { LegacyFields } from "@/api/legacy"
import { useSession } from "@/stores/session";
import { useWorkspaceStore } from "@/stores/workspace";
import { useWorkspaceContext } from "@/composables/useWorkspace";
import { confirmAction, useDraft } from "@/composables/workflow";
import { errorMessage, formatValue } from "@/domain/format";
import AppConfigArtifacts from "@/components/AppConfigArtifacts.vue";
import AppBuildMigration from "@/components/AppBuildMigration.vue";
import ProjectRegistryGrants from "@/components/ProjectRegistryGrants.vue";
import DataTable from "@/components/DataTable.vue";
import ContextTrail from "@/components/ContextTrail.vue";
import PageHeader from "@/components/PageHeader.vue";
import WorkspaceFilters from "@/components/WorkspaceFilters.vue";
import StatusTag from "@/components/StatusTag.vue";
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  context = useWorkspaceContext();
const entity = computed(() =>
    route.path.startsWith("/projects/") ? "projects" : "apps",
  ),
  id = computed(() => Number(route.params.id)),
  project = computed(() => entity.value === "projects");
const record = ref<LegacyFields & NamedRecord>(),
  error = ref(""),
  loading = ref(false),
  busy = ref(false),
  namespace = ref<number>(),
  refreshKey = ref(0),
  editingOrgs = ref(false),
  orgsBusy = ref(false),
  orgsError = ref(""),
  orgDraft = ref<ProjectRegistryOrg[]>([]),
  registryOptions = ref<NamedRecord[]>([]);
async function startEditOrgs() {
  if (!project.value || !session.platformAdmin || orgsBusy.value) return;
  orgsBusy.value = true;
  orgsError.value = "";
  try {
    const res = await api.get<{ items: NamedRecord[] }>("/api/projects/registry-options");
    registryOptions.value = res.items || [];
    orgDraft.value = (record.value?.registry_orgs || []).map((row: LegacyFields) => ({
      registry_id: row.registry_id,
      registry_name: row.registry_name,
      namespace: row.namespace || "",
      base_prefixes: [...(row.base_prefixes || [])],
    }));
    orgsGuard.clean();
    editingOrgs.value = true;
  } catch (e) {
    orgsError.value = errorMessage(e, "加载可用镜像仓库失败");
  } finally {
    orgsBusy.value = false;
  }
}
async function saveOrgs() {
  if (!project.value || orgsBusy.value) return;
  orgsBusy.value = true;
  orgsError.value = "";
  try {
    const payload = orgDraft.value.map((row) => ({
      registry_id: Number(row.registry_id || 0),
      namespace: String(row.namespace || "").trim(),
      base_prefixes: Array.isArray(row.base_prefixes) ? row.base_prefixes : [],
    }));
    const res = await api.put<LegacyFields>(`/api/projects/${id.value}/registry-orgs`, { registry_orgs: payload });
    if (record.value) record.value.registry_orgs = res.registry_orgs || [];
    editingOrgs.value = false;
    orgsGuard.clean();
    useWorkspaceStore().invalidate();
    ElMessage.success("项目镜像组织授权已保存");
  } catch (e) {
    orgsError.value = errorMessage(e, "保存镜像组织授权失败");
  } finally {
    orgsBusy.value = false;
  }
}
// The grant list is edited as a whole and saved in one request; leaving with unsaved grants asks first.
const orgsGuard = useDraft(orgDraft, { canNavigate: () => !orgsBusy.value });
async function cancelOrgs() {
  if (orgsBusy.value || (editingOrgs.value && !await orgsGuard.allowed())) return;
  editingOrgs.value = false;
  orgsError.value = "";
}
watch(
  [() => record.value?.id, () => route.query.edit_orgs],
  async ([loadedId, flag]) => {
    if (!loadedId || !project.value || flag !== "1" || !session.platformAdmin) return;
    await startEditOrgs();
    const { edit_orgs: _, ...rest } = route.query;
    void router.replace({ query: rest });
  },
);
const canListApps = computed(() => project.value && session.scoped('project', id.value, 'app.view'));
const tab = computed({
  // "units" is the deployment-instance tab's name in links from unit pages.
  get: () => {
    const raw = String(route.query.tab || "overview");
    if (raw === "overview" && !session.platformAdmin) return canListApps.value ? "apps" : "services";
    if (raw === "apps" && !canListApps.value) return "services";
    return raw === "units" ? "services" : raw;
  },
  set: (value: string) => {
    void router.replace({ query: { ...route.query, tab: value } });
  },
});
const scope = computed(() => ({
  project_id: project.value ? id.value : record.value?.project_id,
  ...(!project.value ? { app_id: id.value } : {}),
}));
const filtered = computed(() => ({
  ...scope.value,
  environment_id: route.query.environment_id,
  q: route.query.q,
}));
const trail = computed(() => ({
  ...record.value,
  project_name: context.data.value.projects.find(
    (p) => p.id === record.value?.project_id,
  )?.name,
}));
const assigned = computed(() => record.value?.namespaces || []);
const unassigned = computed(() =>
  context.data.value.namespaces.filter(
    (n) => !assigned.value.some((a: LegacyFields) => a.id === n.id),
  ),
);
let controller: AbortController | undefined;
onBeforeUnmount(() => controller?.abort());
async function load() {
  controller?.abort();
  controller = new AbortController();
  const signal = controller.signal;
  error.value = "";
  loading.value = true;
  try {
    const result = await api.get<LegacyFields & NamedRecord>(
      `/api/${entity.value}/${id.value}`,
      {},
      signal,
    );
    if (!signal.aborted) {
      record.value = result;
      refreshKey.value++;
    }
  } catch (e) {
    if (!signal.aborted)
      error.value = errorMessage(e, "加载失败");
  } finally {
    if (!signal.aborted) loading.value = false;
  }
}
watch([entity, id], load, { immediate: true });
function go(path: string, extra: LegacyFields = {}) {
  void router.push({ path, query: { ...scope.value, ...extra } });
}
async function assign() {
  if (!namespace.value || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.post(`/api/projects/${id.value}/namespaces`, {
      namespace_id: namespace.value,
    });
    namespace.value = undefined;
    useWorkspaceStore().invalidate();
    await load();
    ElMessage.success("命名空间已分配，可为项目应用创建服务");
  } catch (e) {
    error.value = errorMessage(e, "分配失败");
  } finally {
    busy.value = false;
  }
}
async function unassign(row: LegacyFields) {
  if (
    !(await confirmAction(
      `取消分配 ${row.name}？`,
      "已有服务会阻止取消分配，请先检查项目的服务实例。",
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await api.del(`/api/projects/${id.value}/namespaces/${row.id}`);
    useWorkspaceStore().invalidate();
    await load();
    ElMessage.success("已取消命名空间分配");
  } catch (e) {
    error.value = errorMessage(e, "取消分配失败");
  } finally {
    busy.value = false;
  }
}
const appFacts = [
  { key: "display_name", title: "中文名称" },
  { key: "origin_du", title: "XAC 标准部署单元" },
  { key: "real_du_name", title: "实际部署单元名" },
  { key: "repository", title: "镜像仓库" },
  { key: "organization", title: "默认镜像组织" },
  { key: "base_image", title: "基础镜像" },
  { key: "platform", title: "目标架构" },
  { key: "default_mode", title: "默认构建方式" },
  { key: "target_dir", title: "制品目录" },
  { key: "target_name", title: "单文件重命名" },
  { key: "extract_zip", title: "展开 ZIP" },
  { key: "push_latest", title: "推送 latest" },
  { key: "initial_tag", title: "初始版本" },
  { key: "tag_template", title: "版本模板" },
  { key: "max_layers", title: "累加层数上限" },
];
const erp = computed(() => record.value?.build_profile === 'erp')
// An unset DU identity is resolved at render time; say so instead of showing an empty dash.
function factText(key: string) {
  const value = record.value?.[key]
  if (!value && key === 'origin_du') return '与应用名相同'
  if (!value && key === 'real_du_name') return '按 XAC 标准映射表推导'
  return formatValue(key, value)
}
const visibleAppFacts = computed(() => erp.value
  ? appFacts.filter(field => ['display_name', 'origin_du', 'real_du_name', 'repository', 'organization', 'platform', 'default_mode', 'initial_tag', 'tag_template', 'max_layers'].includes(field.key))
  : appFacts)
// 分环境镜像位置：组织/仓库路径，未单独配置的部分沿用默认组织与镜像仓库。
const tierOrgEntries = computed(() => {
  const orgs = (record.value?.tier_organizations || {}) as Record<string, string>
  const repos = (record.value?.tier_repositories || {}) as Record<string, string>
  const labels: Record<string, string> = { dev: '开发', test: '测试', prod: '生产' }
  return (['dev', 'test', 'prod'] as const)
    .filter((k) => Boolean(orgs[k] || repos[k]))
    .map((k) => ({ tier: k, label: labels[k], org: `${orgs[k] || record.value?.organization || '默认组织'}/${repos[k] || record.value?.repository || ''}` }))
})
</script>
<template>
  <div class="stack application-detail" :class="{ 'collection-page': !record }" v-loading="loading">
    <PageHeader
      :object-heading="!!record" :title="project ? '项目详情' : '应用详情'"
      :refresh="load"
    /><el-alert v-if="error" :title="error" type="error" :closable="false"
      ><el-button link @click="load">重试</el-button></el-alert
    ><template v-if="record"
      ><section class="hi-card record-heading">
        <div class="panel-heading">
          <div>
            <h1>{{ record.name }}<small v-if="!project && record.display_name" class="heading-cn">{{ record.display_name }}</small></h1>
            <p v-if="project || record.description" class="muted">
              {{
                project
                  ? record.slug
                  : record.description
              }}
            </p>
          </div>
          <div class="table-actions">
            <el-button @click="router.push('/' + entity)">返回列表</el-button
            ><el-button
              v-if="
                project
                  ? session.global('project.manage')
                  : session.scoped('project', record.project_id, 'app.manage')
              "
              @click="project ? go('/projects', { edit: id }) : router.push(`/apps/${id}/edit`)"
              >编辑{{ project ? "项目" : "应用" }}</el-button
            ><el-button
              v-if="
                !project &&
                session.scoped('project', record.project_id, 'build.run')
              "
              type="primary"
              @click="go('/build')"
              >构建镜像</el-button
            ><el-button
              v-if="project && session.scoped('project', id, 'app.manage')"
              type="primary"
              @click="go('/apps/new')"
              >新增应用</el-button
            >
          </div>
        </div>
        <ContextTrail v-if="!project" :record="trail" />
      </section>
      <section class="hi-card detail-tabs" :class="{ 'page-fill': tab === 'overview' || tab === 'config-artifacts' }">
        <el-tabs v-model="tab"
          ><el-tab-pane v-if="session.platformAdmin" label="概览" name="overview" /><el-tab-pane
            v-if="canListApps"
            label="应用目录"
            name="apps" /><el-tab-pane
            v-if="!project && session.platformAdmin" label="配置制品" name="config-artifacts" /><el-tab-pane
            :label="project ? '部署单元' : '部署实例'"
            name="services" /><el-tab-pane
            v-if="session.can('job.view')"
            label="构建记录"
            name="jobs" /><el-tab-pane
            v-if="session.can('deploy.view') && session.user?.deploy_enabled"
            label="发布记录"
            name="releases" /><el-tab-pane
            v-if="session.platformAdmin"
            label="关联资源"
            name="resources"
        /></el-tabs>
        <div v-if="session.platformAdmin && tab === 'overview'" class="stack">
          <template v-if="project"
            ><div class="overview-intro">
              <div class="table-actions">
                <el-button
                  v-if="session.scoped('project', id, 'config.manage')"
                  @click="
                    go('/configs', { scope_type: 'project', scope_id: id })
                  "
                  >项目配置</el-button>
                <el-button v-if="session.scoped('project', id, 'project.view')" @click="go('/parameters', {scope_type:'project', scope_id:id})">项目结构参数</el-button>
              </div>
            </div>
            <div id="registry-orgs" class="panel-heading">
              <h3>允许的镜像组织</h3>
              <div v-if="session.global('project.manage')" class="table-actions">
                <el-button v-if="!editingOrgs" type="primary" plain :loading="orgsBusy" @click="startEditOrgs">配置仓库与组织</el-button>
                <template v-else>
                  <el-button :disabled="orgsBusy" @click="cancelOrgs">取消</el-button>
                  <el-button type="primary" :loading="orgsBusy" @click="saveOrgs">保存授权</el-button>
                </template>
              </div>
            </div>
            <el-alert v-if="orgsError" :title="orgsError" type="error" show-icon :closable="false" />
            <div v-if="editingOrgs" class="orgs-inline-editor">
              <ProjectRegistryGrants v-model="orgDraft" :options="registryOptions" :disabled="orgsBusy" />
            </div>
            <el-table
              v-else
              :data="record.registry_orgs || []"
              empty-text="尚未配置镜像组织，请点击右上角「配置仓库与组织」添加授权"
              ><el-table-column label="镜像仓库"><template #default="{row}">{{ row.registry_name || '原平台仓库待分配' }}</template></el-table-column>
              <el-table-column prop="namespace" label="组织" /><el-table-column
                label="仓库路径前缀"
                ><template #default="{ row }">{{
                  (row.base_prefixes || []).join(", ") || "未限制（整个组织）"
                }}</template></el-table-column
              ></el-table
            >
            <div class="panel-heading">
              <h3>已分配命名空间</h3>
              <div v-if="session.global('project.manage')" class="filter-bar">
                <el-select v-model="namespace" aria-label="分配命名空间" placeholder="选择待分配的命名空间" filterable>
                  <el-option v-for="n in unassigned" :key="n.id" :label="`${n.cluster_name} / ${n.name}`" :value="n.id" />
                </el-select>
                <el-button :disabled="!namespace" :loading="busy" @click="assign">分配命名空间</el-button>
              </div>
            </div>
            <el-table
              :data="assigned"
              empty-text="尚未分配命名空间，请先分配，再创建服务"
              ><el-table-column label="命名空间" min-width="180"
                ><template #default="{ row }"
                  ><RouterLink v-if="session.scoped('namespace', row.id, 'namespace.view')" :to="`/namespaces/${row.id}`">{{
                    row.name
                  }}</RouterLink><span v-else>{{ row.name }}</span></template
                ></el-table-column
              ><el-table-column
                prop="environment_name"
                label="环境"
              /><el-table-column
                prop="cluster_name"
                label="集群"
              /><el-table-column label="级别"
                ><template #default="{ row }">{{
                  formatValue("tier", row.tier)
                }}</template></el-table-column
              ><el-table-column fixed="right" label="操作" align="center" header-align="center" class-name="operation-column" min-width="180"
                ><template #default="{ row }"
                  ><el-button
                    link
                    type="primary"
                    @click="
                      go('/services', {
                        namespace_id: row.id,
                        environment_id: row.environment_id,
                      })
                    "
                    >查看服务</el-button
                  ><el-button
                    v-if="session.global('project.manage')"
                    link
                    type="danger"
                    :disabled="busy"
                    @click="unassign(row)"
                    >取消分配</el-button
                  ></template
                ></el-table-column
              ></el-table
            ></template
          >
          <template v-else
            ><el-descriptions :column="2" border
              ><el-descriptions-item label="构建配置">{{ erp ? 'ERP Java 镜像' : '原构建流程' }}</el-descriptions-item
              ><el-descriptions-item v-if="erp" label="基础镜像">取自构建环境</el-descriptions-item
              ><el-descriptions-item
                v-for="field in visibleAppFacts"
                :key="field.key"
                :label="field.title"
                ><span class="fact-value">{{
                  factText(field.key)
                }}</span></el-descriptions-item
              ><el-descriptions-item label="分环境镜像位置" :span="2">
                <div v-if="tierOrgEntries.length" class="tier-org-tags">
                  <el-tag v-for="entry in tierOrgEntries" :key="entry.tier" size="small" effect="plain">
                    {{ entry.label }}：{{ entry.org }}
                  </el-tag>
                </div>
                <span v-else class="muted">未单独配置</span>
              </el-descriptions-item></el-descriptions
            >

            <div class="table-actions">
              <AppBuildMigration v-if="!erp && session.scoped('project', record.project_id, 'app.manage')" :app="record" @migrated="load" />
              <el-button @click="tab = 'services'">查看各环境部署实例</el-button
              ><el-button
                v-if="session.can('service.create')"
                @click="go('/services/new')"
                >创建服务实例</el-button
              ><el-button v-if="session.can('job.view')" @click="tab = 'jobs'"
                >构建版本与日志</el-button
              ><el-button
                v-if="
                  session.can('service.deploy') && session.user?.deploy_enabled
                "
                @click="go('/releases', { action: 'publish' })"
                >选择环境发布</el-button
              >
            </div></template
          >
        </div>
        <AppConfigArtifacts v-else-if="session.platformAdmin && !project && tab==='config-artifacts'" :app-id="id" :writable="session.scoped('project', Number(record?.project_id), 'app.manage')" />
        <WorkspaceFilters
          v-else-if="tab !== 'apps' && tab !== 'jobs'"
          :fields="['environment_id']"
          placeholder="名称、镜像或操作人"
        />
      </section>
      <!-- @vue-generic {LegacyFields} -->
      <DataTable
        v-if="tab === 'apps' && canListApps"
        :key="`apps-${refreshKey}`"
        title="项目应用"
        endpoint="/api/apps"
        :params="scope"
        :columns="[
          { field: 'name', title: '应用名称' },
          { field: 'display_name', title: '中文名称' },
          ...(session.platformAdmin ? [{ field: 'repository', title: '仓库' },
          { field: 'platform', title: '架构' },
          { field: 'default_mode', title: '默认构建' }] : []),
        ]"
        ><template #actions="{ row }"
          ><el-button
            link
            type="primary"
            @click="router.push(`/apps/${row.id}`)"
            >应用详情</el-button
          ><el-button
            v-if="session.scoped('project', id, 'build.run')"
            link
            type="primary"
            @click="go('/build', { app_id: row.id })"
            >构建</el-button
          ></template
        ></DataTable
      >
      <!-- @vue-generic {LegacyFields} -->
      <DataTable
        v-if="tab === 'services'"
        :key="`services-${refreshKey}`"
        title="各环境中的部署单元"
        endpoint="/api/services"
        :params="filtered"
        :columns="[
          { field: 'name', title: '部署单元', minWidth: 240 },
          ...(project ? [{ field: 'app_name', title: '应用' }] : []),
          { field: 'environment_name', title: '环境' },
          { field: 'namespace_name', title: '命名空间' },
          { field: 'lifecycle_mode', title: '生命周期' },
          { field: 'deployment_status', title: '最近发布' },
        ]"
        ><template #operations
          ><el-button
            v-if="session.can('service.create')"
            type="primary"
            @click="
              go('/services/new', {
                environment_id: route.query.environment_id,
              })
            "
            >新增部署单元</el-button
          ></template
        ><template #cell-lifecycle_mode="{ row }"
          ><el-tag size="small" effect="light" :type="unitLifecycle(row.lifecycle_mode).type">{{ unitLifecycle(row.lifecycle_mode).label }}</el-tag></template
        ><template #cell-deployment_status="{ row }"
          ><StatusTag
            v-if="row.deployment_status"
            :status="row.deployment_status"
          /><span v-else class="muted">尚未发布</span></template
        ><template #actions="{ row }"
          ><el-button
            link
            type="primary"
            @click="router.push(session.platformAdmin && row.environment_id ? `/environments/${row.environment_id}/services/${row.id}` : `/services/${row.id}`)"
            >打开</el-button
          ><el-button
            v-if="
              row.permissions?.['service.deploy'] &&
              session.user?.deploy_enabled && row.lifecycle_mode !== 'draft'
            "
            link
            type="primary"
            @click="go('/releases', { action: 'publish', app_id: row.app_id, service_id: row.id })"
            >发布</el-button
          ></template
        ></DataTable
      >
      <!-- @vue-generic {LegacyFields} -->
      <DataTable
        v-if="tab === 'jobs'"
        :key="`jobs-${refreshKey}`"
        title="应用构建"
        endpoint="/api/jobs"
        :params="scope"
        :columns="[
          { field: 'id', title: '编号' },
          { field: 'app_name', title: '应用' },
          { field: 'new_tag', title: '版本' },
          { field: 'status', title: '状态' },
          { field: 'created_at', title: '时间', minWidth: 180 },
        ]"
        ><template #actions="{ row }"
          ><el-button
            link
            type="primary"
            @click="router.push(`/jobs/${row.id}`)"
            >日志</el-button
          ><el-button
            v-if="
              row.status === 'success' &&
              session.user?.deploy_enabled &&
              session.can('service.deploy')
            "
            link
            type="primary"
            @click="go('/releases', { action: 'publish', app_id: row.app_id, job_id: row.id })"
            >发布此版本</el-button
          ></template
        ></DataTable
      >
      <!-- @vue-generic {LegacyFields} -->
      <DataTable
        v-if="tab === 'releases' && session.user?.deploy_enabled"
        :key="`releases-${refreshKey}`"
        title="发布记录"
        endpoint="/api/deployments"
        :params="filtered"
        :columns="[
          { field: 'id', title: '编号' },
          { field: 'service_name', title: '服务' },
          { field: 'environment_name', title: '环境' },
          { field: 'namespace_name', title: '命名空间' },
          { field: 'status', title: '状态' },
          { field: 'created_at', title: '时间', minWidth: 180 },
        ]"
        ><template #actions="{ row }"
          ><el-button
            link
            type="primary"
            @click="router.push(`/releases/${row.id}`)"
            >详情</el-button
          ></template
        ></DataTable
      >
      <!-- @vue-generic {LegacyFields} -->
      <DataTable
        v-if="session.platformAdmin && tab === 'resources'"
        :key="`resources-${refreshKey}`"
        title="部署单元已绑定的资源"
        endpoint="/api/resources"
        :params="filtered"
        :columns="[
          { field: 'name', title: '资源' },
          { field: 'type', title: '类型' },
          { field: 'scope_name', title: '资源范围' },
          { field: 'bound_services', title: '关联部署单元', minWidth: 240 },
        ]"
        ><template #cell-bound_services="{ row }"
          ><div class="table-actions">
            <RouterLink
              v-for="svc in row.bound_services"
              :key="svc.id"
              :to="`/services/${svc.id}?tab=bindings`"
              >{{ svc.name }} ·
              {{ svc.environment_name || svc.namespace_name }}</RouterLink
            >
          </div></template
        ><template #actions="{ row }"
          ><el-button
            link
            type="primary"
            @click="go('/resources', { q: row.name })"
            >查看资源</el-button
          ></template
        ></DataTable
      >
    </template>
  </div>
</template>
<style scoped>
.application-detail h2 {
  font-size: 22px;
  margin: 0;
}
.application-detail h3 {
  font-size: 15px;
  margin: 0;
}
.application-detail .panel-heading p {
  margin: 10px 0 0;
  font-size: 13px;
}
.fact-value {
  overflow-wrap: anywhere;
}
.orgs-inline-editor {
  padding: 14px;
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  background: var(--hi-bg-soft);
}
.tier-org-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.overview-intro p {
  line-height: 1.8;
  font-size: 13px;
}
.detail-tabs :deep(.el-tabs__item) {
  font-size: 13px;
}
@media (max-width: 767px) {
  .application-detail .panel-heading {
    align-items: flex-start;
    flex-direction: column;
  }
  .application-detail h2 {
    font-size: 19px;
  }
  .application-detail :deep(.el-descriptions__table) {
    table-layout: fixed;
  }
  .application-detail :deep(.el-descriptions__cell) {
    overflow-wrap: anywhere;
  }
}
.heading-cn { margin-inline-start: 10px; font-size: 15px; font-weight: 400; color: var(--hi-text-2); }
</style>
