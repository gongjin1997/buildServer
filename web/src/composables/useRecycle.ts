import { shallowRef } from 'vue'
import type { RecycleTarget } from '@/api/generated'
import { requestId } from '@/domain/request-id'

type RecycleDialogRequest = {
  target: RecycleTarget
  key: string
  resolve: (applied: boolean) => void
}

const current = shallowRef<RecycleDialogRequest>()

export function recycleObject(type: string, id: number): Promise<boolean> {
  if (!id || current.value) return Promise.resolve(false)
  return new Promise(resolve => {
    current.value = { target: { type, id }, key: requestId(), resolve }
  })
}

export function useRecycleDialog() {
  function close(applied = false) {
    const request = current.value
    current.value = undefined
    request?.resolve(applied)
  }
  return { current, close }
}

export const recycleTypeNames: Record<string, string> = {
  project: '项目', app: '应用', environment: '环境', namespace: '命名空间', service: '服务',
  resource: '资源', cluster: '集群连接', registry: '仓库连接', certificate: '证书',
  config_set: '配置集', config_field: '配置项', parameters: '结构参数', preset: '环境预置',
  workload_template: '工作负载模板', user: '账号', role: '角色',
}

export const recycleTargetKey = (target: RecycleTarget) => `${target.type}/${target.id}`
