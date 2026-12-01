<script setup lang="ts">
import ServiceOverviewTab from '@/components/ServiceOverviewTab.vue'
import ServiceConfigTab from '@/components/ServiceConfigTab.vue'
import ServiceResourcesTab from '@/components/ServiceResourcesTab.vue'
import ServiceWorkloadTab from '@/components/ServiceWorkloadTab.vue'
import ServiceRuntimeTab from '@/components/ServiceRuntimeTab.vue'
import { useServiceRuntime } from '@/composables/useServiceRuntime'
import ServiceReleaseTab from '@/components/ServiceReleaseTab.vue'
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, fetchAll, ApiError } from "@/api/http";
import type { PageResult } from "@/api/types"
import type { ServiceRecord, DeploymentUnit, UnitBindingOption, WorkloadSpec } from "@/api/services"
import { useSession } from "@/stores/session";
import { clone } from "@/domain/forms";
import { unitLifecycle } from "@/domain/environment";
import { errorMessage } from "@/domain/format";
import { confirmAction, operationKeys, useDraft } from "@/composables/workflow";
import { loadWorkspaceRecord } from "@/composables/useWorkspace";
import PageHeader from "@/components/PageHeader.vue";
import ContextTrail from "@/components/ContextTrail.vue";
import DeploymentDialog from "@/components/DeploymentDialog.vue";
import RollbackDialog from "@/components/RollbackDialog.vue";
import StatusTag from "@/components/StatusTag.vue";

// One deployment unit, edited in one place: identity and readiness, its configuration, resources and
// certificates, the workload it renders, releases, and what runs in the cluster.
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  id = computed(() => Number(route.params.id));
const record = ref<ServiceRecord>(),
  unit = ref<DeploymentUnit>(),
  siblings = ref<ServiceRecord[]>([]),
  bindable = ref<UnitBindingOption[]>([]),
  draft = ref<WorkloadSpec>({}),
  error = ref(""),
  busy = ref(false),
  loading = ref(false),
  editingSpec = ref(false),
  publishing = ref<number>(),
  rollbackDeployment = ref<number>(),
  verifying = ref(false),
  history = ref<InstanceType<typeof ServiceReleaseTab>>();
const tabRefresh = ref(0);
const { clean, allowed, dirty } = useDraft(draft),
  keys = operationKeys();
const lifecycle = computed(() => String(record.value?.lifecycle_mode || "managed"));
const lifecycleTag = computed(() => unitLifecycle(lifecycle.value));
const imageOnly = computed(() => record.value?.mode === "image_only");
const managed = computed(() => !!record.value && !imageOnly.value);
const isDraft = computed(() => lifecycle.value === "draft");
const environmentId = computed(() => Number(record.value?.environment_id) || Number(route.params.environmentId) || 0);
// Units of an environment are edited here through the environment's unit APIs; services in namespaces
// without an environment keep the older per-service bindings and spec editor.
const environmentUnit = computed(() => !!record.value?.environment_bound && environmentId.value > 0);
const boundManaged = computed(() => environmentUnit.value && managed.value);
const can = (permission: string) => !!record.value?.permissions?.[permission];
const canViewHistory = computed(() => !!record.value && (
  session.scoped("namespace", record.value.namespace_id, "deploy.view") || session.scoped("project", record.value.project_id, "deploy.view")
));
const canReadRuntime = computed(() => !!record.value && session.scoped("namespace", record.value.namespace_id, "namespace.view"));
const canCreateIn = computed(() => !!record.value && session.scoped("namespace", record.value.namespace_id, "service.create"));
const canDeploy = computed(() => can("service.deploy") && !!session.user?.deploy_enabled && !isDraft.value);
const ready = computed(() => unit.value?.ready ?? record.value?.ready);
const unavailableResources = computed(() => boundManaged.value && ready.value === false);
const missingRequirements = computed(() => [...new Set<string>(unit.value?.missing || [])].join("、"));

