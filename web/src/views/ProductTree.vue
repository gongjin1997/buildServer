<script setup lang="ts">
import type { CatalogUnit } from '@/api/models'
import type { ProductApp, ProductProject, BuildJob } from '@/api/generated'
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { Folder, FolderOpened, Grid, Plus, Search } from '@element-plus/icons-vue'
import { useRouter, useRoute } from 'vue-router'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import PageHeader from '@/components/PageHeader.vue'
import EmptyState from '@/components/EmptyState.vue'
import RowMenu from '@/components/RowMenu.vue'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import AppDisplayNameImport from '@/components/AppDisplayNameImport.vue'
import { recycleObject } from '@/composables/useRecycle'
import type { ProductTree } from '@/api/generated'
const router = useRouter(),
  route = useRoute(),
  session = useSession()
const projects = ref<ProductProject[]>([]),
  error = ref(''),
  loading = ref(false)
const query = ref(typeof route.query.tree_q === 'string' ? route.query.tree_q : '')
let queryTimer: ReturnType<typeof setTimeout> | undefined
watch(() => route.query.tree_q, (value) => {
  const next = typeof value === 'string' ? value : ''
  if (next !== query.value) query.value = next
})
watch(query, (term) => {
  clearTimeout(queryTimer)
  queryTimer = setTimeout(() => {
    const current = typeof route.query.tree_q === 'string' ? route.query.tree_q : ''
    if (term !== current) void router.replace({ query: { ...route.query, tree_q: term || undefined } })
  }, 180)
})
onScopeDispose(() => clearTimeout(queryTimer))
const matches = (s: string) => s.toLowerCase().includes(query.value.trim().toLowerCase())
const visible = computed(() =>
  projects.value
    .map(
      p => ({ ...p, filtered: matches(p.name) ? p.apps : p.apps.filter(a => matches(a.name) || matches(a.display_name || '')) }),
    )
    .filter((p) => matches(p.name) || p.filtered.length),
)
const selected = computed(
  () => visible.value.find((p) => p.id === Number(route.query.project_id)) || visible.value[0],
)
const app = computed(() => selected.value?.filtered.find(a => a.id === Number(route.query.app_id)))
const filters = computed(() => ({ project_id: selected.value?.id, app_id: app.value?.id }))
const serviceTable = ref<TableHandle>()
const jobTable = ref<TableHandle>()
const appTable = ref<TableHandle>()
const namingOpen = ref(false)
async function namesApplied() {
  await Promise.all([load(), appTable.value?.reload()])
}
function choose(p: ProductProject, a?: ProductApp) {
  void router.replace({ path: '/products', query: { ...route.query, project_id: p.id, app_id: a?.id } })
}
let pending: AbortController | undefined
onScopeDispose(() => pending?.abort())
async function load() {
  pending?.abort()
  const request = new AbortController()
  pending = request
  loading.value = true
  try {
    const result = await api.get<ProductTree>('/api/product-tree', {}, request.signal)
    if (!request.signal.aborted) { projects.value = result.items; error.value = '' }
  } catch (e) {
    if (!request.signal.aborted) error.value = errorMessage(e, '产品树加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
async function refreshAll() {
  await Promise.all([load(), serviceTable.value?.reload(), jobTable.value?.reload(), appTable.value?.reload()])
}
async function remove(type: 'project' | 'app' | 'service', id: number) {
  if (!await recycleObject(type, id)) return
  useWorkspaceStore().invalidate()
  await load()
  let navigated = false
  if (type === 'project' && Number(route.query.project_id) === id) {
    navigated = true
    await router.replace({query: {...route.query, project_id: selected.value?.id, app_id: undefined}})
  } else if (type === 'app' && Number(route.query.app_id) === id) {
    navigated = true
    await router.replace({query: {...route.query, app_id: undefined}})
  }
  if (!navigated) await Promise.all([serviceTable.value?.reload(), jobTable.value?.reload(), appTable.value?.reload()])
}
onMounted(load)
</script>
<template>
  <div class="stack">
    <PageHeader title="应用管理" :refresh="refreshAll" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div v-loading="loading" class="product-layout">
      <aside class="hi-card tree-panel" aria-label="产品目录">
        <div class="panel-heading tree-tools">
          <h2>项目与应用</h2>
          <el-button v-if="session.global('project.manage')" link type="primary" :icon="Plus"
            @click="router.push('/projects?create=1')">新增项目</el-button>
        </div>
        <el-input v-model="query" :prefix-icon="Search" clearable placeholder="搜索项目或应用" aria-label="搜索项目或应用" />
        <EmptyState v-if="!loading && !visible.length" :title="query ? '没有匹配的项目或应用' : '暂无项目'" />
        <div v-for="p in visible" :key="p.id" class="branch">
          <div class="tree-row">
            <button class="node-select" :aria-current="selected?.id === p.id && !app ? 'page' : undefined" @click="choose(p)">
              <el-icon aria-hidden="true"><component :is="selected?.id === p.id ? FolderOpened : Folder" /></el-icon>
              <span class="branch-name">{{ p.name }}</span>
              <small :aria-label="p.apps.length + '个应用'">{{ p.apps.length }}</small>
            </button>
            <RowMenu v-if="session.scoped('project', p.id, 'app.manage') || session.global('project.manage')" :label="'更多 ' + p.name + ' 操作'">
              <el-dropdown-item v-if="session.scoped('project', p.id, 'app.manage')" @click="router.push({path:'/apps/new',query:{project_id:p.id}})">新增应用</el-dropdown-item>
              <el-dropdown-item v-if="session.platformAdmin" @click="router.push('/projects/' + p.id + '?edit_orgs=1')">镜像组织授权</el-dropdown-item>
              <el-dropdown-item v-if="session.global('project.manage')" class="danger-item" @click="remove('project', p.id)">删除项目</el-dropdown-item>
            </RowMenu>
          </div>
          <div v-if="selected?.id === p.id || query" class="leaves">
            <div v-for="a in p.filtered" :key="a.id" class="tree-row">
              <button class="node-select" :aria-current="app?.id === a.id ? 'page' : undefined" @click="choose(p,a)">
                <el-icon aria-hidden="true"><Grid /></el-icon><span>{{ a.name }}</span><small v-if="a.display_name" class="app-cn">{{ a.display_name }}</small>
              </button>
              <RowMenu v-if="session.scoped('project', p.id, 'app.manage')" :label="'更多 ' + a.name + ' 操作'">
                <el-dropdown-item @click="router.push('/apps/'+a.id+'/edit')">编辑应用</el-dropdown-item>
                <el-dropdown-item class="danger-item" @click="remove('app', a.id)">删除应用</el-dropdown-item>
              </RowMenu>
            </div>
          </div>
        </div>
      </aside>
      <div v-if="selected" class="stack">
        <section class="hi-card identity">
          <div class="identity-copy"><h2>{{ app?.name || selected.name }}<small v-if="app?.display_name" class="identity-cn">{{ app.display_name }}</small></h2>
          <span class="muted"
            >{{ app ? selected.name + ' / 应用' : selected.slug || '项目' }}</span
          >
          </div>
          <div class="table-actions">
            <el-button
              v-if="app || session.scoped('project', selected.id, 'project.view')"
              @click="router.push((app ? '/apps/' : '/projects/') + (app?.id || selected.id))"
              >{{ app ? '应用详情' : '项目详情' }}</el-button
            >
            <el-button
              v-if="!app && session.platformAdmin"
              @click="router.push('/projects/' + selected.id + '?edit_orgs=1')"
              >镜像组织授权</el-button
            >
            <el-button
              v-if="!app && session.scoped('project', selected.id, 'app.manage') && selected.apps.length"
              @click="namingOpen = true"
              >批量设置中文名称</el-button
            >
            <el-button
              v-if="!app && session.scoped('project', selected.id, 'app.manage')"
              type="primary"
              @click="router.push({ path: '/apps/new', query: { project_id: selected.id } })"
              >新增应用</el-button
            >
            <el-button
              v-if="app && session.can('service.create')"
              @click="router.push({ path: '/services/new', query: filters })"
              >新增部署单元</el-button
            >
            <el-button
              v-if="app && session.scoped('project', selected.id, 'build.run')"
              type="primary"
              @click="router.push({ path: '/build', query: filters })"
              >构建镜像</el-button
            >

          </div>
        </section>
        <!-- @vue-generic {CatalogUnit} -->
        <DataTable
          v-if="app"
          ref="serviceTable"
          endpoint="/api/services"
          :params="filters"
          title="各环境的服务"
          :columns="[
            { field: 'name', title: '服务' },
            { field: 'environment_name', title: '环境' },
            { field: 'namespace_name', title: '命名空间' },
          ]"
          ><template #actions="{ row }">
            <el-button link type="primary" @click="router.push('/services/' + row.id)">查看服务</el-button>
            <el-button v-if="row.permissions?.['service.delete']" link type="danger" @click="remove('service', row.id)">删除</el-button>
          </template></DataTable>
        <!-- @vue-generic {BuildJob} -->
        <DataTable
          v-if="app && session.scoped('project', selected.id, 'job.view')"
          ref="jobTable"
          endpoint="/api/jobs"
          :params="filters"
          title="构建记录"
          :columns="[
            { field: 'id', title: '构建编号' },
            { field: 'new_tag', title: '版本' },
            { field: 'status', title: '状态' },
          ]"
          ><template #actions="{ row }"
            ><el-button link type="primary" @click="router.push('/jobs/' + row.id)">详情</el-button
            ><el-button
              v-if="row.status === 'success' && row.digest && session.user?.deploy_enabled && session.can('service.deploy')"
              link
              type="primary"
              @click="router.push({ path: '/releases', query: { action: 'publish', project_id: selected.id, app_id: app.id, job_id: row.id } })"
              >发布此版本</el-button
            ></template
          ></DataTable
        >
        <!-- @vue-generic {ProductApp} -->
        <DataTable v-if="!app && session.scoped('project', selected.id, 'app.view')" ref="appTable"
          endpoint="/api/apps" :params="{ project_id: selected.id }" title="项目应用" empty-title="项目下暂无应用"
          :actions="session.scoped('project', selected.id, 'app.manage')" :columns="[
            { field: 'name', title: '应用名称' }, { field: 'display_name', title: '中文名称' }, ...(session.platformAdmin ? [{ field: 'repository', title: '镜像仓库' },
            { field: 'default_mode', title: '构建方式' }, { field: 'platform', title: '目标架构' }] : []),
          ]">
          <template #cell-platform="{ value }">{{ value || '沿用基础镜像' }}</template>
          <template #cell-name="{ row }">
            <RouterLink :to="{ path: '/products', query: { ...route.query, project_id: selected.id, app_id: row.id, tree_q: undefined } }">
              {{ row.name }}
            </RouterLink>
          </template>
          <template #actions="{ row }"><el-button link type="danger" @click="remove('app', row.id)">删除</el-button></template>
        </DataTable>
        <section v-else-if="!app" class="hi-card page-fill"><EmptyState title="当前账号无权查看此项目的应用" /></section>
      </div>
    </div>
    <AppDisplayNameImport v-if="selected" v-model="namingOpen" :project-id="selected.id" @applied="namesApplied" />
  </div>
