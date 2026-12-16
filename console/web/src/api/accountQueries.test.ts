import { afterEach, expect, it, vi } from 'vitest'
import { jsonResponse, stubFetch } from '../test/utils'
import { listAccounts, readAudit, accountDetail } from './accountQueries'
import { submitUsers, readRule } from './governance'
import type { RecordRow } from './accountTypes'

const row: RecordRow = {
  id: 'one',
  name: '',
  status: 'active',
  epoch: 1,
  revision: 1,
  until: 0,
  created: '',
  flag: false,
  mfa: false,
  appeal: false,
  reset: false,
  password: true,
}
const filters = { cursor: 'p', status: '', from: '', to: '', limit: 2 }
const signal = new AbortController().signal
afterEach(() => vi.unstubAllGlobals())
it.each([
  { items: [row, row], next: '' },
  { items: [row], next: 'p' },
  { items: [], next: 'q' },
  { items: [row], next: 1 },
])('拒绝异常分页 %#', async (page) => {
  stubFetch(() => jsonResponse(page))
  await expect(listAccounts('/path', filters, signal)).rejects.toThrow()
})
it.each(['', null])('审计末页 %s', async (next_cursor) => {
  stubFetch(() => jsonResponse({ items: [], next_cursor }))
  await expect(readAudit('a', {}, 'p', signal)).resolves.toMatchObject({ items: [] })
})
it('拒绝错配的目标和授权主体', async () => {
  stubFetch(() => jsonResponse({ id: 'two', principal: 'two', revision: 1 }))
  await expect(accountDetail('a', 'one', signal)).rejects.toThrow('账号不匹配')
  await expect(readRule('/path', 'one', signal)).rejects.toThrow('权限策略不匹配')
})
it.each([{ changed: 1, pending: 'id' }, { changed: 0, pending: 1 }, { changed: 0 }])(
  '拒绝无法判定的写入回执 %#',
  async (ack) => {
    stubFetch(() => jsonResponse(ack))
    await expect(submitUsers('a', 'flag', 'reason', 0, [row])).rejects.toMatchObject({
      code: 'outcome_unknown',
    })
  },
)
