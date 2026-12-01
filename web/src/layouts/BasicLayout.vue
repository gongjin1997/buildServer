<script setup lang="ts">
import { safeStorage } from '@/domain/storage'
import { computed, onMounted, onScopeDispose, nextTick, provide, ref, shallowRef, useTemplateRef, watch, watchPostEffect } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowDown, ArrowRight, Box, Close, Expand, Fold, Lock, Menu, SwitchButton, User,
} from '@element-plus/icons-vue'
import MenuIcon from '@/components/MenuIcon.vue'
import WorkspaceSearch from '@/components/WorkspaceSearch.vue'
import { provideEditorPages } from '@/composables/useEditorPages'
import { useContextQuery } from '@/composables/useWorkspace'
import { useContentScroll } from '@/composables/useContentScroll'
import { ElMessage } from 'element-plus'
import { canOpenPage, visibleMenu, environmentEntry, environmentTools } from '@/domain/navigation'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import InboxBell from '@/components/InboxBell.vue'
import RecycleDialog from '@/components/RecycleDialog.vue'
import { pageTitleKey, pageHeaderTargetKey } from '@/components/PageHeader.vue'

const session = useSession(),
  route = useRoute(),
  router = useRouter()
const tablet = window.matchMedia('(min-width: 768px) and (max-width: 1023px)')
const tabletView = ref(tablet.matches)
const desktopCollapsed = ref(safeStorage.get('swr-v4:collapsed') === 'true')
const tabletCollapsed = ref(safeStorage.get('swr-v4:tablet-collapsed') !== 'false')
const collapsed = computed({
  get: () => tabletView.value ? tabletCollapsed.value : desktopCollapsed.value,
  set: (value: boolean) => {
    if (tabletView.value) tabletCollapsed.value = value
    else desktopCollapsed.value = value
    safeStorage.set(tabletView.value ? 'swr-v4:tablet-collapsed' : 'swr-v4:collapsed', String(value))
  },
})
function resizeNavigation(event: MediaQueryListEvent) { tabletView.value = event.matches }
tablet.addEventListener('change', resizeNavigation)
onScopeDispose(() => tablet.removeEventListener('change', resizeNavigation))
const mobileOpen = ref(false),
  navButton = useTemplateRef<HTMLButtonElement>('navButton')
const content = useTemplateRef<HTMLElement>('content')
useContentScroll(content)
const { target: editorTarget, active: editorActive } = provideEditorPages(content)
watch(
  () => route.fullPath,
  () => {
    if (mobileOpen.value) {
      mobileOpen.value = false
      nextTick(() => content.value?.focus())
    }
  },
)
function closeMenu() {
  if (mobileOpen.value) {
    mobileOpen.value = false
    navButton.value?.focus()
  }
}
const menu = computed(() =>
  session.user?.must_change_password ? [] : visibleMenu((page) => canOpenPage(page, session)),
)
const tool = computed(() =>
  environmentTools.find((e) => route.path === e.path || route.path.startsWith(e.path + '/')),
)
const sectionPath = computed(() => {
  if (tool.value?.path === '/presets') return '/templates'
  if (tool.value?.path === '/clusters') return '/connections'
  return tool.value ? environmentEntry.path : '/' + route.path.split('/')[1]
})
const family = computed(() =>
  menu.value.flatMap((g) => g.children).find((f) => f.pages.some((p) => p.path === sectionPath.value || (p.path==='/products' && ['/projects','/apps'].includes(sectionPath.value)))),
)
const groupTitle = computed(
  () => menu.value.find((g) => g.children.some((f) => f.title === family.value?.title))?.title || '个人中心',
)
const familyPath = computed(() => family.value?.pages[0]?.path)
const familyNavigation = computed(() => {
  const sections = family.value?.sections
  if (!sections || route.path !== sectionPath.value) return []
  const activeSection = sections.find((section) => section.pages.some((page) => page.path === route.path))
  const levels = [{
    label: family.value!.title,
    links: sections.map((section) => ({ title: section.title, path: section.pages[0]!.path, active: section === activeSection })),
  }]
  if (activeSection && activeSection.pages.length > 1) {
    levels.push({
      label: activeSection.title,
      links: activeSection.pages.map((page) => ({ title: page.title, path: page.path, active: page.path === route.path })),
    })
  }
  return levels
})
const scope = useContextQuery()
function sectionLink(path: string) {
  return path === '/services' || path === '/releases' ? { path, query: scope.value } : path
}
const familyTabs = useTemplateRef<HTMLElement[]>('familyTabs')
watchPostEffect(() => {
  if (!route.path) return
  for (const nav of familyTabs.value || []) {
    const tab = nav.querySelector<HTMLElement>('[aria-current="page"]')
    if (!tab) continue
    if (tab.offsetLeft < nav.scrollLeft) nav.scrollLeft = tab.offsetLeft
    else if (tab.offsetLeft + tab.offsetWidth > nav.scrollLeft + nav.clientWidth) {
      nav.scrollLeft = tab.offsetLeft + tab.offsetWidth - nav.clientWidth
    }
  }
})
const heading = shallowRef<{title: string; object: boolean}>()
provide(pageTitleKey, (title, object) => {
  const current = { title, object }
  heading.value = current
  return () => { if (heading.value === current) heading.value = undefined }
})
const title = computed(() => heading.value?.title || String(route.meta.title || '工作台'))
const parent = computed(() => {
  // A family with sections (系统设置) names itself even on its first page.
  if (!familyPath.value || familyPath.value === route.path && !family.value?.sections || family.value?.title === title.value) return
  let to = familyPath.value
  if (route.path.startsWith('/environments/') && to === '/environments') {
    const origin = router.options.history.state?.environmentList
    if (typeof origin === 'string' && /^\/environments(?:\?|$)/.test(origin)) to = origin
  }
  return { to, name: family.value?.title }
})
const pageHeaderTarget = useTemplateRef<HTMLElement>('pageHeaderTarget')
provide(pageHeaderTargetKey, pageHeaderTarget)
const canSearch = computed(() => session.can('project.view', 'app.view', 'namespace.view') ||
  session.global('environment.config') || session.global('config.manage'))
