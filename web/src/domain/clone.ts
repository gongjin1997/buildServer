/**
 * A deep copy of JSON data: API payloads and the drafts made of them. (Not structuredClone, which Edge/Chrome before
 * version 98 do not have.)
 */
export function cloneData<T>(value: T): T {
  return value === undefined ? value : JSON.parse(JSON.stringify(value)) as T
}
