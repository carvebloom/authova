import { afterEach, it, expect, vi } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Routes, Route, Outlet } from 'react-router-dom'
import { jsonResponse, makeSession, renderWithSession, stubFetch } from '../../test/utils'
import { JobCenter } from './JobCenter'
import { AuditTab } from '../audit/AuditTab'
import { IntegrationCheck } from '../clients/IntegrationCheck'
import type { Client } from '../../api/types'
import type { ReactElement } from 'react'

afterEach(() => vi.unstubAllGlobals())
function page(child: ReactElement) {
  renderWithSession(
    <Routes>
      <Route element={<Outlet context={{ app: { id: 'example' } }} />}>
        <Route index element={child} />
      </Route>
    </Routes>,
    makeSession({ operator: { id: 'manager', role: 'owner', email: 'manager@example.test' } }),
  )
}
it('复核只允许另一位所有者，保留审批对象和原始理由', async () => {
  const item = {
    kind: 'review',
    rows: 0,
    state: 'pending',
    revision: 1,
    expires: 1999999999,
    command: {
      action: 'disable',
      reason: '需要人工复核',
      until: 0,
      targets: [{ id: 'target', epoch: 1, revision: 0 }],
    },
  }
  stubFetch((c) =>
    c.url.includes('view=rule')
      ? jsonResponse({ profile: 'strict', revision: 2, principal: '', expires: 0 })
      : jsonResponse({
          owner: true,
          viewer: 'manager',
          can_export: true,
          next_cursor: '',
          items: [
            { ...item, id: 'one', maker: 'manager' },
            { ...item, id: 'two', maker: 'other' },
          ],
        }),
  )
  page(<JobCenter />)
  expect(await screen.findByText(/申请人不可自审/)).toBeInTheDocument()
  expect(screen.getAllByText('批准并执行')).toHaveLength(1)
  expect(screen.getAllByText(/需要人工复核/)).toHaveLength(2)
  expect(screen.getAllByText('永久封禁')).toHaveLength(2)
})
it('审计翻页保留精确过滤，重新检索从第一页开始', async () => {
  const user = userEvent.setup()
  const pages: URLSearchParams[] = []
  stubFetch((c) => {
    const query = new URL(c.url, 'https://console.test').searchParams
    pages.push(query)
    return jsonResponse({
      items: [
        {
          id: 'one',
          created_at: '2026-06-01T00:00:00Z',
          action: 'session.create',
          actor_id: 'actor-id',
          subject_id: 'subject-id',
        },
      ],
      next_cursor: query.get('cursor') ? '' : 'cursor2',
    })
  })
  page(<AuditTab />)
  await user.type(await screen.findByLabelText('操作代码'), 'session.create')
  await user.click(screen.getByText('检索日志'))
  await user.click(await screen.findByText('下一页'))
  await waitFor(() => expect(pages.at(-1)?.get('cursor')).toBe('cursor2'))
  expect(pages.at(-1)?.get('action')).toBe('session.create')
  await user.click(screen.getByText('重置'))
  await waitFor(() => expect(pages.at(-1)?.get('action') || '').toBe(''))
  expect(pages.at(-1)?.get('cursor') || '').toBe('')
})
it('公开配置比对拒绝不同回调和越权 scope，不发送请求或保留输入', async () => {
  const calls = stubFetch(() => jsonResponse({}))
  const client = {
    kind: 'public',
    client_id: 'abc',
    allowed_scopes: ['openid'],
    grant_types: ['authorization_code'],
  } as Client
  page(
    <IntegrationCheck
      issuer="https://auth.test/a/one"
      client={client}
      redirect="https://site.test/login"
    />,
  )
  const config = {
    client_id: 'abc',
    issuer: 'https://auth.test/a/one',
    scope: 'openid',
    redirect_uri: 'https://site.test/login',
    response_type: 'code',
    code_challenge_method: 'S256',
    token_endpoint_auth_method: 'none',
  }
  const check = (value: unknown) => {
    const input = screen.getByLabelText('公开登录配置')
    fireEvent.change(input, { target: { value: JSON.stringify(value) } })
    fireEvent.click(screen.getByText('核对配置'))
    expect(input).toHaveValue('')
  }
  check(config)
  expect(screen.getByRole('status')).toHaveTextContent('公开参数匹配')
  check({ ...config, scope: 'openid admin', redirect_uri: 'https://site.test/login/' })
  expect(screen.getByRole('status')).toHaveTextContent('redirect_uri、scope')
  check({ ...config, client_secret: 'synthetic-extra' })
  expect(screen.getByRole('status')).toHaveTextContent('只支持')
  expect(calls.calls).toHaveLength(0)
})

