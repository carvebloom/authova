import { afterEach, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { stubFetch, jsonResponse } from '../../test/utils'
import { UserProjects } from './UserProjects'
import { userProjects } from '../../api/accountQueries'

const first = 'avc_' + 'a'.repeat(26)
const last = 'avc_' + 'b'.repeat(26)
const membership = {
  organization: 'o1',
  name: '研发',
  role: 'member',
  organization_status: 'active',
  status: 'active',
}
const project = {
  organization: 'o1',
  name: '项目甲',
  id: first,
  status: 'active',
  client_status: 'disabled',
}
const page = { user: 'user', items: [project], memberships: [membership], next: first }
afterEach(() => vi.unstubAllGlobals())
it('分页查看授权，项目停用和授权撤销分开显示', async () => {
  const { calls } = stubFetch((c) =>
    jsonResponse(
      c.url.includes('cursor=' + first)
        ? {
            ...page,
            items: [
              { ...project, name: '项目乙', id: last, status: 'revoked', client_status: 'active' },
            ],
            next: '',
          }
        : page,
    ),
  )
  render(<UserProjects app="app" user="user" />)
  expect(await screen.findByText(/已授权 · 客户端已停用/)).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: '下一页' }))
  expect(await screen.findByText('已撤销')).toBeVisible()
  expect(screen.getByRole('button', { name: '下一页' })).toBeDisabled()
  fireEvent.click(screen.getByRole('button', { name: '上一页' }))
  expect(await screen.findByText(/项目甲/)).toBeVisible()
  expect(calls).toHaveLength(3)
})
it.each([{ user: 'other' }, { memberships: [] }, { items: [project, project] }, { next: last }])(
  '拒绝错用户、孤立授权、重复项目和无效游标 %#',
  async (change) => {
    stubFetch(() => jsonResponse({ ...page, ...change }))
    await expect(userProjects('app', 'user', '', new AbortController().signal)).rejects.toThrow()
  },
)

it.each([
  ['new-app', 'user'],
  ['app', 'new-user'],
])('切换应用或用户时重置项目游标 %s / %s', async (app, user) => {
  const { calls } = stubFetch((c) =>
    jsonResponse(
      c.url.includes('cursor=' + first)
        ? { ...page, items: [{ ...project, id: last, name: '旧范围第二页' }], next: '' }
        : { ...page, user: c.url.includes('new-user') ? 'new-user' : 'user' },
    ),
  )
  const screenView = render(<UserProjects app="app" user="user" />)
  fireEvent.click(await screen.findByRole('button', { name: '下一页' }))
  expect(await screen.findByText(/旧范围第二页/)).toBeVisible()
  screenView.rerender(<UserProjects app={app} user={user} />)
  expect(await screen.findByText(/项目甲/)).toBeVisible()
  expect(screen.getByRole('button', { name: '上一页' })).toBeDisabled()
  expect(calls).toHaveLength(3)
  expect(calls.at(-1)?.url).not.toContain(first)
})
