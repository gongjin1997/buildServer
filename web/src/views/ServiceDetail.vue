<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import ServiceConfigArtifact from "@/components/ServiceConfigArtifact.vue";
import { api, request, ApiError } from "@/api/http";
import type { PageResult, Row } from "@/api/types";
import { useSession } from "@/stores/session";
import { clone } from "@/domain/forms";
import { configDeliveryProfileLabel, lifecycleModeLabel } from "@/domain/environment";
import { errorMessage, formatValue, requestErrorText } from "@/domain/format";
import { confirmAction, operationKeys, useDraft, usePolling } from "@/composables/workflow";
import PageHeader from "@/components/PageHeader.vue";
import { loadWorkspaceRecord } from "@/composables/useWorkspace";
import ContextTrail from "@/components/ContextTrail.vue";
import DataTable from "@/components/DataTable.vue";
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
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  id = computed(() => Number(route.params.id));
const record = ref<Row>(),
  unit = ref<Row>(),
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
  history = ref<InstanceType<typeof DataTable>>();
const inventoryOnly = computed(() => record.value?.lifecycle_mode === "inventory");
const serviceList = router.options.history.state?.serviceList
function returnToList() {
  if (typeof serviceList === 'string' && /^\/services(?:\?|$)/.test(serviceList)) return router.push(serviceList)
  return router.push({path:'/services', query:{project_id:record.value?.project_id, environment_id:record.value?.environment_id, app_id:record.value?.app_id}})
}
const { clean, allowed, dirty } = useDraft(draft),
  keys = operationKeys();
const overviewSub = ref<"summary" | "spec" | "revisions">("summary");
const configSub = ref<"bindings" | "artifact" | "effective">("bindings");
const liveSub = ref<"config" | "drift">("config");
const tabAliasMap: Record<string, string> = {
  spec: "overview",
  revisions: "overview",
  bindings: "config",
  "config-artifact": "config",
  effective: "config",
  "live-drift": "live-config",
};
const tab = computed({
  get: () => {
    const raw = String(route.query.tab || "overview");
    return tabAliasMap[raw] || raw;
  },
  set: (value: string) => {
    void router.replace({ query: { ...route.query, tab: value } });
  },
});
watch(
  () => route.query.tab,
  (raw) => {
    const q = String(raw || "");
    if (q === "spec") overviewSub.value = "spec";
    else if (q === "revisions") overviewSub.value = "revisions";
    else if (q === "bindings") configSub.value = "bindings";
    else if (q === "config-artifact") configSub.value = "artifact";
    else if (q === "effective") configSub.value = "effective";
    else if (q === "live-drift") liveSub.value = "drift";
  },
  { immediate: true },
);
const can = (permission: string) => !!record.value?.permissions?.[permission];
const boundUnit = computed(() => record.value?.environment_bound === true && record.value?.mode === 'managed');
const imageOnly = computed(() => record.value?.mode === 'image_only')
const canReadRuntime = computed(() => !!record.value && session.scoped('namespace', record.value.namespace_id, 'namespace.view'))
const canEditSpec = computed(() => !boundUnit.value && !imageOnly.value && can('service.config'))
const workloadKind = computed(() => imageOnly.value ? record.value?.spec?.target?.kind : record.value?.spec?.workload?.kind || 'Deployment')
const unavailableResources = computed(() => unit.value?.ready === false);
const missingRequirements = computed(() => [...new Set<string>(unit.value?.missing || [])].join('、'));
function environmentLink(tab: 'units' | 'config', panel?: string) {
  return {
    path: '/environments/' + record.value?.environment_id,
    query: { tab, panel, project_id: record.value?.project_id, app_id: record.value?.app_id, unit_id: id.value },
  };
}
let controller: AbortController | undefined,
  tabController: AbortController | undefined;
