// Methods a page can call on a <DataTable> through a template ref (DataTable is generic, so InstanceType does not apply).
export interface TableHandle {
  reload(silent?: boolean): Promise<void>
  findRowPage(key: string | number, signal?: AbortSignal): Promise<number | undefined>
  clearSelection(): void
}
export interface TableColumn { field: string; title: string; minWidth?: number; overflowTooltip?: boolean }
