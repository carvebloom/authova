import { downloadReportCsv } from './reportCsv'
import { currentReport, type Job } from '../../api/reportJobs'
export async function downloadCurrent(path: string, job: Job, signal: AbortSignal) {
  const report = await currentReport(path, job, signal)
  if (!signal.aborted && report) download(report)
}

function isCalendarDate(day: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return false
  const time = Date.parse(day + 'T00:00:00Z')
  return Number.isFinite(time) && new Date(time).toISOString().slice(0, 10) === day
}

function download(job: Job) {
  if (
    job.days !== undefined &&
    (!job.days || typeof job.days !== 'object' || Array.isArray(job.days))
  )
    throw new Error('报表格式异常')
  const lines = ['注册日期,总计,已禁用,标记风险,多因素认证,申诉中']
  let total = 0
  for (const day of Object.keys(job.days ?? {}).sort()) {
    const row = job.days?.[day]
    if (!row || !isCalendarDate(day)) throw new Error('报表格式异常')
    const values = [row.total, row.disabled, row.risk, row.mfa, row.appeals]
    if (values.some((x) => !Number.isSafeInteger(x) || x < 0)) throw new Error('报表格式异常')
    if (values.some((x) => x > row.total)) throw new Error('报表计数异常')
    total += row.total
    lines.push([day, ...values].join(','))
  }
  if (total !== job.rows) throw new Error('报表不完整')
  downloadReportCsv('authova-registration.csv', lines)
}
