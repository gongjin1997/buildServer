import type { RouteRecordRaw, RouteRecordSingleView } from "vue-router";
import { createRouter, createWebHistory, isNavigationFailure } from "vue-router";
import { ElMessageBox } from "element-plus";
import { useSession } from "@/stores/session";
import { ApiError } from "@/api/http";
import { entries, routedEntries, legacy, safeNext, platformRedirect, canOpenPage } from "@/domain/navigation";
import { environmentRedirect } from "@/domain/environment";
const views: Record<string, RouteRecordSingleView["component"]> = {
  "/products":()=>import("@/views/ProductTree.vue"),
  "/workbench": () => import("@/views/Workbench.vue"),
  "/inbox": () => import("@/views/Inbox.vue"),
  "/releases": () => import("@/views/Delivery.vue"),
  "/environments": () => import("@/views/Environments.vue"),
  "/configs": () => import("@/views/Configurations.vue"),
  "/resources": () => import("@/views/Resources.vue"),
  "/parameters": () => import("@/views/Parameters.vue"),
  "/build": () => import("@/views/Build.vue"),
  "/settings": () => import("@/views/Settings.vue"),
  "/connections": () => import("@/views/Connections.vue"),
  "/templates": () => import("@/views/PlatformTemplates.vue"),
  "/audit": () => import("@/views/PlatformAudit.vue"),
  "/recycle": () => import("@/views/RecycleBin.vue"),
  "/bindings": () => import("@/views/AccessGrants.vue"),
  "/users": () => import("@/views/Accounts.vue"),
  "/roles": () => import("@/views/Roles.vue"),
  "/certificates": () => import("@/views/Certificates.vue"),
};
const children: RouteRecordRaw[] = routedEntries.map((e) => ({
  path: e.path,
  name: e.path.slice(1),
  component: views[e.path] || (() => import("@/views/EntityList.vue")),
  meta: { title: e.title, icon: e.icon, permissions: e.permission, deployment: e.deployment },
}));
for (const entity of [
  "environments",
  "services",
  "jobs",
  "releases",
  "namespaces",
  "projects",
  "apps",
  "presets",
])
  children.push({
    path: `/${entity}/:id(\\d+)`,
    name: `${entity}-detail`,
    component: entity === "environments" ? () => import("@/views/EnvironmentDetail.vue") : entity === "services" ? () => import("@/views/ServiceDetail.vue") : ["projects","apps"].includes(entity) ? () => import("@/views/ApplicationDetail.vue") : () => import("@/views/Detail.vue"),
    meta: { ...(entity === "releases" ? { permissions: ["deploy.view"] } : {}), title: ({environments:"环境详情",services:"部署单元",projects:"项目详情",apps:"应用详情",jobs:"构建任务",releases:"发布详情",namespaces:"命名空间档案",presets:"环境预置"} as Record<string,string>)[entity], hideInMenu:true },
  });
