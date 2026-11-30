import { afterEach, describe, it, expect, vi } from "vitest";
import { api, request, ApiError, timeouts, fetchAll } from "../src/api/http";
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});
describe("请求契约", () => {
  it("携带 Cookie、CSRF 与幂等键", async () => {
    const fetcher = vi.fn().mockResolvedValue(new Response('{"id":1}', { status: 200 }));
    vi.stubGlobal("fetch", fetcher);
    await api.post(
      "/api/services/1/deployments",
      { job_id: 2 },
      { "Idempotency-Key": "operation-1" },
    );
    const options = fetcher.mock.calls[0]?.[1];
    expect(options.credentials).toBe("same-origin");
    expect(options.headers["X-Requested-With"]).toBe("XMLHttpRequest");
    expect(options.headers["Idempotency-Key"]).toBe("operation-1");
  });
  it("空响应不误判为错误", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(null, { status: 204 })));
    await expect(api.del("/api/config-sets/1")).resolves.toBeNull();
  });
  it("保留冲突说明", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          new Response('{"detail":"版本已更新","code":"REVISION_CONFLICT"}', { status: 409 }),
        ),
    );
    await expect(api.put("/api/config-sets/1", {})).rejects.toMatchObject({
      status: 409,
      message: "版本已更新",
      code: "REVISION_CONFLICT",
    });
  });
  it("使用浏览器 multipart 边界上传配置工作簿和预检令牌", async () => {
    const fetcher = vi.fn().mockResolvedValue(new Response('{"applied":1}'));
    vi.stubGlobal("fetch", fetcher);
    const workbook = new FormData();
    workbook.append("file", new File(["xlsx"], "配置.xlsx"));
    workbook.append("token", "preview-ticket");
    await api.postForm("/api/environments/7/config-transfer/apply", workbook, { view: "unit", unit_id: 8 });
    const [url, options] = fetcher.mock.calls[0]!;
    expect(url).toBe("/api/environments/7/config-transfer/apply?view=unit&unit_id=8");
    expect(options.body).toBe(workbook);
    expect(options.headers).not.toHaveProperty("Content-Type");
    expect(options.headers["X-Requested-With"]).toBe("XMLHttpRequest");
    expect(options.credentials).toBe("same-origin");
  });
  it("取消与网络故障分别处理", async () => {
    const controller = new AbortController();
    controller.abort();
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("aborted")));
    await expect(request("/api/jobs", { signal: controller.signal })).rejects.toMatchObject({
      name: "AbortError",
    });
    await expect(request("/api/jobs")).rejects.toBeInstanceOf(ApiError);
  });
});
it('401 通知会话过期，登录失败不触发全局跳转', async () => {
  const dispatchEvent = vi.fn()
  vi.stubGlobal('window', {dispatchEvent})
  vi.stubGlobal('fetch', vi.fn().mockImplementation(() => Promise.resolve(new Response('{}', {status: 401}))))
  await expect(api.get('/api/services')).rejects.toMatchObject({status: 401})
  expect(dispatchEvent.mock.calls[0]?.[0].type).toBe('swr-v4:expired')
  dispatchEvent.mockClear()
  await expect(api.post('/api/auth/login', {})).rejects.toMatchObject({status: 401})
  expect(dispatchEvent).not.toHaveBeenCalled()
})
it('请求查询保留零值和 false，忽略缺省值', async () => {
  const fetcher = vi.fn().mockResolvedValue(new Response('{}'))
  vi.stubGlobal('fetch', fetcher)
  await api.get('/api/jobs', {offset: 0, enabled: false, q: '', absent: undefined})
  expect(fetcher.mock.calls[0]?.[0]).toBe('/api/jobs?offset=0&enabled=false')
})
it('读取 20 秒超时；写操作放宽并提示结果未知（FE-01）', async () => {
  vi.useFakeTimers()
  const hanging = vi.fn().mockImplementation((_url: string, options: RequestInit) => new Promise((_resolve, reject) => {
    options.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
  }))
  vi.stubGlobal('fetch', hanging)
  const read = api.get('/api/jobs').catch((e) => e)
  await vi.advanceTimersByTimeAsync(20_000)
  expect(await read).toMatchObject({ code: 'CLIENT_TIMEOUT', message: '请求超时，请重试' })
  let settled = false
  const write = api.post('/api/namespaces/1/imports/apply', {}).catch((e) => { settled = true; return e })
  await vi.advanceTimersByTimeAsync(20_000)
  expect(settled).toBe(false)
  await vi.advanceTimersByTimeAsync(timeouts.cluster - 20_000)
  expect(await write).toMatchObject({ code: 'CLIENT_TIMEOUT', message: '请求等待超时，结果未知，请刷新核对后再操作' })
  const validate = api.get('/api/services/1/release-target', { validate: true }, undefined, timeouts.cluster).catch((e) => e)
  await vi.advanceTimersByTimeAsync(timeouts.cluster)
  expect(await validate).toMatchObject({ code: 'CLIENT_TIMEOUT' })
})
describe("全量读取", () => {
  it("按页读取直到 total，不被单页 100 条上限截断", async () => {
    const page = (start: number, count: number) => JSON.stringify({ items: Array.from({ length: count }, (_, i) => ({ id: start + i })), total: 230 });
    const fetcher = vi.fn()
      .mockResolvedValueOnce(new Response(page(0, 100)))
      .mockResolvedValueOnce(new Response(page(100, 100)))
      .mockResolvedValueOnce(new Response(page(200, 30)));
    vi.stubGlobal("fetch", fetcher);
    const rows = await fetchAll("/api/resources", { environment_id: 3 });
    expect(rows).toHaveLength(230);
    expect(String(fetcher.mock.calls[2]?.[0])).toContain("offset=200");
    expect(String(fetcher.mock.calls[2]?.[0])).toContain("environment_id=3");
  });
});
