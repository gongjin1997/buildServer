<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from "vue";
import { useRouter } from "vue-router";
import { Bell } from "@element-plus/icons-vue";
import { api } from "@/api/http";
import { useSession } from "@/stores/session";
import { useInboxStore } from "@/stores/inbox";
import { usePolling } from "@/composables/workflow";
const session = useSession(),
  inbox = useInboxStore(),
  router = useRouter(),
  count = computed(() => inbox.approvalCount),
  visible = computed(
    () => session.can("deploy.view") && session.user?.deploy_enabled,
  );
let forceNext = false;
const polling = usePolling(async (signal) => {
  if (!visible.value) return false;
  if (!forceNext && inbox.isFresh(10000)) return true;
  forceNext = false;
  const page = await api.get<{ total: number }>(
    "/api/deployments",
    { attention: "approvals", limit: 1 },
    signal,
  );
  if (!signal.aborted) inbox.setApprovalCount(page.total);
  return true;
}, 30000, { backoff: true, maxDelay: 120000 });
watch(
  visible,
  (value) => {
    if (value) polling.start();
    else {
      polling.stop();
      inbox.reset();
    }
  },
  { immediate: true },
);
function refresh() {
  if (visible.value) {
    forceNext = true;
    polling.start();
  }
}
onMounted(() => window.addEventListener("swr-v4:inbox-changed", refresh));
onBeforeUnmount(() =>
  window.removeEventListener("swr-v4:inbox-changed", refresh),
);
</script>
<template>
  <el-tooltip
    v-if="visible"
    :content="
      polling.error.value
        ? '待办数量暂时不可用，点击查看'
        : `待我审批 ${count} 项`
    "
    ><el-badge
      :value="count"
      :hidden="!count || !!polling.error.value"
      :max="99"
      ><el-button
        text
        circle
        :icon="Bell"
        :aria-label="
          polling.error.value ? '打开待办中心' : `待办中心，${count} 项待审批`
        "
        @click="router.push('/inbox')" /></el-badge
  ></el-tooltip>
</template>
