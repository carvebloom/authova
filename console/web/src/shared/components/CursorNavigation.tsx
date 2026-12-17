import type { useCursorHistory } from '../hooks/useCursorHistory'
import { Button } from './Button'

export function CursorNavigation({
  navigation,
  next,
  busy = false,
}: {
  navigation: ReturnType<typeof useCursorHistory>
  next?: string | undefined
  busy?: boolean
}) {
  if (!next && navigation.page === 1) return null
  return (
    <nav className="ops-controls" aria-label="列表翻页">
      {navigation.page > 1 && (
        <Button disabled={busy} onClick={navigation.previous}>
          上一页
        </Button>
      )}
      <span aria-live="polite">第 {navigation.page} 页</span>
      {next && (
        <Button
          disabled={busy || !navigation.canAdvance(next)}
          onClick={() => navigation.advance(next)}
        >
          下一页
        </Button>
      )}
      {next && !navigation.canAdvance(next) && <span role="alert">分页位置重复，请刷新列表。</span>}
    </nav>
  )
}