it('下载按 ID 重新核实，拒绝版本改变的报表', async () => {
  const report = {
    id: 'old',
    from: 100,
    to: 200,
    kind: 'export',
    maker: 'manager',
    state: 'completed',
    expires: 1999999999,
    revision: 2,
    rows: 0,
  }
  let checked = false
  stubFetch((c) => {
    const query = new URL(c.url, 'https://test.invalid').searchParams
    if (query.get('view') === 'rule')
      return jsonResponse({ profile: 'default', revision: 1, principal: '', expires: 0 })
    if (query.get('id') === 'old') {
      checked = !query.has('cursor')
      return jsonResponse({ ...report, revision: 3 })
    }
    return jsonResponse({
      items: [report],
      owner: true,
      viewer: 'manager',
      can_export: true,
      next_cursor: '',
    })
  })
  page(<JobCenter />)
  await userEvent.click(await screen.findByText('下载汇总 CSV'))
  expect(await screen.findByText(/未能重新核对报表/)).toBeInTheDocument()
  expect(checked).toBe(true)
})

it('未知任务状态不展示任何操作', async () => {
  stubFetch((c) =>
    c.url.includes('view=rule')
      ? jsonResponse({ profile: 'default', revision: 1, principal: '', expires: 0 })
      : jsonResponse({
          items: [
            {
              id: 'bad',
              maker: 'other',
              kind: 'review',
              state: 'waiting',
              revision: 1,
              rows: 0,
              expires: 1999999999,
            },
          ],
          owner: true,
          viewer: 'manager',
          can_export: true,
          next_cursor: '',
        }),
  )
  page(<JobCenter />)
  expect(await screen.findByRole('alert')).toBeInTheDocument()
  expect(screen.queryByText('批准并执行')).toBeNull()
})

const queuedReport = {
  id: 'export-one',
  maker: 'manager',
  kind: 'export',
  state: 'queued',
  expires: 1999999999,
  revision: 1,
  rows: 42,
  from: 1704067200,
  to: 1704153600,
}

function jobPageResponse(item: typeof queuedReport, viewer = 'manager') {
  return jsonResponse({ items: [item], viewer, owner: true, can_export: true, next_cursor: '' })
}

it.each([409, 503])('写入返回 %i 后重新核对，丢弃旧任务版本与操作原因', async (status) => {
  const user = userEvent.setup()
  let submitted = false
  const { calls } = stubFetch((c) => {
    if (c.url.includes('view=rule'))
      return jsonResponse({ profile: 'default', revision: 1, principal: '', expires: 0 })
    if (c.method === 'POST') {
      submitted = true
      return jsonResponse({}, status)
    }
    return jobPageResponse(
      submitted ? { ...queuedReport, state: 'paused', revision: 2 } : queuedReport,
    )
  })
  page(<JobCenter />)
  await user.click(await screen.findByRole('button', { name: '暂停' }))
  const dialog = within(screen.getByRole('dialog'))
  expect(dialog.getByText(/已统计 42 人/)).toBeInTheDocument()
  await user.type(dialog.getByRole('textbox', { name: /操作原因/ }), '测试暂停')
  await user.click(dialog.getByRole('button', { name: '暂停' }))
  await user.click(await screen.findByRole('button', { name: '重新加载最新状态' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await user.click(await screen.findByRole('button', { name: '继续' }))
  expect(screen.getByRole('textbox', { name: /操作原因/ })).toHaveValue('')
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1)
})
it('不同查看者的任务不可呈现', async () => {
  stubFetch((c) =>
    c.url.includes('view=rule')
      ? jsonResponse({ profile: 'default', revision: 1, principal: '', expires: 0 })
      : jobPageResponse(queuedReport, 'someone-else'),
  )
  page(<JobCenter />)
  expect(await screen.findByRole('alert')).toBeInTheDocument()
  expect(screen.queryByText('暂停')).toBeNull()
})

it('核对失败时保留冻结，失去权限后清空任务和弹窗', async () => {
  const user = userEvent.setup()
  let reads = 0
  const { calls } = stubFetch((c) => {
    if (c.url.includes('view=rule'))
      return jsonResponse({ profile: 'default', revision: 1, principal: '', expires: 0 })
    if (c.method === 'POST') return jsonResponse({}, 503)
    reads++
    if (reads === 1) return jobPageResponse(queuedReport)
    return jsonResponse({}, reads === 2 ? 503 : 403)
  })
  page(<JobCenter />)
  await user.click(await screen.findByRole('button', { name: '暂停' }))
  const dialog = within(screen.getByRole('dialog'))
  await user.type(dialog.getByRole('textbox', { name: /操作原因/ }), '测试暂停')
  await user.click(dialog.getByRole('button', { name: '暂停' }))
  await user.click(await dialog.findByRole('button', { name: '重新加载最新状态' }))
  expect(await dialog.findByText('未能读取最新状态，请重试。')).toBeInTheDocument()
  expect(dialog.getByRole('button', { name: '暂停' })).toBeDisabled()
  await user.click(dialog.getByRole('button', { name: '重新加载最新状态' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(screen.queryByText(/已统计 42 人/)).toBeNull()
  expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1)
})
