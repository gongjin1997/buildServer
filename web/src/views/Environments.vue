<script setup lang="ts">
import type { Environment } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MoreFilled, Plus, Sort } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'
import { tiers } from '@/domain/environment'
import { formatValue } from '@/domain/format'
import { useTable } from '@/composables/useTable'
import { useListLocation } from '@/composables/useListLocation'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import PageHeader from '@/components/PageHeader.vue'
import ListSearch from '@/components/ListSearch.vue'
import EmptyState from '@/components/EmptyState.vue'
import ListPager from '@/components/ListPager.vue'
import { recycleObject } from '@/composables/useRecycle'

const route = useRoute(),
  router = useRouter(),
  session = useSession()
const { rows, total, page, size, loading, error, load } = useTable<Environment>((params, signal) =>
  api.get<PageResult<Environment>>('/api/environments', params, signal),
)
const search = ref('')
const list = useListLocation(() => (route.query.tab ? 'env_' : ''))
const query = computed(() => list.value('q'))
const tier = computed(() => tiers.find((t) => t.value === list.value('tier'))?.value || '')
const sortChoices = [
  { value: 'stage', label: '按环境级别' },
  { value: 'updated', label: '最近更新' },
  { value: 'name', label: '按环境名称' },
]
const order = computed(() => sortChoices.find((s) => s.value === list.value('sort')) || sortChoices[0]!)
async function reload() {
  const corrected = await load({ q: query.value, tier: tier.value, sort: order.value.value })
  if (corrected !== undefined) await list.paginate(corrected, size.value)
}
watch(
  query,
  (value) => {
    search.value = value
  },
  { immediate: true },
)
watch(
  [query, tier, order, list.page, list.size],
  () => {
    page.value = list.page.value
    size.value = list.size.value
    void reload()
  },
  { immediate: true },
)
function filter(values: { q?: string; tier?: string; sort?: string }) {
  void list.filter(values)
}
function reset() {
  search.value = ''
  filter({ q: undefined, tier: undefined })
}
function environmentLink(id: number, tab?: string, panel?: string) {
  const { env_q, env_tier, env_sort, env_page, env_size, ...context } = route.query
  const query = tab ? { tab, panel } : route.query.tab ? context : {}
  return { path: '/environments/' + id, query, state: { environmentList: route.fullPath } }
}
async function remove(id: number) {
  if (await recycleObject('environment', id)) {
    useWorkspaceStore().invalidate()
    await reload()
  }
}
</script>
<template>
  <div class="stack collection-page environment-directory">
    <PageHeader title="环境管理" :refresh="reload" />
    <div class="directory-toolbar">
      <el-radio-group :model-value="tier" class="tier-filters" aria-label="环境级别" @update:model-value="filter({ tier: String($event) || undefined })">
        <el-radio-button v-for="t in [{value: '', label: '全部环境'}, ...tiers]" :key="t.value" :value="t.value">{{ t.label }}</el-radio-button>
      </el-radio-group>
      <ListSearch v-model="search" label="搜索环境" placeholder="搜索环境名称或编码" instant
        @submit="filter({q: $event || undefined})" @reset="filter({q: undefined})" />
      <div class="table-actions directory-actions">
        <el-dropdown trigger="click" @command="filter({ sort: $event })">
          <el-button :icon="Sort" :aria-label="'环境排序 · ' + order.label">{{ order.label }}</el-button>
          <template #dropdown><el-dropdown-menu>
            <el-dropdown-item v-for="choice in sortChoices" :key="choice.value" :command="choice.value"
              :disabled="choice.value === order.value">{{ choice.label }}</el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
        <el-button
          v-if="session.global('environment.config')"
          type="primary"
          :icon="Plus"
          @click="router.push({ path: '/environments/new', query: route.query })"
          >新增环境</el-button
        >
      </div>
    </div>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false"
      ><el-button link @click="reload">重试</el-button></el-alert
    >
    <section v-else class="directory-results" v-loading="loading" aria-label="环境列表" :aria-busy="loading">
      <div v-if="rows.length" class="env-grid">
        <article v-for="env in rows" :key="env.id" class="env-card" :data-tier="env.tier" :aria-label="env.name">
          <header class="env-card-head">
            <div class="env-card-name">
              <h2><RouterLink :to="environmentLink(env.id)" :aria-label="'打开环境 · ' + env.name">{{ env.name }}</RouterLink></h2>
              <span class="env-card-code">{{ env.code }}<template v-if="env.slice"> · 切片 {{ env.slice }}</template><template v-if="env.arch"> · {{ String(env.arch).toUpperCase() }}</template> · {{ formatValue('updated_at', env.updated_at).split(' ')[0] }} 更新</span>
            </div>
            <span class="env-tier" :data-tier="env.tier">{{ formatValue('tier', env.tier) }}</span>
            <el-dropdown v-if="session.environment(env.id, 'environment.config', env.tier)" trigger="click" class="env-card-more">
              <el-button text :aria-label="'更多 ' + env.name + ' 操作'"><el-icon><MoreFilled /></el-icon></el-button>
              <template #dropdown><el-dropdown-menu>
                <el-dropdown-item @click="router.push(environmentLink(env.id, 'tools', 'cce-baseline'))">导入集群快照</el-dropdown-item>
                <el-dropdown-item divided class="danger-item" @click="remove(env.id)">删除环境</el-dropdown-item>
              </el-dropdown-menu></template>
            </el-dropdown>
          </header>
          <dl class="env-figures">
            <div>
              <dt>部署单元</dt>
              <dd><strong>{{ env.unit_count ?? 0 }}</strong><span v-if="env.draft_unit_count" class="env-figure-note">{{ env.draft_unit_count }} 个待核验</span></dd>
            </div>
            <div>
              <dt>命名空间</dt>
              <dd><strong>{{ env.namespace_count ?? 0 }}</strong></dd>
            </div>
            <div>
              <dt>最近发布</dt>
              <dd><span class="env-figure-date">{{ env.last_release_at ? formatValue('created_at', env.last_release_at).split(' ')[0] : '尚未发布' }}</span></dd>
            </div>
          </dl>
          <p v-if="env.config_policy === 'review-required'" class="env-card-alert">覆盖规则待确认，发布前请核对</p>
          <footer class="env-card-links">
            <RouterLink :to="environmentLink(env.id, 'infra')">基础设施</RouterLink>
            <RouterLink v-if="session.can('namespace.view', 'app.view', 'service.create', 'service.config')" :to="environmentLink(env.id, 'units')">部署单元</RouterLink>
            <RouterLink v-if="session.can('environment.config', 'config.manage', 'namespace.view', 'service.config', 'certificate.view')"
              :to="environmentLink(env.id, 'config')">配置</RouterLink>
            <RouterLink v-if="session.can('namespace.view', 'app.view', 'environment.config', 'service.config', 'deploy.view')"
              :to="environmentLink(env.id, 'release')">发布</RouterLink>
          </footer>
        </article>
      </div>
      <EmptyState v-else-if="!loading" :title="query || tier ? '没有匹配的环境' : '暂无环境'">
        <el-button v-if="query || tier" link type="primary" @click="reset">清除筛选</el-button>
        <el-button v-else-if="session.global('environment.config')" type="primary" :icon="Plus"
          @click="router.push({ path: '/environments/new', query: route.query })">新增环境</el-button>
      </EmptyState>
      <ListPager sticky v-model:page="page" v-model:size="size" :total="total" @change="list.paginate(page, size)" />
    </section>
  </div>
