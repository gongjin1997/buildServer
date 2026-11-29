<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, request, ApiError } from "@/api/http";
import type { PageResult, Row } from "@/api/types";
import { useSession } from "@/stores/session";
import { clone } from "@/domain/forms";
import { unitLifecycle } from "@/domain/environment";
import { errorMessage, formatValue, requestErrorText } from "@/domain/format";
import { confirmAction, operationKeys, useDraft, usePolling } from "@/composables/workflow";
import { loadWorkspaceRecord } from "@/composables/useWorkspace";
import PageHeader from "@/components/PageHeader.vue";
import ContextTrail from "@/components/ContextTrail.vue";
import DataTable from "@/components/DataTable.vue";
import ServiceConfigArtifact from "@/components/ServiceConfigArtifact.vue";
import ServiceSpec from "@/components/ServiceSpec.vue";
import ServiceSpecSummary from "@/components/ServiceSpecSummary.vue";
import ServiceRuntime from "@/components/ServiceRuntime.vue";
import ServiceLiveConfig from "@/components/ServiceLiveConfig.vue";
import ServiceLiveDrift from "@/components/ServiceLiveDrift.vue";
import WorkloadManifest from "@/components/WorkloadManifest.vue";
import EffectiveConfig from "@/components/EffectiveConfig.vue";
import DeploymentDialog from "@/components/DeploymentDialog.vue";
import RollbackDialog from "@/components/RollbackDialog.vue";
import ServiceRevisions from "@/components/ServiceRevisions.vue";
import StatusTag from "@/components/StatusTag.vue";
import UnitIdentity from "@/components/UnitIdentity.vue";
import UnitBindingsEditor from "@/components/UnitBindingsEditor.vue";
import EnvironmentSystemConfig from "@/components/EnvironmentSystemConfig.vue";
import EnvironmentCertificateReferences from "@/components/EnvironmentCertificateReferences.vue";

// One deployment unit, edited in one place: identity and readiness, its configuration, resources and
// certificates, the workload it renders, releases, and what runs in the cluster.
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  id = computed(() => Number(route.params.id));
const record = ref<Row>(),
  unit = ref<Row>(),
  siblings = ref<Row[]>([]),
  bindable = ref<Row[]>([]),
  draft = ref<Row>({}),
  error = ref(""),
  busy = ref(false),
  loading = ref(false),
  resource = ref<number>(),
  alias = ref(""),
  available = ref<Row[]>([]),
  bound = ref<Row[]>([]),
  runtime = ref<Row>(),
  runtimeLoading = ref(false),
  runtimeError = ref(""),
  runtimeCode = ref(""),
  runtimeUpdated = ref(""),
  runtimeAutoRefresh = ref(false),
  editingSpec = ref(false),
  manifest = ref<Row>(),
  manifestLoading = ref(false),
  dryImage = ref(""),
  publishing = ref<number>(),
  rollbackDeployment = ref<number>(),
  verifying = ref(false),
  history = ref<InstanceType<typeof DataTable>>();
const { clean, allowed, dirty } = useDraft(draft),
  keys = operationKeys();
const narrow = window.matchMedia("(max-width: 767px)"),
  mobile = ref(narrow.matches);
const followNarrow = (e: MediaQueryListEvent) => { mobile.value = e.matches };
narrow.addEventListener("change", followNarrow);
onBeforeUnmount(() => narrow.removeEventListener("change", followNarrow));

