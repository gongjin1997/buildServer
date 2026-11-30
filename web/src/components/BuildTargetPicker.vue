<script setup lang="ts">
import { Refresh } from '@element-plus/icons-vue'
import type { NamedRecord } from '@/api/models'
import { appLabel } from '@/domain/format'

defineProps<{
  projects: NamedRecord[]
  apps: Array<NamedRecord & { display_name?: string }>
  projectId?: number
  appId?: number
  loadingProjects: boolean
  loadingApps: boolean
  loadingVersions: boolean
  catalogError: string
}>()

defineEmits<{
  project: [id: number]
  app: [id: number]
  refresh: []
}>()
</script>

<template>
  <div class="form-grid build-target-grid">
    <el-form-item label="项目" required>
      <el-select
        :model-value="projectId"
        :loading="loadingProjects"
        :disabled="loadingProjects || !projects.length"
        filterable
        placeholder="选择项目"
        aria-label="项目"
        @change="$emit('project', $event)"
      >
        <el-option v-for="project in projects" :key="project.id" :label="project.name" :value="project.id" />
      </el-select>
    </el-form-item>
    <el-form-item label="应用" required>
      <div class="app-field">
        <el-select
          :model-value="appId"
          :loading="loadingApps"
          :disabled="!projectId || loadingApps || !apps.length"
          filterable
          :placeholder="projectId ? '选择应用' : '请先选择项目'"
          aria-label="应用"
          @change="$emit('app', $event)"
        >
          <el-option v-for="app in apps" :key="app.id" :label="appLabel(app)" :value="app.id" />
        </el-select>
        <el-tooltip content="刷新应用版本" placement="top">
          <el-button
            :icon="Refresh"
            :loading="loadingVersions"
            :disabled="!appId || loadingApps"
            aria-label="刷新应用版本"
            @click="$emit('refresh')"
          />
        </el-tooltip>
      </div>
    </el-form-item>
  </div>
  <el-alert v-if="catalogError" :title="catalogError" type="warning" :closable="false" show-icon />
  <el-alert v-else-if="!loadingProjects && !projects.length" title="没有具备构建权限的项目" type="info" :closable="false" show-icon />
  <el-alert v-else-if="projectId && !loadingApps && !apps.length" type="info" :closable="false" show-icon>
    <template #title>
      当前项目没有可构建的应用。<RouterLink :to="{ path: '/apps', query: { project_id: projectId } }">查看应用目录</RouterLink>
    </template>
  </el-alert>
</template>

<style scoped lang="scss">
.app-field {
  display: flex;
  gap: 8px;
  width: 100%;

  .el-select { flex: 1; }
  .el-button { flex: none; }
}
</style>
