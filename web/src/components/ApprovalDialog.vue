<script setup lang="ts">
import { ref, watch } from "vue";
import { api } from "@/api/http";
import type { ReleaseDetail } from "@/api/generated";
import { confirmAction, useDraft } from "@/composables/workflow";
import { ElMessage } from "element-plus";
import EditorDialog from "./EditorDialog.vue";
import ContextTrail from "./ContextTrail.vue";
import StatusTag from "./StatusTag.vue";
import RemovedObjects from "./RemovedObjects.vue";
import ReleasePlanPreview from "./ReleasePlanPreview.vue";
const props = defineProps<{ id?: number }>(),
  emit = defineEmits<{ close: []; changed: [] }>();
const record = ref<ReleaseDetail>(),
  draft = ref({ comment: "" }),
  busy = ref(false),
  error = ref(""),
  loading = ref(false);
const { clean, allowed } = useDraft(draft);
watch(
  () => props.id,
  async (id, _, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    record.value = undefined;
    draft.value = { comment: "" };
    clean();
    error.value = "";
    if (!id) return;
    loading.value = true;
    try {
      const result = await api.get(
        `/api/deployments/${id}`,
        {},
        controller.signal,
      );
      if (!controller.signal.aborted) record.value = result;
    } catch (e) {
      if (!controller.signal.aborted)
        error.value = e instanceof Error ? e.message : "加载失败";
    } finally {
      if (!controller.signal.aborted) loading.value = false;
    }
  },
  { immediate: true },
);
async function decide(decision: "approve" | "reject") {
  if (!record.value || busy.value) return;
  if (decision === "reject" && !draft.value.comment.trim()) {
    error.value = "请填写拒绝原因，便于提交人修正后重新发布";
    return;
  }
  const id = props.id;
  const comment = draft.value.comment.trim();
  busy.value = true;
  try {
    const confirmed = await confirmAction(
      decision === "approve" ? "批准此发布？" : "拒绝此发布？",
      `${record.value.service_name} · ${record.value.environment_name || record.value.namespace_name}。${decision === 'approve' ? '审批人数达到要求后进入执行队列。' : '拒绝后本次发布结束。'}${decision === 'approve' && record.value.removed_objects?.length ? '本次发布将删除：' + record.value.removed_objects.join('、') : ''}`,
    );
    if (!confirmed || props.id !== id) return;
    error.value = "";
    await api.post(`/api/deployments/${id}/${decision}`, { comment });
    if (props.id !== id) return;
    clean();
    ElMessage.success(decision === "approve" ? "审批已通过" : "已拒绝发布");
    emit("changed");
    emit("close");
    window.dispatchEvent(new Event("swr-v4:inbox-changed"));
  } catch (e) {
    error.value =
      e instanceof Error ? e.message : "审批失败，请刷新查看当前状态";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <EditorDialog
    :model-value="!!id"
    :title="`发布审批 #${id || ''}`"
    size="large"
    :can-save="false"
    :busy="busy"
    :error="error"
    :before-close="allowed"
    @update:model-value="!$event && emit('close')"
    ><div v-loading="loading" class="stack">
      <template v-if="record"
        ><ContextTrail :record="record" /><el-descriptions class="approval-summary" :column="1" border
          ><el-descriptions-item label="服务">{{
            record.service_name || record.target_name
          }}</el-descriptions-item
          ><el-descriptions-item label="状态"
            ><StatusTag :status="record.status" /></el-descriptions-item
          ><el-descriptions-item label="镜像"
            ><span class="mono">{{ record.image }}</span></el-descriptions-item
          ><el-descriptions-item label="摘要"
            ><span class="mono">{{
              record.digest || "—"
            }}</span></el-descriptions-item
          ><el-descriptions-item label="提交人">{{
            record.operator
          }}</el-descriptions-item
          ><el-descriptions-item label="审批进度"
            >{{ record.approval_count }} / {{ record.required_approvals }} 人
            <el-tag v-if="record.require_admin_approval" type="warning"
              >需要管理员批准</el-tag
            ></el-descriptions-item
          ><el-descriptions-item label="备注">{{
            record.remark || "—"
          }}</el-descriptions-item></el-descriptions
        ><RemovedObjects :objects="record.removed_objects" :pending="record.status === 'pending_approval'" /><ReleasePlanPreview v-if="record.release_plan" :plan="record.release_plan" /><el-alert
          v-if="record.review_reason"
          :title="record.review_reason"
          type="info"
          :closable="false" /><el-form
          v-if="record.can_approve || record.can_reject"
          label-position="top"
          ><el-form-item label="审批意见（拒绝时必填）"
            ><el-input
              v-model="draft.comment"
              aria-label="审批意见"
              type="textarea"
              :rows="4"
              maxlength="2000"
              show-word-limit
              :disabled="busy" /></el-form-item></el-form
        ><el-table v-if="record.approvals?.length" :data="record.approvals"
          ><el-table-column
            prop="display_name"
            label="审批人" /><el-table-column label="结果"
            ><template #default="{ row }">{{
              row.decision === "approved" ? "批准" : "拒绝"
            }}</template></el-table-column
          ><el-table-column prop="comment" label="意见" /></el-table
      ></template>
    </div>
    <template #footer-leading
      ><el-button
        v-if="record?.can_approve"
        type="primary"
        :loading="busy"
        @click="decide('approve')"
        >批准发布</el-button
      ><el-button
        v-if="record?.can_reject"
        type="danger"
        plain
        :disabled="busy"
        @click="decide('reject')"
        >拒绝</el-button
      ></template
    ></EditorDialog
  >
</template>

<style scoped>
.approval-summary :deep(.el-descriptions__table){table-layout:fixed;width:100%}
.approval-summary :deep(.el-descriptions__label){width:100px;white-space:normal;word-break:normal}
.approval-summary :deep(.el-descriptions__content){overflow-wrap:anywhere;word-break:break-word}
.approval-summary .mono{display:block;white-space:normal;overflow-wrap:anywhere;word-break:break-all}
@media(max-width:767px){.approval-summary :deep(.el-descriptions__label){width:76px}}
</style>
