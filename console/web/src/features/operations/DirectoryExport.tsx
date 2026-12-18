import { useEffect, useRef, useState } from 'react'
import { listAccounts } from '../../api/accountQueries'
import { Button } from '../../shared/components/Button'

import { downloadReportCsv } from './reportCsv'

type RegistrationCounts = {
  total: number
  disabled: number
  mfa: number
  flagged: number
  appeals: number
}
type Filter = { path: string; status: string; from: string; to: string }
// Only calendar days and counts enter the file, never identifiers or free text.
export function DirectoryExport({ path, status, from, to }: Filter) {
  const active = useRef<AbortController | null>(null)
  const [progress, show] = useState<number | null>(null)
  const [message, note] = useState('')
  useEffect(() => () => active.current?.abort(), [])
  async function download() {
    if (active.current) return
    const controller = new AbortController()
    active.current = controller
    const signal = controller.signal
    let cursor = ''
    const days = new Map<string, RegistrationCounts>()
    const seen = new Set<string>()
    note('')
    show(0)
    try {
      do {
        const page = await listAccounts(path, { limit: 100, cursor, status, from, to }, signal)
        if (signal.aborted) return
        for (const u of page.items) {
          if (
            !u.id ||
            seen.has(u.id) ||
            typeof u.created !== 'string' ||
            ![u.mfa, u.flag, u.appeal].every((v) => typeof v === 'boolean')
          )
            throw Error()
          seen.add(u.id)
          const date = new Date(Date.parse(u.created) + 8 * 3600000).toISOString().slice(0, 10)
          if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) throw Error()
          const totals = days.get(date) ?? { total: 0, disabled: 0, mfa: 0, flagged: 0, appeals: 0 }
          totals.total++
          if (u.status === 'disabled') totals.disabled++
          if (u.mfa) totals.mfa++
          if (u.flag) totals.flagged++
          if (u.appeal) totals.appeals++
          days.set(date, totals)
        }
        show(seen.size)
        cursor = page.next
        if (seen.size > 5000 || (seen.size === 5000 && cursor)) {
          note(
            '超过 5,000 人，未生成文件。可缩小日期范围，或在「复核与报表」创建按日汇总任务。后台任务不沿用此处的状态筛选。',
          )
          return
        }
      } while (cursor)
      if (!seen.size) {
        note('没有符合条件的账号。')
        return
      }
      const csv = [
        '注册日期 (UTC+8),账号数,已禁用,已绑定 MFA,已标记风险,待复核申诉',
        ...[...days.keys()].sort().map((date) => {
          const row = days.get(date)!
          return [date, row.total, row.disabled, row.mfa, row.flagged, row.appeals].join(',')
        }),
      ]
      downloadReportCsv('authova-registration-summary.csv', csv)
      note('已按注册日期汇总 ' + seen.size + ' 人，文件不含个人标识。')
    } catch {
      if (!signal.aborted) note('读取失败或记录重复，未生成文件。请刷新后再试。')
    } finally {
      if (controller === active.current) {
        active.current = null
        show(null)
      }
    }
  }
  return (
    <div className="ops-controls">
      {progress === null ? (
        <Button size="sm" onClick={() => void download()}>
          导出筛选汇总 CSV
        </Button>
      ) : (
        <Button
          size="sm"
          onClick={() => {
            active.current?.abort()
            note('已取消，未生成文件。')
          }}
        >
          取消导出
        </Button>
      )}
      <span className="form-help" role="status">
        {progress === null
          ? message || '按注册日汇总，最多 5,000 人。逐页读取，数据可能随操作变化。'
          : '已读取 ' + progress + ' 人…'}
      </span>
    </div>
  )
}
