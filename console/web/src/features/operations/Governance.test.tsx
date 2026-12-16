import { afterEach, it, expect, vi } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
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
    command: { action: 'disable', reason: '需要人工复核', until: 0, targets: [{ id: 'target' }] },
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
