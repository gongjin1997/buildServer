import type { ApiEndpointResponses } from './generated'
import type { EnqueuedBuild } from "./generated";
import type { PageResult, Query } from "./types";
import { requestId } from "../domain/request-id";
export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public code = "",
    public requestId = "",
  ) {
    super(message);
  }
}
// 读取默认 20 秒；写操作与集群类读取常需逐个访问集群或仓库，放宽到 90 秒；表单上传 120 秒。
export const timeouts = { default: 20_000, cluster: 90_000, upload: 120_000 } as const;
const active = new Set<AbortController>();
export function cancelRequests() {
  for (const c of active) c.abort();
  active.clear();
}
export async function request<T = unknown>(
  path: string,
  options: {
    method?: string;
    data?: unknown;
    signal?: AbortSignal;
    headers?: Record<string, string>;
    timeoutMs?: number;
  } = {},
): Promise<T> {
  const multipart = options.data instanceof FormData;
  const controller = new AbortController();
  const trace = requestId();
  let timedOut = false;
  active.add(controller);
  const cancel = () => controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  if (options.signal?.aborted) cancel();
  const method = options.method || "GET";
  const timeout = options.timeoutMs ?? (multipart ? timeouts.upload : method === "GET" ? timeouts.default : timeouts.cluster);
  const timer = setTimeout(() => { timedOut = true; cancel(); }, timeout);
  try {
    const response = await fetch(path, {
      method,
      credentials: "same-origin",
      signal: controller.signal,
      headers: {
        "X-Requested-With": "XMLHttpRequest",
        "X-Request-ID": trace,
        ...(options.data === undefined || multipart ? {} : { "Content-Type": "application/json" }),
        ...options.headers,
      },
      body: multipart ? options.data as FormData : JSON.stringify(options.data),
    });
    const body = response.status === 204 ? null : await response.json().catch((err) => {
      if (controller.signal.aborted) throw err;
      return null;
    });
    if (!response.ok) {
      if (response.status === 401 && !path.startsWith("/api/auth/"))
        window.dispatchEvent(new Event("swr-v4:expired"));
      if (body?.code === "PASSWORD_CHANGE_REQUIRED")
        window.dispatchEvent(new Event("swr-v4:password-required"));
      throw new ApiError(
        response.status,
        body?.detail || `请求失败（${response.status}）`,
        body?.code,
        response.headers.get("X-Request-ID") || trace,
      );
    }
    return body as T;
  } catch (e) {
    if (e instanceof ApiError) throw e;
    if (controller.signal.aborted && !timedOut) throw new DOMException("请求已取消", "AbortError");
    // 写操作超时时服务端可能仍在执行，提示结果未知，避免用户盲目重复提交。
    const timeoutMessage = method === "GET" ? "请求超时，请重试" : "请求等待超时，结果未知，请刷新核对后再操作";
    throw new ApiError(
      0,
      timedOut ? timeoutMessage : "无法连接平台，请检查网络",
      timedOut ? "CLIENT_TIMEOUT" : "NETWORK_ERROR", trace,
    );
  } finally {
    clearTimeout(timer);
    active.delete(controller);
    options.signal?.removeEventListener("abort", cancel);
  }
}
function withQuery(path: string, params: Query) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params))
    if (value !== undefined && value !== null && value !== "") query.set(key, String(value));
  // Not the size property: URLSearchParams only has it from Chrome/Edge 113, and in older Edge every request went
  // out without its parameters.
  const text = query.toString();
  return text ? `${path}?${text}` : path;
}
const httpMethods = {
  get: <T = unknown>(path: string, params: Query = {}, signal?: AbortSignal, timeoutMs?: number) =>
    request<T>(withQuery(path, params), { signal, timeoutMs }),
  postForm: <T = unknown>(path: string, data: FormData, params: Query = {}, signal?: AbortSignal) =>
    request<T>(withQuery(path, params), { method: "POST", data, signal, timeoutMs: timeouts.upload }),
  post: <T = unknown>(path: string, data: unknown = {}, headers?: Record<string, string>, signal?: AbortSignal) =>
    request<T>(path, { method: "POST", data, headers, signal }),
  put: <T = unknown>(path: string, data: unknown, signal?: AbortSignal) =>
    request<T>(path, { method: "PUT", data, signal }),
  del: (path: string, signal?: AbortSignal) => request<void>(path, { method: "DELETE", signal }),
};
// fetchAll reads every page of a list endpoint (the server caps a page at 100 rows), up to max rows, so option
// lists and lookups are never silently cut at the first page (OLD-FE-06).
export async function fetchAll<T>(path: string, params: Query = {}, signal?: AbortSignal, max = 5000): Promise<T[]> {
  const rows: T[] = [];
  let total = Infinity;
  while (rows.length < Math.min(total, max) && !signal?.aborted) {
    const result = await api.get<PageResult<T>>(path, { ...params, limit: 100, offset: rows.length }, signal);
    const items = result.items || [];
    if (!items.length) break;
    rows.push(...items);
    total = typeof result.total === "number" ? result.total : rows.length;
  }
  return rows;
}
/** Rows that can serve as select options: named by name, display name, username or code. */
interface OptionSource { id?: number; code?: string; name?: string; display_name?: string; username?: string }
export async function optionsFor(
  path: string,
  signal?: AbortSignal,
): Promise<{ label: string; value: number | string }[]> {
  const rows = await fetchAll<OptionSource>(path, {}, signal);
  return rows.map((r) => ({
    label: r.name || r.display_name || r.username || r.code || String(r.id ?? ""),
    value: r.id ?? r.code ?? "",
  }));
}
export function upload(
  data: FormData,
  onProgress: (percent: number) => void,
  signal?: AbortSignal,
): Promise<EnqueuedBuild> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const trace = requestId();
    const appId = data.get("app_id");
    xhr.open("POST", appId ? `/api/builds?app_id=${encodeURIComponent(String(appId))}` : "/api/builds");
    xhr.withCredentials = true;
    xhr.timeout = 1800000;
    xhr.setRequestHeader("X-Requested-With", "XMLHttpRequest");
    xhr.setRequestHeader("X-Request-ID", trace);
    const abort = () => xhr.abort();
    signal?.addEventListener("abort", abort, { once: true });
    const finish = () => signal?.removeEventListener("abort", abort);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      finish();
      let body: { id?: unknown; code?: string; detail?: string } = {};
      try {
        body = JSON.parse(xhr.responseText);
      } catch {}
      if (xhr.status >= 200 && xhr.status < 300) {
        if (typeof body?.id === "number" && Number.isSafeInteger(body.id) && body.id > 0) resolve({ id: body.id });
        else reject(new ApiError(xhr.status, "构建任务返回的编号无效，请刷新核对", "INVALID_RESPONSE", trace));
      } else {
        if (xhr.status === 401) window.dispatchEvent(new Event("swr-v4:expired"));
        if (body?.code === "PASSWORD_CHANGE_REQUIRED")
          window.dispatchEvent(new Event("swr-v4:password-required"));
        reject(new ApiError(xhr.status, body?.detail || "上传失败", body?.code, xhr.getResponseHeader("X-Request-ID") || trace));
      }
    };
    xhr.onerror = () => {
      finish();
      reject(new ApiError(0, "上传失败，请检查网络", "NETWORK_ERROR", trace));
    };
    xhr.ontimeout = () => {
      finish();
      reject(new ApiError(0, "上传超时，请重试", "CLIENT_TIMEOUT", trace));
    };
    xhr.onabort = () => {
      finish();
      reject(new DOMException("上传取消", "AbortError"));
    };
    if (signal?.aborted) {
      finish();
      reject(new DOMException("上传取消", "AbortError"));
      return;
    }
    xhr.send(data);
  });
}

type WithEndpointResponses<Method, Routes> =
  Method extends (path: string, ...args: infer Args) => unknown
    ? {
        <Path extends keyof Routes & string>(path: Path, ...args: Args): Promise<Routes[Path]>
        <T = unknown>(path: string, ...args: Args): Promise<T>
      }
    : Method

type ResponseMethod<M> = M extends 'postForm' ? 'post' : M

type HttpClient = {
  [Method in keyof typeof httpMethods]: ResponseMethod<Method> extends keyof ApiEndpointResponses
    ? WithEndpointResponses<(typeof httpMethods)[Method], ApiEndpointResponses[ResponseMethod<Method>]>
    : (typeof httpMethods)[Method]
}

export const api: HttpClient = httpMethods