const lifecycle = computed(() => String(record.value?.lifecycle_mode || "managed"));
const lifecycleTag = computed(() => unitLifecycle(lifecycle.value));
const imageOnly = computed(() => record.value?.mode === "image_only");
const managed = computed(() => !!record.value && !imageOnly.value);
const isDraft = computed(() => lifecycle.value === "draft");
const inventoryOnly = computed(() => lifecycle.value === "inventory");
const environmentId = computed(() => Number(record.value?.environment_id) || Number(route.params.environmentId) || 0);
// Units of an environment are edited here through the environment's unit APIs; services in namespaces
// without an environment keep the older per-service bindings and spec editor.
const environmentUnit = computed(() => !!record.value?.environment_bound && environmentId.value > 0);
const boundManaged = computed(() => environmentUnit.value && managed.value);
const can = (permission: string) => !!record.value?.permissions?.[permission];
const canReadRuntime = computed(() => !!record.value && session.scoped("namespace", record.value.namespace_id, "namespace.view"));
const canCreateIn = computed(() => !!record.value && session.scoped("namespace", record.value.namespace_id, "service.create"));
const canEditSpec = computed(() => !environmentUnit.value && managed.value && can("service.config"));
const canDeploy = computed(() => can("service.deploy") && !!session.user?.deploy_enabled && !inventoryOnly.value && !isDraft.value);
const workloadKind = computed(() => imageOnly.value ? record.value?.spec?.target?.kind : record.value?.spec?.workload?.kind || "Deployment");
const unavailableResources = computed(() => boundManaged.value && unit.value?.ready === false);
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
  if (managed.value) list.push({ name: "config", label: "配置" }, { name: "resources", label: "资源与证书" });
  list.push({ name: "workload", label: "工作负载" }, { name: "release", label: "发布" });
  if (canReadRuntime.value) list.push({ name: "runtime", label: "运行与线上" });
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
function goto(next: Tab, nextSub?: string, extra: Row = {}) {
  void router.replace({ query: { ...route.query, ...extra, tab: next, sub: nextSub } });
}
function environmentLink(nextTab: string, panel?: string) {
  return { path: "/environments/" + environmentId.value, query: { tab: nextTab, panel, project_id: record.value?.project_id, app_id: record.value?.app_id, unit_id: id.value } };
}
function unitLink(unitId: number) {
  return { path: environmentUnit.value ? `/environments/${environmentId.value}/services/${unitId}` : `/services/${unitId}`, query: { tab: route.query.tab, sub: route.query.sub } };
}
const serviceList = router.options.history.state?.serviceList;
function back() {
  if (route.params.environmentId) return router.push(environmentLink("units", "units"));
  if (typeof serviceList === "string" && /^\/services(?:\?|$)/.test(serviceList)) return router.push(serviceList);
  return router.push({ path: "/services", query: { project_id: record.value?.project_id, environment_id: record.value?.environment_id, app_id: record.value?.app_id } });
}

