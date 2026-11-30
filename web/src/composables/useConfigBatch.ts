import { ref, shallowRef } from 'vue'
import { api } from '@/api/http'
import type { SystemFieldsSaved } from '@/api/generated'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { versionFor, type SystemConfigRow, type SystemConfigWrite } from '@/domain/systemConfig'

export interface StagedChange { key: string; label: string; body: SystemConfigWrite }

// Batch editing of configuration rows: changes are staged per row (or per new key) and saved in one request.
export function useConfigBatch(endpoint: () => string, unitId: () => number | undefined) {
  const active = shallowRef(false)
  const changes = ref<StagedChange[]>([])
  const error = shallowRef('')
  const busy = shallowRef(false)
  const draft = useDraft(changes)

  function stage(key: string, label: string, body: SystemConfigWrite) {
    const change = { key, label, body }
    const index = changes.value.findIndex((item) => item.key === key)
    if (index < 0) changes.value.push(change)
    else changes.value.splice(index, 1, change)
  }
  function unstage(key: string) {
    const index = changes.value.findIndex((item) => item.key === key)
    if (index >= 0) changes.value.splice(index, 1)
  }
  const pendingBody = (row: SystemConfigRow) => changes.value.find((item) => item.key === 'id/' + row.id)?.body
  /** Stages an inline value or switch change; returning a row to its saved state drops the staged entry. */
  function setInline(row: SystemConfigRow, field: 'value' | 'enabled' | 'referenced', value: string | boolean) {
    const key = 'id/' + row.id
    const body: SystemConfigWrite = { id: row.id, unit_id: unitId(), base_version: versionFor(row), ...pendingBody(row) }
    delete body.inherit
    const same = field === 'value' ? !!row.has_value && String(value) === String(row.value ?? '') : value === !!row[field]
    if (same) delete body[field]
    else if (field !== 'value') body[field] = !!value
    else body.value = value
    if (Object.keys(body).some(key => !['id', 'unit_id', 'base_version'].includes(key))) stage(key, row.key, body)
    else unstage(key)
  }
  function reset() {
    active.value = false
    changes.value = []
    error.value = ''
    draft.clean()
  }
  async function stop() {
    if (busy.value || !await draft.allowed()) return
    reset()
  }
  /** Saves every staged change; resolves with the number saved, or undefined when nothing was saved. */
  async function save(): Promise<number | undefined> {
    if (busy.value || !changes.value.length) return undefined
    busy.value = true
    error.value = ''
    try {
      const result = await api.put<SystemFieldsSaved>(endpoint() + '/batch', { items: changes.value.map(({ body }) => body) })
      reset()
      return result.saved
    } catch (reason) {
      error.value = errorMessage(reason, '批量保存失败')
      return undefined
    } finally {
      busy.value = false
    }
  }
  return { active, changes, error, busy, stage, unstage, pendingBody, setInline, reset, stop, save, allowed: draft.allowed }
}
