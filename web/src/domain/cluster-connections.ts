import type { ClusterWrite, RegistryWrite } from '@/api/generated'

/** Editor state of a registry or cluster connection: the write fields plus form-only switches. */
export type ConnectionDraft = Omit<ClusterWrite, 'base_version' | 'enabled' | 'insecure_skip_tls_verify' | 'cce_endpoint_ca'> & Omit<RegistryWrite, 'base_version' | 'enabled' | 'insecure_skip_tls_verify'> & {
  base_version?: number | null
  enabled?: boolean
  insecure_skip_tls_verify?: boolean
  cce_endpoint_ca?: string
  clear_endpoint_ca?: boolean
  clear_ca_pem?: boolean
  clear_credentials?: boolean
}

/** CCE fields of a cluster connection form. */
export interface CCECloudDraft {
  cce_endpoint?: string
  cce_region?: string
  cce_project_id?: string
  cce_domain_id?: string
  cce_auth_algorithm?: string
  cce_ak?: string
  cce_sk?: string
  cce_endpoint_ca?: string
  clear_endpoint_ca?: boolean
  insecure_skip_tls_verify?: boolean
}

export function inferCCERegion(endpoint?: string): string {
  const raw = String(endpoint || '').trim()
  if (!raw) return ''
  try {
    const url = new URL(raw.includes('://') ? raw : 'https://' + raw)
    const parts = url.hostname.toLowerCase().split('.')
    if (parts.length >= 3 && parts[0] === 'cce' && /^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$/.test(parts[1] || '')) {
      return parts[1]!
    }
  } catch { /* ignore invalid partial input */ }
  return ''
}

export function cceCloudFields(draft: CCECloudDraft) {
  const ak = draft.cce_ak?.trim(), sk = draft.cce_sk?.trim()
  const ca = draft.cce_endpoint_ca?.trim()
  const region = draft.cce_region?.trim() || inferCCERegion(draft.cce_endpoint)
  const domainId = draft.cce_domain_id?.trim() || ''
  const authAlgorithm = draft.cce_auth_algorithm?.trim() || 'auto'
  return {
    cce_endpoint: draft.cce_endpoint?.trim() || '',
    cce_region: region,
    cce_project_id: draft.cce_project_id?.trim() || '',
    cce_domain_id: domainId,
    cce_auth_algorithm: authAlgorithm,
    ...(typeof draft.insecure_skip_tls_verify === 'boolean' ? { insecure_skip_tls_verify: draft.insecure_skip_tls_verify } : {}),
    ...(ak || sk ? { cce_ak: ak || '', cce_sk: sk || '' } : {}),
    ...(draft.clear_endpoint_ca ? { cce_endpoint_ca: '' } : ca ? { cce_endpoint_ca: ca } : {}),
  }
}