let controller: AbortController | undefined, tabController: AbortController | undefined;
onBeforeUnmount(() => { controller?.abort(); tabController?.abort(); });
async function load() {
  controller?.abort();
  controller = new AbortController();
  const signal = controller.signal;
  loading.value = true;
  error.value = "";
  try {
    const next = await loadWorkspaceRecord(`/api/services/${id.value}`, Number(route.params.environmentId), signal);
    if (signal.aborted) return;
    record.value = next;
    editingSpec.value = false;
    draft.value = clone(next.spec || {});
    clean();
    loading.value = false;
    const env = Number(next.environment_id);
    const extras: Promise<unknown>[] = [loadTab()];
    if (next.environment_bound && env) {
      extras.push(
        api.get("/api/environments/" + env + "/units/" + id.value, {}, signal).then((r) => { if (!signal.aborted) unit.value = r }).catch(() => { if (!signal.aborted) unit.value = undefined }),
        api.get<PageResult>("/api/services", { environment_id: env, limit: 200 }, signal).then((r) => { if (!signal.aborted) siblings.value = r.items }).catch(() => undefined),
      );
      if (next.mode !== "image_only" && session.can("resource.view")) {
        extras.push(api.get<{ items: Row[] }>("/api/environments/" + env + "/binding-resources", {}, signal).then((r) => { if (!signal.aborted) bindable.value = r.items }).catch(() => undefined));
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
}
async function loadTab() {
  if (!record.value) return;
  tabController?.abort();
  tabController = new AbortController();
  const signal = tabController.signal;
  runtimeLoading.value = false;
  try {
    if (tab.value === "resources" && !environmentUnit.value) {
      const bindings = await api.get<PageResult>(`/api/services/${id.value}/bindings`, { limit: 100 }, signal);
      if (signal.aborted) return;
      bound.value = bindings.items;
      if (can("service.config") && session.can("resource.view")) {
        const rows: Row[] = [];
        let total = 1;
        while (rows.length < total) {
          const page = await api.get<PageResult>("/api/resources", { available_for_service_id: id.value, limit: 100, offset: rows.length }, signal);
          if (!page.items.length) break;
          rows.push(...page.items);
          total = page.total;
        }
        if (!signal.aborted) available.value = rows.filter((r) => !bound.value.some((b) => b.resource_id === r.id));
      }
    }
    if (tab.value === "runtime" && sub.value === "status" && canReadRuntime.value) {
      runtimeLoading.value = true;
      runtimeError.value = "";
      runtimeCode.value = "";
      try {
        const result = await request(`/api/services/${id.value}/runtime`, { signal, timeoutMs: 40000 });
        if (!signal.aborted) {
          runtime.value = result;
          runtimeUpdated.value = new Date().toLocaleTimeString("zh-CN", { hour12: false, timeZone: "Asia/Shanghai" });
        }
      } catch (e) {
        if (!signal.aborted) {
          runtimeError.value = requestErrorText(e, "集群状态读取失败");
          runtimeCode.value = e instanceof ApiError ? e.code : "";
          if (["RUNTIME_NOT_FOUND", "RUNTIME_TARGET_CHANGED", "RUNTIME_ACCESS_DENIED", "NOT_FOUND", "FORBIDDEN"].includes(runtimeCode.value) || (e instanceof ApiError && [401, 403, 404].includes(e.status))) {
            runtime.value = undefined;
            runtimeUpdated.value = "";
          }
        }
      } finally {
        if (!signal.aborted) runtimeLoading.value = false;
      }
    }
    if (tab.value === "workload" && sub.value === "manifest" && managed.value && !environmentUnit.value) {
      manifest.value = undefined;
      manifestLoading.value = true;
      try {
        const result = await api.get(`/api/services/${id.value}/manifest`, {}, signal);
        if (!signal.aborted) manifest.value = result;
      } finally {
        if (!signal.aborted) manifestLoading.value = false;
      }
    }
  } catch (e) {
    if (!signal.aborted) error.value = errorMessage(e, "读取失败");
  }
}
const runtimePoller = usePolling(async () => {
  if (tab.value !== "runtime" || sub.value !== "status" || !runtimeAutoRefresh.value || !canReadRuntime.value) return false;
  await loadTab();
  return runtimeAutoRefresh.value;
}, 10000, { immediate: false, backoff: true });
watch([runtimeAutoRefresh, tab, sub], ([enabled, activeTab, activeSub]) => {
  if (enabled && activeTab === "runtime" && activeSub === "status" && canReadRuntime.value) runtimePoller.start();
  else runtimePoller.stop();
});
watch(id, () => {
  tabController?.abort();
  runtimePoller.stop();
  runtimeAutoRefresh.value = false;
  record.value = undefined;
  unit.value = undefined;
  runtime.value = undefined;
  runtimeError.value = runtimeCode.value = runtimeUpdated.value = "";
  editingSpec.value = false;
  void load();
}, { immediate: true });
watch([tab, sub], (next, previous) => {
  if (previous && (next[0] !== previous[0] || next[1] !== previous[1])) void loadTab();
});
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
function unitSaved(next: Row) {
  unit.value = { ...unit.value, ...next };
  if (record.value) record.value = { ...record.value, origin_du: next.origin_du, real_du_name: next.real_du_name, config_delivery_profile: next.config_delivery_profile, lifecycle_mode: next.lifecycle_mode };
}
async function verify() {
  if (verifying.value || !record.value) return;
  verifying.value = true;
  error.value = "";
  const path = `/api/environments/${environmentId.value}/units/${id.value}/verify`;
  try {
    let result: Row;
    try {
      result = await api.post(path, { base_version: unit.value?.base_version ?? unit.value?.version });
    } catch (e) {
      if (!(e instanceof ApiError) || e.code !== "UNIT_WORKLOAD_REPLACED") throw e;
      await ElMessageBox.confirm(e.message + "。继续将以线上对象为准完成核验。", "线上工作负载已变化", { type: "warning", confirmButtonText: "按线上对象核验", cancelButtonText: "取消" });
      result = await api.post(path, { accept_replaced: true });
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
async function bind() {
  if (!resource.value || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.post(`/api/services/${id.value}/bindings`, { resource_id: resource.value, alias: alias.value.trim() });
    resource.value = undefined;
    alias.value = "";
    await loadTab();
    ElMessage.success("资源已绑定");
  } catch (e) {
    error.value = e instanceof Error ? e.message : "绑定失败";
  } finally {
    busy.value = false;
  }
}
async function unbind(row: Row) {
  if (busy.value || !(await confirmAction(`解除 ${row.name} 的绑定？`, "引用此资源的服务配置可能无法解析，请同步检查。"))) return;
  busy.value = true;
  error.value = "";
  try {
    await api.del(`/api/services/${id.value}/bindings/${row.resource_id}`);
    await loadTab();
    ElMessage.success("资源绑定已解除");
  } catch (e) {
    error.value = errorMessage(e, "解绑失败");
  } finally {
    busy.value = false;
  }
}
async function operation(kind: string, data: Row = {}) {
  if (busy.value || !(await confirmAction(kind === "rollback" ? "回滚到此发布？" : "重新发布当前部署单元？",
    `${record.value?.name} · ${record.value?.environment_name || record.value?.namespace_name}。仍需遵循审批策略。`))) return;
  busy.value = true;
  error.value = "";
  const path = `/api/services/${id.value}/${kind}`;
  try {
    const result = await api.post(path, data, { "Idempotency-Key": keys.key(path, data) });
    keys.done(path, data);
    window.dispatchEvent(new Event("swr-v4:inbox-changed"));
    await router.push(`/releases/${result.id}`);
  } catch (e) {
    error.value = errorMessage(e, "提交失败");
  } finally {
    busy.value = false;
  }
}
async function dryRun() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const result = await api.post(`/api/services/${id.value}/render`, { image: dryImage.value.trim(), dry_run: true });
    manifest.value = result;
    if (result?.validated === false) ElMessage.warning(result.message || "服务端 Dry-run 未通过，请查看诊断信息");
    else ElMessage.success("服务端 Dry-run 通过");
  } catch (e) {
    error.value = errorMessage(e, "校验失败");
  } finally {
    busy.value = false;
  }
}
async function copyManifest() {
  try {
    await navigator.clipboard.writeText(JSON.stringify(manifest.value?.objects || [], null, 2));
    ElMessage.success("清单内容已复制");
  } catch {
    ElMessage.error("无法写入剪贴板，请手动选中复制");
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
              <el-tag v-if="boundManaged && unit" size="small" :type="unit.ready ? 'success' : 'warning'" effect="plain">{{ unit.ready ? '资源就绪' : '待补资源' }}</el-tag>
            </div>
            <p class="muted">
              {{ isDraft ? '从离线快照登记，在线核验前不能发布。' : imageOnly ? '跟踪已有工作负载，发布时只更新指定容器的镜像。' : inventoryOnly ? 'CAE 部署单元只登记台账。' : '平台渲染并发布此单元的全部对象。' }}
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
            <el-button v-if="imageOnly && !isDraft && canCreateIn" plain @click="router.push('/services/' + id + '/takeover')">整套配置接管</el-button>
            <el-button v-if="canDeploy" type="primary" :disabled="unavailableResources" @click="publishing = id">发布镜像</el-button>
          </div>
        </div>
        <el-alert v-if="isDraft" type="warning" show-icon :closable="false" title="此部署单元来自离线快照，尚未在线核验">
          <p>核验会读取集群中的工作负载，确认 UID 与容器一致后转为纳管单元，之后才能发布镜像或发起整套接管。</p>
        </el-alert>
        <el-alert v-if="inventoryOnly" title="CAE 部署单元仅登记台账，平台不向 Kubernetes 发布。" type="info" show-icon :closable="false" />
        <el-alert v-if="unavailableResources" title="补齐所需资源与配置后才可发布" type="warning" show-icon :closable="false">
          <p>{{ missingRequirements }}</p>
          <el-button link type="primary" @click="goto('resources', 'bindings')">前往资源与证书</el-button>
        </el-alert>
        <ContextTrail :record="record" :environment-context="!!route.params.environmentId" />
      </section>
      <section class="hi-card service-tabs page-fill">
        <el-tabs v-model="tab" :before-leave="beforeTab">
          <el-tab-pane v-for="t in tabs" :key="t.name" :label="t.label" :name="t.name" />
        </el-tabs>

        <div v-if="tab === 'overview'" class="stack">
          <el-alert v-if="managed && record.current_revision_id !== record.deployed_revision_id"
            :title="record.deployed_revision_id ? '当前修订有待发布的变更。' : '尚无成功发布记录。'" type="warning" :closable="false" />
          <div class="service-facts">
            <div><span>当前规格</span><b>修订 {{ record.revision }}</b></div>
            <div><span>已发布修订</span><b>{{ record.deployed_revision ? `修订 ${record.deployed_revision}` : record.deployed_revision_id ? '修订号未取得' : '尚未发布' }}</b></div>
            <div><span>{{ imageOnly ? '纳管容器' : '目标规模' }}</span>
              <b>{{ imageOnly ? record.spec?.target?.container : workloadKind === 'DaemonSet' ? '按节点调度' : record.spec?.replicas == null ? '继承环境规格' : record.spec.replicas + ' 个副本' }}</b></div>
            <div><span>最近发布</span><RouterLink v-if="record.latest_deployment_id" :to="`/releases/${record.latest_deployment_id}`">#{{ record.latest_deployment_id }}</RouterLink><b v-else>尚未发布</b></div>
          </div>
          <el-descriptions :column="mobile ? 1 : 2" border class="unit-target">
            <el-descriptions-item label="集群 / 命名空间">{{ record.cluster_name }} / {{ record.namespace_name }}</el-descriptions-item>
            <el-descriptions-item label="工作负载">{{ workloadKind }}<template v-if="imageOnly"> / {{ record.spec?.target?.name }}</template></el-descriptions-item>
            <el-descriptions-item :label="record.latest_image || managed ? '最近发布镜像' : isDraft ? '快照记录的镜像' : '线上镜像'">
              <span class="mono">{{ record.latest_image || record.spec?.target?.image || (managed ? '尚未发布' : isDraft ? '快照未记录，核验后读取' : '暂无') }}</span>
            </el-descriptions-item>
            <el-descriptions-item label="更新时间">{{ formatValue('updated_at', record.updated_at) }}</el-descriptions-item>
          </el-descriptions>
          <UnitIdentity v-if="environmentUnit && unit" :environment-id="environmentId" :unit="unit"
            :writable="boundManaged && can('service.config')" @saved="unitSaved" />
          <el-descriptions v-else-if="record.origin_du || record.real_du_name" :column="1" border>
            <el-descriptions-item label="XAC 部署单元">{{ [record.origin_du, record.real_du_name].filter(Boolean).join(' → ') }}</el-descriptions-item>
          </el-descriptions>
          <div class="table-actions">
            <el-button v-if="session.scoped('project', record.project_id, 'build.run')"
              @click="router.push({ path: '/build', query: { project_id: record.project_id, app_id: record.app_id, environment_id: record.environment_id || undefined } })">为此应用构建</el-button>
            <el-button v-if="session.scoped('project', record.project_id, 'app.view')" @click="router.push('/apps/' + record.app_id + '?tab=units')">应用的全部部署实例</el-button>
            <el-button v-if="canReadRuntime" @click="goto('runtime', imageOnly ? 'live' : 'status')">{{ imageOnly ? '查看线上配置' : '查看运行状态' }}</el-button>
          </div>
        </div>

        <div v-else-if="tab === 'config'" class="stack">
          <nav class="section-menu is-pill" aria-label="配置视图">
            <template v-if="environmentUnit">
              <button type="button" :aria-current="sub === 'values' ? 'true' : undefined" @click="sub = 'values'">本单元配置</button>
              <button type="button" :aria-current="sub === 'sensitive' ? 'true' : undefined" @click="sub = 'sensitive'">敏感配置</button>
            </template>
            <button type="button" :aria-current="sub === 'effective' ? 'true' : undefined" @click="sub = 'effective'">生效结果</button>
            <button type="button" :aria-current="sub === 'artifact' ? 'true' : undefined" @click="sub = 'artifact'">配置制品</button>
          </nav>
          <template v-if="sub === 'values' || sub === 'sensitive'">
            <p class="muted section-hint">本单元的覆盖值优先于环境基础值，环境锁定的管控项不可覆盖。同一键在环境内的取值可在
              <RouterLink :to="{ path: '/environments/' + environmentId, query: { tab: 'config', panel: 'global' } }">环境配置</RouterLink> 中查看。</p>
            <EnvironmentSystemConfig :key="sub + '/' + id" :environment-id="environmentId" :view="sub === 'values' ? 'unit' : 'sensitive'" :fixed-unit="id" />
          </template>
          <template v-else-if="sub === 'effective'">
            <div class="table-actions">
              <el-button v-if="!environmentUnit && can('service.config')" @click="legacyConfigs">维护服务配置</el-button>
              <el-button v-if="environmentUnit && session.can('environment.config', 'namespace.view')"
                @click="router.push({ path: '/environments/' + environmentId, query: { tab: 'config', panel: 'global' } })">查看环境配置</el-button>
            </div>
            <EffectiveConfig :endpoint="`/api/services/${id}/effective-config`" />
          </template>
          <ServiceConfigArtifact v-else :service-id="id" @saved="load" />
        </div>

        <div v-else-if="tab === 'resources'" class="stack">
          <template v-if="environmentUnit">
            <UnitBindingsEditor v-if="unit" :environment-id="environmentId" :unit="unit" :resources="bindable" @saved="unitSaved" />
            <EnvironmentCertificateReferences v-if="session.can('certificate.view')" :environment-id="environmentId" :unit-id="id"
              :writable="can('service.config')" />
          </template>
          <template v-else>
            <el-alert title="只允许绑定平台共享资源，或当前环境、命名空间的资源。使用别名可在配置中通过 ${别名.属性} 引用。" type="info" :closable="false" />
            <el-form v-if="can('service.config') && session.can('resource.view')" label-position="top" :disabled="busy" class="binding-form">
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
              <el-table-column fixed="right" label="操作" width="160"><template #default="{ row }">
                <el-button v-if="session.can('resource.view')" link type="primary"
                  @click="router.push({ path: '/resources', query: { environment_id: record.environment_id, service_id: id, q: row.name } })">查看</el-button>
                <el-button v-if="can('service.config')" link type="danger" @click="unbind(row)">解除绑定</el-button>
              </template></el-table-column>
            </el-table>
          </template>
        </div>

        <div v-else-if="tab === 'workload'" class="stack">
          <nav v-if="managed" class="section-menu is-pill" aria-label="工作负载视图">
            <button type="button" :aria-current="sub === 'spec' ? 'true' : undefined" @click="sub = 'spec'">部署规格</button>
            <button type="button" :aria-current="sub === 'manifest' ? 'true' : undefined" @click="sub = 'manifest'">对象与清单</button>
          </nav>
          <template v-if="sub === 'manifest' && managed">
            <WorkloadManifest v-if="environmentUnit" :environment-id="environmentId" :unit="record" />
            <div v-else v-loading="manifestLoading" class="stack">
              <el-alert title="预览清单不代表已发布。敏感内容仅在下发时注入，真实发布固定镜像摘要。" type="info" :closable="false" />
              <div class="filter-bar">
                <template v-if="can('service.config')">
                  <el-input v-model="dryImage" placeholder="用于校验的完整镜像地址" aria-label="校验镜像" />
                  <el-button :disabled="!dryImage.trim()" :loading="busy" @click="dryRun">服务端 Dry-run</el-button>
                </template>
                <el-button :disabled="!manifest?.objects?.length" @click="copyManifest">复制清单</el-button>
              </div>
              <el-alert v-if="manifest?.validated === true" title="服务端 Dry-run 校验通过" type="success" show-icon :closable="false" />
              <el-alert v-else-if="manifest?.validated === false" :title="manifest.message || '服务端 Dry-run 校验未通过'" type="error" show-icon :closable="false">
                <ul v-if="manifest.diagnostics?.length" class="diag-list">
                  <li v-for="(d, idx) in manifest.diagnostics" :key="idx"><strong v-if="d.object">{{ d.object }}：</strong>{{ d.message || JSON.stringify(d) }}</li>
                </ul>
              </el-alert>
              <pre class="code">{{ JSON.stringify(manifest?.objects || [], null, 2) }}</pre>
            </div>
          </template>
          <template v-else>
            <div class="spec-intro">
              <div><h3 class="detail-section-title">{{ imageOnly ? '镜像纳管范围' : '部署规格' }}</h3>
                <p>{{ imageOnly ? '此修订记录发布所指向的集群对象和容器。' : environmentUnit ? '规格由工作负载模板、环境默认值和本单元的部署结构参数共同决定，最终下发内容可在“对象与清单”核对。' : '这里展示当前修订。修改后保存为新修订，发布成功后应用到集群。' }}</p></div>
              <el-button v-if="boundManaged && can('service.config')" @click="goto('config', 'values', { system_unit_category: 'structure' })">调整部署结构参数</el-button>
              <el-button v-else-if="canEditSpec && !editingSpec" @click="editingSpec = true">编辑规格</el-button>
            </div>
            <template v-if="editingSpec && canEditSpec">
              <ServiceSpec existing v-model="draft" :disabled="busy" />
              <div class="form-actions mt-16">
                <span v-if="dirty" class="muted">有未保存修改</span>
                <el-button :disabled="busy" @click="cancelSpec">取消编辑</el-button>
                <el-button type="primary" :disabled="!dirty" :loading="busy" @click="save">保存新修订</el-button>
              </div>
            </template>
            <template v-else>
              <ServiceSpecSummary :record="record" />
              <div v-if="imageOnly && canReadRuntime && !isDraft" class="mt-16">
                <h3 class="detail-section-title mb-12">线上自动获取的配置概览</h3>
                <ServiceLiveConfig :service-id="id" compact />
              </div>
              <details v-if="managed" class="all-spec"><summary>查看完整规格详情</summary><ServiceSpecSummary :record="record" expanded /></details>
            </template>
          </template>
        </div>

        <div v-else-if="tab === 'release'" class="stack">
          <nav class="section-menu is-pill" aria-label="发布视图">
            <button type="button" :aria-current="sub === 'history' ? 'true' : undefined" @click="sub = 'history'">发布记录</button>
            <button type="button" :aria-current="sub === 'revisions' ? 'true' : undefined" @click="sub = 'revisions'">规格修订</button>
          </nav>
          <ServiceRevisions v-if="sub === 'revisions'" :id="id" :current="record.current_revision_id" :deployed="record.deployed_revision_id" />
          <template v-else>
            <div class="table-actions">
              <el-button v-if="canDeploy" type="primary" :disabled="unavailableResources" @click="publishing = id">选择版本发布</el-button>
              <el-button v-if="can('service.operate') && session.user?.deploy_enabled && !isDraft && !inventoryOnly"
                :disabled="busy || !record.deployed_revision_id" @click="operation('restart')">重新发布</el-button>
            </div>
            <el-alert v-if="isDraft" title="待核验部署单元不能发布，请先在线核验。" type="info" :closable="false" />
            <el-alert v-if="!session.user?.deploy_enabled" title="发布模块未启用" type="info" :closable="false" />
            <DataTable v-else ref="history" endpoint="/api/deployments" :params="{ service_id: id }"
              :columns="[{ field: 'id', title: '发布编号', minWidth: 90 }, { field: 'image', title: '镜像', minWidth: 250 }, { field: 'status', title: '状态' }, { field: 'operator', title: '提交人' }, { field: 'created_at', title: '时间', minWidth: 180 }]">
              <template #actions="{ row }">
                <el-button link type="primary" @click="router.push(`/releases/${row.id}`)">详情</el-button>
                <el-button v-if="row.status === 'verifying' && (row.can_abort_rollout || can('service.operate'))" link type="danger" :disabled="busy" @click="abortRollout(row.id)">中止滚动</el-button>
                <el-tag v-if="row.id === record.active_deployment_id" size="small" type="success" effect="plain">当前生效</el-tag>
                <el-button v-else-if="row.status === 'success' && can('service.rollback')" link type="warning" :disabled="busy" @click="rollbackDeployment = row.id">回滚到此</el-button>
              </template>
            </DataTable>
          </template>
        </div>

        <div v-else-if="tab === 'runtime'" class="stack">
          <nav class="section-menu is-pill" aria-label="运行与线上视图">
            <button type="button" :aria-current="sub === 'status' ? 'true' : undefined" @click="sub = 'status'">运行状态</button>
            <button type="button" :aria-current="sub === 'live' ? 'true' : undefined" @click="sub = 'live'">线上配置</button>
            <button type="button" :aria-current="sub === 'drift' ? 'true' : undefined" @click="sub = 'drift'">配置漂移</button>
          </nav>
          <ServiceRuntime v-if="sub === 'status'" :runtime="runtime" :loading="runtimeLoading" :error="runtimeError" :error-code="runtimeCode"
            :updated="runtimeUpdated" v-model:auto-refresh="runtimeAutoRefresh" @refresh="loadTab" />
          <ServiceLiveConfig v-else-if="sub === 'live'" :service-id="id" />
          <ServiceLiveDrift v-else :service-id="id" />
        </div>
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
.service-facts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  padding: 16px 20px;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border-light);
  border-radius: 8px;
}
.service-facts > div { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.service-facts span { font-size: 12px; color: var(--hi-text-3); }
.service-facts b { font-size: 16px; font-weight: 500; color: var(--hi-text-1); overflow-wrap: anywhere; }
.service-tabs :deep(.el-tabs__content) { display: none; }
.service-tabs :deep(.el-tabs__header) { margin-bottom: 16px; }
.section-hint { margin: 0; font-size: 12px; }
.detail-section-title { margin: 0; font-size: 16px; color: var(--hi-text-1); }
.spec-intro { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; margin: 0 0 16px; }
.spec-intro p { font-size: 13px; line-height: 1.6; color: var(--hi-text-2); margin: 4px 0 0; }
.all-spec { margin-top: 16px; border-top: 1px solid var(--hi-border); padding-top: 12px; }
.all-spec summary { cursor: pointer; color: var(--el-color-primary); font-size: 13px; }
.all-spec[open] summary { margin-bottom: 16px; }
.service-tabs :deep(.el-descriptions__label) { width: 148px; }
.binding-form { display: grid; grid-template-columns: 2fr 1fr auto; gap: 16px; align-items: end; }
.binding-form :deep(.el-form-item) { margin: 0; }
.service-tabs :deep(.el-tabs__item) { font-size: 13px; }
.service-tabs :deep(.hi-card) { padding: 0; border: 0; box-shadow: none; }
.mono { overflow-wrap: anywhere; }
.diag-list { margin: 6px 0 0; padding-left: 18px; }
@media (max-width: 900px) {
  .service-facts { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .binding-form { grid-template-columns: 1fr; }
  .unit-target :deep(.el-descriptions__body .el-descriptions__table) { table-layout: fixed; }
}
@media (max-width: 767px) {
  .service-detail .panel-heading { align-items: flex-start; flex-direction: column; }
  .record-heading .table-actions { flex-wrap: wrap; }
  .service-title h1 { font-size: 19px; }
  .service-tabs :deep(.el-descriptions__label) { width: 100px; }
}
</style>
