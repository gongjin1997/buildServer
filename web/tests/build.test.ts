import { expect, it } from 'vitest'
import { buildPreview, buildSelectionId, buildUpload, extractRepositoryPath, repositoryHasRegistryPrefix, validateRepositoryName } from '../src/domain/build'

it('预览只发送构建方式、版本和累加基线字段', () => {
  expect(buildPreview({ app_id: 2, mode: 'incremental', tag: '2.0', base_tag: '1.0', files: [], progress: 20 }))
    .toEqual({ mode: 'incremental', tag: '2.0', base_tag: '1.0' })
  expect(buildPreview({ app_id: 2, mode: 'full', tag: '2.0', base_tag: '1.0', base_image: 'base:1' }))
    .toEqual({ mode: 'full', tag: '2.0' })
})
it('无应用或无文件不能提交构建', () => {
  expect(() => buildPreview({ mode: 'full', tag: '' })).toThrow('请选择应用')
  expect(() => buildUpload({ app_id: 2, mode: 'full', tag: '' }, [])).toThrow('上传构建文件')
})
it('路由和记忆中的选择必须是正整数', () => {
  expect(buildSelectionId('9')).toBe(9)
  for (const invalid of [['9'], '1e2', true, 0, -1, Infinity, '9.3', Number.MAX_SAFE_INTEGER + 1]) {
    expect(buildSelectionId(invalid)).toBeUndefined()
  }
})
it('上传保留文件名、内容、多个同名字段和备注空白', async () => {
  const files = [new File(['one'], 'a.txt'), new File(['two'], 'b.txt')]
  const data = buildUpload({ app_id: 2, mode: 'incremental', tag: '', base_tag: '1.0', remark: '  remark  ', image: 'preview-only' }, files)
  expect(data.get('app_id')).toBe('2')
  expect(data.get('base_tag')).toBe('1.0')
  expect(data.has('tag')).toBe(false)
  expect(data.has('image')).toBe(false)
  expect(data.get('remark')).toBe('  remark  ')
  const uploaded = data.getAll('files') as File[]
  expect(uploaded.map(file => file.name)).toEqual(['a.txt', 'b.txt'])
  expect(await uploaded[1]!.text()).toBe('two')
})
it('校验镜像仓库名称时拒绝包含仓库域名或协议，保留合法多段路径并支持一键提取', () => {
  expect(repositoryHasRegistryPrefix('swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-coding-sip-ioa')).toBe(true)
  expect(repositoryHasRegistryPrefix('https://registry.example.com/team/app')).toBe(true)
  expect(repositoryHasRegistryPrefix('localhost:5000/app')).toBe(true)
  expect(repositoryHasRegistryPrefix('orders.v2/api')).toBe(false)
  expect(validateRepositoryName('swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-coding-sip-ioa')).toContain('不应包含仓库域名')
  expect(validateRepositoryName('orders.v2/api')).toBe('')
  expect(validateRepositoryName('cnnc-coding-sip-ioa')).toBe('')
  expect(extractRepositoryPath('https://swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-coding-sip-ioa:1.0.0')).toBe('cnnc-coding-sip-ioa')
})
