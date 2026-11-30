import type { ConfigEntry } from "@/api/generated";

/** How the editor treats a secret entry: new content, explicit empty, keep, certificate reference or placeholder. */
export type EntryMode = "value" | "empty" | "keep" | "certificate" | "placeholder";
/** A configuration entry while it is edited. */
export interface EditableEntry extends ConfigEntry {
  _mode?: EntryMode;
}

export function entryPayload(entries: EditableEntry[], kind: string): ConfigEntry[] {
  return entries.map((e) => {
    const base: ConfigEntry = { key: e.key, description: e.description || "" };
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
export function editableEntries<T extends ConfigEntry>(entries: T[], kind: string): EditableEntry[] {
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
