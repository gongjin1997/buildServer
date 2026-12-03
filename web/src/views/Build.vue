<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { onBeforeRouteUpdate, useRoute } from 'vue-router'
import { Box, UploadFilled, Document, Delete } from '@element-plus/icons-vue'
import type { BuildJob } from '@/api/generated'
import { buildSelectionId, erpArtifactPath, type BuildMode } from '@/domain/build'
import { formatBytes, formatValue } from '@/domain/format'
import { useBuildCatalog } from '@/composables/useBuildCatalog'
import { useBuildSubmission } from '@/composables/useBuildSubmission'
import { useContextQuery } from '@/composables/useWorkspace'
import { useSession } from '@/stores/session'
import PageHeader from '@/components/PageHeader.vue'
import BuildJobPanel from '@/components/BuildJobPanel.vue'
import BuildTargetPicker from '@/components/BuildTargetPicker.vue'
import BuildPreviewDialog from '@/components/BuildPreviewDialog.vue'

const route = useRoute()
const session = useSession()
const routeContext = useContextQuery()
const jobId = computed(() => buildSelectionId(route.query.job))
const catalog = useBuildCatalog({
  busy: (): boolean => submission.busy.value,
  changeApplication: (): void => submission.changeApplication(),
  changeTarget: (): void => submission.changeTarget(),
  checkFiles: (): void => submission.checkFiles(),
})
const submission = useBuildSubmission(catalog)
const {
  projectId, appId, environmentId, projects, apps, environments, app, erp, environment, scopeEdited,
  routeProjectId, routeAppId, routeEnvironmentId, registryOptions, targetKey, registryTarget, optionKey, located,
  rootError, expectedBase, canBuild, versionPlan, versionsLoading, versionsError, baselineTags, repository,
  catalogError, loadingProjects, loadingApps, refreshing, refreshCatalog, selectProject, selectApp,
  chooseEnvironment, chooseRegistry, applyProject, loadVersions,
} = catalog
// Organizations found holding this app's image while locating it.
const imageOrganizations = computed(() => new Set((located.value?.searched_organizations || [])
  .filter(row => row.status === 'found').map(row => row.organization)))
// Says where the build will push when the page picked the organization holding the image itself.
const locateHint = computed(() => {
  const found = located.value
  if (!found || found.organization_source === 'default') return
  const unreadable = (found.searched_organizations || []).filter(row => row.status === 'unreadable')
  const note = unreadable.length ? '；' + unreadable.map(row => row.organization + ' 无法读取').join('、') : ''
  if (found.organization_source === 'located') {
    const fallback = registryOptions.value.find(row => row.default)
    return { tone: 'is-info', defaultKey: fallback ? optionKey(fallback) : undefined,
      text: `默认组织 ${found.default_organization} 中没有此应用镜像，已自动选择 ${found.organization}（上一版本 ${found.latest || '—'}）${note}` }
  }
  const searched = (found.searched_organizations || []).map(row => row.organization)
  return { tone: 'is-muted', defaultKey: undefined,
    text: `已在 ${searched.join('、')} 中查找，均没有此应用镜像，将在默认组织 ${found.default_organization} 首次构建${note}` }
})
const {
  draft, mode, fileList, files, totalSize, plan, previewOpen, previewing, uploading, progress, busy, tagError, actionError,
  selectFiles, replaceExceeded, removeFile, destination, runBuild, setMode, cancel, allowed, resetDraft,
} = submission
const errorAnchor = ref<HTMLElement>()
const historyQuery = computed(() => {
  const retainContext = !scopeEdited.value &&
    (!routeProjectId.value || routeProjectId.value === projectId.value) &&
    (!routeAppId.value || routeAppId.value === appId.value)
  return {
    ...(retainContext ? routeContext.value : {}),
    ...(projectId.value && { project_id: projectId.value }),
    ...(appId.value && { app_id: appId.value }),
    ...(erp.value && { environment_id: environmentId.value }),
  }
})
watch(actionError, async value => {
  if (!value) return
  await nextTick()
  errorAnchor.value?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
})
onBeforeRouteUpdate((to, from) => {
  const selection = (query: typeof route.query) => [
    buildSelectionId(query.project_id),
    buildSelectionId(query.app_id) ?? buildSelectionId(query.app),
    buildSelectionId(query.environment_id),
  ]
  const [nextProject, nextApp, nextEnvironment] = selection(to.query)
  const [previousProject, previousApp, previousEnvironment] = selection(from.query)
  if ((nextProject !== previousProject || nextApp !== previousApp) &&
      (nextProject !== projectId.value || nextApp !== appId.value)) return allowed()
  if (erp.value && nextEnvironment !== previousEnvironment && nextEnvironment !== environmentId.value) return allowed()
})
watch([routeProjectId, routeAppId], ([requestedProject, requestedApp], old) => {
  scopeEdited.value = false
  if (old?.length) {
    if (requestedProject === projectId.value && requestedApp === appId.value) return
    resetDraft()
    applyProject(undefined)
  }
  void refreshCatalog(true)
}, { immediate: true })
watch(routeEnvironmentId, id => {
  if (erp.value && id && id !== environmentId.value && environments.value.some(row => row.id === id)) chooseEnvironment(id)
})
function buildFinished(job: BuildJob) {
  if (job.status === 'success' && job.app_id === appId.value) void loadVersions()
}
</script>

