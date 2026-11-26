export type Row = Record<string, any>;
export interface PageResult<T = Row> {
  items: T[];
  total: number;
}
export interface Scope {
  id: number;
  name: string;
  perms: string[];
}
export type { AccountPasswordStatus, Session } from "./generated";
