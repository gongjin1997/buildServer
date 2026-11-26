import type { Row } from "@/api/types";
export function entryPayload(entries: Row[], kind: string): Row[] {
  return entries.map((e) => {
    const base: Row = { key: e.key, description: e.description || "" };
    if (kind.includes("files")) base.format = e.format || "text";
    if (!kind.startsWith("secret")) return { ...base, value: e.value ?? "" };
    switch (e._mode) {
      case "keep":
        return { ...base, keep: true };
      case "empty":
        return { ...base, value: "" };
      case "certificate":
        return {
          ...base,
          certificate_id: Number(e.certificate_id),
          certificate_version: Number(e.certificate_version),
        };
      case "placeholder":
        return { ...base, placeholder: true };
      default:
        return { ...base, value: e.value ?? "", encoding: e.encoding || "text" };
    }
  });
}
export function editableEntries(entries: Row[], kind: string): Row[] {
  return entries.map((e) => ({
    ...e,
    _mode: kind.startsWith("secret")
      ? e.placeholder
        ? "placeholder"
        : e.certificate_id
          ? "certificate"
          : "keep"
      : "value",
  }));
}
