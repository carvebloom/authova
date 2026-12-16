import { useState } from 'react'
import { Button } from './Button'

/** Cursors are opaque and scoped. Never carry one across an app or filter change. */
export function useCursorHistory(scope: string) {
  const [state, set] = useState<{ scope: string; history: string[] }>({ scope, history: [] })
  const history = state.scope === scope ? state.history : []
  if (state.scope !== scope) set({ scope, history: [] })
  return {
    cursor: history.at(-1) ?? '',
    page: history.length + 1,
    reset: () => set({ scope, history: [] }),
    previous: () => set({ scope, history: history.slice(0, -1) }),
    canAdvance: (cursor: string) => !!cursor && !history.includes(cursor),
    advance: (cursor: string) => {
      if (cursor && !history.includes(cursor)) set({ scope, history: [...history, cursor] })
    },
  }
}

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