children.push(
 {path:'/services/:method(new|import)',name:'service-onboarding',component:()=>import('@/views/ServiceOnboarding.vue'),meta:{title:'新增部署单元',permissions:['service.create']}},
 {path:'/services/:id(\\d+)/takeover',name:'service-takeover',component:()=>import('@/views/ServiceTakeover.vue'),meta:{title:'整套配置接管',permissions:['service.create']}},
  { path: "/environments/new", name: "environment-create", component: () => import("@/views/EnvironmentCreate.vue"),
    meta: { title:"新增环境", editor:true, globalPermission:"environment.config" } },
  { path:"/environments/:environmentId(\\d+)/config-sets/:setId(new|\\d+)", name:"environment-config-editor",
    component:()=>import("@/views/Configurations.vue"), props:route=>({editor:true,environmentId:Number(route.params.environmentId)}),
    meta:{title:"配置集",editor:true,permissions:["config.manage","environment.config","namespace.view","service.config"]} },
  { path:"/configs/:setId(new|\\d+)", name:"config-editor", component:()=>import("@/views/Configurations.vue"),props:{editor:true},
    meta:{title:"配置集",editor:true,permissions:["config.manage","environment.config","namespace.view","service.config"]} },
  { path: "/apps/new", name:"app-create", component: () => import("@/views/AppEditor.vue"),
    meta: {title:"新增应用", editor:true, permissions:["app.manage"]} },
  { path: "/apps/:id(\\d+)/edit", name:"app-edit", component: () => import("@/views/AppEditor.vue"),
    meta: {title:"编辑应用", editor:true, permissions:["app.manage"]} },
  { path: "/environments/:environmentId(\\d+)/services/:id(\\d+)", name:"environment-service",
    component: () => import("@/views/ServiceDetail.vue"), meta:{title:"部署单元",permissions:["namespace.view","app.view"]} },
  { path: "/environments/:environmentId(\\d+)/namespaces/:id(\\d+)", name:"environment-namespace",
    component: () => import("@/views/Detail.vue"), meta:{title:"命名空间部署档案",permissions:["namespace.view"]} },
  {
    path: "/account",
    name: "account",
    component: () => import("@/views/Account.vue"),
    meta: { title: "个人账号", hideInMenu: true },
  },
  {
    path: "/account/password",
    name: "password",
    component: () => import("@/views/Account.vue"),
    meta: { title: "修改密码", hideInMenu: true },
  },
);
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: "/login",
      name: "login",
      component: () => import("@/views/Login.vue"),
      meta: { title: "登录" },
    },
    { path: "/", component: () => import("@/layouts/BasicLayout.vue"), children },
    {
      path: "/unavailable",
      name: "unavailable",
      component: () => import("@/views/Unavailable.vue"),
    },
    {
      path: "/:pathMatch(.*)*",
      name: "not-found",
      component: () => import("@/views/Unavailable.vue"),
    },
  ],
});
router.beforeEach(async (to) => {
  const session = useSession();
  const translated =
    legacy[to.path] ||
    (/^\/resources\/services\/\d+$/.test(to.path) ? to.path.replace("/resources", "") : undefined);
  if (translated) return { path: translated, query: to.query, hash: to.hash, replace: true };
  const platform = platformRedirect(to.path, to.query);
  if (platform) return { ...platform, hash: to.hash, replace: true };
  if (to.path === '/apps' && to.query.create && !to.query.edit) {
    const {create, edit, ...query} = to.query
    return {path:'/apps/new',query,replace:true}
  }
  const environment = environmentRedirect(to.path, to.query);
  if (environment) return { ...environment, hash: to.hash, replace: true };
  if (to.path === "/login" || to.path === "/unavailable") return true;
  if (!session.loaded) {
    try {
      await session.load();
    } catch (e) {
      if (e instanceof ApiError && e.status === 401)
        return { path: "/login", query: { next: to.fullPath } };
      return { path: "/unavailable", query: { reason: "network", next: to.fullPath } };
    }
  }
  if (session.user?.must_change_password && to.path !== "/account/password")
    return { path: "/account/password", query: { next: to.fullPath } };
  if (to.path === '/releases' && session.user?.deploy_enabled) {
    const launch = to.query.action === 'publish' || to.query.tab === 'services' || (to.query.job_id && to.query.tab !== 'history')
    if (session.can('service.deploy') && (launch || !session.can('deploy.view'))) {
      return { path: '/services', query: { ...to.query, tab: undefined, action: launch ? 'publish' : undefined }, hash: to.hash, replace: true }
    }
  }
  if (to.path === '/services' && !session.can('namespace.view', 'app.view') && session.user?.deploy_enabled && session.can('deploy.view')) {
    return { path: '/releases', query: { ...to.query, action: undefined, tab: 'history' }, hash: to.hash, replace: true }
  }
  const base = routedEntries.find((e) => to.path === e.path || to.path.startsWith(e.path + "/"));
  const permissions = to.meta.permissions as string[] | undefined ?? base?.permission;
  const hasPermission = !permissions?.length || !!base?.globalPermissions?.some(session.global) || (base?.globalOnly
    ? permissions.some(session.global)
    : session.can(...permissions));
  if ((to.meta.globalPermission && !session.global(String(to.meta.globalPermission))) || !hasPermission)
    return { path: "/unavailable", query: { reason: "forbidden" } };
  if (base?.deployment && !session.user?.deploy_enabled)
    return { path: "/unavailable", query: { reason: "disabled" } };
  if (to.path === "/") return entries.find((entry) => canOpenPage(entry, session))?.path || "/account";
  return true;
});
// One expiry is handled at a time. The session is cleared only once the login page is reached; when an unsaved
// draft keeps the user on the page, later 401s stay quiet until they leave for the login page (OLD-FE-03).
let expiring = false;
window.addEventListener("swr-v4:expired", async () => {
  if (expiring || router.currentRoute.value.path === "/login") return;
  expiring = true;
  const next = safeNext(router.currentRoute.value.fullPath);
  const result = await router.replace({ path: "/login", query: { next } });
  if (isNavigationFailure(result)) {
    void ElMessageBox.alert("登录已过期。请先复制未保存的内容，再前往登录页重新登录。", "登录已过期", { type: "warning" }).catch(() => {});
  }
});
router.afterEach((to, _from, failure) => {
  if (!failure && to.path === "/login" && expiring) {
    useSession().clear();
    expiring = false;
  }
});
window.addEventListener("swr-v4:password-required", () => {
  if (router.currentRoute.value.path === "/account/password") return;
  void router.replace({
    path: "/account/password",
    query: { next: router.currentRoute.value.fullPath },
  });
});
