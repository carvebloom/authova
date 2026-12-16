import { useEffect, useRef, useState } from 'react'
import { apiFetch } from '../../api/client'
import { Button } from '../../shared/components/Button'

type Filter = { path: string; status: string; from: string; to: string }
type Item = {
  id: string
  created: string
  status: string
  mfa: boolean
  flag: boolean
  appeal: boolean
}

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
    const days = new Map<string, number[]>()
    const seen = new Set<string>()
    note('')
    show(0)
    try {
      do {
        const page = await apiFetch<{ items: Item[]; next: string }>(path, {
          signal,
          query: { view: 'users', limit: 100, cursor, status, from, to },
        })
        if (signal.aborted) return
        if (
          page.items.length > 100 ||
          (!page.items.length && page.next) ||
          typeof page.next !== 'string'
        )
          throw Error()
        for (const u of page.items) {
          if (!u.id || seen.has(u.id)) throw Error()
          seen.add(u.id)
          const date = new Date(Date.parse(u.created) + 8 * 3600000).toISOString().slice(0, 10)
          if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) throw Error()
          const totals = days.get(date) ?? [0, 0, 0, 0, 0]
          days.set(
            date,
            totals.map(
              (n, i) => n + Number([true, u.status === 'disabled', u.mfa, u.flag, u.appeal][i]),
            ),
          )
        }
        show(seen.size)
        cursor = page.next
        if (seen.size > 5000 || (seen.size === 5000 && cursor)) {
          note('超过 5,000 人，请缩小日期范围后再导出。未生成文件。')
          return
        }
      } while (cursor)
      if (!seen.size) {
        note('没有符合条件的账号。')
        return
      }
      const csv = [
        '注册日期 (UTC+8),账号数,已禁用,已绑定 MFA,已标记风险,待复核申诉',
        ...[...days.keys()].sort().map((date) => [date, ...days.get(date)!].join(',')),
      ].join('\r\n')
      const link = document.createElement('a')
      link.href = URL.createObjectURL(new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' }))
      link.download = 'authova-registration-summary.csv'
      try {
        link.click()
      } finally {
        setTimeout(() => URL.revokeObjectURL(link.href), 1000)
      }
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
