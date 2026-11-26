// @vitest-environment happy-dom
import { describe, it, expect } from "vitest";
import { mount } from "@vue/test-utils";
import { nextTick } from "vue";
import ElementPlus from "element-plus";
import Fields from "../src/components/Fields.vue";
describe("字段组件", () => {
  it("原样提交文本输入，不裁剪空格", async () => {
    const wrapper = mount(Fields, {
      global: { plugins: [ElementPlus] },
      props: { fields: [{ key: "name", label: "名称" }], modelValue: { name: "" } },
    });
    await wrapper.get("input").setValue("  test value  ");
    expect(wrapper.emitted("update:modelValue")?.[0]?.[0]).toEqual({ name: "  test value  " });
    wrapper.unmount();
  });
  it("字段标签与输入关联", async () => {
    const wrapper = mount(Fields, {
      global: { plugins: [ElementPlus] },
      props: {
        fields: [{ key: "account", label: "账号", required: true }],
        modelValue: { account: "" },
      },
    });
    await nextTick();
    expect(wrapper.get("label").attributes("for")).toBe(wrapper.get("input").attributes("id"));
    wrapper.unmount();
  });
});
