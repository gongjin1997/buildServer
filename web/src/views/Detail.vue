<script setup lang="ts">
import { loadWorkspaceRecord } from "@/composables/useWorkspace";
import { useWorkspaceStore } from "@/stores/workspace";
import ExecutionOutput from "@/components/ExecutionOutput.vue";
import ContextTrail from "@/components/ContextTrail.vue";
import StatusTag from "@/components/StatusTag.vue";
import RemovedObjects from "@/components/RemovedObjects.vue";
import RollbackDialog from "@/components/RollbackDialog.vue";
import ReleasePlanPreview from "@/components/ReleasePlanPreview.vue";
import { formatValue, formatBytes, errorMessage } from "@/domain/format";
import { clone } from "@/domain/forms";
import PageHeader from "@/components/PageHeader.vue";
import type { LegacyFields } from "@/api/legacy"
import { computed, onMounted, onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage as message } from "element-plus";
import { api, fetchAll } from "@/api/http";
import { useSession } from "@/stores/session";
import { confirmAction, useDraft, usePolling } from "@/composables/workflow";
import { catchUpDelay, createLogTail } from "@/composables/logTail";
import { entities } from "@/domain/entities";
import Fields, { type Field } from "@/components/Fields.vue";
import ConfigEntries from "@/components/ConfigEntries.vue";
import ClusterSnapshotDialog from "@/components/ClusterSnapshotDialog.vue";
import { entryPayload, editableEntries } from "@/domain/configuration";
import { requestId } from "@/domain/request-id";
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  entity = computed(() => route.params.environmentId ? "namespaces" : route.path.split("/")[1] || ""),
  id = computed(() => Number(route.params.id)),
  record = ref<LegacyFields>({}),
  draft = ref<LegacyFields>({}),
  error = ref(""),
  busy = ref(false),
  loading = ref(false),

  ingressResources = ref<LegacyFields[]>([]);
