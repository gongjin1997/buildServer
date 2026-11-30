// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import BuildJobPanel from '../src/components/BuildJobPanel.vue'
import ExecutionOutput from '../src/components/ExecutionOutput.vue'
import { api } from '../src/api/http'

const { scoped, confirmAction } = vi.hoisted(() => ({ scoped: vi.fn(), confirmAction: vi.fn() }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('../src/stores/session', () => ({ useSession: () => ({ scoped, user: { id: 1 } }) }))
vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn() } }))
vi.mock('../src/composables/workflow', async importOriginal => ({
  ...await importOriginal<typeof import('../src/composables/workflow')>(),
  confirmAction,
}))

let wrapper: ReturnType<typeof mount>
beforeEach(() => scoped.mockReturnValue(false))
afterEach(() => {
  wrapper?.unmount()
  vi.resetAllMocks()
  vi.restoreAllMocks()
  vi.useRealTimers()
})
function show(id: number) {
  wrapper = mount(BuildJobPanel, { props: { id }, global: { plugins: [ElementPlus] } })
  return flushPromises()
}
function button(text: string) {
  return wrapper.findAll('button').find(element => element.text() === text)!
}

it('同屏日志按字节偏移追加，终态停止轮询', async () => {
  vi.useFakeTimers()
  vi.mocked(api.get)
    .mockResolvedValueOnce({ id: 2, status: 'running', app_name: '服务' })
    .mockResolvedValueOnce({ text: 'line 1\n', offset: 7 })
    .mockResolvedValueOnce({ id: 2, status: 'success' })
    .mockResolvedValueOnce({ text: 'line 2\n', offset: 14 })
  await show(2)
  expect(wrapper.text()).toContain('line 1')
  await vi.advanceTimersByTimeAsync(2000)
  expect(api.get).toHaveBeenLastCalledWith('/api/jobs/2/log', { offset: 7 }, expect.any(AbortSignal))
  expect(wrapper.get('pre').text()).toBe('line 1\nline 2')
  expect(wrapper.emitted('finished')).toHaveLength(1)
  await vi.advanceTimersByTimeAsync(6000)
  expect(api.get).toHaveBeenCalledTimes(4)
})

it('终态继续读取剩余偏移块，追赶时不重复读取任务，日志到尾部后通知任务完成', async () => {
  vi.useFakeTimers()
  const chunkBytes = 256 * 1024
  vi.mocked(api.get)
    .mockResolvedValueOnce({ id: 2, status: 'success' })
    .mockResolvedValueOnce({ text: 'a'.repeat(chunkBytes), offset: chunkBytes, has_more: true })
    .mockResolvedValueOnce({ text: 'b'.repeat(chunkBytes), offset: 2 * chunkBytes, has_more: true })
    .mockResolvedValueOnce({ text: 'last line', offset: 2 * chunkBytes + 9, has_more: false })
  await show(2)
  await vi.advanceTimersByTimeAsync(50)
  expect(wrapper.emitted('finished')).toBeUndefined()
  await vi.advanceTimersByTimeAsync(50)
  expect(vi.mocked(api.get).mock.calls.filter(([path]) => path === '/api/jobs/2')).toHaveLength(1)
  expect(wrapper.get('pre').text().endsWith('last line')).toBe(true)
  expect(wrapper.text()).toContain('当前显示最近的日志输出')
  expect(wrapper.emitted('finished')).toHaveLength(1)
})

it('打开很长的日志时直接跳到尾部，从下一整行开始显示', async () => {
  const size = 20 * 1024 * 1024
  vi.mocked(api.get)
    .mockResolvedValueOnce({ id: 3, status: 'failed' })
    .mockResolvedValueOnce({ text: 'head', offset: 256 * 1024, size, has_more: true })
    .mockResolvedValueOnce({ text: 'partial\nfailure reason', offset: size, size, has_more: false })
  await show(3)
  expect(vi.mocked(api.get).mock.calls[2]![1]).toEqual({ offset: size - 512 * 1024 })
  expect(wrapper.get('pre').text()).toBe('failure reason')
  expect(wrapper.text()).toContain('当前显示最近的日志输出')
})

