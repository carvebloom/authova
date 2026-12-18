import { afterEach, it, expect, vi } from 'vitest'
import { screen, fireEvent } from '@testing-library/react'
import { jsonResponse, makeSession, renderWithSession, stubFetch } from '../../test/utils'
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
  expect(await screen.findByText('27500', {}, { timeout: 3000 })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: '导出每日 CSV' })).toBeEnabled()
  expect(batches).toBe(25)
  expect(calls).toHaveLength(30)
  expect(screen.getAllByRole('link')).toHaveLength(10)
  fireEvent.click(screen.getByRole('button', { name: '下一页' }))
  expect(screen.getByRole('link', { name: '应用10' })).toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('搜索统计应用'), { target: { value: 'slug-499' } })
  expect(screen.getAllByRole('option', { name: /应用499/ })).toHaveLength(1)
  expect(screen.getByText('27500')).toBeInTheDocument()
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

it('一份报表含无效日期行时仍展示同批其他应用，禁止导出不完整数据', async () => {
  stubFetch((c) =>
    c.url.includes('/dashboard/summary')
      ? jsonResponse({ one: { ...sample, days: [null, ...sample.days.slice(1)] }, two: sample })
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
