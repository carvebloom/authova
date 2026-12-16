import { formatUnixSeconds } from '../../shared/utils/format'
import { type RecordRow } from '../../api/accountTypes'

export function statusLabel(u: RecordRow) {
  if (u.status === 'disabled') return u.until ? '禁用至 ' + formatUnixSeconds(u.until) : '永久禁用'
  return (
    ({ active: '启用', deleted: '已删除', quarantined: '恢复隔离' } as Record<string, string>)[
      u.status
    ] ?? '未知'
  )
}