it('切换任务清空旧日志并取消在途请求', async () => {
  let resolveOld!: (value: { id: number; status: string }) => void
  vi.mocked(api.get).mockImplementation(path => path === '/api/jobs/1'
    ? new Promise(resolve => { resolveOld = resolve })
    : Promise.resolve(path.endsWith('/log') ? { text: 'new task', offset: 8 } : { id: 2, status: 'failed' }))
  await show(1)
  const signal = vi.mocked(api.get).mock.calls[0]![2]!
  await wrapper.setProps({ id: 2 })
  await flushPromises()
  expect(signal.aborted).toBe(true)
  resolveOld({ id: 1, status: 'running' })
  await flushPromises()
  expect(wrapper.text()).toContain('任务 #2')
  expect(wrapper.get('pre').text()).toBe('new task')
  expect(api.get).not.toHaveBeenCalledWith('/api/jobs/1/log', expect.anything(), expect.anything())
})

it('禁用跟随后保留阅读位置，Dockerfile 与实时日志各自显示并复制实际内容', async () => {
  const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined)
  wrapper = mount(ExecutionOutput, {
    attachTo: document.body,
    props: { log: 'first\n', dockerfile: 'FROM base:1\n', showDockerfile: true },
    global: { plugins: [ElementPlus] },
  })
  const log = wrapper.get<HTMLElement>('pre[aria-label="执行日志内容"]')
  Object.defineProperty(log.element, 'scrollHeight', { configurable: true, get: () => 640 })
  Object.defineProperty(log.element, 'clientHeight', { configurable: true, get: () => 240 })
  log.element.scrollTop = 100
  await log.trigger('scroll')
  const follow = () => wrapper.get<HTMLInputElement>('input[type="checkbox"]')
  expect(follow().element.checked).toBe(false)
  await wrapper.setProps({ log: 'first\nsecond\n' })
  expect(log.element.scrollTop).toBe(100)
  await button('复制日志').trigger('click')
  expect(write).toHaveBeenLastCalledWith('first\nsecond\n')
  await wrapper.get('input[value="dockerfile"]').setValue(true)
  await flushPromises()
  expect(wrapper.get('pre[aria-label="Dockerfile 内容"]').isVisible()).toBe(true)
  expect(log.isVisible()).toBe(false)
  await button('复制 Dockerfile').trigger('click')
  expect(write).toHaveBeenLastCalledWith('FROM base:1\n')
  await wrapper.get('input[value="log"]').setValue(true)
  await flushPromises()
  expect(log.element.scrollTop).toBe(100)
  expect(follow().element.checked).toBe(false)
  await follow().setValue(true)
  await flushPromises()
  expect(log.element.scrollTop).toBe(640)
})

it('确认期间切换构建任务会取消旧操作，即使随后切回原任务', async () => {
  let confirm!: (accepted: boolean) => void
  scoped.mockImplementation((_scope, project, code) => project === 3 && code === 'job.cancel.own')
  confirmAction.mockImplementation(() => new Promise(resolve => { confirm = resolve }))
  vi.mocked(api.get).mockImplementation(async path => path.endsWith('/log')
    ? { text: '', offset: 0 }
    : { id: Number(path.split('/').at(-1)), project_id: 3, created_by: 1, status: 'running' })
  await show(1)
  await button('取消构建').trigger('click')
  await wrapper.setProps({ id: 2 })
  await flushPromises()
  await wrapper.setProps({ id: 1 })
  await flushPromises()
  confirm(true)
  await flushPromises()
  expect(api.post).not.toHaveBeenCalled()
  expect(button('取消构建').attributes('disabled')).toBeUndefined()
})