const tab = computed({
  get: () => String(route.query.tab || "overview"),
  set: (value: string) => { void router.replace({ query: { ...route.query, tab: value } }) },
});
const { clean } = useDraft(draft);
const endpoint = computed(() =>
  entity.value === "environments"
    ? "/api/environments"
    : entities[entity.value]?.endpoint || `/api/${entity.value}`,
);
let detailController: AbortController | undefined;
onBeforeUnmount(() => detailController?.abort());
async function load(signal?: AbortSignal) {
  const data = await loadWorkspaceRecord<LegacyFields & { environment_id?: number }>(`${endpoint.value}/${id.value}`, Number(route.params.environmentId), signal);
  if (signal?.aborted) return;
  record.value = data;
  if (entity.value === "presets") {
    draft.value = clone(record.value);
    draft.value.profile_template ||= {};
    for (const set of draft.value.default_config_sets || [])
      set.entries = editableEntries(set.entries || [], set.kind);
  }
  clean();
}
const logTail = createLogTail();
const { text: log, trimmed: logTrimmed } = logTail;
const activeStatuses = ["queued", "running", "pending_approval", "applying", "verifying", "uploading"];
function pullLog(signal?: AbortSignal) {
  return logTail.pull(`${endpoint.value}/${id.value}/log`, signal);
}
function nextPollDelay(moreLog: boolean): boolean | number {
  if (moreLog) return catchUpDelay;
  if (!activeStatuses.includes(record.value.status)) return false;
  if (record.value.status === "pending_approval") return 20000;
  return 3000;
}
const polling = usePolling(async (signal) => {
  if (entity.value !== "jobs" && entity.value !== "releases") return false;
  const nextRecord = await api.get<LegacyFields>(`${endpoint.value}/${id.value}`, {}, signal);
  if (signal.aborted) return false;
  record.value = nextRecord;
  const moreLog = await pullLog(signal);
  if (signal.aborted) return false;
  return nextPollDelay(moreLog);
}, 3000, { immediate: false, backoff: true });
const canCancelJob = computed(() => {
  const r = record.value;
  if (entity.value !== "jobs" || !["queued", "uploading", "running"].includes(r.status) || r.cancel_requested) {
    return false;
  }
  if (r.project_id != null) {
    return session.scoped("project", r.project_id, "job.cancel") ||
      ((r.created_by == null || r.created_by === session.user?.id) && session.scoped("project", r.project_id, "job.cancel.own"));
  }
  return session.can("job.cancel", "job.cancel.own");
});
const canReconcileJob = computed(() => {
  const r = record.value;
  if (entity.value !== "jobs" || r.status !== "unknown") return false;
  return r.project_id != null ? session.scoped("project", r.project_id, "build.run") : session.can("build.run");
});
async function initialize() {
  detailController?.abort();
  detailController = new AbortController();
  const current = detailController;
  polling.stop();
  loading.value = true;
  record.value = {};
  draft.value = { profile: {}, ingress: {}, policy: {} };
  approvalComment.value = "";
  resolveComment.value = "";
  error.value = "";
  logTail.reset();
  try {
    await load(current.signal);
    if (current.signal.aborted) return;
    if (["jobs", "releases"].includes(entity.value)) {
      const moreLog = await pullLog(current.signal);
      if (current.signal.aborted) return;
      if (nextPollDelay(moreLog)) polling.start();
    }

    if (entity.value === "namespaces") {
      const p = await api.get<LegacyFields>(`/api/namespaces/${id.value}/profile`, {}, current.signal);
      if (current.signal.aborted) return;
      draft.value = {
        ...p,
        ingress: p.ingress || {},
        profile: p.profile || {},
        policy: record.value.policy || {},
      };
      ingressResources.value = (
        await fetchAll<LegacyFields>("/api/resources", { environment_id: record.value.environment_id }, current.signal)
      ).filter(
        (r) =>
          r.scope_type === "platform" ||
          (r.scope_type === "namespace" && r.scope_id === id.value) ||
          (r.scope_type === "environment" && r.scope_id === record.value.environment_id),
      );
      clean();
    }
  } catch (e) {
    if (!current.signal.aborted) error.value = e instanceof Error ? e.message : "加载失败";
  } finally { if (!current.signal.aborted) loading.value=false; }
}
onMounted(initialize);
watch([entity, id], initialize);
const operationKeys = new Map<string, string>();
async function action(path: string, data: LegacyFields = {}) {
  if (busy.value) return;
  if(path.endsWith('/reject')&&!String(data.comment||'').trim()){error.value='请填写拒绝原因';return}
  if(path.endsWith('/resolve')&&!String(data.comment||'').trim()){error.value='请填写核对结论';return}
  const current = detailController;
  const cancellingRelease = entity.value === "releases" && path.endsWith("/cancel");
  busy.value = true;
  try {
    const confirmed = cancellingRelease
      ? await confirmAction(`取消发布 #${id.value}？`, "集群开始写入之前可以取消。取消后可重新提交发布。")
      : path.endsWith("/abort-rollout")
        ? await confirmAction(`中止滚动验证 #${id.value}？`, "适用于卡在镜像拉取失败或反复重启的发布单。中止后将标记发布失败并释放锁，便于立即回滚或重新发布。")
        : path.endsWith("/resolve")
          ? await confirmAction(`将发布 #${id.value} 标记为失败？`, "请确认已在集群中核对过已写入的对象。标记后当前生效发布保持不变，可直接回滚或重新发布。")
          : await confirmAction("确认此操作？", "操作将记录到审计日志。");
    if (!confirmed || current?.signal.aborted) return;
    error.value = "";
    const operation = path + JSON.stringify(data);
    const key = operationKeys.get(operation) || requestId();
    operationKeys.set(operation, key);
    await api.post(path, data, { "Idempotency-Key": key });
    operationKeys.delete(operation);
    window.dispatchEvent(new Event("swr-v4:inbox-changed"));
    if (current?.signal.aborted) return;
    message.success(cancellingRelease ? "发布已取消" : "操作已提交");
    await initialize();
  } catch (e) {
    if (current?.signal.aborted) return;
    if (cancellingRelease && [0, 409].includes((e as { status?: number })?.status ?? -1)) {
      // The worker may have progressed, or the response may have been lost.
      await initialize();
      if (!path.startsWith(endpoint.value + "/" + id.value + "/")) return;
      if (record.value.status === "cancelled") {
        window.dispatchEvent(new Event("swr-v4:inbox-changed"));
        message.success("发布已取消");
        return;
      }
    }
    error.value = e instanceof Error ? e.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function saveProfile() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.put(`/api/namespaces/${id.value}/profile`, {
      profile: draft.value.profile,
      ingress: draft.value.ingress || {},
      base_version: draft.value.version,
    });
    clean();
    useWorkspaceStore().invalidate();
    await initialize();
    message.success("部署档案已保存");
  } catch (e) {
    error.value = errorMessage(e, "保存部署档案失败");
  } finally {
    busy.value = false;
  }
}
async function savePolicy() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await api.put(`/api/namespaces/${id.value}` + (route.params.environmentId ? '?environment_id='+route.params.environmentId : ''), {
      name: record.value.name,
      tier: record.value.tier,
      cluster_id: record.value.cluster_id,
      environment_id: record.value.environment_id,
      policy: draft.value.policy,
    });
    clean();
    useWorkspaceStore().invalidate();
    await initialize();
    message.success("发布策略已保存");
  } catch (e) {
    error.value = errorMessage(e, "保存发布策略失败");
  } finally {
    busy.value = false;
  }
}
async function savePreset() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const body = {
      ...draft.value,
      base_version: record.value.version,
      default_config_sets: (draft.value.default_config_sets || []).map((set: LegacyFields) => ({
        ...set,
        entries: entryPayload(set.entries || [], set.kind),
      })),
    };
    await api.put(`/api/presets/${id.value}`, body);
    clean();
    useWorkspaceStore().invalidate();
    await load();
    message.success("预置新版本已保存");
  } catch (e) {
    error.value = errorMessage(e, "保存预置版本失败");
  } finally {
    busy.value = false;
  }
}

