import { webcrypto } from 'node:crypto'
import { afterEach, expect, it, vi } from 'vitest'
import { requestId } from '../src/domain/request-id'
import { operationKeys } from '../src/composables/workflow'

afterEach(() => vi.unstubAllGlobals())

it('支持原生 UUID 时直接使用浏览器实现', () => {
  const randomUUID = vi.fn(() => '51ca5dd3-1453-4848-b80e-6099bb314f81')
  vi.stubGlobal('crypto', { randomUUID })
  expect(requestId()).toBe('51ca5dd3-1453-4848-b80e-6099bb314f81')
  expect(randomUUID).toHaveBeenCalledOnce()
})

it('HTTP 环境使用安全随机数生成 UUID v4，并在失败重试时复用幂等键', () => {
  vi.stubGlobal('crypto', { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) })
  const keys = operationKeys(), path = '/api/services/1/deployments', body = { job_id: 25 }
  const first = keys.key(path, body)
  expect(first).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  expect(keys.key(path, { ...body })).toBe(first)
  keys.done(path, body)
  expect(keys.key(path, body)).not.toBe(first)
})
