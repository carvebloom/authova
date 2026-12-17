import { useState } from 'react'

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
