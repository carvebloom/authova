import { currentReport, type Job } from '../../api/reportJobs'
export async function downloadCurrent(path: string, job: Job, signal: AbortSignal) {
  const report = await currentReport(path, job, signal)
  if (!signal.aborted && report) download(report)
}

function download(job: Job) {
  const lines = ['注册日期,总计,已禁用,标记风险,多因素认证,申诉中']
  let total = 0
  for (const day of Object.keys(job.days ?? {}).sort()) {
    const row = job.days![day]!
    const values = [row.total, row.disabled, row.risk, row.mfa, row.appeals]
    if (!/^\d{4}-\d\d-\d\d$/.test(day) || values.some((x) => !Number.isSafeInteger(x) || x < 0))
      throw new Error('报表格式异常')
    if (values.some((x) => x > row.total)) throw new Error('报表计数异常')
    total += row.total
    lines.push([day, ...values].join(','))
  }
  if (total !== job.rows) throw new Error('报表不完整')
  const link = document.createElement('a')
  const url = URL.createObjectURL(
    new Blob(['\ufeff' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' }),
  )
  link.href = url
  link.download = 'authova-registration.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