type Tab = "overview" | "config" | "resources" | "workload" | "release" | "runtime";
const legacyTabs: Record<string, [Tab, string?]> = {
  spec: ["workload", "spec"], revisions: ["release", "revisions"], manifest: ["workload", "manifest"],
  bindings: ["resources", "bindings"], "config-artifact": ["config", "artifact"], effective: ["config", "effective"],
  "live-config": ["runtime", "live"], "live-drift": ["runtime", "drift"],
};
const defaultSub: Record<Tab, string> = { overview: "", config: "values", resources: "bindings", workload: "spec", release: "history", runtime: "status" };
const tabs = computed(() => {
  const list: { name: Tab; label: string }[] = [{ name: "overview", label: "概览" }];
  if (session.platformAdmin && managed.value) list.push({ name: "config", label: "配置" }, { name: "resources", label: "资源与证书" });
  if (session.platformAdmin) list.push({ name: "workload", label: "工作负载" });
  if (canViewHistory.value || can("service.operate")) list.push({ name: "release", label: "发布" });
  if (canReadRuntime.value) list.push({ name: "runtime", label: session.platformAdmin ? "运行与线上" : "运行状态" });
  return list;
});
const tab = computed<Tab>({
  get: () => {
    const raw = String(route.query.tab || "overview");
    const name = (legacyTabs[raw]?.[0] || raw) as Tab;
    return tabs.value.some((t) => t.name === name) ? name : "overview";
  },
  set: (value) => { void router.replace({ query: { ...route.query, tab: value, sub: undefined } }) },
});
const sub = computed({
  get: () => {
    const raw = String(route.query.tab || "");
    const value = String(route.query.sub || legacyTabs[raw]?.[1] || defaultSub[tab.value]);
    if (tab.value === "config" && !environmentUnit.value && (value === "values" || value === "sensitive")) return "effective";
    return value;
  },
  set: (value: string) => { void router.replace({ query: { ...route.query, tab: tab.value, sub: value } }) },
});
function goto(next: Tab, nextSub?: string, extra: import("vue-router").LocationQueryRaw = {}) {
  void router.replace({ query: { ...route.query, ...extra, tab: next, sub: nextSub } });
}
function environmentLink(nextTab: string, panel?: string) {
  return { path: "/environments/" + environmentId.value, query: { tab: nextTab, panel, project_id: record.value?.project_id, app_id: record.value?.app_id, unit_id: id.value } };
}
function unitLink(unitId: number) {
  return { path: session.platformAdmin && environmentUnit.value ? `/environments/${environmentId.value}/services/${unitId}` : `/services/${unitId}`, query: { tab: route.query.tab, sub: route.query.sub } };
}
const serviceList = router.options.history.state?.serviceList;
function back() {
  if (route.params.environmentId) return router.push(environmentLink("units", "units"));
  if (typeof serviceList === "string" && /^\/services(?:\?|$)/.test(serviceList)) return router.push(serviceList);
  return router.push({ path: "/services", query: { project_id: record.value?.project_id, environment_id: record.value?.environment_id, app_id: record.value?.app_id } });
}

