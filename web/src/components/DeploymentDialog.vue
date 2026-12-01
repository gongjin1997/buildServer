<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import type { ReleaseTarget, BuildJob } from '@/api/generated'
import { computed, ref, shallowRef, watch } from "vue";
import { ElMessage } from "element-plus";
import { getActivePinia } from "pinia";
import { useRouter } from "vue-router";
import { ApiError, api, timeouts } from "@/api/http";
import type { PageResult } from "@/api/types";
import { operationKeys, useDraft } from "@/composables/workflow";
import { errorMessage } from "@/domain/format";
import { useSession } from "@/stores/session";
import EditorDialog from "./EditorDialog.vue";
import ContextTrail from "./ContextTrail.vue";
import FormSection from "./FormSection.vue";
import ReleasePlanPreview from "./ReleasePlanPreview.vue";
interface ReleaseService {
  id: number; name: string; project_id: number; namespace_id: number; app_id?: number; environment_id?: number
  mode?: string; namespace_name?: string; service_name?: string; project_name?: string; app_name?: string; environment_name?: string
  permissions?: Record<string, boolean>
}
type BuildCandidate = Pick<BuildJob, "id" | "environment_name" | "new_tag" | "image" | "digest"> & { scope?: string; target_registry_name?: string; organization?: string }
const props = defineProps<{ serviceId?: number; jobId?: number }>(),
  emit = defineEmits<{ close: []; submitted: [number] }>();
const router = useRouter(),
  session = getActivePinia() ? useSession() : undefined,
  record = ref<ReleaseService>(),
  builds = ref<BuildCandidate[]>([]),
  draft = ref({ job_id: undefined as number | undefined, remark: "" }),
  busy = ref(false),
  loading = ref(false),
  error = ref("");
const keys = operationKeys(),
  { clean, allowed } = useDraft(draft),
  selected = computed(() =>
    builds.value.find((b) => b.id === draft.value.job_id),
  );
// 本环境构建在前、其他环境构建在后（后端 scope 字段；旧版本无该字段时视为本环境）。
const currentBuilds = computed(() => builds.value.filter((b) => b.scope !== 'other'));
const otherBuilds = computed(() => builds.value.filter((b) => b.scope === 'other'));
function buildLabel(job: BuildCandidate) {
  const where = [job.environment_name || job.target_registry_name, job.organization].filter(Boolean).join(' / ');
  return [`#${job.id}`, job.new_tag || job.image, where].filter(Boolean).join(' · ');
}
watch(
  () => props.serviceId,
  async (id, _, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    record.value = undefined;
    builds.value = [];
    error.value = "";
    draft.value = { job_id: undefined, remark: "" };
    clean();
    loading.value = !!id;
    if (!id) return;
    try {
      const [service, page] = await Promise.all([
        api.get<ReleaseService>(`/api/services/${id}`, {}, controller.signal),
        api.get<PageResult<BuildCandidate>>(
          `/api/services/${id}/builds`,
          { limit: 100 },
          controller.signal,
        ),
      ]);
      if (controller.signal.aborted) return;
      record.value = service;
      builds.value = page.items;
      draft.value.job_id =
        props.jobId && page.items.some((b) => b.id === props.jobId)
          ? props.jobId
          : undefined;
      clean();
      if (props.jobId && !draft.value.job_id)
        error.value = "指定构建不属于此应用或不可发布，请重新选择";
    } catch (e) {
      if (!controller.signal.aborted)
        error.value = errorMessage(e, "加载失败");
    } finally {
      if (!controller.signal.aborted) loading.value = false;
    }
  },
  { immediate: true },
);
const target = shallowRef<ReleaseTarget>(), targetError = shallowRef(''), targetErrorCode = shallowRef(''), checking = shallowRef(false)
const previewRefresh = shallowRef(0)
const validate = shallowRef(false)
// 发布位置：空值表示由后端按 DESIGN §4.4 自动选择；用户在候选位置中切换后显式提交。
const location = shallowRef('')
const messageCode = computed(() => targetErrorCode.value || String(target.value?.message_code || ''))
const showOrgShortcuts = computed(() =>
  ['REGISTRY_ORGANIZATION_DENIED', 'REGISTRY_ORGANIZATION_NOT_ALLOWED'].includes(messageCode.value)
  || /镜像组织|目标仓库的组织/.test(targetError.value || String(target.value?.message || '')),
)
const candidates = computed(() => target.value?.candidates || [])
const currentLocation = computed(() => candidates.value.find((c) => c.location === target.value?.target_location))
const recommended = computed(() => {
  const key = target.value?.recommended_location
  return key && key !== target.value?.target_location ? candidates.value.find((c) => c.location === key) : undefined
})
const canGrant = computed(() => !!record.value?.project_id && !!session?.platformAdmin && !!target.value?.registry_id)
function chooseLocation(key: string) {
  if (busy.value || checking.value || key === target.value?.target_location) return
  location.value = key
  refreshPreview()
}
async function grantOrganization(org: string) {
  if (!canGrant.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.post(`/api/projects/${record.value!.project_id}/registry-orgs/grant`, { registry_id: target.value!.registry_id, organization: org })
    refreshPreview()
  } catch (e) {
    error.value = errorMessage(e, '授权失败')
  } finally {
    busy.value = false
  }
}
function jumpToConfig(location: RouteLocationRaw) {
  emit('close')
  void router.push(location)
}