<template>
  <div class="build-page">
    <PageHeader title="构建镜像" :refresh="refreshCatalog" :refreshing="refreshing" />
    <div class="build-grid">
      <section class="hi-card build-config-panel" aria-labelledby="build-form-title">
        <header class="panel-heading workspace-heading">
          <h2 id="build-form-title" class="section-title"><el-icon><Box /></el-icon>新建构建</h2>
          <RouterLink v-if="session.can('job.view')" class="build-history-link" :to="{ path: '/jobs', query: historyQuery }">构建记录</RouterLink>
        </header>
        <div class="build-form-scroll">
          <div v-if="actionError" ref="errorAnchor" class="build-action-error">
            <el-alert :title="actionError" type="error" show-icon :closable="false" />
          </div>
          <el-form label-position="top" :disabled="busy" @submit.prevent>
            <section class="build-section" aria-labelledby="build-target-title">
              <h3 id="build-target-title" class="section-title">构建目标</h3>
              <BuildTargetPicker
                :projects="projects"
                :apps="apps"
                :project-id="projectId"
                :app-id="appId"
                :loading-projects="loadingProjects"
                :loading-apps="loadingApps"
                :loading-versions="versionsLoading"
                :catalog-error="catalogError"
                @project="selectProject"
                @app="selectApp"
                @refresh="loadVersions"
              />
              <el-form-item v-if="erp" label="构建环境" required>
                <el-select :model-value="environmentId" aria-label="构建环境" placeholder="选择构建环境"
                  :loading="versionsLoading && !environments.length" no-data-text="没有可用的构建环境"
                  filterable @update:model-value="chooseEnvironment">
                  <el-option v-for="row in environments" :key="row.id" :value="row.id" :label="`${row.name} · ${formatValue('tier', row.tier)}`" />
                </el-select>
              </el-form-item>
              <el-form-item v-if="app && registryOptions.length" label="推送仓库与组织"><el-select :model-value="targetKey || undefined" aria-label="推送仓库与组织" placeholder="选择推送仓库与组织" @update:model-value="chooseRegistry">
                <el-option v-for="o in registryOptions" :key="optionKey(o)" :value="optionKey(o)" :label="`${o.name} / ${o.organization}${o.default ? '（默认）' : ''}${imageOrganizations.has(o.organization) ? ' · 有此镜像' : ''}`"/>
              </el-select>
                <p v-if="locateHint" class="field-help locate-hint" :class="locateHint.tone" role="status">{{ locateHint.text }}
                  <el-button v-if="locateHint.defaultKey" link type="primary" @click="chooseRegistry(locateHint.defaultKey)">改用默认组织</el-button></p>
              </el-form-item>
              <p v-else-if="app && (!erp || environment) && !versionsLoading && !versionsError" class="field-help">项目尚未分配可用的仓库和组织。<RouterLink v-if="session.platformAdmin" :to="'/projects/'+app.project_id">查看项目仓库授权</RouterLink></p>
              <div v-if="app" class="version-summary">
                <p v-if="repository" class="repository mono">{{ repository }}</p>
                <dl class="version-facts">
                  <div><dt>{{ erp ? '仓库上一版本' : '上一版本' }}</dt><dd>{{ versionsLoading ? '读取中…' : (versionPlan?.preview_required ? '预览时确定' : versionPlan?.latest || (versionPlan ? '暂无历史版本' : '尚未读取')) }}</dd></div>
                  <div><dt>下一版本</dt><dd>{{ draft.tag.trim() || versionPlan?.new_tag || '自动生成' }}</dd></div>
                  <div v-if="session.platformAdmin"><dt>目标架构</dt><dd>{{ app.platform || '沿用基础镜像' }}</dd></div>
                </dl>
              </div>
              <el-alert v-if="versionsError" title="应用镜像版本未能完整加载" type="warning" :closable="false" show-icon class="version-alert">
                <p>{{ versionsError }}</p>
                <el-button link type="primary" @click="loadVersions()">重新读取版本</el-button>
              </el-alert>
            </section>

            <section class="build-section" aria-labelledby="build-configuration-title">
              <h3 id="build-configuration-title" class="section-title">构建配置</h3>
              <div class="form-grid build-parameter-grid">
                <el-form-item label="构建方式" class="mode-field">
                  <el-radio-group :model-value="mode" class="build-modes" aria-label="构建方式" :disabled="!canBuild" @change="setMode($event as BuildMode)">
                    <el-radio-button value="incremental">累加构建</el-radio-button>
                    <el-radio-button value="full">全量构建</el-radio-button>
                  </el-radio-group>
                </el-form-item>
                <el-form-item label="目标版本" :error="tagError">
                  <el-input v-model="draft.tag" :disabled="!canBuild" :placeholder="versionPlan?.new_tag || '留空自动生成'" aria-label="目标版本" />
                </el-form-item>
                <el-form-item v-if="mode === 'incremental'" label="指定基线" class="wide">
                  <el-select
                    v-model="draft.base_tag"
                    :disabled="!canBuild"
                    :loading="versionsLoading"
                    filterable :allow-create="!erp" clearable default-first-option
                    :placeholder="erp ? '自动选择兼容基线' : (versionPlan?.latest ? `默认 ${versionPlan.latest}` : '默认使用上一版本')"
                    aria-label="指定基线"
                  >
                    <el-option v-for="tag in baselineTags" :key="tag" :label="tag" :value="tag" />
                  </el-select>
                  <p v-if="erp && versionPlan && !baselineTags.length && !versionPlan.warning" class="field-help">暂无兼容基线，将使用基础镜像全量构建。</p>
                </el-form-item>
                <el-form-item v-if="session.platformAdmin && (erp || mode === 'full')" :label="erp ? '环境基础镜像' : '基础镜像'" class="wide">
                  <el-input
                    :model-value="expectedBase || ''"
                    :placeholder="erp ? '选择环境后显示' : (app ? '应用尚未配置基础镜像' : '选择应用后显示')"
                    :title="expectedBase"
                    class="base-image-field mono"
                    aria-label="基础镜像"
                    readonly
                  />
                  <p v-if="erp && rootError" class="field-help" role="alert">{{ rootError }}</p>
                  <RouterLink v-if="erp && environmentId && session.can('environment.config') && rootError"
                    :to="{ path: '/environments/' + environmentId, query: { edit_env: '1' } }">调整环境基础镜像连接</RouterLink>
                </el-form-item>
              </div>
              <p v-if="!session.platformAdmin && rootError" class="field-help" role="alert">{{ rootError }}</p>
            </section>

            <section class="build-section" aria-labelledby="build-artifacts-title">
              <h3 id="build-artifacts-title" class="section-title">上传制品</h3>
              <el-upload v-model:file-list="fileList" drag :multiple="!erp" :limit="erp ? 1 : undefined" :accept="erp ? '.jar' : undefined"
                :auto-upload="false" :show-file-list="false" :disabled="busy || !canBuild" :on-change="selectFiles"
                :on-exceed="replaceExceeded" class="build-upload" aria-label="选择构建文件">
                <el-icon :size="26"><UploadFilled /></el-icon>
                <p>将文件拖到这里，或 <em>点击选择</em></p>
                <span>{{ erp ? '直接上传一个 JAR 文件' : '支持多个文件，同名文件将替换' }}</span>
              </el-upload>
              <ul v-if="files.length" class="build-files">
                <li v-for="file in fileList" :key="file.uid">
                  <el-icon><Document /></el-icon>
                  <div><b>{{ file.name }}</b><small v-if="app && session.platformAdmin">{{ destination(file.name) }}</small></div>
                  <span>{{ formatBytes(file.size || 0) }}</span>
                  <el-button text :icon="Delete" :disabled="busy" :aria-label="`移除 ${file.name}`" @click="removeFile(file.uid)" />
                </li>
              </ul>
              <p v-if="erp" class="field-help upload-hint">镜像内路径 <code>{{ erpArtifactPath }}</code></p>
              <p v-else-if="app && session.platformAdmin" class="field-help upload-hint">
                目标目录 <code>{{ app.target_dir || '/app' }}</code><span v-if="app.extract_zip">，ZIP 文件将解压并合并到该目录。</span>
              </p>
              <el-form-item label="构建说明" class="remark-field">
                <el-input v-model="draft.remark" :disabled="!canBuild" type="textarea" :rows="2" maxlength="500" show-word-limit placeholder="更新内容（选填）" aria-label="构建说明" />
              </el-form-item>
            </section>
          </el-form>
        </div>
        <footer class="build-submit">
          <el-progress v-if="uploading" :percentage="progress" :format="percent => percent < 100 ? `${percent}%` : '上传完成'" />
          <div class="build-submit-actions">
            <span class="section-hint" aria-live="polite">{{ files.length ? `${files.length} 个文件 · ${totalSize}` : '尚未选择构建文件' }}</span>
            <div class="action-group">
              <el-button v-if="uploading" @click="cancel()">取消上传</el-button>
              <el-button v-if="previewing" @click="cancel()">取消预览</el-button>
              <el-button :loading="previewing" :disabled="uploading || !canBuild" @click="runBuild(false)">预览计划</el-button>
              <el-button type="primary" :icon="UploadFilled" :loading="uploading" :disabled="previewing || !canBuild" @click="runBuild(true)">上传并构建</el-button>
            </div>
          </div>
        </footer>
      </section>
      <BuildJobPanel :id="jobId" @finished="buildFinished" />
    </div>

    <BuildPreviewDialog v-model="previewOpen" :plan="plan" :erp="erp"
      :files="files.map(file => ({ name: file.name, destination: session.platformAdmin ? destination(file.name) : '' }))" @submit="runBuild(true)" />
  </div>
</template>

<style scoped src="./build.scss" lang="scss"></style>