const runtimeActive = computed(() => !!record.value && tab.value === 'runtime' && sub.value === 'status' && canReadRuntime.value);
const runtimeState = useServiceRuntime(id, runtimeActive);
let controller: AbortController | undefined;
onBeforeUnmount(() => { controller?.abort(); });
async function load() {
  controller?.abort();
  controller = new AbortController();
  const signal = controller.signal;
  loading.value = true;
  error.value = "";
  try {
    const next = await loadWorkspaceRecord<ServiceRecord>(`/api/services/${id.value}`, Number(route.params.environmentId), signal);
    if (signal.aborted) return;
    record.value = next;
    editingSpec.value = false;
    draft.value = clone(next.spec || {});
    clean();
    loading.value = false;
    const env = Number(next.environment_id);
    tabRefresh.value++;
    const extras: Promise<unknown>[] = [];
    if (next.environment_bound && env) {
      if (session.platformAdmin) extras.push(
        api.get<DeploymentUnit>("/api/environments/" + env + "/units/" + id.value, {}, signal).then((r) => { if (!signal.aborted) unit.value = r }).catch(() => { if (!signal.aborted) unit.value = undefined }),
      );
      extras.push(
        fetchAll<ServiceRecord>("/api/services", { environment_id: env }, signal).then((r) => { if (!signal.aborted) siblings.value = r }).catch(() => undefined),
      );
      if (session.platformAdmin && next.mode !== "image_only" && session.can("resource.view")) {
        extras.push(api.get<{ items: UnitBindingOption[] }>("/api/environments/" + env + "/binding-resources", {}, signal).then((r) => { if (!signal.aborted) bindable.value = r.items }).catch(() => undefined));
      }
    } else {
      unit.value = undefined;
      siblings.value = [];
    }
    await Promise.all(extras);
  } catch (e) {
    if (!signal.aborted) error.value = e instanceof Error ? e.message : "加载失败";
  } finally {
    if (!signal.aborted) loading.value = false;
  }
}
async function refresh() {
  if (dirty.value && !(await allowed())) return;
  await load();
  await history.value?.reload();
  if (runtimeActive.value) await runtimeState.refresh();
}
watch(id, () => {
  record.value = undefined;
  unit.value = undefined;
  editingSpec.value = false;
  void load();
}, { immediate: true });
// Old bookmarks (?tab=spec, ?tab=live-drift …) land on the matching tab and view.
watch(() => route.query.tab, (raw) => {
  const legacy = legacyTabs[String(raw || "")];
  if (legacy) void router.replace({ query: { ...route.query, tab: legacy[0], sub: route.query.sub || legacy[1] } });
}, { immediate: true });
async function beforeTab(_next: unknown, previous: unknown) {
  if (previous === "workload" && editingSpec.value && dirty.value) {
    if (!(await allowed())) return false;
    draft.value = clone(record.value?.spec || {});
    clean();
  }
  if (previous === "workload") editingSpec.value = false;
  return true;
}
function unitSaved(next: Partial<DeploymentUnit>) {
  if (unit.value) unit.value = { ...unit.value, ...next };
  if (record.value) record.value = { ...record.value, origin_du: next.origin_du, real_du_name: next.real_du_name, config_delivery_profile: next.config_delivery_profile, lifecycle_mode: next.lifecycle_mode };
}
async function verify() {
  if (verifying.value || !record.value) return;
  verifying.value = true;
  error.value = "";
  const path = `/api/environments/${environmentId.value}/units/${id.value}/verify`;
  try {
    let result: { suggestions?: unknown[] };
    try {
      result = await api.post<typeof result>(path, { base_version: unit.value?.base_version ?? unit.value?.version });
    } catch (e) {
      if (!(e instanceof ApiError) || e.code !== "UNIT_WORKLOAD_REPLACED") throw e;
      await ElMessageBox.confirm(e.message + "。继续将以线上对象为准完成核验。", "线上工作负载已变化", { type: "warning", confirmButtonText: "按线上对象核验", cancelButtonText: "取消" });
      result = await api.post<typeof result>(path, { accept_replaced: true });
    }
    ElMessage.success("已在线核验，部署单元转为纳管");
    if (result.suggestions?.length) ElMessage.info("识别到镜像位置或仓库组织建议，可在应用与项目中确认。");
    await load();
  } catch (e) {
    if (e !== "cancel" && e !== "close") error.value = errorMessage(e, "在线核验失败");
  } finally {
    verifying.value = false;
  }
}
async function cancelSpec() {
  if (dirty.value && !(await allowed())) return;
  draft.value = clone(record.value?.spec || {});
  clean();
  editingSpec.value = false;
}
async function save() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.put(`/api/services/${id.value}`, { spec: draft.value, base_revision: record.value?.current_revision_id });
    clean();
    await load();
    ElMessage.success("规格修订已保存，发布后生效");
  } catch (e) {
    error.value = e instanceof Error ? e.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function operation(kind: string, data: Record<string, unknown> = {}) {
  if (busy.value || !(await confirmAction(kind === "rollback" ? "回滚到此发布？" : "重新发布当前部署单元？",
    `${record.value?.name} · ${record.value?.environment_name || record.value?.namespace_name}。仍需遵循审批策略。`))) return;
  busy.value = true;
  error.value = "";
  const path = `/api/services/${id.value}/${kind}`;
  try {
    const result = await api.post<{id: number}>(path, data, { "Idempotency-Key": keys.key(path, data) });
    keys.done(path, data);
    window.dispatchEvent(new Event("swr-v4:inbox-changed"));
    if (canViewHistory.value) await router.push(`/releases/${result.id}`);
    else { ElMessage.success(`已提交发布 #${result.id}`); await load(); }
  } catch (e) {
    error.value = errorMessage(e, "提交失败");
  } finally {
    busy.value = false;
  }
}
async function abortRollout(deploymentId: number) {
  if (busy.value || !(await confirmAction(`中止滚动验证 #${deploymentId}？`,
    "适用于卡在镜像拉取失败或反复重启的发布单。中止后将标记失败并立即释放发布锁，便于回滚或重新发布。"))) return;
  busy.value = true;
  error.value = "";
  try {
    await api.post(`/api/deployments/${deploymentId}/abort-rollout`, { reason: "操作员在部署单元详情中止滚动验证" });
    ElMessage.success("已中止滚动验证并释放发布锁");
    await refresh();
  } catch (e) {
    error.value = errorMessage(e, "中止滚动验证失败");
  } finally {
    busy.value = false;
  }
}
function legacyConfigs() {
  void router.push({ path: "/configs", query: { scope_type: "service", scope_id: id.value, project_id: record.value?.project_id, app_id: record.value?.app_id, service_id: id.value } });
}
function switchUnit(next: number) {
  if (next && next !== id.value) void router.push(unitLink(next));
}
const siblingOptions = computed(() => siblings.value.map((s) => ({ value: s.id, label: [s.app_name, s.name].filter(Boolean).join(" / "), namespace: s.namespace_name })));
</script>

<template>
  <div class="stack service-detail" :class="{ 'collection-page': !record }" v-loading="loading">
    <PageHeader :object-heading="!!record" title="部署单元" :refresh="refresh" />
    <el-alert v-if="error" :title="error" type="error" :closable="false"><el-button link @click="refresh">重试</el-button></el-alert>
    <template v-if="record">
      <section class="hi-card record-heading">
        <div class="panel-heading">
          <div class="unit-heading">
            <div class="service-title">
              <h1>{{ record.name }}</h1>
              <el-tag :type="lifecycleTag.type" effect="light" disable-transitions>{{ lifecycleTag.label }}</el-tag>
              <StatusTag v-if="record.deployment_status" :status="record.deployment_status" />
              <el-tag v-if="boundManaged && ready != null" size="small" :type="ready ? 'success' : 'warning'" effect="plain">{{ ready ? '资源就绪' : '待补资源' }}</el-tag>
            </div>
            <p class="muted">
              {{ isDraft ? '请先在线核验 CCE 工作负载，再发布镜像。' : imageOnly ? '跟踪已有工作负载，发布时只更新指定容器的镜像。' : '平台渲染并发布此单元的全部对象。' }}
            </p>
          </div>
          <div class="table-actions">
            <el-select v-if="siblingOptions.length > 1" class="unit-switch" :model-value="id" filterable aria-label="切换部署单元" @change="switchUnit">
              <el-option v-for="item in siblingOptions" :key="item.value" :value="item.value" :label="item.label">
                <span>{{ item.label }}</span><small class="option-note">{{ item.namespace }}</small>
              </el-option>
            </el-select>
            <el-button @click="back">{{ route.params.environmentId ? '返回环境' : '返回列表' }}</el-button>
            <el-button v-if="isDraft && canCreateIn" type="primary" :loading="verifying" @click="verify">在线核验</el-button>
            <el-button v-if="session.platformAdmin && imageOnly && !isDraft && canCreateIn" plain @click="router.push('/services/' + id + '/takeover')">整套配置接管</el-button>
            <el-button v-if="canDeploy" type="primary" :disabled="unavailableResources" @click="publishing = id">发布镜像</el-button>
          </div>
        </div>
        <el-alert v-if="isDraft" type="warning" show-icon :closable="false" title="此部署单元尚未在线核验 CCE 工作负载">
          <p>核验会读取集群中的工作负载，确认 UID 与容器一致后转为纳管单元，之后才能发布镜像或发起整套接管。</p>
        </el-alert>
        <el-alert v-if="unavailableResources" title="补齐所需资源与配置后才可发布" type="warning" show-icon :closable="false">
          <p>{{ missingRequirements }}</p>
          <el-button v-if="session.platformAdmin" link type="primary" @click="goto('resources', 'bindings')">前往资源与证书</el-button>
        </el-alert>
        <ContextTrail :record="record" :service-name="record.name" :environment-context="!!route.params.environmentId" />
      </section>
      <section class="hi-card service-tabs page-fill">
        <el-tabs v-model="tab" :before-leave="beforeTab">
          <el-tab-pane v-for="t in tabs" :key="t.name" :label="t.label" :name="t.name" />
        </el-tabs>

        <ServiceOverviewTab v-if="tab === 'overview'" :record="record" :unit="unit" :environment-id="environmentId"
          :can-read-runtime="canReadRuntime" :can-view-history="canViewHistory" @saved="unitSaved" @runtime="goto('runtime', $event)" />

        <ServiceConfigTab v-else-if="tab === 'config'" v-model:sub="sub" :id="id" :environment-id="environmentId"
          :environment-unit="environmentUnit" :writable="can('service.config')" @settings="legacyConfigs" @saved="load" />

        <ServiceResourcesTab v-else-if="tab === 'resources'" :id="id" :environment-id="environmentId"
          :environment-unit="environmentUnit" :writable="can('service.config')" :unit="unit" :bindable="bindable" :tab-refresh="tabRefresh" @saved="unitSaved" />

        <ServiceWorkloadTab v-else-if="tab === 'workload'" v-model:sub="sub" v-model:draft="draft" v-model:editing="editingSpec"
          :record="record" :environment-id="environmentId" :environment-unit="environmentUnit" :can-read-runtime="canReadRuntime"
          :writable="can('service.config')" :busy="busy" :dirty="dirty" :tab-refresh="tabRefresh" @save="save" @cancel="cancelSpec"
          @structure="goto('config', 'values', { system_unit_category: 'structure' })" />

        <ServiceReleaseTab v-else-if="tab === 'release'" ref="history" v-model:sub="sub" :id="id"
          :current-revision="record.current_revision_id" :deployed-revision="record.deployed_revision_id"
          :active-deployment="record.active_deployment_id" :can-view-history="canViewHistory"
          :can-restart="can('service.operate') && !!session.user?.deploy_enabled && !isDraft"
          :can-operate="can('service.operate')" :can-rollback="can('service.rollback')" :deploy-enabled="!!session.user?.deploy_enabled"
          :is-draft="isDraft" :busy="busy" @restart="operation('restart')"
          @abort="abortRollout" @rollback="rollbackDeployment = $event" />

        <ServiceRuntimeTab v-else-if="tab === 'runtime'" v-model:sub="sub" :id="id" :state="runtimeState" />
      </section>
    </template>
    <DeploymentDialog :service-id="publishing" :job-id="Number(route.query.job_id) || undefined" @close="publishing = undefined" />
    <RollbackDialog v-if="rollbackDeployment" :service-id="id" :deployment-id="rollbackDeployment" @close="rollbackDeployment = undefined" />
  </div>
</template>

<style scoped>
.service-title { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.service-title h1 { margin: 0; font-size: 22px; overflow-wrap: anywhere; }
.unit-heading { min-width: 0; }
.service-detail .panel-heading p { margin: 10px 0 0; font-size: 12px; }
.record-heading .el-alert p { margin: 4px 0 0; }
.unit-switch { width: min(320px, 100%); }
.option-note { margin-inline-start: 10px; color: var(--hi-text-3); }
.service-tabs :deep(.el-tabs__content) { display: none; }
.service-tabs :deep(.el-tabs__header) { margin-bottom: 16px; }
.section-hint { margin: 0; font-size: 12px; }
.service-tabs :deep(.el-descriptions__label) { width: 148px; }


.service-tabs :deep(.el-tabs__item) { font-size: 13px; }
.service-tabs :deep(.hi-card) { padding: 0; border: 0; box-shadow: none; }
.mono { overflow-wrap: anywhere; }
.diag-list { margin: 6px 0 0; padding-left: 18px; }
@media (max-width: 900px) {

}
@media (max-width: 767px) {
  .service-detail .panel-heading { align-items: flex-start; flex-direction: column; }
  .record-heading .table-actions { flex-wrap: wrap; }
  .service-title h1 { font-size: 19px; }
  .service-tabs :deep(.el-descriptions__label) { width: 100px; }
}
</style>
