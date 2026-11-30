<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowRight,
  Box,
  Clock,
  Folder,
  Grid,
  MessageBox,
  Monitor,
  Promotion,
} from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { usePolling } from '@/composables/workflow'
import { useContextQuery } from '@/composables/useWorkspace'
import { useSession } from '@/stores/session'
import { useInboxStore } from '@/stores/inbox'
import { formatValue } from '@/domain/format'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import EmptyState from '@/components/EmptyState.vue'
const router = useRouter(),
  session = useSession(),
  inbox = useInboxStore(),
  context = useContextQuery(),
  data = ref<LegacyFields>(),
  loading = ref(false)
const polling = usePolling(async (signal) => {
  loading.value = !data.value
  try {
    const result = await api.get<LegacyFields>('/api/workspace/overview', context.value, signal)
    if (!signal.aborted) {
      data.value = result
      if (!Object.keys(context.value).length && typeof result.counts?.pending_approvals === 'number') {
        inbox.setApprovalCount(result.counts.pending_approvals)
      }
    }
    return true
  } finally {
    if (!signal.aborted) loading.value = false
  }
}, 15000, { backoff: true })
watch(context, polling.start, { immediate: true })
const releaseEnabled = computed(() => session.can('deploy.view') && session.user?.deploy_enabled)
const showDelivery = computed(() => session.can('job.view') || releaseEnabled.value)
const metrics = computed(() =>
  [
    { key: 'projects', label: '项目', path: '/projects', icon: Folder, tone: 'blue', visible: session.can('project.view') },
    { key: 'apps', label: '应用', path: '/apps', icon: Grid, tone: 'indigo', visible: session.can('app.view') },
    {
      key: 'services',
      label: '服务',
      path: '/services',
      icon: Monitor,
      tone: 'teal',
      visible: session.can('app.view', 'namespace.view'),
    },
    {
      key: 'pending_approvals',
      label: '待我审批',
      path: '/inbox',
      icon: MessageBox,
      tone: 'amber',
      visible: releaseEnabled.value,
    },
  ].filter((m) => m.visible),
)
const pipeline = computed(() =>
  [
    {
      key: 'active_builds',
      label: '构建中',
      path: '/jobs',
      query: { status: 'active' },
      visible: session.can('job.view'),
    },
    {
      key: 'failed_builds',
      label: '失败构建',
      path: '/jobs',
      query: { status: 'failed' },
      visible: session.can('job.view'),
    },
    {
      key: 'active_releases',
      label: '发布中',
      path: '/releases',
      query: { tab: 'history', status: 'active' },
      visible: releaseEnabled.value,
    },
    {
      key: 'failed_releases',
      label: '异常发布',
      path: '/inbox',
      query: { attention: 'exceptions' },
      visible: releaseEnabled.value,
    },
  ].filter((m) => m.visible),
)
const activity = computed(() => {
  const builds: LegacyFields[] = session.can('job.view')
    ? (data.value?.jobs || []).map((r: LegacyFields) => ({ ...r, kind: 'build' }))
    : []
  const releases: LegacyFields[] = releaseEnabled.value
    ? (data.value?.deployments || []).map((r: LegacyFields) => ({ ...r, kind: 'release' }))
    : []
  return [...builds, ...releases]
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
    .slice(0, 10)
})
function go(path: string, query: LegacyFields = {}) {
  void router.push({ path, query: { ...context.value, ...query } })
}
</script>
<template>
  <div class="stack overview" :class="{ 'collection-page': !showDelivery }" v-loading="loading">
    <PageHeader title="工作台" :refresh="polling.start" />
    <el-alert v-if="polling.error.value" :title="polling.error.value" type="error" :closable="false"
      ><el-button link @click="polling.start">重试</el-button></el-alert
    >
    <div v-if="metrics.length" class="metrics">
      <button v-for="m in metrics" :key="m.key" class="metric" :data-tone="m.tone" @click="go(m.path)">
        <span class="metric-icon"
          ><el-icon><component :is="m.icon" /></el-icon></span
        ><span class="metric-label">{{ m.label }}</span
        ><b>{{ data?.counts?.[m.key] ?? '—' }}</b
        ><el-icon class="metric-arrow"><ArrowRight /></el-icon>
      </button>
    </div>
    <div v-if="pipeline.length || releaseEnabled" class="overview-pair">
      <section v-if="pipeline.length" class="hi-card">
        <div class="panel-heading">
          <h2>交付状态</h2>
          <span class="muted refresh-note"
            ><el-icon><Clock /></el-icon> 每 15 秒更新</span
          >
        </div>
        <div class="pipeline">
          <button v-for="m in pipeline" :key="m.key" @click="go(m.path, m.query)">
            <span>{{ m.label }}</span
            ><b :class="{ attention: m.key.startsWith('failed') && data?.counts?.[m.key] > 0 }">{{
              data?.counts?.[m.key] ?? '—'
            }}</b>
          </button>
        </div>
      </section>
      <section v-if="releaseEnabled" class="hi-card">
        <div class="panel-heading">
          <h2>待我审批</h2>
          <el-button link type="primary" @click="go('/inbox')">查看全部</el-button>
        </div>
        <EmptyState v-if="!data?.approvals?.length" title="暂无待审批的发布" /><button
          v-for="r in data?.approvals"
          :key="r.id"
          class="activity"
          @click="go('/inbox', { review: r.id })"
        >
          <span class="activity-mark"
            ><el-icon><MessageBox /></el-icon></span
          ><span
            ><b>{{ r.service_name || r.target_name }}</b
            ><small>{{
              [r.project_name, r.environment_name || r.namespace_name].filter(Boolean).join(' · ')
            }}</small></span
          ><StatusTag status="pending_approval" />
        </button>
      </section>
    </div>
    <article v-if="showDelivery" class="hi-card recent-deliveries" aria-labelledby="recent-deliveries-title">
      <div class="panel-heading">
        <h2 id="recent-deliveries-title">最近交付</h2>
        <div class="table-actions">
          <el-button v-if="session.can('job.view')" link type="primary" @click="go('/jobs')"
            >构建记录</el-button
          ><el-button v-if="releaseEnabled" link type="primary" @click="go('/releases', { tab: 'history' })"
            >发布记录</el-button
          >
        </div>
      </div>
      <EmptyState v-if="!activity.length" title="当前范围暂无交付记录" />
      <RouterLink
        v-for="r in activity"
        :key="r.kind + r.id"
        :to="(r.kind === 'build' ? '/jobs/' : '/releases/') + r.id"
        class="activity"
        ><span class="activity-mark"
          ><el-icon><component :is="r.kind === 'build' ? Box : Promotion" /></el-icon></span
        ><span class="activity-name"
          ><b>{{
            r.app_name && r.kind === 'build'
              ? r.app_name
              : r.service_name || r.target_name || r.app_name || '#' + r.id
          }}</b
          ><small>{{
            [
              r.kind === 'build' ? '构建' : '发布',
              '#' + r.id,
              r.project_name,
              r.new_tag || r.environment_name,
            ]
              .filter(Boolean)
              .join(' · ')
          }}</small></span
        ><StatusTag :status="r.status" /><time>{{
          formatValue('created_at', r.created_at)
        }}</time></RouterLink
      >
    </article>
    <EmptyState v-else-if="!metrics.length && !loading && !polling.error.value" title="当前账号暂无可查看的工作台数据" />
  </div>
