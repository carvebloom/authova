import { act, renderHook } from '@testing-library/react'
import { it, expect } from 'vitest'
import { useCursorHistory } from './useCursorHistory'

it('仅首次挂载恢复游标，切换查询范围或遇到循环时拒绝旧位置', () => {
  const { result, rerender } = renderHook((scope) => useCursorHistory(scope, ['', 'a', 'b']), {
    initialProps: 'A',
  })
  expect(result.current.cursor).toBe('b')
  act(() => result.current.advance('a'))
  expect(result.current.page).toBe(3)
  act(() => result.current.previous())
  expect(result.current.cursor).toBe('a')
  rerender('B')
  expect(result.current.pages).toEqual([''])
  rerender('A')
  expect(result.current.page).toBe(1)
})