</template>
<style scoped>
.directory-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 12px 20px; min-width: 0; }
.directory-toolbar > .search-form { flex: 1 1 310px; }
.directory-actions { margin-left: auto; }
.tier-filters { max-width: 100%; }
.directory-results {
  min-width: 0;
  flex: 1 0 auto;
  display: flex;
  flex-direction: column;
}
.directory-results > .empty-state { flex: 1 0 auto; }
.env-grid {
  flex: 1 0 auto;
  align-content: start;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
  gap: 16px;
}
.env-card {
  --tier: var(--el-color-primary);
  position: relative;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 18px 20px 0;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--hi-shadow);
  transition: border-color .15s, box-shadow .15s, transform .15s;
}
.env-card[data-tier=test] { --tier: var(--el-color-success); }
.env-card[data-tier=prod] { --tier: var(--el-color-warning); }
.env-card::before {
  content: ''; position: absolute; inset: -1px auto -1px -1px; width: 4px; border-radius: var(--hi-radius) 0 0 var(--hi-radius); background: var(--tier);
}
.env-card:hover, .env-card:focus-within { border-color: var(--el-color-primary-light-7); box-shadow: var(--hi-shadow-hover); }
.env-card-head { display: flex; align-items: flex-start; gap: 10px; }
.env-card-name { display: grid; gap: 2px; flex: 1; min-width: 0; }
.env-card h2 { margin: 0; font-size: 18px; line-height: 26px; font-weight: 600; }
.env-card h2 a { color: var(--hi-text-1); overflow-wrap: anywhere; }
.env-card h2 a::after { content: ''; position: absolute; inset: 0; border-radius: var(--hi-radius); }
.env-card h2 a:hover { color: var(--el-color-primary); }
.env-card-code { color: var(--hi-text-3); font-size: var(--hi-type-caption); overflow-wrap: anywhere; }
.env-tier {
  flex: none; margin-top: 3px; padding: 0 8px; border-radius: 999px; font-size: 12px; line-height: 20px;
  color: var(--el-color-primary-dark-2); background: var(--el-color-primary-light-9);
}
.env-tier[data-tier=test] { color: var(--el-color-success-dark-2); background: var(--el-color-success-light-9); }
.env-tier[data-tier=prod] { color: var(--hi-warning-text); background: var(--el-color-warning-light-9); }
.env-card-more { position: relative; z-index: 1; margin: -2px -8px 0 0; }
.env-figures { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; margin: 0; padding: 12px 14px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.env-figures dt { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.env-figures dd { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 6px; margin: 4px 0 0; min-width: 0; }
.env-figures strong { color: var(--hi-text-1); font: 600 20px/1.2 var(--hi-font-num); font-variant-numeric: tabular-nums; }
.env-figure-note { color: var(--hi-warning-text); font-size: var(--hi-type-caption); }
.env-figure-date { color: var(--hi-text-1); font-size: var(--hi-type-label); font-variant-numeric: tabular-nums; line-height: 24px; }
.env-card-alert { margin: -6px 0 0; color: var(--hi-warning-text); font-size: var(--hi-type-caption); }
.env-card-links {
  position: relative; z-index: 1; display: flex; align-items: center; flex-wrap: wrap; gap: 4px 18px; margin-top: auto;
  border-top: 1px solid var(--hi-border-light);
}
.env-card-links a { display: inline-flex; align-items: center; min-height: 42px; font-size: var(--hi-type-label); }
.env-card-updated { margin-left: auto; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-variant-numeric: tabular-nums; }
@media (max-width: 767px) {
  .directory-toolbar { gap: 10px; }
  .directory-toolbar > .search-form { order: 2; flex-basis: 100%; }
  .directory-actions { gap: 6px; flex-wrap: wrap; }
  .env-card { padding: 16px 16px 0; }
  .env-card-updated { display: none; }
}
@media (min-width: 768px) {
  .directory-toolbar {
    display: grid; grid-template-columns: max-content minmax(0, 1fr) max-content;
    align-items: end; gap: 10px;
  }
  .directory-toolbar > .tier-filters, .directory-toolbar > .search-form, .directory-toolbar > .directory-actions {
    grid-column: auto; grid-row: auto; width: auto; min-width: 0;
  }
  .directory-toolbar > .directory-actions { flex-wrap: nowrap; justify-self: end; }
}
@media (min-width: 768px) and (max-width: 1199px) {
  .directory-toolbar { grid-template-columns: minmax(0, 1fr) max-content; }
  .directory-toolbar :deep(.el-radio-button__inner), .directory-actions :deep(.el-button) { padding-inline: 9px; }
  .directory-toolbar > .tier-filters { grid-area: 1 / 1 / 2 / -1; justify-self: start; }
  .directory-toolbar > .search-form { grid-area: 2 / 1 / 3 / 2; }
  .directory-toolbar > .directory-actions { grid-area: 2 / 2 / 3 / 3; }
}
</style>
