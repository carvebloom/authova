import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Outlet, Route, Routes } from 'react-router-dom'
import type { App } from '../../api/types'
import { jsonResponse, makeSession, renderWithSession, stubFetch } from '../../test/utils'
import { UsersTab } from './UsersTab'

const app: App = {
  id: 'app-1',
  app_key: 'ak_live_1',
  name: '交易前台',
  slug: 'trade-web',
  status: 'active',
  issuer: 'https://auth.example.com/trade-web',
  created_at: '2026-09-01T08:00:00Z',
  config_version: 3,
  require_mfa: false,
}

function FakeAppLayout() {
  return <Outlet context={{ app, reloadApp: vi.fn() }} />
}

function renderUsers() {
  renderWithSession(
    <Routes>
      <Route path="/apps/:appId" element={<FakeAppLayout />}>
        <Route path="users" element={<UsersTab />} />
      </Route>
    </Routes>,
    makeSession(),
    ['/apps/app-1/users'],
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('UsersTab 服务端精确查询', () => {
  it('用户ID走当前应用精确路径，拒绝错域响应', async () => {
    const id = '01928374-5678-7000-a000-0123456789ab'
    const user = userEvent.setup()
    const { calls } = stubFetch((call) =>
      jsonResponse(
        call.url.endsWith(id)
          ? { app_id: 'other', id, display_name: '不应显示' }
          : { items: [], next_cursor: null },
      ),
    )
    renderUsers()
    await user.type(screen.getByLabelText('搜索用户'), id)
    await user.click(screen.getByRole('button', { name: '搜索' }))
    expect(await screen.findByText('返回的用户与当前查询不符')).toBeInTheDocument()
    expect(screen.queryByText('不应显示')).not.toBeInTheDocument()
    expect(calls.at(-1)?.url).toBe('/bff/apps/app-1/users/' + id)
  })
  it('完整邮箱查询：q 原样随请求提交', async () => {
    const user = userEvent.setup()
    const { calls } = stubFetch(() =>
      jsonResponse({
        items: [
          {
            id: 'u-1',
            app_id: 'app-1',
            display_name: '张三',
            status: 'active',
            email: 'z***@example.com',
            created_at: '2026-09-05T08:00:00Z',
            session_epoch: 1,
          },
        ],
        next_cursor: null,
      }),
    )
    renderUsers()
    expect(calls.filter((c) => c.url.includes('/users'))).toHaveLength(0)
    await user.type(screen.getByLabelText('搜索用户'), 'zhangsan@example.com')
    await user.click(screen.getByRole('button', { name: '搜索' }))

    await waitFor(() => {
      const urls = calls.map((c) => c.url)
      expect(urls.some((u) => u.includes('q=zhangsan%40example.com'))).toBe(true)
    })
    expect(await screen.findByText('张三')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('搜索用户'))
    await user.type(screen.getByLabelText('搜索用户'), 'bob')
    await user.click(screen.getByRole('button', { name: '搜索' }))
    expect(screen.queryByText('张三')).toBeNull()
    await user.click(screen.getByRole('button', { name: '清除' }))
    expect(screen.queryByText('张三')).not.toBeInTheDocument()
    expect(calls.filter((c) => c.url.includes('/users'))).toHaveLength(1)
  })

  it('E.164 手机号可查询；格式不符的输入本地拦截、不发请求', async () => {
    const user = userEvent.setup()
    const { calls } = stubFetch(() => jsonResponse({ items: [], next_cursor: null }))
    renderUsers()
    await screen.findByText('用户目录')

    // 模糊片段：本地拦截，不发请求
    await user.type(screen.getByLabelText('搜索用户'), 'zhang')
    await user.click(screen.getByRole('button', { name: '搜索' }))
    expect(await screen.findByText(/完整邮箱地址，或 E.164 格式手机号/)).toBeInTheDocument()
    expect(calls.filter((c) => c.url.includes('/users'))).toHaveLength(0)

    // E.164：放行
    await user.clear(screen.getByLabelText('搜索用户'))
    await user.type(screen.getByLabelText('搜索用户'), '+8613800138000')
    await user.click(screen.getByRole('button', { name: '搜索' }))
    await waitFor(() => {
      expect(calls.some((c) => c.url.includes('q=%2B8613800138000'))).toBe(true)
    })
  })
})

it('批量封禁仅包含所选目标和版本，切换筛选取消选择', async () => {
  const user = userEvent.setup()
  const rows = ['one', 'two'].map((id, i) => ({
    id,
    name: id,
    epoch: i + 2,
    revision: 3,
    created: '2026-12-12T00:00:00Z',
    status: 'active',
  }))
  const { calls } = stubFetch((c) =>
    c.url.includes('view=access')
      ? jsonResponse({
          direct: true,
          review: false,
          review_actions: [],
          bulk_review_actions: [],
          actions: ['disable'],
        })
      : c.method === 'POST'
        ? jsonResponse({ changed: 1 })
        : jsonResponse({
            items: c.url.includes('operations') ? rows : [],
            next: '',
            next_cursor: null,
          }),
  )
  renderUsers()
  await screen.findByText('用户目录')
  await user.click(await screen.findByLabelText('选择 one'))
  await user.selectOptions(screen.getByLabelText('账号状态'), 'active')
  expect(await screen.findByLabelText('选择 one')).not.toBeChecked()
  await user.click(await screen.findByLabelText('选择 two'))
  await user.click(screen.getByText('封禁'))
  await user.selectOptions(screen.getByLabelText('封禁期限'), '24')
  await user.type(screen.getByLabelText('操作原因'), '已确认异常')
  await user.click(screen.getByText('确认封禁 1 个账号'))
  await waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1))
  expect(calls.find((c) => c.method === 'POST')?.body).toEqual({
    action: 'disable',
    until: expect.any(Number),
    reason: '已确认异常',
    targets: [{ id: 'two', epoch: 3, revision: 3 }],
  })
})