const importSource = ref(""),
  importAnalysis = ref<LegacyFields | null>(null),
  importResults = ref<LegacyFields[]>([]),
  importApps = ref<{ label: string; value: string | number }[]>([]);
async function analyzeImport() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    importAnalysis.value = await api.post<LegacyFields>(`/api/namespaces/${id.value}/imports/analyze`, {
      source: importSource.value,
    });
    const context = await useWorkspaceStore().ensure()
    const assignedProjects = new Set(context.project_namespaces.filter(link => link.namespace_id === id.value).map(link => link.project_id))
    importApps.value = context.apps.filter(app => assignedProjects.has(app.project_id)).map(app => ({label: app.name, value: app.id}));
    importResults.value = [];
  } catch (e) {
    error.value = errorMessage(e, "分析工作负载失败");
  } finally {
    busy.value = false;
  }
}
async function applyImport() {
  if (busy.value || !importAnalysis.value) return;
  const selections = importAnalysis.value.items
    .filter((r: LegacyFields) => r.app_id)
    .map((r: LegacyFields) => ({
      name: r.name,
      kind: r.kind,
      app_id: r.app_id,
      container: r.container || r.containers[0]?.name,
    }));
  if (!selections.length) {
    error.value = "请至少为一个工作负载选择关联应用";
    return;
  }
  if (!(await confirmAction("登记所选工作负载？", "只登记纳管关系，不修改线上对象。")))
    return;
  busy.value = true;
  error.value = "";
  try {
    const result = await api.post<LegacyFields>(`/api/namespaces/${id.value}/imports/apply`, {
      source: importSource.value,
      source_hash: importAnalysis.value.source_hash,
      selections,
    });
    importResults.value = result.items;
    useWorkspaceStore().invalidate();
  } catch (e) {
    error.value = errorMessage(e, "导入工作负载失败");
  } finally {
    busy.value = false;
  }
}
watch(importSource, () => {
  importAnalysis.value = null;
  importResults.value = [];
});
const profileKey = computed(() => entity.value === "presets" ? "profile_template" : "profile");
const profileDefaults = computed({
  get: () => draft.value[profileKey.value]?.defaults || {},
  set: (v) => {
    draft.value[profileKey.value] = { ...draft.value[profileKey.value], defaults: v };
  },
});
const deploymentDefaults: Field[] = [
  { key: "replicas", label: "默认副本", type: "number", min: 0 },
  { key: "cpu_request", label: "CPU 请求" },
  { key: "cpu_limit", label: "CPU 上限" },
  { key: "memory_request", label: "内存请求" },
  { key: "memory_limit", label: "内存上限" },
];
const profileNaming = computed({
  get: () => draft.value.profile?.naming || {},
  set: (v) => {
    draft.value.profile = { ...draft.value.profile, naming: v };
  },
});
const profileSchedule = computed({
  get: () => draft.value.profile?.scheduling || {},
  set: (v) => {
    draft.value.profile = { ...draft.value.profile, scheduling: v };
  },
});
const approvalComment=ref('');
const rollbackId = ref<number>();
const releaseList = computed(() => {
  const previous = router.options?.history.state?.releaseList
  return typeof previous === 'string' && /^\/releases(?:\?|$)/.test(previous) ? previous : '/releases'
});
const resolveComment=ref('');
const snapshotOpen=ref(false);
const overview=computed(()=>Object.entries(record.value).filter(([k,v])=>!['spec_json','policy_json','profile_json','error','dockerfile'].includes(k)&&typeof v!=='object'));
</script>
<template><div class="stack record-page" :class="{ 'collection-page': !record.id && !record.code }" v-loading="loading">
  <PageHeader :title="String(route.meta?.title || '记录')" :object-heading="true" :refresh="initialize" />
  <section class="hi-card record-heading"><div class="panel-heading"><div class="record-title">
    <h1>{{ record.name || (String(route.meta?.title || (entity==='jobs'?'构建任务':entity==='releases'?'发布详情':'记录'))+' #'+id) }}</h1>
    <StatusTag v-if="record.status" :status="record.status"/><span v-if="record.version" class="muted">版本 {{record.version}}</span></div><div class="table-actions">
    <el-button v-if="entity==='namespaces' && record.id && session.scoped('namespace', id, 'namespace.view')" plain @click="snapshotOpen = true">采集 CCE 现状</el-button>
    <el-button v-if="entity==='namespaces' && record.environment_id" @click="router.push({path:'/environments/'+record.environment_id,query:{tab:'resources',panel:'namespaces'}})">返回所属环境</el-button><el-button v-else @click="router.push(entity==='presets' ? '/templates?tab=presets' : '/'+entity)">返回列表</el-button>
  </div></div></section>
  <el-alert v-if="error||polling.error.value" :title="error||polling.error.value" type="error" show-icon :closable="false"><el-button link @click="initialize">重试</el-button></el-alert>
  <template v-if="record.id || record.code">
