import { computed, inject, onMounted, onScopeDispose, provide, ref, type InjectionKey, type Ref } from "vue";
import { getActivePinia, storeToRefs } from "pinia";
import { useRoute } from "vue-router";
import { api } from "@/api/http";
import { useWorkspaceStore, type WorkspaceContextData } from "@/stores/workspace";

export type WorkspaceContext = WorkspaceContextData;
export const contextKeys = [
  "project_id",
  "environment_id",
  "app_id",
  "namespace_id",
  "service_id",
] as const;
const workspaceKey: InjectionKey<{
  data: Ref<WorkspaceContext>; error: Ref<string>; loading: Ref<boolean>; load: (force?: boolean) => Promise<void>; ensure: () => Promise<void>;
}> = Symbol('workspace-context');
export function useWorkspaceContext(options?: { eager?: boolean }) {
  const eager = options?.eager !== false;
  if (getActivePinia()) {
    const store = useWorkspaceStore();
    const { data, error, loading } = storeToRefs(store);
    const load = async (force = true) => { await store.load(force); };
    const ensure = async () => { await store.ensure(); };
    if (eager) onMounted(() => { void store.ensure(); });
    return { data, error, loading, load, ensure };
  }
  const shared = inject(workspaceKey, null);
  if (shared) return shared;
  const data = ref<WorkspaceContext>({
    projects: [],
    apps: [],
    environments: [],
    namespaces: [],
    services: [],
    project_namespaces: [],
  });
  const error = ref(""),
    loading = ref(false);
  let controller: AbortController | undefined;
  async function load() {
    controller?.abort();
    controller = new AbortController();
    const current = controller;
    loading.value = true;
    error.value = "";
    try {
      const result = await api.get<WorkspaceContext>(
        "/api/workspace/context",
        {},
        current.signal,
      );
      if (!current.signal.aborted) data.value = result;
    } catch (e) {
      if (!current.signal.aborted)
        error.value = e instanceof Error ? e.message : "关联数据加载失败";
    } finally {
      if (!current.signal.aborted) loading.value = false;
    }
  }
  if (eager) onMounted(load);
  onScopeDispose(() => controller?.abort());
  const context = { data, error, loading, load, ensure: load };
  provide(workspaceKey, context);
  return context;
}
export function useContextQuery() {
  const route = useRoute();
  return computed(() =>
    Object.fromEntries(
      contextKeys
        .filter((key) => Number(route.query[key]) > 0)
        .map((key) => [key, Number(route.query[key])]),
    ),
  );
}
/** The filters use the same explicit relationships as the server, not names. */
/** Context filter selection: ids by context key (route query values or form drafts). */
export type ContextSelection = Partial<Record<(typeof contextKeys)[number], unknown>>;
export function contextOptions(data: WorkspaceContext, selection: ContextSelection) {
  const project = Number(selection.project_id),
    environment = Number(selection.environment_id),
    app = Number(selection.app_id),
    namespace = Number(selection.namespace_id);
  const services = data.services.filter(
    (s) =>
      (!project || s.project_id === project) &&
      (!environment || s.environment_id === environment) &&
      (!app || s.app_id === app) &&
      (!namespace || s.namespace_id === namespace),
  );
  const namespaces = data.namespaces.filter(
    (n) =>
      (!environment || n.environment_id === environment) &&
      (!project ||
        data.project_namespaces.some(
          (link) => link.project_id === project && link.namespace_id === n.id,
        )),
  );
  const apps = data.apps.filter(
    (a) =>
      (!project || a.project_id === project) &&
      (!environment ||
        data.services.some(
          (s) => s.app_id === a.id && s.environment_id === environment,
        )),
  );
  return {
    projects: data.projects,
    environments: data.environments,
    apps,
    namespaces,
    services,
  };
}

// Only scopes owned by this environment can be changed from its workspace.
// Platform and project defaults can still appear as inherited values.
export function environmentOwnsScope(data: WorkspaceContext, environmentId: number, row: { scope_type?: string; scope_id?: number | null }) {
  const id = Number(row.scope_id);
  if (row.scope_type === "environment") return id === environmentId;
  const objects = row.scope_type === "namespace" ? data.namespaces : row.scope_type === "service" ? data.services : [];
  return objects.some(object => object.id === id && object.environment_id === environmentId);
}

/** Loads a record and, inside an environment workspace, checks that it belongs to that environment. */
export async function loadWorkspaceRecord<T extends { environment_id?: number | null }>(path: string, environmentId: number, signal?: AbortSignal): Promise<T & { environment_name?: string }> {
  if (!environmentId) return api.get<T>(path, {}, signal);
  const [record, environment] = await Promise.all([
    api.get<T>(path, {}, signal), api.get<{ id: number; name: string }>('/api/environments/' + environmentId, {}, signal),
  ]);
  if (Number(record.environment_id) !== environmentId || Number(environment.id) !== environmentId)
    throw new Error('该记录不属于当前环境或不可访问');
  return {...record, environment_name: environment.name};
}
