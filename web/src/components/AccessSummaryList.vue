<script setup lang="ts">
import { computed } from 'vue'
import { WarningFilled } from '@element-plus/icons-vue'
import type { AccessGrant, AccessSummary } from '@/api/generated'
import { grantScopeText } from '@/domain/access'
import { formatValue } from '@/domain/format'

// What an account can do, grouped by where it applies: platform-wide, per project (builds) and per environment
// or namespace (releases). Grants on production targets name the production grants they still need there.
const props = defineProps<{ summary?: AccessSummary; emptyText?: string }>()
const groups = computed(() => {
  const grants = props.summary?.grants ?? []
  return [
    { key: 'global', title: '全平台', items: grants.filter(item => item.scope_type === 'global') },
    { key: 'project', title: '项目 · 构建', items: grants.filter(item => item.scope_type === 'project') },
    { key: 'release', title: '环境 · 发布', items: grants.filter(item => item.scope_type === 'environment' || item.scope_type === 'namespace') },
  ].filter(group => group.items.length)
})
function expiry(item: AccessGrant) {
  if (!item.expires_at) return { text: '长期有效', tone: '' }
  const days = Math.max(0, Math.ceil((new Date(item.expires_at).getTime() - Date.now()) / 86400000))
  return item.expiring ? { text: `${days} 天后到期`, tone: 'warning' } : { text: `至 ${formatValue('expires_at', item.expires_at)}`, tone: '' }
}
</script>

<template>
  <div v-if="summary" class="access-summary">
    <p v-if="summary.platform_admin" class="access-admin">平台管理员拥有全部权限，包括环境管理、配置模板、基础设施、应用配置、账号与系统设置。</p>
    <p v-if="!summary.enabled" class="access-disabled">账号已停用，以下授权暂不生效。</p>
    <section v-for="group in groups" :key="group.key" class="access-group" :aria-label="group.title">
      <h4>{{ group.title }}</h4>
      <ul>
        <li v-for="item in group.items" :key="item.id" class="access-grant" :class="{ 'is-off': !item.effective }">
          <div class="access-grant-head">
            <strong>{{ item.role_name || item.role }}</strong>
            <el-tag v-if="item.production || item.production_only" type="danger" size="small" effect="plain">生产</el-tag>
            <el-tag v-if="!item.effective" type="info" size="small">未生效：{{ item.reason }}</el-tag>
            <span class="access-expiry" :data-tone="expiry(item).tone">{{ expiry(item).text }}</span>
          </div>
          <p v-if="item.scope_type !== 'global'" class="access-scope">{{ grantScopeText(item) }}<template v-if="item.limits_text"> · 限 {{ item.limits_text }}</template></p>
          <ul v-if="item.capabilities.length" class="access-caps" aria-label="可执行的操作">
            <li v-for="cap in item.capabilities" :key="cap">{{ cap }}</li>
          </ul>
          <p v-if="item.production_blocked.length" class="access-blocked">
            <el-icon aria-hidden="true"><WarningFilled /></el-icon>
            <span>在生产环境中，{{ item.production_blocked.join('、') }}还需对应的生产授权</span>
          </p>
        </li>
      </ul>
    </section>
    <p v-if="!groups.length && !summary.platform_admin" class="access-empty">{{ emptyText || '尚未获得任何授权' }}</p>
  </div>
</template>

<style scoped>
.access-summary { display: grid; gap: 14px; align-content: start; }
.access-admin, .access-disabled {
  margin: 0; padding: 10px 12px; border-radius: var(--hi-radius-sm); font-size: var(--hi-type-label); line-height: 1.6;
}
.access-admin { background: var(--el-color-primary-light-9); color: var(--el-color-primary-dark-2); }
.access-disabled { background: var(--hi-unknown-bg); color: var(--hi-text-2); }
.access-group { display: grid; gap: 8px; align-content: start; }
.access-group h4 { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 500; letter-spacing: .5px; }
.access-group > ul { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.access-grant { display: grid; gap: 6px; align-content: start; padding: 10px 12px; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); background: var(--hi-bg-card); }
.access-grant.is-off { background: var(--hi-bg-soft); }
.access-grant.is-off strong, .access-grant.is-off .access-caps li { color: var(--hi-text-3); }
.access-grant-head { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.access-grant-head strong { font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-1); }
.access-expiry { margin-left: auto; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-variant-numeric: tabular-nums; }
.access-expiry[data-tone=warning] { color: var(--hi-warning-text); }
.access-scope { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-caption); overflow-wrap: anywhere; }
.access-caps { display: flex; flex-wrap: wrap; gap: 4px; margin: 0; padding: 0; list-style: none; }
.access-caps li { padding: 0 6px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: 11px; line-height: 18px; }
.access-blocked { display: flex; align-items: flex-start; gap: 6px; margin: 0; color: var(--hi-warning-text); font-size: var(--hi-type-caption); line-height: 1.5; }
.access-blocked .el-icon { flex: none; margin-top: 2px; }
.access-empty { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-label); }
</style>
