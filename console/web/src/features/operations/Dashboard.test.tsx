import { afterEach, it, expect, vi } from 'vitest'
import { render, within, screen, fireEvent } from '@testing-library/react'
import { jsonResponse, makeSession, renderWithSession, stubFetch } from '../../test/utils'
import { summarize } from './dashboardSummary'
import { DashboardTrend } from './DashboardTrend'
import { Dashboard } from './Dashboard'
const sample = {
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
}
afterEach(() => vi.unstubAllGlobals())
it('统计不完整时列出失败应用，保留已核实结果', async () => {
  stubFetch((c) => {
    if (c.url.includes('/dashboard/summary'))
      return jsonResponse({
        one: sample,
      })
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
  expect(screen.getByRole('button', { name: '导出每日 CSV' })).toBeDisabled()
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

it('刷新重新读取目录，已失去的选择不会自动切到所有应用', async () => {
  let removed = false
  stubFetch((c) =>
    c.url.includes('/operations')
      ? jsonResponse(null)
      : jsonResponse({ items: removed ? [] : [{ id: 'one', name: 'A' }] }),
  )
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  await screen.findByText('暂无可核实的数据', { exact: false })
  fireEvent.change(screen.getByLabelText('统计应用'), { target: { value: 'one' } })
  await screen.findByText('暂无可核实的数据', { exact: false })
  removed = true
  fireEvent.click(screen.getByRole('button', { name: /刷新/ }))
  expect(await screen.findByRole('alert')).toHaveTextContent('所选应用已不可见')
})

it('500 应用分 25 批读取，排行每页十项，搜索不改变统计范围', async () => {
  const apps = Array.from({ length: 500 }, (_, i) => ({
    id: 'id-' + i,
    name: '应用' + i,
    slug: 'slug-' + i,
  }))
  let batches = 0
  const { calls } = stubFetch((c) => {
    const url = new URL(c.url, 'https://console.example.test')
    if (url.pathname.endsWith('/dashboard/summary')) {
      batches++
      const ids = url.searchParams.get('ids')!.split(',')
      expect(ids).toHaveLength(20)
      return jsonResponse(Object.fromEntries(ids.map((id) => [id, sample])))
    }
    const offset = Number(url.searchParams.get('cursor'))
    return jsonResponse({
      items: apps.slice(offset, offset + 100),
      next_cursor: offset < 400 ? String(offset + 100) : null,
    })
  })
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  expect(await screen.findByText('27,500', {}, { timeout: 3000 })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '导出每日 CSV' })).toBeEnabled()
  expect(batches).toBe(25)
  expect(calls).toHaveLength(30)
  expect(screen.getAllByRole('link', { name: /^应用[0-9]+$/ })).toHaveLength(10)
  expect(screen.getAllByRole('link', { name: /^待复核/ })).toHaveLength(10)
  expect(screen.getByRole('link', { name: '待复核 0 · 应用0' })).toHaveAttribute(
    'href',
    '/apps/id-0/users?status=appeal',
  )
  fireEvent.click(screen.getByRole('button', { name: '下一页' }))
  expect(screen.getByRole('link', { name: '应用10' })).toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('搜索统计应用'), { target: { value: 'slug-499' } })
  expect(screen.getAllByRole('option', { name: /应用499/ })).toHaveLength(1)
  expect(screen.getByText('27,500')).toBeInTheDocument()
  expect(calls).toHaveLength(30)
})

it('刷新被拒后清除旧目录和报表，重试期间也不恢复旧选项', async () => {
  let revoked = false
  stubFetch((c) => {
    if (c.url.includes('/operations')) return revoked ? jsonResponse({}, 403) : jsonResponse(sample)
    return jsonResponse({ items: [{ id: 'one', name: '受限应用' }] })
  })
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  await screen.findByText('55')
  expect(screen.getByRole('option', { name: /受限应用/ })).toBeInTheDocument()
  revoked = true
  fireEvent.click(screen.getByRole('button', { name: /刷新/ }))
  await screen.findByRole('alert')
  expect(screen.queryByText('55')).not.toBeInTheDocument()
  expect(screen.queryByRole('option', { name: /受限应用/ })).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  expect(screen.queryByRole('option', { name: /受限应用/ })).not.toBeInTheDocument()
  await screen.findByRole('alert')
})

it.each([
  { ...sample, days: [null, ...sample.days.slice(1)] },
  { ...sample, recent: [{ created_at: 'yesterday', action: 'login' }] },
])('报表格式异常时仍展示同批其他应用，禁止导出不完整数据 %#', async (invalid) => {
  stubFetch((c) =>
    c.url.includes('/dashboard/summary')
      ? jsonResponse({ one: invalid, two: sample })
      : jsonResponse({
          items: [
            { id: 'one', name: '甲' },
            { id: 'two', name: '乙' },
          ],
        }),
  )
  renderWithSession(<Dashboard />, makeSession(), ['/dashboard'])
  expect(await screen.findByRole('alert')).toHaveTextContent(/未计入.*甲/)
  expect(screen.getByText('55')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '导出每日 CSV' })).toBeDisabled()
})

it('九十日趋势只有一个制表焦点，键盘可跳转且零值没有假柱', () => {
  const series = Array.from({ length: 90 }, (_, i) => ({
    ...sample.days[0]!,
    date: new Date(Date.UTC(2026, 0, i + 1)).toISOString().slice(0, 10),
    new: i,
  }))
  render(<DashboardTrend series={series} complete />)
  const points = within(screen.getByRole('group')).getAllByRole('button')
  expect(points.filter((p) => p.tabIndex === 0)).toEqual([points[89]])
  fireEvent.keyDown(points[89]!, { key: 'Home' })
  expect(points[0]).toHaveFocus()
  expect(points[0]!.querySelector('i')).toHaveAttribute('hidden')
  fireEvent.keyDown(points[0]!, { key: 'ArrowRight' })
  expect(points[1]).toHaveFocus()
  fireEvent.keyDown(points[1]!, { key: 'End' })
  expect(points[89]).toHaveFocus()
  fireEvent.click(screen.getByRole('button', { name: /首日/ }))
  expect(points[0]).toHaveFocus()
  fireEvent.click(screen.getByRole('button', { name: /末日/ }))
  expect(points[89]).toHaveFocus()
  expect(points.filter((p) => p.tabIndex === 0)).toEqual([points[89]])
})

it('跨应用合并按时间取最新六条，排行和趋势合计一致且不改变源数据', () => {
  const rows = [0, 1].map((i) => ({
    app: {
      id: String(i),
      name: '应用',
      slug: 'app' + i,
      status: 'active',
      app_key: 'key' + i,
      issuer: 'https://example.test/a/key' + i,
      require_mfa: false,
      config_version: 1,
      created_at: '2026-01-01T00:00:00Z',
    },
    report: {
      ...sample,
      days: sample.days.map((day) => ({ ...day, new: day.new + i })),
      recent: Array.from({ length: 6 }, (_, j) => ({
        created_at: 10 + j * 2 + i,
        action: 'session.create',
      })),
    },
  }))
  const { series, ranked, recent } = summarize(rows)
  expect(recent.map((r) => r.event.created_at)).toEqual([21, 20, 19, 18, 17, 16])
  expect(ranked.map((r) => r.added)).toEqual([28, 21])
  expect(series.reduce((n, d) => n + d.new, 0)).toBe(49)
  expect(rows[0]!.report.days[0]!.new).toBe(0)
})
