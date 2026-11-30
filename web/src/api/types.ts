// Shared API types. Response shapes come from ./generated (Go contracts) or ./models (map responses); there is no
// catch-all row type, so every request names what it expects (OLD-FE-08).
export type { JsonObject, JsonValue } from "./models";

/** Query-string parameters: empty, null and undefined values are left out of the URL. */
export type Query = Record<string, string | number | boolean | null | undefined | readonly (string | null)[]>;

export interface PageResult<T> {
  items: T[];
  total: number;
}
export interface Scope {
  id: number;
  name: string;
  perms: string[];
}
export type { AccountPasswordStatus, Session } from "./generated";
