// 工作时间 of a namespace's 发布审批 (policy.approval_hours): with them, only a release submitted inside the hours needs
// approval; one submitted outside them (for example at the weekend or after work) goes ahead directly. Production
// always needs approval. The server judges the hours (delivery.ApprovalWaived) at the time a release is submitted.
export interface ApprovalHours { days: number[]; start: string; end: string; tz?: string }

export const approvalHoursZone = 'Asia/Shanghai'
export const weekdayNames = ['周一', '周二', '周三', '周四', '周五', '周六', '周日'] as const

export function defaultApprovalHours(): ApprovalHours {
  return { days: [1, 2, 3, 4, 5], start: '08:30', end: '17:30', tz: approvalHoursZone }
}

/** Reads stored hours; anything that is not an object reads as no hours. */
export function readApprovalHours(value: unknown): ApprovalHours | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined
  const raw = value as Record<string, unknown>
  const days = Array.isArray(raw.days) ? raw.days.map(Number).filter(day => Number.isInteger(day) && day >= 1 && day <= 7) : []
  return { days: [...new Set(days)].sort((a, b) => a - b), start: String(raw.start ?? ''), end: String(raw.end ?? ''), tz: String(raw.tz || approvalHoursZone) }
}

/** 周一至周五, 每天, 周六、周日 … */
export function describeDays(days: number[]): string {
  const sorted = [...new Set(days)].filter(day => day >= 1 && day <= 7).sort((a, b) => a - b)
  if (sorted.length === 7) return '每天'
  const first = sorted[0], last = sorted[sorted.length - 1]
  if (first !== undefined && last !== undefined && sorted.length >= 3 && last - first === sorted.length - 1) {
    return `${weekdayNames[first - 1]}至${weekdayNames[last - 1]}`
  }
  return sorted.map(day => weekdayNames[day - 1]).join('、')
}

/** 周一至周五 08:30–17:30; start equal to end covers whole days, a later start runs overnight. */
export function describeApprovalHours(hours: ApprovalHours): string {
  const time = hours.start === hours.end ? '全天' : hours.start < hours.end ? `${hours.start}–${hours.end}` : `${hours.start}–次日 ${hours.end}`
  return `${describeDays(hours.days)} ${time}`
}

/** What a release needs when approval applies only within the hours. */
export function describeApprovalByHours(hours: ApprovalHours, approvals: number, adminOnly = false): string {
  const weekendFree = !hours.days.includes(6) && !hours.days.includes(7)
  return `${describeApprovalHours(hours)} 提交需 ${approvals} 人审批${adminOnly ? '（只计平台管理员）' : ''}；其他时间${weekendFree ? '（含周末）' : ''}提交直接发布`
}

/** Half-hour steps of a day, for the start and end selects. */
export const approvalHourSteps = Array.from({ length: 48 }, (_, index) =>
  `${String(Math.floor(index / 2)).padStart(2, '0')}:${index % 2 ? '30' : '00'}`)