</template>
<style scoped>
.product-layout {
  flex: 1 0 auto;
  display: grid;
  grid-template-columns: clamp(245px, 25%, 345px) minmax(0, 1fr);
  gap: var(--hi-gap);
}
.tree-panel:only-child { grid-column: 1 / -1; }
.product-layout .table-panel { flex: 1 0 auto; }
.tree-tools { margin-bottom: 12px; }
.tree-panel > .el-input { margin-bottom: 8px; }
.identity {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}
.identity-copy { min-width: 0; overflow-wrap: anywhere; }
.identity h2 { margin: 0 0 3px; }
.identity-cn { margin-inline-start: 8px; font-size: 14px; font-weight: 400; color: var(--hi-text-2); }
.app-cn { color: var(--hi-text-3); font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tree-row { display: flex; align-items: center; gap: 4px; }
.node-select {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  background: transparent;
  border: 0;
  border-radius: var(--hi-radius-sm);
  padding: 7px 8px;
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
  color: var(--hi-text-2);
}
.branch-name { flex: 1; color: var(--hi-text-1); font-weight: 500; }
.branch small { color: var(--hi-text-3); font: var(--hi-type-caption) var(--hi-font-num); }
.node-select:hover { background: var(--hi-bg-soft); }
.branch [aria-current=page] { background: var(--hi-sider-active-bg); color: var(--el-color-primary); }
.branch [aria-current=page] .branch-name { color: inherit; }
.leaves { margin-left: 16px; padding-left: 8px; border-left: 1px solid var(--hi-border); }
.leaves .node-select { font-size: var(--hi-type-label); }
@media (max-width: 767px) {
  .product-layout { grid-template-columns: minmax(0, 1fr); grid-template-rows: auto 1fr; }
  .node-select { min-height: 44px; }
  .tree-panel:not(:only-child) { max-height: 36vh; overflow: auto; }
  .tree-panel:only-child { grid-row: 1 / -1; }
}
</style>
