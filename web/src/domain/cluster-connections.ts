import type { Row } from '@/api/types'

export function cceCloudFields(draft: Row) {
  const ak = draft.cce_ak?.trim(), sk = draft.cce_sk?.trim()
  const ca = draft.cce_endpoint_ca?.trim()
  return {
    cce_endpoint: draft.cce_endpoint?.trim() || '',
    cce_project_id: draft.cce_project_id?.trim() || '',
    ...(typeof draft.insecure_skip_tls_verify === 'boolean' ? { insecure_skip_tls_verify: draft.insecure_skip_tls_verify } : {}),
    ...(ak || sk ? { cce_ak: ak || '', cce_sk: sk || '' } : {}),
    ...(draft.clear_endpoint_ca ? { cce_endpoint_ca: '' } : ca ? { cce_endpoint_ca: ca } : {}),
  }
}
