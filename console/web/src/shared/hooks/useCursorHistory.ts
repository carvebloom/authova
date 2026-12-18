import { useState } from 'react'

/** Cursors are opaque and scoped. Never carry one across an app or filter change. */
export function useCursorHistory(scope: string, initialPages: string[] = ['']) {
  const [state, set] = useState(() => {
    // The directory saves the first page as an empty cursor for back navigation.
    const prior = initialPages.slice(1)
    const valid =
      initialPages[0] === '' && prior.every(Boolean) && new Set(prior).size === prior.length
    return { scope, history: valid ? prior : [] }
  })
  const history = state.scope === scope ? state.history : []
  if (state.scope !== scope) set({ scope, history: [] })
  return {
    pages: ['', ...history],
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
