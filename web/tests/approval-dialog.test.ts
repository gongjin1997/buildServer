// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import { createPinia } from "pinia";
import ElementPlus from "element-plus";
import ApprovalDialog from "../src/components/ApprovalDialog.vue";
import { api } from "../src/api/http";
import { confirmAction } from "../src/composables/workflow";
vi.mock("../src/api/http", () => ({ api: { get: vi.fn(), post: vi.fn() } }));
vi.mock("../src/composables/workflow", () => ({
  useDraft: () => ({
    clean: vi.fn(),
    allowed: vi.fn().mockResolvedValue(true),
  }),
  confirmAction: vi.fn().mockResolvedValue(true),
}));
let wrapper: ReturnType<typeof mount>;
beforeEach(() => vi.clearAllMocks());
afterEach(() => wrapper?.unmount());
async function setup(extra: Record<string, unknown> = {}) {
  vi.mocked(api.get).mockResolvedValue({
    id: 9,
    service_name: "orders",
    status: "pending_approval",
    can_approve: true,
    can_reject: true,
    ...extra,
  });
  vi.mocked(api.post).mockResolvedValue({ ok: true });
  wrapper = mount(ApprovalDialog, {
    props: { id: 9 },
    global: {
      plugins: [createPinia(), ElementPlus],
      stubs: {
        ContextTrail: true,
        EditorDialog: {
          props: ["modelValue"],
          template:
            '<div v-if="modelValue"><slot/><slot name="footer-leading"/></div>',
        },
      },
    },
  });
  await flushPromises();
}
async function click(label: string) {
  await wrapper
    .findAll("button")
    .find((b) => b.text() === label)!
    .trigger("click");
  await flushPromises();
}
it("需要管理员批准时仍允许有权审批者拒绝", async () => {
  await setup({
    can_approve: false,
    can_reject: true,
    require_admin_approval: true,
  });
  expect(wrapper.findAll("button").map((b) => b.text())).toContain("拒绝");
  expect(wrapper.findAll("button").map((b) => b.text())).not.toContain(
    "批准发布",
  );
});
it("拒绝必须提供原因，不产生空意见请求", async () => {
  await setup();
  await click("拒绝");
  expect(api.post).not.toHaveBeenCalled();
});
it("批准真实提交意见，通知父页面刷新并关闭", async () => {
  await setup();
  await wrapper.get("textarea").setValue("已核对目标环境");
  await click("批准发布");
  expect(api.post).toHaveBeenCalledWith("/api/deployments/9/approve", {
    comment: "已核对目标环境",
  });
  expect(wrapper.emitted("changed")).toHaveLength(1);
  expect(wrapper.emitted("close")).toHaveLength(1);
});
it("本人申请及已处理记录不显示可操作审批按钮", async () => {
  await setup({ can_approve: false, can_reject: false });
  expect(wrapper.findAll("button").map((b) => b.text())).not.toContain(
    "批准发布",
  );
  expect(wrapper.findAll("button").map((b) => b.text())).not.toContain("拒绝");
});
it("审批显示模板切换计划删除的对象及批准确认", async () => {
  await setup({ removed_objects: ["Ingress/orders", "ConfigMap/orders-extra"] });
  expect(wrapper.text()).toContain("本次发布将删除以下 Kubernetes 对象");
  expect(wrapper.findAll("li").map((item) => item.text())).toEqual(["Ingress/orders", "ConfigMap/orders-extra"]);
  await click("批准发布");
  expect(confirmAction).toHaveBeenCalledWith("批准此发布？", expect.stringContaining("Ingress/orders、ConfigMap/orders-extra"));
});
