// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import Environments from '../src/views/Environments.vue'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn() } }))
afterEach(() => vi.resetAllMocks())

it('环境卡片副标题只显示编码与更新日期，不显示切片和系统架构', async () => {
  vi.mocked(api.get).mockResolvedValue({ total: 2, items: [
    { id: 1, name: '开发环境SIT15', code: 'sit15', tier: 'dev', slice: 'A01', arch: 'arm64', updated_at: '2026-12-01T02:00:00Z', unit_count: 12, namespace_count: 2 },
    { id: 3, name: '生产环境PROD', code: 'PROD', tier: 'prod', arch: 'amd64', updated_at: '2026-11-30T20:30:00Z' },
  ] })
  const pinia = createPinia()
  setActivePinia(pinia)
  useSession().apply({ permissions: ['namespace.view'], global_permissions: [] } as unknown as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }] })
  await router.push('/environments')
  const view = mount(Environments, { global: { plugins: [router, pinia, ElementPlus], stubs: { PageHeader: true } } })
  await flushPromises()
  const cards = view.findAll('article.env-card')
  expect(cards.map(card => card.get('.env-card-code').text())).toEqual(['sit15 · 2026/12/01 更新', 'PROD · 2026/12/01 更新'])
  expect(view.get('.env-grid').text()).not.toMatch(/切片|A01|ARM64|AMD64/)
  expect(cards[0]!.get('h2').text()).toBe('开发环境SIT15')
  view.unmount()
})
