import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useSession } from '../src/stores/session'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
vi.mock('../src/api/http', () => ({api: { get: vi.fn(), post: vi.fn() }, cancelRequests: vi.fn()}))
const user = {username: 'operator', permissions: ['namespace.view'], global_permissions: [], projects: [{id: 2, perms: ['app.manage']}], namespaces: [{id: 3, perms: ['namespace.view']}]} as unknown as Session
beforeEach(() => { setActivePinia(createPinia()); vi.clearAllMocks() })
it('登录应用当前会话，保留密码空白', async () => {
  vi.mocked(api.post).mockResolvedValue(user)
  const session = useSession()
  await session.login({username: 'operator', password: ' test '})
  expect(api.post).toHaveBeenCalledWith('/api/auth/login', {username: 'operator', password: ' test '})
  expect(session.loaded).toBe(true)
  expect(session.user?.username).toBe('operator')
})
it('汇总权限不能升级为全局权限或其他范围权限', () => {
  const session = useSession(); session.apply(user)
  expect(session.can('namespace.view')).toBe(true)
  expect(session.global('namespace.view')).toBe(false)
  expect(session.scoped('namespace', 3, 'namespace.view')).toBe(true)
  expect(session.scoped('namespace', 4, 'namespace.view')).toBe(false)
  expect(session.scoped('project', 2, 'app.manage')).toBe(true)
})
it('退出后在途会话响应不能恢复登录', async () => {
  let finish!: (value: Session) => void
  vi.mocked(api.get).mockReturnValue(new Promise(r => { finish = r }))
  const session = useSession(), loading = session.load()
  session.clear(); finish(user); await loading
  expect(session.user).toBeNull()
  expect(session.loaded).toBe(false)
})
it('注销失败不假装退出成功', async () => {
  const session = useSession(); session.apply(user)
  vi.mocked(api.post).mockRejectedValue(new Error('离线'))
  await expect(session.logout()).rejects.toThrow('离线')
  expect(session.user?.username).toBe('operator')
})

it('生产操作使用对象的有效权限，普通全局授权不能补回生产限制', () => {
  const session = useSession()
  const principal = { ...user, global_permissions: ['service.deploy', 'environment.config'],
    production_guards: { 'service.deploy': 'production.deploy', 'environment.config': 'production.config' },
    production_environments: [9], namespaces: [
      { id: 3, name: '测试', perms: ['namespace.view', 'service.deploy'] },
      { id: 4, name: '生产', perms: ['namespace.view'] },
    ] }
  session.apply(principal)
  expect(session.scoped('namespace', 3, 'service.deploy')).toBe(true)
  expect(session.scoped('namespace', 4, 'service.deploy')).toBe(false)
  expect(session.environment(8, 'environment.config')).toBe(true)
  expect(session.environment(9, 'environment.config')).toBe(false)
  expect(session.environment(8, 'environment.config', 'prod')).toBe(false)
  session.apply({ ...principal, global_permissions: [...principal.global_permissions, 'production.config'] })
  expect(session.environment(9, 'environment.config')).toBe(true)
  expect(session.scoped('namespace', 4, 'service.deploy')).toBe(false)
})
