<script setup lang="ts">
import type { Environment } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowRight, Collection, Plus, Sort } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'
import { configDeliveryProfileLabel, configDeliveryProfileShortLabel, tiers, platformName } from '@/domain/environment'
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
      <ListSearch v-model="search" label="搜索环境" placeholder="环境名称或编码"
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
        <article
          v-for="env in rows"
          :key="env.id"
          class="env-card"
          :class="'tier-' + env.tier"
          :aria-label="env.name"
        >
          <div class="env-card-top">
            <h2>
              <span class="env-symbol"
                ><el-icon><Collection /></el-icon
              ></span>
              <RouterLink :to="environmentLink(env.id)" :aria-label="'打开环境 · ' + env.name">{{
                env.name
              }}</RouterLink>
            </h2>
            <div class="env-status-actions">
              <el-tag
                v-if="env.config_delivery_profile && env.config_delivery_profile !== 'swr-spring-secret'"
                size="small"
                type="info"
                effect="plain"
                :title="configDeliveryProfileLabel(env.config_delivery_profile)"
              >{{ configDeliveryProfileShortLabel(env.config_delivery_profile) }}</el-tag>
              <el-tag
              size="small"
              :type="
                env.tier === 'prod'
                  ? 'warning'
                  : env.tier === 'test'
                    ? 'success'
                    : 'primary'
              "
              >{{ formatValue('tier', env.tier) }}</el-tag
            >
            <el-dropdown v-if="session.global('environment.config')" trigger="click">
              <el-button link :aria-label="'更多 ' + env.name + ' 操作'">更多</el-button>
              <template #dropdown><el-dropdown-menu>
                <el-dropdown-item class="danger-item" @click="remove(env.id)">删除环境</el-dropdown-item>
              </el-dropdown-menu></template>
            </el-dropdown></div>
          </div>
          <code>{{ env.code }}</code>
          <dl>
            <div>
              <dt>运行平台</dt>
              <dd>{{ platformName(env.platform) }}</dd>
            </div>
            <div>
              <dt>命名空间</dt>
              <dd>{{ env.namespace_count ?? 0 }}</dd>
            </div>
            <div v-if="env.region">
              <dt>区域</dt>
              <dd>{{ env.region }}</dd>
            </div>
          </dl>
          <p class="env-updated" :class="{ review: env.config_policy === 'review-required' }">
            {{
              env.config_policy === 'review-required'
                ? '覆盖规则待确认'
                : '更新于 ' + formatValue('updated_at', env.updated_at).split(' ')[0]
            }}
          </p>
          <footer>
            <RouterLink :to="environmentLink(env.id, 'infra')"
              >基础设施 <el-icon><ArrowRight /></el-icon
            ></RouterLink>
            <RouterLink
              v-if="session.can('namespace.view', 'app.view', 'service.create', 'service.config')"
              :to="environmentLink(env.id, 'units')"
              >部署单元</RouterLink
            >
            <RouterLink
              v-if="session.can('environment.config', 'config.manage', 'namespace.view', 'service.config', 'certificate.view')"
              :to="environmentLink(env.id, 'config')"
              >配置</RouterLink
            >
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
      <ListPager v-model:page="page" v-model:size="size" :total="total" @change="list.paginate(page, size)" />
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
  grid-template-columns: repeat(auto-fit, minmax(min(100%, max(340px, (100% - 32px)/3)), 1fr));
  gap: 16px;
}
.env-card {
  position: relative;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--hi-shadow);
  padding: 20px 22px 0;
}
.env-card:only-child {
  width: min(100%, 560px);
}
.env-card:hover,
.env-card:focus-within {
  border-color: var(--el-color-primary-light-7);
  box-shadow: var(--hi-shadow-hover);
}
.env-card-top,
.env-card h2,
.env-card footer {
  display: flex;
  align-items: center;
  gap: 10px;
}
.env-card-top {
  justify-content: space-between;
}
.env-status-actions { position: relative; z-index: 1; display: flex; align-items: center; gap: 10px; flex: none; }
.env-card h2 {
  margin: 0;
  font-size: 19px;
  line-height: 1.4;
  min-width: 0;
}
.env-card h2 a {
  color: var(--hi-text-1);
  overflow-wrap: anywhere;
}
.env-card h2 a::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: var(--hi-radius);
}
.env-card footer a {
  position: relative;
  z-index: 1;
}
.env-card h2 a:hover {
  color: var(--el-color-primary);
}
.env-symbol {
  flex: none;
  display: grid;
  place-items: center;
  height: 36px;
  width: 36px;
  border-radius: 8px;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
}
.env-card code {
  margin: 4px 0 0 46px;
  font: 12px/1.5 var(--hi-font-mono);
  color: var(--hi-text-2);
  overflow-wrap: anywhere;
}
.env-card dl {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(80px, 1fr));
  gap: 12px;
  margin: 18px 0 10px;
}
.env-card dt,
.env-updated {
  font-size: 12px;
  color: var(--hi-text-2);
}
.env-card dd {
  margin: 4px 0 0;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.env-updated {
  margin: 4px 0 12px;
}
.env-updated.review {
  color: var(--el-color-warning-dark-2);
}
.env-card footer {
  gap: 6px 20px;
  flex-wrap: wrap;
  border-top: 1px solid var(--hi-border-light);
  margin-top: auto;
}
.env-card footer a {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  min-height: 44px;
  font-size: 13px;
}
.env-card footer a:first-child {
  font-weight: 600;
}
@media (max-width: 767px) {
  .directory-toolbar { gap: 10px; }
  .directory-toolbar > .search-form { order: 2; flex-basis: 100%; }
  .directory-actions { gap: 6px; flex-wrap: wrap; }
  .env-card {
    padding: 16px 18px 0;
  }
  .env-card h2 a {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
  }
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
