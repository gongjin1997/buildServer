import { describe, it, expect } from "vitest";
import { entryPayload, editableEntries } from "../src/domain/configuration";
import { safeNext } from "../src/domain/navigation";
describe("配置草稿契约", () => {
  it("敏感保留不提交占位值与来源元数据", () => {
    const draft = editableEntries(
      [{ key: "PASSWORD", has_value: true, value: "******", origin: { scope: "platform" } }],
      "secret_env",
    );
    expect(entryPayload(draft, "secret_env")).toEqual([
      { key: "PASSWORD", description: "", keep: true },
    ]);
  });
  it("明确空值与占位键独立", () => {
    expect(
      entryPayload(
        [
          { key: "A", _mode: "empty" },
          { key: "B", _mode: "placeholder" },
        ],
        "secret_env",
      ),
    ).toEqual([
      { key: "A", description: "", value: "" },
      { key: "B", description: "", placeholder: true },
    ]);
  });
  it("保留口令空白和文件编码", () => {
    const value = "  test\n";
    expect(entryPayload([{ key: "key", value, _mode: "value" }], "secret_env")[0]?.value).toBe(
      value,
    );
    expect(
      entryPayload(
        [{ key: "file", value: "AAEC", encoding: "base64", _mode: "value" }],
        "secret_files",
      )[0]?.encoding,
    ).toBe("base64");
  });
  it("证书引用固定版本且不带回旧值", () => {
    expect(
      entryPayload(
        [
          {
            key: "cert",
            _mode: "certificate",
            certificate_id: 12,
            certificate_version: 2,
            value: "stale",
          },
        ],
        "secret_files",
      ),
    ).toEqual([
      { key: "cert", description: "", format: "text", certificate_id: 12, certificate_version: 2 },
    ]);
  });
});
describe("安全返回地址", () => {
  it.each([
    "//evil.example",
    "https://evil.example",
    "/\\evil.example",
    "/login?next=/login",
    "/bad\npath",
  ])("拒绝 %s", (value) => expect(safeNext(value)).toBe("/environments"));
  it("保留合法查询与锚点", () =>
    expect(safeNext("/services/2?tab=runtime#pods")).toBe("/services/2?tab=runtime#pods"));
});
