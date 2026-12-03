import { expect, it } from 'vitest'
import { approvalHourSteps, defaultApprovalHours, describeApprovalByHours, describeApprovalHours, describeDays, readApprovalHours } from '../src/domain/approvalHours'

it('工作时间按日期与时段描述：连续日期合并，开始等于结束为全天，开始晚于结束跨夜', () => {
  expect(describeDays([1, 2, 3, 4, 5])).toBe('周一至周五')
  expect(describeDays([7, 6])).toBe('周六、周日')
  expect(describeDays([1, 2, 3, 4, 5, 6, 7])).toBe('每天')
  expect(describeDays([1, 3, 5])).toBe('周一、周三、周五')
  expect(describeApprovalHours(defaultApprovalHours())).toBe('周一至周五 08:30–17:30')
  expect(describeApprovalHours({ days: [6, 7], start: '00:00', end: '00:00' })).toBe('周六、周日 全天')
  expect(describeApprovalHours({ days: [1, 2, 3, 4, 5], start: '17:30', end: '08:30' })).toBe('周一至周五 17:30–次日 08:30')
  expect(describeApprovalByHours(defaultApprovalHours(), 2, true)).toBe('周一至周五 08:30–17:30 提交需 2 人审批（只计平台管理员）；其他时间（含周末）提交直接发布')
  expect(describeApprovalByHours({ days: [1, 2, 3, 4, 5, 6], start: '09:00', end: '18:00' }, 1)).toBe('周一至周六 09:00–18:00 提交需 1 人审批；其他时间提交直接发布')
})

it('读取存储的工作时间：去重排序日期、补默认时区，非对象视为未设置', () => {
  expect(readApprovalHours({ days: [5, 1, 1, 9, '2'], start: '08:30', end: '17:30' })).toEqual({ days: [1, 2, 5], start: '08:30', end: '17:30', tz: 'Asia/Shanghai' })
  expect(readApprovalHours({ days: [6], start: '00:00', end: '00:00', tz: 'UTC' })?.tz).toBe('UTC')
  for (const value of [undefined, null, 'weekdays', [1, 2]]) expect(readApprovalHours(value)).toBeUndefined()
  expect(approvalHourSteps).toHaveLength(48)
  expect(approvalHourSteps.slice(16, 19)).toEqual(['08:00', '08:30', '09:00'])
})
