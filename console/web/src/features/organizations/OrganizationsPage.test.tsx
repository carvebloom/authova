import { afterEach, describe, it, expect, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import {
  makeSession,
  renderWithSession,
  stubFetch,
  jsonResponse,
  errorResponse,
} from '../../test/utils'
import { OrganizationsPage } from './OrganizationsPage'
const operator = { id: 'op', email: 'team@example.test', role: 'owner' }
const org = {
  id: 'org',
  identity_app_id: 'realm',
  config_version: 1,
  slug: 'team',
  name: '团队',
  status: 'pending_bootstrap',
}
const app = { id: 'realm', name: '团队身份域' }
function show(path = '/organizations', session = makeSession({ operator })) {
  renderWithSession(
    <Routes>
      <Route path="/organizations/:orgId?" element={<OrganizationsPage />} />
    </Routes>,
    session,
    [path],
  )
}
afterEach(() => {
  vi.unstubAllGlobals()
})
describe('组织管理', () => {
  it('应用 owner 不能访问平台组织', () => {
    const { calls } = stubFetch(() => errorResponse(500))
    show('/organizations', makeSession({ operator: { ...operator, app_id: 'local' } }))
    expect(screen.getByText(/仅平台所有者/)).toBeInTheDocument()
    expect(calls).toHaveLength(0)
  })
  it('创建结果不确定只能以原键原参数重查', async () => {
    const user = userEvent.setup()
    let n = 0
    const { calls } = stubFetch((c) =>
      c.method === 'GET'
        ? jsonResponse({ items: [], next_cursor: null })
        : ++n === 1
          ? errorResponse(503)
          : jsonResponse({ organization: org, app }, 201),
    )
    show()
    await user.click(screen.getByText('创建组织'))
    await user.type(screen.getByLabelText('组织名称'), '团队')
    await user.type(screen.getByLabelText('组织标识'), 'team')
    await user.type(screen.getByLabelText('操作原因'), '团队接入')
    await user.click(screen.getByText('创建'))
    expect(await screen.findByLabelText('组织名称')).toBeDisabled()
    await user.click(await screen.findByText('原键核对'))
    expect(await screen.findByText(/继续设置/)).toHaveAttribute('href', '/organizations/org')
    const writes = calls.filter((c) => c.method === 'POST')
    expect(writes[0]?.headers['Idempotency-Key']).toBeTruthy()
    expect(writes[1]).toEqual(writes[0])
  })
  it('新组织默认独立，只有显式选中的启用组织会共享身份域', async () => {
    const user = userEvent.setup()
    const existing = { ...org, id: 'source', name: '研发', status: 'active' }
    const { calls } = stubFetch((c) =>
      c.method === 'GET'
        ? jsonResponse({ items: [existing, { ...org, id: 'pending' }], next_cursor: null })
        : jsonResponse({ organization: { ...org, name: '平台', slug: 'platform' }, app }, 201),
    )
    show()
    await screen.findByText('研发')
    await user.click(screen.getByText('创建组织'))
    const picker = screen.getByRole('combobox', { name: /身份域/ })
    expect(picker).toHaveValue('')
    expect(screen.queryByRole('option', { name: /共享 团队/ })).toBeNull()
    await user.selectOptions(picker, 'source')
    await user.type(screen.getByLabelText('组织名称'), '平台')
    await user.type(screen.getByLabelText('组织标识'), 'platform')
    await user.type(screen.getByLabelText('操作原因'), '共用账号')
    await user.click(screen.getByText('创建'))
    await screen.findByText(/继续设置/)
    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({
      share_realm_with: 'source',
    })
  })
  it('查找未加载的组织，过期的搜索结果不能覆盖当前目录', async () => {
    const user = userEvent.setup()
    let release!: (value: Response) => void
    const delayed = new Promise<Response>((resolve) => {
      release = resolve
    })
    const { calls } = stubFetch((c) => {
      const term = new URL(c.url, 'https://test.invalid').searchParams.get('search')
      if (term === 'old') return delayed
      return jsonResponse({
        items: [{ ...org, name: term === 'latest' ? '目标组织' : '首屏' }],
        next_cursor: null,
      })
    })
    show()
    const input = await screen.findByRole('searchbox', { name: '搜索组织' })
    await user.type(input, 'old')
    await vi.waitFor(() => expect(calls.some((c) => c.url.includes('search=old'))).toBe(true))
    await user.clear(input)
    await user.type(input, 'latest')
    await screen.findByText('目标组织')
    release(jsonResponse({ items: [{ ...org, name: '迟到组织' }], next_cursor: null }))
    await user.tab()
    expect(screen.queryByText('迟到组织')).toBeNull()
    expect(screen.getByText('目标组织')).toBeVisible()
  })
  it('跨页查找共享来源，失败可重试，分页不会提交创建', async () => {
    const user = userEvent.setup()
    let attempt = 0
    const { calls } = stubFetch((c) => {
      const params = new URL(c.url, 'https://test.invalid').searchParams
      if (params.get('search') !== 'ops') return jsonResponse({ items: [], next_cursor: null })
      if (++attempt === 1) return errorResponse(503)
      return jsonResponse(
        params.has('cursor')
          ? {
              items: [{ ...org, id: 'ops2', name: '运维二组', status: 'active' }],
              next_cursor: null,
            }
          : {
              items: [{ ...org, id: 'ops1', name: '运维一组', status: 'active' }],
              next_cursor: 'next',
            },
      )
    })
    show()
    await user.click(screen.getByText('创建组织'))
    await user.type(screen.getByRole('searchbox', { name: '查找共享组织' }), 'ops')
    await user.click(await screen.findByText('重新查找'))
    await user.click(await screen.findByText('加载更多启用组织'))
    await screen.findByRole('option', { name: /运维二组/ })
    expect(calls.at(-1)?.url).toContain('active_only=true')
    expect(calls.at(-1)?.url).toContain('cursor=next')
    expect(calls.every((c) => c.method === 'GET')).toBe(true)
  })
  it('组织与身份域不符时不拉取成员', async () => {
    const { calls } = stubFetch(() => jsonResponse({ organization: org, app: { id: 'other' } }))
    show('/organizations/org')
    await screen.findByText('组织与身份域不一致。')
    expect(calls).toHaveLength(1)
  })
  it('从待初始化目录显式添加首位所有者，再用组织版本启用', async () => {
    const user = userEvent.setup()
    let enabled = false,
      joined = false
    const owner = {
      id: 'member-1',
      organization_id: 'org',
      app_id: 'realm',
      user_id: 'u',
      status: 'active',
      role: 'owner',
      config_version: 1,
    }
    const { calls } = stubFetch((c) => {
      if (c.url.startsWith('/bff/apps/realm/users'))
        return jsonResponse({
          items: [{ id: 'u', app_id: 'realm', display_name: '普通用户', status: 'active' }],
          next_cursor: null,
        })
      if (c.url.endsWith('/members/u') && c.method === 'PUT') {
        joined = true
        return jsonResponse(owner)
      }
      if (c.url.includes('/members'))
        return jsonResponse({ items: joined ? [owner] : [], next_cursor: null })
      if (c.method === 'PUT') {
        enabled = true
        return jsonResponse({ ...org, status: 'active', config_version: 2 })
      }
      return jsonResponse({
        organization: enabled ? { ...org, status: 'active', config_version: 2 } : org,
        app,
      })
    })
    show('/organizations/org')
    await user.click(await screen.findByText('添加成员'))
    await user.selectOptions(await screen.findByLabelText(/选择身份域/), 'u')
    await user.selectOptions(screen.getByLabelText(/目录角色/), 'owner')
    await user.click(screen.getByText('核对变更'))
    await user.type(screen.getByLabelText('操作原因'), '指定首位所有者')
    await user.click(screen.getByText('确认保存'))
    await screen.findByText('管理成员')
    await user.click(screen.getByText('启用组织'))
    await user.type(screen.getByLabelText('操作原因'), '成员已确认')
    await user.click(screen.getByText('确认变更'))
    await screen.findByText('停用组织')
    expect(calls.filter((c) => c.method === 'PUT').map((c) => [c.url, c.body])).toEqual([
      [
        '/bff/organizations/org/members/u',
        { role: 'owner', status: 'active', config_version: 0, reason: '指定首位所有者' },
      ],
      ['/bff/organizations/org', { status: 'active', config_version: 1, reason: '成员已确认' }],
    ])
  })
  it('准入必须绑定精确成员客户端，不能把其他成员的许可显示为有效', async () => {
    const user = userEvent.setup()
    const member = {
      id: 'person',
      organization_id: org.id,
      app_id: app.id,
      user_id: 'user',
      role: 'member',
      status: 'active',
      config_version: 2,
    }
    const { calls } = stubFetch((c) => {
      if (c.url.includes('/members/user/clients/'))
        return jsonResponse({ ...member, member_id: 'other', client_id: 'browser' })
      if (c.url.includes('/clients'))
        return jsonResponse({
          items: [
            {
              app_id: app.id,
              client_id: 'sibling',
              organization_id: 'another',
              name: '其他组织',
              grant_types: ['authorization_code'],
              status: 'active',
            },
            {
              app_id: app.id,
              client_id: 'browser',
              name: 'Browser',
              grant_types: ['authorization_code'],
              status: 'active',
            },
          ],
          next_cursor: null,
        })
      if (c.url.includes('/members')) return jsonResponse({ items: [member], next_cursor: null })
      return jsonResponse({ organization: { ...org, status: 'active' }, app })
    })
    show('/organizations/org')
    await user.click(await screen.findByText('项目准入'))
    await user.selectOptions(await screen.findByRole('combobox'), 'browser')
    expect(screen.queryByRole('option', { name: /其他组织/ })).toBeNull()
    await screen.findByText('准入记录与当前成员或客户端不一致。')
    expect(calls.every((c) => c.method === 'GET')).toBe(true)
    expect(screen.queryByText('开放准入')).toBeNull()
  })
  it('同名用户按 ID 精确区分，筛选与清除均不额外请求用户或写权限', async () => {
    const user = userEvent.setup()
    const members = ['a-1', 'a-2'].map((id) => ({
      id: 'member-' + id,
      user_id: id,
      organization_id: org.id,
      app_id: app.id,
      display_name: '同名账号',
      status: 'active',
      role: 'member',
      config_version: 1,
    }))
    const { calls } = stubFetch((c) =>
      c.url.includes('/members')
        ? jsonResponse({ items: members, next_cursor: null })
        : jsonResponse({ organization: org, app }),
    )
    show('/organizations/org')
    expect(await screen.findAllByText('同名账号')).toHaveLength(2)
    await user.type(screen.getByRole('searchbox', { name: '搜索成员' }), 'A-2')
    expect(screen.getByRole('link', { name: '同名账号' })).toHaveAttribute(
      'href',
      '/apps/realm/users/a-2',
    )
    await user.click(screen.getByText('清除筛选'))
    expect(screen.getAllByText('同名账号')).toHaveLength(2)
    expect(calls).toHaveLength(2)
  })
  it('撤销确认列出成员和客户端的完整标识，取消后不提交', async () => {
    const user = userEvent.setup()
    const member = {
      id: 'm',
      organization_id: 'org',
      app_id: 'realm',
      user_id: 'same-name-1',
      display_name: '示例',
      status: 'active',
      role: 'member',
      config_version: 1,
    }
    const client = {
      name: '内部系统',
      client_id: 'avc_unique_123456789',
      app_id: 'realm',
      status: 'active',
      grant_types: ['authorization_code'],
    }
    const { calls } = stubFetch((c) => {
      if (c.url.includes('/members/same-name-1/clients/'))
        return jsonResponse({ ...member, member_id: 'm', id: 'grant', client_id: client.client_id })
      if (c.url.includes('/clients')) return jsonResponse({ items: [client], next_cursor: null })
      if (c.url.includes('/members')) return jsonResponse({ items: [member], next_cursor: null })
      return jsonResponse({ organization: { ...org, status: 'active' }, app })
    })
    show('/organizations/org')
    await user.click(await screen.findByText('项目准入'))
    await user.selectOptions(await screen.findByRole('combobox'), client.client_id)
    await user.click(await screen.findByText('撤销准入'))
    const form = screen.getByRole('form', { name: '撤销项目准入' })
    expect(form).toHaveTextContent(member.user_id)
    expect(form).toHaveTextContent(client.client_id)
    expect(form).toHaveTextContent('已有业务会话')
    await user.click(screen.getByText('取消'))
    expect(calls.every((c) => c.method === 'GET')).toBe(true)
  })
})

it('添加成员仅提交精确查找，过滤越域和停用账号，改查询立即清除上次选择', async () => {
  const user = userEvent.setup()
  const valid = { id: 'user-a', app_id: app.id, display_name: '待加入账号', status: 'active' }
  const { calls } = stubFetch((c) => {
    if (c.url.startsWith('/bff/apps/realm/users'))
      return jsonResponse({
        items: c.url.includes('q=')
          ? [
              valid,
              { ...valid, id: 'b', app_id: 'other' },
              { ...valid, id: 'c', status: 'disabled' },
              { ...valid, id: 'd', admin_role: 'owner' },
            ]
          : [],
        next_cursor: null,
      })
    if (c.url.includes('/members')) return jsonResponse({ items: [], next_cursor: null })
    return jsonResponse({ organization: org, app })
  })
  show('/organizations/org')
  await user.click(await screen.findByText('添加成员'))
  const input = screen.getByRole('searchbox', { name: '查找身份域用户' })
  await user.type(input, 'person{Enter}')
  expect(screen.getByRole('alert')).toHaveTextContent('请输入完整邮箱')
  expect(calls.some((c) => c.url.includes('q='))).toBe(false)
  await user.type(input, '@example.test{Enter}')
  const choice = await screen.findByRole('option', { name: /待加入账号/ })
  await user.selectOptions(screen.getByLabelText(/选择身份域/), choice)
  expect(screen.getByText('核对变更')).toBeEnabled()
  const roles = screen.getByLabelText(/目录角色/)
  await user.selectOptions(roles, 'owner')
  expect(roles).toHaveValue('owner')
  await user.type(input, 'x')
  expect(roles).toHaveValue('member')
  expect(roles).toBeDisabled()
  expect(screen.getByText('核对变更')).toBeDisabled()
  await user.click(screen.getByText('清除'))
  expect(screen.getByText('核对变更')).toBeDisabled()
  expect(calls.filter((c) => c.url.includes('q=')).map((c) => c.url)).toEqual([
    expect.stringContaining('q=person%40example.test'),
  ])
  expect(calls.every((c) => c.method === 'GET')).toBe(true)
})

it('项目总览逐人区分已开放、撤销、缺省和读取失败，核对时锁定项目', async () => {
  const user = userEvent.setup()
  const members = ['a', 'b', 'c', 'd'].map((id) => ({
    id,
    organization_id: 'org',
    app_id: 'realm',
    user_id: id,
    display_name: id,
    status: 'active',
    role: 'member',
    config_version: 1,
  }))
  const client = {
    name: '看板',
    app_id: 'realm',
    client_id: 'work',
    status: 'active',
    kind: 'confidential',
    grant_types: ['authorization_code'],
  }
  const { calls } = stubFetch((c) => {
    const id = c.url.match(/members\/(\w)\/clients\/work/)?.[1]
    if (c.url.includes('client_id=work'))
      return jsonResponse({
        items: members.map((m) => (m.id === 'd' ? { ...m, config_version: 2 } : m)),
        next_cursor: null,
        admission_client_id: 'work',
        admissions: ['a', 'b'].map((id) => ({
          ...members[0],
          member_id: id,
          status: id === 'a' ? 'active' : 'revoked',
          client_id: 'work',
        })),
      })
    if (id === 'd') return errorResponse(503)
    if (id === 'c') return jsonResponse({ code: 'not_found' }, 404)
    if (id)
      return jsonResponse({
        ...members[0],
        member_id: id,
        status: id === 'a' ? 'active' : 'revoked',
        client_id: 'work',
      })
    if (c.url.includes('/clients')) return jsonResponse({ items: [client], next_cursor: null })
    if (c.url.includes('/members')) return jsonResponse({ items: members, next_cursor: null })
    return jsonResponse({ organization: { ...org, status: 'active' }, app })
  })
  show('/organizations/org')
  await user.click(await screen.findByText('项目总览'))
  await user.selectOptions(await screen.findByLabelText('按项目核对登录权限'), 'work')
  await screen.findByText('本页已开放 1 · 未核实 1')
  expect(calls.filter((c) => c.url.includes('client_id=work'))).toHaveLength(1)
  expect(calls.filter((c) => c.url.includes('/clients/work'))).toHaveLength(0)
  for (const label of ['已开放', '已撤销', '未配置', '未核实'])
    expect(screen.getByText(label)).toBeVisible()
  await user.click(screen.getAllByText('查看准入')[0]!)
  await screen.findByText('撤销准入')
  expect(screen.getByLabelText('客户端')).toBeDisabled()
  await user.keyboard('{Escape}')
  expect(calls.every((c) => c.method === 'GET')).toBe(true)
})
