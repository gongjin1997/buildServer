<script setup lang="ts">
import { workloadIdentity, type ImportedWorkload, type Named } from '@/domain/serviceOnboarding'

defineProps<{ items: ImportedWorkload[]; workloadKey: string; workload?: ImportedWorkload; matchedApp?: Named | 0 }>()
const container = defineModel<string>('container', { required: true })
const emit = defineEmits<{ choose: [key: string]; match: [id: number] }>()
</script>

<template>
  <el-form class="container-select" label-position="top">
    <el-form-item label="工作负载" required>
      <el-select :model-value="workloadKey" aria-label="工作负载" filterable placeholder="选择已解析的工作负载" @update:model-value="emit('choose', $event)">
        <el-option v-for="item in items" :key="workloadIdentity(item)" :value="workloadIdentity(item)" :label="item.kind + ' / ' + item.name" />
      </el-select>
    </el-form-item>
  </el-form>
  <h3>目标容器</h3>
  <div v-if="workload?.containers.length" class="container-list" role="radiogroup" aria-label="目标容器">
    <label v-for="item in workload.containers" :key="item.name" :class="{ selected: container === item.name }">
      <input v-model="container" type="radio" name="target-container" :value="item.name" />
      <span>
        <strong>{{ item.name }}</strong>
        <small>{{ item.image }}</small>
        <small v-if="item.organization || item.registry_name || item.repository">
          <template v-if="item.registry_name">仓库 {{ item.registry_name }}</template>
          <template v-else-if="item.registry_host">仓库 {{ item.registry_host }}</template>
          <template v-if="item.organization">{{ (item.registry_name || item.registry_host) ? ' · ' : '' }}组织 {{ item.organization }}</template>
          <template v-if="item.repository">{{ (item.registry_name || item.registry_host || item.organization) ? ' · ' : '' }}路径 {{ item.repository }}</template>
        </small>
      </span>
    </label>
  </div>
  <p v-else class="muted">{{ workload ? '此工作负载没有可纳管的容器，请选择其他工作负载。' : '选择工作负载后可查看容器及当前镜像。' }}</p>
  <el-alert v-if="matchedApp" type="info" show-icon :closable="false" :title="`检测到镜像路径匹配应用「${matchedApp.name}」`">
    <el-button link type="primary" @click="emit('match', matchedApp.id)">切换至「{{ matchedApp.name }}」</el-button>
  </el-alert>

</template>

<style scoped>
.container-select { max-width: 620px; }
.container-select .el-form-item { margin: 0; min-width: 0; }
.container-select :deep(.el-select) { width: 100%; }
.container-list { display: grid; gap: 8px; }
.container-list label { display: flex; align-items: flex-start; gap: 10px; padding: 14px 16px; border: 1px solid var(--hi-border); border-radius: 5px; cursor: pointer; }
.container-list .selected { border-color: var(--el-color-primary); }
.container-list .selected strong { color: var(--el-color-primary); }
.container-list input { margin: 3px 0 0; flex: none; accent-color: var(--el-color-primary); }
.container-list small { display: block; font-size: 12px; color: var(--hi-text-2); margin-top: 5px; line-height: 1.5; overflow-wrap: anywhere; }
</style>