async function command(value: string) {
  if (value !== 'logout') {
    await router.push(value)
    return
  }
  try {
    await session.logout()
    await router.replace('/login')
  } catch (e) {
    ElMessage.error(errorMessage(e, '退出登录失败'))
  }
}

onMounted(() => {
  if (!session.loaded || !session.version) session.loadBrand().catch(() => {})
})
</script>
<template>
  <div class="layout" :class="{ collapsed, 'mobile-open': mobileOpen }" @keydown.esc="closeMenu">
    <a class="skip-link" href="#main">跳到主要内容</a>
    <aside id="main-menu" class="sider" aria-label="主导航">
      <RouterLink class="logo" to="/" :aria-label="session.siteName + '首页'"
        ><span class="brand-mark" aria-hidden="true"><el-icon :size="17"><Box /></el-icon></span
        ><span class="brand"><b>{{session.siteName}}</b></span></RouterLink
      >
      <nav class="menu" aria-label="工作区导航">
        <section v-for="group in menu" :key="group.title">
          <div class="group-title">{{ group.title }}</div>
          <RouterLink
            v-for="item in group.children"
            :key="item.title"
            :to="item.pages[0]!.path"
            class="item"
            :class="{ active: family?.title === item.title }"
            :title="item.title"
            :aria-label="item.title"
            :aria-current="family?.title === item.title ? 'page' : undefined"
          >
            <MenuIcon :name="item.icon" />
            <span class="label">{{ item.title }}</span>
          </RouterLink>
        </section>
      </nav>
      <div class="sider-foot">
        <span v-if="!collapsed">{{ session.version || 'v4' }}</span
        ><el-button
          text
          circle
          :icon="collapsed ? Expand : Fold"
          :aria-label="collapsed ? '展开侧栏' : '收起侧栏'"
          @click="collapsed = !collapsed"
        />
      </div>
    </aside>
    <div class="workspace">
      <header class="shell-header">
        <button
          ref="navButton"
          class="mobile-toggle"
          aria-controls="main-menu"
          :aria-expanded="mobileOpen"
          :aria-label="mobileOpen ? '收起导航' : '展开导航'"
          @click="mobileOpen = !mobileOpen"
        >
          <el-icon><component :is="mobileOpen ? Close : Menu" /></el-icon>
        </button>
        <nav class="breadcrumbs" aria-label="页面位置">
          <span class="crumb-group">{{ groupTitle }}</span><span class="separator crumb-group" aria-hidden="true">/</span>
          <template v-if="parent">
            <RouterLink :to="parent.to" class="parent-crumb">{{ parent.name }}</RouterLink>
            <el-icon class="parent-crumb"><ArrowRight /></el-icon>
          </template>
          <component :is="heading?.object ? 'span' : 'h1'" class="current-title" aria-current="page" :title="title">{{ title }}</component>
        </nav>
        <WorkspaceSearch v-if="canSearch && !session.user?.must_change_password && !editorActive" />
        <div class="shell-actions">
          <div ref="pageHeaderTarget" v-show="!editorActive" class="refresh-target" />
          <InboxBell v-if="!session.user?.must_change_password" />
          <el-dropdown trigger="click" @command="command"
            ><button class="user" aria-label="用户菜单">
              <span class="avatar">{{
                (session.user?.display_name || session.user?.username || 'U').slice(0, 1)
              }}</span
              ><span class="who"
                ><b>{{ session.user?.display_name || session.user?.username }}</b
                ><small>{{ session.user?.platform_admin ? '平台管理员' : '授权用户' }}</small></span
              ><el-icon><ArrowDown /></el-icon>
            </button>
            <template #dropdown
              ><el-dropdown-menu
                ><el-dropdown-item v-if="!session.user?.must_change_password" command="/account" :icon="User">个人账号</el-dropdown-item
                ><el-dropdown-item command="/account/password" :icon="Lock">修改密码</el-dropdown-item
                ><el-dropdown-item command="logout" divided :icon="SwitchButton"
                  >退出登录</el-dropdown-item
                ></el-dropdown-menu
              ></template
            ></el-dropdown
          >
        </div>
      </header>
      <main ref="content" class="content" id="main" tabindex="-1">
        <div v-show="!editorActive" class="page-frame">
          <nav v-for="level in familyNavigation" :key="level.label" ref="familyTabs" class="family-links" :aria-label="level.label">
            <RouterLink v-for="link in level.links" :key="link.path" :to="sectionLink(link.path)" :aria-current="link.active ? 'page' : undefined">{{ link.title }}</RouterLink>
          </nav>
          <router-view v-slot="{ Component }"><component :is="Component" :key="route.name === 'service-onboarding' ? route.name : route.path" /></router-view>
        </div>
        <div v-show="editorActive" ref="editorTarget" class="page-frame edit-frame"></div>
      </main>
    </div>
    <RecycleDialog />
  </div>
