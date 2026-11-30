import { expectTypeOf, it } from 'vitest'
import { api } from '../src/api/http'
import type { ApprovalDecisionResult, BuildJob, ConfigCopyPreview, ConfigImportPreview, RecyclePreview, ReleaseDetail, ReleaseTarget } from '../src/api/generated'

it('五条主业务链按 HTTP 方法和真实路径推导响应类型', () => {
  expectTypeOf((id: number) => api.get(`/api/jobs/${id}`)).returns.toEqualTypeOf<Promise<BuildJob>>()
  expectTypeOf((id: number) => api.get(`/api/services/${id}/release-target`)).returns.toEqualTypeOf<Promise<ReleaseTarget>>()
  expectTypeOf((id: number) => api.get(`/api/deployments/${id}`)).returns.toEqualTypeOf<Promise<ReleaseDetail>>()
  expectTypeOf((id: number) => api.post(`/api/deployments/${id}/approve`)).returns.toEqualTypeOf<Promise<ApprovalDecisionResult>>()
  expectTypeOf(() => api.post('/api/recycle/preview')).returns.toEqualTypeOf<Promise<RecyclePreview>>()
  expectTypeOf((id: number) => api.post(`/api/environments/${id}/config-copy/preview`)).returns.toEqualTypeOf<Promise<ConfigCopyPreview>>()
  expectTypeOf((id: number, data: FormData) => api.postForm(`/api/environments/${id}/config-transfer/preview`, data)).returns.toEqualTypeOf<Promise<ConfigImportPreview>>()
  expectTypeOf(() => api.get('/api/not-a-known-route')).returns.toEqualTypeOf<Promise<unknown>>()
})
