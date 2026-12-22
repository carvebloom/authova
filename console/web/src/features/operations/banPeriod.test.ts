import { expect, it } from 'vitest'
import { banUntil } from './banPeriod'
it('只有显式永久封禁会发送零值，拒绝无效、过去和超过一年的自定义时间', () => {
  const now = new Date('2026-12-20T10:00:00Z')
  expect(banUntil('permanent', '', now)).toBe(0)
  expect(banUntil('24', '', now)).toBe(now.getTime() / 1000 + 86400)
  expect(banUntil('custom', '2027-01-01T00:00:00Z', now)).toBe(Date.UTC(2027, 0, 1) / 1000)
  for (const value of [
    '',
    '1970-01-01T00:00:00Z',
    'invalid',
    now.toISOString(),
    '2027-12-20T10:00:01Z',
  ])
    expect(() => banUntil('custom', value, now)).toThrow()
})
