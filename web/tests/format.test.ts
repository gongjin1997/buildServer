// @vitest-environment happy-dom
import { it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { extractError, formatBytes, formatValue } from '../src/domain/format'
import { ApiError } from '../src/api/http'
import StatusTag from '../src/components/StatusTag.vue'

it('区分零值与缺失，并安全显示无效时间', () => {
  expect(formatValue('count', 0)).toBe('0')
  expect(formatValue('count', null)).toBe('—')
  expect(formatValue('created_at', 'not-a-date')).toBe('—')
  expect(formatValue('enabled', false)).toBe('否')
  expect(formatValue('status', 'unknown')).toBe('结果待核对')
  expect(formatValue('status', 'approved')).toBe('已批准')
  expect(formatValue('action', 'rollback')).toBe('回滚发布')
})

it('构建方式默认按全量显示', () => {
  expect(formatValue('default_mode', undefined)).toBe('全量构建')
  expect(formatValue('default_mode', '')).toBe('全量构建')
  expect(formatValue('default_mode', 'full')).toBe('全量构建')
  expect(formatValue('default_mode', 'incremental')).toBe('累加构建')
})

it('正确格式化字节大小与错误详情提示', () => {
  expect(formatBytes(null)).toBe('—')
  expect(formatBytes(128)).toBe('128 字节')
  expect(formatBytes(2048)).toBe('2.0 KB')
  expect(formatBytes(1024 * 1024 * 12)).toBe('12.0 MB')
  const details = extractError(new ApiError(504, '仓库超时', 'REGISTRY_TIMEOUT', 'req-42'))
  expect(details.code).toBe('REGISTRY_TIMEOUT')
  expect(details.requestId).toBe('req-42')
  expect(details.hint).toContain('协议')
})

it('StatusTag 为已批准/未连接/进行中等状态提供正确文案和语义色调', () => {
  const approved = mount(StatusTag, { props: { status: 'approved' }, global: { plugins: [ElementPlus] } })
  expect(approved.text()).toBe('已批准')
  expect(approved.find('.el-tag--success').exists()).toBe(true)
  approved.unmount()

  const disconnected = mount(StatusTag, { props: { status: 'disconnected' }, global: { plugins: [ElementPlus] } })
  expect(disconnected.text()).toBe('未连接')
  expect(disconnected.find('.el-tag--danger').exists()).toBe(true)
  disconnected.unmount()

  const active = mount(StatusTag, { props: { status: 'active' }, global: { plugins: [ElementPlus] } })
  expect(active.text()).toBe('进行中')
  expect(active.find('.el-tag--primary').exists()).toBe(true)
  active.unmount()
})
