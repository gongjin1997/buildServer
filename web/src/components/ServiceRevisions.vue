<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { api } from "@/api/http";
import type { PageResult } from "@/api/types"
import type { LegacyFields } from "@/api/legacy"
import { formatValue } from "@/domain/format";
const props = defineProps<{
    id: number;
    current?: number;
    deployed?: number;
  }>(),
  rows = ref<LegacyFields[]>([]),
  from = ref<number>(),
  to = ref<number>(),
  error = ref("");
watch(
  () => [props.id, props.current],
  async (_, __, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    error.value = "";
    try {
      const all: LegacyFields[] = [];
      let total = 1;
      while (all.length < total) {
        const page = await api.get<PageResult<LegacyFields>>(
          `/api/services/${props.id}/revisions`,
          { limit: 100, offset: all.length },
          controller.signal,
        );
        if (!page.items.length) break;
        all.push(...page.items);
        total = page.total;
      }
      if (controller.signal.aborted) return;
      rows.value = all;
      to.value = props.current;
      from.value = props.deployed || all[1]?.id;
    } catch (e) {
      if (!controller.signal.aborted)
        error.value = e instanceof Error ? e.message : "读取修订失败";
    }
  },
  { immediate: true },
);
function flatten(value: LegacyFields, prefix = ""): LegacyFields {
  const out: LegacyFields = {};
  for (const [key, item] of Object.entries(value)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (item && typeof item === "object" && !Array.isArray(item))
      Object.assign(out, flatten(item, path));
    else out[path] = JSON.stringify(item);
  }
  return out;
}
const fieldLabels: Record<string, string> = {
  base: "对象基础名",
  replicas: "副本数",
  "workload.kind": "工作负载类型",
  "workload.pre_stop_seconds": "退出等待（秒）",
  "workload.termination_grace_period_seconds": "终止宽限期（秒）",
  "container.name": "容器名称",
  "resources.cpu_request": "CPU 请求",
  "resources.cpu_limit": "CPU 上限",
  "resources.memory_request": "内存请求",
  "resources.memory_limit": "内存上限",
  "service.enabled": "启用 Service",
  "service.type": "Service 类型",
  "service.ports": "服务端口",
  "ingress.enabled": "启用 Ingress",
  "ingress.host": "入口域名",
  "hpa.enabled": "启用 HPA",
  "hpa.min_replicas": "最小副本",
  "hpa.max_replicas": "最大副本",
};
function fieldLabel(key: string) {
  if (fieldLabels[key]) return fieldLabels[key];
  if (key.startsWith("probes.startupProbe.")) return "启动探针 · " + key.slice("probes.startupProbe.".length);
  if (key.startsWith("probes.readinessProbe.")) return "就绪探针 · " + key.slice("probes.readinessProbe.".length);
  if (key.startsWith("probes.livenessProbe.")) return "存活探针 · " + key.slice("probes.livenessProbe.".length);
  return key;
}
const changes = computed(() => {
  const left = flatten(rows.value.find((r) => r.id === from.value)?.spec || {}),
    right = flatten(rows.value.find((r) => r.id === to.value)?.spec || {});
  return [...new Set([...Object.keys(left), ...Object.keys(right)])]
    .filter((key) => left[key] !== right[key])
    .map((key) => ({
      key,
      label: fieldLabel(key),
      before: left[key] ?? "未设置",
      after: right[key] ?? "未设置",
    }));
});
</script>
<template>
  <div class="stack">
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div class="filter-bar">
      <el-select v-model="from" placeholder="选择旧修订" aria-label="旧修订"
        ><el-option
          v-for="r in rows"
          :key="r.id"
          :value="r.id"
          :label="`修订 ${r.number}${r.id === deployed ? '（已发布）' : ''}`" /></el-select
      ><span>对比</span
      ><el-select v-model="to" placeholder="选择新修订" aria-label="新修订"
        ><el-option
          v-for="r in rows"
          :key="r.id"
          :value="r.id"
          :label="`修订 ${r.number}${r.id === current ? '（当前）' : ''}`"
      /></el-select>
    </div>
    <el-table
      v-if="from && to"
      :data="changes"
      empty-text="所选修订没有规格差异"
    >
      <el-table-column
        prop="label"
        label="变更字段"
        min-width="180"
      ><template #default="{ row }"><div>{{ row.label }}</div><small v-if="row.label !== row.key" class="muted mono">{{ row.key }}</small></template></el-table-column><el-table-column
        prop="before"
        label="旧值"
        min-width="200"
        show-overflow-tooltip /><el-table-column
        prop="after"
        label="新值"
        min-width="200"
        show-overflow-tooltip /></el-table
    ><el-table :data="rows"
      ><el-table-column prop="number" label="修订" /><el-table-column
        label="状态"
        ><template #default="{ row }"
          ><el-tag v-if="row.id === current">当前</el-tag>
          <el-tag v-if="row.id === deployed" type="success"
            >已发布</el-tag
          ></template
        ></el-table-column
      ><el-table-column label="创建时间" min-width="180"
        ><template #default="{ row }">{{
          formatValue("created_at", row.created_at)
        }}</template></el-table-column
      ></el-table
    >
  </div>
</template>