</template>
<style scoped>
.recent-deliveries {
  display: flex;
  flex-direction: column;
  flex: 1 0 auto;
}
.recent-deliveries > .empty-state,
.overview > .empty-state {
  flex: 1 0 auto;
  justify-content: flex-start;
  padding-top: clamp(32px, 10vh, 88px);
}
.metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(145px, 1fr));
  gap: 14px;
}
.refresh-note {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.metric,
.pipeline button,
.activity {
  cursor: pointer;
  font: inherit;
}
.metric {
  --metric-color: var(--el-color-primary);
  --metric-bg: var(--el-color-primary-light-9);
  display: grid;
  grid-template-columns: auto 1fr auto;
  gap: 8px 14px;
  align-items: center;
  min-width: 0;
  text-align: left;
  padding: 20px;
  min-height: 104px;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--hi-shadow);
  color: var(--hi-text-2);
  transition: border-color 0.15s, box-shadow 0.2s, transform 0.2s;
}
.metric[data-tone='indigo'] { --metric-color: #5b4fe0; --metric-bg: #efedfd; }
.metric[data-tone='teal'] { --metric-color: #0b8585; --metric-bg: #e3f4f3; }
.metric[data-tone='amber'] { --metric-color: #d26a0b; --metric-bg: #fef1e2; }
.metric:hover {
  border-color: var(--el-color-primary-light-7);
  box-shadow: var(--hi-shadow-hover);
  transform: translateY(-1px);
}
.metric:hover .metric-arrow {
  color: var(--el-color-primary);
  transform: translateX(2px);
}
.pipeline button:hover {
  border-color: var(--el-color-primary-light-7);
  background: var(--hi-bg-hover);
}
.metric b {
  grid-column: 2;
  grid-row: 2;
  font: 600 29px var(--hi-font-num);
  font-variant-numeric: tabular-nums;
  line-height: 1;
  color: var(--hi-text-1);
}
.metric-icon,
.activity-mark {
  display: grid;
  place-items: center;
  width: 35px;
  height: 35px;
  border-radius: var(--hi-radius-sm);
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
  font-size: 19px;
}
.metric-icon {
  grid-row: span 2;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  background: var(--metric-bg);
  color: var(--metric-color);
  font-size: 20px;
}
.metric-label {
  font-size: 13px;
}
.metric-arrow {
  grid-column: 3;
  grid-row: 1/3;
  color: var(--hi-text-3);
  font-size: 13px;
  transition: color 0.15s, transform 0.2s;
}
.overview-pair {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr));
  gap: 16px;
}
.pipeline {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 9px;
}
.pipeline button {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: var(--hi-bg-soft);
  border: 1px solid transparent;
  border-radius: 8px;
  color: var(--hi-text-2);
  padding: 13px 15px;
  font-size: 13px;
}
.pipeline b {
  font: 600 20px var(--hi-font-num);
  color: var(--hi-text-1);
}
.pipeline .attention {
  color: var(--el-color-danger);
}
.overview-pair :deep(.empty-state) {
  min-height: 104px;
  padding: 8px;
}
.activity {
  display: flex;
  align-items: center;
  gap: 12px;
  border: 0;
  border-top: 1px solid var(--hi-border-light);
  padding: 12px 0;
  color: var(--hi-text-1);
  background: white;
  width: 100%;
  text-align: left;
}
.activity:hover {
  background: var(--hi-bg-soft);
}
.activity b,
.activity small {
  display: block;
  overflow-wrap: anywhere;
}
.activity small,
.activity time {
  font-size: 12px;
  color: var(--hi-text-3);
}
.activity > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}
.activity time {
  font-variant-numeric: tabular-nums;
}
@media (max-width: 767px) {
  .metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  .metric {
    padding: 14px;
    min-height: 90px;
    gap: 4px 8px;
  }
  .metric-icon {
    width: 28px;
    height: 28px;
  }
  .metric b {
    font-size: 23px;
  }
  .metric-arrow,
  .activity time {
    display: none;
  }
}
</style>
