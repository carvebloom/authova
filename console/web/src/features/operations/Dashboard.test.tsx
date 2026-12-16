import { afterEach, it, expect, vi } from 'vitest'
import { screen } from '@testing-library/react'
import {
  jsonResponse,
  errorResponse,
  makeSession,
  renderWithSession,
  stubFetch,
} from '../../test/utils'
import { Dashboard } from './Dashboard'
afterEach(() => vi.unstubAllGlobals())
it('统计不完整时列出失败应用，保留已核实结果', async () => {
  stubFetch((c) => {
    if (c.url.includes('/one/operations'))
      return jsonResponse({
        total: 55,
        active: 50,
        disabled: 5,
        mfa: 10,
        dau: 7,
        mau: 7,
        wau: 7,
        sessions: 8,
        alerts: 0,
        appeals: 0,
        flagged: 0,
        channels: { email: 55 },
        recent: [],
        days: Array.from({ length: 7 }, (_, i) => ({
          date: '2026-12-0' + (i + 1),
          new: i,
          verified: 1,
          failed: 0,
          active: 7,
          logins: 9,
        })),
      })
    if (c.url.includes('/two/operations')) return errorResponse(503)
    return jsonResponse({
      items: [
        { id: 'one', name: 'A' },
        { id: 'two', name: 'B' },
      ],
      next_cursor: null,
    })
  })
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  expect(await screen.findByRole('alert')).toHaveTextContent(/未计入.*B/)
  expect(screen.getByText('55')).toBeInTheDocument()
  expect(screen.getByText('20.0%')).toBeInTheDocument()
})
it('拒绝目录游标重复，停止进一步翻页', async () => {
  const { calls } = stubFetch(() =>
    jsonResponse({ items: [{ id: 'one', name: 'A' }], next_cursor: 'again' }),
  )
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  expect(await screen.findByText(/游标重复/)).toBeInTheDocument()
  expect(calls).toHaveLength(2)
})