onBeforeUnmount(() => {
  controller?.abort();
  tabController?.abort();
});
async function load() {
  controller?.abort();
  controller = new AbortController();
  const signal = controller.signal;
  loading.value = true;
  error.value = "";
  unit.value = undefined;
  try {
    const next = await loadWorkspaceRecord(`/api/services/${id.value}`, Number(route.params.environmentId), signal);
    if (signal.aborted) return;
    record.value = next;
    editingSpec.value = false;
    draft.value = clone(next.spec || {});
    clean();
    const readiness = boundUnit.value && next.environment_id && session.scoped('namespace', next.namespace_id, 'namespace.view')
      ? api.get('/api/environments/' + next.environment_id + '/units/' + id.value, {}, signal).then((result) => {
        if (!signal.aborted) unit.value = result;
      }).catch(() => undefined)
      : undefined;
    loading.value = false;
    await Promise.all([loadTab(), readiness]);
  } catch (e) {
    if (!signal.aborted)
      error.value = e instanceof Error ? e.message : "加载失败";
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
  error.value = "";
  try {
    if (tab.value === "config" && configSub.value === "bindings") {
      const bindings = await api.get<PageResult>(
        `/api/services/${id.value}/bindings`,
        { limit: 100 },
        signal,
      );
      if (signal.aborted) return;
      bound.value = bindings.items;
      if (can("service.config") && session.can("resource.view")) {
        const rows: Row[] = [];
        let total = 1;
        while (rows.length < total) {
          const page = await api.get<PageResult>(
            "/api/resources",
            {
              available_for_service_id: id.value,
              limit: 100,
              offset: rows.length,
            },
            signal,
          );
          if (!page.items.length) break;
          rows.push(...page.items);
          total = page.total;
        }
        if (!signal.aborted)
          available.value = rows.filter(
            (r) => !bound.value.some((b) => b.resource_id === r.id),
          );
      }
    }
    if (tab.value === "runtime" && canReadRuntime.value) {
      runtimeLoading.value = true
      runtimeError.value = ""
      runtimeCode.value = ""
      try {
        const result = await request(`/api/services/${id.value}/runtime`, { signal, timeoutMs:40000 })
        if (!signal.aborted) {
          runtime.value = result
          runtimeUpdated.value = new Date().toLocaleTimeString('zh-CN', {hour12:false, timeZone:'Asia/Shanghai'})
        }
      } catch (e) {
        if (!signal.aborted) {
          runtimeError.value = requestErrorText(e, '集群状态读取失败')
          runtimeCode.value = e instanceof ApiError ? e.code : ''
          if (['RUNTIME_NOT_FOUND','RUNTIME_TARGET_CHANGED','RUNTIME_ACCESS_DENIED','NOT_FOUND','FORBIDDEN'].includes(runtimeCode.value) || e instanceof ApiError && [401,403,404].includes(e.status)) {
            runtime.value = undefined
            runtimeUpdated.value = ''
          }
        }
      } finally { if (!signal.aborted) runtimeLoading.value = false }
    }
    if (tab.value === "manifest" && !record.value.environment_id) {
      manifest.value = undefined;
      manifestLoading.value = true;
      try {
        const result = await api.get(
          `/api/services/${id.value}/manifest`,
          {},
          signal,
        );
        if (!signal.aborted) manifest.value = result;
      } finally {
        if (!signal.aborted) manifestLoading.value = false;
      }
    }
  } catch (e) {
    if (!signal.aborted)
      error.value = errorMessage(e, "读取失败");
  }
}
const runtimePoller = usePolling(async () => {
  if (tab.value !== "runtime" || !runtimeAutoRefresh.value || !canReadRuntime.value) return false;
  await loadTab();
  return runtimeAutoRefresh.value;
}, 10000, { immediate: false, backoff: true });
watch([runtimeAutoRefresh, tab], ([enabled, activeTab]) => {
  if (enabled && activeTab === "runtime" && canReadRuntime.value) runtimePoller.start();
  else runtimePoller.stop();
});
watch(id, () => {
  tabController?.abort()
  runtimePoller.stop()
  runtimeAutoRefresh.value = false
  record.value = undefined
  runtime.value = undefined
  runtimeError.value = runtimeCode.value = runtimeUpdated.value = ''
  editingSpec.value = false
  void load()
}, { immediate: true });
watch([tab, configSub], loadTab);
async function beforeTab(_next: unknown, previous: unknown) {
  if (previous === "overview" && editingSpec.value && dirty.value) {
    if (!(await allowed())) return false;
    draft.value = clone(record.value?.spec || {});
    clean();
  }
  if (previous === "overview") editingSpec.value = false;
  return true;
}
async function cancelSpec() {
  if (dirty.value && !(await allowed())) return
  draft.value = clone(record.value?.spec || {})
  clean()
  editingSpec.value = false
}
async function save() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.put(`/api/services/${id.value}`, {
      spec: draft.value,
      base_revision: record.value?.current_revision_id,
    });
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
    await api.post(`/api/services/${id.value}/bindings`, {
      resource_id: resource.value,
      alias: alias.value.trim(),
    });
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
  if (
    busy.value ||
    !(await confirmAction(
      `解除 ${row.name} 的绑定？`,
      "引用此资源的服务配置可能无法解析，请同步检查。",
    ))
  )
    return;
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
  if (
    busy.value ||
    !(await confirmAction(
      kind === "rollback" ? "回滚到此发布？" : "重新发布当前服务？",
      `${record.value?.name} · ${record.value?.environment_name || record.value?.namespace_name}。仍需遵循审批策略。`,
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  const path = `/api/services/${id.value}/${kind}`;
  try {
    const result = await api.post(path, data, {
      "Idempotency-Key": keys.key(path, data),
    });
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
    const result = await api.post(`/api/services/${id.value}/render`, {
      image: dryImage.value.trim(),
      dry_run: true,
    });
    manifest.value = result;
    if (result?.validated === false) {
      ElMessage.warning(result.message || "服务端 Dry-run 未通过，请查看诊断信息");
    } else {
      ElMessage.success("服务端 Dry-run 通过");
    }
  } catch (e) {
    error.value = errorMessage(e, "校验失败");
  } finally {
    busy.value = false;
  }
}
async function copyManifest() {
  const text = JSON.stringify(manifest.value?.objects || [], null, 2);
  try {
    await navigator.clipboard.writeText(text);
    ElMessage.success("清单内容已复制");
  } catch {
    ElMessage.error("无法写入剪贴板，请手动选中复制");
  }
}
async function abortRollout(deploymentId: number) {
  if (
    busy.value ||
    !(await confirmAction(
      `中止滚动验证 #${deploymentId}？`,
      "适用于卡在镜像拉取失败或反复重启的发布单。中止后将标记失败并立即释放发布锁，便于回滚或重新发布。",
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await api.post(`/api/deployments/${deploymentId}/abort-rollout`, {
      reason: "操作员在服务详情中止滚动验证",
    });
    ElMessage.success("已中止滚动验证并释放发布锁");
    await refresh();
  } catch (e) {
    error.value = errorMessage(e, "中止滚动验证失败");
  } finally {
    busy.value = false;
  }
}
function configs() {
  if (boundUnit.value) {
    void router.push(environmentLink('config', 'unit'));
    return;
  }
  void router.push({
    path: "/configs",
    query: {
      scope_type: "service",
      scope_id: id.value,
      project_id: record.value?.project_id,
      app_id: record.value?.app_id,
      service_id: id.value,
      environment_id: record.value?.environment_id,
    },
  });
}
</script>
<template>
  <div class="stack service-detail" :class="{ 'collection-page': !record }" v-loading="loading">
    <PageHeader :object-heading="!!record" title="服务详情" :refresh="refresh" /><el-alert
      v-if="error"
      :title="error"
      type="error"
      :closable="false"
      ><el-button link @click="refresh">重试</el-button></el-alert
    >
    <template v-if="record"
      ><section class="hi-card record-heading">
        <div class="panel-heading">
          <div>
            <div class="service-title">
              <h1>{{ record.name }}</h1>
              <el-tag effect="plain">{{
                formatValue("mode", record.mode)
              }}</el-tag
              ><StatusTag
                v-if="record.deployment_status"
                :status="record.deployment_status"
              />
            </div>
            <p class="muted">
              {{ imageOnly ? '跟踪已登记的工作负载，发布时更新指定容器的镜像。' : '维护部署规格和发布修订，并查看集群中的实际运行情况。' }}
            </p>
          </div>
          <div class="table-actions">
            <el-button v-if="route.params.environmentId" @click="router.push(environmentLink('units', 'units'))">返回所属环境</el-button>
            <el-button v-else @click="returnToList">返回服务列表</el-button>
            <el-button v-if="record.mode==='image_only' && session.scoped('namespace',record.namespace_id,'service.create')" plain @click="router.push('/services/'+id+'/takeover')">整套配置接管</el-button>
            <el-button
              v-if="can('service.deploy') && session.user?.deploy_enabled && !inventoryOnly"
              type="primary"
              :disabled="unavailableResources"
              @click="publishing = id"
              >发布镜像</el-button
            >
          </div>
        </div>
        <el-alert v-if="inventoryOnly" title="CAE 部署单元仅登记台账，平台不向 Kubernetes 发布。" type="info" show-icon :closable="false" />
        <el-alert v-if="unavailableResources" title="补齐所需资源与配置后才可发布。" type="warning" show-icon :closable="false">
          <p>{{ missingRequirements }}</p>
          <RouterLink :to="environmentLink('units', 'units')">查看环境资源绑定</RouterLink>
        </el-alert>
        <ContextTrail :record="record" :environment-context="!!route.params.environmentId" />
      </section>
      <section class="hi-card service-tabs page-fill">
        <el-tabs v-model="tab" :before-leave="beforeTab">
          <el-tab-pane label="概览与规格" name="overview"
            ><div class="stack">
              <nav class="section-menu is-pill" aria-label="概览视图切换">
                <button type="button" :aria-current="overviewSub === 'summary' ? 'true' : undefined" @click="overviewSub = 'summary'">基本概览</button>
                <button type="button" :aria-current="overviewSub === 'spec' ? 'true' : undefined" @click="overviewSub = 'spec'">参数与规格</button>
                <button type="button" :aria-current="overviewSub === 'revisions' ? 'true' : undefined" @click="overviewSub = 'revisions'">修订历史</button>
              </nav>
              <template v-if="overviewSub === 'summary'">
                <el-alert
                  v-if="
                    record.current_revision_id !== record.deployed_revision_id
                  "
                  :title="record.deployed_revision_id ? '当前修订有待发布的变更。' : '尚无成功发布记录。'"
                  type="warning"
                  :closable="false"
                />
                <div class="service-facts">
                  <div>
                    <span>当前规格</span><b>修订 {{ record.revision }}</b>
                  </div>
                  <div>
                    <span>已发布修订</span
                    ><b>{{
                      record.deployed_revision
                        ? `修订 ${record.deployed_revision}`
                        : record.deployed_revision_id ? "修订号未取得"
                        : "尚未发布"
                    }}</b>
                  </div>
                  <div>
                    <span>{{ imageOnly ? '纳管容器' : '目标规模' }}</span>
                    <b>{{ imageOnly ? record.spec?.target?.container : workloadKind === 'DaemonSet' ? '按节点调度' : record.spec?.replicas == null ? '继承环境规格' : record.spec.replicas + ' 个副本' }}</b>
                  </div>
                  <div>
                    <span>最近发布</span
                    ><RouterLink
                      v-if="record.latest_deployment_id"
                      :to="`/releases/${record.latest_deployment_id}`"
                      >#{{ record.latest_deployment_id }}</RouterLink
                    ><b v-else>尚未发布</b>
                  </div>
                </div>
                <h3 class="detail-section-title">部署目标与 XAC 标识</h3>
                <el-descriptions :column="1" border>
                  <el-descriptions-item label="集群 / 命名空间">{{ record.cluster_name }} / {{ record.namespace_name }}</el-descriptions-item>
                  <el-descriptions-item label="工作负载">{{ workloadKind }}<template v-if="imageOnly"> / {{ record.spec?.target?.name }}</template></el-descriptions-item>
                  <el-descriptions-item v-if="record.origin_du || record.real_du_name" label="XAC 部署单元">
                    {{ [record.origin_du, record.real_du_name].filter(Boolean).join(' → ') }}
                  </el-descriptions-item>
                  <el-descriptions-item v-if="record.config_delivery_profile" label="配置交付模式">
                    {{ configDeliveryProfileLabel(record.config_delivery_profile) }}
                  </el-descriptions-item>
                  <el-descriptions-item v-if="record.lifecycle_mode" label="生命周期模式">{{ lifecycleModeLabel(record.lifecycle_mode) }}</el-descriptions-item>
                  <el-descriptions-item label="最近发布单的镜像"
                    ><span class="mono">{{
                      record.latest_image || "暂无发布镜像"
                    }}</span></el-descriptions-item
                  ><el-descriptions-item label="创建时间">{{
                    formatValue("created_at", record.created_at)
                  }}</el-descriptions-item
                  ><el-descriptions-item label="更新时间">{{
                    formatValue("updated_at", record.updated_at)
                  }}</el-descriptions-item></el-descriptions
                >
                <div class="table-actions">
                  <el-button v-if="canReadRuntime" type="primary" plain @click="tab = imageOnly ? 'live-config' : 'runtime'">{{ imageOnly ? '查看线上配置' : '查看运行状态' }}</el-button>
                  <el-button v-if="imageOnly && canReadRuntime" @click="tab = 'runtime'">查看运行状态</el-button>
                  <el-button v-if="record.mode !== 'image_only' && can('service.config')" @click="configs"
                    >{{ boundUnit ? '部署单元配置' : '维护应用配置' }}</el-button
                  ><el-button
                    v-if="
                      session.scoped('project', record.project_id, 'build.run')
                    "
                    @click="
                      router.push({
                        path: '/build',
                        query: {
                          project_id: record.project_id,
                          app_id: record.app_id,
                          environment_id: record.environment_id || undefined,
                        },
                      })
                    "
                    >为此应用构建</el-button
                  ><el-button
                    v-if="session.can('resource.view')"
                    @click="
                      router.push({
                        path: '/resources',
                        query: {
                          environment_id: record.environment_id,
                          project_id: record.project_id,
                          app_id: record.app_id,
                          service_id: id,
                        },
                      })
                    "
                    >查看关联资源</el-button
                  >
                </div>
              </template>
              <template v-else-if="overviewSub === 'spec'">
                <div class="spec-intro">
                  <div><h3 class="detail-section-title">{{ imageOnly ? '镜像纳管范围' : '部署规格' }}</h3>
                    <p>{{ imageOnly ? '此修订记录发布所指向的集群对象和容器。' : boundUnit ? '这里展示当前修订。可在部署单元查看参数来源和继承值，最终下发内容可在工作负载与清单核对。' : '这里展示当前修订。修改后保存为新修订，发布成功后应用到集群。' }}</p></div>
                  <RouterLink v-if="boundUnit && canReadRuntime" :to="environmentLink('config', 'unit')">查看部署单元参数与来源</RouterLink>
                  <el-button v-else-if="canEditSpec && !editingSpec" @click="editingSpec=true">编辑规格</el-button>
                  <el-button v-else-if="imageOnly && canReadRuntime" @click="tab='runtime'">查看运行状态</el-button>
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
                  <div v-if="imageOnly && canReadRuntime" class="mt-16">
                    <h3 class="detail-section-title mb-12">线上自动获取的配置概览</h3>
                    <ServiceLiveConfig :service-id="id" compact />
                  </div>
                  <details v-if="!imageOnly" class="all-spec"><summary>查看完整规格详情</summary><ServiceSpecSummary :record="record" expanded /></details>
                </template>
              </template>
              <ServiceRevisions
                v-else
                :id="id"
                :current="record.current_revision_id"
                :deployed="record.deployed_revision_id"
              />
            </div></el-tab-pane
          >
          <el-tab-pane v-if="record.mode!=='image_only'" label="工作负载与清单" name="manifest" lazy
            ><WorkloadManifest
              v-if="record.environment_id"
              :environment-id="Number(record.environment_id)"
              :unit="record"
            />
            <div v-else v-loading="manifestLoading" class="stack">
              <el-alert
                title="预览清单不代表已发布。敏感内容仅在下发时注入，真实发布固定镜像摘要。"
                type="info"
                :closable="false"
              />
              <div class="filter-bar">
                <template v-if="can('service.config')">
                  <el-input
                    v-model="dryImage"
                    placeholder="用于校验的完整镜像地址"
                    aria-label="校验镜像"
                  /><el-button
                    :disabled="!dryImage.trim()"
                    :loading="busy"
                    @click="dryRun"
                    >服务端 Dry-run</el-button
                  >
                </template>
                <el-button :disabled="!manifest?.objects?.length" @click="copyManifest">复制清单</el-button>
              </div>
              <el-alert
                v-if="manifest?.validated === true"
                title="服务端 Dry-run 校验通过"
                type="success"
                show-icon
                :closable="false"
              />
              <el-alert
                v-else-if="manifest?.validated === false"
                :title="manifest.message || '服务端 Dry-run 校验未通过'"
                type="error"
                show-icon
                :closable="false"
              >
                <ul v-if="manifest.diagnostics?.length" class="diag-list">
                  <li v-for="(d, idx) in manifest.diagnostics" :key="idx">
                    <strong v-if="d.object">{{ d.object }}：</strong>{{ d.message || JSON.stringify(d) }}
                  </li>
                </ul>
              </el-alert>
              <pre class="code">{{
                JSON.stringify(manifest?.objects || [], null, 2)
              }}</pre>
            </div></el-tab-pane
          >
          <el-tab-pane v-if="record.mode!=='image_only'" label="资源绑定与配置" name="config" lazy
            ><div class="stack">
              <nav class="section-menu is-pill" aria-label="配置子视图切换">
                <button type="button" :aria-current="configSub === 'bindings' ? 'true' : undefined" @click="configSub = 'bindings'">资源绑定</button>
                <button type="button" :aria-current="configSub === 'artifact' ? 'true' : undefined" @click="configSub = 'artifact'">配置制品</button>
                <button type="button" :aria-current="configSub === 'effective' ? 'true' : undefined" @click="configSub = 'effective'">有效配置</button>
              </nav>
              <template v-if="configSub === 'bindings'">
                <RouterLink v-if="boundUnit" :to="environmentLink('units', 'units')">前往环境资源绑定</RouterLink>
                <el-alert v-else
                  title="只允许绑定平台共享资源，或当前环境、命名空间的资源。使用别名可在配置中通过 ${别名.属性} 引用。"
                  type="info"
                  :closable="false"
                /><el-form
                  v-if="!boundUnit && can('service.config') && session.can('resource.view')"
                  label-position="top"
                  :disabled="busy"
                  class="binding-form"
                  ><el-form-item label="资源"
                    ><el-select
                      v-model="resource"
                      filterable
                      placeholder="选择当前环境可用资源"
                      aria-label="绑定资源"
                      ><el-option
                        v-for="r in available"
                        :key="r.id"
                        :value="r.id"
                        :label="`${r.name} · ${r.scope_name}`" /></el-select></el-form-item
                  ><el-form-item label="绑定别名（可选）"
                    ><el-input
                      v-model="alias"
                      aria-label="绑定别名"
                      placeholder="例如 DATABASE"
                      maxlength="63" /></el-form-item
                  ><el-button :disabled="!resource" :loading="busy" @click="bind"
                    >绑定资源</el-button
                  ></el-form
                ><el-table :data="bound" empty-text="此服务还没有绑定资源"
                  ><el-table-column prop="name" label="资源" /><el-table-column
                    prop="type"
                    label="类型"
                  /><el-table-column
                    prop="alias"
                    label="引用别名"
                  /><el-table-column prop="parent_name" label="取值上级"/><el-table-column label="创建依赖"><template #default="{row}">{{row.dependency_names?.join('、')||'—'}}</template></el-table-column><el-table-column prop="version" label="当前引用版本"/><el-table-column fixed="right" label="操作" width="160"
                    ><template #default="{ row }"
                      ><el-button
                        v-if="session.can('resource.view')"
                        link
                        type="primary"
                        @click="
                          router.push({
                            path: '/resources',
                            query: { environment_id: record.environment_id, service_id: id, q: row.name },
                          })
                        "
                        >查看</el-button
                      ><el-button
                        v-if="!boundUnit && can('service.config')"
                        link
                        type="danger"
                        @click="unbind(row)"
                        >解除绑定</el-button
                      ></template
                    ></el-table-column
                  ></el-table
                >
              </template>
              <ServiceConfigArtifact v-else-if="configSub === 'artifact'" :service-id="id" @saved="load" />
              <template v-else>
                <div class="table-actions">
                  <el-button v-if="can('service.config')" @click="configs"
                    >{{ boundUnit ? '部署单元配置' : '维护服务配置' }}</el-button
                  ><el-button
                    v-if="
                      record.environment_id &&
                      session.can('environment.config', 'namespace.view')
                    "
                    @click="
                      router.push({
                        path: '/configs',
                        query: {
                          scope_type: 'environment',
                          scope_id: record.environment_id,
                        },
                      })
                    "
                    >查看环境配置</el-button
                  >
                </div>
                <EffectiveConfig :endpoint="`/api/services/${id}/effective-config`" />
              </template>
            </div></el-tab-pane
          >
          <el-tab-pane v-if="canReadRuntime" label="线上配置与漂移" name="live-config" lazy
            ><div class="stack">
              <nav class="section-menu is-pill" aria-label="线上配置视图切换">
                <button type="button" :aria-current="liveSub === 'config' ? 'true' : undefined" @click="liveSub = 'config'">线上实时配置</button>
                <button type="button" :aria-current="liveSub === 'drift' ? 'true' : undefined" @click="liveSub = 'drift'">配置漂移检测</button>
              </nav>
              <ServiceLiveConfig v-if="liveSub === 'config'" :service-id="id" />
              <ServiceLiveDrift v-else :service-id="id" />
            </div></el-tab-pane
          >
          <el-tab-pane v-if="canReadRuntime" label="运行状态" name="runtime" lazy>
            <ServiceRuntime :runtime="runtime" :loading="runtimeLoading" :error="runtimeError" :error-code="runtimeCode"
              :updated="runtimeUpdated" v-model:auto-refresh="runtimeAutoRefresh" @refresh="loadTab" />
          </el-tab-pane>
          <el-tab-pane label="发布与回滚" name="release" lazy
            ><div class="table-actions mb-16">
              <el-button
                v-if="can('service.deploy') && session.user?.deploy_enabled && !inventoryOnly"
                type="primary"
                :disabled="unavailableResources"
                @click="publishing = id"
                >选择版本发布</el-button
              ><el-button
                v-if="can('service.operate') && session.user?.deploy_enabled"
                :disabled="busy || !record.deployed_revision_id"
                @click="operation('restart')"
                >重新发布</el-button
              >
            </div>
            <el-alert
              v-if="!session.user?.deploy_enabled"
              title="发布模块未启用"
              type="info"
              :closable="false"
            /><DataTable
              v-else
              ref="history"
              endpoint="/api/deployments"
              :params="{ service_id: id }"
              :columns="[
                { field: 'id', title: '发布编号', minWidth: 90 },
                { field: 'image', title: '镜像', minWidth: 250 },
                { field: 'status', title: '状态' },
                { field: 'operator', title: '提交人' },
                { field: 'created_at', title: '时间', minWidth: 180 },
              ]"
              ><template #actions="{ row }"
                ><el-button
                  link
                  type="primary"
                  @click="router.push(`/releases/${row.id}`)"
                  >详情</el-button
                ><el-button
                  v-if="row.status === 'verifying' && (row.can_abort_rollout || can('service.operate'))"
                  link
                  type="danger"
                  :disabled="busy"
                  @click="abortRollout(row.id)"
                  >中止滚动</el-button
                ><el-tag
                  v-if="row.id === record.active_deployment_id"
                  size="small"
                  type="success"
                  effect="plain"
                  >当前生效</el-tag
                ><el-button
                  v-else-if="row.status === 'success' && can('service.rollback')"
                  link
                  type="warning"
                  :disabled="busy"
                  @click="
                    rollbackDeployment = row.id
                  "
                  >回滚到此</el-button
                ></template
              ></DataTable
            ></el-tab-pane
          >
        </el-tabs>
      </section></template
    ><DeploymentDialog
      :service-id="publishing"
      :job-id="Number(route.query.job_id) || undefined"
      @close="publishing = undefined"
    />
    <RollbackDialog v-if="rollbackDeployment" :service-id="id" :deployment-id="rollbackDeployment" @close="rollbackDeployment = undefined" />
  </div>
</template>
<style scoped>
.service-title {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}
.service-title h1 {
  margin: 0;
  font-size: 22px;
}
.service-detail .panel-heading p {
  margin: 10px 0 0;
  font-size: 12px;
}
.service-facts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  padding: 16px 20px;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border-light);
  border-radius: 8px;
}
.service-facts > div {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.service-facts span {
  font-size: 12px;
  color: var(--hi-text-3);
}
.service-facts b {
  font-size: 16px;
  font-weight: 500;
  color: var(--hi-text-1);
  overflow-wrap: anywhere;
}
.detail-section-title {margin:0;font-size:16px;color:var(--hi-text-1)}
.spec-intro {display:flex;align-items:center;justify-content:space-between;gap:14px;flex-wrap:wrap;margin:0 0 16px}
.spec-intro p {font-size:13px;line-height:1.6;color:var(--hi-text-2);margin:4px 0 0}
.all-spec {margin-top:16px;border-top:1px solid var(--hi-border);padding-top:12px}
.all-spec summary {cursor:pointer;color:var(--el-color-primary);font-size:13px}
.all-spec[open] summary {margin-bottom:16px}
.service-tabs :deep(.el-descriptions__label) {width:148px}
@media(max-width:600px){.service-tabs :deep(.el-descriptions__label){width:100px}.record-heading .table-actions{flex-wrap:wrap}}
.binding-form {
  display: grid;
  grid-template-columns: 2fr 1fr auto;
  gap: 16px;
  align-items: end;
}
.binding-form :deep(.el-form-item) {
  margin: 0;
}
.service-tabs :deep(.el-tabs__item) {
  font-size: 13px;
}
.service-tabs :deep(.hi-card) {
  padding: 0;
  border: 0;
}
.mono {
  overflow-wrap: anywhere;
}
.diag-list {
  margin: 6px 0 0;
  padding-left: 18px;
}
@media (max-width: 900px) {
  .service-facts {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .binding-form {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 767px) {
  .service-detail .panel-heading {
    align-items: flex-start;
    flex-direction: column;
  }
  .service-title h1 {
    font-size: 19px;
  }
}
</style>