</template>
<style scoped lang="scss">
.layout {
  height: 100dvh;
  display: flex;
}
.sider {
  width: var(--hi-sider-width);
  flex: none;
  display: flex;
  flex-direction: column;
  background: var(--hi-sider-bg);
  border-right: 1px solid var(--hi-border);
  transition: width 0.2s;
  min-height: 0;
  overflow: hidden;
}
.logo {
  height: var(--hi-header-height);
  flex: none;
  display: flex;
  gap: 10px;
  align-items: center;
  padding: 0 17px;
  border-bottom: 1px solid var(--hi-border-light);
  white-space: nowrap;
}
.brand-mark {
  flex: none;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: var(--hi-brand-gradient);
  color: #fff;
  box-shadow: 0 2px 6px rgba(29, 99, 240, 0.28), inset 0 1px 0 rgba(255, 255, 255, 0.2);
}
.brand {
  line-height: 1.3;
}
.brand b {
  color: var(--hi-text-1);
  font-size: 15px;
  letter-spacing: 0.3px;
}
.menu {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 6px 10px 12px;
}
.group-title {
  padding: 16px 12px 6px;
  font-size: 12px;
  letter-spacing: 0.5px;
  color: var(--hi-text-3);
}
.item {
  position: relative;
  display: flex;
  gap: 10px;
  align-items: center;
  height: 40px;
  padding: 0 12px;
  margin: 2px 0;
  border-radius: 8px;
  color: var(--hi-sider-text);
  font-size: 14px;
  white-space: nowrap;
  transition: background-color 0.15s, color 0.15s;
}
.item:hover {
  background: var(--hi-bg-soft);
  color: var(--hi-text-1);
}
.item.active {
  background: var(--hi-sider-active-bg);
  color: var(--el-color-primary);
  font-weight: 600;
}
.item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 11px;
  bottom: 11px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--el-color-primary);
}
.sider-foot {
  height: 48px;
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 12px 0 20px;
  border-top: 1px solid var(--hi-border-light);
  font-size: 12px;
  color: var(--hi-text-3);
}
.workspace {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
.shell-header {
  height: var(--hi-header-height);
  flex: none;
  background: var(--hi-bg-card);
  border-bottom: 1px solid var(--hi-border);
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 24px;
}
.shell-header > .workspace-search {
  flex: 1 1 200px;
  max-width: 300px;
  margin-left: auto;
}
.shell-header { position: relative; z-index: 10; }
.breadcrumbs {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
  font-size: 14px;
  color: var(--hi-text-3);
  white-space: nowrap;
  overflow: hidden;
}
.breadcrumbs :is(.crumb-group, .parent-crumb) { flex: none; }
.breadcrumbs .separator {
  color: var(--el-text-color-placeholder);
}
.breadcrumbs .current-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--hi-text-1);
  font-size: 15px;
  font-weight: 600;
  margin: 0;
}
.shell-actions {
  display: flex;
  align-items: center;
  flex: none;
  gap: 8px;
  margin-left: auto;
}
.workspace-search + .shell-actions { margin-left: 0; }
.refresh-target:empty {
  display: none;
}
.user {
  border: 0;
  background: none;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 4px 8px 4px 4px;
  border-radius: 8px;
  cursor: pointer;
  color: var(--hi-text-2);
  transition: background-color 0.15s;
}
.user:hover {
  background: var(--hi-bg-soft);
}
.avatar {
  width: 30px;
  height: 30px;
  border-radius: 50%;
  display: grid;
  place-items: center;
  background: var(--hi-brand-gradient);
  color: #fff;
  font-size: 13px;
  font-weight: 600;
}
.who {
  display: flex;
  flex-direction: column;
  text-align: left;
  gap: 2px;
  max-width: 100px;
}
.who b, .who small { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.who b {
  color: var(--hi-text-1);
  font-size: 13px;
  font-weight: 500;
}
.who small {
  font-size: 11px;
  color: var(--hi-text-3);
}
.content {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: auto;
}
.content:focus {
  outline: 0;
}
.page-frame {
  padding: 20px 24px;
  min-width: 0;
  min-height: 100%;
  display: flex;
  flex-direction: column;
}
.page-frame > .family-links { margin-bottom: var(--hi-gap); }
@media (min-width: 768px) {
  .page-frame:has(> .environment-workspace) { padding: 12px 16px; }
}
.page-frame > :deep(.stack), .page-frame > :deep(.task-wizard), .edit-frame > :deep(.page-editor) {
  flex: 1 0 auto;
  min-width: 0;
}
.collapsed {
  .sider {
    width: var(--hi-sider-collapsed);
  }
  .brand,
  .label,
  .group-title {
    display: none;
  }
  .menu section + section {
    border-top: 1px solid var(--hi-border-light);
    padding-top: 8px;
    margin-top: 8px;
  }
  .sider-foot {
    padding: 0 16px;
  }
}
.mobile-toggle {
  display: none;
}
.skip-link {
  position: fixed;
  top: -60px;
  left: 10px;
  z-index: 3000;
  padding: 10px 16px;
  background: white;
  border-radius: 6px;
}
.skip-link:focus {
  top: 8px;
}
@media (min-width: 768px) and (max-width: 1050px) {
  .shell-header { padding-inline: 16px; }
  .breadcrumbs .crumb-group, .who, .user > .el-icon { display: none; }
  .shell-header > .workspace-search { max-width: 225px; min-width: 140px; }
}
@media (min-width: 1101px) {
  .page-frame:has(.build-page) {
    height: 100%;
    min-height: 0;
  }
}
@media (max-width: 767px) {
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto auto minmax(0, 1fr);
  }
  .workspace {
    display: contents;
  }
  .sider,
  .collapsed .sider {
    display: none;
  }
  .shell-header {
    grid-row: 1;
    flex-wrap: wrap;
    gap: 0 4px;
    height: auto;
    min-height: var(--hi-header-height);
    padding: 4px 12px;
    min-width: 0;
  }
  .shell-header > .workspace-search {
    flex: 0 0 44px;
    max-width: 44px;
    margin-left: auto;
  }
  .breadcrumbs .crumb-group, .breadcrumbs .parent-crumb { display: none; }
  .shell-actions {
    gap: 0;
    flex: none;
  }
  .shell-actions :deep(.el-button.is-circle), .user { min-width: 44px; min-height: 44px; justify-content:center; }
  .user > .el-icon { display:none; }
  .who {
    display: none;
  }
  .mobile-toggle {
    display: inline-grid;
    place-items: center;
    width: 44px;
    height: 44px;
    flex: none;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--hi-text-2);
    font-size: 16px;
    cursor: pointer;
  }
  .breadcrumbs {
    font-size: 12px;
    gap: 4px;
    flex: 1;
    overflow: hidden;
    white-space: nowrap;
  }
  .breadcrumbs .current-title,
  .breadcrumbs a {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .breadcrumbs .current-title {
    font-size: 14px;
  }
  .content {
    grid-row: 3;
  }
  .page-frame {
    padding: 14px 12px;
  }
  .mobile-open .sider {
    display: block;
    grid-row: 2;
    width: 100%;
    max-height: 62dvh;
    overflow: auto;
    border-bottom: 1px solid var(--hi-border);
  }
  .mobile-open .logo,
  .mobile-open .sider-foot {
    display: none;
  }
  .mobile-open .menu {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px 12px;
    padding: 6px 12px 12px;
  }
  .mobile-open .menu section {
    margin: 0;
    padding: 0;
    border: 0;
  }
  .mobile-open .label,
  .mobile-open .group-title {
    display: block;
  }
  .mobile-open .group-title {
    padding: 8px 12px 4px;
  }
}
</style>
