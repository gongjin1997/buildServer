import { afterEach, expect, it, vi } from 'vitest'
import { createPoller, operationKeys } from '../src/composables/workflow'
afterEach(() => vi.useRealTimers())
it('轮询仅在上次完成后继续，终态停止', async () => {
  vi.useFakeTimers()
  const task = vi.fn().mockResolvedValueOnce(true).mockResolvedValueOnce(false)
  const poller = createPoller(task, 100)
  poller.start()
  await vi.advanceTimersByTimeAsync(100)
  expect(task).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(1000)
  expect(task).toHaveBeenCalledTimes(2)
  poller.stop()
})
it('停止取消在途请求，旧结果不能重新启动轮询', async () => {
  vi.useFakeTimers()
  let finish!: (value: boolean) => void
  let signal!: AbortSignal
  const task = vi.fn((s: AbortSignal) => { signal = s; return new Promise<boolean>(r => { finish = r }) })
  const poller = createPoller(task, 100)
  poller.start(); poller.stop()
  expect(signal.aborted).toBe(true)
  finish(true)
  await vi.advanceTimersByTimeAsync(1000)
  expect(task).toHaveBeenCalledTimes(1)
})
it('轮询失败只报告一次且不自动重试', async () => {
  vi.useFakeTimers()
  const failure = new Error('无权限'), failed = vi.fn()
  const task = vi.fn().mockRejectedValue(failure), poller = createPoller(task, 100, failed)
  poller.start()
  await vi.advanceTimersByTimeAsync(1000)
  expect(failed).toHaveBeenCalledWith(failure)
  expect(task).toHaveBeenCalledTimes(1)
})
it('不确定结果重用幂等键，成功及不同语义操作生成新键', () => {
  const keys = operationKeys(), path = '/api/services/1/deployments', body = {job_id: 3}
  const first = keys.key(path, body)
  expect(keys.key(path, {...body})).toBe(first)
  expect(keys.key(path, {job_id: 4})).not.toBe(first)
  keys.done(path, body)
  expect(keys.key(path, body)).not.toBe(first)
})