it('翻页替换本页，安全筛选切换时丢弃游标与选择', async () => {
  const user = userEvent.setup()
  const { calls } = stubFetch((c) => {
    const params = new URL(c.url, 'https://example.test').searchParams
    if (params.get('view') === 'access')
      return jsonResponse({
        direct: true,
        review: false,
        review_actions: [],
        bulk_review_actions: [],
        actions: ['disable'],
      })
    if (params.get('view') !== 'users') return jsonResponse({ items: [], next_cursor: null })
    const second = !!params.get('cursor')
    const id = second ? 'secondary' : 'primary'
    return jsonResponse({
      items: [{ id, name: id, status: 'active', created: '2026-12-12T00:00:00Z' }],
      next: second ? '' : 'synthetic-cursor',
    })
  })
  renderUsers()
  await screen.findByText('用户目录')
  await user.selectOptions(await screen.findByLabelText('每页人数'), '100')
  await user.click(await screen.findByLabelText('选择 primary'))
  await user.click(screen.getByRole('button', { name: '下一页' }))
  expect(await screen.findByLabelText('选择 secondary')).toBeInTheDocument()
  expect(screen.queryByLabelText('选择 primary')).not.toBeInTheDocument()
  expect(screen.getByText('已选 0 人')).toBeInTheDocument()
  await user.selectOptions(screen.getByLabelText('账号状态'), 'risk')
  expect(await screen.findByLabelText('选择 primary')).toBeInTheDocument()
  const query = new URL(calls.at(-1)!.url, 'https://example.test').searchParams
  expect(query.get('status')).toBe('risk')
  expect(query.get('limit')).toBe('100')
  expect(query.get('cursor')).toBeFalsy()
})

it('汇总导出遇到跨页重复账号时明确中止，不输出残缺文件', async () => {
  const user = userEvent.setup()
  const { calls } = stubFetch((c) =>
    jsonResponse(
      c.url.includes('operations')
        ? {
            items: [
              {
                id: 'one',
                name: 'one',
                created: '2026-12-12T00:00:00Z',
                mfa: false,
                flag: false,
                appeal: false,
                status: 'active',
              },
            ],
            next: 'again',
          }
        : { items: [], next_cursor: null },
    ),
  )
  renderUsers()
  await screen.findByText('用户目录')
  await user.click(await screen.findByText('导出筛选汇总 CSV'))
  expect(await screen.findByText(/读取失败或记录重复/)).toBeInTheDocument()
  expect(calls.filter((c) => c.url.includes('limit=100'))).toHaveLength(2)
})

it('游标跨页循环时停止前进，刷新列表可重新读取首页', async () => {
  const user = userEvent.setup()
  stubFetch((c) => {
    const params = new URL(c.url, 'https://example.test').searchParams
    if (params.get('view') === 'access')
      return jsonResponse({
        direct: false,
        review: false,
        actions: [],
        review_actions: [],
        bulk_review_actions: [],
      })
    if (params.get('view') !== 'users') return jsonResponse({ items: [], next_cursor: null })
    const current = params.get('cursor') || 'start'
    return jsonResponse({
      items: [{ id: current, name: current, status: 'active', created: '2026-12-12T00:00:00Z' }],
      next: current === 'one' ? 'two' : 'one',
    })
  })
  renderUsers()
  await screen.findByText('用户目录')
  for (const id of ['start', 'one']) {
    await screen.findByLabelText('选择 ' + id)
    await user.click(screen.getByRole('button', { name: '下一页' }))
  }
  await screen.findByText(/分页位置重复/)
  expect(screen.getByRole('button', { name: '下一页' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: '刷新列表' }))
  expect(await screen.findByLabelText('选择 start')).not.toBeChecked()
  expect(screen.queryByText(/分页位置重复/)).not.toBeInTheDocument()
})
