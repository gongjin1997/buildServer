// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import { createRouter, createMemoryHistory, RouterView } from "vue-router";
import ElementPlus, { ElSelect } from "element-plus";
import WorkspaceFilters from "../src/components/WorkspaceFilters.vue";
import {
  contextOptions,
  type WorkspaceContext,
} from "../src/composables/useWorkspace";
import { api } from "../src/api/http";
vi.mock("../src/api/http", () => ({ api: { get: vi.fn() } }));
const context: WorkspaceContext = {
  projects: [
    { id: 1, name: "甲项目" },
    { id: 2, name: "乙项目" },
  ],
  environments: [
    { id: 10, name: "测试" },
    { id: 20, name: "生产" },
  ],
  apps: [
    { id: 3, name: "订单", project_id: 1 },
    { id: 4, name: "门户", project_id: 2 },
  ],
  namespaces: [
    { id: 5, name: "ns-5", cluster_id: 1, environment_id: 10 },
    { id: 6, name: "ns-6", cluster_id: 1, environment_id: 20 },
  ],
  project_namespaces: [
    { project_id: 1, namespace_id: 5 },
    { project_id: 2, namespace_id: 6 },
  ],
  services: [
    {
      id: 7,
      name: "订单测试",
      project_id: 1,
      app_id: 3,
      namespace_id: 5,
      environment_id: 10,
    },
    {
      id: 8,
      name: "门户生产",
      project_id: 2,
      app_id: 4,
      namespace_id: 6,
      environment_id: 20,
    },
  ],
};
let wrapper: ReturnType<typeof mount> | undefined;
afterEach(() => {
  wrapper?.unmount();
  vi.clearAllMocks();
});
it("项目、环境、应用选项沿真实关系收敛", () => {
  const selected = contextOptions(context, {
    project_id: 1,
    environment_id: 10,
  });
  expect(selected.apps.map((a) => a.id)).toEqual([3]);
  expect(selected.namespaces.map((n) => n.id)).toEqual([5]);
  expect(selected.services.map((s) => s.id)).toEqual([7]);
  expect(
    contextOptions(context, { project_id: 1, environment_id: 20 }).services,
  ).toEqual([]);
  expect(
    contextOptions(context, { project_id: 1, environment_id: 20 }).namespaces,
  ).toEqual([]);
});
async function setup() {
  vi.mocked(api.get).mockResolvedValue(context);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/services", component: { template: "<div/>" } }],
  });
  await router.push(
    "/services?project_id=1&environment_id=10&app_id=3&service_id=7&q=order&tab=history",
  );
  await router.isReady();
  wrapper = mount(WorkspaceFilters, {
    global: { plugins: [ElementPlus, router] },
  });
  await flushPromises();
  return router;
}
it("切换项目清空下游应用服务并保留独立环境和关键词", async () => {
  const router = await setup();
  wrapper!.findAllComponents(ElSelect)[0]!.vm.$emit("update:modelValue", 2);
  await flushPromises();
  expect(router.currentRoute.value.query.project_id).toBe("1");
  await wrapper!.get("form[role=search]").trigger("submit");
  await flushPromises();
  expect(router.currentRoute.value.query).toEqual({
    project_id: "2",
    environment_id: "10",
    q: "order",
    tab: "history",
  });
});
it("重置清除搜索范围但保留页面页签", async () => {
  const router = await setup();
  await wrapper!
    .findAll("button")
    .find((b) => b.text() === "重置")!
    .trigger("click");
  await flushPromises();
  expect(router.currentRoute.value.query).toEqual({ tab: "history" });
});

it("旧创建链接会进入独立新建页并保留项目", async () => {
  const { default: EntityList } = await import("../src/views/EntityList.vue");
  const { createPinia } = await import("pinia");
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {
        path: "/services",
        name: "services",
        meta: { title: "服务" },
        component: EntityList,
      },
      {
        path: "/services/new",
        name: "service-detail",
        component: { template: "<div/>" },
      },
    ],
  });
  await router.push("/services?project_id=1&create=1");
  await router.isReady();
  wrapper = mount(RouterView, {
    global: {
      plugins: [ElementPlus, router, createPinia()],
      stubs: {
        DataTable: true,
        PageHeader: true,
        Fields: true,
        EditorDialog: true,

      },
    },
  });
  await flushPromises();
  expect(router.currentRoute.value.path).toBe("/services/new");
 expect(router.currentRoute.value.query.project_id).toBe("1");
});