function refreshPreview(dryRun = false) {
  validate.value = dryRun
  previewRefresh.value++
}

watch([() => props.serviceId, () => draft.value.job_id], () => {
  validate.value = false
  location.value = ''
})
watch([() => props.serviceId, () => draft.value.job_id, previewRefresh], async ([service, job], _, cleanup) => {
  target.value = undefined
  targetError.value = ''
  targetErrorCode.value = ''
  checking.value = !!service && !!job
  if (!service || !job) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const response = await api.get(`/api/services/${service}/release-target`, { job_id: job, validate: validate.value || undefined, location: location.value || undefined }, controller.signal, validate.value ? timeouts.cluster : undefined)
    if (!controller.signal.aborted) target.value = response
  } catch (e) {
    if (!controller.signal.aborted) {
      targetError.value = errorMessage(e, '预览失败')
      targetErrorCode.value = e instanceof ApiError ? e.code : ''
    }
  } finally {
    if (!controller.signal.aborted) checking.value = false
  }
})
async function submit() {
  if (busy.value || checking.value) return;
  if (!selected.value) {
    error.value = "请选择成功构建且带镜像摘要的版本";
    return;
  }
  if (!target.value?.ready || !target.value.preview_token) {
    error.value = targetError.value || target.value?.message || "请先核对发布计划";
    return;
  }
  busy.value = true;
  error.value = "";
  const path = `/api/services/${props.serviceId}/deployments`,
    body = { job_id: draft.value.job_id, preview_token: target.value.preview_token, remark: draft.value.remark.trim(), location: target.value.target_location || undefined };
  try {
    const result = await api.post<{ id: number }>(path, body, {
      "Idempotency-Key": keys.key(path, body),
    });
    keys.done(path, body);
    clean();
    const service = record.value
    const canViewRelease = !session?.user || (service && (
      session.scoped('namespace', service.namespace_id, 'deploy.view') ||
      session.scoped('project', service.project_id, 'deploy.view')
    ))
    emit("submitted", result.id);
    emit("close");
    window.dispatchEvent(new Event("swr-v4:inbox-changed"));
    if (canViewRelease) await router.push(`/releases/${result.id}`);
    else {
      ElMessage.success(`已提交发布 #${result.id}`);
      await router.push(`/services/${service!.id}`);
    }
  } catch (e) {
    error.value = errorMessage(e, "提交失败");
    if (e instanceof ApiError && e.code === 'RELEASE_PLAN_CHANGED') refreshPreview();
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <EditorDialog
    :model-value="!!serviceId"
    :title="`发布${record?.name || '服务'}`"
    size="large"
    :busy="busy"
    :error="error"
    :before-close="allowed"
    :can-save="!!record?.permissions?.['service.deploy']"
    :confirm-disabled="!selected || !target?.ready || !target?.preview_token || checking"
    confirm-text="提交发布"
    @save="submit"
    @update:model-value="!$event && emit('close')"
    ><div v-loading="loading" class="stack">
      <template v-if="record"
        ><ContextTrail :record="record" :service-name="record.name" /><FormSection
          title="选择镜像版本"
          ><el-form label-position="top" :disabled="busy"
            ><el-form-item label="构建版本" required
              ><el-select
                v-model="draft.job_id"
                aria-label="发布镜像版本"
                placeholder="选择成功构建"
                filterable
                ><el-option-group v-if="currentBuilds.length" label="本环境构建"
                  ><el-option v-for="job in currentBuilds" :key="job.id" :value="job.id" :label="buildLabel(job)"
                /></el-option-group
                ><el-option-group v-if="otherBuilds.length" label="其他环境构建"
                  ><el-option v-for="job in otherBuilds" :key="job.id" :value="job.id" :label="buildLabel(job)"
                /></el-option-group></el-select></el-form-item
            ><el-empty
              v-if="!builds.length"
              description="此应用还没有可发布的构建"
              :image-size="48"
              ><el-button
                v-if="session?.scoped('project', record.project_id, 'build.run')"
                type="primary"
                plain
                size="small"
                @click="emit('close'); router.push({ path: '/build', query: { project_id: record.project_id, app_id: record.app_id, environment_id: record.environment_id || undefined } })"
                >去构建镜像</el-button
              ></el-empty
            ><el-descriptions class="deployment-summary" v-if="selected"
              :column="1"
              border
              ><el-descriptions-item label="构建镜像"
                ><span class="mono">{{
                  selected.image
                }}</span></el-descriptions-item
              > <el-descriptions-item label="环境目标镜像"><span class="mono">{{target?.target_image || (checking?'正在校验…':'待校验')}}</span></el-descriptions-item
              ><el-descriptions-item v-if="currentLocation" label="发布位置">{{ currentLocation.label }}<span v-if="target?.registry_name" class="muted"> · {{ target.registry_name }}</span></el-descriptions-item
              ><el-descriptions-item v-if="session?.platformAdmin && record.mode!=='image_only'" label="固定配置制品">{{target?.config_artifact?.version || '通用配置'}}</el-descriptions-item><el-descriptions-item label="摘要"
                ><span class="mono">{{
                  selected.digest
                }}</span></el-descriptions-item
              ></el-descriptions
            ><el-alert v-if="targetError || target?.message" :title="targetError || target?.message" type="warning" :closable="false">
              <div v-if="session?.platformAdmin && showOrgShortcuts" class="org-fix-links">
                <el-button v-if="record?.project_id && session?.global('project.manage')" link type="primary"
                  @click="jumpToConfig('/projects/' + record.project_id + '?edit_orgs=1')">去项目配置镜像组织授权</el-button>
                <el-button v-if="record?.app_id && session?.scoped('project', record.project_id, 'app.manage')" link type="primary"
                  @click="jumpToConfig('/apps/' + record.app_id + '/edit')">去应用配置分环境组织</el-button>
                <el-button v-if="record?.environment_id && session?.environment(record.environment_id, 'environment.config')" link type="primary"
                  @click="jumpToConfig({ path: '/environments/' + record.environment_id, query: { tab: 'infra', panel: 'resources', focus_slot: 'swr' } })">去环境配置目标组织</el-button>
              </div>
              <div v-if="messageCode === 'IMAGE_NOT_IN_TARGET' && record?.project_id && session?.scoped('project', record.project_id, 'build.run')" class="org-fix-links">
                <el-button link type="primary"
                  @click="jumpToConfig({ path: '/build', query: { project_id: record.project_id, app_id: record.app_id, environment_id: record.environment_id || undefined } })">去本环境构建</el-button>
              </div>
            </el-alert><div v-if="candidates.length > 1 || (currentLocation && !currentLocation.grant_ok)" class="location-list" role="radiogroup" aria-label="发布位置">
              <div v-for="c in candidates" :key="c.location" class="location-item" :class="{ active: c.location === target?.target_location }">
                <el-radio :model-value="target?.target_location" :value="c.location" :disabled="busy || checking" @change="chooseLocation(c.location)">
                  {{ c.label }} <span class="mono">{{ c.organization }}/{{ c.repository }}</span>
                </el-radio>
                <span class="location-tags">
                  <el-tag size="small" effect="plain" :type="c.grant_ok ? 'success' : 'warning'">{{ c.grant_ok ? '已授权' : '未授权' }}</el-tag>
                  <el-tag v-if="!c.policy_ok" size="small" effect="plain" type="danger">策略不允许</el-tag>
                  <el-tag v-if="c.digest_present === true" size="small" effect="plain" type="success">镜像存在</el-tag>
                  <el-tag v-else-if="c.digest_present === false" size="small" effect="plain" type="info">无此镜像</el-tag>
                  <el-button v-if="!c.grant_ok && canGrant" link type="primary" size="small" :disabled="busy || checking" @click="grantOrganization(c.organization)">授权</el-button>
                </span>
              </div>
              <el-button v-if="recommended" type="primary" plain size="small" :disabled="busy || checking" @click="chooseLocation(recommended.location)">使用推荐位置：{{ recommended.label }}</el-button>
            </div><div v-if="selected" class="stack preview-controls">
                <div class="table-actions">
                  <el-button :disabled="checking || busy" @click="refreshPreview()">刷新发布计划</el-button>
                  <el-button :disabled="checking || busy || !target?.resources?.length" @click="refreshPreview(true)">集群预检</el-button>
                  <el-tag v-if="target?.validated" type="success" effect="light" role="status">集群预检通过</el-tag>
                </div>
                <ReleasePlanPreview v-if="target" :plan="target" />
              </div><el-form-item label="发布说明" class="mt-16"
              ><el-input
                v-model="draft.remark"
                type="textarea"
                :rows="3"
                aria-label="发布说明"
                placeholder="说明此次变更与验证要点"
                maxlength="2000" /></el-form-item></el-form></FormSection
        ></template></div
  ></EditorDialog>
</template>

<style scoped>
.preview-controls { margin-block: 12px; }
.org-fix-links { display: flex; flex-wrap: wrap; gap: 10px; margin-top: 6px; }
.location-list { display: grid; gap: 6px; margin-top: 10px; padding: 10px 12px; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.location-item { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; }
.location-item .mono { margin-inline-start: 4px; overflow-wrap: anywhere; }
.location-tags { display: inline-flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.deployment-summary :deep(.el-descriptions__table){table-layout:fixed;width:100%}
.deployment-summary :deep(.el-descriptions__label){width:100px;white-space:normal;word-break:normal}
.deployment-summary :deep(.el-descriptions__content){overflow-wrap:anywhere;word-break:break-word}
.deployment-summary .mono{display:block;white-space:normal;overflow-wrap:anywhere;word-break:break-all}
@media(max-width:767px){.deployment-summary :deep(.el-descriptions__label){width:76px}}
</style>