<section v-if="entity==='namespaces'" class="hi-card">
    <el-tabs v-model="tab">
      <el-tab-pane name="overview" label="部署档案"><div class="stack">
        <el-alert title="保存档案后才能创建托管服务。默认容量、命名、调度与镜像拉取凭据由档案集中管理。" type="info" :closable="false"/>
        <Fields :disabled="!session.scoped('namespace',id,'environment.config')" v-model="profileDefaults" :fields="deploymentDefaults" />
        <Fields :disabled="!session.scoped('namespace',id,'environment.config')" v-model="profileNaming" :fields="Object.keys(profileNaming).map(key=>({key,label:`${key} 命名模板`}))"/>
        <Fields :disabled="!session.scoped('namespace',id,'environment.config')" v-model="profileSchedule" :fields="[{key:'node_pool',label:'节点池'},{key:'node_pool_label',label:'节点池标签'},{key:'anti_affinity',label:'反亲和',type:'boolean'},{key:'anti_affinity_mode',label:'反亲和方式',type:'select',options:[{label:'尽量分散（推荐）',value:'preferred'},{label:'必须分散（滚动时先停一个实例）',value:'required'}]},{key:'zone_spread',label:'可用区分散',type:'boolean'},{key:'zone_spread_mode',label:'可用区分散方式',type:'select',options:[{label:'尽量分散（推荐）',value:'preferred'},{label:'必须分散（缺少可用区标签时无法调度）',value:'required'}]}]"/>
        <Fields :disabled="!session.scoped('namespace',id,'environment.config')" v-model="draft.profile" :fields="[{key:'image_pull_secret',label:'镜像拉取 Secret'},{key:'ingress_class',label:'通用 IngressClass',help:'未绑定 ELB 时使用'}]"/>
        <Fields :disabled="!session.scoped('namespace',id,'environment.config')" v-model="draft.ingress" :fields="[{key:'elb',label:'命名空间 ELB',type:'select',options:ingressResources.filter(r=>r.type==='elb').map(r=>({label:r.name,value:r.id}))},{key:'certificates',label:'ELB 证书',type:'select',multiple:true,options:ingressResources.filter(r=>r.type==='elb_certificate').map(r=>({label:r.name,value:r.id}))}]"/>
        <div class="form-actions"><el-button v-if="session.scoped('namespace',id,'environment.config')" type="primary" :loading="busy" @click="saveProfile">保存档案</el-button></div>
      </div></el-tab-pane>
      <el-tab-pane name="policy" label="发布策略"><Fields :disabled="!session.scoped('namespace', id, 'cluster.manage')" v-model="draft.policy" :fields="[{key:'require_approval',label:'需要审批',type:'boolean'},{key:'require_admin_approval',label:'需要平台管理员确认',type:'boolean'},{key:'min_approvals',label:'最少审批人数',type:'number',min:1,max:5},{key:'rollout_timeout',label:'就绪超时（秒）',type:'number',min:60,max:3300},{key:'hpa_enabled',label:'允许 HPA',type:'boolean'},{key:'max_replicas',label:'最大副本数',type:'number',min:1,max:1000}]"/><div class="form-actions"><el-button v-if="session.scoped('namespace', id, 'cluster.manage')" type="primary" :loading="busy" @click="savePolicy">保存策略</el-button></div></el-tab-pane>
      <el-tab-pane v-if="session.scoped('namespace',id,'service.create')" name="import" label="导入已有工作负载"><div class="stack">
        <el-alert title="粘贴 kubectl 导出的 YAML，选择应用与容器，登记为纳管服务。不会修改线上配置对象。" type="info" :closable="false"/>
        <el-input v-model="importSource" type="textarea" :rows="12" placeholder="apiVersion: apps/v1 ..." aria-label="工作负载 YAML"/>
        <el-button :loading="busy" :disabled="!importSource.trim()" @click="analyzeImport">分析文档</el-button>
        <div v-for="item in importAnalysis?.items||[]" :key="item.kind + '/' + item.name" class="filter-bar"><span>{{item.kind}} / {{item.name}}</span><el-select v-model="item.app_id" placeholder="选择关联应用" clearable><el-option v-for="o in importApps" :key="o.value" :value="o.value" :label="o.label"/></el-select><el-select v-model="item.container" placeholder="选择容器"><el-option v-for="c in item.containers" :key="c.name" :value="c.name" :label="c.name"/></el-select></div>
        <el-button v-if="importAnalysis" type="primary" :loading="busy" @click="applyImport">确认导入</el-button><el-alert v-for="result in importResults" :key="result.kind + '/' + result.name" :type="result.status==='created'?'success':'error'" :title="`${result.name}：${result.status==='created'?'已登记':result.message}`" :closable="false"/>
      </div></el-tab-pane>
    </el-tabs>
  </section>
  <section v-else-if="entity==='jobs'||entity==='releases'" class="hi-card stack">
    <ContextTrail :record="record"/>
    <el-alert v-if="record.error" :title="record.error" type="error" :closable="false"/>
    <el-descriptions :column="1" border><el-descriptions-item label="发起人">{{record.operator}}</el-descriptions-item><el-descriptions-item label="版本 / 操作">{{record.new_tag||formatValue('kind', record.kind)}}</el-descriptions-item><el-descriptions-item v-if="record.config_artifact" label="固定配置制品">{{record.config_artifact.version}} · <code>{{record.config_artifact.digest}}</code></el-descriptions-item><el-descriptions-item label="镜像摘要"><span class="mono">{{record.digest||'—'}}</span></el-descriptions-item><el-descriptions-item v-if="record.source_image" label="构建产物"><span class="mono">{{record.source_image}}</span></el-descriptions-item><el-descriptions-item v-if="record.image" :label="entity==='jobs'?'推送镜像':'目标镜像'"><span class="mono">{{record.image}}</span></el-descriptions-item><el-descriptions-item v-if="record.registry_version!=null" label="固定仓库版本">{{ record.registry_name || (record.registry_id ? '仓库 #'+record.registry_id : '原平台仓库') }} · v{{record.registry_version}}</el-descriptions-item><el-descriptions-item v-if="record.cluster_version" label="执行集群">{{record.cluster_name}} · v{{record.cluster_version}} / {{record.namespace_name}}</el-descriptions-item><el-descriptions-item v-if="session.global('audit.view')" label="操作追溯"><RouterLink :to="{path:'/audit',query:{object_type:entity==='jobs'?'build':'deployment',object_id:id}}">查看操作审计</RouterLink></el-descriptions-item></el-descriptions>
    <RemovedObjects v-if="entity==='releases'" :objects="record.removed_objects" :pending="record.status==='pending_approval'" />
    <ReleasePlanPreview v-if="entity === 'releases' && record.release_plan" :plan="record.release_plan" />
    <template v-if="entity==='jobs' && record.build_profile==='erp'">
      <el-descriptions class="erp-job-details" title="构建输入" :column="1" border>
        <el-descriptions-item label="构建环境">{{ record.environment_name }} · v{{ record.environment_version }}</el-descriptions-item>
        <el-descriptions-item label="实际构建方式">{{ record.mode === 'full' ? '全量构建' : '累加构建' }} · {{ record.platform }}</el-descriptions-item>
        <el-descriptions-item label="环境基础镜像"><code>{{ record.root_base_image }}</code><br /><code>{{ record.root_base_digest }}</code></el-descriptions-item>
        <el-descriptions-item label="实际基线">
          <code>{{ record.base_image }}</code>
          <RouterLink v-if="record.base_job_id" :to="`/jobs/${record.base_job_id}`">基线任务 #{{ record.base_job_id }}</RouterLink>
        </el-descriptions-item>
        <el-descriptions-item label="拉取连接">{{ record.base_registry_name }} · v{{ record.base_registry_version }}</el-descriptions-item>
        <el-descriptions-item v-for="file in record.files || []" :key="file.name" label="制品">
          {{ file.name }} · {{ formatBytes(file.size) }}<br /><code>{{ file.digest }}</code>
        </el-descriptions-item>
      </el-descriptions>
      <el-alert v-for="note in record.notes || []" :key="note" :title="note" type="info" :closable="false" />
    </template>
    <el-alert v-if="entity==='jobs' && record.status==='running' && record.cancel_requested" title="正在取消构建" type="info" :closable="false" />
    <div class="table-actions"><el-button v-if="canCancelJob" type="danger" :loading="busy" @click="action(`/api/jobs/${id}/cancel`)">取消构建</el-button>
      <el-button v-if="canReconcileJob" type="primary" :loading="busy" @click="action(`/api/jobs/${id}/reconcile`)">核对仓库结果</el-button>
      <template v-if="entity==='releases'&&record.status==='pending_approval'&&(record.can_approve||record.can_reject)"><el-input v-model="approvalComment" class="approval-comment-input" placeholder="审批意见（拒绝时必填）" aria-label="审批意见" maxlength="2000"/><el-button v-if="record.can_approve" type="primary" :loading="busy" @click="action(`/api/deployments/${id}/approve`,{comment:approvalComment})">批准</el-button><el-button v-if="record.can_reject" type="danger" :loading="busy" @click="action(`/api/deployments/${id}/reject`,{comment:approvalComment})">拒绝</el-button></template>
      <el-button v-if="entity === 'releases' && record.can_resume" type="primary" :loading="busy" @click="action(`/api/deployments/${id}/resume`)">核对并继续下发</el-button>
      <el-button v-if="entity === 'releases' && record.can_abort_rollout" type="danger" plain :loading="busy" @click="action(`/api/deployments/${id}/abort-rollout`, { reason: '操作员人工中止滚动验证' })">中止滚动验证</el-button>
      <template v-if="entity === 'releases' && record.can_resolve"><el-input v-model="resolveComment" class="approval-comment-input" placeholder="核对结论（必填，例如：集群中仍为旧版本）" aria-label="核对结论" maxlength="2000"/><el-button type="danger" plain :loading="busy" @click="action(`/api/deployments/${id}/resolve`,{comment:resolveComment})">标记为失败（已人工核对）</el-button></template>
      <el-tag v-if="entity==='releases' && record.is_current" type="success" effect="plain">当前生效</el-tag>
      <el-button v-if="entity==='releases' && record.can_rollback" @click="rollbackId = id">回滚到此版本</el-button>
      <el-button v-if="entity==='releases' && record.can_open_unit" @click="router.push('/services/' + record.service_id)">查看部署单元</el-button>
    </div>
    <div class="table-actions"><el-button v-if="entity==='jobs'&&record.status==='success'&&record.digest&&session.user?.deploy_enabled&&session.can('service.deploy')" type="primary" @click="router.push({path:'/services',query:{action:'publish',project_id:record.project_id,app_id:record.app_id,job_id:id}})">发布此构建</el-button><el-button v-if="entity==='jobs'&&session.scoped('project',record.project_id,'build.run')" @click="router.push({path:'/build',query:{project_id:record.project_id,app_id:record.app_id,environment_id:record.environment_id||undefined}})">再次构建</el-button><el-button v-if="entity==='releases'&&record.can_cancel" :disabled="busy" @click="action(`/api/deployments/${id}/cancel`)">撤销发布申请</el-button><el-button v-if="entity==='releases'" @click="router.push(releaseList)">返回发布记录</el-button></div><el-alert v-if="entity==='releases'&&record.status==='pending_approval'" :title="`审批进度 ${record.approval_count||0} / ${record.required_approvals||1} 人。${record.review_reason||'等待独立审批'}`" type="info" :closable="false"/>
    <RollbackDialog v-if="entity==='releases' && rollbackId && record.service_id" :service-id="record.service_id" :deployment-id="rollbackId" @close="rollbackId = undefined" />
    <section aria-label="执行日志">
      <h3 class="section-title">执行日志</h3>
      <ExecutionOutput :key="entity + '-' + id" :log="log" :dockerfile="record.dockerfile" :trimmed="logTrimmed"
        :show-dockerfile="entity === 'jobs'" log-label="执行日志" log-placeholder="暂无日志" />
    </section>
    <el-table v-if="record.approvals?.length" :data="record.approvals"><el-table-column prop="display_name" label="审批人"/><el-table-column prop="decision" label="决定"><template #default="{ row }"><StatusTag :status="row.decision" /></template></el-table-column><el-table-column prop="comment" label="意见"/></el-table>
  </section>
  <section v-else-if="entity==='presets'" class="hi-card stack">
    <Fields :disabled="!session.global('config.manage')" v-model="draft" :fields="[{key:'name',label:'名称',required:true},{key:'description',label:'说明'}]"/>
    <h3>部署默认值</h3>
    <Fields v-model="draft.profile_template" :disabled="busy || !session.global('config.manage')" :fields="[
      {key:'workload_kind',label:'默认工作负载类型',type:'select',options:[
        {label:'Deployment',value:'Deployment'},{label:'DaemonSet',value:'DaemonSet'},
      ]},
      {key:'image_pull_secret',label:'镜像拉取 Secret'},
      {key:'ingress_class',label:'IngressClass'},
    ]" />
    <Fields v-model="profileDefaults" :disabled="busy || !session.global('config.manage')" :fields="deploymentDefaults" />
    <h3>资源要求</h3><div v-for="(requirement,i) in draft.required_resources||[]" :key="i" class="filter-bar"><el-input :disabled="!session.global('config.manage')" :model-value="typeof requirement==='string'?requirement:requirement.type" aria-label="要求的资源类型" placeholder="资源类型" @update:model-value="draft.required_resources[i]=typeof requirement==='string'?$event:{...requirement,type:$event}"/><el-input :disabled="!session.global('config.manage')" v-if="typeof requirement==='object'" v-model="requirement.name" placeholder="限定名称（可选）" aria-label="要求的资源名称"/><el-button v-if="session.global('config.manage')" @click="draft.required_resources.splice(i,1)">移除</el-button></div><el-button v-if="session.global('config.manage')" @click="draft.required_resources=[...(draft.required_resources||[]),{type:'',name:'',required:true}]">添加资源要求</el-button>
    <div v-for="(set,index) in draft.default_config_sets||[]" :key="index"><Fields :disabled="!session.global('config.manage')" :model-value="set" @update:model-value="draft.default_config_sets[index]=$event" :fields="[{key:'name',label:'配置名称'},{key:'kind',label:'类型',type:'select',options:['env','secret_env','files','secret_files'].map(value=>({label:formatValue('kind', value),value}))},{key:'level',label:'优先级',type:'select',options:[{label:'默认',value:'default'},{label:'环境全局',value:'global'}]}]"/><ConfigEntries :disabled="!session.global('config.manage')" v-model="set.entries" :kind="set.kind"/></div>
    <div class="form-actions"><el-button v-if="session.global('config.manage')" @click="draft.default_config_sets=[...(draft.default_config_sets||[]),{name:'env',kind:'env',level:'default',entries:[]}]">添加预置配置集</el-button><el-button v-if="session.global('config.manage')" type="primary" :loading="busy" @click="savePreset">保存预置新版本</el-button></div>
  </section>
  <section v-else class="hi-card"><el-descriptions :column="1" border><el-descriptions-item v-for="[key,value] in overview" :key="key" :label="key">{{formatValue(key,value)}}</el-descriptions-item></el-descriptions></section>
  </template>
  <el-empty v-else-if="!loading&&!error" description="记录不存在或不可访问"/>
  <ClusterSnapshotDialog v-if="entity==='namespaces' && record.id" v-model="snapshotOpen" :namespace-id="id" :namespace-name="String(record.name || '')" />
</div>
</template>

<style scoped>
.erp-job-details :deep(.el-descriptions__content) { overflow-wrap: anywhere; }
.erp-job-details code + a { margin-inline-start: 8px; }
.approval-comment-input { flex: 1 1 220px; max-width: 360px; }
</style>
