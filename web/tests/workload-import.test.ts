import { effectScope } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { api } from '../src/api/http'
import { useWorkloadImport } from '../src/composables/useWorkloadImport'
import type { ImportPreview } from '../src/domain/serviceOnboarding'

vi.mock('../src/api/http', () => ({ api: { post: vi.fn() } }))
afterEach(() => vi.resetAllMocks())
const preview = (name: string): ImportPreview => ({
  items: [{ kind: 'Deployment', name, containers: [{ name: 'main', image: 'example:v1' }] }],
  source_hash: name,
})

it('切换命名空间后只接受当前预览，并自动选中唯一的工作负载和容器', async () => {
  const scope = effectScope()
  const state = scope.run(useWorkloadImport)!
  try {
    let resolveFirst!: (p: ImportPreview) => void
    vi.mocked(api.post).mockImplementationOnce(() => new Promise<ImportPreview>(resolve => { resolveFirst = resolve }))
    const first = state.analyze(1)
    const firstSignal = vi.mocked(api.post).mock.calls[0][3]
    state.clear()
    expect(firstSignal?.aborted).toBe(true)
    vi.mocked(api.post).mockResolvedValueOnce(preview('current'))
    expect(await state.analyze(2)).toBe(true)
    resolveFirst(preview('stale'))
    expect(await first).toBe(false)
    expect(state.workload.value?.name).toBe('current')
    expect(state.container.value).toBe('main')
  } finally { scope.stop() }
})
